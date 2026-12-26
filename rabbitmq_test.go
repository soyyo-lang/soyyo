package main

import (
	"bufio"
	"encoding/binary"
	"io"
	"net"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/soyyo-lang/soyyo/internal/engine"
)

// fakeRabbit fala AMQP 0-9-1 o bastante para os testes: filas, exchanges topic, devolução e confirmação.
type fakeRabbit struct {
	addr      string
	password  string
	vhost     string
	block     bool // avisa que está sem espaço e não confirma nada
	mu        sync.Mutex
	exchanges map[string][][2]string // exchange → (padrão, fila)
	queues    map[string]*rabbitQueue
}

type rabbitQueue struct {
	owner *rabbitClient // só para filas exclusivas
	msgs  []rabbitMsg
	to    *rabbitChan
	tag   string
}

type rabbitMsg struct {
	exchange, key string
	header, body  []byte
	again         bool
}

type rabbitClient struct {
	c     net.Conn
	chans map[uint16]*rabbitChan
}

type rabbitChan struct {
	cl      *rabbitClient
	id      uint16
	sent    uint64 // publicações recebidas
	tag     uint64
	unacked []rabbitPending
}

type rabbitPending struct {
	tag uint64
	q   *rabbitQueue
	m   rabbitMsg
}

func newFakeRabbit(t *testing.T, change ...func(*fakeRabbit)) *fakeRabbit {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	k := &fakeRabbit{addr: l.Addr().String(), password: "guest", vhost: "/", exchanges: map[string][][2]string{"orders": nil}, queues: map[string]*rabbitQueue{"jobs": {}}}
	for _, f := range change {
		f(k)
	}
	t.Cleanup(func() { l.Close() })
	go func() {
		for {
			c, err := l.Accept()
			if err != nil {
				return
			}
			go k.serve(&rabbitClient{c: c, chans: map[uint16]*rabbitChan{}})
		}
	}()
	return k
}

type amqpArgs struct{ b []byte }

func (a *amqpArgs) take(n int) []byte { v := a.b[:n]; a.b = a.b[n:]; return v }
func (a *amqpArgs) u8() byte          { return a.take(1)[0] }
func (a *amqpArgs) u16() uint16       { return binary.BigEndian.Uint16(a.take(2)) }
func (a *amqpArgs) long() []byte      { return a.take(int(binary.BigEndian.Uint32(a.take(4)))) }
func (a *amqpArgs) str() string       { return string(a.take(int(a.u8()))) }

func amqpMethod(class, method uint16, args ...any) []byte {
	b := binary.BigEndian.AppendUint16(binary.BigEndian.AppendUint16(nil, class), method)
	for _, a := range args {
		switch x := a.(type) {
		case string:
			b = append(append(b, byte(len(x))), x...)
		case []byte:
			b = append(binary.BigEndian.AppendUint32(b, uint32(len(x))), x...)
		case byte:
			b = append(b, x)
		case uint16:
			b = binary.BigEndian.AppendUint16(b, x)
		case uint32:
			b = binary.BigEndian.AppendUint32(b, x)
		case uint64:
			b = binary.BigEndian.AppendUint64(b, x)
		}
	}
	return b
}

func (cl *rabbitClient) frame(kind byte, ch uint16, p []byte) {
	b := binary.BigEndian.AppendUint32(binary.BigEndian.AppendUint16([]byte{kind}, ch), uint32(len(p)))
	cl.c.Write(append(append(b, p...), 0xCE))
}

func (ch *rabbitChan) content(method []byte, m rabbitMsg) {
	ch.cl.frame(1, ch.id, method)
	ch.cl.frame(2, ch.id, m.header)
	if len(m.body) > 0 {
		ch.cl.frame(3, ch.id, m.body)
	}
}

func topicMatch(pattern, key []string) bool {
	if len(pattern) == 0 {
		return len(key) == 0
	}
	if pattern[0] == "#" {
		return topicMatch(pattern[1:], key) || len(key) > 0 && topicMatch(pattern, key[1:])
	}
	return len(key) > 0 && (pattern[0] == "*" || pattern[0] == key[0]) && topicMatch(pattern[1:], key[1:])
}

