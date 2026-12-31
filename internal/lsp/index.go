package lsp

import (
	"io/fs"
	"path/filepath"
	"slices"
	"strings"

	"github.com/soyyo-lang/soyyo/internal/lang"
)

// index liga cada nome escrito nos arquivos aos outros lugares onde ele quer dizer a mesma coisa.
//
// Variáveis, componentes, parâmetros e módulos seguem o escopo. Campos seguem os dados: em
// `let p = fake(Pedido)`, p.id é o id escrito em Pedido porque aquele objeto chega até p.
// Dois objetos com um campo de mesmo nome só ficam ligados se algum lugar usa os dois.
type index struct {
	files   map[string]*lang.File
	broken  map[string]error
	names   map[site]*name
	binds   map[site]*bind
	objs    map[any]*object
	comps   map[*lang.Component]*comp
	tops    map[*lang.File]*env
	paired  map[[2]*object]bool
	changed bool
	reg     *lang.Registry
	read    func(string) ([]byte, error)
	schemas []*lang.File
	about   map[site]lang.About // os campos escritos em arquivos Soyyo
}

type site struct {
	path      string
	line, col int
}

// name é uma ocorrência de um nome. up leva ao grupo; os dados do grupo ficam na raiz.
type name struct {
	up       *name
	text     string
	at       []site
	declared bool   // algum destes lugares define o nome
	owned    bool   // o nome é do Soyyo ou de um plugin, como status e bearer
	word     bool   // só aceita um nome simples: variável, componente, parâmetro ou módulo
	file     []site // use sem as: o nome vem do arquivo
}

func (n *name) root() *name {
	for n.up != nil {
		n = n.up
	}
	return n
}

// bind é uma variável, um parâmetro ou um módulo.
type bind struct {
	name *name
	val  *cell
	mod  *lang.File
}

// cell guarda os objetos que podem chegar a um lugar.
type cell struct{ objs []*object }

type object struct {
	fields map[string]*field
	items  *cell // de uma lista
}
type field struct {
	name *name
	val  *cell
}

type comp struct {
	name   *name
	params map[string]*bind
	ret    *cell
}

type env struct {
	vars map[string]*bind
	up   *env
}

func (e *env) child() *env { return &env{map[string]*bind{}, e} }
func (e *env) find(n string) *bind {
	for ; e != nil; e = e.up {
		if b := e.vars[n]; b != nil {
			return b
		}
	}
	return nil
}

func newIndex(paths []string, reg *lang.Registry, read func(string) ([]byte, error)) *index {
	x := &index{files: map[string]*lang.File{}, broken: map[string]error{}, names: map[site]*name{}, binds: map[site]*bind{}, objs: map[any]*object{},
		comps: map[*lang.Component]*comp{}, tops: map[*lang.File]*env{}, about: map[site]lang.About{}, reg: reg, read: read}
	for _, p := range paths {
		x.file(filepath.Clean(p))
	}
	order := make([]string, 0, len(x.files))
	for p, f := range x.files {
		if f != nil {
			order = append(order, p)
		}
	}
	slices.Sort(order)
	for _, p := range order {
		x.top(x.files[p])
	}
	// Um componente pode receber dados de um arquivo lido depois: repete até nada mais mudar.
	for range 100 {
		x.changed, x.paired = false, map[[2]*object]bool{}
		for _, f := range x.schemas {
			x.walk(f)
		}
		for _, p := range order {
			x.walk(x.files[p])
		}
		if !x.changed {
			break
		}
	}
	return x
}

// file lê um arquivo e os que ele importa. nil quando não dá para ler.
func (x *index) file(path string) *lang.File {
	if f, ok := x.files[path]; ok {
		return f
	}
	x.files[path] = nil
	if lang.IsSchema(path) {
		return nil
	}
	b, err := x.read(path)
	if err != nil {
		return nil
	}
	f, err := lang.Parse(path, strings.ReplaceAll(string(b), "\r\n", "\n"))
	if err != nil {
		x.broken[path] = err
		return nil
	}
	x.files[path] = f
	for _, u := range f.Uses {
		if u.Path != "" {
			if p := target(path, u.Path); !lang.IsSchema(p) {
				u.Mod = x.file(p)
			} else if u.Mod = f.UseSchema(u, p, x.read); u.Mod != nil {
				x.schemas = append(x.schemas, u.Mod)
			}
		}
	}
	return f
}

// target é o arquivo a que um caminho escrito em path se refere.
func target(path, written string) string {
	p := filepath.FromSlash(written)
	if !filepath.IsAbs(p) {
		p = filepath.Join(filepath.Dir(path), p)
	}
	return filepath.Clean(p)
}

