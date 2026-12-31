package lang

import (
	"cmp"
	"math"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/soyyo-lang/soyyo/internal/i18n"
)

// Um JSON Schema importado com use vira um módulo: cada definição usada é um let com a forma equivalente, e a raiz tem o
// nome do módulo. Assim, o verificador, fake e as mensagens não precisam saber que ela veio de um esquema.

// IsSchema diz se um caminho de use é de um esquema, e não de um arquivo Soyyo.
func IsSchema(path string) bool {
	switch strings.ToLower(filepath.Ext(path)) {
	case ".json", ".yaml", ".yml":
		return true
	}
	return false
}

// schema traduz o que o arquivo f usa do módulo u.
func (f *File) schema(u *Use, up string, read func(string) ([]byte, error)) (*File, error) {
	if u.AsPos.Line == 0 && !identRE.MatchString(u.As) {
		return nil, NewDiag(u.Pos, "schema.needs_as", "path", u.Path, "name", strings.Trim(notIdentRE.ReplaceAllString(u.As, "_"), "_"))
	}
	src, err := read(up)
	if err != nil {
		return nil, err
	}
	doc, bad := openSchema(up, src, "")
	if bad != nil {
		return nil, bad
	}
	t := &translator{read: read, names: map[string]string{}, taken: map[string]bool{}, unsure: map[string]*unsure{}, weak: map[string]bool{}}
	t.out = &File{Path: up, Name: u.As, Root: u.As, doc: doc, nodes: map[Pos]schemaField{}}
	root := doc.root()
	if d := t.sniff(u, root); d != nil {
		return nil, d
	}
	defs := definitions(root)
	for _, m := range defs {
		t.out.Members = append(t.out.Members, m.name)
	}
	if doc.whole {
		t.out.Root = ""
	} else if slices.Contains(t.out.Members, u.As) {
		t.out.Root = u.As + "#"
	}
	t.forms(f, u, doc)
	uses, whole := f.usesOf(u.As)
	for _, m := range defs { // antes da raiz, para ficarem com o próprio nome
		if at, ok := uses[m.name]; ok {
			t.need = use{at, u.As + "." + m.name}
			t.define(m.val, m.name)
			t.drain()
		}
	}
	if whole != nil && !doc.whole {
		t.need = use{*whole, u.As}
		if len(t.sorts(root)) == 0 && len(root.members()) > 0 {
			t.warn(root.pos(), "schema.root_open", "name", u.As)
		}
		t.define(root, t.out.Root)
		t.drain()
	}
	t.calls(f, u.As, doc)
	t.finish()
	byPlace := func(a, b *Diag) int {
		return cmp.Or(strings.Compare(a.File, b.File), a.Line-b.Line, a.Col-b.Col)
	}
	slices.SortStableFunc(t.out.Warnings, byPlace)
	slices.SortStableFunc(t.errs, byPlace)
	if len(t.errs) > 0 {
		return nil, t.errs
	}
	return t.out, nil
}

// Leftovers avisa das definições com erro que o arquivo não usa: não atrapalham este teste, mas vão atrapalhar o próximo.
// Lê o esquema inteiro, então só serve para soyyo check, e não para o editor.
func (f *File) Leftovers(read func(string) ([]byte, error)) (out []Problem) {
	for _, u := range f.Uses {
		if u.Mod == nil || u.Mod.doc == nil {
			continue
		}
		t := &translator{read: read, names: map[string]string{}, taken: map[string]bool{}, unsure: map[string]*unsure{}, weak: map[string]bool{}}
		t.out = &File{Path: u.Mod.Path, Name: u.As, Root: u.Mod.Root, nodes: map[Pos]schemaField{}}
		root := u.Mod.doc.root()
		bad := map[string]bool{}
		var first *Diag
		for _, m := range definitions(root) {
			before := len(t.errs)
			t.define(m.val, m.name)
			t.drain()
			if len(t.errs) > before {
				bad[m.name] = true
				if first == nil {
					first = t.errs[before]
				}
			}
		}
		if first == nil {
			continue
		}
		d := NewDiag(first.Pos, "schema.unused_broken", "count", i18n.N("definitions", len(bad)), "why", first.Msg)
		out = append(out, Problem{d, "warning"})
	}
	return
}

var (
	identRE    = regexp.MustCompile(`^[\p{L}_][\p{L}\p{N}_]*$`)
	notIdentRE = regexp.MustCompile(`[^\p{L}\p{N}_]+`)
)

func definitions(root node) (out []member) {
	seen := map[string]bool{}
	places := []string{"$defs", "definitions"}
	if root.doc.whole {
		c, _ := root.get("components")
		if c.val.doc == nil {
			return nil
		}
		root, places = c.val, []string{"schemas"}
	}
	for _, k := range places {
		if m, ok := root.get(k); ok {
			for _, d := range m.val.members() {
				if !seen[d.name] {
					seen[d.name] = true
					out = append(out, d)
				}
			}
		}
	}
	return
}

// sniff recusa o que não é um esquema: { "nome": "Ana" } seria um que aceita qualquer coisa, e o teste passaria sempre.
func (t *translator) sniff(u *Use, root node) *Diag {
	no := func(code string) *Diag { return NewDiag(u.Pos, code, "path", u.Path, "name", u.As) }
	if root.kind() != '{' {
		if s := string(root.raw()); s == "true" || s == "false" {
			return no("schema.anything")
		}
		return no("schema.not_a_schema")
	}
	ms := root.members()
	if len(ms) == 0 {
		return no("schema.anything")
	}
	has := map[string]node{}
	for _, m := range ms {
		has[m.name] = m.val
	}
	if root.doc.whole {
		return nil
	}
	if _, ok := has["asyncapi"]; ok {
		return NewDiag(u.Pos, "schema.contract", "path", u.Path, "kind", "AsyncAPI")
	}
	if s, ok := has["$schema"]; ok && s.kind() == '"' {
		return nil
	}
	if v, ok := has["type"]; ok {
		if s, ok := v.str(); ok {
			_, fields := has["fields"]
			_, symbols := has["symbols"]
			if s == "record" && fields || s == "enum" && symbols {
				return NewDiag(u.Pos, "schema.contract", "path", u.Path, "kind", "Avro")
			}
			if slices.Contains(schemaTypes, s) {
				return nil
			}
		} else if v.kind() == '[' {
			return nil
		}
	}
	for k, want := range map[string]byte{"properties": '{', "$defs": '{', "definitions": '{', "$ref": '"', "enum": '[', "allOf": '[', "anyOf": '[', "oneOf": '[', "required": '[', "items": '{', "additionalProperties": 0, "patternProperties": '{', "const": 0, "not": '{', "if": '{', "pattern": '"', "format": '"'} {
		if v, ok := has[k]; ok && (want == 0 || v.kind() == want) {
			return nil
		}
	}
	for _, k := range slices.Concat(numRules, strRules, listRules, objRules) {
		if v, ok := has[k]; ok {
			if _, isNum := v.num(); isNum {
				return nil
			}
		}
	}
	return no("schema.not_a_schema")
}

// ---- tradução ----

type use struct {
	at   Pos
	name string // pedido.Item
}

// unsure são os lugares de uma regra que não vai ser conferida.
type unsure struct {
	at Pos
	n  int
}

type job struct {
	n    node
	v    *VarDecl
	need use
	mode string
}

