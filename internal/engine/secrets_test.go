package engine

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/soyyo-lang/soyyo/internal/lang"
)

// token não repete trechos: qualquer pedaço dele no relatório é um vazamento.
const token = "tk-9f3aQ7xLm2Vb8RzKw5TgYh4NcJp6SdEu1FoAiXqZ0rGtBnMvCyHsWkPl"

// reportOf executa o arquivo e devolve o resultado em JSON, como em --report json.
func reportOf(t *testing.T, src string) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), "t.soyyo")
	if err := os.WriteFile(p, []byte(src), 0o644); err != nil {
		t.Fatal(err)
	}
	f, err := lang.Load(p)
	if err != nil {
		t.Fatal(err)
	}
	r := New(Options{Parallel: 4}).Run(context.Background(), []*lang.File{f})
	b, err := json.Marshal(r)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// leak devolve o primeiro pedaço do token, de seis letras ou mais, que aparece no texto. Menos que isso apareceria por acaso em um trace_id.
func leak(s string) string {
	for i := 0; i+6 <= len(token); i++ {
		if n := 6; strings.Contains(s, token[i:i+n]) {
			for i+n < len(token) && strings.Contains(s, token[i:i+n+1]) {
				n++
			}
			return token[i : i+n]
		}
	}
	return ""
}

// O texto é cortado ao ser gravado no passo, e o corte pode cair no meio de um segredo.
func TestCutSecretsAreMasked(t *testing.T) {
	// Do byte 3980 ao 4040: o corte de 4000 cai dentro do token.
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.Write([]byte(`{"pad":"` + strings.Repeat(".", 3960) + `","token":"` + token + `"}`))
	}))
	defer srv.Close()
	t.Setenv("TOKEN", token)
	t.Setenv("PAD", strings.Repeat(".", 280))

	for name, src := range map[string]string{
		"marcado antes": `let k = secret(env("TOKEN"))
scenario "x" { http { get: "` + srv.URL + `" } }`,
		"marcado depois": `scenario "x" {
  let login = http { get: "` + srv.URL + `" }
  let k = secret(login.body.token)
}`,
		"mensagem de falha": `scenario "x" {
  let v = env("PAD") + env("TOKEN")
  let k = secret(env("TOKEN"))
  check v == "other"
}`,
		"falha de um passo": `let k = secret(env("TOKEN"))
scenario "x" { exec { cmd: "printf %s \"$PAD$TOKEN\"", expect { out: int } } }`,
		"fim da saída": `let k = secret(env("TOKEN"))
scenario "x" {
  exec { cmd: "printf %s \"$TOKEN\"; printf %3970s .", background: true }
  sleep { for: 300ms }
}`,
		"erro de plugin": `plugin noisy = ["sh", "-c", "cat >/dev/null; printf %s ` + token + ` >&2; printf %470s . >&2; exit 1"]
let k = secret(env("TOKEN"))
scenario "x" { noisy {} }`,
	} {
		t.Run(name, func(t *testing.T) {
			s := reportOf(t, src)
			if l := leak(s); l != "" {
				t.Errorf("vazou %q", l)
			}
			if strings.ContainsAny(s, cutMarks) {
				t.Error("sobrou uma marca de corte")
			}
			if !strings.Contains(s, "***") {
				t.Errorf("nada foi escondido: %.300s", s)
			}
		})
	}
}

func TestCleanCut(t *testing.T) {
	const more = cutAfter + "… (+9 characters)"
	for _, c := range []struct {
		name, secrets, in, want string
	}{
		{"sem segredos", "", "abc" + more, "abc… (+9 characters)"},
		{"sem segredo no corte", "s3cr3t", "abc" + more, "abc… (+9 characters)"},
		{"inteiro e cortado", "s3cr3t", "a s3cr3t b s3cr" + more, "a *** b ***… (+9 characters)"},
		{"inteiro junto ao corte", "s3cr3t", "a s3cr3t" + more, "a ***… (+9 characters)"},
		{"sem corte, o começo dele é só um texto", "s3cr3t", "a s3cr", "a s3cr"},
		{"dois textos cortados", "s3cr3t", "s3cr" + more + "\ns3c" + more, "***… (+9 characters)\n***… (+9 characters)"},
		{"começo cortado", "s3cr3t", "…" + cutBefore + "r3t b", "…*** b"},
		{"dois lados cortados", "s3cr3t", "…" + cutBefore + "cr3" + more, "…***… (+9 characters)"},
		{"um é o começo do outro", "abcd abcdefgh", "x abcdef" + more, "x ***… (+9 characters)"},
		{"um termina onde o outro começa", "xyabc abcdef", "- xyabcd" + more, "- ***… (+9 characters)"},
		{"um começa onde o outro termina", "xyabc abcdef", "…" + cutBefore + "yabcdef -", "…*** -"},
		{"a forma escapada", "a\"s3cr3t", `x a\"s3` + more, "x ***… (+9 characters)"},
		{"dois caracteres não identificam nada", "s3cr3t", "x s3" + more, "x s3… (+9 characters)"},
	} {
		e := New(Options{})
		for _, s := range strings.Fields(c.secrets) {
			e.addSecret(s)
		}
		if g := e.clean(c.in); g != c.want {
			t.Errorf("%s: %q, esperado %q", c.name, g, c.want)
		}
	}
}

// differs mostra uma janela de 60 letras, que pode cair toda dentro do segredo.
func TestDiffersHidesCutSecrets(t *testing.T) {
	const same = "tk-9f3aQ7xLm2Vb8RzKw5TgYh4Nc" // o começo igual, que a pessoa escreveu
	for name, secret := range map[string]string{"termina na janela": token, "passa da janela": token + strings.Repeat("Zz9", 30)} {
		e := New(Options{})
		e.addSecret(secret)
		if s := e.clean(differs(same+"other", secret, "x")); leak(s) != "" || !strings.Contains(s, "***") {
			t.Errorf("%s: %s", name, s)
		}
	}
	// Sem segredo, o texto e o tamanho são os de sempre.
	a, b := strings.Repeat("a", 40), strings.Repeat("a", 40)+strings.Repeat("b", 80)
	want := `"…` + strings.Repeat("a", 10) + strings.Repeat("b", 48)
	if s := New(Options{}).clean(differs(a, b, "x")); !strings.Contains(s, want+"…") || strings.Contains(s, want+"b") {
		t.Error(s)
	}
}

// A chave agrupa os passos nas estatísticas e em --baseline: não pode mudar, nem levar a marca do corte.
func TestStepKeyHasNoCutMark(t *testing.T) {
	s := reportOf(t, `scenario "x" { exec { cmd: "true `+strings.Repeat("a", 80)+`" } }`)
	if strings.ContainsAny(s, cutMarks) || !strings.Contains(s, `"key":"x › exec true `+strings.Repeat("a", 55)+"… (+") {
		t.Errorf("%.900s", s)
	}
}

// Uma saída maior que o limite termina cortada, e é o fim dela que aparece.
func TestTailMarksOverflow(t *testing.T) {
	e := New(Options{})
	e.addSecret(token)
	o := &tail{max: 20}
	o.Write([]byte("0123456789" + token))
	if s := e.clean(clipTail(o.marked(), 15)); leak(s) != "" || !strings.Contains(s, "***") {
		t.Error(s)
	}
	if o.String() != "0123456789"+token[:10] {
		t.Error("o valor que o teste recebe não leva a marca")
	}
}
