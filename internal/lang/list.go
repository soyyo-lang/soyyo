package lang

import (
	"net/url"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/soyyo-lang/soyyo/internal/i18n"
)

// Listed é uma operação de um contrato, com um passo pronto para copiar.
type Listed struct {
	Operation string `json:"operation"` // api.createOrder
	Method    string `json:"method"`
	Path      string `json:"path"`
	Summary   string `json:"summary,omitempty"`
	Step      string `json:"step,omitempty"`
	File      string `json:"file"`
	Line      int    `json:"line"`
}

// Contract é o que soyyo list mostra de um contrato.
type Contract struct {
	Use        string   // use "openapi.yaml" as api
	Lets       []string // o que os passos usam, com um valor de exemplo
	Operations []Listed
	Total      int // antes de match
}

const contractName = "api"

// ListContract lê as operações de um contrato. shown é o caminho que aparece no use; match, se houver, escolhe pelo nome, pelo
// método com o caminho ou pelo resumo.
func ListContract(path, shown string, match *regexp.Regexp, read func(string) ([]byte, error)) (*Contract, error) {
	src, err := read(path)
	if err != nil {
		return nil, err
	}
	doc, bad := openSchema(path, src, "")
	if bad != nil {
		return nil, bad
	}
	shown = filepath.ToSlash(shown)
	if !doc.whole {
		return nil, i18n.E("list.not_contract", "path", shown)
	}
	if doc.api == "2.0" {
		return nil, i18n.E("list.swagger", "path", shown)
	}
	s := &Schema{root: doc.root(), read: read}
	t := s.reader()
	all, ops := t.operations(doc), s.Ops()
	if len(all) == 0 {
		return nil, i18n.E("contract.no_paths", "path", shown)
	}
	out := &Contract{Use: "use " + strconv.Quote(shown) + " as " + contractName, Total: len(all)}
	used := map[string]bool{}
	for i, o := range all {
		x := Listed{Operation: Dotted([]string{contractName, ops[i].ID}), Method: o.method, Path: o.path, Summary: strings.Join(strings.Fields(o.doc()), " "), File: shown, Line: o.at.Line}
		if match != nil && !match.MatchString(o.id) && !match.MatchString(o.route()) && !match.MatchString(x.Summary) {
			continue
		}
		x.Step = t.step(o, ops[i].ID, used)
		out.Operations = append(out.Operations, x)
	}
	out.Lets = append(out.Lets, `let base = "`+t.localhost()+`"`)
	for _, n := range []string{"token", "user", "password", "key"} {
		if used[n] {
			v := `env("` + strings.ToUpper(n) + `")`
			if n != "user" {
				v = "secret(" + v + ")"
			}
			out.Lets = append(out.Lets, "let "+n+" = "+v)
		}
	}
	return out, nil
}

// localhost é um endereço de exemplo com o prefixo de servers. O endereço do contrato não aparece: pode ser o de produção.
func (t *translator) localhost() string {
	base := "http://localhost:8080"
	if t.first == nil {
		return base
	}
	l, ok := t.first.get("servers")
	if !ok {
		return base
	}
	for _, s := range l.val.items() {
		m, _ := s.get("url")
		text, _ := m.val.strOr()
		u, err := url.Parse(serverURL(text, s))
		if err != nil {
			return base
		}
		return base + strings.TrimRight(u.Path, "/")
	}
	return base
}

