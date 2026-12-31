package lang

import (
	"regexp"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/soyyo-lang/soyyo/internal/i18n"
)

// FieldSpec e ActionSpec descrevem uma ação. Servem ao verificador, à documentação e ao motor.
type FieldSpec struct {
	Name string   `json:"name"`
	Doc  string   `json:"doc"`
	Keys []string `json:"keys,omitempty"` // o que vai dentro do objeto, quando é sempre igual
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
	Sigs    map[string]string // argumentos: s texto, i inteiro, l lista, o objeto, a qualquer um
	Types   map[string]string
	Options map[string][]string // o que vai no objeto de opções de uma função
}

var (
	StepMeta     = []string{"expect", "eventually", "while", "every", "timeout", "when"}
	ScenarioMeta = []string{"tags", "repeat", "lock", "timeout", "when", "perf", "doc"}
	SuiteMeta    = []string{"tags", "serial", "timeout", "lock", "doc"}
	PerfFields   = []string{"p50", "p90", "p95", "p99", "min", "max", "mean", "error_rate"}
)

// Nomes que já valeram: o erro diz a troca exata.
var renamed = map[string]map[string]string{"sql": {"dsn": "url"}, "kafka": {"brokers": "url"}}

// args confere o que já dá para saber sem rodar: a quantidade e o tipo do que está escrito ali mesmo.
func (c *checker) args(x *Call) {
	sig, ok := c.reg.Sigs[x.Fn]
	if !ok {
		return
	}
	if len(x.Args) != len(sig) {
		c.err(x.Pos, "function.usage", "name", x.Fn, "usage", c.reg.Funcs[x.Fn])
		return
	}
	for i, a := range x.Args {
		want := map[byte]string{'s': "string", 'i': "int", 'l': "list", 'o': "object"}[sig[i]]
		if got := literalKind(a); want != "" && got != "" && got != want {
			c.err(a.At(), "function.argument", "n", i+1, "name", x.Fn, "want", i18n.T("kind."+want), "type", i18n.T("kind."+got), "usage", c.reg.Funcs[x.Fn])
		}
	}
}

// secret esconde um texto ou número, não um objeto inteiro; e um texto de uma ou duas letras não dá para esconder.
func (c *checker) secret(e Expr, f *File, s *scope, at Pos, depth int) {
	whole := func(what string) { c.err(at, "secret.whole", "what", "`"+what+"`") }
	switch x := e.(type) {
	case *Object:
		whole("{ ... }")
	case *List:
		whole("[ ... ]")
	case *Lit:
		if t, ok := x.V.(string); ok && t != "" && len(t) < 3 && depth == 0 {
			c.warn(at, "secret.short")
		}
	case *Ident:
		if s.shadows(x.Name) || depth > 20 {
			return
		}
		for _, v := range f.Vars {
			if v.Name == x.Name && !v.Override {
				c.secret(v.Val, f, nil, at, depth+1)
				return
			}
		}
		if x.Name == "object" || x.Name == "list" || x.Name == "any" || x.Name == "absent" && depth == 0 {
			whole(x.Name)
		}
	case *Binary:
		if x.Op == "&" || x.Op == "|" {
			c.secret(x.L, f, s, at, depth+1)
			c.secret(x.R, f, s, at, depth+1)
		}
	}
}

func firstName(l []string) string {
	for _, n := range l {
		if identRE.MatchString(n) {
			return n
		}
	}
	return "Order"
}

func firstOf(l []string, n int) []string {
	if len(l) > n {
		return append(slices.Clone(l[:n]), "…")
	}
	return l
}

// isType diz se é secret(forma), e não secret("texto").
func isType(x *Call) bool {
	if len(x.Args) != 1 {
		return false
	}
	switch a := x.Args[0].(type) {
	case *Binary:
		return a.Op == "&" || a.Op == "|"
	case *Ident:
		return a.Name == "string" || a.Name == "int" || a.Name == "number"
	}
	return false
}

