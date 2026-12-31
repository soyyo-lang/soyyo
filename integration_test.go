package main

import (
	"bufio"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/soyyo-lang/soyyo/internal/engine"
	"github.com/soyyo-lang/soyyo/internal/i18n"
	"github.com/soyyo-lang/soyyo/internal/lsp"
	"github.com/soyyo-lang/soyyo/internal/rpc"
)

// client conversa com um servidor em memória, como um editor ou assistente faria.
type client struct {
	t   *testing.T
	w   io.WriteCloser
	out chan map[string]any
	id  int
	hdr bool
}

func start(t *testing.T, headers bool, serve func(io.Reader, io.Writer)) *client {
	ir, iw := io.Pipe()
	or, ow := io.Pipe()
	go func() { serve(ir, ow); ow.Close() }()
	c := &client{t: t, w: iw, out: make(chan map[string]any, 100), hdr: headers}
	go func() {
		defer close(c.out)
		r := bufio.NewReader(or)
		for {
			var b []byte
			if headers {
				var n int
				if _, err := fmt.Fscanf(r, "Content-Length: %d\r\n\r\n", &n); err != nil {
					return
				}
				b = make([]byte, n)
				io.ReadFull(r, b)
			} else if b, _ = r.ReadBytes('\n'); len(b) == 0 {
				return
			}
			var m map[string]any
			json.Unmarshal(b, &m)
			c.out <- m
		}
	}()
	t.Cleanup(func() { iw.Close() })
	return c
}

func (c *client) send(m map[string]any) {
	m["jsonrpc"] = "2.0"
	b, _ := json.Marshal(m)
	if c.hdr {
		fmt.Fprintf(c.w, "Content-Length: %d\r\n\r\n%s", len(b), b)
	} else {
		c.w.Write(append(b, '\n'))
	}
}

func (c *client) wait(ok func(map[string]any) bool) map[string]any {
	c.t.Helper()
	for {
		select {
		case m, open := <-c.out:
			if !open {
				c.t.Fatal("o servidor fechou")
			}
			if ok(m) {
				return m
			}
		case <-time.After(10 * time.Second):
			c.t.Fatal("sem resposta")
		}
	}
}

func (c *client) call(method string, params any) map[string]any {
	c.t.Helper()
	c.id++
	id := float64(c.id)
	c.send(map[string]any{"id": c.id, "method": method, "params": params})
	return c.wait(func(m map[string]any) bool { return m["id"] == id && m["method"] == nil })
}

const lspLib = `var base = "http://x"
let Pedido = { id: int }
component login(user, senha = "x") {
  doc: "Autentica"
  return { token: user }
}
`

func lspClient(t *testing.T) (*client, string) {
	dir := t.TempDir()
	os.Mkdir(filepath.Join(dir, "lib"), 0o755)
	os.WriteFile(filepath.Join(dir, "lib", "auth.soyyo"), []byte(lspLib), 0o644)
	os.WriteFile(filepath.Join(dir, "data.csv"), nil, 0o644)
	os.WriteFile(filepath.Join(dir, "api.proto"), nil, 0o644)
	c := start(t, true, func(r io.Reader, w io.Writer) { lsp.Serve(r, w, engine.Registry, "t", false) })
	c.call("initialize", obj{"capabilities": obj{"textDocument": obj{"completion": obj{"completionItem": obj{"snippetSupport": true}}}}, "initializationOptions": obj{"codeLens": true}})
	return c, "file://" + filepath.ToSlash(filepath.Join(dir, "t.soyyo"))
}

