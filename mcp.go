package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"runtime/debug"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/soyyo-lang/soyyo/internal/engine"
	"github.com/soyyo-lang/soyyo/internal/i18n"
	"github.com/soyyo-lang/soyyo/internal/lang"
	"github.com/soyyo-lang/soyyo/internal/report"
	"github.com/soyyo-lang/soyyo/internal/rpc"
)

// O servidor fala as duas gerações do MCP. A partir de 2026-07-28 cada requisição traz a versão em
// _meta e não há sessão; antes disso, o cliente abre com initialize.
const (
	mcpModern   = "2026-07-28"
	metaVersion = "io.modelcontextprotocol/protocolVersion"
	metaCaps    = "io.modelcontextprotocol/clientCapabilities"
	metaServer  = "io.modelcontextprotocol/serverInfo"
)

var mcpLegacy = []string{"2025-11-25", "2025-06-18", "2025-03-26", "2024-11-05"}

type obj = map[string]any

type mcpServer struct {
	conn     *rpc.Conn
	root     string
	readOnly bool
	mu       sync.Mutex
	running  map[string]context.CancelFunc
	wg       sync.WaitGroup
}

func cmdMCP(args []string) int {
	f := flag.NewFlagSet("mcp", flag.ContinueOnError)
	root := f.String("root", ".", "")
	ro := f.Bool("read-only", false, "")
	if _, err := parse(f, args); err != nil {
		return 2
	}
	// Com a raiz como diretório atual, os caminhos dos resultados ficam curtos e relativos.
	if err := os.Chdir(*root); err != nil {
		return die(err)
	}
	wd, err := os.Getwd()
	if err != nil {
		return die(err)
	}
	if wd, err = filepath.EvalSymlinks(wd); err != nil {
		return die(err)
	}
	return serveMCP(os.Stdin, os.Stdout, wd, *ro)
}

func serveMCP(r io.Reader, w io.Writer, root string, readOnly bool) int {
	s := &mcpServer{conn: rpc.New(r, w, false), root: root, readOnly: readOnly, running: map[string]context.CancelFunc{}}
	for {
		m, err := s.conn.Read()
		if err != nil {
			var re *rpc.Error
			if errors.As(err, &re) {
				s.conn.Reply(nil, nil, re)
				continue
			}
			// O cliente saiu: cancela o que estiver rodando e espera a limpeza dos cenários.
			s.mu.Lock()
			for _, c := range s.running {
				c()
			}
			s.mu.Unlock()
			s.wg.Wait()
			if errors.Is(err, io.EOF) {
				return 0
			}
			return 1
		}
		s.dispatch(m)
	}
}

