// Soyyo: testes de integração legíveis, em um binário só.
package main

import (
	"context"
	_ "embed"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/signal"
	"path/filepath"
	"regexp"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/soyyo-lang/soyyo/internal/engine"
	"github.com/soyyo-lang/soyyo/internal/i18n"
	"github.com/soyyo-lang/soyyo/internal/lang"
	"github.com/soyyo-lang/soyyo/internal/lsp"
	"github.com/soyyo-lang/soyyo/internal/report"
)

type multi []string

func (m *multi) String() string     { return strings.Join(*m, ",") }
func (m *multi) Set(s string) error { *m = append(*m, s); return nil }

type pct float64

func (p *pct) String() string { return strconv.FormatFloat(float64(*p), 'g', -1, 64) }
func (p *pct) Set(s string) error {
	f, err := strconv.ParseFloat(strings.TrimSuffix(s, "%"), 64)
	if err != nil || f <= 0 {
		return i18n.E("cli.percent", "value", s)
	}
	*p = pct(f / 100)
	return nil
}

// pickLang tira --lang dos argumentos, em qualquer posição, e escolhe o idioma: a opção vence
// SOYYO_LANG, que vence o padrão, inglês. LANG do sistema não conta, para a saída ser igual em todo lugar.
func pickLang(args []string) (rest []string, chosen bool, err error) {
	want := os.Getenv("SOYYO_LANG")
	for i := 0; i < len(args); i++ {
		a := strings.Replace(args[i], "--", "-", 1)
		if v, ok := strings.CutPrefix(a, "-lang="); ok {
			want = v
		} else if a == "-lang" {
			if i+1 == len(args) {
				return nil, false, i18n.E("cli.flag_needs_value", "flag", "--lang")
			}
			i++
			want = args[i]
		} else {
			rest = append(rest, args[i])
		}
	}
	if want == "" {
		return rest, false, nil
	}
	return rest, true, i18n.Set(want)
}

func main() {
	args, chosen, err := pickLang(os.Args[1:])
	if err != nil {
		os.Exit(die(err))
	}
	if len(args) == 0 {
		usage()
		os.Exit(2)
	}
	cmd, args := args[0], args[1:]
	run := map[string]func([]string) int{"run": cmdRun, "check": cmdCheck, "fmt": cmdFmt, "list": cmdList, "init": cmdInit, "docs": cmdDocs, "report": cmdReport, "compare": cmdCompare, "mcp": cmdMCP,
		"lsp": func([]string) int { return lsp.Serve(os.Stdin, os.Stdout, engine.Registry, engine.Version, chosen) }}[cmd]
	switch {
	case run != nil:
		os.Exit(run(args))
	case cmd == "version" || cmd == "--version":
		fmt.Printf("soyyo %s %s/%s\n", engine.Version, runtime.GOOS, runtime.GOARCH)
	case cmd == "help" || cmd == "-h" || cmd == "--help":
		usage()
	default:
		names := []string{"run", "check", "fmt", "list", "init", "docs", "report", "compare", "lsp", "mcp", "version", "help"}
		os.Exit(die(i18n.E("cli.unknown_command", "name", cmd).WithHint(near(cmd, names))))
	}
}

// art é a vagem do logo: três grãos, três testes que passam. Só a ajuda a mostra, e só em um terminal:
// run, check e tudo que um script lê ficam sem enfeite.
//
//go:embed docs/logo/cli.txt
var art string

func usage() {
	if isTerminal(os.Stdout) {
		fmt.Printf(strings.ReplaceAll(art, "✓", paint(os.Stdout, "32;1", "✓")), engine.Version)
	}
	fmt.Print(i18n.Asset("usage.txt"))
}

func near(name string, opts []string) string {
	if n := lang.Nearest(name, opts); n != "" {
		return i18n.T("did_you_mean", "name", n)
	}
	return ""
}

func errColor(code, s string) string { return paint(os.Stderr, code, s) }

