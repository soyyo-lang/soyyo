package report

import (
	"encoding/json"
	"encoding/xml"
	"fmt"
	"io"
	"os"
	"strings"
	"time"

	"soyyo/internal/engine"
)

type Console struct {
	W       io.Writer
	Color   bool
	Verbose bool
	Quiet   bool
}

func (c *Console) p(code, s string) string {
	if !c.Color {
		return s
	}
	return "\x1b[" + code + "m" + s + "\x1b[0m"
}

func Dur(ms float64) string {
	switch {
	case ms < 1:
		return fmt.Sprintf("%.2fms", ms)
	case ms < 100:
		return fmt.Sprintf("%.1fms", ms)
	case ms < 1000:
		return fmt.Sprintf("%.0fms", ms)
	case ms < 60000:
		return fmt.Sprintf("%.2fs", ms/1000)
	}
	return time.Duration(ms * 1e6).Round(time.Second).String()
}

// Done imprime um cenário assim que ele termina. Iterações só aparecem se falharem.
func (c *Console) Done(su *engine.Suite, s *engine.Scenario) {
	if c.Quiet && !s.Failed() || s.Iteration > 0 && !s.Failed() && !c.Verbose {
		return
	}
	name := su.Name + " › " + s.Name
	if s.Iteration > 0 {
		name += fmt.Sprintf(" #%d", s.Iteration)
	}
	switch {
	case s.Failed():
		fmt.Fprintf(c.W, "%s %s %s\n", c.p("31;1", "✗"), c.p("1", name), c.p("2", Dur(s.Ms)))
		c.fails(s.Steps, "    ")
		if s.TraceID != "" {
			fmt.Fprintf(c.W, "    %s\n", c.p("2", "trace "+s.TraceID))
		}
	case s.Status == engine.Skipped:
		fmt.Fprintf(c.W, "%s %s %s\n", c.p("33", "○"), name, c.p("2", s.Reason))
	default:
		fmt.Fprintf(c.W, "%s %s %s\n", c.p("32", "✓"), name, c.p("2", Dur(s.Ms)))
	}
	if c.Verbose {
		c.steps(s.Steps, "    ")
	} else {
		engine.Walk(s.Steps, func(x *engine.Step) {
			if x.Action == "log" && x.Status == engine.Passed {
				fmt.Fprintf(c.W, "    %s %s\n", c.p("36", "log"), x.Name)
			}
		})
	}
}

func (c *Console) steps(l []*engine.Step, ind string) {
	for _, s := range l {
		m := map[engine.Status]string{engine.Passed: c.p("32", "✓"), engine.Skipped: c.p("33", "○")}[s.Status]
		if m == "" {
			m = c.p("31", "✗")
		}
		x := ""
		if s.Attempts > 1 {
			x = fmt.Sprintf(" %d tentativas", s.Attempts)
		}
		if s.Phase != "" {
			x += " [" + s.Phase + "]"
		}
		if s.Ms > 0 {
			x = " " + Dur(s.Ms) + x
		}
		fmt.Fprintf(c.W, "%s%s %s %s%s\n", ind, m, c.p("2", s.Action), s.Name, c.p("2", x))
		c.steps(s.Steps, ind+"  ")
	}
}

func (c *Console) fails(l []*engine.Step, ind string) { c.failsIn(l, ind, nil) }

func (c *Console) failsIn(l []*engine.Step, ind string, callers []*engine.Step) {
	for _, s := range l {
		c.failsIn(s.Steps, ind, append(callers[:len(callers):len(callers)], s))
		if len(s.Failures) == 0 {
			continue
		}
		fmt.Fprintf(c.W, "%s%s  %s\n", ind, c.p("1", s.Action+" "+s.Name), c.p("2", fmt.Sprintf("%s:%d", s.File, s.Line)))
		for i := len(callers) - 1; i >= 0; i-- {
			fmt.Fprintf(c.W, "%s  %s\n", ind, c.p("2", fmt.Sprintf("chamado por %s em %s:%d", callers[i].Action, callers[i].File, callers[i].Line)))
		}
		for _, f := range s.Failures {
			if f.Message != "" {
				fmt.Fprintf(c.W, "%s  %s\n", ind, c.p("31", f.Message))
			}
			if f.Expected != "" || f.Actual != "" {
				fmt.Fprintf(c.W, "%s  %s  %s\n%s    esperado  %s\n%s    obtido    %s\n", ind, f.Path, c.p("2", fmt.Sprintf("linha %d", f.Line)), ind, c.p("32", f.Expected), ind, c.p("31", f.Actual))
			}
		}
		if s.Request != "" {
			c.block(ind+"  ", "→", s.Request, 12)
		}
		if s.Response != "" {
			c.block(ind+"  ", "←", s.Response, 16)
		}
	}
}