// open abre o texto; | marca o cursor. Devolve a posição e os diagnósticos.
func (c *client) open(uri, src string) (obj, []any) {
	i := strings.Index(src, "|")
	pos := obj{"line": 0, "character": 0}
	if i >= 0 {
		src = src[:i] + src[i+1:]
		head := src[:i]
		pos = obj{"line": strings.Count(head, "\n"), "character": len([]rune(head[strings.LastIndexByte(head, '\n')+1:]))}
	}
	c.send(map[string]any{"method": "textDocument/didOpen", "params": obj{"textDocument": obj{"uri": uri, "text": src}}})
	d := c.wait(func(m map[string]any) bool { return m["method"] == "textDocument/publishDiagnostics" })
	return obj{"textDocument": obj{"uri": uri}, "position": pos}, d["params"].(map[string]any)["diagnostics"].([]any)
}

func TestLSPCompletion(t *testing.T) {
	c, uri := lspClient(t)
	use := "use \"lib/auth.soyyo\" as auth\n"
	for _, x := range []struct{ src, has, not string }{
		{"|", "scenario component use before", "http let-x status"},
		{"sc|", "scenario", ""},
		{use + "scenario \"x\" {\n  |\n}", "http sql let check auth.login tags repeat", "scenario return"},
		{use + "scenario \"x\" {\n  auth.|\n}", "login", "Pedido"},
		{use + "scenario \"x\" {\n  let s = auth.|\n}", "login Pedido base", ""},
		{use + "scenario \"x\" {\n  auth.login { | }\n}", "user senha expect eventually", "get"},
		{use + "scenario \"x\" {\n  auth.login { user: \"a\", | }\n}", "senha", "user"},
		{"scenario \"x\" {\n  http { get: \"x\", | }\n}", "headers body expect timeout", "get post status"},
		{"scenario \"x\" {\n  http { get: \"x\", expect { | } }\n}", "status body time", "get expect"},
		{"scenario \"x\" {\n  http { get: \"x\", expect { status: 2, body: { id: | } } }\n}", "int uuid contains", "status"},
		{"scenario \"x\" {\n  http { get: \"x\", eventually: 1s, while: { | } }\n}", "status body time", "get expect"},
		{"scenario \"x\" {\n  http { get: \"x\", eventually: 1s, | }\n}", "while every", "status"},
		{"scenario \"x\" {\n  let r = http { get: \"x\" }\n  check r.|", "status body headers time", "get"},
		{"scenario \"x\" {\n  let r = http { get: \"x\" }\n  check r.st|atus == 2\n}", "status", ""},
		{"scenario \"x\" {\n  let r = http { get: \"x\" }\n  log \"tempo ${r.|}\"\n}", "status time", ""},
		{"scenario \"x\" {\n  let r = http { get: \"x\" }\n  log \"tempo ${|", "r uuid", "http"},
		{"scenario \"x\" {\n  log \"|", "", "r http uuid"},
		{use + "scenario \"x\" {\n  let s = auth.login { user: \"a\" }\n  log s.|\n}", "token", ""},
		{"scenario \"x\" {\n  perf: { | }\n}", "p95 error_rate", "tags"},
		{"suite \"x\" { | }", "tags serial", "perf"},
		{"component c(aa, bb = 1) {\n  log |\n}", "aa bb", ""},
		{"component c(aa) {\n  |\n}", "return http", ""},
		{"let Arvore = { filhos: [...|] }", "Arvore", ""},
		{"let total = |", "uuid", "total"},
		{"before {\n  let sessao = 1\n}\nscenario \"x\" {\n  log |\n}", "sessao", ""},
		{"before {\n  let sessao = 1\n}\ncomponent c() {\n  log |\n}", "", "sessao"},
		{"scenario \"x\" {\n  parallel {\n    let a = 1\n  }\n  log |\n}", "a", ""},
		{"scenario \"n ${|}\" for caso in [1] {\n}", "caso", ""},
		{"scenario \"x\" for caso in [{ a: 1 }] {\n  log |\n}", "caso", ""},
		{"scenario \"a\" {\n  let some = 1\n}\nscenario \"x\" {\n  log |\n}", "", "some"},
		{"use \"|", "lib/", "t.soyyo"},
		{"use \"lib/|", "auth.soyyo", ""},
		{"scenario \"x\" {\n  let a = file(\"|\")\n}", "lib/ data.csv", "t.soyyo http"},
		{"scenario \"x\" {\n  let a = json(file(\"lib/|\"))\n}", "auth.soyyo", "data.csv"},
		{"scenario \"x\" {\n  grpc { proto: \"|\" }\n}", "lib/ api.proto", "data.csv"},
		{"scenario \"x\" {\n  grpc { proto: [\"lib\", \"|\"] }\n}", "api.proto", "data.csv"},
		{"scenario \"x\" {\n  http { multipart: { note: \"a\", sheet: \"@|\" } }\n}", "data.csv lib/", ""},
		{"scenario \"x\" {\n  http { multipart: { note: \"|\" } }\n}", "", "data.csv lib/"},
		{"scenario \"x\" {\n  http { body: { a: \"|\" } }\n}", "", "data.csv lib/"},
		{"# comentário |", "", "scenario"},
		{"scenario \"x\" {\n  log 1 # nota |\n}", "", "http"},
	} {
		p, _ := c.open(uri, x.src)
		got := []string{}
		for _, i := range c.call("textDocument/completion", p)["result"].(map[string]any)["items"].([]any) {
			got = append(got, i.(map[string]any)["label"].(string))
		}
		for _, w := range strings.Fields(x.has) {
			if !slices.Contains(got, w) {
				t.Errorf("%q\n  faltou %s em %v", x.src, w, got)
			}
		}
		for _, w := range strings.Fields(x.not) {
			if slices.Contains(got, w) {
				t.Errorf("%q\n  não devia ter %s", x.src, w)
			}
		}
	}
}