func (s *mcpServer) dispatch(m *rpc.Msg) {
	var p struct {
		Name      string          `json:"name"`
		URI       string          `json:"uri"`
		Arguments json.RawMessage `json:"arguments"`
		Version   string          `json:"protocolVersion"`
		RequestID json.RawMessage `json:"requestId"`
		Meta      obj             `json:"_meta"`
	}
	bad := json.Unmarshal(m.Params, &p) != nil && len(m.Params) > 0
	if m.ID == nil { // notificação: nunca tem resposta
		if m.Method == "notifications/cancelled" {
			s.mu.Lock()
			if c := s.running[string(p.RequestID)]; c != nil {
				c()
			}
			s.mu.Unlock()
		}
		return
	}
	fail := func(code int, msg string, data any) {
		s.conn.Reply(m.ID, nil, &rpc.Error{Code: code, Message: msg, Data: data})
	}
	if bad {
		fail(-32602, "invalid params", nil)
		return
	}
	info := obj{"name": "soyyo", "title": "Soyyo", "version": engine.Version}
	raw, hasVersion := p.Meta[metaVersion]
	modern := hasVersion || m.Method == "server/discover"
	if modern {
		v, _ := raw.(string)
		if _, ok := p.Meta[metaCaps].(map[string]any); v == "" || !ok {
			fail(-32602, "missing "+metaVersion+" and "+metaCaps+" in _meta", nil)
			return
		}
		if v != mcpModern {
			fail(-32022, "Unsupported protocol version", obj{"supported": append([]string{mcpModern}, mcpLegacy...), "requested": v})
			return
		}
	}
	// cache só vale nas respostas que a especificação marca como cacheáveis
	reply := func(r obj, cache bool) {
		if modern {
			r["resultType"] = "complete"
			r["_meta"] = obj{metaServer: info}
			if cache {
				r["ttlMs"], r["cacheScope"] = 3600000, "public"
			}
		}
		s.conn.Reply(m.ID, r, nil)
	}
	caps := obj{"tools": obj{}, "resources": obj{}}
	switch m.Method {
	case "server/discover":
		reply(obj{"supportedVersions": append([]string{mcpModern}, mcpLegacy...), "capabilities": caps, "instructions": i18n.T("mcp.instructions")}, true)
	case "initialize":
		v := p.Version
		if !slices.Contains(mcpLegacy, v) {
			v = mcpLegacy[0]
		}
		reply(obj{"protocolVersion": v, "capabilities": caps, "serverInfo": info, "instructions": i18n.T("mcp.instructions")}, false)
	case "ping":
		reply(obj{}, false)
	case "tools/list":
		reply(obj{"tools": s.tools()}, true)
	case "resources/list":
		reply(obj{"resources": []obj{{"uri": docsURI, "name": "language", "title": i18n.T("mcp.guide"), "mimeType": "text/markdown"}}}, true)
	case "resources/templates/list":
		reply(obj{"resourceTemplates": []obj{}}, true)
	case "resources/read":
		if p.URI != docsURI {
			code := -32602
			if !modern {
				code = -32002
			}
			fail(code, "resource not found: "+p.URI, nil)
			return
		}
		reply(obj{"contents": []obj{{"uri": docsURI, "mimeType": "text/markdown", "text": docsText()}}}, true)
	case "tools/call":
		if !slices.ContainsFunc(s.tools(), func(t obj) bool { return t["name"] == p.Name }) {
			fail(-32602, "unknown tool: "+p.Name, nil)
			return
		}
		ctx, cancel := context.WithCancel(context.Background())
		id := string(m.ID)
		s.mu.Lock()
		s.running[id] = cancel
		s.mu.Unlock()
		s.wg.Add(1)
		go func() {
			defer s.wg.Done()
			var out any
			var err error
			func() {
				defer func() {
					if r := recover(); r != nil {
						fmt.Fprintf(os.Stderr, "soyyo mcp: %v\n%s", r, debug.Stack())
						err = i18n.E("mcp.internal", "err", r)
					}
				}()
				out, err = s.call(ctx, p.Name, p.Arguments, p.Meta["progressToken"])
			}()
			cancelled := ctx.Err() != nil
			s.mu.Lock()
			delete(s.running, id)
			s.mu.Unlock()
			cancel()
			if cancelled { // quem cancelou não espera resposta
				return
			}
			if err != nil { // erro de uso volta como resultado, para o modelo poder corrigir
				reply(obj{"content": []obj{{"type": "text", "text": withHint(err)}}, "isError": true}, false)
				return
			}
			res := obj{}
			if t, ok := out.(string); ok {
				res["content"] = []obj{{"type": "text", "text": t}}
			} else {
				var b strings.Builder
				report.WriteJSON(&b, out)
				res["content"] = []obj{{"type": "text", "text": b.String()}}
				res["structuredContent"] = out
			}
			reply(res, false)
		}()
	default:
		fail(-32601, "method not found: "+m.Method, nil)
	}
}

// withHint junta mensagem e dica em um texto só, para o modelo saber o que corrigir.
func withHint(err error) string {
	var l []string
	for _, p := range diags(err) {
		t := p.Msg
		if p.Line > 0 {
			t = fmt.Sprintf("%d:%d: %s", p.Line, p.Col, t)
		}
		if p.Hint != "" {
			t += "\n" + i18n.T("hint") + ": " + p.Hint
		}
		l = append(l, t)
	}
	return strings.Join(l, "\n")
}

