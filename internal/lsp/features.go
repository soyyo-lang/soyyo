package lsp

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"

	"soyyo/internal/lang"
)

var keywordDocs = map[string]string{
	"suite":     "Nome e opções do arquivo: `suite \"nome\" { tags: [\"api\"] }`",
	"use":       "Importa outro arquivo: `use \"lib/x.soyyo\" as x`",
	"var":       "Valor que `--var nome=...` pode trocar",
	"let":       "Dá nome a um valor ou ao resultado de um passo",
	"plugin":    "Cria uma ação a partir de um programa externo: `plugin kafka = \"./kafka.py\"`",
	"component": "Passos reutilizáveis: `component login(user) { ... return { ... } }`",
	"scenario":  "Um teste. Com `for c in lista` roda uma vez por item",
	"before":    "Roda uma vez antes dos cenários; seus `let` valem em todos eles. `before each` roda antes de cada um",
	"after":     "Limpeza. Dentro de um cenário, roda no fim dele, mesmo depois de uma falha",
	"parallel":  "Roda as instruções do bloco ao mesmo tempo",
	"check":     "Compara valores: `check a == b, \"mensagem\"`",
	"log":       "Mostra um texto na saída",
	"return":    "Resultado do componente",
	"for":       "`for item in lista` repete o passo ou o cenário",
	"is":        "`valor is forma` dá true ou false",
	"in":        "`valor in lista` dá true ou false",
	"true":      "", "false": "", "null": "Valor nulo do JSON. Para campo inexistente use `absent`",
}

var fieldDocs = map[string]string{
	"expect": "Forma esperada do resultado. Mostra todas as diferenças de uma vez", "eventually": "Tenta de novo até passar ou acabar o prazo, ex.: `5s`",
	"every": "Intervalo entre tentativas do `eventually` (padrão 250ms)", "timeout": "Limite de tempo, ex.: `2s`", "when": "Só roda se a condição for verdadeira",
	"tags": "Lista usada por `--tag`", "repeat": "Quantas vezes executar", "lock": "Cenários com o mesmo lock nunca rodam juntos", "perf": "Limites de desempenho: `{ p95: <300ms }`",
	"doc": "Descrição", "serial": "`true` roda os cenários deste arquivo em ordem, um por vez",
	"p50": "Mediana", "p90": "Percentil 90", "p95": "Percentil 95", "p99": "Percentil 99", "min": "Menor tempo", "max": "Maior tempo", "mean": "Média", "error_rate": "Fração de falhas, ex.: `<1%`",
}

// module acha o arquivo por trás de um nome de módulo.
func (s *server) module(d *doc, v *sym) (*lang.File, string) {
	p := filepath.Join(filepath.Dir(d.path), filepath.FromSlash(v.path))
	return s.file(p), p
}

// component resolve `login` ou `auth.login` e diz em que arquivo está.
func (s *server) component(d *doc, sc *scan, a []string) (*lang.Component, string) {
	f, path := s.file(d.path), d.path
	if len(a) == 2 {
		v := sc.find(a[0])
		if v == nil || v.kind != "módulo" {
			return nil, ""
		}
		f, path = s.module(d, v)
	}
	if f != nil {
		for _, c := range f.Components {
			if c.Name == a[len(a)-1] {
				return c, path
			}
		}
	}
	return nil, ""
}

// outputs descobre os campos do resultado de um passo.
func (s *server) outputs(d *doc, sc *scan, a []string) (o []lang.FieldSpec) {
	if len(a) == 0 {
		return nil
	}
	if x := s.reg.Actions[strings.Join(a, ".")]; x != nil {
		return x.Outputs
	}
	if c, _ := s.component(d, sc, a); c != nil && len(c.Body) > 0 {
		if r, ok := c.Body[len(c.Body)-1].(*lang.Return); ok {
			if obj, ok := r.Val.(*lang.Object); ok {
				for _, f := range obj.Fields {
					o = append(o, lang.FieldSpec{Name: f.Path[0], Doc: "`" + strings.TrimSpace(f.Src) + "`"})
				}
			}
		}
	}
	return
}

// fields lista os campos aceitos no bloco atual.
func (s *server) fields(d *doc, sc *scan) (o []lang.FieldSpec) {
	f := sc.top()
	meta := func(l []string) {
		for _, n := range l {
			o = append(o, lang.FieldSpec{Name: n, Doc: fieldDocs[n]})
		}
	}
	switch f.kind {
	case "suite":
		meta(lang.SuiteMeta)
	case "perf":
		meta(lang.PerfFields)
	case "expect":
		return s.outputs(d, sc, f.action)
	case "step":
		if a := s.reg.Actions[strings.Join(f.action, ".")]; a != nil {
			o = append(o, a.Fields...)
		} else if c, _ := s.component(d, sc, f.action); c != nil {
			for _, p := range c.Params {
				t := "Parâmetro obrigatório"
				if p.Default != nil {
					t = "Parâmetro opcional"
				}
				o = append(o, lang.FieldSpec{Name: p.Name, Doc: t})
			}
		}
		meta(lang.StepMeta)
	}
	return
}

