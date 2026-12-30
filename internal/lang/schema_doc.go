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
	"unicode/utf8"
)

// schemaDoc é um arquivo JSON com esquemas. O texto fica inteiro na memória, e cada parte só é lida quando alguém a usa:
// um contrato pode ter milhares de definições.
type schemaDoc struct {
	path  string
	src   []byte
	base  *url.URL // o $id da raiz, ou o caminho do arquivo
	draft int      // 4, 6, 7, 2019, 2020
	once  sync.Once
	lines []int                // onde cada linha começa
	ids   map[string]*resource // só quando um $ref precisa: percorre o arquivo todo
	mu    sync.Mutex
	long  map[int][]member // os campos dos objetos grandes, como $defs: relê-los a cada tecla se sentiria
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
	d.once.Do(func() {
		d.lines = []int{0}
		for i, c := range d.src {
			if c == '\n' {
				d.lines = append(d.lines, i+1)
			}
		}
	})
	l := sort.SearchInts(d.lines, p+1) - 1
	return Pos{File: d.path, Line: l + 1, Col: utf8.RuneCount(d.src[d.lines[l]:p]) + 1}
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
	if n.to-n.from < 32<<10 {
		return n.fields()
	}
	n.doc.mu.Lock()
	defer n.doc.mu.Unlock()
	l, ok := n.doc.long[n.from]
	if !ok {
		l = n.fields()
		if n.doc.long == nil {
			n.doc.long = map[int][]member{}
		}
		n.doc.long[n.from] = l
	}
	out = slices.Clone(l)
	for i := range out {
		out[i].val.res = n.res
	}
	return out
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

func openSchema(path string, src []byte) (*schemaDoc, *Diag) {
	abs, _ := filepath.Abs(path)
	schemaDocs.Lock()
	defer schemaDocs.Unlock()
	if d := schemaDocs.m[abs]; d != nil && d.path == path && bytes.Equal(d.src, src) {
		return d, nil
	}
	d := &schemaDoc{path: path, src: src}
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
	return nil
}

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
	key := "$id"
	if d.draft <= 4 {
		key = "id"
	}
	ms := n.members()
	for _, m := range ms {
		if d.draft <= 7 && m.name == "$ref" { // ali, o $ref apaga o que está em volta
			return ""
		}
	}
	for _, m := range ms {
		if m.name == key {
			if s, ok := m.val.str(); ok && !strings.HasPrefix(s, "#") {
				return s
			}
		}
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
