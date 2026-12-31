package lsp

import (
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/soyyo-lang/soyyo/internal/engine"
	"github.com/soyyo-lang/soyyo/internal/lang"
)

// project grava os arquivos em uma pasta e devolve um servidor com ela aberta.
func project(t *testing.T, files map[string]string) (*server, string) {
	t.Helper()
	dir := t.TempDir()
	for p, s := range files {
		os.MkdirAll(filepath.Dir(filepath.Join(dir, p)), 0o755)
		os.WriteFile(filepath.Join(dir, p), []byte(s), 0o644)
	}
	return &server{reg: engine.Registry(), docs: map[string]*doc{}, good: map[string]*lang.File{}, roots: []string{dir}}, dir
}

// apply devolve só os arquivos que mudaram.
func apply(t *testing.T, s *server, dir string, res any) map[string]string {
	t.Helper()
	out := map[string]string{}
	if res == nil {
		return out
	}
	for uri, l := range res.(map[string]any)["changes"].(map[string][]textEdit) {
		p := toPath(uri)
		d := s.text(p)
		slices.SortFunc(l, func(a, b textEdit) int { return d.offset(b.Range.Start) - d.offset(a.Range.Start) })
		text, last := d.text, len(d.text)+1
		for _, e := range l {
			a, b := d.offset(e.Range.Start), d.offset(e.Range.End)
			if b > last {
				t.Fatalf("trocas sobrepostas em %s", p)
			}
			text, last = text[:a]+e.NewText+text[b:], a
		}
		r, _ := filepath.Rel(dir, p)
		out[filepath.ToSlash(r)] = text
	}
	return out
}

