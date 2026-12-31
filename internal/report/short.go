package report

import (
	"regexp"
	"strings"

	"github.com/soyyo-lang/soyyo/internal/engine"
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

// slowest dá a cada passo da lista o nome real do caso mais lento, com o que varia destacado por mark.
func slowest(r *engine.Result, top []engine.Stat, mark func(string) string) map[string]string {
	names, worst := map[string]string{}, map[string]float64{}
	for _, s := range top {
		if strings.Contains(s.Key, "${") {
			worst[s.Key] = -1
		}
	}
	for _, su := range r.Suites {
		for _, sc := range su.Scenarios {
			engine.Walk(sc.Steps, func(s *engine.Step) {
				if w, ok := worst[s.Key]; !ok || s.Ms <= w {
					return
				}
				worst[s.Key] = s.Ms
				i := strings.LastIndex(s.Key, " › ")
				where, step := s.Key[:max(i, 0)], strings.TrimPrefix(s.Key[max(i, 0):], " › ")
				name := func(template, real string) string {
					if n, ok := filled(template, real, mark); ok {
						return n
					}
					return Short(template) // um componente, ou um passo sem descrição
				}
				if step = name(step, s.Name); where != "" {
					step = name(where, sc.Name) + " › " + step
				}
				names[s.Key] = step
			})
		}
	}
	return names
}

// filled é o nome real de um passo ou cenário, com mark no que veio de cada ${...}. false se ele não vem de template.
func filled(template, name string, mark func(string) string) (string, bool) {
	if !strings.Contains(template, "${") {
		return template, template == name
	}
	var re, texts = "^", []string{}
	for {
		i := strings.Index(template, "${")
		if i < 0 {
			break
		}
		end := closing(template[i+2:])
		if end < 0 {
			break
		}
		texts = append(texts, template[:i])
		re += regexp.QuoteMeta(template[:i]) + "(?s:(.*?))"
		template = template[i+2+end+1:]
	}
	m := regexp.MustCompile(re + regexp.QuoteMeta(template) + "$").FindStringSubmatch(name)
	if m == nil {
		return "", false
	}
	var b strings.Builder
	for i, t := range texts {
		b.WriteString(t)
		if m[i+1] != "" {
			b.WriteString(mark(m[i+1]))
		}
	}
	return b.String() + template, true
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
