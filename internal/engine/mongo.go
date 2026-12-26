package engine

import (
	"context"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/soyyo-lang/soyyo/internal/i18n"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/event"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"go.mongodb.org/mongo-driver/v2/mongo/options"
)

// mongoConn é um cliente e o que se sabe dos servidores dele. O driver tenta até o prazo e só então conta o motivo;
// aqui, quando todos os servidores falham, os passos que esperam recebem a causa na hora.
type mongoConn struct {
	*mongo.Client
	mu      sync.Mutex
	seeds   []string
	servers []string
	failed  map[string]error
	waiting map[*context.CancelCauseFunc]bool
}

func (k *mongoConn) heartbeat(id string, err error) {
	addr, _, _ := strings.Cut(id, "[") // "host:27017[-3]"
	k.mu.Lock()
	defer k.mu.Unlock()
	if err == nil {
		delete(k.failed, addr)
		return
	}
	k.failed[addr] = err
	for _, s := range k.servers {
		if k.failed[s] == nil {
			return
		}
	}
	cause := mongoNetError(err)
	if !slices.Contains(k.seeds, addr) {
		cause = i18n.E("mongo.advertised", "address", addr, "err", cause.Text)
	}
	for stop := range k.waiting {
		(*stop)(cause)
	}
}

func (k *mongoConn) watch(ctx context.Context) (context.Context, func()) {
	ctx, cancel := context.WithCancelCause(ctx)
	k.mu.Lock()
	k.waiting[&cancel] = true
	k.mu.Unlock()
	return ctx, func() {
		k.mu.Lock()
		delete(k.waiting, &cancel)
		k.mu.Unlock()
		cancel(nil)
	}
}

func mongoNetError(err error) *i18n.Error {
	e := explain(err)
	switch {
	case e.Code == "net.other" || e.Code == "net.closed" || errors.Is(err, io.EOF):
		return i18n.E("mongo.handshake")
	}
	return e
}

// mongoURL confere a url e devolve o banco, que é obrigatório: sem ele o driver usaria "test" sem avisar.
func mongoURL(raw string) (db string, seeds []string, err error) {
	scheme, rest, ok := strings.Cut(raw, "://")
	if !ok || scheme != "mongodb" && scheme != "mongodb+srv" {
		return "", nil, i18n.E("mongo.bad_url")
	}
	rest, _, _ = strings.Cut(rest, "?")
	if i := strings.LastIndex(rest, "@"); i >= 0 {
		rest = rest[i+1:]
	}
	hosts, db, _ := strings.Cut(rest, "/")
	if db, err = url.PathUnescape(db); err != nil || hosts == "" {
		return "", nil, i18n.E("mongo.bad_url")
	}
	if db == "" {
		return "", nil, i18n.E("mongo.no_database")
	}
	for _, h := range strings.Split(hosts, ",") {
		if _, _, err := net.SplitHostPort(h); err != nil {
			h = net.JoinHostPort(strings.Trim(h, "[]"), "27017")
		}
		seeds = append(seeds, strings.ToLower(h))
	}
	return db, seeds, nil
}

func (e *Engine) mongo(raw string) (*mongoConn, string, error) {
	db, seeds, err := mongoURL(raw)
	if err != nil {
		return nil, "", err
	}
	e.dbMu.Lock()
	defer e.dbMu.Unlock()
	if k := e.mongos[raw]; k != nil {
		return k, db, nil
	}
	k := &mongoConn{seeds: seeds, failed: map[string]error{}, waiting: map[*context.CancelCauseFunc]bool{}}
	o := options.Client().SetAppName("soyyo").SetServerSelectionTimeout(24 * time.Hour) // quem manda é o timeout do passo
	o.SetServerMonitor(&event.ServerMonitor{
		TopologyDescriptionChanged: func(ev *event.TopologyDescriptionChangedEvent) {
			k.mu.Lock()
			defer k.mu.Unlock()
			k.servers = nil
			for _, s := range ev.NewDescription.Servers {
				k.servers = append(k.servers, s.Addr.String())
			}
		},
		ServerHeartbeatSucceeded: func(ev *event.ServerHeartbeatSucceededEvent) { k.heartbeat(ev.ConnectionID, nil) },
		ServerHeartbeatFailed:    func(ev *event.ServerHeartbeatFailedEvent) { k.heartbeat(ev.ConnectionID, ev.Failure) },
	})
	o.ApplyURI(raw)
	if err := o.Validate(); err != nil {
		if u, e := url.Parse(raw); e != nil || u.User != nil { // a mensagem do driver poderia citar a senha
			return nil, "", i18n.E("mongo.bad_url")
		}
		return nil, "", i18n.E("mongo.bad_option", "err", err)
	}
	if k.Client, err = mongo.Connect(o); err != nil {
		return nil, "", mongoNetError(err)
	}
	e.mongos[raw] = k
	return k, db, nil
}

