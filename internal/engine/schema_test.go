package engine

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/soyyo-lang/soyyo/internal/lang"
	"go.yaml.in/yaml/v4"
)

var drafts = map[int]string{4: "http://json-schema.org/draft-04/schema#", 6: "http://json-schema.org/draft-06/schema#", 7: "http://json-schema.org/draft-07/schema#",
	2019: "https://json-schema.org/draft/2019-09/schema", 2020: "https://json-schema.org/draft/2020-12/schema"}

// fits lê a compatibilidade de um caso da suíte: "6,<=2019" vale da versão 6 à 2019.
func fits(rule string, draft int) bool {
	if rule == "" {
		return true
	}
	ok, any := false, false
	for _, r := range strings.Split(rule, ",") {
		n, _ := strconv.Atoi(strings.TrimLeft(r, "<="))
		switch {
		case strings.HasPrefix(r, "<="):
			if any {
				ok = ok && draft <= n
			} else {
				ok = draft <= n
			}
		case strings.HasPrefix(r, "="):
			ok = ok || draft == n
		default:
			ok = ok || draft >= n
		}
		any = !strings.HasPrefix(r, "<=") || any
	}
	return ok
}

// schemaShape carrega um esquema como um teste faria: use "s.json" as s.
func schemaShape(files map[string]string) (any, []string, error) {
	f, err := lang.LoadWith("t.soyyo", func(p string) ([]byte, error) {
		if s, ok := files[filepath.ToSlash(p)]; ok {
			return []byte(s), nil
		}
		return nil, os.ErrNotExist
	})
	if err != nil {
		return nil, nil, err
	}
	var warns []string
	for _, d := range f.Uses[0].Mod.Warnings {
		warns = append(warns, d.Code)
	}
	m, err := New(Options{}).module(f)
	if err != nil {
		return nil, nil, err
	}
	return m.vars["x"], warns, nil
}

// A suíte oficial (https://github.com/json-schema-org/JSON-Schema-Test-Suite), sem mudanças. Os arquivos de format ficam de
// fora: aqui valem os tipos do Soyyo, em TestSchemaFormats. Se o esquema não tem uma regra
// que fica de fora, o resultado precisa ser igual; se tem, um valor válido nunca pode ser recusado.
func TestJSONSchemaSuite(t *testing.T) {
	files, _ := filepath.Glob("testdata/jsonschema/*.json")
	if len(files) < 40 {
		t.Fatal("faltam arquivos da suíte")
	}
	same, looser, skipped := 0, 0, map[string]int{}
	for _, path := range files {
		b, _ := os.ReadFile(path)
		var suite struct {
			Tests []struct {
				Description, Compatibility string
				Schema                     json.RawMessage
				Tests                      []struct {
					Description string
					Data        json.RawMessage
					Valid       bool
				}
			}
		}
		if err := json.Unmarshal(b, &suite); err != nil {
			t.Fatal(path, err)
		}
		for _, c := range suite.Tests {
			for draft, uri := range drafts {
				if !fits(c.Compatibility, draft) {
					continue
				}
				src := string(c.Schema)
				if s := strings.TrimSpace(src); s[0] == '{' && !strings.Contains(src, `"$schema"`) {
					sep := ","
					if strings.TrimSpace(s[1:len(s)-1]) == "" {
						sep = ""
					}
					src = `{"$schema": "` + uri + `"` + sep + s[1:]
				}
				at := fmt.Sprintf("%s, versão %d: %s", filepath.Base(path), draft, c.Description)
				shape, warns, err := schemaShape(map[string]string{"t.soyyo": "use \"s.json\" as s\nlet x = s", "s.json": src})
				if err != nil {
					if d, ok := err.(*lang.Diag); ok {
						skipped[d.Code]++
					} else if d, ok := err.(lang.Diags); ok {
						skipped[d[0].Code]++
					} else {
						t.Errorf("%s: %v", at, err)
					}
					continue
				}
				loose := slices.Contains(warns, "schema.unchecked") || slices.Contains(warns, "schema.one_of")
				if draft == 2020 { // o que fake cria precisa servir; nem todo esquema diz o que criar
					if v, err := fake(shape, nil, newDice(&atomic.Bool{}, at, "1"), today); err == nil && !accepts(shape, v) {
						t.Errorf("%s: fake criou %s, que não serve\n  forma %s", at, Repr(v), Repr(shape))
					}
				}
				for _, x := range c.Tests {
					v, err := parseJSON(x.Data)
					if err != nil {
						t.Fatal(at, err)
					}
					d, _ := Match(shape, v, "", lang.Pos{})
					switch ok := len(d) == 0; {
					case ok == x.Valid && !loose:
						same++
					case ok == x.Valid || loose && !x.Valid:
						looser++
					default:
						t.Errorf("%s: %s: %s devia valer %v\n  esquema %s\n  forma   %s", at, x.Description, x.Data, x.Valid, strings.Join(strings.Fields(src), " "), Repr(shape))
					}
				}
			}
		}
	}
	t.Logf("iguais: %d; com uma regra de fora: %d; recusados: %v", same, looser, skipped)
}

