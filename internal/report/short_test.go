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
	WriteJSON(&b, r)
	if !strings.Contains(b.String(), "without ${field}") {
		t.Error("o relatório precisa do nome inteiro")
	}
}
