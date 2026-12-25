package main

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"soyyo/internal/engine"
	"soyyo/internal/lang"
)

func write1(t *testing.T, name, src string) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), name)
	if err := os.WriteFile(p, []byte(src), 0o644); err != nil {
		t.Fatal(err)
	}
	return p
}

func exec1(t *testing.T, src string, o engine.Options) *engine.Result {
	t.Helper()
	f, err := lang.Load(write1(t, "t.soyyo", src))
	if err != nil {
		t.Fatal(err)
	}
	for _, p := range lang.CheckFile(f, engine.Registry()) {
		if p.Severity == "error" {
			t.Fatal(p)
		}
	}
	if o.Parallel == 0 {
		o.Parallel = 4
	}
	return engine.New(o).Run(context.Background(), []*lang.File{f})
}

func fails(r *engine.Result) (o []string) {
	for _, su := range r.Suites {
		if su.Error != "" {
			o = append(o, su.Error)
		}
		for _, s := range su.Scenarios {
			engine.Walk(s.Steps, func(x *engine.Step) {
				for _, f := range x.Failures {
					o = append(o, fmt.Sprintf("%s|%s|%s|%s", f.Path, f.Expected, f.Actual, f.Message))
				}
			})
		}
	}
	return
}

func logs(r *engine.Result) (o []string) {
	for _, su := range r.Suites {
		f := func(x *engine.Step) {
			if x.Action == "log" {
				o = append(o, x.Name)
			}
		}
		for _, s := range su.Scenarios {
			engine.Walk(s.Steps, f)
		}
		engine.Walk(su.Teardown, f)
	}
	return
}

// Cada linha é uma condição que precisa ser verdadeira.
func TestExpressions(t *testing.T) {
	for _, c := range []string{
		`1 + 2 * 3 == 7`, `10 / 4 == 2.5`, `10 / 5 == 2`, `1 == 1.0`, `"1" != 1`, `500ms < 1s`, `1m30s == 90s`, `1% == 0.01`, `1kb == 1024`,
		`"a${1 + 1}b" == "a2b"`, `"\${x}" == '${x}'`, `"${"x}"}" == "x}"`, `null ?? 3 == 3 || true`, `({ a: 1 }.b ?? 5) == 5`, `[1, 2, 3][-1] == 3`, `{ a: [{ b: 7 }] }.a.0.b == 7`,
		`!false`, `!(1 > 2)`, `2 in [1, 2]`, `"abc" =~ '^a.c$'`, `"abc" !~ "z"`, `contains("abc", "b")`, `contains([{ id: 1, x: 2 }], { id: 1 })`,
		`5 is int & >0 & <10`, `!(5 is string)`, `null is string | null`, `"x" is "a" | "x"`, `3 is !4`, `[1, 2] is [...int]`, `!([1, "a"] is [...int])`, `[1, "a", "b"] is [1, ...string]`,
		`[] is [...int]`, `!([] is [int, ...])`, `{ a: 1, b: 2 } is { a: 1 }`, `!({ a: 1, b: 2 } is exact({ a: 1 }))`, `{ a: 1 } is { a: int, b?: string }`, `!({ a: 1, b: 2 } is { b?: string })`,
		`{ a: 1 } is { b: absent }`, `!({ b: null } is { b: absent })`, `{ b: null } is { b: null }`, `!({} is { b: any })`, `"abc" is len(3)`, `[1, 2, 3] is len(>2)`, `!("ab" is len(3))`,
		`uuid() is uuid`, `now() is datetime`, `"a@b.com" is email`, `!("a@" is email)`, `"2026-12-24" is date`, `"http://x.y/z" is url`, `random_int(3, 3) == 3`, `len(random_string(9)) == 9`,
		`json("{\"b\":1,\"a\":[1.5,2]}").a.1 == 2`, `to_json({ b: 1, a: "x" }) == '{"b":1,"a":"x"}'`, `find("id=42;", 'id=(\d+)') == "42"`, `int("42") + 1 == 43`, `sum([1, 2.5]) == 3.5`,
		`join(sort([3, 1, 2]), ",") == "1,2,3"`, `pluck([{ a: 1 }, { a: 2 }], "a") == [1, 2]`, `({ a: 1, b: 1 } + { b: 2 }) == { a: 1, b: 2 }`, `sha256("") =~ '^e3b0c442'`, `base64_decode(base64("olá")) == "olá"`,
		`len("olá") == 3`, `range(3) == [0, 1, 2]`, `9007199254740993 == 9007199254740993`, `!(9007199254740993 == 9007199254740992)`, `{ a: { b: 1, c: 2 } } is { a.b: 1, a.c: 2 }`,
	} {
		if f := fails(exec1(t, "scenario \"x\" {\n check "+c+"\n}", engine.Options{})); len(f) > 0 {
			t.Errorf("%s\n   %v", c, f)
		}
	}
}

