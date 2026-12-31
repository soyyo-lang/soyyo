package report

import (
	"regexp"
	"strings"
)

var lastRE = regexp.MustCompile(`^\s*(?:[\p{L}\p{N}_]+\.)*([\p{L}_][\p{L}\p{N}_]*)\s*$`)

// Short troca cada ${...} de um nome pelo que varia ali: ${c.item} vira <item>. Onde os casos de um for são somados, o valor muda de um para outro, e
// ${campo} pareceria um texto que ninguém preencheu. O nome guardado continua inteiro: é por ele que --baseline compara.
func Short(name string) string {
	var b strings.Builder
	for {
		i := strings.Index(name, "${")
		if i < 0 {
			break
		}
		end := closing(name[i+2:])
		if end < 0 {
			break
		}
		what := "…" // uma conta ou uma função não tem um nome curto
		if m := lastRE.FindStringSubmatch(name[i+2 : i+2+end]); m != nil {
			what = m[1]
		}
		b.WriteString(name[:i] + "<" + what + ">")
		name = name[i+2+end+1:]
	}
	return b.String() + name
}

// closing acha o } que fecha uma expressão, sem contar os de dentro, como em ${f({ a: "}" })}. -1 se não houver.
func closing(s string) int {
	depth, quote := 0, byte(0)
	for i := 0; i < len(s); i++ {
		switch c := s[i]; {
		case quote != 0:
			if c == '\\' && quote == '"' {
				i++
			} else if c == quote {
				quote = 0
			}
		case c == '"' || c == '\'':
			quote = c
		case c == '{':
			depth++
		case c == '}' && depth == 0:
			return i
		case c == '}':
			depth--
		}
	}
	return -1
}
