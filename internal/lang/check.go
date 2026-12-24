package lang

import (
	"fmt"
	"slices"
	"sort"
	"strings"
	"time"
)

// FieldSpec e ActionSpec descrevem uma ação. Servem ao verificador, à documentação e ao motor.
type FieldSpec struct {
	Name string `json:"name"`
	Doc  string `json:"doc"`
}

type ActionSpec struct {
	Name    string      `json:"name"`
	Doc     string      `json:"doc"`
	Fields  []FieldSpec `json:"fields"`
	OneOf   []string    `json:"one_of_required,omitempty"` // pelo menos um destes
	Outputs []FieldSpec `json:"outputs"`
	Example string      `json:"example"`
}

type Registry struct {
	Actions map[string]*ActionSpec
	Funcs   map[string]string
	Types   map[string]string
}

var (
	StepMeta     = []string{"expect", "eventually", "every", "timeout", "when"}
	ScenarioMeta = []string{"tags", "repeat", "lock", "timeout", "when", "perf", "doc"}
	SuiteMeta    = []string{"tags", "serial", "timeout", "lock", "doc"}
	PerfFields   = []string{"p50", "p90", "p95", "p99", "min", "max", "mean", "error_rate"}
)

type Problem struct {
	*Diag
	Severity string `json:"severity"` // error | warning
}

type symbol struct {
	outputs []string // campos conhecidos; nil = não se sabe
	mod     *File
}

type scope struct {
	vars   map[string]symbol
	parent *scope
}

func (s *scope) child() *scope { return &scope{map[string]symbol{}, s} }
func (s *scope) find(n string) (symbol, bool) {
	for ; s != nil; s = s.parent {
		if v, ok := s.vars[n]; ok {
			return v, true
		}
	}
	return symbol{}, false
}
func (s *scope) names() (o []string) {
	for ; s != nil; s = s.parent {
		for n := range s.vars {
			o = append(o, n)
		}
	}
	sort.Strings(o)
	return
}

type checker struct {
	reg  *Registry
	f    *File
	seen map[*File]bool
	out  []Problem
}

// CheckFile encontra erros sem executar nada: nomes, ações, campos e parâmetros inexistentes.
func CheckFile(f *File, reg *Registry) []Problem {
	c := &checker{reg: reg, seen: map[*File]bool{}}
	c.file(f)
	sort.SliceStable(c.out, func(i, j int) bool {
		a, b := c.out[i].Pos, c.out[j].Pos
		if a.File != b.File {
			return a.File < b.File
		}
		return a.Line < b.Line || a.Line == b.Line && a.Col < b.Col
	})
	return c.out
}

func (c *checker) err(p Pos, hint, f string, a ...any) {
	c.out = append(c.out, Problem{&Diag{p, fmt.Sprintf(f, a...), hint}, "error"})
}
func (c *checker) warn(p Pos, hint, f string, a ...any) {
	c.out = append(c.out, Problem{&Diag{p, fmt.Sprintf(f, a...), hint}, "warning"})
}

func (c *checker) file(f *File) {
	if c.seen[f] {
		return
	}
	c.seen[f] = true
	for _, u := range f.Uses {
		if u.Mod != nil {
			c.file(u.Mod)
		}
	}
	old := c.f
	c.f = f
	defer func() { c.f = old }()

	top := (&scope{}).child()
	def := func(p Pos, n string, s symbol) {
		if _, dup := top.vars[n]; dup {
			c.err(p, "", "`%s` já foi definido neste arquivo", n)
		}
		if _, act := c.reg.Actions[n]; act && s.mod != nil {
			c.err(p, "escolha outro nome depois de `as`", "`%s` é o nome de uma ação", n)
		}
		top.vars[n] = s
	}
	for _, u := range f.Uses {
		def(u.Pos, u.As, symbol{mod: u.Mod})
	}
	for _, v := range f.Plugins {
		c.expr(v.Val, top)
	}
	for _, v := range f.Vars {
		c.expr(v.Val, top)
		def(v.Pos, v.Name, symbol{})
	}
	c.meta(f.SuiteMeta, SuiteMeta, "suite", top)
	names := map[string]bool{}
	for _, k := range f.Components {
		if names[k.Name] {
			c.err(k.Pos, "", "o componente `%s` já existe", k.Name)
		}
		if _, act := c.reg.Actions[k.Name]; act {
			c.err(k.Pos, "escolha outro nome", "`%s` é o nome de uma ação", k.Name)
		}
		names[k.Name] = true
		s := top.child()
		for _, p := range k.Params {
			if slices.Contains(StepMeta, p.Name) {
				c.err(p.Pos, "escolha outro nome", "`%s` é reservado e não pode ser parâmetro", p.Name)
			}
			if p.Default != nil {
				c.expr(p.Default, s)
			}
			s.vars[p.Name] = symbol{}
		}
		c.stmts(k.Body, s, true)
	}
	suite := top.child()
	c.stmts(f.Before, suite, false)
	each := suite.child()
	c.stmts(f.BeforeEach, each, false)
	c.stmts(f.AfterEach, each.child(), false)
	c.stmts(f.After, suite.child(), false)
	titles := map[string]bool{}
	for _, sc := range f.Scenarios {
		s := each.child()
		if sc.For != nil {
			c.expr(sc.For.In, suite)
			s.vars[sc.For.Var] = symbol{}
			if _, fixed := sc.Name.(*Lit); fixed {
				c.warn(sc.Pos, "use ${"+sc.For.Var+"...} no nome para diferenciar os casos", "todos os casos terão o mesmo nome")
			}
		}
		if titles[sc.NameSrc] {
			c.err(sc.Pos, "", "já existe um cenário chamado %q neste arquivo", sc.NameSrc)
		}
		titles[sc.NameSrc] = true
		c.expr(sc.Name, s)
		c.meta(sc.Meta, ScenarioMeta, "scenario", s)
		if p := FindField(sc.Meta, "perf"); p != nil {
			c.keys(p.Val, PerfFields, "perf")
		}
		if len(sc.Body) == 0 {
			c.warn(sc.Pos, "", "cenário vazio: ele passa sem testar nada")
		} else if d, ok := sc.Body[len(sc.Body)-1].(*Defer); ok && len(sc.Body) > 1 {
			c.warn(d.Pos, "coloque o after logo depois do passo que cria o que ele limpa", "este `after` só é registrado se todos os passos anteriores passarem")
		}
		c.stmts(sc.Body, s, false)
	}
}

