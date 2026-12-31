// Package report transforma um resultado em console, HTML, JUnit, JSON e OTLP.
package report

import (
	"bytes"
	"encoding/binary"
	"encoding/hex"
	"fmt"
	"io"
	"math"
	"net/http"
	"net/url"
	"os"
	"sort"
	"strings"
	"time"

	"github.com/soyyo-lang/soyyo/internal/engine"
	"github.com/soyyo-lang/soyyo/internal/i18n"
)

// pb é um codificador protobuf mínimo; cobre só o que o OTLP usa.
type pb struct{ b []byte }

func (p *pb) tag(f, w int) { p.b = binary.AppendUvarint(p.b, uint64(f<<3|w)) }
func (p *pb) varint(f int, v uint64) {
	p.tag(f, 0)
	p.b = binary.AppendUvarint(p.b, v)
}
func (p *pb) fixed(f int, v uint64) {
	p.tag(f, 1)
	p.b = binary.LittleEndian.AppendUint64(p.b, v)
}
func (p *pb) double(f int, v float64) { p.fixed(f, math.Float64bits(v)) }
func (p *pb) bytes(f int, v []byte) {
	p.tag(f, 2)
	p.b = binary.AppendUvarint(p.b, uint64(len(v)))
	p.b = append(p.b, v...)
}
func (p *pb) str(f int, v string) {
	if v != "" {
		p.bytes(f, []byte(strings.ToValidUTF8(v, "?")))
	}
}
func (p *pb) msg(f int, fn func(*pb)) {
	var m pb
	fn(&m)
	p.bytes(f, m.b)
}

type kv struct {
	k string
	v any
}

func (p *pb) attrs(f int, l ...kv) {
	for _, a := range l {
		p.msg(f, func(m *pb) {
			m.str(1, a.k)
			m.msg(2, func(v *pb) { v.any(a.v) })
		})
	}
}

func (p *pb) any(v any) {
	switch x := v.(type) {
	case string:
		p.bytes(1, []byte(strings.ToValidUTF8(x, "?")))
	case bool:
		n := uint64(0)
		if x {
			n = 1
		}
		p.varint(2, n)
	case int:
		p.varint(3, uint64(int64(x)))
	case int64:
		p.varint(3, uint64(x))
	case float64:
		p.double(4, x)
	case []string:
		p.msg(5, func(a *pb) {
			for _, s := range x {
				a.msg(1, func(m *pb) { m.any(s) })
			}
		})
	}
}

type OTLP struct {
	Endpoint string
	res      func(*pb)
}

// NewOTLP usa o endpoint dado ou as variáveis padrão OTEL_*. Devolve nil se nada foi configurado.
func NewOTLP(endpoint string) *OTLP {
	if endpoint == "" {
		endpoint = os.Getenv("OTEL_EXPORTER_OTLP_ENDPOINT")
	}
	if endpoint == "" && os.Getenv("OTEL_EXPORTER_OTLP_TRACES_ENDPOINT") == "" {
		return nil
	}
	return &OTLP{Endpoint: strings.TrimRight(endpoint, "/")}
}

// noSignal: o destino atende OTLP, mas não esse sinal. O Jaeger, por exemplo, só recebe traces.
type noSignal struct{ error }

