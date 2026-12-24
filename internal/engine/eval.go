package engine

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"math/big"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"prova/internal/lang"
)

type Module struct {
	File *lang.File
	vars map[string]any
	uses map[string]*Module
}

// Env é uma cadeia de escopos; a raiz é o módulo.
type Env struct {
	vars   map[string]any
	parent *Env
	mod    *Module
	eng    *Engine
}

func (e *Env) child() *Env { return &Env{map[string]any{}, e, e.mod, e.eng} }

func (e *Env) lookup(n string) (any, bool) {
	for s := e; s != nil; s = s.parent {
		if v, ok := s.vars[n]; ok {
			return v, true
		}
	}
	if v, ok := e.mod.vars[n]; ok {
		return v, true
	}
	if m, ok := e.mod.uses[n]; ok {
		return m, true
	}
	return nil, false
}

type evalErr struct {
	lang.Pos
	msg     string
	missing bool
}

func (e *evalErr) Error() string { return e.msg }

func fail(p lang.Pos, f string, a ...any) error { return &evalErr{Pos: p, msg: fmt.Sprintf(f, a...)} }

func wrap(p lang.Pos, err error) error {
	var e *evalErr
	if err == nil || errors.As(err, &e) {
		return err
	}
	return fail(p, "%v", err)
}

func (e *Env) eval(x lang.Expr) (any, error) {
	switch x := x.(type) {
	case *lang.Lit:
		return x.V, nil
	case *lang.Interp:
		var b strings.Builder
		for _, p := range x.Parts {
			v, err := e.eval(p)
			if err != nil {
				return nil, err
			}
			b.WriteString(Text(v))
		}
		return b.String(), nil
	case *lang.Ident:
		if v, ok := e.lookup(x.Name); ok {
			return v, nil
		}
		if _, ok := Types[x.Name]; ok {
			return typeC(x.Name), nil
		}
		return nil, fail(x.Pos, "`%s` não foi definido", x.Name)
	case *lang.Select:
		v, err := e.eval(x.X)
		if err != nil {
			return nil, err
		}
		return get(x.Pos, v, x.Name)
	case *lang.Index:
		v, err := e.eval(x.X)
		if err != nil {
			return nil, err
		}
		i, err := e.eval(x.I)
		if err != nil {
			return nil, err
		}
		if s, ok := i.(string); ok {
			return get(x.Pos, v, s)
		}
		n, ok := i.(int64)
		if !ok {
			return nil, fail(x.Pos, "o índice precisa ser int ou texto, recebi %s", typeName(i))
		}
		return get(x.Pos, v, strconv.FormatInt(n, 10))
	case *lang.Call:
		var args []any
		for _, a := range x.Args {
			v, err := e.eval(a)
			if err != nil {
				return nil, err
			}
			args = append(args, v)
		}
		v, err := e.call(x.Fn, args)
		return v, wrap(x.Pos, err)
	case *lang.Unary:
		v, err := e.eval(x.X)
		if err != nil {
			return nil, err
		}
		switch x.Op {
		case "-":
			switch n := v.(type) {
			case int64:
				return -n, nil
			case float64:
				return -n, nil
			case time.Duration:
				return -n, nil
			}
			return nil, fail(x.Pos, "não dá para negar %s", typeName(v))
		case "!":
			if b, ok := v.(bool); ok {
				return !b, nil
			}
			return notC{v}, nil
		}
		c := cmpC{op: x.Op, v: v}
		if x.Op == "=~" || x.Op == "!~" {
			s, ok := v.(string)
			if !ok {
				return nil, fail(x.Pos, "%s precisa de um texto com a regex", x.Op)
			}
			if c.re, err = compileRE(s); err != nil {
				return nil, wrap(x.Pos, err)
			}
		}
		return c, nil
	case *lang.Binary:
		return e.binary(x)
	case *lang.List:
		l := []any{}
		for _, a := range x.Elems {
			v, err := e.eval(a)
			if err != nil {
				return nil, err
			}
			l = append(l, v)
		}
		if x.Open {
			var rest any
			if x.Rest != nil {
				v, err := e.eval(x.Rest)
				if err != nil {
					return nil, err
				}
				rest = v
				if v == nil {
					rest = cmpC{op: "==", v: nil}
				}
			}
			return openList{l, rest}, nil
		}
		return l, nil
	case *lang.Object:
		return e.object(x.Fields)
	}
	return nil, fmt.Errorf("expressão desconhecida %T", x)
}

