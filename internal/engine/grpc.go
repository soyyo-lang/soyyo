package engine

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/bufbuild/protocompile"
	"google.golang.org/protobuf/encoding/protojson"
	"google.golang.org/protobuf/encoding/protowire"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/reflect/protodesc"
	"google.golang.org/protobuf/reflect/protoreflect"
	"google.golang.org/protobuf/reflect/protoregistry"
	"google.golang.org/protobuf/types/descriptorpb"
	"google.golang.org/protobuf/types/dynamicpb"

	// Alguns servidores não enviam estes arquivos na reflexão, porque todo cliente os tem.
	_ "google.golang.org/protobuf/types/known/anypb"
	_ "google.golang.org/protobuf/types/known/durationpb"
	_ "google.golang.org/protobuf/types/known/emptypb"
	_ "google.golang.org/protobuf/types/known/fieldmaskpb"
	_ "google.golang.org/protobuf/types/known/structpb"
	_ "google.golang.org/protobuf/types/known/timestamppb"
	_ "google.golang.org/protobuf/types/known/wrapperspb"

	"github.com/soyyo-lang/soyyo/internal/i18n"
	"github.com/soyyo-lang/soyyo/internal/lang"
)

// O gRPC é uma camada fina sobre HTTP/2, que o net/http já fala: um POST por chamada, mensagens com
// 5 bytes de prefixo e o resultado nos trailers. Por isso não há aqui a biblioteca grpc-go.

var grpcCodes = []string{"OK", "CANCELLED", "UNKNOWN", "INVALID_ARGUMENT", "DEADLINE_EXCEEDED", "NOT_FOUND", "ALREADY_EXISTS", "PERMISSION_DENIED",
	"RESOURCE_EXHAUSTED", "FAILED_PRECONDITION", "ABORTED", "OUT_OF_RANGE", "UNIMPLEMENTED", "INTERNAL", "UNAVAILABLE", "DATA_LOSS", "UNAUTHENTICATED"}

type grpcConn struct {
	cl      *http.Client
	base    string // http://host:porta ou https://
	address string
	md      http.Header
	tls     tlsOpts
}

type grpcReply struct {
	status, message  string
	header, trailers http.Header
}

// call faz uma chamada. each recebe cada mensagem e devolve false quando não quer mais.
func (g *grpcConn) call(ctx context.Context, method string, in [][]byte, each func([]byte) (bool, error)) (*grpcReply, error) {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel() // encerra um fluxo que ainda está aberto
	var b bytes.Buffer
	for _, m := range in {
		b.WriteByte(0)
		binary.Write(&b, binary.BigEndian, uint32(len(m)))
		b.Write(m)
	}
	req, err := http.NewRequestWithContext(ctx, "POST", g.base+"/"+method, struct{ io.Reader }{&b})
	if err != nil {
		return nil, err
	}
	req.Header = g.md.Clone()
	req.Header.Set("Content-Type", "application/grpc")
	req.Header.Set("Te", "trailers")
	resp, err := g.cl.Do(req)
	if err != nil {
		return nil, g.explain(err)
	}
	defer resp.Body.Close()
	r := &grpcReply{header: resp.Header, trailers: http.Header{}}
	if resp.Header.Get("Grpc-Status") != "" { // sem corpo, o resultado vem nos cabeçalhos
		return r, r.finish(resp.Header)
	}
	if ct := resp.Header.Get("Content-Type"); resp.StatusCode != 200 || !strings.HasPrefix(ct, "application/grpc") {
		return nil, i18n.E("grpc.http_answer", "address", g.address, "status", resp.Status)
	}
	total := 0
	for {
		var h [5]byte
		if _, err := io.ReadFull(resp.Body, h[:]); err == io.EOF {
			break
		} else if err != nil {
			return nil, g.explain(err)
		}
		n := binary.BigEndian.Uint32(h[1:])
		if total += int(n); total > maxBody {
			return nil, i18n.E("response.too_large", "max", "64 MB")
		}
		if h[0] != 0 {
			return nil, i18n.E("grpc.compressed")
		}
		m := make([]byte, n)
		if _, err := io.ReadFull(resp.Body, m); err != nil {
			return nil, g.explain(err)
		}
		more, err := each(m)
		if err != nil {
			return nil, err
		}
		if !more {
			r.status = "OK"
			return r, nil
		}
	}
	r.trailers = resp.Trailer
	return r, r.finish(resp.Trailer)
}