func (t *translator) step(o operation, id string, used map[string]bool) string {
	root := o.node.doc.root()
	if t.first == nil {
		t.first = &root
	}
	params := t.params(o)
	group := func(in string) string { // só o que não pode faltar
		var l []string
		for _, p := range params {
			if p.In == in && p.Required && !(in == "header" && slices.ContainsFunc(ignoredHeaders, func(s string) bool { return strings.EqualFold(s, p.Name) })) {
				l = append(l, quoteName(p.Name)+": "+p.sample)
			}
		}
		return strings.Join(l, ", ")
	}
	headers, query := group("header"), group("query")
	fields := []string{"url: base"}
	var path []string
	for _, n := range (&Operation{Path: o.path}).InPath() {
		v := "1" // o contrato pode ter esquecido de declarar
		if i := slices.IndexFunc(params, func(p Parameter) bool { return p.In == "path" && p.Name == n }); i >= 0 {
			v = params[i].sample
		}
		path = append(path, quoteName(n)+": "+v)
	}
	if len(path) > 0 {
		fields = append(fields, "path: { "+strings.Join(path, ", ")+" }")
	}
	ways, _ := t.security(o)
	if len(ways) > 0 {
		for _, s := range ways[0] {
			add := func(l *string) {
				if *l != "" {
					*l += ", "
				}
				*l += quoteName(s.name) + ": key"
				used["key"] = true
			}
			switch s.kind {
			case "bearer":
				fields = append(fields, "auth: { bearer: token }")
				used["token"] = true
			case "basic":
				fields = append(fields, "auth: { basic: [user, password] }")
				used["user"], used["password"] = true, true
			case "header":
				add(&headers)
			case "query":
				add(&query)
			}
		}
	}
	if query != "" {
		fields = append(fields, "query: { "+query+" }")
	}
	if headers != "" {
		fields = append(fields, "headers: { "+headers+" }")
	}
	forms := t.formsOf(o)
	if len(forms) > 0 && forms[0].status == "" {
		name := contractName + "." + quoteName(id) + ".request"
		if r, ok := forms[0].schema.get("$ref"); ok && forms[0].mode == "" { // o nome do esquema diz mais
			ref, _ := r.val.str()
			if n, ok := strings.CutPrefix(ref, "#/components/schemas/"); ok && !strings.ContainsAny(n, "/~%") {
				name = contractName + "." + quoteName(n)
			}
		}
		field := "body"
		if k := forms[0].kind; k != "" {
			field = k
		}
		fields = append(fields, field+": fake("+name+")")
	}
	if rs, ok := o.node.get("responses"); ok {
		for _, r := range rs.val.members() {
			if len(r.name) == 3 && r.name[0] == '2' && r.name[1] != 'X' && r.name[1] != 'x' {
				fields = append(fields, "expect { status: "+r.name+" }")
				break
			}
		}
	}
	return contractName + "." + quoteName(id) + " { " + strings.Join(fields, ", ") + " }"
}

// sample é um valor de exemplo para um parâmetro: o do contrato, ou um do tipo certo.
func sample(x node) string {
	lit := func(n node) string {
		switch n.kind() {
		case '{', '[', 'n':
			return ""
		case '"':
			s, _ := n.str()
			return literal(s)
		}
		return string(n.raw())
	}
	s, hasSchema := x.get("schema")
	for _, from := range []node{x, s.val} {
		if from.doc == nil || from.kind() != '{' {
			continue
		}
		for _, k := range []string{"example", "default", "const"} {
			if m, ok := from.get(k); ok {
				if v := lit(m.val); v != "" {
					return v
				}
			}
		}
		if m, ok := from.get("enum"); ok {
			if l := m.val.items(); len(l) > 0 && lit(l[0]) != "" {
				return lit(l[0])
			}
		}
	}
	if !hasSchema || s.val.kind() != '{' {
		return `"..."`
	}
	m, _ := s.val.get("type")
	typ, _ := m.val.strOr()
	f, _ := s.val.get("format")
	format, _ := f.val.strOr()
	switch {
	case typ == "integer" || typ == "number":
		return "1"
	case typ == "boolean":
		return "true"
	case typ == "array":
		return `["..."]`
	case typ == "object":
		return "{}"
	case format == "uuid":
		return "uuid()"
	case format == "date" || format == "date-time":
		return "fake(" + map[string]string{"date": "date", "date-time": "datetime"}[format] + ")"
	}
	return `"..."`
}

// literal escreve um texto como no Soyyo, sem deixar ${ virar uma conta.
func literal(s string) string {
	if strings.Contains(s, "${") && !strings.ContainsAny(s, "'\n") {
		return "'" + s + "'"
	}
	return strings.ReplaceAll(strconv.Quote(s), "${", `\u0024{`)
}