func (e *Env) object(fs []*lang.Field) (*Object, error) {
	root := NewObj()
	root.Opt, root.Pos = map[string]bool{}, map[string]lang.Pos{}
	for _, f := range fs {
		v, err := e.eval(f.Val)
		if err != nil {
			return nil, err
		}
		o := root
		for _, k := range f.Path[:len(f.Path)-1] { // body.a.b: 1 vira body: { a: { b: 1 } }
			n, ok := o.M[k].(*Object)
			if !ok {
				n = NewObj()
			} else { // copia para não alterar uma forma compartilhada
				c := &Object{Keys: append([]string{}, n.Keys...), M: map[string]any{}, Opt: n.Opt, Exact: n.Exact, Pos: map[string]lang.Pos{}}
				for a, b := range n.M {
					c.M[a] = b
				}
				for a, b := range n.Pos {
					c.Pos[a] = b
				}
				n = c
			}
			if n.Pos == nil {
				n.Pos = map[string]lang.Pos{}
			}
			o.Set(k, n)
			o.Pos[k] = f.Pos
			o = n
		}
		k := f.Path[len(f.Path)-1]
		o.Set(k, v)
		o.Pos[k] = f.Pos
		if f.Optional {
			if o.Opt == nil {
				o.Opt = map[string]bool{}
			}
			o.Opt[k] = true
		}
	}
	return root, nil
}

func get(p lang.Pos, v any, k string) (any, error) {
	miss := func(f string, a ...any) error { return &evalErr{p, fmt.Sprintf(f, a...), true} }
	switch x := v.(type) {
	case *Module:
		if r, ok := x.vars[k]; ok {
			return r, nil
		}
		return nil, fail(p, "`%s` não existe no módulo", k)
	case *Object:
		if r, ok := x.M[k]; ok {
			return r, nil
		}
		return nil, miss("o campo `%s` não existe; existem: %s", k, clip(strings.Join(x.Keys, ", "), 200))
	case []any:
		i, err := strconv.Atoi(k)
		if err != nil {
			return nil, miss("`%s` não é um índice; isto é uma lista com %d item(ns)", k, len(x))
		}
		if i < 0 {
			i += len(x)
		}
		if i < 0 || i >= len(x) {
			return nil, miss("índice %s fora da lista, que tem %d item(ns)", k, len(x))
		}
		return x[i], nil
	case nil:
		return nil, miss("não dá para ler `%s` de null", k)
	}
	return nil, miss("não dá para ler `%s` de %s (%s)", k, typeName(v), clip(Repr(v), 80))
}

func (e *Env) binary(x *lang.Binary) (any, error) {
	l, err := e.eval(x.L)
	if x.Op == "??" {
		var m *evalErr
		if (err == nil && l != nil) || (err != nil && !(errors.As(err, &m) && m.missing)) {
			return l, err
		}
		return e.eval(x.R)
	}
	if err != nil {
		return nil, err
	}
	if x.Op == "&&" || x.Op == "||" {
		a, ok := l.(bool)
		if !ok {
			return nil, fail(x.Pos, "%s precisa de true/false, recebi %s; para combinar restrições use %s", x.Op, typeName(l), x.Op[:1])
		}
		if a == (x.Op == "||") {
			return a, nil
		}
		r, err := e.eval(x.R)
		if err != nil {
			return nil, err
		}
		if _, ok := r.(bool); !ok {
			return nil, fail(x.Pos, "%s precisa de true/false, recebi %s", x.Op, typeName(r))
		}
		return r, nil
	}
	r, err := e.eval(x.R)
	if err != nil {
		return nil, err
	}
	switch x.Op {
	case "&":
		return andC{l, r}, nil
	case "|":
		return orC{l, r}, nil
	case "is":
		d, _ := Match(r, l, "", x.Pos)
		return len(d) == 0, nil
	case "in":
		if _, ok := r.([]any); !ok {
			return nil, fail(x.Pos, "`in` precisa de uma lista à direita, recebi %s", typeName(r))
		}
		return containsVal(r, l), nil
	}
	v, err := binop(x.Op, l, r, nil)
	return v, wrap(x.Pos, err)
}

