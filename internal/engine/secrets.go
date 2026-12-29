package engine

import (
	"sort"
	"strings"
)

// Um texto é cortado na hora de gravar, e o segredo pode ser marcado só depois. Por isso clip e clipTail deixam uma marca
// invisível em cada corte, e clean, que roda no fim e já conhece todos os segredos, procura pedaços deles ao lado dela.
// São códigos que o Unicode reserva para uso interno: não aparecem em textos de verdade. clean retira todos.
const (
	cutAfter  = "\uFDD0" // o texto continuava daqui
	cutBefore = "\uFDD1" // o texto começava antes daqui
	cutMarks  = cutAfter + cutBefore
)

const minSecret = 3 // um pedaço menor não identifica nada, e escondê-lo estragaria textos comuns

func unmark(s string) string { return strings.NewReplacer(cutAfter, "", cutBefore, "").Replace(s) }

// clean esconde os segredos, inclusive os que ficaram pela metade em um corte.
func (e *Engine) clean(s string) string {
	e.secMu.RLock()
	defer e.secMu.RUnlock()
	if e.redact == nil {
		return unmark(s)
	}
	var b strings.Builder
	before := false
	for {
		i := strings.IndexAny(s, cutMarks)
		if i < 0 {
			b.WriteString(e.cleanCut(s, before, false))
			return b.String()
		}
		after := strings.HasPrefix(s[i:], cutAfter)
		b.WriteString(e.cleanCut(s[:i], before, after))
		before, s = !after, s[i+len(cutAfter):]
	}
}

// cleanCut limpa um trecho; before e after dizem de que lado ele foi cortado.
func (e *Engine) cleanCut(s string, before, after bool) string {
	from, to := 0, len(s) // o que sobra entre os pedaços
	if before {
		for k := range e.secrets {
			if after && len(s) >= minSecret && strings.Contains(k, s) {
				return "***"
			}
			for n := min(len(k), len(s)); n >= minSecret && n > from; n-- {
				if strings.HasSuffix(k, s[:n]) {
					from = n
				}
			}
		}
	}
	if after {
		for i := max(0, len(s)-e.longest); i <= len(s)-minSecret; i++ {
			if k := sort.SearchStrings(e.sorted, s[i:]); k < len(e.sorted) && strings.HasPrefix(e.sorted[k], s[i:]) {
				to = i
				break
			}
		}
	}
	// Um segredo inteiro pode dividir letras com o pedaço; sem isto, o começo ou o fim dele sobraria.
	for again := from > 0 || to < len(s); again; {
		again = false
		for k := range e.secrets {
			if to < len(s) {
				start := max(0, to-len(k)+1)
				if i := strings.Index(s[start:], k); i >= 0 && start+i < to {
					to, again = start+i, true
				}
			}
			if from > 0 {
				if i := strings.LastIndex(s[:min(len(s), from+len(k)-1)], k); i+len(k) > from && i >= 0 {
					from, again = i+len(k), true
				}
			}
		}
	}
	if from >= to && (from > 0 || to < len(s)) {
		return "***"
	}
	out := e.redact.Replace(s[from:to])
	if from > 0 {
		out = "***" + out
	}
	if to < len(s) {
		out += "***"
	}
	return out
}
