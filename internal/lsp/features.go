package lsp

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"

	"github.com/soyyo-lang/soyyo/internal/i18n"
	"github.com/soyyo-lang/soyyo/internal/lang"
)

func keywordDoc(k string) string { return label("keyword." + k) }
func fieldDoc(k string) string   { return label("field." + k) }

func label(k string) string {
	if !i18n.Has(k) {
		return ""
	}
	return i18n.T(k)
}

// module acha o arquivo por trás de um nome de módulo.
func (s *server) module(d *doc, v *sym) (*lang.File, string) {
	p := filepath.Join(filepath.Dir(d.path), filepath.FromSlash(v.path))
	if lang.IsSchema(p) {
		return nil, p
	}
	return s.file(p), p
}

// schema abre o esquema por trás de um nome de módulo. nil quando é um arquivo Soyyo, ou não dá para ler.
func (s *server) schema(d *doc, v *sym) *lang.Schema {
	p := filepath.Join(filepath.Dir(d.path), filepath.FromSlash(v.path))
	if v.kind != "module" || !lang.IsSchema(p) {
		return nil
	}
	return lang.OpenSchema(p, s.read)
}

func aboutMD(a lang.About) string {
	name := a.Name
	if a.Optional {
		name += "?"
	}
	if a.Shape != "" {
		name += ": " + a.Shape
	}
	md := "```soyyo\n" + name + "\n```"
	if a.Doc != "" {
		md += "\n" + a.Doc
	}
	return md
}

// given são os campos do valor com que o objeto do cursor combina: em pedido & { | }, os de pedido.
func (s *server) given(d *doc, p *point) (out []lang.About) {
	f := p.top()
	if len(f.shape) == 0 || f.kind != "object" {
		return nil
	}
	v := p.find(f.shape[0])
	if v == nil {
		return nil
	}
	x, objs := s.follow(d, v, slices.Concat(f.shape[1:], f.at), p.start, p.start+len(wordRE.FindString(d.text[p.start:])))
	seen := map[string]bool{}
	for _, o := range objs {
		for n, y := range o.fields {
			if !seen[n] {
				seen[n] = true
				out = append(out, x.describe(y))
			}
		}
	}
	return
}

// data diz o que se sabe do valor antes do último ponto: em pedido.itens.0.sku, os objetos que pedido.itens.0 pode ser.
func (s *server) data(d *doc, p *point) (*index, []*object) {
	v := p.find(p.chain[0])
	if v == nil || p.idx < 1 || v.kind == "module" || v.kind == "plugin" {
		return nil, nil
	}
	return s.follow(d, v, p.chain[1:p.idx], p.first, p.start+len(wordRE.FindString(d.text[p.start:])))
}

// follow acha os objetos que path, dentro da variável v, pode ser. O trecho [from, to) é o que a pessoa está escrevendo:
// se o arquivo não puder ser lido com ele, lê sem ele e, se não bastar, usa a última versão válida.
func (s *server) follow(d *doc, v *sym, way []string, from, to int) (*index, []*object) {
	path := filepath.Clean(d.path)
	texts := []string{d.text, d.text[:from] + d.text[to:]}
	if f := s.good[path]; f != nil {
		texts = append(texts, f.Src)
	}
	i := slices.IndexFunc(texts, func(t string) bool {
		_, err := lang.Parse(path, strings.ReplaceAll(t, "\r\n", "\n"))
		return err == nil
	})
	if i < 0 {
		return nil, nil
	}
	x := newIndex([]string{path}, s.reg, func(q string) ([]byte, error) {
		if filepath.Clean(q) == path {
			return []byte(texts[i]), nil
		}
		return s.read(q)
	})
	var b *bind
	far := 0
	for at, y := range x.binds { // na última versão válida, a linha pode ser outra
		if n := max(at.line-v.pos.Line, v.pos.Line-at.line); at.path == path && y.name.text == v.name && (b == nil || n < far) {
			b, far = y, n
		}
	}
	if b == nil {
		return nil, nil
	}
	objs := b.val.objs
	if b.mod != nil {
		k := b.mod.Root
		for _, n := range []int{3, 2} { // createOrder.response.201 é um nome só
			if len(way) >= n && x.top(b.mod).vars[strings.Join(way[:n], ".")] != nil {
				way = append([]string{strings.Join(way[:n], ".")}, way[n:]...)
				break
			}
		}
		if len(way) > 0 && x.top(b.mod).vars[way[0]] != nil {
			k, way = way[0], way[1:]
		}
		r := x.top(b.mod).vars[k]
		if r == nil {
			return nil, nil
		}
		objs = r.val.objs
	}
	for _, k := range way {
		if number(k) {
			objs = items(objs)
			continue
		}
		var next []*object
		for _, o := range objs {
			if f := o.fields[k]; f != nil {
				next = append(next, f.val.objs...)
			}
		}
		objs = next
	}
	return x, objs
}

