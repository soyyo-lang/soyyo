package main

import (
	"context"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/soyyo-lang/soyyo/internal/engine"
	"github.com/soyyo-lang/soyyo/internal/i18n"
	"github.com/soyyo-lang/soyyo/internal/lang"
	"github.com/soyyo-lang/soyyo/internal/report"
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

func codes(err error) (o []string) {
	for _, p := range diags(err) {
		o = append(o, p.Code)
	}
	return
}

// O código identifica o erro em qualquer idioma; a posição diz onde a pessoa deve olhar.
func TestSyntaxErrors(t *testing.T) {
	for src, want := range map[string]string{
		"scenaro \"x\" {}":               "1:1 syntax.unknown_declaration",
		"test \"x\" {}":                  "1:1 syntax.foreign_word",
		"scenario \"x\" {\n let a = 1\n": "1:14 syntax.unclosed_block",
		"scenario \"x\" {\n http { get: \"a\"\n}\nscenario \"y\" {\n}": "4:1 syntax.missing_close",
		"scenario \"x\" {\n}\n}":                                  "3:1 syntax.extra_close",
		"scenario \"x\" {\n a = 1\n}":                             "2:2 syntax.assign_without_let",
		"scenario \"x\" {\n let a = \"b\n}":                       "2:10 syntax.unclosed_string",
		"scenario \"x\" {\n http { get: \"a\", get: \"b\" }\n}":   "2:19 syntax.duplicate_field",
		"scenario \"x\" {\n http { a-b: 1 }\n}":                   "2:9 syntax.key_needs_quotes",
		"scenario \"x\" {\n http { expect { status == 200 } }\n}": "2:25 syntax.compare_in_object",
		"scenario \"x\" {\n http { get \"a\" }\n}":                "2:13 syntax.missing_colon",
		"scenario \"x\" {\n if a { }\n}":                          "2:2 syntax.no_if",
		"scenario \"x\" {\n assert a\n}":                          "2:2 syntax.foreign_word",
		"scenario \"x\" {\n check a and b\n}":                     "2:10 syntax.word_operator",
		"scenario x {\n}":                                         "1:10 syntax.scenario_name",
		"http { get: \"a\" }":                                     "1:1 syntax.step_at_top",
		"let a = 5 dias":                                          "1:11 syntax.one_per_line",
		"let a = 5dias":                                           "1:9 syntax.unknown_unit",
		"let a = \"${1 +}\"":                                      "1:14 syntax.missing_operand",
		"let a = \"${1 2}\"":                                      "1:14 syntax.trailing_in_interpolation",
		"let a = \"${1\"":                                         "1:10 syntax.unclosed_interpolation",
		"let a = \"\\d\"":                                         "1:10 syntax.bad_escape",
		"let a = [...int, 1]":                                     "1:18 syntax.rest_last",
		"let a = @":                                               "1:9 syntax.unexpected_char",
		"before { tags: [\"a\"] }":                                "1:10 syntax.block_no_fields",
		"component c() { tags: 1 }":                               "1:17 component.unknown_field",
		"use \"a${x}\" as b":                                      "1:5 syntax.no_interpolation",
	} {
		_, err := lang.Parse("x.soyyo", src)
		if err == nil {
			t.Errorf("%q deveria dar erro", src)
			continue
		}
		p := diags(err)
		if g := fmt.Sprintf("%d:%d %s", p[0].Line, p[0].Col, p[0].Code); g != want || len(p) != 1 {
			t.Errorf("%q\n   deu     %s (%d erros)\n   queria  %s", src, g, len(p), want)
		}
	}
}

// Vários erros de sintaxe aparecem juntos, e um não inventa outros.
func TestSyntaxRecovery(t *testing.T) {
	src := `suite "s"
var x 1
scenario "a" {
  http { get "x" }
  a = 2
  let ok = 1
  http {
    get: "x"
    expect { status == 200 }
  }
  check ok ==
}
assert 1
scenario "b" {
  log 1 2
}`
	_, err := lang.Parse("x.soyyo", src)
	want := "syntax.expected syntax.missing_colon syntax.assign_without_let syntax.compare_in_object syntax.missing_operand syntax.foreign_word syntax.one_per_line"
	if g := strings.Join(codes(err), " "); g != want {
		t.Errorf("deu\n%s\nqueria\n%s\n%v", g, want, err)
	}
}

// O texto exato que a pessoa lê, nos dois idiomas. Depois de mudar uma mensagem de propósito:
//
//	UPDATE=1 go test -run TestMessages .
//
// e leia a diferença no git como quem acabou de errar.
func TestMessages(t *testing.T) {
	defer i18n.Set(i18n.Default)
	files, _ := filepath.Glob("testdata/_messages/*.soyyo")
	varying := regexp.MustCompile(`\b[0-9.]+ms\b|\(\d+ (?:attempts?|tentativas?)\)|trace [0-9a-f]{32}|\S+@\d{4}-\d\d-\d\d`)
	for _, tag := range i18n.Tags() {
		i18n.Set(tag)
		for _, f := range files {
			var b strings.Builder
			plain := func(_, s string) string { return s }
			fs, probs, err := load([]string{f})
			if err != nil {
				t.Fatal(err)
			}
			render(&b, probs, plain)
			running := strings.HasPrefix(filepath.Base(f), "running")
			if running {
				con := &report.Console{W: &b}
				engine.New(engine.Options{Parallel: 1, OnDone: con.Done}).Run(context.Background(), fs)
			}
			got := filepath.ToSlash(b.String())
			if running { // tempos, traces e sementes mudam a cada execução
				got = varying.ReplaceAllString(got, "<...>")
			}
			golden := strings.TrimSuffix(f, ".soyyo") + "." + tag + ".txt"
			if os.Getenv("UPDATE") != "" {
				os.WriteFile(golden, []byte(got), 0o644)
				continue
			}
			want, _ := os.ReadFile(golden)
			if got != string(want) {
				t.Errorf("%s mudou; rode UPDATE=1 go test -run TestMessages . e revise\n%s", golden, got)
			}
		}
	}
}

func TestStaticCheck(t *testing.T) {
	src := "component c(a, b = 1) { return a }\nscenario \"x\" {\n let r = http { gett: \"x\", expect { stauts: 200, body.id: strng } }\n check r.staus == 200\n c { d: 1 }\n htp { get: \"x\" }\n sleep { for: 1ms, eventually: 5 }\n log uper(\"a\")\n log '${r}'\n exec { cmd: 'echo ${HOME}' }\n shell { cmd: \"a\" }\n}"
	f, err := lang.Parse("x.soyyo", src)
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, p := range lang.CheckFile(f, engine.Registry()) {
		got = append(got, fmt.Sprintf("%d %s %s", p.Line, p.Code, p.Fix))
		if p.Hint == "" {
			t.Errorf("%s sem dica", p.Code)
		}
	}
	want := []string{"3 action.needs_one_of ", "3 field.unknown get", "3 field.unknown status", "3 name.undefined string", "4 output.unknown status", "5 param.missing ", "5 field.unknown ",
		"6 action.unknown http", "7 field.duration ", "8 function.unknown upper", "9 string.raw_interpolation ", "11 syntax.foreign_word exec"}
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Errorf("deu\n%s", strings.Join(got, "\n"))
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
	for _, w := range []string{"status|200|201", `body.id|"1"|1 (an integer, expected a text)`, "body.falta|string|(no such field", "body.itens[1].p|>0|-1"} {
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

func TestEventuallyWhile(t *testing.T) {
	var n atomic.Int32
	// Cada letra do caminho é a resposta de uma tentativa; a última se repete.
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		seq := r.URL.Path[1:]
		c := seq[min(int(n.Add(1)), len(seq))-1]
		status := map[byte]int{'b': 503, 'e': 500}[c]
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(max(status, 200))
		fmt.Fprintf(w, `{"status":%q}`, map[byte]string{'p': "pending", 'o': "paid", 'r': "refused"}[c])
	}))
	defer srv.Close()
	for _, c := range []struct {
		seq, fields string
		attempts    int
		fail        string // vazio: passa
	}{
		{"ppo", `while: { body.status: "pending" }, expect { body.status: "paid" }`, 3, ""},
		{"ppr", `while: { body.status: "pending" }, expect { body.status: "paid" }`, 3, "stopped after 3 attempts"},
		{"r", `while: { body.status: "pending" }, expect { body.status: "paid" }`, 1, "stopped after 1 attempt "},
		{"bbo", `while: { status: 429 | 503 }`, 3, ""},                         // vale também para o status implícito
		{"be", `while: { status: 503 }`, 2, "stopped after 2 attempts"},        // 500 não é passageiro
		{"o", `while: { status: 200 }, expect { body.status: "paid" }`, 1, ""}, // expect decide primeiro
		{"rro", `expect { body.status: "paid" }`, 3, ""},                       // sem while, repete como sempre
		{"p", `eventually: 60ms, while: { body.status: "pending" }, expect { body.status: "paid" }`, 0, "did not happen within 60ms"},
	} {
		n.Store(0)
		if !strings.Contains(c.fields, "eventually") {
			c.fields = "eventually: 5s, " + c.fields
		}
		t0 := time.Now()
		r := exec1(t, `scenario "x" { http { get: "`+srv.URL+"/"+c.seq+`", every: 5ms, `+c.fields+` } }`, engine.Options{})
		s := r.Suites[0].Scenarios[0].Steps[0]
		if (r.Status == engine.Passed) != (c.fail == "") || !strings.Contains(strings.Join(fails(r), "\n"), c.fail) || c.attempts > 0 && s.Attempts != c.attempts {
			t.Errorf("%s %s: %d tentativas, %v", c.seq, c.fields, s.Attempts, fails(r))
		}
		if time.Since(t0) > 2*time.Second {
			t.Errorf("%s: gastou o prazo à toa", c.seq)
		}
	}

	// Um componente é julgado pelo que devolve, e uma porta fechada ainda pode abrir.
	n.Store(0)
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := l.Addr().String()
	l.Close()
	time.AfterFunc(150*time.Millisecond, func() {
		if l, err := net.Listen("tcp", addr); err == nil {
			go http.Serve(l, srv.Config.Handler)
		}
	})
	r := exec1(t, `component state(u) {
  let r = http { get: u }
  return r.body.status
}
scenario "component" { state { u: "`+srv.URL+`/ppr", eventually: 5s, every: 5ms, while: "pending", expect: "refused" } }
scenario "port opens later" { http { get: "http://`+addr+`/o", eventually: 5s, every: 20ms, while: { status: 503 } } }`, engine.Options{Parallel: 1})
	if r.Status != engine.Passed {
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
	if g := strings.Join(fails(r), "\n"); !strings.Contains(g, "the scenario went over its limit") || !strings.Contains(g, "no answer within 100ms") {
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
		for n := range engine.Registry().Types {
			if !regexp.MustCompile(`["|(]` + n + `["|)]`).Match(b) {
				t.Errorf("%s não conhece o tipo %s", p, n)
			}
		}
	}
}

// Uma ação nativa nova não pode quebrar o arquivo de quem já tinha um plugin com o mesmo nome.
func TestPluginWinsOverNativeAction(t *testing.T) {
	r := exec1(t, `plugin kafka = ["sh", "-c", "echo '{\"mine\": true}'"]
scenario "x" { kafka { topic: "orders", expect { mine: true } } }`, engine.Options{})
	if r.Status != engine.Passed {
		t.Error(fails(r))
	}
}

func TestPluginDoesNotSeeTheEnvironment(t *testing.T) {
	t.Setenv("DATABASE_URL", "postgres://u:segredo@h/db")
	t.Setenv("GITHUB_TOKEN", "segredo")
	r := exec1(t, `plugin show = ["sh", "-c", "printf '{\"env\": \"%s\"}' \"$(env | cut -d= -f1 | tr '\\n' ' ')\""]
scenario "x" { show { expect { env: =~'\bPATH\b' & =~'\bHOME\b' & =~'\bTRACEPARENT\b' & !~'DATABASE_URL|GITHUB_TOKEN' } } }`, engine.Options{})
	if r.Status != engine.Passed {
		t.Error(fails(r))
	}
	// O valor chega quando o teste o passa, e não aparece no relatório.
	r = exec1(t, `plugin echo = ["cat"]
scenario "x" { echo { token: secret(env("GITHUB_TOKEN")), expect { fields.token: "segredo" } } }`, engine.Options{})
	if s := dump(r); r.Status != engine.Passed || strings.Contains(s, "segredo") {
		t.Error(s)
	}
	r = exec1(t, `plugin old = ["sh", "-c", "echo \"KeyError: 'DATABASE_URL'\" >&2; exit 1"]
scenario "x" { old {} }`, engine.Options{})
	if s := dump(r); !strings.Contains(s, `database_url: secret(env(\"DATABASE_URL\"))`) || strings.Contains(s, "segredo") {
		t.Error(s)
	}
}

// Idioma, códigos de saída e mensagens do comando de verdade, como a pessoa usa.
func TestCLI(t *testing.T) {
	bin := filepath.Join(t.TempDir(), "soyyo.exe")
	if out, err := exec.Command("go", "build", "-o", bin, ".").CombinedOutput(); err != nil {
		t.Fatalf("%v %s", err, out)
	}
	ok := write1(t, "ok.soyyo", "var n = 1\nscenario \"x\" { check 1 == 1 }")
	for _, c := range []struct {
		env, args, want string
		code            int
	}{
		{"", "", "readable integration tests", 2},
		{"", "help", "Exit code", 0},
		{"SOYYO_LANG=pt-BR", "help", "Código de saída", 0},
		{"LANG=pt_BR.UTF-8", "help", "Exit code", 0}, // o idioma do sistema não muda a saída
		{"SOYYO_LANG=pt-BR", "help --lang en", "Exit code", 0},
		{"", "--lang pt_BR run " + ok, "PASSOU  1 passou", 0},
		{"", "run " + ok, "PASSED  1 passed", 0},
		{"", "run --lang xx " + ok, "there is no language `xx`\n  hint: available: en, pt-BR", 2},
		{"", "rum", "did you mean `run`?", 2},
		{"", "run --paralel 2 " + ok, "there is no option --paralel\n  hint: did you mean `--parallel`?", 2},
		{"", "run --parallel x " + ok, "`x` does not work for --parallel", 2},
		{"", "run --tag", "--tag needs a value", 2},
		{"", "run --seed a.b " + ok, "`a.b` is not a seed", 2},
		{"", "run --seed abc@2026-12-29 " + ok, "PASSED", 0},
		{"", "run nowhere", "can't find nowhere", 2},
		{"", "run " + ok + ":99999 --tag nothing", "no scenario matched", 2},
		{"", "run " + ok + " --var m=2", "no file declares var m", 0},
		{"", "run " + ok + " --var m", "--var needs name=value", 2},
		{"", "run " + ok + " --report pdf=x", "--report needs type=file", 2},
		{"", "run " + ok + " --max-regression 20%", "needs --baseline", 2},
		{"", "run " + ok + " --baseline " + ok, "is not a JSON report from soyyo", 2},
		{"", "docs", "## Action reference", 0},
		{"SOYYO_LANG=pt", "docs", "## Referência das ações", 0},
	} {
		cmd := exec.Command(bin, strings.Fields(c.args)...)
		cmd.Env = append(slices.DeleteFunc(os.Environ(), func(s string) bool { return strings.HasPrefix(s, "SOYYO_") || strings.HasPrefix(s, "LANG=") }), c.env)
		out, _ := cmd.CombinedOutput()
		if code := cmd.ProcessState.ExitCode(); code != c.code || !strings.Contains(string(out), c.want) {
			t.Errorf("%s soyyo %s: saiu com %d, queria %d e %q:\n%.600s", c.env, c.args, code, c.code, c.want, out)
		}
		if strings.Contains(string(out), ".---.") {
			t.Errorf("soyyo %s: a arte só pode aparecer em um terminal", c.args)
		}
	}
}

// Pastas com _ ficam de fora, a não ser que alguém as peça; e um arquivo quebrado não esconde os outros.
func TestListFolder(t *testing.T) {
	d := t.TempDir()
	for name, src := range map[string]string{"a.soyyo": `scenario "good" { check true }`, "_x/b.soyyo": `scenario "hidden" { check true }`} {
		os.MkdirAll(filepath.Dir(filepath.Join(d, name)), 0o755)
		os.WriteFile(filepath.Join(d, name), []byte(src), 0o644)
	}
	list := func(path string) (string, int) {
		cmd := exec.Command("go", "run", ".", "list", path)
		out, _ := cmd.CombinedOutput()
		return string(out), cmd.ProcessState.ExitCode()
	}
	if out, code := list(d); code != 0 || !strings.Contains(out, "good") || strings.Contains(out, "hidden") {
		t.Errorf("%d %s", code, out)
	}
	if out, _ := list(filepath.Join(d, "_x")); !strings.Contains(out, "hidden") {
		t.Error(out)
	}
	os.WriteFile(filepath.Join(d, "bad.soyyo"), []byte(`scenario "bad" {`), 0o644)
	if out, code := list(d); code == 0 || !strings.Contains(out, "good") || !strings.Contains(out, "bad.soyyo:1") {
		t.Errorf("%d %s", code, out)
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
	for src, want := range map[string]string{
		"let a = [1, 2, ]":                         "let a = [1, 2]",
		"let a = { x: 1, y: 2, }":                  "let a = { x: 1, y: 2 }",
		"let a = len([1],)":                        "let a = len([1])",
		"let a = {\n  x: 1,\n  y: 2, # c\n}":       "let a = {\n  x: 1\n  y: 2  # c\n}",
		"let a = {\n  x: 1, y: 2,\n  z: 3\n}":      "let a = {\n  x: 1, y: 2\n  z: 3\n}",
		"let a = {\n  x: 1\n  , y: 2\n}":           "let a = {\n  x: 1\n  y: 2\n}",
		"let a = [\n  1,\n  2 # c\n]":              "let a = [\n  1,\n  2,  # c\n]",
		"let a = [\n  \"${len([1, 2,])}\"\n]":      "let a = [\n  \"${len([1, 2,])}\",\n]", // dentro de um texto, nada muda
		"let a = [{\n  x: 1,\n}]":                  "let a = [{\n  x: 1\n}]",
		"let a = [\n  1,\n  ...,\n]":               "let a = [\n  1,\n  ...\n]",
		"component c(a, b = 1,) { return a }":      "component c(a, b = 1) { return a }",
		"scenario \"s\" {\n  log 1,\n  log 2\n}":   "scenario \"s\" {\n  log 1\n  log 2\n}",
		"scenario \"s\" {\n  check a,\n  \"b\"\n}": "scenario \"s\" {\n  check a,\n  \"b\"\n}", // esta vírgula separa a mensagem
	} {
		got, err := lang.Format("x", src+"\n")
		if err != nil || got != want+"\n" {
			t.Errorf("%s\n%v\n%s", src, err, got)
		}
		if again, _ := lang.Format("x", got); again != got {
			t.Errorf("instável: %s\n%s", got, again)
		}
	}
	files, _ := filepath.Glob("examples/*.soyyo")
	for _, f := range append(files, "internal/i18n/locales/en/starter.soyyo", "internal/i18n/locales/pt-BR/starter.soyyo", "examples/lib/shop.soyyo", "examples/lib/server.soyyo") {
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
	dir := t.TempDir()
	os.MkdirAll(filepath.Join(dir, "lib"), 0o755)
	shop, _ := os.ReadFile("examples/lib/shop.soyyo")
	os.WriteFile(filepath.Join(dir, "lib/shop.soyyo"), shop, 0o644)
	os.WriteFile(filepath.Join(dir, "lib/pedidos.soyyo"), []byte("component login(user) { return { token: user } }\ncomponent pedido_temporario(token, qtd = 1) { return token }"), 0o644)
	os.Mkdir(filepath.Join(dir, "schemas"), 0o755)
	os.WriteFile(filepath.Join(dir, "schemas/pedido.json"), []byte(`{ "type": "object", "required": ["quantidade"], "properties": { "quantidade": { "type": "integer" } }, "$defs": { "Novo": { "$ref": "#" } } }`), 0o644)
	os.WriteFile(filepath.Join(dir, "schemas/order.json"), []byte(`{ "type": "object", "required": ["quantity"], "properties": { "quantity": { "type": "integer" } }, "$defs": { "New": { "$ref": "#" } } }`), 0o644)
	os.Mkdir(filepath.Join(dir, "api"), 0o755)
	os.WriteFile(filepath.Join(dir, "api/openapi.yaml"), []byte(`openapi: 3.0.3
paths:
  /orders:
    post: { operationId: createOrder, requestBody: { content: { application/json: { schema: { $ref: "#/components/schemas/NewOrder" } } } }, responses: { "201": { description: ok, content: { application/json: { schema: { $ref: "#/components/schemas/Order" } } } } } }
  /orders/{id}:
    parameters: [{ name: id, in: path, required: true }, { name: details, in: query }]
    get: { operationId: getOrder, responses: { "200": { description: ok, content: { application/json: { schema: { $ref: "#/components/schemas/Order" } } } } } }
components:
  schemas:
    NewOrder: { type: object, required: [quantity], properties: { quantity: { type: integer } } }
    Order: { type: object, required: [status], properties: { id: { type: integer }, status: { type: string } } }
    Payment: { type: object, required: [type], properties: { type: { type: string } } }
`), 0o644)
	count := map[string]int{}
	for _, tag := range i18n.Tags() {
		b, _ := os.ReadFile("internal/i18n/locales/" + tag + "/guide.md")
		blocks := regexp.MustCompile("(?s)```soyyo\n(.*?)```").FindAllStringSubmatch(string(b), -1)
		count[tag] = len(blocks)
		for i, m := range blocks {
			p := filepath.Join(dir, fmt.Sprintf("%s-%d.soyyo", tag, i))
			os.WriteFile(p, []byte(m[1]), 0o644)
			f, err := lang.Load(p)
			if err != nil {
				t.Errorf("%s, bloco %d: %v\n%s", tag, i, err, m[1])
				continue
			}
			for _, x := range lang.CheckFile(f, engine.Registry()) {
				t.Errorf("%s, bloco %d: %v", tag, i, x)
			}
		}
	}
	if count["en"] < 5 || count["en"] != count["pt-BR"] {
		t.Errorf("os guias precisam ter os mesmos exemplos: %v", count)
	}
}

func FuzzParse(f *testing.F) {
	for _, p := range []string{"examples/05-http.soyyo", "examples/10-database.soyyo", "examples/04-data-driven.soyyo"} {
		b, _ := os.ReadFile(p)
		f.Add(string(b))
	}
	f.Add("]")
	f.Fuzz(func(t *testing.T, s string) {
		defer time.AfterFunc(5*time.Second, func() { panic("travou: " + strconv.Quote(s)) }).Stop()
		x, err := lang.Parse("f", s)
		if err != nil {
			return
		}
		lang.CheckFile(x, engine.Registry())
		if out, err := lang.Format("f", s); err == nil {
			if _, err := lang.Parse("f", out); err != nil {
				t.Errorf("o formatador quebrou o arquivo: %v", err)
			}
			if again, err := lang.Format("f", out); err != nil || again != out {
				t.Errorf("formatar de novo muda o arquivo: %v\n%q\n%q", err, out, again)
			}
		}
	})
}