type translator struct {
	read      func(string) ([]byte, error)
	out       *File
	need      use
	field     string            // o campo que está sendo traduzido, para as mensagens
	now       string            // a definição que está sendo traduzida
	names     map[string]string // onde está o esquema: o nome do let
	taken     map[string]bool
	queue     []job
	errs      Diags
	unsure    map[string]*unsure
	order     []string
	weak      map[string]bool // definições em que alguma regra ficou de fora
	guards    []*guard
	mode      string // "response": os campos writeOnly não podem vir
	vague     int    // definições de um contrato sem nenhum campo obrigatório, e a primeira
	vagueAt   Pos
	vagueName string
	first     *node  // a raiz do contrato que soyyo list mostra
	assume    string // o tipo que o esquema em volta já exige, e que vale para allOf, if e not
}

// guard é uma regra que inverte ou conta: not, if, oneOf. Se o que está dentro aceita mais do que devia, por ter uma regra que
// não conferimos, ela recusaria um valor válido. Então deixa de valer, com aviso.
type guard struct {
	in, rule string
	parts    []Expr
	first    int // os guards de dentro são guards[first:i]
	weak     bool
	at       Pos
	drop     func()
	dropped  bool
}

// guarded traduz com fn e anota o guard de rule, que build cria a partir do que fn devolveu.
func (t *translator) guarded(rule string, at Pos, fn func() []Expr, build func(parts []Expr) (e Expr, drop func())) Expr {
	first, was := len(t.guards), t.weak[t.now]
	t.weak[t.now] = false
	parts := fn()
	g := &guard{in: t.now, rule: rule, parts: parts, first: first, weak: t.weak[t.now], at: at}
	t.weak[t.now] = was || t.weak[t.now]
	var e Expr
	e, g.drop = build(parts)
	t.guards = append(t.guards, g)
	return e
}

func (t *translator) err(p Pos, code string, kv ...any) *Diag {
	d := NewDiag(p, code, kv...)
	t.errs = append(t.errs, d)
	return d
}

func (t *translator) warn(p Pos, code string, kv ...any) *Diag {
	d := NewDiag(p, code, kv...)
	for _, x := range t.out.Warnings {
		if x.Pos == p && x.Code == code {
			return x
		}
	}
	t.out.Warnings = append(t.out.Warnings, d)
	return d
}

// skip anota uma regra que não vira forma. Nada fica sem conferir em silêncio.
func (t *translator) skip(p Pos, rule string) {
	x := t.unsure[rule]
	if x == nil {
		x = &unsure{at: p}
		t.unsure[rule] = x
		t.order = append(t.order, rule)
	}
	x.n++
	t.weak[t.now] = true
}

// define dá um nome a um esquema e o põe na fila.
func (t *translator) define(n node, name string) string {
	key := n.doc.path + "#" + strconv.Itoa(n.from) + t.mode
	if have := t.names[key]; have != "" {
		return have
	}
	for i := 2; t.taken[name]; i++ {
		name = strings.TrimRight(name, "#0123456789") + "#" + strconv.Itoa(i)
	}
	t.names[key], t.taken[name] = name, true
	v := &VarDecl{Pos: n.pos(), Name: name}
	t.out.Vars = append(t.out.Vars, v)
	t.queue = append(t.queue, job{n, v, t.need, t.mode})
	return name
}

func (t *translator) drain() {
	mode := t.mode
	defer func() { t.mode = mode }()
	for len(t.queue) > 0 {
		j := t.queue[0]
		t.queue, t.need, t.now, t.mode = t.queue[1:], j.need, j.v.Name, j.mode
		before := len(t.errs)
		j.v.Val = t.shape(j.n)
		t.open(j.n)
		for _, d := range t.errs[before:] {
			t.blame(d, j.need)
		}
	}
}

// blame diz de onde veio o pedido: quem lê o erro está no teste, e não no esquema.
func (t *translator) blame(d *Diag, need use) {
	at := need.at.File + ":" + strconv.Itoa(need.at.Line)
	d.Hint = strings.TrimPrefix(d.Hint+"\n"+i18n.T("schema.used_at", "at", filepath.ToSlash(at), "name", need.name), "\n")
}

// open avisa sobre um objeto sem nenhum campo obrigatório: {} passaria.
func (t *translator) open(n node) {
	props, ok := n.get("properties")
	if !ok || len(props.val.members()) == 0 {
		return
	}
	for _, k := range []string{"required", "minProperties", "allOf", "anyOf", "oneOf", "$ref", "if", "dependentRequired"} {
		if _, ok := n.get(k); ok {
			return
		}
	}
	if n.doc.api != "" { // um contrato vago teria centenas de avisos
		if t.vague++; t.vague == 1 {
			t.vagueAt, t.vagueName = n.at(props.key), t.now
		}
		return
	}
	t.warn(n.at(props.key), "schema.nothing_required", "name", t.now)
}

func (t *translator) finish() {
	// Uma regra que deixa de valer enfraquece a definição, e isso pode derrubar outras, em quem a cita.
	for again := true; again; {
		again = false
		for _, v := range t.out.Vars {
			if !t.weak[v.Name] && v.Val != nil && t.cites(v.Val) {
				t.weak[v.Name], again = true, true
			}
		}
		for i, g := range t.guards {
			if g.dropped {
				continue
			}
			weak := g.weak || slices.ContainsFunc(g.parts, t.cites) || slices.ContainsFunc(t.guards[g.first:i], func(x *guard) bool { return x.dropped })
			if weak {
				g.dropped, again = true, true
				g.drop()
				t.now = g.in
				t.skip(g.at, g.rule)
			}
		}
	}
	for _, k := range t.order {
		x := t.unsure[k]
		if k == "oneOf" { // confere que alguma vale
			t.warn(x.at, "schema.one_of", "count", i18n.N("places", x.n))
			continue
		}
		t.warn(x.at, "schema.unchecked", "rule", k, "count", i18n.N("places", x.n))
	}
	if t.vague == 1 {
		t.warn(t.vagueAt, "schema.nothing_required", "name", t.vagueName)
	} else if t.vague > 1 {
		t.warn(t.vagueAt, "schema.vague", "count", i18n.N("definitions", t.vague), "name", t.vagueName)
	}
	if len(t.errs) > 0 {
		return
	}
	for _, g := range Groups(t.out.Vars, func(string) bool { return false }) {
		if g.Recursive {
			c := &checker{schema: true}
			c.recursion(g)
			for _, p := range c.out {
				t.blame(p.Diag, t.need)
				t.errs = append(t.errs, p.Diag)
			}
		}
	}
}

// cites diz se uma forma usa uma definição enfraquecida.
func (t *translator) cites(e Expr) (weak bool) {
	cites(e, cite{}, func(c cite) { weak = weak || t.weak[c.id.Name] })
	return
}

var schemaTypes = []string{"object", "array", "string", "integer", "number", "boolean", "null"}

var (
	numRules  = []string{"minimum", "maximum", "exclusiveMinimum", "exclusiveMaximum", "multipleOf"}
	strRules  = []string{"minLength", "maxLength", "pattern", "format"}
	listRules = []string{"items", "prefixItems", "additionalItems", "contains", "minItems", "maxItems", "uniqueItems"}
	objRules  = []string{"properties", "required", "additionalProperties", "minProperties", "maxProperties", "patternProperties", "propertyNames"}
	// Ainda sem forma equivalente.
	laterRules = []string{"unevaluatedProperties", "unevaluatedItems", "$dynamicRef", "$recursiveRef", "extends", "disallow", "divisibleBy"}
	otherRules = []string{"type", "enum", "const", "allOf", "anyOf", "oneOf", "not", "if", "then", "else", "dependentRequired", "dependentSchemas", "dependencies", "minContains", "maxContains", "$ref", "$defs", "definitions", "$id", "id", "$schema", "$anchor", "$dynamicAnchor", "$recursiveAnchor",
		"$vocabulary", "$comment", "title", "description", "default", "examples", "example", "deprecated", "readOnly", "writeOnly", "contentEncoding", "contentMediaType", "contentSchema", "nullable", "discriminator", "xml", "externalDocs"}
	allRules = slices.Concat(numRules, strRules, listRules, objRules, laterRules, otherRules)
)