func (r *grpcReply) finish(h http.Header) error {
	n, err := strconv.Atoi(h.Get("Grpc-Status"))
	if err != nil {
		return i18n.E("grpc.no_status")
	}
	r.status = strconv.Itoa(n)
	if n >= 0 && n < len(grpcCodes) {
		r.status = grpcCodes[n]
	}
	r.message = h.Get("Grpc-Message")
	if m, err := url.PathUnescape(r.message); err == nil {
		r.message = m
	}
	return nil
}

// O que o net/http diz quando do outro lado há HTTP/1; depende de que quadro ele lia. Os erros não têm tipo.
var notHTTP2 = []string{"http2: frame too large", "http2: client conn could not be established", "looked like an HTTP/1.1 header", "no application protocol", "unexpected ALPN protocol"}

// explain troca os erros do HTTP/2, que falam de quadros e ALPN, por um que diz o que conferir.
func (g *grpcConn) explain(err error) error {
	s := err.Error()
	if errors.Is(err, errNotHTTP2) || slices.ContainsFunc(notHTTP2, func(t string) bool { return strings.Contains(s, t) }) {
		return i18n.E("grpc.not_http2", "address", g.address)
	}
	e := explainHTTP(err, g.tls)
	if x, ok := e.(*i18n.Error); ok && x.Code == "net.closed" && !g.tlsOn() {
		return x.WithHint(i18n.T("grpc.hint.closed"))
	}
	if x, ok := e.(*i18n.Error); ok && x.Code == "net.tls" && x.Hint == i18n.T("http.hint.tls_plain") {
		return x.WithHint(i18n.T("grpc.hint.plain"))
	}
	return e
}

func (g *grpcConn) tlsOn() bool { return strings.HasPrefix(g.base, "https:") }

// ---- o que o servidor oferece ----

type protoSet struct {
	files *protoregistry.Files
	types *dynamicpb.Types
}

// reflect faz perguntas ao serviço de reflexão. Cada pergunta é o campo e o texto do pedido.
func (g *grpcConn) reflect(ctx context.Context, asks [][2]any) (files [][]byte, services []string, missing bool, err error) {
	var in [][]byte
	for _, a := range asks {
		in = append(in, protowire.AppendString(protowire.AppendTag(nil, a[0].(protowire.Number), protowire.BytesType), a[1].(string)))
	}
	each := func(b []byte) (bool, error) {
		eachField(b, func(n protowire.Number, v []byte) {
			switch n {
			case 4: // file_descriptor_response
				eachField(v, func(n protowire.Number, v []byte) {
					if n == 1 {
						files = append(files, v)
					}
				})
			case 6: // list_services_response
				eachField(v, func(_ protowire.Number, v []byte) {
					eachField(v, func(n protowire.Number, v []byte) {
						if n == 1 {
							services = append(services, string(v))
						}
					})
				})
			case 7: // error_response
				missing = true
			}
		})
		return true, nil
	}
	var r *grpcReply
	for _, v := range []string{"v1", "v1alpha"} {
		if r, err = g.call(ctx, "grpc.reflection."+v+".ServerReflection/ServerReflectionInfo", in, each); err != nil {
			return
		}
		if r.status != "UNIMPLEMENTED" {
			break
		}
	}
	switch r.status {
	case "OK":
	case "UNIMPLEMENTED":
		err = i18n.E("grpc.no_reflection", "address", g.address)
	default:
		err = i18n.E("grpc.reflection_failed", "status", r.status, "err", r.message)
	}
	return
}

func eachField(b []byte, fn func(protowire.Number, []byte)) {
	for len(b) > 0 {
		n, t, l := protowire.ConsumeTag(b)
		if l < 0 {
			return
		}
		b = b[l:]
		if t == protowire.BytesType {
			v, l := protowire.ConsumeBytes(b)
			if l < 0 {
				return
			}
			fn(n, v)
			b = b[l:]
			continue
		}
		if l = protowire.ConsumeFieldValue(n, t, b); l < 0 {
			return
		}
		if n == 7 { // error_response vazio também conta
			fn(n, nil)
		}
		b = b[l:]
	}
}

