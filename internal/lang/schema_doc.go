package lang

import (
	"bytes"
	"encoding/json/jsontext"
	"errors"
	"io"
	"net/url"
	"path/filepath"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
)

// schemaDoc é um arquivo JSON com esquemas. O texto fica inteiro na memória, e cada parte só é lida quando alguém a usa:
// um contrato pode ter milhares de definições.
type schemaDoc struct {
	path   string
	src    []byte
	orig   []byte     // como está no arquivo
	api    string     // de um contrato OpenAPI: 3.0 ou 3.1; 2.0 só no arquivo que um Swagger cita; "" em um JSON Schema
	whole  bool       // é o contrato, e não um esquema que ele cita
	places []place    // de um YAML: onde está cada parte
	was    *schemaDoc // de um Swagger 2.0: como estava antes de virar um 3.0, e de onde veio cada pedaço
	pieces []piece
	base   *url.URL // o $id da raiz, ou o caminho do arquivo
	draft  int      // 4, 6, 7, 2019, 2020
	once   sync.Once
	lines  []int                // onde cada linha começa
	marks  []int                // quantas letras há antes de cada pedaço de markEvery bytes
	ids    map[string]*resource // só quando um $ref precisa: percorre o arquivo todo
	mu     sync.Mutex
	ops    []operation         // de um contrato
	has    map[string]bool     // se há algum campo readOnly ou writeOnly: a busca lê o arquivo todo
	long   map[int]*bigMembers // os campos dos objetos grandes, como $defs: relê-los a cada tecla se sentiria
}

// resource é um esquema com $id próprio: os $ref de dentro dele partem dali.
type resource struct {
	base    *url.URL
	root    node
	anchors map[string]node
}

// node é um valor do arquivo: onde começa e onde termina.
type node struct {
	doc      *schemaDoc
	from, to int
	res      *resource
}

type member struct {
	name string
	key  int // onde está o nome
	val  node
}

func (n node) kind() byte { return n.doc.src[n.from] } // { [ " t f n ou um número

func (n node) raw() []byte { return n.doc.src[n.from:n.to] }

func (n node) at(p int) Pos {
	d := n.doc
	if d.was != nil {
		return d.original(p)
	}
	if d.places != nil {
		return d.placed(p)
	}
	d.once.Do(func() {
		d.lines = []int{0}
		for i, c := range d.src {
			if c == '\n' {
				d.lines = append(d.lines, i+1)
			}
		}
		n := 0
		for from := 0; from <= len(d.src); from += markEvery {
			d.marks = append(d.marks, n)
			n += letters(d.src[from:min(from+markEvery, len(d.src))])
		}
	})
	l := sort.SearchInts(d.lines, p+1) - 1
	return Pos{File: d.path, Line: l + 1, Col: d.before(p) - d.before(d.lines[l]) + 1}
}

const markEvery = 1024

// before conta as letras antes de p. Um esquema gerado costuma vir em uma linha só: contar desde o começo dela a cada
// posição levaria minutos.
func (d *schemaDoc) before(p int) int {
	i := p / markEvery
	return d.marks[i] + letters(d.src[i*markEvery:p])
}

func letters(b []byte) (n int) {
	for _, c := range b {
		if c&0xC0 != 0x80 { // os outros bytes continuam uma letra
			n++
		}
	}
	return
}

func (n node) pos() Pos { return n.at(n.from) }

func (n node) child(from, to int) node { return node{n.doc, n.from + from, n.from + to, n.res} }

// short é o valor como está escrito, em uma linha e cortado.
func (n node) short() string {
	r := []rune(strings.Join(strings.Fields(string(n.raw())), " "))
	if len(r) > 40 {
		return string(r[:40]) + "…"
	}
	return string(r)
}

// members são os campos de um objeto. O arquivo já foi conferido: aqui não há erro de sintaxe.
func (n node) members() (out []member) {
	if n.kind() != '{' {
		return nil
	}
	if n.to-n.from < bigObject {
		return n.fields()
	}
	out = slices.Clone(n.big().l)
	for i := range out {
		out[i].val.res = n.res
	}
	return out
}

