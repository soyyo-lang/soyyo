// Package lsp implementa o Language Server Protocol para arquivos .soyyo.
package lsp

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"sort"
	"strings"
	"unicode/utf16"
	"unicode/utf8"

	"github.com/soyyo-lang/soyyo/internal/i18n"
	"github.com/soyyo-lang/soyyo/internal/lang"
	"github.com/soyyo-lang/soyyo/internal/rpc"
)

type doc struct {
	uri, path, text string
	problems        []diagnostic
	gone            bool // apagado do disco com a aba aberta
}

type server struct {
	conn     *rpc.Conn
	registry func() *lang.Registry
	reg      *lang.Registry
	fixed    bool // idioma escolhido por SOYYO_LANG ou --lang; o do editor não vale
	version  string
	docs     map[string]*doc       // por URI
	good     map[string]*lang.File // última versão válida de cada arquivo
	snippets bool
	lens     bool
	down     bool
	roots    []string // pastas abertas no editor
	watch    bool     // o editor aceita vigiar arquivos por nós
}

type fileEvent struct {
	URI  string `json:"uri"`
	Type int    `json:"type"` // 3: apagado
}

type folder struct {
	URI string `json:"uri"`
}

func (s *server) folders(add, del []folder) {
	for _, f := range del {
		s.roots = slices.DeleteFunc(s.roots, func(r string) bool { return r == filepath.Clean(toPath(f.URI)) })
	}
	for _, f := range add {
		if p := filepath.Clean(toPath(f.URI)); !slices.Contains(s.roots, p) {
			s.roots = append(s.roots, p)
		}
	}
}

type position struct {
	Line      int `json:"line"`
	Character int `json:"character"`
}
type rng struct {
	Start position `json:"start"`
	End   position `json:"end"`
}
type location struct {
	URI   string `json:"uri"`
	Range rng    `json:"range"`
}
type textEdit struct {
	Range   rng    `json:"range"`
	NewText string `json:"newText"`
}
type diagnostic struct {
	Range    rng    `json:"range"`
	Severity int    `json:"severity"`
	Source   string `json:"source"`
	Message  string `json:"message"`
	Code     string `json:"code,omitempty"`
	fix      string
}
type item struct {
	Label    string    `json:"label"`
	Kind     int       `json:"kind"`
	Detail   string    `json:"detail,omitempty"`
	Doc      any       `json:"documentation,omitempty"`
	Sort     string    `json:"sortText,omitempty"`
	Format   int       `json:"insertTextFormat,omitempty"`
	TextEdit *textEdit `json:"textEdit,omitempty"`
	insert   string
}

// Serve atende até o cliente mandar exit. Devolve o código de saída do processo.
// Sem idioma escolhido em SOYYO_LANG ou --lang (fixed), segue o idioma do editor.
func Serve(r io.Reader, w io.Writer, registry func() *lang.Registry, version string, fixed bool) int {
	s := &server{conn: rpc.New(r, w, true), registry: registry, reg: registry(), fixed: fixed, version: version, docs: map[string]*doc{}, good: map[string]*lang.File{}}
	for {
		m, err := s.conn.Read()
		if err != nil {
			var re *rpc.Error
			if errors.As(err, &re) {
				s.conn.Reply(nil, nil, re)
				continue
			}
			return 1
		}
		if m.Method == "exit" {
			if s.down {
				return 0
			}
			return 1
		}
		s.handle(m)
	}
}