// newRules não existem antes do OpenAPI 3.1.
var newRules = []string{"const", "if", "contains", "prefixItems", "propertyNames", "dependentRequired", "dependentSchemas"}

var formats = map[string]string{"uuid": "uuid", "email": "email", "date": "date", "date-time": "datetime", "uri": "uri"}

// Formatos que só dizem como guardar o valor, ou que o tipo já garante.
var looseFormats = []string{"int32", "int64", "float", "double", "password", "byte", "binary"}

// sorts são as palavras de um esquema que conferem algo.
func (t *translator) sorts(n node) (out []string) {
	for _, m := range n.members() {
		if slices.Contains([]string{"type", "enum", "const", "allOf", "anyOf", "oneOf", "not", "$ref", "if", "dependentRequired", "dependentSchemas", "dependencies"}, m.name) || m.name == "nullable" && n.doc.old() ||
			slices.Contains(numRules, m.name) || slices.Contains(strRules, m.name) || slices.Contains(listRules, m.name) || slices.Contains(objRules, m.name) || slices.Contains(laterRules, m.name) {
			out = append(out, m.name)
		}
	}
	return
}

func typ(p Pos, name string) Expr           { return &Ident{Pos: p, Name: name, Type: true} }
func lit(p Pos, v any) Expr                 { return &Lit{Pos: p, V: v} }
func not(p Pos, x Expr) *Unary              { return &Unary{Pos: p, Op: "!", X: x} }
func never(p Pos) Expr                      { return not(p, typ(p, "any")) }
func rule(p Pos, op string, v Expr) Expr    { return &Unary{Pos: p, Op: op, X: v} }
func call(p Pos, fn string, a ...Expr) Expr { return &Call{Pos: p, Fn: fn, Args: a} }

func join(p Pos, op string, l []Expr) Expr {
	var e Expr
	for i, x := range l {
		if i == 0 {
			e = x
		} else {
			e = &Binary{Pos: p, Op: op, L: e, R: x}
		}
	}
	return e
}

// shape traduz um esquema.
func (t *translator) shape(n node) Expr {
	assume := t.assume
	t.assume = ""
	defer func() { t.assume = assume }()
	return t.same(n)
}

// same traduz um esquema sobre o mesmo valor do que está em volta, como os de allOf.
func (t *translator) same(n node) Expr {
	e := t.plainly(n)
	if n.kind() != '{' || !n.doc.old() {
		return e
	}
	if _, ref := n.get("$ref"); ref {
		return e
	}
	for _, k := range []string{"nullable", "x-nullable"} {
		if m, ok := n.get(k); ok && m.val.kind() == 't' {
			return &Binary{Pos: n.at(m.key), Op: "|", L: e, R: lit(n.at(m.key), nil)}
		}
	}
	return e
}

func (t *translator) plainly(n node) Expr {
	p := n.pos()
	switch n.kind() {
	case 't':
		return typ(p, "any")
	case 'f':
		return never(p)
	case '{':
	default:
		t.err(p, "schema.value", "rule", cmp.Or(t.field, t.now), "got", n.short(), "want", i18n.T("schema.want.schema"))
		return typ(p, "any")
	}
	n = n.within()
	has := map[string]member{}
	for _, m := range n.members() {
		has[m.name] = m
		if c := m.val.kind(); m.name == "required" && (c == 't' || c == 'f') { // confere já: em um campo de texto, a regra nem seria lida
			d := t.err(n.at(m.key), "schema.value", "got", m.val.short(), "rule", "required", "want", i18n.T("schema.want.names"))
			d.Hint = i18n.T("schema.hint.required")
			delete(has, "required")
		}
		if slices.Contains(laterRules, m.name) && !harmless(m) {
			t.skip(n.at(m.key), m.name)
		}
		if m.name == "nullable" && !n.doc.old() && m.val.kind() == 't' {
			t.warn(n.at(m.key), "schema.nullable")
		}
		if n.doc.old() && slices.Contains(newRules, m.name) {
			t.skip(n.at(m.key), m.name)
		}
		if !slices.Contains(allRules, m.name) && !strings.HasPrefix(m.name, "x-") {
			if near := Nearest(m.name, allRules); near != "" && !strings.HasPrefix(near, "$") && len(m.name) > 3 {
				d := t.warn(n.at(m.key), "schema.typo", "rule", m.name)
				d.Hint = i18n.T("did_you_mean", "name", near)
			}
		}
	}
	if m, ok := has["$ref"]; ok {
		r := t.ref(m)
		if n.doc.draft > 7 {
			delete(has, "$ref")
			if rest := t.rules(n, has); rest != nil {
				return &Binary{Pos: p, Op: "&", L: r, R: rest}
			}
			return r
		}
		for _, k := range t.sorts(n) {
			if k != "$ref" {
				t.warn(n.at(has[k].key), "schema.ref_alone", "rule", k)
				break
			}
		}
		return r
	}
	if e := t.rules(n, has); e != nil {
		return e
	}
	return typ(p, "any")
}

// harmless diz se a regra não confere nada, como unevaluatedProperties: true.
func harmless(m member) bool {
	s := string(m.val.raw())
	return s == "true" || s == "{}"
}

