package engine

import (
	"context"
	"math"
	"net/url"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"github.com/soyyo-lang/soyyo/internal/i18n"
	"github.com/soyyo-lang/soyyo/internal/lang"
)

// operation é uma chamada descrita em um contrato OpenAPI: um http com o método e o caminho já preenchidos, e com a resposta
// conferida contra o que o contrato promete.
type operation struct {
	*lang.Operation
	mod *Module
}

func operationOf(m *Module, action []string) *operation {
	if o := lang.Called(m.File, action); o != nil {
		return &operation{o, m.uses[action[0]]}
	}
	return nil
}

func (o *operation) run(ctx context.Context, c *callCtx, f *Object) (*Object, error) {
	g, _, err := o.request(f)
	if err != nil {
		return nil, err
	}
	out, err := doHTTP(ctx, c, g)
	if c.step.Attrs != nil {
		c.step.Attrs["http.route"] = o.Path
	}
	if c.redirected {
		for _, r := range o.Responses {
			if strings.HasPrefix(r.Status, "3") && r.Status != "304" {
				c.hint = i18n.T("request.follow", "status", r.Status)
				break
			}
		}
	}
	return out, err
}

// request monta os campos de um http. where é o caminho preenchido.
func (o *operation) request(f *Object) (g *Object, where string, err error) {
	name := lang.Dotted([]string{o.mod.File.Name, o.ID})
	base, err := strField(f, "url")
	if err != nil {
		return nil, "", err
	}
	if base == "" {
		return nil, "", i18n.E("contract.no_url", "name", name)
	}
	values, err := objField(f, "path")
	if err != nil {
		return nil, "", err
	}
	in := o.InPath()
	where = o.Path
	for _, n := range in {
		v, ok := values.M[n]
		if _, gone := v.(missing); !ok || gone {
			return nil, "", i18n.E("contract.no_path", "name", name, "param", n, "path", o.Path)
		}
		switch v.(type) {
		case *Object, []any:
			return nil, "", badField("path."+n, v, "string", n+": 7")
		}
		s := Text(v)
		if v == nil || s == "" { // seria outra rota: /orders/ no lugar de /orders/7
			return nil, "", i18n.E("contract.empty_path", "param", n, "path", o.Path)
		}
		where = strings.ReplaceAll(where, "{"+n+"}", url.PathEscape(s))
	}
	for _, n := range values.Keys {
		if !slices.Contains(in, n) {
			return nil, "", i18n.E("contract.unknown_param", "name", name, "in", "path", "param", n, "params", strings.Join(in, ", "))
		}
	}
	g = NewObj(strings.ToLower(o.Method), strings.TrimRight(base, "/")+where)
	for _, k := range f.Keys {
		if k != "url" && k != "path" {
			g.Set(k, f.M[k])
		}
	}
	if q, ok := f.M["query"].(*Object); ok {
		q2 := NewObj()
		for _, k := range q.Keys {
			i := slices.IndexFunc(o.Params, func(p lang.Parameter) bool { return p.In == "query" && p.Name == k })
			if i < 0 {
				q2.Set(k, q.M[k])
			} else if err := inQuery(q2, o.Params[i], q.M[k]); err != nil {
				return nil, "", err
			}
		}
		g.Set("query", q2)
	}
	if _, has := f.M["body"]; has && o.BodyType != "" && o.BodyType != "application/json" {
		h, err := objField(f, "headers")
		if err != nil {
			return nil, "", err
		}
		if !slices.ContainsFunc(h.Keys, func(k string) bool { return strings.EqualFold(k, "content-type") }) {
			h2 := NewObj("content-type", o.BodyType)
			for _, k := range h.Keys {
				h2.Set(k, h.M[k])
			}
			g.Set("headers", h2)
		}
	}
	return g, where, nil
}

