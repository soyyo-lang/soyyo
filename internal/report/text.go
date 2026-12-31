package report

import (
	"encoding/json"
	"encoding/xml"
	"fmt"
	"io"
	"os"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/soyyo-lang/soyyo/internal/engine"
	"github.com/soyyo-lang/soyyo/internal/i18n"
)

type Console struct {
	W       io.Writer
	Color   bool
	Verbose bool
	Quiet   bool
}

// As cores precisam ser legíveis em fundo claro e escuro. Ciano, verde e amarelo somem em muitos temas claros: servem para
// um símbolo ou uma palavra, e não para um texto que a pessoa vai ler. O apagado (2) fica para o que dá para pular.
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
	name, suite := s.Name, c.p("2", su.Name+" ›")
	if s.Iteration > 0 {
		name += fmt.Sprintf(" #%d", s.Iteration)
	}
	switch {
	case s.Failed():
		fmt.Fprintf(c.W, "%s %s %s %s\n", c.p("31;1", "✗"), suite, c.p("1", name), c.p("2", Dur(s.Ms)))
		c.fails(s.Steps, "    ")
		if s.TraceID != "" {
			fmt.Fprintf(c.W, "    %s\n", c.p("2", "trace "+s.TraceID))
		}
		c.rerun(s.Rerun, "    ")
	case s.Status == engine.Skipped:
		fmt.Fprintf(c.W, "%s %s %s %s\n", c.p("33", "○"), suite, name, c.p("2", s.Reason))
	default:
		fmt.Fprintf(c.W, "%s %s %s %s\n", c.p("32", "✓"), suite, name, c.p("2", Dur(s.Ms)))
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

// rerun mostra como repetir uma falha que dependeu de dados sorteados.
func (c *Console) rerun(cmd, ind string) {
	if cmd != "" {
		before, after, _ := strings.Cut(i18n.T("run.rerun", "cmd", "\x00"), "\x00")
		fmt.Fprintf(c.W, "%s%s%s%s\n", ind, c.p("36", before), cmd, after)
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
			x = " " + i18n.N("attempts", s.Attempts)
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
			fmt.Fprintf(c.W, "%s  %s\n", ind, c.p("2", i18n.T("run.called_by", "action", callers[i].Action, "at", fmt.Sprintf("%s:%d", callers[i].File, callers[i].Line))))
		}
		for _, f := range s.Failures {
			c.fail(f, s.File, ind+"  ")
		}
		if s.Request != "" {
			c.block(ind+"  ", "→", s.Request, 12)
		}
		if s.Response != "" {
			c.block(ind+"  ", "←", s.Response, 16)
		}
	}
}

// fail mostra uma falha: o que houve, os dois valores alinhados e o que fazer.
func (c *Console) fail(f engine.Failure, file, ind string) {
	put := func(label, text, mark, color string, w int) {
		pad := strings.Repeat(" ", max(0, w-utf8.RuneCountInString(label)))
		for i, l := range strings.Split(text, "\n") {
			if i > 0 {
				label, pad = "", strings.Repeat(" ", w)
			}
			if label != "" && mark != "" {
				label = strings.Repeat(" ", len(label)-len(strings.TrimLeft(label, " "))) + c.p(mark, strings.TrimLeft(label, " "))
			}
			if color != "" {
				l = c.p(color, l)
			}
			fmt.Fprintf(c.W, "%s%s%s  %s\n", ind, label, pad, l)
		}
	}
	if f.Message != "" {
		for _, l := range strings.Split(f.Message, "\n") {
			fmt.Fprintf(c.W, "%s%s\n", ind, c.p("31", l))
		}
	}
	exp, act, hint := "  "+i18n.T("run.expected"), "  "+i18n.T("run.actual"), "  "+i18n.T("hint")
	w := max(utf8.RuneCountInString(exp), utf8.RuneCountInString(act), utf8.RuneCountInString(hint))
	if f.Expected != "" || f.Actual != "" {
		at := i18n.T("run.line", "line", f.Line)
		if f.File != "" && f.File != file { // a forma veio de outro arquivo, como um esquema
			at = fmt.Sprintf("%s:%d", f.File, f.Line)
		}
		fmt.Fprintf(c.W, "%s%s\n", ind, strings.TrimLeft(f.Path+"  "+c.p("2", at), " "))
		put(exp, f.Expected, "", "32", w)
		put(act, f.Actual, "", "31", w)
	}
	if f.Hint != "" {
		put(hint, f.Hint, "36", "", w)
	}
}

