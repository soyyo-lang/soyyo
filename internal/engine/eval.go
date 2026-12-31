package engine

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/soyyo-lang/soyyo/internal/i18n"
	"github.com/soyyo-lang/soyyo/internal/lang"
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
	dice   *dice
}

func (e *Env) child() *Env { return &Env{map[string]any{}, e, e.mod, e.eng, e.dice} }

// with é um escopo novo com outra fonte de sorteios.
func (e *Env) with(d *dice) *Env { c := e.child(); c.dice = d; return c }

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

// evalErr é um erro do catálogo com a posição no arquivo.
type evalErr struct {
	lang.Pos
	x       *i18n.Error
	missing bool // campo ou item inexistente: ?? cobre
}

func (e *evalErr) Error() string { return e.x.Text }
func (e *evalErr) Unwrap() error { return e.x }

func fail(p lang.Pos, code string, kv ...any) error {
	return &evalErr{Pos: p, x: i18n.E(code, kv...)}
}

func wrap(p lang.Pos, err error) error {
	var e *evalErr
	if err == nil || errors.As(err, &e) {
		return err
	}
	var x *i18n.Error
	if errors.As(err, &x) {
		return &evalErr{Pos: p, x: x}
	}
	return &evalErr{Pos: p, x: explain(err)}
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
		if x.Type {
			return typeC(x.Name), nil
		}
		if v, ok := e.lookup(x.Name); ok {
			if m, ok := v.(*Module); ok && m.File.Root != "" { // expect { body: pedido }: a raiz do esquema
				return m.vars[m.File.Root], nil
			}
			return v, nil
		}
		if slices.Contains(typeNames, x.Name) {
			return typeC(x.Name), nil
		}
		return nil, fail(x.Pos, "name.undefined", "name", x.Name)
	case *lang.Select:
		if id, ok := x.X.(*lang.Ident); ok {
			if v, ok := e.lookup(id.Name); ok {
				if m, ok := v.(*Module); ok {
					return get(x.Pos, m, x.Name)
				}
			}
		}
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
			return nil, fail(x.Pos, "index.type", "type", kind(i))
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
		if x.Fn == "secret" && err == nil {
			if c, ok := v.(secretC); ok {
				c.pos = x.Pos
				v = c
			} else if _, lit := x.Args[0].(*lang.Lit); !lit { // o texto escrito ali já teve o aviso do verificador
				e.eng.tooShort(v, x.Pos)
			}
		}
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
			return nil, fail(x.Pos, "op.negate", "type", kind(v))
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
				return nil, fail(x.Pos, "regex.not_text", "op", x.Op)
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
	case *lang.Rule:
		return e.rule(x)
	}
	return nil, fmt.Errorf("unknown expression %T", x)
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
	r, err := member(p, v, k)
	return unref(r), err
}

func member(p lang.Pos, v any, k string) (any, error) {
	miss := func(code string, kv ...any) *evalErr { return &evalErr{p, i18n.E(code, kv...), true} }
	switch x := v.(type) {
	case *Module:
		if r, ok := x.vars[k]; ok {
			return r, nil
		}
		return nil, fail(p, "module.no_member", "name", k, "module", x.File.Name, "members", strings.Join(sortedKeys(x.vars), ", "))
	case *Object:
		if r, ok := x.M[k]; ok {
			return r, nil
		}
		e := miss("field.missing", "field", k, "fields", clip(strings.Join(x.Keys, ", "), 200))
		if n := lang.Nearest(k, x.Keys); n != "" {
			e.x.Hint = i18n.T("did_you_mean", "name", n)
		}
		return nil, e
	case []any:
		i, err := strconv.Atoi(k)
		if err != nil {
			return nil, miss("index.not_number", "index", k, "count", items(len(x)))
		}
		if i < 0 {
			i += len(x)
		}
		if i < 0 || i >= len(x) {
			return nil, miss("index.out_of_range", "index", k, "count", items(len(x)))
		}
		return x[i], nil
	case nil:
		return nil, miss("field.of_null", "field", k)
	}
	return nil, miss("field.of_type", "field", k, "type", kind(v), "value", clip(Repr(v), 80))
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
			return nil, fail(x.Pos, "op.needs_bool", "op", x.Op, "type", kind(l), "single", x.Op[:1])
		}
		if a == (x.Op == "||") {
			return a, nil
		}
		r, err := e.eval(x.R)
		if err != nil {
			return nil, err
		}
		if _, ok := r.(bool); !ok {
			return nil, fail(x.Pos, "op.needs_bool", "op", x.Op, "type", kind(r), "single", x.Op[:1])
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
		reveal(r, l)
		d, _ := Match(r, l, "", x.Pos)
		return len(d) == 0, nil
	case "in":
		if _, ok := r.([]any); !ok {
			return nil, fail(x.Pos, "op.in_needs_list", "type", kind(r))
		}
		return containsVal(r, l), nil
	}
	v, err := binop(x.Op, l, r, nil)
	return v, wrap(x.Pos, err)
}

func binop(op string, l, r any, _ any) (any, error) {
	bad := func() error { return i18n.E("op.types", "left", kind(l), "op", op, "right", kind(r)) }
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
		return nil, i18n.E("op.concat", "type", kind(r))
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
	if _, ok := r.(time.Duration); ok && op == "*" { // 60 * 24h é o mesmo que 24h * 60
		if _, ok := num(l); ok {
			l, r = r, l
		}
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
		return nil, i18n.E("op.div_zero")
	}
	if q := a / b; q == float64(int64(q)) {
		return int64(q), nil
	}
	return a / b, nil
}

