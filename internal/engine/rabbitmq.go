package engine

import (
	"context"
	"errors"
	"io"
	"net"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/soyyo-lang/soyyo/internal/i18n"
	"github.com/soyyo-lang/soyyo/internal/lang"

	amqp "github.com/rabbitmq/amqp091-go"
)

// rabbitConn é a conexão de um cenário com um servidor. Cada cenário tem a sua porque a fila de listen é exclusiva:
// só a conexão que a criou pode ler, e o RabbitMQ a apaga quando a conexão fecha.
type rabbitConn struct {
	*amqp.Connection
	mu      sync.Mutex
	blocked string // motivo de o servidor não aceitar publicações, como disco cheio
}

// rabbitListening é uma fila criada por listen: de quem é, e o que dizer dela em vez do nome aleatório.
type rabbitListening struct {
	conn *rabbitConn
	from string
}

func rabbitURL(f *Object) (string, error) {
	s, err := strField(f, "url")
	if err != nil {
		return "", err
	}
	if s == "" {
		return "", i18n.E("rabbitmq.no_url")
	}
	u, err := url.Parse(s)
	if err != nil || u.Scheme != "amqp" && u.Scheme != "amqps" || strings.Contains(s, " ") {
		return "", i18n.E("rabbitmq.bad_url") // url.Error traria a senha
	}
	if _, err := amqp.ParseURI(s); err != nil {
		return "", i18n.E("rabbitmq.bad_option", "err", err)
	}
	return s, nil
}

func rabbitDial(ctx context.Context, raw string) (*rabbitConn, error) {
	props := amqp.NewConnectionProperties()
	props.SetClientConnectionName("soyyo")
	var stop func() bool
	c, err := amqp.DialConfig(raw, amqp.Config{Properties: props, Dial: func(network, addr string) (net.Conn, error) {
		c, err := (&net.Dialer{}).DialContext(ctx, network, addr)
		if err != nil {
			return nil, err
		}
		stop = context.AfterFunc(ctx, func() { c.Close() }) // o aperto de mão não olha o contexto
		return c, nil
	}})
	if stop != nil {
		stop()
	}
	if ctx.Err() != nil {
		if err == nil {
			c.Close()
		}
		return nil, ctx.Err()
	}
	if err != nil {
		return nil, rabbitDialError(raw, err)
	}
	k := &rabbitConn{Connection: c}
	blocks := c.NotifyBlocked(make(chan amqp.Blocking, 4))
	go func() {
		for b := range blocks {
			k.mu.Lock()
			if k.blocked = ""; b.Active {
				k.blocked = b.Reason
			}
			k.mu.Unlock()
		}
	}()
	return k, nil
}

func rabbitDialError(raw string, err error) error {
	var ae *amqp.Error
	if errors.As(err, &ae) {
		vhost := ""
		if u, e := amqp.ParseURI(raw); e == nil {
			vhost = u.Vhost
		}
		switch {
		case errors.Is(err, amqp.ErrVhost), ae.Code == amqp.NotAllowed, strings.Contains(ae.Reason, "vhost"):
			return i18n.E("rabbitmq.vhost", "vhost", vhost)
		case ae.Code == amqp.AccessRefused:
			return i18n.E("rabbitmq.login")
		case errors.Is(err, amqp.ErrClosed), ae.Code == amqp.FrameError, // ErrClosed: fechou antes de a biblioteca ler o motivo
			ae.Code == amqp.SyntaxError, ae.Code == amqp.UnexpectedFrame:
			return i18n.E("rabbitmq.handshake")
		}
		return i18n.E("rabbitmq.error", "message", ae.Reason, "code", ae.Code)
	}
	if errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) {
		return i18n.E("rabbitmq.handshake")
	}
	if e := explain(err); e.Code != "net.closed" {
		return e
	}
	return i18n.E("rabbitmq.handshake")
}