func (s *server) handle(m *rpc.Msg) {
	defer func() {
		if p := recover(); p != nil { // um erro em uma requisição não derruba o editor
			fmt.Fprintln(os.Stderr, "soyyo lsp:", m.Method, p)
			if m.ID != nil {
				s.conn.Reply(m.ID, nil, &rpc.Error{Code: -32603, Message: fmt.Sprint(p)})
			}
		}
	}()
	var p struct {
		TextDocument struct {
			URI  string `json:"uri"`
			Text string `json:"text"`
		} `json:"textDocument"`
		NewName string      `json:"newName"`
		Changes []fileEvent `json:"changes"`
		Files   []struct {
			Old string `json:"oldUri"`
			New string `json:"newUri"`
		} `json:"files"`
		Root    string   `json:"rootUri"`
		Folders []folder `json:"workspaceFolders"`
		Event   struct {
			Added   []folder `json:"added"`
			Removed []folder `json:"removed"`
		} `json:"event"`
		Position       position `json:"position"`
		ContentChanges []struct {
			Text string `json:"text"`
		} `json:"contentChanges"`
		Context struct {
			Diagnostics []diagnostic `json:"diagnostics"`
		} `json:"context"`
		Capabilities struct {
			TextDocument struct {
				Completion struct {
					Item struct {
						Snippet bool `json:"snippetSupport"`
					} `json:"completionItem"`
				} `json:"completion"`
				Rename struct {
					Prepare bool `json:"prepareSupport"`
				} `json:"rename"`
			} `json:"textDocument"`
			Workspace struct {
				Watch struct {
					Dynamic bool `json:"dynamicRegistration"`
				} `json:"didChangeWatchedFiles"`
			} `json:"workspace"`
		} `json:"capabilities"`
		Locale string `json:"locale"`
		Init   struct {
			CodeLens bool `json:"codeLens"`
		} `json:"initializationOptions"`
	}
	json.Unmarshal(m.Params, &p)
	uri := p.TextDocument.URI
	d := s.docs[uri]
	var res any
	switch m.Method {
	case "initialize":
		if !s.fixed {
			if t, ok := i18n.Match(p.Locale); ok {
				i18n.Set(t)
				s.reg = s.registry()
			}
		}
		s.snippets, s.lens = p.Capabilities.TextDocument.Completion.Item.Snippet, p.Init.CodeLens
		caps := map[string]any{
			"textDocumentSync":           map[string]any{"openClose": true, "change": 1, "save": true},
			"completionProvider":         map[string]any{"triggerCharacters": []string{".", "{", "\"", "/", "@"}},
			"hoverProvider":              true,
			"definitionProvider":         true,
			"documentSymbolProvider":     true,
			"documentFormattingProvider": true,
			"codeActionProvider":         map[string]any{"codeActionKinds": []string{"quickfix"}},
			"renameProvider":             true,
			"workspace": map[string]any{
				"workspaceFolders": map[string]any{"supported": true, "changeNotifications": true},
				"fileOperations": map[string]any{"willRename": map[string]any{"filters": []any{
					map[string]any{"scheme": "file", "pattern": map[string]any{"glob": "**/*.{soyyo,json,yaml,yml}", "matches": "file"}},
					map[string]any{"scheme": "file", "pattern": map[string]any{"glob": "**", "matches": "folder"}},
				}}},
			},
		}
		if p.Capabilities.TextDocument.Rename.Prepare {
			caps["renameProvider"] = map[string]any{"prepareProvider": true}
		}
		s.watch = p.Capabilities.Workspace.Watch.Dynamic
		if len(p.Folders) == 0 && p.Root != "" {
			p.Folders = []folder{{p.Root}}
		}
		s.folders(p.Folders, nil)
		if s.lens {
			caps["codeLensProvider"] = map[string]any{}
		}
		res = map[string]any{"capabilities": caps, "serverInfo": map[string]any{"name": "soyyo", "version": s.version}}
	case "": // resposta a um pedido nosso
		return
	case "initialized":
		// Sem isto, só o VS Code avisaria quando um arquivo que não está aberto muda no disco.
		if s.watch {
			s.conn.Request("soyyo.watch", "client/registerCapability", map[string]any{"registrations": []any{map[string]any{"id": "soyyo.watch", "method": "workspace/didChangeWatchedFiles",
				"registerOptions": map[string]any{"watchers": []any{map[string]any{"globPattern": "**/*.{soyyo,json,yaml,yml}"}}}}}})
		}
	case "workspace/didChangeWorkspaceFolders":
		s.folders(p.Event.Added, p.Event.Removed)
	case "shutdown":
		s.down = true
	case "textDocument/didOpen":
		s.docs[uri] = &doc{uri: uri, path: toPath(uri), text: p.TextDocument.Text}
		s.diagnose()
	case "textDocument/didChange":
		if d != nil && len(p.ContentChanges) > 0 {
			d.text, d.gone = p.ContentChanges[len(p.ContentChanges)-1].Text, false
			s.diagnose()
		}
	case "textDocument/didSave":
		if d != nil {
			d.gone = false
		}
		s.diagnose()
	case "workspace/didChangeWatchedFiles":
		p.Changes = slices.DeleteFunc(p.Changes, func(c fileEvent) bool { // package.json de uma biblioteca não é um esquema
			return lang.IsSchema(c.URI) && strings.Contains(c.URI, "/node_modules/")
		})
		if len(p.Changes) == 0 {
			break
		}
		for _, c := range p.Changes {
			if d := s.byPath(toPath(c.URI)); d != nil {
				// Um agente costuma apagar e gravar de novo: vale o que está no disco agora.
				_, err := os.Stat(d.path)
				d.gone = c.Type == 3 && os.IsNotExist(err)
			}
		}
		s.diagnose()
	case "textDocument/didClose":
		delete(s.docs, uri)
		s.conn.Notify("textDocument/publishDiagnostics", map[string]any{"uri": uri, "diagnostics": []diagnostic{}})
		s.diagnose() // quem importa este arquivo volta a valer pelo que está no disco
	case "workspace/willRenameFiles":
		moves := map[string]string{}
		for _, f := range p.Files {
			moves[filepath.Clean(toPath(f.Old))] = filepath.Clean(toPath(f.New))
		}
		res = s.moveFiles(moves)
	case "textDocument/prepareRename", "textDocument/rename":
		if d == nil {
			break
		}
		var err error
		if m.Method == "textDocument/rename" {
			res, err = s.rename(d, p.Position, p.NewName)
		} else {
			res, err = s.prepareRename(d, p.Position)
		}
		if err != nil {
			s.conn.Reply(m.ID, nil, &rpc.Error{Code: -32803, Message: explain(err)})
			return
		}
	case "textDocument/completion", "textDocument/hover", "textDocument/definition", "textDocument/documentSymbol",
		"textDocument/formatting", "textDocument/codeAction", "textDocument/codeLens":
		if d == nil {
			break
		}
		switch strings.TrimPrefix(m.Method, "textDocument/") {
		case "completion":
			res = s.complete(d, p.Position)
		case "hover":
			if t := s.target(d, p.Position); t != nil && t.md != "" {
				res = map[string]any{"contents": map[string]string{"kind": "markdown", "value": t.md}}
			}
		case "definition":
			if t := s.target(d, p.Position); t != nil && t.path != "" {
				res = s.location(t.path, t.pos)
			}
		case "documentSymbol":
			res = s.symbols(d)
		case "formatting":
			edits := []textEdit{}
			if out, err := lang.Format(d.path, d.text); err == nil && out != d.text {
				edits = append(edits, textEdit{rng{End: d.pos(len(d.text))}, out})
			}
			res = edits
		case "codeAction":
			res = s.fixes(d, p.Context.Diagnostics)
		case "codeLens":
			res = s.lenses(d)
		}
	default:
		if m.ID != nil {
			s.conn.Reply(m.ID, nil, &rpc.Error{Code: -32601, Message: "method not found: " + m.Method})
		}
		return
	}
	if m.ID != nil {
		s.conn.Reply(m.ID, res, nil)
	}
}

