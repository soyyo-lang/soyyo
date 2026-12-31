package lang

import (
	"encoding/json/jsontext"
	"slices"
	"sort"
	"strings"
)

// Um contrato Swagger 2.0 vira um 3.0 ao ser aberto, e o resto do código só conhece um formato. Cada pedaço do texto novo sabe
// de onde veio, para um erro apontar a linha do arquivo original.

// piece é um pedaço do texto convertido. Um copiado acompanha o original letra a letra; um escrito aqui aponta para um lugar só.
type piece struct {
	at, from int
	fixed    bool
}

type upgrade struct {
	out    []byte
	pieces []piece
	root   node
}

func (u *upgrade) put(s string, from int) {
	u.pieces = append(u.pieces, piece{len(u.out), from, true})
	u.out = append(u.out, s...)
}

func (u *upgrade) copy(from, to int) {
	u.pieces = append(u.pieces, piece{len(u.out), from, false})
	u.out = append(u.out, u.root.doc.src[from:to]...)
}

func (u *upgrade) comma() {
	if c := u.out[len(u.out)-1]; c != '{' && c != '[' {
		u.out = append(u.out, ',')
	}
}

func (u *upgrade) name(s string, from int) {
	u.comma()
	b, _ := jsontext.AppendQuote(nil, s)
	u.put(string(b)+":", from)
}

func (u *upgrade) member(m member) {
	u.name(m.name, m.key)
	u.copy(m.val.from, m.val.to)
}

func (u *upgrade) object(from int, fill func()) {
	u.put("{", from)
	fill()
	u.out = append(u.out, '}')
}

// upgraded converte o documento, já conferido.
func (d *schemaDoc) upgraded() {
	old := &schemaDoc{path: d.path, src: d.src, places: d.places, base: d.base, draft: d.draft, api: "2.0", whole: true}
	u := &upgrade{root: old.root()}
	r := u.root
	u.object(r.from, func() {
		m, _ := r.get("swagger")
		u.name("openapi", m.key)
		u.put(`"3.0.3"`, m.val.from)
		for _, k := range []string{"info", "security"} {
			if m, ok := r.get(k); ok {
				u.member(m)
			}
		}
		if m, ok := r.get("basePath"); ok && m.val.kind() == '"' {
			u.name("servers", m.key)
			u.put(`[{"url":`, m.val.from)
			u.copy(m.val.from, m.val.to)
			u.put("}]", m.val.from)
		}
		u.name("components", r.from)
		u.object(r.from, func() {
			if m, ok := r.get("definitions"); ok {
				u.name("schemas", m.key)
				u.copy(m.val.from, m.val.to)
			}
			if m, ok := r.get("responses"); ok && m.val.kind() == '{' {
				u.name("responses", m.key)
				u.responses(m.val, r)
			}
			if m, ok := r.get("securityDefinitions"); ok && m.val.kind() == '{' {
				u.name("securitySchemes", m.key)
				u.object(m.val.from, func() {
					for _, s := range m.val.members() {
						u.scheme(s)
					}
				})
			}
		})
		if m, ok := r.get("paths"); ok {
			u.name("paths", m.key)
			if m.val.kind() != '{' {
				u.copy(m.val.from, m.val.to)
				return
			}
			u.object(m.val.from, func() {
				for _, p := range m.val.members() {
					if p.val.kind() != '{' {
						u.member(p)
						continue
					}
					u.name(p.name, p.key)
					u.object(p.val.from, func() { u.path(p.val) })
				}
			})
		}
	})
	d.src, d.places, d.was, d.pieces = u.out, nil, old, u.pieces
	d.api, d.long = "3.0", nil // long tem as posições do texto antigo
}

func (u *upgrade) scheme(m member) {
	t, _ := m.val.get("type")
	if s, _ := t.val.strOr(); s != "basic" {
		u.member(m)
		return
	}
	u.name(m.name, m.key)
	u.put(`{"type":"http","scheme":"basic"}`, m.val.from)
}

// param segue um $ref para os parâmetros do próprio contrato: só assim se sabe se é o corpo.
func (u *upgrade) param(n node) node {
	r, ok := n.get("$ref")
	if !ok {
		return n
	}
	ref, _ := r.val.str()
	name, ok := strings.CutPrefix(ref, "#/parameters/")
	if !ok {
		return n
	}
	all, ok := u.root.get("parameters")
	if !ok {
		return n
	}
	if m, ok := all.val.get(strings.NewReplacer("~1", "/", "~0", "~").Replace(name)); ok {
		return m.val
	}
	return n
}

func text(n node, k string) string {
	m, _ := n.get(k)
	s, _ := m.val.strOr()
	return s
}

func (u *upgrade) path(item node) {
	var shared []node
	if m, ok := item.get("parameters"); ok {
		for _, x := range m.val.items() {
			shared = append(shared, u.param(x))
		}
	}
	for _, m := range item.members() {
		if !slices.Contains(methods, m.name) || m.val.kind() != '{' {
			if m.name != "parameters" {
				u.member(m)
			}
			continue
		}
		u.name(m.name, m.key)
		u.object(m.val.from, func() { u.operation(m.val, shared) })
	}
}

