package engine

import (
	"strings"
	"testing"

	"github.com/soyyo-lang/soyyo/internal/i18n"
)

// A mensagem mais parecida aparece quando nenhuma casa com where.
func TestWhereHidesSecrets(t *testing.T) {
	const tok = "s3cr3t-tok-91827"
	for name, m := range map[string]*Object{
		"no lugar":     NewObj("key", "b", "token", tok),
		"em outro":     NewObj("key", "b", "access", tok),
		"não é objeto": NewObj("key", "b", "token", NewObj("v", tok)),
	} {
		e := New(Options{})
		p := &picker{count: 1, where: NewObj("key", "a", "token", secretC{x: typeC("string"), eng: e})}
		if p.match(m) {
			t.Fatal(name)
		}
		x, _ := p.explain(i18n.E("kafka.unexpected", "topic", "t", "message", ""))
		if s := e.clean(x.Text); strings.Contains(s, tok) || !strings.Contains(s, "key") {
			t.Errorf("%s: %s", name, s)
		}
	}
}