func (c *Console) block(ind, mark, s string, max int) {
	lines := strings.Split(strings.TrimRight(s, "\n"), "\n")
	extra := 0
	if len(lines) > max {
		extra = len(lines) - max
		lines = lines[:max]
	}
	head := slices.Index(lines, "") // os cabeçalhos do HTTP vão até a linha vazia
	for i, l := range lines {
		m := " "
		if i == 0 {
			m = c.p("1", mark)
		} else if i < head {
			l = c.p("2", l)
		}
		fmt.Fprintf(c.W, "%s%s\n", ind, strings.TrimRight(m+" "+l, " "))
	}
	if extra > 0 {
		fmt.Fprintf(c.W, "%s%s\n", ind, c.p("2", "  "+i18n.T("run.more_lines", "n", extra)))
	}
}

func (c *Console) Summary(r *engine.Result) {
	for _, su := range r.Suites {
		if su.Error != "" {
			fmt.Fprintf(c.W, "%s %s\n    %s\n", c.p("31;1", "✗"), c.p("1", "suite "+su.Name), c.p("31", su.Error))
			if su.Hint != "" {
				fmt.Fprintf(c.W, "    %s  %s\n", i18n.T("hint"), c.p("36", su.Hint))
			}
			c.fails(su.Setup, "    ")
			c.fails(su.Teardown, "    ")
			c.rerun(su.Rerun, "    ")
		}
		for _, p := range su.Perf {
			m := c.p("32", "✓")
			if len(p.Failures) > 0 {
				m = c.p("31;1", "✗")
			}
			s := p.Stats
			fmt.Fprintf(c.W, "%s %s %s\n", m, su.Name+" › "+Short(p.Group)+" [perf]", c.p("2", i18n.T("run.perf_line", "n", s.Count, "p50", Dur(s.P50), "p95", Dur(s.P95), "p99", Dur(s.P99), "errors", fmt.Sprintf("%.1f%%", s.ErrorRate*100))))
			for _, f := range p.Failures {
				c.fail(f, f.File, "    ")
			}
		}
	}
	if n := len(r.StepStats); n > 0 && !c.Quiet {
		fmt.Fprintf(c.W, "\n%s\n", c.p("1", i18n.T("run.slowest")))
		top := r.StepStats[:min(5, n)]
		names := slowest(r, top, func(s string) string { return c.p("1;35", s) })
		for _, s := range top {
			name, note := names[s.Key], ""
			if name == "" {
				name = Short(s.Key)
			}
			if s.Count > 1 {
				note = "  " + fmt.Sprintf("×%d", s.Count)
				if strings.Contains(s.Key, "${") {
					note = "  " + i18n.T("run.slowest_of", "n", s.Count)
				}
				note = c.p("2", note)
			}
			fmt.Fprintf(c.W, "  %9s  %s%s\n", Dur(s.P95), name, note)
		}
	}
	if len(r.Regressions) > 0 {
		fmt.Fprintf(c.W, "\n%s\n", c.p("1", i18n.T("run.baseline")))
		for _, x := range r.Regressions {
			col := "33"
			if x.Limit {
				col = "31;1"
			} else if x.Pct < 0 {
				col = "32"
			}
			fmt.Fprintf(c.W, "  %s  %s  %s\n", c.p(col, fmt.Sprintf("%+6.0f%%", x.Pct*100)), Short(x.Key), c.p("2", fmt.Sprintf("%s %s → %s", x.Metric, Dur(x.Before), Dur(x.After))))
		}
	}
	for _, f := range r.Flaky {
		fmt.Fprintf(c.W, "%s %s\n", c.p("33", "!"), i18n.T("run.flaky", "name", Short(f)))
	}
	t := r.Totals
	parts := []string{i18n.N("run.n_passed", t.Passed)}
	if t.Failed > 0 {
		parts = append(parts, c.p("31;1", i18n.N("run.n_failed", t.Failed)))
	}
	if t.Errored > 0 {
		parts = append(parts, c.p("31;1", i18n.N("run.n_errored", t.Errored)))
	}
	if t.Skipped > 0 {
		parts = append(parts, i18n.N("run.n_skipped", t.Skipped))
	}
	st := c.p("32;1", i18n.T("run.passed"))
	if r.Status != engine.Passed {
		st = c.p("31;1", i18n.T("run.failed"))
	}
	fmt.Fprintf(c.W, "\n%s  %s  %s\n", st, strings.Join(parts, ", "),
		c.p("2", i18n.T("run.totals", "steps", t.Steps, "checks", t.Checks, "time", Dur(r.Ms), "parallel", r.Parallel, "speedup", fmt.Sprintf("%.1f", t.Speedup))))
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
	Rerun    string           `json:"rerun,omitempty"`
}

