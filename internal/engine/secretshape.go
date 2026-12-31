package engine

import (
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/soyyo-lang/soyyo/internal/i18n"
	"github.com/soyyo-lang/soyyo/internal/lang"
)

// secretC é secret(forma): confere como a forma, e o valor nunca aparece. Quem registra o valor é reveal, e não match:
// a comparação para cedo (em a & b, em a | b, no primeiro item que serve), e o que ela não olhou apareceria na falha.
type secretC struct {
	x   any
	eng *Engine
	pos lang.Pos // onde secret foi escrito, para o aviso de valor curto
}

func (c secretC) String() string { return "secret(" + Repr(c.x) + ")" }

func (c secretC) match(v any, at string, m *matcher) {
	if len(m.try(c.x, v, at)) > 0 { // as dicas de d podem conter o valor
		m.fail(at, c.String(), i18n.T("got.secret", "what", describe(v)))
	}
}

// secret é a função da linguagem.
func (e *Env) secret(v any) (any, error) {
	if isShape(v) {
		if s := unfit(v); s != "" {
			return nil, i18n.E("secret.whole", "what", "`"+s+"`")
		}
		return secretC{x: v, eng: e.eng}, nil
	}
	switch v.(type) {
	case *Object, []any:
		return nil, i18n.E("secret.whole", "what", kind(v))
	}
	if s, ok := secretText(v); ok {
		e.eng.addSecret(s)
	}
	return v, nil
}

// unfit diz o que, em uma forma, secret não consegue esconder: objetos e listas inteiros. Marcar todos os textos deles
// faria palavras comuns, como Bearer, sumirem do relatório.
func unfit(s any) string {
	for _, p := range conj(s) {
		switch x := p.(type) {
		case *Object, []any, openList:
			return clip(Repr(x), 80)
		case typeC:
			if x == "object" || x == "list" || x == "any" || x == "absent" {
				return string(x)
			}
		}
		for _, o := range alternatives(p) {
			if w := unfit(o); w != "" && w != "absent" {
				return w
			}
		}
	}
	return ""
}

// secretText é o texto a esconder. null e true/false apareceriam em toda parte, e não identificam nada.
func secretText(v any) (string, bool) {
	switch v.(type) {
	case nil, bool, missing, *Object, []any:
		return "", false
	}
	return Text(v), true
}

// tooShort guarda onde um segredo curto demais para esconder foi marcado.
func (e *Engine) tooShort(v any, pos lang.Pos) {
	if s, ok := secretText(v); !ok || s == "" || len(s) >= minSecret {
		return
	}
	e.secMu.Lock()
	defer e.secMu.Unlock()
	if e.short == nil {
		e.short = map[string]bool{}
	}
	e.short[pos.File+":"+strconv.Itoa(pos.Line)] = true
}

// ShortSecrets lista os lugares que marcaram um valor curto demais para ser escondido.
func (e *Engine) ShortSecrets() []string {
	e.secMu.RLock()
	defer e.secMu.RUnlock()
	return sortedKeys(e.short)
}

func hasSecret(s any) bool { return secretIn(s, map[*Object]bool{}) }

func secretIn(s any, seen map[*Object]bool) bool {
	in := func(s any) bool { return secretIn(s, seen) }
	switch x := s.(type) {
	case secretC:
		return true
	case refC:
		return x.to.secret
	case andC:
		return in(x.a) || in(x.b)
	case orC:
		return in(x.a) || in(x.b)
	case oneOfC:
		return in(x.items)
	case notC:
		return in(x.x)
	case containsC:
		return in(x.x)
	case formatC:
		return in(x.x)
	case digitsC:
		return in(x.x)
	case openList:
		return in(x.head) || in(x.rest)
	case hiddenC:
		return true
	case condC:
		return in(x.cond) || in(x.yes) || in(x.no)
	case oneC:
		return in(x.alts)
	case countC:
		return in(x.x)
	case itemsC:
		return in(x.head) || in(x.rest)
	case mapC:
		return in(x.rest) || in(x.names) || slices.ContainsFunc(x.patterns, func(p patternC) bool { return in(p.x) })
	case []any:
		for _, y := range x {
			if in(y) {
				return true
			}
		}
	case *Object:
		if seen[x] { // a mesma forma, usada em vários campos
			return false
		}
		seen[x] = true
		for _, y := range x.M {
			if in(y) {
				return true
			}
		}
	}
	return false
}

