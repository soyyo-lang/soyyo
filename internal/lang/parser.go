package lang

import (
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/soyyo-lang/soyyo/internal/i18n"
)

type parser struct {
	src  string
	toks []Token
	i    int
	errs Diags
	seps []int     // vírgulas que separam itens entre chaves; onde há quebra de linha elas sobram
	ends []listEnd // listas, argumentos e parâmetros
}

type listEnd struct {
	last, comma, close int // posições em toks
	rest               bool
}

// Parse lê um arquivo e junta todos os erros que encontrar. O erro é sempre do tipo Diags.
func Parse(path, src string) (*File, error) {
	f, _, err := parse(path, src)
	return f, err
}

func parse(path, src string) (*File, *parser, error) {
	all, _, errs := lexAll(src, Pos{File: path, Line: 1, Col: 1})
	if len(errs) > 0 { // com texto ou número quebrado, os erros seguintes seriam só consequência
		return nil, nil, errs
	}
	p := newParser(src, all)
	f := p.file(path)
	if len(p.errs) > 0 {
		sort.SliceStable(p.errs, func(i, j int) bool {
			a, b := p.errs[i].Pos, p.errs[j].Pos
			return a.Line < b.Line || a.Line == b.Line && a.Col < b.Col
		})
		return nil, nil, p.errs
	}
	return f, p, nil
}

// try roda uma instrução; se ela falhar, guarda o erro e pula para a próxima.
func (p *parser) try(fn func()) {
	start := p.i
	defer func() {
		r := recover()
		if r == nil {
			return
		}
		d, ok := r.(*Diag)
		if !ok {
			panic(r)
		}
		// Depois de um bloco nunca fechado, o resto do arquivo não quer dizer nada.
		eof := d.Code == "syntax.unclosed_block" || d.Code == "syntax.missing_close"
		if len(p.errs) == 0 || !eof {
			p.errs = append(p.errs, d)
		}
		if eof {
			p.i = len(p.toks) - 1
			return
		}
		at := p.i
		p.i = start
		for n := 0; p.cur().Kind != EOF; p.i++ {
			t := p.cur()
			if t.Kind == OP && strings.Contains("{[(", t.Text) {
				n++
			} else if t.Kind == OP && strings.Contains("}])", t.Text) {
				// Só um } fecha o bloco de quem chamou. Um ] ou ) sem par não é de ninguém: parar nele seria
				// voltar ao mesmo ponto para sempre.
				if n == 0 && t.Text == "}" {
					return
				}
				n = max(n-1, 0)
			} else if t.Kind == NL && n == 0 && p.i >= at {
				return
			}
		}
	}()
	fn()
}

func newParser(src string, all []Token) *parser {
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
		if u.Path == "" {
			return nil, NewDiag(u.Pos, "module.no_path")
		}
		up := u.Path
		if !filepath.IsAbs(up) {
			up = filepath.Join(filepath.Dir(path), filepath.FromSlash(up))
		}
		ua, _ := filepath.Abs(up)
		for _, s := range stack {
			if s == ua {
				return nil, NewDiag(u.Pos, "module.cycle", "path", u.Path)
			}
		}
		if IsSchema(up) {
			u.Mod, err = f.schema(u, up, read)
		} else {
			u.Mod, err = load(up, read, cache, stack)
		}
		if err != nil {
			if st, e := os.Stat(up); os.IsNotExist(err) || e == nil && st.IsDir() {
				return nil, u.missing(up, e == nil)
			}
			return nil, err
		}
	}
	cache[abs] = f
	return f, nil
}

