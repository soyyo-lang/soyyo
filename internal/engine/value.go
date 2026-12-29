// Package engine avalia expressões, compara formas e executa cenários.
package engine

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"reflect"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/soyyo-lang/soyyo/internal/i18n"
	"github.com/soyyo-lang/soyyo/internal/lang"
)

// Object é um mapa que preserva a ordem. Em uma forma, guarda também quais campos são opcionais.
type Object struct {
	Keys  []string
	M     map[string]any
	Opt   map[string]bool
	Pos   map[string]lang.Pos
	Exact bool
}

func NewObj(kv ...any) *Object {
	o := &Object{M: map[string]any{}}
	for i := 0; i+1 < len(kv); i += 2 {
		o.Set(kv[i].(string), kv[i+1])
	}
	return o
}

func (o *Object) Set(k string, v any) {
	if _, ok := o.M[k]; !ok {
		o.Keys = append(o.Keys, k)
	}
	o.M[k] = v
}

func (o *Object) Get(k string) any {
	if o == nil {
		return nil
	}
	return o.M[k]
}

func (o *Object) MarshalJSON() ([]byte, error) {
	var b bytes.Buffer
	b.WriteByte('{')
	for i, k := range o.Keys {
		if i > 0 {
			b.WriteByte(',')
		}
		kb, _ := json.Marshal(k)
		b.Write(kb)
		b.WriteByte(':')
		v, err := marshal(o.M[k])
		if err != nil {
			return nil, err
		}
		b.Write(v)
	}
	b.WriteByte('}')
	return b.Bytes(), nil
}

func marshal(v any) ([]byte, error) {
	switch x := v.(type) {
	case time.Duration:
		return json.Marshal(fmtDur(x))
	case Shape:
		return nil, i18n.E("value.shape_as_data", "shape", x)
	case []any:
		var b bytes.Buffer
		b.WriteByte('[')
		for i, e := range x {
			if i > 0 {
				b.WriteByte(',')
			}
			m, err := marshal(e)
			if err != nil {
				return nil, err
			}
			b.Write(m)
		}
		b.WriteByte(']')
		return b.Bytes(), nil
	case *Object:
		return x.MarshalJSON()
	}
	var b bytes.Buffer
	e := json.NewEncoder(&b)
	e.SetEscapeHTML(false)
	err := e.Encode(v)
	return bytes.TrimRight(b.Bytes(), "\n"), err
}

func fmtDur(d time.Duration) string {
	switch {
	case d >= time.Second:
		return d.Round(time.Millisecond).String()
	case d >= 10*time.Millisecond:
		return d.Round(100 * time.Microsecond).String()
	}
	return d.Round(time.Microsecond).String()
}

// parseJSON decodifica preservando a ordem das chaves e a diferença entre inteiro e decimal.
func parseJSON(b []byte) (any, error) {
	d := json.NewDecoder(bytes.NewReader(b))
	d.UseNumber()
	v, err := readJSON(d)
	if err != nil {
		return nil, err
	}
	if _, err := d.Token(); err != io.EOF {
		return nil, errors.New("extra content after the JSON")
	}
	return v, nil
}

func readJSON(d *json.Decoder) (any, error) {
	t, err := d.Token()
	if err != nil {
		return nil, err
	}
	switch x := t.(type) {
	case json.Delim:
		if x == '{' {
			o := NewObj()
			for d.More() {
				k, err := d.Token()
				if err != nil {
					return nil, err
				}
				v, err := readJSON(d)
				if err != nil {
					return nil, err
				}
				o.Set(k.(string), v)
			}
			_, err = d.Token()
			return o, err
		}
		l := []any{}
		for d.More() {
			v, err := readJSON(d)
			if err != nil {
				return nil, err
			}
			l = append(l, v)
		}
		_, err = d.Token()
		return l, err
	case json.Number:
		if i, err := strconv.ParseInt(x.String(), 10, 64); err == nil {
			return i, nil
		}
		return x.Float64()
	}
	return t, nil
}

// Text converte um valor em texto, como dentro de "${...}".
func Text(v any) string {
	switch x := v.(type) {
	case nil:
		return "null"
	case string:
		return x
	case float64:
		return strconv.FormatFloat(x, 'f', -1, 64)
	case time.Duration:
		return fmtDur(x)
	case Shape:
		return x.String()
	case *Object, []any:
		return Repr(v)
	}
	return fmt.Sprint(v)
}

