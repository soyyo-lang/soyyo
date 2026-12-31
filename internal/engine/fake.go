package engine

import (
	"errors"
	"math"
	"reflect"
	"regexp/syntax"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/soyyo-lang/soyyo/internal/i18n"
	"github.com/soyyo-lang/soyyo/internal/lang"
)

// fake faz o inverso de `is`: cria um valor que a forma aceita. O que dá para calcular (faixas, tamanhos, regex) guia a
// geração; o resto (!=, !~, uma segunda regex) é por tentativa. Nada sai daqui sem ter sido conferido com Match.
func fake(shape any, set *Object, d *dice, day time.Time) (any, error) {
	if set != nil {
		s, err := override(shape, set, "")
		if err != nil {
			return nil, err
		}
		shape = s
	}
	v, err := (&faker{d: d, day: day}).gen(shape, "")
	if err == nil {
		reveal(shape, v) // a senha gerada por secret(string) já nasce escondida
	}
	if _, gone := v.(missing); err == nil && gone {
		return nil, vague(shape, "")
	}
	return v, err
}

const (
	fakeTries = 1000
	fakeFails = 1000    // alternativas que podem falhar em uma mesma escolha: as combinações crescem sem parar
	fakeDeep  = 2       // a partir deste nível, uma forma que se cita para assim que pode
	fakeLevel = 50      // e neste desiste: [...No] & len(2) não acaba nunca
	fakeNodes = 5000    // ou aqui, quando cada uma pede várias
	fakeRedo  = 1000    // repetir em cada nível multiplicaria as tentativas
	fakeSpan  = 1000    // com um limite só, o outro fica a esta distância
	fakeMax   = 1 << 20 // o mesmo teto de random_string
)

type faker struct {
	d     *dice
	day   time.Time
	depth int // escolhas em andamento, uma dentro da outra
	level int // quantas vezes a geração passou por uma forma que se cita
	fails int // alternativas que falharam desde a escolha mais de fora
	nodes int // formas que se citam já geradas
	redo  int // tentativas perdidas dentro de uma forma que se cita
}

// wasted conta uma tentativa perdida, e diz se já foram demais.
func (f *faker) wasted() bool {
	if f.level > 0 {
		f.redo++
	}
	return f.redo > fakeRedo
}

func where(at string) string {
	if at == "" {
		return ""
	}
	return i18n.T("fake.where", "path", at)
}

func vague(s any, at string) error {
	return i18n.E("fake.vague", "shape", clip(Repr(s), 200), "where", where(at))
}

func impossible(s any, at string) error {
	return i18n.E("fake.impossible", "shape", clip(Repr(s), 200), "where", where(at))
}

// conj separa a & b & c em partes, e entra em uma forma que se cita.
func conj(s any) []any {
	s = unref(s)
	if a, ok := s.(andC); ok {
		return append(conj(a.a), conj(a.b)...)
	}
	return []any{s}
}

// split é conj sem entrar: para quem percorre a forma sem um valor que a limite.
func split(s any) []any {
	if a, ok := s.(andC); ok {
		return append(split(a.a), split(a.b)...)
	}
	return []any{s}
}

// distinct tira as partes repetidas. Em No & No, elas dobrariam a cada nível.
func distinct(parts []any) []any {
	seen, out := map[any]bool{}, make([]any, 0, len(parts))
	for _, p := range parts {
		if p != nil && reflect.ValueOf(p).Comparable() {
			if seen[p] {
				continue
			}
			seen[p] = true
		}
		out = append(out, p)
	}
	return out
}

const fakeParts = 512 // de a & b & c em uma forma que se cita, em que elas podem dobrar a cada nível

func and(l ...any) any {
	s := l[0]
	for _, x := range l[1:] {
		s = andC{s, x}
	}
	return s
}

// alternatives são as alternativas de a | b | c, todas no mesmo nível: o sorteio tem de ser igual entre elas.
func alternatives(s any) []any {
	switch x := unref(s).(type) {
	case orC:
		var o []any
		for _, y := range []any{x.a, x.b} {
			if _, ref := y.(refC); ref { // fica como está, para gen contar o nível
				o = append(o, y)
			} else if l := alternatives(y); l != nil {
				o = append(o, l...)
			} else {
				o = append(o, y)
			}
		}
		return o
	case oneOfC:
		return x.items
	}
	return nil
}