// missing explica um use que não leva a um arquivo.
func (u *Use) missing(up string, folder bool) *Diag {
	suggest := func(d *Diag, path string) *Diag {
		d.Fix, d.Hint = `"`+path+`"`, i18n.T("did_you_mean", "name", path)
		return d
	}
	d := NewDiag(u.Pos, "module.not_found", "path", u.Path, "full", filepath.ToSlash(up))
	// O engano mais comum: a extensão faz parte do caminho.
	if st, err := os.Stat(up + ".soyyo"); err == nil && !st.IsDir() && !strings.HasSuffix(u.Path, "/") {
		return suggest(d, u.Path+".soyyo")
	}
	dir := filepath.Dir(up)
	if folder {
		dir = up
	}
	var files []string
	l, _ := os.ReadDir(dir)
	for _, x := range l {
		if !x.IsDir() && strings.HasSuffix(x.Name(), ".soyyo") {
			files = append(files, x.Name())
		}
	}
	if folder {
		d := NewDiag(u.Pos, "module.is_folder", "path", u.Path)
		if len(files) > 0 {
			d.Hint = i18n.T("module.hint.files", "names", strings.Join(files[:min(len(files), 8)], ", "))
		}
		return d
	}
	if n := Nearest(filepath.Base(up), files); n != "" {
		return suggest(d, strings.TrimSuffix(u.Path, filepath.Base(up))+n)
	}
	return d
}

func (p *parser) cur() Token { return p.toks[p.i] }
func (p *parser) peek(n int) Token {
	if p.i+n >= len(p.toks) {
		return p.toks[len(p.toks)-1]
	}
	return p.toks[p.i+n]
}
func (p *parser) fail(t Token, code string, kv ...any) { panic(NewDiag(t.Pos, code, kv...)) }

// want é a falha mais comum: faltou algo. what é uma chave what.* do catálogo.
func (p *parser) want(what string, kv ...any) {
	t := p.cur()
	d := NewDiag(t.Pos, "syntax.expected", "what", i18n.T("what."+what, kv...), "found", show(t))
	if t.Kind == NL && p.i > 0 { // aponta para o fim do que foi escrito, não para a linha seguinte
		d.Pos = t.Pos
	}
	panic(d)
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
		return i18n.T("found.eof")
	case NL:
		return i18n.T("found.eol")
	}
	return "`" + t.Text + "`"
}
func (p *parser) expect(s, what string, kv ...any) Token {
	t := p.cur()
	if !p.accept(s) {
		p.want(what, kv...)
	}
	return t
}
func (p *parser) ident(what string) Token {
	t := p.cur()
	if t.Kind != IDENT {
		p.want(what)
	}
	p.i++
	return t
}
func (p *parser) skipNL() {
	for p.cur().Kind == NL {
		p.i++
	}
}

// gap passa pelo que separa dois itens entre chaves: quebras de linha e, no máximo, uma vírgula.
func (p *parser) gap(after bool) {
	seen := !after || p.toks[p.i-1].Kind == OP && p.toks[p.i-1].Text == ","
	for {
		if p.cur().Kind == NL {
			p.i++
			continue
		}
		if !p.isOp(",") {
			return
		}
		p.noExtraComma(seen)
		seen = true
		p.seps = append(p.seps, p.i)
		p.i++
	}
}

// sep passa pela vírgula depois de um item de lista e devolve onde o item acabou e onde ela está, ou -1.
func (p *parser) sep(end, what string) (last, comma int) {
	last, comma = p.i-1, -1
	p.skipNL()
	if p.accept(",") {
		comma = p.i - 1
	} else if !p.isOp(end) {
		p.want(what)
	}
	p.skipNL()
	return
}

func (p *parser) noExtraComma(extra bool) {
	if extra && p.isOp(",") {
		p.fail(p.cur(), "syntax.extra_comma")
	}
}