const docsURI = "soyyo://docs/language"

func (s *mcpServer) tools() []obj {
	str := func(d string) obj { return obj{"type": "string", "description": d} }
	list := func(d string) obj { return obj{"type": "array", "items": obj{"type": "string"}, "description": d} }
	paths := list(i18n.T("mcp.paths"))
	tool := func(name, title, desc string, ann, props obj, req ...string) obj {
		sc := obj{"type": "object", "properties": props, "additionalProperties": false}
		if len(req) > 0 {
			sc["required"] = req
		}
		return obj{"name": name, "title": title, "description": desc, "inputSchema": sc, "annotations": ann}
	}
	ro := obj{"readOnlyHint": true, "openWorldHint": false}
	t := []obj{
		tool("soyyo_docs", i18n.T("mcp.docs.title"), i18n.T("mcp.docs"), ro,
			obj{"topic": str(i18n.T("mcp.topic"))}),
		tool("soyyo_check", i18n.T("mcp.check.title"), i18n.T("mcp.check"), ro,
			obj{"paths": paths, "source": str(i18n.T("mcp.source")), "source_path": str(i18n.T("mcp.source_path"))}),
		tool("soyyo_list", i18n.T("mcp.list.title"), i18n.T("mcp.list"), ro, obj{"paths": paths, "match": str(i18n.T("mcp.list.match"))}),
		tool("soyyo_format", i18n.T("mcp.format.title"), i18n.T("mcp.format"), ro, obj{"source": str(i18n.T("mcp.source"))}, "source"),
	}
	if !s.readOnly {
		t = append(t, tool("soyyo_run", i18n.T("mcp.run.title"), i18n.T("mcp.run"),
			obj{"readOnlyHint": false, "destructiveHint": true, "idempotentHint": false, "openWorldHint": true},
			obj{"paths": paths, "tags": list(i18n.T("mcp.tags")), "match": str(i18n.T("mcp.match")),
				"vars":            obj{"type": "object", "description": i18n.T("mcp.vars")},
				"parallel":        obj{"type": "integer", "minimum": 1, "description": i18n.T("mcp.parallel")},
				"repeat":          obj{"type": "integer", "minimum": 1, "description": i18n.T("mcp.repeat")},
				"seed":            str(i18n.T("mcp.seed")),
				"timeout_seconds": obj{"type": "number", "exclusiveMinimum": 0, "description": i18n.T("mcp.timeout")},
				"html_report":     str(i18n.T("mcp.html"))}))
	}
	return t
}

// inside recusa caminhos fora da raiz, inclusive por link simbólico.
func (s *mcpServer) inside(p string) (string, error) {
	abs := p
	if !filepath.IsAbs(abs) {
		abs = filepath.Join(s.root, filepath.FromSlash(p))
	}
	abs = filepath.Clean(abs)
	real := abs
	for q := abs; ; q = filepath.Dir(q) { // o arquivo pode ainda não existir: resolve o pai mais próximo
		if r, err := filepath.EvalSymlinks(q); err == nil {
			real = filepath.Join(r, strings.TrimPrefix(abs, q))
			break
		}
		if filepath.Dir(q) == q {
			break
		}
	}
	rel, err := filepath.Rel(s.root, real)
	if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return "", i18n.E("mcp.outside_root", "path", p, "root", s.root)
	}
	return rel, nil
}

type mcpArgs struct {
	Topic      string          `json:"topic"`
	Paths      []string        `json:"paths"`
	Source     *string         `json:"source"`
	SourcePath string          `json:"source_path"`
	Tags       []string        `json:"tags"`
	Match      string          `json:"match"`
	Vars       json.RawMessage `json:"vars"`
	Parallel   int             `json:"parallel"`
	Repeat     int             `json:"repeat"`
	Seed       string          `json:"seed"`
	Timeout    float64         `json:"timeout_seconds"`
	HTML       string          `json:"html_report"`
}

