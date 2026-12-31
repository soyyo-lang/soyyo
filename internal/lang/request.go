package lang

import (
	"net/url"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"

	"github.com/soyyo-lang/soyyo/internal/i18n"
)

// Quando a API recusa um pedido que o teste esperava dar certo, o contrato costuma saber por quê. Aqui não se confere o pedido:
// um teste pode mandar algo errado de propósito, e o que se diz é só uma dica.

// Request é o que um passo mandou. Os valores ficam com quem executa: a dica fala de nomes e tipos, nunca do que foi enviado.
type Request struct {
	URL     string // o endereço da API, sem o caminho da operação
	Auth    bool   // foi com Authorization
	Query   func(string) bool
	Headers func(string) bool
	Kind    string // body, form ou multipart; "" sem corpo
	Body    Sent   // nil se não dá para olhar dentro, como em um texto pronto
}

// Sent é um valor enviado.
type Sent interface {
	Type() string // string, integer, number, boolean, array, object, null; "" para outro
	Text() string // de um texto
	Names() []string
	Field(string) (Sent, bool)
	Items() []Sent
}

// source é onde a operação está, para voltar ao contrato só se for preciso.
type source struct {
	op   operation
	read func(string) ([]byte, error)
}

var hints sync.Mutex // os passos rodam em paralelo, e o contrato guarda o que já leu

// Explain procura no contrato por que a API respondeu status. "" se ele não ajuda.
func (o *Operation) Explain(status int64, r Request) string {
	if o.from == nil {
		return ""
	}
	hints.Lock()
	defer hints.Unlock()
	t := &translator{read: o.from.read, out: &File{}}
	switch status {
	case 401, 403:
		return t.noAuth(o, r)
	case 404:
		return t.noPrefix(o.from.op, r)
	case 400, 422:
		return t.refused(o, r)
	}
	return ""
}

func where(p Pos) string { return filepath.ToSlash(p.File) + ":" + strconv.Itoa(p.Line) }

// scheme é uma forma de autenticação do contrato.
type scheme struct{ kind, name string } // bearer, basic, header, query; name é o do cabeçalho ou o do parâmetro

// security são as alternativas que a operação aceita, cada uma com tudo o que ela pede. nil se não pede nada, ou se há algo
// que não conhecemos.
func (t *translator) security(o operation) (out [][]scheme, at Pos) {
	m, ok := o.node.get("security")
	if !ok {
		if m, ok = o.node.doc.root().get("security"); !ok {
			return nil, at
		}
	}
	at = m.val.pos()
	known, _ := o.node.doc.root().get("components")
	if known.val.doc != nil {
		known, _ = known.val.get("securitySchemes")
	}
	if known.val.doc == nil {
		return nil, at
	}
	for _, x := range m.val.items() {
		var all []scheme
		for _, need := range x.members() {
			d, ok := known.val.get(need.name)
			if !ok {
				return nil, at
			}
			n, _ := t.deref(d.val)
			text := func(k string) string {
				m, _ := n.get(k)
				s, _ := m.val.strOr()
				return s
			}
			s := scheme{text("in"), text("name")}
			switch typ := text("type"); {
			case typ == "apiKey" && s.kind == "header" && strings.EqualFold(s.name, "authorization"): // é como o Swagger 2.0 descreve um bearer
				s = scheme{"bearer", ""}
			case typ == "oauth2" || typ == "openIdConnect" || typ == "http" && strings.EqualFold(text("scheme"), "bearer"):
				s = scheme{"bearer", ""}
			case typ == "http" && strings.EqualFold(text("scheme"), "basic"):
				s = scheme{"basic", ""}
			case typ != "apiKey" || s.name == "" || s.kind != "header" && s.kind != "query": // um cookie pode já estar guardado
				return nil, at
			}
			all = append(all, s)
		}
		if len(all) == 0 { // {} aceita sem autenticação
			return nil, at
		}
		out = append(out, all)
	}
	return out, at
}