func TestRename(t *testing.T) {
	const lib = "let Order = { id: int, item: string }\ncomponent login(user, pass = \"x\") {\n  let r = http { post: \"/login\", body: { user: user, pass: pass }, expect { body: { token: string } } }\n  return { token: r.body.token }\n}\n"
	const use = "use \"lib/auth.soyyo\" as auth\n"
	for _, x := range []struct {
		name, src, to string
		want          map[string]string // o que muda; vazio quando deve recusar
		err           string
	}{
		{"variável local e texto com acento", "let base = 1\nscenario \"é😀 ${base}\" {\n  let ba|se = 2\n  log \"é😀 ${base}\"\n}\nscenario \"b\" { log base }\n", "url",
			map[string]string{"t.soyyo": "let base = 1\nscenario \"é😀 ${base}\" {\n  let url = 2\n  log \"é😀 ${url}\"\n}\nscenario \"b\" { log base }\n"}, ""},
		{"forma de outro arquivo", use + "scenario \"a\" { log fake(auth.Or|der) }\n", "Purchase",
			map[string]string{"t.soyyo": use + "scenario \"a\" { log fake(auth.Purchase) }\n", "lib/auth.soyyo": strings.Replace(lib, "Order", "Purchase", 1)}, ""},
		{"componente", use + "scenario \"a\" { auth.lo|gin { user: \"a\" } }\n", "enter",
			map[string]string{"t.soyyo": use + "scenario \"a\" { auth.enter { user: \"a\" } }\n", "lib/auth.soyyo": strings.Replace(lib, "component login", "component enter", 1)}, ""},
		{"parâmetro", use + "scenario \"a\" { auth.login { us|er: \"a\" } }\n", "email",
			map[string]string{"t.soyyo": use + "scenario \"a\" { auth.login { email: \"a\" } }\n", "lib/auth.soyyo": strings.Replace(strings.Replace(lib, "login(user", "login(email", 1), "user: user", "user: email", 1)}, ""},
		{"campo devolvido por um componente segue até a resposta", use + "scenario \"a\" {\n  let s = auth.login { user: \"a\", expect { token: string } }\n  log s.to|ken\n}\n", "key",
			map[string]string{"t.soyyo": use + "scenario \"a\" {\n  let s = auth.login { user: \"a\", expect { key: string } }\n  log s.key\n}\n", "lib/auth.soyyo": strings.Replace(lib, "return { token", "return { key", 1)}, ""},
		{"campo de uma forma", use + "let Big = auth.Order + { id: 5 }\nlet Other = { id: 1 }\nscenario \"a\" {\n  let o = fake(auth.Order, { i|d: 1 })\n  let r = http { post: \"/o\", body: o, expect { body: auth.Order } }\n  check r.body.id == o.id\n  log Big.id\n  log Other.id\n}\n", "code",
			map[string]string{"t.soyyo": use + "let Big = auth.Order + { code: 5 }\nlet Other = { id: 1 }\nscenario \"a\" {\n  let o = fake(auth.Order, { code: 1 })\n  let r = http { post: \"/o\", body: o, expect { body: auth.Order } }\n  check r.body.code == o.code\n  log Big.code\n  log Other.id\n}\n", "lib/auth.soyyo": strings.Replace(lib, "{ id: int", "{ code: int", 1)}, ""},
		{"colunas de uma tabela", "scenario \"n ${c.na|me}\" for c in [\n  { name: \"a\", ok: true },\n  { name: \"b\", ok: false },\n] { log c.ok }\n", "title",
			map[string]string{"t.soyyo": "scenario \"n ${c.title}\" for c in [\n  { title: \"a\", ok: true },\n  { title: \"b\", ok: false },\n] { log c.ok }\n"}, ""},
		{"campo de uma forma que cita a si mesma", "let No = { nome: string, filhos: [...No] }\nscenario \"a\" {\n  let L = { v: int, prox?: L }\n  log fake(No).filhos[0].filhos[0].no|me\n  log fake(L).prox.prox.v\n}\n", "titulo",
			map[string]string{"t.soyyo": "let No = { titulo: string, filhos: [...No] }\nscenario \"a\" {\n  let L = { v: int, prox?: L }\n  log fake(No).filhos[0].filhos[0].titulo\n  log fake(L).prox.prox.v\n}\n"}, ""},
		{"nome de uma forma que cita a si mesma, em um cenário", "scenario \"a\" {\n  let N|o = { v: int, prox?: No }\n  log No\n}\n", "Item",
			map[string]string{"t.soyyo": "scenario \"a\" {\n  let Item = { v: int, prox?: Item }\n  log Item\n}\n"}, ""},
		{"campo com hífen ganha aspas", "let H = { a|b: 1 }\nlet x = H.ab\n", "x-id", map[string]string{"t.soyyo": "let H = { \"x-id\": 1 }\nlet x = H.\"x-id\"\n"}, ""},
		{"caminho com ponto e pluck", "scenario \"a\" {\n  let r = http { get: \"/\", expect { body.items: [...{ s|ku: string }] } }\n  log pluck(r.body.items, \"sku\")\n  log r.body.items.0.sku\n}\n", "code",
			map[string]string{"t.soyyo": "scenario \"a\" {\n  let r = http { get: \"/\", expect { body.items: [...{ code: string }] } }\n  log pluck(r.body.items, \"code\")\n  log r.body.items.0.code\n}\n"}, ""},
		{"módulo com as", use + "scenario \"a\" { log au|th.Order }\n", "conta", map[string]string{"t.soyyo": "use \"lib/auth.soyyo\" as conta\nscenario \"a\" { log conta.Order }\n"}, ""},
		{"módulo sem as", "use \"lib/auth.soyyo\"\nscenario \"a\" { log au|th.Order }\n", "conta", map[string]string{"t.soyyo": "use \"lib/auth.soyyo\" as conta\nscenario \"a\" { log conta.Order }\n"}, ""},
		{"plugin", "plugin sm|s = \"./x\"\nscenario \"a\" { sms { to: 1 } }\n", "msg", map[string]string{"t.soyyo": "plugin msg = \"./x\"\nscenario \"a\" { msg { to: 1 } }\n"}, ""},
		{"componente recebe dois objetos e usa o campo", "component c(p) { log p.id }\nscenario \"a\" {\n  c { p: { i|d: 1 } }\n  c { p: { id: 2 } }\n}\n", "code",
			map[string]string{"t.soyyo": "component c(p) { log p.code }\nscenario \"a\" {\n  c { p: { code: 1 } }\n  c { p: { code: 2 } }\n}\n"}, ""},

		{"nome já usado no mesmo lugar", "let a = 1\nscenario \"x\" {\n  let b| = 2\n  log a + b\n}\n", "a", nil, "change the meaning"},
		{"nome já usado por fora", "let a| = 1\nscenario \"x\" {\n  let b = 2\n  log a + b\n}\n", "b", nil, "change the meaning"},
		{"campo repetido", "let A = { a|: 1, b: 2 }\n", "b", nil, "change the meaning"},
		{"nome de tipo em uso", "let a| = 1\nlet B = { x: uuid, y: a }\n", "uuid", nil, "change the meaning"},
		{"componente com nome de ação", "component c|() { log 1 }\n", "http", nil, "would cause an error"},
		{"nome inválido", "let a| = 1\n", "a b", nil, "can't be used as a name"},
		{"palavra da linguagem", "let a| = 1\nlet b = a\n", "true", nil, "change the meaning"},
		{"campo do Soyyo", "scenario \"a\" {\n  let r = http { get: \"/\", expect { status: 200 } }\n  log r.sta|tus\n}\n", "x", nil, "Soyyo or a plugin"},
		{"campo que o auth entende", "let A = { bea|rer: \"x\" }\nscenario \"a\" { http { get: \"/\", auth: A } }\n", "x", nil, "Soyyo or a plugin"},
		{"campo que vem de fora", "scenario \"a\" {\n  let r = http { get: \"/\" }\n  log r.body.i|d\n}\n", "x", nil, "comes from outside"},
		{"caminho do use", "use \"lib/au|th.soyyo\"\n", "x", nil, "name of a file"},
		{"palavra-chave", "sce|nario \"a\" { log 1 }\n", "x", nil, "no name to change"},
		{"arquivo com erro", "let a| = 1\nlet = 2\n", "x", nil, "has an error on line 2"},
	} {
		t.Run(x.name, func(t *testing.T) {
			i := strings.Index(x.src, "|")
			src := x.src[:i] + x.src[i+1:]
			s, dir := project(t, map[string]string{"t.soyyo": src, "lib/auth.soyyo": lib})
			d := s.text(filepath.Join(dir, "t.soyyo"))
			res, err := s.rename(d, d.pos(i), x.to)
			if x.err != "" {
				if err == nil || !strings.Contains(explain(err), x.err) {
					t.Fatalf("%v, queria %q", err, x.err)
				}
				return
			}
			if err != nil {
				t.Fatal(explain(err))
			}
			if got := apply(t, s, dir, res); !maps.Equal(got, x.want) {
				t.Errorf("ficou\n%v\nqueria\n%v", got, x.want)
			}
		})
	}
}

