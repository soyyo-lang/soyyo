package report

import (
	"bytes"
	"strings"
	"testing"

	"github.com/soyyo-lang/soyyo/internal/engine"
)

func TestShort(t *testing.T) {
	for in, want := range map[string]string{
		"refuses an order without ${field} › POST */orders": "refuses an order without <field> › POST */orders",
		"${a} x ${b.c}": "<a> x <c>", `a ${f({ x: "}" })} b`: "a <…> b", "a $5 {b}": "a $5 {b}", "a ${b": "a ${b", "": "",
	} {
		if got := Short(in); got != want {
			t.Errorf("%q: deu %q, e devia ser %q", in, got, want)
		}
	}
}

// O resumo mostra <campo>, e o relatório guarda o nome inteiro.
func TestShortOnlyOnScreen(t *testing.T) {
	r := &engine.Result{Status: engine.Passed, StepStats: []engine.Stat{{Key: "without ${field} › POST */orders", Count: 2, P95: 3}}, Regressions: []engine.Regression{{Key: "sem ${x}", Metric: "p50"}}, Flaky: []string{"a › ${y}"}}
	var b bytes.Buffer
	(&Console{W: &b}).Summary(r)
	if s := b.String(); strings.Contains(s, "${") || !strings.Contains(s, "without <field> › POST */orders") || !strings.Contains(s, "sem <x>") || !strings.Contains(s, "a › <y>") {
		t.Error(s)
	}
	b.Reset()
	key := "${c.n} x ${c.item} › POST */orders"
	step := func(ms float64) []*engine.Step { return []*engine.Step{{Key: key, Name: "POST /orders", Ms: ms}} }
	r.StepStats, r.Suites = []engine.Stat{{Key: key, Count: 2, P95: 3}, {Key: "login › enter", Count: 5, P95: 2}, {Key: "a › b", Count: 1, P95: 1}},
		[]*engine.Suite{{Scenarios: []*engine.Scenario{{Name: "1 x pen", Steps: step(1)}, {Name: "3 x book", Steps: step(3)}}}}
	(&Console{W: &b}).Summary(r)
	for _, want := range []string{"3.0ms  3 x book › POST */orders  slowest of 2\n", "2.0ms  login › enter  ×5\n", "1.0ms  a › b\n"} {
		if !strings.Contains(b.String(), want) {
			t.Errorf("faltou %q em\n%s", want, b.String())
		}
	}
	b.Reset()
	WriteJSON(&b, r)
	if !strings.Contains(b.String(), key) {
		t.Error("o relatório precisa do nome inteiro")
	}
}