func (e *Engine) rabbit(ctx context.Context, owner, raw string) (*rabbitConn, error) {
	key := owner + " " + raw
	e.dbMu.Lock()
	k := e.rabbits[key]
	e.dbMu.Unlock()
	if k != nil && !k.IsClosed() {
		return k, nil
	}
	k, err := rabbitDial(ctx, raw)
	if err != nil {
		return nil, err
	}
	e.dbMu.Lock()
	defer e.dbMu.Unlock()
	if other := e.rabbits[key]; other != nil && !other.IsClosed() { // outro passo em paralelo chegou primeiro
		go k.Close()
		return other, nil
	}
	e.rabbits[key] = k
	return k, nil
}

// closeRabbits fecha as conexões do cenário, e com elas as filas de listen. Vem depois dos after.
func (e *Engine) closeRabbits(owner string) {
	e.dbMu.Lock()
	var l []*rabbitConn
	for k, c := range e.rabbits {
		if strings.HasPrefix(k, owner+" ") {
			l = append(l, c)
			delete(e.rabbits, k)
			for q, o := range e.listens {
				if o.conn == c {
					delete(e.listens, q)
				}
			}
		}
	}
	e.dbMu.Unlock()
	for _, c := range l {
		c.CloseDeadline(time.Now().Add(time.Second))
	}
}

// await espera por uma operação que não conhece contextos. Se o prazo acabar, ela termina quando a conexão fechar.
func await[T any](ctx context.Context, f func() (T, error)) (T, error) {
	type result struct {
		v   T
		err error
	}
	ch := make(chan result, 1)
	go func() {
		v, err := f()
		ch <- result{v, err}
	}()
	select {
	case r := <-ch:
		return r.v, r.err
	case <-ctx.Done():
		var zero T
		return zero, ctx.Err()
	}
}

var rabbitFields = map[string][]string{
	"publish": {"key", "value", "headers", "properties"}, "send": {"value", "headers", "properties"},
	"listen": {"key"}, "consume": {"where", "count"},
}

func doRabbit(ctx context.Context, c *callCtx, f *Object) (*Object, error) {
	verb := ""
	for _, v := range []string{"publish", "send", "listen", "consume"} {
		if _, ok := f.M[v]; !ok {
			continue
		}
		if verb != "" {
			return nil, i18n.E("rabbitmq.one_verb", "a", verb, "b", v)
		}
		verb = v
	}
	name, err := strField(f, verb)
	if err != nil {
		return nil, err
	}
	if name == "" {
		return nil, i18n.E("rabbitmq.empty_name", "verb", verb)
	}
	for _, k := range f.Keys {
		if k != "url" && k != verb && !slices.Contains(rabbitFields[verb], k) {
			e := i18n.E("rabbitmq.wrong_field", "field", k, "verb", verb, "fields", strings.Join(rabbitFields[verb], ", "))
			if verb == "consume" {
				e = e.WithHint(i18n.T("messages.hint.where", "field", k))
			}
			return nil, e
		}
	}
	raw, err := rabbitURL(f)
	if err != nil {
		return nil, err
	}
	op := map[string]string{"publish": "send", "send": "send", "listen": "create", "consume": "receive"}[verb]
	c.step.Attrs = map[string]any{"messaging.system": "rabbitmq", "messaging.destination.name": name, "messaging.operation.type": op}
	c.step.Request = verb + " " + name
	switch verb {
	case "listen":
		return rabbitListen(ctx, c, f, raw, name)
	case "consume":
		return rabbitConsume(ctx, c, f, raw, name)
	}
	return rabbitPublish(ctx, c, f, raw, verb, name)
}

// open conecta e abre um canal só para o passo: um erro do servidor derruba o canal, e não pode atingir os outros.
func rabbitOpen(ctx context.Context, c *callCtx, raw string, k *rabbitConn) (*rabbitConn, *amqp.Channel, error) {
	t0 := time.Now()
	var err error
	if k == nil {
		if k, err = c.x.eng.rabbit(ctx, c.x.traceID, raw); err != nil {
			return nil, nil, err
		}
	}
	ch, err := await(ctx, k.Channel)
	c.step.Phases = map[string]float64{"connect": ms(time.Since(t0))}
	if err != nil {
		return nil, nil, rabbitError(ctx, err, "", "")
	}
	return k, ch, nil
}

