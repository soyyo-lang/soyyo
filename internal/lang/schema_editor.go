package lang

import (
	"path/filepath"
	"slices"
	"strconv"
	"strings"
)

// Aqui está o que o editor mostra de um esquema. Lê o arquivo direto, sem traduzir, para valer também enquanto o teste tem um erro.

// Schema é um arquivo de esquema aberto no editor.
type Schema struct {
	root node
	defs []member
}

// About descreve uma definição ou um campo.
type About struct {
	Name     string
	Pos      Pos
	Doc      string // a descrição escrita no esquema
	Shape    string // a forma, como seria escrita em Soyyo, resumida
	Optional bool
}

// OpenSchema devolve nil se o arquivo não puder ser lido.
func OpenSchema(path string, read func(string) ([]byte, error)) *Schema {
	src, err := read(path)
	if err != nil {
		return nil
	}
	doc, bad := openSchema(path, src)
	if bad != nil || doc.root().kind() != '{' {
		return nil
	}
	return &Schema{doc.root(), definitions(doc.root())}
}

func (s *Schema) Root(name string) About { return about(name, s.root.pos(), s.root) }

// Names são as definições que dá para citar com um ponto, como pedido.Item.
func (s *Schema) Names() (out []string) {
	for _, m := range s.defs {
		if identRE.MatchString(m.name) {
			out = append(out, m.name)
		}
	}
	return
}

func (s *Schema) Def(name string) (About, bool) {
	for _, m := range s.defs {
		if m.name == name {
			return about(name, s.root.at(m.key), m.val), true
		}
	}
	return About{}, false
}

// FieldsAt são os campos que fake(shape, { ... }) aceita no objeto em path.
func FieldsAt(f *File, shape Expr, path []string) (out []About) {
	l, _ := shapeFields(shape, f, nil, 0)
	for _, k := range path {
		var next []shapeField
		for _, x := range l {
			if x.name == k && x.val != nil {
				more, _ := shapeFields(x.val, x.f, x.s, 0)
				next = append(next, more...)
			}
		}
		l = next
	}
	at := map[string]int{}
	for _, x := range l {
		a := About{Name: x.name, Pos: x.at.Parts[0], Shape: strings.TrimSpace(x.at.Src), Optional: x.at.Optional}
		if n, ok := x.f.nodes[a.Pos]; ok {
			a = about(x.name, a.Pos, n)
			a.Optional = x.at.Optional
		}
		i, old := at[x.name]
		if !old {
			at[x.name] = len(out)
			out = append(out, a)
		} else if out[i].Doc == "" && a.Doc != "" || out[i].Shape == "" || out[i].Shape == "any" { // required em then não diz o que o campo é
			out[i] = a
		}
	}
	return
}

// AboutAt descreve o campo que está em uma posição de um esquema.
func (f *File) AboutAt(p Pos, name string) (About, bool) {
	n, ok := f.nodes[p]
	if !ok {
		return About{}, false
	}
	return about(name, p, n), true
}

func about(name string, at Pos, n node) About {
	a := About{Name: name, Pos: at, Shape: n.brief(true)}
	for _, k := range []string{"description", "title"} {
		if m, ok := n.get(k); ok && a.Doc == "" {
			a.Doc, _ = m.val.str()
		}
	}
	return a
}

const briefMax = 40 // campos ou alternativas

