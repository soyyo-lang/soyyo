package engine

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"net/http"
	"net/http/cookiejar"
	"net/url"
	"regexp"
	"runtime/debug"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/soyyo-lang/soyyo/internal/i18n"
	"github.com/soyyo-lang/soyyo/internal/lang"

	"github.com/redis/go-redis/v9"
)

// Version vem da tag do git, injetada na compilação (veja a tarefa dist em mise.toml).
// Com `go install`, que não injeta nada, vale a versão do módulo.
var Version = "dev"

func init() {
	if b, ok := debug.ReadBuildInfo(); ok && Version == "dev" && strings.HasPrefix(b.Main.Version, "v") {
		Version = b.Main.Version[1:]
	}
}

type Options struct {
	Parallel int
	Repeat   int
	Tags     []string // "smoke", "!lento"
	Match    *regexp.Regexp
	FailFast bool
	Timeout  time.Duration // por passo
	Vars     map[string]any
	Seed     string                  // como em --seed; vazia, sorteia uma
	OnDone   func(*Suite, *Scenario) // chamado em série
}

type Engine struct {
	opt       Options
	seed      string
	day       time.Time   // o dia da semente
	modRandom atomic.Bool // algum let de arquivo sorteou
	lanes     chan int
	locksMu   sync.Mutex
	locks     map[string]chan struct{}
	secMu     sync.RWMutex
	secrets   map[string]bool
	starts    map[string][]string // os segredos pelas 3 primeiras letras, o mais longo primeiro
	sorted    []string            // os segredos em ordem alfabética, para achar um pelo começo
	longest   int
	short     map[string]bool // onde um segredo curto demais foi marcado
	trMu      sync.Mutex
	trs       map[tlsOpts]*http.Transport
	protoSets map[string]*protoSet // por endereço e serviço gRPC; usa trMu
	dbMu      sync.Mutex
	dbs       map[string]*sql.DB
	kafkas    map[string]*kafkaConn
	redises   map[string]*redis.Client
	rabbits   map[string]*rabbitConn
	mongos    map[string]*mongoConn
	listens   map[string]rabbitListening // por fila temporária
	cbMu      sync.Mutex
	modMu     sync.Mutex
	mods      map[*lang.File]*Module
	stopped   atomic.Bool
	used      map[string]bool // --var que casaram com alguma var
}

func New(o Options) *Engine {
	if o.Parallel < 1 {
		o.Parallel = 1
	}
	if o.Repeat < 1 {
		o.Repeat = 1
	}
	if o.Timeout == 0 {
		o.Timeout = 30 * time.Second
	}
	e := &Engine{opt: o, lanes: make(chan int, o.Parallel), locks: map[string]chan struct{}{}, secrets: map[string]bool{}, starts: map[string][]string{},
		trs: map[tlsOpts]*http.Transport{}, protoSets: map[string]*protoSet{}, dbs: map[string]*sql.DB{}, kafkas: map[string]*kafkaConn{}, redises: map[string]*redis.Client{}, rabbits: map[string]*rabbitConn{}, mongos: map[string]*mongoConn{}, listens: map[string]rabbitListening{}, mods: map[*lang.File]*Module{}, used: map[string]bool{}}
	for i := 0; i < o.Parallel; i++ {
		e.lanes <- i
	}
	var err error
	if e.seed, e.day, err = Seed(o.Seed); err != nil { // quem chama já conferiu com Seed
		e.seed, e.day, _ = Seed("")
	}
	return e
}

func (e *Engine) transport(o tlsOpts) (*http.Transport, error) {
	e.trMu.Lock()
	defer e.trMu.Unlock()
	t := e.trs[o]
	if t == nil {
		cfg, err := o.config()
		if err != nil {
			return nil, err
		}
		t = http.DefaultTransport.(*http.Transport).Clone()
		t.MaxIdleConnsPerHost = max(16, e.opt.Parallel*2)
		t.MaxIdleConns = 512
		if cfg != nil {
			t.TLSClientConfig = cfg
		}
		if o.h2 || o.h2c {
			t.Protocols = new(http.Protocols)
			t.Protocols.SetHTTP2(o.h2)
			t.Protocols.SetUnencryptedHTTP2(o.h2c)
		}
		if o.h2c {
			t.Proxy = nil // proxies comuns não repassam HTTP/2 sem criptografia
		}
		e.trs[o] = t
	}
	return t, nil
}

// addSecret registra o valor e as formas em que ele costuma vazar.
func (e *Engine) addSecret(s string) {
	if len(s) < minSecret {
		return
	}
	e.secMu.Lock()
	defer e.secMu.Unlock()
	if e.secrets[s] {
		return
	}
	j, _ := marshal(s)
	for _, f := range []string{s, strings.Trim(string(j), `"`), url.QueryEscape(s), url.PathEscape(s), base64.StdEncoding.EncodeToString([]byte(s))} {
		if e.secrets[f] {
			continue
		}
		e.secrets[f] = true
		e.longest = max(e.longest, len(f))
		i, _ := slices.BinarySearch(e.sorted, f)
		e.sorted = slices.Insert(e.sorted, i, f)
		l := e.starts[f[:minSecret]]
		i, _ = slices.BinarySearchFunc(l, len(f), func(x string, n int) int { return n - len(x) })
		e.starts[f[:minSecret]] = slices.Insert(l, i, f)
	}
}

func (e *Engine) cleanFailures(fs []Failure) {
	for i := range fs {
		f := &fs[i]
		f.Message, f.Hint, f.Expected, f.Actual = e.clean(f.Message), e.clean(f.Hint), e.clean(f.Expected), e.clean(f.Actual)
	}
}