func (k *fakeRabbit) route(m rabbitMsg) (o []*rabbitQueue) {
	if m.exchange == "" {
		if q := k.queues[m.key]; q != nil {
			o = append(o, q)
		}
		return
	}
	for _, b := range k.exchanges[m.exchange] {
		if q := k.queues[b[1]]; q != nil && !slices.Contains(o, q) && topicMatch(strings.Split(b[0], "."), strings.Split(m.key, ".")) {
			o = append(o, q)
		}
	}
	return
}

func (k *fakeRabbit) pump(q *rabbitQueue) {
	for q.to != nil && len(q.msgs) > 0 {
		m, ch := q.msgs[0], q.to
		q.msgs = q.msgs[1:]
		ch.tag++
		ch.unacked = append(ch.unacked, rabbitPending{ch.tag, q, m})
		again := byte(0)
		if m.again {
			again = 1
		}
		ch.content(amqpMethod(60, 60, q.tag, ch.tag, again, m.exchange, m.key), m)
	}
}

func (k *fakeRabbit) closeChan(ch *rabbitChan) {
	delete(ch.cl.chans, ch.id)
	for _, q := range k.queues {
		if q.to == ch {
			q.to = nil
		}
	}
	back := map[*rabbitQueue][]rabbitMsg{}
	for _, p := range ch.unacked {
		p.m.again = true
		back[p.q] = append(back[p.q], p.m)
	}
	for q, l := range back {
		q.msgs = append(l, q.msgs...)
		k.pump(q)
	}
}

func (k *fakeRabbit) serve(cl *rabbitClient) {
	defer func() {
		cl.c.Close()
		k.mu.Lock()
		defer k.mu.Unlock()
		for _, ch := range cl.chans {
			k.closeChan(ch)
		}
		for n, q := range k.queues {
			if q.owner == cl {
				delete(k.queues, n)
			}
		}
	}()
	r := bufio.NewReader(cl.c)
	if _, err := io.ReadFull(r, make([]byte, 8)); err != nil {
		return
	}
	cl.frame(1, 0, amqpMethod(10, 10, byte(0), byte(9), []byte{}, []byte("PLAIN"), []byte("en_US")))
	var pub *rabbitMsg // publicação à espera do cabeçalho e do corpo
	var size uint64
	for {
		h := make([]byte, 7)
		if _, err := io.ReadFull(r, h); err != nil {
			return
		}
		id := binary.BigEndian.Uint16(h[1:])
		p := make([]byte, binary.BigEndian.Uint32(h[3:])+1)
		if _, err := io.ReadFull(r, p); err != nil {
			return
		}
		a := &amqpArgs{p[:len(p)-1]}
		k.mu.Lock()
		ch := cl.chans[id]
		switch h[0] {
		case 1:
			if !k.method(cl, ch, id, a, &pub) {
				k.mu.Unlock()
				return
			}
		case 2:
			pub.header, size = slices.Clone(a.b), binary.BigEndian.Uint64(a.b[4:])
		case 3:
			pub.body = append(pub.body, a.b...)
		}
		if pub != nil && pub.header != nil && uint64(len(pub.body)) == size {
			k.publish(ch, *pub)
			pub = nil
		}
		k.mu.Unlock()
	}
}

func (k *fakeRabbit) publish(ch *rabbitChan, m rabbitMsg) {
	if _, ok := k.exchanges[m.exchange]; !ok && m.exchange != "" {
		ch.fail(404, "NOT_FOUND - no exchange '"+m.exchange+"' in vhost '/'")
		return
	}
	if k.block { // como o RabbitMQ: avisa na primeira publicação, e não a confirma
		ch.cl.frame(1, 0, amqpMethod(10, 60, "low on disk"))
		return
	}
	to := k.route(m)
	for _, q := range to {
		q.msgs = append(q.msgs, m)
		k.pump(q)
	}
	if len(to) == 0 {
		ch.content(amqpMethod(60, 50, uint16(312), "NO_ROUTE", m.exchange, m.key), m)
	}
	ch.sent++
	ch.cl.frame(1, ch.id, amqpMethod(60, 80, ch.sent, byte(0)))
}