// op acha a operação de um contrato que um passo chama, como api.createOrder.
func (s *server) op(d *doc, sc *scan, a []string) *lang.Operation {
	if len(a) != 2 {
		return nil
	}
	v := sc.find(a[0])
	if v == nil {
		return nil
	}
	if x := s.schema(d, v); x != nil {
		return x.Op(a[1])
	}
	return nil
}

// forms são as formas da operação que está sendo escrita, com o nome sob o cursor, como response.201, e onde a palavra começa.
func (s *server) forms(d *doc, p *point, off int, whole bool) (name string, from int, l []lang.About) {
	mod, op, before, word, from := formAt(d.text, off, whole)
	if mod == "" {
		return
	}
	v := p.find(mod)
	if v == nil {
		return "", 0, nil
	}
	if x := s.schema(d, v); x != nil {
		return before + word, from, x.Forms(op)
	}
	return "", 0, nil
}

func opMD(o *lang.Operation) string {
	md := "**" + o.Method + " " + o.Path + "**"
	if o.Doc != "" {
		md += "\n\n" + o.Doc
	}
	if len(o.Params) > 0 {
		md += "\n"
		for _, p := range o.Params {
			md += "\n- " + paramDoc(p)
		}
	}
	var l []string
	for _, r := range o.Responses {
		l = append(l, r.Status)
	}
	if len(l) > 0 {
		md += "\n\n" + i18n.T("lsp.op_status", "list", strings.Join(l, ", "))
	}
	return md
}

func paramDoc(p lang.Parameter) string {
	name := p.Name
	if p.Optional {
		name += "?"
	}
	md := "`" + p.In + "` `" + name + ": " + p.Shape + "`"
	if p.Doc != "" {
		md += ": " + p.Doc
	}
	return md
}

// opSnippet é o passo com o que não pode faltar.
func opSnippet(o *lang.Operation) string {
	n := 1
	next := func() string { n++; return fmt.Sprintf("$%d", n) }
	b := key(o.ID) + " {\n  url: ${1:base}\n"
	if in := o.InPath(); len(in) > 0 {
		var l []string
		for _, p := range in {
			l = append(l, key(p)+": "+next())
		}
		b += "  path: { " + strings.Join(l, ", ") + " }\n"
	}
	if o.BodyType != "" {
		b += "  body: " + next() + "\n"
	}
	for _, r := range o.Responses {
		if strings.HasPrefix(r.Status, "2") && len(r.Status) == 3 && r.Status[1] != 'X' && r.Status[1] != 'x' {
			b += "  expect { status: " + r.Status + " }\n"
			break
		}
	}
	return b + "}$0"
}

// component resolve `login` ou `auth.login` e diz em que arquivo está.
func (s *server) component(d *doc, sc *scan, a []string) (*lang.Component, string) {
	if len(a) == 0 {
		return nil, ""
	}
	f, path := s.file(d.path), d.path
	if len(a) == 2 {
		v := sc.find(a[0])
		if v == nil || v.kind != "module" {
			return nil, ""
		}
		f, path = s.module(d, v)
	}
	if f != nil {
		for _, c := range f.Components {
			if c.Name == a[len(a)-1] {
				return c, path
			}
		}
	}
	return nil, ""
}

// outputs descobre os campos do resultado de um passo.
func (s *server) outputs(d *doc, sc *scan, a []string) (o []lang.FieldSpec) {
	if len(a) == 0 {
		return nil
	}
	if x := s.reg.Actions[strings.Join(a, ".")]; x != nil {
		return x.Outputs
	}
	if s.op(d, sc, a) != nil {
		return s.reg.Actions["http"].Outputs
	}
	if c, _ := s.component(d, sc, a); c != nil && len(c.Body) > 0 {
		if r, ok := c.Body[len(c.Body)-1].(*lang.Return); ok {
			if obj, ok := r.Val.(*lang.Object); ok {
				for _, f := range obj.Fields {
					o = append(o, lang.FieldSpec{Name: f.Path[0], Doc: "`" + strings.TrimSpace(f.Src) + "`"})
				}
			}
		}
	}
	return
}

