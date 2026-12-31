package lang

import (
	"regexp"
	"slices"
	"strings"

	"github.com/soyyo-lang/soyyo/internal/i18n"
)

// As operações de um contrato OpenAPI, que um teste chama como passos: api.createOrder { url: base }.

// Operation é um método em um caminho.
type Operation struct {
	ID        string
	Method    string // GET
	Path      string // /orders/{id}, como no contrato
	Pos       Pos
	Doc       string
	Params    []Parameter
	BodyType  string // o tipo do corpo, quando ele só aceita um tipo de JSON
	Responses []Response
}

// Parameter é um parâmetro do caminho, da query ou de um cabeçalho.
type Parameter struct {
	About
	In       string // path, query, header, cookie
	Required bool
	Joined   bool // explode: false: uma lista vai separada por vírgulas
}

// Response é o que a operação promete para um status.
type Response struct {
	Pos    Pos
	Status string // 201, 2XX ou default
	Media  []Media
}

// Media é um corpo possível. Shape é o let da forma no módulo; "" se o contrato não a descreve.
type Media struct {
	Pos   Pos
	Type  string
	Shape string
}

// CallFields são os campos de um passo que chama uma operação, além dos que todo passo aceita.
var CallFields = []string{"url", "path", "query", "headers", "body", "form", "multipart", "auth", "follow", "tls", "insecure"}

var methods = []string{"get", "put", "post", "delete", "options", "head", "patch", "trace", "query"}

// operation é onde uma operação está no contrato.
type operation struct {
	id, method, path string
	at               Pos
	item, node       node
}

// operations percorre os caminhos do contrato. Um contrato grande tem mais de mil: fica guardado com o arquivo.
func (t *translator) operations(doc *schemaDoc) (out []operation) {
	doc.mu.Lock()
	l := doc.ops
	doc.mu.Unlock()
	if l != nil {
		return l
	}
	paths, ok := doc.root().get("paths")
	if !ok || !doc.whole {
		return nil
	}
	keep := true
	for _, p := range paths.val.members() {
		item := p.val
		if r, ok := item.get("$ref"); ok {
			s, _ := r.val.str()
			to, _, bad := t.find(r.val, s)
			if bad != nil {
				continue
			}
			item = to
			keep = keep && to.doc == doc // o outro arquivo pode mudar sozinho
		}
		for _, m := range item.members() {
			if !slices.Contains(methods, m.name) || m.val.kind() != '{' {
				continue
			}
			o := operation{method: strings.ToUpper(m.name), path: p.name, at: item.at(m.key), item: item, node: m.val}
			if id, ok := m.val.get("operationId"); ok {
				o.id, _ = id.val.str()
				o.at = id.val.pos()
			}
			out = append(out, o)
		}
	}
	if keep {
		doc.mu.Lock()
		doc.ops = out
		doc.mu.Unlock()
	}
	return out
}

func (o operation) doc() string {
	for _, k := range []string{"summary", "description"} {
		if m, ok := o.node.get(k); ok {
			if s, _ := m.val.str(); s != "" {
				return s
			}
		}
	}
	return ""
}

// deref segue o $ref de um parâmetro, de uma resposta ou de um corpo.
func (t *translator) deref(n node) (node, bool) {
	for range 10 {
		r, ok := n.get("$ref")
		if !ok {
			return n, true
		}
		s, _ := r.val.str()
		to, _, bad := t.find(r.val, s)
		if bad != nil {
			t.errs = append(t.errs, bad)
			return n, false
		}
		n = to
	}
	return n, false
}

func (t *translator) params(o operation) (out []Parameter) {
	for _, from := range []node{o.item, o.node} { // o que a operação diz vence o que vale para o caminho todo
		l, ok := from.get("parameters")
		if !ok {
			continue
		}
		for _, x := range l.val.items() {
			at := x.pos()
			x, ok := t.deref(x)
			if !ok {
				continue
			}
			text := func(k string) string {
				m, _ := x.get(k)
				s, _ := m.val.strOr()
				return s
			}
			is := func(k string, b byte) bool {
				m, ok := x.get(k)
				return ok && m.val.kind() == b
			}
			p := Parameter{In: text("in"), Required: is("required", 't'), Joined: is("explode", 'f')}
			p.About = About{Name: text("name"), Pos: at, Doc: text("description"), Shape: "any", Optional: !p.Required}
			if s, ok := x.get("schema"); ok {
				p.Shape = s.val.brief(false)
			}
			if p.Name == "" {
				continue
			}
			if i := slices.IndexFunc(out, func(y Parameter) bool { return y.In == p.In && y.Name == p.Name }); i >= 0 {
				out[i] = p
			} else {
				out = append(out, p)
			}
		}
	}
	return out
}