const bigObject = 32 << 10

// bigMembers são os campos de um objeto grande, com o lugar de cada nome: cada $ref procura em $defs.
type bigMembers struct {
	l  []member
	at map[string]int
}

func (n node) big() *bigMembers {
	n.doc.mu.Lock()
	defer n.doc.mu.Unlock()
	b := n.doc.long[n.from]
	if b == nil {
		b = &bigMembers{n.fields(), map[string]int{}}
		for i, m := range b.l {
			b.at[m.name] = i
		}
		if n.doc.long == nil {
			n.doc.long = map[int]*bigMembers{}
		}
		n.doc.long[n.from] = b
	}
	return b
}

func (n node) fields() (out []member) {
	d := decoder(n.raw())
	d.ReadToken()
	for d.PeekKind() == '"' {
		t, _ := d.ReadToken()
		name := t.String()
		key := int(d.InputOffset())
		k := n.child(0, key)
		v, _ := d.ReadValue()
		end := int(d.InputOffset())
		out = append(out, member{name, n.from + keyStart(k.raw()), n.child(end-len(v), end)})
	}
	return
}

// keyStart acha as aspas que abrem um nome que termina no fim de b.
func keyStart(b []byte) int {
	for i := len(b) - 2; i >= 0; i-- {
		if b[i] != '"' {
			continue
		}
		n := 0
		for i-1-n >= 0 && b[i-1-n] == '\\' {
			n++
		}
		if n%2 == 0 {
			return i
		}
	}
	return 0
}

func (n node) items() (out []node) {
	if n.kind() != '[' {
		return nil
	}
	d := decoder(n.raw())
	d.ReadToken()
	for d.PeekKind() != ']' && d.PeekKind() != 0 {
		v, _ := d.ReadValue()
		end := int(d.InputOffset())
		out = append(out, n.child(end-len(v), end))
	}
	return
}

func (n node) get(name string) (member, bool) {
	if n.kind() == '{' && n.to-n.from >= bigObject {
		b := n.big()
		i, ok := b.at[name]
		if !ok {
			return member{}, false
		}
		m := b.l[i]
		m.val.res = n.res
		return m, true
	}
	for _, m := range n.members() {
		if m.name == name {
			return m, true
		}
	}
	return member{}, false
}

func (n node) str() (string, bool) {
	if n.kind() != '"' {
		return "", false
	}
	b, err := jsontext.AppendUnquote(nil, n.raw())
	return string(b), err == nil
}

// num é como parseJSON lê um número: inteiro quando couber.
func (n node) num() (any, bool) {
	s := string(n.raw())
	if c := n.kind(); c != '-' && (c < '0' || c > '9') {
		return nil, false
	}
	if i, err := strconv.ParseInt(s, 10, 64); err == nil {
		return i, true
	}
	f, err := strconv.ParseFloat(s, 64)
	return f, err == nil || errors.Is(err, strconv.ErrRange)
}

func decoder(b []byte) *jsontext.Decoder { return jsontext.NewDecoder(bytes.NewBuffer(b)) }

// ---- leitura ----

const (
	maxSchema     = 64 << 20
	schemasInHand = 32
)

// schemaDocs evita interpretar de novo um esquema que não mudou: o editor confere os arquivos a cada tecla.
var schemaDocs struct {
	sync.Mutex
	m map[string]*schemaDoc
}

// openSchema lê um arquivo. api é a versão do contrato que o cita, "" se nenhum: um esquema em um arquivo à parte segue as
// mesmas regras.
func openSchema(path string, src []byte, api string) (*schemaDoc, *Diag) {
	abs, _ := filepath.Abs(path)
	abs += "?" + api
	schemaDocs.Lock()
	defer schemaDocs.Unlock()
	if d := schemaDocs.m[abs]; d != nil && d.path == path && bytes.Equal(d.orig, src) {
		return d, nil
	}
	d := &schemaDoc{path: path, src: src, orig: src, api: api}
	if err := d.check(); err != nil {
		return nil, err
	}
	if schemaDocs.m == nil || len(schemaDocs.m) >= schemasInHand {
		schemaDocs.m = map[string]*schemaDoc{}
	}
	schemaDocs.m[abs] = d
	return d, nil
}