func (c *Console) block(ind, mark, s string, max int) {
	lines := strings.Split(strings.TrimRight(s, "\n"), "\n")
	extra := 0
	if len(lines) > max {
		extra = len(lines) - max
		lines = lines[:max]
	}
	for i, l := range lines {
		m := mark
		if i > 0 {
			m = " "
		}
		fmt.Fprintf(c.W, "%s%s\n", ind, c.p("2", m+" "+l))
	}
	if extra > 0 {
		fmt.Fprintf(c.W, "%s%s\n", ind, c.p("2", fmt.Sprintf("  … mais %d linhas no relatório", extra)))
	}
}

func (c *Console) Summary(r *engine.Result) {
	for _, su := range r.Suites {
		if su.Error != "" {
			fmt.Fprintf(c.W, "%s %s\n    %s\n", c.p("31;1", "✗"), c.p("1", "suite "+su.Name), c.p("31", su.Error))
			c.fails(su.Setup, "    ")
			c.fails(su.Teardown, "    ")
		}
		for _, p := range su.Perf {
			m := c.p("32", "✓")
			if len(p.Failures) > 0 {
				m = c.p("31;1", "✗")
			}
			s := p.Stats
			fmt.Fprintf(c.W, "%s %s %s\n", m, su.Name+" › "+p.Group+" [perf]", c.p("2", fmt.Sprintf("%d execuções  p50 %s  p95 %s  p99 %s  erros %.1f%%", s.Count, Dur(s.P50), Dur(s.P95), Dur(s.P99), s.ErrorRate*100)))
			for _, f := range p.Failures {
				fmt.Fprintf(c.W, "    %s\n", c.p("31", failText(f)))
			}
		}
	}
	if n := len(r.StepStats); n > 0 && !c.Quiet {
		fmt.Fprintf(c.W, "\n%s\n", c.p("1", "Passos mais lentos (p95)"))
		for _, s := range r.StepStats[:min(5, n)] {
			fmt.Fprintf(c.W, "  %9s  %s %s\n", Dur(s.P95), s.Key, c.p("2", fmt.Sprintf("×%d", s.Count)))
		}
	}
	if len(r.Regressions) > 0 {
		fmt.Fprintf(c.W, "\n%s\n", c.p("1", "Mudança em relação ao baseline"))
		for _, x := range r.Regressions {
			col := "33"
			if x.Limit {
				col = "31;1"
			} else if x.Pct < 0 {
				col = "32"
			}
			fmt.Fprintf(c.W, "  %s  %s  %s\n", c.p(col, fmt.Sprintf("%+6.0f%%", x.Pct*100)), x.Key, c.p("2", fmt.Sprintf("%s %s → %s", x.Metric, Dur(x.Before), Dur(x.After))))
		}
	}
	for _, f := range r.Flaky {
		fmt.Fprintf(c.W, "%s instável: %s\n", c.p("33", "!"), f)
	}
	t := r.Totals
	pl := func(n int, one, many string) string {
		if n == 1 {
			return "1 " + one
		}
		return fmt.Sprintf("%d %s", n, many)
	}
	parts := []string{pl(t.Passed, "passou", "passaram")}
	if t.Failed > 0 {
		parts = append(parts, c.p("31;1", pl(t.Failed, "falhou", "falharam")))
	}
	if t.Errored > 0 {
		parts = append(parts, c.p("31;1", fmt.Sprintf("%d com erro", t.Errored)))
	}
	if t.Skipped > 0 {
		parts = append(parts, pl(t.Skipped, "pulado", "pulados"))
	}
	st := c.p("32;1", "PASSOU")
	if r.Status != engine.Passed {
		st = c.p("31;1", "FALHOU")
	}
	fmt.Fprintf(c.W, "\n%s  %s  %s\n", st, strings.Join(parts, ", "),
		c.p("2", fmt.Sprintf("%d passos, %d verificações em %s (paralelismo %d, ganho %.1fx)", t.Steps, t.Checks, Dur(r.Ms), r.Parallel, t.Speedup)))
	if r.Status == engine.Passed && t.Passed > 0 {
		fmt.Fprintln(c.W, c.p("32", "La garantía soy yo."))
	}
}

type Fail struct {
	Suite    string           `json:"suite"`
	Scenario string           `json:"scenario,omitempty"`
	Step     string           `json:"step,omitempty"`
	Failures []engine.Failure `json:"failures"`
	Request  string           `json:"request,omitempty"`
	Response string           `json:"response,omitempty"`
	TraceID  string           `json:"trace_id,omitempty"`
}

