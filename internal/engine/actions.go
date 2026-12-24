package engine

import (
	"bytes"
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"io"
	"mime/multipart"
	"net"
	"net/http"
	"net/http/httptrace"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"time"

	"prova/internal/lang"
)

// callCtx é o que uma ação recebe além dos campos.
type callCtx struct {
	x           *run
	env         *Env
	traceparent string
	step        *Step
}

type actionFn func(ctx context.Context, c *callCtx, f *Object) (*Object, error)

type action struct {
	lang.ActionSpec
	run actionFn
	// implicit é verificado quando o expect não menciona o campo.
	implicitField string
	implicit      Shape
}

func fs(kv ...string) (o []lang.FieldSpec) {
	for i := 0; i < len(kv); i += 2 {
		o = append(o, lang.FieldSpec{Name: kv[i], Doc: kv[i+1]})
	}
	return
}

var verbs = []string{"get", "post", "put", "patch", "delete", "head", "options"}

var actions map[string]*action

func init() {
	actions = map[string]*action{
		"http": {run: doHTTP, implicitField: "status", implicit: cmpC{op: "<", v: int64(400)}, ActionSpec: lang.ActionSpec{
			Doc:   "Requisição HTTP. Mantém cookies dentro do cenário e envia traceparent. Sem expect.status, exige status < 400.",
			OneOf: verbs,
			Fields: fs("get", "URL; também: post, put, patch, delete, head, options", "post", "URL", "put", "URL", "patch", "URL", "delete", "URL", "head", "URL", "options", "URL",
				"query", "objeto com os parâmetros da URL", "headers", "objeto", "body", "objeto/lista vira JSON; texto vai como está", "form", "objeto enviado como formulário",
				"multipart", `objeto; valores "@caminho" enviam arquivos`, "auth", `{ bearer: token } ou { basic: [usuario, senha] }`,
				"follow", "false para não seguir redirecionamentos", "insecure", "true para aceitar certificado inválido"),
			Outputs: fs("status", "int", "headers", "objeto com nomes em minúsculas", "body", "JSON interpretado, ou texto", "text", "corpo bruto", "time", "duração total", "size", "bytes do corpo"),
			Example: "http \"cria\" {\n  post: \"${base}/pedidos\"\n  body: { item: \"livro\" }\n  expect { status: 201, body.id: int }\n}"}},
		"exec": {run: doExec, implicitField: "code", implicit: cmpC{op: "==", v: int64(0)}, ActionSpec: lang.ActionSpec{
			Doc:   "Executa um comando. Texto roda no shell; lista roda direto, sem shell. Sem expect.code, exige código 0.",
			OneOf: []string{"cmd"},
			Fields: fs("cmd", "texto (shell) ou lista [programa, args...]", "env", "objeto com variáveis extras", "dir", "diretório, relativo ao .prova",
				"stdin", "texto de entrada", "background", "true deixa rodando até o fim do cenário (ou da suite, se estiver em before)"),
			Outputs: fs("code", "int", "out", "stdout", "err", "stderr", "json", "stdout interpretado como JSON, ou null", "pid", "int", "time", "duração"),
			Example: "exec \"versão\" { cmd: [\"git\", \"--version\"], expect { out: =~'^git' } }"}},
		"sql": {run: doSQL, ActionSpec: lang.ActionSpec{
			Doc:     "Consulta PostgreSQL. Use sempre args para valores ($1, $2...).",
			OneOf:   []string{"query", "script"},
			Fields:  fs("dsn", "postgres://usuario:senha@host:5432/banco?sslmode=disable", "query", "um comando SQL", "args", "lista de parâmetros", "script", "vários comandos separados por ;"),
			Outputs: fs("rows", "lista de objetos", "count", "linhas retornadas", "affected", "linhas afetadas", "time", "duração"),
			Example: "sql { dsn: db, query: \"select total from pedidos where id = $1\", args: [id], expect { rows: [{ total: >0 }] } }"}},
		"redis": {run: doRedis, ActionSpec: lang.ActionSpec{
			Doc:     "Um comando Redis.",
			OneOf:   []string{"cmd"},
			Fields:  fs("url", "redis://[:senha@]host:6379/0 (ou rediss://)", "cmd", `lista, ex.: ["GET", "chave"]`),
			Outputs: fs("value", "resposta: texto, int, lista ou null", "time", "duração"),
			Example: "redis { url: cache, cmd: [\"GET\", \"pedido:1\"], expect { value: \"pago\" } }"}},
		"tcp": {run: doTCP, ActionSpec: lang.ActionSpec{
			Doc:     "Confere se uma porta aceita conexão. Combine com eventually para esperar um serviço subir.",
			OneOf:   []string{"address"},
			Fields:  fs("address", "host:porta"),
			Outputs: fs("time", "duração"),
			Example: "tcp { address: \"localhost:5432\", eventually: 30s }"}},
		"sleep": {run: doSleep, ActionSpec: lang.ActionSpec{
			Doc:     "Pausa fixa. Prefira eventually, que termina assim que a condição é atendida.",
			OneOf:   []string{"for"},
			Fields:  fs("for", "duração"),
			Outputs: fs("time", "duração"),
			Example: "sleep { for: 200ms }"}},
	}
	for n, a := range actions {
		a.Name = n
	}
}

