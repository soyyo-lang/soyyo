package engine

import (
	"bytes"
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"io"
	"maps"
	"mime/multipart"
	"net"
	"net/http"
	"net/http/httptrace"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/soyyo-lang/soyyo/internal/i18n"
	"github.com/soyyo-lang/soyyo/internal/lang"
)

// callCtx é o que uma ação recebe além dos campos.
type callCtx struct {
	x           *run
	env         *Env
	traceparent string
	step        *Step
	expects     bool   // o passo tem expect
	hint        string // o que a ação sabe sobre um resultado inesperado, para quando o expect falhar
	redirected  bool   // a resposta é de outro endereço
}

type actionFn func(ctx context.Context, c *callCtx, f *Object) (*Object, error)

type action struct {
	in, out []string // campos aceitos e devolvidos; a descrição está em action.* no catálogo
	oneOf   []string
	example string
	run     actionFn
	// implicit é verificado quando o expect não menciona o campo.
	implicitField string
	implicit      any
}

var verbs = []string{"get", "post", "put", "patch", "delete", "head", "options"}

var actions map[string]*action

func init() {
	actions = map[string]*action{
		"http": {run: doHTTP, implicitField: "status", implicit: cmpC{op: "<", v: int64(400)}, oneOf: verbs,
			in:      append(slices.Clone(verbs), "query", "headers", "body", "form", "multipart", "auth", "follow", "tls", "insecure"),
			out:     []string{"status", "headers", "body", "text", "time", "size"},
			example: "http \"creates an order\" {\n  post: \"${base}/orders\"\n  body: { item: \"book\" }\n  expect { status: 201, body.id: int }\n}"},
		"grpc": {run: doGRPC, implicitField: "status", implicit: "OK", oneOf: []string{"call"},
			in:      []string{"url", "call", "body", "headers", "proto", "count", "tls", "insecure"},
			out:     []string{"status", "message", "body", "messages", "count", "headers", "trailers", "time"},
			example: "grpc \"creates an order\" {\n  url: \"grpc://localhost:9090\"\n  call: \"shop.v1.Orders/Create\"\n  body: { item: \"book\" }\n  expect { body: { id: int } }\n}"},
		"exec": {run: doExec, implicitField: "code", implicit: int64(0), oneOf: []string{"cmd"},
			in:      []string{"cmd", "env", "dir", "stdin", "background"},
			out:     []string{"code", "out", "err", "json", "pid", "time"},
			example: "exec \"git version\" { cmd: [\"git\", \"--version\"], expect { out: =~'^git' } }"},
		"sql": {run: doSQL, oneOf: []string{"query", "script"},
			in:      []string{"url", "query", "args", "script"},
			out:     []string{"rows", "count", "affected", "time"},
			example: "sql \"order was saved\" {\n  url: db\n  query: \"select total from orders where id = $1\"\n  args: [id]\n  expect { rows: [{ total: >0 }] }\n}"},
		"redis": {run: doRedis, oneOf: []string{"cmd"},
			in: []string{"url", "cmd"}, out: []string{"value", "time"},
			example: "redis { url: cache, cmd: [\"GET\", \"order:1\"], expect { value: \"paid\" } }"},
		"kafka": {run: doKafka, oneOf: []string{"produce", "consume"},
			in:      []string{"url", "produce", "key", "value", "headers", "consume", "where", "count", "from"},
			out:     []string{"messages", "count", "partition", "offset", "time"},
			example: "kafka \"order was announced\" {\n  url: \"kafka://localhost:9092\"\n  consume: \"orders\"\n  where: { key: id }\n  expect { messages: [{ value: { status: \"paid\" } }] }\n}"},
		"rabbitmq": {run: doRabbit, oneOf: []string{"publish", "send", "listen", "consume"},
			in:      []string{"url", "publish", "send", "key", "value", "headers", "properties", "listen", "consume", "where", "count"},
			out:     []string{"queue", "messages", "count", "time"},
			example: "let events = rabbitmq { url: broker, listen: \"orders\", key: \"order.*\" }\nrabbitmq \"order was announced\" {\n  url: broker\n  consume: events.queue\n  where: { value.id: id }\n  expect { messages: [{ key: \"order.paid\" }] }\n}"},
		"mongo": {run: doMongo, oneOf: mongoVerbs,
			in:      []string{"url", "find", "insert", "update", "delete", "aggregate", "command", "filter", "sort", "limit", "fields", "docs", "set", "change", "pipeline"},
			out:     []string{"docs", "count", "ids", "affected", "result", "time"},
			example: "mongo \"order was saved\" {\n  url: \"mongodb://localhost:27017/shop\"\n  find: \"orders\"\n  filter: { number: 7 }\n  expect { docs: [{ status: \"paid\" }] }\n}"},
		"tcp": {run: doTCP, oneOf: []string{"address"},
			in: []string{"address"}, out: []string{"time"},
			example: "tcp { address: \"localhost:5432\", eventually: 30s }"},
		"sleep": {run: doSleep, oneOf: []string{"for"},
			in: []string{"for"}, out: []string{"time"},
			example: "sleep { for: 200ms }"},
	}
}