// cleanKeys limpa as chaves de estatística, que vêm do texto do arquivo. Roda uma vez, no fim: se rodasse a cada cenário, um
// segredo marcado só no seguinte deixaria o mesmo passo com duas chaves.
func (e *Engine) cleanKeys(r *Result) {
	done := map[string]string{}
	f := func(s *Step) {
		k, ok := done[s.Key]
		if !ok {
			k = e.clean(s.Key)
			done[s.Key] = k
		}
		s.Key = k
	}
	for _, su := range r.Suites {
		Walk(su.Setup, f)
		Walk(su.Teardown, f)
		for _, s := range su.Scenarios {
			Walk(s.Steps, f)
		}
	}
}

func (e *Engine) cleanSteps(st []*Step) {
	Walk(st, func(s *Step) {
		s.mu.Lock()
		defer s.mu.Unlock()
		s.Name, s.Request, s.Response = e.clean(s.Name), e.clean(s.Request), e.clean(s.Response)
		e.cleanFailures(s.Failures)
		for k, v := range s.Attrs {
			if t, ok := v.(string); ok {
				s.Attrs[k] = e.clean(t)
			}
		}
	})
}

func (e *Engine) module(f *lang.File) (*Module, error) {
	if m, ok := e.mods[f]; ok {
		return m, nil
	}
	m := &Module{File: f, vars: map[string]any{}, uses: map[string]*Module{}}
	for _, u := range f.Uses {
		d, err := e.module(u.Mod)
		if err != nil {
			return nil, err
		}
		m.uses[u.As] = d
	}
	env := &Env{vars: map[string]any{}, mod: m, eng: e}
	known := isTypeName
	if f.FromSchema() { // em um esquema, uma definição pode se chamar email
		known = func(string) bool { return false }
	}
	for _, g := range lang.Groups(f.Vars, known) {
		err := define(g, func(n string, v any) { m.vars[n] = v }, func(v *lang.VarDecl) (any, error) {
			if v.Override {
				if o, ok := e.opt.Vars[v.Name]; ok {
					e.used[v.Name] = true
					return o, nil
				}
			}
			x, err := env.with(newDice(&e.modRandom, e.seed, "let", place(f.Path), v.Name)).eval(v.Val)
			return x, wrap(v.Pos, err)
		})
		if err != nil {
			return nil, err
		}
	}
	e.mods[f] = m
	return m, nil
}

func hexID(n int) string { b := make([]byte, n); rand.Read(b); return hex.EncodeToString(b) }

// Run executa todas as suites. Suites e cenários disputam as mesmas `Parallel` vagas.
func (e *Engine) Run(ctx context.Context, files []*lang.File) *Result {
	r := &Result{Version: Version, RunID: hexID(8), Start: time.Now(), Parallel: e.opt.Parallel, Seed: e.Seed()}
	var wg sync.WaitGroup
	for _, f := range files {
		su := &Suite{Name: f.Name, File: f.Path, Status: Passed}
		r.Suites = append(r.Suites, su)
		wg.Add(1)
		go func() {
			defer wg.Done()
			e.suite(ctx, f, su)
		}()
	}
	wg.Wait()
	r.Ms = ms(time.Since(r.Start))
	for _, d := range e.dbs {
		d.Close()
	}
	for _, c := range e.redises {
		c.Close()
	}
	for _, k := range e.mongos {
		ctx, cancel := context.WithTimeout(context.Background(), time.Second)
		k.Disconnect(ctx)
		cancel()
	}
	for _, k := range e.kafkas {
		k.Close()
	}
	e.cleanKeys(r)
	r.summarize()
	return r
}

// UnusedVars lista --var que nenhuma `var` declarou: quase sempre erro de digitação.
func (e *Engine) UnusedVars() (o []string) {
	for _, k := range sortedKeys(e.opt.Vars) {
		if !e.used[k] {
			o = append(o, k)
		}
	}
	return
}

func (e *Env) meta(fs []*lang.Field) (*Object, error) {
	var keep []*lang.Field
	for _, f := range fs {
		if f.Path[0] != "perf" { // perf só é avaliado no fim
			keep = append(keep, f)
		}
	}
	return e.object(keep)
}

func strList(field string, v any) ([]string, error) {
	switch x := v.(type) {
	case nil:
		return nil, nil
	case string:
		return []string{x}, nil
	case []any:
		var o []string
		for _, s := range x {
			o = append(o, Text(s))
		}
		return o, nil
	}
	return nil, i18n.E("list.expected", "field", field, "type", kind(v))
}

type job struct {
	sc    *lang.Scenario
	env   *Env
	res   *Scenario
	meta  *Object
	locks []string
	tmo   time.Duration

	random atomic.Bool  // o cenário sorteou
	suite  *atomic.Bool // o before ou o planejamento sortearam
}

