package engine

import (
	"context"
	"crypto/tls"
	"encoding/hex"
	"errors"
	"io"
	"net"
	"net/url"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"soyyo/internal/i18n"
	"soyyo/internal/lang"

	"github.com/twmb/franz-go/pkg/kerr"
	"github.com/twmb/franz-go/pkg/kgo"
	"github.com/twmb/franz-go/pkg/kmsg"
	"github.com/twmb/franz-go/pkg/sasl"
	"github.com/twmb/franz-go/pkg/sasl/plain"
	"github.com/twmb/franz-go/pkg/sasl/scram"
)

// finalErr é um erro que explica melhor o fim do prazo do que "sem resposta em 30s".
type finalErr struct{ x *i18n.Error }

func (e finalErr) Error() string { return e.x.Text }
func (e finalErr) Unwrap() error { return e.x }

// brokerOpts aceita "a:9092,b:9092", uma lista, ou kafka://usuario:senha@a:9092,b:9092?tls=true&sasl=scram-sha-256.
func brokerOpts(v any) (key string, opts []kgo.Opt, err error) {
	s, ok := v.(string)
	if l, isList := v.([]any); isList {
		var p []string
		for _, x := range l {
			p = append(p, Text(x))
		}
		s, ok = strings.Join(p, ","), true
	}
	if !ok {
		if v == nil {
			return "", nil, i18n.E("kafka.no_brokers")
		}
		return "", nil, badField("brokers", v, "string", `brokers: "localhost:9092"`)
	}
	if strings.TrimSpace(s) == "" {
		return "", nil, i18n.E("kafka.no_brokers")
	}
	key = s
	if scheme, rest, has := strings.Cut(s, "://"); has {
		if scheme != "kafka" {
			return "", nil, i18n.E("kafka.bad_scheme", "scheme", scheme)
		}
		s = rest
	}
	s, query, _ := strings.Cut(s, "?")
	q, err := url.ParseQuery(query)
	if err != nil {
		return "", nil, i18n.E("kafka.bad_brokers")
	}
	user, pass, login := "", "", false
	if i := strings.LastIndex(s, "@"); i >= 0 {
		u, p, _ := strings.Cut(s[:i], ":")
		var e1, e2 error
		user, e1 = url.PathUnescape(u)
		pass, e2 = url.PathUnescape(p)
		if e1 != nil || e2 != nil {
			return "", nil, i18n.E("kafka.bad_brokers")
		}
		s, login = s[i+1:], true
	}
	var seeds []string
	for _, h := range strings.Split(strings.TrimSuffix(s, "/"), ",") {
		if h = strings.TrimSpace(h); h == "" {
			continue
		}
		if _, _, err := net.SplitHostPort(h); err != nil {
			h = net.JoinHostPort(strings.Trim(h, "[]"), "9092")
		}
		_, port, err := net.SplitHostPort(h)
		if n, e := strconv.Atoi(port); err != nil || e != nil || n < 1 || n > 65535 {
			return "", nil, i18n.E("kafka.bad_brokers")
		}
		seeds = append(seeds, h)
	}
	if len(seeds) == 0 {
		return "", nil, i18n.E("kafka.no_brokers")
	}
	opts = []kgo.Opt{kgo.SeedBrokers(seeds...), kgo.ClientID("soyyo")}
	mech := "plain"
	for k := range q {
		val := q.Get(k)
		switch k {
		case "tls":
			switch val {
			case "true":
				opts = append(opts, kgo.DialTLSConfig(&tls.Config{}))
			case "skip-verify":
				opts = append(opts, kgo.DialTLSConfig(&tls.Config{InsecureSkipVerify: true}))
			case "false":
			default:
				return "", nil, i18n.E("kafka.bad_option", "option", "tls", "value", val, "options", "true, false, skip-verify")
			}
		case "sasl":
			mech = strings.ToLower(val)
		default:
			return "", nil, i18n.E("kafka.unknown_option", "option", k)
		}
	}
	mechs := map[string]sasl.Mechanism{
		"plain":         plain.Auth{User: user, Pass: pass}.AsMechanism(),
		"scram-sha-256": scram.Auth{User: user, Pass: pass}.AsSha256Mechanism(),
		"scram-sha-512": scram.Auth{User: user, Pass: pass}.AsSha512Mechanism(),
	}
	if mechs[mech] == nil {
		return "", nil, i18n.E("kafka.bad_option", "option", "sasl", "value", mech, "options", strings.Join(sortedKeys(mechs), ", "))
	}
	if login {
		opts = append(opts, kgo.SASL(mechs[mech]))
	} else if q.Has("sasl") {
		return "", nil, i18n.E("kafka.no_user")
	}
	return key, opts, nil
}

