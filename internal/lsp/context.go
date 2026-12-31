package lsp

import (
	"path"
	"regexp"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/soyyo-lang/soyyo/internal/lang"
)

// sym é um nome visível em um ponto do arquivo.
type sym struct {
	name   string
	kind   string // let, var, param, for, module, plugin
	action []string
	path   string // módulo: caminho do use
	pos    lang.Pos
	self   bool // ainda está sendo definido: só uma forma pode citar a si mesma
}

// frame é um bloco aberto. O contexto do cursor é a pilha de frames mais a instrução em andamento.
type frame struct {
	kind    string // top suite body step expect perf object list paren params
	name    string // body: scenario, component, before, after, parallel, each
	action  []string
	inShape bool
	vars    []sym
	pend    []sym
	keys    []string
	stmt    []lang.Token
	shape   []string // com que valor este objeto combina, como pedido.Item em fake(pedido.Item, { ... }) e em pedido.Item & { ... }
	at      []string // e em que parte dele o cursor está
	field   string   // o campo do passo, como auth, ou a função, como check_digits
}

type scan struct {
	frames []*frame
	suite  []sym // definidos em before e visíveis nos cenários
}

func isOp(t lang.Token, s ...string) bool { return t.Kind == lang.OP && slices.Contains(s, t.Text) }
func isID(t lang.Token, s ...string) bool {
	return t.Kind == lang.IDENT && (len(s) == 0 || slices.Contains(s, t.Text))
}

// asStep reconhece `acao.nome` seguido de texto, de for ou do fim.
func asStep(s []lang.Token) []string {
	if len(s) == 0 || !isID(s[0]) || isID(s[0], "check", "log", "return", "let") {
		return nil
	}
	p := []string{s[0].Text}
	i := 1
	for i+1 < len(s) && isOp(s[i], ".") && (isID(s[i+1]) || s[i+1].Kind == lang.STRING) {
		p = append(p, strings.Trim(s[i+1].Text, `"'`))
		i += 2
	}
	if i == len(s) || s[i].Kind == lang.STRING || isID(s[i], "for") || isOp(s[i], "}") {
		return p
	}
	return nil
}

func afterLet(s []lang.Token) []lang.Token {
	if len(s) >= 3 && isID(s[0], "let") && isOp(s[2], "=") {
		return s[3:]
	}
	return s
}

func forVar(s []lang.Token) (o []sym) {
	for i := 0; i+2 < len(s); i++ {
		if isID(s[i], "for") && isID(s[i+1]) && isID(s[i+2], "in") {
			o = append(o, sym{name: s[i+1].Text, kind: "for", pos: s[i+1].Pos})
		}
	}
	return
}

// end encerra a instrução atual e registra o que ela define.
func (f *frame) end() {
	s := f.stmt
	f.stmt = nil
	if len(s) == 0 {
		return
	}
	switch {
	case f.kind == "params" && isID(s[0]):
		f.pend = append(f.pend, sym{name: s[0].Text, kind: "param", pos: s[0].Pos})
	case (f.kind == "top" || f.kind == "body") && len(s) >= 2 && isID(s[0], "let", "var", "plugin") && isID(s[1]):
		v := sym{name: s[1].Text, kind: s[0].Text, pos: s[1].Pos}
		if f.kind == "body" {
			v.action = asStep(afterLet(s))
		}
		f.vars = append(f.vars, v)
	case f.kind == "top" && isID(s[0], "use") && len(s) >= 2 && s[1].Kind == lang.STRING:
		p := strings.Trim(s[1].Text, `"'`)
		v := sym{name: strings.TrimSuffix(path.Base(p), path.Ext(p)), kind: "module", path: p, pos: s[1].Pos}
		if len(s) >= 4 && isID(s[2], "as") {
			v.name, v.pos = s[3].Text, s[3].Pos
		}
		f.vars = append(f.vars, v)
	case f.kind != "top" && f.kind != "body" && f.kind != "list" && f.kind != "paren":
		f.keys = append(f.keys, strings.Trim(s[0].Text, `"'`))
	}
}