// tell escreve um aviso ou erro que não pertence a um arquivo .soyyo.
func tell(kind string, err error) {
	color := "31;1"
	if kind == "warning" {
		color = "33"
	}
	fmt.Fprintf(os.Stderr, "%s: %v\n", errColor(color, i18n.T(kind)), err)
	var x *i18n.Error
	if errors.As(err, &x) && x.Hint != "" {
		fmt.Fprintf(os.Stderr, "  %s: %s\n", errColor("36", i18n.T("hint")), x.Hint)
	}
}

func die(err error) int { tell("error", err); return 2 }

// flagError troca as mensagens do pacote flag, que são só em inglês e pouco ajudam.
func flagError(f *flag.FlagSet, err error) error {
	var known *i18n.Error
	if errors.As(err, &known) {
		return known
	}
	m := err.Error()
	name := func(s string) string {
		if len(s) > 1 {
			return "--" + s
		}
		return "-" + s
	}
	if n, ok := strings.CutPrefix(m, "flag provided but not defined: -"); ok {
		var opts []string
		f.VisitAll(func(x *flag.Flag) { opts = append(opts, x.Name) })
		e := i18n.E("cli.unknown_flag", "flag", name(n))
		if c := lang.Nearest(n, opts); c != "" {
			e.Hint = i18n.T("did_you_mean", "name", name(c))
		}
		return e
	}
	if n, ok := strings.CutPrefix(m, "flag needs an argument: -"); ok {
		return i18n.E("cli.flag_needs_value", "flag", name(n))
	}
	if x := badValueRE.FindStringSubmatch(m); x != nil {
		if x[2] == "max-regression" {
			return i18n.E("cli.percent", "value", x[1])
		}
		return i18n.E("cli.flag_bad_value", "value", x[1], "flag", name(x[2]))
	}
	return err
}

var badValueRE = regexp.MustCompile(`^invalid (?:boolean )?value "(.*)" for (?:flag )?-([\w-]+)`)

// parse aceita opções antes e depois dos caminhos. Em erro, já explicou o que houve.
func parse(f *flag.FlagSet, args []string) ([]string, error) {
	f.SetOutput(io.Discard)
	var pos []string
	for {
		if err := f.Parse(args); err != nil {
			if errors.Is(err, flag.ErrHelp) {
				usage()
				os.Exit(0)
			}
			die(flagError(f, err))
			return nil, err
		}
		if f.NArg() == 0 {
			return pos, nil
		}
		pos = append(pos, f.Arg(0))
		args = f.Args()[1:]
	}
}

func find(paths []string) ([]string, error) {
	if len(paths) == 0 {
		paths = []string{"."}
	}
	seen := map[string]bool{}
	var out []string
	add := func(p string) {
		if a, _ := filepath.Abs(p); !seen[a] {
			seen[a] = true
			out = append(out, p)
		}
	}
	for _, p := range paths {
		st, err := os.Stat(p)
		if err != nil {
			return nil, i18n.E("cli.path_not_found", "path", p)
		}
		if !st.IsDir() {
			add(p)
			continue
		}
		err = filepath.WalkDir(p, func(q string, d fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if d.IsDir() && q != p && (strings.HasPrefix(d.Name(), ".") || strings.HasPrefix(d.Name(), "_") || d.Name() == "node_modules" || d.Name() == "vendor") {
				return filepath.SkipDir
			}
			if !d.IsDir() && strings.HasSuffix(q, ".soyyo") {
				add(q)
			}
			return nil
		})
		if err != nil {
			return nil, err
		}
	}
	if len(out) == 0 {
		return nil, i18n.E("cli.no_files")
	}
	return out, nil
}

func diags(err error) []lang.Problem {
	var all lang.Diags
	if errors.As(err, &all) {
		o := make([]lang.Problem, len(all))
		for i, d := range all {
			o[i] = lang.Problem{Diag: d, Severity: "error"}
		}
		return o
	}
	var d *lang.Diag
	if !errors.As(err, &d) {
		d = &lang.Diag{Msg: err.Error()}
		var x *i18n.Error
		if errors.As(err, &x) {
			d.Code, d.Hint = x.Code, x.Hint
		}
	}
	return []lang.Problem{{Diag: d, Severity: "error"}}
}

