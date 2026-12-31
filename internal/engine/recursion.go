package engine

import (
	"reflect"
	"slices"

	"github.com/soyyo-lang/soyyo/internal/lang"
)

// refC é uma forma citada antes de estar pronta: a própria, ou outra do mesmo grupo. Quem percorre uma forma não deve entrar
// aqui sem um valor para acompanhar, ou não termina.
type refC struct {
	name string
	to   *refTo
}

type refTo struct {
	v      any
	secret bool // tem um secret em algum ponto
}

func (c refC) String() string { return c.name }

func (c refC) match(v any, at string, m *matcher) {
	m.n--
	k := seenKey{to: c.to, at: at}
	switch x := v.(type) {
	case *Object:
		k.v = reflect.ValueOf(x).Pointer()
	case []any:
		k.v = reflect.ValueOf(x).Pointer()
	}
	if k.v == 0 || m.seen == nil {
		m.match(c.to.v, v, at)
		return
	}
	out, ok := m.seen[k]
	if !ok {
		out = m.try(c.to.v, v, at)
		m.seen[k] = out
	}
	m.out = append(m.out, out...)
}

// unref troca a citação pela forma.
func unref(v any) any {
	for {
		c, ok := v.(refC)
		if !ok {
			return v
		}
		v = c.to.v
	}
}

func isTypeName(n string) bool { return slices.Contains(typeNames, n) }

// define calcula definições que podem se citar, e as guarda com set. eval recebe cada uma na ordem do arquivo.
func define(g *lang.Group, set func(name string, v any), eval func(v *lang.VarDecl) (any, error)) error {
	refs := map[string]*refTo{}
	if g.Recursive {
		for _, v := range g.Vars {
			refs[v.Name] = &refTo{}
			set(v.Name, refC{v.Name, refs[v.Name]})
		}
	}
	for _, v := range g.Vars {
		x, err := eval(v)
		if err != nil {
			return err
		}
		set(v.Name, x)
		if r := refs[v.Name]; r != nil {
			r.v = x
		}
	}
	for again := true; again; { // um secret em uma vale para as que a citam
		again = false
		seen := map[*Object]bool{}
		for _, r := range refs {
			if !r.secret && secretIn(r.v, seen) {
				r.secret, again = true, true
				seen = map[*Object]bool{} // o que foi visto pode citar esta
			}
		}
	}
	return nil
}

// recursive diz se a forma leva de volta a uma que se cita.
func recursive(s any) bool {
	switch x := s.(type) {
	case refC:
		return true
	case andC:
		return recursive(x.a) || recursive(x.b)
	case orC:
		return recursive(x.a) || recursive(x.b)
	case oneOfC:
		return slices.ContainsFunc(x.items, recursive)
	case notC:
		return recursive(x.x)
	case secretC:
		return recursive(x.x)
	case checked:
		return recursive(x.Shape)
	case condC:
		return recursive(x.cond) || recursive(x.yes) || recursive(x.no)
	case oneC:
		return slices.ContainsFunc(x.alts, recursive)
	case mapC:
		return recursive(x.rest) || slices.ContainsFunc(x.patterns, func(p patternC) bool { return recursive(p.x) })
	case countC:
		return recursive(x.x)
	case itemsC:
		return recursive(x.rest) || slices.ContainsFunc(x.head, recursive)
	case containsC:
		return recursive(x.x)
	case openList:
		return recursive(x.rest) || slices.ContainsFunc(x.head, recursive)
	case []any:
		return slices.ContainsFunc(x, recursive)
	case *Object:
		for _, k := range x.Keys {
			if recursive(x.M[k]) {
				return true
			}
		}
	}
	return false
}

// ends diz se um valor da forma pode parar aqui, sem passar por outra que se cita.
func ends(s any) bool {
	switch x := s.(type) {
	case refC:
		return false
	case andC:
		return ends(x.a) && ends(x.b)
	case orC:
		return ends(x.a) || ends(x.b)
	case oneOfC:
		return slices.ContainsFunc(x.items, ends)
	case oneC:
		return slices.ContainsFunc(x.alts, ends)
	case condC:
		return ends(x.yes) || ends(x.no)
	case countC:
		return x.min == 0 || ends(x.x)
	case containsC:
		return ends(x.x)
	case openList:
		return !slices.ContainsFunc(x.head, func(y any) bool { return !ends(y) })
	case []any:
		return !slices.ContainsFunc(x, func(y any) bool { return !ends(y) })
	case *Object:
		for _, k := range x.Keys {
			if !x.Opt[k] && !ends(x.M[k]) {
				return false
			}
		}
	}
	return true
}