func (t *translator) noAuth(o *Operation, r Request) string {
	ways, at := t.security(o.from.op)
	var first *scheme
	for _, all := range ways {
		i := slices.IndexFunc(all, func(s scheme) bool {
			switch s.kind {
			case "header":
				return !r.Headers(s.name)
			case "query":
				return !r.Query(s.name)
			}
			return !r.Auth
		})
		if i < 0 {
			return "" // mandou o que o contrato pede; o valor é que não serviu
		}
		if first == nil {
			first = &all[i]
		}
	}
	if first == nil {
		return ""
	}
	example := map[string]string{
		"bearer": `auth: { bearer: token }`,
		"basic":  `auth: { basic: [user, password] }`,
		"header": `headers: { ` + quoteName(first.name) + `: key }`,
		"query":  `query: { ` + quoteName(first.name) + `: key }`,
	}[first.kind]
	return i18n.T("request.auth", "at", where(at), "example", example)
}

// noPrefix compara o url com o servers do contrato: os caminhos são relativos a ele.
func (t *translator) noPrefix(o operation, r Request) string {
	var l member
	for _, n := range []node{o.node, o.item, o.node.doc.root()} {
		if m, ok := n.get("servers"); ok {
			l = m
			break
		}
	}
	u, err := url.Parse(r.URL)
	if l.val.doc == nil || err != nil {
		return ""
	}
	prefix, at := "", Pos{}
	for _, s := range l.val.items() {
		m, ok := s.get("url")
		if !ok {
			return ""
		}
		text, _ := m.val.str()
		v, err := url.Parse(serverURL(text, s))
		if err != nil {
			return ""
		}
		p := strings.Trim(v.Path, "/")
		if p == "" || strings.HasSuffix(strings.TrimRight(u.Path, "/")+"/", "/"+p+"/") {
			return ""
		}
		if prefix == "" {
			prefix, at = "/"+p, m.val.pos()
		}
	}
	if prefix == "" {
		return ""
	}
	return i18n.T("request.prefix", "prefix", prefix, "at", where(at))
}

// serverURL troca as variáveis de um servidor pelos valores padrão.
func serverURL(text string, server node) string {
	vars, _ := server.get("variables")
	return bracesRE.ReplaceAllStringFunc(text, func(name string) string {
		if vars.val.doc != nil {
			if v, ok := vars.val.get(name[1 : len(name)-1]); ok {
				d, _ := v.val.get("default")
				s, _ := d.val.strOr()
				return s
			}
		}
		return "x"
	})
}

// ignoredHeaders não valem como parâmetros, segundo o OpenAPI: vêm de content e de security.
var ignoredHeaders = []string{"accept", "content-type", "authorization"}

// refused compara o pedido com o que o contrato exige.
func (t *translator) refused(o *Operation, r Request) string {
	c := &comparison{t: t}
	for _, p := range o.Params {
		if !p.Required {
			continue
		}
		switch {
		case p.In == "query" && !r.Query(p.Name):
			c.lack("query."+quoteName(p.Name), p.Pos)
		case p.In == "header" && !slices.ContainsFunc(ignoredHeaders, func(s string) bool { return strings.EqualFold(s, p.Name) }) && !r.Headers(p.Name):
			c.lack("headers."+quoteName(p.Name), p.Pos)
		}
	}
	if b, ok := o.from.op.node.get("requestBody"); ok {
		x, _ := t.deref(b.val)
		content, ok := x.get("content")
		if r.Kind == "" && ok {
			c.say(i18n.T("request.no_body", "at", where(o.from.op.node.at(b.key))))
		} else if ok && r.Body != nil {
			for _, m := range content.val.members() {
				kind := "body"
				switch typ, _, _ := strings.Cut(strings.ToLower(m.name), ";"); {
				case strings.TrimSpace(typ) == "application/x-www-form-urlencoded":
					kind = "form"
				case strings.HasPrefix(typ, "multipart/"):
					kind = "multipart"
				case !isJSON(typ) && !strings.Contains(typ, "*"):
					continue
				}
				if s, ok := m.val.get("schema"); ok && kind == r.Kind {
					c.names = kind != "body"
					c.value(s.val, r.Body, kind, 0)
					break
				}
			}
		}
	}
	return c.String()
}

type comparison struct {
	t       *translator
	names   bool // só os nomes: em um formulário, tudo é texto
	parts   int  // dentro de um allOf: um campo que falta aqui pode estar em outra parte
	missing []string
	at      Pos
	out     []string
}

func (c *comparison) say(s string) {
	if len(c.out) < 3 && !slices.Contains(c.out, s) {
		c.out = append(c.out, s)
	}
}

func (c *comparison) lack(path string, at Pos) {
	if len(c.missing) == 0 {
		c.at = at
	}
	if s := "`" + path + "`"; !slices.Contains(c.missing, s) {
		c.missing = append(c.missing, s)
	}
}