func TestMultilineString(t *testing.T) {
	r := exec1(t, "scenario \"x\" {\n  let n = 1\n  let s = \"\"\"\n    a ${n}\n      b\n    \"\"\"\n  check s == \"a 1\\n  b\\n\"\n}", engine.Options{})
	if f := fails(r); len(f) > 0 {
		t.Fatal(f)
	}
}

func TestSyntaxErrors(t *testing.T) {
	for src, want := range map[string]string{
		"scenaro \"x\" {}":                                      "você quis dizer `scenario`",
		"scenario \"x\" {\n let a = 1\n":                        "nunca é fechado",
		"scenario \"x\" {\n a = 1\n}":                           "let a",
		"scenario \"x\" {\n let a = \"b\n}":                     "sem aspas de fechamento",
		"scenario \"x\" {\n http { get: \"a\", get: \"b\" }\n}": "campo repetido",
		"scenario \"x\" {\n http { a-b: 1 }\n}":                 "aspas",
		"let a = 5 dias":                                        "não esperava",
		"let a = 5dias":                                         "unidade desconhecida",
		"let a = \"${1 +}\"":                                    "esperava um valor",
	} {
		_, err := lang.Parse("x.soyyo", src)
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%q: %v (queria %q)", src, err, want)
		}
	}
}

func TestStaticCheck(t *testing.T) {
	src := "component c(a, b = 1) { return a }\nscenario \"x\" {\n let r = http { gett: \"x\", expect { stauts: 200, body.id: strng } }\n check r.staus == 200\n c { d: 1 }\n htp { get: \"x\" }\n sleep { for: 1ms, eventually: 5 }\n log uper(\"a\")\n}"
	f, err := lang.Parse("x.soyyo", src)
	if err != nil {
		t.Fatal(err)
	}
	var all string
	for _, p := range lang.CheckFile(f, engine.Registry()) {
		all += p.Error() + "\n"
	}
	for _, w := range []string{"`gett`", "`http` precisa de", "`stauts`", "`strng`", "`staus`", "parâmetro `a`", "`d` não existe em c", "`htp`", "precisa ser uma duração", "`uper`"} {
		if !strings.Contains(all, w) {
			t.Errorf("faltou %s em:\n%s", w, all)
		}
	}
}

func TestReportsEveryMismatch(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(201)
		fmt.Fprint(w, `{"id":1,"nome":"x","itens":[{"p":1},{"p":-1}]}`)
	}))
	defer srv.Close()
	r := exec1(t, `scenario "x" {
  http { get: "`+srv.URL+`", expect { status: 200, body: { id: "1", nome: "x", falta: string, itens: [...{ p: >0 }] } } }
}`, engine.Options{})
	got := strings.Join(fails(r), "\n")
	for _, w := range []string{"status|200|201", `body.id|"1"|1 (tipo int, esperado string)`, "body.falta|string|(campo ausente", "body.itens[1].p|>0|-1"} {
		if !strings.Contains(got, w) {
			t.Errorf("faltou %q em:\n%s", w, got)
		}
	}
	if len(fails(r)) != 4 || r.Status != engine.Failed {
		t.Errorf("status %s: %s", r.Status, got)
	}
}