// kafkaConn é um cliente e o que se sabe das conexões dele. O kgo tenta para sempre e esconde o motivo;
// guardar as falhas permite dizer o que houve em vez de esperar o prazo e culpar a lentidão.
type kafkaConn struct {
	*kgo.Client
	mu    sync.Mutex
	last  error
	fails map[string]int
	stop  func(error)

	answered bool // já respondeu a algum pedido
	closed   int
}

func (k *kafkaConn) OnBrokerConnect(m kgo.BrokerMetadata, _ time.Duration, _ net.Conn, err error) {
	addr := net.JoinHostPort(m.Host, strconv.Itoa(int(m.Port)))
	k.mu.Lock()
	defer k.mu.Unlock()
	if k.last = err; err == nil {
		delete(k.fails, addr)
		return
	}
	k.fails[addr]++
	// NodeID negativo é um endereço que a pessoa escreveu; os outros são os que o broker anunciou.
	if m.NodeID >= 0 && k.fails[addr] >= 3 && k.stop != nil {
		k.stop(i18n.E("kafka.advertised", "address", addr, "err", explain(err).Text))
	}
}

// OnBrokerRead percebe o broker que aceita a conexão mas a fecha no primeiro pedido: é o que ele faz sem o login ou o TLS que exige.
func (k *kafkaConn) OnBrokerRead(_ kgo.BrokerMetadata, key int16, _ int, _, _ time.Duration, err error) {
	if key == int16(kmsg.ApiVersions) {
		return // responde mesmo sem login
	}
	k.mu.Lock()
	defer k.mu.Unlock()
	if err == nil {
		k.answered = true
	} else if k.closed++; !k.answered && k.closed >= 3 && k.stop != nil {
		k.stop(i18n.E("kafka.handshake"))
	}
}

// kafkaDial cria o cliente e confere que algum broker responde, para o erro de rede aparecer na hora.
func kafkaDial(ctx context.Context, opts []kgo.Opt) (*kafkaConn, error) {
	k := &kafkaConn{fails: map[string]int{}}
	cl, err := kgo.NewClient(append(slices.Clone(opts), kgo.WithHooks(k))...)
	if err != nil {
		return nil, i18n.E("kafka.other", "err", err)
	}
	k.Client = cl
	if err := cl.Ping(ctx); err != nil {
		cl.Close()
		return nil, k.explain(err, "")
	}
	return k, nil
}

// watch cancela o contexto quando o broker anuncia um endereço que daqui não se alcança.
func (k *kafkaConn) watch(ctx context.Context) (context.Context, func()) {
	ctx, cancel := context.WithCancelCause(ctx)
	k.mu.Lock()
	k.stop, k.fails = cancel, map[string]int{}
	k.mu.Unlock()
	return ctx, func() { cancel(nil) }
}

