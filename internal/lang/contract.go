package lang

import (
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/soyyo-lang/soyyo/internal/i18n"
)

// As operações de um contrato OpenAPI, que um teste chama como passos: api.createOrder { url: base }.

// Operation é um método em um caminho.
type Operation struct {
	ID        string // como o teste a chama: o operationId ou GET /orders/{id}
	Method    string // GET
	Path      string // /orders/{id}, como no contrato
	Pos       Pos
	Doc       string
	Params    []Parameter
	BodyType  string // o tipo do corpo, quando ele só aceita um tipo de JSON
	Responses []Response
	from      *source
}

// Parameter é um parâmetro do caminho, da query ou de um cabeçalho.
type Parameter struct {
	About
	In       string // path, query, header, cookie
	Required bool
	Style    string // como uma lista ou um objeto vai na query: form, deepObject, spaceDelimited...
	Joined   bool   // explode: false: os valores vão juntos, em um parâmetro só
	JSON     bool   // o valor vai como um texto JSON
	sample   string // um valor de exemplo, como se escreve no teste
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
	at, key          Pos // do nome e do método
	item, node       node
}

func (o operation) route() string { return o.method + " " + o.path }

// calls diz se name é esta operação, e onde ela se chama assim.
func (o operation) called(name string) (Pos, bool) {
	if name == o.route() {
		return o.key, true
	}
	return o.at, name != "" && name == o.id
}

// Dotted escreve um nome com pontos como no teste: api."GET /orders".
func Dotted(parts []string) string {
	var l []string
	for _, p := range parts {
		l = append(l, quoteName(p))
	}
	return strings.Join(l, ".")
}

