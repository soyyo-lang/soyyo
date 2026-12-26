package report

import (
	_ "embed"
	"encoding/json"
	"io"
	"strings"

	"github.com/soyyo-lang/soyyo/internal/engine"
	"github.com/soyyo-lang/soyyo/internal/i18n"
)

//go:embed report.html
var page string

// HTML gera uma página única, sem dependências externas.
func HTML(w io.Writer, r *engine.Result) error {
	b, err := json.Marshal(r) // json.Marshal escapa < e >, então </script> não vaza
	if err != nil {
		return err
	}
	t, err := json.Marshal(i18n.Section("html."))
	if err != nil {
		return err
	}
	_, err = strings.NewReplacer("/*DATA*/null", string(b), "/*TEXT*/null", string(t), "{{lang}}", i18n.Lang(), "{{title}}", i18n.T("html.title")).WriteString(w, page)
	return err
}
