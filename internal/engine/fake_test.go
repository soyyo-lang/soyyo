package engine

import (
	"fmt"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/soyyo-lang/soyyo/internal/lang"
)

var today = time.Date(2026, 12, 29, 0, 0, 0, 0, time.UTC)

const shapes = `
let W = [9, 8, 7, 6, 5, 4, 3, 2]
let Cep = =~'^\d{5}-\d{3}$'
let Address = { city: string, zip: Cep }
let Cpf = check_digits(=~'^\d{9}$', { mod: 11, digits: 2, weights: [11, 10] + W }) & !~'^(0{11}|1{11})$'
let Cnpj = check_digits(=~'^[0-9A-Z]{12}$', { mod: 11, digits: 2, weights: W })
let Imei = check_digits(=~'^\d{14}$', { mod: 10, digits: 1, weights: [1, 2], sum: "digits" })
let Order = { item: string & len(>2 & <20), quantity: int & >0 & <=10, address: Address, note?: string }
`

// value avalia uma expressão com uma semente.
func value(t testing.TB, src string, seed int) (any, error) {
	t.Helper()
	f, err := lang.Parse(filepath.Join(t.TempDir(), "x.soyyo"), shapes+"\nlet x = "+src)
	if err != nil {
		t.Fatalf("%s: %v", src, err)
	}
	e := New(Options{Seed: fmt.Sprint(seed, "@2026-12-29")})
	m := &Module{File: f, vars: map[string]any{}, uses: map[string]*Module{}}
	env := &Env{vars: map[string]any{}, mod: m, eng: e, dice: newDice(&atomic.Bool{}, src, fmt.Sprint(seed))}
	for _, g := range lang.Groups(f.Vars, isTypeName) {
		if err := define(g, func(n string, v any) { m.vars[n] = v }, func(l *lang.VarDecl) (any, error) { return env.eval(l.Val) }); err != nil {
			return nil, err
		}
	}
	return m.vars["x"], nil
}

// O contrato: fake(S) is S, para qualquer forma e semente.
func TestFakeMatchesItsShape(t *testing.T) {
	for _, src := range []string{
		`string`, `int`, `number`, `bool`, `uuid`, `email`, `url`, `date`, `datetime`,
		`int & >5 & <7`, `>0`, `>0 & <=500`, `>=0 & <0.5`, `number & >1 & <1.001`, `int & <-5`, `int & >0 & !=1 & <3`, `>=-3 & <=-1`, `<=0`,
		`int & >=9007199254740993`, `<500ms`, `>1s & <2s`, `<1us`, `>=5s`,
		`"a" | "b" | "c"`, `string | null`, `null | int`, `(int | string) & !=3`, `(int & >5 & <3) | "sobrou"`, `null`, `42`, `"fixo"`,
		`one_of(["a", "b"])`, `one_of(range(5000)) & >4990`, `one_of([Cpf, Cnpj])`, `one_of(["x"]) | "y"`,
		`string & len(3)`, `len(>2 & <5)`, `string & len(<4)`, `string & len(>30)`, `string & len(3 | 5)`, `string & len(0)`, `email & len(<=30)`, `email & len(40)`, `url & len(>50)`,
		`=~'^\d{3}$'`, `=~'\d{3}'`, `=~'^[a-z0-9]+(-[a-z0-9]+)*$' & len(<=40)`, `=~'^[a-z]+$' & len(20)`, `=~'^\d{6}$' & =~'[05]$'`, `=~'^[^@\s]+@x$'`, `=~'(?i)^ab+c?$'`, `=~'^((a+b*)+c*)+$'`, `=~'\bfim$'`, `=~'^.{3,5}$'`, `=~'^\p{Greek}{3}$'`, `=~'^ç\x{1F600}$'`,
		`string & !~'^a'`, `string & contains("meio")`, `string & contains("ção") & contains("x y") & len(20)`, `email & =~'@acme\.com$'`, `email & contains("ana")`, `string & !=""`, `string & !("a" | "b")`,
		`date & >="1950-01-01" & <="1950-01-03"`, `date & >"2026-02-27" & <"2026-03-01"`, `date & >="2030-01-01"`, `datetime & <"2020-01-01T00:00:00Z"`, `datetime & >="2026-12-29"`, `datetime & >now() & <now(60 * 24h)`, `datetime & <now(-1h)`, `datetime & >"2026-12-29T10:00:00-03:00" & <"2026-12-29T10:00:05-03:00"`, `date & >now()`,
		`[...int]`, `[int, string]`, `[1, ...string]`, `[...{ id: int }] & len(5)`, `[...int] & len(>=2)`, `[...int] & contains(7)`, `list & contains("a")`, `[...string] & contains("a") & contains("b") & len(2)`, `[]`, `[...int] & len(0)`, `[...int] & !len(1)`,
		`Order`, `Order & { quantity: >8 }`, `Order + { id: int }`, `{ a: Address | null, b?: any }`, `exact({ a: int })`, `{ a: 1, b: { c: [int] } }`, `{ x: absent, y: int }`, `{ a.b.c: int, a.b.d: string }`, `{}`,
		`Cpf`, `Cnpj`, `Imei`, `format("###.###.###-##", Cpf)`, `format("##/##", string & len(4))`, `Cpf | Cnpj`,
	} {
		for seed := range 60 {
			v, err := value(t, "[fake("+src+"), "+src+"]", seed)
			if err != nil {
				t.Errorf("%s (semente %d): %v", src, seed, err)
				break
			}
			l := v.([]any)
			if d, _ := Match(l[1], l[0], "", lang.Pos{}); len(d) > 0 {
				t.Errorf("%s (semente %d): gerou %s: %+v", src, seed, Repr(l[0]), d)
				break
			}
			if b, err := marshal(l[0]); err != nil {
				t.Errorf("%s: %s não vira JSON: %v", src, b, err)
				break
			}
		}
	}
}

