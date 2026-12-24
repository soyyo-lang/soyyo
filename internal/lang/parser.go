package lang

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

type parser struct {
	src  string
	toks []Token
	i    int
	doc  string
}

// Parse lê um arquivo. Erros são sempre *Diag.
func Parse(path, src string) (f *File, err error) {
	defer func() {
		if r := recover(); r != nil {
			d, ok := r.(*Diag)
			if !ok {
				panic(r)
			}
			err = d
		}
	}()
	p := newParser(src, Pos{File: path, Line: 1, Col: 1})
	return p.file(path), nil
}

func newParser(src string, at Pos) *parser {
	all, err := Lex(src, at)
	if err != nil {
		panic(err)
	}
	toks := all[:0:0]
	for _, t := range all {
		if t.Kind != COMMENT {
			toks = append(toks, t)
		}
	}
	return &parser{src: src, toks: toks}
}

// Load lê o arquivo e, recursivamente, tudo o que ele importa com use.
func Load(path string) (*File, error) { return LoadWith(path, os.ReadFile) }

// LoadWith permite ler de outro lugar, como dos arquivos ainda não salvos em um editor.
func LoadWith(path string, read func(string) ([]byte, error)) (*File, error) {
	return load(path, read, map[string]*File{}, nil)
}

func load(path string, read func(string) ([]byte, error), cache map[string]*File, stack []string) (*File, error) {
	abs, _ := filepath.Abs(path)
	if f, ok := cache[abs]; ok && f != nil {
		return f, nil
	}
	b, err := read(path)
	if err != nil {
		return nil, err
	}
	f, err := Parse(path, strings.ReplaceAll(string(b), "\r\n", "\n"))
	if err != nil {
		return nil, err
	}
	stack = append(stack, abs)
	for _, u := range f.Uses {
		up := u.Path
		if !filepath.IsAbs(up) {
			up = filepath.Join(filepath.Dir(path), filepath.FromSlash(up))
		}
		ua, _ := filepath.Abs(up)
		for _, s := range stack {
			if s == ua {
				return nil, &Diag{Pos: u.Pos, Msg: "importação circular de " + u.Path}
			}
		}
		if u.Mod, err = load(up, read, cache, stack); err != nil {
			if os.IsNotExist(err) {
				return nil, &Diag{Pos: u.Pos, Msg: "arquivo não encontrado: " + u.Path, Hint: "o caminho é relativo a este arquivo"}
			}
			return nil, err
		}
	}
	cache[abs] = f
	return f, nil
}

func (p *parser) cur() Token { return p.toks[p.i] }
func (p *parser) peek(n int) Token {
	if p.i+n >= len(p.toks) {
		return p.toks[len(p.toks)-1]
	}
	return p.toks[p.i+n]
}
func (p *parser) fail(t Token, hint, f string, a ...any) {
	panic(&Diag{Pos: t.Pos, Msg: fmt.Sprintf(f, a...), Hint: hint})
}
func (p *parser) isOp(s string) bool { t := p.cur(); return t.Kind == OP && t.Text == s }
func (p *parser) isID(s string) bool { t := p.cur(); return t.Kind == IDENT && t.Text == s }
func (p *parser) accept(s string) bool {
	if p.isOp(s) || p.isID(s) {
		p.i++
		return true
	}
	return false
}
func show(t Token) string {
	switch t.Kind {
	case EOF:
		return "fim do arquivo"
	case NL:
		return "fim da linha"
	}
	return "`" + t.Text + "`"
}
func (p *parser) expect(s, where string) Token {
	t := p.cur()
	if !p.accept(s) {
		p.fail(t, "", "esperava `%s` %s, encontrei %s", s, where, show(t))
	}
	return t
}
func (p *parser) ident(what string) Token {
	t := p.cur()
	if t.Kind != IDENT {
		p.fail(t, "", "esperava %s, encontrei %s", what, show(t))
	}
	p.i++
	return t
}
func (p *parser) skipNL() {
	for p.cur().Kind == NL {
		p.i++
	}
}
func (p *parser) endStmt() {
	t := p.cur()
	if t.Kind == NL || t.Kind == EOF || p.isOp("}") {
		return
	}
	if p.accept(",") {
		return
	}
	p.fail(t, "coloque uma instrução por linha", "não esperava %s aqui", show(t))
}
func (p *parser) srcFrom(start int) string {
	return strings.TrimSpace(p.src[p.toks[start].Start:p.toks[p.i-1].End])
}
func (p *parser) plainStr(what string) string {
	t := p.cur()
	if t.Kind != STRING {
		p.fail(t, "", "esperava %s entre aspas, encontrei %s", what, show(t))
	}
	p.i++
	s := ""
	for _, x := range t.Parts {
		if x.Expr != "" {
			p.fail(t, "", "%s não aceita ${...}", what)
		}
		s += x.Lit
	}
	return s
}