// Brief é a saída curta para IA e scripts: totais e só o que falhou.
func Brief(r *engine.Result) map[string]any {
	out := []Fail{}
	add := func(su, sc, tr string, l []*engine.Step) {
		engine.Walk(l, func(s *engine.Step) {
			if len(s.Failures) > 0 {
				out = append(out, Fail{su, sc, s.Action + " " + s.Name, s.Failures, s.Request, s.Response, tr})
			}
		})
	}
	for _, su := range r.Suites {
		if su.Error != "" {
			out = append(out, Fail{Suite: su.Name, Failures: []engine.Failure{{Kind: "error", Message: su.Error, File: su.File}}})
		}
		add(su.Name, "", su.TraceID, su.Setup)
		add(su.Name, "", su.TraceID, su.Teardown)
		for _, s := range su.Scenarios {
			n := s.Name
			if s.Iteration > 0 {
				n += fmt.Sprintf(" #%d", s.Iteration)
			}
			add(su.Name, n, s.TraceID, s.Steps)
		}
		for _, p := range su.Perf {
			if len(p.Failures) > 0 {
				out = append(out, Fail{Suite: su.Name, Scenario: p.Group, Step: "perf", Failures: p.Failures})
			}
		}
	}
	return map[string]any{"status": r.Status, "duration_ms": r.Ms, "totals": r.Totals, "failures": out, "flaky": r.Flaky, "baseline_changes": r.Regressions}
}

func WriteJSON(w io.Writer, v any) error {
	e := json.NewEncoder(w)
	e.SetEscapeHTML(false)
	e.SetIndent("", "  ")
	return e.Encode(v)
}

func ReadJSON(path string) (*engine.Result, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var r engine.Result
	if err := json.Unmarshal(b, &r); err != nil {
		return nil, fmt.Errorf("%s não é um relatório JSON do soyyo: %w", path, err)
	}
	if r.RunID == "" {
		return nil, fmt.Errorf("%s não é um relatório JSON do soyyo (gere com --report json=arquivo)", path)
	}
	return &r, nil
}

type jFail struct {
	Message string `xml:"message,attr"`
	Text    string `xml:",chardata"`
}
type jCase struct {
	Name    string    `xml:"name,attr"`
	Class   string    `xml:"classname,attr"`
	File    string    `xml:"file,attr"`
	Line    int       `xml:"line,attr"`
	Time    string    `xml:"time,attr"`
	Failure *jFail    `xml:"failure,omitempty"`
	Error   *jFail    `xml:"error,omitempty"`
	Skipped *struct{} `xml:"skipped,omitempty"`
}
type jSuite struct {
	Name     string  `xml:"name,attr"`
	Tests    int     `xml:"tests,attr"`
	Failures int     `xml:"failures,attr"`
	Errors   int     `xml:"errors,attr"`
	Skipped  int     `xml:"skipped,attr"`
	Time     string  `xml:"time,attr"`
	Stamp    string  `xml:"timestamp,attr"`
	Cases    []jCase `xml:"testcase"`
}

func JUnit(w io.Writer, r *engine.Result) error {
	type root struct {
		XMLName xml.Name `xml:"testsuites"`
		Name    string   `xml:"name,attr"`
		Time    string   `xml:"time,attr"`
		Suites  []jSuite `xml:"testsuite"`
	}
	sec := func(ms float64) string { return fmt.Sprintf("%.3f", ms/1000) }
	doc := root{Name: "soyyo", Time: sec(r.Ms)}
	for _, su := range r.Suites {
		js := jSuite{Name: su.Name, Time: sec(su.Ms), Stamp: su.Start.Format("2006-01-02T15:04:05")}
		put := func(c jCase) {
			js.Tests++
			if c.Failure != nil {
				js.Failures++
			}
			if c.Error != nil {
				js.Errors++
			}
			if c.Skipped != nil {
				js.Skipped++
			}
			js.Cases = append(js.Cases, c)
		}
		text := func(l []*engine.Step) *jFail {
			var first string
			var b strings.Builder
			(&Console{W: &b}).fails(l, "")
			engine.Walk(l, func(s *engine.Step) {
				if first == "" && len(s.Failures) > 0 {
					first = s.Name + ": " + failText(s.Failures[0])
				}
			})
			return &jFail{first, b.String()}
		}
		if su.Error != "" {
			f := text(append(append([]*engine.Step{}, su.Setup...), su.Teardown...))
			f.Message = su.Error
			put(jCase{Name: "(suite)", Class: su.Name, File: su.File, Time: "0", Error: f})
		}
		for _, s := range su.Scenarios {
			c := jCase{Name: s.Name, Class: su.Name, File: s.File, Line: s.Line, Time: sec(s.Ms)}
			if s.Iteration > 0 {
				c.Name += fmt.Sprintf(" #%d", s.Iteration)
			}
			switch s.Status {
			case engine.Failed:
				c.Failure = text(s.Steps)
			case engine.Errored:
				c.Error = text(s.Steps)
			case engine.Skipped:
				c.Skipped = &struct{}{}
			}
			put(c)
		}
		for _, p := range su.Perf {
			c := jCase{Name: p.Group + " [perf]", Class: su.Name, File: su.File, Time: "0"}
			if len(p.Failures) > 0 {
				c.Failure = &jFail{failText(p.Failures[0]), ""}
			}
			put(c)
		}
		doc.Suites = append(doc.Suites, js)
	}
	io.WriteString(w, xml.Header)
	e := xml.NewEncoder(w)
	e.Indent("", "  ")
	return e.Encode(doc)
}