func (c *comparison) String() string {
	out := c.out
	if len(c.missing) > 0 {
		out = append([]string{i18n.T("request.missing", "names", list(firstOf(c.missing, 8)), "at", where(c.at))}, out...)
	}
	return strings.Join(out, "\n")
}

var sentTypes = map[string]string{"string": "string", "integer": "int", "number": "number", "boolean": "bool", "array": "list", "object": "object", "null": "null"}

// value compara só o que tem uma causa clara: campo obrigatório, tipo, enum e campo a mais. Com oneOf e anyOf, qual das
// alternativas a pessoa queria é um palpite.
func (c *comparison) value(n node, v Sent, path string, depth int) {
	if depth > 40 || n.kind() != '{' {
		return
	}
	if r, ok := n.get("$ref"); ok {
		s, _ := r.val.str()
		if to, _, bad := c.t.find(r.val, s); bad == nil {
			c.value(to, v, path, depth+1)
		}
		if n.doc.old() { // os vizinhos do $ref não valem
			return
		}
	}
	l, parts := n.get("allOf")
	if parts {
		c.parts++
		defer func() { c.parts-- }()
		for _, x := range l.val.items() {
			c.value(x, v, path, depth+1)
		}
	}
	got := v.Type()
	if got == "" {
		return
	}
	if m, ok := n.get("type"); ok && !c.names {
		var types, want []string
		if s, ok := m.val.str(); ok {
			types = []string{s}
		} else {
			for _, x := range m.val.items() {
				s, _ := x.str()
				types = append(types, s)
			}
		}
		if x, ok := n.get("nullable"); ok && x.val.kind() == 't' {
			types = append(types, "null")
		}
		for _, s := range types {
			want = append(want, "`"+sentTypes[s]+"`")
		}
		if len(types) > 0 && !slices.Contains(types, got) && !(got == "integer" && slices.Contains(types, "number")) {
			c.say(i18n.T("request.type", "path", path, "got", i18n.T("kind."+sentTypes[got]), "want", strings.Join(want, " | "), "at", where(n.at(m.key))))
			return
		}
	}
	if m, ok := n.get("enum"); ok && got == "string" && !c.names {
		var l []string
		found := false
		for _, x := range m.val.items() {
			s, isText := x.str()
			found = found || isText && s == v.Text()
			l = append(l, x.short())
		}
		if !found && len(l) > 0 {
			c.say(i18n.T("request.enum", "path", path, "values", strings.Join(firstOf(l, 8), ", "), "at", where(n.at(m.key))))
		}
	}
	if m, ok := n.get("items"); ok && got == "array" {
		for i, x := range v.Items() {
			if i == 20 {
				break
			}
			c.value(m.val, x, path+"["+strconv.Itoa(i)+"]", depth+1)
		}
	}
	if got != "object" {
		return
	}
	props := map[string]node{}
	var names []string
	if m, ok := n.get("properties"); ok {
		for _, f := range m.val.members() {
			props[f.name] = f.val
			names = append(names, f.name)
		}
	}
	var gone []string
	if m, ok := n.get("required"); ok && m.val.kind() == '[' {
		for _, x := range m.val.items() {
			name, _ := x.str()
			p, described := props[name]
			if _, sent := v.Field(name); !sent && !(described && c.t.flag(p, "readOnly")) {
				c.lack(path+"."+quoteName(name), x.pos())
				gone = append(gone, name)
			}
		}
	}
	closed, _ := n.get("additionalProperties")
	_, patterns := n.get("patternProperties")
	for _, name := range v.Names() {
		p, ok := props[name]
		if x, sent := v.Field(name); ok && sent {
			c.value(p, x, path+"."+quoteName(name), depth+1)
		} else if sent && !ok && !patterns {
			near := ""
			if c.parts == 0 {
				near = Nearest(name, gone)
			}
			if closed.val.doc != nil && closed.val.kind() == 'f' && near == "" {
				if near = Nearest(name, names); near == "" {
					c.say(i18n.T("request.extra", "path", path+"."+quoteName(name)))
				}
			}
			if near != "" {
				c.say(i18n.T("request.extra", "path", path+"."+quoteName(name)) + "; " + i18n.T("did_you_mean", "name", near))
			}
		}
	}
}