var mongoVerbs = []string{"find", "insert", "update", "delete", "aggregate", "command"}

var mongoFields = map[string][]string{
	"find": {"filter", "sort", "limit", "fields"}, "insert": {"docs"}, "update": {"filter", "set", "change"},
	"delete": {"filter"}, "aggregate": {"pipeline"}, "command": nil,
}

func doMongo(ctx context.Context, c *callCtx, f *Object) (*Object, error) {
	verb := ""
	for _, v := range mongoVerbs {
		if _, ok := f.M[v]; !ok {
			continue
		}
		if verb != "" {
			return nil, i18n.E("mongo.one_verb", "a", verb, "b", v)
		}
		verb = v
	}
	for _, k := range f.Keys {
		if k == "url" || k == verb || slices.Contains(mongoFields[verb], k) {
			continue
		}
		if verb == "command" {
			return nil, i18n.E("mongo.command_field", "field", k)
		}
		return nil, i18n.E("mongo.wrong_field", "field", k, "verb", verb, "fields", strings.Join(mongoFields[verb], ", "))
	}
	raw, err := strField(f, "url")
	if err != nil {
		return nil, err
	}
	if raw == "" {
		return nil, i18n.E("mongo.no_url")
	}
	coll := ""
	if verb != "command" {
		if coll, err = strField(f, verb); err != nil {
			return nil, err
		}
		if coll == "" {
			return nil, i18n.E("mongo.empty_name", "verb", verb)
		}
	}
	op, err := mongoOp(verb, f)
	if err != nil {
		return nil, err
	}
	c.step.Attrs = map[string]any{"db.system.name": "mongodb", "db.operation.name": verb}
	if c.step.Request = verb; coll != "" {
		c.step.Attrs["db.collection.name"] = coll
		c.step.Request += " " + coll
	}
	for _, k := range f.Keys {
		if k != "url" && (k != verb || verb == "command") {
			c.step.Request += "\n" + k + ": " + clip(Repr(f.M[k]), 2000)
		}
	}
	k, db, err := c.x.eng.mongo(raw)
	if err != nil {
		return nil, err
	}
	octx, stop := k.watch(ctx)
	defer stop()
	t0 := time.Now()
	out, err := op(octx, k.Database(db), coll)
	d := time.Since(t0)
	if err != nil {
		if cause := context.Cause(octx); cause != nil && ctx.Err() == nil {
			err = cause
		}
		return nil, mongoError(ctx, err)
	}
	out.Set("time", d)
	c.step.Response = clip(Repr(out), 4000)
	n, isCount := out.M["count"].(int64)
	if a, ok := out.M["affected"].(int64); ok {
		n, isCount = a, true
	}
	if isCount && n == 0 && f.M["filter"] != nil {
		if e := mongoTrap(f.M["filter"], ""); e != nil {
			// Uma busca vazia pode ser o esperado; um delete de limpeza que não apagou nada, sem expect, passaria calado.
			if verb != "find" && !c.expects && e.Code != "mongo.whole_object" {
				return nil, e
			}
			c.hint = e.Hint
		}
	}
	return out, nil
}

type mongoFn func(ctx context.Context, db *mongo.Database, coll string) (*Object, error)