func TestImplicitStatus(t *testing.T) {
	srv := httptest.NewServer(http.NotFoundHandler())
	defer srv.Close()
	if r := exec1(t, `scenario "x" { http { get: "`+srv.URL+`" } }`, engine.Options{}); r.Status != engine.Failed {
		t.Error("404 sem expect deveria falhar")
	}
	if r := exec1(t, `scenario "x" { http { get: "`+srv.URL+`", expect { status: 404 } } }`, engine.Options{}); r.Status != engine.Passed {
		t.Error(fails(r))
	}
}

// A limpeza roda ao contrário, depois de falhas, e inclui a dos componentes.
func TestCleanupOrder(t *testing.T) {
	r := exec1(t, `
component recurso(n) {
  after { log "comp ${n}" }
  return n
}
after { log "suite" }
after each { log "each" }
scenario "x" {
  after { log "a" }
  recurso { n: 1 }
  after { log "b" }
  check false
  after { log "nunca" }
}`, engine.Options{})
	if g := strings.Join(logs(r), ","); g != "b,comp 1,a,each,suite" {
		t.Error(g)
	}
}

func TestParallelismAndLocks(t *testing.T) {
	var now, peak, inLock, bad atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n := now.Add(1)
		for p := peak.Load(); n > p && !peak.CompareAndSwap(p, n); p = peak.Load() {
		}
		if r.URL.Path == "/lock" && inLock.Add(1) > 1 {
			bad.Add(1)
		}
		time.Sleep(30 * time.Millisecond)
		if r.URL.Path == "/lock" {
			inLock.Add(-1)
		}
		now.Add(-1)
	}))
	defer srv.Close()
	src := `scenario "p" {
  repeat: 24
  http { get: "` + srv.URL + `/" }
}
scenario "l" {
  repeat: 8
  lock: ["b", "a"]
  http { get: "` + srv.URL + `/lock" }
}`
	r := exec1(t, src, engine.Options{Parallel: 6})
	if r.Status != engine.Passed || bad.Load() > 0 {
		t.Errorf("%v, %d violações do lock", fails(r), bad.Load())
	}
	if p := peak.Load(); p < 4 || p > 6 {
		t.Errorf("pico de %d requisições, queria perto de 6", p)
	}
	peak.Store(0)
	exec1(t, "suite \"s\" { serial: true }\n"+src, engine.Options{Parallel: 6})
	if p := peak.Load(); p != 1 {
		t.Errorf("serial chegou a %d simultâneas", p)
	}
}

func TestParallelBlockMergesVars(t *testing.T) {
	r := exec1(t, `scenario "x" {
  parallel {
    let a = exec { cmd: "echo 1" }
    let b = exec { cmd: "echo 2" }
  }
  check int(a.out) + int(b.out) == 3
}`, engine.Options{})
	if f := fails(r); len(f) > 0 {
		t.Error(f)
	}
}

func TestEventually(t *testing.T) {
	var n atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { fmt.Fprintf(w, `{"n":%d}`, n.Add(1)) }))
	defer srv.Close()
	r := exec1(t, `scenario "x" { http { get: "`+srv.URL+`", eventually: 3s, every: 5ms, expect { body.n: 4 } } }`, engine.Options{})
	if r.Status != engine.Passed || r.Suites[0].Scenarios[0].Steps[0].Attempts != 4 {
		t.Error(fails(r))
	}
}

func TestTimeouts(t *testing.T) {
	t0 := time.Now()
	r := exec1(t, `scenario "passo" { exec { cmd: "sleep 9", timeout: 100ms } }
scenario "cenario" {
  timeout: 100ms
  exec { cmd: "sleep 9" }
}`, engine.Options{})
	if time.Since(t0) > 5*time.Second || r.Totals.Errored != 2 {
		t.Error(time.Since(t0), fails(r))
	}
	if g := strings.Join(fails(r), "\n"); !strings.Contains(g, "o cenário passou do limite") || !strings.Contains(g, "passou do limite de 100ms") {
		t.Error(g)
	}
}