func TestSchemaFormats(t *testing.T) {
	for format, c := range map[string][2][]string{ // aceitos, recusados
		"uuid":      {{"2eb8aa08-aa98-11ea-b4aa-73b441d16380"}, {"x", "2eb8aa08"}},
		"email":     {{"ana@example.com"}, {"ana", "ana@"}},
		"date":      {{"2026-12-30"}, {"30/12/2026", "2026-02-30"}},
		"date-time": {{"2026-12-30T10:00:00Z", "2026-12-30T10:00:00.5-03:00"}, {"2026-12-30", "2026-12-30 10:00:00"}},
		"uri":       {{"https://example.com/a?b=1", "mailto:ana@example.com", "urn:isbn:0451450523", "tel:+55-81-1234"}, {"/a", "example.com"}},
		"int64":     {{"qualquer"}, nil},
	} {
		shape, warns, err := schemaShape(map[string]string{"t.soyyo": "use \"s.json\" as s\nlet x = s", "s.json": `{"type": "string", "format": "` + format + `"}`})
		if err != nil || len(warns) > 0 {
			t.Fatal(format, warns, err)
		}
		for i, l := range c {
			for _, v := range l {
				if accepts(shape, v) != (i == 0) {
					t.Errorf("%s com %q: devia valer %v", format, v, i == 0)
				}
			}
		}
		for seed := range 20 {
			if v, err := fake(shape, nil, newDice(&atomic.Bool{}, format, fmt.Sprint(seed)), today); err != nil || !accepts(shape, v) {
				t.Errorf("%s: gerou %v, %v", format, v, err)
			}
		}
	}
}

func TestSchemaProblems(t *testing.T) {
	for _, c := range []struct{ schema, expr, want string }{ // want: os códigos dos erros, ou dos avisos
		{`{ "type": "object", }`, "s", "schema.not_json"}, {``, "s", "schema.empty"}, {`{ "type": "string" } {}`, "s", "schema.not_json"},
		{`{ "type": "object", "properties": { "a": {}, "a": {} } }`, "s", "schema.twice"}, {`{ "nome": "Ana" }`, "s", "schema.not_a_schema"},
		{`{ "name": "x", "type": "module" }`, "s", "schema.not_a_schema"}, {`[1]`, "s", "schema.not_a_schema"}, {`"a"`, "s", "schema.not_a_schema"}, {`{ "required": true }`, "s", "schema.not_a_schema"},
		{`{}`, "s", "schema.anything"}, {`true`, "s", "schema.anything"}, {`{ "openapi": "4.0.0" }`, "s", "schema.api_version"}, {`{ "asyncapi": "3.0.0" }`, "s", "schema.contract"}, {`{ "type": "record", "fields": [] }`, "s", "schema.contract"},
		{`{ "type": ["strng", 1] }`, "s", "schema.type schema.value"}, {`{ "$ref": "#/$defs/A", "$defs": {} }`, "s", "schema.ref_not_found"}, {`{ "$ref": "#a", "$defs": { "A": { "$anchor": "b" } } }`, "s", "schema.ref_not_found"},
		{`{ "$ref": "https://example.com/a.json" }`, "s", "schema.ref_remote"}, {`{ "$ref": "a.json" }`, "s", "schema.ref_file"}, {`{ "$ref": "a.yaml" }`, "s", "schema.ref_file"},
		{`{ "type": "string", "pattern": "[a" }`, "s", "schema.pattern"}, {`{ "type": "array", "items": [{}] }`, "s", "schema.items_list"},
		{`{ "type": "object", "properties": { "a": { "type": "string", "required": true } }, "required": ["a"] }`, "s", "schema.value"}, {`{ "allOf": {} }`, "s", "schema.not_a_schema"}, {`{ "type": "number", "allOf": [] }`, "s", "schema.value"},
		{`{ "$ref": "#" }`, "s", "schema.own_value"}, {`{ "type": "object", "properties": { "a": { "$ref": "#" } }, "required": ["a"] }`, "s", "schema.endless"}, {`{ "type": "array", "items": { "$ref": "#" }, "minItems": 1, "prefixItems": [{ "$ref": "#" }] }`, "s", "schema.endless_list"},
		{`{ "type": "string" }`, "s", ""}, {`{ "type": "string", "x-a": 1, "title": "a", "format": "password" }`, "s", ""}, {`{ "$defs": { "A": { "type": "strng" }, "B": { "type": "string" } } }`, "s.B", ""},
		{`{ "type": "string", "$defs": { "A": { "type": "strng" } } }`, "s", ""}, {`{ "$defs": { "email": { "type": "integer" } } }`, "s.email", ""}, {`{ "$defs": { "s": { "type": "integer" } }, "type": "string" }`, "[s, s.s]", ""},
		{`{ "type": "object", "properties": { "a": {} } }`, "s", "schema.nothing_required"}, {`{ "type": "object", "properties": { "total": {} }, "required": ["totl"] }`, "s", "schema.required_name"},
		{`{ "type": "string", "maxLenght": 1 }`, "s", "schema.typo"}, {`{ "type": "string", "pattern": "^(?!a)" }`, "s", "schema.unchecked"}, {`{ "type": "string", "format": "hostname" }`, "s", "schema.unchecked"},
		{`{ "oneOf": [{ "type": "string" }, { "type": "integer" }] }`, "s", ""}, {`{ "oneOf": [{ "minimum": 1 }, { "maximum": 5 }] }`, "s", ""}, {`{ "oneOf": [{ "pattern": "^(?!a)" }, { "maxLength": 5 }] }`, "s", "schema.one_of schema.unchecked"}, {`{ "not": { "$ref": "#/$defs/A" }, "$defs": { "A": { "pattern": "^(?!a)" } } }`, "s", "schema.unchecked schema.unchecked"},
		{`{ "type": "number", "multipleOf": 0 }`, "s", "schema.value"}, {`{ "type": "object", "patternProperties": { "[a": {} } }`, "s", "schema.pattern"}, {`{ "dependencies": { "a": ["b"] } }`, "s", "schema.not_a_schema"}, {`{ "type": "object", "dependencies": { "a": ["b"] } }`, "s", "schema.unchecked"}, {`{ "type": "array", "uniqueItems": false }`, "s", ""},
		{`{ "$defs": { "A": { "type": "string" } } }`, "s", "schema.root_open"}, {`{ "$schema": "http://json-schema.org/draft-07/schema#", "$ref": "#/definitions/A", "type": "string", "definitions": { "A": {} } }`, "s", "schema.ref_alone"},
	} {
		_, warns, err := schemaShape(map[string]string{"t.soyyo": "use \"s.json\" as s\nlet x = " + c.expr, "s.json": c.schema})
		got := warns
		var one *lang.Diag
		var many lang.Diags
		if errors.As(err, &many) {
			got = nil
			for _, d := range many {
				got = append(got, d.Code)
			}
		} else if errors.As(err, &one) {
			got = []string{one.Code}
		} else if err != nil {
			t.Errorf("%s: %v", c.schema, err)
		}
		if strings.Join(got, " ") != c.want {
			t.Errorf("%s: deu %v, e devia ser %q", c.schema, got, c.want)
		}
	}
}