// Condições sobre o mesmo campo quase sempre se contradizem: sortear sem olhar as outras levaria uma eternidade.
func TestFakeManyConditions(t *testing.T) {
	join := func(first, each string) string {
		for i := range 20 {
			first += " & " + strings.ReplaceAll(each, "#", fmt.Sprint(i))
		}
		return first
	}
	const cond = `(({ k?: "t#" } & { f#: int }) | !{ k?: "t#" })`
	for _, src := range []string{
		join(`{ k: "t0" | "t7" | "t19" }`, cond), join(`{ k: "t3" }`, cond), join(`{ k: "outro" }`, cond), join(`{ k: "t0" | "t7", b: "x" | "y" }`, `(!{ k?: "t#", b: "x" } | { f#: int })`), join(`{ k: string }`, cond),
		join(`{ k: "t0" | "t7" }`, `(!{ k?: "t#" } | { f#: int })`), join(`{ a: { k: "t3" } }`, `({ a: { k: "t#" }, f#: int } | !{ a: { k: "t#" } })`),
		join(`{ k: int }`, `(({ a#: "x" } & { f#: int }) | { a#: string & !"x" })`),
	} {
		for seed := range 20 {
			v, err := value(t, "[fake("+src+"), "+src+"]", seed)
			if err != nil {
				t.Errorf("%.80s (semente %d): %.200v", src, seed, err)
				break
			}
			if l := v.([]any); !accepts(l[1], l[0]) {
				t.Errorf("%.80s (semente %d): gerou %s", src, seed, Repr(l[0]))
				break
			}
		}
	}
	for _, src := range []string{join(`{ k: string }`, `({ f#: int & >5 & <3 } | { g#: int & >5 & <3 })`), join(`{ k: string }`, `({ f#: int } | { g#: int })`) + ` & { z: int & >5 & <3 }`} {
		if v, err := value(t, "fake("+src+")", 1); err == nil || explain(err).Code != "fake.impossible" {
			t.Errorf("%.80s: devia ser impossível, e deu %v, %.200v", src, v, err)
		}
	}
}