func rabbitError(ctx context.Context, err error, missing, name string) error {
	if ctx.Err() != nil {
		return ctx.Err()
	}
	var ae *amqp.Error
	if !errors.As(err, &ae) {
		return err
	}
	switch {
	case errors.Is(err, amqp.ErrClosed), ae.Code == amqp.ConnectionForced:
		return i18n.E("net.closed")
	case ae.Code == amqp.NotFound && missing != "":
		return i18n.E(missing, "name", name)
	case ae.Code == amqp.AccessRefused:
		return i18n.E("rabbitmq.forbidden", "name", name)
	case ae.Code == amqp.ResourceLocked:
		return i18n.E("rabbitmq.locked", "name", name)
	}
	return i18n.E("rabbitmq.error", "message", ae.Reason, "code", ae.Code)
}

func rabbitListen(ctx context.Context, c *callCtx, f *Object, raw, exchange string) (*Object, error) {
	keys := []string{"#"}
	switch x := f.M["key"].(type) {
	case nil:
	case []any:
		keys = nil
		for _, k := range x {
			keys = append(keys, Text(k))
		}
	default:
		keys = []string{Text(x)}
	}
	c.step.Request += "\nkey: " + strings.Join(keys, ", ")
	k, ch, err := rabbitOpen(ctx, c, raw, nil)
	if err != nil {
		return nil, err
	}
	defer func() { go ch.Close() }()
	t0 := time.Now()
	queue := "soyyo." + randomString(12)
	// Exclusiva, e não auto-delete: esta sumiria depois do primeiro consume.
	if _, err := await(ctx, func() (amqp.Queue, error) { return ch.QueueDeclare(queue, false, false, true, false, nil) }); err != nil {
		return nil, rabbitError(ctx, err, "", queue)
	}
	for _, key := range keys {
		if _, err := await(ctx, func() (bool, error) { return true, ch.QueueBind(queue, key, exchange, false, nil) }); err != nil {
			return nil, rabbitError(ctx, err, "rabbitmq.no_exchange", exchange)
		}
	}
	e := c.x.eng
	e.dbMu.Lock()
	e.listens[queue] = rabbitListening{k, exchange + " (" + strings.Join(keys, ", ") + ")"}
	e.dbMu.Unlock()
	c.step.Response = "queue " + queue
	return NewObj("queue", queue, "time", time.Since(t0)), nil
}

var rabbitProps = []string{"content_type", "correlation_id", "reply_to", "message_id", "type", "app_id", "expiration", "priority"}

func rabbitPublish(ctx context.Context, c *callCtx, f *Object, raw, verb, name string) (*Object, error) {
	v, ok := f.M["value"]
	if !ok {
		return nil, i18n.E("rabbitmq.no_value")
	}
	body, isJSON, err := payload(v)
	if err != nil {
		return nil, err
	}
	msg := amqp.Publishing{Body: body, DeliveryMode: amqp.Persistent, Headers: amqp.Table{"traceparent": c.traceparent}}
	if isJSON {
		msg.ContentType = "application/json"
	} else if len(body) > 0 {
		msg.ContentType = "text/plain"
	}
	h, ok := f.M["headers"].(*Object)
	if f.M["headers"] != nil && !ok {
		return nil, badField("headers", f.M["headers"], "object", `headers: { "source": "test" }`)
	}
	if h != nil {
		for _, k := range h.Keys {
			msg.Headers[k] = toAMQP(h.M[k]) // com o tipo: exchanges do tipo headers comparam números com números
		}
		c.step.Request += "\nheaders: " + clip(Repr(h), 1000)
	}
	if err := setRabbitProps(&msg, f.M["properties"]); err != nil {
		return nil, err
	}
	exchange, key := name, ""
	if verb == "send" { // a exchange sem nome entrega na fila com o nome da chave
		exchange, key = "", name
	} else if k := f.M["key"]; k != nil {
		key = Text(k)
		c.step.Request += "\nkey: " + key
	}
	c.step.Request += "\nvalue: " + clip(Repr(v), 4000)
	k, ch, err := rabbitOpen(ctx, c, raw, nil)
	if err != nil {
		return nil, err
	}
	defer func() { go ch.Close() }()
	t0 := time.Now()
	closed := ch.NotifyClose(make(chan *amqp.Error, 1))
	returned := ch.NotifyReturn(make(chan amqp.Return, 1))
	if _, err := await(ctx, func() (bool, error) { return true, ch.Confirm(false) }); err != nil {
		return nil, rabbitError(ctx, err, "", name)
	}
	dc, err := await(ctx, func() (*amqp.DeferredConfirmation, error) {
		return ch.PublishWithDeferredConfirm(exchange, key, true, false, msg)
	})
	if err != nil {
		return nil, rabbitError(ctx, err, "rabbitmq.no_exchange", name)
	}
	fail := func(e *amqp.Error) error {
		if e == nil {
			return i18n.E("net.closed")
		}
		return rabbitError(ctx, e, "rabbitmq.no_exchange", name)
	}
	select {
	case <-ctx.Done():
		k.mu.Lock()
		reason := k.blocked
		k.mu.Unlock()
		if reason != "" {
			return nil, finalErr{i18n.E("rabbitmq.blocked", "reason", reason)}
		}
		return nil, ctx.Err()
	case e := <-closed:
		return nil, fail(e)
	case <-dc.Done():
	}
	if !dc.Acked() {
		select { // o canal que cai recusa o que estava pendente; o motivo vem junto
		case e := <-closed:
			return nil, fail(e)
		case <-time.After(100 * time.Millisecond):
			return nil, i18n.E("rabbitmq.refused", "name", name)
		}
	}
	select { // a devolução chega sempre antes da confirmação
	case <-returned:
		if verb == "send" {
			return nil, i18n.E("rabbitmq.no_queue", "name", name)
		}
		return nil, i18n.E("rabbitmq.unrouted", "name", name, "key", key)
	default:
	}
	d := time.Since(t0)
	c.step.Phases["publish"] = ms(d)
	c.step.Response = "confirmed"
	return NewObj("time", d), nil
}