func (k *kafkaConn) explain(err error, topic string) error {
	var known *i18n.Error
	if errors.As(err, &known) {
		return finalErr{known}
	}
	if errors.Is(err, context.DeadlineExceeded) || errors.Is(err, context.Canceled) {
		k.mu.Lock()
		last := k.last
		k.mu.Unlock()
		if last == nil || errors.Is(last, context.DeadlineExceeded) || errors.Is(last, context.Canceled) {
			return err // sem pista melhor: quem chamou diz qual era o limite
		}
		return finalErr{explain(last)}
	}
	var ke *kerr.Error
	switch {
	case errors.Is(err, kerr.UnknownTopicOrPartition):
		return finalErr{i18n.E("kafka.no_topic", "topic", topic)}
	case errors.Is(err, kerr.SaslAuthenticationFailed):
		return i18n.E("kafka.login")
	case errors.Is(err, kerr.UnsupportedSaslMechanism):
		return i18n.E("kafka.mechanism")
	case errors.Is(err, kerr.TopicAuthorizationFailed):
		return i18n.E("kafka.forbidden", "topic", topic)
	case errors.As(err, &ke):
		return i18n.E("kafka.error", "message", strings.TrimSuffix(ke.Description, "."), "code", ke.Message)
	case errors.Is(err, io.EOF), errors.Is(err, io.ErrUnexpectedEOF), strings.Contains(err.Error(), "tls alert"),
		strings.Contains(err.Error(), "invalid large response size"), strings.Contains(err.Error(), "broker closed the connection"):
		return i18n.E("kafka.handshake")
	}
	e := explain(err)
	switch e.Code {
	case "net.closed":
		return i18n.E("kafka.handshake")
	case "net.other":
		return i18n.E("kafka.other", "err", err)
	}
	return e
}

// producer reaproveita a conexão entre passos, para o tempo medido ser o da publicação.
func (e *Engine) producer(ctx context.Context, key string, opts []kgo.Opt) (*kafkaConn, error) {
	e.dbMu.Lock()
	k := e.kafkas[key]
	e.dbMu.Unlock()
	if k != nil {
		return k, nil
	}
	k, err := kafkaDial(ctx, append(opts, kgo.AllowAutoTopicCreation()))
	if err != nil {
		return nil, err
	}
	e.dbMu.Lock()
	defer e.dbMu.Unlock()
	if other := e.kafkas[key]; other != nil { // outro cenário chegou primeiro
		k.Close()
		return other, nil
	}
	e.kafkas[key] = k
	return k, nil
}

func doKafka(ctx context.Context, c *callCtx, f *Object) (*Object, error) {
	produce, err := strField(f, "produce")
	if err != nil {
		return nil, err
	}
	consume, err := strField(f, "consume")
	if err != nil {
		return nil, err
	}
	_, isProduce := f.M["produce"]
	_, isConsume := f.M["consume"]
	if isProduce && isConsume {
		return nil, i18n.E("kafka.produce_or_consume")
	}
	verb, topic, wrong := "produce", produce, []string{"where", "count", "from"}
	if isConsume {
		verb, topic, wrong = "consume", consume, []string{"key", "value", "headers"}
	}
	for _, k := range wrong {
		if _, ok := f.M[k]; ok {
			e := i18n.E("kafka.wrong_field", "field", k, "verb", verb)
			if isConsume {
				e = e.WithHint(i18n.T("kafka.hint.where", "field", k))
			}
			return nil, e
		}
	}
	if topic == "" {
		return nil, i18n.E("kafka.empty_topic", "verb", verb)
	}
	key, opts, err := brokerOpts(f.M["brokers"])
	if err != nil {
		return nil, err
	}
	op := map[string]string{"produce": "send", "consume": "receive"}[verb]
	c.step.Attrs = map[string]any{"messaging.system": "kafka", "messaging.destination.name": topic, "messaging.operation.type": op}
	if isConsume {
		return kafkaConsume(ctx, c, f, topic, opts)
	}
	return kafkaProduce(ctx, c, f, topic, key, opts)
}

