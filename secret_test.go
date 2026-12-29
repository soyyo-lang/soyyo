package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/soyyo-lang/soyyo/internal/engine"
	"github.com/soyyo-lang/soyyo/internal/report"
)

const hiddenTok = "s3cr3t-tok-91827"

// shown é tudo o que alguém pode ver de uma execução.
func shown(t *testing.T, r *engine.Result) string {
	t.Helper()
	b, err := json.Marshal(r)
	if err != nil {
		t.Fatal(err)
	}
	var c strings.Builder
	con := &report.Console{W: &c, Verbose: true}
	for _, su := range r.Suites {
		for _, s := range su.Scenarios {
			con.Done(su, s)
		}
	}
	return string(b) + c.String()
}

func TestSecretShapeHidesTheValue(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("content-type", "application/json")
		tok := `"` + hiddenTok + `"`
		switch r.URL.Path {
		case "/ok":
			w.Write([]byte(`{"token":` + tok + `,"n":1}`))
		case "/500":
			w.WriteHeader(500)
			w.Write([]byte(`{"token":` + tok + `}`))
		case "/list":
			w.Write([]byte(`{"items":["a-first-one",` + tok + `],"n":1}`))
		case "/other":
			w.Write([]byte(`{"access_token":` + tok + `,"expires_in":3600,"n":1}`))
		case "/object":
			w.Write([]byte(`{"token":{"value":` + tok + `},"n":1}`))
		case "/text":
			w.Header().Set("content-type", "text/plain")
			w.Write([]byte("token=" + hiddenTok))
		case "/pin":
			w.Write([]byte(`{"pin":90817263}`))
		case "/null":
			w.Write([]byte(`{"token":null,"why":"no session yet"}`))
		case "/denied":
			w.WriteHeader(401)
			w.Write([]byte(`{"error":"wrong password"}`))
		}
	}))
	defer srv.Close()
	for _, c := range []struct{ name, path, expect, want string }{
		{"passa", "/ok", `body.token: secret(string)`, ""},
		{"não passa na forma", "/ok", `body.token: secret(string & len(<3))`, "a text with 16 characters, hidden by secret"},
		{"outra parte falha", "/ok", `body: { n: 2, token: secret(string) }`, `"actual":"1"`},
		{"status implícito", "/500", `body.token: secret(string)`, `"actual":"500"`},
		{"primeiro lado de &", "/ok", `body.token: int & secret(string)`, ""},
		{"segunda alternativa", "/ok", `body.token: string | secret(string)`, ""},
		{"negação", "/ok", `body.token: !secret(string)`, ""},
		{"lista", "/list", `body.items: [...secret(string & len(<3))]`, "hidden by secret"},
		{"lista de tamanho errado", "/list", `body.items: [secret(string)]`, ""},
		{"lista curta", "/list", `body.items: [string, secret(string), string, ...string]`, ""},
		{"contains", "/list", `body.items: contains(secret("x" | "y"))`, ""},
		{"contains em texto", "/text", `body: contains(secret(=~"^z"))`, ""},
		{"exact", "/ok", `body: exact({ token: secret(string) })`, ""},
		{"opcional presente", "/ok", `body: { token?: secret(int) }`, "hidden by secret"},
		{"opcional ausente", "/ok", `body: { other?: secret(int), n: 2, token: secret(string) }`, `"actual":"1"`},
		{"format", "/ok", `body.token: format("################", secret(string)) & len(1)`, ""},
		{"número", "/pin", `body.pin: secret(string)`, "an integer, hidden by secret"},
		{"campo com outro nome", "/other", `body.token: secret(string)`, "access_token (string), expires_in (int)"},
		{"campo com outro nome, e outra falha", "/other", `body: { n: 2, access_token: "x", token: secret(string) }`, "values hidden"},
		{"objeto no lugar do texto", "/object", `body.token: secret(string)`, "{token: {value: string}, n: int}"},
		{"resposta que não é JSON", "/text", `body: { token: secret(string) }`, "a text with 22 characters"},
		{"null não esconde a palavra", "/null", `body: { token: secret(string), why: "x" }`, "no session yet"},
		{"resposta de erro explica", "/denied", `body.token: secret(string)`, "wrong password"},
		{"resposta de erro esperada", "/denied", `status: 401, body.token: secret(string)`, "wrong password"},
	} {
		src := "scenario \"x\" {\n  http { get: \"" + srv.URL + c.path + "\", expect { " + c.expect + " } }\n}"
		r := exec1(t, src, engine.Options{})
		s := shown(t, r)
		if strings.Contains(s, hiddenTok) || strings.Contains(s, "90817263") {
			t.Errorf("%s: o segredo apareceu:\n%s", c.name, s)
		}
		if !strings.Contains(s, c.want) && !strings.Contains(s, strings.ReplaceAll(c.want, `"`, `\"`)) {
			t.Errorf("%s: faltou %q em:\n%s", c.name, c.want, s)
		}
	}
	// fora de um expect
	for name, body := range map[string]string{
		"check is":          `check r.body is { token: secret(int) }`,
		"is dentro de &&":   "let ok = r.body is { token: secret(int) }\n  check ok",
		"passo seguinte":    "check r.body is { token: secret(string) }\n  log \"token ${r.body.token}\"",
		"while":             `http { get: "` + srv.URL + `/ok", eventually: 20ms, every: 1ms, while: { body.token: secret(int) }, expect { body.n: 2 } }`,
		"eventually":        `http { get: "` + srv.URL + `/ok", eventually: 20ms, every: 1ms, expect { body: { n: 2, token: secret(string) } } }`,
		"fake":              "log \"${fake({ password: secret(\"" + hiddenTok + "\" | \"" + hiddenTok + "\") }).password}\"",
		"componente":        `login { expect { token: secret(int) } }`,
		"check campo troca": `check r.body is { access: secret(string), token: int }`,
	} {
		r := exec1(t, "component login() {\n  let r = http { get: \""+srv.URL+"/ok\" }\n  return r.body\n}\nscenario \"x\" {\n  let r = http { get: \""+srv.URL+"/ok\" }\n  "+body+"\n}", engine.Options{})
		s := shown(t, r)
		if name == "check campo troca" { // o passo http, sem secret, mostra a resposta; a falha do check, não
			s = ""
			for _, f := range fails(r) {
				s += f
			}
		}
		if name == "fake" { // o arquivo tem o texto; só o log importa
			s = strings.Join(logs(r), "\n")
		}
		if strings.Contains(s, hiddenTok) {
			t.Errorf("%s: o segredo apareceu:\n%s", name, s)
		}
	}
}