// Um esquema em vários arquivos, com o endereço completo dos vizinhos, como muitos são publicados.
func TestSchemaFiles(t *testing.T) {
	dir := t.TempDir()
	for p, s := range map[string]string{
		"t.soyyo":            "use \"s/pedido.json\" as pedido\nlet x = [pedido, pedido.Item]",
		"s/pedido.json":      "\xef\xbb\xbf{\r\n  \"$id\": \"https://example.com/s/pedido.json\",\r\n  \"type\": \"object\",\r\n  \"required\": [\"itens\", \"cliente\"],\r\n  \"properties\": {\r\n    \"itens\": { \"type\": \"array\", \"items\": { \"$ref\": \"#/$defs/Item\" } },\r\n    \"cliente\": { \"$ref\": \"https://example.com/s/cliente.json\" }\r\n  },\r\n  \"$defs\": { \"Item\": { \"type\": \"string\" } }\r\n}",
		"s/cliente.json":     `{ "type": "object", "required": ["nome"], "properties": { "nome": { "$ref": "comum/tipos.json#/$defs/Nome" }, "indicado_por": { "$ref": "#" } } }`,
		"s/comum/tipos.json": `{ "$defs": { "Nome": { "type": "string", "minLength": 2 } } }`,
	} {
		os.MkdirAll(filepath.Dir(filepath.Join(dir, p)), 0o755)
		os.WriteFile(filepath.Join(dir, p), []byte(s), 0o644)
	}
	f, err := lang.Load(filepath.Join(dir, "t.soyyo"))
	if err != nil {
		t.Fatal(err)
	}
	m, err := New(Options{}).module(f)
	if err != nil {
		t.Fatal(err)
	}
	v, _ := parseJSON([]byte(`{ "itens": ["a", 1], "cliente": { "nome": "Ana", "indicado_por": { "nome": "B" } } }`))
	d, _ := Match(m.vars["x"].([]any)[0], v, "", lang.Pos{})
	var got []string
	for _, x := range d {
		got = append(got, fmt.Sprintf("%s %s:%d", x.Path, filepath.Base(x.Pos.File), x.Pos.Line))
	}
	if strings.Join(got, ", ") != "itens[1] pedido.json:6, cliente.indicado_por.nome cliente.json:1" {
		t.Errorf("deu %v", got)
	}
}