const apiYAML = `openapi: 3.0.3
info:
  title: Shop
  description: The shop API
paths:
  /orders/{id}:
    parameters: [{ name: id, in: path, required: true, description: Its number, schema: { type: integer } }]
    put:
      operationId: changeOrder
      summary: Changes an order
      parameters: [{ name: dry, in: query, schema: { type: boolean } }]
      requestBody: { content: { application/json: { schema: { $ref: '#/components/schemas/Order' } } } }
      responses:
        200: { description: ok, content: { application/json: { schema: { $ref: '#/components/schemas/Order' } } } }
        404: { description: no }
components:
  schemas:
    Order:
      type: object
      description: An order
      required: [id]
      properties:
        id: { type: integer, description: The number }
        note: { type: string, nullable: true }
    Order-Item: { type: object, properties: { sku: { type: string } } }
`

const orderSchema = `{
  "description": "An order",
  "type": "object",
  "required": ["id", "status"],
  "properties": {
    "id": { "type": "integer", "description": "The number of the order" },
    "status": { "enum": ["NEW", "PAID"] },
    "customer": { "type": "object", "properties": { "name": { "type": "string" }, "e-mail": { "type": "string" } } },
    "items": { "type": "array", "items": { "$ref": "#/$defs/Item" } }
  },
  "if": { "properties": { "status": { "const": "PAID" } } },
  "then": { "required": ["paid_at"], "properties": { "paid_at": { "type": "string", "format": "date-time" } } },
  "$defs": {
    "Item": { "type": "object", "description": "One line", "required": ["sku"], "properties": { "sku": { "type": "string" }, "price": { "type": "number", "minimum": 0 } } },
    "Pay": { "oneOf": [{ "type": "object", "properties": { "card": { "type": "string" } } }, { "type": "object", "properties": { "pix": { "type": "string" } } }] },
    "not-a-name": {}
  }
}`

// O que vem do esquema não pode ser trocado só nos testes: eles passariam a conferir outro campo.
func TestRenameSchema(t *testing.T) {
	for src, want := range map[string]string{
		"let o = fake(order, { i|d: 1 })\n":                                             "`id` comes from `order.json`",
		"let o = fake(order)\nlet i = o.i|d\n":                                          "`id` comes",
		"let o = fake(order.It|em)\n":                                                   "`Item` comes",
		"let o = fake(order, { paid|_at: \"x\" })\n":                                    "`paid_at` comes",
		"let o = fake(order, { customer: { na|me: \"x\" } })\n":                         "`name` comes",
		"let o = fake(order.Pay, { pi|x: \"x\" })\n":                                    "`pix` comes",
		"let o = fake(order).items\nlet s = o[0].sk|u\n":                                "`sku` comes",
		"scenario \"a\" { api.change|Order { url: \"\", path: { id: 1 } } }\n":          "`changeOrder` comes from `api.yaml`",
		"let o = fake(api.changeOrder.request, { i|d: 1 })\n":                           "`id` comes from `api.yaml`",
		"let o = fake(api.changeOrder.response.200)\nlet i = o.i|d\n":                   "`id` comes from `api.yaml`",
		"scenario \"a\" { api.\"PUT /ord|ers/{id}\" { url: \"\", path: { id: 1 } } }\n": "`PUT /orders/{id}` comes from `api.yaml`",
		"scenario \"a\" { api.changeOrder { url: \"\", path: { i|d: 1 } } }\n":          "`id` comes from `api.yaml`",
		"scenario \"a\" { api.changeOrder { url: \"\", path.i|d: 1 } }\n":               "`id` comes from `api.yaml`",
		"let P = order & { i|d: >5 }\n":                                                 "`id` comes",
		"let o = fake(ord|er)\n":                                                        "",
		"let o|o = fake(order)\n":                                                       "",
		"let o = fake(order)\nlet n = { id: 1, ot|her: o.id }\n":                        "",
	} {
		s, dir := project(t, map[string]string{"order.json": orderSchema, "api.yaml": apiYAML})
		src = "use \"order.json\" as order\nuse \"api.yaml\" as api\n" + src
		i := strings.Index(src, "|")
		p := filepath.Join(dir, "t.soyyo")
		d := &doc{uri: toURI(p), path: p, text: src[:i] + src[i+1:]}
		s.docs[d.uri] = d
		res, err := s.rename(d, d.pos(i), "novo")
		if want == "" {
			if err != nil {
				t.Errorf("%s: %v", src, explain(err))
			} else if got := apply(t, s, dir, res); len(got) != 1 {
				t.Errorf("%s: mudou %v", src, got)
			}
		} else if err == nil || !strings.HasPrefix(err.Error(), want) {
			t.Errorf("%s: %v", src, err)
		}
	}
}