// Registry descreve ações, funções e tipos no idioma atual, para o verificador, os editores e `soyyo docs`.
var authFields = []string{"bearer", "basic"}

func Registry() *lang.Registry {
	r := &lang.Registry{Actions: map[string]*lang.ActionSpec{}, Funcs: map[string]string{}, Sigs: funcSigs, Types: map[string]string{}, Options: map[string][]string{"check_digits": digitsOptions}}
	keys := map[string][]string{"auth": authFields, "tls": tlsFields, "properties": rabbitProps}
	for n, a := range actions {
		s := &lang.ActionSpec{Name: n, Doc: i18n.T("action." + n + ".doc"), OneOf: a.oneOf, Example: a.example}
		for _, f := range a.in {
			s.Fields = append(s.Fields, lang.FieldSpec{Name: f, Doc: i18n.T("action." + n + ".in." + f), Keys: keys[f]})
		}
		for _, f := range a.out {
			s.Outputs = append(s.Outputs, lang.FieldSpec{Name: f, Doc: i18n.T("action." + n + ".out." + f)})
		}
		r.Actions[n] = s
	}
	for _, n := range funcNames {
		r.Funcs[n] = funcUsage(n)
	}
	for _, n := range typeNames {
		r.Types[n] = i18n.T("type." + n)
	}
	return r
}

func badField(f string, v any, want, example string) error {
	return i18n.E("field.type", "field", f, "want", i18n.T("kind."+want), "type", kind(v), "example", example)
}

func strField(f *Object, k string) (string, error) {
	v, ok := f.M[k]
	if !ok {
		return "", nil
	}
	s, ok := v.(string)
	if !ok {
		return "", badField(k, v, "string", k+`: "..."`)
	}
	return s, nil
}

func objField(f *Object, k string) (*Object, error) {
	v, ok := f.M[k]
	if !ok || v == nil {
		return NewObj(), nil
	}
	o, ok := v.(*Object)
	if !ok {
		return nil, badField(k, v, "object", k+`: { "name": "value" }`)
	}
	return o, nil
}

func boolField(f *Object, k string, def bool) (bool, error) {
	v, ok := f.M[k]
	if !ok {
		return def, nil
	}
	b, ok := v.(bool)
	if !ok {
		return def, badField(k, v, "bool", k+": true")
	}
	return b, nil
}

// ---- http ----

const maxBody = 64 << 20