func (e *Engine) suite(ctx context.Context, f *lang.File, su *Suite) {
	su.Start = time.Now()
	random := &atomic.Bool{}
	defer func() {
		if su.Error != "" && (random.Load() || e.modRandom.Load()) {
			su.Rerun = e.rerun(f.Path, 0)
		}
		su.Ms = ms(time.Since(su.Start))
		su.Error, su.Hint = e.clean(su.Error), e.clean(su.Hint)
	}()
	bad := func(err error) {
		su.Status = Errored
		p := f.Path
		var ev *evalErr
		if errors.As(err, &ev) {
			p = ev.Pos.String()
		}
		x := explain(err)
		x.Text = p + ": " + x.Text
		su.problem(x)
	}
	e.modMu.Lock()
	mod, err := e.module(f)
	e.modMu.Unlock()
	if err != nil {
		bad(err)
		return
	}
	at := place(f.Path)
	root := &Env{vars: map[string]any{}, mod: mod, eng: e, dice: newDice(random, e.seed, "suite", at)}
	meta, err := root.meta(f.SuiteMeta)
	if err != nil {
		bad(err)
		return
	}
	stags, err := strList("tags", meta.Get("tags"))
	if err != nil {
		bad(wrap(metaPos(f.SuiteMeta), err))
		return
	}
	slocks, err := strList("lock", meta.Get("lock"))
	if err != nil {
		bad(wrap(metaPos(f.SuiteMeta), err))
		return
	}
	serial, _ := meta.Get("serial").(bool)
	stmo, _ := meta.Get("timeout").(time.Duration)

	// Se nenhum cenário puder ser escolhido pelas tags, nem roda o before.
	if len(e.opt.Tags) > 0 && !slices.ContainsFunc(f.Scenarios, func(s *lang.Scenario) bool {
		t, err := root.with(newDice(random, e.seed, "tags", at, s.NameSrc)).eval(orNull(lang.FindField(s.Meta, "tags")))
		l, _ := strList("tags", t)
		return err != nil || e.tagOK(append(append([]string{}, stags...), l...))
	}) {
		su.Status = Skipped
		return
	}

	x := &run{eng: e, ctx: ctx, start: time.Now(), traceID: hexID(16), spanID: hexID(8), phase: "before", trail: f.Name}
	su.TraceID, su.SpanID = x.traceID, x.spanID
	x.jar, _ = cookiejar.New(nil)
	node := &node{}
	defer func() {
		x.finish(node, ctx)
		e.closeMemory(x.traceID)
		e.closeRabbits(x.traceID)
		for _, s := range node.steps {
			if s.Phase == "after" {
				su.Teardown = append(su.Teardown, s)
			} else {
				su.Setup = append(su.Setup, s)
			}
		}
		e.cleanSteps(node.steps)
		if len(collect(node.steps)) > 0 && su.Status == Passed {
			su.Status = Failed
			su.problem(i18n.E("suite.cleanup_failed"))
		}
	}()
	if len(f.After) > 0 {
		x.addCleanup(cleanup{body: f.After, env: root})
	}
	if len(f.Before) > 0 {
		lane := <-e.lanes
		_, _, err := x.stmts(f.Before, root, node)
		e.lanes <- lane
		if err != nil {
			su.Status = Failed
			su.problem(i18n.E("suite.before_failed"))
			for _, sc := range f.Scenarios {
				su.Scenarios = append(su.Scenarios, &Scenario{Name: sc.NameSrc, Group: sc.NameSrc, File: f.Path, Line: sc.Line, Status: Skipped, Reason: su.Error, Start: time.Now()})
			}
			return
		}
	}

	var jobs []*job
	perf := map[string]*lang.Scenario{}
	perfEnv := map[string]*Env{}
	for _, sc := range f.Scenarios {
		// A fonte vem do nome escrito no arquivo e do número do caso, para rodar só este cenário dar os mesmos dados.
		cases := []*Env{root.with(newDice(random, e.seed, "scenario", at, sc.NameSrc))}
		if sc.For != nil {
			l, err := cases[0].eval(sc.For.In)
			items, ok := l.([]any)
			if err == nil && !ok {
				err = fail(sc.Pos, "for.not_list", "type", kind(l))
			}
			if err != nil {
				bad(wrap(sc.Pos, err))
				return
			}
			cases = nil
			for i, it := range items {
				c := root.with(newDice(random, e.seed, "scenario", at, sc.NameSrc, strconv.Itoa(i)))
				c.vars[sc.For.Var] = it
				cases = append(cases, c)
			}
		}
		for i, env := range cases {
			n, err := env.eval(sc.Name)
			if err != nil {
				bad(err)
				return
			}
			m, err := env.meta(metaNoWhen(sc.Meta))
			if err != nil {
				bad(err)
				return
			}
			tags, err := strList("tags", m.Get("tags"))
			if err != nil {
				bad(wrap(sc.Pos, err))
				return
			}
			locks, err := strList("lock", m.Get("lock"))
			if err != nil {
				bad(wrap(sc.Pos, err))
				return
			}
			tags = append(append([]string{}, stags...), tags...)
			locks = append(append([]string{}, slocks...), locks...)
			sort.Strings(locks)
			locks = slices.Compact(locks)
			if !e.tagOK(tags) || e.opt.Match != nil && !e.opt.Match.MatchString(Text(n)) {
				continue
			}
			rep := e.opt.Repeat
			if v, ok := m.M["repeat"]; ok {
				k, ok := v.(int64)
				if !ok || k < 1 {
					bad(fail(sc.Pos, "repeat.invalid"))
					return
				}
				rep *= int(k)
			}
			tmo := stmo
			if t, ok := m.Get("timeout").(time.Duration); ok {
				tmo = t
			}
			if lang.FindField(sc.Meta, "perf") != nil {
				perf[Text(n)], perfEnv[Text(n)] = sc, env
			}
			for k := 1; k <= rep; k++ {
				s := &Scenario{Name: e.clean(Text(n)), Group: e.clean(Text(n)), File: f.Path, Line: sc.Line, Tags: tags, Start: time.Now()}
				if rep > 1 {
					s.Iteration = k
				}
				su.Scenarios = append(su.Scenarios, s)
				j := &job{sc: sc, res: s, meta: m, locks: locks, tmo: tmo}
				j.suite = random
				j.env = env.with(newDice(&j.random, e.seed, "run", at, sc.NameSrc, strconv.Itoa(i), strconv.Itoa(k)))
				jobs = append(jobs, j)
			}
		}
	}
	if serial {
		for _, j := range jobs {
			e.scenario(ctx, f, su, j)
		}
	} else {
		var wg sync.WaitGroup
		for _, j := range jobs {
			wg.Add(1)
			go func() { defer wg.Done(); e.scenario(ctx, f, su, j) }()
		}
		wg.Wait()
	}
	for _, j := range jobs {
		if j.res.Failed() {
			su.Status = Failed
		}
	}
	for _, g := range sortedKeys(perf) {
		e.perf(su, g, perf[g], perfEnv[g])
	}
}