func FuzzSchema(f *testing.F) {
	files, _ := filepath.Glob("testdata/jsonschema/*.json")
	for _, p := range files {
		b, _ := os.ReadFile(p)
		var s struct {
			Tests []struct{ Schema json.RawMessage }
		}
		json.Unmarshal(b, &s)
		for _, c := range s.Tests[:min(2, len(s.Tests))] { // as sementes também rodam em go test
			f.Add(string(c.Schema))
		}
	}
	f.Fuzz(func(t *testing.T, src string) {
		shape, _, err := schemaShape(map[string]string{"t.soyyo": "use \"s.json\" as s\nlet x = s", "s.json": src})
		if err != nil {
			return
		}
		Match(shape, "a", "", lang.Pos{})
		if v, err := fake(shape, nil, newDice(&atomic.Bool{}, "x", "1"), today); err == nil && !accepts(shape, v) {
			t.Errorf("%s: fake criou %s", src, Repr(v))
		}
	})
}

func TestSchemaLeftovers(t *testing.T) {
	read := func(p string) ([]byte, error) {
		if p == "t.soyyo" {
			return []byte("use \"s.json\" as s\nlet x = s.A"), nil
		}
		return []byte(`{ "$defs": { "A": { "type": "string" }, "B": { "type": "strng" }, "C": { "$ref": "#/$defs/X" }, "D": { "$ref": "#/$defs/A" } } }`), nil
	}
	f, err := lang.LoadWith("t.soyyo", read)
	if err != nil {
		t.Fatal(err)
	}
	if l := f.Leftovers(read); len(l) != 1 || l[0].Code != "schema.unused_broken" || !strings.HasPrefix(l[0].Msg, "2 ") || l[0].Severity != "warning" {
		t.Errorf("deu %+v", l)
	}
}

// O que fake faz com nomes livres, condições e listas sem repetição.
func TestSchemaFake(t *testing.T) {
	const src = `{ "$defs": {
		"Saldos": { "type": "object", "propertyNames": { "pattern": "^[A-Z]{3}$" }, "additionalProperties": { "type": "number", "multipleOf": 0.01 } },
		"Misto": { "type": "object", "required": ["id"], "properties": { "id": { "type": "integer" } }, "additionalProperties": { "type": "string" } },
		"Dois": { "type": "object", "minProperties": 5, "maxProperties": 5, "additionalProperties": { "type": "boolean" } },
		"X": { "type": "object", "patternProperties": { "^x-[a-z]{2}$": { "type": "integer" } }, "additionalProperties": false },
		"Pais": { "type": "object", "required": ["c"], "properties": { "c": { "enum": ["BR", "US"] } }, "if": { "properties": { "c": { "const": "BR" } } }, "then": { "required": ["uf"], "properties": { "uf": { "type": "string" } } } },
		"Tags": { "type": "array", "items": { "enum": ["a", "b", "c"] }, "uniqueItems": true, "minItems": 3 },
		"Cinco": { "type": "integer", "multipleOf": 5, "minimum": 12, "maximum": 17 },
		"Pasta": { "type": "object", "additionalProperties": { "$ref": "#/$defs/Pasta" } }
	} }`
	for expr, want := range map[string]string{
		"fake(s.Saldos)": "s.Saldos & len(>=1 & <=3)", "fake(s.Saldos, { BRL: 10 })": "exact({ BRL: 10 })", "fake(s.Saldos, { BRL: number })": "exact({ BRL: number })", "fake(s.Misto)": "exact({ id: int })",
		"fake(s.Misto, { nota: \"a\" })": "exact({ id: int, nota: \"a\" })", "fake(s.Dois)": "len(5)", "fake(s.X)": "s.X & len(>=1)", "fake(s.Pais, { c: \"BR\" })": "{ uf: string }", "fake(s.Pais, { uf: \"PE\", c: \"BR\" })": "{ uf: \"PE\" }",
		"fake(s.Tags)": "len(3)", "fake(s.Cinco)": "15", "fake(s.Pasta)": "s.Pasta & len(>=1)",
	} {
		for seed := range 30 {
			shape, warns, err := schemaShape(map[string]string{"t.soyyo": fmt.Sprintf("use \"s.json\" as s\nlet a%d = %s\nlet x = [a%d, %s]", seed, expr, seed, want), "s.json": src})
			if err != nil || len(warns) > 0 {
				t.Errorf("%s: %v %v", expr, warns, err)
				break
			}
			if l := shape.([]any); !accepts(l[1], l[0]) {
				t.Errorf("%s: gerou %s, fora de %s", expr, Repr(l[0]), want)
				break
			}
		}
	}
	if _, _, err := schemaShape(map[string]string{"t.soyyo": "use \"s.json\" as s\nlet x = fake(s.X, { outro: 1 })", "s.json": src}); err == nil {
		t.Error("um nome que o esquema não aceita devia dar erro")
	}
}