func TestLSPHoverAndDefinition(t *testing.T) {
	c, uri := lspClient(t)
	use := "use \"lib/auth.soyyo\" as auth\n"
	for _, x := range []struct{ src, hover, def string }{
		{"scenario \"x\" {\n  ht|tp { get: \"x\" }\n}", "HTTP request", ""},
		{"scenario \"x\" {\n  http { get: \"x\", even|tually: 1s }\n}", "Tries again", ""},
		{"scenario \"x\" {\n  http { get: \"x\", expect { sta|tus: 200 } }\n}", "int", ""},
		{use + "scenario \"x\" {\n  auth.log|in { user: \"a\" }\n}", "Autentica", "auth.soyyo:3:11"},
		{use + "scenario \"x\" {\n  au|th.login { user: \"a\" }\n}", "login(user, senha?)", "auth.soyyo:1:1"},
		{use + "scenario \"x\" {\n  auth.login { us|er: \"a\" }\n}", "Required", "auth.soyyo:3:17"},
		{use + "let p = auth.Ped|ido", "let Pedido", "auth.soyyo:2:5"},
		{"scenario \"é😀\" {\n  let valor = 1\n  log \"é😀 ${val|or}\"\n}", "let valor = 1", "t.soyyo:2:7"},
		{"let a = uu|id()", "UUID v4", ""},
		{"let No = { filhos: [...N|o] }", "let No", "t.soyyo:1:5"},
		{"scenario \"x\" {\n  let No = { f?: N|o }\n}", "let No", "t.soyyo:2:7"},
		{"let A = { b?: |B }\nlet B = { a: A }", "let B", "t.soyyo:2:5"},
		{"let date = { d: da|te }", "**date**", ""},
		{"let a = { b: uu|id }", "UUID format", ""},
		{"use \"lib/au|th.soyyo\" as auth", "", "auth.soyyo:1:1"},
		{"sce|nario \"x\" {}", "A test", ""},
		{"scenario \"ht|tp\" {}", "", ""},
	} {
		p, _ := c.open(uri, x.src)
		if strings.Contains(x.src, "😀") { // em UTF-16 o emoji conta 2
			p["position"].(obj)["character"] = p["position"].(obj)["character"].(int) + 1
		}
		h, _ := json.Marshal(c.call("textDocument/hover", p)["result"])
		if x.hover == "" && string(h) != "null" || !strings.Contains(string(h), x.hover) {
			t.Errorf("hover %q: %s", x.src, h)
		}
		got := ""
		if l, ok := c.call("textDocument/definition", p)["result"].(map[string]any); ok {
			s := l["range"].(map[string]any)["start"].(map[string]any)
			got = fmt.Sprintf("%s:%v:%v", l["uri"].(string)[strings.LastIndex(l["uri"].(string), "/")+1:], s["line"].(float64)+1, s["character"].(float64)+1)
		}
		if got != x.def {
			t.Errorf("definição %q: %q, queria %q", x.src, got, x.def)
		}
	}
}

