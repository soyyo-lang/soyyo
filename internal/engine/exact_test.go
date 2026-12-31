package engine

import (
	"strings"
	"sync/atomic"
	"testing"

	"github.com/soyyo-lang/soyyo/internal/lang"
)

// exact de uma soma de formas recusa só o que nenhuma parte cita.
func TestExactOfCombinedShapes(t *testing.T) {
	const schema = `{ "$defs": {
  "A": { "type": "object", "required": ["a"], "properties": { "a": { "type": "integer" } } },
  "All": { "allOf": [{ "$ref": "#/$defs/A" }, { "type": "object", "properties": { "b": { "type": "string" } } }] },
  "One": { "oneOf": [{ "$ref": "#/$defs/A" }, { "type": "object", "required": ["c"], "properties": { "c": { "type": "string" } } }] },
  "Cond": { "type": "object", "properties": { "k": { "type": "string" } }, "if": { "properties": { "k": { "const": "x" } }, "required": ["k"] }, "then": { "properties": { "n": { "type": "integer" } } } },
  "Free": { "type": "object", "properties": { "a": { "type": "integer" } }, "patternProperties": { "^x-": { "type": "string" } } },
  "Map": { "type": "object", "properties": { "a": { "type": "integer" } }, "additionalProperties": { "type": "string" } },
  "Tree": { "allOf": [{ "$ref": "#/$defs/A" }, { "type": "object", "properties": { "next": { "$ref": "#/$defs/Tree" } } }] }
} }`
	for _, x := range []struct{ shape, value, bad string }{
		{"s.All", `{"a":1,"b":"x"}`, ""}, {"s.All", `{"a":1,"b":"x","z":1}`, "z"}, {"s.All", `{"b":"x"}`, "a"},
		{"s.One", `{"a":1}`, ""}, {"s.One", `{"c":"1"}`, ""}, {"s.One", `{"a":1,"z":1}`, "z"},
		{"s.Cond", `{"k":"x","n":1}`, ""}, {"s.Cond", `{"k":"y","n":1}`, "n"}, {"s.Cond", `{"z":1}`, "z"},
		{"s.Free", `{"a":1,"x-y":"1"}`, ""}, {"s.Free", `{"a":1,"y":"1"}`, "y"},
		{"s.Map", `{"a":1,"y":"1"}`, ""}, {"s.Map", `{"a":1,"y":1}`, "y"},
		{"s.Tree", `{"a":1,"next":{"a":2,"z":1}}`, ""}, {"s.Tree", `{"a":1,"z":1}`, "z"},
		{"s.A & { d: int }", `{"a":1,"d":2}`, ""}, {"s.A & { d: int }", `{"a":1,"d":2,"z":1}`, "z"},
		{"{ a: int } & { b?: int } | null", `{"a":1,"z":1}`, "z"}, {"{ a: int } | null", `null`, ""},
	} {
		shape, _, err := schemaShape(map[string]string{"t.soyyo": "use \"s.json\" as s\nlet x = exact(" + x.shape + ")", "s.json": schema})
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
			t.Errorf("exact(%s) com %s recusou %v, e devia recusar %q: %v", x.shape, x.value, got, x.bad, mm)
		}
		if f, err := fake(shape, nil, newDice(&atomic.Bool{}, "x", "1"), today); err != nil || !accepts(shape, f) {
			t.Errorf("fake(exact(%s)): %s %v", x.shape, Repr(f), err)
		}
		if s := Repr(shape); !strings.HasPrefix(s, "exact(") && x.shape != "s.A" {
			t.Errorf("%s aparece como %s", x.shape, s)
		}
	}
	for _, bad := range []string{"int", "string | null", "[int]"} {
		if _, _, err := schemaShape(map[string]string{"t.soyyo": "use \"s.json\" as s\nlet x = exact(" + bad + ")", "s.json": schema}); err == nil {
			t.Errorf("exact(%s) devia dar erro", bad)
		}
	}
}