// ---- posições: o LSP conta unidades UTF-16; o lexer conta caracteres; o texto é UTF-8 ----

func (d *doc) line(n int) (start, end int) {
	for i := 0; i < n; i++ {
		k := strings.IndexByte(d.text[start:], '\n')
		if k < 0 {
			return len(d.text), len(d.text)
		}
		start += k + 1
	}
	if k := strings.IndexByte(d.text[start:], '\n'); k >= 0 {
		return start, start + k
	}
	return start, len(d.text)
}

func (d *doc) offset(p position) int {
	s, e := d.line(p.Line)
	n := 0
	for i, r := range d.text[s:e] {
		if n >= p.Character {
			return s + i
		}
		n += max(1, utf16.RuneLen(r))
	}
	return e
}

func (d *doc) pos(off int) position {
	s := strings.LastIndexByte(d.text[:off], '\n') + 1
	n := 0
	for _, r := range d.text[s:off] {
		n += max(1, utf16.RuneLen(r))
	}
	return position{strings.Count(d.text[:off], "\n"), n}
}

func (d *doc) langOff(p lang.Pos) int {
	s, e := d.line(max(0, p.Line-1))
	for i := 1; i < p.Col && s < e; i++ {
		_, n := utf8.DecodeRuneInString(d.text[s:])
		s += n
	}
	return s
}

func (d *doc) span(p lang.Pos, n int) rng {
	o := d.langOff(p)
	return rng{d.pos(o), d.pos(min(len(d.text), o+n))}
}