func without(l []any, i int) []any { return append(append([]any{}, l[:i]...), l[i+1:]...) }

func accepts(s, v any) bool { return len((&matcher{first: true}).try(s, v, "")) == 0 }

func (f *faker) gen(s any, at string) (any, error) {
	if slices.ContainsFunc(split(s), func(p any) bool { _, ok := p.(refC); return ok }) {
		if f.redo > fakeRedo {
			return nil, impossible(s, "")
		}
		f.nodes++
		if f.level >= fakeLevel || f.nodes > fakeNodes {
			return nil, i18n.E("fake.endless", "shape", clip(Repr(s), 200))
		}
		f.level++
		defer func() { f.level-- }()
	}
	parts := conj(s)
	if slices.ContainsFunc(parts, func(p any) bool { _, ok := p.(hiddenC); return ok }) { // writeOnly: não vem em uma resposta
		return missing{}, nil
	}
	for i := 0; i < len(parts); i++ {
		if c, ok := parts[i].(secretC); ok {
			parts = append(conj(c.x), without(parts, i)...)
			i = -1
		}
	}
	if f.level > 0 {
		if parts = distinct(parts); len(parts) > fakeParts {
			f.redo = fakeRedo + 1
			return nil, impossible(s, "")
		}
		s = and(parts...)
	}
	for i, p := range parts {
		if o := alternatives(p); o != nil {
			return f.pick(s, o, without(parts, i), at)
		}
		if x := unfold(p); x != nil { // a regra continua ali, para o que foi gerado passar por ela
			rest := append(without(parts, i), checked{p.(Shape)})
			if o := alternatives(x); o != nil {
				return f.pick(s, o, rest, at)
			}
			return f.gen(and(append([]any{x}, rest...)...), at)
		}
	}
	if v, ok := written(parts); ok {
		if !accepts(s, v) { // é ele ou nada
			return nil, impossible(s, at)
		}
		return v, nil
	}
	k := kindOf(parts)
	switch k {
	case "":
		return nil, vague(s, at)
	case "absent":
		return missing{}, nil
	case "object":
		return f.object(s, parts, at)
	case "list":
		return f.list(s, parts, at)
	}
	if has[*Object](parts) || has[[]any](parts) || has[openList](parts) { // bool & { a: int }: mil tentativas não mudariam nada
		return nil, impossible(s, at)
	}
	make, err := f.scalar(k, parts, at)
	if err != nil {
		return nil, err
	}
	for n := range fakeTries {
		v, err := make(n)
		if err != nil {
			return nil, err
		}
		if v != nil && accepts(s, v) {
			return v, nil
		}
	}
	return nil, impossible(s, at)
}

// written acha um valor escrito na própria forma, como "a" em string & "a".
func written(parts []any) (any, bool) {
	for _, p := range parts {
		switch x := p.(type) {
		case cmpC:
			if x.op == "==" {
				return x.v, true
			}
		case Shape, *Object, []any:
		default:
			return p, true
		}
	}
	return nil, false
}

// clash diz se as partes se contradizem em valores escritos, como { k: "a" } & { k: "b" } ou { k: "a" } & !{ k: "a" }.
// Só vê o que é certo sem gerar nada: false não garante que exista um valor.
func clash(parts []any) bool {
	if l, ok := values(parts); ok {
		return len(l) == 0
	}
	o, rest := merge(parts)
	if o == nil {
		return false
	}
	left := map[string][]any{} // os valores que ainda servem para cada campo
	for _, k := range o.Keys {
		in := split(o.M[k])
		if l, ok := values(in); ok {
			if len(l) == 0 {
				return true
			}
			left[k] = l
		} else if clash(in) {
			return true
		}
	}
	for again := true; again; { // um valor a menos em um campo pode decidir outra condição
		again = false
		for _, p := range rest {
			n, _ := p.(notC)
			x, ok := n.x.(*Object)
			if !ok || x.Exact {
				continue
			}
			var open []string // os campos que ainda podem fazer x não valer
			for _, k := range x.Keys {
				if l, ok := left[k]; ok && !slices.ContainsFunc(l, func(v any) bool { return !accepts(x.M[k], v) }) {
					continue
				}
				if y, ok := o.M[k]; !ok || !sure(x.M[k], split(y)) {
					open = append(open, k)
				}
			}
			if len(open) == 0 {
				return true
			}
			if l, ok := left[open[0]]; ok && len(open) == 1 {
				var keep []any
				for _, v := range l {
					if !accepts(x.M[open[0]], v) {
						keep = append(keep, v)
					}
				}
				again = again || len(keep) < len(l)
				left[open[0]] = keep
			}
		}
	}
	return false
}