func TestBeforeFailureSkips(t *testing.T) {
	r := exec1(t, "before { check false }\nafter { log \"limpa\" }\nscenario \"x\" { log \"nao\" }", engine.Options{})
	if r.Status != engine.Failed || r.Totals.Skipped != 1 || strings.Join(logs(r), "") != "limpa" {
		t.Error(r.Status, r.Totals, logs(r))
	}
}

func TestSecretsAreMasked(t *testing.T) {
	r := exec1(t, `let k = secret("s3cr3t/x")
scenario "x" { exec "usa ${k}" { cmd: "echo ${k}; exit 1", expect { out: "outro" } } }`, engine.Options{})
	p := filepath.Join(t.TempDir(), "r.json")
	if err := write("json", p, r); err != nil {
		t.Fatal(err)
	}
	b, _ := os.ReadFile(p)
	if strings.Contains(string(b), "s3cr3t") || !strings.Contains(string(b), "***") {
		t.Error(string(b))
	}
}

func TestSelectionRepeatVarsPerf(t *testing.T) {
	src := `suite "s" { tags: ["api"] }
var n = 1
scenario "a" { tags: ["smoke"], log "a${n}" }
scenario "b" { tags: ["lento"], log "b" }
scenario "c" {
  repeat: 3
  perf: { p95: <1ms }
  sleep { for: 5ms }
}`
	r := exec1(t, src, engine.Options{Tags: []string{"smoke"}, Vars: map[string]any{"n": int64(9)}})
	if strings.Join(logs(r), ",") != "a9" {
		t.Error(logs(r))
	}
	r = exec1(t, src, engine.Options{Tags: []string{"api", "!lento"}, Match: regexp.MustCompile("c")})
	if r.Totals.Scenarios != 3 || r.Totals.Passed != 3 || r.Status != engine.Failed || len(r.Suites[0].Perf[0].Failures) != 1 {
		t.Errorf("%+v %s", r.Totals, r.Status)
	}
}

func TestPickByLine(t *testing.T) {
	p := write1(t, "l.soyyo", "suite \"s\"\nscenario \"a\" {\n  log 1\n}\n\nscenario \"b\" {\n  log 2\n}\n")
	for line, want := range map[string]string{"2": "a", "5": "a", "6": "b", "99": "b", "1": ""} {
		fs, _, err := load([]string{p + ":" + line})
		got := ""
		if err == nil {
			for _, s := range fs[0].Scenarios {
				got += s.NameSrc
			}
		}
		if got != want || (want == "") != (err != nil) {
			t.Errorf("linha %s: %q %v", line, got, err)
		}
	}
	if fs, _, err := load([]string{p + ":2", p + ":6"}); err != nil || len(fs) != 1 || len(fs[0].Scenarios) != 2 {
		t.Error(fs, err)
	}
}

// Os editores colorem os tipos por uma lista própria; ela não pode ficar para trás.
func TestEditorsKnowAllTypes(t *testing.T) {
	for _, p := range []string{"editors/tree-sitter-soyyo/queries/highlights.scm", "editors/zed/languages/soyyo/highlights.scm", "editors/vscode/syntaxes/soyyo.tmLanguage.json"} {
		b, err := os.ReadFile(p)
		if err != nil {
			t.Fatal(err)
		}
		for n := range engine.Types {
			if !regexp.MustCompile(`["|(]` + n + `["|)]`).Match(b) {
				t.Errorf("%s não conhece o tipo %s", p, n)
			}
		}
	}
}

func TestFailFast(t *testing.T) {
	r := exec1(t, "scenario \"a\" { check false }\nscenario \"b\" {\n repeat: 5\n sleep { for: 1ms }\n}\nsuite \"s\" { serial: true }", engine.Options{FailFast: true})
	if r.Totals.Failed != 1 || r.Totals.Skipped != 5 {
		t.Errorf("%+v", r.Totals)
	}
}