// Registry expõe ações, funções e tipos para o verificador e para `prova docs`.
func Registry() *lang.Registry {
	r := &lang.Registry{Actions: map[string]*lang.ActionSpec{}, Funcs: Funcs, Types: Types}
	for n, a := range actions {
		r.Actions[n] = &a.ActionSpec
	}
	return r
}

func strField(f *Object, k string) (string, error) {
	v, ok := f.M[k]
	if !ok {
		return "", nil
	}
	s, ok := v.(string)
	if !ok {
		return "", fmt.Errorf("`%s` precisa ser texto, recebi %s", k, typeName(v))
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
		return nil, fmt.Errorf("`%s` precisa ser um objeto, recebi %s", k, typeName(v))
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
		return def, fmt.Errorf("`%s` precisa ser true ou false", k)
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
				return nil, fmt.Errorf("use só um método: há `%s` e `%s`", method, v)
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
	if err != nil {
		return nil, fmt.Errorf("URL inválida: %v", err)
	}
	if u.Host == "" || u.Scheme != "http" && u.Scheme != "https" {
		return nil, fmt.Errorf("URL inválida %q: precisa começar com http:// ou https://", target)
	}
	q, err := objField(f, "query")
	if err != nil {
		return nil, err
	}
	if len(q.Keys) > 0 {
		vals := u.Query()
		for _, k := range q.Keys {
			if l, ok := q.M[k].([]any); ok {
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
		return nil, fmt.Errorf("use só um entre body, form e multipart")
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
	req.Header.Set("User-Agent", "prova/"+Version)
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
		return nil, fmt.Errorf("auth aceita { bearer: \"token\" } ou { basic: [\"usuario\", \"senha\"] }")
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
	insecure, err := boolField(f, "insecure", false)
	if err != nil {
		return nil, err
	}
	follow, err := boolField(f, "follow", true)
	if err != nil {
		return nil, err
	}
	cl := &http.Client{Transport: c.x.eng.transport(insecure), Jar: c.x.jar}
	if !follow {
		cl.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	}
	c.step.Request = method + " " + u.String() + "\n" + headerText(req.Header) + bodyText(body, ctype)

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
	req = req.WithContext(httptrace.WithClientTrace(ctx, &httptrace.ClientTrace{
		DNSStart:             func(httptrace.DNSStartInfo) { mark(&dns) },
		DNSDone:              func(httptrace.DNSDoneInfo) { end("dns", &dns) },
		ConnectStart:         func(string, string) { mark(&conn) },
		ConnectDone:          func(string, string, error) { end("connect", &conn) },
		TLSHandshakeStart:    func() { mark(&tlsT) },
		TLSHandshakeDone:     func(tls.ConnectionState, error) { end("tls", &tlsT) },
		WroteRequest:         func(httptrace.WroteRequestInfo) { mark(&wrote) },
		GotFirstResponseByte: func() { end("server", &wrote) },
	}))
	t0 := time.Now()
	resp, err := cl.Do(req)
	if err != nil {
		var ue *url.Error
		if errors.As(err, &ue) {
			err = ue.Err
		}
		return nil, fmt.Errorf("%s %s: %w", method, u.Redacted(), err)
	}
	defer resp.Body.Close()
	tb := time.Now()
	data, err := io.ReadAll(io.LimitReader(resp.Body, maxBody+1))
	if err != nil {
		return nil, fmt.Errorf("lendo a resposta: %w", err)
	}
	if len(data) > maxBody {
		return nil, fmt.Errorf("resposta maior que 64 MB")
	}
	total := time.Since(t0)
	mu.Lock()
	phases["download"] = ms(time.Since(tb))
	c.step.Phases = map[string]float64{}
	for k, v := range phases {
		c.step.Phases[k] = v
	}
	mu.Unlock()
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
	c.step.Response = resp.Status + "\n" + headerText(resp.Header) + bodyText(data, ct)
	c.step.Attrs = map[string]any{"http.request.method": method, "url.full": u.Redacted(), "server.address": u.Hostname(), "http.response.status_code": int64(resp.StatusCode)}
	return NewObj("status", int64(resp.StatusCode), "headers", hs, "body", parsed, "text", string(data), "time", total, "size", int64(len(data))), nil
}

var hiddenHeaders = []string{"Authorization", "Cookie", "Set-Cookie", "X-Api-Key", "Proxy-Authorization"}

func headerText(h http.Header) string {
	var b strings.Builder
	for _, k := range sortedKeys(h) {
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
	mu  sync.Mutex
	b   bytes.Buffer
	max int
}

func (t *tail) Write(p []byte) (int, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if r := t.max - t.b.Len(); r > 0 {
		t.b.Write(p[:min(r, len(p))])
	}
	return len(p), nil
}
func (t *tail) String() string { t.mu.Lock(); defer t.mu.Unlock(); return t.b.String() }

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
		return nil, fmt.Errorf("`cmd` precisa ser texto ou lista")
	}
	if len(argv) == 0 {
		return nil, fmt.Errorf("`cmd` está vazio")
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
			s := strings.TrimSpace(out.String() + "\n" + errOut.String())
			if early {
				s = fmt.Sprintf("(o processo terminou sozinho: %v)\n%s", exitText(werr), s)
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
		return nil, fmt.Errorf("comando interrompido: %w", ctx.Err())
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
		return "código 0"
	}
	return err.Error()
}

func clipTail(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return "…" + string(r[len(r)-n:])
}

// ---- plugin: JSON na entrada padrão, JSON na saída padrão ----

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
		cmd.Env = append(os.Environ(), "TRACEPARENT="+c.traceparent)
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
			return nil, fmt.Errorf("plugin interrompido: %w", ctx.Err())
		}
		if err != nil {
			return nil, fmt.Errorf("plugin %s falhou (%v): %s", argv[0], err, clip(strings.TrimSpace(errOut.String()), 500))
		}
		v, err := parseJSON([]byte(out.String()))
		if err != nil {
			return nil, fmt.Errorf("plugin %s não devolveu JSON: %v", argv[0], err)
		}
		o, ok := v.(*Object)
		if !ok {
			return nil, fmt.Errorf("plugin %s precisa devolver um objeto JSON", argv[0])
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
		return nil, err
	}
	n.Close()
	return NewObj("time", time.Since(t0)), nil
}

func doSleep(ctx context.Context, c *callCtx, f *Object) (*Object, error) {
	d, ok := f.M["for"].(time.Duration)
	if !ok {
		return nil, fmt.Errorf("`for` precisa ser uma duração, ex.: 200ms")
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

func doSQL(ctx context.Context, c *callCtx, f *Object) (*Object, error) {
	dsn, err := strField(f, "dsn")
	if err != nil {
		return nil, err
	}
	if dsn == "" {
		return nil, fmt.Errorf("falta `dsn`, ex.: postgres://usuario:senha@localhost:5432/banco")
	}
	q, err := strField(f, "query")
	if err != nil {
		return nil, err
	}
	script, err := strField(f, "script")
	if err != nil {
		return nil, err
	}
	if q != "" && script != "" {
		return nil, fmt.Errorf("use `query` ou `script`, não os dois")
	}
	args, ok := f.M["args"].([]any)
	if f.M["args"] != nil && !ok {
		return nil, fmt.Errorf("`args` precisa ser uma lista")
	}
	if script != "" && len(args) > 0 {
		return nil, fmt.Errorf("`script` não aceita args; use `query`")
	}
	c.step.Request = q + script
	if len(args) > 0 {
		c.step.Request += "\nargs: " + clip(Repr(args), 1000)
	}
	c.step.Attrs = map[string]any{"db.system.name": "postgresql", "db.query.text": q + script}
	t0 := time.Now()
	pc, err := c.x.eng.pg(ctx, dsn)
	if err != nil {
		return nil, err
	}
	c.step.Phases = map[string]float64{"connect": ms(time.Since(t0))}
	t1 := time.Now()
	rows, aff, err := pc.query(ctx, q+script, args, script != "")
	d := time.Since(t1)
	c.step.Phases["query"] = ms(d)
	c.x.eng.pgRelease(dsn, pc)
	if err != nil {
		return nil, err
	}
	c.step.Response = clip(Repr(rows), 4000)
	return NewObj("rows", rows, "count", int64(len(rows)), "affected", aff, "time", d), nil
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
		return nil, fmt.Errorf(`cmd precisa ser uma lista, ex.: ["GET", "chave"]`)
	}
	var argv []string
	for _, x := range l {
		argv = append(argv, Text(x))
	}
	c.step.Request = strings.Join(argv, " ")
	c.step.Attrs = map[string]any{"db.system.name": "redis", "db.operation.name": strings.ToUpper(argv[0])}
	t0 := time.Now()
	v, err := redisDo(ctx, u, argv)
	if err != nil {
		return nil, err
	}
	c.step.Response = clip(Repr(v), 4000)
	return NewObj("value", v, "time", time.Since(t0)), nil
}