// InPath são os nomes entre chaves do caminho.
func (o *Operation) InPath() (out []string) {
	for _, m := range bracesRE.FindAllStringSubmatch(o.Path, -1) {
		out = append(out, m[1])
	}
	return
}

// Query são os nomes que o contrato declara para a query.
func (o *Operation) Query() (out []string) {
	for _, p := range o.Params {
		if p.In == "query" {
			out = append(out, p.Name)
		}
	}
	return
}

var (
	bracesRE = regexp.MustCompile(`\{([^{}/]+)\}`)
	colonRE  = regexp.MustCompile(`/:([A-Za-z_]\w*)`)
)

func isJSON(media string) bool {
	m, _, _ := strings.Cut(strings.ToLower(media), ";")
	m = strings.TrimSpace(m)
	return m == "application/json" || strings.HasSuffix(m, "+json")
}

// call traduz uma operação que o teste chama.
func (t *translator) call(o operation) *Operation {
	out := &Operation{ID: o.id, Method: o.method, Path: o.path, Pos: o.at, Doc: o.doc(), Params: t.params(o)}
	declared := out.InPath()
	for _, p := range out.Params {
		if p.In == "path" {
			declared = slices.DeleteFunc(declared, func(n string) bool { return n == p.Name })
		}
	}
	if m := colonRE.FindStringSubmatch(o.path); m != nil {
		t.warn(o.at, "contract.colon", "path", o.path, "name", m[1])
	}
	if len(declared) > 0 {
		t.warn(o.at, "contract.undeclared", "name", declared[0], "path", o.path)
	}
	if b, ok := o.node.get("requestBody"); ok {
		if x, ok := t.deref(b.val); ok {
			var json []string
			c, _ := x.get("content")
			if c.val.doc != nil {
				for _, m := range c.val.members() {
					if isJSON(m.name) {
						json = append(json, m.name)
					}
				}
			}
			if len(json) == 1 {
				out.BodyType = json[0]
			}
		}
	}
	rs, _ := o.node.get("responses")
	if rs.val.doc == nil {
		t.warn(o.at, "contract.no_responses", "name", o.id)
		return out
	}
	was := t.mode
	if t.hides(o.node.doc) {
		t.mode = "response"
	}
	defer func() { t.mode = was }()
	var bare []string
	var bareAt Pos
	for _, r := range rs.val.members() {
		if strings.HasPrefix(r.name, "x-") {
			continue
		}
		x, ok := t.deref(r.val)
		if !ok {
			continue
		}
		s := Response{Pos: rs.val.at(r.key), Status: strings.ToUpper(r.name)}
		if s.Status == "DEFAULT" {
			s.Status = "default"
		}
		c, ok := x.get("content")
		if !ok || c.val.kind() != '{' || len(c.val.members()) == 0 {
			if strings.HasPrefix(s.Status, "2") && s.Status != "204" && o.method != "HEAD" {
				if bare = append(bare, s.Status); len(bare) == 1 {
					bareAt = s.Pos
				}
			}
			out.Responses = append(out.Responses, s)
			continue
		}
		for _, m := range c.val.members() {
			y := Media{Pos: c.val.at(m.key), Type: m.name}
			if sc, ok := m.val.get("schema"); ok && (isJSON(m.name) || strings.Contains(m.name, "*")) {
				y.Shape = t.define(sc.val, o.id+" "+s.Status)
				t.drain()
			}
			s.Media = append(s.Media, y)
		}
		out.Responses = append(out.Responses, s)
	}
	if len(bare) > 0 {
		t.warn(bareAt, "contract.no_body", "name", o.id, "status", strings.Join(bare, ", "))
	}
	return out
}

// hides diz se o contrato tem algum campo que não pode vir na resposta. Sem nenhum, a forma é a mesma de api.Order.
func (t *translator) hides(doc *schemaDoc) bool {
	return strings.Contains(string(doc.src), `"writeOnly":true`) || writeOnlyRE.Match(doc.src)
}

var writeOnlyRE = regexp.MustCompile(`"writeOnly"\s*:\s*true`)

