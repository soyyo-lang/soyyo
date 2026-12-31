package engine

import (
	"fmt"
	"net/mail"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/soyyo-lang/soyyo/internal/i18n"
	"github.com/soyyo-lang/soyyo/internal/lang"
)

// Shape é uma restrição: qualquer coisa que pode aceitar ou recusar um valor.
type Shape interface {
	String() string
	match(v any, at string, m *matcher)
}

type Mismatch struct {
	Path, Want, Got, Hint string
	Pos                   lang.Pos

	v     any     // o valor recusado
	among *Object // onde o campo faltou
	set   bool
}

type matcher struct {
	pos lang.Pos
	out []Mismatch
	n   int // comparações feitas
	// O que cada forma que se cita já disse de cada valor. Sem isso, em Soma | Conta, as duas desceriam até o fim em cada
	// nível, e o trabalho dobraria a cada um.
	seen  map[seenKey][]Mismatch
	first bool // só interessa se o valor serve: para na primeira diferença
}

type seenKey struct {
	to *refTo
	at string
	v  uintptr
}

// try compara à parte, sem juntar as diferenças às de m.
func (m *matcher) try(shape, v any, at string) []Mismatch {
	if m.seen == nil {
		m.seen = map[seenKey][]Mismatch{}
	}
	x := &matcher{pos: m.pos, seen: m.seen, first: m.first}
	x.match(shape, v, at)
	return x.out
}

func (m *matcher) fail(at, want string, got string) {
	m.out = append(m.out, Mismatch{Path: at, Want: want, Got: got, Pos: m.pos})
}

func (m *matcher) hint(h string) { m.out[len(m.out)-1].Hint = h }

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
		return i18n.T("got.missing")
	}
	return clip(Repr(v), 300)
}

func clip(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n]) + cutAfter + i18n.T("more_chars", "n", len(r)-n)
}

func (m *matcher) match(shape, v any, at string) {
	if m.first && len(m.out) > 0 {
		return
	}
	n := len(m.out)
	m.compare(shape, v, at)
	for i := n; i < len(m.out); i++ { // quem está mais dentro já marcou o seu
		if !m.out[i].set {
			m.out[i].v, m.out[i].set = v, true
		}
	}
}

func (m *matcher) compare(shape, v any, at string) {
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
			m.fail(at, i18n.T("want.list_size", "count", items(len(s))), i18n.T("got.list", "count", items(len(l)), "value", got(v)))
		}
		for i := 0; i < len(s) && i < len(l); i++ {
			m.match(s[i], l[i], fmt.Sprintf("%s[%d]", at, i))
		}
	default:
		m.n++
		if !equal(shape, v) {
			g := got(v)
			if Text(shape) == Text(v) { // 1 e "1": o texto igual esconderia a diferença
				g = i18n.T("got.type", "value", g, "type", kind(v), "want", kind(shape))
			}
			m.fail(at, clip(Repr(shape), 300), differs(shape, v, g))
		}
	}
}

// differs mostra onde dois textos longos se separam, para ninguém precisar caçar.
func differs(want, v any, g string) string {
	a, ok1 := want.(string)
	b, ok2 := v.(string)
	if !ok1 || !ok2 || len(a) < 30 || len(b) < 30 {
		return g
	}
	x, y := []rune(a), []rune(b)
	n := 0
	for n < len(x) && n < len(y) && x[n] == y[n] {
		n++
	}
	if n == 0 {
		return g
	}
	// 61: a marca do corte também conta, e a pessoa vê 60.
	return i18n.T("got.differs", "value", g, "n", n+1, "tail", clip(Repr("…"+cutBefore+string(y[max(0, n-10):])), 61))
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
					m.fail(fmt.Sprintf("%s[%d]", at, i), Repr(s.M[k]), i18n.T("got.short_list", "count", items(len(l))))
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
		m.fail(at, i18n.T("want.object", "shape", clip(Repr(s), 120)), got(v))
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
			m.fail(join(at, k), Repr(s.M[k]), i18n.T("got.missing_among", "fields", clip(strings.Join(o.Keys, ", "), 160)))
			m.out[len(m.out)-1].among = o
			if n := lang.Nearest(k, o.Keys); n != "" {
				m.hint(i18n.T("did_you_mean", "name", n))
			}
			continue
		}
		m.match(s.M[k], x, join(at, k))
	}
	if s.Exact {
		m.pos = saved
		for _, k := range o.Keys {
			if _, ok := s.M[k]; !ok {
				m.n++
				m.fail(join(at, k), i18n.T("want.no_extra"), got(o.M[k]))
				m.out[len(m.out)-1].v, m.out[len(m.out)-1].set = o.M[k], true
			}
		}
	}
}