func (c *checker) keys(e Expr, allowed []string, where string) {
	o, ok := e.(*Object)
	if !ok {
		return
	}
	for _, f := range o.Fields {
		if !slices.Contains(allowed, f.Path[0]) {
			h := Suggest(f.Path[0], allowed)
			if h == "" {
				h = "campos: " + strings.Join(allowed, ", ")
			}
			c.err(f.Pos, h, "`%s` não existe em %s", f.Path[0], where)
		}
	}
}

func (c *checker) meta(fs []*Field, allowed []string, where string, s *scope) {
	c.keys(&Object{Fields: fs}, allowed, where)
	for _, f := range fs {
		c.expr(f.Val, s)
		c.duration(f)
	}
}

func (c *checker) duration(f *Field) {
	if !slices.Contains([]string{"timeout", "eventually", "every"}, f.Path[0]) {
		return
	}
	if l, ok := f.Val.(*Lit); ok {
		if _, ok := l.V.(time.Duration); !ok {
			c.err(f.Pos, "ex.: "+f.Path[0]+": 5s", "`%s` precisa ser uma duração", f.Path[0])
		}
	}
}

func (c *checker) stmts(b []Stmt, s *scope, inComp bool) {
	for i, st := range b {
		switch x := st.(type) {
		case *Let:
			sym := symbol{}
			if x.Step != nil {
				sym.outputs = c.step(x.Step, s)
				if x.Step.For != nil {
					sym.outputs = nil
				}
			} else {
				c.expr(x.Val, s)
			}
			s.vars[x.Name] = sym
		case *Step:
			c.step(x, s)
		case *Check:
			c.expr(x.Cond, s)
			if x.Msg != nil {
				c.expr(x.Msg, s)
			}
		case *Log:
			c.expr(x.Val, s)
		case *Return:
			if !inComp {
				c.err(x.Pos, "", "`return` só existe dentro de component")
			}
			c.expr(x.Val, s)
			if i < len(b)-1 {
				c.warn(b[i+1].At(), "", "nada roda depois do `return`")
			}
		case *Defer:
			c.stmts(x.Body, s.child(), false)
		case *Parallel:
			add := map[string]symbol{}
			for _, y := range x.Body {
				k := s.child()
				c.stmts([]Stmt{y}, k, false)
				for n, v := range k.vars {
					add[n] = v
				}
			}
			for n, v := range add {
				s.vars[n] = v
			}
		}
	}
}

func names(fs []FieldSpec) (o []string) {
	for _, f := range fs {
		o = append(o, f.Name)
	}
	return
}

// Resolve acha o componente chamado por um passo; nil se for ação nativa ou plugin.
func Resolve(f *File, action []string) *Component {
	if len(action) == 2 {
		for _, u := range f.Uses {
			if u.As == action[0] && u.Mod != nil {
				f = u.Mod
				action = action[1:]
				break
			}
		}
	}
	if len(action) != 1 {
		return nil
	}
	for _, k := range f.Components {
		if k.Name == action[0] {
			return k
		}
	}
	return nil
}