func (x *index) at(p lang.Pos, text string) *name {
	s := site{p.File, p.Line, p.Col}
	n := x.names[s]
	if n == nil {
		n = &name{text: text, at: []site{s}}
		x.names[s] = n
	}
	return n
}

func (x *index) join(a, b *name) {
	a, b = a.root(), b.root()
	if a == b || a.text != b.text {
		return
	}
	if len(a.at) < len(b.at) {
		a, b = b, a
	}
	b.up = a
	a.at, a.file = append(a.at, b.at...), append(a.file, b.file...)
	a.declared, a.owned, a.word = a.declared || b.declared, a.owned || b.owned, a.word || b.word
}

func (x *index) bind(p lang.Pos, text string) *bind {
	s := site{p.File, p.Line, p.Col}
	b := x.binds[s]
	if b == nil {
		b = &bind{name: x.at(p, text), val: &cell{}}
		b.name.declared, b.name.word = true, true
		x.binds[s] = b
	}
	return b
}

// define põe um nome no escopo. O mesmo nome definido de novo no mesmo bloco troca junto.
func (x *index) define(e *env, p lang.Pos, text string) *bind {
	b := x.bind(p, text)
	if old := e.vars[text]; old != nil {
		x.join(old.name, b.name)
	}
	e.vars[text] = b
	return b
}

func (x *index) add(c *cell, objs []*object) {
	for _, o := range objs {
		if !slices.Contains(c.objs, o) {
			c.objs = append(c.objs, o)
			x.changed = true
		}
	}
}

func (x *index) object(key any) *object {
	o := x.objs[key]
	if o == nil {
		o = &object{fields: map[string]*field{}, items: &cell{}}
		x.objs[key] = o
	}
	return o
}

type inner struct {
	of   *object
	name string
}

// set registra path: valor em um objeto e devolve a célula do valor.
func (x *index) set(o *object, path []string, at []lang.Pos) *cell {
	for i, k := range path {
		var c *cell
		if number(k) {
			c = o.items
		} else {
			n := x.at(at[i], k)
			f := o.fields[k]
			if f == nil {
				f = &field{n, &cell{}}
				o.fields[k] = f
				x.changed = true
			}
			n.root().declared = true
			x.join(f.name, n)
			c = f.val
		}
		if i == len(path)-1 {
			return c
		}
		o = x.object(inner{o, k})
		x.add(c, []*object{o})
	}
	return &cell{}
}

func number(s string) bool { return s != "" && s[0] >= '0' && s[0] <= '9' }

// get lê um campo de tudo o que pode estar ali.
func (x *index) get(objs []*object, k string, p lang.Pos) (out []*object) {
	if number(k) {
		return items(objs)
	}
	n := x.at(p, k)
	for _, o := range objs {
		if f := o.fields[k]; f != nil {
			x.join(n, f.name)
			out = append(out, f.val.objs...)
		}
	}
	return
}

// describe diz o que se sabe de um campo e onde ele foi escrito.
func (x *index) describe(f *field) lang.About {
	at := f.name.at[0]
	if a, ok := x.about[at]; ok && !lang.IsSchema(at.path) {
		return a
	}
	p := lang.Pos{File: at.path, Line: at.line, Col: at.col}
	for _, m := range x.schemas {
		if a, ok := m.AboutAt(p, f.name.text); ok {
			return a
		}
	}
	return lang.About{Name: f.name.text, Pos: p}
}

func items(objs []*object) (out []*object) {
	for _, o := range objs {
		out = append(out, o.items.objs...)
	}
	return
}

// pair liga os campos de dois conjuntos de objetos que descrevem o mesmo dado.
func (x *index) pair(as, bs []*object) {
	for _, a := range as {
		for _, b := range bs {
			if a == b || x.paired[[2]*object{a, b}] {
				continue
			}
			x.paired[[2]*object{a, b}], x.paired[[2]*object{b, a}] = true, true
			for k, f := range a.fields {
				if g := b.fields[k]; g != nil {
					x.join(f.name, g.name)
					x.pair(f.val.objs, g.val.objs)
				}
			}
			x.pair(a.items.objs, b.items.objs)
		}
	}
}

// own marca os campos que têm significado para uma ação: trocar bearer quebraria o auth.
func (x *index) own(objs []*object) {
	for _, o := range objs {
		for _, f := range o.fields {
			f.name.root().owned = true
		}
	}
}

