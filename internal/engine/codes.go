package engine

import (
	"strings"
	"unicode/utf8"

	"github.com/soyyo-lang/soyyo/internal/i18n"
	"github.com/soyyo-lang/soyyo/internal/lang"
)

// ---- one_of(lista): a | b | c, com os valores vindos de uma lista ----

type oneOfC struct{ items []any }

func newOneOf(l []any) (any, error) {
	if len(l) == 0 {
		return nil, i18n.E("one_of.empty")
	}
	return oneOfC{l}, nil
}

func (c oneOfC) String() string {
	if len(c.items) > 8 {
		return i18n.N("want.one_of", len(c.items))
	}
	return "one_of(" + Repr(c.items) + ")"
}

func (c oneOfC) match(v any, at string, m *matcher) {
	for _, x := range c.items {
		if len(m.try(x, v, at)) == 0 {
			return
		}
	}
	m.fail(at, c.String(), got(v))
	if s, ok := v.(string); ok {
		var opts []string
		for _, x := range c.items {
			if t, ok := x.(string); ok {
				opts = append(opts, t)
			}
		}
		if n := lang.Nearest(s, opts); n != "" {
			m.hint(i18n.T("did_you_mean", "name", n))
		}
	}
}

// ---- format("###-##", x): pontuação em posições fixas ----

func format(pattern string, x any) (any, error) {
	if strings.Count(pattern, "#") == 0 {
		return nil, i18n.E("format.no_marks", "pattern", pattern)
	}
	switch x := x.(type) {
	case string:
		s, ok := formatC{pattern, nil}.put(x)
		if !ok {
			return nil, i18n.E("format.size", "pattern", pattern, "want", strings.Count(pattern, "#"), "got", utf8.RuneCountInString(x))
		}
		return s, nil
	case Shape:
		return formatC{pattern, x}, nil
	}
	return nil, i18n.E("function.argument", "n", 2, "name", "format", "want", i18n.T("kind.string"), "type", kind(x), "usage", funcUsage("format"))
}

type formatC struct {
	pattern string
	x       any
}

func (c formatC) String() string { return "format(" + Repr(c.pattern) + ", " + Repr(c.x) + ")" }

func (c formatC) put(s string) (string, bool) {
	r := []rune(s)
	if len(r) != strings.Count(c.pattern, "#") {
		return "", false
	}
	var b strings.Builder
	for _, p := range c.pattern {
		if p == '#' {
			p, r = r[0], r[1:]
		}
		b.WriteRune(p)
	}
	return b.String(), true
}

func (c formatC) take(s string) (string, bool) {
	r, p := []rune(s), []rune(c.pattern)
	if len(r) != len(p) {
		return "", false
	}
	var b strings.Builder
	for i := range p {
		if p[i] == '#' {
			b.WriteRune(r[i])
		} else if p[i] != r[i] {
			return "", false
		}
	}
	return b.String(), true
}

func (c formatC) match(v any, at string, m *matcher) {
	s, ok := v.(string)
	if ok {
		s, ok = c.take(s)
	}
	if !ok {
		m.fail(at, i18n.T("want.format", "pattern", c.pattern), got(v))
		return
	}
	if d, _ := Match(c.x, s, at, m.pos); len(d) > 0 {
		m.fail(at, c.String(), got(v))
		if d[0].Hint != "" {
			m.hint(d[0].Hint)
		}
	}
}

func (c formatC) fake(f *faker, at string) (any, error) {
	for range fakeTries {
		v, err := f.gen(c.x, at)
		if err != nil {
			return nil, err
		}
		s, ok := v.(string)
		if !ok {
			break
		}
		if s, ok = c.put(s); ok {
			return s, nil
		}
	}
	return nil, impossible(c, at)
}

// ---- check_digits(base, { mod, digits, weights }): dígito verificador por soma ponderada ----

type digitsC struct {
	x       any
	mod, n  int
	weights []int64
	luhn    bool
}

func newDigits(x any, o *Object) (any, error) {
	bad := func(field, want string) error { return i18n.E("check_digits.option", "field", field, "want", want) }
	c := digitsC{x: x, mod: 11, n: 1}
	if !isShape(x) {
		if _, ok := x.(string); !ok {
			return nil, i18n.E("function.argument", "n", 1, "name", "check_digits", "want", i18n.T("kind.string"), "type", kind(x), "usage", funcUsage("check_digits"))
		}
	}
	for _, k := range o.Keys {
		switch v := o.M[k]; k {
		case "mod":
			n, ok := v.(int64)
			if !ok || n < 2 || n > 11 {
				return nil, bad(k, "2..11")
			}
			c.mod = int(n)
		case "digits":
			n, ok := v.(int64)
			if !ok || n < 1 || n > 9 {
				return nil, bad(k, "1..9")
			}
			c.n = int(n)
		case "weights":
			l, _ := v.([]any)
			for _, w := range l {
				n, ok := w.(int64)
				if !ok || n < 0 || n > 1000 {
					return nil, bad(k, "[9, 8, 7, 6, 5, 4, 3, 2]")
				}
				c.weights = append(c.weights, n)
			}
		case "sum":
			if v != "digits" {
				return nil, bad(k, `"digits"`)
			}
			c.luhn = true
		default:
			e := i18n.E("check_digits.unknown", "field", k, "fields", strings.Join(digitsOptions, ", "))
			if n := lang.Nearest(k, digitsOptions); n != "" {
				e.Hint = i18n.T("did_you_mean", "name", n)
			}
			return nil, e
		}
	}
	if len(c.weights) == 0 {
		return nil, bad("weights", "[9, 8, 7, 6, 5, 4, 3, 2]")
	}
	return c, nil
}

var digitsOptions = []string{"mod", "digits", "weights", "sum"}

func (c digitsC) String() string { return "check_digits(" + Repr(c.x) + ")" }

// add calcula e acrescenta os dígitos. Os pesos valem da direita para a esquerda e se repetem; uma letra vale o código
// ASCII menos 48, como no CNPJ alfanumérico; e um resultado 10, que não cabe em um dígito, vira 0.
func (c digitsC) add(s string) (string, bool) {
	for range c.n {
		sum := int64(0)
		for i := range len(s) {
			ch := s[len(s)-1-i]
			if (ch < '0' || ch > '9') && (ch < 'A' || ch > 'Z') {
				return "", false
			}
			p := int64(ch-'0') * c.weights[len(c.weights)-1-i%len(c.weights)]
			if c.luhn {
				for q := p; q > 9; p = q {
					q = 0
					for ; p > 0; p /= 10 {
						q += p % 10
					}
				}
			}
			sum += p
		}
		m := int64(c.mod)
		s += string(rune('0' + (m-sum%m)%m%10))
	}
	return s, true
}

func (c digitsC) match(v any, at string, m *matcher) {
	s, ok := v.(string)
	if !ok || len(s) <= c.n || !accepts(c.x, s[:len(s)-c.n]) {
		m.fail(at, c.String(), got(v))
		return
	}
	want, ok := c.add(s[:len(s)-c.n])
	if ok && want == s {
		return
	}
	m.fail(at, c.String(), got(v))
	if ok {
		m.hint(i18n.N("check_digits.wrong", c.n, "want", want[len(s)-c.n:]))
	}
}

func (c digitsC) fake(f *faker, at string) (any, error) {
	v, err := f.gen(c.x, at)
	if err != nil {
		return nil, err
	}
	if s, ok := v.(string); ok {
		if s, ok = c.add(s); ok {
			return s, nil
		}
	}
	return nil, impossible(c, at)
}