func TestMoveSchema(t *testing.T) {
	files := map[string]string{"schemas/order.json": orderSchema, "a.soyyo": "use \"schemas/order.json\"\nlet o = fake(order.Item)\n", "b.soyyo": "use \"schemas/order.json\" as x\nlet o = fake(x)\n"}
	s, dir := project(t, files)
	got := apply(t, s, dir, s.moveFiles(map[string]string{filepath.Join(dir, "schemas/order.json"): filepath.Join(dir, "api/pedido.json")}))
	want := map[string]string{"a.soyyo": "use \"api/pedido.json\"\nlet o = fake(pedido.Item)\n", "b.soyyo": "use \"api/pedido.json\" as x\nlet o = fake(x)\n"}
	if !maps.Equal(got, want) {
		t.Errorf("deu %q", got)
	}
}

func TestMoveFiles(t *testing.T) {
	files := map[string]string{
		"lib/auth.soyyo":  "let A = { a: 1 }\ncomponent login() { log 1 }\n",
		"lib/data.csv":    "a\n1\n",
		"a.soyyo":         "use \"lib/auth.soyyo\"\nlet d = file(\"lib/data.csv\")\nscenario \"a ${auth.A}\" { auth.login {} }\n",
		"b.soyyo":         "use \"./lib/auth.soyyo\" as x\nlet conta = 1\nscenario \"b\" { x.login {} }\n",
		"c.soyyo":         "use \"lib/auth.soyyo\"\nlet conta = 1\nscenario \"c\" { auth.login {} }\n",
		"broken.soyyo":    "use \"lib/auth.soyyo\"\nlet = 1\n",
		"deep/test.soyyo": "use \"../lib/auth.soyyo\" as x\nscenario \"d\" {\n  log \"${len(file(\"../lib/data.csv\"))}\"\n  http { post: \"/\", multipart: { f: \"@../lib/data.csv\", t: \"../lib/data.csv\" } }\n}\n",
	}
	for _, x := range []struct {
		name, from, to string
		want           map[string]string
	}{
		{"renomear um módulo", "lib/auth.soyyo", "lib/conta.soyyo", map[string]string{
			"a.soyyo":         "use \"lib/conta.soyyo\"\nlet d = file(\"lib/data.csv\")\nscenario \"a ${conta.A}\" { conta.login {} }\n",
			"b.soyyo":         strings.Replace(files["b.soyyo"], "auth", "conta", 1),
			"c.soyyo":         "use \"lib/conta.soyyo\" as auth\nlet conta = 1\nscenario \"c\" { auth.login {} }\n", // conta já é outra coisa ali
			"broken.soyyo":    "use \"lib/conta.soyyo\" as auth\nlet = 1\n",
			"deep/test.soyyo": strings.Replace(files["deep/test.soyyo"], "auth", "conta", 1),
		}},
		{"nome de arquivo que não serve de nome", "lib/auth.soyyo", "lib/my-auth.soyyo", map[string]string{
			"a.soyyo":         strings.Replace(files["a.soyyo"], "auth.soyyo\"", "my-auth.soyyo\" as auth", 1),
			"b.soyyo":         strings.Replace(files["b.soyyo"], "auth", "my-auth", 1),
			"c.soyyo":         strings.Replace(files["c.soyyo"], "auth.soyyo\"", "my-auth.soyyo\" as auth", 1),
			"broken.soyyo":    strings.Replace(files["broken.soyyo"], "auth.soyyo\"", "my-auth.soyyo\" as auth", 1),
			"deep/test.soyyo": strings.Replace(files["deep/test.soyyo"], "auth", "my-auth", 1),
		}},
		{"mover um teste", "deep/test.soyyo", "test.soyyo", map[string]string{"deep/test.soyyo": strings.ReplaceAll(strings.Replace(files["deep/test.soyyo"], ", t: \"../", ", t: \"KEEP", 1), "../", "")}},
		{"mover uma pasta", "lib", "shared/lib", map[string]string{
			"a.soyyo":         strings.ReplaceAll(files["a.soyyo"], "\"lib/", "\"shared/lib/"),
			"b.soyyo":         strings.ReplaceAll(files["b.soyyo"], "./lib/", "./shared/lib/"),
			"c.soyyo":         strings.ReplaceAll(files["c.soyyo"], "\"lib/", "\"shared/lib/"),
			"broken.soyyo":    strings.ReplaceAll(files["broken.soyyo"], "\"lib/", "\"shared/lib/"),
			"deep/test.soyyo": strings.Replace(strings.ReplaceAll(files["deep/test.soyyo"], "../lib/", "../shared/lib/"), "t: \"../shared/", "t: \"../", 1),
		}},
		{"mover um arquivo que ninguém usa", "a.soyyo", "z.soyyo", map[string]string{}},
	} {
		t.Run(x.name, func(t *testing.T) {
			s, dir := project(t, files)
			got := apply(t, s, dir, s.moveFiles(map[string]string{filepath.Join(dir, x.from): filepath.Join(dir, x.to)}))
			for p, w := range x.want {
				x.want[p] = strings.Replace(w, "KEEP", "../", 1)
			}
			for p := range files {
				if got[p] != x.want[p] {
					t.Errorf("%s ficou\n%s\nqueria\n%s", p, got[p], x.want[p])
				}
			}
		})
	}
}