// mongoOp confere os campos e converte os valores antes de conectar.
func mongoOp(verb string, f *Object) (mongoFn, error) {
	doc := func(k, example string) (bson.D, error) {
		v, ok := f.M[k]
		if !ok {
			return bson.D{}, nil
		}
		o, ok := v.(*Object)
		if !ok {
			return nil, badField(k, v, "object", example)
		}
		return toBSOND(o)
	}
	_, hasFilter := f.M["filter"]
	filter, err := doc("filter", `filter: { status: "paid" }`)
	if err != nil {
		return nil, err
	}
	if !hasFilter && (verb == "update" || verb == "delete") {
		return nil, i18n.E("mongo.no_filter", "verb", verb)
	}
	switch verb {
	case "find":
		o := options.Find()
		if sort, err := doc("sort", "sort: { total: -1 }"); err != nil {
			return nil, err
		} else if len(sort) > 0 {
			o.SetSort(sort)
		}
		if v, ok := f.M["limit"]; ok {
			n, isInt := v.(int64)
			if !isInt || n < 1 {
				return nil, badField("limit", v, "int", "limit: 10")
			}
			o.SetLimit(n)
		}
		switch x := f.M["fields"].(type) {
		case nil:
		case []any:
			p := bson.D{}
			for _, n := range x {
				p = append(p, bson.E{Key: Text(n), Value: 1})
			}
			o.SetProjection(p)
		case *Object:
			p, err := toBSOND(x)
			if err != nil {
				return nil, err
			}
			o.SetProjection(p)
		default:
			return nil, badField("fields", x, "list", `fields: ["number", "status"]`)
		}
		return func(ctx context.Context, db *mongo.Database, coll string) (*Object, error) {
			cur, err := db.Collection(coll).Find(ctx, filter, o)
			return mongoDocs(ctx, cur, err)
		}, nil
	case "insert":
		list, ok := f.M["docs"].([]any)
		if o, single := f.M["docs"].(*Object); single {
			list, ok = []any{o}, true
		}
		if !ok || len(list) == 0 {
			return nil, i18n.E("mongo.no_docs")
		}
		var docs []any
		for _, x := range list {
			o, ok := x.(*Object)
			if !ok {
				return nil, badField("docs", x, "object", `docs: [{ number: 7 }]`)
			}
			d, err := toBSOND(o)
			if err != nil {
				return nil, err
			}
			docs = append(docs, d)
		}
		return func(ctx context.Context, db *mongo.Database, coll string) (*Object, error) {
			r, err := db.Collection(coll).InsertMany(ctx, docs)
			if err != nil {
				return nil, err
			}
			ids := []any{}
			for _, id := range r.InsertedIDs {
				ids = append(ids, fromBSON(id))
			}
			return NewObj("ids", ids, "affected", int64(len(ids))), nil
		}, nil
	case "update":
		_, hasSet := f.M["set"]
		_, hasChange := f.M["change"]
		if hasSet == hasChange {
			return nil, i18n.E("mongo.set_or_change")
		}
		change, err := doc("change", `change: { "$inc": { total: 1 } }`)
		if err != nil {
			return nil, err
		}
		if hasSet {
			set, err := doc("set", `set: { status: "paid" }`)
			if err != nil {
				return nil, err
			}
			change = bson.D{{Key: "$set", Value: set}}
		}
		for _, e := range change {
			if !strings.HasPrefix(e.Key, "$") {
				return nil, i18n.E("mongo.change_operator", "field", e.Key)
			}
		}
		return func(ctx context.Context, db *mongo.Database, coll string) (*Object, error) {
			r, err := db.Collection(coll).UpdateMany(ctx, filter, change)
			if err != nil {
				return nil, err
			}
			return NewObj("affected", r.MatchedCount), nil // os encontrados, mesmo que já tivessem o valor, como no sql
		}, nil
	case "delete":
		return func(ctx context.Context, db *mongo.Database, coll string) (*Object, error) {
			r, err := db.Collection(coll).DeleteMany(ctx, filter)
			if err != nil {
				return nil, err
			}
			return NewObj("affected", r.DeletedCount), nil
		}, nil
	case "aggregate":
		list, ok := f.M["pipeline"].([]any)
		if !ok {
			return nil, badField("pipeline", f.M["pipeline"], "list", `pipeline: [{ "$match": { status: "paid" } }]`)
		}
		p, err := toBSON(list)
		if err != nil {
			return nil, err
		}
		return func(ctx context.Context, db *mongo.Database, coll string) (*Object, error) {
			cur, err := db.Collection(coll).Aggregate(ctx, p)
			return mongoDocs(ctx, cur, err)
		}, nil
	}
	cmd, err := doc("command", `command: { ping: 1 }`)
	if err != nil {
		return nil, err
	}
	if len(cmd) == 0 {
		return nil, i18n.E("mongo.empty_command")
	}
	return func(ctx context.Context, db *mongo.Database, _ string) (*Object, error) {
		var r bson.D
		if err := db.RunCommand(ctx, cmd).Decode(&r); err != nil {
			return nil, err
		}
		return NewObj("result", fromBSON(r)), nil
	}, nil
}