// fake confere os campos do segundo argumento: { zpi: absent } enviaria o zip, e o teste pareceria testar a falta dele.
func (c *checker) fake(x *Call, s *scope) {
	if len(x.Args) < 1 || len(x.Args) > 2 {
		c.err(x.Pos, "function.usage", "name", x.Fn, "usage", c.reg.Funcs[x.Fn])
		return
	}
	if len(x.Args) == 1 {
		return
	}
	if got := literalKind(x.Args[1]); got != "" && got != "object" {
		c.err(x.Args[1].At(), "function.argument", "n", 2, "name", x.Fn, "want", i18n.T("kind.object"), "type", i18n.T("kind."+got), "usage", c.reg.Funcs[x.Fn])
		return
	}
	if set, ok := x.Args[1].(*Object); ok {
		c.known(set, x.Args[0], c.f, s)
	}
}

func (c *checker) known(set *Object, shape Expr, f *File, s *scope) {
	have, ok := shapeFields(shape, f, s, 0)
	if !ok {
		return
	}
	names := make([]string, 0, len(have))
	for _, h := range have {
		if !slices.Contains(names, h.name) {
			names = append(names, h.name)
		}
	}
	for _, x := range set.Fields {
		var in *shapeField
		for i := range have {
			if have[i].name == x.Path[0] {
				in = &have[i]
			}
		}
		if in == nil {
			c.err(x.Pos, "fake.unknown_field", "field", x.Path[0], "fields", list(names)).Closest(x.Path[0], names)
			continue
		}
		if len(x.Path) > 1 || in.val == nil {
			continue // a.b: 1: o resto do caminho é conferido ao rodar
		}
		if inner, ok := x.Val.(*Object); ok {
			c.known(inner, in.val, in.f, in.s)
		}
	}
}

type shapeField struct {
	name string
	val  Expr // nil quando veio de um caminho, como a.b
	f    *File
	s    *scope
}

// shapeFields diz os campos de uma forma. false quando pode haver outros, que só dá para saber rodando.
func shapeFields(e Expr, f *File, s *scope, depth int) ([]shapeField, bool) {
	if depth > 20 {
		return nil, false
	}
	top := func(f *File, name string) ([]shapeField, bool) {
		for _, v := range f.Vars {
			if v.Name == name && !v.Override {
				return shapeFields(v.Val, f, nil, depth+1)
			}
		}
		return nil, false
	}
	switch x := e.(type) {
	case *Object:
		var o []shapeField
		for _, y := range x.Fields {
			h := shapeField{y.Path[0], y.Val, f, s}
			if len(y.Path) > 1 {
				h.val = nil
			}
			o = append(o, h)
		}
		return o, true
	case *Ident:
		if x.Type || s.shadows(x.Name) {
			return nil, false
		}
		for _, u := range f.Uses {
			if u.As == x.Name && u.Mod != nil && u.Mod.Root != "" {
				return top(u.Mod, u.Mod.Root)
			}
		}
		return top(f, x.Name)
	case *Call:
		if x.Fn == "exact" && len(x.Args) == 1 {
			return shapeFields(x.Args[0], f, s, depth+1)
		}
	case *Rule:
		switch x.Kind {
		case "if": // um campo pode aparecer só em then
			var o []shapeField
			all := true
			for _, y := range x.Args[1:] {
				if id, ok := y.(*Ident); ok && id.Type && id.Name == "any" { // sem then ou sem else
					continue
				}
				l, ok := shapeFields(y, f, s, depth+1)
				o, all = append(o, l...), all && ok
			}
			return o, all
		case "one", "either":
			var o []shapeField
			for _, y := range x.Args {
				l, _ := shapeFields(y, f, s, depth+1)
				o = append(o, l...)
			}
			return o, false
		case "map":
			return nil, x.Closed && len(x.Patterns) == 0
		}
		return nil, true
	case *Select:
		if id, ok := x.X.(*Ident); ok && !s.shadows(id.Name) {
			for _, u := range f.Uses {
				if u.As == id.Name && u.Mod != nil {
					return top(u.Mod, x.Name)
				}
			}
		}
	case *Binary:
		if x.Op != "+" && x.Op != "&" && x.Op != "|" {
			return nil, false
		}
		a, ok1 := shapeFields(x.L, f, s, depth+1)
		b, ok2 := shapeFields(x.R, f, s, depth+1)
		return append(a, b...), ok1 && ok2 && x.Op != "|"
	}
	return nil, false
}