func (s *mcpServer) call(ctx context.Context, name string, raw json.RawMessage, token any) (any, error) {
	var a mcpArgs
	if len(raw) > 0 {
		d := json.NewDecoder(strings.NewReader(string(raw)))
		d.DisallowUnknownFields()
		if err := d.Decode(&a); err != nil {
			return nil, i18n.E("mcp.bad_arguments", "err", err)
		}
	}
	if len(a.Paths) == 0 {
		a.Paths = []string{"."}
	}
	for i, p := range a.Paths {
		q, err := s.inside(p)
		if err != nil {
			return nil, err
		}
		a.Paths[i] = q
	}
	problems := func(ps []lang.Problem) obj {
		if ps == nil {
			ps = []lang.Problem{}
		}
		return obj{"ok": countErr(ps) == 0, "problems": ps}
	}
	switch name {
	case "soyyo_docs":
		if a.Topic == "" {
			return docsText(), nil
		}
		t := docsText()
		i := strings.Index(t, "\n### "+a.Topic+"\n")
		if engine.Registry().Actions[a.Topic] == nil || i < 0 {
			return nil, i18n.E("mcp.no_topic", "topic", a.Topic)
		}
		t = t[i+1:]
		if j := regexp.MustCompile(`\n##`).FindStringIndex(t); j != nil {
			t = t[:j[0]]
		}
		return t, nil
	case "soyyo_format":
		if a.Source == nil {
			return nil, i18n.E("mcp.no_source")
		}
		out, err := lang.Format("source", *a.Source)
		if err != nil {
			return nil, err
		}
		return out, nil
	case "soyyo_check":
		if a.Source != nil {
			if a.SourcePath == "" {
				a.SourcePath = "source.soyyo"
			}
			p, err := s.inside(a.SourcePath)
			if err != nil {
				return nil, err
			}
			f, err := lang.LoadWith(p, func(q string) ([]byte, error) {
				if filepath.Clean(q) == p {
					return []byte(*a.Source), nil
				}
				return os.ReadFile(q)
			})
			if err != nil {
				return problems(diags(err)), nil
			}
			return problems(lang.CheckFile(f, engine.Registry())), nil
		}
		_, ps, err := load(a.Paths)
		if err != nil {
			return nil, err
		}
		return problems(ps), nil
	case "soyyo_list":
		var re *regexp.Regexp
		if a.Match != "" {
			var err error
			if re, err = regexp.Compile(a.Match); err != nil {
				return nil, i18n.E("regex.invalid", "err", err)
			}
		}
		tests, contracts := splitContracts(a.Paths)
		if len(contracts) > 0 {
			return s.contracts(tests, contracts, re)
		}
		fs, ps, err := load(a.Paths)
		if err != nil {
			return nil, err
		}
		r := obj{"scenarios": listItems(fs, re)}
		if countErr(ps) > 0 {
			r["problems"] = ps
		}
		return r, nil
	}
	return s.run(ctx, a, token, problems)
}

// maxSteps é quantas operações vêm com o passo pronto. Um contrato grande tem mais de mil: as outras vêm só com o nome.
const maxSteps = 50

func (s *mcpServer) contracts(tests, paths []string, match *regexp.Regexp) (any, error) {
	var l []obj
	for _, p := range paths {
		shown := p
		if rel, err := filepath.Rel(s.root, p); err == nil {
			shown = rel
		}
		c, err := lang.ListContract(p, shown, match, os.ReadFile)
		if errors.Is(err, os.ErrNotExist) {
			return nil, i18n.E("cli.path_not_found", "path", filepath.ToSlash(shown))
		} else if err != nil {
			return nil, err
		}
		r := obj{"use": c.Use, "lets": c.Lets, "total": c.Total, "operations": c.Operations}
		if len(c.Operations) > maxSteps {
			for i := range c.Operations {
				c.Operations[i].Step = ""
			}
			r["note"] = i18n.T("mcp.list.many", "max", maxSteps)
		}
		l = append(l, r)
	}
	r := obj{"contracts": l}
	if len(tests) > 0 {
		fs, ps, err := load(tests)
		if err != nil {
			return nil, err
		}
		r["scenarios"] = listItems(fs, match)
		if countErr(ps) > 0 {
			r["problems"] = ps
		}
	}
	return r, nil
}