func componentMD(c *lang.Component) string {
	md := "```soyyo\ncomponent " + signature(c) + "\n```"
	if c.Doc != "" {
		md += "\n" + c.Doc
	}
	return md
}

func actionMD(a *lang.ActionSpec) string {
	var b strings.Builder
	fmt.Fprintf(&b, "**%s**: %s\n\nCampos: ", a.Name, a.Doc)
	for i, f := range a.Fields {
		if i > 0 {
			b.WriteString(", ")
		}
		b.WriteString("`" + f.Name + "`")
	}
	b.WriteString("\n\nResultado: ")
	for i, f := range a.Outputs {
		if i > 0 {
			b.WriteString(", ")
		}
		b.WriteString("`" + f.Name + "`")
	}
	return b.String() + "\n```soyyo\n" + a.Example + "\n```"
}

type targetInfo struct {
	md   string
	path string
	pos  lang.Pos
}

// target responde "o que é isto?" e "onde foi definido?".
func (s *server) target(d *doc, at0 position) *targetInfo {
	p := at(d.text, d.offset(at0), true)
	if p.comment {
		return nil
	}
	if p.inStr {
		if st := p.top().stmt; p.top().kind == "top" && len(st) == 1 && isID(st[0], "use") {
			return s.useTarget(d, d.offset(at0))
		}
		return nil
	}
	if len(p.chain) == 0 || p.dotted {
		return nil
	}
	w, f := p.chain[p.idx], p.top()
	spec := func(l []lang.FieldSpec, prefix string) *targetInfo {
		for _, x := range l {
			if x.Name == w {
				return &targetInfo{md: "**" + prefix + w + "**: " + x.Doc}
			}
		}
		return nil
	}
	kw := func() *targetInfo {
		if k := keywordDocs[w]; k != "" && p.idx == 0 {
			return &targetInfo{md: "**" + w + "**: " + k}
		}
		return nil
	}
	if p.idx == 0 && p.keyPos() {
		if t := spec(s.fields(d, p.scan), ""); t != nil {
			if c, path := s.component(d, p.scan, f.action); f.kind == "step" && c != nil {
				for _, x := range c.Params {
					if x.Name == w {
						t.path, t.pos = path, x.Pos
					}
				}
			}
			return t
		}
		return nil
	}
	if p.actionPos() {
		if p.idx == 0 {
			if t := kw(); t != nil && len(p.chain) == 1 {
				return t
			}
			if f.name == "scenario" && len(f.stmt) == 0 && slices.Contains(lang.ScenarioMeta, w) {
				return &targetInfo{md: "**" + w + "**: " + fieldDocs[w]}
			}
			if a := s.reg.Actions[w]; a != nil {
				return &targetInfo{md: actionMD(a)}
			}
		}
		if c, path := s.component(d, p.scan, p.chain[:p.idx+1]); c != nil {
			return &targetInfo{componentMD(c), path, nameOf(c)}
		}
	}
	if p.idx == 0 {
		if p.call {
			if x := s.reg.Funcs[w]; x != "" {
				return &targetInfo{md: "```\n" + x + "\n```"}
			}
		}
		if v := p.find(w); v != nil {
			return s.symTarget(d, v)
		}
		if x := s.reg.Types[w]; x != "" {
			return &targetInfo{md: "**" + w + "**: " + x}
		}
		if f.kind == "top" || f.kind == "body" {
			if st := f.stmt; len(st) == 1 && isID(st[0], "component") {
				if c, path := s.component(d, p.scan, []string{w}); c != nil {
					return &targetInfo{componentMD(c), path, nameOf(c)}
				}
			}
		}
		return kw()
	}
	v := p.find(p.chain[0])
	if v == nil || p.idx != 1 {
		return nil
	}
	if v.kind == "módulo" {
		m, path := s.module(d, v)
		if m == nil {
			return nil
		}
		for _, x := range m.Vars {
			if x.Name == w {
				return &targetInfo{codeLine(m.Src, x.Line), path, x.Pos}
			}
		}
		return nil
	}
	return spec(s.outputs(d, p.scan, v.action), p.chain[0]+".")
}

// nameOf aponta para o nome, não para a palavra component.
func nameOf(c *lang.Component) lang.Pos {
	p := c.Pos
	p.Col += len("component ")
	return p
}

func codeLine(src string, n int) string {
	l := strings.Split(src, "\n")
	if n < 1 || n > len(l) {
		return ""
	}
	return "```soyyo\n" + strings.TrimSpace(l[n-1]) + "\n```"
}