func doHTTP(ctx context.Context, c *callCtx, f *Object) (*Object, error) {
	var method, target string
	for _, v := range verbs {
		if _, ok := f.M[v]; ok {
			if method != "" {
				return nil, i18n.E("http.two_methods", "a", method, "b", v)
			}
			var err error
			if target, err = strField(f, v); err != nil {
				return nil, err
			}
			method = v
		}
	}
	method = strings.ToUpper(method)
	u, err := url.Parse(target)
	if err != nil || u.Host == "" || u.Scheme != "http" && u.Scheme != "https" {
		return nil, i18n.E("http.bad_url", "url", target)
	}
	q, err := objField(f, "query")
	if err != nil {
		return nil, err
	}
	if len(q.Keys) > 0 {
		vals := u.Query()
		for _, k := range q.Keys {
			if o, ok := q.M[k].(*Object); ok {
				example := "a"
				if len(o.Keys) > 0 {
					example = o.Keys[0]
				}
				return nil, i18n.E("query.object", "name", k, "field", example)
			}
			if l, ok := q.M[k].([]any); ok {
				if slices.ContainsFunc(l, nested) {
					return nil, i18n.E("query.nested", "name", k, "type", kind(l[slices.IndexFunc(l, nested)]))
				}
				for _, x := range l {
					vals.Add(k, Text(x))
				}
			} else {
				vals.Set(k, Text(q.M[k]))
			}
		}
		u.RawQuery = vals.Encode()
	}
	var body []byte
	ctype, kinds := "", 0
	if v, ok := f.M["body"]; ok {
		kinds++
		if s, ok := v.(string); ok {
			body = []byte(s)
		} else if body, err = marshal(v); err != nil {
			return nil, err
		} else {
			ctype = "application/json"
		}
	}
	if _, ok := f.M["form"]; ok {
		kinds++
		o, err := objField(f, "form")
		if err != nil {
			return nil, err
		}
		v := url.Values{}
		for _, k := range o.Keys {
			v.Set(k, Text(o.M[k]))
		}
		body, ctype = []byte(v.Encode()), "application/x-www-form-urlencoded"
	}
	if _, ok := f.M["multipart"]; ok {
		kinds++
		o, err := objField(f, "multipart")
		if err != nil {
			return nil, err
		}
		var b bytes.Buffer
		w := multipart.NewWriter(&b)
		for _, k := range o.Keys {
			s := Text(o.M[k])
			if p, isFile := strings.CutPrefix(s, "@"); isFile {
				data, err := os.ReadFile(c.env.path(p))
				if err != nil {
					return nil, err
				}
				fw, _ := w.CreateFormFile(k, filepath.Base(p))
				fw.Write(data)
			} else {
				w.WriteField(k, s)
			}
		}
		w.Close()
		body, ctype = b.Bytes(), w.FormDataContentType()
	}
	if kinds > 1 {
		return nil, i18n.E("http.body_kinds")
	}
	var rd io.Reader
	if body != nil {
		rd = bytes.NewReader(body)
	}
	req, err := http.NewRequestWithContext(ctx, method, u.String(), rd)
	if err != nil {
		return nil, err
	}
	if ctype != "" {
		req.Header.Set("Content-Type", ctype)
	}
	req.Header.Set("User-Agent", "soyyo/"+Version)
	req.Header.Set("Traceparent", c.traceparent)
	auth, err := objField(f, "auth")
	if err != nil {
		return nil, err
	}
	for _, k := range auth.Keys {
		switch v := auth.M[k].(type) {
		case string:
			if k == "bearer" {
				req.Header.Set("Authorization", "Bearer "+v)
				continue
			}
		case []any:
			if k == "basic" && len(v) == 2 {
				req.SetBasicAuth(Text(v[0]), Text(v[1]))
				continue
			}
		}
		return nil, i18n.E("http.auth")
	}
	h, err := objField(f, "headers")
	if err != nil {
		return nil, err
	}
	for _, k := range h.Keys {
		if strings.EqualFold(k, "host") {
			req.Host = Text(h.M[k])
			continue
		}
		req.Header.Set(k, Text(h.M[k]))
	}
	secure, err := c.x.eng.tlsField(f)
	if err != nil {
		return nil, err
	}
	tr, err := c.x.eng.transport(secure)
	if err != nil {
		return nil, err
	}
	follow, err := boolField(f, "follow", true)
	if err != nil {
		return nil, err
	}
	cl := &http.Client{Transport: tr, Jar: c.x.jar}
	if !follow {
		cl.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	}
	c.step.Request = method + " " + u.String() + "\n" + headerText(req.Header) + bodyText(body, ctype)

	tctx, phases := tracePhases(ctx)
	req = req.WithContext(tctx)
	t0 := time.Now()
	resp, err := cl.Do(req)
	if err != nil {
		return nil, explainHTTP(err, secure)
	}
	defer resp.Body.Close()
	tb := time.Now()
	data, err := io.ReadAll(io.LimitReader(resp.Body, maxBody+1))
	if err != nil {
		return nil, i18n.E("http.read_body", "err", err)
	}
	if len(data) > maxBody {
		return nil, i18n.E("response.too_large", "max", "64 MB")
	}
	total := time.Since(t0)
	c.step.Phases = phases()
	c.step.Phases["download"] = ms(time.Since(tb))
	hs := NewObj()
	for _, k := range sortedKeys(resp.Header) {
		hs.Set(strings.ToLower(k), strings.Join(resp.Header[k], ", "))
	}
	ct := resp.Header.Get("Content-Type")
	var parsed any = string(data)
	t := bytes.TrimSpace(data)
	if strings.Contains(ct, "json") || len(t) > 0 && (t[0] == '{' || t[0] == '[') {
		if v, err := parseJSON(data); err == nil {
			parsed = v
		}
	}
	c.redirected = resp.Request != nil && resp.Request.URL.String() != u.String()
	c.step.Response = resp.Status + "\n" + headerText(resp.Header) + bodyText(data, ct)
	c.step.Attrs = map[string]any{"http.request.method": method, "url.full": u.Redacted(), "server.address": u.Hostname(), "http.response.status_code": int64(resp.StatusCode)}
	return NewObj("status", int64(resp.StatusCode), "headers", hs, "body", parsed, "text", string(data), "time", total, "size", int64(len(data))), nil
}

