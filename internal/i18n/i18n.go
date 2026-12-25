// Package i18n guarda todos os textos que a pessoa vê, em arquivos embutidos no binário.
//
// Um erro é sempre um código estável, uma mensagem (o que está errado) e uma dica (o que fazer).
// Os três ficam juntos em errors.json; rótulos e documentação ficam em ui.json.
package i18n

import (
	"embed"
	"encoding/json"
	"fmt"
	"io/fs"
	"sort"
	"strings"
	"sync/atomic"
)

//go:embed locales
var assets embed.FS

const Default = "en"

type entry struct {
	Message string `json:"message"`
	Hint    string `json:"hint"`
}

type locale struct {
	tag    string
	errors map[string]entry
	ui     map[string]string
}

var (
	locales = map[string]*locale{}
	current atomic.Pointer[locale]
)

func init() {
	dirs, err := fs.ReadDir(assets, "locales")
	if err != nil {
		panic(err)
	}
	for _, d := range dirs {
		l := &locale{tag: d.Name()}
		for name, dst := range map[string]any{"errors.json": &l.errors, "ui.json": &l.ui} {
			if err := json.Unmarshal([]byte(asset(l.tag, name)), dst); err != nil {
				panic(fmt.Sprintf("%s/%s: %v", l.tag, name, err))
			}
		}
		locales[l.tag] = l
	}
	current.Store(locales[Default])
}

func asset(tag, name string) string {
	b, err := assets.ReadFile("locales/" + tag + "/" + name)
	if err != nil {
		panic(err)
	}
	return string(b)
}

// Tags lista os idiomas disponíveis.
func Tags() (o []string) {
	for t := range locales {
		o = append(o, t)
	}
	sort.Strings(o)
	return
}

func Lang() string { return current.Load().tag }

// Match acha o idioma disponível para algo como "pt_BR.UTF-8", "pt-br" ou "en-US".
func Match(s string) (string, bool) {
	s, _, _ = strings.Cut(s, ".")
	s = strings.ToLower(strings.ReplaceAll(s, "_", "-"))
	base, _, _ := strings.Cut(s, "-")
	for _, t := range Tags() {
		if strings.ToLower(t) == s {
			return t, true
		}
	}
	for _, t := range Tags() {
		if b, _, _ := strings.Cut(strings.ToLower(t), "-"); b == base {
			return t, true
		}
	}
	return "", false
}

// Set troca o idioma do processo.
func Set(s string) error {
	t, ok := Match(s)
	if !ok {
		return E("cli.unknown_language", "lang", s, "available", strings.Join(Tags(), ", "))
	}
	current.Store(locales[t])
	return nil
}

// Asset devolve um arquivo do idioma atual: guide.md, usage.txt ou starter.soyyo.
func Asset(name string) string { return asset(Lang(), name) }

func fill(s string, kv []any) string {
	if len(kv) == 0 {
		return s
	}
	r := make([]string, 0, len(kv))
	for i := 0; i+1 < len(kv); i += 2 {
		r = append(r, "{"+kv[i].(string)+"}", fmt.Sprint(kv[i+1]))
	}
	return strings.NewReplacer(r...).Replace(s)
}

// T traduz um rótulo. Os parâmetros são pares nome, valor: T("run.line", "line", 3).
func T(key string, kv ...any) string {
	s, ok := current.Load().ui[key]
	if !ok {
		if s, ok = locales[Default].ui[key]; !ok {
			return key
		}
	}
	return fill(s, kv)
}

// N escolhe entre key.one e key.other e preenche {n}.
func N(key string, n int, kv ...any) string {
	form := ".other"
	if n == 1 {
		form = ".one"
	}
	return T(key+form, append([]any{"n", n}, kv...)...)
}

// Section devolve os rótulos de um prefixo, sem ele, para quem traduz fora do Go.
func Section(prefix string) map[string]string {
	o := map[string]string{}
	for k := range locales[Default].ui {
		if n, ok := strings.CutPrefix(k, prefix); ok {
			o[n] = T(k)
		}
	}
	return o
}

// Has diz se existe um rótulo.
func Has(key string) bool { _, ok := locales[Default].ui[key]; return ok }

// Error é o erro que a pessoa vê.
type Error struct {
	Code string
	Text string
	Hint string
	err  error
}

func (e *Error) Error() string { return e.Text }
func (e *Error) Unwrap() error { return e.err }

// E cria um erro do catálogo. Um valor do tipo error vira também a causa, para errors.Is e errors.As.
func E(code string, kv ...any) *Error {
	x, ok := current.Load().errors[code]
	if !ok {
		if x, ok = locales[Default].errors[code]; !ok {
			x.Message = code
		}
	}
	e := &Error{Code: code, Text: fill(x.Message, kv), Hint: fill(x.Hint, kv)}
	for i := 1; i < len(kv); i += 2 {
		if c, ok := kv[i].(error); ok {
			e.err = c
		}
	}
	return e
}

// WithHint troca a dica por uma mais específica, se houver.
func (e *Error) WithHint(h string) *Error {
	if h != "" {
		e.Hint = h
	}
	return e
}