// load lê e verifica tudo, sem repetir problemas de módulos importados por vários arquivos.
// Um caminho pode terminar em :linha para escolher só o cenário que contém aquela linha.
func load(paths []string) (files []*lang.File, probs []lang.Problem, err error) {
	paths, lines := splitLines(paths)
	list, err := find(paths)
	if err != nil {
		return nil, nil, err
	}
	reg := engine.Registry()
	seen := map[string]bool{}
	for _, p := range list {
		f, err := lang.Load(p)
		var ps []lang.Problem
		if err != nil {
			ps = diags(err)
		} else {
			files = append(files, f)
			ps = lang.CheckFile(f, reg)
			if a, _ := filepath.Abs(p); len(lines[a]) > 0 {
				if err := pick(f, lines[a]); err != nil {
					return nil, nil, err
				}
			}
		}
		for _, x := range ps {
			if k := x.Error(); !seen[k] {
				seen[k] = true
				probs = append(probs, x)
			}
		}
	}
	return files, probs, nil
}

var lineRE = regexp.MustCompile(`^(.+):(\d+)$`)

func splitLines(paths []string) (out []string, lines map[string][]int) {
	lines = map[string][]int{}
	for _, p := range paths {
		if m := lineRE.FindStringSubmatch(p); m != nil {
			if _, err := os.Stat(p); err != nil { // um arquivo pode mesmo ter : no nome
				p = m[1]
				a, _ := filepath.Abs(p)
				n, _ := strconv.Atoi(m[2])
				lines[a] = append(lines[a], n)
			}
		}
		out = append(out, p)
	}
	return
}

// pick deixa no arquivo só os cenários das linhas pedidas. Cada cenário vai até o início do próximo.
func pick(f *lang.File, lines []int) error {
	var keep []*lang.Scenario
	for i, s := range f.Scenarios {
		for _, n := range lines {
			if n >= s.Line && (i == len(f.Scenarios)-1 || n < f.Scenarios[i+1].Line) {
				keep = append(keep, s)
				break
			}
		}
	}
	if len(keep) == 0 {
		return i18n.E("cli.no_scenario_at_line", "file", f.Path, "line", lines[0])
	}
	f.Scenarios = keep
	return nil
}

func show(probs []lang.Problem) int { return render(os.Stderr, probs, errColor) }

// render mostra cada problema com a linha do arquivo, uma seta e o que fazer.
func render(w io.Writer, probs []lang.Problem, errColor func(code, s string) string) (errs int) {
	src := map[string][]string{}
	for _, p := range probs {
		color := "31;1"
		if p.Severity == "warning" {
			color = "33"
		} else {
			errs++
		}
		kind := errColor(color, i18n.T(p.Severity))
		if p.File == "" {
			fmt.Fprintf(w, "%s: %s\n", kind, p.Msg)
		} else {
			fmt.Fprintf(w, "%s: %s: %s  %s\n", p.Pos, kind, p.Msg, errColor("2", "["+p.Code+"]"))
		}
		if src[p.File] == nil && p.File != "" {
			b, _ := os.ReadFile(p.File)
			src[p.File] = strings.Split(string(b), "\n")
		}
		if l := src[p.File]; p.Line > 0 && p.Line <= len(l) {
			ln := strings.ReplaceAll(strings.TrimRight(l[p.Line-1], "\r"), "\t", " ")
			at := min(max(0, p.Col-1), len([]rune(ln)))
			n := max(1, len([]rune(tokenRE.FindString(string([]rune(ln)[at:])))))
			fmt.Fprintf(w, "  %4d | %s\n       | %s%s\n", p.Line, ln, strings.Repeat(" ", at), errColor(color, strings.Repeat("^", n)))
		}
		if p.Hint != "" {
			h := i18n.T("hint")
			fmt.Fprintf(w, "  %s: %s\n", errColor("36", h), strings.ReplaceAll(p.Hint, "\n", "\n    "))
		}
		fmt.Fprintln(w)
	}
	if errs > 0 {
		fmt.Fprintln(w, errColor("31;1", i18n.N("check.bad", errs)))
	}
	return errs
}

var tokenRE = regexp.MustCompile(`^(?:[\p{L}\p{N}_]+|"[^"]*"|'[^']*')`)

func countErr(ps []lang.Problem) (n int) {
	for _, p := range ps {
		if p.Severity == "error" {
			n++
		}
	}
	return
}