// Todo nome dos exemplos troca por um nome novo; plan recusa se o resultado mudar de sentido ou tiver erro novo.
func TestRenameEverything(t *testing.T) {
	root, _ := filepath.Abs("../../examples")
	s := &server{reg: engine.Registry(), docs: map[string]*doc{}, good: map[string]*lang.File{}, roots: []string{root}}
	x := newIndex(s.workspace(filepath.Join(root, "a")), s.reg, s.read)
	if len(x.broken) > 0 {
		t.Fatal(x.broken)
	}
	done, n := map[*name]bool{}, 0
	for a, m := range x.names {
		g := m.root()
		if done[g] || !g.declared || g.owned || slices.ContainsFunc(g.at, func(a site) bool { return lang.IsSchema(a.path) }) {
			continue
		}
		done[g] = true
		n++
		if _, err := s.plan(x, g, "novo_nome"); err != nil {
			t.Errorf("%s:%d:%d %s: %v", filepath.Base(a.path), a.line, a.col, g.text, explain(err))
		}
	}
	if n < 100 {
		t.Errorf("só %d nomes", n)
	}
	t.Log(n, "nomes")
}

const oldYAML = `swagger: "2.0"
paths:
  /items:
    post:
      operationId: add
      parameters:
        - { name: item, in: body, schema: { $ref: '#/definitions/Item' } }
        - { name: dry, in: query, type: boolean }
      responses:
        201: { description: ok, schema: { $ref: '#/definitions/Item' } }
definitions:
  Item:
    { type: object, required: [sku], properties: { sku: { type: string } } }
`