// brief resume um esquema com as palavras do Soyyo. É para ler: o que não cabe em uma linha fica de fora.
func (n node) brief(open bool) string {
	switch n.kind() {
	case 't':
		return "any"
	case 'f':
		return "absent"
	case '{':
	default:
		return "any"
	}
	word := func(k string) string {
		m, _ := n.get(k)
		s, _ := m.val.strOr()
		return s
	}
	if ref := word("$ref"); ref != "" {
		s := ref[strings.LastIndexAny(ref, "/#")+1:]
		if s == "" {
			s = strings.TrimRight(ref, "#")
		}
		if s = strings.TrimSuffix(s, filepath.Ext(s)); s == "" {
			return "any"
		}
		return s
	}
	if m, ok := n.get("const"); ok {
		return m.val.short()
	}
	if m, ok := n.get("enum"); ok {
		return alternatives(m.val.items(), node.short)
	}
	var kinds []string
	if m, ok := n.get("type"); ok {
		if s, ok := m.val.str(); ok {
			kinds = append(kinds, s)
		}
		for _, x := range m.val.items() {
			if s, ok := x.str(); ok {
				kinds = append(kinds, s)
			}
		}
	}
	if _, ok := n.get("properties"); ok && len(kinds) == 0 {
		kinds = []string{"object"}
	}
	var or []string
	for _, k := range kinds {
		or = append(or, n.briefKind(k, open))
	}
	var and []string
	if len(or) > 0 {
		and = append(and, strings.Join(or, " | "))
	}
	for _, k := range []string{"allOf", "anyOf", "oneOf"} {
		m, ok := n.get(k)
		if !ok {
			continue
		}
		l := m.val.items()
		if k == "allOf" {
			for _, x := range l {
				if s := x.brief(false); s != "any" {
					and = append(and, s)
				}
			}
			continue
		}
		s := alternatives(l, func(x node) string { return x.brief(false) })
		if len(and) > 0 && len(l) > 1 {
			s = "(" + s + ")"
		}
		and = append(and, s)
	}
	if len(and) > 1 && len(or) > 1 {
		and[0] = "(" + and[0] + ")"
	}
	if len(and) == 0 {
		return "any"
	}
	return strings.Join(and, " & ")
}

func (n node) briefKind(k string, open bool) string {
	limits := func(s string, rules ...string) string {
		for i := 0; i < len(rules); i += 2 {
			if m, ok := n.get(rules[i]); ok {
				if _, isNum := m.val.num(); isNum {
					s += " & " + strings.Replace(rules[i+1], "N", m.val.short(), 1)
				}
			}
		}
		return s
	}
	switch k {
	case "integer", "number":
		if k == "integer" {
			k = "int"
		}
		return limits(k, "minimum", ">=N", "exclusiveMinimum", ">N", "maximum", "<=N", "exclusiveMaximum", "<N")
	case "boolean":
		return "bool"
	case "string":
		m, _ := n.get("format")
		f, _ := m.val.strOr()
		if t := map[string]string{"uuid": "uuid", "email": "email", "date": "date", "date-time": "datetime", "uri": "url"}[f]; t != "" {
			k = t
		}
		if m, ok := n.get("pattern"); ok {
			if s, ok := m.val.str(); ok && len(s) <= 60 && !strings.ContainsAny(s, "'\n") {
				k += " & =~'" + s + "'"
			}
		}
		return limits(k, "minLength", "len(>=N)", "maxLength", "len(<=N)")
	case "array":
		s := "[...any]"
		if m, ok := n.get("items"); ok && m.val.kind() != '[' {
			s = "[..." + m.val.brief(false) + "]"
		}
		return limits(s, "minItems", "len(>=N)", "maxItems", "len(<=N)")
	case "object":
		m, _ := n.get("properties")
		if !open || m.val.doc == nil || len(m.val.members()) == 0 {
			return "object"
		}
		var need []string
		if r, ok := n.get("required"); ok {
			for _, x := range r.val.items() {
				s, _ := x.str()
				need = append(need, s)
			}
		}
		var b strings.Builder
		b.WriteString("{\n")
		for i, f := range m.val.members() {
			if i == briefMax {
				b.WriteString("  …\n")
				break
			}
			name := f.name
			if !identRE.MatchString(name) {
				name = strconv.Quote(name)
			}
			if !slices.Contains(need, f.name) {
				name += "?"
			}
			b.WriteString("  " + name + ": " + f.val.brief(false) + "\n")
		}
		return b.String() + "}"
	}
	return k
}

func alternatives(l []node, text func(node) string) string {
	var o []string
	for i, x := range l {
		if i == briefMax {
			o = append(o, "…")
			break
		}
		o = append(o, text(x))
	}
	return strings.Join(o, " | ")
}

// strOr é str para um campo que pode não existir.
func (n node) strOr() (string, bool) {
	if n.doc == nil {
		return "", false
	}
	return n.str()
}

// UseSchema traduz o que o arquivo usa de um esquema, para quem segue nomes entre arquivos. nil se ele tiver um erro.
func (f *File) UseSchema(u *Use, path string, read func(string) ([]byte, error)) *File {
	m, err := f.schema(u, path, read)
	if err != nil {
		return nil
	}
	return m
}