func rabbitConsume(ctx context.Context, c *callCtx, f *Object, raw, queue string) (*Object, error) {
	p, err := newPicker(f)
	if err != nil {
		return nil, err
	}
	c.step.Request += p.request()
	e := c.x.eng
	e.dbMu.Lock()
	temp, listening := e.listens[queue] // a fila de listen só abre pela conexão que a criou, que pode ser a do before
	e.dbMu.Unlock()
	name := queue
	if listening {
		name = temp.from
	}
	t0 := time.Now()
	_, ch, err := rabbitOpen(ctx, c, raw, temp.conn)
	if err != nil {
		return nil, err
	}
	// Fechar o canal devolve à fila tudo o que não foi confirmado.
	closeNow := func() { await(ctx, func() (bool, error) { return true, ch.Close() }) }
	defer closeNow()
	closed := ch.NotifyClose(make(chan *amqp.Error, 1))
	in, err := await(ctx, func() (<-chan amqp.Delivery, error) { return ch.Consume(queue, "", false, false, false, false, nil) })
	if err != nil {
		return nil, rabbitError(ctx, err, "rabbitmq.no_queue", queue)
	}
	found := []any{}
	var keep []amqp.Delivery
	for done := false; !done && (p.count == 0 || int64(len(found)) < p.count); {
		select {
		case <-ctx.Done():
			done = true
		case d, ok := <-in:
			if !ok {
				select {
				case err := <-closed:
					if err != nil {
						return nil, rabbitError(ctx, err, "rabbitmq.no_queue", queue)
					}
					return nil, i18n.E("net.closed")
				case <-time.After(50 * time.Millisecond):
					return nil, i18n.E("rabbitmq.queue_gone", "name", queue)
				}
			}
			m := rabbitMessage(d)
			if !p.match(m) {
				continue
			}
			if p.count == 0 {
				c.step.Response = clip(Repr(m), 4000)
				return nil, finalErr{i18n.E("rabbitmq.unexpected", "name", name, "message", clip(Repr(m), 400))}
			}
			found, keep = append(found, m), append(keep, d)
		}
	}
	d := time.Since(t0)
	c.step.Response = clip(Repr(found), 4000)
	if int64(len(found)) < p.count {
		if c.x.ctx.Err() != nil {
			return nil, ctx.Err()
		}
		miss, explained := p.explain(i18n.E("rabbitmq.missing", "found", len(found), "count", p.count, "name", name, "limit", fmtDur(d.Round(100*time.Millisecond))))
		if !explained && listening {
			miss = miss.WithHint(i18n.T("rabbitmq.hint.listen"))
		}
		return nil, finalErr{miss}
	}
	// Só tira da fila o que o teste usou, e só se o passo deu certo.
	for _, d := range keep {
		if err := d.Ack(false); err != nil {
			return nil, rabbitError(ctx, err, "", queue)
		}
	}
	return NewObj("messages", found, "count", int64(len(found)), "time", d), nil
}

