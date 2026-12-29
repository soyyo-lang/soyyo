package engine

import (
	"fmt"
	"math/rand/v2"
	"slices"
	"strings"
	"testing"
)

// O índice tem de dar o mesmo que trocar, em cada posição, o segredo mais longo que começa ali.
func TestRedactPicksTheLongest(t *testing.T) {
	r := rand.New(rand.NewPCG(1, 2))
	word := func(n int) string {
		b := make([]byte, n)
		for i := range b {
			b[i] = "abc"[r.IntN(3)]
		}
		return string(b)
	}
	for range 3000 {
		e := New(Options{})
		for range 1 + r.IntN(6) {
			e.addSecret(word(3 + r.IntN(5)))
		}
		keys := sortedKeys(e.secrets)
		slices.SortStableFunc(keys, func(a, b string) int { return len(b) - len(a) })
		var kv []string
		for _, k := range keys {
			kv = append(kv, k, "***")
		}
		s := word(r.IntN(40))
		if got, want := e.clean(s), strings.NewReplacer(kv...).Replace(s); got != want {
			t.Fatalf("%q com %q: %q, esperava %q", s, keys, got, want)
		}
	}
}

func BenchmarkSecrets(b *testing.B) {
	for _, kind := range []string{"token", "jwt"} {
		for _, n := range []int{10, 1000, 3000} {
			toks := make([]string, n)
			for i := range toks {
				toks[i] = randomString(200)
				if kind == "jwt" {
					toks[i] = "eyJhbGciOiJIUzI1NiIsInR5cCI6IkpXVCJ9." + toks[i]
				}
			}
			fill := func() *Engine {
				e := New(Options{})
				for _, k := range toks {
					e.addSecret(k)
				}
				return e
			}
			b.Run(fmt.Sprintf("%s/%d/registrar", kind, n), func(b *testing.B) {
				for b.Loop() {
					fill()
				}
			})
			e := fill()
			text := strings.Repeat(`{"id":12,"name":"caneta azul"},`, 60) + toks[n/2] + strings.Repeat(`{"id":12,"name":"caneta azul"},`, 60)
			for name, s := range map[string]string{"limpar": text, "limpar-cortado": text + cutAfter + "..." + cutBefore + text} {
				b.Run(fmt.Sprintf("%s/%d/%s", kind, n, name), func(b *testing.B) {
					for b.Loop() {
						e.clean(s)
					}
				})
			}
			b.Run(fmt.Sprintf("%s/%d/registrar-e-limpar", kind, n), func(b *testing.B) { // um login por repetição
				b.ReportAllocs()
				for b.Loop() {
					e := New(Options{})
					for _, k := range toks {
						e.addSecret(k)
						e.clean(text)
					}
				}
			})
		}
	}
}