// Repr mostra um valor ou uma forma como a pessoa o escreveria.
func Repr(v any) string {
	switch x := v.(type) {
	case nil:
		return "null"
	case string:
		b, _ := marshal(x)
		return string(b)
	case []any:
		var p []string
		for _, e := range x {
			p = append(p, Repr(e))
		}
		return "[" + strings.Join(p, ", ") + "]"
	case *Object:
		var p []string
		for _, k := range x.Keys {
			q := ""
			if x.Opt[k] {
				q = "?"
			}
			p = append(p, k+q+": "+Repr(x.M[k]))
		}
		if len(p) == 0 {
			return "{}"
		}
		return "{ " + strings.Join(p, ", ") + " }"
	}
	return Text(v)
}

func typeName(v any) string {
	switch v.(type) {
	case nil:
		return "null"
	case string:
		return "string"
	case int64:
		return "int"
	case float64:
		return "number"
	case bool:
		return "bool"
	case time.Duration:
		return "duration"
	case []any:
		return "list"
	case *Object:
		return "object"
	case Shape:
		return "shape"
	}
	return reflect.TypeOf(v).String()
}

// kind é o tipo como aparece nas mensagens: "um texto", "a list".
func kind(v any) string { return i18n.T("kind." + typeName(v)) }

func items(n int) string { return i18n.N("items", n) }

func num(v any) (float64, bool) {
	switch x := v.(type) {
	case int64:
		return float64(x), true
	case float64:
		return x, true
	}
	return 0, false
}

func equal(a, b any) bool {
	if x, ok := num(a); ok {
		if i, ok := a.(int64); ok {
			if j, ok := b.(int64); ok {
				return i == j
			}
		}
		y, ok := num(b)
		return ok && x == y
	}
	switch x := a.(type) {
	case []any:
		y, ok := b.([]any)
		if !ok || len(x) != len(y) {
			return false
		}
		for i := range x {
			if !equal(x[i], y[i]) {
				return false
			}
		}
		return true
	case *Object:
		y, ok := b.(*Object)
		if !ok || len(x.M) != len(y.M) {
			return false
		}
		for k, v := range x.M {
			w, ok := y.M[k]
			if !ok || !equal(v, w) {
				return false
			}
		}
		return true
	}
	if _, ok := a.(Shape); ok {
		return false
	}
	switch b.(type) {
	case Shape, []any, *Object:
		return false
	}
	return a == b
}

// compare ordena números, durações e textos; ok=false quando os tipos não se comparam.
func compare(a, b any) (int, bool) {
	sign := func(x, y float64) int {
		switch {
		case x < y:
			return -1
		case x > y:
			return 1
		}
		return 0
	}
	if x, ok := num(a); ok {
		if y, ok := num(b); ok {
			return sign(x, y), true
		}
		return 0, false
	}
	switch x := a.(type) {
	case time.Duration:
		if y, ok := b.(time.Duration); ok {
			return sign(float64(x), float64(y)), true
		}
	case string:
		if y, ok := b.(string); ok {
			if t, ok := instant(x); ok {
				if u, ok := instant(y); ok {
					return t.Compare(u), true
				}
			}
			return strings.Compare(x, y), true
		}
	}
	return 0, false
}

// instant lê uma data com hora. Como texto, 10:00-03:00 viria antes de 12:00Z, que é uma hora mais cedo.
func instant(s string) (time.Time, bool) {
	if len(s) < len("2006-01-02T15:04:05Z") || s[10] != 'T' {
		return time.Time{}, false
	}
	t, err := time.Parse(time.RFC3339Nano, s)
	return t, err == nil
}

func sortedKeys[T any](m map[string]T) []string {
	o := make([]string, 0, len(m))
	for k := range m {
		o = append(o, k)
	}
	sort.Strings(o)
	return o
}

// LoadVars lê um objeto JSON para usar em --vars.
func LoadVars(path string) (map[string]any, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, i18n.E("cli.read_file", "path", path, "err", err)
	}
	m, err := ParseVars(b)
	if err != nil {
		var e *i18n.Error
		if errors.As(err, &e) {
			e.Text = path + ": " + e.Text
		}
		return nil, err
	}
	return m, nil
}

// ParseVars interpreta um objeto JSON com valores para as var.
func ParseVars(b []byte) (map[string]any, error) {
	v, err := parseJSON(b)
	if err != nil {
		return nil, i18n.E("json.invalid", "err", err)
	}
	o, ok := v.(*Object)
	if !ok {
		return nil, i18n.E("json.not_object")
	}
	return o.M, nil
}