const (
	askFile     = protowire.Number(3)
	askSymbol   = protowire.Number(4)
	askServices = protowire.Number(7)
)

// describe pergunta ao servidor pelo serviço e por tudo de que ele depende.
func (g *grpcConn) describe(ctx context.Context, service string) (*protoSet, error) {
	raw, _, missing, err := g.reflect(ctx, [][2]any{{askSymbol, service}})
	if err != nil {
		return nil, err
	}
	if missing || len(raw) == 0 {
		_, all, _, err := g.reflect(ctx, [][2]any{{askServices, "*"}})
		if err != nil {
			return nil, err
		}
		all = slices.DeleteFunc(all, func(s string) bool { return strings.HasPrefix(s, "grpc.reflection.") })
		slices.Sort(all)
		return nil, noService(service, all)
	}
	got := map[string]*descriptorpb.FileDescriptorProto{}
	asked := map[string]bool{}
	for len(raw) > 0 {
		for _, b := range raw {
			f := &descriptorpb.FileDescriptorProto{}
			if err := proto.Unmarshal(b, f); err != nil {
				return nil, i18n.E("grpc.bad_descriptor", "err", protoErr(err))
			}
			got[f.GetName()] = f
		}
		raw = nil
		var asks [][2]any
		for _, f := range got {
			for _, d := range f.Dependency {
				if got[d] == nil && !asked[d] {
					asked[d] = true
					asks = append(asks, [2]any{askFile, d})
				}
			}
		}
		if len(asks) > 0 {
			if raw, _, _, err = g.reflect(ctx, asks); err != nil {
				return nil, err
			}
		}
	}
	for d := range asked {
		if got[d] == nil {
			if f, err := protoregistry.GlobalFiles.FindFileByPath(d); err == nil {
				got[d] = protodesc.ToFileDescriptorProto(f)
			}
		}
	}
	set := &descriptorpb.FileDescriptorSet{}
	for _, k := range sortedKeys(got) {
		set.File = append(set.File, got[k])
	}
	files, err := protodesc.FileOptions{AllowUnresolvable: true}.NewFiles(set)
	if err != nil {
		return nil, i18n.E("grpc.bad_descriptor", "err", protoErr(err))
	}
	return &protoSet{files, dynamicpb.NewTypes(files)}, nil
}

func noService(name string, all []string) error {
	return i18n.E("grpc.no_service", "service", name).WithHint(didYouMean(name, all, "grpc.hint.services"))
}

func didYouMean(name string, all []string, hint string) string {
	if n := lang.Nearest(name, all); n != "" {
		return i18n.T("did_you_mean", "name", n)
	}
	// Quem errou só o pacote quer o nome completo.
	short := name[strings.LastIndex(name, ".")+1:]
	for _, s := range all {
		if s[strings.LastIndex(s, ".")+1:] == short {
			return i18n.T("did_you_mean", "name", s)
		}
	}
	if len(all) == 0 {
		return ""
	}
	return i18n.T(hint, "names", clip(strings.Join(all, ", "), 300))
}

func (p *protoSet) method(service, method string) (protoreflect.MethodDescriptor, error) {
	d, err := p.files.FindDescriptorByName(protoreflect.FullName(service))
	s, ok := d.(protoreflect.ServiceDescriptor)
	if err != nil || !ok {
		var all []string
		p.files.RangeFiles(func(f protoreflect.FileDescriptor) bool {
			for i := range f.Services().Len() {
				all = append(all, string(f.Services().Get(i).FullName()))
			}
			return true
		})
		slices.Sort(all)
		return nil, noService(service, all)
	}
	m := s.Methods().ByName(protoreflect.Name(method))
	if m == nil {
		var all []string
		for i := range s.Methods().Len() {
			all = append(all, string(s.Methods().Get(i).Name()))
		}
		return nil, i18n.E("grpc.no_method", "service", service, "method", method).WithHint(didYouMean(method, all, "grpc.hint.methods"))
	}
	if m.IsStreamingClient() {
		return nil, i18n.E("grpc.client_stream", "method", method)
	}
	return m, nil
}