// literalKind é "" quando só dá para saber o tipo rodando.
func literalKind(e Expr) string {
	switch e := e.(type) {
	case *List:
		return "list"
	case *Object:
		return "object"
	case *Interp:
		return "string"
	case *Lit:
		switch e.V.(type) {
		case string:
			return "string"
		case int64:
			return "int"
		case float64:
			return "number"
		case bool:
			return "bool"
		}
	}
	return ""
}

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

// shadows diz se o nome foi definido em um cenário ou componente, e não no arquivo.
func (s *scope) shadows(n string) bool {
	for ; s != nil && s.parent != nil && s.parent.parent != nil; s = s.parent {
		if _, ok := s.vars[n]; ok {
			return true
		}
	}
	return false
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

var rawInterpRE = regexp.MustCompile(`\$\{\s*([\p{L}_][\p{L}\p{N}_]*)`)

type checker struct {
	reg  *Registry
	f    *File
	seen map[*File]bool
	out  []Problem

	schema bool           // o grupo veio de um esquema, e as dicas falam dele
	group  *Group         // as definições que podem se citar neste ponto
	later  map[string]Pos // as que só aparecem depois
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

func (c *checker) err(p Pos, code string, kv ...any) *Diag {
	d := NewDiag(p, code, kv...)
	c.out = append(c.out, Problem{d, "error"})
	return d
}
func (c *checker) warn(p Pos, code string, kv ...any) {
	c.out = append(c.out, Problem{NewDiag(p, code, kv...), "warning"})
}

func list(l []string) string { return strings.Join(l, ", ") }

func (c *checker) file(f *File) {
	if c.seen[f] {
		return
	}
	c.seen[f] = true
	if f.FromSchema() { // um esquema: a tradução já o conferiu
		for _, d := range f.Warnings {
			c.out = append(c.out, Problem{d, "warning"})
		}
		return
	}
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
			c.err(p, "name.duplicate", "name", n)
		}
		if _, act := c.reg.Actions[n]; act && s.mod != nil {
			c.err(p, "name.is_action", "name", n)
		}
		top.vars[n] = s
	}
	for _, u := range f.Uses {
		def(u.Pos, u.As, symbol{mod: u.Mod})
	}
	for _, v := range f.Plugins {
		c.expr(v.Val, top)
	}
	of := map[*VarDecl]*Group{}
	for _, g := range Groups(f.Vars, c.isType) {
		if g.Recursive {
			c.recursion(g)
		}
		for _, v := range g.Vars {
			of[v] = g
		}
	}
	c.later = map[string]Pos{}
	for _, v := range f.Vars {
		c.later[v.Name] = v.Pos
	}
	for _, v := range f.Vars {
		c.group = of[v]
		c.expr(v.Val, top)
		def(v.Pos, v.Name, symbol{})
	}
	c.group, c.later = nil, nil
	c.meta(f.SuiteMeta, SuiteMeta, i18n.T("where.suite"), top)
	names := map[string]bool{}
	for _, k := range f.Components {
		if names[k.Name] {
			c.err(k.Pos, "component.duplicate", "name", k.Name)
		}
		if _, act := c.reg.Actions[k.Name]; act {
			c.err(k.Pos, "name.is_action", "name", k.Name)
		}
		names[k.Name] = true
		s := top.child()
		for _, p := range k.Params {
			if slices.Contains(StepMeta, p.Name) {
				c.err(p.Pos, "name.reserved", "name", p.Name)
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
				c.warn(sc.Pos, "scenario.same_names", "var", sc.For.Var)
			}
		}
		if titles[sc.NameSrc] {
			c.err(sc.Pos, "scenario.duplicate", "name", sc.NameSrc)
		}
		titles[sc.NameSrc] = true
		c.expr(sc.Name, s)
		c.meta(sc.Meta, ScenarioMeta, i18n.T("where.scenario"), s)
		if p := FindField(sc.Meta, "perf"); p != nil {
			c.keys(p.Val, PerfFields, i18n.T("where.perf"))
		}
		if len(sc.Body) == 0 {
			c.warn(sc.Pos, "scenario.empty")
		} else if d, ok := sc.Body[len(sc.Body)-1].(*Defer); ok && len(sc.Body) > 1 {
			c.warn(d.Pos, "cleanup.late")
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
			c.err(f.Pos, "field.unknown", "field", f.Path[0], "where", where, "fields", list(allowed)).Closest(f.Path[0], allowed)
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
			c.err(f.Pos, "field.duration", "field", f.Path[0])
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
				if _, old := s.find(x.Name); !old && !c.isType(x.Name) && Cites(x.Val, x.Name) {
					c.group = &Group{Vars: []*VarDecl{{Pos: x.Pos, Name: x.Name, Val: x.Val}}, Recursive: true}
					c.recursion(c.group)
				}
				c.expr(x.Val, s)
				c.group = nil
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
				c.err(x.Pos, "return.outside")
			}
			c.expr(x.Val, s)
			if i < len(b)-1 {
				c.warn(b[i+1].At(), "return.unreachable")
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
		if b, ok := f.Val.(*Binary); ok && f.Path[0] == "while" && slices.Contains([]string{"==", "!=", "<", ">", "<=", ">=", "&&", "||", "is"}, b.Op) {
			c.err(f.Pos, "while.condition") // os nomes ali seriam campos do resultado, "não existe" só confundiria
			continue
		}
		c.expr(f.Val, in)
		c.duration(f)
	}
	if w := FindField(st.Fields, "while"); w != nil && FindField(st.Fields, "eventually") == nil {
		c.err(w.Pos, "while.no_limit")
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
				c.err(st.Pos, "param.missing", "param", p.Name, "component", name)
			}
		}
	} else if o := Called(c.f, st.Action); o != nil {
		c.operation(st, o)
		allowed, outputs = CallFields, names(c.reg.Actions["http"].Outputs)
		for _, k := range []string{"expect", "while"} {
			if e := FindField(st.Fields, k); e != nil {
				c.keys(e.Val, outputs, i18n.T("where.result_of", "action", name))
			}
		}
	} else if len(st.Action) == 1 && slices.ContainsFunc(c.f.Plugins, func(p *VarDecl) bool { return p.Name == name }) {
		return nil // vem antes das nativas: uma ação nova não pode tomar o nome de um plugin que já existe
	} else if a := c.reg.Actions[name]; a != nil {
		allowed, outputs = names(a.Fields), names(a.Outputs)
		if len(a.OneOf) > 0 && !slices.ContainsFunc(a.OneOf, given) {
			c.err(st.Pos, "action.needs_one_of", "action", name, "fields", list(a.OneOf), "example", a.Example)
		}
		for _, k := range []string{"expect", "while"} {
			if e := FindField(st.Fields, k); e != nil {
				c.keys(e.Val, outputs, i18n.T("where.result_of", "action", name))
			}
		}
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
		for _, u := range c.f.Uses {
			if len(st.Action) == 2 && u.As == st.Action[0] && u.Mod != nil && u.Mod.Contract() {
				l := u.Mod.OpNames()
				switch {
				case slices.Contains(u.Mod.Members, st.Action[1]):
					c.err(st.Parts[1], "contract.schema_as_step", "name", name, "schema", st.Action[1])
				case len(l) == 0:
					c.err(st.Parts[1], "contract.no_names", "path", u.Path, "name", st.Action[1])
				default:
					c.err(st.Parts[1], "contract.no_operation", "path", u.Path, "name", st.Action[1], "names", list(firstOf(l, 20))).Closest(st.Action[1], l)
				}
				return nil
			}
		}
		if d := Foreign(st.Pos, name); d != nil {
			c.out = append(c.out, Problem{d, "error"})
			return nil
		}
		c.err(st.Pos, "action.unknown", "name", name, "actions", list(opts)).Closest(name, opts)
		return nil
	}
	var fields []*Field
	for _, f := range st.Fields {
		if to := renamed[name][f.Path[0]]; to != "" {
			c.err(f.Pos, "field.renamed", "field", f.Path[0], "new", to, "where", name).Fix = to
			continue
		}
		fields = append(fields, f)
	}
	c.keys(&Object{Fields: fields}, append(allowed, StepMeta...), name)
	return outputs
}

