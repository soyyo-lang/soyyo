package engine

import (
	"math"
	"sort"
	"sync"
	"time"
)

type Status string

const (
	Passed  Status = "passed"
	Failed  Status = "failed" // uma assertion não bateu
	Errored Status = "error"  // não deu para executar
	Skipped Status = "skipped"
)

type Failure struct {
	Kind     string `json:"kind"`           // assertion | error
	Code     string `json:"code,omitempty"` // código do catálogo, igual em todos os idiomas
	Message  string `json:"message,omitempty"`
	Hint     string `json:"hint,omitempty"`
	Path     string `json:"path,omitempty"`
	Expected string `json:"expected,omitempty"`
	Actual   string `json:"actual,omitempty"`
	File     string `json:"file"`
	Line     int    `json:"line"`
}

type Step struct {
	mu       sync.Mutex
	Action   string             `json:"action"`
	Name     string             `json:"name"`
	Key      string             `json:"key"` // agrupa o mesmo passo entre execuções
	Phase    string             `json:"phase,omitempty"`
	File     string             `json:"file"`
	Line     int                `json:"line"`
	Status   Status             `json:"status"`
	Start    time.Time          `json:"start"`
	Ms       float64            `json:"duration_ms"`
	Attempts int                `json:"attempts,omitempty"`
	Checks   int                `json:"checks,omitempty"`
	Phases   map[string]float64 `json:"phases_ms,omitempty"`
	Failures []Failure          `json:"failures,omitempty"`
	Request  string             `json:"request,omitempty"`
	Response string             `json:"response,omitempty"`
	Attrs    map[string]any     `json:"-"`
	SpanID   string             `json:"span_id,omitempty"`
	Steps    []*Step            `json:"steps,omitempty"`
}

func (s *Step) setResponse(t string) { s.mu.Lock(); s.Response = t; s.mu.Unlock() }

type Scenario struct {
	Name      string    `json:"name"`
	Group     string    `json:"group"` // junta as iterações de repeat
	File      string    `json:"file"`
	Line      int       `json:"line"`
	Tags      []string  `json:"tags,omitempty"`
	Iteration int       `json:"iteration,omitempty"`
	Status    Status    `json:"status"`
	Reason    string    `json:"reason,omitempty"`
	Worker    int       `json:"worker"`
	Start     time.Time `json:"start"`
	Ms        float64   `json:"duration_ms"`
	WaitMs    float64   `json:"wait_ms"`
	TraceID   string    `json:"trace_id,omitempty"`
	SpanID    string    `json:"span_id,omitempty"`
	Rerun     string    `json:"rerun,omitempty"` // comando que repete a falha com os mesmos dados sorteados
	Steps     []*Step   `json:"steps,omitempty"`
}

func (s *Scenario) Failed() bool { return s.Status == Failed || s.Status == Errored }

type Perf struct {
	Group    string    `json:"group"`
	File     string    `json:"file"`
	Stats    Stat      `json:"stats"`
	Failures []Failure `json:"failures,omitempty"`
}

type Suite struct {
	Name      string      `json:"name"`
	File      string      `json:"file"`
	Status    Status      `json:"status"`
	Start     time.Time   `json:"start"`
	Ms        float64     `json:"duration_ms"`
	Setup     []*Step     `json:"setup,omitempty"`
	Teardown  []*Step     `json:"teardown,omitempty"`
	Scenarios []*Scenario `json:"scenarios"`
	Perf      []*Perf     `json:"perf,omitempty"`
	Error     string      `json:"error,omitempty"`
	Hint      string      `json:"hint,omitempty"`
	Code      string      `json:"code,omitempty"`
	TraceID   string      `json:"trace_id,omitempty"`
	SpanID    string      `json:"span_id,omitempty"`
	Rerun     string      `json:"rerun,omitempty"`
}

type Stat struct {
	Key       string  `json:"key,omitempty"`
	Action    string  `json:"action,omitempty"`
	Count     int     `json:"count"`
	Errors    int     `json:"errors"`
	ErrorRate float64 `json:"error_rate"`
	Mean      float64 `json:"mean_ms"`
	Min       float64 `json:"min_ms"`
	P50       float64 `json:"p50_ms"`
	P90       float64 `json:"p90_ms"`
	P95       float64 `json:"p95_ms"`
	P99       float64 `json:"p99_ms"`
	Max       float64 `json:"max_ms"`
}

type Totals struct {
	Scenarios int     `json:"scenarios"`
	Passed    int     `json:"passed"`
	Failed    int     `json:"failed"`
	Errored   int     `json:"errored"`
	Skipped   int     `json:"skipped"`
	Flaky     int     `json:"flaky"`
	Steps     int     `json:"steps"`
	Checks    int     `json:"checks"`
	Speedup   float64 `json:"parallel_speedup"`
}

type Regression struct {
	Key    string  `json:"key"`
	Metric string  `json:"metric"`
	Before float64 `json:"before_ms"`
	After  float64 `json:"after_ms"`
	Pct    float64 `json:"change"`
	Limit  bool    `json:"over_limit"`
}