// O protobuf varia de propósito o espaço dos erros, com um caractere invisível, e aponta uma linha do JSON que a pessoa não escreveu.
var protoNoise = regexp.MustCompile(`^proto:[\s\x{a0}]*(syntax error )?(\(line \d+:\d+\):[\s\x{a0}]*)?`)

func protoErr(err error) string {
	return strings.ReplaceAll(protoNoise.ReplaceAllString(err.Error(), ""), "\u00a0", " ")
}

// compileProto lê o serviço de arquivos .proto. Uma pasta na lista é mais um lugar para procurar imports.
func (c *callCtx) compileProto(ctx context.Context, v any) (*protoSet, error) {
	list, ok := v.([]any)
	if !ok {
		list = []any{v}
	}
	var files, roots []string
	for _, x := range list {
		s, ok := x.(string)
		if !ok || s == "" {
			return nil, badField("proto", x, "string", `proto: "api/orders.proto"`)
		}
		p := c.env.path(s)
		st, err := os.Stat(p)
		if err != nil {
			return nil, explain(err)
		}
		if p, err = filepath.Abs(p); err != nil {
			return nil, err
		}
		if st.IsDir() {
			roots = append(roots, p)
		} else {
			files = append(files, p)
		}
	}
	if len(files) == 0 {
		return nil, i18n.E("grpc.proto_no_file")
	}
	key := strings.Join(append(slices.Clone(files), roots...), "\n")
	e := c.x.eng
	e.trMu.Lock()
	set := e.protoSets[key]
	e.trMu.Unlock()
	if set != nil {
		return set, nil
	}
	// Um import parte da raiz do projeto de .proto, que ninguém declara no arquivo: é uma das pastas acima dele.
	for _, f := range files {
		for d := filepath.Dir(f); ; d = filepath.Dir(d) {
			if !slices.Contains(roots, d) {
				roots = append(roots, d)
			}
			if d == filepath.Dir(d) {
				break
			}
		}
	}
	names, byName := []string{}, map[string]string{}
	for _, f := range files {
		src, err := os.ReadFile(f)
		if err != nil {
			return nil, explain(err)
		}
		n := protoName(f, src)
		names, byName[n] = append(names, n), f
	}
	open := func(n string) (io.ReadCloser, error) {
		if f, ok := byName[n]; ok {
			return os.Open(f)
		}
		for _, r := range roots {
			if f, err := os.Open(filepath.Join(r, filepath.FromSlash(n))); err == nil {
				return f, nil
			}
		}
		return nil, &os.PathError{Op: "open", Path: n, Err: os.ErrNotExist}
	}
	got, err := (&protocompile.Compiler{Resolver: protocompile.WithStandardImports(&protocompile.SourceResolver{Accessor: open})}).Compile(ctx, names...)
	if err != nil {
		var pe *os.PathError
		if errors.As(err, &pe) {
			return nil, i18n.E("grpc.proto_import", "name", pe.Path)
		}
		return nil, i18n.E("grpc.proto_error", "err", err)
	}
	reg := &protoregistry.Files{}
	var add func(protoreflect.FileDescriptor) error
	add = func(f protoreflect.FileDescriptor) error {
		if _, err := reg.FindFileByPath(f.Path()); err == nil {
			return nil
		}
		for i := range f.Imports().Len() {
			if err := add(f.Imports().Get(i).FileDescriptor); err != nil {
				return err
			}
		}
		return reg.RegisterFile(f)
	}
	for _, f := range got {
		if err := add(f); err != nil {
			return nil, i18n.E("grpc.proto_error", "err", protoErr(err))
		}
	}
	set = &protoSet{reg, dynamicpb.NewTypes(reg)}
	e.trMu.Lock()
	e.protoSets[key] = set
	e.trMu.Unlock()
	return set, nil
}

var protoPackage = regexp.MustCompile(`(?m)(?:^|;)\s*package\s+([\w.]+)\s*;`)