func (s *server) symTarget(d *doc, v *sym) *targetInfo {
	if v.kind == "módulo" {
		m, path := s.module(d, v)
		md := "módulo `" + v.path + "`"
		if m != nil {
			for _, c := range m.Components {
				md += "\n- `" + signature(c) + "`"
				if c.Doc != "" {
					md += ": " + c.Doc
				}
			}
		}
		return &targetInfo{md, path, lang.Pos{Line: 1, Col: 1}}
	}
	return &targetInfo{codeLine(d.text, v.pos.Line), d.path, v.pos}
}

func (s *server) useTarget(d *doc, off int) *targetInfo {
	i, j := strings.LastIndexAny(d.text[:off], "\"'\n"), strings.IndexAny(d.text[off:], "\"'\n")
	if i < 0 || j < 0 {
		return nil
	}
	p := filepath.Join(filepath.Dir(d.path), filepath.FromSlash(d.text[i+1:off+j]))
	if _, err := os.Stat(p); err != nil {
		return nil
	}
	return &targetInfo{path: p, pos: lang.Pos{Line: 1, Col: 1}}
}

// ---- completar ----

const ( // CompletionItemKind
	kFunc, kField, kVar, kModule, kValue, kKeyword, kSnippet, kFile, kType = 3, 5, 6, 9, 12, 14, 15, 17, 25
)

