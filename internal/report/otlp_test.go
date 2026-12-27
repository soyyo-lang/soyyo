package report

import (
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
