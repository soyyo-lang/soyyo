package main

import (
	"encoding/binary"
	"io"
	"net"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/soyyo-lang/soyyo/internal/engine"

	"go.mongodb.org/mongo-driver/v2/bson"
)

// fakeMongo fala o protocolo de verdade e guarda documentos na memória. O filtro só entende igualdade.
type fakeMongo struct {
	addr  string
	login bool   // pede usuário e senha, e recusa todos
	hosts string // anuncia um replica set com este endereço
	mu    sync.Mutex
	colls map[string][]bson.D
	seen  []bson.D // comandos recebidos, menos os de conexão
}

func newFakeMongo(t *testing.T, change ...func(*fakeMongo)) *fakeMongo {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	k := &fakeMongo{addr: l.Addr().String(), colls: map[string][]bson.D{}}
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

func (k *fakeMongo) serve(c net.Conn) {
	defer c.Close()
	le := binary.LittleEndian
	for {
		h := make([]byte, 16)
		if _, err := io.ReadFull(c, h); err != nil {
			return
		}
		b := make([]byte, le.Uint32(h)-16)
		if _, err := io.ReadFull(c, b); err != nil {
			return
		}
		var cmd bson.D
		var out []byte
		switch op := le.Uint32(h[12:]); op {
		case 2004: // OP_QUERY: só o primeiro contato
			b = b[4:]
			b = b[strings.IndexByte(string(b), 0)+1+8:]
			bson.Unmarshal(b[:le.Uint32(b)], &cmd)
			r, _ := bson.Marshal(k.answer(cmd))
			out = append(make([]byte, 20), r...)
			le.PutUint32(out[16:], 1)
			le.PutUint32(h[12:], 1)
		case 2013: // OP_MSG
			for b = b[4:]; len(b) > 0; {
				kind := b[0]
				b = b[1:]
				n := int(le.Uint32(b))
				if kind == 0 {
					var d bson.D
					bson.Unmarshal(b[:n], &d)
					cmd = append(cmd, d...)
				} else { // documentos de insert, update e delete vêm em uma seção à parte
					s := b[4:n]
					i := strings.IndexByte(string(s), 0)
					name, list := string(s[:i]), bson.A{}
					for s = s[i+1:]; len(s) > 0; s = s[le.Uint32(s):] {
						var d bson.D
						bson.Unmarshal(s[:le.Uint32(s)], &d)
						list = append(list, d)
					}
					cmd = append(cmd, bson.E{Key: name, Value: list})
				}
				b = b[n:]
			}
			r, _ := bson.Marshal(k.answer(cmd))
			out = append(make([]byte, 5), r...)
		default:
			return
		}
		m := make([]byte, 16, 16+len(out))
		le.PutUint32(m, uint32(16+len(out)))
		copy(m[8:], h[4:8])
		copy(m[12:], h[12:16])
		if _, err := c.Write(append(m, out...)); err != nil {
			return
		}
	}
}

func field(d bson.D, k string) any {
	for _, e := range d {
		if e.Key == k {
			return e.Value
		}
	}
	return nil
}

func (k *fakeMongo) match(d, filter bson.D) bool {
	for _, e := range filter {
		var v any = d
		for _, p := range strings.Split(e.Key, ".") {
			x, _ := v.(bson.D)
			v = field(x, p)
		}
		if !reflect.DeepEqual(v, e.Value) {
			return false
		}
	}
	return true
}

func (k *fakeMongo) answer(cmd bson.D) any {
	k.mu.Lock()
	defer k.mu.Unlock()
	fail := func(code int32, name, msg string) bson.D {
		return bson.D{{Key: "ok", Value: 0.0}, {Key: "code", Value: code}, {Key: "codeName", Value: name}, {Key: "errmsg", Value: msg}}
	}
	ok := func(kv ...bson.E) bson.D { return append(kv, bson.E{Key: "ok", Value: 1.0}) }
	name := cmd[0].Key
	switch name {
	case "hello", "isMaster", "ismaster":
		r := ok(bson.E{Key: "isWritablePrimary", Value: true}, bson.E{Key: "ismaster", Value: true}, bson.E{Key: "helloOk", Value: true},
			bson.E{Key: "maxBsonObjectSize", Value: int32(16 << 20)}, bson.E{Key: "maxMessageSizeBytes", Value: int32(48000000)},
			bson.E{Key: "maxWriteBatchSize", Value: int32(100000)}, bson.E{Key: "minWireVersion", Value: int32(0)}, bson.E{Key: "maxWireVersion", Value: int32(25)})
		if k.hosts != "" {
			r = append(r, bson.E{Key: "setName", Value: "rs0"}, bson.E{Key: "hosts", Value: bson.A{k.hosts}}, bson.E{Key: "me", Value: k.hosts})
		}
		return r
	case "endSessions":
		return ok()
	case "saslStart", "saslContinue":
		return fail(18, "AuthenticationFailed", "Authentication failed.")
	}
	if k.login {
		return fail(13, "Unauthorized", "command "+name+" requires authentication")
	}
	k.seen = append(k.seen, cmd)
	coll, _ := cmd[0].Value.(string)
	switch name {
	case "ping":
		return ok()
	case "insert":
		docs := field(cmd, "documents").(bson.A)
		for i, x := range docs {
			d := x.(bson.D)
			for _, old := range k.colls[coll] {
				if field(old, "number") != nil && field(old, "number") == field(d, "number") {
					return ok(bson.E{Key: "n", Value: int32(i)}, bson.E{Key: "writeErrors", Value: bson.A{bson.D{{Key: "index", Value: int32(i)}, {Key: "code", Value: int32(11000)},
						{Key: "errmsg", Value: "E11000 duplicate key error collection: shop." + coll}}}})
				}
			}
			k.colls[coll] = append(k.colls[coll], d)
		}
		return ok(bson.E{Key: "n", Value: int32(len(docs))})
	case "find":
		out := bson.A{}
		filter, _ := field(cmd, "filter").(bson.D)
		for _, d := range k.colls[coll] {
			if k.match(d, filter) {
				out = append(out, d)
			}
		}
		if n, _ := field(cmd, "limit").(int64); n > 0 && len(out) > int(n) {
			out = out[:n]
		}
		return ok(bson.E{Key: "cursor", Value: bson.D{{Key: "id", Value: int64(0)}, {Key: "ns", Value: "shop." + coll}, {Key: "firstBatch", Value: out}}})
	case "aggregate":
		return ok(bson.E{Key: "cursor", Value: bson.D{{Key: "id", Value: int64(0)}, {Key: "ns", Value: "shop." + coll}, {Key: "firstBatch", Value: bson.A{bson.D{{Key: "_id", Value: nil}, {Key: "n", Value: int32(len(k.colls[coll]))}}}}}})
	case "update":
		u := field(cmd, "updates").(bson.A)[0].(bson.D)
		n := int32(0)
		for i, d := range k.colls[coll] {
			if !k.match(d, field(u, "q").(bson.D)) {
				continue
			}
			n++
			set, _ := field(field(u, "u").(bson.D), "$set").(bson.D)
			for _, e := range set {
				for j := range d {
					if d[j].Key == e.Key {
						k.colls[coll][i][j].Value = e.Value
					}
				}
			}
		}
		return ok(bson.E{Key: "n", Value: n}, bson.E{Key: "nModified", Value: int32(0)})
	case "delete":
		var keep []bson.D
		q := field(field(cmd, "deletes").(bson.A)[0].(bson.D), "q").(bson.D)
		for _, d := range k.colls[coll] {
			if !k.match(d, q) {
				keep = append(keep, d)
			}
		}
		n := len(k.colls[coll]) - len(keep)
		k.colls[coll] = keep
		return ok(bson.E{Key: "n", Value: int32(n)})
	}
	return fail(59, "CommandNotFound", "no such command: '"+name+"'")
}

func TestMongo(t *testing.T) {
	k := newFakeMongo(t)
	r := exec1(t, `let db = "mongodb://`+k.addr+`/shop"
scenario "writes, reads, changes and deletes" {
  let r = mongo "insert" {
    url: db
    insert: "orders"
    docs: [
      { number: 7, status: "new", price: { "$numberDecimal": "12.50" }, at: { "$date": "2026-01-31T10:20:30Z" }, ref: { "$oid": "665f00000000000000000001" }, data: { color: "blue", size: 1 }, tags: ["a", null] },
      { number: 8, status: "new" },
    ]
    expect { affected: 2, ids: [=~'^[0-9a-f]{24}$', string] }
  }
  mongo "find" {
    url: db
    find: "orders"
    filter: { number: 7 }
    sort: { number: -1 }
    limit: 5
    fields: ["number"]
    expect {
      count: 1
      docs: [{ _id: r.ids[0], number: 7, price: 12.5, at: "2026-01-31T10:20:30Z", ref: "665f00000000000000000001", data: { color: "blue", size: 1 }, tags: ["a", null] }]
    }
  }
  mongo "by id" { url: db, find: "orders", filter: { _id: { "$oid": r.ids[1] } }, expect { docs: [{ number: 8 }] } }
  mongo "inner field" { url: db, find: "orders", filter: { "data.color": "blue" }, expect { count: 1 } }
  mongo "update" { url: db, update: "orders", filter: { number: 7 }, set: { status: "paid" }, expect { affected: 1 } }
  mongo { url: db, find: "orders", filter: { status: "paid" }, expect { docs: [{ number: 7 }] } }
  mongo "operator" { url: db, update: "orders", filter: {}, change: { "$inc": { number: 1 } }, expect { affected: 2 } }
  mongo "aggregate" { url: db, aggregate: "orders", pipeline: [{ "$group": { _id: null, n: { "$sum": 1 } } }], expect { docs: [{ n: 2 }] } }
  mongo "command" { url: db, command: { ping: 1 }, expect { result: { ok: 1 } } }
  mongo "one" { url: db, insert: "orders", docs: { number: 9 }, expect { affected: 1 } }
  mongo "delete" { url: db, delete: "orders", filter: { number: 7 }, expect { affected: 1 } }
  mongo "delete all" { url: db, delete: "orders", filter: {}, expect { affected: 2 } }
  mongo "nothing left" { url: db, find: "orders", expect { docs: [] } }
}`, engine.Options{Parallel: 1})
	if r.Status != engine.Passed {
		t.Fatal(dump(r))
	}
	k.mu.Lock()
	defer k.mu.Unlock()
	d := field(k.seen[0], "documents").(bson.A)[0].(bson.D)
	if _, ok := field(d, "at").(bson.DateTime); !ok {
		t.Errorf("$date tinha de chegar como data: %T", field(d, "at"))
	}
	if _, ok := field(d, "ref").(bson.ObjectID); !ok {
		t.Errorf("$oid tinha de chegar como id: %T", field(d, "ref"))
	}
	f := k.seen[1]
	if !reflect.DeepEqual(field(f, "sort"), bson.D{{Key: "number", Value: int64(-1)}}) || !reflect.DeepEqual(field(f, "projection"), bson.D{{Key: "number", Value: int32(1)}}) || field(f, "limit") != int64(5) {
		t.Error("sort, fields e limit não chegaram:", f)
	}
}

func TestMongoErrors(t *testing.T) {
	k := newFakeMongo(t)
	locked := newFakeMongo(t, func(k *fakeMongo) { k.login = true })
	lost := newFakeMongo(t, func(k *fakeMongo) { k.hosts = "mongo.invalid:27017" })
	other := fakeOther(t)
	u := `url: "mongodb://` + k.addr + `/shop", `
	for _, c := range []struct{ step, code, text string }{
		{`find: "x"`, "mongo.no_url", ""},
		{`url: "http://h/x", find: "x"`, "mongo.bad_url", ""},
		{`url: "mongodb://u:segredo%zz@h/x", find: "x"`, "mongo.bad_url", ""},
		{`url: "mongodb://h", find: "x"`, "mongo.no_database", ""},
		{`url: "mongodb://h/x?connectTimeoutMS=abc", find: "x"`, "mongo.bad_option", "connectTimeoutMS"},
		{u + `find: "x", insert: "y"`, "mongo.one_verb", "`find` or `insert`"},
		{u + `find: ""`, "mongo.empty_name", ""},
		{u + `find: "x", docs: []`, "mongo.wrong_field", "filter, sort, limit, fields"},
		{u + `command: { ping: 1 }, filter: {}`, "mongo.command_field", "`filter`"},
		{u + `command: {}`, "mongo.empty_command", ""},
		{u + `command: { pingg: 1 }`, "mongo.error", "no such command"},
		{u + `delete: "x"`, "mongo.no_filter", "`delete`"},
		{u + `update: "x", set: { a: 1 }`, "mongo.no_filter", "`update`"},
		{u + `update: "x", filter: {}`, "mongo.set_or_change", ""},
		{u + `update: "x", filter: {}, change: { status: "a" }`, "mongo.change_operator", "`status`"},
		{u + `insert: "x", docs: []`, "mongo.no_docs", ""},
		{u + `insert: "x", docs: [{ a: { "$oid": "123" } }]`, "mongo.bad_type", "$oid"},
		{u + `insert: "x", docs: [{ a: int }]`, "value.shape_as_data", ""},
		{u + `insert: "x", docs: [{ number: 1 }, { number: 1 }]`, "mongo.error", "uuid()"},
		{u + `find: "x", filter: { _id: "665f00000000000000000001" }, expect { count: 1 }`, "", `write { "$oid": id }`},
		{u + `find: "x", filter: { "$or": [{ at: "2026-01-31T10:20:30Z" }] }, expect { count: 1 }`, "", `write { "$date": date }`},
		{u + `find: "x", filter: { data.color: "blue" }, expect { docs: [{ a: 1 }] }`, "", `use quotes: "data.color"`},
		{u + `delete: "x", filter: { _id: "665f00000000000000000001" }`, "mongo.text_id", "`_id`"},
		{`url: "mongodb://` + locked.addr + `/shop", find: "x"`, "mongo.needs_login", ""},
		{`url: "mongodb://ana:segredo@` + locked.addr + `/shop", find: "x"`, "mongo.login", ""},
		{`url: "mongodb://` + lost.addr + `/shop?replicaSet=rs0", find: "x"`, "mongo.advertised", "mongo.invalid:27017"},
		{`url: "mongodb://127.0.0.1:1/shop", find: "x"`, "net.refused", "127.0.0.1:1"},
		{`url: "mongodb://nowhere.invalid/shop", find: "x"`, "net.dns", "nowhere.invalid"},
		{`url: "mongodb://` + other + `/shop", find: "x"`, "mongo.handshake", ""},
	} {
		t.Run(c.code, func(t *testing.T) {
			t0 := time.Now()
			r := exec1(t, "scenario \"x\" {\n  mongo { "+c.step+" }\n}", engine.Options{})
			s := strings.ReplaceAll(dump(r), `\"`, `"`)
			if r.Status == engine.Passed || c.code != "" && !strings.Contains(s, `"`+c.code+`"`) || !strings.Contains(s, c.text) || strings.Contains(s, "segredo") {
				t.Errorf("%s: queria %s com %q\n%s", c.step, c.code, c.text, s)
			}
			if d := time.Since(t0); d > 3*time.Second {
				t.Errorf("%s: demorou %s para avisar", c.step, d)
			}
		})
	}
	// Um filtro com texto que não casa e um expect de vazio é um teste legítimo.
	if r := exec1(t, `scenario "x" { mongo { `+u+`find: "x", filter: { _id: "665f00000000000000000001" }, expect { count: 0 } } }`, engine.Options{}); r.Status != engine.Passed {
		t.Error(dump(r))
	}
}

// Com eventually, um servidor que ainda está subindo é encontrado assim que responde.
func TestMongoWaitsForServer(t *testing.T) {
	l, _ := net.Listen("tcp", "127.0.0.1:0")
	addr := l.Addr().String()
	l.Close()
	time.AfterFunc(700*time.Millisecond, func() {
		if l, err := net.Listen("tcp", addr); err == nil {
			k := &fakeMongo{colls: map[string][]bson.D{}}
			for {
				c, err := l.Accept()
				if err != nil {
					return
				}
				go k.serve(c)
			}
		}
	})
	r := exec1(t, `scenario "x" { mongo { url: "mongodb://`+addr+`/shop", command: { ping: 1 }, eventually: 10s } }`, engine.Options{})
	if r.Status != engine.Passed {
		t.Error(dump(r))
	}
}