func (u *upgrade) operation(o node, shared []node) {
	params := slices.Clone(shared)
	at := o.from
	if m, ok := o.get("parameters"); ok {
		at = m.key
		for _, x := range m.val.items() {
			x = u.param(x)
			params = slices.DeleteFunc(params, func(y node) bool { // o da operação vence o do caminho
				return text(x, "in") == text(y, "in") && (text(x, "in") == "body" || text(x, "name") == text(y, "name"))
			})
			params = append(params, x)
		}
	}
	for _, m := range o.members() {
		if !slices.Contains([]string{"parameters", "consumes", "produces", "responses", "schemes"}, m.name) {
			u.member(m)
		}
	}
	var body *node
	var form []node
	u.name("parameters", at)
	u.put("[", at)
	for _, p := range params {
		switch text(p, "in") {
		case "body":
			body = &p
		case "formData":
			form = append(form, p)
		default:
			u.comma()
			u.parameter(p)
		}
	}
	u.out = append(u.out, ']')
	types := u.types(o, "consumes")
	switch {
	case body != nil:
		s, ok := body.get("schema")
		if !ok {
			break
		}
		if len(types) == 0 {
			types = []string{"application/json"}
		}
		u.name("requestBody", body.from)
		u.object(body.from, func() { u.content(types, s.val) })
	case len(form) > 0:
		typ := "application/x-www-form-urlencoded"
		if slices.ContainsFunc(types, func(s string) bool { return strings.HasPrefix(s, "multipart/") }) || slices.ContainsFunc(form, func(p node) bool { return text(p, "type") == "file" }) {
			typ = "multipart/form-data"
		}
		u.name("requestBody", form[0].from)
		u.object(form[0].from, func() { u.form(typ, form) })
	}
	if m, ok := o.get("responses"); ok && m.val.kind() == '{' {
		u.name("responses", m.key)
		u.responses(m.val, o)
	}
}

// types são os tipos de conteúdo da operação ou, se ela não diz, os do contrato.
func (u *upgrade) types(o node, k string) (out []string) {
	m, ok := o.get(k)
	if !ok {
		m, ok = u.root.get(k)
	}
	if ok {
		for _, x := range m.val.items() {
			if s, ok := x.str(); ok && !slices.Contains(out, s) {
				out = append(out, s)
			}
		}
	}
	return
}

func (u *upgrade) content(types []string, schema node) {
	u.name("content", schema.from)
	u.object(schema.from, func() {
		for _, t := range types {
			u.name(t, schema.from)
			u.object(schema.from, func() {
				if text(schema, "type") != "file" {
					u.name("schema", schema.from)
					u.copy(schema.from, schema.to)
				}
			})
		}
	})
}

func (u *upgrade) responses(l node, o node) {
	types := u.types(o, "produces")
	if len(types) == 0 {
		types = []string{"*/*"} // o contrato não diz: qualquer tipo serve, e um JSON é conferido
	}
	u.object(l.from, func() {
		for _, r := range l.members() {
			s, ok := r.val.get("schema")
			if !ok {
				u.member(r)
				continue
			}
			u.name(r.name, r.key)
			u.object(r.val.from, func() {
				if m, ok := r.val.get("description"); ok {
					u.member(m)
				}
				u.content(types, s.val)
			})
		}
	})
}

// styles são os collectionFormat. O padrão é csv, e não repetir o parâmetro, como no 3.0.
var styles = map[string]string{"multi": `"style":"form","explode":true`, "ssv": `"style":"spaceDelimited","explode":false`,
	"tsv": `"style":"tabDelimited","explode":false`, "pipes": `"style":"pipeDelimited","explode":false`}

func (u *upgrade) parameter(p node) {
	if _, ok := p.get("$ref"); ok { // de outro arquivo
		u.copy(p.from, p.to)
		return
	}
	u.object(p.from, func() {
		for _, m := range p.members() {
			switch m.name {
			case "name", "in", "required", "description":
				u.member(m)
			case "x-example":
				u.name("example", m.key)
				u.copy(m.val.from, m.val.to)
			}
		}
		if text(p, "type") == "array" {
			style := styles[text(p, "collectionFormat")]
			if style == "" {
				style = `"style":"form","explode":false`
			}
			u.comma()
			u.put(style, p.from)
		}
		u.name("schema", p.from)
		u.schema(p)
	})
}

// schema escreve o tipo que o Swagger põe direto no parâmetro.
func (u *upgrade) schema(p node) {
	u.object(p.from, func() {
		for _, m := range p.members() {
			switch {
			case slices.Contains([]string{"name", "in", "required", "allowEmptyValue", "collectionFormat"}, m.name) || strings.HasPrefix(m.name, "x-") && m.name != "x-nullable":
			case m.name == "type" && text(p, "type") == "file":
				u.name("type", m.key)
				u.put(`"string","format":"binary"`, m.val.from)
			case m.name == "items" && m.val.kind() == '{':
				u.name("items", m.key)
				u.schema(m.val)
			default:
				u.member(m)
			}
		}
	})
}

func (u *upgrade) form(typ string, params []node) {
	at := params[0].from
	u.name("content", at)
	u.object(at, func() {
		u.name(typ, at)
		u.object(at, func() {
			u.name("schema", at)
			u.object(at, func() {
				u.name("type", at)
				u.put(`"object"`, at)
				u.name("required", at)
				u.put("[", at)
				for _, p := range params {
					if m, ok := p.get("required"); ok && m.val.kind() == 't' {
						if n, ok := p.get("name"); ok {
							u.comma()
							u.copy(n.val.from, n.val.to)
						}
					}
				}
				u.out = append(u.out, ']')
				u.name("properties", at)
				u.object(at, func() {
					for _, p := range params {
						if n, ok := p.get("name"); ok {
							u.name(text(p, "name"), n.val.from)
							u.schema(p)
						}
					}
				})
			})
		})
	})
}

// original acha no arquivo como foi escrito a posição p do texto convertido.
func (d *schemaDoc) original(p int) Pos {
	i := sort.Search(len(d.pieces), func(i int) bool { return d.pieces[i].at > p })
	if i == 0 {
		return node{doc: d.was}.at(0)
	}
	x := d.pieces[i-1]
	if x.fixed {
		p = x.at
	}
	return node{doc: d.was}.at(x.from + p - x.at)
}