func metaPos(fs []*lang.Field) lang.Pos {
	if len(fs) == 0 {
		return lang.Pos{}
	}
	return fs[0].Pos
}

func (su *Suite) problem(e *i18n.Error) { su.Error, su.Hint, su.Code = e.Text, e.Hint, e.Code }

func orNull(f *lang.Field) lang.Expr {
	if f == nil {
		return &lang.Lit{}
	}
	return f.Val
}

// when depende de before each e do estado na hora de rodar; não é avaliado no planejamento.
func metaNoWhen(fs []*lang.Field) (o []*lang.Field) {
	for _, f := range fs {
		if f.Path[0] != "when" {
			o = append(o, f)
		}
	}
	return
}

func (e *Engine) tagOK(tags []string) bool {
	pos, hit := false, false
	for _, t := range e.opt.Tags {
		if n, neg := strings.CutPrefix(t, "!"); neg {
			if slices.Contains(tags, n) {
				return false
			}
			continue
		}
		pos = true
		hit = hit || slices.Contains(tags, t)
	}
	return !pos || hit
}

func (e *Engine) perf(su *Suite, group string, sc *lang.Scenario, env *Env) {
	var d []float64
	errs := 0
	for _, s := range su.Scenarios {
		if s.Group == e.clean(group) && s.Status != Skipped {
			d = append(d, s.Ms)
			if s.Failed() {
				errs++
			}
		}
	}
	if len(d) == 0 {
		return
	}
	p := &Perf{Group: e.clean(group), File: su.File, Stats: newStat("", "", d, errs)}
	su.Perf = append(su.Perf, p)
	pf := lang.FindField(sc.Meta, "perf")
	want, err := env.eval(pf.Val)
	if err != nil {
		p.Failures = append(p.Failures, toFailure(pf.Pos, err))
	} else {
		dur := func(x float64) time.Duration { return time.Duration(x * 1e6) }
		s := p.Stats
		out := NewObj("p50", dur(s.P50), "p90", dur(s.P90), "p95", dur(s.P95), "p99", dur(s.P99), "min", dur(s.Min), "max", dur(s.Max), "mean", dur(s.Mean), "error_rate", s.ErrorRate)
		mm, _ := Match(want, out, "", pf.Pos)
		p.Failures = append(p.Failures, mismatches(mm)...)
	}
	e.cleanFailures(p.Failures)
	if len(p.Failures) > 0 {
		su.Status = Failed
	}
}

// ---- execução de um cenário ----

type cleanup struct {
	body []lang.Stmt
	env  *Env
	fn   func()
}

type run struct {
	eng      *Engine
	ctx      context.Context
	jar      http.CookieJar
	start    time.Time
	traceID  string
	spanID   string
	phase    string
	trail    string // prefixo da chave de estatística
	depth    int
	mu       *sync.Mutex
	cleanups *[]cleanup
	after    bool
}

var errStop = errors.New("parar")

// cause diz por que o cenário parou: limite de tempo ou Ctrl-C.
func (x *run) cause() error {
	if e, ok := context.Cause(x.ctx).(*i18n.Error); ok {
		return e
	}
	return i18n.E("run.interrupted")
}

func (x *run) addCleanup(c cleanup) {
	if x.cleanups == nil {
		x.mu, x.cleanups = &sync.Mutex{}, &[]cleanup{}
	}
	x.mu.Lock()
	*x.cleanups = append(*x.cleanups, c)
	x.mu.Unlock()
}

// finish roda os after na ordem inversa, mesmo depois de falha ou Ctrl-C.
func (x *run) finish(n *node, ctx context.Context) {
	if x.cleanups == nil {
		return
	}
	for {
		x.mu.Lock()
		l := *x.cleanups
		if len(l) == 0 {
			x.mu.Unlock()
			return
		}
		c := l[len(l)-1]
		*x.cleanups = l[:len(l)-1]
		x.mu.Unlock()
		if c.fn != nil {
			c.fn()
			continue
		}
		y := *x
		cc, cancel := context.WithTimeout(context.WithoutCancel(ctx), 2*time.Minute)
		y.ctx, y.phase = cc, "after"
		y.stmts(c.body, c.env.child(), n)
		cancel()
	}
}

type node struct {
	mu    sync.Mutex
	steps []*Step
}

func (n *node) add(s ...*Step) { n.mu.Lock(); n.steps = append(n.steps, s...); n.mu.Unlock() }