func (ch *rabbitChan) fail(code uint16, text string) {
	ch.cl.frame(1, ch.id, amqpMethod(20, 40, code, text, uint16(0), uint16(0)))
}

func (k *fakeRabbit) method(cl *rabbitClient, ch *rabbitChan, id uint16, a *amqpArgs, pub **rabbitMsg) bool {
	reply := func(class, method uint16, args ...any) { cl.frame(1, id, amqpMethod(class, method, args...)) }
	switch class, m := a.u16(), a.u16(); [2]uint16{class, m} {
	case [2]uint16{10, 11}: // start-ok
		a.long()
		a.str()
		if !strings.HasSuffix(string(a.long()), "\x00"+k.password) {
			reply(10, 50, uint16(403), "ACCESS_REFUSED - Login was refused using authentication mechanism PLAIN.", uint16(0), uint16(0))
			return false
		}
		reply(10, 30, uint16(0), uint32(131072), uint16(0))
	case [2]uint16{10, 40}: // open
		if v := a.str(); v != k.vhost {
			reply(10, 50, uint16(530), "NOT_ALLOWED - vhost "+v+" not found", uint16(10), uint16(40))
			return false
		}
		reply(10, 41, "")
	case [2]uint16{10, 50}:
		reply(10, 51)
		return false
	case [2]uint16{20, 10}:
		cl.chans[id] = &rabbitChan{cl: cl, id: id}
		reply(20, 11, []byte{})
	case [2]uint16{20, 40}:
		k.closeChan(ch)
		reply(20, 41)
	case [2]uint16{20, 41}:
		k.closeChan(ch)
	case [2]uint16{85, 10}:
		reply(85, 11)
	case [2]uint16{50, 10}: // queue.declare
		a.u16()
		name := a.str()
		q := &rabbitQueue{}
		if a.u8()&4 != 0 {
			q.owner = cl
		}
		k.queues[name] = q
		reply(50, 11, name, uint32(0), uint32(0))
	case [2]uint16{50, 20}: // queue.bind
		a.u16()
		q, x, key := a.str(), a.str(), a.str()
		if _, ok := k.exchanges[x]; !ok {
			ch.fail(404, "NOT_FOUND - no exchange '"+x+"' in vhost '/'")
			break
		}
		k.exchanges[x] = append(k.exchanges[x], [2]string{key, q})
		reply(50, 21)
	case [2]uint16{60, 20}: // consume
		a.u16()
		name, tag := a.str(), a.str()
		q := k.queues[name]
		if q == nil {
			ch.fail(404, "NOT_FOUND - no queue '"+name+"' in vhost '/'")
			break
		}
		if q.owner != nil && q.owner != cl {
			ch.fail(405, "RESOURCE_LOCKED - cannot obtain exclusive access to locked queue")
			break
		}
		q.to, q.tag = ch, tag
		reply(60, 21, tag)
		k.pump(q)
	case [2]uint16{60, 40}: // publish
		a.u16()
		*pub = &rabbitMsg{exchange: a.str(), key: a.str()}
	case [2]uint16{60, 80}: // ack
		tag := binary.BigEndian.Uint64(a.take(8))
		ch.unacked = slices.DeleteFunc(ch.unacked, func(p rabbitPending) bool { return p.tag == tag })
	}
	return true
}

