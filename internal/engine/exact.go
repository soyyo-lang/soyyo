package engine

import (
	"slices"

	"github.com/soyyo-lang/soyyo/internal/i18n"
)

// onlyC é a parte de exact(forma) que recusa os campos de que a forma não fala, quando ela não é um objeto só. Vem sempre em um
// andC com a própria forma, que confere o resto.
type onlyC struct{ x any }

func (c onlyC) String() string { return "exact(" + Repr(c.x) + ")" }

func (c onlyC) match(v any, at string, m *matcher) {
	o, ok := v.(*Object)
	if !ok {
		return
	}
	known := map[string]bool{}
	if m.fields(c.x, o, at, known) {
		return
	}
	for _, k := range o.Keys {
		if !known[k] {
			m.n++
			m.fail(join(at, k), i18n.T("want.no_extra"), got(o.M[k]))
			m.out[len(m.out)-1].v, m.out[len(m.out)-1].set = o.M[k], true
		}
	}
}

// fields junta em known os campos de o de que a forma fala. Em alternativas e condições, só conta a que vale para este valor. true
// se ela descreve qualquer campo.
func (m *matcher) fields(s any, o *Object, at string, known map[string]bool) bool {
	switch x := unref(s).(type) {
	case *Object:
		for _, k := range x.Keys {
			known[k] = true
		}
	case andC:
		return m.fields(x.a, o, at, known) || m.fields(x.b, o, at, known)
	case orC:
		return m.anyOf([]any{x.a, x.b}, o, at, known)
	case oneC:
		return m.anyOf(x.alts, o, at, known)
	case condC:
		if len(m.try(x.cond, o, at)) > 0 {
			return m.fields(x.no, o, at, known)
		}
		return m.fields(x.cond, o, at, known) || m.fields(x.yes, o, at, known)
	case mapC:
		if x.rest != nil {
			return true
		}
		for k := range x.known {
			known[k] = true
		}
		for _, k := range o.Keys {
			known[k] = known[k] || slices.ContainsFunc(x.patterns, func(p patternC) bool { return p.re.MatchString(k) })
		}
	}
	return false
}

func (m *matcher) anyOf(alts []any, o *Object, at string, known map[string]bool) (all bool) {
	for _, a := range alts {
		if len(m.try(a, o, at)) == 0 {
			all = m.fields(a, o, at, known) || all
		}
	}
	return
}

// describesObject diz se a forma fala de campos: em exact(int) ou exact(api.Status), eles não existem.
func describesObject(s any) bool {
	switch x := s.(type) {
	case *Object, mapC, refC:
		return true
	case andC:
		return describesObject(x.a) || describesObject(x.b)
	case orC:
		return describesObject(x.a) || describesObject(x.b)
	case oneC:
		return slices.ContainsFunc(x.alts, describesObject)
	case condC:
		return describesObject(x.yes) || describesObject(x.no)
	}
	return false
}