func TestLSPDiagnosticsFixFormat(t *testing.T) {
	c, uri := lspClient(t)
	p, d := c.open(uri, "scenario \"x\" {\n  htpp { get: \"a\" }\n}")
	if len(d) != 1 {
		t.Fatal(d)
	}
	r := d[0].(map[string]any)["range"].(map[string]any)
	if s, e := r["start"].(map[string]any), r["end"].(map[string]any); s["line"] != 1. || s["character"] != 2. || e["character"] != 6. {
		t.Error(r)
	}
	fix, _ := json.Marshal(c.call("textDocument/codeAction", obj{"textDocument": p["textDocument"], "context": obj{"diagnostics": d}})["result"])
	if !strings.Contains(string(fix), `"newText":"http"`) {
		t.Error(string(fix))
	}
	if _, d := c.open(uri, "scenario \"x\" {"); len(d) != 1 || !strings.Contains(fmt.Sprint(d), "never closed") {
		t.Error(d)
	}
	for _, x := range [][2]string{
		{"let a = { x: 1,, y: 2 }", `"newText":""`},
		{"use \"lib/auth\" as auth", `"newText":"\"lib/auth.soyyo\""`},
	} {
		p, d := c.open(uri, x[0])
		fix, _ := json.Marshal(c.call("textDocument/codeAction", obj{"textDocument": p["textDocument"], "context": obj{"diagnostics": d}})["result"])
		if len(d) != 1 || !strings.Contains(string(fix), x[1]) {
			t.Errorf("%s: %s %v", x[0], fix, d)
		}
	}
	// O erro em um módulo aberto e não salvo aparece no use de quem importa.
	lib := strings.Replace(uri, "t.soyyo", "lib/auth.soyyo", 1)
	c.open(uri, "use \"lib/auth.soyyo\" as auth\nscenario \"x\" { log 1 }")
	c.send(map[string]any{"method": "textDocument/didOpen", "params": obj{"textDocument": obj{"uri": lib, "text": "let = 1"}}})
	c.wait(func(m map[string]any) bool {
		s := fmt.Sprint(m["params"])
		return strings.Contains(s, "t.soyyo") && strings.Contains(s, "has an error on line 1")
	})
	p, _ = c.open(uri, "scenario \"x ${c}\" for c in [1] {\nlog   c\n}")
	f, _ := json.Marshal(c.call("textDocument/formatting", p)["result"])
	if !strings.Contains(string(f), `\n  log c\n`) {
		t.Error(string(f))
	}
	l, _ := json.Marshal(c.call("textDocument/codeLens", p)["result"])
	if !strings.Contains(string(l), `"^x .*$"`) {
		t.Error(string(l))
	}
	if s := fmt.Sprint(c.call("textDocument/documentSymbol", p)["result"]); !strings.Contains(s, "x ${c}") {
		t.Error(s)
	}
	if c.call("nada/disso", obj{})["error"] == nil {
		t.Error("método desconhecido deveria dar erro")
	}
}