// fields lista os campos aceitos no bloco atual.
func (s *server) fields(d *doc, sc *scan) (o []lang.FieldSpec) {
	f := sc.top()
	meta := func(l []string) {
		for _, n := range l {
			o = append(o, lang.FieldSpec{Name: n, Doc: fieldDoc(n)})
		}
	}
	switch f.kind {
	case "suite":
		meta(lang.SuiteMeta)
	case "perf":
		meta(lang.PerfFields)
	case "body":
		if f.name == "component" && len(f.stmt) == 0 {
			meta([]string{"doc"})
		}
	case "expect":
		return s.outputs(d, sc, f.action)
	case "object":
		if len(f.action) == 0 {
			for _, k := range s.reg.Options[f.field] {
				o = append(o, lang.FieldSpec{Name: k, Doc: s.reg.Funcs[f.field]})
			}
		} else if op := s.op(d, sc, f.action); op != nil && (f.field == "path" || f.field == "query") {
			for _, p := range op.Params {
				if p.In == f.field {
					o = append(o, lang.FieldSpec{Name: p.Name, Doc: paramDoc(p)})
				}
			}
		} else if a := s.action(d, sc, f.action); a != nil {
			for _, x := range a.Fields {
				if x.Name == f.field {
					for _, k := range x.Keys {
						o = append(o, lang.FieldSpec{Name: k, Doc: x.Doc})
					}
				}
			}
		}
	case "step":
		if s.op(d, sc, f.action) != nil {
			for _, n := range lang.CallFields {
				spec := lang.FieldSpec{Name: n, Doc: map[string]string{"url": i18n.T("lsp.op.url"), "path": i18n.T("lsp.op.path")}[n]}
				for _, x := range s.reg.Actions["http"].Fields {
					if x.Name == n {
						spec = x
					}
				}
				o = append(o, spec)
			}
		} else if a := s.reg.Actions[strings.Join(f.action, ".")]; a != nil {
			o = append(o, a.Fields...)
		} else if c, _ := s.component(d, sc, f.action); c != nil {
			for _, p := range c.Params {
				t := i18n.T("lsp.param_required")
				if p.Default != nil {
					t = i18n.T("lsp.param_optional")
				}
				o = append(o, lang.FieldSpec{Name: p.Name, Doc: t})
			}
		}
		meta(lang.StepMeta)
	}
	return
}

// action são os campos de uma ação nativa. Uma operação de um contrato é um http.
func (s *server) action(d *doc, sc *scan, a []string) *lang.ActionSpec {
	if s.op(d, sc, a) != nil {
		return s.reg.Actions["http"]
	}
	return s.reg.Actions[strings.Join(a, ".")]
}

func componentMD(c *lang.Component) string {
	md := "```soyyo\ncomponent " + signature(c) + "\n```"
	if c.Doc != "" {
		md += "\n" + c.Doc
	}
	return md
}

func actionMD(a *lang.ActionSpec) string {
	var b strings.Builder
	fmt.Fprintf(&b, "**%s**: %s\n\n%s: ", a.Name, a.Doc, i18n.T("docs.fields"))
	for i, f := range a.Fields {
		if i > 0 {
			b.WriteString(", ")
		}
		b.WriteString("`" + f.Name + "`")
	}
	b.WriteString("\n\n" + i18n.T("docs.result") + ": ")
	for i, f := range a.Outputs {
		if i > 0 {
			b.WriteString(", ")
		}
		b.WriteString("`" + f.Name + "`")
	}
	return b.String() + "\n```soyyo\n" + a.Example + "\n```"
}

type targetInfo struct {
	md   string
	path string
	pos  lang.Pos
}