func (o *OTLP) post(signal string, body []byte) error {
	u := os.Getenv("OTEL_EXPORTER_OTLP_" + strings.ToUpper(signal) + "_ENDPOINT")
	own := u != ""
	if !own {
		if o.Endpoint == "" {
			return nil
		}
		u = o.Endpoint + "/v1/" + signal
	}
	var last error
	for i := 0; i < 3; i++ {
		req, err := http.NewRequest("POST", u, bytes.NewReader(body))
		if err != nil {
			return err
		}
		req.Header.Set("Content-Type", "application/x-protobuf")
		for _, h := range strings.Split(os.Getenv("OTEL_EXPORTER_OTLP_HEADERS"), ",") {
			if k, v, ok := strings.Cut(h, "="); ok {
				if d, err := url.PathUnescape(v); err == nil {
					v = d
				}
				req.Header.Set(strings.TrimSpace(k), strings.TrimSpace(v))
			}
		}
		resp, err := (&http.Client{Timeout: 10 * time.Second}).Do(req)
		if err == nil {
			msg, _ := io.ReadAll(io.LimitReader(resp.Body, 300))
			resp.Body.Close()
			if resp.StatusCode < 300 {
				return nil
			}
			last = fmt.Errorf("%s: %s %q", u, resp.Status, msg)
			if resp.StatusCode == http.StatusNotFound && !own {
				return noSignal{last}
			}
			if resp.StatusCode < 500 && resp.StatusCode != 429 {
				return last
			}
		} else {
			last = err
		}
		time.Sleep(time.Duration(i+1) * 300 * time.Millisecond)
	}
	return last
}

func (o *OTLP) resource(r *engine.Result) func(*pb) {
	name := os.Getenv("OTEL_SERVICE_NAME")
	l := []kv{{"telemetry.sdk.name", "soyyo"}, {"telemetry.sdk.language", "go"}, {"telemetry.sdk.version", r.Version}, {"soyyo.run.id", r.RunID}}
	for _, a := range strings.Split(os.Getenv("OTEL_RESOURCE_ATTRIBUTES"), ",") {
		if k, v, ok := strings.Cut(a, "="); ok {
			if k == "service.name" && name == "" {
				name = v
			} else {
				l = append(l, kv{k, v})
			}
		}
	}
	if name == "" {
		name = "soyyo"
	}
	return func(p *pb) { p.attrs(1, append(l, kv{"service.name", name})...) }
}

func scope(r *engine.Result) func(*pb) {
	return func(p *pb) { p.str(1, "soyyo"); p.str(2, r.Version) }
}

func unhex(s string) []byte { b, _ := hex.DecodeString(s); return b }

func span(trace, id, parent, name string, kind int, start time.Time, ms float64, bad bool, fails []engine.Failure, links bool, at ...kv) []byte {
	var p pb
	p.bytes(1, unhex(trace))
	p.bytes(2, unhex(id))
	if parent != "" {
		p.bytes(4, unhex(parent))
	}
	p.str(5, name)
	p.varint(6, uint64(kind))
	end := start.Add(time.Duration(ms * 1e6))
	p.fixed(7, uint64(start.UnixNano()))
	p.fixed(8, uint64(end.UnixNano()))
	p.attrs(9, at...)
	for _, f := range fails {
		p.msg(11, func(e *pb) {
			e.fixed(1, uint64(end.UnixNano()))
			e.str(2, "test.failure")
			e.attrs(3, kv{"message", failText(f)}, kv{"path", f.Path}, kv{"expected", f.Expected}, kv{"actual", f.Actual}, kv{"code.file.path", f.File}, kv{"code.line.number", f.Line})
		})
	}
	if links { // liga ao trace do pipeline de CI, se houver
		if tp := strings.Split(os.Getenv("TRACEPARENT"), "-"); len(tp) == 4 && len(tp[1]) == 32 && len(tp[2]) == 16 {
			p.msg(13, func(l *pb) { l.bytes(1, unhex(tp[1])); l.bytes(2, unhex(tp[2])) })
		}
	}
	p.msg(15, func(s *pb) {
		if bad {
			if len(fails) > 0 {
				s.str(2, failText(fails[0]))
			}
			s.varint(3, 2)
		} else {
			s.varint(3, 1)
		}
	})
	return p.b
}

func failText(f engine.Failure) string {
	if f.Expected == "" && f.Actual == "" {
		return f.Message
	}
	s := i18n.T("run.fail_line", "path", f.Path, "want", f.Expected, "got", f.Actual)
	if f.Message != "" {
		s = f.Message + " | " + s
	}
	return s
}