func (x *index) component(c *lang.Component) *comp {
	k := x.comps[c]
	if k == nil {
		k = &comp{name: x.at(c.NamePos, c.Name), params: map[string]*bind{}, ret: &cell{}}
		k.name.declared, k.name.word = true, true
		for _, p := range c.Params {
			k.params[p.Name] = x.bind(p.Pos, p.Name)
		}
		x.comps[c] = k
	}
	return k
}

func (x *index) top(f *lang.File) *env {
	e := x.tops[f]
	if e != nil {
		return e
	}
	e = (*env)(nil).child()
	x.tops[f] = e
	for _, u := range f.Uses {
		if u.AsPos.Line > 0 {
			x.define(e, u.AsPos, u.As).mod = u.Mod
			continue
		}
		b := x.define(e, u.Pos, u.As)
		b.mod = u.Mod
		if r := b.name.root(); len(r.file) == 0 {
			r.file = []site{{u.Pos.File, u.Pos.Line, u.Pos.Col}}
		}
	}
	for _, v := range f.Plugins { // só valem como ação
		x.bind(v.Pos, v.Name)
	}
	for _, v := range f.Vars {
		x.define(e, v.Pos, v.Name)
	}
	return e
}

func (x *index) walk(f *lang.File) {
	e := x.top(f)
	for _, v := range f.Plugins {
		x.eval(v.Val, e)
	}
	for _, v := range f.Vars {
		x.add(x.bind(v.Pos, v.Name).val, x.eval(v.Val, e))
	}
	x.meta(f.SuiteMeta, e)
	for _, c := range f.Components {
		k, in := x.component(c), e.child()
		for _, p := range c.Params {
			if p.Default != nil {
				x.add(k.params[p.Name].val, x.eval(p.Default, in))
			}
			in.vars[p.Name] = k.params[p.Name]
		}
		x.stmts(c.Body, in, f, k)
	}
	suite := e.child()
	x.stmts(f.Before, suite, f, nil)
	each := suite.child()
	x.stmts(f.BeforeEach, each, f, nil)
	x.stmts(f.AfterEach, each.child(), f, nil)
	x.stmts(f.After, suite.child(), f, nil)
	for _, s := range f.Scenarios {
		in := each.child()
		x.loop(s.For, suite, in)
		x.eval(s.Name, in)
		x.meta(s.Meta, in)
		x.stmts(s.Body, in, f, nil)
	}
}

func (x *index) meta(fs []*lang.Field, e *env) {
	for _, f := range fs {
		x.own(x.eval(f.Val, e))
	}
}

func (x *index) loop(l *lang.For, out, in *env) {
	if l != nil {
		over := x.eval(l.In, out)
		x.add(x.define(in, l.Pos, l.Var).val, items(over))
	}
}

func (x *index) stmts(b []lang.Stmt, e *env, f *lang.File, k *comp) {
	for _, st := range b {
		switch s := st.(type) {
		case *lang.Let:
			var v []*object
			if s.Step != nil {
				v = x.step(s.Step, e, f)
			} else {
				if e.find(s.Name) == nil && lang.Cites(s.Val, s.Name) && x.reg.Types[s.Name] == "" { // let No = { filhos: [...No] }
					x.define(e, s.Pos, s.Name)
				}
				v = x.eval(s.Val, e)
			}
			x.add(x.define(e, s.Pos, s.Name).val, v)
		case *lang.Step:
			x.step(s, e, f)
		case *lang.Check:
			x.eval(s.Cond, e)
			x.eval(s.Msg, e)
		case *lang.Log:
			x.eval(s.Val, e)
		case *lang.Return:
			v := x.eval(s.Val, e)
			if k != nil {
				x.add(k.ret, v)
			}
		case *lang.Defer:
			x.stmts(s.Body, e.child(), f, nil)
		case *lang.Parallel:
			var done []*env
			for _, y := range s.Body {
				in := e.child()
				x.stmts([]lang.Stmt{y}, in, f, k)
				done = append(done, in)
			}
			for _, in := range done {
				for n, v := range in.vars {
					if old := e.vars[n]; old != nil {
						x.join(old.name, v.name)
					}
					e.vars[n] = v
				}
			}
		}
	}
}

// Campos das ações em que os nomes de dentro são do Soyyo. Nos outros, são da API ou do banco testado.
var ownedFields = []string{"auth", "tls", "properties", "where", "perf"}