func (p *parser) file(path string) *File {
	f := &File{Path: path, Src: p.src}
	for {
		p.skipNL()
		t := p.cur()
		if t.Kind == EOF {
			break
		}
		if t.Kind != IDENT {
			p.fail(t, "", "não esperava %s no nível do arquivo", show(t))
		}
		p.i++
		switch t.Text {
		case "suite":
			f.Name = p.plainStr("o nome da suite")
			if p.isOp("{") {
				f.SuiteMeta = p.fields()
			}
		case "use":
			u := &Use{Pos: t.Pos, Path: p.plainStr("o caminho do módulo")}
			if p.accept("as") {
				u.As = p.ident("o nome do módulo").Text
			} else {
				u.As = strings.TrimSuffix(filepath.Base(u.Path), filepath.Ext(u.Path))
			}
			f.Uses = append(f.Uses, u)
		case "var", "let", "plugin":
			n := p.ident("um nome")
			p.expect("=", "depois de "+n.Text)
			p.skipNL()
			if t.Text == "let" && p.atStep() {
				p.fail(p.cur(), "mova para dentro de before { }", "passos não rodam no nível do arquivo")
			}
			v := &VarDecl{Pos: n.Pos, Name: n.Text, Val: p.expr(), Override: t.Text == "var"}
			if t.Text == "plugin" {
				f.Plugins = append(f.Plugins, v)
			} else {
				f.Vars = append(f.Vars, v)
			}
		case "component":
			c := &Component{Pos: t.Pos, Name: p.ident("o nome do componente").Text}
			p.expect("(", "com os parâmetros do componente")
			p.skipNL()
			for !p.accept(")") {
				n := p.ident("o nome do parâmetro")
				par := Param{Pos: n.Pos, Name: n.Text}
				if p.accept("=") {
					par.Default = p.expr()
				}
				c.Params = append(c.Params, par)
				p.skipNL()
				if !p.accept(",") && !p.isOp(")") {
					p.fail(p.cur(), "", "esperava `,` ou `)` nos parâmetros, encontrei %s", show(p.cur()))
				}
				p.skipNL()
			}
			var meta []*Field
			c.Body, meta = p.body()
			for _, m := range meta {
				if m.Path[0] != "doc" {
					panic(&Diag{Pos: m.Pos, Msg: "campo `" + strings.Join(m.Path, ".") + "` não existe em componente", Hint: "só `doc` é aceito"})
				}
				if l, ok := m.Val.(*Lit); ok {
					c.Doc, _ = l.V.(string)
				}
			}
			f.Components = append(f.Components, c)
		case "before", "after":
			each := p.accept("each")
			b, meta := p.body()
			if len(meta) > 0 {
				panic(&Diag{Pos: meta[0].Pos, Msg: "`" + t.Text + "` não aceita campos, só passos"})
			}
			dst := map[string]*[]Stmt{"beforefalse": &f.Before, "beforetrue": &f.BeforeEach, "afterfalse": &f.After, "aftertrue": &f.AfterEach}[fmt.Sprint(t.Text, each)]
			*dst = append(*dst, b...)
		case "scenario":
			s := &Scenario{Pos: t.Pos}
			if p.cur().Kind != STRING {
				p.fail(p.cur(), `ex.: scenario "cria pedido" { ... }`, "esperava o nome do cenário entre aspas, encontrei %s", show(p.cur()))
			}
			st := p.i
			s.Name = p.strExpr()
			s.NameSrc = unquote(p.srcFrom(st))
			s.For = p.forClause()
			s.Body, s.Meta = p.body()
			f.Scenarios = append(f.Scenarios, s)
		default:
			p.fail(t, suggest(t.Text, []string{"suite", "use", "var", "let", "plugin", "component", "before", "after", "scenario"}),
				"`%s` não é uma declaração de arquivo", t.Text)
		}
		p.endStmt()
	}
	if f.Name == "" {
		f.Name = strings.TrimSuffix(filepath.Base(path), filepath.Ext(path))
	}
	return f
}

