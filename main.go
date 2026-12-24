// Prova: testes de integração legíveis, em um binário só.
package main

import (
	"context"
	_ "embed"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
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

	"prova/internal/engine"
	"prova/internal/lang"
	"prova/internal/lsp"
	"prova/internal/report"
)

//go:embed docs/linguagem.md
var guide string

//go:embed docs/exemplo.prova
var starter string

const usage = `prova: testes de integração legíveis, em um binário só

Uso:
  prova run [arquivos ou pastas]    executa os cenários (padrão: pasta atual);
                                    arquivo.prova:12 roda só o cenário da linha 12
  prova check [arquivos ou pastas]  confere os arquivos sem executar nada
  prova fmt [--check] [caminhos]    formata os arquivos
  prova list [caminhos]             lista cenários e tags
  prova init [pasta]                cria um exemplo para começar
  prova docs [--json]               mostra a linguagem inteira (bom para dar a uma IA)
  prova report run.json --html x    gera HTML ou JUnit a partir de um JSON
  prova compare antes.json depois.json [--max-regression 20%]
  prova lsp                         servidor de linguagem para editores
  prova mcp [--root pasta] [--read-only]  servidor MCP para assistentes de IA
  prova version

Opções de run:
  --tag smoke        só com a tag; repita para somar; --tag '!lento' exclui
  --match regex      só cenários cujo nome casa
  --parallel N       cenários simultâneos (padrão: 2x os núcleos)
  --repeat N         repete tudo N vezes, para achar testes instáveis
  --fail-fast        para de iniciar cenários depois da primeira falha
  --timeout 30s      limite padrão de cada passo
  --var nome=valor   sobrescreve uma var; --vars arquivo.json sobrescreve várias
  --report tipo=arq  html, junit ou json; pode repetir
  --otel URL         envia traces e métricas por OTLP/HTTP, ex.: http://localhost:4318
                     (sem a opção, vale OTEL_EXPORTER_OTLP_ENDPOINT)
  --baseline x.json  compara os tempos com uma execução anterior
  --max-regression 20%  falha se algum passo piorar mais que isso
  --output json      resultado curto em JSON, só com as falhas
  -v                 mostra todos os passos
  -q                 mostra só as falhas

Código de saída: 0 passou, 1 algum teste falhou, 2 erro de uso ou de sintaxe.
`

type multi []string

func (m *multi) String() string     { return strings.Join(*m, ",") }
func (m *multi) Set(s string) error { *m = append(*m, s); return nil }

type pct float64

func (p *pct) String() string { return fmt.Sprint(float64(*p)) }
func (p *pct) Set(s string) error {
	f, err := strconv.ParseFloat(strings.TrimSuffix(s, "%"), 64)
	if err != nil || f <= 0 {
		return errors.New("use algo como 20%")
	}
	*p = pct(f / 100)
	return nil
}

func main() {
	args := os.Args[1:]
	if len(args) == 0 {
		fmt.Print(usage)
		os.Exit(2)
	}
	cmd, args := args[0], args[1:]
	run := map[string]func([]string) int{"run": cmdRun, "check": cmdCheck, "fmt": cmdFmt, "list": cmdList, "init": cmdInit, "docs": cmdDocs, "report": cmdReport, "compare": cmdCompare, "mcp": cmdMCP,
		"lsp": func([]string) int { return lsp.Serve(os.Stdin, os.Stdout, engine.Registry(), engine.Version) }}[cmd]
	switch {
	case run != nil:
		os.Exit(run(args))
	case cmd == "version" || cmd == "--version":
		fmt.Printf("prova %s %s/%s\n", engine.Version, runtime.GOOS, runtime.GOARCH)
	case cmd == "help" || cmd == "-h" || cmd == "--help":
		fmt.Print(usage)
	default:
		h := lang.Suggest(cmd, []string{"run", "check", "fmt", "list", "init", "docs", "report", "compare", "lsp", "mcp", "version"})
		fmt.Fprintf(os.Stderr, "comando desconhecido: %s. %s\nVeja prova help.\n", cmd, h)
		os.Exit(2)
	}
}

func die(err error) int { fmt.Fprintln(os.Stderr, "erro:", err); return 2 }