// inQuery põe um valor na query do jeito que o contrato diz: uma lista ou um objeto não tem uma forma só de ir em um endereço.
func inQuery(q *Object, p lang.Parameter, v any) error {
	if p.JSON {
		b, err := marshal(v)
		if err != nil {
			return err
		}
		q.Set(p.Name, string(b))
		return nil
	}
	sep := map[string]string{"spaceDelimited": " ", "pipeDelimited": "|", "tabDelimited": "\t"}[p.Style]
	if sep == "" {
		sep = ","
	}
	switch x := v.(type) {
	case []any:
		if !p.Joined || slices.ContainsFunc(x, nested) { // http acusa o que não cabe
			break
		}
		var s []string
		for _, y := range x {
			s = append(s, Text(y))
		}
		q.Set(p.Name, strings.Join(s, sep))
		return nil
	case *Object:
		var s []string
		for _, k := range x.Keys {
			y := x.M[k]
			if _, gone := y.(missing); gone {
				continue
			}
			if l, ok := y.([]any); nested(y) && (!ok || p.Style != "deepObject" || slices.ContainsFunc(l, nested)) {
				return i18n.E("query.nested", "name", p.Name+"."+k, "type", kind(y))
			}
			switch {
			case p.Style == "deepObject":
				q.Set(p.Name+"["+k+"]", y)
			case p.Joined:
				s = append(s, k, Text(y))
			default: // cada campo é um parâmetro
				q.Set(k, y)
			}
		}
		if len(s) > 0 {
			q.Set(p.Name, strings.Join(s, sep))
		}
		return nil
	}
	q.Set(p.Name, v)
	return nil
}

func nested(v any) bool {
	switch v.(type) {
	case *Object, []any:
		return true
	}
	return false
}

// promised é o que o contrato diz para um status: o exato, a faixa (2XX) ou default, nesta ordem.
func (o *operation) promised(status int64) *lang.Response {
	s := strconv.FormatInt(status, 10)
	for _, want := range []string{s, s[:1] + "XX", "default"} {
		for i := range o.Responses {
			if o.Responses[i].Status == want {
				return &o.Responses[i]
			}
		}
	}
	return nil
}

// media escolhe, entre os corpos prometidos, o do tipo que veio.
func media(r *lang.Response, ct string) *lang.Media {
	ct, _, _ = strings.Cut(strings.ToLower(ct), ";")
	ct = strings.TrimSpace(ct)
	group, _, _ := strings.Cut(ct, "/")
	for _, want := range []string{ct, group + "/*", "*/*"} {
		for i := range r.Media {
			t, _, _ := strings.Cut(strings.ToLower(r.Media[i].Type), ";")
			if strings.TrimSpace(t) == want {
				return &r.Media[i]
			}
		}
	}
	return nil
}

// shapeFor é a forma do corpo que veio, ou nil se não há o que conferir.
func (o *operation) shapeFor(out *Object) (any, bool) {
	status, _ := out.M["status"].(int64)
	r := o.promised(status)
	if n, _ := out.M["size"].(int64); r == nil || n == 0 { // um corpo vazio não tem o que conferir nem o que esconder
		return nil, false
	}
	m := media(r, contentType(out))
	if m == nil || m.Shape == "" {
		return nil, false
	}
	if _, text := out.M["body"].(string); text && !strings.Contains(contentType(out), "json") {
		return nil, false // */* com um corpo que não é JSON
	}
	s, ok := o.mod.vars[m.Shape]
	return s, ok
}

func contentType(out *Object) string {
	h, _ := out.M["headers"].(*Object)
	if h == nil {
		return ""
	}
	s, _ := h.M["content-type"].(string)
	return s
}