func TestFlaky(t *testing.T) {
	var n atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if n.Add(1)%3 == 0 {
			w.WriteHeader(500)
		}
	}))
	defer srv.Close()
	r := exec1(t, `scenario "x" { http { get: "`+srv.URL+`" } }`, engine.Options{Repeat: 9})
	if r.Totals.Flaky != 1 || r.Totals.Failed != 3 {
		t.Errorf("%+v", r.Totals)
	}
}

func TestCompare(t *testing.T) {
	a := &engine.Result{StepStats: []engine.Stat{{Key: "x", Count: 1, P50: 100}, {Key: "ruido", Count: 1, P50: 1}}}
	b := &engine.Result{StepStats: []engine.Stat{{Key: "x", Count: 1, P50: 150}, {Key: "ruido", Count: 1, P50: 3}}}
	if !b.Compare(a, .2) || len(b.Regressions) != 1 {
		t.Errorf("%+v", b.Regressions)
	}
}

func TestFormat(t *testing.T) {
	src := "scenario   \"x\"   {   # nota\nhttp {\nget = \"a\"\n\n\n\nexpect{status:200,body:{a:[ 1,2 ]}}\n}\n   let b=1+  2\n}\n"
	want := "scenario \"x\" {  # nota\n  http {\n    get: \"a\"\n\n    expect { status: 200, body: { a: [1, 2] } }\n  }\n  let b = 1+ 2\n}\n"
	got, err := lang.Format("x", src)
	if err != nil || got != want {
		t.Errorf("%v\n%s", err, got)
	}
	files, _ := filepath.Glob("examples/*.soyyo")
	for _, f := range append(files, "docs/exemplo.soyyo", "examples/lib/pedidos.soyyo") {
		b, _ := os.ReadFile(f)
		once, err := lang.Format(f, string(b))
		if err != nil {
			t.Fatal(err)
		}
		if twice, _ := lang.Format(f, once); once != twice || once != string(b) {
			t.Errorf("%s não está formatado ou o formatador não é estável", f)
		}
	}
}

// Todo bloco de código do guia precisa ao menos passar no verificador.
func TestGuideExamples(t *testing.T) {
	b, _ := os.ReadFile("docs/linguagem.md")
	blocks := regexp.MustCompile("(?s)```soyyo\n(.*?)```").FindAllStringSubmatch(string(b), -1)
	if len(blocks) < 5 {
		t.Fatalf("só %d blocos no guia", len(blocks))
	}
	dir := t.TempDir()
	os.MkdirAll(filepath.Join(dir, "lib"), 0o755)
	lib, _ := os.ReadFile("examples/lib/pedidos.soyyo")
	os.WriteFile(filepath.Join(dir, "lib/pedidos.soyyo"), lib, 0o644)
	for i, m := range blocks {
		p := filepath.Join(dir, fmt.Sprintf("b%d.soyyo", i))
		os.WriteFile(p, []byte(m[1]), 0o644)
		f, err := lang.Load(p)
		if err != nil {
			t.Errorf("bloco %d: %v\n%s", i, err, m[1])
			continue
		}
		for _, x := range lang.CheckFile(f, engine.Registry()) {
			t.Errorf("bloco %d: %v", i, x)
		}
	}
}

func FuzzParse(f *testing.F) {
	for _, p := range []string{"examples/pedidos.soyyo", "examples/infra.soyyo"} {
		b, _ := os.ReadFile(p)
		f.Add(string(b))
	}
	f.Fuzz(func(t *testing.T, s string) {
		x, err := lang.Parse("f", s)
		if err != nil {
			return
		}
		lang.CheckFile(x, engine.Registry())
		if out, err := lang.Format("f", s); err == nil {
			if _, err := lang.Parse("f", out); err != nil {
				t.Errorf("o formatador quebrou o arquivo: %v", err)
			}
		}
	})
}