// leftovers são os avisos de esquemas quebrados que ninguém usa, um por lugar, sem repetir o que já é erro.
func leftovers(files []*lang.File, probs []lang.Problem) (out []lang.Problem) {
	seen := map[lang.Pos]bool{}
	for _, p := range probs {
		seen[p.Pos] = true
	}
	for _, f := range files {
		for _, p := range f.Leftovers(os.ReadFile) {
			if !seen[p.Pos] {
				seen[p.Pos] = true
				out = append(out, p)
			}
		}
	}
	return
}

func cmdCheck(args []string) int {
	f := flag.NewFlagSet("check", flag.ContinueOnError)
	out := f.String("output", "text", "")
	paths, err := parse(f, args)
	if err != nil {
		return 2
	}
	files, probs, err := load(paths)
	if err != nil {
		return die(err)
	}
	probs = append(probs, leftovers(files, probs)...)
	n := countErr(probs)
	if *out == "json" {
		if probs == nil {
			probs = []lang.Problem{}
		}
		report.WriteJSON(os.Stdout, map[string]any{"ok": n == 0, "problems": probs})
	} else {
		show(probs)
		if n == 0 {
			fmt.Println(i18n.N("check.ok", len(files)))
		}
	}
	if n > 0 {
		return 2
	}
	return 0
}

func cmdFmt(args []string) int {
	f := flag.NewFlagSet("fmt", flag.ContinueOnError)
	only := f.Bool("check", false, "")
	paths, err := parse(f, args)
	if err != nil {
		return 2
	}
	list, err := find(paths)
	if err != nil {
		return die(err)
	}
	code := 0
	for _, p := range list {
		b, err := os.ReadFile(p)
		if err != nil {
			return die(err)
		}
		s, err := lang.Format(p, string(b))
		if err != nil {
			show(diags(err))
			code = 2
			continue
		}
		if s == string(b) {
			continue
		}
		fmt.Println(p)
		if *only {
			code = max(code, 1)
		} else {
			st, err := os.Stat(p)
			if err != nil {
				return die(err)
			}
			if err := os.WriteFile(p, []byte(s), st.Mode().Perm()); err != nil {
				return die(err)
			}
		}
	}
	return code
}

func cmdList(args []string) int {
	f := flag.NewFlagSet("list", flag.ContinueOnError)
	out := f.String("output", "text", "")
	match := f.String("match", "", "")
	paths, err := parse(f, args)
	if err != nil {
		return 2
	}
	var re *regexp.Regexp
	if *match != "" {
		if re, err = regexp.Compile(*match); err != nil {
			return die(i18n.E("regex.invalid", "err", err))
		}
	}
	paths, contracts := splitContracts(paths)
	var files []*lang.File
	var probs []lang.Problem
	if len(paths) > 0 || len(contracts) == 0 {
		if files, probs, err = load(paths); err != nil {
			return die(err)
		}
	}
	all := []any{}
	items := listItems(files, re)
	for _, i := range items {
		all = append(all, i)
	}
	for _, p := range contracts {
		c, err := lang.ListContract(p, p, re, os.ReadFile)
		var d *lang.Diag
		if errors.As(err, &d) {
			probs = append(probs, lang.Problem{Diag: d, Severity: "error"})
			continue
		} else if errors.Is(err, os.ErrNotExist) {
			return die(i18n.E("cli.path_not_found", "path", p))
		} else if err != nil {
			return die(err)
		}
		if *out == "text" {
			printContract(c)
		}
		for _, o := range c.Operations {
			all = append(all, o)
		}
	}
	if *out == "json" {
		report.WriteJSON(os.Stdout, all)
		items = nil
	}
	for _, i := range items {
		t := ""
		if i.Tags != "" {
			t = "  [" + i.Tags + "]"
		}
		fmt.Printf("%s:%d  %s › %s%s\n", i.File, i.Line, i.Suite, i.Scenario, t)
	}
	if show(probs) > 0 { // um arquivo com erro não esconde os cenários dos outros
		return 2
	}
	return 0
}

