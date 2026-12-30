package engine

import (
	"strings"
	"testing"
	"time"

	"github.com/soyyo-lang/soyyo/internal/lang"
)

const cyclic = `1
let No = { nome: string, filhos: [...No] }
let Lista = { v: int, prox: Lista | null }
let Opcional = { v: int, sub?: Opcional }
let Arvore = { v: int, esq: Arvore | null, dir: Arvore | null }
let Json = string | number | bool | null | [...Json]
let A = { nome: string, b?: B }
let Id = int & >0
let B = { id: Id, as: [...A] }
let Folha = { tipo: "folha", v: int }
let Galho = Folha | Ramo
let Ramo = { tipo: "ramo", itens: [...Galho] }
let Base = { nome: string, sub: absent }
let Menu = Base + { sub: [...Menu] & len(<4) }
let Exato = exact({ n: int, itens: [...Exato] })
let Dois = { itens: [...Dois] & len(2) }
let Sessao = { token: secret(string), outras: [...Sessao] }
let x = `

func TestFakeRecursive(t *testing.T) {
	for _, s := range []string{"No", "Lista", "Opcional", "Arvore", "Json", "A", "B", "Galho", "Ramo", "Menu", "Exato", "Sessao", "No & { nome: len(3) }", "[...A] & len(2)", "No | Lista"} {
		for seed := range 40 {
			v, err := value(t, cyclic+"[fake("+s+"), "+s+"]", seed)
			if err != nil {
				t.Errorf("%s (semente %d): %v", s, seed, err)
				break
			}
			l := v.([]any)
			if d, _ := Match(l[1], l[0], "", lang.Pos{}); len(d) > 0 {
				t.Errorf("%s (semente %d): gerou %s: %+v", s, seed, Repr(l[0]), d)
				break
			}
			if b, _ := marshal(l[0]); len(b) > 20000 {
				t.Errorf("%s (semente %d): gerou %d bytes", s, seed, len(b))
			}
		}
	}
	// Condições que se contradizem em cada nível: pode não achar, mas não pode travar.
	for _, src := range []string{`let P = { f: P | Q | !P, g?: [...P & Q] & contains(Q) }
let Q = { f: (P & { f: string }) | (Q & !{ f: P }), h: contains(!{ f: Q }) | null }`, `let P = [((P | P) & (P | 1)) | Q]
let Q = P | [...{ f: [...P], g?: { h: P } }]`} {
		value(t, "1\n"+src+"\nlet x = [fake(P | null), fake(Q | null)]", 1)
	}
	if _, err := value(t, cyclic+"fake(Dois)", 1); err == nil || explain(err).Code != "fake.endless" {
		t.Errorf("Dois não termina, e deu %v", err)
	}
}

// As partes desta forma dobravam a cada nível, até acabar a memória.
func TestFakeRecursiveParts(t *testing.T) {
	const src = `let A = (C & "x")
let B = [[D]]
let C = { f0: { f0?: { f0?: (string & C), f1: [...B], f2?: ({ g: D } + { f0: A }) }, f1?: { f0: { f0?: 1, f1?: C, f2: D } } }, f1?: { f0: [!bool], f1: { f0: (bool | C), f1: [D] }, f2?: [{ f0: D, f1?: null, f2: 1 }] } }
let D = ((contains(!bool) | [...(D | int)]) & ((C | (B & B)) | { f0?: { f0: "x", f1?: bool, f2?: C }, f1: { f0?: string, f1?: null, f2?: bool }, f2: { f0: C, f1: B, f2?: D } }))
let x = `
	start := time.Now()
	value(t, "1\n"+src+"fake(D)", 1) // pode não achar um valor, mas tem de parar
	if d := time.Since(start); d > 20*time.Second {
		t.Errorf("levou %v", d)
	}
}