// reveal registra tudo o que a forma marca com secret, passe ou não na comparação. Roda antes de cada Match cujo resultado
// alguém pode ver. lost diz que um segredo obrigatório não estava onde a forma procurou: ele pode estar em outro campo, e
// então os valores não devem aparecer.
func reveal(s, v any) (lost bool) {
	if !hasSecret(s) {
		return false
	}
	switch x := s.(type) {
	case secretC:
		return x.mark(v)
	case refC:
		return reveal(x.to.v, v)
	case andC:
		a, b := reveal(x.a, v), reveal(x.b, v)
		return a || b
	case orC, oneOfC: // { token: secret(string) } | { error: string }: basta uma alternativa não sentir falta
		lost = true
		for _, o := range alternatives(x) {
			if !reveal(o, v) {
				lost = false
			}
		}
		return lost
	case notC:
		reveal(x.x, v)
	case formatC:
		return firstSecret(x.x).mark(v)
	case digitsC:
		return firstSecret(x.x).mark(v)
	case containsC:
		if l, ok := v.([]any); ok {
			for _, y := range l {
				reveal(x.x, y)
			}
		} else if c, ok := x.x.(secretC); ok {
			return c.mark(v)
		}
	case []any:
		if l, ok := v.([]any); ok && len(l) > len(x) { // itens a mais: qualquer um pode ser o segredo
			for _, h := range x {
				for _, y := range l[len(x):] {
					if reveal(h, y) {
						lost = true
					}
				}
			}
		}
		return revealList(x, nil, v) || lost
	case openList:
		return revealList(x.head, x.rest, v)
	case hiddenC:
		secretC{eng: x.eng, pos: x.pos}.mark(v)
		return false
	case condC:
		reveal(x.cond, v)
		if accepts(x.cond, v) {
			reveal(x.no, v)
			return reveal(x.yes, v)
		}
		reveal(x.yes, v)
		return reveal(x.no, v)
	case oneC:
		lost = true
		for _, o := range x.alts {
			if !reveal(o, v) {
				lost = false
			}
		}
		return lost
	case countC:
		if l, ok := v.([]any); ok {
			for _, y := range l {
				reveal(x.x, y)
			}
		}
	case itemsC:
		if l, ok := v.([]any); ok {
			return revealList(x.head[:min(len(x.head), len(l))], x.rest, v)
		}
	case mapC:
		o, ok := v.(*Object)
		if !ok {
			return false
		}
		for _, k := range o.Keys {
			own := x.known[k]
			for _, p := range x.patterns {
				if p.re.MatchString(k) {
					own = true
					lost = reveal(p.x, o.M[k]) || lost
				}
			}
			if !own && x.rest != nil {
				lost = reveal(x.rest, o.M[k]) || lost
			}
		}
		return lost
	case *Object:
		return revealObject(x, v)
	}
	return false
}

// firstSecret acha o secret dentro de format(..., secret(..)): ali, o segredo é o texto inteiro.
func firstSecret(s any) secretC {
	for _, p := range conj(s) {
		if c, ok := p.(secretC); ok {
			return c
		}
		for _, o := range alternatives(p) {
			if hasSecret(o) {
				return firstSecret(o)
			}
		}
		switch x := p.(type) {
		case notC:
			return firstSecret(x.x)
		case formatC:
			return firstSecret(x.x)
		case digitsC:
			return firstSecret(x.x)
		}
	}
	return secretC{}
}

func (c secretC) mark(v any) (lost bool) {
	switch v.(type) {
	case *Object, []any: // esperava um texto e veio algo com campos: não dá para saber qual é o segredo
		return true
	}
	if s, ok := secretText(v); ok && c.eng != nil {
		c.eng.addSecret(s)
		c.eng.tooShort(v, c.pos)
	}
	return false
}

func revealList(head []any, rest, v any) (lost bool) {
	l, ok := v.([]any)
	if !ok {
		return v != nil
	}
	for i, x := range l {
		s := rest
		if i < len(head) {
			s = head[i]
		}
		if reveal(s, x) {
			lost = true
		}
	}
	for i := len(l); i < len(head); i++ {
		lost = lost || required(head[i])
	}
	return lost
}