// values são os únicos valores possíveis, quando a forma os escreve: "a", ou "a" | "b".
func values(parts []any) ([]any, bool) {
	var l []any
	if v, ok := written(parts); ok {
		l = []any{v}
	} else {
		for i, p := range parts {
			if l = alternatives(p); l != nil {
				parts = without(parts, i) // cada item já passa na própria lista
				break
			}
		}
		if l == nil || len(l) > 64 { // em uma lista longa, sai mais barato sortear
			return nil, false
		}
		for _, v := range l {
			if _, ok := written([]any{v}); !ok {
				return nil, false
			}
		}
	}
	var o []any
	for _, v := range l {
		if c, ok := v.(cmpC); ok {
			v = c.v
		}
		if len(parts) == 0 || accepts(and(parts...), v) {
			o = append(o, v)
		}
	}
	return o, true
}

// sure diz se x aceita qualquer valor que as partes possam gerar.
func sure(x any, parts []any) bool {
	if l, ok := values(parts); ok {
		return !slices.ContainsFunc(l, func(v any) bool { return !accepts(x, v) })
	}
	w, ok := x.(*Object)
	o, _ := merge(parts)
	if !ok || w.Exact || o == nil {
		return false
	}
	for _, k := range w.Keys {
		if y, ok := o.M[k]; !ok || !sure(w.M[k], split(y)) {
			return false
		}
	}
	return true
}

// pick sorteia uma alternativa. As que não combinam com o resto dão lugar às outras; null e absent ficam por último.
func (f *faker) pick(s any, opts, rest []any, at string) (any, error) {
	if f.depth == 0 {
		f.fails = 0
	}
	f.depth++
	defer func() { f.depth-- }()
	var good, last, deep []any
	for _, o := range opts {
		if t, ok := o.(typeC); o == nil || ok && t == "absent" {
			last = append(last, o)
		} else if f.level >= fakeDeep && !ends(o) {
			deep = append(deep, o)
		} else {
			good = append(good, o)
		}
	}
	var first error
	for _, l := range [][]any{good, last, deep} {
		if len(l) == 0 {
			continue
		}
		try := func(i int) (any, bool) {
			parts := conj(l[i])
			parts = append(parts, rest...)
			if f.fails >= fakeFails || f.redo > fakeRedo || len(rest) > 0 && clash(parts) {
				return nil, false
			}
			v, err := f.gen(and(append([]any{l[i]}, rest...)...), at)
			if err != nil {
				f.fails++
				f.wasted()
				if first == nil {
					first = err
				}
			}
			return v, err == nil
		}
		for range min(len(l)*2, 64) {
			if v, ok := try(f.d.intn(len(l))); ok {
				return v, nil
			}
		}
		for i := range l { // restam poucas que servem: procura em todas
			if v, ok := try(i); ok {
				return v, nil
			}
		}
	}
	var x *i18n.Error
	if errors.As(first, &x) && x.Code != "fake.impossible" || first != nil && len(rest) == 0 {
		return nil, first
	}
	return nil, impossible(s, at)
}