func toPath(uri string) string {
	u, err := url.Parse(uri)
	if err != nil || u.Scheme != "file" {
		return uri
	}
	p := u.Path
	if runtime.GOOS == "windows" {
		if u.Host != "" {
			p = "//" + u.Host + p
		} else {
			p = strings.TrimPrefix(p, "/")
		}
	}
	return filepath.FromSlash(p)
}

func toURI(path string) string {
	p := filepath.ToSlash(path)
	if !strings.HasPrefix(p, "/") {
		p = "/" + p
	}
	return (&url.URL{Scheme: "file", Path: p}).String()
}

func (s *server) byPath(path string) *doc {
	path = filepath.Clean(path)
	for _, d := range s.docs {
		if filepath.Clean(d.path) == path {
			return d
		}
	}
	return nil
}

// read prefere o que está aberto no editor ao que está no disco.
func (s *server) read(path string) ([]byte, error) {
	if d := s.byPath(path); d != nil {
		return []byte(d.text), nil
	}
	return os.ReadFile(path)
}

func (s *server) load(path string) (*lang.File, error) {
	path = filepath.Clean(path)
	f, err := lang.LoadWith(path, s.read)
	if err == nil {
		s.good[path] = f
	}
	return f, err
}

// file devolve o arquivo atual ou, se estiver quebrado, a última versão válida.
func (s *server) file(path string) *lang.File {
	if f, err := s.load(path); err == nil {
		return f
	}
	return s.good[filepath.Clean(path)]
}

func (s *server) location(path string, p lang.Pos) *location {
	d := s.byPath(path)
	if d == nil {
		b, err := os.ReadFile(path)
		if err != nil {
			return nil
		}
		d = &doc{uri: toURI(path), path: path, text: string(b)}
	}
	o := d.langOff(p)
	return &location{d.uri, rng{d.pos(o), d.pos(o + len(wordRE.FindString(d.text[o:])))}}
}

// ---- diagnósticos ----

func (s *server) diagnose() {
	for _, d := range s.docs {
		if !d.real() { // o texto antigo de uma tela de comparação: seus erros já não existem
			continue
		}
		out := []diagnostic{}
		if d.gone {
			d.problems = nil
			s.conn.Notify("textDocument/publishDiagnostics", map[string]any{"uri": d.uri, "diagnostics": out})
			continue
		}
		add := func(p lang.Problem) {
			sev := 1
			if p.Severity == "warning" {
				sev = 2
			}
			msg := p.Msg
			if p.Hint != "" {
				msg += "\n" + p.Hint
			}
			out = append(out, diagnostic{d.tokenAt(p.Pos), sev, "soyyo", msg, p.Code, p.Fix})
		}
		f, err := s.load(d.path)
		var bad *lang.Diag
		switch {
		case errors.As(err, &bad) && filepath.Clean(bad.File) == filepath.Clean(d.path):
			var all lang.Diags
			if !errors.As(err, &all) {
				all = lang.Diags{bad}
			}
			for _, x := range all {
				add(lang.Problem{Diag: x, Severity: "error"})
			}
		case bad != nil: // o erro está em um módulo importado
			at := lang.Pos{Line: 1, Col: 1}
			toks, _ := lang.LexTolerant(d.text, at)
			exact := false
			for i, t := range toks {
				if !isID(t, "use") || i+1 >= len(toks) {
					continue
				}
				p := strings.Trim(toks[i+1].Text, `"'`)
				if filepath.Base(p) == filepath.Base(bad.File) {
					at, exact = toks[i+1].Pos, true
				} else if !exact && lang.IsSchema(p) && lang.IsSchema(bad.File) { // o arquivo com o erro veio de um $ref
					at = toks[i+1].Pos
				}
			}
			add(lang.Problem{Diag: lang.NewDiag(at, "module.has_error", "path", filepath.Base(bad.File), "line", bad.Line, "message", bad.Msg), Severity: "error"})
		case err != nil:
			add(lang.Problem{Diag: lang.NewDiag(lang.Pos{Line: 1, Col: 1}, "cli.read_file", "path", d.path, "err", err), Severity: "error"})
		default:
			for _, p := range lang.CheckFile(f, s.reg) {
				if filepath.Clean(p.File) == filepath.Clean(d.path) {
					add(p)
				}
			}
		}
		d.problems = out
		s.conn.Notify("textDocument/publishDiagnostics", map[string]any{"uri": d.uri, "diagnostics": out})
	}
}

