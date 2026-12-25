package engine

import (
	"fmt"
	"net/mail"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"soyyo/internal/lang"
)

// Shape é uma restrição: qualquer coisa que pode aceitar ou recusar um valor.
type Shape interface {
	String() string
	match(v any, at string, m *matcher)
}

type Mismatch struct {
	Path, Want, Got string
	Pos             lang.Pos
}

type matcher struct {
	pos lang.Pos
	out []Mismatch
	n   int // comparações feitas
}

func (m *matcher) fail(at, want string, got string) {
	m.out = append(m.out, Mismatch{at, want, got, m.pos})
}

// Match compara um valor com uma forma e devolve todas as diferenças.
func Match(shape, v any, at string, pos lang.Pos) ([]Mismatch, int) {
	m := &matcher{pos: pos}
	m.match(shape, v, at)
	return m.out, m.n
}

func join(at, k string) string {
	if at == "" {
		return k
	}
	return at + "." + k
}

type missing struct{} // marca um campo que não existe

func got(v any) string {
	if _, ok := v.(missing); ok {
		return "(campo ausente)"
	}
	return clip(Repr(v), 300)
}

func clip(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n]) + fmt.Sprintf("… (+%d)", len(r)-n)
}

func (m *matcher) match(shape, v any, at string) {
	switch s := shape.(type) {
	case Shape:
		m.n++
		s.match(v, at, m)
	case *Object:
		m.object(s, v, at)
	case []any:
		l, ok := v.([]any)
		if !ok {
			m.n++
			m.fail(at, Repr(s), got(v))
			return
		}
		if len(l) != len(s) {
			m.n++
			m.fail(at, fmt.Sprintf("lista com %d item(ns)", len(s)), fmt.Sprintf("%d item(ns): %s", len(l), got(v)))
		}
		for i := 0; i < len(s) && i < len(l); i++ {
			m.match(s[i], l[i], fmt.Sprintf("%s[%d]", at, i))
		}
	default:
		m.n++
		if !equal(shape, v) {
			g := got(v)
			if Text(shape) == Text(v) {
				g += " (tipo " + typeName(v) + ", esperado " + typeName(shape) + ")"
			}
			m.fail(at, Repr(shape), g)
		}
	}
}

func (m *matcher) object(s *Object, v any, at string) {
	saved := m.pos
	defer func() { m.pos = saved }()
	if l, ok := v.([]any); ok { // body.itens.0.id
		allIdx := len(s.Keys) > 0
		for _, k := range s.Keys {
			if _, err := strconv.Atoi(k); err != nil {
				allIdx = false
			}
		}
		if allIdx {
			for _, k := range s.Keys {
				i, _ := strconv.Atoi(k)
				if p, ok := s.Pos[k]; ok {
					m.pos = p
				}
				if i >= len(l) {
					m.n++
					m.fail(fmt.Sprintf("%s[%d]", at, i), Repr(s.M[k]), fmt.Sprintf("(a lista só tem %d item(ns))", len(l)))
					continue
				}
				m.match(s.M[k], l[i], fmt.Sprintf("%s[%d]", at, i))
			}
			return
		}
	}
	o, ok := v.(*Object)
	if !ok {
		m.n++
		m.fail(at, "object "+clip(Repr(s), 120), got(v))
		return
	}
	for _, k := range s.Keys {
		if p, ok := s.Pos[k]; ok {
			m.pos = p
		}
		x, has := o.M[k]
		if !has {
			if s.Opt[k] {
				continue
			}
			if t, ok := s.M[k].(typeC); ok && t == "absent" {
				m.n++
				continue
			}
			m.n++
			m.fail(join(at, k), Repr(s.M[k]), "(campo ausente; existem: "+clip(strings.Join(o.Keys, ", "), 160)+")")
			continue
		}
		m.match(s.M[k], x, join(at, k))
	}
	if s.Exact {
		m.pos = saved
		for _, k := range o.Keys {
			if _, ok := s.M[k]; !ok {
				m.n++
				m.fail(join(at, k), "nenhum campo extra", got(o.M[k]))
			}
		}
	}
}

// ---- tipos: string, int, uuid, email... ----

type typeC string

func (t typeC) String() string { return string(t) }

var Types = map[string]string{
	"any": "qualquer valor, inclusive null", "absent": "o campo não pode existir",
	"string": "texto", "int": "número inteiro", "number": "inteiro ou decimal", "bool": "true ou false",
	"list": "lista", "object": "objeto", "uuid": "texto no formato UUID", "email": "endereço de e-mail",
	"url": "URL absoluta", "datetime": "data e hora RFC 3339", "date": "data AAAA-MM-DD",
}

var uuidRE = regexp.MustCompile(`^[0-9a-fA-F]{8}-([0-9a-fA-F]{4}-){3}[0-9a-fA-F]{12}$`)