// kindOf decide o que gerar. O tipo mais preciso vence: em `string & email`, email.
func kindOf(parts []any) string {
	typed, guess := "", ""
	for _, p := range parts {
		g := ""
		switch x := p.(type) {
		case typeC:
			switch t := string(x); {
			case t == "any" || t == "list" || t == "object":
			case typed == "" || typed == "string" || typed == "number":
				typed = t
			}
		case *Object:
			g = "object"
		case []any, openList:
			if o, ok := x.(openList); ok && len(o.head) == 0 && o.rest == nil {
				continue // [...] não diz nada
			}
			g = "list"
		case digitsC, formatC:
			typed = "made"
		case mapC:
			g = "object"
		case uniqueC, countC:
			g = "list"
		case multipleC:
			g = "whole"
		case containsC:
			if g = "list"; typeName(x.x) == "string" && typed == "" && guess != "list" {
				g = "string"
			}
		case lenC:
			if guess == "" {
				g = "string"
			}
		case cmpC:
			switch typeName(x.v) {
			case "int", "number":
				g = "whole"
			case "duration":
				g = "duration"
			case "string":
				g = "string"
			}
		}
		if g != "" && (guess == "" || g == "list" || g == "object") {
			guess = g
		}
	}
	if typed != "" {
		return typed
	}
	for _, p := range parts { // list & contains("a") e list & len(3) falam de listas
		if t, ok := p.(typeC); ok && t == "list" {
			if guess == "string" && has[containsC](parts) {
				return "list"
			}
			if guess != "list" {
				return ""
			}
		}
	}
	return guess
}

func has[T any](parts []any) bool {
	for _, p := range parts {
		if _, ok := p.(T); ok {
			return true
		}
	}
	return false
}

// scalar prepara um gerador: o argumento é o número da tentativa. Um valor nil só pede outra.
func (f *faker) scalar(k string, parts []any, at string) (func(int) (any, error), error) {
	one := func(g func(n int) any) (func(int) (any, error), error) {
		return func(n int) (any, error) { return g(n), nil }, nil
	}
	switch k {
	case "bool":
		return one(func(int) any { return f.d.n(2) == 1 })
	case "int":
		return one(func(int) any { return f.int(parts) })
	case "whole": // >0 sozinho não diz o tipo: um inteiro serve em mais lugares
		return one(func(n int) any {
			if v := f.int(parts); v != nil && n < fakeTries/2 {
				return v
			}
			return f.number(parts)
		})
	case "number":
		return one(func(int) any { return f.number(parts) })
	case "duration":
		return one(func(int) any { return f.duration(parts) })
	case "date", "datetime":
		return one(func(int) any { return f.date(k, parts) })
	case "made":
		for _, p := range parts {
			switch x := p.(type) {
			case digitsC:
				return func(int) (any, error) { return x.fake(f, at) }, nil
			case formatC:
				return func(int) (any, error) { return x.fake(f, at) }, nil
			}
		}
	}
	return f.text(k, parts, at)
}

// ---- números ----

type bounds struct {
	lo, hi       float64
	hasLo, hasHi bool
}

func limits(parts []any, size func(v any) (float64, bool)) (b bounds, openLo, openHi bool) {
	for _, p := range parts {
		c, ok := p.(cmpC)
		if !ok || c.re != nil {
			continue
		}
		x, ok := size(c.v)
		if !ok {
			continue
		}
		switch c.op {
		case ">", ">=":
			if !b.hasLo || x > b.lo || x == b.lo && c.op == ">" {
				b.lo, b.hasLo, openLo = x, true, c.op == ">"
			}
		case "<", "<=":
			if !b.hasHi || x < b.hi || x == b.hi && c.op == "<" {
				b.hi, b.hasHi, openHi = x, true, c.op == "<"
			}
		}
	}
	return
}

// close completa o limite que falta.
func (b *bounds) close(span float64) {
	switch {
	case !b.hasLo && !b.hasHi:
		b.lo, b.hi = 1, span
	case !b.hasHi:
		b.hi = b.lo + span
	case !b.hasLo:
		switch {
		case b.hi >= 1: // <=500 é de 1 a 500, e não de -500 a 500
			b.lo = 1
		case b.hi > 0:
			b.lo = 0
		default:
			b.lo = b.hi - span
		}
	}
}

// steps sorteia um múltiplo de 1/scale dentro dos limites; ok é false se nenhum couber.
func (f *faker) steps(b bounds, openLo, openHi bool, scale float64) (int64, bool) {
	lo, hi := math.Ceil(b.lo*scale), math.Floor(b.hi*scale)
	if openLo && lo/scale <= b.lo {
		lo++
	}
	if openHi && hi/scale >= b.hi {
		hi--
	}
	const top = 1 << 62
	if lo > hi || lo < -top || hi > top {
		return 0, false
	}
	return f.d.between(int64(lo), int64(hi)), true
}