// Um agente muda os arquivos por fora do editor: nenhum erro antigo pode sobrar na tela.
func TestLSPForgetsOldProblems(t *testing.T) {
	c, uri := lspClient(t)
	file := func(u string) string { return filepath.FromSlash(strings.TrimPrefix(u, "file://")) }
	lib := strings.Replace(uri, "t.soyyo", "lib/auth.soyyo", 1)
	problems := func(u string, n int) {
		t.Helper()
		c.wait(func(m map[string]any) bool {
			p, _ := m["params"].(map[string]any)
			return m["method"] == "textDocument/publishDiagnostics" && p["uri"] == u && len(p["diagnostics"].([]any)) == n
		})
	}
	open := func(u, s string) {
		c.send(map[string]any{"method": "textDocument/didOpen", "params": obj{"textDocument": obj{"uri": u, "text": s}}})
	}
	changed := func(u string, kind int) {
		c.send(map[string]any{"method": "workspace/didChangeWatchedFiles", "params": obj{"changes": []obj{{"uri": u, "type": kind}}}})
	}
	const bad = "scenario \"x\" {\n  htpp { get: \"a\" }\n}"

	// Módulo que não está aberto, estragado e depois corrigido no disco.
	open(uri, "use \"lib/auth.soyyo\" as auth\nscenario \"x\" { log auth.base }")
	problems(uri, 0)
	os.WriteFile(file(lib), []byte("let = 1"), 0o644)
	changed(lib, 2)
	problems(uri, 1)
	os.WriteFile(file(lib), []byte(lspLib), 0o644)
	changed(lib, 2)
	problems(uri, 0)

	// Módulo com um erro que não foi salvo: ao fechar a aba, vale o disco.
	open(lib, "let = 1")
	problems(uri, 1)
	c.send(map[string]any{"method": "textDocument/didClose", "params": obj{"textDocument": obj{"uri": lib}}})
	problems(uri, 0)

	// Arquivo apagado com a aba aberta. Apagar e gravar de novo não é apagar.
	other := strings.Replace(uri, "t.soyyo", "other.soyyo", 1)
	open(other, bad)
	problems(other, 1)
	changed(other, 3)
	problems(other, 0)
	os.WriteFile(file(other), []byte(bad), 0o644)
	changed(other, 3)
	problems(other, 1)

	// O texto antigo das telas de comparação nunca vira problema.
	for _, u := range []string{strings.Replace(uri, "file:", "git:", 1) + "?ref=HEAD", strings.Replace(uri, "file:", "_agent_diff_left:", 1)} {
		open(u, bad)
	}
	c.send(map[string]any{"id": 900, "method": "nada"})
	c.wait(func(m map[string]any) bool {
		if p, ok := m["params"].(map[string]any); ok && !strings.HasPrefix(fmt.Sprint(p["uri"]), "file:") {
			t.Error(m)
		}
		return m["id"] == 900.
	})
}

func TestLSPWatchesAndRenames(t *testing.T) {
	dir := t.TempDir()
	os.WriteFile(filepath.Join(dir, "auth.soyyo"), []byte(lspLib), 0o644)
	root := "file://" + filepath.ToSlash(dir)
	c := start(t, true, func(r io.Reader, w io.Writer) { lsp.Serve(r, w, engine.Registry, "t", false) })
	caps := c.call("initialize", obj{"rootUri": root, "capabilities": obj{"workspace": obj{"didChangeWatchedFiles": obj{"dynamicRegistration": true}}, "textDocument": obj{"rename": obj{"prepareSupport": true}}}})
	if s := fmt.Sprint(caps); !strings.Contains(s, "prepareProvider") || !strings.Contains(s, "willRename") {
		t.Error(s)
	}
	c.send(map[string]any{"method": "initialized", "params": obj{}})
	ask := c.wait(func(m map[string]any) bool { return m["method"] == "client/registerCapability" })
	c.send(map[string]any{"id": ask["id"], "result": nil})

	p, _ := c.open(root+"/t.soyyo", "use \"auth.soyyo\"\nscenario \"x\" { auth.log|in { user: 1 } }")
	if s := fmt.Sprint(c.call("textDocument/prepareRename", p)["result"]); !strings.Contains(s, "placeholder:login") {
		t.Error(s)
	}
	p["newName"] = "enter"
	if s := fmt.Sprint(c.call("textDocument/rename", p)["result"]); strings.Count(s, "newText:enter") != 2 || !strings.Contains(s, "/auth.soyyo:") {
		t.Error(s)
	}
	p["newName"] = "http"
	if s := fmt.Sprint(c.call("textDocument/rename", p)["error"]); !strings.Contains(s, "choose another name") {
		t.Error(s)
	}
	mv := c.call("workspace/willRenameFiles", obj{"files": []obj{{"oldUri": root + "/auth.soyyo", "newUri": root + "/conta.soyyo"}}})
	if s := fmt.Sprint(mv["result"]); !strings.Contains(s, "newText:conta.soyyo") || strings.Count(s, "newText:") != 2 {
		t.Error(s)
	}
}