// check confere a resposta com o contrato.
func (o *operation) check(out *Object, hidden bool) (fs []Failure, checks int) {
	if len(o.Responses) == 0 {
		return nil, 0
	}
	status, _ := out.M["status"].(int64)
	r := o.promised(status)
	if r == nil {
		var l []string
		for _, x := range o.Responses {
			l = append(l, x.Status)
		}
		x := i18n.E("contract.status", "name", lang.Dotted([]string{o.mod.File.Name, o.ID}), "status", status, "statuses", strings.Join(l, ", "), "at", filepath.ToSlash(o.Pos.File)+":"+strconv.Itoa(o.Pos.Line))
		return []Failure{{Kind: "assertion", Code: x.Code, Message: x.Text, Hint: x.Hint, File: o.Pos.File, Line: o.Pos.Line}}, 1
	}
	if len(r.Media) == 0 || o.Method == "HEAD" || status == 204 || status == 304 {
		return nil, 1
	}
	var types []string
	for _, m := range r.Media {
		types = append(types, m.Type)
	}
	ct := contentType(out)
	if n, _ := out.M["size"].(int64); n == 0 {
		return []Failure{{Kind: "assertion", Path: "body", Expected: strings.Join(types, " | "), Actual: i18n.T("got.empty_body"), Hint: i18n.T("contract.hint.empty", "status", status), File: r.Pos.File, Line: r.Pos.Line}}, 2
	}
	if media(r, ct) == nil {
		return []Failure{{Kind: "assertion", Path: `headers."content-type"`, Expected: strings.Join(types, " | "), Actual: orNone(ct), Hint: i18n.T("contract.hint.type"), File: r.Pos.File, Line: r.Pos.Line}}, 2
	}
	shape, ok := o.shapeFor(out)
	if !ok {
		return nil, 2
	}
	mm, n := Match(shape, out.M["body"], "body", r.Pos)
	if hidden {
		mm = hideValues(mm)
	}
	return mismatches(mm), n + 2
}

// explain procura no contrato por que a API recusou um pedido que devia dar certo.
func (o *operation) explain(f, out *Object) string {
	status, _ := out.M["status"].(int64)
	if status == 404 { // um 404 como o contrato descreve veio da própria API: o recurso é que não existe
		if fs, _ := o.check(out, true); len(fs) == 0 && o.promised(status) != nil {
			return ""
		}
	}
	has := func(field string, same func(a, b string) bool) func(string) bool {
		return func(name string) bool {
			l, _ := f.M[field].(*Object)
			return l != nil && slices.ContainsFunc(l.Keys, func(k string) bool {
				_, gone := l.M[k].(missing)
				return !gone && same(k, name)
			})
		}
	}
	r := lang.Request{Query: has("query", func(a, b string) bool { return a == b }), Headers: has("headers", strings.EqualFold)}
	r.URL, _ = f.M["url"].(string)
	auth, _ := f.M["auth"].(*Object)
	r.Auth = auth != nil && len(auth.Keys) > 0 || r.Headers("authorization")
	for _, k := range []string{"body", "form", "multipart"} {
		v, ok := f.M[k]
		if _, gone := v.(missing); !ok || gone {
			continue
		}
		r.Kind = k
		if s, text := v.(string); text { // um JSON já escrito
			if v, ok = parsedBody(s); !ok {
				break
			}
		}
		r.Body = sent{v}
	}
	return o.Explain(status, r)
}

func parsedBody(s string) (any, bool) {
	v, err := parseJSON([]byte(s))
	return v, err == nil
}

// sent mostra um valor a quem lê o contrato.
type sent struct{ v any }

func (s sent) Type() string {
	switch v := s.v.(type) {
	case nil:
		return "null"
	case string:
		return "string"
	case int64:
		return "integer"
	case float64:
		if v == math.Trunc(v) { // 2.0 é um inteiro no JSON Schema
			return "integer"
		}
		return "number"
	case bool:
		return "boolean"
	case []any:
		return "array"
	case *Object:
		return "object"
	}
	return ""
}

func (s sent) Text() string { t, _ := s.v.(string); return t }

func (s sent) Names() []string {
	if o, ok := s.v.(*Object); ok {
		return o.Keys
	}
	return nil
}

func (s sent) Field(name string) (lang.Sent, bool) {
	o, ok := s.v.(*Object)
	if !ok {
		return nil, false
	}
	v, ok := o.M[name]
	if _, gone := v.(missing); !ok || gone {
		return nil, false
	}
	return sent{v}, true
}

func (s sent) Items() (out []lang.Sent) {
	l, _ := s.v.([]any)
	for _, v := range l {
		out = append(out, sent{v})
	}
	return
}

func orNone(s string) string {
	if s == "" {
		return i18n.T("got.missing")
	}
	return s
}