// target responde "o que é isto?" e "onde foi definido?".
func (s *server) target(d *doc, at0 position) *targetInfo {
	p := at(d.text, d.offset(at0), true)
	if p.comment {
		return nil
	}
	if o, _, l := s.forms(d, p, d.offset(at0), true); o != "" {
		for _, x := range l {
			if x.Name == o {
				return &targetInfo{aboutMD(x), x.Pos.File, x.Pos}
			}
		}
	}
	if p.inStr {
		if st := p.top().stmt; p.top().kind == "top" && len(st) == 1 && isID(st[0], "use") {
			return s.useTarget(d, d.offset(at0))
		}
		if m, from := p.quoted(d.text, d.offset(at0)); m != "" {
			if n := strings.IndexAny(d.text[from:], "\"'\n"); n > 0 {
				if o := s.op(d, p.scan, []string{m, d.text[from : from+n]}); o != nil {
					return &targetInfo{opMD(o), o.Pos.File, o.Pos}
				}
			}
		}
		return nil
	}
	if len(p.chain) == 0 || p.dotted {
		return nil
	}
	w, f := p.chain[p.idx], p.top()
	spec := func(l []lang.FieldSpec, prefix string) *targetInfo {
		for _, x := range l {
			if x.Name == w {
				return &targetInfo{md: "**" + prefix + w + "**: " + x.Doc}
			}
		}
		return nil
	}
	kw := func() *targetInfo {
		if k := keywordDoc(w); k != "" && p.idx == 0 {
			return &targetInfo{md: "**" + w + "**: " + k}
		}
		return nil
	}
	if p.idx == 0 && p.keyPos() {
		if t := spec(s.fields(d, p.scan), ""); t != nil {
			if c, path := s.component(d, p.scan, f.action); f.kind == "step" && c != nil {
				for _, x := range c.Params {
					if x.Name == w {
						t.path, t.pos = path, x.Pos
					}
				}
			}
			if o := s.op(d, p.scan, f.action); o != nil && f.kind == "object" {
				for _, x := range o.Params {
					if x.Name == w && x.In == f.field {
						t.path, t.pos = x.Pos.File, x.Pos
					}
				}
			}
			return t
		}
		for _, x := range s.given(d, p) {
			if x.Name == w {
				return &targetInfo{aboutMD(x), x.Pos.File, x.Pos}
			}
		}
		return nil
	}
	if p.actionPos() {
		if p.idx == 0 {
			if f.name == "component" && w == "doc" {
				return spec(s.fields(d, p.scan), "")
			}
			if t := kw(); t != nil && len(p.chain) == 1 {
				return t
			}
			if f.name == "scenario" && len(f.stmt) == 0 && slices.Contains(lang.ScenarioMeta, w) {
				return &targetInfo{md: "**" + w + "**: " + fieldDoc(w)}
			}
			if a := s.reg.Actions[w]; a != nil {
				return &targetInfo{md: actionMD(a)}
			}
		}
		if c, path := s.component(d, p.scan, p.chain[:p.idx+1]); c != nil {
			return &targetInfo{componentMD(c), path, c.NamePos}
		}
		if o := s.op(d, p.scan, p.chain[:p.idx+1]); o != nil {
			return &targetInfo{opMD(o), o.Pos.File, o.Pos}
		}
	}
	if p.idx == 0 {
		if p.call {
			if x := s.reg.Funcs[w]; x != "" {
				return &targetInfo{md: "```\n" + x + "\n```"}
			}
		}
		x := s.reg.Types[w]
		if v := p.find(w); v != nil && !(v.self && x != "") { // em let date = { d: date }, o de dentro é o tipo
			return s.symTarget(d, v)
		}
		if x != "" {
			return &targetInfo{md: "**" + w + "**: " + x}
		}
		if m := s.file(d.path); m != nil && f.kind != "top" && p.frames[0].stmt != nil { // formas que se citam vêm em qualquer ordem
			for _, v := range m.Vars {
				if v.Name == w && !p.keyPos() && isID(p.frames[0].stmt[0], "let") {
					return &targetInfo{codeLine(d.text, v.Line), d.path, v.Pos}
				}
			}
		}
		if f.kind == "top" || f.kind == "body" {
			if st := f.stmt; len(st) == 1 && isID(st[0], "component") {
				if c, path := s.component(d, p.scan, []string{w}); c != nil {
					return &targetInfo{componentMD(c), path, c.NamePos}
				}
			}
		}
		return kw()
	}
	v := p.find(p.chain[0])
	if v == nil {
		return nil
	}
	if p.idx == 1 && s.action(d, p.scan, v.action) != nil {
		if t := spec(s.outputs(d, p.scan, v.action), p.chain[0]+"."); t != nil {
			return t
		}
	}
	if x, objs := s.data(d, p); x != nil {
		for _, o := range objs {
			if f := o.fields[w]; f != nil {
				a := x.describe(f)
				return &targetInfo{aboutMD(a), a.Pos.File, a.Pos}
			}
		}
	}
	if p.idx != 1 {
		return nil
	}
	if v.kind == "module" {
		if x := s.schema(d, v); x != nil {
			if a, ok := x.Def(w); ok {
				return &targetInfo{aboutMD(a), a.Pos.File, a.Pos}
			}
			return nil
		}
		m, path := s.module(d, v)
		if m == nil {
			return nil
		}
		for _, x := range m.Vars {
			if x.Name == w {
				return &targetInfo{codeLine(m.Src, x.Line), path, x.Pos}
			}
		}
		return nil
	}
	return spec(s.outputs(d, p.scan, v.action), p.chain[0]+".")
}