func mongoDocs(ctx context.Context, cur *mongo.Cursor, err error) (*Object, error) {
	if err != nil {
		return nil, err
	}
	var l []bson.D
	if err := cur.All(ctx, &l); err != nil {
		return nil, err
	}
	docs := []any{}
	for _, d := range l {
		docs = append(docs, fromBSON(d))
	}
	return NewObj("docs", docs, "count", int64(len(docs))), nil
}

var (
	hexIDRE   = regexp.MustCompile(`^[0-9a-f]{24}$`)
	isoTimeRE = regexp.MustCompile(`^\d{4}-\d\d-\d\dT\d\d:\d\d`)
)

// mongoTrap procura no filtro o que o MongoDB aceita sem reclamar e nunca encontra.
func mongoTrap(v any, at string) *i18n.Error {
	switch x := v.(type) {
	case string:
		if hexIDRE.MatchString(x) {
			return i18n.E("mongo.text_id", "field", at)
		}
		if isoTimeRE.MatchString(x) {
			return i18n.E("mongo.text_date", "field", at)
		}
	case []any:
		for _, e := range x {
			if t := mongoTrap(e, at); t != nil {
				return t
			}
		}
	case *Object:
		if isExtended(x) {
			return nil
		}
		for _, k := range x.Keys {
			path := at
			if !strings.HasPrefix(k, "$") {
				if at != "" { // { data: { color: "blue" } } só casa com o objeto inteiro
					return i18n.E("mongo.whole_object", "field", at, "inner", k)
				}
				path = k
			}
			sub := x.M[k]
			if _, ok := sub.(*Object); ok && strings.HasPrefix(k, "$") { // $elemMatch traz outro filtro
				path = ""
			}
			if l, ok := sub.([]any); ok && strings.HasPrefix(k, "$") && at == "" { // $and, $or: cada item é outro filtro
				for _, e := range l {
					if t := mongoTrap(e, ""); t != nil {
						return t
					}
				}
				continue
			}
			if t := mongoTrap(sub, path); t != nil {
				return t
			}
		}
	}
	return nil
}

var extendedKeys = []string{"$oid", "$date", "$numberDecimal", "$numberInt", "$numberLong", "$numberDouble", "$binary", "$uuid", "$timestamp",
	"$regularExpression", "$minKey", "$maxKey"}

// isExtended reconhece os tipos que JSON não tem, na notação da própria MongoDB: { "$oid": "..." }.
func isExtended(o *Object) bool { return len(o.Keys) == 1 && slices.Contains(extendedKeys, o.Keys[0]) }

func toBSOND(o *Object) (bson.D, error) {
	d := bson.D{}
	for _, k := range o.Keys {
		v, err := toBSON(o.M[k])
		if err != nil {
			return nil, err
		}
		d = append(d, bson.E{Key: k, Value: v})
	}
	return d, nil
}