func (f *frame) open(br string) *frame {
	s := f.stmt
	n := &frame{kind: "object", inShape: f.inShape || f.kind == "expect" || f.kind == "perf"}
	after := lang.Token{}
	if len(s) > 0 {
		after = s[len(s)-1]
	}
	if br != "(" && (isID(after, "is") || isOp(after, "==", "!=", "&", "+")) {
		n.shape = tail(s[:len(s)-1])
	}
	if isID(after, "is") || isOp(after, "&", "|") {
		n.inShape = true
	}
	switch {
	case br == "(" || f.shape == nil || n.shape != nil:
	case f.kind == "paren" && len(s) == 0 && br == "{", f.kind == "list" && (len(s) == 0 || isOp(after, "...")):
		n.shape, n.at = f.shape, f.at
	case f.kind == "object" && len(s) == 2 && isOp(s[1], ":"):
		n.shape, n.at = f.shape, append(slices.Clone(f.at), strings.Trim(s[0].Text, `"'`))
	}
	if br == "[" && n.shape != nil {
		n.at = append(slices.Clone(n.at), "0")
	}
	if br == "(" || br == "[" {
		n.kind = map[string]string{"(": "paren", "[": "list"}[br]
		if br == "(" && f.kind == "top" && len(s) > 0 && isID(s[0], "component") {
			n.kind = "params"
		}
		if br == "(" && after.Kind == lang.IDENT {
			n.name = after.Text
			n.inShape = n.inShape || n.name == "fake"
		}
		return n
	}
	if f.kind == "paren" && len(s) == 0 {
		n.field = f.name
	}
	if f.kind == "step" && len(s) == 2 && isOp(s[1], ":") {
		n.field, n.action = s[0].Text, f.action
	}
	switch f.kind {
	case "top":
		if len(s) == 0 {
			break
		}
		n.inShape = n.inShape || s[0].Text == "let"
		switch t := s[0].Text; t {
		case "suite":
			n.kind = "suite"
		case "scenario", "component", "before", "after":
			n.kind, n.name = "body", t
			if len(s) > 1 && isID(s[1], "each") {
				n.name = "each"
			}
			n.vars = append(forVar(s), f.pend...)
			f.pend = nil
		}
	case "body":
		if len(s) == 1 && isID(s[0], "parallel", "after") {
			n.kind, n.name = "body", s[0].Text
		} else if len(s) > 0 && isID(s[0], "perf") {
			n.kind = "perf"
		} else if a := asStep(afterLet(s)); a != nil {
			n.kind, n.action, n.vars = "step", a, forVar(s)
		}
	case "step":
		if len(s) > 0 && (isID(s[0], "expect") || isID(s[0], "while")) {
			n.kind, n.action = "expect", f.action
		}
	}
	return n
}

// tail é o nome com pontos no fim de uma instrução, como r.body em check r.body is.
func tail(s []lang.Token) []string {
	i := len(s)
	for i > 0 && (s[i-1].Kind == lang.IDENT || s[i-1].Kind == lang.STRING || s[i-1].Kind == lang.VALUE) {
		if i--; i > 0 && isOp(s[i-1], ".") {
			i--
			continue
		}
		return dots(s[i:])
	}
	return nil
}

// dots lê um nome com pontos, como pedido.Item e api."order-item". nil para qualquer outra coisa.
func dots(s []lang.Token) (o []string) {
	for i, t := range s {
		switch {
		case i%2 == 0 && t.Kind == lang.IDENT:
			o = append(o, t.Text)
		case i%2 == 0 && i > 0 && t.Kind == lang.STRING:
			o = append(o, strings.Trim(t.Text, `"'`))
		case i%2 == 0 && i > 0 && t.Kind == lang.VALUE: // api.createOrder.response.201
			o = append(o, t.Text)
		case i%2 == 0 || !isOp(t, "."):
			return nil
		}
	}
	return
}

func scanTokens(toks []lang.Token) *scan {
	sc := &scan{frames: []*frame{{kind: "top"}}}
	for i, t := range toks {
		f := sc.frames[len(sc.frames)-1]
		switch {
		case t.Kind == lang.EOF || t.Kind == lang.COMMENT:
		case t.Kind == lang.NL:
			cont := i > 0 && (isOp(toks[i-1], "=", ":", "&", "|", "&&", "||", "??", "==", "!=", "<", ">", "<=", ">=", "+", "-", "*", "/"))
			if f.kind != "list" && f.kind != "paren" && f.kind != "params" && !cont {
				f.end()
			}
		case isOp(t, ","):
			if f.name == "fake" && f.shape == nil {
				f.shape = dots(f.stmt)
			}
			f.end()
		case isOp(t, "{", "[", "("):
			sc.frames = append(sc.frames, f.open(t.Text))
		case isOp(t, "}", "]", ")"):
			if len(sc.frames) == 1 {
				continue
			}
			f.end()
			sc.frames = sc.frames[:len(sc.frames)-1]
			up := sc.frames[len(sc.frames)-1]
			switch {
			case f.kind == "params":
				up.pend = f.pend
			case f.kind == "body" && f.name == "parallel":
				up.vars = append(up.vars, f.vars...)
			case f.kind == "body" && (f.name == "before" || f.name == "each"):
				sc.suite = append(sc.suite, f.vars...)
			}
			up.stmt = append(up.stmt, lang.Token{Kind: lang.OP, Text: "}", Pos: t.Pos})
		default:
			f.stmt = append(f.stmt, t)
		}
	}
	return sc
}