// ---- tipos: string, int, uuid, email... ----

type typeC string

func (t typeC) String() string { return string(t) }

// typeNames são os tipos da linguagem; a descrição de cada um está em type.* no catálogo.
var typeNames = []string{"any", "absent", "string", "int", "number", "bool", "list", "object", "uuid", "email", "url", "datetime", "date"}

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
	case "uri": // só nos esquemas: aceita também mailto: e urn:
		if isStr {
			u, err := url.Parse(s)
			ok = err == nil && u.Scheme != ""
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
		g = i18n.T("got.kind", "value", g, "type", kind(v))
	}
	if ok, _ := r.(bool); !ok || err != nil {
		m.fail(at, c.String(), g)
	}
}

type andC struct{ a, b any }

func (c andC) String() string {
	if _, ok := c.b.(onlyC); ok {
		return c.b.(onlyC).String()
	}
	return Repr(c.a) + " & " + Repr(c.b)
}
func (c andC) match(v any, at string, m *matcher) {
	n := len(m.out)
	m.match(c.a, v, at)
	if len(m.out) == n {
		m.match(c.b, v, at)
		return
	}
	// `int & >0` com um texto deve dar um erro só. Mas em dois objetos, os erros são de campos: mostra os dos dois lados.
	if m.first || !inside(m.out[n:], at) {
		return
	}
	more := m.try(c.b, v, at)
	if !inside(more, at) {
		return
	}
	for _, x := range more {
		if !slices.ContainsFunc(m.out[n:], func(y Mismatch) bool { return y.Path == x.Path }) {
			m.out = append(m.out, x)
		}
	}
}

// inside diz se todas as diferenças são de algo dentro do valor, e não dele mesmo.
func inside(l []Mismatch, at string) bool {
	return !slices.ContainsFunc(l, func(x Mismatch) bool { return x.Path == at })
}

type orC struct{ a, b any }

func (c orC) String() string { return Repr(c.a) + " | " + Repr(c.b) }
func (c orC) match(v any, at string, m *matcher) {
	a := m.try(c.a, v, at)
	if len(a) == 0 {
		return
	}
	b := m.try(c.b, v, at)
	if len(b) == 0 {
		return
	}
	// Em No | null, um objeto só podia ser No: o que importa é o campo errado lá dentro.
	switch x, y := sameKind(c.a, v), sameKind(c.b, v); {
	case x && !y && c.b == nil:
		m.out = append(m.out, a...)
	case y && !x && c.a == nil:
		m.out = append(m.out, b...)
	default:
		m.fail(at, c.String(), got(v))
	}
}

// sameKind diz se a forma e o valor são os dois objetos, ou as duas listas.
func sameKind(s, v any) bool {
	for _, p := range conj(s) {
		switch p.(type) {
		case *Object:
			_, ok := v.(*Object)
			return ok
		case []any, openList:
			_, ok := v.([]any)
			return ok
		}
	}
	return false
}

type notC struct{ x any }

func (c notC) String() string { return "!" + Repr(c.x) }
func (c notC) match(v any, at string, m *matcher) {
	if x := m.try(c.x, v, at); len(x) == 0 {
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
		m.fail(at, i18n.T("want.list_min", "count", items(len(c.head))), got(v))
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
	if x := m.try(c.x, n, at); len(x) > 0 {
		m.fail(at, c.String(), i18n.T("got.size", "n", n, "value", got(v)))
	}
}

type containsC struct{ x any }

func (c containsC) String() string { return "contains(" + Repr(c.x) + ")" }
func (c containsC) match(v any, at string, m *matcher) {
	if !m.contains(v, c.x) {
		m.fail(at, c.String(), got(v))
	}
}

func containsVal(v, x any) bool { return (&matcher{}).contains(v, x) }

func (m *matcher) contains(v, x any) bool {
	switch h := v.(type) {
	case string:
		s, ok := x.(string)
		return ok && strings.Contains(h, s)
	case []any:
		for _, e := range h {
			if len(m.try(x, e, "")) == 0 {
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
		return nil, i18n.E("regex.invalid", "err", strings.TrimPrefix(err.Error(), "error parsing regexp: "))
	}
	reCache.Store(s, r)
	return r, nil
}