func unquote(s string) string { return strings.Trim(s, `"'`) }

func (p *parser) forClause() *For {
	if !p.accept("for") {
		return nil
	}
	v := p.ident("a variável do for").Text
	p.expect("in", "no for")
	return &For{Var: v, In: p.expr()}
}

func (p *parser) body() ([]Stmt, []*Field) {
	open := p.expect("{", "para abrir o bloco")
	var out []Stmt
	var meta []*Field
	for {
		for p.cur().Kind == NL || p.isOp(",") {
			p.i++
		}
		if p.accept("}") {
			return out, meta
		}
		t := p.cur()
		if t.Kind == EOF {
			p.fail(open, "", "este `{` nunca é fechado")
		}
		if n := p.peek(1); t.Kind == IDENT && n.Kind == OP && (n.Text == ":" || n.Text == "=") {
			if n.Text == "=" {
				p.fail(t, "para guardar um valor escreva: let "+t.Text+" = ...", "atribuição sem let")
			}
			meta = append(meta, p.field())
		} else if t.Kind == IDENT && t.Text == "perf" && n.Kind == OP && n.Text == "{" {
			meta = append(meta, p.field())
		} else {
			out = append(out, p.stmt())
		}
		p.endStmt()
	}
}

// atStep diz se a posição atual começa um passo: nome(.nome)* seguido de texto, { ou for.
func (p *parser) atStep() bool {
	if p.cur().Kind != IDENT {
		return false
	}
	n := 1
	for p.peek(n).Kind == OP && p.peek(n).Text == "." && p.peek(n+1).Kind == IDENT {
		n += 2
	}
	t := p.peek(n)
	return t.Kind == STRING || t.Kind == OP && t.Text == "{" || t.Kind == IDENT && t.Text == "for"
}

func (p *parser) stmt() Stmt {
	t := p.cur()
	if t.Kind != IDENT {
		p.fail(t, "", "esperava um passo, encontrei %s", show(t))
	}
	switch t.Text {
	case "let":
		p.i++
		n := p.ident("o nome da variável")
		p.expect("=", "depois de "+n.Text)
		p.skipNL()
		l := &Let{Pos: n.Pos, Name: n.Text}
		if p.atStep() {
			l.Step = p.step()
		} else {
			l.Val = p.expr()
		}
		return l
	case "check":
		p.i++
		st := p.i
		c := &Check{Pos: t.Pos, Cond: p.expr()}
		c.Src = p.srcFrom(st)
		if p.accept(",") {
			p.skipNL()
			c.Msg = p.expr()
		}
		return c
	case "parallel", "after":
		if p.peek(1).Kind == OP && p.peek(1).Text == "{" {
			p.i++
			b, meta := p.body()
			if len(meta) > 0 {
				panic(&Diag{Pos: meta[0].Pos, Msg: "`" + t.Text + "` só aceita passos"})
			}
			if t.Text == "after" {
				return &Defer{t.Pos, b}
			}
			return &Parallel{t.Pos, b}
		}
	case "return":
		p.i++
		return &Return{t.Pos, p.expr()}
	case "log":
		p.i++
		return &Log{t.Pos, p.expr()}
	}
	if !p.atStep() {
		p.fail(t, suggest(t.Text, []string{"let", "check", "parallel", "after", "return", "log"}), "não entendi `%s`: um passo tem a forma  acao \"descrição\" { ... }", t.Text)
	}
	return p.step()
}

func (p *parser) step() *Step {
	t := p.ident("a ação")
	s := &Step{Pos: t.Pos, Action: []string{t.Text}}
	for p.accept(".") {
		s.Action = append(s.Action, p.ident("o nome do componente").Text)
	}
	if p.cur().Kind == STRING {
		st := p.i
		s.Desc = p.strExpr()
		s.DescSrc = unquote(p.srcFrom(st))
	}
	s.For = p.forClause()
	if p.isOp("{") {
		s.Fields = p.fields()
	}
	return s
}