func (s *scan) top() *frame { return s.frames[len(s.frames)-1] }

// visible lista os nomes do escopo mais interno para o mais externo.
func (s *scan) visible() (o []sym) {
	for i := len(s.frames) - 1; i > 0; i-- {
		for j := len(s.frames[i].vars) - 1; j >= 0; j-- {
			o = append(o, s.frames[i].vars[j])
		}
		if v := s.own(i); v != nil {
			o = append(o, *v)
		}
	}
	if len(s.frames) > 1 && s.frames[1].name != "component" {
		o = append(o, s.suite...)
	}
	for j := len(s.frames[0].vars) - 1; j >= 0; j-- {
		o = append(o, s.frames[0].vars[j])
	}
	if v := s.own(0); v != nil {
		o = append(o, *v)
	}
	return
}

// own é o nome que está sendo definido, visto de dentro de { } ou [ ]: let No = { filhos: [...| ] }.
func (s *scan) own(i int) *sym {
	f := s.frames[i]
	if i+1 >= len(s.frames) || f.kind != "top" && f.kind != "body" || len(f.stmt) < 3 || !isID(f.stmt[0], "let") || !isID(f.stmt[1]) || !isOp(f.stmt[2], "=") {
		return nil
	}
	if k := s.frames[i+1].kind; k != "object" && k != "list" {
		return nil
	}
	return &sym{name: f.stmt[1].Text, kind: "let", pos: f.stmt[1].Pos, self: true}
}

func (s *scan) find(n string) *sym {
	for _, v := range s.visible() {
		if v.name == n {
			return &v
		}
	}
	return nil
}

// point é tudo o que se sabe sobre uma posição do cursor.
type point struct {
	*scan
	chain   []string // a.b.c até a palavra do cursor
	idx     int      // qual parte está sob o cursor
	start   int      // onde a palavra atual começa
	first   int      // onde a primeira parte de chain termina
	dotted  bool     // vem depois de um ponto que não faz parte de chain
	inStr   bool     // dentro de aspas, fora de ${}
	call    bool     // seguido de (
	comment bool
}

var chainRE = regexp.MustCompile(`[\p{L}_][\p{L}\p{N}_]*(\.[\p{L}\p{N}_]*)*$`)
var indexedRE = regexp.MustCompile(`([\p{L}_][\p{L}\p{N}_]*)((?:\.[\p{L}\p{N}_]+)*\[[^\[\]\n]*\](?:\.[\p{L}\p{N}_]+|\[[^\[\]\n]*\])*)\.([\p{L}\p{N}_]*)$`)
var stepRE = regexp.MustCompile(`\.([\p{L}\p{N}_]+)|\[([^\[\]\n]*)\]`)

// steps separa .a[0]["e-mail"] em a, 0, e-mail. Um índice calculado vale como 0: os itens de uma lista são parecidos.
func steps(s string) (o []string) {
	for _, m := range stepRE.FindAllStringSubmatch(s, -1) {
		k := strings.TrimSpace(m[2])
		switch {
		case m[1] != "":
			k = m[1]
		case len(k) > 1 && (k[0] == '"' || k[0] == '\''):
			k = strings.Trim(k, `"'`)
		default:
			k = "0"
		}
		o = append(o, k)
	}
	return
}

var wordRE = regexp.MustCompile(`^[\p{L}\p{N}_]+`)
var lineForRE = regexp.MustCompile(`for\s+([\p{L}_][\p{L}\p{N}_]*)\s+in\b`)

// formRE é a forma de uma operação até o cursor: api.createOrder.response.20 ou api."GET /orders".requ.
var formRE = regexp.MustCompile(`([\p{L}_][\p{L}\p{N}_]*)\.([\p{L}_][\p{L}\p{N}_]*|"[^"\n]*")\.(?:(response)\.)?("?[\p{L}\p{N}_]*"?)$`)