// closed guarda, para o formatador, o fim de uma lista: o último item e a vírgula depois dele, ou -1.
func (p *parser) closed(last, comma int, rest bool) {
	p.ends = append(p.ends, listEnd{last, comma, p.i - 1, rest})
}
func (p *parser) endStmt() {
	t := p.cur()
	if t.Kind == NL || t.Kind == EOF || p.isOp("}") {
		return
	}
	if p.accept(",") {
		p.seps = append(p.seps, p.i-1)
		return
	}
	if op := map[string]string{"and": "&&", "or": "||", "not": "!", "e": "&&", "ou": "||"}[t.Text]; op != "" && t.Kind == IDENT {
		p.fail(t, "syntax.word_operator", "word", t.Text, "op", op)
	}
	p.fail(t, "syntax.one_per_line", "found", show(t))
}
func (p *parser) srcFrom(start int) string {
	return strings.TrimSpace(p.src[p.toks[start].Start:p.toks[p.i-1].End])
}
func (p *parser) plainStr(what string) string {
	t := p.cur()
	if t.Kind != STRING {
		p.want(what)
	}
	p.i++
	s := ""
	for _, x := range t.Parts {
		if x.Expr != "" {
			p.fail(t, "syntax.no_interpolation", "what", i18n.T("what."+what))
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
		p.try(func() { p.declaration(f, t); p.endStmt() })
		if p.isOp("}") { // sobrou um }: já virou erro; segue adiante
			p.i++
		}
	}
	if f.Name == "" {
		f.Name = strings.TrimSuffix(filepath.Base(path), filepath.Ext(path))
	}
	return f
}

// declarations são as palavras que podem começar uma declaração de arquivo.
var declarations = []string{"suite", "use", "var", "let", "plugin", "component", "before", "after", "scenario"}

// foreign traduz palavras de outras ferramentas e linguagens para as daqui.
var foreign = map[string][2]string{
	"test": {"scenario", `scenario "..." { ... }`}, "it": {"scenario", `scenario "..." { ... }`}, "testcase": {"scenario", `scenario "..." { ... }`}, "specify": {"scenario", `scenario "..." { ... }`},
	"describe": {"suite", `suite "..."`}, "feature": {"suite", `suite "..."`}, "context": {"suite", `suite "..."`},
	"import": {"use", `use "lib/x.soyyo" as x`}, "include": {"use", `use "lib/x.soyyo" as x`}, "require": {"use", `use "lib/x.soyyo" as x`}, "from": {"use", `use "lib/x.soyyo" as x`},
	"func": {"component", "component name(a, b) { ... }"}, "function": {"component", "component name(a, b) { ... }"}, "def": {"component", "component name(a, b) { ... }"}, "fn": {"component", "component name(a, b) { ... }"}, "macro": {"component", "component name(a, b) { ... }"},
	"const": {"let", "let name = value"}, "set": {"let", "let name = value"}, "local": {"let", "let name = value"}, "locals": {"let", "let name = value"}, "variable": {"var", "var name = default"}, "vars": {"var", "var name = default"},
	"setup": {"before", "before { ... }"}, "beforeAll": {"before", "before { ... }"}, "teardown": {"after", "after { ... }"}, "afterAll": {"after", "after { ... }"}, "cleanup": {"after", "after { ... }"}, "defer": {"after", "after { ... }"}, "finally": {"after", "after { ... }"},
	"beforeEach": {"before each", "before each { ... }"}, "afterEach": {"after each", "after each { ... }"},
	"assert": {"check", "check a == b"}, "ensure": {"check", "check a == b"}, "should": {"check", "check a == b"}, "verify": {"check", "check a == b"},
	"print": {"log", `log "..."`}, "echo": {"log", `log "..."`}, "println": {"log", `log "..."`},
	"request": {"http", `http { get: "..." }`}, "fetch": {"http", `http { get: "..." }`}, "curl": {"http", `http { get: "..." }`}, "grpcurl": {"grpc", `grpc { url: "grpc://...", call: "package.Service/Method" }`},
	"shell": {"exec", `exec { cmd: "..." }`}, "bash": {"exec", `exec { cmd: "..." }`}, "command": {"exec", `exec { cmd: "..." }`}, "run": {"exec", `exec { cmd: "..." }`},
	"postgres": {"sql", `sql { url: "...", query: "..." }`}, "mongodb": {"mongo", `mongo { url: "mongodb://...", find: "..." }`}, "db": {"sql", `sql { url: "...", query: "..." }`},
	"while": {"for", "http for x in list { ... }"}, "loop": {"for", "http for x in list { ... }"}, "foreach": {"for", "http for x in list { ... }"}, "wait": {"eventually", "eventually: 10s"},
}

// Foreign explica uma palavra que existe em outras ferramentas, mas não aqui.
func Foreign(p Pos, name string) *Diag {
	if name == "if" || name == "else" || name == "unless" {
		return NewDiag(p, "syntax.no_if")
	}
	if x, ok := foreign[name]; ok {
		d := NewDiag(p, "syntax.foreign_word", "name", name, "example", x[1])
		if !strings.Contains(x[0], " ") && x[0] != "eventually" && x[0] != "for" {
			d.Fix = x[0]
		}
		return d
	}
	return nil
}

func (p *parser) declaration(f *File, t Token) {
	if p.isOp("}") {
		p.fail(t, "syntax.extra_close")
	}
	if t.Kind != IDENT {
		p.fail(t, "syntax.unexpected_top", "found", show(t))
	}
	p.i++
	{
		switch t.Text {
		case "suite":
			f.Name = p.plainStr("suite_name")
			if p.isOp("{") {
				f.SuiteMeta = p.fields()
			}
		case "use":
			u := &Use{Pos: p.cur().Pos, Path: p.plainStr("module_path")}
			if p.accept("as") {
				n := p.ident("module_name")
				u.As, u.AsPos = n.Text, n.Pos
			} else {
				u.As = strings.TrimSuffix(filepath.Base(u.Path), filepath.Ext(u.Path))
			}
			f.Uses = append(f.Uses, u)
		case "var", "let", "plugin":
			n := p.ident("name")
			p.expect("=", "equals", "name", n.Text)
			p.skipNL()
			if t.Text == "let" && p.atStep() {
				p.fail(p.cur(), "syntax.step_at_top")
			}
			v := &VarDecl{Pos: n.Pos, Name: n.Text, Val: p.expr(), Override: t.Text == "var"}
			if t.Text == "plugin" {
				f.Plugins = append(f.Plugins, v)
			} else {
				f.Vars = append(f.Vars, v)
			}
		case "component":
			n := p.ident("component_name")
			c := &Component{Pos: t.Pos, Name: n.Text, NamePos: n.Pos}
			p.expect("(", "params")
			p.skipNL()
			last, comma := -1, -1
			for !p.accept(")") {
				p.noExtraComma(true)
				n := p.ident("param_name")
				par := Param{Pos: n.Pos, Name: n.Text}
				if p.accept("=") {
					par.Default = p.expr()
				}
				c.Params = append(c.Params, par)
				last, comma = p.sep(")", "params_sep")
			}
			p.closed(last, comma, false)
			var meta []*Field
			c.Body, meta = p.body()
			for _, m := range meta {
				if m.Path[0] != "doc" {
					panic(NewDiag(m.Pos, "component.unknown_field", "field", strings.Join(m.Path, ".")))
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
				panic(NewDiag(meta[0].Pos, "syntax.block_no_fields", "block", t.Text, "field", strings.Join(meta[0].Path, ".")))
			}
			dst := &f.Before
			switch {
			case t.Text == "before" && each:
				dst = &f.BeforeEach
			case t.Text == "after" && each:
				dst = &f.AfterEach
			case t.Text == "after":
				dst = &f.After
			}
			*dst = append(*dst, b...)
		case "scenario":
			s := &Scenario{Pos: t.Pos}
			if p.cur().Kind != STRING {
				p.fail(p.cur(), "syntax.scenario_name", "found", show(p.cur()))
			}
			st := p.i
			s.Name = p.strExpr()
			s.NameSrc = unquote(p.srcFrom(st))
			s.For = p.forClause()
			s.Body, s.Meta = p.body()
			f.Scenarios = append(f.Scenarios, s)
		default:
			if d := Foreign(t.Pos, t.Text); d != nil {
				panic(d)
			}
			p.i--
			if p.atStep() && Nearest(t.Text, declarations) == "" {
				p.fail(t, "syntax.step_at_top")
			}
			panic(NewDiag(t.Pos, "syntax.unknown_declaration", "name", t.Text).Closest(t.Text, declarations))
		}
	}
}

func unquote(s string) string { return strings.Trim(s, `"'`) }

func (p *parser) forClause() *For {
	if !p.accept("for") {
		return nil
	}
	v := p.ident("for_var")
	p.expect("in", "in")
	return &For{Var: v.Text, Pos: v.Pos, In: p.expr()}
}

// stillOpen percebe uma declaração de arquivo dentro de um bloco: sinal de que faltou um }.
func (p *parser) stillOpen(open Token) {
	t, n := p.cur(), p.peek(1)
	decl := t.Kind == IDENT && t.Pos.Col <= open.Pos.Col && (contains([]string{"scenario", "suite", "use"}, t.Text) && n.Kind == STRING ||
		t.Text == "component" && n.Kind == IDENT)
	if decl {
		p.fail(t, "syntax.missing_close", "keyword", t.Text, "line", open.Pos.Line)
	}
	if t.Kind == EOF {
		p.fail(open, "syntax.unclosed_block")
	}
}

func (p *parser) body() ([]Stmt, []*Field) {
	open := p.expect("{", "open_block")
	var out []Stmt
	var meta []*Field
	n := 0
	for {
		before := len(p.errs)
		p.try(func() { p.gap(n > 0) })
		if len(p.errs) > before {
			continue
		}
		n++
		if p.accept("}") {
			return out, meta
		}
		p.stillOpen(open)
		p.try(func() {
			t := p.cur()
			if n := p.peek(1); t.Kind == IDENT && n.Kind == OP && (n.Text == ":" || n.Text == "=") {
				if n.Text == "=" {
					p.fail(t, "syntax.assign_without_let", "name", t.Text)
				}
				meta = append(meta, p.field())
			} else if t.Kind == IDENT && t.Text == "perf" && n.Kind == OP && n.Text == "{" {
				meta = append(meta, p.field())
			} else {
				out = append(out, p.stmt())
			}
			p.endStmt()
		})
	}
}

// atStep diz se a posição atual começa um passo: nome(.nome)* seguido de texto, { ou for.
func (p *parser) atStep() bool {
	if p.cur().Kind != IDENT {
		return false
	}
	n := 1
	for p.peek(n).Kind == OP && p.peek(n).Text == "." && (p.peek(n+1).Kind == IDENT || p.peek(n+1).Kind == STRING) {
		n += 2
	}
	t := p.peek(n)
	return t.Kind == STRING || t.Kind == OP && t.Text == "{" || t.Kind == IDENT && t.Text == "for"
}

func (p *parser) stmt() Stmt {
	t := p.cur()
	if t.Kind != IDENT {
		p.fail(t, "syntax.expected_step", "found", show(t))
	}
	switch t.Text {
	case "let":
		p.i++
		n := p.ident("variable_name")
		p.expect("=", "equals", "name", n.Text)
		p.skipNL()
		l := &Let{Pos: n.Pos, Name: n.Text}
		if p.bareName(); p.atStep() {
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
				panic(NewDiag(meta[0].Pos, "syntax.block_no_fields", "block", t.Text, "field", strings.Join(meta[0].Path, ".")))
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
		st := p.i
		v := p.expr()
		return &Log{Pos: t.Pos, Val: v, Src: p.srcFrom(st)}
	}
	if !p.atStep() {
		p.bareName()
		if d := Foreign(t.Pos, t.Text); d != nil {
			panic(d)
		}
		panic(NewDiag(t.Pos, "syntax.not_a_step", "name", t.Text).Closest(t.Text, []string{"let", "check", "parallel", "after", "return", "log"}))
	}
	return p.step()
}

// opName lê o nome entre aspas de uma operação. Um valor dentro do caminho seria outro nome a cada execução: ele vai em path.
func (p *parser) opName() string {
	t := p.cur()
	for _, x := range t.Parts {
		if x.Expr != "" {
			name := strings.TrimSpace(x.Expr)
			if i := strings.LastIndexByte(name, '.'); i >= 0 {
				name = name[i+1:]
			}
			if !identRE.MatchString(name) {
				name = "id"
			}
			p.fail(t, "contract.value_in_name", "name", name, "value", strings.TrimSpace(x.Expr))
		}
	}
	return p.plainStr("key")
}

// bareName acusa api.meta/root { ... }: um nome com barra, hífen ou ponto só vale entre aspas.
func (p *parser) bareName() {
	if p.cur().Kind != IDENT || p.peek(1).Text != "." || p.peek(2).Kind != IDENT {
		return
	}
	n := 3
	for p.peek(n).Kind == OP && contains([]string{"/", "-", "."}, p.peek(n).Text) && p.peek(n).Start == p.peek(n-1).End && p.peek(n+1).Start == p.peek(n).End && (p.peek(n+1).Kind == IDENT || p.peek(n+1).Kind == VALUE) {
		n += 2
	}
	last := p.peek(n - 1)
	if t := p.peek(n); n > 3 && t.Kind == OP && t.Text == "{" {
		name := p.src[p.peek(2).Start:last.End]
		panic(NewDiag(p.peek(2).Pos, "contract.needs_quotes", "module", p.cur().Text, "name", name))
	}
}

func (p *parser) step() *Step {
	t := p.ident("action")
	s := &Step{Pos: t.Pos, Action: []string{t.Text}, Parts: []Pos{t.Pos}}
	for p.accept(".") {
		n := p.cur()
		if n.Kind == STRING { // api."GET /orders/{id}"
			s.Action, s.Parts = append(s.Action, p.opName()), append(s.Parts, n.Pos)
			break
		}
		p.ident("component_name")
		s.Action, s.Parts = append(s.Action, n.Text), append(s.Parts, n.Pos)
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
	open := p.expect("{", "open_block")
	var out []*Field
	for {
		p.gap(len(out) > 0)
		if p.accept("}") {
			return out
		}
		p.stillOpen(open)
		f := p.field()
		for _, o := range out {
			if strings.Join(o.Path, "\x00") == strings.Join(f.Path, "\x00") {
				panic(NewDiag(f.Pos, "syntax.duplicate_field", "field", strings.Join(f.Path, ".")))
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
		f.Parts = append(f.Parts, k.Pos)
		switch {
		case k.Kind == IDENT || k.Kind == VALUE:
			f.Path = append(f.Path, k.Text)
			p.i++
		case k.Kind == STRING:
			f.Path = append(f.Path, p.plainStr("key"))
		default:
			p.want("field_name")
		}
	}
	key()
	for p.accept(".") {
		key()
	}
	f.Optional = p.accept("?")
	if !p.isOp("{") && !p.accept(":") && !p.accept("=") {
		c, name := p.cur(), strings.Join(f.Path, ".")
		if p.isOp("-") {
			p.fail(t, "syntax.key_needs_quotes")
		}
		if c.Kind == OP && contains(levels[6], c.Text) { // status == 200, time < 1s
			p.i++
			rest, op := show(p.cur()), c.Text
			if op == "==" {
				op = ""
			}
			p.fail(c, "syntax.compare_in_object", "op", c.Text, "field", name, "example", op+strings.Trim(rest, "`"))
		}
		example := i18n.T("example.value")
		if c.Kind == STRING || c.Kind == VALUE || c.Kind == IDENT {
			example = c.Text
		}
		p.fail(c, "syntax.missing_colon", "field", name, "found", show(c), "example", example)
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
		wrapped := p.cur().Kind == NL
		p.skipNL()
		n := p.cur()
		if n.Kind == EOF || n.Kind == OP && strings.Contains("}])", n.Text) || wrapped && n.Kind == IDENT && contains([]string{"let", "check", "log", "return", "parallel", "after"}, n.Text) {
			p.fail(t, "syntax.missing_operand", "op", t.Text)
		}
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
				p.want("member")
			}
			if n.Kind == STRING {
				x = &Select{Pos: n.Pos, X: x, Name: p.plainStr("key")}
				continue
			}
			p.i++
			for _, part := range strings.Split(n.Text, ".") { // .0.1 é lido como um número só
				x = &Select{Pos: n.Pos, X: x, Name: part}
			}
		case p.accept("["):
			p.skipNL()
			i := p.expr()
			p.skipNL()
			p.expect("]", "close_index")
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
		return &Lit{Pos: t.Pos, V: ""}
	}
	if len(t.Parts) == 1 && t.Parts[0].Expr == "" {
		return &Lit{Pos: t.Pos, V: t.Parts[0].Lit, Raw: strings.HasPrefix(t.Text, "'")}
	}
	in := &Interp{Pos: t.Pos}
	for _, x := range t.Parts {
		if x.Expr == "" {
			in.Parts = append(in.Parts, &Lit{Pos: t.Pos, V: x.Lit})
			continue
		}
		all, err := Lex(x.Expr, x.Pos)
		if err != nil {
			panic(err)
		}
		sub := newParser(x.Expr, all)
		sub.skipNL()
		e := sub.expr()
		sub.skipNL()
		if sub.cur().Kind != EOF {
			sub.fail(sub.cur(), "syntax.trailing_in_interpolation", "found", show(sub.cur()))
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
		return &Lit{Pos: t.Pos, V: t.Val}
	case STRING:
		return p.strExpr()
	case IDENT:
		p.i++
		switch t.Text {
		case "true":
			return &Lit{Pos: t.Pos, V: true}
		case "false":
			return &Lit{Pos: t.Pos, V: false}
		case "null":
			return &Lit{Pos: t.Pos}
		}
		if p.accept("(") {
			c := &Call{Pos: t.Pos, Fn: t.Text}
			p.skipNL()
			last, comma := -1, -1
			for !p.accept(")") {
				p.noExtraComma(true)
				c.Args = append(c.Args, p.expr())
				last, comma = p.sep(")", "args_sep")
			}
			p.closed(last, comma, false)
			return c
		}
		return &Ident{Pos: t.Pos, Name: t.Text}
	case OP:
		switch t.Text {
		case "(":
			p.i++
			p.skipNL()
			e := p.expr()
			p.skipNL()
			p.expect(")", "close_paren")
			return e
		case "{":
			return &Object{t.Pos, p.fields()}
		case "[":
			p.i++
			l := &List{Pos: t.Pos}
			p.skipNL()
			last, comma := -1, -1
			for !p.accept("]") {
				p.noExtraComma(true)
				if p.accept("...") {
					l.Open = true
					if !p.isOp("]") && !p.isOp(",") && p.cur().Kind != NL {
						l.Rest = p.expr()
					}
					last, comma = p.i-1, -1
					p.skipNL()
					if p.accept(",") {
						comma = p.i - 1
					}
					p.skipNL()
					if !p.accept("]") {
						p.fail(p.cur(), "syntax.rest_last")
					}
					break
				}
				l.Elems = append(l.Elems, p.expr())
				last, comma = p.sep("]", "list_sep")
			}
			p.closed(last, comma, l.Open)
			return l
		}
	}
	p.want("value")
	return nil
}

// Nearest devolve a opção mais parecida com s, ou "" se nenhuma for parecida o bastante.
func Nearest(s string, opts []string) string {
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
	return best
}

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