const (
	defsShown = 30
	docsShown = 300 // em um contrato enorme, só os nomes
)

func codeLine(src string, n int) string {
	l := strings.Split(src, "\n")
	if n < 1 || n > len(l) {
		return ""
	}
	return "```soyyo\n" + strings.TrimSpace(l[n-1]) + "\n```"
}

func (s *server) symTarget(d *doc, v *sym) *targetInfo {
	if x := s.schema(d, v); x != nil {
		a := x.Root(v.name)
		md := i18n.T("lsp.schema", "kind", x.Kind(), "path", v.path)
		if a.Shape != "any" {
			md += "\n" + aboutMD(a)
		} else if a.Doc != "" {
			md += "\n\n" + a.Doc
		}
		if l := x.Names(); len(l) > 0 {
			more := ""
			if len(l) > defsShown {
				l, more = l[:defsShown], "…"
			}
			md += "\n\n" + i18n.T("lsp.definitions") + ": `" + strings.Join(l, "`, `") + "`" + more
		}
		return &targetInfo{md, a.Pos.File, lang.Pos{Line: 1, Col: 1}}
	}
	if v.kind == "module" {
		m, path := s.module(d, v)
		md := i18n.T("lsp.module", "path", v.path)
		if m != nil {
			for _, c := range m.Components {
				md += "\n- `" + signature(c) + "`"
				if c.Doc != "" {
					md += ": " + c.Doc
				}
			}
		}
		return &targetInfo{md, path, lang.Pos{Line: 1, Col: 1}}
	}
	return &targetInfo{codeLine(d.text, v.pos.Line), d.path, v.pos}
}

func (s *server) useTarget(d *doc, off int) *targetInfo {
	i, j := strings.LastIndexAny(d.text[:off], "\"'\n"), strings.IndexAny(d.text[off:], "\"'\n")
	if i < 0 || j < 0 {
		return nil
	}
	p := filepath.Join(filepath.Dir(d.path), filepath.FromSlash(d.text[i+1:off+j]))
	if _, err := os.Stat(p); err != nil {
		return nil
	}
	return &targetInfo{path: p, pos: lang.Pos{Line: 1, Col: 1}}
}

// ---- completar ----

const ( // CompletionItemKind
	kFunc, kField, kVar, kModule, kValue, kKeyword, kSnippet, kFile, kType = 3, 5, 6, 9, 12, 14, 15, 17, 25
)