func (f *faker) int(parts []any) any {
	b, ol, oh := limits(parts, num)
	if v, ok := f.multiple(parts, b, ol, oh); ok {
		return v
	}
	b.close(fakeSpan)
	if v, ok := f.steps(b, ol, oh, 1); ok {
		return v
	}
	return nil
}

func whole(x float64) any {
	if x == math.Trunc(x) && math.Abs(x) < 1<<53 {
		return int64(x) // 12.00 é 12, como em qualquer conta
	}
	return x
}

func (f *faker) number(parts []any) any {
	b, ol, oh := limits(parts, num)
	if v, ok := f.multiple(parts, b, ol, oh); ok {
		return v
	}
	b.close(fakeSpan)
	for scale := 100.0; scale <= 1e12; scale *= 100 { // 2 casas, ou mais em uma faixa estreita
		if v, ok := f.steps(b, ol, oh, scale); ok {
			return whole(float64(v) / scale)
		}
	}
	return whole(b.lo + (b.hi-b.lo)*float64(f.d.n(1<<53))/(1<<53))
}

func (f *faker) duration(parts []any) any {
	b, ol, oh := limits(parts, func(v any) (float64, bool) { d, ok := v.(time.Duration); return float64(d), ok })
	if !b.hasLo { // 1ms, ou menos se o teto for menor
		b.lo, b.hasLo = 1e6, true
		if b.hasHi && b.hi <= 1e6 {
			b.lo = min(0, b.hi-1e9)
			if b.hi > 0 {
				b.lo = 0
			}
		}
	}
	b.close(1e9)
	for _, scale := range []float64{1e-6, 1e-3, 1} {
		if v, ok := f.steps(b, ol, oh, scale); ok {
			return time.Duration(float64(v) / scale)
		}
	}
	return nil
}

// ---- datas ----

func (f *faker) date(k string, parts []any) any {
	b, _, _ := limits(parts, func(v any) (float64, bool) {
		s, _ := v.(string)
		for _, l := range []string{time.DateOnly, time.RFC3339Nano} {
			if t, err := time.Parse(l, s); err == nil {
				return float64(t.Unix()), true
			}
		}
		return 0, false
	})
	const day, year = 86400, 365 * 86400
	switch end := float64(f.day.Unix()); {
	case !b.hasLo && !b.hasHi:
		b.lo, b.hi = end-year, end-1
	case !b.hasLo:
		b.lo = b.hi - year
	case !b.hasHi:
		b.hi = b.lo + year
	}
	step, layout := 1.0, "2006-01-02T15:04:05Z"
	if k == "date" {
		step, layout = 1.0/day, time.DateOnly
	}
	v, ok := f.steps(b, false, false, step)
	if !ok {
		return nil
	}
	return time.Unix(int64(math.Round(float64(v)/step)), 0).UTC().Format(layout)
}

// ---- textos ----

// size junta os len(...): {lo, hi} em caracteres ou itens.
func (f *faker) size(parts []any, lo, hi, span int, at string) (int, int, bool, error) {
	set := false
	var all []any
	for _, p := range parts {
		if l, ok := p.(lenC); ok {
			set = true
			if n, ok := num(l.x); ok {
				all = append(all, cmpC{op: ">=", v: n}, cmpC{op: "<=", v: n})
			} else {
				all = append(all, conj(l.x)...)
			}
		}
	}
	if !set {
		return lo, hi, false, nil
	}
	b, ol, oh := limits(all, num)
	if !b.hasLo && !b.hasHi { // len(3 | 5): deixa a forma escolher
		v, err := f.gen(and(append([]any{typeC("int"), cmpC{op: ">=", v: int64(0)}}, all...)...), at)
		if err != nil {
			return 0, 0, true, err
		}
		n, _ := num(v)
		b = bounds{n, n, true, true}
	}
	if ol {
		b.lo++
	}
	if oh {
		b.hi--
	}
	switch {
	case !b.hasHi:
		b.lo = math.Ceil(max(b.lo, 0))
		b.hi = b.lo + float64(span)
		if b.lo <= float64(lo) { // len(>2) ainda cabe no tamanho comum
			b.lo, b.hi = float64(lo), float64(hi)
		}
	case !b.hasLo:
		b.lo = min(float64(lo), b.hi)
		b.hi = min(float64(hi), b.hi)
	}
	b.lo, b.hi = math.Ceil(max(b.lo, 0)), math.Floor(b.hi)
	if b.lo > fakeMax {
		return 0, 0, true, i18n.E("fake.too_big", "max", "1,048,576", "where", where(at))
	}
	return int(b.lo), int(min(b.hi, fakeMax)), true, nil
}