// tracePhases mede cada etapa da conexão. A função devolvida copia o que foi medido até ali.
func tracePhases(ctx context.Context) (context.Context, func() map[string]float64) {
	// Os ganchos do httptrace podem rodar em outra goroutine, mesmo depois da resposta.
	var mu sync.Mutex
	phases := map[string]float64{}
	var dns, conn, tlsT, wrote time.Time
	mark := func(t *time.Time) { mu.Lock(); *t = time.Now(); mu.Unlock() }
	end := func(n string, t *time.Time) {
		mu.Lock()
		if !t.IsZero() {
			phases[n] += ms(time.Since(*t))
		}
		mu.Unlock()
	}
	return httptrace.WithClientTrace(ctx, &httptrace.ClientTrace{
			DNSStart:             func(httptrace.DNSStartInfo) { mark(&dns) },
			DNSDone:              func(httptrace.DNSDoneInfo) { end("dns", &dns) },
			ConnectStart:         func(string, string) { mark(&conn) },
			ConnectDone:          func(string, string, error) { end("connect", &conn) },
			TLSHandshakeStart:    func() { mark(&tlsT) },
			TLSHandshakeDone:     func(tls.ConnectionState, error) { end("tls", &tlsT) },
			WroteRequest:         func(httptrace.WroteRequestInfo) { mark(&wrote) },
			GotFirstResponseByte: func() { end("server", &wrote) },
		}), func() map[string]float64 {
			mu.Lock()
			defer mu.Unlock()
			return maps.Clone(phases)
		}
}

var hiddenHeaders = []string{"Authorization", "Cookie", "Set-Cookie", "X-Api-Key", "Proxy-Authorization"}