func (p *parser) fields() []*Field {
	open := p.expect("{", "")
	var out []*Field
	for {
		for p.cur().Kind == NL || p.isOp(",") {
			p.i++
		}
		if p.accept("}") {
			return out
		}
		if p.cur().Kind == EOF {
			p.fail(open, "", "este `{` nunca é fechado")
		}
		f := p.field()
		for _, o := range out {
			if strings.Join(o.Path, "\x00") == strings.Join(f.Path, "\x00") {
				panic(&Diag{Pos: f.Pos, Msg: "campo repetido: " + strings.Join(f.Path, ".")})
			}
		}
		out = append(out, f)
		p.endStmt()
	}
}

func (p *parser) field() *Field {
	t := p.cur()
	f := &Field{Pos: t.Pos}
	key := func() {
		k := p.cur()
		switch {
		case k.Kind == IDENT || k.Kind == VALUE:
			f.Path = append(f.Path, k.Text)
			p.i++
		case k.Kind == STRING:
			f.Path = append(f.Path, p.plainStr("a chave"))
		default:
			p.fail(k, "", "esperava o nome de um campo, encontrei %s", show(k))
		}
	}
	key()
	for p.accept(".") {
		key()
	}
	f.Optional = p.accept("?")
	if !p.isOp("{") && !p.accept(":") && !p.accept("=") {
		hint := "escreva  " + strings.Join(f.Path, ".") + ": valor"
		if p.isOp("-") {
			hint = `chaves com hífen precisam de aspas, ex.: "content-type": ...`
		}
		p.fail(p.cur(), hint, "esperava `:` depois de `%s`, encontrei %s", strings.Join(f.Path, "."), show(p.cur()))
	}
	p.skipNL()
	st := p.i
	f.Val = p.expr()
	f.Src = p.srcFrom(st)
	return f
}

// ---- expressões, da menor para a maior precedência ----

var levels = [][]string{{"??"}, {"||"}, {"&&"}, {"is"}, {"|"}, {"&"}, {"==", "!=", "<=", ">=", "<", ">", "=~", "!~", "in"}, {"+", "-"}, {"*", "/"}}

func (p *parser) expr() Expr { return p.bin(0) }

func (p *parser) bin(lv int) Expr {
	if lv == len(levels) {
		return p.unary()
	}
	st := p.i
	var l Expr
	if t := p.cur(); lv == 6 && t.Kind == OP && (contains(levels[6], t.Text)) { // restrição: >0, !="", =~"re"
		p.i++
		l = &Unary{t.Pos, t.Text, p.bin(7)}
		return l
	}
	l = p.bin(lv + 1)
	for {
		save := p.i
		if p.cur().Kind == NL { // a linha seguinte pode começar com & | && || ??
			p.skipNL()
			t := p.cur()
			if !(t.Kind == OP && contains([]string{"&", "|", "&&", "||", "??"}, t.Text) && contains(levels[lv], t.Text)) {
				p.i = save
				return l
			}
		}
		t := p.cur()
		if (t.Kind != OP && t.Kind != IDENT) || !contains(levels[lv], t.Text) {
			p.i = save
			return l
		}
		lsrc := p.srcFrom(st)
		p.i++
		p.skipNL()
		rs := p.i
		r := p.bin(lv + 1)
		l = &Binary{t.Pos, t.Text, l, r, lsrc, p.srcFrom(rs)}
	}
}

func contains(l []string, s string) bool {
	for _, x := range l {
		if x == s {
			return true
		}
	}
	return false
}

func (p *parser) unary() Expr {
	t := p.cur()
	if p.accept("-") || p.accept("!") {
		return &Unary{t.Pos, t.Text, p.unary()}
	}
	return p.postfix(p.primary())
}

func (p *parser) postfix(x Expr) Expr {
	for {
		t := p.cur()
		switch {
		case p.accept("."):
			n := p.cur()
			if n.Kind != IDENT && n.Kind != VALUE && n.Kind != STRING {
				p.fail(n, "", "esperava o nome de um campo depois de `.`, encontrei %s", show(n))
			}
			if n.Kind == STRING {
				x = &Select{n.Pos, x, p.plainStr("o campo")}
				continue
			}
			p.i++
			for _, part := range strings.Split(n.Text, ".") { // .0.1 é lido como um número só
				x = &Select{n.Pos, x, part}
			}
		case p.accept("["):
			p.skipNL()
			i := p.expr()
			p.skipNL()
			p.expect("]", "")
			x = &Index{t.Pos, x, i}
		default:
			return x
		}
	}
}