// Export envia um trace por cenário e as métricas da execução.
func (o *OTLP) Export(r *engine.Result) error {
	var spans [][]byte
	var steps func(tr, parent string, l []*engine.Step)
	steps = func(tr, parent string, l []*engine.Step) {
		for _, s := range l {
			if s.SpanID == "" || s.Status == engine.Skipped {
				continue
			}
			at := []kv{{"soyyo.step.action", s.Action}, {"soyyo.step.key", s.Key}, {"soyyo.step.attempts", s.Attempts}, {"soyyo.step.checks", s.Checks}, {"code.file.path", s.File}, {"code.line.number", s.Line}}
			for k, v := range s.Phases {
				at = append(at, kv{"soyyo.phase." + k + "_ms", v})
			}
			keys := make([]string, 0, len(s.Attrs))
			for k := range s.Attrs {
				keys = append(keys, k)
			}
			sort.Strings(keys)
			for _, k := range keys {
				at = append(at, kv{k, s.Attrs[k]})
			}
			kind := 1
			_, isHTTP := s.Attrs["http.request.method"] // também os passos de um contrato, como api.createOrder
			if isHTTP || s.Action == "http" || s.Action == "grpc" || s.Action == "sql" || s.Action == "redis" || s.Action == "kafka" || s.Action == "rabbitmq" || s.Action == "mongo" {
				kind = 3
			}
			spans = append(spans, span(tr, s.SpanID, parent, s.Action+" "+s.Name, kind, s.Start, s.Ms, s.Status != engine.Passed, s.Failures, false, at...))
			steps(tr, s.SpanID, s.Steps)
		}
	}
	for _, su := range r.Suites {
		if all := append(append([]*engine.Step{}, su.Setup...), su.Teardown...); len(all) > 0 {
			spans = append(spans, span(su.TraceID, su.SpanID, "", "suite "+su.Name, 1, su.Start, su.Ms, su.Status != engine.Passed, nil, true,
				kv{"test.suite.name", su.Name}, kv{"soyyo.run.id", r.RunID}))
			steps(su.TraceID, su.SpanID, all)
		}
		for _, s := range su.Scenarios {
			if s.Status == engine.Skipped {
				continue
			}
			st := "pass"
			if s.Failed() {
				st = "fail"
			}
			var loose []engine.Failure // check, let e return não têm span próprio
			for _, x := range s.Steps {
				if x.SpanID == "" {
					loose = append(loose, x.Failures...)
				}
			}
			at := []kv{{"test.suite.name", su.Name}, {"test.case.name", s.Name}, {"test.case.result.status", st}, {"soyyo.run.id", r.RunID}, {"soyyo.worker", s.Worker}, {"code.file.path", s.File}, {"code.line.number", s.Line}}
			if len(s.Tags) > 0 {
				at = append(at, kv{"soyyo.tags", s.Tags})
			}
			if s.Iteration > 0 {
				at = append(at, kv{"soyyo.iteration", s.Iteration})
			}
			spans = append(spans, span(s.TraceID, s.SpanID, "", s.Name, 1, s.Start, s.Ms, s.Failed(), loose, true, at...))
			steps(s.TraceID, s.SpanID, s.Steps)
		}
	}
	for i := 0; i < len(spans); i += 512 {
		var p pb
		p.msg(1, func(rs *pb) {
			rs.msg(1, o.resource(r))
			rs.msg(2, func(ss *pb) {
				ss.msg(1, scope(r))
				for _, s := range spans[i:min(i+512, len(spans))] {
					ss.bytes(2, s)
				}
			})
		})
		if err := o.post("traces", p.b); err != nil {
			return fmt.Errorf("traces: %w", err)
		}
	}
	// os traces já chegaram, então o endereço está certo: 404 aqui é um destino sem métricas
	err := o.post("metrics", o.metrics(r))
	if _, ok := err.(noSignal); err != nil && !ok {
		return fmt.Errorf("metrics: %w", err)
	}
	return nil
}