type Result struct {
	Version     string       `json:"soyyo"`
	RunID       string       `json:"run_id"`
	Seed        string       `json:"seed,omitempty"`
	Start       time.Time    `json:"start"`
	Ms          float64      `json:"duration_ms"`
	Status      Status       `json:"status"`
	Parallel    int          `json:"parallel"`
	Totals      Totals       `json:"totals"`
	Flaky       []string     `json:"flaky,omitempty"`
	Suites      []*Suite     `json:"suites"`
	StepStats   []Stat       `json:"step_stats"`
	GroupStats  []Stat       `json:"scenario_stats"`
	Regressions []Regression `json:"baseline_changes,omitempty"`
}

func newStat(key, action string, d []float64, errs int) Stat {
	s := Stat{Key: key, Action: action, Count: len(d), Errors: errs}
	if len(d) == 0 {
		return s
	}
	sort.Float64s(d)
	sum := 0.0
	for _, x := range d {
		sum += x
	}
	q := func(p float64) float64 { return d[max(0, int(math.Ceil(p*float64(len(d))))-1)] }
	s.ErrorRate = float64(errs) / float64(len(d))
	s.Mean, s.Min, s.Max = sum/float64(len(d)), d[0], d[len(d)-1]
	s.P50, s.P90, s.P95, s.P99 = q(.5), q(.9), q(.95), q(.99)
	return s
}

// Walk visita passos e subpassos.
func Walk(steps []*Step, f func(*Step)) {
	for _, s := range steps {
		f(s)
		Walk(s.Steps, f)
	}
}

func (r *Result) summarize() {
	type agg struct {
		action string
		d      []float64
		errs   int
	}
	steps, groups := map[string]*agg{}, map[string]*agg{}
	pass := map[string]bool{}
	add := func(m map[string]*agg, k, a string, d float64, bad bool) {
		g := m[k]
		if g == nil {
			g = &agg{action: a}
			m[k] = g
		}
		g.d = append(g.d, d)
		if bad {
			g.errs++
		}
	}
	busy := 0.0
	visit := func(s *Step) {
		r.Totals.Checks += s.Checks
		if s.Action == "check" || s.Action == "log" || s.Status == Skipped {
			return
		}
		r.Totals.Steps++
		add(steps, s.Key, s.Action, s.Ms, s.Status != Passed)
	}
	r.Status = Passed
	for _, su := range r.Suites {
		Walk(su.Setup, visit)
		Walk(su.Teardown, visit)
		for _, s := range su.Scenarios {
			r.Totals.Scenarios++
			switch s.Status {
			case Passed:
				r.Totals.Passed++
			case Failed:
				r.Totals.Failed++
			case Errored:
				r.Totals.Errored++
			case Skipped:
				r.Totals.Skipped++
				continue
			}
			busy += s.Ms
			k := su.File + " › " + s.Group
			add(groups, k, "", s.Ms, s.Failed())
			pass[k] = pass[k] || !s.Failed()
			Walk(s.Steps, visit)
		}
		if su.Status != Passed && su.Status != Skipped {
			r.Status = Failed
		}
	}
	if r.Ms > 0 {
		r.Totals.Speedup = busy / r.Ms
	}
	for _, k := range sortedKeys(steps) {
		r.StepStats = append(r.StepStats, newStat(k, steps[k].action, steps[k].d, steps[k].errs))
	}
	for _, k := range sortedKeys(groups) {
		g := groups[k]
		r.GroupStats = append(r.GroupStats, newStat(k, "", g.d, g.errs))
		if g.errs > 0 && pass[k] {
			r.Flaky = append(r.Flaky, k)
			r.Totals.Flaky++
		}
	}
	sort.SliceStable(r.StepStats, func(i, j int) bool { return r.StepStats[i].P95 > r.StepStats[j].P95 })
}

// Compare confronta os tempos com uma execução anterior. Usa p95 com 20+ amostras, senão a mediana,
// e ignora diferenças menores que 5 ms, que costumam ser ruído.
func (r *Result) Compare(old *Result, limit float64) (over bool) {
	prev := map[string]Stat{}
	for _, s := range old.StepStats {
		prev[s.Key] = s
	}
	for _, s := range r.StepStats {
		o, ok := prev[s.Key]
		if !ok || o.P50 <= 0 {
			continue
		}
		c := Regression{Key: s.Key, Metric: "p50", Before: o.P50, After: s.P50}
		if s.Count >= 20 && o.Count >= 20 {
			c.Metric, c.Before, c.After = "p95", o.P95, s.P95
		}
		c.Pct = c.After/c.Before - 1
		if math.Abs(c.After-c.Before) < 5 || math.Abs(c.Pct) < .1 {
			continue
		}
		c.Limit = limit > 0 && c.Pct > limit
		over = over || c.Limit
		r.Regressions = append(r.Regressions, c)
	}
	sort.Slice(r.Regressions, func(i, j int) bool { return r.Regressions[i].Pct > r.Regressions[j].Pct })
	return over
}