func (d *schemaDoc) root() node {
	b := bytes.TrimSpace(d.src)
	from := bytes.Index(d.src, b)
	n := node{doc: d, from: from, to: from + len(b)}
	n.res = &resource{base: d.base, root: n}
	return n
}

// check confere a sintaxe do arquivo todo, uma vez.
func (d *schemaDoc) check() *Diag {
	at := func(p int) Pos { return node{doc: d}.at(min(max(p, 0), len(d.src))) }
	if len(d.src) > maxSchema {
		return NewDiag(at(0), "schema.too_big", "max", "64 MB")
	}
	if bytes.HasPrefix(d.src, []byte("\xef\xbb\xbf")) { // o Windows às vezes marca o começo do arquivo
		d.src = append([]byte("   "), d.src[3:]...)
	}
	if len(bytes.TrimSpace(d.src)) == 0 {
		return NewDiag(at(0), "schema.empty")
	}
	if isYAML(d.path) {
		if bad := d.fromYAML(); bad != nil {
			return bad
		}
	}
	dec := decoder(d.src)
	_, err := dec.ReadValue()
	if err == nil {
		if _, err = dec.ReadToken(); err == io.EOF {
			err = nil
		} else if err == nil {
			return NewDiag(at(int(dec.InputOffset())-1), "schema.not_json")
		}
	}
	if err != nil {
		var s *jsontext.SyntacticError
		p := len(d.src)
		if errors.As(err, &s) {
			p = int(s.ByteOffset)
		}
		if errors.Is(err, jsontext.ErrDuplicateName) {
			return d.twice(s)
		}
		for p < len(d.src) && strings.ContainsRune(" \t\r\n", rune(d.src[p])) {
			p++
		}
		return NewDiag(at(p), "schema.not_json")
	}
	d.base = &url.URL{Scheme: "file", Path: "/" + filepath.ToSlash(filepath.Base(d.path))}
	d.draft = 2020
	r := d.root()
	if bad := d.contract(r); bad != nil {
		return bad
	}
	if m, ok := r.get("$schema"); ok {
		if s, ok := m.val.str(); ok {
			for k, v := range map[string]int{"draft-03": 4, "draft-04": 4, "draft-06": 6, "draft-07": 7, "2019-09": 2019} {
				if strings.Contains(s, k) {
					d.draft = v
				}
			}
		}
	}
	if id := d.id(r); id != "" {
		if u, err := url.Parse(id); err == nil {
			u.Fragment = ""
			d.base = d.base.ResolveReference(u)
		}
	}
	if d.api == "2.0" && d.whole {
		d.upgraded()
	}
	return nil
}

// contract reconhece um contrato OpenAPI e a versão dele.
func (d *schemaDoc) contract(r node) *Diag {
	for _, k := range []string{"openapi", "swagger"} {
		m, ok := r.get(k)
		if !ok {
			continue
		}
		v := strings.Trim(string(m.val.raw()), `"`) // em YAML, swagger: 2.0 é um número
		d.whole = true
		switch {
		case k == "swagger" && (v == "2.0" || v == "2"):
			d.api = "2.0"
		case strings.HasPrefix(v, "3.0"):
			d.api = "3.0"
		case strings.HasPrefix(v, "3.1"), strings.HasPrefix(v, "3.2"):
			d.api = "3.1"
		default:
			return NewDiag(r.at(m.key), "schema.api_version", "field", k, "version", m.val.short())
		}
		break
	}
	if d.api == "2.0" || d.api == "3.0" { // os esquemas são quase os da versão 4
		d.draft = 4
	}
	return nil
}