// rules traduz as regras de um esquema, sem o $ref. nil quando não há nenhuma.
func (t *translator) rules(n node, has map[string]member) Expr {
	p := n.pos()
	var parts []Expr
	in := func(rules []string) bool {
		return slices.ContainsFunc(rules, func(k string) bool { _, ok := has[k]; return ok })
	}
	build := map[string]func() Expr{
		"number":  func() Expr { return t.number(n, has, "number") },
		"integer": func() Expr { return t.number(n, has, "int") },
		"string":  func() Expr { return t.text(n, has) },
		"array":   func() Expr { return t.list(n, has) },
		"object":  func() Expr { return t.object(n, has) },
		"boolean": func() Expr { return typ(p, "bool") },
		"null":    func() Expr { return lit(p, nil) },
	}
	types, typed := t.types(has)
	assume := t.assume
	defer func() { t.assume = assume }()
	values, kinds := t.values(n, has)
	switch {
	case typed:
		// "new" | "paid" já diz que é um texto.
		if values != nil && !in(slices.Concat(numRules, strRules, listRules, objRules)) && !slices.ContainsFunc(kinds, func(k string) bool {
			return !slices.Contains(types, k) && !(k == "integer" && slices.Contains(types, "number"))
		}) {
			break
		}
		var alts []Expr
		for _, k := range types {
			if k == "integer" && slices.Contains(types, "number") {
				continue
			}
			alts = append(alts, build[k]())
		}
		if len(alts) > 0 {
			parts = append(parts, join(p, "|", alts))
		}
	case t.assume != "": // o tipo já foi exigido em volta
		for k, rules := range map[string][]string{"number": numRules, "string": strRules, "array": listRules, "object": objRules} {
			if k == t.assume && in(rules) {
				parts = append(parts, build[k]())
			}
		}
	default: // cada regra só vale para o seu tipo: minLength aceita um número
		for _, g := range []struct {
			rules      []string
			kind, base string
		}{{numRules, "number", "number"}, {strRules, "string", "string"}, {listRules, "array", "list"}, {objRules, "object", "object"}} {
			if !in(g.rules) {
				continue
			}
			before := len(t.errs)
			if e := build[g.kind](); len(t.errs) > before || !t.plain(e, g.base) {
				parts = append(parts, &Binary{Pos: p, Op: "|", L: e, R: not(p, typ(p, g.base))})
			}
		}
	}
	if typed {
		t.assume = ""
		if len(types) == 1 && slices.Contains([]string{"integer", "number", "string", "array", "object"}, types[0]) {
			t.assume = strings.Replace(types[0], "integer", "number", 1)
		}
	}
	if values != nil {
		parts = append(parts, values)
	}
	for _, k := range []string{"allOf", "anyOf", "oneOf"} {
		m, ok := has[k]
		if !ok {
			continue
		}
		at := n.at(m.key)
		if m.val.kind() != '[' || len(m.val.items()) == 0 {
			t.err(at, "schema.value", "got", m.val.short(), "rule", k, "want", i18n.T("schema.want.schemas"))
			continue
		}
		if d, ok := has["discriminator"]; ok && k != "allOf" && n.doc.api != "" {
			if e := t.choice(n, d, m.val.items()); e != nil {
				parts = append(parts, e)
				continue
			}
		}
		each := func() (l []Expr) {
			for _, x := range m.val.items() {
				l = append(l, t.same(x))
			}
			return
		}
		switch {
		case k == "allOf":
			parts = append(parts, each()...)
		case k == "oneOf" && len(m.val.items()) > 1 && !t.apart(m.val.items()):
			parts = append(parts, t.guarded("oneOf", at, each, func(l []Expr) (Expr, func()) {
				r := &Rule{Pos: at, Kind: "one", Args: l}
				return r, func() { r.Kind = "either" }
			}))
		default:
			parts = append(parts, join(at, "|", each()))
		}
	}
	if m, ok := has["not"]; ok {
		at := n.at(m.key)
		parts = append(parts, t.guarded("not", at, func() []Expr { return []Expr{t.same(m.val)} }, func(l []Expr) (Expr, func()) {
			e := not(at, l[0])
			if id, ok := l[0].(*Ident); isLit(l[0]) || ok && !id.Type { // & any: em not: { const: true }, ! trocaria true por false
				e.X = &Binary{Pos: at, Op: "&", L: l[0], R: typ(at, "any")}
			}
			return e, func() { e.X = never(at) }
		}))
	}
	when := func(rule string, at Pos, l func() []Expr) {
		parts = append(parts, t.guarded(rule, at, func() []Expr { return l() }, func(l []Expr) (Expr, func()) {
			r := &Rule{Pos: at, Kind: "if", Args: l}
			return r, func() { r.Kind = "any" }
		}))
	}
	if m, ok := has["if"]; ok && n.doc.draft >= 7 {
		yes, hasThen := has["then"]
		no, hasElse := has["else"]
		if hasThen || hasElse {
			when("if", n.at(m.key), func() []Expr {
				l := []Expr{t.same(m.val), typ(p, "any"), typ(p, "any")}
				if hasThen {
					l[1] = t.same(yes.val)
				}
				if hasElse {
					l[2] = t.same(no.val)
				}
				return l
			})
		}
	}
	for _, k := range []string{"dependentRequired", "dependentSchemas", "dependencies"} {
		m, ok := has[k]
		if !ok {
			continue
		}
		if k == "dependencies" && n.doc.draft > 7 { // nesta versão, virou dependentRequired e dependentSchemas
			t.skip(n.at(m.key), k)
			continue
		}
		if m.val.kind() != '{' {
			t.err(n.at(m.key), "schema.value", "got", m.val.short(), "rule", k, "want", i18n.T("kind.object"))
			continue
		}
		for _, d := range m.val.members() {
			at := n.at(d.key)
			when(k, at, func() []Expr {
				var then Expr
				if d.val.kind() == '[' {
					o := &Object{Pos: at}
					for _, x := range d.val.items() {
						if s, ok := x.str(); ok {
							o.Fields = append(o.Fields, &Field{Pos: x.pos(), Path: []string{s}, Parts: []Pos{x.pos()}, Val: typ(x.pos(), "any")})
						} else {
							t.err(x.pos(), "schema.value", "got", x.short(), "rule", k, "want", i18n.T("schema.want.names"))
						}
					}
					then = o
				} else {
					then = t.same(d.val)
				}
				has := &Object{Pos: at, Fields: []*Field{{Pos: at, Path: []string{d.name}, Parts: []Pos{at}, Val: typ(at, "any")}}}
				return []Expr{&Binary{Pos: at, Op: "&", L: typ(at, "object"), R: has}, then, typ(at, "any")}
			})
		}
	}
	return join(p, "&", parts)
}

// fits avisa de um valor de enum que o type nunca deixa passar. Em YAML, é fácil: 1.10 e null, sem aspas, não são textos.
func (t *translator) fits(n node, has map[string]member, x node, rule string) {
	m, ok := has["type"]
	if !ok {
		return
	}
	types := []string{}
	for _, y := range append(m.val.items(), m.val) {
		if s, ok := y.str(); ok {
			types = append(types, s)
		}
	}
	kind := map[byte]string{'"': "string", '{': "object", '[': "array", 't': "boolean", 'f': "boolean", 'n': "null"}[x.kind()]
	if v, ok := x.num(); ok {
		kind = "number"
		if f, isF := v.(float64); !isF || f == math.Trunc(f) {
			kind = "integer"
		}
	}
	if len(types) == 0 || slices.Contains(types, kind) || kind == "integer" && slices.Contains(types, "number") {
		return
	}
	if null, ok := has["nullable"]; ok && kind == "null" && n.doc.old() && null.val.kind() == 't' {
		return
	}
	d := t.warn(x.pos(), "schema.enum_type", "value", x.short(), "rule", rule, "type", strings.Join(types, ", "))
	if isYAML(n.doc.path) && slices.Contains(types, "string") {
		d.Hint = i18n.T("schema.hint.quotes")
	}
}