func headerText(h http.Header) string {
	var b strings.Builder
	for _, k := range sortedKeys(h) {
		if k == "Traceparent" || k == "User-Agent" && strings.HasPrefix(h.Get(k), "soyyo/") {
			continue // fomos nós que pusemos; só atrapalham a leitura
		}
		v := strings.Join(h[k], ", ")
		if slices.Contains(hiddenHeaders, k) {
			v = "***"
		}
		fmt.Fprintf(&b, "%s: %s\n", strings.ToLower(k), v)
	}
	return b.String()
}

func bodyText(b []byte, ct string) string {
	if len(b) == 0 {
		return ""
	}
	if bytes.IndexByte(b[:min(len(b), 512)], 0) >= 0 || strings.HasPrefix(ct, "multipart/") {
		return fmt.Sprintf("\n(%d bytes)", len(b))
	}
	return "\n" + clip(string(b), 4000)
}

func ms(d time.Duration) float64 { return float64(d) / 1e6 }

// ---- exec ----

type tail struct { // guarda o começo da saída, até um limite
	mu   sync.Mutex
	b    bytes.Buffer
	max  int
	over bool // passou do limite
}

func (t *tail) Write(p []byte) (int, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	r := t.max - t.b.Len()
	if r > 0 {
		t.b.Write(p[:min(r, len(p))])
	}
	t.over = t.over || len(p) > r
	return len(p), nil
}
func (t *tail) String() string { t.mu.Lock(); defer t.mu.Unlock(); return t.b.String() }

// marked é o texto para mostrar, com a marca do corte se a saída passou do limite.
func (t *tail) marked() string {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.over {
		return t.b.String() + cutAfter
	}
	return t.b.String()
}