// real diz se é um arquivo, e não uma cópia que o editor abre para comparar versões (git:, telas de agentes).
func (d *doc) real() bool {
	return strings.HasPrefix(d.uri, "file:") || strings.HasPrefix(d.uri, "untitled:")
}

func (d *doc) tokenAt(p lang.Pos) rng {
	o := d.langOff(p)
	rest := d.text[o:]
	n := len(wordRE.FindString(rest))
	if n == 0 && rest != "" {
		if toks, _ := lang.LexTolerant(firstLine(rest), lang.Pos{}); len(toks) > 0 {
			n = len(toks[0].Text)
		}
	}
	return d.span(p, max(n, 1))
}

func firstLine(s string) string {
	if k := strings.IndexByte(s, '\n'); k >= 0 {
		return s[:k]
	}
	return s
}

func (s *server) fixes(d *doc, ds []diagnostic) any {
	out := []any{}
	for _, x := range ds {
		// O editor devolve só a parte visível do diagnóstico; a correção fica guardada aqui.
		fix := ""
		for _, k := range d.problems {
			if k.Range == x.Range && k.Message == x.Message {
				fix = k.fix
			}
		}
		r := x.Range
		if x.Code == "syntax.extra_comma" {
			out = append(out, map[string]any{"title": i18n.T("lsp.remove_comma"), "kind": "quickfix", "isPreferred": true, "diagnostics": []diagnostic{x},
				"edit": map[string]any{"changes": map[string][]textEdit{d.uri: {{r, ""}}}}})
			continue
		}
		if fix == "" {
			continue
		}
		if o := d.offset(r.Start); strings.Contains(fix, ".") { // acao.componente
			if c := regexp.MustCompile(`^[\p{L}\p{N}_.]+`).FindString(d.text[o:]); c != "" {
				r.End = d.pos(o + len(c))
			}
		}
		out = append(out, map[string]any{"title": i18n.T("lsp.replace_with", "name", fix), "kind": "quickfix", "isPreferred": true, "diagnostics": []diagnostic{x},
			"edit": map[string]any{"changes": map[string][]textEdit{d.uri: {{r, fix}}}}})
	}
	return out
}

// ---- símbolos e botões de execução ----

func (s *server) symbols(d *doc) any {
	type symbol struct {
		Name   string `json:"name"`
		Detail string `json:"detail,omitempty"`
		Kind   int    `json:"kind"`
		Range  rng    `json:"range"`
		Sel    rng    `json:"selectionRange"`
	}
	out := []symbol{}
	f := s.file(d.path)
	if f == nil {
		return out
	}
	add := func(n, det string, kind int, p lang.Pos) {
		if n != "" {
			r := d.tokenAt(p)
			out = append(out, symbol{n, det, kind, r, r})
		}
	}
	for _, v := range f.Vars {
		add(v.Name, "", 13, v.Pos)
	}
	for _, c := range f.Components {
		add(c.Name, signature(c), 12, c.Pos)
	}
	for _, c := range f.Scenarios {
		add(c.NameSrc, "scenario", 6, c.Pos)
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].Range.Start.Line < out[j].Range.Start.Line })
	return out
}

var interpRE = regexp.MustCompile(`\\\$\\\{[^}]*\\\}`)

func (s *server) lenses(d *doc) any {
	out := []any{}
	f := s.file(d.path)
	if f == nil || len(f.Scenarios) == 0 || !d.real() {
		return out
	}
	add := func(r rng, title string, args ...any) {
		out = append(out, map[string]any{"range": r, "command": map[string]any{"title": title, "command": "soyyo.run", "arguments": args}})
	}
	add(rng{}, i18n.T("lsp.run_file"), d.path)
	for _, c := range f.Scenarios {
		re := "^" + interpRE.ReplaceAllString(regexp.QuoteMeta(c.NameSrc), ".*") + "$"
		add(d.tokenAt(c.Pos), i18n.T("lsp.run"), d.path, re)
	}
	return out
}

func signature(c *lang.Component) string {
	var p []string
	for _, x := range c.Params {
		n := x.Name
		if x.Default != nil {
			n += "?"
		}
		p = append(p, n)
	}
	return c.Name + "(" + strings.Join(p, ", ") + ")"
}
