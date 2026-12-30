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

	"github.com/soyyo-lang/soyyo/internal/lang"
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
		{`{}`, "s", "schema.anything"}, {`true`, "s", "schema.anything"}, {`{ "openapi": "3.1.0" }`, "s", "schema.contract"}, {`{ "type": "record", "fields": [] }`, "s", "schema.contract"},
		{`{ "type": ["strng", 1] }`, "s", "schema.type schema.value"}, {`{ "$ref": "#/$defs/A", "$defs": {} }`, "s", "schema.ref_not_found"}, {`{ "$ref": "#a", "$defs": { "A": { "$anchor": "b" } } }`, "s", "schema.ref_not_found"},
		{`{ "$ref": "https://example.com/a.json" }`, "s", "schema.ref_remote"}, {`{ "$ref": "a.json" }`, "s", "schema.ref_file"}, {`{ "$ref": "a.yaml" }`, "s", "schema.yaml"},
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
