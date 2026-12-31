package report

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/soyyo-lang/soyyo/internal/engine"
)

func TestOTLPDestinations(t *testing.T) {
	for _, v := range []string{"ENDPOINT", "TRACES_ENDPOINT", "METRICS_ENDPOINT", "HEADERS"} {
		t.Setenv("OTEL_EXPORTER_OTLP_"+v, "")
	}
	r := &engine.Result{Start: time.Now(), Suites: []*engine.Suite{{Name: "s", Scenarios: []*engine.Scenario{{
		Name: "c", Status: engine.Passed, TraceID: strings.Repeat("a", 32), SpanID: strings.Repeat("b", 16), Start: time.Now()}}}}}
	for _, c := range []struct {
		name            string
		traces, metrics int
		own             bool // OTEL_EXPORTER_OTLP_METRICS_ENDPOINT definido
		want            string
	}{
		{"recebe tudo", 200, 200, false, ""},
		{"só traces, como o Jaeger", 200, 404, false, ""},
		{"endereço errado", 404, 404, false, "traces: "},
		{"métricas recusadas", 200, 401, false, "metrics: "},
		{"endereço de métricas errado", 200, 404, true, "metrics: "},
	} {
		t.Run(c.name, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, q *http.Request) {
				if q.URL.Path == "/v1/traces" {
					w.WriteHeader(c.traces)
				} else {
					w.WriteHeader(c.metrics)
				}
			}))
			defer srv.Close()
			if c.own {
				t.Setenv("OTEL_EXPORTER_OTLP_METRICS_ENDPOINT", srv.URL+"/m")
			}
			err := NewOTLP(srv.URL).Export(r)
			if c.want == "" && err != nil || c.want != "" && (err == nil || !strings.HasPrefix(err.Error(), c.want)) {
				t.Fatalf("erro %v, esperado %q", err, c.want)
			}
		})
	}
}

// Um passo de contrato é uma chamada HTTP como outra: sem isso, a ferramenta não o liga ao serviço chamado.
func TestOTLPContractStep(t *testing.T) {
	for _, v := range []string{"ENDPOINT", "TRACES_ENDPOINT", "METRICS_ENDPOINT", "HEADERS"} {
		t.Setenv("OTEL_EXPORTER_OTLP_"+v, "")
	}
	id := strings.Repeat("b", 16)
	step := func(action string, at map[string]any) *engine.Step {
		return &engine.Step{Action: action, Name: "x", SpanID: id, Status: engine.Passed, Start: time.Now(), Attrs: at}
	}
	r := &engine.Result{Start: time.Now(), Suites: []*engine.Suite{{Name: "s", Scenarios: []*engine.Scenario{{
		Name: "c", Status: engine.Passed, TraceID: strings.Repeat("a", 32), SpanID: id, Start: time.Now(),
		Steps: []*engine.Step{step("api.getOrder", map[string]any{"http.request.method": "GET"}), step("shop.login", nil)}}}}}}
	var got string
	srv := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, q *http.Request) {
		if q.URL.Path == "/v1/traces" {
			b, _ := io.ReadAll(q.Body)
			got = string(b)
		}
	}))
	defer srv.Close()
	if err := NewOTLP(srv.URL).Export(r); err != nil {
		t.Fatal(err)
	}
	// depois do nome vem o tipo do span, campo 6: 3 é uma chamada a outro serviço e 1, algo interno
	if !strings.Contains(got, "api.getOrder x\x30\x03") || !strings.Contains(got, "shop.login x\x30\x01") {
		t.Errorf("tipo errado em %q", got)
	}
}