var bounds = []float64{.005, .01, .025, .05, .075, .1, .25, .5, .75, 1, 2.5, 5, 7.5, 10}

type hist struct {
	attrs    []kv
	n        uint64
	sum      float64
	min, max float64
	buckets  []uint64
}

func (o *OTLP) metrics(r *engine.Result) []byte {
	start, end := uint64(r.Start.UnixNano()), uint64(r.Start.Add(time.Duration(r.Ms*1e6)).UnixNano())
	hs := map[string]map[string]*hist{}
	cnt := map[string]map[string]*hist{}
	rec := func(m map[string]map[string]*hist, metric string, v float64, at ...kv) {
		k := fmt.Sprint(at)
		if m[metric] == nil {
			m[metric] = map[string]*hist{}
		}
		h := m[metric][k]
		if h == nil {
			h = &hist{attrs: at, min: math.Inf(1), buckets: make([]uint64, len(bounds)+1)}
			m[metric][k] = h
		}
		h.n++
		h.sum += v
		h.min, h.max = min(h.min, v), max(h.max, v)
		h.buckets[sort.SearchFloat64s(bounds, v)]++
	}
	visit := func(s *engine.Step) {
		if s.Checks > 0 {
			rec(cnt, "soyyo.checks", float64(s.Checks))
		}
		if s.SpanID != "" && s.Status != engine.Skipped {
			rec(hs, "soyyo.step.duration", s.Ms/1000, kv{"soyyo.step.key", s.Key}, kv{"soyyo.step.action", s.Action}, kv{"status", string(s.Status)})
			if s.Attempts > 1 {
				rec(cnt, "soyyo.step.retries", float64(s.Attempts-1), kv{"soyyo.step.key", s.Key})
			}
		}
	}
	for _, su := range r.Suites {
		engine.Walk(su.Setup, visit)
		engine.Walk(su.Teardown, visit)
		for _, s := range su.Scenarios {
			rec(cnt, "soyyo.scenarios", 1, kv{"test.suite.name", su.Name}, kv{"status", string(s.Status)})
			if s.Status != engine.Skipped {
				rec(hs, "soyyo.scenario.duration", s.Ms/1000, kv{"test.suite.name", su.Name}, kv{"test.case.name", s.Group}, kv{"status", string(s.Status)})
			}
			engine.Walk(s.Steps, visit)
		}
	}
	var p pb
	p.msg(1, func(rm *pb) {
		rm.msg(1, o.resource(r))
		rm.msg(2, func(sm *pb) {
			sm.msg(1, scope(r))
			for name, pts := range hs {
				sm.msg(2, func(m *pb) {
					m.str(1, name)
					m.str(3, "s")
					m.msg(9, func(h *pb) {
						for _, x := range pts {
							h.msg(1, func(d *pb) {
								d.fixed(2, start)
								d.fixed(3, end)
								d.fixed(4, x.n)
								d.double(5, x.sum)
								var bc, eb []byte
								for _, b := range x.buckets {
									bc = binary.LittleEndian.AppendUint64(bc, b)
								}
								for _, b := range bounds {
									eb = binary.LittleEndian.AppendUint64(eb, math.Float64bits(b))
								}
								d.bytes(6, bc)
								d.bytes(7, eb)
								d.attrs(9, x.attrs...)
								d.double(11, x.min)
								d.double(12, x.max)
							})
						}
						h.varint(2, 2)
					})
				})
			}
			for name, pts := range cnt {
				sm.msg(2, func(m *pb) {
					m.str(1, name)
					m.str(3, "1")
					m.msg(7, func(s *pb) {
						for _, x := range pts {
							s.msg(1, func(d *pb) {
								d.fixed(2, start)
								d.fixed(3, end)
								d.fixed(6, uint64(int64(x.sum)))
								d.attrs(7, x.attrs...)
							})
						}
						s.varint(2, 2)
						s.varint(3, 1)
					})
				})
			}
		})
	})
	return p.b
}