func TestFakeDefaults(t *testing.T) {
	for src, want := range map[string]string{
		`string`: `=~'^[a-z]{8}$'`, `int`: `int & >=1 & <=1000`, `number`: `>=1 & <=1000`, `email`: `=~'^[a-z]{8}@example\.com$'`, `url`: `=~'^https://example\.com/[a-z]{8}$'`,
		`date`: `date & >="2025-12-29" & <"2026-12-29"`, `datetime`: `datetime & >="2025-12-29" & <"2026-12-29"`, `[...int]`: `len(>=1 & <=3)`, `string | null`: `string`,
		`int & >=18`: `<=1018`, `<=500`: `int & >=1`, `{ a?: int, b?: any }`: `exact({ a: int })`, `=~'^[^@\s]{5}$'`: `=~'^[A-Za-z0-9]{5}$'`,
	} {
		for seed := range 100 {
			v, err := value(t, "[fake("+src+"), "+want+"]", seed)
			if err != nil {
				t.Fatalf("%s: %v", src, err)
			}
			if l := v.([]any); !accepts(l[1], l[0]) {
				t.Errorf("%s: gerou %s, fora de %s", src, Repr(l[0]), want)
				break
			}
		}
	}
	n := map[any]int{}
	for seed := range 3000 {
		v, _ := value(t, `fake("a" | "b" | "c")`, seed)
		n[v]++
	}
	for k, c := range n {
		if c < 800 || c > 1200 {
			t.Errorf("sorteio desigual: %v saiu %d de 3000", k, c)
		}
	}
}

func TestFakeSetsFields(t *testing.T) {
	for _, c := range [][2]string{
		{`fake(Order, { quantity: -1 })`, `{ item: string, quantity: -1, address: Address }`},
		{`fake(Order, { address: { city: "Recife" } })`, `{ address: exact({ city: "Recife", zip: Cep }) }`},
		{`fake(Order, { address.city: "Recife" })`, `{ address: exact({ city: "Recife", zip: Cep }) }`},
		{`fake(Order, { address: { zip: absent } })`, `{ address: exact({ city: string }) }`},
		{`fake(Order, { address: absent })`, `{ item: string, address: absent }`},
		{`fake(Order, { address: null })`, `{ address: null }`},
		{`fake(Order, { address: {} })`, `{ address: Address }`},
		{`fake(Order, { address: exact({}) })`, `{ address: exact({}) }`},
		{`fake(Order, { address: exact({ city: "Recife" }) })`, `{ address: exact({ city: "Recife" }) }`},
		{`fake(Order, { quantity: int & >100, note: absent })`, `{ quantity: >100, note: absent }`},
		{`fake({ tags: [...string] }, { tags: ["a"] })`, `exact({ tags: ["a"] })`},
		{`fake({ a: Address | null }, { a: { city: "x" } })`, `{ a: { city: "x", zip: Cep } }`},
		{`fake({ k: "a", n: int } | { k: "b", s: string }, { s: "z" })`, `exact({ k: "b", s: "z" })`},
		{`fake(Order & { quantity: >8 }, { quantity: 1 })`, `{ quantity: 1 }`},
		{`fake({ a: string }, { a: { b: 1 } })`, `exact({ a: exact({ b: 1 }) })`},
	} {
		for seed := range 20 {
			v, err := value(t, "["+c[0]+", "+c[1]+"]", seed)
			if err != nil {
				t.Errorf("%s: %v", c[0], err)
				break
			}
			l := v.([]any)
			if d, _ := Match(l[1], l[0], "", lang.Pos{}); len(d) > 0 {
				t.Errorf("%s: gerou %s: %+v", c[0], Repr(l[0]), d)
				break
			}
		}
	}
}