func toBSON(v any) (any, error) {
	switch x := v.(type) {
	case nil, bool, int64, float64, string:
		return x, nil
	case time.Duration: // é o que campos como expireAfterSeconds esperam
		if x%time.Second == 0 {
			return int64(x / time.Second), nil
		}
		return x.Seconds(), nil
	case []any:
		l := bson.A{}
		for _, e := range x {
			b, err := toBSON(e)
			if err != nil {
				return nil, err
			}
			l = append(l, b)
		}
		return l, nil
	case *Object:
		if !isExtended(x) {
			return toBSOND(x)
		}
		b, err := marshal(NewObj("v", x))
		if err != nil {
			return nil, err
		}
		var d bson.D
		if err := bson.UnmarshalExtJSON(b, false, &d); err != nil || len(d) != 1 {
			return nil, i18n.E("mongo.bad_type", "type", x.Keys[0], "value", clip(Repr(x.M[x.Keys[0]]), 100))
		}
		return d[0].Value, nil
	}
	if _, err := marshal(v); err != nil { // uma forma, como int, não é um valor
		return nil, err
	}
	return Text(v), nil
}

func fromBSON(v any) any {
	switch x := v.(type) {
	case nil, bson.Undefined, bson.Null:
		return nil
	case bool, int64, float64, string:
		return x
	case int32:
		return int64(x)
	case int:
		return int64(x)
	case bson.D:
		o := NewObj()
		for _, e := range x {
			o.Set(e.Key, fromBSON(e.Value))
		}
		return o
	case bson.A:
		l := make([]any, len(x))
		for i, e := range x {
			l[i] = fromBSON(e)
		}
		return l
	case bson.ObjectID:
		return x.Hex()
	case bson.DateTime:
		return x.Time().UTC().Format(time.RFC3339Nano)
	case time.Time:
		return x.UTC().Format(time.RFC3339Nano)
	case bson.Timestamp:
		return time.Unix(int64(x.T), 0).UTC().Format(time.RFC3339)
	case bson.Decimal128:
		if f, err := strconv.ParseFloat(x.String(), 64); err == nil {
			return f
		}
		return x.String()
	case bson.Binary:
		if x.Subtype == bson.TypeBinaryUUID && len(x.Data) == 16 {
			d := hex.EncodeToString(x.Data)
			return d[:8] + "-" + d[8:12] + "-" + d[12:16] + "-" + d[16:20] + "-" + d[20:]
		}
		return `\x` + hex.EncodeToString(x.Data)
	case bson.Regex:
		return "/" + x.Pattern + "/" + x.Options
	}
	return fmt.Sprint(v)
}

func mongoError(ctx context.Context, err error) error {
	if ctx.Err() != nil {
		return ctx.Err()
	}
	var known *i18n.Error
	if errors.As(err, &known) {
		return finalErr{known}
	}
	code, msg := int32(0), ""
	var ce mongo.CommandError
	var we mongo.WriteException
	var be mongo.BulkWriteException
	switch {
	case errors.As(err, &be) && len(be.WriteErrors) > 0:
		code, msg = int32(be.WriteErrors[0].Code), be.WriteErrors[0].Message
	case errors.As(err, &we) && len(we.WriteErrors) > 0:
		code, msg = int32(we.WriteErrors[0].Code), we.WriteErrors[0].Message
	case errors.As(err, &ce) && ce.Code != 0:
		code, msg = ce.Code, ce.Message
	}
	switch {
	case code == 18 || strings.Contains(err.Error(), "auth error"):
		return i18n.E("mongo.login")
	case code == 13 && strings.Contains(msg, "requires authentication"):
		return i18n.E("mongo.needs_login")
	case code != 0:
		e := i18n.E("mongo.error", "message", msg, "code", code)
		if k := "mongo.hint." + strconv.Itoa(int(code)); i18n.Has(k) {
			return e.WithHint(i18n.T(k))
		}
		return e
	}
	if mongo.IsNetworkError(err) {
		return i18n.E("net.closed")
	}
	return i18n.E("mongo.other", "err", err)
}