func (p *parser) strExpr() Expr {
	t := p.cur()
	p.i++
	if len(t.Parts) == 0 {
		return &Lit{t.Pos, ""}
	}
	if len(t.Parts) == 1 && t.Parts[0].Expr == "" {
		return &Lit{t.Pos, t.Parts[0].Lit}
	}
	in := &Interp{Pos: t.Pos}
	for _, x := range t.Parts {
		if x.Expr == "" {
			in.Parts = append(in.Parts, &Lit{t.Pos, x.Lit})
			continue
		}
		sub := newParser(x.Expr, x.Pos)
		sub.skipNL()
		e := sub.expr()
		sub.skipNL()
		if sub.cur().Kind != EOF {
			sub.fail(sub.cur(), "", "não esperava %s dentro de ${...}", show(sub.cur()))
		}
		in.Parts = append(in.Parts, e)
	}
	return in
}

func (p *parser) primary() Expr {
	t := p.cur()
	switch t.Kind {
	case VALUE:
		p.i++
		return &Lit{t.Pos, t.Val}
	case STRING:
		return p.strExpr()
	case IDENT:
		p.i++
		switch t.Text {
		case "true":
			return &Lit{t.Pos, true}
		case "false":
			return &Lit{t.Pos, false}
		case "null":
			return &Lit{t.Pos, nil}
		}
		if p.accept("(") {
			c := &Call{Pos: t.Pos, Fn: t.Text}
			p.skipNL()
			for !p.accept(")") {
				c.Args = append(c.Args, p.expr())
				p.skipNL()
				if !p.accept(",") && !p.isOp(")") {
					p.fail(p.cur(), "", "esperava `,` ou `)`, encontrei %s", show(p.cur()))
				}
				p.skipNL()
			}
			return c
		}
		return &Ident{t.Pos, t.Text}
	case OP:
		switch t.Text {
		case "(":
			p.i++
			p.skipNL()
			e := p.expr()
			p.skipNL()
			p.expect(")", "")
			return e
		case "{":
			return &Object{t.Pos, p.fields()}
		case "[":
			p.i++
			l := &List{Pos: t.Pos}
			p.skipNL()
			for !p.accept("]") {
				if p.accept("...") {
					l.Open = true
					if !p.isOp("]") && p.cur().Kind != NL {
						l.Rest = p.expr()
					}
					p.skipNL()
					p.accept(",")
					p.skipNL()
					p.expect("]", "logo depois de `...` (ele é sempre o último item)")
					break
				}
				l.Elems = append(l.Elems, p.expr())
				p.skipNL()
				if !p.accept(",") && !p.isOp("]") {
					p.fail(p.cur(), "", "esperava `,` ou `]` na lista, encontrei %s", show(p.cur()))
				}
				p.skipNL()
			}
			return l
		}
	}
	p.fail(t, "", "esperava um valor, encontrei %s", show(t))
	return nil
}

func suggest(s string, opts []string) string {
	best, bd := "", 3
	if len(s) <= 3 {
		bd = 2
	}
	if len(s) < 2 {
		return ""
	}
	for _, o := range opts {
		if d := dist(s, o); d < bd {
			best, bd = o, d
		}
	}
	if best == "" {
		return ""
	}
	return "você quis dizer `" + best + "`?"
}

// Suggest devolve uma dica do tipo "você quis dizer X?" ou texto vazio.
func Suggest(s string, opts []string) string { return suggest(s, opts) }

func dist(a, b string) int {
	ra, rb := []rune(strings.ToLower(a)), []rune(strings.ToLower(b))
	prev := make([]int, len(rb)+1)
	for j := range prev {
		prev[j] = j
	}
	for i, x := range ra {
		cur := []int{i + 1}
		for j, y := range rb {
			c := prev[j]
			if x != y {
				c++
			}
			cur = append(cur, min(c, prev[j+1]+1, cur[j]+1))
		}
		prev = cur
	}
	return prev[len(rb)]
}
