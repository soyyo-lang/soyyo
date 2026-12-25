package main

import (
	"encoding/binary"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"strings"
	"sync"
	"testing"
	"time"

	"soyyo/internal/engine"

	"github.com/twmb/franz-go/pkg/kbin"
	"github.com/twmb/franz-go/pkg/kerr"
	"github.com/twmb/franz-go/pkg/kmsg"
)

// fakeKafka fala o protocolo de verdade, com uma partição por tópico, guardando os lotes como chegaram.
type fakeKafka struct {
	addr, announced string
	create          bool // cria o tópico quando o cliente pede
	password        string
	mu              sync.Mutex
	topics          map[string]*fakeTopic
}

type fakeTopic struct {
	next    int64
	batches []fakeBatch
}

type fakeBatch struct {
	base, last, maxTime int64
	raw                 []byte
}

func newFakeKafka(t *testing.T, change ...func(*fakeKafka)) *fakeKafka {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	k := &fakeKafka{addr: l.Addr().String(), announced: l.Addr().String(), create: true, topics: map[string]*fakeTopic{}}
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
			go k.serve(c)
		}
	}()
	return k
}

func (k *fakeKafka) serve(c net.Conn) {
	defer c.Close()
	logged := k.password == ""
	for {
		h := make([]byte, 4)
		if _, err := io.ReadFull(c, h); err != nil {
			return
		}
		b := make([]byte, binary.BigEndian.Uint32(h))
		if _, err := io.ReadFull(c, b); err != nil {
			return
		}
		r := kbin.Reader{Src: b}
		key, ver, corr := r.Int16(), r.Int16(), r.Int32()
		r.NullableString()
		req := kmsg.RequestForKey(key)
		req.SetVersion(ver)
		if req.IsFlexible() {
			kmsg.SkipTags(&r)
		}
		if err := req.ReadFrom(r.Src); err != nil {
			return
		}
		if !logged && key != 17 && key != 18 && key != 36 {
			return // como o Kafka: sem login, fecha a conexão
		}
		resp := k.answer(req, &logged)
		out := binary.BigEndian.AppendUint32(nil, uint32(corr))
		if resp.IsFlexible() && key != 18 {
			out = append(out, 0)
		}
		out = resp.AppendTo(out)
		if _, err := c.Write(append(binary.BigEndian.AppendUint32(nil, uint32(len(out))), out...)); err != nil {
			return
		}
	}
}