// protoName dá ao arquivo o nome com que outros o importam: shop/v1/orders.proto para o pacote shop.v1.
// Com outro nome, ele contaria como um segundo arquivo com as mesmas mensagens.
func protoName(file string, src []byte) string {
	name := filepath.Base(file)
	if m := protoPackage.FindSubmatch(src); m != nil {
		dir := strings.ReplaceAll(string(m[1]), ".", "/")
		if strings.HasSuffix(filepath.ToSlash(filepath.Dir(file)), "/"+dir) {
			return dir + "/" + name
		}
	}
	return name
}

// ---- valores ----

const wellKnown = "google.protobuf."

// toProto confere os nomes, para dizer onde está o engano, e deixa os valores na forma que o protojson aceita.
func toProto(d protoreflect.MessageDescriptor, v any, path string) (any, error) {
	if strings.HasPrefix(string(d.FullName()), wellKnown) {
		if t, ok := v.(time.Duration); ok {
			return strconv.FormatFloat(t.Seconds(), 'f', -1, 64) + "s", nil
		}
		return v, nil
	}
	o, ok := v.(*Object)
	if !ok {
		if v == nil && path != "body" {
			return nil, nil
		}
		return nil, i18n.E("grpc.want_object", "path", path, "message", d.Name(), "type", kind(v))
	}
	out := NewObj()
	for _, k := range o.Keys {
		f := d.Fields().ByName(protoreflect.Name(k))
		if f == nil {
			f = d.Fields().ByJSONName(k)
		}
		if f == nil {
			var all []string
			for i := range d.Fields().Len() {
				all = append(all, string(d.Fields().Get(i).Name()))
			}
			return nil, i18n.E("grpc.no_field", "path", path, "message", d.Name(), "name", k).WithHint(didYouMean(k, all, "grpc.hint.fields"))
		}
		x, p := o.M[k], path+"."+k
		var err error
		switch md := f.Message(); {
		case f.IsMap():
			if m, ok := x.(*Object); ok && f.MapValue().Message() != nil {
				c := NewObj()
				for _, mk := range m.Keys {
					var e any
					if e, err = toProto(f.MapValue().Message(), m.M[mk], p+"."+mk); err != nil {
						return nil, err
					}
					c.Set(mk, e)
				}
				x = c
			}
		case md != nil && f.IsList():
			if l, ok := x.([]any); ok {
				c := make([]any, len(l))
				for i, e := range l {
					if c[i], err = toProto(md, e, fmt.Sprintf("%s[%d]", p, i)); err != nil {
						return nil, err
					}
				}
				x = c
			}
		case md != nil:
			if x, err = toProto(md, x, p); err != nil {
				return nil, err
			}
		}
		out.Set(k, x)
	}
	return out, nil
}

// fromProto usa os nomes do .proto, não os do JSON do protobuf, que também transformaria int64 em texto.
// Um campo que distingue "não veio" de zero fica de fora quando não veio, e `absent` funciona.
func (p *protoSet) fromProto(m protoreflect.Message) any {
	d := m.Descriptor()
	if name := string(d.FullName()); strings.HasPrefix(name, wellKnown) {
		switch strings.TrimPrefix(name, wellKnown) {
		case "Duration":
			f := d.Fields()
			return time.Duration(m.Get(f.ByName("seconds")).Int())*time.Second + time.Duration(m.Get(f.ByName("nanos")).Int())
		case "DoubleValue", "FloatValue", "Int64Value", "UInt64Value", "Int32Value", "UInt32Value", "BoolValue", "StringValue", "BytesValue":
			f := d.Fields().ByName("value")
			return p.scalar(f, m.Get(f))
		case "Timestamp", "Any", "Struct", "Value", "ListValue", "FieldMask", "Empty":
			b, err := protojson.MarshalOptions{Resolver: p.types, UseProtoNames: true}.Marshal(m.Interface())
			if err == nil {
				if v, err := parseJSON(b); err == nil {
					return v
				}
			}
			// Um Any de um tipo que o servidor não descreveu: mostra o que dá.
		}
	}
	o := NewObj()
	for i := range d.Fields().Len() {
		f := d.Fields().Get(i)
		if f.HasPresence() && !m.Has(f) {
			continue
		}
		v := m.Get(f)
		switch {
		case f.IsMap():
			c := NewObj()
			v.Map().Range(func(k protoreflect.MapKey, e protoreflect.Value) bool {
				c.Set(k.String(), p.scalar(f.MapValue(), e))
				return true
			})
			slices.Sort(c.Keys)
			o.Set(string(f.Name()), c)
		case f.IsList():
			l := make([]any, v.List().Len())
			for i := range l {
				l[i] = p.scalar(f, v.List().Get(i))
			}
			o.Set(string(f.Name()), l)
		default:
			o.Set(string(f.Name()), p.scalar(f, v))
		}
	}
	return o
}