func TestFakeErrors(t *testing.T) {
	for src, want := range map[string]string{
		`fake(any)`: "fake.vague", `fake({ a: { b: list } })`: "a.b", `fake(object)`: "fake.vague", `fake([...])`: "fake.vague", `fake(absent)`: "fake.vague", `fake(!1)`: "fake.vague",
		`fake(int & >5 & <3)`: "fake.impossible", `fake(int & string)`: "fake.impossible", `fake({ a: =~'^\d{6}$' & =~'^12345678$' })`: " in a", `fake([1] & len(3))`: "fake.impossible",
		`fake(Order, { adress: absent })`: "did you mean `address`", `fake(Order, { address: { zpi: absent } })`: "address.zpi", `fake(string, { a: 1 })`: "fake.not_object",
		`fake(Order, 3)`: "function.argument", `fake()`: "function.usage", `fake(string & len(>2000000))`: "fake.too_big",
		`one_of([])`: "one_of.empty", `format("abc", "x")`: "format.no_marks", `format("##", "abc")`: "format.size", `format("##", 12)`: "function.argument",
		`check_digits(string, { mod: 11 })`: "check_digits.option", `check_digits(string, { mod: 97, weights: [1] })`: "2..11", `check_digits(string, { peso: [1] })`: "check_digits.unknown", `check_digits(string, { weigths: [1] })`: "did you mean `weights`",
	} {
		_, err := value(t, src, 1)
		if err == nil {
			t.Errorf("%s: deveria falhar", src)
			continue
		}
		x := explain(err)
		if s := x.Code + " " + x.Text + " " + x.Hint; !strings.Contains(s, want) {
			t.Errorf("%s: %s, sem %q", src, s, want)
		}
	}
}

func TestCheckDigits(t *testing.T) {
	for src, ok := range map[string]bool{
		`"52998224725" is Cpf`: true, `"52998224726" is Cpf`: false, `"11111111111" is Cpf`: false, `"529.982.247-25" is Cpf`: false, `12 is Cpf`: false,
		`"11222333000181" is Cnpj`: true, `"12ABC34501DE35" is Cnpj`: true, `"12ABC34501DE36" is Cnpj`: false, `"490154203237518" is Imei`: true, `"490154203237519" is Imei`: false,
		`"529.982.247-25" is format("###.###.###-##", Cpf)`: true, `"529-982.247-25" is format("###.###.###-##", Cpf)`: false, `format("###.###.###-##", "52998224725") == "529.982.247-25"`: true,
		`"4006381333931" is check_digits(=~'^\d{12}$', { mod: 10, weights: [1, 3] })`: true, `"12345678900" is check_digits(=~'^\d{10}$', { weights: W })`: true,
	} {
		if v, err := value(t, src, 1); err != nil || v != ok {
			t.Errorf("%s = %v, %v", src, v, err)
		}
	}
	c, _ := value(t, `Cpf`, 1)
	if d, _ := Match(c, "52998224799", "cpf", lang.Pos{}); len(d) != 1 || !strings.Contains(d[0].Hint, "25") {
		t.Errorf("faltou dizer os dígitos certos: %+v", d)
	}
}

func BenchmarkFakeOrder(b *testing.B) {
	v, _ := value(b, "Order", 1)
	d := newDice(&atomic.Bool{}, "b")
	for b.Loop() {
		if _, err := fake(v, nil, d, today); err != nil {
			b.Fatal(err)
		}
	}
}

func TestDatesCompareByInstant(t *testing.T) {
	for src, ok := range map[string]bool{
		`"2026-12-29T10:00:00-03:00" > "2026-12-29T12:00:00Z"`: true, `"2026-12-29T10:00:00-03:00" >= "2026-12-29T13:00:00Z"`: true, `"2026-12-29T10:00:00-03:00" < "2026-12-29T13:00:00.5Z"`: true,
		`"2026-12-29T10:00:00.1Z" < "2026-12-29T10:00:00.12Z"`: true, `"2026-12-29" < "2026-12-30"`: true, `"b" > "a"`: true, `"2026-12-29Tabc-not-a-date" < "2026-12-29Tabd-not-a-date"`: true,
		`now(24h) > now(23h)`: true, `now(-1h) < now()`: true, `now(1h) is datetime`: true, `60 * 24h == 24h * 60`: true, `1.5 * 2s == 3s`: true,
	} {
		if v, err := value(t, src, 1); err != nil || v != ok {
			t.Errorf("%s = %v, %v", src, v, err)
		}
	}
	for src, want := range map[string]string{`now("1h")`: "function.argument", `now(60)`: "function.argument", `now(1h, 2h)`: "function.usage"} {
		if _, err := value(t, src, 1); err == nil || explain(err).Code != want {
			t.Errorf("%s: %v, esperava %s", src, err, want)
		}
	}
}
