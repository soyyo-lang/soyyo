package lang

import (
	"fmt"
	"strings"
)

// Format devolve o código no estilo canônico: 2 espaços, `campo: valor`, no máximo uma linha em branco.
func Format(path, src string) (string, error) {
	src = strings.ReplaceAll(src, "\r\n", "\n")
	if _, err := Parse(path, src); err != nil {
		return "", err
	}
	toks, err := Lex(src, Pos{File: path, Line: 1, Col: 1})
	if err != nil {
		return "", err
	}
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
				txt = strings.TrimRight(txt, " \t")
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
	if !sameTokens(src, res) {
		return "", fmt.Errorf("%s: o formatador mudaria o significado do arquivo; nada foi alterado", path)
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

func sameTokens(a, b string) bool {
	x, e1 := Lex(a, Pos{})
	y, e2 := Lex(b, Pos{})
	if e1 != nil || e2 != nil {
		return false
	}
	f := func(ts []Token) (o []string) {
		for _, t := range ts {
			if t.Kind == NL || t.Kind == EOF {
				continue
			}
			s := strings.TrimRight(t.Text, " \t")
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
