package engine

import (
	"math/big"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/soyyo-lang/soyyo/internal/i18n"
	"github.com/soyyo-lang/soyyo/internal/lang"
)

// As regras de um JSON Schema que a linguagem não escreve. Nas mensagens, aparecem em palavras: um código que o Soyyo não
// aceita só confundiria.

type (
	// condC é if/then/else, e também dependentRequired: se tem um campo, precisa de outros.
	condC struct {
		pos           lang.Pos
		cond, yes, no any
	}
	// oneC é oneOf: uma alternativa, e só uma.
	oneC struct {
		pos  lang.Pos
		alts []any
	}
	// mapC são os campos de nome livre.
	mapC struct {
		pos      lang.Pos
		known    map[string]bool // os que têm a própria regra
		patterns []patternC
		rest     any // nil: qualquer valor
		names    any // nil: qualquer nome
		closed   bool
	}
	patternC struct {
		pos lang.Pos
		re  *regexp.Regexp
		x   any
	}
	uniqueC   struct{ pos lang.Pos }
	multipleC struct {
		pos lang.Pos
		of  any
	}
	// countC é contains com minContains e maxContains.
	countC struct {
		pos      lang.Pos
		x        any
		min, max int64
	}
	// itemsC são as formas dos primeiros itens; uma lista mais curta também vale.
	itemsC struct {
		pos    lang.Pos
		head   []any
		rest   any
		closed bool
	}
)

// rule monta a regra que o tradutor escreveu.
func (e *Env) rule(x *lang.Rule) (any, error) {
	list := func(l []lang.Expr) (o []any, err error) {
		for _, y := range l {
			v, err := e.eval(y)
			if err != nil {
				return nil, err
			}
			o = append(o, v)
		}
		return o, nil
	}
	opt := func(y lang.Expr) (any, error) {
		if y == nil {
			return nil, nil
		}
		v, err := e.eval(y)
		if v == nil && err == nil { // null, e não "qualquer coisa"
			v = cmpC{op: "==", v: nil}
		}
		return v, err
	}
	var prev any
	args, err := list(x.Args)
	if err != nil {
		return nil, err
	}
	rest, err := opt(x.Rest)
	if err != nil {
		return nil, err
	}
	switch x.Kind {
	case "if":
		return condC{x.Pos, args[0], args[1], args[2]}, nil
	case "one":
		return oneC{x.Pos, args}, nil
	case "hidden":
		return hiddenC{x.Pos, e.eng}, nil
	case "either":
		var o any
		for i, a := range args {
			if o = a; i > 0 {
				o = orC{prev, a}
			}
			prev = o
		}
		return o, nil
	case "unique":
		return uniqueC{x.Pos}, nil
	case "multiple":
		return multipleC{x.Pos, args[0]}, nil
	case "contains":
		return countC{x.Pos, args[0], x.Min, x.Max}, nil
	case "items":
		return itemsC{x.Pos, args, rest, x.Closed}, nil
	case "map":
		c := mapC{pos: x.Pos, known: map[string]bool{}, rest: rest, closed: x.Closed}
		if c.names, err = opt(x.Key); err != nil {
			return nil, err
		}
		for _, n := range x.Names {
			c.known[n] = true
		}
		for _, p := range x.Patterns {
			re, err := compileRE(p.RE)
			if err != nil {
				return nil, wrap(p.Pos, err)
			}
			v, err := e.eval(p.Val)
			if err != nil {
				return nil, err
			}
			c.patterns = append(c.patterns, patternC{p.Pos, re, v})
		}
		return c, nil
	}
	return typeC("any"), nil // uma regra que deixou de valer
}

// from faz a falha apontar para a linha da regra, e não para a do campo.
func (m *matcher) from(p lang.Pos, fn func()) {
	old := m.pos
	if p.Line > 0 {
		m.pos = p
	}
	fn()
	m.pos = old
}

// ---- condição ----