// parse aceita opções antes e depois dos caminhos.
func parse(f *flag.FlagSet, args []string) ([]string, error) {
	f.SetOutput(os.Stderr)
	f.Usage = func() { fmt.Fprintln(os.Stderr, "veja prova help") }
	var pos []string
	for {
		if err := f.Parse(args); err != nil {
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
			return nil, fmt.Errorf("caminho não encontrado: %s", p)
		}
		if !st.IsDir() {
			add(p)
			continue
		}
		err = filepath.WalkDir(p, func(q string, d fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if d.IsDir() && q != p && (strings.HasPrefix(d.Name(), ".") || d.Name() == "node_modules" || d.Name() == "vendor") {
				return filepath.SkipDir
			}
			if !d.IsDir() && strings.HasSuffix(q, ".prova") {
				add(q)
			}
			return nil
		})
		if err != nil {
			return nil, err
		}
	}
	if len(out) == 0 {
		return nil, fmt.Errorf("nenhum arquivo .prova encontrado")
	}
	return out, nil
}

func diags(err error) []lang.Problem {
	var d *lang.Diag
	if errors.As(err, &d) {
		return []lang.Problem{{Diag: d, Severity: "error"}}
	}
	return []lang.Problem{{Diag: &lang.Diag{Msg: err.Error()}, Severity: "error"}}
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
		return fmt.Errorf("%s: nenhum cenário na linha %d", f.Path, lines[0])
	}
	f.Scenarios = keep
	return nil
}

func show(probs []lang.Problem) (errs int) {
	src := map[string][]string{}
	for _, p := range probs {
		kind := "erro"
		if p.Severity == "warning" {
			kind = "aviso"
		} else {
			errs++
		}
		if p.File == "" {
			fmt.Fprintf(os.Stderr, "%s: %s\n", kind, p.Msg)
			continue
		}
		fmt.Fprintf(os.Stderr, "%s: %s: %s\n", p.Pos, kind, p.Msg)
		if src[p.File] == nil {
			b, _ := os.ReadFile(p.File)
			src[p.File] = strings.Split(string(b), "\n")
		}
		if l := src[p.File]; p.Line > 0 && p.Line <= len(l) {
			ln := strings.ReplaceAll(strings.TrimRight(l[p.Line-1], "\r"), "\t", " ")
			fmt.Fprintf(os.Stderr, "  %4d | %s\n       | %s^\n", p.Line, ln, strings.Repeat(" ", max(0, p.Col-1)))
		}
		if p.Hint != "" {
			fmt.Fprintf(os.Stderr, "         dica: %s\n", p.Hint)
		}
	}
	return errs
}

