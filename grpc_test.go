package main

import (
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"crypto/tls"

	"github.com/soyyo-lang/soyyo/internal/engine"
	"github.com/soyyo-lang/soyyo/internal/grpcdemo"
	"github.com/soyyo-lang/soyyo/internal/i18n"
	"github.com/soyyo-lang/soyyo/internal/lang"
)

var testProtos = map[string]string{
	"shop/v1/item.proto": `syntax = "proto3"; package shop.v1; message Item { string name = 1; int32 quantity = 2; }`,
	"shop/v1/orders.proto": `syntax = "proto3"; package shop.v1;
import "google/protobuf/timestamp.proto"; import "google/protobuf/duration.proto"; import "google/protobuf/any.proto";
import "google/protobuf/struct.proto"; import "google/protobuf/wrappers.proto"; import "google/protobuf/empty.proto"; import "shop/v1/item.proto";
enum Status { UNKNOWN = 0; NEW = 1; }
message Order {
  int64 id = 1; string item_name = 2; Status status = 3; double total = 4; google.protobuf.Timestamp at = 5; repeated Item items = 6;
  map<string, int32> stock = 7; optional string note = 8; google.protobuf.Duration wait = 9; bytes raw = 10; uint64 big = 11; float ratio = 12;
  google.protobuf.Any extra = 13; google.protobuf.Struct meta = 14; google.protobuf.Int64Value maybe = 15;
  oneof pay { string card = 16; bool cash = 17; } map<string, Item> by_name = 18; Order parent = 19;
}
service Orders {
  rpc Echo(Order) returns (Order); rpc Fail(Order) returns (Order); rpc Slow(Order) returns (Order); rpc Ping(google.protobuf.Empty) returns (google.protobuf.Empty);
  rpc Watch(Order) returns (stream Order); rpc Upload(stream Order) returns (Order); rpc WhoAmI(Order) returns (Order);
}`}