// Sem SOYYO_LANG, o editor decide o idioma.
func TestLSPFollowsEditorLanguage(t *testing.T) {
	defer i18n.Set(i18n.Default)
	c := start(t, true, func(r io.Reader, w io.Writer) { lsp.Serve(r, w, engine.Registry, "t", false) })
	c.call("initialize", obj{"locale": "pt-br", "capabilities": obj{}})
	p, d := c.open("file:///t.soyyo", "scenario \"x\" { ht|pp { } }")
	x := d[0].(map[string]any)
	if x["code"] != "action.unknown" || !strings.Contains(x["message"].(string), "você quis dizer `http`?") {
		t.Error(x)
	}
	p, _ = c.open("file:///t.soyyo", "scenario \"x\" { ht|tp { get: \"a\" } }")
	if h := fmt.Sprint(c.call("textDocument/hover", p)["result"]); !strings.Contains(h, "Requisição HTTP") {
		t.Error(h)
	}
}

func mcpClient(t *testing.T, ro bool) (*client, string) {
	dir, _ := filepath.EvalSymlinks(t.TempDir())
	t.Chdir(dir)
	return start(t, false, func(r io.Reader, w io.Writer) { serveMCP(r, w, dir, ro) }), dir
}

var modernMeta = obj{metaVersion: mcpModern, metaCaps: obj{}}

func (c *client) tool(name string, args obj) (string, bool) {
	c.t.Helper()
	r := c.call("tools/call", obj{"name": name, "arguments": args, "_meta": modernMeta})
	if r["error"] != nil {
		c.t.Fatal(r["error"])
	}
	x := r["result"].(map[string]any)
	e, _ := x["isError"].(bool)
	return x["content"].([]any)[0].(map[string]any)["text"].(string), e
}

func TestMCPProtocol(t *testing.T) {
	c, _ := mcpClient(t, false)
	r := c.call("server/discover", obj{"_meta": modernMeta})["result"].(map[string]any)
	if r["resultType"] != "complete" || r["ttlMs"] == nil || r["cacheScope"] != "public" || r["supportedVersions"].([]any)[0] != mcpModern {
		t.Error(r)
	}
	code := func(m map[string]any) any { e, _ := m["error"].(map[string]any); return e["code"] }
	if g := code(c.call("tools/list", obj{"_meta": obj{metaVersion: "1900-01-01", metaCaps: obj{}}})); g != -32022. {
		t.Error(g)
	}
	if g := code(c.call("tools/list", obj{"_meta": obj{metaVersion: mcpModern}})); g != -32602. {
		t.Error(g)
	}
	r = c.call("initialize", obj{"protocolVersion": "2025-06-18", "capabilities": obj{}})["result"].(map[string]any)
	if r["protocolVersion"] != "2025-06-18" || r["resultType"] != nil {
		t.Error(r)
	}
	if g := code(c.call("nada", obj{})); g != -32601. {
		t.Error(g)
	}
	io.WriteString(c.w, "{quebrado\n")
	c.wait(func(m map[string]any) bool { return code(m) == -32700. })
}

