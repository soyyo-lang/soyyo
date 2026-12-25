package report

import (
	_ "embed"
	"encoding/json"
	"io"
	"strings"

	"soyyo/internal/engine"
)

//go:embed report.html
var page string

// HTML gera uma página única, sem dependências externas.
func HTML(w io.Writer, r *engine.Result) error {
	b, err := json.Marshal(r) // json.Marshal escapa < e >, então </script> não vaza
	if err != nil {
		return err
	}
	_, err = io.WriteString(w, strings.Replace(page, "/*DATA*/null", string(b), 1))
	return err
}