// writeOnly diz se um campo só vai no pedido, como uma senha.
func (t *translator) writeOnly(n node) bool {
	for range 10 {
		if m, ok := n.get("writeOnly"); ok {
			return m.val.kind() == 't'
		}
		r, ok := n.get("$ref")
		if !ok {
			return false
		}
		s, _ := r.val.str()
		to, _, bad := t.find(r.val, s)
		if bad != nil {
			return false
		}
		n = to
	}
	return false
}

// calls traduz as operações que o arquivo f chama no módulo as.
func (t *translator) calls(f *File, as string, doc *schemaDoc) {
	if !doc.whole {
		return
	}
	var all []operation
	defs, _ := f.usesOf(as)
	for n := range defs {
		if !slices.Contains(t.out.Members, n) { // pode ser uma operação usada como valor: o erro diz isso
			all = t.operations(doc)
			break
		}
	}
	seen := map[string]bool{}
	f.visit(func(Expr) bool { return true }, func(s *Step) {
		if len(s.Action) != 2 || s.Action[0] != as || seen[s.Action[1]] {
			return
		}
		id := s.Action[1]
		seen[id] = true
		if all == nil {
			all = t.operations(doc)
		}
		var found []operation
		for _, o := range all {
			if o.id == id {
				found = append(found, o)
			}
		}
		t.need = use{s.Parts[1], as + "." + id}
		switch {
		case len(found) == 0:
		case doc.api == "2.0":
			t.err(s.Parts[1], "contract.swagger", "name", id)
		case len(found) > 1:
			d := t.err(found[1].at, "contract.twice", "name", id, "line", found[0].at.Line)
			t.blame(d, t.need)
		default:
			t.out.Ops = append(t.out.Ops, t.call(found[0]))
		}
	})
	t.out.ops = all
}

// Op acha uma operação que o teste chama.
func (f *File) Op(name string) *Operation {
	for _, o := range f.Ops {
		if o.ID == name {
			return o
		}
	}
	return nil
}

// OpNames são as operações que dá para chamar pelo nome.
func (f *File) OpNames() (out []string) {
	for _, o := range f.ops {
		if identRE.MatchString(o.id) {
			out = append(out, o.id)
		}
	}
	return
}

// Called acha a operação de um passo, como api.createOrder. nil se o passo não é de um contrato.
func Called(f *File, action []string) *Operation {
	if len(action) != 2 {
		return nil
	}
	for _, u := range f.Uses {
		if u.As == action[0] && u.Mod != nil && u.Mod.Contract() {
			return u.Mod.Op(action[1])
		}
	}
	return nil
}

// operation confere um passo que chama uma operação.
func (c *checker) operation(st *Step, o *Operation) {
	name := strings.Join(st.Action, ".")
	if FindField(st.Fields, "url") == nil && !slices.ContainsFunc(st.Fields, func(f *Field) bool { return f.Path[0] == "url" }) {
		c.err(st.Pos, "contract.no_url", "name", name)
	}
	in := o.InPath()
	given := map[string]bool{}
	known := true
	for _, f := range st.Fields {
		check := func(n string, at Pos, allowed []string, code string) {
			if slices.Contains(allowed, n) {
				return
			}
			if len(allowed) == 0 {
				c.err(at, "contract.no_params", "name", name, "in", code, "param", n)
				return
			}
			known = known && code != "path" // já se sabe o que falta: o nome certo
			c.err(at, "contract.unknown_param", "name", name, "in", code, "param", n, "params", list(allowed)).Closest(n, allowed)
		}
		each := func(allowed []string, code string, got func(string)) {
			if len(f.Path) > 1 { // path.id: 7
				check(f.Path[1], f.Parts[1], allowed, code)
				got(f.Path[1])
				return
			}
			obj, ok := f.Val.(*Object)
			if !ok {
				if known = false; literalKind(f.Val) != "" {
					c.err(f.Pos, "field.type", "field", code, "want", i18n.T("kind.object"), "type", i18n.T("kind."+literalKind(f.Val)), "example", code+`: { "name": "value" }`)
				}
				return
			}
			for _, y := range obj.Fields {
				check(y.Path[0], y.Pos, allowed, code)
				got(y.Path[0])
			}
		}
		switch f.Path[0] {
		case "path":
			each(in, "path", func(n string) { given[n] = true })
		case "query":
			was := known
			each(o.Query(), "query", func(string) {})
			known = was
		}
	}
	if !known {
		return
	}
	for _, n := range in {
		if !given[n] {
			c.err(st.Pos, "contract.no_path", "name", name, "param", n, "path", o.Path)
			return
		}
	}
}