// choice traduz oneOf e anyOf com discriminator: um campo diz qual alternativa vale. nil quando não dá para saber.
func (t *translator) choice(n node, d member, alts []node) Expr {
	p, ok := d.val.get("propertyName")
	name, _ := p.val.strOr()
	if !ok || name == "" {
		t.err(n.at(d.key), "schema.value", "got", d.val.short(), "rule", "discriminator", "want", "propertyName")
		return nil
	}
	at := p.val.pos()
	type alt struct {
		n      node
		to     node
		name   string
		values []Expr
	}
	var l []*alt
	var null Expr
	for _, x := range alts {
		if k, ok := x.get("type"); ok && k.val.short() == `"null"` {
			null = lit(x.pos(), nil)
			continue
		}
		r, ok := x.get("$ref")
		s, isText := r.val.strOr()
		if !ok || !isText {
			return nil
		}
		to, def, bad := t.find(r.val, s)
		if bad != nil {
			return nil // a tradução normal mostra o erro
		}
		l = append(l, &alt{n: x, to: to, name: def})
	}
	if m, ok := d.val.get("mapping"); ok {
		for _, x := range m.val.members() {
			s, _ := x.val.str()
			if !strings.ContainsAny(s, "/#") && filepath.Ext(s) == "" { // só o nome do esquema
				s = "#/components/schemas/" + s
			}
			to, _, bad := t.find(x.val, s)
			if bad != nil {
				t.errs = append(t.errs, bad)
				continue
			}
			for _, a := range l {
				if a.to.doc == to.doc && a.to.from == to.from {
					a.values = append(a.values, lit(n.at(x.key), x.name))
				}
			}
		}
	}
	obj := func(v Expr) Expr {
		return &Object{Pos: at, Fields: []*Field{{Pos: at, Path: []string{name}, Parts: []Pos{at}, Val: v}}}
	}
	var all, parts []Expr
	for _, a := range l {
		if len(a.values) == 0 { // o próprio esquema costuma dizer, com enum ou const; se não, vale o nome dele
			a.values = t.fixed(a.to, name, 0)
		}
		if len(a.values) == 0 {
			a.values = []Expr{lit(a.n.pos(), a.name)}
		}
		all = append(all, a.values...)
		parts = append(parts, &Binary{Pos: a.n.pos(), Op: "&", L: obj(join(at, "|", a.values)), R: t.same(a.n)})
	}
	if len(parts) == 0 {
		return nil
	}
	var pick Expr = &Rule{Pos: at, Kind: "one", Args: parts} // a falha fala só da alternativa que o campo escolheu
	seen := map[any]bool{}
	for _, v := range all {
		if x := v.(*Lit).V; seen[x] {
			pick = join(at, "|", parts)
		} else {
			seen[x] = true
		}
	}
	var e Expr = &Binary{Pos: at, Op: "&", L: obj(join(at, "|", all)), R: pick}
	if null != nil {
		e = &Binary{Pos: at, Op: "|", L: e, R: null}
	}
	return e
}

// fixed são os textos que um campo pode ter, quando o esquema os lista.
func (t *translator) fixed(n node, name string, depth int) (out []Expr) {
	if depth > 8 || n.kind() != '{' {
		return nil
	}
	if r, ok := n.get("$ref"); ok {
		if s, ok := r.val.str(); ok {
			if to, _, bad := t.find(r.val, s); bad == nil {
				return t.fixed(to, name, depth+1)
			}
		}
	}
	if ps, ok := n.get("properties"); ok {
		if p, ok := ps.val.get(name); ok {
			if c, ok := p.val.get("const"); ok && c.val.kind() == '"' {
				return []Expr{t.value(c.val)}
			}
			if e, ok := p.val.get("enum"); ok {
				for _, x := range e.val.items() {
					if x.kind() == '"' {
						out = append(out, t.value(x))
					}
				}
				return out
			}
		}
	}
	if all, ok := n.get("allOf"); ok {
		for _, x := range all.val.items() { // o último que fala do campo é o mais específico
			if l := t.fixed(x, name, depth+1); l != nil {
				out = l
			}
		}
	}
	return out
}

func isLit(e Expr) bool { _, ok := e.(*Lit); return ok }

// plain diz se a forma não pede nada além do tipo.
func (t *translator) plain(e Expr, base string) bool {
	switch x := e.(type) {
	case *Ident:
		return x.Type && x.Name == base
	case *Object:
		return len(x.Fields) == 0
	}
	return false
}

// apart diz se as alternativas de um oneOf não podem valer ao mesmo tempo, por terem tipos diferentes.
func (t *translator) apart(l []node) bool {
	seen := map[string]bool{}
	for _, n := range l {
		types := t.typesOf(n, 0)
		if len(types) == 0 {
			return false
		}
		for _, s := range types {
			if seen[s] {
				return false
			}
		}
		for _, s := range types {
			seen[s] = true
		}
	}
	return true
}

// typesOf são os tipos que um esquema aceita, seguindo os $ref. nil quando não dá para saber.
func (t *translator) typesOf(n node, depth int) (out []string) {
	if n.kind() != '{' || depth > 8 {
		return nil
	}
	if r, ok := n.get("$ref"); ok {
		s, _ := r.val.str()
		to, _, bad := t.find(r.val, s)
		if bad != nil {
			return nil
		}
		return t.typesOf(to, depth+1)
	}
	m, ok := n.get("type")
	if !ok {
		return nil
	}
	for _, x := range append(m.val.items(), m.val) {
		if s, ok := x.str(); ok {
			out = append(out, strings.Replace(s, "integer", "number", 1))
		}
	}
	for _, k := range []string{"nullable", "x-nullable"} {
		if m, ok := n.get(k); ok && n.doc.old() && m.val.kind() == 't' {
			out = append(out, "null")
		}
	}
	return
}

func (t *translator) types(has map[string]member) (out []string, ok bool) {
	m, ok := has["type"]
	if !ok {
		return nil, false
	}
	l := []node{m.val}
	if m.val.kind() == '[' {
		l = m.val.items()
	}
	for _, x := range l {
		s, isText := x.str()
		if !isText {
			t.err(x.pos(), "schema.value", "got", x.short(), "rule", "type", "want", i18n.T("schema.want.type"))
			continue
		}
		if !slices.Contains(schemaTypes, s) {
			t.err(x.pos(), "schema.type", "type", s, "types", list(schemaTypes)).Closest(s, schemaTypes)
			continue
		}
		if !slices.Contains(out, s) {
			out = append(out, s)
		}
	}
	return out, true
}

// values são enum e const, e os tipos dos valores escritos ali.
func (t *translator) values(n node, has map[string]member) (Expr, []string) {
	var parts []Expr
	var kinds []string
	for _, k := range []string{"enum", "const"} {
		m, ok := has[k]
		if !ok || k == "const" && n.doc.draft < 6 {
			continue
		}
		l := []node{m.val}
		if k == "enum" {
			if m.val.kind() != '[' {
				t.err(n.at(m.key), "schema.value", "got", m.val.short(), "rule", k, "want", i18n.T("kind.list"))
				continue
			}
			l = m.val.items()
			if len(l) == 0 {
				parts = append(parts, never(m.val.pos()))
				continue
			}
		}
		var alts []Expr
		for _, x := range l {
			alts = append(alts, t.value(x))
			t.fits(n, has, x, k)
			kinds = append(kinds, map[byte]string{'"': "string", '{': "object", '[': "array", 't': "boolean", 'f': "boolean", 'n': "null"}[x.kind()])
			if v, ok := x.num(); ok {
				kinds[len(kinds)-1] = "number"
				if _, whole := v.(int64); whole {
					kinds[len(kinds)-1] = "integer"
				}
			}
		}
		if len(alts) > 8 {
			parts = append(parts, call(m.val.pos(), "one_of", &List{Pos: m.val.pos(), Elems: alts}))
		} else {
			parts = append(parts, join(m.val.pos(), "|", alts))
		}
	}
	return join(n.pos(), "&", parts), kinds
}

// value é um valor do JSON escrito como a forma que só aceita ele.
func (t *translator) value(n node) Expr {
	p := n.pos()
	switch n.kind() {
	case '"':
		s, _ := n.str()
		return lit(p, s)
	case 't', 'f':
		return lit(p, n.kind() == 't')
	case 'n':
		return lit(p, nil)
	case '[':
		l := &List{Pos: p}
		for _, x := range n.items() {
			l.Elems = append(l.Elems, t.value(x))
		}
		return l
	case '{':
		o := &Object{Pos: p}
		for _, m := range n.members() {
			o.Fields = append(o.Fields, &Field{Pos: n.at(m.key), Path: []string{m.name}, Parts: []Pos{n.at(m.key)}, Val: t.value(m.val)})
		}
		return call(p, "exact", o)
	}
	v, _ := n.num()
	return lit(p, v)
}