func (f *faker) text(k string, parts []any, at string) (func(int) (any, error), error) {
	const common = 8
	lo, hi, sized, err := f.size(parts, common, common, common, at)
	if err != nil {
		return nil, err
	}
	var res []*syntax.Regexp
	var free []bool // sem ^, a regex aceita texto antes
	var subs []string
	for _, p := range parts {
		switch x := p.(type) {
		case cmpC:
			if x.op == "=~" {
				r, err := parseRE(x.re.String())
				if err != nil {
					return nil, err
				}
				res, free = append(res, r), append(free, !strings.HasPrefix(x.re.String(), "^"))
			}
		case containsC:
			if s, ok := x.x.(string); ok {
				subs = append(subs, s)
			}
		}
	}
	size := func(fixed int) int {
		if lo > hi {
			return 0
		}
		return max(0, int(f.d.between(int64(lo), int64(hi)))-fixed)
	}
	return func(n int) (any, error) {
		if len(res) > 0 && (k == "string" || n%2 == 1) { // email & =~'@acme' também pode sair da regex
			i := n % len(res)
			g := reGen{d: f.d, extra: max(8, lo)}
			g.gen(res[i])
			s := g.b.String()
			if free[i] && n >= len(res) { // sozinha não serviu: completa em volta
				s = f.d.from(lower, common) + s
				if n%4 > 1 {
					s += f.d.from(lower, common)
				}
			}
			return s, nil
		}
		switch k {
		case "uuid":
			return f.d.uuid(), nil
		case "email", "url", "uri":
			before, after := "", "@example.com"
			if k != "email" {
				before, after = "https://example.com/", ""
			}
			c := common
			if sized {
				c = max(1, size(len(before)+len(after)))
			}
			for _, s := range subs {
				before += s
			}
			return before + f.d.from(lower, c) + after, nil
		}
		fixed := 0
		for _, s := range subs {
			fixed += utf8.RuneCountInString(s)
		}
		s := f.d.from(lower, size(fixed))
		for _, x := range subs {
			i := f.d.intn(len(s) + 1)
			if n > 0 { // no meio de outro trecho pedido, ele se quebraria
				i = len(s)
			}
			for i < len(s) && !utf8.RuneStart(s[i]) {
				i++
			}
			s = s[:i] + x + s[i:]
		}
		return s, nil
	}, nil
}

var reTrees sync.Map

func parseRE(s string) (*syntax.Regexp, error) {
	if r, ok := reTrees.Load(s); ok {
		return r.(*syntax.Regexp), nil
	}
	r, err := syntax.Parse(s, syntax.Perl)
	if err != nil {
		return nil, i18n.E("regex.invalid", "err", err)
	}
	reTrees.Store(s, r)
	return r, nil
}

// reGen escreve um texto que a regex aceita. Âncoras e \b não geram nada: quem chama confere o resultado.
type reGen struct {
	d     *dice
	b     strings.Builder
	extra int // repetições além do mínimo, em * e +
}

func (g *reGen) repeat(r *syntax.Regexp, lo, hi int) {
	if hi < 0 {
		hi = lo + g.extra
	}
	n := lo
	if hi > lo && g.b.Len() < 4096 { // ((a+b*)+c*)+ cresceria sem parar
		n += g.d.intn(hi - lo + 1)
	}
	for range n {
		if g.b.Len() > fakeMax {
			return
		}
		g.gen(r)
	}
}

