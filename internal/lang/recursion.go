package lang

import "slices"

// Uma forma pode citar a si mesma, direto ou por meio de outra: let No = { nome: string, filhos: [...No] }.
// Só dentro de { } ou [ ], e sem usar o valor, que ainda não existe quando a forma é calculada.

type citeMode int

const (
	citeShape citeMode = iota // guarda a forma sem olhar para ela
	citeBare                  // precisa do valor pronto, como nos lados de +
	citeValue                 // usa o valor: nem dentro de { } serve
)

type cite struct {
	id    *Ident
	mode  citeMode
	in    bool   // está dentro de { } ou [ ]
	field string // o campo mais próximo
}

// cites acha os nomes que uma expressão usa.
func cites(e Expr, c cite, emit func(cite)) {
	each := func(mode citeMode, l ...Expr) {
		n := c
		if c.mode != citeValue {
			n.mode = mode
		}
		for _, x := range l {
			if x != nil {
				cites(x, n, emit)
			}
		}
	}
	switch x := e.(type) {
	case *Ident:
		if !x.Type {
			c.id = x
			emit(c)
		}
	case *Object:
		c.in = true
		for _, f := range x.Fields {
			c.field = f.Path[len(f.Path)-1]
			each(citeShape, f.Val)
		}
	case *List:
		c.in = true
		each(citeShape, x.Elems...)
		each(citeShape, x.Rest)
	case *Unary:
		if x.Op == "!" {
			each(citeShape, x.X)
		} else {
			each(citeValue, x.X)
		}
	case *Binary:
		switch x.Op {
		case "&", "|":
			each(citeShape, x.L, x.R)
		case "+":
			each(citeBare, x.L, x.R)
		default:
			each(citeValue, x.L, x.R)
		}
	case *Call:
		switch x.Fn {
		case "exact":
			each(citeBare, x.Args...)
		case "contains":
			c.in = true
			each(citeShape, x.Args...)
		default:
			each(citeValue, x.Args...)
		}
	case *Rule:
		c.in = c.in || x.Kind != "if" && x.Kind != "one" && x.Kind != "either"
		each(citeShape, x.Args...)
		each(citeShape, x.Rest, x.Key)
		for _, p := range x.Patterns {
			each(citeShape, p.Val)
		}
	case *Interp:
		each(citeValue, x.Parts...)
	case *Select:
		each(citeValue, x.X)
	case *Index:
		each(citeValue, x.X, x.I)
	}
}

// Cites diz se uma expressão usa um nome.
func Cites(e Expr, name string) (found bool) {
	cites(e, cite{}, func(c cite) { found = found || c.id.Name == name })
	return
}

// Group são definições que se citam entre si, na ordem do arquivo. Quase sempre é uma só, que não cita a si mesma.
type Group struct {
	Vars      []*VarDecl
	Recursive bool
}

func (g *Group) has(name string) bool {
	for _, v := range g.Vars {
		if v.Name == name {
			return true
		}
	}
	return false
}

// Groups põe as definições na ordem em que podem ser calculadas. Sem recursão, é a ordem do arquivo. isType diz os nomes
// que já significam outra coisa: em let date = { d: date }, o de dentro é o tipo.
func Groups(vars []*VarDecl, isType func(string) bool) []*Group {
	at := map[string]int{}
	for i, v := range vars {
		if _, dup := at[v.Name]; !dup && !isType(v.Name) {
			at[v.Name] = i
		}
	}
	// Tarjan: um grupo só sai depois de todos os que ele usa.
	var out []*Group
	var stack []int
	index, low, on := map[int]int{}, map[int]int{}, map[int]bool{}
	var visit func(i int)
	visit = func(i int) {
		index[i], low[i] = len(index)+1, len(index)+1
		stack, on[i] = append(stack, i), true
		self := false
		cites(vars[i].Val, cite{}, func(c cite) {
			j, ok := at[c.id.Name]
			switch {
			case !ok:
			case index[j] == 0:
				visit(j)
				low[i] = min(low[i], low[j])
			case on[j]:
				low[i] = min(low[i], index[j])
			}
			self = self || ok && i == j
		})
		if low[i] != index[i] {
			return
		}
		in := map[int]bool{}
		for {
			j := stack[len(stack)-1]
			stack, on[j], in[j] = stack[:len(stack)-1], false, true
			if j == i {
				break
			}
		}
		g := &Group{Recursive: self || len(in) > 1}
		for j, v := range vars {
			if in[j] {
				g.Vars = append(g.Vars, v)
			}
		}
		out = append(out, g)
	}
	for i := range vars {
		if index[i] == 0 {
			visit(i)
		}
	}
	return out
}