func TestSchemaInEditor(t *testing.T) {
	const use = "use \"schemas/order.json\"\nuse \"lib.soyyo\" as lib\nlet Plain = { id: int, sub?: { x: 1 } }\n"
	for _, x := range []struct{ src, has, not, hover, def string }{
		{"let o = fake(order.|)\n", "Item Pay \"not-a-name\"", "", "", ""},
		{"let o = fake(order.It|em)\n", "Item", "", "One line", "order.json:14:5"},
		{"let o = fake(or|der)\n", "order", "", "An order", "order.json:1:1"},
		{"let o = fake(order, { | })\n", "id status customer items paid_at", "name", "", ""},
		{"let o = fake(order, { id: 1, | })\n", "status", "id", "", ""},
		{"let o = fake(order, { customer: { | } })\n", "name \"e-mail\"", "id", "", ""},
		{"let o = fake(order, { i|d: 1 })\n", "id", "", "The number of the order", "order.json:6:5"},
		{"let o = fake(order.Item, { pr|ice: 1 })\n", "price", "", "price?: number & >=0", ""},
		{"let o = fake(order.Pay, { | })\n", "card pix", "", "", ""},
		{"let o = fake(Plain, { s|ub: { x: 1 } })\n", "sub", "", "sub?: { x: 1 }", "t.soyyo:3:24"},
		{"let o = fake(lib.Order, { | })\n", "id", "", "", ""},
		{"scenario \"a\" {\n  let Plain = { y: 1 }\n  let o = fake(Plain, { | })\n}\n", "y", "id", "", ""},
		{"scenario \"a\" {\n  let r = fake(order)\n  check r is { | }\n}\n", "id status paid_at", "sku", "", ""},
		{"scenario \"a\" {\n  let r = fake(order)\n  check r is { id: 1, st| }\n}\n", "status", "id", "", ""},
		{"scenario \"a\" {\n  let r = fake(order)\n  check r is { items: [{ | }] }\n}\n", "sku price", "id", "", ""},
		{"scenario \"a\" {\n  let r = fake(order)\n  check r.customer == { | }\n}\n", "name", "id", "", ""},
		{"scenario \"a\" {\n  let r = fake(order)\n  check r is { id: | }\n}\n", "int absent uuid", "", "", ""},
		{"scenario \"a\" {\n  http { get: \"/\", expect { body: order & { | } } }\n}\n", "id status", "headers", "", ""},
		{"scenario \"a\" {\n  http { get: \"/\", expect { body: order.Item & { pr|ice: 1 } } }\n}\n", "price", "", "price?: number & >=0", ""},
		{"scenario \"a\" {\n  http { get: \"/\", expect { body: { items: [...order.Item & { | }] } } }\n}\n", "price sku", "", "", ""},
		{"let P = { id: | }\n", "int uuid", "", "", ""},
		{"let P = Plain + { | }\n", "id sub", "", "", ""},
		{"scenario \"a\" {\n  let r = 1\n  check r |\n}\n", "is in", "order uuid r", "", ""},
		{"scenario \"a\" {\n  let r = 1\n  check r is |\n}\n", "int order", "is", "", ""},
		{"scenario \"a\" for c |\n", "in", "is order", "", ""},
		{"scenario \"a\" {\n  http \"x\" |\n}\n", "for", "is order", "", ""},
		{"scenario \"a\" {\n  http { get: \"/\", auth: { | } }\n}\n", "bearer basic", "ca", "", ""},
		{"scenario \"a\" {\n  http { get: \"/\", tls: { ca: 1, | } }\n}\n", "cert key", "ca bearer", "", ""},
		{"scenario \"a\" {\n  let sent = fake(order)\n  log sent.items[0].|\n}\n", "sku price", "id", "", ""},
		{"scenario \"a\" {\n  let sent = fake(order)\n  log sent.items[0].sk|u\n}\n", "sku", "", "sku: string", ""},
		{"scenario \"a\" {\n  let l = [fake(order)]\n  log \"${l[len(l) - 1].customer.|}\"\n}\n", "name", "", "", ""},
		{"scenario \"a\" {\n  let l = { x: fake(order) }\n  log l[\"x\"].|\n}\n", "status", "", "", ""},
		{"scenario \"a\" {\n  check fake(order) |\n}\n", "is", "order", "", ""},
		{"scenario \"a\" {\n  http { get: \"/\" } |\n}\n", "", "is for order", "", ""},
		{"use \"schemas/api.yaml\" as api\nscenario \"a\" {\n  api.|\n}\n", "changeOrder", "Order", "", ""},
		{"use \"schemas/api.yaml\" as api\nscenario \"a\" {\n  let r = api.|\n}\n", "changeOrder Order", "", "", ""},
		{"use \"schemas/api.yaml\" as api\nscenario \"a\" {\n  |\n}\n", "api http", "order", "", ""},
		{"use \"schemas/api.yaml\" as api\nscenario \"a\" {\n  api.change|Order { }\n}\n", "changeOrder", "", "**PUT /orders/{id}**", "api.yaml:9:20"},
		{"use \"schemas/api.yaml\" as api\nscenario \"a\" {\n  api.changeOrder { | }\n}\n", "url path query body auth expect eventually", "get put insecure2", "", ""},
		{"use \"schemas/api.yaml\" as api\nscenario \"a\" {\n  api.changeOrder { path: { | } }\n}\n", "id", "dry", "", ""},
		{"use \"schemas/api.yaml\" as api\nscenario \"a\" {\n  api.changeOrder { path: { i|d: 1 } }\n}\n", "id", "", "Its number", "api.yaml:7:18"},
		{"use \"schemas/api.yaml\" as api\nscenario \"a\" {\n  api.changeOrder { query: { | } }\n}\n", "dry", "id", "", ""},
		{"use \"schemas/api.yaml\" as api\nscenario \"a\" {\n  api.changeOrder { auth: { | } }\n}\n", "bearer", "", "", ""},
		{"use \"schemas/api.yaml\" as api\nscenario \"a\" {\n  api.changeOrder { url: \"x\", expect { | } }\n}\n", "status body", "", "", ""},
		{"use \"schemas/api.yaml\" as api\nscenario \"a\" {\n  let r = api.changeOrder { url: \"x\", path: { id: 1 } }\n  log r.|\n}\n", "status body headers", "id", "", ""},
		{"use \"schemas/api.yaml\" as api\nscenario \"a\" {\n  let r = api.changeOrder { url: \"x\", path: { id: 1 } }\n  log r.body.|\n}\n", "id note", "status", "", ""},
		{"use \"schemas/api.yaml\" as api\nscenario \"a\" {\n  let r = api.changeOrder { url: \"x\", path: { id: 1 } }\n  log r.body.i|d\n}\n", "id", "", "The number", "api.yaml:23:9"},
		{"use \"schemas/api.yaml\" as api\nscenario \"a\" {\n  api.\"|\"\n}\n", "PUT~/orders/{id}", "changeOrder Order", "", ""},
		{"use \"schemas/api.yaml\" as api\nscenario \"a\" {\n  let r = api.\"PUT /or|", "PUT~/orders/{id}", "changeOrder Order", "", ""},
		{"use \"schemas/api.yaml\" as api\nscenario \"a\" {\n  api.\"PUT /or|ders/{id}\" { url: 1 }\n}\n", "PUT~/orders/{id}", "", "**PUT /orders/{id}**", "api.yaml:8:5"},
		{"use \"schemas/api.yaml\" as api\nscenario \"a\" {\n  api.\"PUT /orders/{id}\" { | }\n}\n", "url path query body", "get", "", ""},
		{"use \"schemas/api.yaml\" as api\nscenario \"a\" {\n  api.\"PUT /orders/{id}\" \"x\" { path: { | } }\n}\n", "id", "dry", "", ""},
		{"use \"schemas/api.yaml\" as api\nscenario \"a\" {\n  let r = api.\"PUT /orders/{id}\" { url: \"x\", path: { id: 1 } }\n  log r.body.|\n}\n", "id note", "status", "", ""},
		{"use \"schemas/api.yaml\" as api\nscenario \"a\" {\n  let r = api.\"PUT /orders/{id}\" { url: \"x\", path: { id: 1 } }\n  log r.|\n}\n", "status body", "id", "", ""},
		{"use \"schemas/api.yaml\" as api\nscenario \"a\" {\n  log api.\"|\"\n}\n", "", "PUT", "", ""},
		{"use \"schemas/api.yaml\" as api\nlet o = fake(api.change|)\n", "changeOrder Order", "", "", ""},
		{"use \"schemas/api.yaml\" as api\nlet o = fake(api.changeOrder.|)\n", "request response.200", "Order", "", ""},
		{"use \"schemas/api.yaml\" as api\nlet o = fake(api.changeOrder.response.|)\n", "200", "request response.200", "", ""},
		{"use \"schemas/api.yaml\" as api\nlet o = fake(api.\"PUT /orders/{id}\".|)\n", "request response.200", "Order", "", ""},
		{"use \"schemas/api.yaml\" as api\nlet o = fake(api.changeOrder.requ|est)\n", "request", "", "id: int", "api.yaml:12:61"},
		{"use \"schemas/api.yaml\" as api\nlet o = fake(api.changeOrder.response.2|00)\n", "200", "", "note?: string | null", "api.yaml:14:72"},
		{"use \"schemas/api.yaml\" as api\nlet o = fake(api.changeOrder.request, { | })\n", "id note", "status", "", ""},
		{"use \"schemas/api.yaml\" as api\nlet o = fake(api.\"PUT /orders/{id}\".request, { | })\n", "id note", "", "", ""},
		{"use \"schemas/api.yaml\" as api\nscenario \"a\" {\n  let r = 1\n  check r is api.changeOrder.response.200 & { | }\n}\n", "id note", "", "", ""},
		{"use \"schemas/api.yaml\" as api\nscenario \"a\" {\n  let r = fake(api.changeOrder.response.200)\n  log r.|\n}\n", "id note", "", "", ""},
		{"let C = check_digits(string, { | })\n", "mod weights", "", "", ""},
		{"let C = check_digits(string, { we|ights: [1] })\n", "weights", "", "check_digits", ""},
		{"component c() {\n  do|c: \"x\"\n  return 1\n}\n", "doc", "", "doc", ""},
		{"component c() {\n  return 1\n}\nsuite \"x\" { ta|gs: [\"a\"] }\n", "tags", "", "tags", ""},
		{"scenario \"a\" {\n  http { post: \"/\", body: fake(order, { | }) }\n}\n", "id status", "headers", "", ""},
		{"scenario \"a\" {\n  let sent = fake(order.Item)\n\n  log sent.|\n}\n", "sku price", "id http", "", ""},
		{"scenario \"a\" {\n  let sent = fake(order)\n  log \"${sent.customer.|}\"\n}\n", "name", "id e-mail", "", ""},
		{"scenario \"a\" {\n  let sent = fake(order)\n  check sent.items.0.s| == 1\n}\n", "sku", "id", "", ""},
		{"scenario \"a\" {\n  let sent = fake(order)\n  check sent.i|d == 1\n}\n", "id", "", "The number of the order", "order.json:6:5"},
		{"scenario \"a\" {\n  let sent = fake(Plain, { id: 1 })\n  check sent.sub.|\n  let = 1\n}\n", "", "", "", ""},
		{"scenario \"a\" {\n  let r = http { get: \"/\", expect { body: order } }\n  check r.body.|\n}\n", "id status", "headers", "", ""},
		{"scenario \"a\" {\n  let r = http { get: \"/\", expect { body: Plain } }\n  check r.|\n}\n", "body status headers", "id", "", ""},
		{"scenario \"a\" {\n  let r = http { get: \"/\", expect { body: Plain } }\n  check r.body.s|ub == 1\n}\n", "sub", "", "sub?: { x: 1 }", "t.soyyo:3:24"},
		{"scenario \"a\" for c in [{ nome: 1 }] {\n  log c.|\n}\n", "nome", "", "", ""},
		{"scenario \"a\" {\n  order.|\n}\n", "", "Item", "", ""},
		{"use \"schemas/|", "api.yaml order.json", "", "", ""},
		{"use \"schemas/api.yaml\" as api\nlet o = fake(api.|)\n", "Order \"Order-Item\"", "id", "", ""},
		{"use \"schemas/api.yaml\" as api\nlet o = fake(a|pi.Order)\n", "", "", "OpenAPI `schemas/api.yaml`", "api.yaml:1:1"},
		{"use \"schemas/api.yaml\" as api\nlet o = fake(api.Or|der)\n", "Order", "", "An order", "api.yaml:18:5"},
		{"use \"schemas/api.yaml\" as api\nlet o = fake(api.Order)\nlet i = o.i|d\n", "id", "", "The number", "api.yaml:23:9"},
		{"use \"schemas/api.yaml\" as api\nlet o = fake(api.Order, { | })\n", "id note", "", "", ""},
		{"use \"schemas/api.yaml\" as api\nlet o = fake(api.Order, { no|te: 1 })\n", "note", "", "note?: string | null", "api.yaml:24:9"},
		{"use \"schemas/api.yaml\" as api\nlet o = fake(api.\"Order-Item\", { | })\n", "sku", "", "", ""},
		{"use \"schemas/old.yaml\" as old\nscenario \"a\" {\n  old.|\n}\n", "add", "Item", "", ""},
		{"use \"schemas/old.yaml\" as old\nscenario \"a\" {\n  old.a|dd { }\n}\n", "add", "", "**POST /items**", "old.yaml:5:20"},
		{"use \"schemas/old.yaml\" as old\nscenario \"a\" {\n  old.add { query: { | } }\n}\n", "dry", "item", "", ""},
		{"use \"schemas/old.yaml\" as old\nscenario \"a\" {\n  let r = old.add { url: \"x\" }\n  log r.body.s|ku\n}\n", "sku", "", "sku: string", "old.yaml:13:52"},
		{"use \"schemas/old.yaml\" as old\nlet o = fake(old.add.request, { s|ku: 1 })\n", "sku", "", "sku: string", "old.yaml:13:52"},
		{"use \"schemas/old.yaml\" as old\nlet o = fake(o|ld.Item)\n", "", "", "Swagger `schemas/old.yaml`", "old.yaml:1:1"},
		{"scenario \"a\" {\n  |\n}\n", "http", "order", "", ""},
		{"scenario \"a\" {\n  check 1 is |\n}\n", "order int", "", "", ""},
	} {
		s, dir := project(t, map[string]string{"schemas/api.yaml": apiYAML, "schemas/old.yaml": oldYAML, "schemas/order.json": orderSchema, "lib.soyyo": "use \"schemas/order.json\" as o\nlet Order = o & { extra: 1 }\n"})
		src := use + x.src
		i := strings.Index(src, "|")
		p := filepath.Join(dir, "t.soyyo")
		d := &doc{uri: toURI(p), path: p, text: src[:i] + src[i+1:]}
		s.docs[d.uri] = d
		var got []string
		for _, y := range s.complete(d, d.pos(i)).(map[string]any)["items"].([]*item) {
			got = append(got, y.Label)
		}
		for _, w := range strings.Fields(x.has) {
			if w = strings.ReplaceAll(w, "~", " "); !slices.Contains(got, w) {
				t.Errorf("%q: faltou %s em %v", x.src, w, got)
			}
		}
		for _, w := range strings.Fields(x.not) {
			if slices.Contains(got, w) {
				t.Errorf("%q: não devia ter %s", x.src, w)
			}
		}
		if x.hover == "" {
			continue
		}
		y := s.target(d, d.pos(i))
		if y == nil || !strings.Contains(y.md, x.hover) {
			t.Errorf("%q: ajuda %+v", x.src, y)
			continue
		}
		if at := fmt.Sprintf("%s:%d:%d", filepath.Base(y.path), y.pos.Line, y.pos.Col); x.def != "" && at != x.def {
			t.Errorf("%q: definição em %s, e devia ser %s", x.src, at, x.def)
		}
	}
}

func TestSchemaHover(t *testing.T) {
	s, dir := project(t, map[string]string{"order.json": orderSchema})
	d := &doc{uri: "file:///x", path: filepath.Join(dir, "t.soyyo"), text: "use \"order.json\"\nlet o = fake(order)\n"}
	got := s.target(d, position{1, 14}).md
	want := "JSON Schema `order.json`\n```soyyo\norder: {\n  id: int\n  status: \"NEW\" | \"PAID\"\n  customer?: object\n  items?: [...Item]\n}\n```\nAn order\n\ndefinitions: `Item`, `Pay`, `not-a-name`"
	if got != want {
		t.Errorf("deu\n%s", got)
	}
}