func (s *server) complete(d *doc, at0 position) any {
	off := d.offset(at0)
	p := at(d.text, off, false)
	items := []*item{}
	add := func(rank int, label string, kind int, detail, doc, insert string) {
		if slices.ContainsFunc(items, func(i *item) bool { return i.Label == label }) {
			return
		}
		x := &item{Label: label, Kind: kind, Detail: detail, Sort: fmt.Sprintf("%d%s", rank, label), insert: insert}
		if doc != "" {
			x.Doc = map[string]string{"kind": "markdown", "value": doc}
		}
		items = append(items, x)
	}
	done := func() any {
		r := rng{d.pos(p.start), at0}
		for _, x := range items {
			t := x.Label
			if x.insert != "" && s.snippets {
				t, x.Format = x.insert, 2
			}
			x.TextEdit = &textEdit{r, t}
		}
		return map[string]any{"isIncomplete": false, "items": items}
	}
	if p.comment {
		return done()
	}
	f := p.top()
	if p.inStr {
		if f.kind == "top" && len(f.stmt) == 1 && isID(f.stmt[0], "use") {
			s.completePath(d, p, off, add)
		}
		return done()
	}
	if p.dotted { // depois de algo que não sabemos resolver, como lista[0].
		return done()
	}
	comps := func(prefix string, m *lang.File) {
		if m == nil {
			return
		}
		for _, c := range m.Components {
			args := []string{}
			for _, x := range c.Params {
				if x.Default == nil {
					args = append(args, fmt.Sprintf("%s: $%d", x.Name, len(args)+1))
				}
			}
			ins := prefix + c.Name + " { " + strings.Join(args, ", ") + " }$0"
			if len(args) == 0 {
				ins = prefix + c.Name + " { $0 }"
			}
			add(1, prefix+c.Name, kFunc, signature(c), componentMD(c), ins)
		}
	}
	if p.idx > 0 { // depois de um ponto
		v := p.find(p.chain[0])
		if v == nil || p.idx != 1 || p.keyPos() {
			return done()
		}
		if v.kind == "módulo" {
			m, _ := s.module(d, v)
			if p.actionPos() {
				comps("", m)
			}
			if m != nil && !(p.actionPos() && len(f.stmt) == 0) {
				for _, x := range m.Vars {
					add(2, x.Name, kVar, "", codeLine(m.Src, x.Line), "")
				}
			}
			return done()
		}
		for _, o := range s.outputs(d, p.scan, v.action) {
			add(1, o.Name, kField, o.Doc, "", "")
		}
		return done()
	}
	exprs := func(rank int) {
		for _, v := range p.visible() {
			if v.kind == "módulo" {
				add(rank, v.name, kModule, v.path, "", "")
			} else if v.kind != "plugin" {
				add(rank, v.name, kVar, v.kind, codeLine(d.text, v.pos.Line), "")
			}
		}
		for n, x := range s.reg.Funcs {
			add(rank+2, n, kFunc, x, "", n+"($0)")
		}
		for _, k := range []string{"true", "false", "null"} {
			add(rank+2, k, kValue, "", "", "")
		}
	}
	switch {
	case f.kind == "top" && len(f.stmt) == 0:
		for k, ins := range map[string]string{
			"scenario": "scenario \"$1\" {\n  $0\n}", "suite": "suite \"$1\" { tags: [\"$2\"] }", "use": "use \"$1\" as $2", "var": "var $1 = $0", "let": "let $1 = $0",
			"component": "component $1($2) {\n  $0\n}", "before": "before {\n  $0\n}", "after": "after {\n  $0\n}", "plugin": "plugin $1 = \"$2\"",
		} {
			add(1, k, kKeyword, "", keywordDocs[k], ins)
		}
		add(2, "before each", kKeyword, "", "Roda antes de cada cenário", "before each {\n  $0\n}")
		add(2, "after each", kKeyword, "", "Roda depois de cada cenário", "after each {\n  $0\n}")
	case p.actionPos():
		for n, a := range s.reg.Actions {
			ins := n + " \"$1\" {\n  $0\n}"
			if n == "http" {
				ins = "http \"$1\" {\n  ${2|get,post,put,patch,delete|}: \"$3\"\n  expect { status: ${4:200} }\n}$0"
			}
			add(1, n, kFunc, "ação", actionMD(a), ins)
		}
		comps("", s.file(d.path))
		for _, v := range p.visible() {
			if v.kind == "módulo" {
				m, _ := s.module(d, &v)
				comps(v.name+".", m)
				add(2, v.name, kModule, v.path, "", "")
			} else if v.kind == "plugin" {
				add(1, v.name, kFunc, "plugin", "", v.name+" { $0 }")
			}
		}
		if len(f.stmt) > 0 { // let x = |
			exprs(3)
			break
		}
		kws := map[string]string{"let": "let $1 = $0", "check": "check $0", "parallel": "parallel {\n  $0\n}", "after": "after {\n  $0\n}", "log": "log \"$0\""}
		if p.frames[1].name == "component" {
			kws["return"] = "return $0"
			add(3, "doc", kField, "", fieldDocs["doc"], "doc: \"$0\"")
		}
		for k, ins := range kws {
			add(2, k, kKeyword, "", keywordDocs[k], ins)
		}
		if f.name == "scenario" {
			for _, k := range lang.ScenarioMeta {
				add(3, k, kField, "opção do cenário", fieldDocs[k], k+": $0")
			}
		}
	case p.keyPos():
		for _, x := range s.fields(d, p.scan) {
			if slices.Contains(f.keys, x.Name) || f.kind == "step" && slices.Contains(httpVerbs, x.Name) && slices.ContainsFunc(f.keys, func(k string) bool { return slices.Contains(httpVerbs, k) }) {
				continue
			}
			ins, rank := x.Name+": $0", 1
			switch {
			case x.Name == "expect":
				ins = "expect { $0 }"
			case x.Name == "perf":
				ins = "perf: { $0 }"
			}
			if f.kind == "step" && slices.Contains(lang.StepMeta, x.Name) {
				rank = 2
			}
			add(rank, x.Name, kField, x.Doc, "", ins)
		}
	case f.kind == "params" || f.kind == "top" && !isID(f.stmt[0], "let", "var", "plugin", "scenario"):
		if len(f.stmt) == 2 && isID(f.stmt[0], "use") {
			add(1, "as", kKeyword, "", "", "")
		}
	default:
		if n := len(f.stmt); n > 0 && (f.kind == "body" || f.kind == "top") {
			if last := f.stmt[n-1]; isID(last, "let", "var", "for", "plugin") || last.Kind == lang.STRING || isOp(last, "}") {
				if last.Kind == lang.STRING {
					add(1, "for", kKeyword, "", keywordDocs["for"], "for $1 in $0")
				}
				break
			}
		}
		exprs(2)
		if f.inShape || f.kind == "expect" || f.kind == "top" || len(f.stmt) > 0 && isOp(f.stmt[len(f.stmt)-1], "is", "&", "|") || slices.ContainsFunc(f.stmt, func(t lang.Token) bool { return isID(t, "is") }) {
			for n, x := range s.reg.Types {
				add(1, n, kType, x, "", "")
			}
		}
	}
	return done()
}

var httpVerbs = []string{"get", "post", "put", "patch", "delete", "head", "options"}

func (s *server) completePath(d *doc, p *point, off int, add func(int, string, int, string, string, string)) {
	q := strings.LastIndexAny(d.text[:off], "\"'\n") + 1
	typed := d.text[q:off]
	dir := typed[:strings.LastIndexByte(typed, '/')+1]
	p.start = q + len(dir)
	l, _ := os.ReadDir(filepath.Join(filepath.Dir(d.path), filepath.FromSlash(dir)))
	sort.Slice(l, func(i, j int) bool { return l[i].Name() < l[j].Name() })
	for _, e := range l {
		if strings.HasPrefix(e.Name(), ".") || dir == "" && e.Name() == filepath.Base(d.path) {
			continue
		}
		if e.IsDir() {
			add(2, e.Name()+"/", kFile, "pasta", "", "")
		} else if strings.HasSuffix(e.Name(), ".soyyo") {
			add(1, e.Name(), kFile, "", "", "")
		}
	}
}