func (c *checker) isType(name string) bool { return c.reg.Types[name] != "" }

func (c *checker) expr(e Expr, s *scope) {
	switch x := e.(type) {
	case *Lit:
		// Só avisa se o nome existe aqui: '${HOME}' em um comando de shell é proposital.
		if t, ok := x.V.(string); ok && x.Raw {
			if m := rawInterpRE.FindStringSubmatch(t); m != nil {
				if _, found := s.find(m[1]); found {
					c.warn(x.Pos, "string.raw_interpolation")
				}
			}
		}
	case *Interp:
		for _, p := range x.Parts {
			c.expr(p, s)
		}
	case *Ident:
		sym, ok := s.find(x.Name)
		if ok && sym.mod != nil && sym.mod.Contract() {
			c.err(x.Pos, "schema.no_root", "name", x.Name, "example", x.Name+"."+firstName(sym.mod.Members), "names", list(firstOf(sym.mod.Members, 12)))
		} else if ok && sym.mod != nil && sym.mod.Root == "" {
			c.err(x.Pos, "module.as_value", "name", x.Name)
		}
		if ok || c.isType(x.Name) || c.group != nil && c.group.Recursive && c.group.has(x.Name) {
			return
		}
		if p, ok := c.later[x.Name]; ok {
			c.err(x.Pos, "name.later", "name", x.Name, "line", p.Line)
			return
		}
		opts := s.names()
		for t := range c.reg.Types {
			opts = append(opts, t)
		}
		sort.Strings(opts)
		c.err(x.Pos, "name.undefined", "name", x.Name).Closest(x.Name, opts)
	case *Select:
		if id, ok := x.X.(*Ident); ok {
			if sym, ok := s.find(id.Name); ok {
				if sym.mod != nil {
					var opts []string
					for _, v := range sym.mod.Vars {
						opts = append(opts, v.Name)
					}
					if sym.mod.FromSchema() {
						opts = sym.mod.Members
						if len(opts) == 0 {
							c.err(x.Pos, "schema.no_definitions", "module", id.Name, "name", x.Name)
							return
						}
					}
					if !slices.Contains(opts, x.Name) {
						if slices.ContainsFunc(sym.mod.Components, func(k *Component) bool { return k.Name == x.Name }) {
							c.err(x.Pos, "module.component_as_value", "name", id.Name+"."+x.Name)
							return
						}
						if sym.mod.Contract() && slices.ContainsFunc(sym.mod.ops, func(o operation) bool { return o.id == x.Name }) {
							c.err(x.Pos, "contract.op_as_value", "name", id.Name+"."+x.Name)
							return
						}
						all := slices.Clone(opts)
						for _, k := range sym.mod.Components {
							all = append(all, k.Name)
						}
						c.err(x.Pos, "module.no_member", "name", x.Name, "module", id.Name, "members", list(firstOf(all, 40))).Closest(x.Name, opts)
					}
				} else if sym.outputs != nil && !slices.Contains(sym.outputs, x.Name) {
					c.err(x.Pos, "output.unknown", "name", id.Name, "field", x.Name, "fields", list(sym.outputs)).Closest(x.Name, sym.outputs)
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
			c.err(x.Pos, "function.unknown", "name", x.Fn).Closest(x.Fn, opts)
		}
		c.args(x)
		for _, a := range x.Args {
			c.expr(a, s)
		}
		switch {
		case x.Fn == "fake":
			c.fake(x, s)
		case x.Fn == "now" && len(x.Args) > 1:
			c.err(x.Pos, "function.usage", "name", x.Fn, "usage", c.reg.Funcs[x.Fn])
		case x.Fn == "now" && len(x.Args) == 1:
			if got := literalKind(x.Args[0]); got != "" {
				c.err(x.Args[0].At(), "function.argument", "n", 1, "name", x.Fn, "want", i18n.T("kind.duration"), "type", i18n.T("kind."+got), "usage", c.reg.Funcs[x.Fn])
			}
		case x.Fn == "secret" && len(x.Args) == 1:
			c.secret(x.Args[0], c.f, s, x.Args[0].At(), 0)
		case x.Fn == "len" && len(x.Args) == 1:
			if in, ok := x.Args[0].(*Call); ok && in.Fn == "secret" && isType(in) {
				c.err(in.Pos, "secret.in_len")
			}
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