func (c condC) String() string {
	return i18n.T("rule.if", "cond", Repr(c.cond), "yes", Repr(c.yes), "no", Repr(c.no))
}

func (c condC) match(v any, at string, m *matcher) {
	then, why := c.yes, "rule.because"
	if len(m.try(c.cond, v, at)) > 0 {
		then, why = c.no, "rule.because_not"
	}
	m.from(c.pos, func() {
		for _, x := range m.try(then, v, at) {
			if x.Want == "any" && x.among != nil {
				x.Want = i18n.T("want.present")
			}
			if x.Hint == "" {
				x.Hint = i18n.T(why, "why", reason(c.cond))
			}
			m.out = append(m.out, x)
		}
	})
}

// reason põe a condição em palavras: `country` é "BR". Usa o que o esquema diz, e nunca o valor que veio: ele pode ser secreto.
func reason(cond any) string {
	var l []string
	var walk func(s any, at string)
	walk = func(s any, at string) {
		for _, p := range split(s) {
			switch x := p.(type) {
			case *Object:
				for _, k := range x.Keys {
					walk(x.M[k], join(at, k))
				}
			case typeC:
				if x == "any" && at != "" {
					l = append(l, i18n.T("rule.present", "field", at))
				} else if x != "object" && x != "any" {
					l = append(l, i18n.T("rule.is", "field", orThis(at), "shape", string(x)))
				}
			default:
				if o, ok := p.(orC); ok { // "minimum" sem type vale para números, e o resto passa: isso não ajuda a entender
					if n, ok := o.b.(notC); ok {
						if _, ok := n.x.(typeC); ok {
							p = o.a
						}
					}
				}
				l = append(l, i18n.T("rule.is", "field", orThis(at), "shape", clip(Repr(p), 80)))
			}
		}
	}
	walk(cond, "")
	if len(l) == 0 || len(l) > 4 {
		return clip(Repr(cond), 160)
	}
	return strings.Join(l, i18n.T("rule.and"))
}

func orThis(at string) string {
	if at == "" {
		return i18n.T("rule.value")
	}
	return "`" + at + "`"
}

// hiddenC é um campo writeOnly em uma resposta: não devia vir, e costuma ser uma senha.
type hiddenC struct {
	pos lang.Pos
	eng *Engine
}

func (c hiddenC) String() string { return i18n.T("want.write_only") }
func (c hiddenC) match(v any, at string, m *matcher) {
	m.from(c.pos, func() { m.fail(at, c.String(), describe(v)) })
}

// ---- alternativas ----

func (c oneC) String() string {
	l := make([]string, len(c.alts))
	for i, x := range c.alts {
		l[i] = Repr(x)
	}
	return strings.Join(l, " | ")
}

func (c oneC) match(v any, at string, m *matcher) {
	var ok []any
	fails := make([][]Mismatch, len(c.alts))
	for i, x := range c.alts {
		if fails[i] = m.try(x, v, at); len(fails[i]) == 0 {
			ok = append(ok, x)
		}
	}
	m.from(c.pos, func() {
		switch {
		case len(ok) == 1:
		case len(ok) > 1:
			var l []string
			for _, x := range ok {
				l = append(l, clip(Repr(x), 120))
			}
			m.fail(at, i18n.T("want.just_one"), i18n.T("got.many_match", "n", len(ok), "shapes", strings.Join(l, "\n")))
		default:
			if i := meant(c.alts, v); i >= 0 {
				m.out = append(m.out, fails[i]...)
				return
			}
			m.fail(at, clip(c.String(), 300), got(v))
		}
	})
}