func (e *Engine) lock(ctx context.Context, name string) (func(), error) {
	e.locksMu.Lock()
	c := e.locks[name]
	if c == nil {
		c = make(chan struct{}, 1)
		e.locks[name] = c
	}
	e.locksMu.Unlock()
	select {
	case c <- struct{}{}:
		return func() { <-c }, nil
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

func (e *Engine) scenario(ctx context.Context, f *lang.File, su *Suite, j *job) {
	s := j.res
	queued := time.Now()
	skip := func(r string) { s.Status, s.Reason, s.Start = Skipped, r, time.Now() }
	done := func() {
		if e.opt.OnDone != nil {
			e.cbMu.Lock()
			e.opt.OnDone(su, s)
			e.cbMu.Unlock()
		}
	}
	defer done()
	for _, l := range j.locks { // já ordenados, então não há deadlock
		rel, err := e.lock(ctx, l)
		if err != nil {
			skip(i18n.E("run.interrupted").Text)
			return
		}
		defer rel()
	}
	var lane int
	select {
	case lane = <-e.lanes:
	case <-ctx.Done():
		skip(i18n.E("run.interrupted").Text)
		return
	}
	defer func() { e.lanes <- lane }()
	if ctx.Err() != nil || e.stopped.Load() {
		skip(i18n.E("run.interrupted").Text)
		return
	}
	s.Worker, s.Start, s.WaitMs = lane, time.Now(), ms(time.Since(queued))
	s.TraceID, s.SpanID = hexID(16), hexID(8)
	cctx := ctx
	if j.tmo > 0 {
		var cancel context.CancelFunc
		cctx, cancel = context.WithTimeoutCause(ctx, j.tmo, i18n.E("scenario.timeout", "limit", fmtDur(j.tmo)))
		defer cancel()
	}
	x := &run{eng: e, ctx: cctx, start: s.Start, traceID: s.TraceID, spanID: s.SpanID, trail: j.sc.NameSrc}
	x.jar, _ = cookiejar.New(nil)
	n := &node{}
	if len(f.AfterEach) > 0 {
		x.addCleanup(cleanup{body: f.AfterEach, env: j.env})
	}
	_, _, err := x.stmts(f.BeforeEach, j.env, n)
	if err == nil {
		if w := lang.FindField(j.sc.Meta, "when"); w != nil {
			v, werr := j.env.eval(w.Val)
			b, ok := v.(bool)
			if werr == nil && !ok {
				werr = fail(w.Pos, "when.not_bool", "type", kind(v))
			}
			if werr != nil {
				n.add(&Step{Action: "when", Name: w.Src, Key: "when", Line: w.Line, File: w.File, Status: Errored, Start: time.Now(), Failures: []Failure{toFailure(w.Pos, werr)}})
				err = errStop
			} else if !b {
				s.Status, s.Reason = Skipped, i18n.T("skip.when", "condition", w.Src)
			}
		}
	}
	if err == nil && s.Status != Skipped {
		x.stmts(j.sc.Body, j.env, n)
	}
	x.finish(n, ctx)
	e.closeMemory(x.traceID)
	e.closeRabbits(x.traceID)
	s.Ms = ms(time.Since(s.Start))
	s.Steps = n.steps
	e.cleanSteps(s.Steps)
	if fs := collect(s.Steps); len(fs) > 0 {
		s.Status = Failed
		if !slices.ContainsFunc(fs, func(f Failure) bool { return f.Kind == "assertion" }) {
			s.Status = Errored
		}
		if j.random.Load() || j.suite.Load() || e.modRandom.Load() {
			s.Rerun = e.rerun(s.File, s.Line)
		}
		if e.opt.FailFast {
			e.stopped.Store(true)
		}
	} else if s.Status == "" {
		s.Status = Passed
	}
}

func collect(st []*Step) (o []Failure) {
	Walk(st, func(s *Step) { o = append(o, s.Failures...) })
	return
}

func toFailure(p lang.Pos, err error) Failure {
	var ev *evalErr
	if errors.As(err, &ev) && ev.Line > 0 {
		p = ev.Pos
	}
	x := explain(err)
	return Failure{Kind: "error", Code: x.Code, Message: x.Text, Hint: x.Hint, File: p.File, Line: p.Line}
}

func mismatches(mm []Mismatch) (o []Failure) {
	for _, m := range mm {
		o = append(o, Failure{Kind: "assertion", Path: m.Path, Expected: m.Want, Actual: m.Got, Hint: m.Hint, File: m.Pos.File, Line: m.Pos.Line})
	}
	return
}

func (x *run) stmts(b []lang.Stmt, env *Env, n *node) (ret any, returned bool, err error) {
	for _, st := range b {
		if x.ctx.Err() != nil {
			n.add(&Step{Action: "stop", Key: "stop", Phase: x.phase, File: st.At().File, Line: st.At().Line, Status: Errored, Start: time.Now(),
				Failures: []Failure{toFailure(st.At(), x.cause())}})
			return nil, false, errStop
		}
		inline := func(action, name string, fs []Failure, checks int) *Step {
			s := &Step{Action: action, Name: name, Key: action, Phase: x.phase, File: st.At().File, Line: st.At().Line, Status: Passed, Start: time.Now(), Checks: checks, Failures: fs}
			if len(fs) > 0 {
				s.Status = Failed
				if fs[0].Kind == "error" {
					s.Status = Errored
				}
			}
			n.add(s)
			return s
		}
		switch s := st.(type) {
		case *lang.Let:
			if s.Step != nil {
				v, err := x.step(s.Step, env, n)
				if err != nil {
					return nil, false, err
				}
				env.vars[s.Name] = v
				continue
			}
			_, old := env.lookup(s.Name)
			g := &lang.Group{Vars: []*lang.VarDecl{{Pos: s.Pos, Name: s.Name, Val: s.Val}}, Recursive: !old && !isTypeName(s.Name) && lang.Cites(s.Val, s.Name)}
			if err := define(g, func(n string, v any) { env.vars[n] = v }, func(v *lang.VarDecl) (any, error) { return env.eval(v.Val) }); err != nil {
				inline("let", s.Name, []Failure{toFailure(s.Pos, err)}, 0)
				return nil, false, errStop
			}
		case *lang.Step:
			if _, err := x.step(s, env, n); err != nil {
				return nil, false, err
			}
		case *lang.Check:
			fs := env.check(s.Cond)
			if len(fs) > 0 && s.Msg != nil {
				if m, err := env.eval(s.Msg); err == nil {
					fs[0].Message = strings.TrimSpace(Text(m) + "  " + fs[0].Message)
				}
			}
			inline("check", s.Src, fs, 1)
			if len(fs) > 0 {
				return nil, false, errStop
			}
		case *lang.Log:
			v, err := env.eval(s.Val)
			if err != nil {
				inline("log", s.Src, []Failure{toFailure(s.Pos, err)}, 0)
				return nil, false, errStop
			}
			inline("log", Text(v), nil, 0)
		case *lang.Return:
			v, err := env.eval(s.Val)
			if err != nil {
				inline("return", "", []Failure{toFailure(s.Pos, err)}, 0)
				return nil, false, errStop
			}
			return v, true, nil
		case *lang.Defer:
			x.addCleanup(cleanup{body: s.Body, env: env})
		case *lang.Parallel:
			if x.cleanups == nil { // cria a lista antes de dividir em goroutines
				x.mu, x.cleanups = &sync.Mutex{}, &[]cleanup{}
			}
			envs, nodes, errs := make([]*Env, len(s.Body)), make([]*node, len(s.Body)), make([]error, len(s.Body))
			var wg sync.WaitGroup
			for i, y := range s.Body {
				envs[i], nodes[i] = env.with(env.dice.fork()), &node{}
				wg.Add(1)
				go func() {
					defer wg.Done()
					_, _, errs[i] = x.stmts([]lang.Stmt{y}, envs[i], nodes[i])
				}()
			}
			wg.Wait()
			for i := range s.Body {
				n.add(nodes[i].steps...)
				for k, v := range envs[i].vars {
					env.vars[k] = v
				}
			}
			for _, err := range errs {
				if err != nil {
					return nil, false, err
				}
			}
		}
	}
	return nil, false, nil
}

var simplePathRE = regexp.MustCompile(`^[\p{L}_][\p{L}\p{N}_.\[\]\-"]*$`)

// pathOf só usa o texto do lado esquerdo como caminho quando ele é mesmo um caminho, como r.body.id.
func pathOf(src string) string {
	if simplePathRE.MatchString(src) {
		return src
	}
	return ""
}

// check avalia uma condição e, quando falha, mostra os valores dos dois lados.
func (e *Env) check(c lang.Expr) []Failure {
	b, isBin := c.(*lang.Binary)
	if isBin && b.Op == "&&" {
		if f := e.check(b.L); len(f) > 0 {
			return f
		}
		return e.check(b.R)
	}
	if isBin && b.Op != "??" && b.Op != "||" {
		l, err := e.eval(b.L)
		if err != nil {
			return []Failure{toFailure(b.Pos, err)}
		}
		r, err := e.eval(b.R)
		if err != nil {
			return []Failure{toFailure(b.Pos, err)}
		}
		if b.Op == "is" {
			mm, _, _ := matchHidden(r, l, pathOf(b.LSrc), b.Pos)
			return mismatches(mm)
		}
		if isShape(l) || isShape(r) {
			return []Failure{toFailure(b.Pos, i18n.E("check.shape", "op", b.Op, "left", b.LSrc))}
		}
		v, err := e.binary(b)
		if err != nil {
			return []Failure{toFailure(b.Pos, err)}
		}
		if ok, is := v.(bool); is {
			if ok {
				return nil
			}
			want := b.Op + " " + clip(Repr(r), 300)
			if b.Op == "==" {
				want = clip(Repr(r), 300)
			}
			have := got(l)
			if b.Op == "==" {
				have = differs(r, l, have)
			}
			return []Failure{{Kind: "assertion", Path: pathOf(b.LSrc), Expected: want, Actual: have, File: b.File, Line: b.Line}}
		}
	}
	v, err := e.eval(c)
	if err != nil {
		return []Failure{toFailure(c.At(), err)}
	}
	ok, is := v.(bool)
	if !is {
		return []Failure{toFailure(c.At(), i18n.E("check.not_bool", "type", kind(v)))}
	}
	if !ok {
		x := i18n.E("check.false")
		return []Failure{{Kind: "assertion", Code: x.Code, Message: x.Text, Hint: x.Hint, File: c.At().File, Line: c.At().Line}}
	}
	return nil
}

func (x *run) step(st *lang.Step, env *Env, n *node) (any, error) {
	if st.For == nil {
		return x.once(st, env, n)
	}
	l, err := env.eval(st.For.In)
	items, ok := l.([]any)
	if err == nil && !ok {
		err = fail(st.Pos, "for.not_list", "type", kind(l))
	}
	if err != nil {
		n.add(&Step{Action: lang.Dotted(st.Action), Name: "for", Key: "for", Phase: x.phase, File: st.File, Line: st.Line, Status: Errored, Start: time.Now(), Failures: []Failure{toFailure(st.Pos, err)}})
		return nil, errStop
	}
	out := []any{}
	for _, it := range items {
		c := env.child()
		c.vars[st.For.Var] = it
		v, err := x.once(st, c, n)
		if err != nil {
			return nil, err
		}
		out = append(out, v)
	}
	return out, nil
}

var interpRE = regexp.MustCompile(`\$\{[^}]*\}`)

// stepLabel dá um nome útil a passos sem descrição e uma chave estável para as estatísticas.
func stepLabel(st *lang.Step, fields *Object) (name, key string) {
	act := strings.Join(st.Action, ".")
	switch act {
	case "http":
		for _, v := range verbs {
			if f := lang.FindField(st.Fields, v); f != nil {
				key = strings.ToUpper(v) + " " + interpRE.ReplaceAllString(strings.Trim(f.Src, `"'`), "*")
				name = strings.ToUpper(v)
				if fields != nil {
					if u, err := url.Parse(Text(fields.M[v])); err == nil {
						name += " " + u.RequestURI()
					}
				}
			}
		}
	case "kafka", "rabbitmq", "mongo":
		for _, v := range append([]string{"produce", "publish", "send", "listen", "consume"}, mongoVerbs...) {
			if f := lang.FindField(st.Fields, v); f != nil {
				key = act + " " + v + " " + strings.Trim(f.Src, `"'`)
				name = strings.TrimPrefix(key, act+" ")
			}
		}
	default:
		for _, k := range []string{"query", "script", "cmd", "call", "address", "for"} {
			if f := lang.FindField(st.Fields, k); f != nil {
				key = act + " " + clip(strings.Join(strings.Fields(strings.Trim(f.Src, `"'`)), " "), 60)
				break
			}
		}
		if key == "" {
			key = act
		}
		if name = strings.TrimPrefix(key, act+" "); name == key {
			name = ""
		}
	}
	if st.Desc != nil {
		key = st.DescSrc
	}
	return
}

func (x *run) once(st *lang.Step, env *Env, n *node) (any, error) {
	env = env.with(env.dice.fork()) // o número de tentativas não muda o que vem depois
	act := lang.Dotted(st.Action)
	s := &Step{Action: act, Phase: x.phase, File: st.File, Line: st.Line, Start: time.Now(), SpanID: hexID(8), Status: Passed}
	op := operationOf(env.mod, st.Action)
	s.Name, s.Key = stepLabel(st, nil)
	if op != nil {
		if op.ID == op.Method+" "+op.Path { // o nome do passo já diz
			s.Action = st.Action[0]
		}
		if s.Name = op.Method + " " + op.Path; st.Desc == nil {
			s.Key = s.Name
		}
	}
	s.Key = x.trail + " › " + s.Key
	n.add(s)
	t0 := time.Now()
	end := func(fs ...Failure) (any, error) {
		s.Ms = ms(time.Since(t0))
		s.Failures = fs
		s.Status = Failed
		if fs[0].Kind == "error" {
			s.Status = Errored
		}
		return nil, errStop
	}
	if w := lang.FindField(st.Fields, "when"); w != nil {
		v, err := env.eval(w.Val)
		b, ok := v.(bool)
		if err == nil && !ok {
			err = fail(w.Pos, "when.not_bool", "type", kind(v))
		}
		if err != nil {
			return end(toFailure(w.Pos, err))
		}
		if !b {
			s.Status = Skipped
			return nil, nil
		}
	}
	if st.Desc != nil {
		v, err := env.eval(st.Desc)
		if err != nil {
			return end(toFailure(st.Pos, err))
		}
		s.Name = Text(v)
	}
	var args, metaF []*lang.Field
	var expect *lang.Field
	for _, f := range st.Fields {
		switch {
		case len(f.Path) == 1 && f.Path[0] == "expect":
			expect = f
		case slices.Contains(lang.StepMeta, f.Path[0]):
			if f.Path[0] != "when" {
				metaF = append(metaF, f)
			}
		default:
			args = append(args, f)
		}
	}
	m, err := env.object(metaF)
	if err != nil {
		return end(toFailure(st.Pos, err))
	}
	fields, err := env.object(args)
	if err != nil {
		return end(toFailure(st.Pos, err))
	}
	if st.Desc == nil && op == nil {
		s.Name, _ = stepLabel(st, fields)
	} else if st.Desc == nil {
		if _, where, err := op.request(fields); err == nil {
			s.Name = op.Method + " " + where
		}
	}
	dur := func(k string, def time.Duration) (time.Duration, error) {
		v, ok := m.M[k]
		if !ok {
			return def, nil
		}
		d, ok := v.(time.Duration)
		if !ok {
			return 0, wrap(st.Pos, badField(k, v, "duration", k+": 5s"))
		}
		return d, nil
	}
	timeout, e1 := dur("timeout", x.eng.opt.Timeout)
	eventually, e2 := dur("eventually", 0)
	every, e3 := dur("every", 250*time.Millisecond)
	if err := errors.Join(e1, e2, e3); err != nil {
		return end(toFailure(st.Pos, err))
	}

	comp, cmod := resolve(env.mod, st.Action)
	var a *action
	if op != nil {
		h := actions["http"]
		a = &action{run: op.run, implicitField: h.implicitField, implicit: h.implicit}
	} else if comp == nil {
		for _, p := range env.mod.File.Plugins {
			if p.Name == act {
				v, err := (&Env{vars: map[string]any{}, mod: env.mod, eng: x.eng, dice: env.dice}).eval(p.Val)
				var argv []string
				if err == nil {
					argv, err = strList(act, v)
				}
				if err != nil || len(argv) == 0 {
					return end(toFailure(p.Pos, i18n.E("plugin.invalid", "plugin", act)))
				}
				a = &action{run: doPlugin(argv)}
			}
		}
		if a == nil {
			a = actions[act]
		}
		if a == nil {
			return end(toFailure(st.Pos, i18n.E("action.unknown", "name", act, "actions", strings.Join(sortedKeys(actions), ", "))))
		}
	}

	again, limited := m.M["while"]
	attempt := func(ctx context.Context) (any, []Failure) {
		s.Checks = 0
		var out any
		hint := ""
		if comp != nil {
			child := &node{}
			y := *x
			y.ctx, y.spanID, y.depth, y.trail = ctx, s.SpanID, x.depth+1, act
			if y.depth > 50 {
				return nil, []Failure{toFailure(st.Pos, i18n.E("component.recursion"))}
			}
			if x.cleanups == nil {
				x.mu, x.cleanups = &sync.Mutex{}, &[]cleanup{}
			}
			y.mu, y.cleanups = x.mu, x.cleanups // o after do componente roda no fim de quem chamou
			ce := &Env{vars: map[string]any{}, mod: cmod, eng: x.eng, dice: env.dice.fork()}
			for _, p := range comp.Params {
				if v, ok := fields.M[p.Name]; ok {
					ce.vars[p.Name] = v
				} else if p.Default != nil {
					v, err := ce.eval(p.Default)
					if err != nil {
						return nil, []Failure{toFailure(p.Pos, err)}
					}
					ce.vars[p.Name] = v
				} else {
					return nil, []Failure{toFailure(st.Pos, i18n.E("param.missing", "param", p.Name, "component", act))}
				}
			}
			v, _, err := y.stmts(comp.Body, ce, child)
			s.Steps = child.steps
			if err != nil {
				return nil, nil // a falha está nos subpassos
			}
			out = v
		} else {
			cc := &callCtx{x: x, env: env, step: s, traceparent: "00-" + x.traceID + "-" + s.SpanID + "-01", expects: expect != nil}
			o, err := a.run(ctx, cc, fields)
			hint = cc.hint
			if err != nil {
				if ctx.Err() != nil && x.ctx.Err() != nil {
					err = x.cause()
				} else if _, ok := err.(finalErr); !ok && ctx.Err() != nil {
					err = i18n.E("step.timeout", "limit", fmtDur(timeout))
				}
				return nil, []Failure{toFailure(st.Pos, err)}
			}
			out = o
		}
		// Antes de qualquer comparação: os segredos do expect são registrados mesmo se o status já reprovar o passo.
		var want any
		var wantErr error
		lost := false
		if expect != nil {
			if want, wantErr = env.eval(expect.Val); wantErr == nil {
				lost = reveal(want, out)
			}
		}
		if limited {
			reveal(again, out)
		}
		if op != nil {
			if shape, ok := op.shapeFor(out.(*Object)); ok && reveal(shape, out.(*Object).M["body"]) {
				lost = true
			}
		}
		if o, ok := out.(*Object); ok && comp == nil {
			// Uma resposta de erro não traz o segredo, e diz o que houve: { "error": "wrong password" }.
			if (act == "http" || act == "grpc" || op != nil) && !accepts(a.implicit, o.M[a.implicitField]) {
				lost = false
			}
			if lost {
				s.setResponse(hiddenResult(o))
				hint = ""
			}
			if a.implicit != nil && !mentions(expect, a.implicitField) {
				mm, _ := Match(a.implicit, o.M[a.implicitField], a.implicitField, st.Pos)
				s.Checks++
				if len(mm) > 0 {
					mm[0].Want = i18n.T("want.default", "want", mm[0].Want)
					l := mismatches(mm)
					if op != nil {
						if h := op.explain(fields, o); h != "" {
							hint = h
						}
					}
					if hint != "" {
						l[0].Hint = hint
					}
					return out, l
				}
			}
		}
		if wantErr != nil {
			return nil, []Failure{toFailure(expect.Pos, wantErr)}
		}
		var mm []Mismatch
		if expect != nil {
			var c int
			mm, c = Match(want, out, "", expect.Pos)
			if lost {
				mm = hideValues(mm)
			}
			s.Checks += c
		}
		var promise []Failure
		// Com outro status, o corpo é outro: o que o contrato diz dele não ajudaria.
		if op != nil && !slices.ContainsFunc(mm, func(m Mismatch) bool { return m.Path == "status" }) {
			var c int
			promise, c = op.check(out.(*Object), lost)
			s.Checks += c
		}
		l := append(promise, mismatches(mm)...)
		if len(l) > 0 && hint != "" {
			l[len(l)-1].Hint = hint // conhece a causa melhor que a dica genérica da comparação
		}
		if i := slices.IndexFunc(l, func(f Failure) bool { return f.Path == "status" }); op != nil && i >= 0 {
			if h := op.explain(fields, out.(*Object)); h != "" {
				l[i].Hint = h
			}
		}
		return out, l
	}

	deadline := time.Now().Add(eventually)
	for {
		s.Attempts++
		to := timeout
		if comp != nil {
			if _, set := m.M["timeout"]; !set {
				to = 24 * time.Hour // o limite padrão vale para cada passo interno
			}
		}
		ctx, cancel := context.WithTimeout(x.ctx, to)
		out, fs := attempt(ctx)
		cancel()
		inner := comp != nil && len(collect(s.Steps)) > 0
		if len(fs) == 0 && !inner {
			s.Ms = ms(time.Since(t0))
			return out, nil
		}
		// while diz que resultado ainda pode mudar; outro qualquer já é a resposta. Sem resultado (conexão recusada,
		// passo interno que falhou) não há o que comparar, e o serviço pode estar subindo: continua.
		if limited && eventually > 0 && len(fs) > 0 && out != nil && x.ctx.Err() == nil {
			if mm, _ := Match(again, out, "", st.Pos); len(mm) > 0 {
				at := mm[0].Path
				if at != "" {
					at += ": "
				}
				stop := i18n.E("step.while", "attempts", i18n.N("attempts", s.Attempts), "time", fmtDur(time.Since(t0).Round(time.Millisecond)),
					"why", i18n.T("while.differs", "path", at, "want", mm[0].Want, "got", mm[0].Got))
				last := &fs[len(fs)-1]
				last.Message = strings.TrimPrefix(last.Message+"\n"+stop.Text, "\n")
				if last.Hint == "" {
					last.Hint = stop.Hint
				}
				return end(fs...)
			}
		}
		// A última tentativa acontece no fim do prazo, não antes dele.
		if left := time.Until(deadline); left <= 0 || x.ctx.Err() != nil || wait(x.ctx, min(every, left)) != nil {
			if eventually > 0 && len(fs) > 0 {
				late := i18n.E("step.eventually", "limit", fmtDur(eventually), "attempts", i18n.N("attempts", s.Attempts))
				fs[0].Message = strings.TrimPrefix(fs[0].Message+"\n"+late.Text, "\n")
				if fs[0].Hint == "" || fs[0].Code == "net.refused" { // já está esperando: "acrescente eventually" não ajudaria
					fs[0].Hint = late.Hint
				}
			}
			if inner && len(fs) == 0 {
				s.Ms, s.Status = ms(time.Since(t0)), Failed
				return nil, errStop
			}
			return end(fs...)
		}
	}
}

func mentions(expect *lang.Field, field string) bool {
	if expect == nil {
		return false
	}
	o, ok := expect.Val.(*lang.Object)
	if !ok {
		return true // uma forma nomeada: não dá para saber, então vale só o que ela diz
	}
	return slices.ContainsFunc(o.Fields, func(f *lang.Field) bool { return f.Path[0] == field })
}

func resolve(m *Module, act []string) (*lang.Component, *Module) {
	k := lang.Resolve(m.File, act)
	if k != nil && len(act) == 2 {
		m = m.uses[act[0]]
	}
	return k, m
}