func (c *checker) step(st *Step, s *scope) (outputs []string) {
	in := s
	if st.For != nil {
		c.expr(st.For.In, s)
		in = s.child()
		in.vars[st.For.Var] = symbol{}
	}
	if st.Desc != nil {
		c.expr(st.Desc, in)
	}
	for _, f := range st.Fields {
		c.expr(f.Val, in)
		c.duration(f)
	}
	name := strings.Join(st.Action, ".")
	var allowed []string
	given := func(n string) bool {
		return slices.ContainsFunc(st.Fields, func(f *Field) bool { return f.Path[0] == n })
	}
	if k := Resolve(c.f, st.Action); k != nil {
		for _, p := range k.Params {
			allowed = append(allowed, p.Name)
			if p.Default == nil && !given(p.Name) {
				c.err(st.Pos, "", "falta o parâmetro `%s` ao chamar `%s`", p.Name, name)
			}
		}
	} else if a := c.reg.Actions[name]; a != nil {
		allowed, outputs = names(a.Fields), names(a.Outputs)
		if len(a.OneOf) > 0 && !slices.ContainsFunc(a.OneOf, given) {
			c.err(st.Pos, "", "`%s` precisa de %s", name, "`"+strings.Join(a.OneOf, "`, `")+"`")
		}
		if e := FindField(st.Fields, "expect"); e != nil {
			c.keys(e.Val, outputs, "resultado de "+name)
		}
	} else if len(st.Action) == 1 && slices.ContainsFunc(c.f.Plugins, func(p *VarDecl) bool { return p.Name == name }) {
		return nil
	} else {
		var opts []string
		for n := range c.reg.Actions {
			opts = append(opts, n)
		}
		for _, k := range c.f.Components {
			opts = append(opts, k.Name)
		}
		for _, u := range c.f.Uses {
			if u.Mod == nil {
				continue
			}
			for _, k := range u.Mod.Components {
				opts = append(opts, u.As+"."+k.Name)
			}
		}
		sort.Strings(opts)
		h := Suggest(name, opts)
		if h == "" {
			h = "disponíveis: " + strings.Join(opts, ", ")
		}
		c.err(st.Pos, h, "a ação `%s` não existe", name)
		return nil
	}
	c.keys(&Object{Fields: st.Fields}, append(allowed, StepMeta...), name)
	return outputs
}

func (c *checker) expr(e Expr, s *scope) {
	switch x := e.(type) {
	case *Interp:
		for _, p := range x.Parts {
			c.expr(p, s)
		}
	case *Ident:
		sym, ok := s.find(x.Name)
		if ok && sym.mod != nil {
			c.err(x.Pos, "use "+x.Name+".algo", "`%s` é um módulo, não um valor", x.Name)
		}
		if ok || c.reg.Types[x.Name] != "" {
			return
		}
		opts := s.names()
		for t := range c.reg.Types {
			opts = append(opts, t)
		}
		sort.Strings(opts)
		h := Suggest(x.Name, opts)
		if h == "" {
			h = "textos precisam de aspas"
		}
		c.err(x.Pos, h, "`%s` não foi definido", x.Name)
	case *Select:
		if id, ok := x.X.(*Ident); ok {
			if sym, ok := s.find(id.Name); ok {
				if sym.mod != nil {
					var opts []string
					for _, v := range sym.mod.Vars {
						opts = append(opts, v.Name)
					}
					if !slices.Contains(opts, x.Name) {
						h := Suggest(x.Name, opts)
						if slices.ContainsFunc(sym.mod.Components, func(k *Component) bool { return k.Name == x.Name }) {
							h = "é um componente; chame como passo: " + id.Name + "." + x.Name + " { ... }"
						}
						c.err(x.Pos, h, "`%s` não existe no módulo `%s`", x.Name, id.Name)
					}
				} else if sym.outputs != nil && !slices.Contains(sym.outputs, x.Name) {
					h := Suggest(x.Name, sym.outputs)
					if h == "" {
						h = "campos: " + strings.Join(sym.outputs, ", ")
					}
					c.err(x.Pos, h, "`%s` não tem o campo `%s`", id.Name, x.Name)
				}
				return
			}
		}
		c.expr(x.X, s)
	case *Index:
		c.expr(x.X, s)
		c.expr(x.I, s)
	case *Call:
		if _, ok := c.reg.Funcs[x.Fn]; !ok {
			var opts []string
			for n := range c.reg.Funcs {
				opts = append(opts, n)
			}
			sort.Strings(opts)
			c.err(x.Pos, Suggest(x.Fn, opts), "a função `%s` não existe", x.Fn)
		}
		for _, a := range x.Args {
			c.expr(a, s)
		}
	case *Unary:
		c.expr(x.X, s)
	case *Binary:
		c.expr(x.L, s)
		c.expr(x.R, s)
	case *List:
		for _, a := range x.Elems {
			c.expr(a, s)
		}
		if x.Rest != nil {
			c.expr(x.Rest, s)
		}
	case *Object:
		for _, f := range x.Fields {
			c.expr(f.Val, s)
		}
	}
}