func (s *server) complete(d *doc, at0 position) any {
	off := d.offset(at0)
	p := at(d.text, off, false)
	items := []*item{}
	seen := map[string]bool{}
	add := func(rank int, label string, kind int, detail, doc, insert string) {
		if seen[label] {
			return
		}
		seen[label] = true
		x := &item{Label: label, Kind: kind, Detail: detail, Sort: fmt.Sprintf("%d%s", rank, label), insert: insert}
		if doc != "" {
			x.Doc = map[string]string{"kind": "markdown", "value": doc}
		}
		items = append(items, x)
	}
	done := func() any {
		r := rng{d.pos(p.start), at0}
		for _, x := range items {
			t := x.Label
			if x.insert != "" && s.snippets {
				t, x.Format = x.insert, 2
			}
			x.TextEdit = &textEdit{r, t}
		}
		return map[string]any{"isIncomplete": false, "items": items}
	}
	if p.comment {
		return done()
	}
	f := p.top()
	if _, from, l := s.forms(d, p, off, false); len(l) > 0 {
		before := ""
		if strings.HasSuffix(d.text[:from], ".response.") {
			before = "response."
		}
		p.start = from
		for _, x := range l {
			if n, ok := strings.CutPrefix(x.Name, before); ok {
				add(1, n, kType, "", aboutMD(x), "")
			}
		}
		return done()
	}
	if p.inStr {
		if f.kind == "top" && len(f.stmt) == 1 && isID(f.stmt[0], "use") {
			s.completePath(d, p, off, add, 0, ".soyyo")
			for _, e := range []string{".json", ".yaml", ".yml"} {
				s.completePath(d, p, off, add, 0, e)
			}
		} else if m, from := p.quoted(d.text, off); m != "" {
			if v := p.find(m); v != nil {
				if x := s.schema(d, v); x != nil {
					ops := x.Ops()
					for _, o := range ops {
						name := o.Method + " " + o.Path
						if len(ops) <= docsShown {
							o = x.Op(name)
						}
						add(1, name, kFunc, "", opMD(o), "")
					}
				}
			}
			p.start = from
		} else if q := strings.LastIndexAny(d.text[:off], "\"'\n") + 1; q > 0 {
			head, typed := d.text[max(0, q-400):q-1], d.text[q:off]
			switch {
			case fileArgRE.MatchString(head):
				s.completePath(d, p, off, add, 0, "")
			case protoRE.MatchString(head):
				s.completePath(d, p, off, add, 0, ".proto")
			case strings.HasPrefix(typed, "@") && multipartRE.MatchString(head):
				s.completePath(d, p, off, add, 1, "")
			}
		}
		return done()
	}
	if p.dotted { // depois de algo que não sabemos resolver, como lista[0].
		return done()
	}
	comps := func(prefix string, m *lang.File) {
		if m == nil {
			return
		}
		for _, c := range m.Components {
			args := []string{}
			for _, x := range c.Params {
				if x.Default == nil {
					args = append(args, fmt.Sprintf("%s: $%d", x.Name, len(args)+1))
				}
			}
			ins := prefix + c.Name + " { " + strings.Join(args, ", ") + " }$0"
			if len(args) == 0 {
				ins = prefix + c.Name + " { $0 }"
			}
			add(1, prefix+c.Name, kFunc, signature(c), componentMD(c), ins)
		}
	}
	if p.idx > 0 { // depois de um ponto
		v := p.find(p.chain[0])
		if v == nil || p.keyPos() {
			return done()
		}
		if p.idx == 1 {
			for _, o := range s.outputs(d, p.scan, v.action) {
				add(1, o.Name, kField, o.Doc, "", "")
			}
		}
		if x, objs := s.data(d, p); x != nil {
			for _, o := range objs {
				for n, f := range o.fields {
					if plainRE.MatchString(n) { // os outros só com ["e-mail"]
						add(1, n, kField, "", aboutMD(x.describe(f)), "")
					}
				}
			}
			return done()
		}
		if p.idx != 1 {
			return done()
		}
		if x := s.schema(d, v); x != nil {
			if p.actionPos() {
				ops := x.Ops()
				for _, o := range ops {
					ins := key(o.ID) + " { $0 }"
					if len(ops) <= docsShown {
						o = x.Op(o.ID)
						ins = opSnippet(o)
					}
					add(1, key(o.ID), kFunc, o.Method+" "+o.Path, opMD(o), ins)
				}
				if len(f.stmt) == 0 {
					return done()
				}
			}
			for _, o := range x.Ops() { // api.createOrder.request
				if f.kind != "body" || len(f.stmt) > 0 {
					add(2, key(o.ID), kFunc, o.Method+" "+o.Path, "", "")
				}
			}
			l := x.Names()
			for _, n := range l {
				doc := ""
				if len(l) <= docsShown {
					a, _ := x.Def(n)
					doc = aboutMD(a)
				}
				add(1, key(n), kType, "", doc, "")
			}
			return done()
		}
		if v.kind == "module" {
			m, _ := s.module(d, v)
			if p.actionPos() {
				comps("", m)
			}
			if m != nil && !(p.actionPos() && len(f.stmt) == 0) {
				for _, x := range m.Vars {
					add(2, x.Name, kVar, "", codeLine(m.Src, x.Line), "")
				}
			}
		}
		return done()
	}
	exprs := func(rank int) {
		for _, v := range p.visible() {
			if v.kind == "module" && lang.IsSchema(v.path) {
				add(rank, v.name, kType, v.path, "", "")
			} else if v.kind == "module" {
				add(rank, v.name, kModule, v.path, "", "")
			} else if v.kind != "plugin" {
				kind := v.kind
				if kind == "param" {
					kind = i18n.T("lsp.kind.param")
				}
				add(rank, v.name, kVar, kind, codeLine(d.text, v.pos.Line), "")
			}
		}
		for n, x := range s.reg.Funcs {
			add(rank+2, n, kFunc, x, "", n+"($0)")
		}
		for _, k := range []string{"true", "false", "null"} {
			add(rank+2, k, kValue, "", "", "")
		}
	}
	switch {
	case f.kind == "top" && len(f.stmt) == 0:
		for k, ins := range map[string]string{
			"scenario": "scenario \"$1\" {\n  $0\n}", "suite": "suite \"$1\" { tags: [\"$2\"] }", "use": "use \"$1\" as $2", "var": "var $1 = $0", "let": "let $1 = $0",
			"component": "component $1($2) {\n  $0\n}", "before": "before {\n  $0\n}", "after": "after {\n  $0\n}", "plugin": "plugin $1 = \"$2\"",
		} {
			add(1, k, kKeyword, "", keywordDoc(k), ins)
		}
		add(2, "before each", kKeyword, "", keywordDoc("before each"), "before each {\n  $0\n}")
		add(2, "after each", kKeyword, "", keywordDoc("after each"), "after each {\n  $0\n}")
	case p.actionPos():
		for n, a := range s.reg.Actions {
			ins := n + " \"$1\" {\n  $0\n}"
			if n == "http" {
				ins = "http \"$1\" {\n  ${2|get,post,put,patch,delete|}: \"$3\"\n  expect { status: ${4:200} }\n}$0"
			}
			add(1, n, kFunc, i18n.T("lsp.action"), actionMD(a), ins)
		}
		comps("", s.file(d.path))
		for _, v := range p.visible() {
			if x := s.schema(d, &v); x != nil {
				if len(x.Ops()) > 0 {
					add(2, v.name, kModule, v.path, "", "")
				}
			} else if v.kind == "module" {
				m, _ := s.module(d, &v)
				comps(v.name+".", m)
				add(2, v.name, kModule, v.path, "", "")
			} else if v.kind == "plugin" {
				add(1, v.name, kFunc, "plugin", "", v.name+" { $0 }")
			}
		}
		if len(f.stmt) > 0 { // let x = |
			exprs(3)
			break
		}
		kws := map[string]string{"let": "let $1 = $0", "check": "check $0", "parallel": "parallel {\n  $0\n}", "after": "after {\n  $0\n}", "log": "log \"$0\""}
		if p.frames[1].name == "component" {
			kws["return"] = "return $0"
			add(3, "doc", kField, "", fieldDoc("doc"), "doc: \"$0\"")
		}
		for k, ins := range kws {
			add(2, k, kKeyword, "", keywordDoc(k), ins)
		}
		if f.name == "scenario" {
			for _, k := range lang.ScenarioMeta {
				add(3, k, kField, i18n.T("lsp.scenario_option"), fieldDoc(k), k+": $0")
			}
		}
	case p.keyPos():
		for _, x := range s.fields(d, p.scan) {
			if slices.Contains(f.keys, x.Name) || f.kind == "step" && slices.Contains(httpVerbs, x.Name) && slices.ContainsFunc(f.keys, func(k string) bool { return slices.Contains(httpVerbs, k) }) {
				continue
			}
			ins, rank := x.Name+": $0", 1
			switch {
			case x.Name == "expect":
				ins = "expect { $0 }"
			case x.Name == "perf":
				ins = "perf: { $0 }"
			}
			if f.kind == "step" && slices.Contains(lang.StepMeta, x.Name) {
				rank = 2
			}
			add(rank, x.Name, kField, x.Doc, "", ins)
		}
		for _, x := range s.given(d, p) {
			if !slices.Contains(f.keys, x.Name) {
				add(1, key(x.Name), kField, "", aboutMD(x), key(x.Name)+": $0")
			}
		}
	case f.kind == "params" || f.kind == "top" && !isID(f.stmt[0], "let", "var", "plugin", "scenario"):
		if len(f.stmt) == 2 && isID(f.stmt[0], "use") {
			add(1, "as", kKeyword, "", "", "")
		}
	default:
		if n := len(f.stmt); n > 0 && (f.kind == "body" || f.kind == "top") {
			if last := f.stmt[n-1]; isID(last, "let", "var", "for", "plugin") {
				break
			}
		}
		if n := len(f.stmt); n > 0 && operand(f.stmt[n-1]) { // o valor terminou: só cabe algo que o continue
			if len(f.stmt) == 1 && (f.kind == "object" || f.kind == "step" || f.kind == "expect" || f.kind == "suite" || f.kind == "perf") { // falta o :
				break
			}
			step := f.kind == "body" && asStep(afterLet(f.stmt)) != nil
			if f.kind == "top" && isID(f.stmt[0], "scenario") && f.stmt[n-1].Kind == lang.STRING {
				step = true
			}
			if step && isOp(f.stmt[n-1], "}") {
				break
			}
			if step {
				add(1, "for", kKeyword, "", keywordDoc("for"), "for $1 in $0")
			}
			if f.kind == "body" && len(f.stmt) > 1 && isID(f.stmt[n-2], "for") || f.kind == "top" && n > 1 && isID(f.stmt[n-2], "for") {
				add(1, "in", kKeyword, "", "", "")
			} else if (f.kind != "top" || !isID(f.stmt[0], "scenario")) && (!step || isID(f.stmt[0], "let") && f.stmt[n-1].Kind == lang.IDENT) {
				add(1, "is", kKeyword, "", keywordDoc("is"), "")
				add(2, "in", kKeyword, "", keywordDoc("in"), "")
			}
			break
		}
		exprs(2)
		if f.kind == "object" { // em { item: absent }, para usar depois em um fake
			add(3, "absent", kType, s.reg.Types["absent"], "", "")
		}
		if f.inShape || f.kind == "expect" || f.kind == "top" || len(f.stmt) > 0 && isOp(f.stmt[len(f.stmt)-1], "is", "&", "|") || slices.ContainsFunc(f.stmt, func(t lang.Token) bool { return isID(t, "is") }) {
			for n, x := range s.reg.Types {
				add(1, n, kType, x, "", "")
			}
		}
	}
	return done()
}