func kafkaProduce(ctx context.Context, c *callCtx, f *Object, topic, key string, opts []kgo.Opt) (*Object, error) {
	v, ok := f.M["value"]
	if !ok {
		return nil, i18n.E("kafka.no_value")
	}
	rec := &kgo.Record{Topic: topic}
	switch x := v.(type) {
	case nil: // apaga a chave em um tópico compactado
	case string:
		rec.Value = []byte(x)
	default:
		b, err := marshal(x)
		if err != nil {
			return nil, err
		}
		rec.Value = b
	}
	if k := f.M["key"]; k != nil {
		switch k.(type) {
		case *Object, []any:
			b, err := marshal(k)
			if err != nil {
				return nil, err
			}
			rec.Key = b
		default:
			rec.Key = []byte(Text(k))
		}
	}
	h, ok := f.M["headers"].(*Object)
	if f.M["headers"] != nil && !ok {
		return nil, badField("headers", f.M["headers"], "object", `headers: { "source": "test" }`)
	}
	if h != nil {
		for _, k := range sortedKeys(h.M) {
			rec.Headers = append(rec.Headers, kgo.RecordHeader{Key: k, Value: []byte(Text(h.M[k]))})
		}
	}
	if h == nil || h.M["traceparent"] == nil { // o trace do teste segue até quem consome
		rec.Headers = append(rec.Headers, kgo.RecordHeader{Key: "traceparent", Value: []byte(c.traceparent)})
	}
	c.step.Request = "produce " + topic
	if rec.Key != nil {
		c.step.Request += "\nkey: " + clip(string(rec.Key), 200)
	}
	if h != nil {
		c.step.Request += "\nheaders: " + clip(Repr(h), 1000)
	}
	c.step.Request += "\nvalue: " + clip(Repr(v), 4000)
	t0 := time.Now()
	k, err := c.x.eng.producer(ctx, key, opts)
	if err != nil {
		return nil, err
	}
	c.step.Phases = map[string]float64{"connect": ms(time.Since(t0))}
	pctx, stop := k.watch(ctx)
	defer stop()
	t1 := time.Now()
	if err := k.ProduceSync(pctx, rec).FirstErr(); err != nil {
		if cause := context.Cause(pctx); cause != nil {
			err = cause
		}
		return nil, k.explain(err, topic)
	}
	d := time.Since(t1)
	c.step.Phases["produce"] = ms(d)
	c.step.Response = "partition " + strconv.Itoa(int(rec.Partition)) + ", offset " + strconv.FormatInt(rec.Offset, 10)
	return NewObj("partition", int64(rec.Partition), "offset", rec.Offset, "time", d), nil
}

// Sem grupo de consumo: o teste só olha o tópico, não disputa mensagens com a aplicação nem move offsets.
func kafkaConsume(ctx context.Context, c *callCtx, f *Object, topic string, opts []kgo.Opt) (*Object, error) {
	count := int64(1)
	if v, ok := f.M["count"]; ok {
		n, isInt := v.(int64)
		if !isInt || n < 0 {
			return nil, badField("count", v, "int", "count: 2")
		}
		count = n
	}
	from, err := strField(f, "from")
	if err != nil {
		return nil, err
	}
	offset := kgo.NewOffset().AfterMilli(c.x.start.UnixMilli())
	switch from {
	case "", "scenario":
		from = "scenario"
	case "start":
		offset = kgo.NewOffset().AtStart()
	default:
		return nil, i18n.E("kafka.bad_from", "value", from)
	}
	where := f.M["where"]
	c.step.Request = "consume " + topic
	if where != nil {
		c.step.Request += "\nwhere: " + clip(Repr(where), 1000)
	}
	t0 := time.Now()
	k, err := kafkaDial(ctx, append(opts, kgo.ConsumeTopics(topic), kgo.ConsumeResetOffset(offset), kgo.FetchIsolationLevel(kgo.ReadCommitted()),
		kgo.FetchMaxWait(500*time.Millisecond), kgo.MetadataMinAge(250*time.Millisecond), kgo.MetadataMaxAge(5*time.Second)))
	if err != nil {
		return nil, err
	}
	defer k.Close()
	c.step.Phases = map[string]float64{"connect": ms(time.Since(t0))}
	pctx, stop := k.watch(ctx)
	defer stop()

	found := []any{}
	var recs []*kgo.Record
	read, closest, closestMM := 0, "", []Mismatch(nil)
	for (count == 0 || int64(len(recs)) < count) && pctx.Err() == nil {
		fs := k.PollFetches(pctx)
		var fatal error
		fs.EachError(func(_ string, _ int32, err error) {
			// Um tópico que ainda não existe pode ser criado pela aplicação; continua esperando.
			if pctx.Err() == nil && !errors.Is(err, kerr.UnknownTopicOrPartition) && !kerr.IsRetriable(err) {
				fatal = err
			}
		})
		if fatal != nil {
			return nil, k.explain(fatal, topic)
		}
		for it := fs.RecordIter(); !it.Done(); {
			r := it.Next()
			read++
			m := kafkaMessage(r)
			if where != nil {
				if mm, _ := Match(where, m, "", lang.Pos{}); len(mm) > 0 {
					if closestMM == nil || len(mm) <= len(closestMM) {
						closest, closestMM = clip(Repr(m), 400), mm
					}
					continue
				}
			}
			if count == 0 {
				c.step.Response = clip(Repr(m), 4000)
				return nil, finalErr{i18n.E("kafka.unexpected", "topic", topic, "message", clip(Repr(m), 400))}
			}
			if int64(len(recs)) < count {
				recs = append(recs, r)
			}
		}
	}
	// Entre partições não há ordem garantida; pela hora, o resultado é o mesmo em toda execução.
	sort.SliceStable(recs, func(i, j int) bool { return recs[i].Timestamp.Before(recs[j].Timestamp) })
	for _, r := range recs {
		found = append(found, kafkaMessage(r))
	}
	d := time.Since(t0)
	c.step.Response = clip(Repr(found), 4000)
	if int64(len(found)) < count {
		if cause := context.Cause(pctx); cause != nil && ctx.Err() == nil {
			return nil, k.explain(cause, topic)
		}
		if c.x.ctx.Err() != nil {
			return nil, ctx.Err()
		}
		return nil, finalErr{k.missing(c, topic, from, count, len(found), read, d, closest, closestMM)}
	}
	if count == 0 && k.topicMissing(c.x.ctx, topic) { // um nome errado faria o teste passar por engano
		return nil, finalErr{i18n.E("kafka.no_topic", "topic", topic)}
	}
	return NewObj("messages", found, "count", int64(len(found)), "time", d), nil
}