// Um esquema gerado costuma vir em uma linha só: a coluna conta letras, e não bytes.
func TestSchemaOneLine(t *testing.T) {
	src := `{ "description": "` + strings.Repeat("ação ", 3000) + `", "type": "object", "required": ["a"], "properties": { "a": { "type": "strng" } } }`
	_, _, err := schemaShape(map[string]string{"t.soyyo": "use \"s.json\" as s\nlet x = s", "s.json": src})
	var d *lang.Diag
	if want := len([]rune(src[:strings.Index(src, `"strng"`)])) + 1; !errors.As(err, &d) || d.Pos.Line != 1 || d.Pos.Col != want {
		t.Errorf("deu %v, e devia ser a coluna %d", err, want)
	}
}

// O mesmo contrato nas três versões, em JSON e em YAML: as mesmas formas.
func TestOpenAPI(t *testing.T) {
	const rest = `
      type: object
      required: [id, kind]
      properties:
        id: { type: integer, format: int32, minimum: 0, %s }
        kind: { type: string, enum: [a, "1.0"] }
        at: { type: string, format: date-time }
        note: { %s }
        self: { $ref: '#/%s/Order' }
    Order-Item: { type: array, items: { $ref: '#/%[3]s/Order' }, maxItems: 2 }
`
	docs := map[string]string{
		"3.0": "openapi: 3.0.3\ncomponents:\n  schemas:\n    Order:" + fmt.Sprintf(rest, "exclusiveMinimum: true", "type: string, nullable: true", "components/schemas"),
		"3.1": "openapi: 3.1.0\ncomponents:\n  schemas:\n    Order:" + strings.Replace(fmt.Sprintf(rest, "exclusiveMinimum: 0", "type: [string, 'null']", "components/schemas"), "minimum: 0, ", "", 1),
		"2.0": "swagger: 2.0\ndefinitions:\n    Order:" + fmt.Sprintf(rest, "exclusiveMinimum: true", "type: string, x-nullable: true", "definitions"),
	}
	for v, src := range docs {
		var tree any
		if err := yaml.Load([]byte(src), &tree, yaml.WithV4Defaults()); err != nil {
			t.Fatal(err)
		}
		if v == "2.0" {
			tree.(map[string]any)["swagger"] = "2.0"
		}
		b, _ := json.Marshal(tree)
		for path, src := range map[string]string{"api.yaml": src, "api.json": string(b)} {
			for data, want := range map[string]bool{
				`{ id: 1, kind: "a" }`: true, `{ id: 0, kind: "a" }`: false, `{ id: 2147483648, kind: "a" }`: false, `{ id: 1, kind: "1.0", note: null }`: true, `{ id: 1, kind: "a", note: 1 }`: false,
				`{ id: 1, kind: "a", self: { id: 1 } }`: false, `{ id: 1, kind: "a", self: { id: 1, kind: "a", at: "2026-01-01T00:00:00Z" } }`: true, `{ kind: "a" }`: false,
			} {
				shape, warns, err := schemaShape(map[string]string{"t.soyyo": "use \"" + path + "\" as s\nlet x = [s.Order, " + data + ", s.\"Order-Item\", fake(s.\"Order-Item\")]", path: src})
				if err != nil || len(warns) > 0 {
					t.Fatalf("%s %s: %v %v", v, path, err, warns)
				}
				l := shape.([]any)
				if accepts(l[0], l[1]) != want {
					t.Errorf("%s %s: %s devia dar %v", v, path, data, want)
				}
				if !accepts(l[2], l[3]) {
					t.Errorf("%s %s: fake criou %s", v, path, Repr(l[3]))
				}
			}
		}
	}
}

func TestDiscriminator(t *testing.T) {
	const head = `openapi: 3.1.0
components:
  schemas:
    Pay: { oneOf: [{ $ref: '#/components/schemas/Card' }, { $ref: '#/components/schemas/Pix' }, { type: 'null' }], discriminator: { propertyName: type%s } }
    Card: { type: object, required: [n], properties: { type: { type: string%s }, n: { type: string, minLength: 3 } } }
    Pix: { type: object, required: [k], properties: { type: { type: string%s }, k: { type: string } } }
`
	for _, x := range []struct{ mapping, card, pix, a, b string }{
		{"", "", "", "Card", "Pix"},
		{", mapping: { c: '#/components/schemas/Card', p: Pix }", "", "", "c", "p"},
		{"", ", enum: [card, visa]", ", const: pix", "visa", "pix"},
	} {
		src := fmt.Sprintf(head, x.mapping, x.card, x.pix)
		shape, warns, err := schemaShape(map[string]string{"t.soyyo": "use \"a.yaml\" as s\nlet x = [s.Pay, fake(s.Pay)]", "a.yaml": src})
		if err != nil || len(warns) > 0 {
			t.Fatal(err, warns)
		}
		s := shape.([]any)[0]
		for v, want := range map[any]string{
			NewObj("type", x.a, "n", "abc"): "", NewObj("type", x.b, "k", "a"): "", NewObj("type", x.a, "n", "a"): "n", NewObj("type", x.b, "n", "abc"): "k",
			NewObj("type", "outro", "n", "abc"): "type", NewObj("n", "abc"): "type",
		} {
			got := ""
			for _, m := range (&matcher{}).try(s, v, "") {
				got += m.Path
			}
			if got != want {
				t.Errorf("%v %s: deu %q, e devia ser %q", x, Repr(v), got, want)
			}
		}
		if !accepts(s, nil) || !accepts(s, shape.([]any)[1]) {
			t.Errorf("%v: null ou fake", x)
		}
	}
}