// operand diz se um valor pode terminar aqui, como em check r |.
func operand(t lang.Token) bool {
	switch t.Kind {
	case lang.IDENT:
		return !isID(t, "check", "log", "return", "is", "in", "let", "var", "for")
	case lang.OP:
		return t.Text == "}" // também marca o fim de ( ) e [ ]
	}
	return t.Kind != lang.EOF && t.Kind != lang.NL && t.Kind != lang.COMMENT
}

// key é um nome de campo como se escreve: com aspas quando precisa.
func key(n string) string {
	if plainRE.MatchString(n) {
		return n
	}
	return strconv.Quote(n)
}

var httpVerbs = []string{"get", "post", "put", "patch", "delete", "head", "options"}

// Onde um texto é um caminho. Olham o que vem antes das aspas.
var (
	fileArgRE   = regexp.MustCompile(`\bfile\(\s*$`)
	protoRE     = regexp.MustCompile(`\bproto\s*[:=]\s*(\[[^\]]*)?$`)
	multipartRE = regexp.MustCompile(`\bmultipart\s*[:=]\s*\{[^}]*$`)
)

// completePath sugere pastas e arquivos com a extensão dada; sem extensão, todos. skip pula o começo do texto, como o @ do multipart.
func (s *server) completePath(d *doc, p *point, off int, add func(int, string, int, string, string, string), skip int, ext string) {
	q := strings.LastIndexAny(d.text[:off], "\"'\n") + 1
	q += skip
	typed := d.text[q:off]
	dir := typed[:strings.LastIndexByte(typed, '/')+1]
	p.start = q + len(dir)
	l, _ := os.ReadDir(filepath.Join(filepath.Dir(d.path), filepath.FromSlash(dir)))
	sort.Slice(l, func(i, j int) bool { return l[i].Name() < l[j].Name() })
	for _, e := range l {
		if strings.HasPrefix(e.Name(), ".") || dir == "" && e.Name() == filepath.Base(d.path) {
			continue
		}
		if e.IsDir() {
			add(2, e.Name()+"/", kFile, i18n.T("lsp.folder"), "", "")
		} else if strings.HasSuffix(e.Name(), ext) {
			add(1, e.Name(), kFile, "", "", "")
		}
	}
}