func (t *translator) number(n node, has map[string]member, base string) Expr {
	parts := []Expr{typ(n.pos(), base)}
	limit := func(k, op string) {
		m, ok := has[k]
		if !ok {
			return
		}
		at := n.at(m.key)
		if ex := "exclusive" + strings.ToUpper(k[:1]) + k[1:]; !strings.HasPrefix(k, "ex") { // até a versão 4, exclusiveMinimum: true
			if x, ok := has[ex]; ok && x.val.kind() == 't' {
				op = op[:1]
			}
		} else if c := m.val.kind(); c == 't' || c == 'f' {
			return
		}
		v, ok := m.val.num()
		if !ok {
			t.err(at, "schema.value", "got", m.val.short(), "rule", k, "want", i18n.T("kind.number"))
			return
		}
		parts = append(parts, rule(at, op, lit(m.val.pos(), v)))
	}
	limit("minimum", ">=")
	limit("exclusiveMinimum", ">")
	limit("maximum", "<=")
	limit("exclusiveMaximum", "<")
	if f, ok := has["format"]; ok && base == "int" && n.doc.api != "" && f.val.short() == `"int32"` {
		at := n.at(f.key)
		parts = append(parts, rule(at, ">=", lit(at, int64(math.MinInt32))), rule(at, "<=", lit(at, int64(math.MaxInt32))))
	}
	if m, ok := has["multipleOf"]; ok {
		at := n.at(m.key)
		v, isNum := m.val.num()
		if f, isF := v.(float64); !isNum || isF && f <= 0 || v == int64(0) || strings.HasPrefix(m.val.short(), "-") {
			t.err(at, "schema.value", "got", m.val.short(), "rule", "multipleOf", "want", i18n.T("schema.want.positive"))
		} else if v != int64(1) || base != "int" {
			parts = append(parts, &Rule{Pos: at, Kind: "multiple", Args: []Expr{lit(m.val.pos(), v)}})
		}
	}
	return join(n.pos(), "&", parts)
}

// size são os limites de tamanho: len(>=1 & <=5).
func (t *translator) size(n node, has map[string]member, what string) Expr {
	var l []Expr
	at := n.pos()
	for _, x := range [][2]string{{"min", ">="}, {"max", "<="}} {
		m, ok := has[x[0]+what]
		if !ok {
			continue
		}
		at = n.at(m.key)
		i, whole := count(m.val)
		if !whole {
			t.err(at, "schema.value", "got", m.val.short(), "rule", x[0]+what, "want", i18n.T("schema.want.count"))
			continue
		}
		if i > 0 || x[0] == "max" {
			l = append(l, rule(at, x[1], lit(m.val.pos(), i)))
		}
	}
	if len(l) == 0 {
		return nil
	}
	return call(at, "len", join(at, "&", l))
}

func (t *translator) text(n node, has map[string]member) Expr {
	base := typ(n.pos(), "string")
	if m, ok := has["format"]; ok {
		s, isText := m.val.str()
		switch f := formats[s]; {
		case !isText:
			t.err(n.at(m.key), "schema.value", "got", m.val.short(), "rule", "format", "want", i18n.T("kind.string"))
		case f != "":
			base = typ(n.at(m.key), f)
		case !slices.Contains(looseFormats, s):
			t.skip(n.at(m.key), "format: "+s)
		}
	}
	parts := []Expr{base}
	if m, ok := has["pattern"]; ok {
		at := n.at(m.key)
		if s, isText := m.val.str(); !isText {
			t.err(at, "schema.value", "got", m.val.short(), "rule", "pattern", "want", i18n.T("kind.string"))
		} else if re, err := ecmaRE(s); err == nil {
			parts = append(parts, rule(at, "=~", &Lit{Pos: m.val.pos(), V: re, Raw: true}))
		} else if beyondRE2.MatchString(s) {
			t.skip(at, "pattern")
		} else {
			t.err(m.val.pos(), "schema.pattern", "why", strings.TrimPrefix(err.Error(), "error parsing regexp: "))
		}
	}
	if s := t.size(n, has, "Length"); s != nil {
		parts = append(parts, s)
	}
	e := join(n.pos(), "&", parts)
	if f, ok := has["format"]; ok && n.doc.api != "" && f.val.short() == `"password"` {
		return call(n.at(f.key), "secret", e)
	}
	return e
}

// O que as regex do JavaScript têm e as do Go não: olhar em volta, repetir um grupo e mais de mil repetições.
var beyondRE2 = regexp.MustCompile(`\(\?<?[=!]|\\[1-9]|\\k<|\{\d{4,}|\\c[A-Za-z]|\[\^?\]|\\p\{`)

var (
	unicodeRE = regexp.MustCompile(`\\u(?:\{([0-9A-Fa-f]+)\}|([0-9A-Fa-f]{4}))`)
	slashesRE = regexp.MustCompile(`\\\\`)
)

func ecmaRE(s string) (string, error) {
	const keep = "\x00"
	s = slashesRE.ReplaceAllString(s, keep) // \\u0041 é uma barra e u0041
	s = unicodeRE.ReplaceAllStringFunc(s, func(m string) string { return `\x{` + strings.Trim(m[2:], "{}") + "}" })
	s = strings.ReplaceAll(s, keep, `\\`)
	_, err := regexp.Compile(s)
	return s, err
}

func (t *translator) list(n node, has map[string]member) Expr {
	p := n.pos()
	var head []Expr
	var rest Expr // nil: qualquer coisa
	closed := false
	items, more := has["items"], has["additionalItems"]
	_, hasItems := has["items"]
	_, hasMore := has["additionalItems"]
	if pre, ok := has["prefixItems"]; ok && n.doc.draft >= 2020 {
		if pre.val.kind() != '[' {
			t.err(n.at(pre.key), "schema.value", "got", pre.val.short(), "rule", "prefixItems", "want", i18n.T("schema.want.schemas"))
		}
		for _, x := range pre.val.items() {
			head = append(head, t.shape(x))
		}
	} else if hasItems && items.val.kind() == '[' && n.doc.draft < 2020 { // antes, items: [...] era o prefixItems de hoje
		for _, x := range items.val.items() {
			head = append(head, t.shape(x))
		}
		items, hasItems = more, hasMore
	} else if hasItems && items.val.kind() == '[' {
		t.err(n.at(items.key), "schema.items_list")
		hasItems = false
	}
	if hasItems {
		if items.val.kind() == 'f' {
			closed = true
		} else {
			rest = t.shape(items.val)
			if t.plain(rest, "any") {
				rest = nil
			}
		}
	}
	var parts []Expr
	size := t.size(n, has, "Items")
	switch {
	case len(head) > 0:
		if minOf(has, "minItems") >= int64(len(head)) {
			parts = append(parts, &List{Pos: p, Elems: head, Open: !closed, Rest: rest})
		} else { // uma lista curta também vale: só confere os itens que vierem
			parts = append(parts, &Rule{Pos: p, Kind: "items", Args: head, Rest: rest, Closed: closed})
		}
	case closed:
		parts = append(parts, &List{Pos: p})
	case rest != nil:
		parts = append(parts, &List{Pos: p, Open: true, Rest: rest})
	default:
		parts = append(parts, typ(p, "list"))
	}
	if m, ok := has["contains"]; ok && n.doc.draft >= 6 {
		at := n.at(m.key)
		min, max := int64(1), int64(-1)
		if n.doc.draft >= 2019 {
			for k, v := range map[string]*int64{"minContains": &min, "maxContains": &max} {
				if x, ok := has[k]; ok {
					i, whole := count(x.val)
					if !whole {
						t.err(n.at(x.key), "schema.value", "got", x.val.short(), "rule", k, "want", i18n.T("schema.want.count"))
						continue
					}
					*v = i
				}
			}
		}
		switch {
		case max >= 0:
			parts = append(parts, t.guarded("maxContains", at, func() []Expr { return []Expr{t.shape(m.val)} }, func(l []Expr) (Expr, func()) {
				r := &Rule{Pos: at, Kind: "contains", Args: l, Min: min, Max: max}
				return r, func() { r.Max = -1 }
			}))
		case min > 1:
			parts = append(parts, &Rule{Pos: at, Kind: "contains", Args: []Expr{t.shape(m.val)}, Min: min, Max: -1})
		case min == 1:
			parts = append(parts, call(at, "contains", t.shape(m.val)))
		default:
			t.shape(m.val) // zero ou mais: não pede nada, mas pode ter erros
		}
	}
	if m, ok := has["uniqueItems"]; ok && m.val.kind() == 't' {
		parts = append(parts, &Rule{Pos: n.at(m.key), Kind: "unique"})
	}
	if size != nil {
		parts = append(parts, size)
	}
	return join(p, "&", parts)
}