func binop(op string, l, r any, _ any) (any, error) {
	bad := func() error { return fmt.Errorf("não dá para fazer %s %s %s", typeName(l), op, typeName(r)) }
	switch op {
	case "==", "!=":
		return equal(l, r) == (op == "=="), nil
	case "<", "<=", ">", ">=":
		c, ok := compare(l, r)
		if !ok {
			return nil, bad()
		}
		return op == "<" && c < 0 || op == "<=" && c <= 0 || op == ">" && c > 0 || op == ">=" && c >= 0, nil
	case "=~", "!~":
		s, ok := l.(string)
		p, ok2 := r.(string)
		if !ok || !ok2 {
			return nil, bad()
		}
		rx, err := compileRE(p)
		if err != nil {
			return nil, err
		}
		return rx.MatchString(s) == (op == "=~"), nil
	}
	if a, ok := l.(string); ok && op == "+" {
		if b, ok := r.(string); ok {
			return a + b, nil
		}
		return nil, fmt.Errorf("para juntar texto use \"${...}\"; não dá para somar string + %s", typeName(r))
	}
	if a, ok := l.([]any); ok && op == "+" {
		if b, ok := r.([]any); ok {
			return append(append([]any{}, a...), b...), nil
		}
		return nil, bad()
	}
	if a, ok := l.(*Object); ok && op == "+" { // junta objetos; o da direita vence
		b, ok := r.(*Object)
		if !ok {
			return nil, bad()
		}
		o := NewObj()
		o.Opt, o.Pos, o.Exact = map[string]bool{}, map[string]lang.Pos{}, a.Exact || b.Exact
		for _, s := range []*Object{a, b} {
			for _, k := range s.Keys {
				o.Set(k, s.M[k])
				o.Opt[k] = s.Opt[k]
				if !s.Opt[k] {
					delete(o.Opt, k)
				}
				if p, ok := s.Pos[k]; ok {
					o.Pos[k] = p
				}
			}
		}
		return o, nil
	}
	if a, ok := l.(time.Duration); ok {
		if b, ok := r.(time.Duration); ok {
			switch op {
			case "+":
				return a + b, nil
			case "-":
				return a - b, nil
			case "/":
				if b != 0 {
					return float64(a) / float64(b), nil
				}
			}
		}
		if n, ok := num(r); ok && op == "*" {
			return time.Duration(float64(a) * n), nil
		}
		return nil, bad()
	}
	if i, ok := l.(int64); ok {
		if j, ok := r.(int64); ok {
			switch op {
			case "+":
				return i + j, nil
			case "-":
				return i - j, nil
			case "*":
				return i * j, nil
			}
		}
	}
	a, ok1 := num(l)
	b, ok2 := num(r)
	if !ok1 || !ok2 {
		return nil, bad()
	}
	switch op {
	case "+":
		return a + b, nil
	case "-":
		return a - b, nil
	case "*":
		return a * b, nil
	}
	if b == 0 {
		return nil, fmt.Errorf("divisão por zero")
	}
	if q := a / b; q == float64(int64(q)) {
		return int64(q), nil
	}
	return a / b, nil
}

// Funcs documenta todas as funções disponíveis.
var Funcs = map[string]string{
	"env":           `env("NOME", padrao?) lê uma variável de ambiente; sem padrão, a falta dela é erro`,
	"secret":        `secret(valor) devolve o valor e o esconde de todos os relatórios`,
	"file":          `file("dados.json") lê um arquivo como texto, relativo ao .prova`,
	"json":          `json(texto) interpreta JSON`,
	"to_json":       `to_json(valor) gera JSON`,
	"uuid":          `uuid() gera um UUID v4`,
	"now":           `now() data e hora UTC em RFC 3339`,
	"unix":          `unix() segundos desde 1970`,
	"random_int":    `random_int(min, max) inteiro aleatório, com limites inclusos`,
	"random_string": `random_string(n) letras minúsculas e dígitos`,
	"len":           `len(x) tamanho; em uma forma, len(>2) restringe o tamanho`,
	"contains":      `contains(x, item) true/false; em uma forma, contains(item)`,
	"exact":         `exact({ ... }) forma que recusa campos extras`,
	"upper":         `upper(texto)`, "lower": `lower(texto)`, "trim": `trim(texto)`,
	"split": `split(texto, separador)`, "join": `join(lista, separador)`,
	"replace":       `replace(texto, de, para)`,
	"find":          `find(texto, 'regex') primeiro grupo capturado, ou o trecho todo; null se não achar`,
	"keys":          `keys(objeto)`,
	"pluck":         `pluck(lista, "campo") extrai um campo de cada item`,
	"sum":           `sum(lista)`,
	"sort":          `sort(lista)`,
	"range":         `range(n) lista de 0 a n-1`,
	"int":           `int("42") converte para inteiro`,
	"number":        `number("4.2") converte para número`,
	"string":        `string(valor) converte para texto`,
	"base64":        `base64(texto)`,
	"base64_decode": `base64_decode(texto)`,
	"url_encode":    `url_encode(texto)`,
	"sha256":        `sha256(texto) em hexadecimal`,
	"hmac_sha256":   `hmac_sha256(chave, texto) em hexadecimal`,
}