func quoteName(n string) string {
	if identRE.MatchString(n) {
		return n
	}
	return strconv.Quote(n)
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
			o := operation{method: strings.ToUpper(m.name), path: p.name, at: item.at(m.key), key: item.at(m.key), item: item, node: m.val}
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

// elsewhere avisa do que um Swagger 2.0 descreve em outro arquivo: só o contrato em si é convertido.
func (t *translator) elsewhere(at Pos) {
	t.warn(at, "contract.elsewhere")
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
			if x.doc.api == "2.0" {
				t.elsewhere(at)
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
			p := Parameter{In: text("in"), Required: is("required", 't'), Style: text("style"), Joined: is("explode", 'f'), sample: sample(x)}
			if strings.HasSuffix(p.Style, "Delimited") && !is("explode", 't') { // só em form o padrão é explode: true
				p.Joined = true
			}
			if c, ok := x.get("content"); ok {
				p.JSON = slices.ContainsFunc(c.val.members(), func(m member) bool { return isJSON(m.name) })
			}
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
	ways, at := t.security(o) // uma chave na query não costuma estar em parameters
	for _, all := range ways {
		for _, s := range all {
			if s.kind == "query" && !slices.ContainsFunc(out, func(y Parameter) bool { return y.In == "query" && y.Name == s.name }) {
				out = append(out, Parameter{In: "query", About: About{Name: s.name, Pos: at, Shape: "string", Optional: true}})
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
func (t *translator) call(o operation, name string) *Operation {
	at, _ := o.called(name)
	out := &Operation{ID: name, Method: o.method, Path: o.path, Pos: at, Doc: o.doc(), Params: t.params(o), from: &source{o, t.read}}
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
		t.warn(o.at, "contract.no_responses", "name", name)
		return out
	}
	was := t.mode
	if t.marks(o.node.doc, "writeOnly") {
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
		if _, ok := x.get("schema"); ok && x.doc.api == "2.0" {
			t.elsewhere(s.Pos)
			out.Responses = append(out.Responses, s)
			continue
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
				y.Shape = t.define(sc.val, name+" "+s.Status)
				t.drain()
			}
			s.Media = append(s.Media, y)
		}
		out.Responses = append(out.Responses, s)
	}
	if len(bare) > 0 {
		t.warn(bareAt, "contract.no_body", "name", name, "status", strings.Join(bare, ", "))
	}
	return out
}

// marks diz se o contrato tem algum campo readOnly ou writeOnly. Sem nenhum, a forma é a mesma de api.Order.
func (t *translator) marks(doc *schemaDoc, rule string) bool {
	doc.mu.Lock()
	defer doc.mu.Unlock()
	yes, ok := doc.has[rule]
	if !ok {
		yes = map[string]*regexp.Regexp{"readOnly": readOnlyRE, "writeOnly": writeOnlyRE}[rule].Match(doc.src)
		if doc.has == nil {
			doc.has = map[string]bool{}
		}
		doc.has[rule] = yes
	}
	return yes
}

var (
	readOnlyRE  = regexp.MustCompile(`"readOnly"\s*:\s*true`)
	writeOnlyRE = regexp.MustCompile(`"writeOnly"\s*:\s*true`)
)

// writeOnly diz se um campo só vai no pedido, como uma senha.
func (t *translator) writeOnly(n node) bool { return t.flag(n, "writeOnly") }

func (t *translator) flag(n node, name string) bool {
	for range 10 {
		if m, ok := n.get(name); ok {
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
			if _, ok := o.called(id); ok {
				found = append(found, o)
			}
		}
		t.need = use{s.Parts[1], Dotted([]string{as, id})}
		switch {
		case len(found) == 0:
		case len(found) > 1:
			d := t.err(found[1].at, "contract.twice", "name", id, "line", found[0].at.Line, "example", Dotted([]string{as, found[0].route()}))
			t.blame(d, t.need)
		default:
			t.out.Ops = append(t.out.Ops, t.call(found[0], id))
		}
	})
	if all != nil {
		t.out.ops = all
	}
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

var slotRE = regexp.MustCompile(`\{[^{}/]*\}|(/):[A-Za-z_]\w*`)

// noOperation diz por que o contrato não tem a operação que o teste chama, e qual ele talvez queira.
func noOperation(u *Use, all []operation, given string, at Pos) *Diag {
	if len(all) == 0 {
		return NewDiag(at, "contract.no_paths", "path", u.Path)
	}
	fail := func(names []string) *Diag {
		var l []string
		for _, n := range firstOf(names, 20) {
			l = append(l, Dotted([]string{u.As, n}))
		}
		return NewDiag(at, "contract.no_operation", "path", u.Path, "name", given, "names", list(l))
	}
	mean := func(d *Diag, name string) *Diag {
		if name != "" {
			d.Fix, d.Hint = quoteName(name), i18n.T("did_you_mean", "name", Dotted([]string{u.As, name}))
		}
		return d
	}
	var ids, routes []string
	for _, o := range all {
		if o.id != "" {
			ids = append(ids, o.id)
		}
		routes = append(routes, o.route())
	}
	method, path, ok := strings.Cut(given, " ")
	if strings.HasPrefix(given, "/") {
		method, path, ok = "", given, true
	}
	if path = strings.TrimSpace(path); !ok || !strings.HasPrefix(path, "/") {
		if len(ids) == 0 {
			return NewDiag(at, "contract.no_names", "path", u.Path, "name", given, "example", Dotted([]string{u.As, routes[0]}))
		}
		return mean(fail(ids), Nearest(given, ids))
	}
	method = strings.ToUpper(method)
	// O caminho com outro nome entre chaves, com o valor já no lugar ou com o prefixo de servers, como /v1.
	plain := func(s string) string { return strings.TrimRight(slotRE.ReplaceAllString(s, "${1}{}"), "/") }
	same := func(fits func(operation) bool) (l []operation) {
		for _, o := range all {
			if fits(o) {
				l = append(l, o)
			}
		}
		return
	}
	near := same(func(o operation) bool { return plain(o.path) == plain(path) })
	if len(near) == 0 {
		near = same(func(o operation) bool {
			re := strings.ReplaceAll(regexp.QuoteMeta(plain(o.path)), `\{\}`, `[^/]+`)
			return regexp.MustCompile(`^` + re + `$`).MatchString(strings.TrimRight(path, "/"))
		})
	}
	prefix := ""
	if len(near) == 0 {
		near = same(func(o operation) bool { return o.path != "/" && strings.HasSuffix(plain(path), plain(o.path)) })
		slices.SortStableFunc(near, func(a, b operation) int { return len(b.path) - len(a.path) })
		if len(near) > 0 {
			long := near[0].path
			near = slices.DeleteFunc(near, func(o operation) bool { return o.path != long })
			prefix = strings.TrimSuffix(plain(path), plain(long))
		}
	}
	if len(near) == 0 {
		return mean(fail(routes), Nearest(method+" "+path, routes))
	}
	var methods, names []string
	for _, o := range near {
		if o.method == method {
			d := fail(nil)
			if mean(d, o.route()); prefix != "" {
				d.Hint += "; " + i18n.T("contract.hint.prefix", "prefix", prefix)
			}
			return d
		}
		methods, names = append(methods, o.method), append(names, o.route())
	}
	if method == "" {
		d := fail(names)
		if len(names) == 1 {
			mean(d, names[0])
		}
		return d
	}
	return NewDiag(at, "contract.no_method", "path", near[0].path, "method", method, "methods", strings.Join(methods, ", "), "example", Dotted([]string{u.As, names[0]}))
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
	name := Dotted(st.Action)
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