func (p *protoSet) scalar(f protoreflect.FieldDescriptor, v protoreflect.Value) any {
	switch f.Kind() {
	case protoreflect.MessageKind, protoreflect.GroupKind:
		return p.fromProto(v.Message())
	case protoreflect.EnumKind:
		if e := f.Enum().Values().ByNumber(v.Enum()); e != nil {
			return string(e.Name())
		}
		return int64(v.Enum())
	case protoreflect.BytesKind:
		return base64.StdEncoding.EncodeToString(v.Bytes())
	case protoreflect.FloatKind:
		x, _ := strconv.ParseFloat(strconv.FormatFloat(v.Float(), 'g', -1, 32), 64) // 0.1, não 0.10000000149011612
		return finite(x)
	case protoreflect.DoubleKind:
		return finite(v.Float())
	case protoreflect.Uint32Kind, protoreflect.Fixed32Kind, protoreflect.Uint64Kind, protoreflect.Fixed64Kind:
		if v.Uint() > math.MaxInt64 {
			return strconv.FormatUint(v.Uint(), 10)
		}
		return int64(v.Uint())
	case protoreflect.BoolKind:
		return v.Bool()
	case protoreflect.StringKind:
		return v.String()
	}
	return v.Int()
}

func finite(x float64) any {
	if math.IsNaN(x) || math.IsInf(x, 0) {
		return strings.TrimPrefix(fmt.Sprint(x), "+")
	}
	return x
}

// ---- a ação ----