func (x *index) step(st *lang.Step, e *env, f *lang.File) []*object {
	in := e
	if st.For != nil {
		in = e.child()
		x.loop(st.For, e, in)
	}
	x.eval(st.Desc, in)
	k := x.called(st, e, f)
	act := strings.Join(st.Action, ".")
	var got []*object
	op := lang.Called(f, st.Action)
	if o := op; o != nil {
		x.join(x.at(st.Parts[1], o.ID), x.at(o.Pos, o.ID))
		got = append(got, x.answer(st, o, f))
	}
	if k != nil {
		got = append(got, k.ret.objs...)
	}
	for _, fd := range st.Fields {
		v := x.eval(fd.Val, in)
		n := fd.Path[0]
		switch {
		case n == "expect" || n == "while":
			if k == nil {
				x.own(v)
				if act == "kafka" || act == "rabbitmq" {
					for _, o := range v {
						if m := o.fields["messages"]; m != nil {
							x.own(items(m.val.objs))
						}
					}
				}
			}
			x.pair(v, got)
			got = append(got, v...)
		case k != nil && k.params[n] != nil:
			p := k.params[n]
			at := x.at(fd.Parts[0], n)
			x.join(at, p.name)
			c := p.val
			if len(fd.Path) > 1 {
				o := x.object(inner{x.object(st), n})
				x.add(c, []*object{o})
				c = x.set(o, fd.Path[1:], fd.Parts[1:])
			}
			x.add(c, v)
		case op != nil && (n == "path" || n == "query"): // o nome é do contrato
			for _, p := range op.Params {
				if p.In != n {
					continue
				}
				if len(fd.Path) > 1 && fd.Path[1] == p.Name {
					x.join(x.at(fd.Parts[1], p.Name), x.at(p.Pos, p.Name))
				}
				for _, o := range v {
					if y := o.fields[p.Name]; y != nil && len(fd.Path) == 1 {
						x.join(y.name, x.at(p.Pos, p.Name))
					}
				}
			}
		case slices.Contains(ownedFields, n):
			x.own(v)
		}
	}
	if st.For != nil { // o resultado é uma lista, com um item por repetição
		l := x.object(&st.Fields)
		x.add(l.items, got)
		return []*object{l}
	}
	return got
}

// answer é o resultado de uma operação, com o corpo que o contrato promete quando dá certo.
func (x *index) answer(st *lang.Step, o *lang.Operation, f *lang.File) *object {
	r := x.object(o)
	b := x.top(f).vars[st.Action[0]]
	if b == nil || b.mod == nil {
		return r
	}
	for _, s := range o.Responses {
		for _, m := range s.Media {
			v := x.top(b.mod).vars[m.Shape]
			if v == nil || !strings.HasPrefix(s.Status, "2") {
				continue
			}
			if r.fields["body"] == nil { // body é um nome do Soyyo: não vai para a lista dos que dá para trocar
				r.fields["body"] = &field{&name{text: "body", at: []site{{m.Pos.File, m.Pos.Line, m.Pos.Col}}, owned: true, declared: true}, &cell{}}
			}
			x.add(r.fields["body"].val, v.val.objs)
		}
	}
	return r
}

// called acha o componente de um passo e liga os nomes usados na chamada.
func (x *index) called(st *lang.Step, e *env, f *lang.File) *comp {
	last := len(st.Action) - 1
	if len(st.Action) == 2 {
		b := x.top(f).vars[st.Action[0]]
		if b == nil || b.mod == nil {
			return nil
		}
		x.join(x.at(st.Parts[0], st.Action[0]), b.name)
		f = b.mod
	}
	if len(st.Action) > 2 {
		return nil
	}
	for _, c := range f.Components {
		if c.Name == st.Action[last] {
			k := x.component(c)
			x.join(x.at(st.Parts[last], c.Name), k.name)
			return k
		}
	}
	for _, p := range f.Plugins {
		if last == 0 && p.Name == st.Action[0] {
			x.join(x.at(st.Parts[0], p.Name), x.bind(p.Pos, p.Name).name)
		}
	}
	return nil
}