func (k *fakeKafka) answer(req kmsg.Request, logged *bool) kmsg.Response {
	k.mu.Lock()
	defer k.mu.Unlock()
	unknown, resp := kerr.UnknownTopicOrPartition.Code, req.ResponseKind()
	switch q := req.(type) {
	case *kmsg.ApiVersionsRequest:
		a := resp.(*kmsg.ApiVersionsResponse)
		for key, top := range map[int16]int16{0: 7, 1: 11, 2: 5, 3: 8, 17: 1, 18: 3, 22: 1, 36: 1} {
			a.ApiKeys = append(a.ApiKeys, kmsg.ApiVersionsResponseApiKey{ApiKey: key, MaxVersion: top})
		}
	case *kmsg.SASLHandshakeRequest:
		a := resp.(*kmsg.SASLHandshakeResponse)
		a.SupportedMechanisms = []string{"PLAIN"}
		if q.Mechanism != "PLAIN" {
			a.ErrorCode = kerr.UnsupportedSaslMechanism.Code
		}
	case *kmsg.SASLAuthenticateRequest:
		if *logged = string(q.SASLAuthBytes) == "\x00ana\x00"+k.password; !*logged {
			resp.(*kmsg.SASLAuthenticateResponse).ErrorCode = kerr.SaslAuthenticationFailed.Code
		}
	case *kmsg.MetadataRequest:
		a := resp.(*kmsg.MetadataResponse)
		host, port, _ := net.SplitHostPort(k.announced)
		b := kmsg.NewMetadataResponseBroker()
		b.NodeID, b.Host = 1, host
		fmt.Sscan(port, &b.Port)
		a.Brokers, a.ControllerID = append(a.Brokers, b), 1
		for _, x := range q.Topics {
			t := kmsg.NewMetadataResponseTopic()
			t.Topic = x.Topic
			if k.topics[*x.Topic] == nil && k.create && q.AllowAutoTopicCreation {
				k.topics[*x.Topic] = &fakeTopic{}
			}
			if k.topics[*x.Topic] == nil {
				t.ErrorCode = unknown
			} else {
				p := kmsg.NewMetadataResponseTopicPartition()
				p.Leader, p.Replicas, p.ISR = 1, []int32{1}, []int32{1}
				t.Partitions = append(t.Partitions, p)
			}
			a.Topics = append(a.Topics, t)
		}
	case *kmsg.InitProducerIDRequest:
		resp.(*kmsg.InitProducerIDResponse).ProducerID = 7
	case *kmsg.ProduceRequest:
		for _, x := range q.Topics {
			t, top := kmsg.NewProduceResponseTopic(), k.topics[x.Topic]
			t.Topic = x.Topic
			for _, in := range x.Partitions {
				var b kmsg.RecordBatch
				p := kmsg.NewProduceResponseTopicPartition()
				if top == nil || b.ReadFrom(in.Records) != nil {
					p.ErrorCode = unknown
				} else {
					p.BaseOffset = top.next
					raw := append([]byte{}, in.Records...)
					binary.BigEndian.PutUint64(raw, uint64(top.next)) // o crc não cobre o offset
					top.next += int64(b.NumRecords)
					top.batches = append(top.batches, fakeBatch{p.BaseOffset, top.next - 1, b.MaxTimestamp, raw})
				}
				t.Partitions = append(t.Partitions, p)
			}
			resp.(*kmsg.ProduceResponse).Topics = append(resp.(*kmsg.ProduceResponse).Topics, t)
		}
	case *kmsg.ListOffsetsRequest:
		for _, x := range q.Topics {
			t, top := kmsg.NewListOffsetsResponseTopic(), k.topics[x.Topic]
			t.Topic = x.Topic
			for _, in := range x.Partitions {
				p := kmsg.NewListOffsetsResponseTopicPartition()
				p.Timestamp = -1
				switch {
				case top == nil:
					p.ErrorCode = unknown
				case in.Timestamp == -2:
					p.Offset = 0
				case in.Timestamp == -1:
					p.Offset = top.next
				default:
					p.Offset = -1
					for _, b := range top.batches {
						if b.maxTime >= in.Timestamp {
							p.Offset, p.Timestamp = b.base, b.maxTime
							break
						}
					}
				}
				t.Partitions = append(t.Partitions, p)
			}
			resp.(*kmsg.ListOffsetsResponse).Topics = append(resp.(*kmsg.ListOffsetsResponse).Topics, t)
		}
	case *kmsg.FetchRequest:
		a, size := resp.(*kmsg.FetchResponse), 0
		for _, x := range q.Topics {
			t, top := kmsg.NewFetchResponseTopic(), k.topics[x.Topic]
			t.Topic = x.Topic
			for _, in := range x.Partitions {
				p := kmsg.NewFetchResponseTopicPartition()
				if top == nil {
					p.ErrorCode = unknown
				} else {
					p.HighWatermark, p.LastStableOffset = top.next, top.next
					for _, b := range top.batches {
						if b.last >= in.FetchOffset {
							p.RecordBatches = append(p.RecordBatches, b.raw...)
						}
					}
				}
				size += len(p.RecordBatches)
				t.Partitions = append(t.Partitions, p)
			}
			a.Topics = append(a.Topics, t)
		}
		if size == 0 {
			k.mu.Unlock()
			time.Sleep(20 * time.Millisecond)
			k.mu.Lock()
		}
	}
	return resp
}

func (k *fakeKafka) run(t *testing.T, body string) *engine.Result {
	return exec1(t, `let b = "`+k.addr+"\"\n"+body, engine.Options{Parallel: 4})
}

func TestKafka(t *testing.T) {
	k := newFakeKafka(t)
	r := k.run(t, `
before {
  kafka { brokers: b, produce: "orders", key: "old", value: "before the scenarios" }
  sleep { for: 5ms }
}

scenario "publishes and reads back" {
  let id = uuid()
  let p = kafka "publish" {
    brokers: [b]
    produce: "orders"
    key: id
    value: { id: id, total: 12.5 }
    headers: { source: "test" }
    expect { partition: 0, offset: >=1 }
  }
  let r = kafka "arrives" {
    brokers: "kafka://${b}"
    consume: "orders"
    where: { key: id }
    timeout: 5s
    expect { count: 1, messages: [{ value: { id: id, total: 12.5 }, headers: { source: "test", traceparent: =~'^00-' }, offset: p.offset, topic: "orders", time: datetime }] }
  }
}
scenario "text, empty and binary values" {
  let t = "t_${random_string(8)}"
  kafka { brokers: b, produce: t, key: 7, value: "plain" }
  kafka { brokers: b, produce: t, value: null }
  kafka { brokers: b, produce: t, value: [1, 2] }
  kafka { brokers: b, consume: t, count: 3, timeout: 5s, expect { messages: [{ key: "7", value: "plain" }, { key: null, value: null }, { value: [1, 2] }] } }
}
scenario "older messages need from" {
  kafka { brokers: b, consume: "orders", from: "start", where: { key: "old" }, timeout: 5s, expect { count: 1 } }
  kafka "not seen by default" { brokers: b, consume: "orders", where: { key: "old" }, count: 0, timeout: 300ms, expect { messages: [] } }
}
scenario "waits for a topic that does not exist yet" {
  let t = "late_${random_string(8)}"
  parallel {
    kafka { brokers: b, consume: t, timeout: 8s, expect { messages: [{ value: 1 }] } }
    kafka { brokers: b, produce: t, value: 1 }
  }
}
`)
	if r.Status != engine.Passed || r.Totals.Passed != 4 {
		t.Fatal(dump(r))
	}
}