func doGRPC(ctx context.Context, c *callCtx, f *Object) (*Object, error) {
	raw, err := strField(f, "url")
	if err != nil {
		return nil, err
	}
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" || u.Scheme != "grpc" && u.Scheme != "grpcs" || strings.Trim(u.Path, "/") != "" {
		return nil, i18n.E("grpc.bad_url", "url", raw)
	}
	name, err := strField(f, "call")
	if err != nil {
		return nil, err
	}
	name = strings.TrimPrefix(name, "/")
	i := strings.LastIndexAny(name, "/.")
	if i <= 0 || i == len(name)-1 || strings.Contains(name[:i], "/") {
		return nil, i18n.E("grpc.bad_call", "call", name)
	}
	service, method := name[:i], name[i+1:]
	want := 0
	if v, ok := f.M["count"]; ok {
		n, ok := v.(int64)
		if !ok || n < 1 {
			return nil, badField("count", v, "int", "count: 1")
		}
		want = int(n)
	}
	g := &grpcConn{base: "http://" + u.Host, address: u.Host, md: http.Header{}}
	if g.tls, err = c.x.eng.tlsField(f); err != nil {
		return nil, err
	}
	if u.Scheme == "grpcs" {
		g.base = "https://" + u.Host
	} else if f.M["tls"] != nil {
		return nil, i18n.E("grpc.tls_plain", "host", u.Host)
	}
	g.tls.h2, g.tls.h2c = g.tlsOn(), !g.tlsOn()
	tr, err := c.x.eng.transport(g.tls)
	if err != nil {
		return nil, err
	}
	g.cl = &http.Client{Transport: tr, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	h, err := objField(f, "headers")
	if err != nil {
		return nil, err
	}
	for _, k := range h.Keys {
		g.md.Set(k, Text(h.M[k]))
	}
	g.md.Set("User-Agent", "soyyo/"+Version)
	shown := g.md.Clone()
	g.md.Set("Traceparent", c.traceparent)

	c.step.Request = u.Host + "/" + service + "/" + method + "\n" + headerText(shown)
	var set *protoSet
	if v, ok := f.M["proto"]; ok {
		set, err = c.compileProto(ctx, v)
	} else {
		set, err = c.x.eng.protos(ctx, g, service)
	}
	if err != nil {
		return nil, err
	}
	m, err := set.method(service, method)
	if err != nil {
		return nil, err
	}
	if want > 0 && !m.IsStreamingServer() {
		return nil, i18n.E("grpc.count_unary", "method", method)
	}
	var body any = NewObj()
	if v, ok := f.M["body"]; ok {
		body = v
	}
	js, err := marshal(body)
	if err != nil {
		return nil, err
	}
	c.step.Request += bodyText(js, "application/json")
	if body, err = toProto(m.Input(), body, "body"); err != nil {
		return nil, err
	}
	if js, err = marshal(body); err != nil {
		return nil, err
	}
	in := dynamicpb.NewMessage(m.Input())
	if err := (protojson.UnmarshalOptions{Resolver: set.types}).Unmarshal(js, in); err != nil {
		return nil, i18n.E("grpc.bad_body", "message", m.Input().Name(), "err", protoErr(err))
	}
	b, err := proto.Marshal(in)
	if err != nil {
		return nil, i18n.E("grpc.bad_body", "message", m.Input().Name(), "err", protoErr(err))
	}

	c.step.Attrs = map[string]any{"rpc.system": "grpc", "rpc.service": service, "rpc.method": method, "server.address": u.Hostname()}
	msgs := []any{}
	tctx, phases := tracePhases(ctx)
	t0 := time.Now()
	r, err := g.call(tctx, service+"/"+method, [][]byte{b}, func(b []byte) (bool, error) {
		out := dynamicpb.NewMessage(m.Output())
		if err := (proto.UnmarshalOptions{Resolver: set.types}).Unmarshal(b, out); err != nil {
			return false, i18n.E("grpc.bad_answer", "message", m.Output().Name(), "err", protoErr(err))
		}
		msgs = append(msgs, set.fromProto(out))
		return len(msgs) != want, nil
	})
	total := time.Since(t0)
	c.step.Phases = phases()
	if err != nil {
		if len(msgs) > 0 { // o prazo acabou no meio do fluxo: mostra o que já veio
			js, _ := marshal(msgs)
			c.step.Response = bodyText(js, "application/json")
		}
		return nil, err
	}
	var single any
	shownBody := any(msgs)
	if !m.IsStreamingServer() {
		if len(msgs) > 0 {
			single = msgs[0]
		}
		shownBody, msgs = single, []any{}
	}
	c.step.Attrs["rpc.grpc.status_code"] = int64(max(0, slices.Index(grpcCodes, r.status)))
	c.step.Response = r.status
	if r.message != "" {
		c.step.Response += ": " + r.message
		c.hint = i18n.T("grpc.hint.answer", "status", r.status, "message", r.message)
	}
	hs := grpcHeaders(r.header)
	visible := r.header.Clone()
	visible.Del("Grpc-Status")
	visible.Del("Grpc-Message")
	c.step.Response += "\n" + headerText(visible)
	if single != nil || m.IsStreamingServer() {
		js, _ := marshal(shownBody)
		c.step.Response += bodyText(js, "application/json")
	}
	if want > 0 && r.status == "OK" && len(msgs) < want {
		return nil, i18n.E("grpc.missing", "count", want, "found", len(msgs))
	}
	return NewObj("status", r.status, "message", r.message, "body", single, "messages", msgs, "count", int64(len(msgs)),
		"headers", hs, "trailers", grpcHeaders(r.trailers), "time", total), nil
}

func grpcHeaders(h http.Header) *Object {
	o := NewObj()
	for _, k := range sortedKeys(h) {
		if k != "Grpc-Status" && k != "Grpc-Message" {
			o.Set(strings.ToLower(k), strings.Join(h[k], ", "))
		}
	}
	return o
}

// protos guarda a descrição de cada serviço, para perguntar uma vez só por execução.
func (e *Engine) protos(ctx context.Context, g *grpcConn, service string) (*protoSet, error) {
	key := g.base + "/" + service
	e.trMu.Lock()
	p := e.protoSets[key]
	e.trMu.Unlock()
	if p != nil {
		return p, nil
	}
	p, err := g.describe(ctx, service)
	if err != nil {
		return nil, err
	}
	e.trMu.Lock()
	e.protoSets[key] = p
	e.trMu.Unlock()
	return p, nil
}