func countErr(ps []lang.Problem) (n int) {
	for _, p := range ps {
		if p.Severity == "error" {
			n++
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
	n := countErr(probs)
	if *out == "json" {
		if probs == nil {
			probs = []lang.Problem{}
		}
		report.WriteJSON(os.Stdout, map[string]any{"ok": n == 0, "problems": probs})
	} else {
		show(probs)
		if n == 0 {
			fmt.Printf("%d arquivo(s) sem erros\n", len(files))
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
	paths, err := parse(f, args)
	if err != nil {
		return 2
	}
	files, probs, err := load(paths)
	if err != nil {
		return die(err)
	}
	if show(probs) > 0 {
		return 2
	}
	items := listItems(files)
	if *out == "json" {
		report.WriteJSON(os.Stdout, items)
		return 0
	}
	for _, i := range items {
		t := ""
		if i.Tags != "" {
			t = "  [" + i.Tags + "]"
		}
		fmt.Printf("%s:%d  %s › %s%s\n", i.File, i.Line, i.Suite, i.Scenario, t)
	}
	return 0
}

type listItem struct {
	Suite    string `json:"suite"`
	Scenario string `json:"scenario"`
	Tags     string `json:"tags,omitempty"`
	File     string `json:"file"`
	Line     int    `json:"line"`
}

func listItems(files []*lang.File) []listItem {
	items := []listItem{}
	tag := func(l []*lang.Field) string {
		if t := lang.FindField(l, "tags"); t != nil {
			return strings.NewReplacer("[", "", "]", "", `"`, "").Replace(t.Src)
		}
		return ""
	}
	for _, x := range files {
		for _, s := range x.Scenarios {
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
	p := filepath.Join(dir, "exemplo.prova")
	f, err := os.OpenFile(p, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o644)
	if err != nil {
		return die(err)
	}
	defer f.Close()
	f.WriteString(starter)
	fmt.Printf("criei %s\nrode: prova run %s\n", p, p)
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
	b.WriteString(guide)
	b.WriteString("\n## Referência das ações\n")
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
		fmt.Fprintf(&b, "\n### %s\n%s\n\nCampos:\n", n, a.Doc)
		for _, x := range a.Fields {
			fmt.Fprintf(&b, "- `%s`: %s\n", x.Name, x.Doc)
		}
		b.WriteString("\nResultado:\n")
		for _, x := range a.Outputs {
			fmt.Fprintf(&b, "- `%s`: %s\n", x.Name, x.Doc)
		}
		fmt.Fprintf(&b, "\n```\n%s\n```\n", a.Example)
	}
	for _, sec := range []struct {
		t string
		m map[string]string
	}{{"Tipos e formatos", reg.Types}, {"Funções", reg.Funcs}} {
		fmt.Fprintf(&b, "\n## %s\n", sec.t)
		for _, k := range keys(len(sec.m), func(y func(string)) {
			for k := range sec.m {
				y(k)
			}
		}) {
			if sec.t == "Funções" {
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
	opt := engine.Options{Parallel: *par, Repeat: *rep, Tags: tags, FailFast: *ff, Timeout: *tmo, Vars: map[string]any{}}
	if *match != "" {
		if opt.Match, err = regexp.Compile(*match); err != nil {
			return die(fmt.Errorf("--match: %w", err))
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
			return die(fmt.Errorf("--var precisa ser nome=valor, recebi %q", v))
		}
		opt.Vars[k] = override(x)
	}
	type target struct{ kind, path string }
	var targets []target
	for _, r := range reps {
		k, p, ok := strings.Cut(r, "=")
		if !ok || p == "" || k != "html" && k != "junit" && k != "json" {
			return die(fmt.Errorf("--report precisa ser html=, junit= ou json= seguido do arquivo, recebi %q", r))
		}
		targets = append(targets, target{k, p})
	}
	var old *engine.Result
	if *base != "" {
		if old, err = report.ReadJSON(*base); err != nil {
			return die(err)
		}
	} else if maxReg > 0 {
		return die(errors.New("--max-regression precisa de --baseline"))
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
	con := &report.Console{W: os.Stdout, Color: isTTY() && os.Getenv("NO_COLOR") == "", Verbose: *verbose, Quiet: *quiet}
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
		fmt.Fprintf(os.Stderr, "aviso: nenhuma `var` se chama %s\n", strings.Join(u, ", "))
	}
	if r.Totals.Scenarios == 0 && code == 0 {
		fmt.Fprintln(os.Stderr, "erro: nenhum cenário foi escolhido; confira --tag e --match")
		code = 2
	}
	for _, t := range targets {
		if err := write(t.kind, t.path, r); err != nil {
			fmt.Fprintln(os.Stderr, "erro ao gravar o relatório:", err)
			code = max(code, 2)
		}
	}
	if o := report.NewOTLP(*otel); o != nil {
		if err := o.Export(r); err != nil { // telemetria fora do ar não reprova o teste
			fmt.Fprintln(os.Stderr, "aviso: OpenTelemetry não recebeu os dados:", err)
		}
	}
	return code
}

func isTTY() bool {
	st, err := os.Stdout.Stat()
	return err == nil && st.Mode()&os.ModeCharDevice != 0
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
		return die(errors.New("uso: prova report run.json --html relatorio.html"))
	}
	r, err := report.ReadJSON(pos[0])
	if err != nil {
		return die(err)
	}
	for k, p := range map[string]string{"html": *html, "junit": *junit} {
		if p != "" {
			if err := write(k, p, r); err != nil {
				return die(err)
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
		return die(errors.New("uso: prova compare antes.json depois.json"))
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
		fmt.Println("nenhuma mudança relevante (menos de 10% ou menos de 5 ms)")
	}
	for _, x := range b.Regressions {
		fmt.Printf("%+6.0f%%  %s  %s %s → %s\n", x.Pct*100, x.Key, x.Metric, report.Dur(x.Before), report.Dur(x.After))
	}
	if over {
		return 1
	}
	return 0
}