// missing diz por que as mensagens não chegaram: o tópico não existe, nada foi publicado, ou nada casou com where.
func (k *kafkaConn) missing(c *callCtx, topic, from string, count int64, found, read int, d time.Duration, closest string, mm []Mismatch) *i18n.Error {
	e := i18n.E("kafka.missing", "found", found, "count", count, "topic", topic, "limit", fmtDur(d.Round(100*time.Millisecond)))
	if read > found {
		e.Text += "\n" + i18n.T("kafka.closest", "read", read-found, "message", closest)
		for i, m := range mm {
			if i == 3 {
				break
			}
			e.Text += "\n" + i18n.T("kafka.differs", "path", m.Path, "want", m.Want, "got", m.Got)
		}
		return e.WithHint(i18n.T("kafka.hint.no_match"))
	}
	if k.topicMissing(c.x.ctx, topic) {
		return i18n.E("kafka.no_topic", "topic", topic)
	}
	if from == "scenario" {
		return e.WithHint(i18n.T("kafka.hint.from"))
	}
	return e
}

func (k *kafkaConn) topicMissing(ctx context.Context, topic string) bool {
	ctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	req := kmsg.NewPtrMetadataRequest()
	t := kmsg.NewMetadataRequestTopic()
	t.Topic = kmsg.StringPtr(topic)
	req.Topics = append(req.Topics, t)
	r, err := req.RequestWith(ctx, k.Client)
	return err == nil && len(r.Topics) == 1 && errors.Is(kerr.ErrorForCode(r.Topics[0].ErrorCode), kerr.UnknownTopicOrPartition)
}

func kafkaMessage(r *kgo.Record) *Object {
	h := NewObj()
	for _, x := range r.Headers {
		h.Set(x.Key, kafkaText(x.Value))
	}
	var v any = kafkaText(r.Value)
	if s, ok := v.(string); ok {
		if j, err := parseJSON([]byte(s)); err == nil {
			v = j
		}
	}
	return NewObj("key", kafkaText(r.Key), "value", v, "headers", h, "topic", r.Topic, "partition", int64(r.Partition), "offset", r.Offset,
		"time", r.Timestamp.UTC().Format(time.RFC3339Nano))
}

func kafkaText(b []byte) any {
	if b == nil {
		return nil
	}
	if !utf8.Valid(b) {
		return `\x` + hex.EncodeToString(b)
	}
	return string(b)
}