func TestSecretOfPlainValues(t *testing.T) {
	r := exec1(t, `scenario "x" {
  let nothing = secret(null)
  let yes = secret(true)
  let short = secret("a" + "b")
  let empty = secret("")
  log "null true ab string"
}`, engine.Options{})
	if l := logs(r); r.Status != engine.Passed || len(l) != 1 || l[0] != "null true ab string" {
		t.Error(l, fails(r))
	}
	for src, want := range map[string]string{
		`let o = { a: 1 } log secret(o)`:                          "secret.whole",
		`let o = json("[1]") log secret(o)`:                       "secret.whole",
		`let S = object check {} is secret(S)`:                    "secret.whole",
		`let S = [...string] check [] is secret(S)`:               "secret.whole",
		`let S = { a: int } check { a: 1 } is secret(S | string)`: "secret.whole",
	} {
		r := exec1(t, "scenario \"x\" {\n  "+strings.NewReplacer(" log", "\n  log", " check", "\n  check").Replace(src)+"\n}", engine.Options{})
		if s := shown(t, r); !strings.Contains(s, want) {
			t.Errorf("%s: faltou %s em %s", src, want, s)
		}
	}
}

func TestSecretStaticCheck(t *testing.T) {
	for src, want := range map[string]string{
		`secret({ a: 1 })`: "secret.whole", `secret([1])`: "secret.whole", `secret(object)`: "secret.whole", `secret(any)`: "secret.whole", `secret(absent)`: "secret.whole",
		`secret(User)`: "secret.whole", `secret(string | list)`: "secret.whole", `len(secret(string))`: "secret.in_len", `secret("ab")`: "secret.short",
		`secret("")`: "", `secret("abc")`: "", `secret(string & len(>10))`: "", `secret(Token)`: "", `[...secret(string)]`: "", `secret(env("X", ""))`: "", `len(secret("abcdef"))`: "",
	} {
		_, probs, err := load([]string{write1(t, "x.soyyo", "let User = { a: string }\nlet Token = string & len(>3)\nscenario \"s\" {\n  let x = "+src+"\n  log to_json([1])\n}\n")})
		if err != nil {
			t.Fatal(err)
		}
		got := ""
		for _, p := range probs {
			got += p.Code
		}
		if got != want {
			t.Errorf("%s: %q, esperava %q", src, got, want)
		}
	}
}

func TestShortSecretWarns(t *testing.T) {
	p := write1(t, "x.soyyo", "scenario \"s\" {\n  let x = secret(\"a\" + \"b\")\n  log \"ok\"\n}\n")
	files, _, err := load([]string{p})
	if err != nil {
		t.Fatal(err)
	}
	e := engine.New(engine.Options{})
	e.Run(t.Context(), files)
	if s := e.ShortSecrets(); len(s) != 1 || !strings.HasSuffix(s[0], "x.soyyo:2") {
		t.Error(s)
	}
}

// A chave dos passos mais lentos vem do texto do arquivo, e não do valor já limpo.
func TestSecretInStepKeys(t *testing.T) {
	long := strings.Repeat("x", 30)
	src := `before { exec { cmd: ["echo", "` + hiddenTok + `"] } }
scenario "first" {
  exec { cmd: ["echo", "` + hiddenTok + `"] }
  exec "with ` + hiddenTok + `" { cmd: ["echo", "a"] }
  exec { cmd: ["echo", "` + long + `", "` + hiddenTok + `"] }
}
scenario "marks it later" {
  let k = secret("` + hiddenTok + `")
  exec { cmd: ["echo", secret("` + hiddenTok + `")] }
}
suite "S" { serial: true }`
	r := exec1(t, src, engine.Options{Parallel: 1})
	if r.Status != engine.Passed {
		t.Fatal(fails(r))
	}
	b, _ := json.Marshal(r.StepStats)
	for _, su := range r.Suites {
		for _, s := range su.Scenarios {
			engine.Walk(s.Steps, func(x *engine.Step) { b = append(b, "\n"+x.Key...) })
		}
	}
	s := string(b)
	if strings.Contains(s, "s3cr") { // nem um pedaço, no corte de 60 caracteres
		t.Errorf("o segredo apareceu em uma chave:\n%s", s)
	}
	if strings.ContainsAny(s, "\uFDD0\uFDD1") {
		t.Errorf("sobrou a marca do corte:\n%q", s)
	}
	if !strings.Contains(s, "with ***") {
		t.Errorf("a chave perdeu o resto do texto:\n%s", s)
	}
	// Sem segredo, a chave não muda: é por ela que --baseline compara.
	r = exec1(t, "scenario \"x\" {\n  exec { cmd: [\"echo\", \"plain\"] }\n}", engine.Options{})
	if k := r.StepStats[0].Key; k != `x › exec ["echo", "plain"]` {
		t.Errorf("chave: %q", k)
	}
}