// formAt acha a forma de uma operação que está sendo escrita: o módulo, a operação, o que vem antes da palavra e onde ela começa.
func formAt(src string, off int, whole bool) (mod, op, before, word string, from int) {
	if whole {
		off += len(regexp.MustCompile(`^[\p{L}\p{N}_]*"?`).FindString(src[off:]))
	}
	line := strings.LastIndexByte(src[:off], '\n') + 1
	m := formRE.FindStringSubmatchIndex(src[line:off])
	if m == nil {
		return
	}
	at := func(i int) string {
		if m[2*i] < 0 {
			return ""
		}
		return src[line+m[2*i] : line+m[2*i+1]]
	}
	if before = at(3); before != "" {
		before += "."
	}
	return at(1), strings.Trim(at(2), `"`), before, at(4), line + m[8]
}

// quoted é o módulo antes de um nome entre aspas, como em api."GET /ord|ers", e onde o nome começa. O ponto precisa ser um passo.
func (p *point) quoted(src string, off int) (mod string, from int) {
	st := afterLet(p.top().stmt)
	from = strings.LastIndexAny(src[:off], "\"'\n") + 1
	if !p.inStr || p.top().kind != "body" || from == 0 || src[from-1] == '\n' || len(st) != 2 || !isID(st[0]) || !isOp(st[1], ".") {
		return "", 0
	}
	return st[0].Text, from
}

// at analisa a posição off. Com whole, a palavra vai até o fim (hover); sem, até o cursor (completar).
func at(src string, off int, whole bool) *point {
	end := off
	if whole {
		end += len(wordRE.FindString(src[off:]))
	}
	c := chainRE.FindString(src[:end])
	begin := end - len(c)
	p := &point{start: end}
	if c != "" {
		p.chain = strings.Split(c, ".")
		p.idx = len(p.chain) - 1
		p.start = end - len(p.chain[p.idx])
	}
	if m := indexedRE.FindStringSubmatchIndex(src[:end]); m != nil && (c == "" || m[2] < begin) { // itens[0].sku é como itens.0.sku
		begin = m[2]
		p.chain = append([]string{src[m[2]:m[3]]}, steps(src[m[4]:m[5]])...)
		p.chain = append(p.chain, src[m[6]:m[7]])
		p.idx, p.start = len(p.chain)-1, m[6]
	}
	if len(p.chain) > 0 {
		p.first = begin + len(p.chain[0])
	}
	p.dotted = begin > 0 && src[begin-1] == '.' && !strings.HasSuffix(src[:begin], "...")
	p.call = strings.HasPrefix(src[end:], "(")
	head := src[:begin]
	toks, open := lang.LexTolerant(head, lang.Pos{Line: 1, Col: 1})
	if n := len(toks); open < 0 && n > 1 && toks[n-2].Kind == lang.COMMENT {
		p.comment = true
	}
	p.scan = scanTokens(toks)
	if open >= 0 {
		frag := head[open:]
		k := strings.LastIndex(frag, "${")
		if frag[0] == '\'' || k < 0 || strings.Contains(frag[k:], "}") {
			p.inStr = true
			return p
		}
		in, _ := lang.LexTolerant(frag[k+2:], lang.Pos{})
		f := &frame{kind: "paren", stmt: nil}
		for _, t := range in {
			if t.Kind != lang.EOF {
				f.stmt = append(f.stmt, t)
			}
		}
		// Em `scenario "x ${c.nome}" for c in ...` o nome só é definido depois.
		rest := src[end:]
		if n := strings.IndexByte(rest, '\n'); n >= 0 {
			rest = rest[:n]
		}
		if m := lineForRE.FindStringSubmatchIndex(rest); m != nil {
			line := strings.Count(src[:end], "\n") + 1
			ls := strings.LastIndexByte(src[:end], '\n') + 1
			f.vars = []sym{{name: rest[m[2]:m[3]], kind: "for", pos: lang.Pos{Line: line, Col: utf8.RuneCountInString(src[ls:end+m[2]]) + 1}}}
		}
		p.frames = append(p.frames, f)
	}
	return p
}

// actionPos: aqui começa um passo. keyPos: aqui começa um campo.
func (p *point) actionPos() bool {
	f := p.top()
	return f.kind == "body" && len(afterLet(f.stmt)) == 0
}

func (p *point) keyPos() bool {
	f := p.top()
	return len(f.stmt) == 0 && slices.Contains([]string{"suite", "step", "expect", "perf", "object"}, f.kind)
}