func TestYAMLProblems(t *testing.T) {
	const ok = "type: object\nrequired: [a]\n"
	big := "a0: &a0 [x, x, x, x, x, x, x, x, x, x]\n"
	for i := 1; i < 12; i++ {
		big += fmt.Sprintf("a%d: &a%d [%s]\n", i, i, strings.TrimSuffix(strings.Repeat(fmt.Sprintf("*a%d, ", i-1), 10), ", "))
	}
	for src, want := range map[string]string{
		ok + "properties:\n\ta: { type: string }\n": "schema.yaml_tab 4",
		ok + "description: a: b\n":                  "schema.yaml_colon 3",
		ok + "enum: [1, 2\n":                        "schema.yaml_open 3",
		ok + "title: 'x\n":                          "schema.yaml_quote 3",
		ok + "properties:\n    a: {}\n  b: {}\n":    "schema.yaml_indent 5",
		ok + "title: *x\n":                          "schema.yaml_anchor 3",
		ok + "title: x\ntitle: y\n":                 "schema.twice 4",
		ok + "properties: { a: &a { not: *a } }\n":  "schema.yaml_loop 3",
		ok + "properties: !include x.yaml\n":        "schema.yaml_tag 3",
		ok + "minProperties: .inf\n":                "schema.yaml_number 3",
		ok + "[a]: 1\n":                             "schema.yaml_key 3",
		ok + "<<: 1\n":                              "schema.yaml_merge 3",
		ok + "---\n" + ok:                           "schema.yaml_documents",
		"":                                          "schema.empty 1",
		"# só\n":                                    "schema.empty 1",
		big + ok:                                    "schema.yaml_expands",
		ok + "properties: { a: { type: strng } }\n": "schema.type 3",
		ok + "properties: " + strings.Repeat("{ not: ", 600) + "{}" + strings.Repeat(" }", 600) + "\n": "schema.yaml_deep 3",
	} {
		_, _, err := schemaShape(map[string]string{"t.soyyo": "use \"s.yaml\" as s\nlet x = s", "s.yaml": src})
		var d *lang.Diag
		if !errors.As(err, &d) {
			t.Errorf("%.60q: não deu erro (%v), e devia ser %s", src, err, want)
			continue
		}
		if got := fmt.Sprint(d.Code, " ", d.Line); !strings.HasPrefix(got, want) {
			t.Errorf("%.60q: deu %s, e devia ser %s", src, got, want)
		}
	}
}

func TestYAMLValues(t *testing.T) {
	src := `x-base: &base
  type: object
  required: [a]
  properties: { a: { type: integer }, b: { type: string } }
<<: *base
required: [b]
properties:
  <<: [{ c: { enum: [0x1F, 1_000, +1, 010, 2020-01-01, NO, ~, 1.50, 12e3, "é😀"] } }]
  b: { type: string, enum: [yes, 2026-01-01] }
  200: { type: string }
`
	shape, warns, err := schemaShape(map[string]string{"t.soyyo": "use \"s.yaml\" as s\nlet x = s", "s.yaml": src})
	if err != nil || len(warns) > 0 {
		t.Fatal(err, warns)
	}
	for _, v := range []any{int64(31), int64(1000), int64(1), int64(10), "2020-01-01", "NO", nil, 1.5, int64(12000), "é😀"} {
		if o := NewObj("b", "yes", "c", v, "200", "x"); !accepts(shape, o) {
			t.Errorf("recusou %s", Repr(o))
		}
	}
	for _, o := range []*Object{NewObj("a", int64(1)), NewObj("b", true), NewObj("b", "yes", "200", int64(1)), NewObj("b", "yes", "c", "31")} {
		if accepts(shape, o) {
			t.Errorf("aceitou %s", Repr(o))
		}
	}
}

// Com uma regra de fora, oneOf ainda exige que alguma alternativa valha.
func TestWeakOneOf(t *testing.T) {
	const src = `{ "$defs": { "A": { "oneOf": [{ "type": "integer" }, { "$ref": "#/$defs/S" }, { "type": "string", "maxLength": 2 }] }, "S": { "type": "string", "format": "snowflake" } } }`
	shape, _, err := schemaShape(map[string]string{"t.soyyo": "use \"s.json\" as s\nlet x = [s.A, fake(s.A)]", "s.json": src})
	if err != nil {
		t.Fatal(err)
	}
	l := shape.([]any)
	if accepts(l[0], true) || !accepts(l[0], int64(1)) || !accepts(l[0], "abc") || !accepts(l[0], "a") || !accepts(l[0], l[1]) {
		t.Errorf("%s: %v", Repr(l[0]), l[1])
	}
}