// code escolhe entre os erros de let e os de um esquema, em que a dica precisa falar de JSON.
func (c *checker) code(let, schema string) string {
	if c.schema {
		return schema
	}
	return let
}

// recursion confere um grupo que se cita: a forma não pode depender do próprio valor, e algum dado precisa caber nela.
func (c *checker) recursion(g *Group) {
	bad := false
	direct := map[string][]cite{} // citações sem nada em volta
	for i, v := range g.Vars {
		cites(v.Val, cite{}, func(x cite) {
			to := -1
			for j, w := range g.Vars {
				if w.Name == x.id.Name {
					to = j
				}
			}
			if to < 0 {
				return
			}
			if x.mode == citeValue || x.mode == citeBare && to >= i || v.Override || g.Vars[to].Override {
				bad = true
				c.err(x.id.Pos, c.code("let.own_value", "schema.own_value"), "name", x.id.Name)
			} else if !x.in {
				direct[v.Name] = append(direct[v.Name], x)
			}
		})
	}
	if bad {
		return
	}
	for _, v := range g.Vars { // let A = A | int: nada diz o que é A
		seen := map[string]bool{}
		var back func(n string) bool
		back = func(n string) bool {
			for _, x := range direct[n] {
				if x.id.Name == v.Name {
					return true
				}
				if !seen[x.id.Name] {
					seen[x.id.Name] = true
					if back(x.id.Name) {
						return true
					}
				}
			}
			return false
		}
		if back(v.Name) {
			c.err(v.Pos, c.code("let.own_value", "schema.own_value"), "name", v.Name)
			return
		}
	}
	ends := map[string]bool{}
	for range g.Vars {
		for _, v := range g.Vars {
			ends[v.Name] = ends[v.Name] || finite(v.Val, g, ends)
		}
	}
	for _, v := range g.Vars {
		if ends[v.Name] {
			continue
		}
		var why cite
		cites(v.Val, cite{}, func(x cite) {
			if why.id == nil && x.field != "" && g.has(x.id.Name) && !ends[x.id.Name] {
				why = x
			}
		})
		if why.id == nil { // [No], sem um campo para mostrar
			c.err(v.Pos, c.code("let.endless_list", "schema.endless_list"), "name", v.Name)
		} else {
			c.err(why.id.Pos, c.code("let.endless", "schema.endless"), "name", v.Name, "field", why.field, "to", why.id.Name)
		}
		return
	}
}

// finite diz se algum dado que termina pode caber na forma. Na dúvida, sim.
func finite(e Expr, g *Group, ends map[string]bool) bool {
	all := func(l []Expr) bool {
		for _, x := range l {
			if !finite(x, g, ends) {
				return false
			}
		}
		return true
	}
	switch x := e.(type) {
	case *Ident:
		return x.Type || !g.has(x.Name) || ends[x.Name]
	case *Object:
		for _, f := range x.Fields {
			if !f.Optional && !finite(f.Val, g, ends) {
				return false
			}
		}
	case *List:
		return all(x.Elems) // [...No] pode ser vazia
	case *Binary:
		switch x.Op {
		case "&":
			return finite(x.L, g, ends) && finite(x.R, g, ends)
		case "|":
			return finite(x.L, g, ends) || finite(x.R, g, ends)
		case "+": // o lado direito pode trocar o campo que não terminava
			return finite(x.R, g, ends)
		}
	case *Rule:
		switch x.Kind {
		case "one", "either":
			return slices.ContainsFunc(x.Args, func(y Expr) bool { return finite(y, g, ends) })
		case "contains":
			return x.Min == 0 || all(x.Args)
		}
	case *Call:
		if x.Fn == "exact" || x.Fn == "contains" {
			return all(x.Args)
		}
	}
	return true
}