// Brief é a saída curta para IA e scripts: totais e só o que falhou.
func Brief(r *engine.Result) map[string]any {
	out := []Fail{}
	add := func(su, sc, tr, again string, l []*engine.Step) {
		engine.Walk(l, func(s *engine.Step) {
			if len(s.Failures) > 0 {
				out = append(out, Fail{su, sc, s.Action + " " + s.Name, s.Failures, s.Request, s.Response, tr, again})
			}
		})
	}
	for _, su := range r.Suites {
		if su.Error != "" {
			out = append(out, Fail{Suite: su.Name, Failures: []engine.Failure{{Kind: "error", Code: su.Code, Message: su.Error, Hint: su.Hint, File: su.File}}})
		}
		add(su.Name, "", su.TraceID, su.Rerun, su.Setup)
		add(su.Name, "", su.TraceID, su.Rerun, su.Teardown)
		for _, s := range su.Scenarios {
			n := s.Name
			if s.Iteration > 0 {
				n += fmt.Sprintf(" #%d", s.Iteration)
			}
			add(su.Name, n, s.TraceID, s.Rerun, s.Steps)
		}
		for _, p := range su.Perf {
			if len(p.Failures) > 0 {
				out = append(out, Fail{Suite: su.Name, Scenario: p.Group, Step: "perf", Failures: p.Failures})
			}
		}
	}
	return map[string]any{"status": r.Status, "seed": r.Seed, "duration_ms": r.Ms, "totals": r.Totals, "failures": out, "flaky": r.Flaky, "baseline_changes": r.Regressions}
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
		return nil, i18n.E("cli.read_file", "path", path, "err", err)
	}
	var r engine.Result
	if err := json.Unmarshal(b, &r); err != nil {
		return nil, i18n.E("report.not_ours", "path", path)
	}
	if r.RunID == "" {
		return nil, i18n.E("report.not_ours", "path", path)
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
		text := func(l []*engine.Step, again string) *jFail {
			var first string
			var b strings.Builder
			(&Console{W: &b}).fails(l, "")
			(&Console{W: &b}).rerun(again, "")
			engine.Walk(l, func(s *engine.Step) {
				if first == "" && len(s.Failures) > 0 {
					first = s.Name + ": " + failText(s.Failures[0])
				}
			})
			return &jFail{first, b.String()}
		}
		if su.Error != "" {
			f := text(append(append([]*engine.Step{}, su.Setup...), su.Teardown...), su.Rerun)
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
				c.Failure = text(s.Steps, s.Rerun)
			case engine.Errored:
				c.Error = text(s.Steps, s.Rerun)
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
