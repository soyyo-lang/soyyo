package lang

import (
	"strings"

	"github.com/soyyo-lang/soyyo/internal/i18n"
)

// Format devolve o código no estilo canônico: 2 espaços, `campo: valor`, no máximo uma linha em branco.
func Format(path, src string) (string, error) {
	src = strings.ReplaceAll(src, "\r\n", "\n")
	_, p, err := parse(path, src)
	if err != nil {
		return "", err
	}
	toks, err := Lex(src, Pos{File: path, Line: 1, Col: 1})
	if err != nil {
		return "", err
	}
	toks = p.commas(toks)
	var out strings.Builder
	var stack []int // linha em que cada bracket abriu
	depth := func() int {
		n, last := 0, -1
		for _, l := range stack {
			if l != last {
				n++
			}
			last = l
		}
		return n
	}
	var line []Token
	blank, lineNo, parens := 0, 0, 0
	flush := func() {
		if len(line) == 0 {
			blank++
			return
		}
		if blank > 1 && out.Len() > 0 {
			out.WriteByte('\n')
		}
		blank = 0
		lineNo++
		k := 0
		for k < len(line) && line[k].Kind == OP && strings.Contains("}])", line[k].Text) {
			if len(stack) > 0 {
				stack = stack[:len(stack)-1]
			}
			k++
		}
		ind := depth()
		out.WriteString(strings.Repeat("  ", ind))
		for i, t := range line {
			if i > 0 {
				out.WriteString(space(line[i-1], t, i > 1 && line[i-2].Kind == OP))
			}
			txt := t.Text
			if t.Kind == OP {
				switch t.Text {
				case "(":
					parens++
				case ")":
					parens--
				case "=":
					// em `let x = 1` o sinal fica; em `campo = 1` vira `:`
					decl := i >= 2 && line[i-2].Kind == IDENT && contains([]string{"let", "var", "plugin"}, line[i-2].Text)
					if !decl && parens == 0 {
						s := out.String()
						out.Reset()
						out.WriteString(strings.TrimRight(s, " "))
						txt = ":"
					}
				}
				if i >= k {
					if strings.Contains("{[(", t.Text) {
						stack = append(stack, lineNo)
					} else if strings.Contains("}])", t.Text) && len(stack) > 0 {
						stack = stack[:len(stack)-1]
					}
				}
			}
			if t.Kind == COMMENT {
				txt = strings.TrimRight(txt, " \t\r")
			}
			out.WriteString(txt)
		}
		out.WriteByte('\n')
		line = nil
	}
	for _, t := range toks {
		if t.Kind == NL || t.Kind == EOF {
			flush()
			if t.Kind == NL && blank == 0 {
				blank = 1
			}
			continue
		}
		line = append(line, t)
	}
	res := out.String()
	if again, err := Lex(res, Pos{}); err != nil || !sameTokens(toks, again) {
		return "", i18n.E("format.unsafe", "file", path)
	}
	return res, nil
}

func space(a, b Token, _ bool) string {
	is := func(t Token, set ...string) bool { return t.Kind == OP && contains(set, t.Text) }
	switch {
	case b.Kind == COMMENT:
		return "  "
	case is(b, ",", ":", ")", "]", "?", ".") || is(a, "(", "[", ".", "..."):
		return ""
	case is(a, "{") && is(b, "}"):
		return ""
	case is(a, ",", ":", "=", "{") || is(b, "=", "{", "}"):
		if is(a, "(") {
			return ""
		}
		return " "
	case is(b, "&&", "||", "??", "==", "&", "|"), is(a, "&&", "||", "??", "==", "&", "|"):
		return " "
	case a.End < b.Start:
		return " "
	}
	return ""
}

// commas aplica a regra das vírgulas, a única coisa que o formatador muda além dos espaços.
// Entre chaves, a quebra de linha já separa. Em uma lista de uma linha, nada depois do último item;
// em várias linhas, uma vírgula em cada, para um item novo mudar uma linha só no diff.
func (p *parser) commas(toks []Token) []Token {
	drop, add := map[int]bool{}, map[int]bool{} // onde a vírgula começa; onde o último item termina
	for _, i := range p.seps {
		next := p.toks[i+1]
		if p.toks[i-1].Kind == NL || next.Kind == NL || next.Kind == EOF || next.Kind == OP && next.Text == "}" {
			drop[p.toks[i].Start] = true
		}
	}
	for _, l := range p.ends {
		if l.last < 0 {
			continue
		}
		wide := false
		for _, t := range p.toks[l.last+1 : l.close] {
			wide = wide || t.Kind == NL
		}
		wide = wide && !l.rest // depois de ... não vem mais nada
		if l.comma >= 0 && !wide {
			drop[p.toks[l.comma].Start] = true
		} else if l.comma < 0 && wide {
			add[p.toks[l.last].End] = true
		}
	}
	var out []Token
	for _, t := range toks {
		if t.Kind == OP && t.Text == "," && drop[t.Start] {
			continue
		}
		out = append(out, t)
		if t.Kind != NL && t.Kind != COMMENT && t.Kind != EOF && add[t.End] {
			out = append(out, Token{Kind: OP, Text: ",", Start: t.End, End: t.End})
		}
	}
	return out
}

func sameTokens(x, y []Token) bool {
	f := func(ts []Token) (o []string) {
		for _, t := range ts {
			if t.Kind == NL || t.Kind == EOF {
				continue
			}
			s := strings.TrimRight(t.Text, " \t\r")
			if s == "=" {
				s = ":"
			}
			o = append(o, s)
		}
		return
	}
	p, q := f(x), f(y)
	return strings.Join(p, "\x00") == strings.Join(q, "\x00")
}