func doExec(ctx context.Context, c *callCtx, f *Object) (*Object, error) {
	bg, err := boolField(f, "background", false)
	if err != nil {
		return nil, err
	}
	var argv []string
	shown := ""
	switch v := f.M["cmd"].(type) {
	case string:
		shown = v
		argv = []string{"sh", "-c", v}
		if runtime.GOOS == "windows" {
			argv = []string{"cmd", "/C", v}
		}
	case []any:
		for _, x := range v {
			argv = append(argv, Text(x))
		}
		shown = strings.Join(argv, " ")
	default:
		return nil, badField("cmd", f.M["cmd"], "text_or_list", `cmd: ["git", "status"]`)
	}
	if len(argv) == 0 {
		return nil, i18n.E("exec.empty")
	}
	runCtx := ctx
	var cancel context.CancelFunc
	if bg {
		runCtx, cancel = context.WithCancel(context.Background())
	}
	stop := func() {
		if cancel != nil {
			cancel()
		}
	}
	cmd := exec.CommandContext(runCtx, argv[0], argv[1:]...)
	dir, err := strField(f, "dir")
	if err != nil {
		stop()
		return nil, err
	}
	cmd.Dir = c.env.path(dir)
	if len(argv) > 0 && strings.ContainsAny(argv[0], `/\`) && !filepath.IsAbs(argv[0]) {
		if abs, err := filepath.Abs(c.env.path(argv[0])); err == nil {
			cmd.Path, cmd.Err = abs, nil
		}
	}
	ev, err := objField(f, "env")
	if err != nil {
		stop()
		return nil, err
	}
	cmd.Env = append(os.Environ(), "TRACEPARENT="+c.traceparent)
	for _, k := range ev.Keys {
		cmd.Env = append(cmd.Env, k+"="+Text(ev.M[k]))
	}
	in, err := strField(f, "stdin")
	if err != nil {
		stop()
		return nil, err
	}
	if in != "" {
		cmd.Stdin = strings.NewReader(in)
	}
	out, errOut := &tail{max: maxBody}, &tail{max: maxBody}
	cmd.Stdout, cmd.Stderr = out, errOut
	cmd.WaitDelay = 2 * time.Second
	ownGroup(cmd) // cancelar derruba também os processos filhos
	c.step.Request = shown
	t0 := time.Now()
	if err := cmd.Start(); err != nil {
		stop()
		if errors.Is(err, exec.ErrNotFound) || os.IsNotExist(err) {
			return nil, i18n.E("exec.not_found", "program", argv[0])
		}
		return nil, err
	}
	pid := int64(cmd.Process.Pid)
	if bg {
		done := make(chan struct{})
		var werr error
		go func() { werr = cmd.Wait(); close(done) }()
		st := c.step
		finish := func() {
			early := false
			select {
			case <-done:
				early = true
			default:
			}
			cancel()
			<-done
			s := strings.TrimSpace(out.marked() + "\n" + errOut.marked())
			if early {
				s = i18n.T("exec.ended_early", "status", exitText(werr)) + "\n" + s
			}
			st.setResponse(clipTail(s, 4000))
		}
		c.x.addCleanup(cleanup{fn: finish})
		return NewObj("code", int64(0), "out", "", "err", "", "json", nil, "pid", pid, "time", time.Since(t0)), nil
	}
	err = cmd.Wait()
	d := time.Since(t0)
	c.step.Response = clip(strings.TrimRight(out.String(), "\n"), 4000)
	if s := strings.TrimSpace(errOut.String()); s != "" {
		c.step.Response += "\n[stderr]\n" + clip(s, 4000)
	}
	if ctx.Err() != nil {
		return nil, i18n.E("exec.interrupted", "err", ctx.Err())
	}
	code := int64(0)
	if err != nil {
		var ee *exec.ExitError
		if !errors.As(err, &ee) {
			return nil, err
		}
		code = int64(ee.ExitCode())
	}
	var j any
	if v, err := parseJSON([]byte(out.String())); err == nil {
		j = v
	}
	c.step.Attrs = map[string]any{"process.command": shown, "process.exit.code": code}
	return NewObj("code", code, "out", out.String(), "err", errOut.String(), "json", j, "pid", pid, "time", d), nil
}

func exitText(err error) string {
	if err == nil {
		return i18n.T("exec.exit_ok")
	}
	return err.Error()
}

func clipTail(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return "…" + cutBefore + string(r[len(r)-n:])
}

// ---- plugin: JSON na entrada padrão, JSON na saída padrão ----

// O que um programa precisa para funcionar, e nada que costume guardar segredo. Os nomes do Windows não têm dono melhor.
var pluginEnvNames = strings.Fields(`PATH HOME USER LOGNAME SHELL LANG LANGUAGE TZ TERM TMPDIR TMP TEMP SSL_CERT_FILE SSL_CERT_DIR
	SYSTEMROOT SYSTEMDRIVE WINDIR COMSPEC PATHEXT USERPROFILE USERNAME HOMEDRIVE HOMEPATH APPDATA LOCALAPPDATA PROGRAMDATA PROGRAMFILES`)

// pluginEnv separa o ambiente que o plugin recebe dos nomes que ficam de fora.
// Um plugin pode ser de outra pessoa: ele só vê o segredo que o teste lhe der, em um campo.
func pluginEnv(all []string) (pass, held []string) {
	for _, kv := range all {
		name, _, _ := strings.Cut(kv, "=")
		up := strings.ToUpper(name) // no Windows, "Path"
		if slices.Contains(pluginEnvNames, up) || strings.HasPrefix(up, "LC_") || strings.HasPrefix(up, "XDG_") {
			pass = append(pass, kv)
		} else if len(name) > 2 && name != "TRACEPARENT" {
			held = append(held, name)
		}
	}
	return
}

var envNameRE = regexp.MustCompile(`[A-Za-z_][A-Za-z0-9_]*`)

func doPlugin(argv []string) actionFn {
	return func(ctx context.Context, c *callCtx, f *Object) (*Object, error) {
		in := NewObj("fields", f, "dir", c.env.dir(), "traceparent", c.traceparent)
		b, err := marshal(in)
		if err != nil {
			return nil, err
		}
		prog := argv[0]
		if strings.ContainsAny(prog, `/\`) {
			if prog, err = filepath.Abs(c.env.path(prog)); err != nil {
				return nil, err
			}
		}
		cmd := exec.CommandContext(ctx, prog, argv[1:]...)
		cmd.Dir = c.env.dir()
		cmd.Stdin = bytes.NewReader(b)
		pass, held := pluginEnv(os.Environ())
		cmd.Env = append(pass, "TRACEPARENT="+c.traceparent)
		out, errOut := &tail{max: maxBody}, &tail{max: 1 << 20}
		cmd.Stdout, cmd.Stderr = out, errOut
		cmd.WaitDelay = 2 * time.Second
		ownGroup(cmd)
		fb, _ := marshal(f)
		c.step.Request = clip(string(fb), 4000)
		t0 := time.Now()
		err = cmd.Run()
		d := time.Since(t0)
		c.step.Response = clip(strings.TrimSpace(out.String()+"\n"+errOut.String()), 4000)
		if ctx.Err() != nil {
			return nil, i18n.E("exec.interrupted", "err", ctx.Err())
		}
		if err != nil {
			if errors.Is(err, exec.ErrNotFound) || os.IsNotExist(err) {
				return nil, i18n.E("exec.not_found", "program", argv[0])
			}
			e := i18n.E("plugin.failed", "plugin", argv[0], "err", err, "stderr", clipTail(strings.TrimSpace(errOut.marked()), 500))
			for _, w := range envNameRE.FindAllString(e.Text, -1) {
				if slices.Contains(held, w) { // o erro cita uma variável que existe aqui e não foi passada
					return nil, e.WithHint(i18n.T("plugin.hint.env", "name", w, "field", strings.ToLower(w)))
				}
			}
			return nil, e
		}
		v, err := parseJSON([]byte(out.String()))
		if err != nil {
			return nil, i18n.E("plugin.bad_output", "plugin", argv[0])
		}
		o, ok := v.(*Object)
		if !ok {
			return nil, i18n.E("plugin.bad_output", "plugin", argv[0])
		}
		if _, ok := o.M["time"]; !ok {
			o.Set("time", d)
		}
		return o, nil
	}
}

// ---- tcp, sleep, sql, redis ----

func doTCP(ctx context.Context, c *callCtx, f *Object) (*Object, error) {
	a, err := strField(f, "address")
	if err != nil {
		return nil, err
	}
	t0 := time.Now()
	n, err := (&net.Dialer{}).DialContext(ctx, "tcp", a)
	if err != nil {
		return nil, explain(err)
	}
	n.Close()
	return NewObj("time", time.Since(t0)), nil
}

func doSleep(ctx context.Context, c *callCtx, f *Object) (*Object, error) {
	d, ok := f.M["for"].(time.Duration)
	if !ok {
		return nil, badField("for", f.M["for"], "duration", "for: 200ms")
	}
	if err := wait(ctx, d); err != nil {
		return nil, err
	}
	return NewObj("time", d), nil
}

func wait(ctx context.Context, d time.Duration) error {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-t.C:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

func doRedis(ctx context.Context, c *callCtx, f *Object) (*Object, error) {
	u, err := strField(f, "url")
	if err != nil {
		return nil, err
	}
	if u == "" {
		u = "redis://localhost:6379/0"
	}
	l, ok := f.M["cmd"].([]any)
	if !ok || len(l) == 0 {
		return nil, badField("cmd", f.M["cmd"], "list", `cmd: ["GET", "key"]`)
	}
	var argv []string
	for _, x := range l {
		argv = append(argv, Text(x))
	}
	c.step.Request = strings.Join(argv, " ")
	c.step.Attrs = map[string]any{"db.system.name": "redis", "db.operation.name": strings.ToUpper(argv[0])}
	t0 := time.Now()
	v, err := c.x.eng.redisDo(ctx, u, argv)
	if err != nil {
		return nil, explain(err)
	}
	c.step.Response = clip(Repr(v), 4000)
	return NewObj("value", v, "time", time.Since(t0)), nil
}
