package main

import (
	"context"
	"os"
	"regexp"
	"strings"
	"testing"

	"github.com/soyyo-lang/soyyo/internal/engine"
	"github.com/soyyo-lang/soyyo/internal/lang"
)

const seeded = `suite "S"

let shared = uuid()

before {
  let once = random_string(6)
}

component noisy() {
  let x = fake(string)
  return { x: x }
}

scenario "first" {
  log "first ${uuid()}"
}

scenario "case ${c}" for c in [1, 2, 3] {
  repeat: 2
  let a = fake({ id: uuid, n: int, day: date })
  parallel {
    let p = noisy {}
    let q = noisy {}
  }
  let r = noisy for i in range(2) {}
  log "case ${c} ${shared} ${once} ${to_json(a)} ${p.x} ${q.x} ${to_json(r)} ${random_int(1, 1000000)} ${random_string(8)}"
}
`

func onlyLogs(r *engine.Result) string {
	var o []string
	for _, su := range r.Suites {
		for _, s := range su.Scenarios {
			o = append(o, logs(&engine.Result{Suites: []*engine.Suite{{Scenarios: []*engine.Scenario{s}}}})...)
		}
	}
	return strings.Join(o, "\n")
}

func TestSeedRepeatsTheData(t *testing.T) {
	path := write1(t, "s.soyyo", seeded)
	run := func(at string, o engine.Options) (string, *engine.Result) {
		t.Helper()
		files, probs, err := load([]string{at})
		if err != nil || len(probs) > 0 {
			t.Fatal(err, probs)
		}
		r := engine.New(o).Run(context.Background(), files)
		if r.Status != engine.Passed {
			t.Fatal(fails(r))
		}
		return onlyLogs(r), r
	}
	first, r := run(path, engine.Options{Parallel: 1})
	again, _ := run(path, engine.Options{Parallel: 8, Seed: r.Seed})
	if first != again {
		t.Errorf("a mesma semente deu dados diferentes:\n%s\n\n%s", first, again)
	}
	if other, _ := run(path, engine.Options{Parallel: 1}); other == first {
		t.Error("sem --seed, os dados deveriam mudar")
	}
	l := strings.Split(first, "\n")
	if len(l) != 7 {
		t.Fatalf("esperava 7 linhas: %q", l)
	}
	if one, _ := run(path+":21", engine.Options{Seed: r.Seed}); one != strings.Join(l[1:], "\n") { // sem o primeiro cenário
		t.Errorf("escolher um cenário mudou os dados:\n%s\n\n%s", first, one)
	}
	if m, _ := run(path, engine.Options{Seed: r.Seed, Match: regexp.MustCompile("case 2")}); m != strings.Join(l[3:5], "\n") {
		t.Errorf("--match mudou os dados:\n%s\n\n%s", first, m)
	}
	seen := map[string]bool{}
	for _, x := range l[1:] {
		f := strings.Fields(x)
		if seen[f[4]] || f[5] == f[6] {
			t.Errorf("dados repetidos entre casos ou ramos: %s", x)
		}
		seen[f[4]] = true
	}
}

// Dois arquivos iguais em pastas diferentes não podem disputar os mesmos registros.
func TestSeedDependsOnTheFile(t *testing.T) {
	src := "scenario \"x\" { log uuid() }"
	a, b := write1(t, "a.soyyo", src), write1(t, "a.soyyo", src)
	var out []string
	for _, p := range []string{a, b} {
		f, err := lang.Load(p)
		if err != nil {
			t.Fatal(err)
		}
		out = append(out, onlyLogs(engine.New(engine.Options{Seed: "abc"}).Run(context.Background(), []*lang.File{f})))
	}
	if out[0] == "" || out[0] == out[1] {
		t.Error(out)
	}
}