// meant acha a alternativa que a pessoa quis: a única em que os valores escritos, como type: "card", são os que vieram.
func meant(alts []any, v any) int {
	o, ok := v.(*Object)
	if !ok {
		return -1
	}
	found, objects, last := -1, 0, -1
	for i, a := range alts {
		s, _ := merge(conj(a))
		if s == nil {
			continue
		}
		objects, last = objects+1, i
		fixed := 0
		for _, k := range s.Keys {
			l, ok := values(split(s.M[k]))
			if !ok {
				continue
			}
			if x, has := o.M[k]; has && slices.ContainsFunc(l, func(y any) bool { return equal(y, x) }) {
				fixed++
			} else {
				fixed = -1
				break
			}
		}
		if fixed > 0 {
			if found >= 0 {
				return -1
			}
			found = i
		}
	}
	if found < 0 && objects == 1 {
		return last
	}
	return found
}

// ---- campos de nome livre ----

func (c mapC) String() string {
	var l []string
	for _, p := range c.patterns {
		l = append(l, i18n.T("rule.pattern", "re", p.re.String(), "shape", Repr(p.x)))
	}
	switch {
	case c.closed:
		l = append(l, i18n.T("want.no_extra"))
	case c.rest != nil:
		l = append(l, i18n.T("rule.others", "shape", Repr(c.rest)))
	}
	if c.names != nil {
		l = append(l, i18n.T("rule.names", "shape", Repr(c.names)))
	}
	return strings.Join(l, ", ")
}

func (c mapC) match(v any, at string, m *matcher) {
	o, ok := v.(*Object)
	if !ok {
		return
	}
	for _, k := range o.Keys {
		if c.names != nil && len(m.try(c.names, k, "")) > 0 {
			m.from(c.pos, func() {
				m.fail(join(at, k), i18n.T("rule.names", "shape", Repr(c.names)), i18n.T("got.name", "name", k))
				m.out[len(m.out)-1].v, m.out[len(m.out)-1].set = o.M[k], true
			})
		}
		taken := c.known[k]
		for _, p := range c.patterns {
			if p.re.MatchString(k) {
				taken = true
				m.from(p.pos, func() { m.match(p.x, o.M[k], join(at, k)) })
			}
		}
		switch {
		case taken:
		case c.closed:
			m.from(c.pos, func() {
				m.fail(join(at, k), i18n.T("want.no_extra"), got(o.M[k]))
				m.out[len(m.out)-1].v, m.out[len(m.out)-1].set = o.M[k], true
			})
		case c.rest != nil:
			m.from(c.pos, func() { m.match(c.rest, o.M[k], join(at, k)) })
		}
	}
}

// ---- listas e números ----

func (c uniqueC) String() string { return i18n.T("rule.unique") }

func (c uniqueC) match(v any, at string, m *matcher) {
	l, ok := v.([]any)
	if !ok {
		return
	}
	seen := map[string]int{}
	for i, x := range l {
		k := canon(x)
		if j, dup := seen[k]; dup {
			m.from(c.pos, func() {
				m.fail(at, c.String(), i18n.T("got.repeated", "a", j, "b", i, "value", clip(Repr(x), 200)))
			})
			return
		}
		seen[k] = i
	}
}

// canon é igual para valores iguais: 1 e 1.0, e objetos com os campos em outra ordem.
func canon(v any) string {
	switch x := v.(type) {
	case *Object:
		keys := slices.Clone(x.Keys)
		slices.Sort(keys)
		var b strings.Builder
		b.WriteByte('{')
		for _, k := range keys {
			b.WriteString(strconv.Quote(k) + ":" + canon(x.M[k]) + ",")
		}
		return b.String() + "}"
	case []any:
		var b strings.Builder
		b.WriteByte('[')
		for _, y := range x {
			b.WriteString(canon(y) + ",")
		}
		return b.String() + "]"
	case string:
		return strconv.Quote(x)
	}
	if r := decimal(v); r != nil {
		return r.RatString()
	}
	return Text(v)
}

// decimal é o número como foi escrito: em ponto flutuante, 19.99 não é múltiplo de 0.01.
func decimal(v any) *big.Rat {
	switch x := v.(type) {
	case int64:
		return new(big.Rat).SetInt64(x)
	case float64:
		r, ok := new(big.Rat).SetString(strconv.FormatFloat(x, 'g', -1, 64))
		if ok {
			return r
		}
	}
	return nil
}