// maxFailures evita que uma suite quebrada encha o contexto do modelo.
const maxFailures = 15

func (s *mcpServer) run(ctx context.Context, a mcpArgs, token any, problems func([]lang.Problem) obj) (any, error) {
	opt := engine.Options{Parallel: a.Parallel, Repeat: a.Repeat, Tags: a.Tags, Seed: a.Seed, Vars: map[string]any{}}
	if _, _, err := engine.Seed(a.Seed); err != nil {
		return nil, err
	}
	if opt.Parallel < 1 {
		opt.Parallel = runtime.NumCPU() * 2
	}
	var err error
	if a.Match != "" {
		if opt.Match, err = regexp.Compile(a.Match); err != nil {
			return nil, i18n.E("regex.invalid", "err", err)
		}
	}
	if len(a.Vars) > 0 && string(a.Vars) != "null" {
		if opt.Vars, err = engine.ParseVars(a.Vars); err != nil {
			return nil, err
		}
	}
	html := ""
	if a.HTML != "" {
		if html, err = s.inside(a.HTML); err != nil {
			return nil, err
		}
		if !strings.HasSuffix(html, ".html") {
			return nil, i18n.E("mcp.html_name")
		}
	}
	files, ps, err := load(a.Paths)
	if err != nil {
		return nil, err
	}
	if countErr(ps) > 0 {
		r := problems(ps)
		r["status"] = "invalid"
		return r, nil
	}
	if a.Timeout <= 0 {
		a.Timeout = 300
	}
	rctx, cancel := context.WithTimeout(ctx, time.Duration(a.Timeout*float64(time.Second)))
	defer cancel()
	n := 0
	opt.OnDone = func(su *engine.Suite, sc *engine.Scenario) { // o motor chama em série
		n++
		if token != nil && ctx.Err() == nil {
			s.conn.Notify("notifications/progress", obj{"progressToken": token, "progress": n, "message": fmt.Sprintf("%s › %s: %s", su.Name, sc.Name, sc.Status)})
		}
	}
	e := engine.New(opt)
	r := e.Run(rctx, runnable(files))
	if r.Totals.Scenarios == 0 && r.Status == engine.Passed {
		return nil, i18n.E("mcp.no_scenario")
	}
	out := report.Brief(r)
	if f := out["failures"].([]report.Fail); len(f) > maxFailures {
		out["failures"], out["failures_omitted"] = f[:maxFailures], len(f)-maxFailures
	}
	if rctx.Err() != nil {
		out["interrupted"] = withHint(i18n.E("mcp.time_limit", "limit", fmt.Sprintf("%gs", a.Timeout)))
	}
	if o := report.NewOTLP(""); o != nil { // só se as variáveis OTEL_* estiverem definidas
		if err := o.Export(r); err != nil {
			fmt.Fprintln(os.Stderr, "soyyo mcp:", i18n.E("cli.otel_failed", "err", err))
		}
	}
	var warn []string
	if u := e.UnusedVars(); len(u) > 0 {
		warn = append(warn, i18n.E("cli.unknown_var", "names", strings.Join(u, ", ")).Text)
	}
	if s := e.ShortSecrets(); len(s) > 0 {
		warn = append(warn, i18n.E("cli.short_secret", "places", strings.Join(s, ", ")).Text)
	}
	if len(warn) > 0 {
		out["warning"] = strings.Join(warn, "\n")
	}
	if html != "" {
		if err := write("html", html, r); err != nil {
			return nil, err
		}
		out["html_report"] = html
	}
	return out, nil
}