// Quantas vezes um passo tentou não muda o que vem depois dele.
func TestSeedIgnoresAttempts(t *testing.T) {
	dir := t.TempDir()
	path := write1(t, "a.soyyo", `component try() {
  let n = uuid()
  exec { cmd: ["sh", "-c", "test -e `+dir+`/ok || { touch `+dir+`/ok; exit 1; }"] }
}
scenario "x" {
  try { eventually: 5s, every: 1ms }
  log uuid()
}`)
	run := func(ready bool) string {
		os.Remove(dir + "/ok")
		if ready {
			os.WriteFile(dir+"/ok", nil, 0o644)
		}
		f, err := lang.Load(path)
		if err != nil {
			t.Fatal(err)
		}
		r := engine.New(engine.Options{Seed: "abc@2026-01-01"}).Run(context.Background(), []*lang.File{f})
		if r.Status != engine.Passed {
			t.Fatal(fails(r))
		}
		return onlyLogs(r)
	}
	if a, b := run(true), run(false); a != b {
		t.Errorf("%s != %s", a, b)
	}
}

func TestFailureSaysHowToRepeat(t *testing.T) {
	r := exec1(t, "scenario \"uses\" {\n  check fake(int) == 0\n}\nscenario \"does not\" {\n  check 1 == 2\n}\n", engine.Options{Repeat: 2})
	s := r.Suites[0].Scenarios
	if !strings.HasSuffix(s[0].Rerun, "t.soyyo:1 --seed "+r.Seed+" --repeat 2") {
		t.Errorf("rerun: %q", s[0].Rerun)
	}
	if s[2].Rerun != "" {
		t.Errorf("este cenário não sorteia nada: %q", s[2].Rerun)
	}
	if r = exec1(t, "before { check fake(int) == 0 }\nscenario \"x\" { log \"a\" }", engine.Options{}); r.Suites[0].Rerun == "" {
		t.Error("a falha do before também precisa dizer como repetir")
	}
	for _, x := range []string{"a b", "abc@ontem", "abc@2026-13-01", "@2026-01-01"} {
		if _, _, err := engine.Seed(x); err == nil {
			t.Errorf("%q deveria ser recusada", x)
		}
	}
}

func TestFakeStaticCheck(t *testing.T) {
	lib := "let Address = { city: string, zip: string }\n"
	for src, want := range map[string]string{
		`let x = fake(C, { adress: absent })`:                    "fake.unknown_field",
		`let x = fake(C, { address: { zpi: absent } })`:          "fake.unknown_field",
		`let x = fake(C + { more: int }, { mroe: 1 })`:           "fake.unknown_field",
		`let x = fake(l.Address, { zpi: 1 })`:                    "fake.unknown_field",
		`let x = fake(C, 1)`:                                     "function.argument",
		`let x = fake()`:                                         "function.usage",
		`let x = now(60)`:                                        "function.argument",
		`let x = now(1h, 2h)`:                                    "function.usage",
		`let x = now(2 * 24h)`:                                   "",
		`let x = now(-1h)`:                                       "",
		`let x = one_of("a")`:                                    "function.argument",
		`let x = fake(C, { address: { zip: absent }, name: 1 })`: "",
		`let x = fake(C, { address.zip: absent })`:               "",
		`let C2 = env("X", {}) let x = fake(C2, { a: 1 })`:       "",
	} {
		dir := t.TempDir()
		os.WriteFile(dir+"/l.soyyo", []byte(lib), 0o644)
		p := dir + "/x.soyyo"
		os.WriteFile(p, []byte("use \"l.soyyo\" as l\nlet C = { name: string, address: l.Address }\nscenario \"s\" {\n  "+strings.ReplaceAll(src, " let x", "\n  let x")+"\n  log x\n}\n"), 0o644)
		_, probs, err := load([]string{p})
		if err != nil {
			t.Fatal(err)
		}
		got := ""
		for _, x := range probs {
			got += x.Code
		}
		if got != want {
			t.Errorf("%s: %q, esperava %q %v", src, got, want, probs)
		}
	}
}