// count lê um número inteiro que não é negativo. 2.0 também é inteiro.
func count(n node) (int64, bool) {
	v, _ := n.num()
	if f, isF := v.(float64); isF && f == float64(int64(f)) {
		v = int64(f)
	}
	i, whole := v.(int64)
	return i, whole && i >= 0
}

func minOf(has map[string]member, k string) int64 {
	if m, ok := has[k]; ok {
		v, _ := m.val.num()
		i, _ := v.(int64)
		return i
	}
	return 0
}

func (t *translator) object(n node, has map[string]member) Expr {
	p := n.pos()
	o := &Object{Pos: p}
	need := map[string]node{}
	var order []string
	if m, ok := has["required"]; ok {
		if m.val.kind() != '[' {
			t.err(n.at(m.key), "schema.value", "got", m.val.short(), "rule", "required", "want", i18n.T("schema.want.names"))
		}
		for _, x := range m.val.items() {
			s, ok := x.str()
			if !ok {
				t.err(x.pos(), "schema.value", "got", x.short(), "rule", "required", "want", i18n.T("schema.want.names"))
				continue
			}
			need[s] = x
			order = append(order, s)
		}
	}
	seen := map[string]bool{}
	var names []string
	add := func(name string, at Pos, optional bool, val Expr) {
		o.Fields = append(o.Fields, &Field{Pos: at, Path: []string{name}, Parts: []Pos{at}, Optional: optional, Val: val})
		seen[name] = true
	}
	if m, ok := has["properties"]; ok {
		if m.val.kind() != '{' {
			t.err(n.at(m.key), "schema.value", "got", m.val.short(), "rule", "properties", "want", i18n.T("kind.object"))
		}
		for _, f := range m.val.members() {
			names = append(names, f.name)
			_, must := need[f.name]
			if t.mode == "request" && t.flag(f.val, "readOnly") { // o servidor é que preenche
				seen[f.name] = true
				continue
			}
			if t.mode == "response" && t.writeOnly(f.val) {
				add(f.name, n.at(f.key), true, &Rule{Pos: n.at(f.key), Kind: "hidden"})
				continue
			}
			t.field = f.name
			val := t.shape(f.val)
			t.field = ""
			if !must && f.val.kind() == 'f' { // o campo não pode vir
				add(f.name, n.at(f.key), false, typ(n.at(f.key), "absent"))
				continue
			}
			t.out.nodes[n.at(f.key)] = schemaField{f.val, !must}
			add(f.name, n.at(f.key), !must, val)
		}
	}
	for _, k := range order {
		if seen[k] {
			continue
		}
		if near := Nearest(k, names); near != "" {
			d := t.warn(need[k].pos(), "schema.required_name", "name", k)
			d.Hint = i18n.T("did_you_mean", "name", near)
		}
		add(k, need[k].pos(), false, typ(need[k].pos(), "any"))
	}
	var e Expr = o
	m := t.free(n, has, names)
	if m != nil && m.Closed && len(m.Patterns) == 0 && m.Key == nil && len(names) == len(o.Fields) {
		e, m = call(p, "exact", o), nil
	}
	if len(o.Fields) > 0 && !slices.ContainsFunc(o.Fields, func(f *Field) bool { _, err := strconv.Atoi(f.Path[0]); return err != nil }) {
		// { "0": ... } também casaria com uma lista, pela posição.
		e = &Binary{Pos: p, Op: "&", L: typ(p, "object"), R: e}
	}
	if m != nil {
		e = &Binary{Pos: p, Op: "&", L: e, R: m}
	}
	if s := t.size(n, has, "Properties"); s != nil {
		e = &Binary{Pos: p, Op: "&", L: e, R: s}
	}
	return e
}

// free são as regras dos campos que não estão em properties: os de nome livre. nil se qualquer um serve.
func (t *translator) free(n node, has map[string]member, names []string) *Rule {
	r := &Rule{Pos: n.pos(), Kind: "map", Names: names}
	if m, ok := has["additionalProperties"]; ok {
		r.Pos = n.at(m.key)
		switch c := m.val.kind(); {
		case c == 'f':
			r.Closed = true
		case c != '{' && c != 't':
			t.err(n.at(m.key), "schema.value", "got", m.val.short(), "rule", "additionalProperties", "want", i18n.T("schema.want.schema"))
		default:
			if r.Rest = t.shape(m.val); t.plain(r.Rest, "any") {
				r.Rest = nil
			}
		}
	}
	if m, ok := has["patternProperties"]; ok {
		if r.Rest == nil && !r.Closed {
			r.Pos = n.at(m.key)
		}
		if m.val.kind() != '{' {
			t.err(n.at(m.key), "schema.value", "got", m.val.short(), "rule", "patternProperties", "want", i18n.T("kind.object"))
		}
		for _, x := range m.val.members() {
			at := n.at(x.key)
			re, err := ecmaRE(x.name)
			val := t.shape(x.val)
			switch {
			case err == nil:
				r.Patterns = append(r.Patterns, Pattern{at, re, val})
			case beyondRE2.MatchString(x.name): // sem saber quais campos ela pega, nem os outros dá para conferir
				t.skip(at, "patternProperties")
				r.Closed, r.Rest = false, nil
				return r.orNil()
			default:
				t.err(at, "schema.pattern", "why", strings.TrimPrefix(err.Error(), "error parsing regexp: "))
			}
		}
	}
	if m, ok := has["propertyNames"]; ok && n.doc.draft >= 6 {
		t.assume = "string"
		if r.Key = t.same(m.val); t.plain(r.Key, "any") {
			r.Key = nil
		}
		t.assume = ""
		if r.Rest == nil && !r.Closed && len(r.Patterns) == 0 {
			r.Pos = n.at(m.key)
		}
	}
	return r.orNil()
}

func (r *Rule) orNil() *Rule {
	if r.Rest == nil && r.Key == nil && !r.Closed && len(r.Patterns) == 0 {
		return nil
	}
	return r
}

// ---- $ref ----