// splitContracts separa os contratos OpenAPI dos testes.
func splitContracts(paths []string) (tests, contracts []string) {
	for _, p := range paths {
		if st, err := os.Stat(p); lang.IsSchema(p) && (err != nil || !st.IsDir()) {
			contracts = append(contracts, p)
		} else {
			tests = append(tests, p)
		}
	}
	return
}

// printContract escreve cada operação como um passo, no meio de comentários: dá para copiar um trecho inteiro para um teste.
func printContract(c *lang.Contract) {
	if len(c.Operations) == 0 {
		fmt.Println("# " + i18n.T("list.none", "count", i18n.N("operations", c.Total)))
		return
	}
	fmt.Println(c.Use + "\n")
	for _, l := range c.Lets {
		fmt.Println(l)
	}
	for _, o := range c.Operations {
		title := o.Method + " " + o.Path
		if o.Summary != "" {
			title += ": " + o.Summary
		}
		fmt.Printf("\n%s\n%s\n", paint(os.Stdout, "2", "# "+title), o.Step)
	}
}

type listItem struct {
	Suite    string `json:"suite"`
	Scenario string `json:"scenario"`
	Tags     string `json:"tags,omitempty"`
	File     string `json:"file"`
	Line     int    `json:"line"`
}

func listItems(files []*lang.File, match *regexp.Regexp) []listItem {
	items := []listItem{}
	tag := func(l []*lang.Field) string {
		if t := lang.FindField(l, "tags"); t != nil {
			return strings.NewReplacer("[", "", "]", "", `"`, "").Replace(t.Src)
		}
		return ""
	}
	for _, x := range files {
		for _, s := range x.Scenarios {
			if match != nil && !match.MatchString(s.NameSrc) {
				continue
			}
			items = append(items, listItem{x.Name, s.NameSrc, strings.Trim(tag(x.SuiteMeta)+", "+tag(s.Meta), ", "), x.Path, s.Line})
		}
	}
	return items
}

func cmdInit(args []string) int {
	dir := "."
	if len(args) > 0 {
		dir = args[0]
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return die(err)
	}
	p := filepath.Join(dir, "example.soyyo")
	f, err := os.OpenFile(p, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o644)
	if os.IsExist(err) {
		return die(i18n.E("cli.file_exists", "path", filepath.ToSlash(p)))
	}
	if err != nil {
		return die(err)
	}
	defer f.Close()
	f.WriteString(i18n.Asset("starter.soyyo"))
	fmt.Println(i18n.T("init.done", "path", filepath.ToSlash(p)))
	return 0
}

func cmdDocs(args []string) int {
	if len(args) > 0 && args[0] == "--json" {
		reg := engine.Registry()
		report.WriteJSON(os.Stdout, map[string]any{"actions": reg.Actions, "functions": reg.Funcs, "types": reg.Types,
			"step_fields": lang.StepMeta, "scenario_fields": lang.ScenarioMeta, "suite_fields": lang.SuiteMeta, "perf_fields": lang.PerfFields})
		return 0
	}
	fmt.Print(docsText())
	return 0
}

// docsText é o guia seguido da referência gerada a partir do próprio motor.
func docsText() string {
	reg := engine.Registry()
	var b strings.Builder
	b.WriteString(i18n.Asset("guide.md"))
	fmt.Fprintf(&b, "\n## %s\n", i18n.T("docs.actions"))
	keys := func(n int, each func(func(string))) []string {
		l := make([]string, 0, n)
		each(func(s string) { l = append(l, s) })
		sort.Strings(l)
		return l
	}
	for _, n := range keys(len(reg.Actions), func(y func(string)) {
		for k := range reg.Actions {
			y(k)
		}
	}) {
		a := reg.Actions[n]
		fmt.Fprintf(&b, "\n### %s\n%s\n\n%s:\n", n, a.Doc, i18n.T("docs.fields"))
		for _, x := range a.Fields {
			fmt.Fprintf(&b, "- `%s`: %s\n", x.Name, x.Doc)
		}
		fmt.Fprintf(&b, "\n%s:\n", i18n.T("docs.result"))
		for _, x := range a.Outputs {
			fmt.Fprintf(&b, "- `%s`: %s\n", x.Name, x.Doc)
		}
		fmt.Fprintf(&b, "\n```\n%s\n```\n", a.Example)
	}
	for _, sec := range []struct {
		t string
		m map[string]string
	}{{i18n.T("docs.types"), reg.Types}, {i18n.T("docs.functions"), reg.Funcs}} {
		fmt.Fprintf(&b, "\n## %s\n", sec.t)
		for _, k := range keys(len(sec.m), func(y func(string)) {
			for k := range sec.m {
				y(k)
			}
		}) {
			if sec.t == i18n.T("docs.functions") {
				fmt.Fprintf(&b, "- %s\n", sec.m[k])
			} else {
				fmt.Fprintf(&b, "- `%s`: %s\n", k, sec.m[k])
			}
		}
	}
	return b.String()
}

