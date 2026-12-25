// Package lang contém o lexer, o parser, o verificador estático e o formatador da linguagem Soyyo.
package lang

import (
	"fmt"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

type Pos struct {
	File string `json:"file,omitempty"`
	Line int    `json:"line"`
	Col  int    `json:"col"`
}

func (p Pos) String() string { return fmt.Sprintf("%s:%d:%d", p.File, p.Line, p.Col) }

// Diag é um erro com posição e, quando possível, uma sugestão de correção.
type Diag struct {
	Pos
	Msg  string `json:"message"`
	Hint string `json:"hint,omitempty"`
}

func (d *Diag) Error() string {
	s := d.Pos.String() + ": " + d.Msg
	if d.Hint != "" {
		s += " (" + d.Hint + ")"
	}
	return s
}

type Kind int

const (
	EOF Kind = iota
	NL
	COMMENT
	IDENT
	VALUE // número, duração, tamanho, porcentagem
	STRING
	OP
)

type StrPart struct {
	Lit  string
	Expr string // código dentro de ${...}
	Pos  Pos
}

type Token struct {
	Kind       Kind
	Text       string
	Val        any
	Parts      []StrPart
	Pos        Pos
	Start, End int
}

var ops = []string{"...", "&&", "||", "??", "==", "!=", ">=", "<=", "=~", "!~",
	"{", "}", "[", "]", "(", ")", ":", ",", ".", "=", "<", ">", "&", "|", "!", "?", "+", "-", "*", "/"}

func isIdentStart(r rune) bool { return r == '_' || unicode.IsLetter(r) }
func isIdent(r rune) bool      { return isIdentStart(r) || unicode.IsDigit(r) }

type lexer struct {
	src  string
	off  int
	pos  Pos
	toks []Token
}

// Lex transforma o texto em tokens. Comentários viram tokens próprios (o formatador precisa deles).
func Lex(src string, start Pos) ([]Token, error) {
	l := &lexer{src: src, pos: start}
	for {
		done, err := l.next()
		if err != nil {
			return nil, err
		}
		if done {
			return l.toks, nil
		}
	}
}

func (l *lexer) adv(n int) {
	for _, r := range l.src[l.off : l.off+n] {
		if r == '\n' {
			l.pos.Line++
			l.pos.Col = 1
		} else {
			l.pos.Col++
		}
	}
	l.off += n
}

func (l *lexer) emit(k Kind, n int, val any, parts []StrPart) {
	t := Token{Kind: k, Text: l.src[l.off : l.off+n], Val: val, Parts: parts, Pos: l.pos, Start: l.off, End: l.off + n}
	l.adv(n)
	l.toks = append(l.toks, t)
}

func (l *lexer) next() (bool, error) {
	rest := l.src[l.off:]
	if rest == "" {
		l.emit(EOF, 0, nil, nil)
		return true, nil
	}
	switch c := rest[0]; {
	case c == '\n':
		l.emit(NL, 1, nil, nil)
		return false, nil
	case c == ' ' || c == '\t' || c == '\r':
		l.adv(1)
		return false, nil
	case c == '#' || strings.HasPrefix(rest, "//"):
		n := strings.IndexByte(rest, '\n')
		if n < 0 {
			n = len(rest)
		}
		l.emit(COMMENT, n, nil, nil)
		return false, nil
	case c == '"' || c == '\'':
		return false, l.str(rest, c)
	case c >= '0' && c <= '9':
		return false, l.number(rest)
	}
	r, _ := utf8.DecodeRuneInString(rest)
	if isIdentStart(r) {
		n := len(rest)
		for i, r := range rest {
			if !isIdent(r) {
				n = i
				break
			}
		}
		l.emit(IDENT, n, nil, nil)
		return false, nil
	}
	for _, op := range ops {
		if strings.HasPrefix(rest, op) {
			l.emit(OP, len(op), nil, nil)
			return false, nil
		}
	}
	return false, &Diag{Pos: l.pos, Msg: fmt.Sprintf("caractere inesperado %q", r)}
}

var units = map[string]time.Duration{"us": time.Microsecond, "ms": time.Millisecond, "s": time.Second, "m": time.Minute, "h": time.Hour}

func (l *lexer) number(rest string) error {
	i := 0
	num := func() string {
		s := i
		for i < len(rest) && (rest[i] >= '0' && rest[i] <= '9' || rest[i] == '_') {
			i++
		}
		if i+1 < len(rest) && rest[i] == '.' && rest[i+1] >= '0' && rest[i+1] <= '9' {
			i++
			for i < len(rest) && rest[i] >= '0' && rest[i] <= '9' {
				i++
			}
		}
		return strings.ReplaceAll(rest[s:i], "_", "")
	}
	word := func() string {
		s := i
		for i < len(rest) && unicode.IsLetter(rune(rest[i])) {
			i++
		}
		return rest[s:i]
	}
	n := num()
	f, err := strconv.ParseFloat(n, 64)
	if err != nil {
		return &Diag{Pos: l.pos, Msg: "número inválido " + n}
	}
	if i < len(rest) && rest[i] == '%' {
		l.emit(VALUE, i+1, f/100, nil)
		return nil
	}
	u := word()
	if u == "" {
		if !strings.Contains(n, ".") {
			v, err := strconv.ParseInt(n, 10, 64)
			if err != nil {
				return &Diag{Pos: l.pos, Msg: "inteiro grande demais: " + n}
			}
			l.emit(VALUE, i, v, nil)
			return nil
		}
		l.emit(VALUE, i, f, nil)
		return nil
	}
	switch strings.ToLower(u) {
	case "kb", "mb", "gb":
		m := map[string]float64{"kb": 1 << 10, "mb": 1 << 20, "gb": 1 << 30}[strings.ToLower(u)]
		l.emit(VALUE, i, int64(f*m), nil)
		return nil
	}
	total := time.Duration(0)
	for {
		mul, ok := units[u]
		if !ok {
			return &Diag{Pos: l.pos, Msg: fmt.Sprintf("unidade desconhecida %q em %q", u, rest[:i]), Hint: "use us, ms, s, m, h, kb, mb, gb ou %"}
		}
		total += time.Duration(f * float64(mul))
		if i >= len(rest) || rest[i] < '0' || rest[i] > '9' {
			break
		}
		f, _ = strconv.ParseFloat(num(), 64)
		u = word()
	}
	l.emit(VALUE, i, total, nil)
	return nil
}

func (l *lexer) str(rest string, q byte) error {
	multi := len(rest) >= 3 && rest[1] == q && rest[2] == q
	raw := q == '\''
	i, end := 1, string(q)
	if multi {
		i, end = 3, strings.Repeat(string(q), 3)
	}
	body := i
	var parts []StrPart
	var lit strings.Builder
	posAt := func(n int) Pos {
		p := l.pos
		for _, r := range rest[:n] {
			if r == '\n' {
				p.Line++
				p.Col = 1
			} else {
				p.Col++
			}
		}
		return p
	}
	flush := func() {
		if lit.Len() > 0 {
			parts = append(parts, StrPart{Lit: lit.String()})
			lit.Reset()
		}
	}
	for {
		if i >= len(rest) || (!multi && rest[i] == '\n') {
			return &Diag{Pos: l.pos, Msg: "texto sem aspas de fechamento", Hint: `para várias linhas use """ ... """`}
		}
		if strings.HasPrefix(rest[i:], end) {
			break
		}
		if raw {
			lit.WriteByte(rest[i])
			i++
			continue
		}
		if rest[i] == '\\' && i+1 < len(rest) {
			m := map[byte]string{'n': "\n", 't': "\t", 'r': "\r", '"': `"`, '\\': `\`, '$': "$", '/': "/"}
			if rest[i+1] == 'u' && i+6 <= len(rest) {
				v, err := strconv.ParseUint(rest[i+2:i+6], 16, 32)
				if err != nil {
					return &Diag{Pos: posAt(i), Msg: `escape \u inválido`}
				}
				lit.WriteRune(rune(v))
				i += 6
				continue
			}
			s, ok := m[rest[i+1]]
			if !ok {
				return &Diag{Pos: posAt(i), Msg: fmt.Sprintf(`escape inválido \%c`, rest[i+1]), Hint: "use aspas simples para texto literal, ex.: '\\d+'"}
			}
			lit.WriteString(s)
			i += 2
			continue
		}
		if strings.HasPrefix(rest[i:], "${") {
			flush()
			s, depth := i+2, 1
			j := s
			for ; j < len(rest) && depth > 0; j++ {
				switch rest[j] {
				case '{':
					depth++
				case '}':
					depth--
				case '"', '\'':
					qq := rest[j]
					for j++; j < len(rest) && rest[j] != qq; j++ {
						if rest[j] == '\\' {
							j++
						}
					}
				}
			}
			if depth > 0 {
				return &Diag{Pos: posAt(i), Msg: "falta } para fechar ${"}
			}
			parts = append(parts, StrPart{Expr: rest[s : j-1], Pos: posAt(s)})
			i = j
			continue
		}
		lit.WriteByte(rest[i])
		i++
	}
	flush()
	if multi {
		parts = dedent(parts, rest[body:i])
	}
	l.emit(STRING, i+len(end), nil, parts)
	return nil
}

// dedent remove a primeira linha vazia, a última linha em branco e a indentação comum.
func dedent(parts []StrPart, src string) []StrPart {
	if !strings.HasPrefix(src, "\n") {
		return parts
	}
	min := -1
	for _, ln := range strings.Split(src[1:], "\n") {
		t := strings.TrimLeft(ln, " \t")
		if t == "" {
			continue
		}
		if n := len(ln) - len(t); min < 0 || n < min {
			min = n
		}
	}
	if min < 0 {
		min = 0
	}
	for i := range parts {
		if parts[i].Expr != "" {
			continue
		}
		lines := strings.Split(parts[i].Lit, "\n")
		for j := 1; j < len(lines); j++ {
			n := 0
			for n < len(lines[j]) && n < min && (lines[j][n] == ' ' || lines[j][n] == '\t') {
				n++
			}
			lines[j] = lines[j][n:]
		}
		parts[i].Lit = strings.Join(lines, "\n")
	}
	if len(parts) > 0 && parts[0].Expr == "" {
		parts[0].Lit = strings.TrimPrefix(parts[0].Lit, "\n")
	}
	if n := len(parts) - 1; n >= 0 && parts[n].Expr == "" {
		if k := strings.LastIndexByte(parts[n].Lit, '\n'); k >= 0 && strings.TrimSpace(parts[n].Lit[k:]) == "" {
			parts[n].Lit = parts[n].Lit[:k+1]
		}
	}
	return parts
}

// LexTolerant nunca falha: pula o que não entende. Se o texto termina dentro de aspas abertas,
// devolve a posição delas em open; senão, -1. É o que permite completar código incompleto.
func LexTolerant(src string, start Pos) (toks []Token, open int) {
	l := &lexer{src: src, pos: start}
	for {
		done, err := l.next()
		if done {
			return l.toks, -1
		}
		if err == nil {
			continue
		}
		rest := l.src[l.off:]
		if rest[0] == '"' || rest[0] == '\'' {
			multi := len(rest) > 2 && rest[1] == rest[0] && rest[2] == rest[0]
			nl := strings.IndexByte(rest, '\n')
			if multi || nl < 0 {
				return l.toks, l.off
			}
			l.adv(nl)
			continue
		}
		_, n := utf8.DecodeRuneInString(rest)
		l.adv(n)
	}
}