func TestMCPTools(t *testing.T) {
	c, dir := mcpClient(t, false)
	os.WriteFile("a.soyyo", []byte("var n = 1\nscenario \"soma\" {\n  check n == 1\n}\nscenario \"outro\" { log n }"), 0o644)
	if s, e := c.tool("soyyo_docs", obj{}); e || !strings.Contains(s, "Three rules") || !strings.Contains(s, "### http") {
		t.Error(clip(s))
	}
	if s, e := c.tool("soyyo_docs", obj{"topic": "redis"}); e || !strings.HasPrefix(s, "### redis") || strings.Contains(s, "### sql") {
		t.Error(clip(s))
	}
	if s, _ := c.tool("soyyo_check", obj{"source": "scenario \"x\" { htpp { } }"}); !strings.Contains(s, `"ok": false`) || !strings.Contains(s, "`http`") {
		t.Error(s)
	}
	os.WriteFile("api.yaml", []byte(hintContract), 0o644)
	if s, isErr := c.tool("soyyo_list", obj{"paths": []string{"api.yaml"}, "match": "addOrder"}); isErr || !strings.Contains(s, `use \"api.yaml\" as api`) || !strings.Contains(s, "api.addOrder { url: base") || strings.Contains(s, "sendForm") {
		t.Error(s)
	}
	if s, isErr := c.tool("soyyo_list", obj{"paths": []string{"nada.yaml"}}); !isErr || !strings.Contains(s, "nada.yaml") {
		t.Error(s)
	}
	if s, _ := c.tool("soyyo_list", obj{}); !strings.Contains(s, `"soma"`) {
		t.Error(s)
	}
	if s, _ := c.tool("soyyo_run", obj{}); !strings.Contains(s, `"status": "passed"`) || !strings.Contains(s, `"passed": 2`) {
		t.Error(s)
	}
	if s, _ := c.tool("soyyo_run", obj{"vars": obj{"n": 2}, "match": "soma", "html_report": "out/r.html"}); !strings.Contains(s, `"status": "failed"`) || !strings.Contains(s, `"actual": "2"`) {
		t.Error(s)
	}
	if _, err := os.Stat(filepath.Join(dir, "out/r.html")); err != nil {
		t.Error(err)
	}
	os.Symlink("/etc", "fora")
	for _, a := range []obj{{"paths": []string{"../x"}}, {"paths": []string{"/etc"}}, {"paths": []string{"fora"}}, {"html_report": "../x.html"}, {"tags": []string{"nao"}}, {"inventado": 1}} {
		if s, e := c.tool("soyyo_run", a); !e {
			t.Errorf("%v deveria dar erro: %s", a, s)
		}
	}
}

func clip(s string) string { return s[:min(200, len(s))] }

func TestMCPCancelProgressReadOnly(t *testing.T) {
	c, _ := mcpClient(t, false)
	os.WriteFile("a.soyyo", []byte("scenario \"rapido\" { log 1 }\nscenario \"lento\" {\n  after { exec { cmd: \"echo x > limpou\" } }\n  exec { cmd: \"echo x > comecou; sleep 30\" }\n}"), 0o644)
	m := obj{metaVersion: mcpModern, metaCaps: obj{}, "progressToken": "p"}
	c.send(map[string]any{"id": "longa", "method": "tools/call", "params": obj{"name": "soyyo_run", "arguments": obj{}, "_meta": m}})
	c.wait(func(m map[string]any) bool { return m["method"] == "notifications/progress" })
	waitFile := func(name, msg string) {
		for i := 0; ; i++ {
			if _, err := os.Stat(name); err == nil {
				return
			}
			if i > 100 {
				t.Fatal(msg)
			}
			time.Sleep(50 * time.Millisecond)
		}
	}
	waitFile("comecou", "o cenário lento não começou") // cancelado antes disso, não haveria o que limpar
	c.send(map[string]any{"method": "notifications/cancelled", "params": obj{"requestId": "longa"}})
	waitFile("limpou", "a limpeza não rodou depois do cancelamento")
	c2, _ := mcpClient(t, true)
	if s := fmt.Sprint(c2.call("tools/list", obj{"_meta": modernMeta})); strings.Contains(s, "soyyo_run") {
		t.Error("--read-only não deveria oferecer soyyo_run")
	}
	if c2.call("tools/call", obj{"name": "soyyo_run", "_meta": modernMeta})["error"] == nil {
		t.Error("--read-only deveria recusar soyyo_run")
	}
}