// funcNames são todas as funções; o uso de cada uma está em function.* no catálogo.
var funcNames = []string{"env", "secret", "file", "json", "to_json", "uuid", "now", "unix", "random_int", "random_string", "fake", "one_of", "format", "check_digits", "len", "contains", "exact", "upper", "lower", "trim",
	"split", "join", "replace", "find", "keys", "pluck", "sum", "sort", "range", "int", "number", "string", "base64", "base64_decode", "url_encode", "sha256", "hmac_sha256"}

// funcSigs são os argumentos de cada função: s texto, i inteiro, l lista, o objeto, a qualquer um. As que faltam aceitam várias formas.
var funcSigs = map[string]string{"file": "s", "json": "s", "to_json": "a", "secret": "a", "uuid": "", "unix": "",
	"random_int": "ii", "random_string": "i", "upper": "s", "lower": "s", "trim": "s", "split": "ss", "join": "ls", "replace": "sss",
	"find": "ss", "keys": "o", "pluck": "ls", "sum": "l", "sort": "l", "range": "i", "int": "a", "number": "a", "string": "a",
	"one_of": "l", "format": "sa", "check_digits": "ao", "base64": "s", "base64_decode": "s", "url_encode": "s", "sha256": "s", "hmac_sha256": "ss", "exact": "o", "len": "a"}

func funcUsage(n string) string { return i18n.T("function." + n) }

func (e *Env) call(fn string, a []any) (any, error) {
	usage := func() error { return i18n.E("function.usage", "name", fn, "usage", funcUsage(fn)) }
	str := func(i int) string {
		if i < len(a) {
			s, _ := a[i].(string)
			return s
		}
		return ""
	}
	if sig, ok := funcSigs[fn]; ok {
		if len(a) != len(sig) {
			return nil, usage()
		}
		for i, c := range sig {
			if exp := map[rune]string{'s': "string", 'i': "int", 'l': "list", 'o': "object"}[c]; exp != "" && typeName(a[i]) != exp && !(fn == "exact" && describesObject(a[i])) {
				return nil, i18n.E("function.argument", "n", i+1, "name", fn, "want", i18n.T("kind."+exp), "type", kind(a[i]), "usage", funcUsage(fn))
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
		return nil, i18n.E("env.missing", "name", str(0))
	case "secret":
		return e.secret(a[0])
	case "file":
		b, err := os.ReadFile(e.path(str(0)))
		if os.IsNotExist(err) {
			return nil, i18n.E("file.not_found", "path", filepath.ToSlash(e.path(str(0))))
		}
		return string(b), err
	case "json":
		v, err := parseJSON([]byte(str(0)))
		if err != nil {
			return nil, i18n.E("json.invalid", "err", err)
		}
		return v, nil
	case "to_json":
		b, err := marshal(a[0])
		return string(b), err
	case "uuid":
		return e.dice.uuid(), nil
	case "now":
		var d time.Duration
		if len(a) > 1 {
			return nil, usage()
		}
		if len(a) == 1 {
			var ok bool
			if d, ok = a[0].(time.Duration); !ok {
				return nil, i18n.E("function.argument", "n", 1, "name", fn, "want", i18n.T("kind.duration"), "type", kind(a[0]), "usage", funcUsage(fn))
			}
		}
		return time.Now().Add(d).UTC().Format(time.RFC3339Nano), nil
	case "unix":
		return time.Now().Unix(), nil
	case "random_int":
		lo, hi := a[0].(int64), a[1].(int64)
		if hi < lo {
			return nil, usage()
		}
		return e.dice.between(lo, hi), nil
	case "random_string":
		n := a[0].(int64)
		if n < 0 || n > 1<<20 {
			return nil, usage()
		}
		return e.dice.from(alnum, int(n)), nil
	case "fake":
		if len(a) < 1 || len(a) > 2 {
			return nil, usage()
		}
		var set *Object
		if len(a) == 2 {
			var ok bool
			if set, ok = a[1].(*Object); !ok {
				return nil, i18n.E("function.argument", "n", 2, "name", fn, "want", i18n.T("kind.object"), "type", kind(a[1]), "usage", funcUsage(fn))
			}
		}
		return fake(a[0], set, e.dice, e.eng.day)
	case "one_of":
		return newOneOf(a[0].([]any))
	case "format":
		return format(str(0), a[1])
	case "check_digits":
		return newDigits(a[0], a[1].(*Object))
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
		if o, ok := a[0].(*Object); ok {
			c := *o
			c.Exact = true
			return &c, nil
		}
		return andC{a[0], onlyC{a[0]}}, nil // uma soma de formas, como api.Order & { status: "paid" }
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
				return nil, i18n.E("function.item", "n", i, "err", err)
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
					return nil, i18n.E("function.sort_mixed")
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
			return nil, i18n.E("function.range_max")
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
				return nil, i18n.E("number.invalid", "value", x, "want", i18n.T("kind.int"))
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
			return nil, i18n.E("number.invalid", "value", Text(a[0]), "want", i18n.T("kind.number"))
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
	return nil, i18n.E("function.unknown", "name", fn)
}

func (e *Env) dir() string { return filepath.Dir(e.mod.File.Path) }
func (e *Env) path(p string) string {
	if filepath.IsAbs(p) {
		return p
	}
	return filepath.Join(e.dir(), filepath.FromSlash(p))
}