func TestMatchRecursive(t *testing.T) {
	for _, c := range [][3]string{ // forma, valor, onde está o erro
		{"No", `{ nome: "a", filhos: [{ nome: "b", filhos: [{ nome: 1, filhos: [] }] }] }`, "filhos[0].filhos[0].nome"},
		{"Lista", `{ v: 1, prox: { v: 2, prox: { v: "x", prox: null } } }`, "prox.prox.v"},
		{"A", `{ nome: "a", b: { id: 1, as: [{ nome: "b", b: { id: 0, as: [] } }] } }`, "b.as[0].b.id"},
		{"Lista", `{ v: 1, prox: 3 }`, "prox"},
		{"Exato", `{ n: 1, itens: [{ n: 1, itens: [], extra: 1 }] }`, "itens[0].extra"},
		{"No.filhos", `[{ nome: 1, filhos: [] }]`, "[0].nome"},
		{"Json", `[1, ["a", [null]]]`, ""},
		{"Galho", `{ tipo: "ramo", itens: [{ tipo: "folha", v: 1 }] }`, ""},
	} {
		v, err := value(t, cyclic+"["+c[0]+", "+c[1]+"]", 1)
		if err != nil {
			t.Fatal(err)
		}
		d, _ := Match(v.([]any)[0], v.([]any)[1], "", lang.Pos{})
		var at []string
		for _, m := range d {
			at = append(at, m.Path)
		}
		if got := strings.Join(at, " "); got != c[2] {
			t.Errorf("%s com %s: erro em %q, e devia ser em %q", c[0], c[1], got, c[2])
		}
	}
	// Uma cadeia longa não pode custar o dobro a cada nível.
	long := "null"
	for range 60 {
		long = `{ v: "x", prox: ` + long + ` }`
	}
	deep := "null"
	for range 60 {
		deep = `{ v: 1, a: ` + deep + ` }`
	}
	if v, err := value(t, "1\nlet P = { v: string, a: S } | { v: bool, a: S } | { v: int, a: S }\nlet S = P | null\nlet x = "+deep+" is P", 1); err != nil || v != true {
		t.Errorf("deu %v %v", v, err)
	}
	v, err := value(t, cyclic+"["+long+" is Lista, Lista]", 1)
	if err != nil {
		t.Fatal(err)
	}
	if l := v.([]any); l[0] != false || Repr(l[1]) != "{ v: int, prox: Lista | null }" {
		t.Errorf("deu %s", Repr(v))
	}
}

func TestRecursiveSecret(t *testing.T) {
	v, err := value(t, cyclic+`[Sessao, { token: "abcdef", outras: [{ tokn: "ghijkl", outras: [] }] }]`, 1)
	if err != nil {
		t.Fatal(err)
	}
	mm, _, lost := matchHidden(v.([]any)[0], v.([]any)[1], "", lang.Pos{})
	if !lost || len(mm) != 1 || strings.Contains(mm[0].Got, "ghijkl") {
		t.Errorf("lost=%v %+v", lost, mm)
	}
}

func TestRecursionCheck(t *testing.T) {
	for src, want := range map[string]string{
		`let N = { n: N }`: "let.endless", `let N = [N]`: "let.endless_list", "let A = { b: B }\nlet B = { a: A }": "let.endless", `let N = { a: { b: N | { c: N } } }`: "let.endless",
		`let N = N | int`: "let.own_value", `let n = n + 1`: "let.own_value", `let n = "${n}"`: "let.own_value", `var N = { n?: N }`: "let.own_value", `let N = { a: fake(N) }`: "let.own_value", `let N = { a?: N.a }`: "let.own_value",
		"let A = B | int\nlet B = A | string": "let.own_value", "let A = { b: B }\nlet B = int": "name.later", `let N = { n: M }`: "name.undefined",
		`let N = { n?: N }`: "", `let N = { n: N | null }`: "", `let N = [...N]`: "", `let N = { n: absent | N }`: "", "let A = { b?: B }\nlet B = { a: A }": "", `let N = { n: [...N] & len(<3) }`: "", `let date = { d: date }`: "",
		"let A = { b?: B }\nlet B = A + { c: int }": "", `let N = !{ n: N }`: "", "let B = { x: int }\nlet N = B + { n?: N }": "",
		"scenario \"a\" {\n let N = { n: N }\n log N\n}": "let.endless", "scenario \"a\" {\n let N = { n?: N }\n let v = 1\n let v = v + 1\n log [N, v]\n}": "", "scenario \"a\" {\n let v = v.a\n log v\n}": "let.own_value",
	} {
		f, err := lang.Parse("x.soyyo", src)
		if err != nil {
			t.Fatalf("%s: %v", src, err)
		}
		var got []string
		for _, p := range lang.CheckFile(f, Registry()) {
			got = append(got, p.Code)
		}
		if strings.Join(got, " ") != want {
			t.Errorf("%s: deu %v, e devia ser %q", src, got, want)
		}
	}
}