// old diz se os esquemas têm as regras próprias do OpenAPI de antes da 3.1, como nullable.
func (d *schemaDoc) old() bool { return d.api == "2.0" || d.api == "3.0" }

// twice mostra os dois lugares de um campo repetido: um deles não vale, e ninguém sabe qual.
func (d *schemaDoc) twice(s *jsontext.SyntacticError) *Diag {
	name := strings.NewReplacer("~1", "/", "~0", "~").Replace(string(s.JSONPointer.LastToken()))
	second := int(s.ByteOffset)
	n := node{doc: d}
	first := second
	// O primeiro é o último campo de mesmo nome, no mesmo nível, antes do repetido.
	depth, inStr, start := 0, false, 0
	var stack [][2]int // {nível, onde}
	for i := 0; i < second && i < len(d.src); i++ {
		switch c := d.src[i]; {
		case inStr && c == '\\':
			i++
		case c == '"':
			if inStr {
				if u, err := jsontext.AppendUnquote(nil, d.src[start:i+1]); err == nil && string(u) == name {
					if r := bytes.TrimLeft(d.src[i+1:], " \t\r\n"); len(r) > 0 && r[0] == ':' {
						stack = append(stack, [2]int{depth, start})
					}
				}
			}
			inStr, start = !inStr, i
		case inStr:
		case c == '{' || c == '[':
			depth++
		case c == '}' || c == ']':
			depth--
			stack = slices.DeleteFunc(stack, func(x [2]int) bool { return x[0] > depth })
		}
	}
	for _, x := range stack {
		if x[0] == depth {
			first = x[1]
		}
	}
	return NewDiag(n.at(second), "schema.twice", "name", name, "line", n.at(first).Line)
}

// id é o $id de um esquema; antes da versão 6, id. Um que só tem # é uma âncora.
func (d *schemaDoc) id(n node) string {
	if d.old() {
		return ""
	}
	key := "$id"
	if d.draft <= 4 {
		key = "id"
	}
	m, ok := n.get(key)
	if !ok {
		return ""
	}
	if _, ref := n.get("$ref"); ref && d.draft <= 7 { // ali, o $ref apaga o que está em volta
		return ""
	}
	if s, ok := m.val.str(); ok && !strings.HasPrefix(s, "#") {
		return s
	}
	return ""
}

// within ajusta de onde partem os $ref ao entrar em um esquema com $id próprio.
func (n node) within() node {
	if n.kind() != '{' || n.from == n.res.root.from {
		return n
	}
	if id := n.doc.id(n); id != "" {
		if u, err := url.Parse(id); err == nil {
			u.Fragment = ""
			r := &resource{base: n.res.base.ResolveReference(u)}
			n.res = r
			r.root = n
		}
	}
	return n
}

// index percorre o arquivo e anota os $id e as âncoras.
func (d *schemaDoc) index() map[string]*resource {
	schemaDocs.Lock()
	defer schemaDocs.Unlock()
	if d.ids != nil {
		return d.ids
	}
	d.ids = map[string]*resource{}
	var walk func(n node)
	walk = func(n node) {
		if n.kind() == '[' {
			for _, x := range n.items() {
				walk(x)
			}
			return
		}
		if n.kind() != '{' {
			return
		}
		n = n.within()
		r := n.res
		if n.from == r.root.from {
			r.anchors = map[string]node{}
			if _, dup := d.ids[r.base.String()]; !dup {
				d.ids[r.base.String()] = r
			}
		}
		for _, m := range n.members() {
			s, _ := m.val.str()
			switch m.name {
			case "enum", "const", "default", "examples", "example":
				continue
			case "$anchor", "$dynamicAnchor":
				r.anchors[s] = n
			case "$id", "id":
				if a, ok := strings.CutPrefix(s, "#"); ok && a != "" {
					r.anchors[a] = n
				}
			}
			walk(m.val)
		}
	}
	walk(d.root())
	return d.ids
}