func (e *Env) call(fn string, a []any) (any, error) {
	usage := func() error { return fmt.Errorf("uso: %s", Funcs[fn]) }
	str := func(i int) string {
		if i < len(a) {
			s, _ := a[i].(string)
			return s
		}
		return ""
	}
	want := map[string]string{"file": "s", "json": "s", "to_json": "a", "secret": "a", "uuid": "", "now": "", "unix": "",
		"random_int": "ii", "random_string": "i", "upper": "s", "lower": "s", "trim": "s", "split": "ss", "join": "ls", "replace": "sss",
		"find": "ss", "keys": "o", "pluck": "ls", "sum": "l", "sort": "l", "range": "i", "int": "a", "number": "a", "string": "a",
		"base64": "s", "base64_decode": "s", "url_encode": "s", "sha256": "s", "hmac_sha256": "ss", "exact": "o", "len": "a"}
	if sig, ok := want[fn]; ok {
		if len(a) != len(sig) {
			return nil, usage()
		}
		for i, c := range sig {
			t := typeName(a[i])
			if exp := map[rune]string{'s': "string", 'i': "int", 'l': "list", 'o': "object"}[c]; exp != "" && t != exp {
				return nil, fmt.Errorf("argumento %d de %s: esperava %s, recebi %s; uso: %s", i+1, fn, exp, t, Funcs[fn])
			}
		}
	}
	switch fn {
	case "env":
		if len(a) < 1 || len(a) > 2 || str(0) == "" {
			return nil, usage()
		}
		if v, ok := os.LookupEnv(str(0)); ok {
			return v, nil
		}
		if len(a) == 2 {
			return a[1], nil
		}
		return nil, fmt.Errorf("a variável de ambiente %s não está definida", str(0))
	case "secret":
		e.eng.addSecret(Text(a[0]))
		return a[0], nil
	case "file":
		b, err := os.ReadFile(e.path(str(0)))
		return string(b), err
	case "json":
		v, err := parseJSON([]byte(str(0)))
		if err != nil {
			return nil, fmt.Errorf("JSON inválido: %v", err)
		}
		return v, nil
	case "to_json":
		b, err := marshal(a[0])
		return string(b), err
	case "uuid":
		b := make([]byte, 16)
		rand.Read(b)
		b[6], b[8] = b[6]&15|64, b[8]&63|128
		return fmt.Sprintf("%x-%x-%x-%x-%x", b[:4], b[4:6], b[6:8], b[8:10], b[10:]), nil
	case "now":
		return time.Now().UTC().Format(time.RFC3339Nano), nil
	case "unix":
		return time.Now().Unix(), nil
	case "random_int":
		lo, hi := a[0].(int64), a[1].(int64)
		if hi < lo {
			return nil, usage()
		}
		n, _ := rand.Int(rand.Reader, big.NewInt(hi-lo+1))
		return lo + n.Int64(), nil
	case "random_string":
		n := a[0].(int64)
		if n < 0 || n > 1<<20 {
			return nil, usage()
		}
		b := make([]byte, n)
		rand.Read(b)
		for i := range b {
			b[i] = "abcdefghijklmnopqrstuvwxyz0123456789"[int(b[i])%36]
		}
		return string(b), nil
	case "len":
		if n, ok := a[0].(int64); ok {
			return lenC{n}, nil
		}
		if s, ok := a[0].(Shape); ok {
			return lenC{s}, nil
		}
		n, ok := length(a[0])
		if !ok {
			return nil, usage()
		}
		return n, nil
	case "contains":
		switch len(a) {
		case 1:
			return containsC{a[0]}, nil
		case 2:
			return containsVal(a[0], a[1]), nil
		}
		return nil, usage()
	case "exact":
		c := *a[0].(*Object)
		c.Exact = true
		return &c, nil
	case "upper":
		return strings.ToUpper(str(0)), nil
	case "lower":
		return strings.ToLower(str(0)), nil
	case "trim":
		return strings.TrimSpace(str(0)), nil
	case "split":
		l := []any{}
		for _, s := range strings.Split(str(0), str(1)) {
			l = append(l, s)
		}
		return l, nil
	case "join":
		var p []string
		for _, x := range a[0].([]any) {
			p = append(p, Text(x))
		}
		return strings.Join(p, str(1)), nil
	case "replace":
		return strings.ReplaceAll(str(0), str(1), str(2)), nil
	case "find":
		re, err := compileRE(str(1))
		if err != nil {
			return nil, err
		}
		m := re.FindStringSubmatch(str(0))
		if m == nil {
			return nil, nil
		}
		if len(m) > 1 {
			return m[1], nil
		}
		return m[0], nil
	case "keys":
		l := []any{}
		for _, k := range a[0].(*Object).Keys {
			l = append(l, k)
		}
		return l, nil
	case "pluck":
		l := []any{}
		for i, x := range a[0].([]any) {
			v, err := get(lang.Pos{}, x, str(1))
			if err != nil {
				return nil, fmt.Errorf("item %d: %v", i, err)
			}
			l = append(l, v)
		}
		return l, nil
	case "sum":
		var t any = int64(0)
		for _, x := range a[0].([]any) {
			v, err := binop("+", t, x, nil)
			if err != nil {
				return nil, err
			}
			t = v
		}
		return t, nil
	case "sort":
		l := append([]any{}, a[0].([]any)...)
		for i := 1; i < len(l); i++ {
			for j := i; j > 0; j-- {
				c, ok := compare(l[j-1], l[j])
				if !ok {
					return nil, fmt.Errorf("sort: tipos misturados")
				}
				if c <= 0 {
					break
				}
				l[j-1], l[j] = l[j], l[j-1]
			}
		}
		return l, nil
	case "range":
		l := []any{}
		if a[0].(int64) > 1e6 {
			return nil, fmt.Errorf("range: máximo de 1 milhão")
		}
		for i := int64(0); i < a[0].(int64); i++ {
			l = append(l, i)
		}
		return l, nil
	case "int":
		switch x := a[0].(type) {
		case int64:
			return x, nil
		case float64:
			return int64(x), nil
		case string:
			n, err := strconv.ParseInt(strings.TrimSpace(x), 10, 64)
			if err != nil {
				return nil, fmt.Errorf("%q não é um inteiro", x)
			}
			return n, nil
		}
		return nil, usage()
	case "number":
		if _, ok := num(a[0]); ok {
			return a[0], nil
		}
		f, err := strconv.ParseFloat(strings.TrimSpace(str(0)), 64)
		if err != nil {
			return nil, fmt.Errorf("%q não é um número", Text(a[0]))
		}
		return f, nil
	case "string":
		return Text(a[0]), nil
	case "base64":
		return base64.StdEncoding.EncodeToString([]byte(str(0))), nil
	case "base64_decode":
		b, err := base64.StdEncoding.DecodeString(str(0))
		return string(b), err
	case "url_encode":
		return url.QueryEscape(str(0)), nil
	case "sha256":
		h := sha256.Sum256([]byte(str(0)))
		return hex.EncodeToString(h[:]), nil
	case "hmac_sha256":
		h := hmac.New(sha256.New, []byte(str(0)))
		h.Write([]byte(str(1)))
		return hex.EncodeToString(h.Sum(nil)), nil
	}
	return nil, fmt.Errorf("a função `%s` não existe", fn)
}

func (e *Env) dir() string { return filepath.Dir(e.mod.File.Path) }
func (e *Env) path(p string) string {
	if filepath.IsAbs(p) {
		return p
	}
	return filepath.Join(e.dir(), filepath.FromSlash(p))
}