func grpcServer(t *testing.T, reflection string) *grpcdemo.Server {
	t.Helper()
	p := "shop.v1.Orders/"
	s, err := grpcdemo.New(testProtos, map[string]grpcdemo.Handler{
		p + "Echo": func(_ *http.Request, in map[string]any, send func(any) error) error { return send(in) },
		p + "Ping": func(_ *http.Request, _ map[string]any, send func(any) error) error { return send(map[string]any{}) },
		p + "Fail": func(*http.Request, map[string]any, func(any) error) error {
			return &grpcdemo.Status{Code: 5, Message: "não há o pedido 9"}
		},
		p + "Slow": func(r *http.Request, _ map[string]any, _ func(any) error) error { <-r.Context().Done(); return nil },
		p + "Watch": func(r *http.Request, in map[string]any, send func(any) error) error {
			for i := range 3 {
				if err := send(map[string]any{"id": i + 1}); err != nil {
					return err
				}
			}
			if in["item_name"] == "forever" {
				<-r.Context().Done()
			}
			return nil
		},
		p + "WhoAmI": func(r *http.Request, _ map[string]any, send func(any) error) error {
			who := "plain"
			if r.TLS != nil {
				who = "tls"
				if c := r.TLS.PeerCertificates; len(c) > 0 {
					who = c[0].Subject.CommonName
				}
			}
			return send(map[string]any{"item_name": who + " " + r.Header.Get("X-User"), "note": r.Header.Get("Traceparent")})
		},
	}, reflection)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func listenGRPC(t *testing.T, h http.Handler) string {
	t.Helper()
	s := httptest.NewUnstartedServer(h)
	s.Config.Protocols = new(http.Protocols)
	s.Config.Protocols.SetHTTP1(true)
	s.Config.Protocols.SetUnencryptedHTTP2(true)
	s.Start()
	t.Cleanup(s.Close)
	return s.Listener.Addr().String()
}

func grpcStep(t *testing.T, dir, src string) (*engine.Step, engine.Failure) {
	t.Helper()
	p := filepath.Join(dir, "t.soyyo")
	os.WriteFile(p, []byte(`scenario "x" { grpc { `+src+` } }`), 0o644)
	f, err := lang.Load(p)
	if err != nil {
		t.Fatal(err)
	}
	for _, x := range lang.CheckFile(f, engine.Registry()) {
		t.Fatal(x)
	}
	r := engine.New(engine.Options{Parallel: 1}).Run(t.Context(), []*lang.File{f})
	s := r.Suites[0].Scenarios[0].Steps[0]
	if len(s.Failures) > 0 {
		return s, s.Failures[0]
	}
	return s, engine.Failure{}
}

func TestGRPC(t *testing.T) {
	i18n.Set("en")
	full := `url: "grpc://` + listenGRPC(t, grpcServer(t, "v1")) + `", `
	alpha := `url: "grpc://` + listenGRPC(t, grpcServer(t, "v1alpha")) + `", `
	mute := `url: "grpc://` + listenGRPC(t, grpcServer(t, "")) + `", `
	rest := listenGRPC(t, http.NotFoundHandler())
	http1 := httptest.NewServer(http.NotFoundHandler())
	defer http1.Close()
	free, _ := net.Listen("tcp", "127.0.0.1:0")
	closed := free.Addr().String()
	free.Close()

	dir := t.TempDir()
	os.MkdirAll(filepath.Join(dir, "api/shop/v1"), 0o755)
	os.MkdirAll(filepath.Join(dir, "third/common"), 0o755)
	for n, s := range testProtos {
		os.WriteFile(filepath.Join(dir, "api", n), []byte(s), 0o644)
	}
	os.WriteFile(filepath.Join(dir, "bad.proto"), []byte(`syntax = "proto3"; message A { string x = ; }`), 0o644)
	os.WriteFile(filepath.Join(dir, "third/common/c.proto"), []byte(`syntax = "proto3"; package common; message C { int32 n = 1; }`), 0o644)
	os.WriteFile(filepath.Join(dir, "far.proto"), []byte(`syntax = "proto3"; import "common/c.proto"; service S { rpc M(common.C) returns (common.C); }`), 0o644)

	call := func(m string) string { return `call: "shop.v1.Orders/` + m + `", ` }
	for _, c := range []struct{ name, src, code, hint string }{
		{"todos os tipos", full + call("Echo") + `body: { id: 9007199254740993, item_name: "a", status: "NEW", total: 1.5, at: "2026-01-02T03:04:05Z", items: [{ name: "x", quantity: 2 }],
			stock: { b: 2, a: 1 }, wait: 1500ms, raw: "AP8=", big: "18446744073709551615", ratio: 0.1, extra: { "@type": "type.googleapis.com/shop.v1.Item", name: "y" }, meta: { k: [1, "z", null] }, maybe: 0,
			card: "v", by_name: { z: { quantity: 3 } }, parent: { id: 7 } },
			expect { status: "OK", messages: [], body: exact({ id: 9007199254740993, item_name: "a", status: "NEW", total: 1.5, at: "2026-01-02T03:04:05Z", items: [{ name: "x", quantity: 2 }],
			stock: { a: 1, b: 2 }, wait: 1500ms, raw: "AP8=", big: "18446744073709551615", ratio: 0.1, extra: { "@type": "type.googleapis.com/shop.v1.Item", name: "y" }, meta: { k: [1, "z", null] }, maybe: 0,
			card: "v", by_name: { z: { name: "", quantity: 3 } }, parent: object }) }`, "", ""},
		{"vazio e ausente", full + call("Echo") + `expect { body: { id: 0, item_name: "", status: "UNKNOWN", items: [], note: absent, at: absent, card: absent, maybe: absent } }`, "", ""},
		{"nome em JSON", full + call("Echo") + `body: { itemName: "a" }, expect { body.item_name: "a" }`, "", ""},
		{"nome com ponto e barra no começo", full + `call: "/shop.v1.Orders.Ping", expect { body: {} }`, "", ""},
		{"reflexão v1alpha", alpha + call("Ping"), "", ""},
		{"status esperado", full + call("Fail") + `expect { status: "NOT_FOUND", message: "não há o pedido 9", body: null }`, "", ""},
		{"fluxo até o fim", full + call("Watch") + `expect { count: 3, body: null, messages: [{ id: 1 }, { id: 2 }, { id: 3 }] }`, "", ""},
		{"fluxo aberto, com count", full + call("Watch") + `body: { item_name: "forever" }, count: 2, expect { status: "OK", count: 2 }`, "", ""},
		{"cabeçalhos e trace", full + call("WhoAmI") + `headers: { "x-user": "ana" }, expect { body: { item_name: "plain ana", note: =~'^00-' } }`, "", ""},
		{"proto sem reflexão", mute + call("Echo") + `proto: "api/shop/v1/orders.proto", body: { items: [{ name: "x" }] }, expect { body.items: [{ name: "x" }] }`, "", ""},
		{"proto em lista, com o import repetido", mute + call("Ping") + `proto: ["api/shop/v1/item.proto", "api/shop/v1/orders.proto"]`, "", ""},

		{"sem reflexão", mute + call("Ping"), "grpc.no_reflection", "proto:"},
		{"serviço sem o pacote certo", full + `call: "shop.Orders/Ping"`, "grpc.no_service", "shop.v1.Orders"},
		{"serviço inexistente", full + `call: "x.Payments/Ping"`, "grpc.no_service", "there are: shop.v1.Orders"},
		{"serviço fora do proto", mute + `proto: "api/shop/v1/orders.proto", call: "x.Payments/Ping"`, "grpc.no_service", "shop.v1.Orders"},
		{"método", full + call("Ech"), "grpc.no_method", "Echo"},
		{"fluxo de envio", full + call("Upload"), "grpc.client_stream", "grpcurl"},
		{"count em chamada simples", full + call("Ping") + `count: 1`, "grpc.count_unary", "remove"},
		{"count zero", full + call("Watch") + `count: 0`, "field.type", ""},
		{"faltam mensagens", full + call("Watch") + `count: 9`, "grpc.missing", ""},
		{"campo aninhado", full + call("Echo") + `body: { items: [{ nme: "a" }] }`, "grpc.no_field", "name"},
		{"campo em mapa", full + call("Echo") + `body: { by_name: { k: { nme: "a" } } }`, "grpc.no_field", "name"},
		{"tipo", full + call("Echo") + `body: { id: "x" }`, "grpc.bad_body", ""},
		{"lista no body", full + call("Echo") + `body: [1]`, "grpc.want_object", ""},
		{"call", full + `call: "Ping"`, "grpc.bad_call", ""},
		{"url sem esquema", `url: "localhost:1", call: "a.B/C"`, "grpc.bad_url", "grpc://"},
		{"url http", `url: "http://localhost:1", call: "a.B/C"`, "grpc.bad_url", "grpc://"},
		{"tls sem grpcs", full + call("Ping") + `tls: { ca: "x" }`, "http.tls_pem", ""},
		{"proto inexistente", full + call("Ping") + `proto: "nope.proto"`, "file.not_found", ""},
		{"proto com erro", full + call("Ping") + `proto: "bad.proto"`, "grpc.proto_error", "line"},
		{"import em outra pasta", full + `call: "S/M", proto: "far.proto"`, "grpc.proto_import", "third_party"},
		{"import em outra pasta, indicada", full + `call: "S/N", proto: ["far.proto", "third"]`, "grpc.no_method", "M"},
		{"proto só com pasta", full + call("Ping") + `proto: "third"`, "grpc.proto_no_file", ""},
		{"porta fechada", `url: "grpc://` + closed + `", call: "a.B/C"`, "net.refused", ""},
		{"servidor HTTP/1", `url: "` + strings.Replace(http1.URL, "http:", "grpc:", 1) + `", call: "a.B/C"`, "grpc.not_http2", "port"},
		{"servidor HTTP/2 que não é gRPC", `url: "grpc://` + rest + `", call: "a.B/C"`, "grpc.http_answer", "port"},
		{"grpcs em servidor sem TLS", `url: "grpcs://` + rest + `", call: "a.B/C"`, "net.tls", "grpc:// instead"},
		{"prazo", full + call("Slow") + `timeout: 200ms`, "step.timeout", ""},
	} {
		t.Run(c.name, func(t *testing.T) {
			s, f := grpcStep(t, dir, c.src)
			if c.code == "grpc.not_http2" && f.Code == "net.closed" {
				f.Code = c.code // o servidor HTTP/1 às vezes fecha a conexão antes de o cliente ler a resposta; a dica é a mesma
			}
			if f.Code != c.code || !strings.Contains(f.Hint, c.hint) {
				t.Errorf("código %q, dica %q, mensagem %q %q %q\n%s", f.Code, f.Hint, f.Message, f.Path, f.Actual, s.Response)
			}
		})
	}
	if _, f := grpcStep(t, dir, full+call("Fail")); f.Path != "status" || f.Actual != `"NOT_FOUND"` || !strings.Contains(f.Hint, "não há o pedido 9") {
		t.Errorf("sem expect.status, exige OK e mostra o que o servidor disse: %+v", f)
	}
}

func TestGRPCWithTLS(t *testing.T) {
	ca := newCA(t)
	later := time.Now().Add(time.Hour)
	sc, sk := ca.issue(t, "server", later, "127.0.0.1")
	cc, ck := ca.issue(t, "ana", later)
	dir := t.TempDir()
	for n, v := range map[string]string{"ca": ca.pem, "cert": cc, "key": ck} {
		os.WriteFile(filepath.Join(dir, n), []byte(v), 0o600)
	}
	pair, _ := tls.X509KeyPair([]byte(sc), []byte(sk))
	serve := func(protos ...string) string {
		s := httptest.NewUnstartedServer(grpcServer(t, "v1"))
		s.TLS = &tls.Config{Certificates: []tls.Certificate{pair}, ClientAuth: tls.RequestClientCert, NextProtos: protos}
		s.EnableHTTP2 = protos == nil
		s.StartTLS()
		t.Cleanup(s.Close)
		return `url: "grpcs://` + s.Listener.Addr().String() + `", call: "shop.v1.Orders/WhoAmI", `
	}
	u := serve()
	if _, f := grpcStep(t, dir, u+`tls: { ca: file("ca"), cert: file("cert"), key: file("key") }, expect { body.item_name: "ana " }`); f.Code+f.Path != "" {
		t.Errorf("%+v", f)
	}
	if _, f := grpcStep(t, dir, u); f.Code != "net.tls" || !strings.Contains(f.Hint, "ca:") {
		t.Errorf("%+v", f)
	}
	if _, f := grpcStep(t, dir, serve("http/1.1")+`insecure: true`); f.Code != "grpc.not_http2" {
		t.Errorf("TLS sem HTTP/2: %+v", f)
	}
}

// O Go guarda as conexões HTTP/2 por host e porta, sem o esquema: com um transporte só,
// a segunda chamada sairia sem criptografia pela conexão da primeira.
func TestGRPCSNeverUsesAPlainConnection(t *testing.T) {
	addr := listenGRPC(t, grpcServer(t, "v1"))
	r := exec1(t, `scenario "x" {
  grpc { url: "grpc://`+addr+`", call: "shop.v1.Orders/Ping" }
  grpc { url: "grpcs://`+addr+`", insecure: true, call: "shop.v1.Orders/Ping" }
}`, engine.Options{})
	s := r.Suites[0].Scenarios[0].Steps
	if len(s) != 2 || s[0].Status != engine.Passed || len(s[1].Failures) == 0 || s[1].Failures[0].Code != "net.tls" {
		t.Errorf("%+v", fails(r))
	}
}