// override interpreta --var: números, true/false, durações e JSON viram valores; o resto é texto.
func override(s string) any {
	f, err := lang.Parse("--var", "let x = "+s)
	if err == nil && len(f.Vars) == 1 {
		if l, ok := f.Vars[0].Val.(*lang.Lit); ok {
			return l.V
		}
	}
	return s
}

// runnable descarta bibliotecas: arquivos que só têm componentes.
func runnable(files []*lang.File) (o []*lang.File) {
	for _, x := range files {
		if len(x.Scenarios) > 0 {
			o = append(o, x)
		}
	}
	return
}

func cmdRun(args []string) int {
	f := flag.NewFlagSet("run", flag.ContinueOnError)
	var tags, vars, reps multi
	var maxReg pct
	f.Var(&tags, "tag", "")
	f.Var(&vars, "var", "")
	f.Var(&reps, "report", "")
	f.Var(&maxReg, "max-regression", "")
	varsFile := f.String("vars", "", "")
	match := f.String("match", "", "")
	par := f.Int("parallel", runtime.NumCPU()*2, "")
	rep := f.Int("repeat", 1, "")
	seed := f.String("seed", "", "")
	ff := f.Bool("fail-fast", false, "")
	tmo := f.Duration("timeout", 30*time.Second, "")
	otel := f.String("otel", "", "")
	base := f.String("baseline", "", "")
	out := f.String("output", "text", "")
	verbose := f.Bool("v", false, "")
	quiet := f.Bool("q", false, "")
	paths, err := parse(f, args)
	if err != nil {
		return 2
	}
	opt := engine.Options{Parallel: *par, Repeat: *rep, Tags: tags, FailFast: *ff, Timeout: *tmo, Seed: *seed, Vars: map[string]any{}}
	if _, _, err := engine.Seed(*seed); err != nil {
		return die(err)
	}
	if *match != "" {
		if opt.Match, err = regexp.Compile(*match); err != nil {
			return die(i18n.E("regex.invalid", "err", err))
		}
	}
	if *varsFile != "" {
		m, err := engine.LoadVars(*varsFile)
		if err != nil {
			return die(err)
		}
		opt.Vars = m
	}
	for _, v := range vars {
		k, x, ok := strings.Cut(v, "=")
		if !ok {
			return die(i18n.E("cli.bad_var", "value", v))
		}
		opt.Vars[k] = override(x)
	}
	type target struct{ kind, path string }
	var targets []target
	for _, r := range reps {
		k, p, ok := strings.Cut(r, "=")
		if !ok || p == "" || k != "html" && k != "junit" && k != "json" {
			return die(i18n.E("cli.bad_report", "value", r))
		}
		targets = append(targets, target{k, p})
	}
	var old *engine.Result
	if *base != "" {
		if old, err = report.ReadJSON(*base); err != nil {
			return die(err)
		}
	} else if maxReg > 0 {
		return die(i18n.E("cli.needs_baseline"))
	}
	files, probs, err := load(paths)
	if err != nil {
		return die(err)
	}
	if *out == "json" && countErr(probs) > 0 {
		report.WriteJSON(os.Stdout, map[string]any{"status": "invalid", "problems": probs})
		return 2
	}
	if show(probs) > 0 {
		return 2
	}
	suites := runnable(files)
	con := &report.Console{W: os.Stdout, Color: hasColor(os.Stdout), Verbose: *verbose, Quiet: *quiet}
	if *out != "json" {
		opt.OnDone = con.Done
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	go func() { <-ctx.Done(); stop() }() // o segundo Ctrl-C encerra na hora
	e := engine.New(opt)
	r := e.Run(ctx, suites)
	over := false
	if old != nil {
		over = r.Compare(old, float64(maxReg))
	}
	if over {
		r.Status = engine.Failed
	}
	if *out == "json" {
		report.WriteJSON(os.Stdout, report.Brief(r))
	} else {
		con.Summary(r)
	}
	code := 0
	if r.Status != engine.Passed {
		code = 1
	}
	if u := e.UnusedVars(); len(u) > 0 {
		tell("warning", i18n.E("cli.unknown_var", "names", strings.Join(u, ", ")))
	}
	if s := e.ShortSecrets(); len(s) > 0 {
		tell("warning", i18n.E("cli.short_secret", "places", strings.Join(s, ", ")))
	}
	if r.Totals.Scenarios == 0 && code == 0 {
		tell("error", i18n.E("cli.no_scenario"))
		code = 2
	}
	for _, t := range targets {
		if err := write(t.kind, t.path, r); err != nil {
			tell("error", i18n.E("cli.report_write", "err", err))
			code = max(code, 2)
		}
	}
	if o := report.NewOTLP(*otel); o != nil {
		if err := o.Export(r); err != nil { // telemetria fora do ar não reprova o teste
			tell("warning", i18n.E("cli.otel_failed", "err", err))
		}
	}
	return code
}

func isTerminal(f *os.File) bool {
	st, err := f.Stat()
	return err == nil && st.Mode()&os.ModeCharDevice != 0
}

func hasColor(f *os.File) bool { return isTerminal(f) && os.Getenv("NO_COLOR") == "" }

func paint(f *os.File, code, s string) string {
	if !hasColor(f) {
		return s
	}
	return "\x1b[" + code + "m" + s + "\x1b[0m"
}

func write(kind, path string, r *engine.Result) error {
	if d := filepath.Dir(path); d != "." {
		if err := os.MkdirAll(d, 0o755); err != nil {
			return err
		}
	}
	f, err := os.Create(path)
	if err != nil {
		return err
	}
	switch kind {
	case "html":
		err = report.HTML(f, r)
	case "junit":
		err = report.JUnit(f, r)
	case "json":
		err = json.NewEncoder(f).Encode(r)
	}
	return errors.Join(err, f.Close())
}

func cmdReport(args []string) int {
	f := flag.NewFlagSet("report", flag.ContinueOnError)
	html := f.String("html", "", "")
	junit := f.String("junit", "", "")
	pos, err := parse(f, args)
	if err != nil {
		return 2
	}
	if len(pos) != 1 || *html == "" && *junit == "" {
		return die(i18n.E("cli.report_usage"))
	}
	r, err := report.ReadJSON(pos[0])
	if err != nil {
		return die(err)
	}
	for k, p := range map[string]string{"html": *html, "junit": *junit} {
		if p != "" {
			if err := write(k, p, r); err != nil {
				return die(i18n.E("cli.report_write", "err", err))
			}
		}
	}
	return 0
}

func cmdCompare(args []string) int {
	f := flag.NewFlagSet("compare", flag.ContinueOnError)
	var lim pct
	f.Var(&lim, "max-regression", "")
	pos, err := parse(f, args)
	if err != nil {
		return 2
	}
	if len(pos) != 2 {
		return die(i18n.E("cli.compare_usage"))
	}
	a, err := report.ReadJSON(pos[0])
	if err != nil {
		return die(err)
	}
	b, err := report.ReadJSON(pos[1])
	if err != nil {
		return die(err)
	}
	b.Regressions = nil
	over := b.Compare(a, float64(lim))
	if len(b.Regressions) == 0 {
		fmt.Println(i18n.T("run.no_change"))
	}
	for _, x := range b.Regressions {
		fmt.Printf("%+6.0f%%  %s  %s %s → %s\n", x.Pct*100, report.Short(x.Key), x.Metric, report.Dur(x.Before), report.Dur(x.After))
	}
	if over {
		return 1
	}
	return 0
}