func FuzzYAML(f *testing.F) {
	b, _ := os.ReadFile("../../examples/api/openapi.yaml")
	f.Add(string(b))
	f.Add("a: &a { b: *a }\n<<: [*a, { c: 0x1 }]\n? x\n: [~, .inf, 010, 1_0, !!str 1]\n")
	f.Add("openapi: 3.0.1\ncomponents: { schemas: { Order: { oneOf: [{ $ref: '#/components/schemas/Order' }], discriminator: { propertyName: a, mapping: { b: Order } }, nullable: true } } }")
	f.Fuzz(func(t *testing.T, src string) {
		defer time.AfterFunc(5*time.Second, func() { panic("travou: " + strconv.Quote(src)) }).Stop()
		shape, _, err := schemaShape(map[string]string{"t.soyyo": "use \"s.yaml\" as s\nlet x = s.Order", "s.yaml": src})
		if err != nil {
			return
		}
		Match(shape, "a", "", lang.Pos{})
		if v, err := fake(shape, nil, newDice(&atomic.Bool{}, "x", "1"), today); err == nil && !accepts(shape, v) {
			t.Errorf("%s: fake criou %s", src, Repr(v))
		}
	})
}

// FuzzContract chama uma operação de um contrato qualquer, com respostas que ele pode ou não prever.
func FuzzContract(f *testing.F) {
	b, _ := os.ReadFile("../../examples/api/openapi.yaml")
	f.Add(string(b), int64(200), "application/json", "7")
	f.Add("openapi: 3.1.0\npaths: { '/a/{id}/:x': { $ref: '#/paths/~1b' }, /b: { get: { operationId: getOrder, parameters: [{ $ref: '#/x' }, 1], responses: { 2XX: { content: { '*/*': { schema: { writeOnly: true } } } }, default: { $ref: '#/paths' } } } } }", int64(404), "text/plain", "")
	f.Add("openapi: 3.1.0\nservers: [{ url: '{x}/v1', variables: { x: 1 } }]\nsecurity: [{ k: [] }]\npaths: { /a: { get: { operationId: getOrder, requestBody: { content: { application/json: { schema: { $ref: '#/components/schemas/A' } } } } } } }\ncomponents: { securitySchemes: { k: { type: apiKey, in: query, name: q } }, schemas: { A: { allOf: [{ $ref: '#/components/schemas/A' }], type: [object, 1], required: [b, 2], items: { $ref: '#/components/schemas/A' }, enum: [1, x], additionalProperties: false } } }", int64(422), "a", "b")
	f.Add("swagger: '2.0'\nbasePath: /v1\nconsumes: [application/json, 1]\nsecurity: [{ k: [] }]\nsecurityDefinitions: { k: { type: basic }, j: 1 }\nparameters: { P: { in: body, name: b, schema: { $ref: '#/definitions/A' } } }\nresponses: { R: { description: x, schema: { $ref: '#/definitions/A' } } }\npaths: { /a/{id}: { parameters: [{ $ref: '#/parameters/P' }, 1, { in: path, name: id, type: integer }], get: { operationId: getOrder, parameters: [{ in: query, name: item, type: array, items: { type: integer }, collectionFormat: tsv }], responses: { 200: { $ref: '#/responses/R' }, 404: 1, default: { schema: { type: file } } } } }, /b: { post: { parameters: [{ in: formData, name: 1, type: file }, { in: formData, required: true }] } }, /c: 1 }\ndefinitions: { A: { type: object, properties: { a: { $ref: '#/definitions/A' }, item: { type: integer } } } }", int64(200), "application/json", "7")
	f.Fuzz(func(t *testing.T, src string, status int64, ct, id string) {
		defer time.AfterFunc(5*time.Second, func() { panic("travou: " + strconv.Quote(src)) }).Stop()
		test := "use \"s.yaml\" as s\nscenario \"x\" { s.getOrder { url: \"http://a\", path: { id: 1 }, query: { item: 1 }, expect { status: 200 } }\n s.\"GET /orders/{id}\" { url: \"http://a\", path.id: 1 } }\nlet a = s.getOrder.request\nlet b = s.\"GET /orders/{id}\".response.200 & { x: s.getOrder.response.404 }"
		file, err := lang.LoadWith("t.soyyo", func(p string) ([]byte, error) {
			if p == "t.soyyo" {
				return []byte(test), nil
			}
			return []byte(src), nil
		})
		if err != nil {
			return
		}
		lang.ListContract("s.yaml", "s.yaml", nil, func(string) ([]byte, error) { return []byte(src), nil })
		lang.CheckFile(file, Registry())
		m, err := New(Options{}).module(file)
		if err != nil {
			return
		}
		for _, n := range []string{"a", "b"} {
			if v, err := fake(m.vars[n], nil, newDice(&atomic.Bool{}, "x", "1"), today); err == nil && !accepts(m.vars[n], v) {
				t.Errorf("%s: fake criou %s", src, Repr(v))
			}
		}
		o := operationOf(m, []string{"s", "getOrder"})
		if o == nil {
			o = operationOf(m, []string{"s", "GET /orders/{id}"})
		}
		if o == nil {
			return
		}
		o.request(NewObj("url", "http://a", "path", NewObj("id", id)))
		for _, code := range []int64{400, 401, 404, status} {
			for _, body := range []any{nil, id, `{"item":1}`, NewObj("item", id, "quantity", 1.5), []any{int64(1), NewObj()}} {
				o.explain(NewObj("url", "http://a/"+id, "body", body), NewObj("status", code, "headers", NewObj(), "body", nil, "size", int64(0)))
			}
		}
		for _, body := range []any{nil, "x", NewObj("id", id), []any{int64(1)}} {
			o.check(NewObj("status", status, "headers", NewObj("content-type", ct), "body", body, "size", int64(3)), status%2 == 0)
		}
	})
}