func TestRabbitMQ(t *testing.T) {
	k := newFakeRabbit(t)
	r := exec1(t, `let u = "amqp://guest:guest@`+k.addr+`"
scenario "listens, then receives" {
  let id = uuid()
  let events = rabbitmq { url: u, listen: "orders", key: "order.*" }
  let all = rabbitmq { url: u, listen: "orders" }
  let two = rabbitmq { url: u, listen: "orders", key: ["order.paid", "stock.#"] }
  rabbitmq { url: u, publish: "orders", key: "order.created", value: { id: id, status: "new" } }
  rabbitmq {
    url: u
    publish: "orders"
    key: "order.paid"
    value: { id: id, status: "paid" }
    headers: { source: "test", n: 2, tags: ["a"] }
    properties: { correlation_id: "c1", expiration: 60s, priority: 3 }
  }
  rabbitmq { url: u, publish: "orders", key: "stock.low.now", value: "text" }
  rabbitmq "only the one that matches" {
    url: u
    consume: events.queue
    where: { value.status: "paid" }
    timeout: 5s
    expect {
      count: 1
      messages: [{
        key: "order.paid"
        exchange: "orders"
        redelivered: false
        value: { id: id, status: "paid" }
        headers: { source: "test", n: 2, tags: ["a"], traceparent: =~'^00-' }
        properties: { content_type: "application/json", correlation_id: "c1", expiration: "60000", priority: 3 }
      }]
    }
  }
  rabbitmq "the other one went back" { url: u, consume: events.queue, timeout: 5s, expect { messages: [{ key: "order.created", redelivered: true }] } }
  rabbitmq "and nothing is left" { url: u, consume: events.queue, count: 0, timeout: 200ms, expect { messages: [] } }
  rabbitmq { url: u, consume: all.queue, count: 3, timeout: 5s, expect { messages: [{ key: "order.created" }, { key: "order.paid" }, { key: "stock.low.now", value: "text", properties: { content_type: "text/plain" } }] } }
  rabbitmq { url: u, consume: two.queue, count: 2, timeout: 5s, expect { messages: [{ key: "order.paid" }, { key: "stock.low.now" }] } }
}
scenario "straight to a queue" {
  rabbitmq { url: u, send: "jobs", value: null }
  rabbitmq { url: u, send: "jobs", value: [1] }
  rabbitmq { url: u, consume: "jobs", count: 2, timeout: 5s, expect { messages: [{ value: null, exchange: "", key: "jobs" }, { value: [1] }] } }
}
`, engine.Options{Parallel: 1})
	if r.Status != engine.Passed {
		t.Fatal(dump(r))
	}
	time.Sleep(100 * time.Millisecond)
	k.mu.Lock()
	defer k.mu.Unlock()
	if len(k.queues) != 1 {
		t.Error("as filas de listen têm de sumir no fim do cenário:", len(k.queues)-1)
	}
	if n := len(k.queues["jobs"].msgs); n != 0 {
		t.Error("o que casou sai da fila:", n)
	}
}

// Uma fila criada no before da suite serve aos cenários, e um consume que falha não perde a mensagem de ninguém.
func TestRabbitMQSuiteQueueAndFailedConsume(t *testing.T) {
	k := newFakeRabbit(t)
	r := exec1(t, `let u = "amqp://guest:guest@`+k.addr+`"
before { let events = rabbitmq { url: u, listen: "orders" } }
scenario "a" {
  rabbitmq { url: u, publish: "orders", key: "x", value: 1 }
  rabbitmq { url: u, consume: events.queue, timeout: 5s }
}
scenario "b" {
  rabbitmq { url: u, send: "jobs", value: 1 }
  rabbitmq { url: u, consume: "jobs", count: 2, timeout: 200ms }
}`, engine.Options{Parallel: 1})
	if r.Totals.Passed != 1 || !strings.Contains(dump(r), "1 of 2 messages arrived in `jobs` within 200ms") {
		t.Fatal(dump(r))
	}
	time.Sleep(100 * time.Millisecond)
	k.mu.Lock()
	defer k.mu.Unlock()
	if n := len(k.queues["jobs"].msgs); n != 1 {
		t.Error("a mensagem tinha de voltar para a fila:", n)
	}
}