func FuzzLSPContext(f *testing.F) {
	b, _ := os.ReadFile("examples/05-http.soyyo")
	f.Add(string(b), 300)
	f.Fuzz(func(t *testing.T, s string, n int) {
		if n < 0 {
			n = -n
		}
		q := obj{"textDocument": obj{"uri": "file:///x.soyyo", "text": s}, "position": obj{"line": n % 40, "character": n % 50}, "contentChanges": []obj{}, "newName": "novo"}
		var in, out strings.Builder
		c := rpc.New(strings.NewReader(""), &in, true)
		c.Notify("textDocument/didOpen", q)
		for i, m := range []string{"completion", "hover", "definition", "formatting", "documentSymbol", "codeLens", "prepareRename", "rename"} {
			b, _ := json.Marshal(obj{"jsonrpc": "2.0", "id": i, "method": "textDocument/" + m, "params": q})
			fmt.Fprintf(&in, "Content-Length: %d\r\n\r\n%s", len(b), b)
		}
		lsp.Serve(strings.NewReader(in.String()), &out, engine.Registry, "t", false)
		if strings.Contains(out.String(), "-32603") {
			t.Error(out.String())
		}
	})
}

// O esquema muda fora do editor: os avisos do teste mudam junto. Um erro em um arquivo citado por $ref aparece no use.
func TestLSPSchemaChanges(t *testing.T) {
	c, uri := lspClient(t)
	dir := filepath.Dir(strings.TrimPrefix(uri, "file://"))
	write := func(name, s string) { os.WriteFile(filepath.Join(dir, name), []byte(s), 0o644) }
	write("order.json", `{ "$defs": { "Item": { "type": "object", "properties": { "sku": { "$ref": "sku.json" } } } } }`)
	write("sku.json", `{ "type": "string" }`)
	_, d := c.open(uri, "use \"order.json\"\nlet o = fake(order.Item, { sku: \"a\" })\n")
	if len(d) > 0 {
		t.Fatal(d)
	}
	changed := func(name string) []any {
		c.send(map[string]any{"method": "workspace/didChangeWatchedFiles", "params": obj{"changes": []any{obj{"uri": "file://" + filepath.ToSlash(filepath.Join(dir, name)), "type": 2}}}})
		m := c.wait(func(m map[string]any) bool { return m["method"] == "textDocument/publishDiagnostics" })
		return m["params"].(map[string]any)["diagnostics"].([]any)
	}
	write("order.json", `{ "$defs": { "Item": { "type": "object", "properties": { "code": { "$ref": "sku.json" } } } } }`)
	if d := changed("order.json"); len(d) != 1 || d[0].(map[string]any)["code"] != "fake.unknown_field" {
		t.Error(d)
	}
	write("sku.json", `{ "type": "strng" }`)
	d = changed("sku.json")
	if len(d) != 1 || d[0].(map[string]any)["code"] != "module.has_error" || !strings.Contains(d[0].(map[string]any)["message"].(string), "sku.json") {
		t.Fatal(d)
	}
	if s := d[0].(map[string]any)["range"].(map[string]any)["start"].(map[string]any); s["character"] != 4. {
		t.Error(s)
	}
}