func revealObject(s *Object, v any) (lost bool) {
	if l, ok := v.([]any); ok { // body.items.0.token
		for _, k := range s.Keys {
			i, err := strconv.Atoi(k)
			switch {
			case err != nil || i < 0 || i >= len(l):
				lost = lost || required(s.M[k])
			case reveal(s.M[k], l[i]):
				lost = true
			}
		}
		return lost
	}
	o, ok := v.(*Object)
	if !ok {
		return v != nil
	}
	for _, k := range s.Keys {
		if x, has := o.M[k]; has {
			if reveal(s.M[k], x) {
				lost = true
			}
		} else if !s.Opt[k] && required(s.M[k]) {
			lost = true
		}
	}
	return lost
}

// required diz se falta um segredo quando o valor não existe.
func required(s any) bool {
	if a := alternatives(s); a != nil {
		for _, o := range a {
			if !required(o) {
				return false
			}
		}
		return true
	}
	if _, not := s.(notC); not {
		return false
	}
	return hasSecret(s)
}

// ---- mostrar sem os valores ----

// describe fala de um valor sem mostrá-lo.
func describe(v any) string {
	if s, ok := v.(string); ok {
		return i18n.N("got.text", utf8.RuneCountInString(s))
	}
	return kind(v)
}

// showFields são campos do resultado que nunca carregam um segredo, e que ajudam a entender a falha.
var showFields = []string{"status", "code", "time", "size", "count", "affected", "partition", "offset"}

func showable(k string, v any) bool {
	for _, p := range showFields {
		if k == p {
			_, isObj := v.(*Object)
			_, isList := v.([]any)
			return !isObj && !isList
		}
	}
	return false
}

// outline é a estrutura de um valor: nomes e tipos dos campos.
func outline(v any, depth int) string {
	switch x := v.(type) {
	case *Object:
		if depth > 5 {
			return "{...}"
		}
		var o []string
		for _, k := range x.Keys {
			o = append(o, k+": "+outline(x.M[k], depth+1))
		}
		return "{" + strings.Join(o, ", ") + "}"
	case []any:
		if len(x) == 0 {
			return "[]"
		}
		s := "[" + outline(x[0], depth+1)
		if len(x) > 1 {
			s += ", ... ×" + strconv.Itoa(len(x))
		}
		return s + "]"
	}
	return typeName(v)
}

// hiddenResult substitui a resposta de um passo quando falta um campo secreto.
func hiddenResult(out *Object) string {
	var b strings.Builder
	b.WriteString(i18n.T("secret.lost"))
	for _, k := range out.Keys {
		v := out.M[k]
		if _, twice := out.M["body"]; twice && k == "text" { // o mesmo que body
			continue
		}
		b.WriteString("\n" + k + ": ")
		switch v.(type) {
		case *Object, []any:
			b.WriteString(clip(outline(v, 0), 2000))
		default:
			if showable(k, v) {
				b.WriteString(Text(v))
			} else {
				b.WriteString(describe(v))
			}
		}
	}
	return b.String()
}

// hideValues tira os valores das diferenças. Os nomes dos campos ficam: são eles que mostram onde o segredo foi parar.
func hideValues(mm []Mismatch) []Mismatch {
	for i := range mm {
		m := &mm[i]
		if m.among != nil {
			var o []string
			for _, k := range m.among.Keys {
				o = append(o, k+" ("+typeName(m.among.M[k])+")")
			}
			m.Got = i18n.T("got.missing_among", "fields", clip(strings.Join(o, ", "), 160))
			if m.Hint == "" {
				m.Hint = i18n.T("secret.lost")
			}
			continue
		}
		if !showable(m.Path, m.v) {
			m.Got, m.Hint = i18n.T("got.secret", "what", describe(m.v)), ""
		}
	}
	return mm
}

// matchHidden registra os segredos da forma e compara; se um deles faltou, as diferenças vêm sem os valores.
func matchHidden(shape, v any, at string, pos lang.Pos) ([]Mismatch, int, bool) {
	lost := reveal(shape, v)
	mm, n := Match(shape, v, at, pos)
	if lost {
		mm = hideValues(mm)
	}
	return mm, n, lost
}