func TestKafkaErrors(t *testing.T) {
	locked := newFakeKafka(t, func(k *fakeKafka) { k.password = "certa" })
	lost := newFakeKafka(t, func(k *fakeKafka) { k.announced = "kafka.invalid:9092" })
	strict := newFakeKafka(t, func(k *fakeKafka) { k.create = false })
	for _, c := range []struct{ step, code, text string }{
		{`produce: "x", value: 1, brokers: ""`, "kafka.no_brokers", ""},
		{`produce: "x", value: 1`, "kafka.no_brokers", ""},
		{`produce: "x", value: 1, brokers: "amqp://h"`, "kafka.bad_scheme", "amqp://"},
		{`produce: "x", value: 1, brokers: "h:porta"`, "kafka.bad_brokers", ""},
		{`produce: "x", value: 1, brokers: "kafka://h?ssl=true"`, "kafka.unknown_option", "ssl"},
		{`produce: "x", value: 1, brokers: "kafka://u:p@h?sasl=gssapi"`, "kafka.bad_option", "gssapi"},
		{`produce: "x", value: 1, brokers: "kafka://h?sasl=plain"`, "kafka.no_user", ""},
		{`produce: "x", consume: "x", brokers: b`, "kafka.produce_or_consume", ""},
		{`produce: "x", brokers: b`, "kafka.no_value", ""},
		{`produce: "", value: 1, brokers: b`, "kafka.empty_topic", ""},
		{`produce: "x", value: 1, count: 1, brokers: b`, "kafka.wrong_field", "`count`"},
		{`consume: "x", key: "a", brokers: b`, "kafka.wrong_field", "where: { key: ... }"},
		{`consume: "x", from: "begin", brokers: b`, "kafka.bad_from", "begin"},
		{`consume: "x", count: -1, brokers: b`, "field.type", ""},
		{`produce: "x", value: { a: int }, brokers: b`, "", "int"},
		{`produce: "x", value: 1, brokers: "127.0.0.1:1"`, "net.refused", "127.0.0.1:1"},
		{`consume: "x", brokers: "nowhere.invalid"`, "net.dns", "nowhere.invalid"},
		{`produce: "x", value: 1, brokers: "` + locked.addr + `"`, "kafka.handshake", ""},
		{`produce: "x", value: 1, brokers: "kafka://ana:errada@` + locked.addr + `"`, "kafka.login", ""},
		{`produce: "x", value: 1, brokers: "kafka://ana:certa@` + locked.addr + `?sasl=scram-sha-256"`, "kafka.mechanism", ""},
		{`produce: "x", value: 1, brokers: "kafka://ana:certa@` + locked.addr + `"`, "", ""},
		{`produce: "x", value: 1, timeout: 9s, brokers: "` + lost.addr + `"`, "kafka.advertised", "kafka.invalid:9092"},
		{`consume: "x", timeout: 9s, brokers: "` + lost.addr + `"`, "kafka.advertised", "kafka.invalid:9092"},
		{`produce: "nope", value: 1, timeout: 9s, brokers: "` + strict.addr + `"`, "kafka.no_topic", "nope"},
		{`consume: "nope", timeout: 300ms, brokers: "` + strict.addr + `"`, "kafka.no_topic", "nope"},
		{`consume: "nope", timeout: 300ms, count: 0, brokers: "` + strict.addr + `"`, "kafka.no_topic", "nope"},
		{`consume: "seen", timeout: 500ms, count: 2, brokers: b`, "kafka.missing", "1 of 2 messages arrived in `seen` within 500ms"},
		{`consume: "seen", timeout: 500ms, where: { value.status: "paid", key: "k" }, brokers: b`, "kafka.missing", `value.status: expected "paid", got "new"`},
		{`consume: "seen", timeout: 500ms, count: 0, brokers: b`, "kafka.unexpected", `status: "new"`},
	} {
		t.Run(c.step, func(t *testing.T) {
			t.Parallel()
			k := newFakeKafka(t) // um por caso: todos usam o mesmo tópico ao mesmo tempo
			t0 := time.Now()
			r := k.run(t, "scenario \"x\" {\n  kafka { brokers: b, produce: \"seen\", key: \"k\", value: { status: \"new\" } }\n  kafka { "+c.step+" }\n}")
			s := dump(r)
			if c.code == "" && c.text == "" {
				if r.Status != engine.Passed {
					t.Fatal(s)
				}
				return
			}
			if r.Status == engine.Passed || c.code != "" && !strings.Contains(s, `"`+c.code+`"`) || !strings.Contains(strings.ReplaceAll(s, `\"`, `"`), c.text) {
				t.Errorf("queria %s com %q\n%s", c.code, c.text, s)
			}
			if d := time.Since(t0); d > 7*time.Second {
				t.Errorf("demorou %s para avisar", d)
			}
		})
	}
}

func dump(r any) string {
	b, _ := json.MarshalIndent(r, "", " ")
	return string(b)
}