func (t *translator) ref(m member) Expr {
	at := m.val.pos()
	any := typ(at, "any")
	s, ok := m.val.str()
	if !ok {
		t.err(at, "schema.value", "got", m.val.short(), "rule", "$ref", "want", i18n.T("kind.string"))
		return any
	}
	n, name, bad := t.find(m.val, s)
	if bad != nil {
		t.errs = append(t.errs, bad)
		return any
	}
	if name == "" {
		name = t.out.Name
		if n.doc.path != t.out.Path {
			name = strings.TrimSuffix(filepath.Base(n.doc.path), filepath.Ext(n.doc.path))
		} else if n.from == n.doc.root().from {
			name = t.out.Root
		}
	}
	return &Ident{Pos: at, Name: t.define(n, name)}
}

// find acha o esquema de um $ref e sugere um nome para ele.
func (t *translator) find(from node, ref string) (node, string, *Diag) {
	at := from.pos()
	missing := func(name string) *Diag { return NewDiag(at, "schema.ref_not_found", "ref", name) }
	u, err := url.Parse(ref)
	if err != nil {
		return node{}, "", missing(ref)
	}
	frag := u.Fragment
	root := from.res.root
	root.res = from.res
	if u.Fragment = ""; u.String() != "" {
		target := from.res.base.ResolveReference(u)
		r := from.doc.index()[target.String()]
		if r == nil {
			doc, bad := t.file(from, u, target, ref)
			if bad != nil {
				return node{}, "", bad
			}
			root = doc.root()
		} else {
			root = r.root
			root.res = r
		}
	}
	if frag != "" && !strings.HasPrefix(frag, "/") { // uma âncora
		var names []string
		for _, r := range root.doc.index() {
			if r.root.from != root.from {
				continue
			}
			if x, ok := r.anchors[frag]; ok {
				return x, frag, nil
			}
			for k := range r.anchors {
				names = append(names, k)
			}
		}
		slices.Sort(names)
		return node{}, "", missing(frag).Closest(frag, names)
	}
	n, name := root, ""
	if frag == "" {
		return n, "", nil
	}
	if root.doc.was != nil { // o contrato mudou de lugar o que o $ref cita
		for from, to := range map[string]string{"/definitions/": "/components/schemas/", "/responses/": "/components/responses/"} {
			if s, ok := strings.CutPrefix(frag, from); ok {
				frag = to + s
			}
		}
	}
	for _, k := range strings.Split(frag[1:], "/") {
		k = strings.NewReplacer("~1", "/", "~0", "~").Replace(k)
		name = k
		if n.kind() == '[' {
			i, err := strconv.Atoi(k)
			l := n.items()
			if err != nil || i < 0 || i >= len(l) {
				return node{}, "", missing(k)
			}
			n = l[i].within()
			continue
		}
		m, ok := n.get(k)
		if !ok {
			var names []string
			for _, x := range n.members() {
				names = append(names, x.name)
			}
			d := missing(k).Closest(k, names)
			d.Fix = "" // o que está entre aspas é o caminho inteiro
			return node{}, "", d
		}
		n = m.val.within()
	}
	if c := n.kind(); c != '{' && c != 't' && c != 'f' {
		return node{}, "", missing(name)
	}
	return n, name, nil
}

// file abre o arquivo de um $ref. Só na mesma máquina: um teste não deve depender da internet, nem mudar sozinho.
func (t *translator) file(from node, u, target *url.URL, ref string) (*schemaDoc, *Diag) {
	at, dir := from.pos(), filepath.Dir(from.doc.path)
	path := u.Path
	if u.Scheme != "" && u.Scheme != "file" || u.Host != "" {
		// Muitos esquemas usam o endereço completo de um vizinho: o arquivo está ao lado deste.
		root := from.doc.base.String()
		near, ok := strings.CutPrefix(target.String(), root[:strings.LastIndex(root, "/")+1])
		if !ok || strings.HasPrefix(root, "file:") {
			return nil, NewDiag(at, "schema.ref_remote", "ref", ref)
		}
		if _, err := os.Stat(filepath.Join(dir, filepath.FromSlash(near))); err != nil {
			return nil, NewDiag(at, "schema.ref_remote", "ref", ref)
		}
		path = near
	}
	p := filepath.FromSlash(path)
	if !filepath.IsAbs(p) {
		p = filepath.Join(dir, p)
	}
	src, err := t.read(p)
	if err != nil {
		return nil, NewDiag(at, "schema.ref_file", "path", path, "full", filepath.ToSlash(p))
	}
	api := from.doc.api
	if from.doc.was != nil {
		api = "2.0"
	}
	return openSchema(p, src, api)
}

// ---- o que um arquivo usa de um módulo ----

// usesOf acha as definições que o arquivo cita, e se usa a raiz.
func (f *File) usesOf(as string) (defs map[string]Pos, whole *Pos) {
	defs = map[string]Pos{}
	f.exprs(func(e Expr) bool {
		switch x := e.(type) {
		case *Select:
			if id, ok := x.X.(*Ident); ok && id.Name == as {
				if _, old := defs[x.Name]; !old {
					defs[x.Name] = x.Pos
				}
				return false
			}
		case *Ident:
			if x.Name == as && whole == nil {
				p := x.Pos
				whole = &p
			}
		}
		return true
	})
	return
}

// exprs visita as expressões do arquivo. fn devolve false para não entrar em uma.
func (f *File) exprs(fn func(Expr) bool) { f.visit(fn, func(*Step) {}) }

func (f *File) visit(fn func(Expr) bool, onStep func(*Step)) {
	var expr func(e Expr)
	expr = func(e Expr) {
		if e == nil || !fn(e) {
			return
		}
		switch x := e.(type) {
		case *Interp:
			for _, p := range x.Parts {
				expr(p)
			}
		case *Select:
			expr(x.X)
		case *Index:
			expr(x.X)
			expr(x.I)
		case *Call:
			for _, a := range x.Args {
				expr(a)
			}
		case *Unary:
			expr(x.X)
		case *Binary:
			expr(x.L)
			expr(x.R)
		case *List:
			for _, a := range x.Elems {
				expr(a)
			}
			expr(x.Rest)
		case *Object:
			for _, y := range x.Fields {
				expr(y.Val)
			}
		}
	}
	fields := func(l []*Field) {
		for _, y := range l {
			expr(y.Val)
		}
	}
	loop := func(l *For) {
		if l != nil {
			expr(l.In)
		}
	}
	step := func(s *Step) {
		onStep(s)
		expr(s.Desc)
		loop(s.For)
		fields(s.Fields)
	}
	var stmts func(l []Stmt)
	stmts = func(l []Stmt) {
		for _, y := range l {
			switch s := y.(type) {
			case *Let:
				if s.Step != nil {
					step(s.Step)
				} else {
					expr(s.Val)
				}
			case *Step:
				step(s)
			case *Check:
				expr(s.Cond)
				expr(s.Msg)
			case *Parallel:
				stmts(s.Body)
			case *Defer:
				stmts(s.Body)
			case *Return:
				expr(s.Val)
			case *Log:
				expr(s.Val)
			}
		}
	}
	fields(f.SuiteMeta)
	for _, v := range slices.Concat(f.Plugins, f.Vars) {
		expr(v.Val)
	}
	for _, c := range f.Components {
		for _, p := range c.Params {
			expr(p.Default)
		}
		stmts(c.Body)
	}
	for _, l := range [][]Stmt{f.Before, f.BeforeEach, f.After, f.AfterEach} {
		stmts(l)
	}
	for _, s := range f.Scenarios {
		expr(s.Name)
		loop(s.For)
		fields(s.Meta)
		stmts(s.Body)
	}
}
