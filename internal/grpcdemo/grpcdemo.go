// Package grpcdemo is a minimal gRPC server over net/http, for the demo API and for the tests of the
// grpc action. It answers unary and server-streaming calls and describes itself through reflection.
// For a real service, use google.golang.org/grpc.
package grpcdemo

import (
	"context"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"

	"github.com/bufbuild/protocompile"
	"google.golang.org/protobuf/encoding/protojson"
	"google.golang.org/protobuf/encoding/protowire"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/reflect/protodesc"
	"google.golang.org/protobuf/reflect/protoreflect"
	"google.golang.org/protobuf/types/dynamicpb"
)

// Status is how a call ends when it is not OK.
type Status struct {
	Code    int
	Message string
}

func (s *Status) Error() string { return s.Message }

// Handler receives the request as JSON and sends each answer with send.
type Handler func(r *http.Request, in map[string]any, send func(any) error) error

type Server struct {
	files      map[string]protoreflect.FileDescriptor
	methods    map[string]protoreflect.MethodDescriptor
	handlers   map[string]Handler
	reflection string // versão do serviço de reflexão, ou vazio
}

// New compiles the sources, by file name, and serves each "package.Service/Method" with its handler.
func New(sources map[string]string, handlers map[string]Handler, reflection string) (*Server, error) {
	s := &Server{files: map[string]protoreflect.FileDescriptor{}, methods: map[string]protoreflect.MethodDescriptor{}, handlers: handlers, reflection: reflection}
	var names []string
	for n := range sources {
		names = append(names, n)
	}
	c := protocompile.Compiler{Resolver: protocompile.WithStandardImports(&protocompile.SourceResolver{Accessor: protocompile.SourceAccessorFromMap(sources)})}
	got, err := c.Compile(context.Background(), names...)
	if err != nil {
		return nil, err
	}
	for _, f := range got {
		s.files[f.Path()] = f
		for i := range f.Services().Len() {
			d := f.Services().Get(i)
			for j := range d.Methods().Len() {
				m := d.Methods().Get(j)
				s.methods[string(d.FullName())+"/"+string(m.Name())] = m
			}
		}
	}
	return s, nil
}

// Wrap sends the gRPC calls to s and everything else to h.
func (s *Server) Wrap(h http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.ProtoMajor == 2 && strings.HasPrefix(r.Header.Get("Content-Type"), "application/grpc") {
			s.ServeHTTP(w, r)
			return
		}
		h.ServeHTTP(w, r)
	})
}

func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/grpc")
	end := func(code int, msg string) {
		w.Header().Set(http.TrailerPrefix+"Grpc-Status", fmt.Sprint(code))
		if msg != "" {
			w.Header().Set(http.TrailerPrefix+"Grpc-Message", url.PathEscape(msg))
		}
	}
	name := strings.TrimPrefix(r.URL.Path, "/")
	if s.reflection != "" && name == "grpc.reflection."+s.reflection+".ServerReflection/ServerReflectionInfo" {
		for {
			b, err := read(r.Body)
			if err != nil {
				break
			}
			write(w, s.reflect(b))
		}
		end(0, "")
		return
	}
	h, m := s.handlers[name], s.methods[name]
	if h == nil || m == nil {
		end(12, "unknown method "+name)
		return
	}
	b, err := read(r.Body)
	if err != nil {
		end(13, err.Error())
		return
	}
	in := dynamicpb.NewMessage(m.Input())
	if err := proto.Unmarshal(b, in); err != nil {
		end(3, err.Error())
		return
	}
	js, _ := protojson.MarshalOptions{UseProtoNames: true, EmitUnpopulated: true}.Marshal(in)
	var v map[string]any
	json.Unmarshal(js, &v)
	err = h(r, v, func(x any) error {
		js, err := json.Marshal(x)
		if err != nil {
			return err
		}
		out := dynamicpb.NewMessage(m.Output())
		if err := protojson.Unmarshal(js, out); err != nil {
			return err
		}
		b, err := proto.Marshal(out)
		if err != nil {
			return err
		}
		write(w, b)
		return r.Context().Err()
	})
	if st, ok := err.(*Status); ok {
		end(st.Code, st.Message)
	} else if err != nil {
		end(13, err.Error())
	} else {
		end(0, "")
	}
}

func read(r io.Reader) ([]byte, error) {
	var h [5]byte
	if _, err := io.ReadFull(r, h[:]); err != nil {
		return nil, err
	}
	b := make([]byte, min(binary.BigEndian.Uint32(h[1:]), 4<<20))
	_, err := io.ReadFull(r, b)
	return b, err
}

func write(w http.ResponseWriter, b []byte) {
	w.Write(append(binary.BigEndian.AppendUint32([]byte{0}, uint32(len(b))), b...))
	w.(http.Flusher).Flush()
}

// reflect answers one ServerReflectionRequest, field by field: the format is small and stable.
func (s *Server) reflect(b []byte) []byte {
	msg := func(n protowire.Number, v []byte) []byte {
		return protowire.AppendBytes(protowire.AppendTag(nil, n, protowire.BytesType), v)
	}
	n, _, l := protowire.ConsumeTag(b)
	if l < 0 {
		return nil
	}
	v, _ := protowire.ConsumeBytes(b[l:])
	switch n {
	case 3: // file_by_filename
		if f := s.files[string(v)]; f != nil {
			d, _ := proto.Marshal(protodesc.ToFileDescriptorProto(f))
			return msg(4, msg(1, d))
		}
	case 4: // file_containing_symbol
		for _, f := range s.files {
			if f.Services().ByName(protoreflect.FullName(v).Name()) != nil && f.Package() == protoreflect.FullName(v).Parent() {
				d, _ := proto.Marshal(protodesc.ToFileDescriptorProto(f))
				return msg(4, msg(1, d))
			}
		}
	case 7: // list_services
		var out []byte
		seen := map[string]bool{}
		for m := range s.methods {
			if n := m[:strings.Index(m, "/")]; !seen[n] {
				seen[n] = true
				out = append(out, msg(1, msg(1, []byte(n)))...)
			}
		}
		return msg(6, out)
	}
	return msg(7, append(protowire.AppendVarint(protowire.AppendTag(nil, 1, protowire.VarintType), 5), msg(2, []byte("not found"))...))
}