// eval percorre uma expressão e devolve os objetos que ela pode valer.
func (x *index) eval(e lang.Expr, s *env) (out []*object) {
	switch v := e.(type) {
	case *lang.Interp:
		for _, p := range v.Parts {
			x.eval(p, s)
		}
	case *lang.Ident:
		if b := s.find(v.Name); b != nil && !v.Type {
			x.join(x.at(v.Pos, v.Name), b.name)
			if b.mod != nil && b.mod.Root != "" {
				if r := x.top(b.mod).vars[b.mod.Root]; r != nil {
					return r.val.objs
				}
			}
			return b.val.objs
		}
	case *lang.Select:
		if id, ok := v.X.(*lang.Ident); ok {
			if b := s.find(id.Name); b != nil && b.mod != nil {
				x.join(x.at(id.Pos, id.Name), b.name)
				if m := x.top(b.mod).vars[v.Name]; m != nil && m.mod == nil {
					x.join(x.at(v.Pos, v.Name), m.name)
					return m.val.objs
				}
				return nil
			}
		}
		return x.get(x.eval(v.X, s), v.Name, v.Pos)
	case *lang.Index:
		o := x.eval(v.X, s)
		x.eval(v.I, s)
		if l, ok := v.I.(*lang.Lit); ok {
			if k, ok := l.V.(string); ok {
				return x.get(o, k, l.Pos)
			}
		}
		return items(o)
	case *lang.Unary:
		return x.eval(v.X, s)
	case *lang.Object:
		o := x.object(v)
		for _, f := range v.Fields {
			x.add(x.set(o, f.Path, f.Parts), x.eval(f.Val, s))
			n := len(f.Path) - 1
			p := f.Parts[n]
			x.about[site{p.File, p.Line, p.Col}] = lang.About{Name: f.Path[n], Pos: p, Shape: strings.TrimSpace(f.Src), Optional: f.Optional}
		}
		return []*object{o}
	case *lang.List:
		o := x.object(v)
		var rows []*object
		for _, y := range v.Elems {
			r := x.eval(y, s)
			x.add(o.items, r)
			if _, ok := y.(*lang.Object); ok {
				rows = append(rows, r...)
			}
		}
		x.alike(rows)
		if v.Rest != nil {
			x.add(o.items, x.eval(v.Rest, s))
		}
		return []*object{o}
	case *lang.Binary:
		l, r := x.eval(v.L, s), x.eval(v.R, s)
		switch v.Op {
		case "+", "&":
			x.pair(l, r)
		case "|":
			_, a := v.L.(*lang.Object)
			_, b := v.R.(*lang.Object)
			if a && b {
				x.pair(l, r)
			}
		case "??", "||":
		case "is", "==", "!=":
			x.pair(l, r)
			return nil
		case "in":
			x.pair(l, items(r))
			return nil
		default:
			return nil
		}
		return append(slices.Clone(l), r...)
	case *lang.Rule: // de um esquema
		o := x.object(v)
		for _, y := range v.Args {
			r := x.eval(y, s)
			if v.Kind == "if" || v.Kind == "one" || v.Kind == "either" {
				out = append(out, r...)
			} else if v.Kind == "items" {
				x.add(o.items, r)
			}
		}
		rest := x.eval(v.Rest, s)
		for _, p := range v.Patterns {
			x.eval(p.Val, s)
		}
		if v.Kind == "items" {
			x.add(o.items, rest)
			out = append(out, o)
		}
		return out
	case *lang.Call:
		var a [][]*object
		for _, y := range v.Args {
			a = append(a, x.eval(y, s))
		}
		if len(a) == 0 {
			return nil
		}
		switch v.Fn {
		case "fake":
			if len(a) > 1 {
				x.pair(a[1], a[0])
				return append(slices.Clone(a[0]), a[1]...)
			}
			return a[0]
		case "exact", "secret", "sort":
			return a[0]
		case "one_of":
			return items(a[0])
		case "contains":
			o := x.object(v)
			x.add(o.items, a[0])
			return []*object{o}
		case "check_digits":
			if len(a) > 1 {
				x.own(a[1])
			}
		case "pluck":
			if len(v.Args) > 1 {
				if l, ok := v.Args[1].(*lang.Lit); ok {
					if k, ok := l.V.(string); ok && !strings.Contains(k, ".") {
						o := x.object(v)
						x.add(o.items, x.get(items(a[0]), k, l.Pos))
						return []*object{o}
					}
				}
			}
		}
	}
	return nil
}

// alike liga os campos das linhas de uma tabela escrita à mão.
func (x *index) alike(rows []*object) {
	first := map[string]*field{}
	for _, o := range rows {
		for k, f := range o.fields {
			if g := first[k]; g != nil {
				x.join(g.name, f.name)
			} else {
				first[k] = f
			}
		}
	}
}

// soyyoFiles lista os .soyyo de uma pasta. Sem deep, só os que estão direto nela.
func soyyoFiles(root string, deep bool) (out []string) {
	filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if d.IsDir() {
			if n := d.Name(); p != root && (!deep || n == "node_modules" || strings.HasPrefix(n, ".")) {
				return filepath.SkipDir
			}
			return nil
		}
		if strings.HasSuffix(p, ".soyyo") {
			out = append(out, filepath.Clean(p))
		}
		return nil
	})
	return
}