func (c multipleC) String() string { return i18n.T("rule.multiple", "n", Repr(c.of)) }

func (c multipleC) match(v any, at string, m *matcher) {
	x, of := decimal(v), decimal(c.of)
	if x == nil || of == nil || of.Sign() == 0 {
		return
	}
	if !x.Quo(x, of).IsInt() {
		m.from(c.pos, func() { m.fail(at, c.String(), got(v)) })
	}
}

func (c countC) String() string {
	switch {
	case c.min == c.max:
		return i18n.T("rule.exactly", "n", c.min, "shape", Repr(c.x))
	case c.max < 0:
		return i18n.T("rule.at_least", "n", c.min, "shape", Repr(c.x))
	case c.min == 0:
		return i18n.T("rule.at_most", "n", c.max, "shape", Repr(c.x))
	}
	return i18n.T("rule.between", "min", c.min, "max", c.max, "shape", Repr(c.x))
}

func (c countC) match(v any, at string, m *matcher) {
	l, ok := v.([]any)
	if !ok {
		return
	}
	n := int64(0)
	for i, x := range l {
		if len(m.try(c.x, x, at+"["+strconv.Itoa(i)+"]")) == 0 {
			n++
		}
	}
	if n < c.min || c.max >= 0 && n > c.max {
		m.from(c.pos, func() { m.fail(at, c.String(), i18n.T("got.count", "n", n, "value", got(v))) })
	}
}

func (c itemsC) String() string { return Repr(c.full()) }

// full é a lista com todos os itens, a que fake cria.
func (c itemsC) full() any {
	if c.closed {
		return c.head
	}
	return openList{c.head, c.rest}
}

func (c itemsC) match(v any, at string, m *matcher) {
	l, ok := v.([]any)
	if !ok {
		m.fail(at, c.String(), got(v))
		return
	}
	for i, x := range l {
		p := at + "[" + strconv.Itoa(i) + "]"
		switch {
		case i < len(c.head):
			m.match(c.head[i], x, p)
		case c.closed:
			m.from(c.pos, func() { m.fail(p, i18n.T("want.no_item"), got(x)) })
			return
		case c.rest != nil:
			m.match(c.rest, x, p)
		}
	}
}

// ---- fake ----

// unfold troca as regras pelo que fake já sabe gerar.
func unfold(p any) any {
	switch x := p.(type) {
	case itemsC:
		return x.full()
	case oneC: // sorteia uma; o próprio oneC fica na forma, para conferir que é só ela
		return orAll(x.alts)
	case condC:
		yes, no := []any{x.cond}, []any{notC{x.cond}}
		if t, ok := x.yes.(typeC); !ok || t != "any" {
			yes = append(yes, x.yes)
		}
		if t, ok := x.no.(typeC); !ok || t != "any" {
			no = append(no, x.no)
		}
		return orC{and(yes...), and(no...)}
	}
	return nil
}

func orAll(l []any) any {
	s := l[0]
	for _, x := range l[1:] {
		s = orC{s, x}
	}
	return s
}

// checked é uma regra que já guiou a geração, e agora só confere.
type checked struct{ Shape }