func (g *reGen) gen(r *syntax.Regexp) {
	switch r.Op {
	case syntax.OpLiteral:
		g.b.WriteString(string(r.Rune))
	case syntax.OpCharClass:
		g.class(r.Rune)
	case syntax.OpAnyChar, syntax.OpAnyCharNotNL:
		g.b.WriteString(g.d.from(alnum, 1))
	case syntax.OpCapture, syntax.OpConcat:
		for _, s := range r.Sub {
			g.gen(s)
		}
	case syntax.OpAlternate:
		g.gen(r.Sub[g.d.intn(len(r.Sub))])
	case syntax.OpStar:
		g.repeat(r.Sub[0], 0, -1)
	case syntax.OpPlus:
		g.repeat(r.Sub[0], 1, -1)
	case syntax.OpQuest:
		g.repeat(r.Sub[0], 0, 1)
	case syntax.OpRepeat:
		g.repeat(r.Sub[0], r.Min, r.Max)
	}
}

// class sorteia um caractere, de preferência letra ou número: [^@\s] aceita quase todo o Unicode, e ninguém quer ler isso.
func (g *reGen) class(pairs []rune) {
	for _, plain := range []string{alnum + strings.ToUpper(lower), "!\"#$%&'()*+,-./:;<=>?@[\\]^_`{|}~ "} {
		var ok []rune
		for _, c := range plain {
			for i := 0; i < len(pairs); i += 2 {
				if c >= pairs[i] && c <= pairs[i+1] {
					ok = append(ok, c)
					break
				}
			}
		}
		if len(ok) > 0 {
			g.b.WriteRune(ok[g.d.intn(len(ok))])
			return
		}
	}
	if len(pairs) > 1 {
		i := 2 * g.d.intn(len(pairs)/2)
		g.b.WriteRune(pairs[i] + rune(g.d.n(uint64(pairs[i+1]-pairs[i]+1))))
	}
}

// ---- listas e objetos ----

func (f *faker) list(s any, parts []any, at string) (any, error) {
	head, fixed := [][]any{}, -1 // o que cada posição pede, e o tamanho exato, se houver
	var rest []any
	var inside []any
	put := func(l []any) {
		for i, x := range l {
			if i == len(head) {
				head = append(head, nil)
			}
			head[i] = append(head[i], x)
		}
	}
	for _, p := range parts {
		switch x := p.(type) {
		case []any:
			put(x)
			fixed = len(x)
		case openList:
			put(x.head)
			if x.rest != nil {
				rest = append(rest, x.rest)
			}
		case containsC:
			inside = append(inside, x.x)
		case countC:
			for range min(x.min, 1000) {
				inside = append(inside, x.x)
			}
		}
	}
	unique := has[uniqueC](parts)
	n := max(len(head), len(inside))
	lo, hi := n, n
	if len(rest) > 0 && !(f.level >= fakeDeep && recursive(rest)) {
		lo, hi = max(len(head)+1, n), max(len(head)+3, n)
	}
	if fixed >= 0 {
		lo, hi = fixed, fixed
	} else {
		a, b, set, err := f.size(parts, lo, hi, 2, at)
		if err != nil {
			return nil, err
		}
		if set {
			lo, hi = max(a, n), max(b, n)
		}
	}
	var err error
	for range 100 {
		size := int(f.d.between(int64(lo), int64(max(lo, hi))))
		spots := map[int]any{} // onde fica cada contains, de trás para a frente: o começo costuma ter regra própria
		for i, x := range inside {
			spots[size-1-i] = x
		}
		l := make([]any, 0, min(size, 1024))
		for i := range size {
			var want []any
			if i < len(head) {
				want = append(want, head[i]...)
			} else {
				want = append(want, rest...)
			}
			if x, ok := spots[i]; ok {
				want = append(want, x)
			}
			if len(want) == 0 {
				return nil, vague(s, at)
			}
			v, e := f.gen(and(want...), at+"["+Text(int64(i))+"]")
			for try := 0; unique && e == nil && try < 50 && slices.ContainsFunc(l, func(x any) bool { return equal(x, v) }); try++ {
				v, e = f.gen(and(want...), at+"["+Text(int64(i))+"]")
			}
			if e != nil {
				return nil, e
			}
			l = append(l, v)
		}
		if accepts(s, l) {
			return l, nil
		}
		err = impossible(s, at)
		if f.wasted() {
			break
		}
	}
	return nil, err
}