func (t typeC) match(v any, at string, m *matcher) {
	ok := false
	s, isStr := v.(string)
	switch t {
	case "any":
		ok = true
	case "string":
		ok = isStr
	case "int":
		_, ok = v.(int64)
		if f, is := v.(float64); is {
			ok = f == float64(int64(f))
		}
	case "number":
		_, ok = num(v)
	case "bool":
		_, ok = v.(bool)
	case "list":
		_, ok = v.([]any)
	case "object":
		_, ok = v.(*Object)
	case "uuid":
		ok = isStr && uuidRE.MatchString(s)
	case "email":
		if isStr {
			a, err := mail.ParseAddress(s)
			ok = err == nil && a.Address == s
		}
	case "url":
		if isStr {
			u, err := url.Parse(s)
			ok = err == nil && u.Scheme != "" && u.Host != ""
		}
	case "datetime":
		_, err := time.Parse(time.RFC3339Nano, s)
		ok = isStr && err == nil
	case "date":
		_, err := time.Parse("2006-01-02", s)
		ok = isStr && err == nil
	}
	if !ok {
		m.fail(at, string(t), got(v))
	}
}

// ---- >0  <=500ms  !=""  =~'regex' ----

type cmpC struct {
	op string
	v  any
	re *regexp.Regexp
}

func (c cmpC) String() string {
	if c.re != nil {
		return c.op + "'" + c.re.String() + "'"
	}
	return c.op + Repr(c.v)
}

func (c cmpC) match(v any, at string, m *matcher) {
	r, err := binop(c.op, v, c.v, c.re)
	g := got(v)
	if err != nil {
		g += " (tipo " + typeName(v) + ")"
	}
	if ok, _ := r.(bool); !ok || err != nil {
		m.fail(at, c.String(), g)
	}
}

type andC struct{ a, b any }

func (c andC) String() string { return Repr(c.a) + " & " + Repr(c.b) }
func (c andC) match(v any, at string, m *matcher) {
	n := len(m.out)
	m.match(c.a, v, at)
	if len(m.out) == n { // `int & >0` com um texto deve dar um erro só
		m.match(c.b, v, at)
	}
}

type orC struct{ a, b any }

func (c orC) String() string { return Repr(c.a) + " | " + Repr(c.b) }
func (c orC) match(v any, at string, m *matcher) {
	if x, _ := Match(c.a, v, at, m.pos); len(x) == 0 {
		return
	}
	if x, _ := Match(c.b, v, at, m.pos); len(x) == 0 {
		return
	}
	m.fail(at, c.String(), got(v))
}

type notC struct{ x any }

func (c notC) String() string { return "!" + Repr(c.x) }
func (c notC) match(v any, at string, m *matcher) {
	if x, _ := Match(c.x, v, at, m.pos); len(x) == 0 {
		m.fail(at, c.String(), got(v))
	}
}

// openList é [a, b, ...T].
type openList struct {
	head []any
	rest any
}

func (c openList) String() string {
	s := strings.TrimSuffix(Repr(c.head), "]")
	if len(c.head) > 0 {
		s += ", "
	}
	s += "..."
	if c.rest != nil {
		s += Repr(c.rest)
	}
	return s + "]"
}

func (c openList) match(v any, at string, m *matcher) {
	l, ok := v.([]any)
	if !ok {
		m.fail(at, c.String(), got(v))
		return
	}
	if len(l) < len(c.head) {
		m.fail(at, fmt.Sprintf("lista com pelo menos %d item(ns)", len(c.head)), got(v))
		return
	}
	for i, x := range l {
		p := fmt.Sprintf("%s[%d]", at, i)
		if i < len(c.head) {
			m.match(c.head[i], x, p)
		} else if c.rest != nil {
			m.match(c.rest, x, p)
		}
	}
}

type lenC struct{ x any }

func (c lenC) String() string { return "len(" + Repr(c.x) + ")" }
func (c lenC) match(v any, at string, m *matcher) {
	n, ok := length(v)
	if !ok {
		m.fail(at, c.String(), got(v))
		return
	}
	if x, _ := Match(c.x, n, at, m.pos); len(x) > 0 {
		m.fail(at, c.String(), fmt.Sprintf("tamanho %d: %s", n, got(v)))
	}
}

type containsC struct{ x any }

func (c containsC) String() string { return "contains(" + Repr(c.x) + ")" }
func (c containsC) match(v any, at string, m *matcher) {
	if !containsVal(v, c.x) {
		m.fail(at, c.String(), got(v))
	}
}

func containsVal(v, x any) bool {
	switch h := v.(type) {
	case string:
		s, ok := x.(string)
		return ok && strings.Contains(h, s)
	case []any:
		for _, e := range h {
			if d, _ := Match(x, e, "", lang.Pos{}); len(d) == 0 {
				return true
			}
		}
	case *Object:
		if s, ok := x.(string); ok {
			_, has := h.M[s]
			return has
		}
	}
	return false
}

func length(v any) (int64, bool) {
	switch x := v.(type) {
	case string:
		return int64(len([]rune(x))), true
	case []any:
		return int64(len(x)), true
	case *Object:
		return int64(len(x.M)), true
	}
	return 0, false
}

func isShape(v any) bool {
	switch x := v.(type) {
	case Shape:
		return true
	case *Object:
		if len(x.Opt) > 0 || x.Exact {
			return true
		}
		for _, e := range x.M {
			if isShape(e) {
				return true
			}
		}
	case []any:
		for _, e := range x {
			if isShape(e) {
				return true
			}
		}
	}
	return false
}

var reCache sync.Map

func compileRE(s string) (*regexp.Regexp, error) {
	if r, ok := reCache.Load(s); ok {
		return r.(*regexp.Regexp), nil
	}
	r, err := regexp.Compile(s)
	if err != nil {
		return nil, fmt.Errorf("regex inválida: %v", err)
	}
	reCache.Store(s, r)
	return r, nil
}