// extra cria os campos de nome livre que faltam. Só quando não há outros: inventar um campo onde o esquema apenas tolera
// testaria algo que ninguém pediu, e a API poderia recusar.
func (f *faker) extra(o *Object, parts []any, fixed bool, at string) error {
	var maps []mapC
	for _, p := range parts {
		if c, ok := p.(mapC); ok {
			maps = append(maps, c)
		}
	}
	lo, hi := 0, 0
	if len(maps) > 0 && !fixed && !slices.ContainsFunc(maps, func(c mapC) bool {
		return c.closed && len(c.patterns) == 0 || f.level >= fakeDeep && (recursive(c.rest) || slices.ContainsFunc(c.patterns, func(p patternC) bool { return recursive(p.x) }))
	}) {
		lo, hi = 1, 3
	}
	a, b, set, err := f.size(parts, lo, hi, 2, at)
	if err != nil {
		return err
	}
	if set {
		lo, hi = a, b
	}
	n := int(f.d.between(int64(lo), int64(max(lo, hi))))
	for tries := 0; len(o.Keys) < n && tries < fakeTries; tries++ {
		k, err := f.name(maps)
		if err != nil {
			return err
		}
		if _, old := o.M[k]; old || k == "" {
			continue
		}
		want, bad := []any{}, false
		for _, c := range maps {
			hit := c.known[k]
			for _, p := range c.patterns {
				if p.re.MatchString(k) {
					hit = true
					want = append(want, p.x)
				}
			}
			if !hit && c.rest != nil {
				want = append(want, c.rest)
			}
			bad = bad || !hit && c.closed || c.names != nil && !accepts(c.names, k)
		}
		if bad {
			continue
		}
		if len(want) == 0 {
			want = append(want, typeC("string"))
		}
		v, err := f.gen(and(want...), join(at, k))
		if err != nil {
			return err
		}
		o.Set(k, v)
	}
	return nil
}

// loose é a forma de um campo que não está escrito, mas que uma regra aceita ou menciona. nil se nenhuma fala dele.
func loose(rest []any, k string) any {
	for _, p := range rest {
		switch x := p.(type) {
		case mapC:
			for _, y := range x.patterns {
				if y.re.MatchString(k) {
					return y.x
				}
			}
			if !x.closed && (x.names == nil || accepts(x.names, k)) {
				if x.rest == nil {
					return typeC("any")
				}
				return x.rest
			}
		case condC: // um campo que só aparece em then
			for _, y := range []any{x.yes, x.no} {
				if o, _ := merge(conj(y)); o != nil && o.M[k] != nil {
					return o.M[k]
				}
			}
		}
	}
	return nil
}

// name cria um nome de campo que as regras aceitam.
func (f *faker) name(maps []mapC) (string, error) {
	var from []any
	for _, c := range maps {
		if c.names != nil {
			from = append(from, c.names)
		}
	}
	if len(from) == 0 {
		var res []any
		for _, c := range maps {
			for _, p := range c.patterns {
				res = append(res, cmpC{op: "=~", v: p.re.String(), re: p.re})
			}
		}
		if len(res) > 0 {
			from = []any{res[f.d.intn(len(res))]}
		}
	}
	v, err := f.gen(and(append([]any{typeC("string")}, from...)...), "")
	s, _ := v.(string)
	return s, err
}

// multiple acha um múltiplo dentro dos limites.
func (f *faker) multiple(parts []any, b bounds, openLo, openHi bool) (any, bool) {
	var of *big.Rat
	for _, p := range parts {
		c, ok := p.(multipleC)
		if !ok {
			continue
		}
		r := decimal(c.of)
		if of == nil {
			of = r
		} else { // múltiplo dos dois: o produto serve, mesmo que não seja o menor
			num := new(big.Int).Mul(of.Num(), r.Num())
			num.Div(num, new(big.Int).GCD(nil, nil, new(big.Int).Mul(of.Num(), r.Denom()), new(big.Int).Mul(r.Num(), of.Denom())))
			of = new(big.Rat).SetInt(num)
		}
	}
	if of == nil {
		return nil, false
	}
	step, _ := of.Float64()
	if !b.hasLo && !b.hasHi {
		b.lo, b.hi, b.hasLo, b.hasHi = 1, fakeSpan, true, true
	}
	b.close(max(fakeSpan, step*10))
	if b.hi < step && b.lo > 0 {
		b.hi = step
	}
	k, ok := f.steps(b, openLo, openHi, 1/step)
	if !ok {
		return nil, true
	}
	r := new(big.Rat).Mul(of, new(big.Rat).SetInt64(k))
	if r.IsInt() && r.Num().IsInt64() {
		return r.Num().Int64(), true
	}
	v, _ := r.Float64()
	return v, true
}