// merge junta as formas de objeto de a & b; os campos dos dois lados precisam valer ao mesmo tempo.
func merge(parts []any) (o *Object, rest []any) {
	for _, p := range parts {
		x, ok := p.(*Object)
		if !ok {
			rest = append(rest, p)
			continue
		}
		if o == nil {
			o = &Object{M: map[string]any{}, Opt: map[string]bool{}, Pos: x.Pos, Exact: x.Exact}
			for _, k := range x.Keys {
				o.Set(k, x.M[k])
				if x.Opt[k] {
					o.Opt[k] = true
				}
			}
			continue
		}
		o.Exact = o.Exact || x.Exact
		for _, k := range x.Keys {
			if old, ok := o.M[k]; ok {
				o.M[k] = andC{old, x.M[k]}
			} else {
				o.Set(k, x.M[k])
				o.Opt[k] = x.Opt[k]
			}
			if !x.Opt[k] {
				delete(o.Opt, k)
			}
		}
	}
	return
}

func (f *faker) object(s any, parts []any, at string) (any, error) {
	shape, rest := merge(parts)
	if shape == nil {
		shape = NewObj()
	}
	for try := range 100 {
		o := NewObj()
		for _, k := range shape.Keys {
			if shape.Opt[k] && try >= 10 && f.d.intn(2) == 0 { // talvez dois campos opcionais não possam vir juntos
				continue
			}
			if shape.Opt[k] && f.level >= fakeDeep && recursive(shape.M[k]) {
				continue
			}
			v, err := f.gen(shape.M[k], join(at, k))
			if err != nil {
				var x *i18n.Error
				if shape.Opt[k] && errors.As(err, &x) && x.Code == "fake.vague" {
					continue // note?: any
				}
				return nil, err
			}
			if _, gone := v.(missing); !gone {
				o.Set(k, v)
			}
		}
		if len(rest) > 0 {
			if err := f.extra(o, rest, len(shape.Keys) > 0, at); err != nil {
				return nil, err
			}
		}
		if len(rest) == 0 || accepts(s, o) {
			return o, nil
		}
		if f.wasted() {
			break
		}
	}
	return nil, impossible(s, at)
}

// ---- segundo argumento: fixa, remove ou substitui campos ----

func hasObject(s any) bool {
	for _, p := range conj(s) {
		if _, ok := p.(*Object); ok {
			return true
		}
		for _, o := range alternatives(p) {
			if hasObject(o) {
				return true
			}
		}
	}
	return false
}

// override devolve a forma com os campos de set no lugar dos dela. Junta em qualquer nível, e não confere o que a pessoa
// escreveu: fake(Order, { quantity: -1 }) é o jeito de testar um pedido inválido.
func override(s any, set *Object, at string) (any, error) {
	parts := conj(s)
	for i, p := range parts {
		opts := alternatives(p)
		if opts == nil {
			continue
		}
		var out []any
		var first error
		for _, o := range opts {
			if !hasObject(o) {
				continue // Address | null, com um campo de Address fixado
			}
			x, err := override(and(append([]any{o}, without(parts, i)...)...), set, at)
			if err != nil {
				if first == nil {
					first = err
				}
				continue
			}
			out = append(out, x)
		}
		if len(out) > 0 {
			return oneOfC{out}, nil
		}
		if first != nil {
			return nil, first
		}
	}
	o, rest := merge(parts)
	if o == nil {
		return nil, i18n.E("fake.not_object", "shape", clip(Repr(s), 200), "where", where(at))
	}
	for _, k := range set.Keys {
		v := set.M[k]
		old, ok := o.M[k]
		if free := loose(rest, k); !ok && free != nil {
			if x, isObj := v.(*Object); isObj && !x.Exact && hasObject(free) {
				n, err := override(free, x, join(at, k))
				if err != nil {
					return nil, err
				}
				v = n
			}
			o.Set(k, v)
			continue
		}
		if !ok {
			e := i18n.E("fake.unknown_field", "field", join(at, k), "fields", clip(strings.Join(o.Keys, ", "), 200))
			if n := lang.Nearest(k, o.Keys); n != "" {
				e.Hint = i18n.T("did_you_mean", "name", n)
			}
			return nil, e
		}
		if x, ok := v.(*Object); ok && !x.Exact && hasObject(old) {
			n, err := override(old, x, join(at, k))
			if err != nil {
				return nil, err
			}
			v = n
		}
		o.M[k] = v
		delete(o.Opt, k)
	}
	return and(append([]any{o}, rest...)...), nil
}