func rabbitMessage(d amqp.Delivery) *Object {
	props := NewObj()
	for k, v := range map[string]string{"content_type": d.ContentType, "correlation_id": d.CorrelationId, "reply_to": d.ReplyTo, "message_id": d.MessageId,
		"type": d.Type, "app_id": d.AppId, "expiration": d.Expiration} {
		if v != "" {
			props.M[k] = v
		}
	}
	if d.Priority > 0 {
		props.M["priority"] = int64(d.Priority)
	}
	if !d.Timestamp.IsZero() {
		props.M["time"] = d.Timestamp.UTC().Format(time.RFC3339Nano)
	}
	props.Keys = sortedKeys(props.M)
	body := d.Body
	if len(body) == 0 {
		body = nil
	}
	return NewObj("key", d.RoutingKey, "value", messageValue(body), "headers", fromAMQP(d.Headers), "properties", props,
		"exchange", d.Exchange, "redelivered", d.Redelivered)
}

func setRabbitProps(m *amqp.Publishing, v any) error {
	if v == nil {
		return nil
	}
	o, ok := v.(*Object)
	if !ok {
		return badField("properties", v, "object", `properties: { correlation_id: "1" }`)
	}
	text := map[string]*string{"content_type": &m.ContentType, "correlation_id": &m.CorrelationId, "reply_to": &m.ReplyTo, "message_id": &m.MessageId,
		"type": &m.Type, "app_id": &m.AppId, "expiration": &m.Expiration}
	for _, k := range o.Keys {
		x := o.M[k]
		if k == "priority" {
			n, ok := x.(int64)
			if !ok || n < 0 || n > 255 {
				return badField("properties.priority", x, "int", "priority: 5")
			}
			m.Priority = uint8(n)
			continue
		}
		p := text[k]
		if p == nil {
			e := i18n.E("rabbitmq.unknown_property", "name", k, "names", strings.Join(rabbitProps, ", "))
			if n := lang.Nearest(k, rabbitProps); n != "" {
				e = e.WithHint(i18n.T("did_you_mean", "name", n))
			}
			return e
		}
		if d, ok := x.(time.Duration); ok && k == "expiration" { // o RabbitMQ espera milissegundos em texto
			*p = strconv.FormatInt(d.Milliseconds(), 10)
			continue
		}
		*p = Text(x)
	}
	return nil
}

func toAMQP(v any) any {
	switch x := v.(type) {
	case nil, bool, int64, float64, string:
		return x
	case []any:
		o := make([]any, len(x))
		for i, e := range x {
			o[i] = toAMQP(e)
		}
		return o
	case *Object:
		t := amqp.Table{}
		for k, e := range x.M {
			t[k] = toAMQP(e)
		}
		return t
	}
	return Text(v)
}

func fromAMQP(v any) any {
	switch x := v.(type) {
	case amqp.Table:
		o := NewObj()
		for _, k := range sortedKeys(x) {
			o.Set(k, fromAMQP(x[k]))
		}
		return o
	case []any:
		o := make([]any, len(x))
		for i, e := range x {
			o[i] = fromAMQP(e)
		}
		return o
	case []byte:
		return messageText(x)
	case int8:
		return int64(x)
	case uint8:
		return int64(x)
	case int16:
		return int64(x)
	case uint16:
		return int64(x)
	case int32:
		return int64(x)
	case uint32:
		return int64(x)
	case int:
		return int64(x)
	case float32:
		return float64(x)
	case time.Time:
		return x.UTC().Format(time.RFC3339Nano)
	case nil, bool, int64, float64, string:
		return x
	}
	return Text(v)
}