func TestOperationShapes(t *testing.T) {
	const contract = `openapi: 3.0.3
paths:
  /users:
    post:
      operationId: addUser
      requestBody: { $ref: '#/components/requestBodies/User' }
      responses:
        201: { $ref: '#/components/responses/User' }
        4XX: { description: no, content: { application/problem+json: { schema: { type: object, required: [title], properties: { title: { type: string } } } } } }
        default: { description: other, content: { text/plain: { schema: { type: string } }, application/json: { schema: { type: integer } } } }
    get:
      operationId: users/list
      responses: { 200: { description: ok, content: { application/json: { schema: { type: array, items: { $ref: '#/components/schemas/User' } } } } } }
  /form:
    post:
      operationId: sendForm
      requestBody: { content: { application/x-www-form-urlencoded: { schema: { type: object, required: [a], properties: { a: { type: string } } } } } }
      responses: { 204: { description: ok } }
components:
  requestBodies: { User: { content: { application/json: { schema: { $ref: '#/components/schemas/User' } } } } }
  responses: { User: { description: ok, content: { application/json: { schema: { $ref: '#/components/schemas/User' } } } } }
  schemas:
    User:
      type: object
      additionalProperties: false
      required: [id, name, password]
      properties:
        id: { type: integer, readOnly: true }
        name: { type: string }
        password: { type: string, writeOnly: true }
        boss: { $ref: '#/components/schemas/User' }
`
	for _, x := range []struct{ shape, value, bad string }{
		{"s.addUser.request", `{"name":"a","password":"x"}`, ""},        // id é do servidor
		{"s.addUser.request", `{"id":1,"name":"a","password":"x"}`, ""}, // quem devolve o que leu manda o id de volta
		{"exact(s.addUser.request)", `{"id":1,"name":"a","password":"x"}`, ""},
		{"s.addUser.request", `{"name":"a","password":"x","boss":{"name":"b"}}`, "boss.password"},
		{"s.addUser.response.201", `{"id":1,"name":"a"}`, ""},
		{"s.addUser.response.201", `{"id":1,"name":"a","password":"x"}`, "password"},
		{"s.addUser.response.201", `{"name":"a"}`, "id"},
		{"s.User", `{"id":1,"name":"a","password":"x"}`, ""},
		{`s.addUser.response."4XX"`, `{"title":"a"}`, ""}, {`s.addUser.response."4XX"`, `{}`, "title"},
		{"s.addUser.response.default", `7`, ""},
		{`s."GET /users".response.200`, `[{"id":1,"name":"a"}]`, ""}, {`s."users/list".response.200`, `[{"name":"a"}]`, "[0].id"},
		{"s.sendForm.request", `{"a":"1"}`, ""},
		{`s.addUser.request & { name: "b" }`, `{"name":"a","password":"x"}`, "name"},
		{`[s.addUser.request, s."POST /users".request]`, `[{"name":"a","password":"x"},{"name":"a"}]`, "[1].password"}, // a mesma, com dois nomes
	} {
		shape, _, err := schemaShape(map[string]string{"t.soyyo": "use \"s.yaml\" as s\nlet x = " + x.shape, "s.yaml": contract})
		if err != nil {
			t.Errorf("%s: %v", x.shape, err)
			continue
		}
		v, _ := parseJSON([]byte(x.value))
		var got []string
		mm, _ := Match(shape, v, "", lang.Pos{})
		for _, m := range mm {
			got = append(got, m.Path)
		}
		if strings.Join(got, " ") != x.bad {
			t.Errorf("%s com %s recusou %v, e devia recusar %q", x.shape, x.value, got, x.bad)
		}
		if f, err := fake(shape, nil, newDice(&atomic.Bool{}, "x", "1"), today); err != nil || !accepts(shape, f) {
			t.Errorf("fake(%s): %s %v", x.shape, Repr(f), err)
		}
	}
}