func TestRabbitMQErrors(t *testing.T) {
	full := newFakeRabbit(t, func(k *fakeRabbit) { k.block = true })
	k := newFakeRabbit(t)
	other := fakeOther(t)
	u := `url: "amqp://guest:guest@` + k.addr + `", `
	for _, c := range []struct{ step, code, text string }{
		{`publish: "x", value: 1`, "rabbitmq.no_url", ""},
		{`url: "http://h", publish: "x", value: 1`, "rabbitmq.bad_url", ""},
		{`url: "amqp://u:segredo%zz@h", publish: "x", value: 1`, "rabbitmq.bad_url", ""},
		{`url: "amqp://h?heartbeat=x", publish: "x", value: 1`, "rabbitmq.bad_option", "heartbeat"},
		{u + `publish: "x", consume: "y", value: 1`, "rabbitmq.one_verb", "`publish` or `consume`"},
		{u + `publish: "", value: 1`, "rabbitmq.empty_name", ""},
		{u + `publish: "orders"`, "rabbitmq.no_value", ""},
		{u + `publish: "orders", value: 1, count: 2`, "rabbitmq.wrong_field", "key, value, headers, properties"},
		{u + `consume: "jobs", key: "a"`, "rabbitmq.wrong_field", "where: { key: ... }"},
		{u + `send: "jobs", key: "a", value: 1`, "rabbitmq.wrong_field", "`key`"},
		{u + `send: "jobs", value: 1, properties: { corelation_id: "1" }`, "rabbitmq.unknown_property", "correlation_id"},
		{u + `publish: "nope", value: 1`, "rabbitmq.no_exchange", "nope"},
		{u + `listen: "nope"`, "rabbitmq.no_exchange", "nope"},
		{u + `consume: "nope", count: 0, timeout: 5s`, "rabbitmq.no_queue", "nope"},
		{u + `send: "nope", value: 1`, "rabbitmq.no_queue", "nope"},
		{u + `publish: "orders", key: "a.b", value: 1`, "rabbitmq.unrouted", "`a.b`"},
		{`url: "amqp://guest:errada@` + k.addr + `", listen: "orders"`, "rabbitmq.login", ""},
		{`url: "amqp://guest:guest@` + k.addr + `/loja", listen: "orders"`, "rabbitmq.vhost", "`loja`"},
		{`url: "amqp://guest:guest@` + other + `", listen: "orders"`, "rabbitmq.handshake", ""},
		{`url: "amqp://127.0.0.1:1", listen: "orders"`, "net.refused", "127.0.0.1:1"},
		{`url: "amqp://nowhere.invalid", listen: "orders"`, "net.dns", "nowhere.invalid"},
		{`url: "amqp://` + full.addr + `", send: "jobs", value: 1, timeout: 300ms`, "rabbitmq.blocked", "low on disk"},
	} {
		t.Run(c.code, func(t *testing.T) {
			t0 := time.Now()
			s := dump(exec1(t, "scenario \"x\" {\n  rabbitmq { "+c.step+" }\n}", engine.Options{}))
			if !strings.Contains(s, `"`+c.code+`"`) || !strings.Contains(s, c.text) || strings.Contains(s, "segredo") {
				t.Errorf("queria %s com %q\n%s", c.code, c.text, s)
			}
			if d := time.Since(t0); d > 3*time.Second {
				t.Errorf("demorou %s para avisar", d)
			}
		})
	}

	head := `let u = "amqp://guest:guest@` + k.addr + "\"\n" // um arquivo por caso: a ordem entre cenários não é garantida
	for _, c := range [][2]string{
		{`scenario "no match" {
  rabbitmq { url: u, send: "jobs", value: { status: "new" } }
  rabbitmq { url: u, consume: "jobs", where: { value.status: "paid" }, timeout: 200ms }
}`, `value.status: expected \"paid\", got \"new\"`},
		{`scenario "unexpected" { rabbitmq { url: u, consume: "jobs", count: 0, timeout: 5s } }`, "rabbitmq.unexpected"},
		{`scenario "nothing published" {
  let e = rabbitmq { url: u, listen: "orders" }
  rabbitmq { url: u, consume: e.queue, timeout: 200ms }
}`, "listen only receives what is published after it"},
	} {
		if s := dump(exec1(t, head+c[0], engine.Options{})); !strings.Contains(s, c[1]) {
			t.Errorf("faltou %q\n%s", c[1], s)
		}
	}
}

// fakeOther aceita a conexão e responde como um servidor HTTP.
func fakeOther(t *testing.T) string {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { l.Close() })
	go func() {
		for {
			c, err := l.Accept()
			if err != nil {
				return
			}
			io.WriteString(c, "HTTP/1.1 400 Bad Request\r\nConnection: close\r\n\r\n")
			c.Close()
		}
	}()
	return l.Addr().String()
}
