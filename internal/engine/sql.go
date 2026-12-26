package engine

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"encoding/hex"
	"errors"
	"io"
	"log"
	"net/url"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/soyyo-lang/soyyo/internal/i18n"
	"github.com/soyyo-lang/soyyo/internal/lang"

	"github.com/go-sql-driver/mysql"
	"github.com/jackc/pgx/v5/pgconn"
	_ "github.com/jackc/pgx/v5/stdlib"
	"modernc.org/sqlite"
)

// dbKind é o que muda de um banco para outro; o resto passa por database/sql.
type dbKind struct {
	driver string // nome registrado em database/sql
	name   string // como aparece nas mensagens
	system string // db.system.name do OpenTelemetry
	mark   string // como a consulta recebe os args
}

var (
	postgres = &dbKind{"pgx", "PostgreSQL", "postgresql", "$1, $2"}
	mySQL    = &dbKind{"mysql", "MySQL", "mysql", "?"}
	sqlite3  = &dbKind{"sqlite", "SQLite", "sqlite", "?"}
)

// O começo da url escolhe o banco. Um banco novo entra aqui, em target e nas dicas do catálogo.
var schemes = map[string]*dbKind{
	"postgres": postgres, "postgresql": postgres,
	"mysql": mySQL, "mariadb": mySQL,
	"sqlite": sqlite3, "sqlite3": sqlite3,
}

func init() {
	mysql.SetLogger(log.New(io.Discard, "", 0)) // os erros já voltam para o passo
}

type sqlTarget struct {
	*dbKind
	dsn    string // no formato do driver
	file   string // só SQLite
	memory bool
}

var schemeRE = regexp.MustCompile(`^([A-Za-z][A-Za-z0-9+.-]*):`)

// target traduz a url do teste para o driver do banco. dir resolve caminhos de SQLite.
func target(raw, dir string) (*sqlTarget, error) {
	m := schemeRE.FindStringSubmatch(raw)
	if m == nil {
		return nil, i18n.E("sql.no_scheme")
	}
	scheme := strings.ToLower(m[1])
	k := schemes[scheme]
	if k == nil {
		if !strings.HasPrefix(raw[len(m[0]):], "//") { // usuario:senha@tcp(...)/banco
			return nil, i18n.E("sql.no_scheme")
		}
		e := i18n.E("sql.driver", "scheme", scheme)
		if n := lang.Nearest(scheme, sortedKeys(schemes)); n != "" {
			e = e.WithHint(i18n.T("did_you_mean", "name", n+"://"))
		}
		return nil, e
	}
	t := &sqlTarget{dbKind: k}
	if k == sqlite3 {
		return t, t.sqlite(raw[len(m[0]):], dir)
	}
	u, err := url.Parse(raw)
	if err != nil || u.Opaque != "" {
		return nil, i18n.E("sql.bad_url") // url.Error traria a senha
	}
	q := u.Query()
	if k == postgres {
		if !q.Has("application_name") {
			q.Set("application_name", "soyyo")
		}
		if !q.Has("default_query_exec_mode") {
			// O modo padrão guarda planos, e quebra quando um teste recria a tabela.
			q.Set("default_query_exec_mode", "describe_exec")
		}
		if u.User == nil && !q.Has("user") {
			u.User = url.User("postgres")
		}
		u.Scheme, u.RawQuery = "postgres", q.Encode()
		t.dsn = u.String()
		return t, nil
	}
	c := mysql.NewConfig()
	c.User, c.Net, c.DBName = u.User.Username(), "tcp", strings.TrimPrefix(u.Path, "/")
	c.Passwd, _ = u.User.Password()
	host, port := u.Hostname(), u.Port()
	if host == "" {
		host = "localhost"
	}
	if port == "" {
		port = "3306"
	}
	if strings.Contains(host, ":") {
		host = "[" + host + "]"
	}
	c.Addr = host + ":" + port
	if s := q.Get("socket"); s != "" {
		c.Net, c.Addr = "unix", s
		q.Del("socket")
	}
	c.MultiStatements, c.ParseTime = true, true
	c.ClientFoundRows = true                              // affected conta as linhas encontradas, como nos outros bancos
	c.Params = map[string]string{"time_zone": "'+00:00'"} // o driver lê datas como UTC
	t.dsn = c.FormatDSN()
	if len(q) > 0 { // o que vier depois vence os padrões acima
		t.dsn += "&" + q.Encode()
	}
	if _, err := mysql.ParseDSN(t.dsn); err != nil {
		return nil, i18n.E("sql.bad_option", "err", err)
	}
	return t, nil
}

// sqlite aceita sqlite:app.db, sqlite://app.db (relativos ao .soyyo), sqlite:///abs/app.db e sqlite::memory:.
func (t *sqlTarget) sqlite(s, dir string) error {
	path, query, _ := strings.Cut(strings.TrimPrefix(s, "//"), "?")
	switch {
	case path == "":
		return i18n.E("sqlite.no_file")
	case path == ":memory:" || path == "/:memory:":
		t.file, t.memory = ":memory:", true
	case strings.HasPrefix(path, "file:"):
		t.file, t.memory = path, strings.Contains(query, "mode=memory")
	default:
		if len(path) > 2 && path[0] == '/' && path[2] == ':' { // /C:/dados/app.db
			path = path[1:]
		}
		if !filepath.IsAbs(path) {
			path = filepath.Join(dir, path)
		}
		t.file = path
	}
	t.dsn = t.file + "?"
	if !strings.Contains(query, "busy_timeout") { // cenários em paralelo esperam a vez de escrever
		t.dsn += "_pragma=busy_timeout(5000)&"
	}
	t.dsn += query
	return nil
}

// closeMemory apaga os bancos sqlite::memory: do cenário, ou do before da suite. Vem depois dos after, que podem usá-los.
func (e *Engine) closeMemory(owner string) {
	e.dbMu.Lock()
	defer e.dbMu.Unlock()
	for k, d := range e.dbs {
		if strings.HasPrefix(k, owner+" ") {
			d.Close()
			delete(e.dbs, k)
		}
	}
}

// db devolve o pool da dsn. Como os cookies, um banco sqlite::memory: é de um cenário só: owner o separa.
func (e *Engine) db(t *sqlTarget, owner string) (*sql.DB, error) {
	e.dbMu.Lock()
	defer e.dbMu.Unlock()
	key := t.driver + " " + t.dsn
	if t.file == ":memory:" {
		key = owner + " " + key
	}
	if d := e.dbs[key]; d != nil {
		return d, nil
	}
	d, err := sql.Open(t.driver, t.dsn)
	if err != nil {
		return nil, err
	}
	d.SetMaxIdleConns(max(4, e.opt.Parallel))
	if t.memory { // cada conexão teria o seu próprio banco vazio
		d.SetMaxOpenConns(1)
	}
	e.dbs[key] = d
	return d, nil
}

func (t *sqlTarget) arg(v any) (any, error) {
	if v == nil {
		return nil, nil
	}
	if t.dbKind == postgres { // como texto, o servidor converte para o tipo da coluna
		return pgText(v)
	}
	switch x := v.(type) {
	case time.Duration:
		return x.Seconds(), nil
	case int64, float64, bool, string:
		return x, nil
	case []any, *Object, Shape:
		b, err := marshal(x)
		return string(b), err
	}
	return Text(v), nil
}

func pgText(v any) (string, error) {
	switch x := v.(type) {
	case time.Duration:
		return strconv.FormatFloat(x.Seconds(), 'f', -1, 64) + " seconds", nil
	case []any: // literal de array: {"a","b"}
		var p []string
		for _, e := range x {
			if e == nil {
				p = append(p, "NULL")
				continue
			}
			s, err := pgText(e)
			if err != nil {
				return "", err
			}
			if _, nested := e.([]any); !nested {
				s = `"` + strings.NewReplacer(`\`, `\\`, `"`, `\"`).Replace(s) + `"`
			}
			p = append(p, s)
		}
		return "{" + strings.Join(p, ",") + "}", nil
	case *Object, Shape:
		b, err := marshal(x)
		return string(b), err
	}
	return Text(v), nil
}

// Textos, nomes entre aspas e comentários não contam ao olhar o comando.
var sqlNoiseRE = regexp.MustCompile("(?s)'(?:[^'\\\\]|\\\\.|'')*'|\"[^\"]*\"|`[^`]*`|--[^\n]*|/\\*.*?\\*/")
var sqlWordRE = regexp.MustCompile(`[a-z_]+|[()]`)

// sqlVerb acha o comando principal e se ele devolve linhas com returning. database/sql obriga a escolher
// entre Query, que não informa as linhas afetadas, e Exec, que não devolve linhas.
func sqlVerb(q string) (verb string, returning bool) {
	depth := 0
	for _, w := range sqlWordRE.FindAllString(strings.ToLower(sqlNoiseRE.ReplaceAllString(q, " ")), -1) {
		switch {
		case w == "(":
			depth++
		case w == ")":
			depth--
		case depth > 0:
		case verb == "":
			verb = w
		case verb == "with" && (w == "select" || w == "insert" || w == "update" || w == "delete" || w == "merge" || w == "values"):
			verb = w
		case w == "returning":
			returning = true
		}
	}
	return
}

var execVerbs = map[string]bool{"insert": true, "update": true, "delete": true, "merge": true, "replace": true, "create": true, "drop": true,
	"alter": true, "truncate": true, "grant": true, "revoke": true, "set": true, "begin": true, "start": true, "commit": true, "rollback": true,
	"lock": true, "comment": true, "refresh": true, "rename": true, "use": true, "vacuum": true, "attach": true, "detach": true}

var sqlDollarRE = regexp.MustCompile(`\$\d`)

// checkMarks explica a troca de $1 por ?, o engano mais comum de quem usa mais de um banco.
func (t *sqlTarget) checkMarks(q string, args []any) error {
	if len(args) == 0 {
		return nil
	}
	q = sqlNoiseRE.ReplaceAllString(q, " ")
	dollar, mark := sqlDollarRE.MatchString(q), strings.Contains(q, "?")
	if t.dbKind == postgres && mark && !dollar || t.dbKind != postgres && dollar && !mark {
		return i18n.E("sql.placeholder", "db", t.name, "mark", t.mark, "example", "where id = "+strings.Split(t.mark, ",")[0])
	}
	return nil
}

func (t *sqlTarget) run(ctx context.Context, c *sql.Conn, q string, args []any, script bool) (rows []any, affected int64, err error) {
	verb, returning := sqlVerb(q)
	if script || verb == "begin" || verb == "start" || verb == "set" || verb == "lock" || verb == "use" {
		// Transação aberta, set e tabela temporária não podem vazar para o próximo passo.
		defer func() {
			if !t.memory {
				c.Raw(func(any) error { return driver.ErrBadConn })
			}
		}()
	}
	rows = []any{}
	if script || execVerbs[verb] && !returning {
		r, err := c.ExecContext(ctx, q, args...)
		if err != nil {
			return nil, 0, err
		}
		if n, e := r.RowsAffected(); e == nil {
			affected = n
		}
		return rows, affected, nil
	}
	rs, err := c.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, 0, err
	}
	defer rs.Close()
	cols, err := rs.ColumnTypes()
	if err != nil {
		return nil, 0, err
	}
	for rs.Next() {
		vals, ptrs := make([]any, len(cols)), make([]any, len(cols))
		for i := range vals {
			ptrs[i] = &vals[i]
		}
		if err := rs.Scan(ptrs...); err != nil {
			return nil, 0, err
		}
		o := NewObj()
		for i, c := range cols {
			o.Set(c.Name(), sqlValue(strings.ToUpper(c.DatabaseTypeName()), vals[i]))
		}
		rows = append(rows, o)
	}
	if returning {
		affected = int64(len(rows))
	}
	return rows, affected, rs.Err()
}

// sqlValue leva o que o driver devolve aos tipos da linguagem, iguais nos três bancos.
func sqlValue(typ string, v any) any {
	typ, _, _ = strings.Cut(typ, "(")
	switch x := v.(type) {
	case nil, bool:
		return x
	case int64:
		if typ == "BOOLEAN" || typ == "BOOL" { // o SQLite guarda 0 e 1
			return x != 0
		}
		return x
	case float64:
		if typ == "FLOAT4" { // 1.1 em real não pode virar 1.100000023841858
			return sqlValue("", float32(x))
		}
		return x
	case float32:
		f, _ := strconv.ParseFloat(strconv.FormatFloat(float64(x), 'g', -1, 32), 64)
		return f
	case uint64: // só bigint unsigned do MySQL
		if int64(x) >= 0 {
			return int64(x)
		}
		return strconv.FormatUint(x, 10)
	case time.Time:
		if typ == "DATE" {
			return x.Format(time.DateOnly)
		}
		return x.UTC().Format(time.RFC3339Nano) // funciona com `datetime`
	case []byte:
		if strings.HasSuffix(typ, "BLOB") || strings.HasSuffix(typ, "BINARY") || typ == "BYTEA" || typ == "BIT" || typ == "GEOMETRY" || typ == "" {
			return `\x` + hex.EncodeToString(x)
		}
		return sqlValue(typ, string(x))
	case string:
		switch typ {
		case "JSON", "JSONB":
			if j, err := parseJSON([]byte(x)); err == nil {
				return j
			}
		case "NUMERIC", "DECIMAL", "FLOAT", "DOUBLE":
			if f, err := strconv.ParseFloat(x, 64); err == nil {
				return f
			}
		}
		return x
	}
	return Text(v)
}

// explain junta à mensagem do banco uma dica para os enganos mais comuns.
func (t *sqlTarget) explain(ctx context.Context, err error, querying bool) *i18n.Error {
	hint := func(e *i18n.Error, keys ...string) *i18n.Error {
		for _, k := range keys {
			if i18n.Has(k) {
				return e.WithHint(i18n.T(k, "file", t.file))
			}
		}
		return e
	}
	var known *i18n.Error
	if errors.As(err, &known) {
		return known
	}
	var pg *pgconn.PgError
	if errors.As(err, &pg) {
		e := hint(i18n.E("pg.error", "message", pg.Message, "state", pg.Code), "pg.hint."+pg.Code)
		if strings.Contains(pg.Message, "multiple commands") {
			e.Hint = i18n.T("pg.hint.multiple")
		}
		if pg.Detail != "" {
			e.Text += "\n" + pg.Detail
		}
		if pg.Hint != "" { // a dica do próprio banco conhece o comando
			e.Hint = pg.Hint
		}
		return e
	}
	var my *mysql.MySQLError
	if errors.As(err, &my) {
		return hint(i18n.E("mysql.error", "message", my.Message, "number", my.Number), "mysql.hint."+strconv.Itoa(int(my.Number)))
	}
	if ctx.Err() != nil && querying {
		return i18n.E("sql.interrupted")
	}
	var lite *sqlite.Error
	if errors.As(err, &lite) {
		code := lite.Code()
		msg := strings.TrimSuffix(lite.Error(), " ("+strconv.Itoa(code)+")")
		e := i18n.E("sqlite.error", "message", strings.TrimPrefix(strings.TrimSuffix(msg, ": out of memory"), "SQL logic error: "), "code", code)
		for _, k := range []string{"no such table", "no such column", "syntax error"} {
			if strings.Contains(msg, k) {
				if k = strings.ReplaceAll(k, " ", "_"); k == "no_such_table" && t.memory {
					k = "empty_memory"
				}
				return hint(e, "sqlite.hint."+k)
			}
		}
		return hint(e, "sqlite.hint."+strconv.Itoa(code), "sqlite.hint."+strconv.Itoa(code&255))
	}
	var cfg *pgconn.ParseConfigError
	if errors.As(err, &cfg) {
		return i18n.E("sql.bad_url")
	}
	if strings.Contains(err.Error(), "server refused TLS connection") {
		return i18n.E("pg.no_tls")
	}
	if errors.Is(err, mysql.ErrInvalidConn) || errors.Is(err, driver.ErrBadConn) {
		return i18n.E("net.closed")
	}
	if !querying && (errors.Is(err, mysql.ErrMalformPkt) || errors.Is(err, mysql.ErrPktSync) || errors.Is(err, mysql.ErrPktSyncMul) || errors.Is(err, mysql.ErrOldProtocol)) {
		return i18n.E("mysql.not_mysql")
	}
	if argCountRE.MatchString(err.Error()) {
		return i18n.E("sql.arg_count")
	}
	e := explain(err)
	if e.Code == "net.other" && querying {
		return i18n.E("sql.other", "db", t.name, "err", err)
	}
	return e
}

var argCountRE = regexp.MustCompile(`expected \d+ arguments, got \d+|missing argument with index|not enough args`)

func doSQL(ctx context.Context, c *callCtx, f *Object) (*Object, error) {
	raw, err := strField(f, "url")
	if err != nil {
		return nil, err
	}
	if raw == "" {
		return nil, i18n.E("sql.no_url")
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
		return nil, i18n.E("sql.query_or_script")
	}
	list, ok := f.M["args"].([]any)
	if f.M["args"] != nil && !ok {
		return nil, badField("args", f.M["args"], "list", "args: [1, \"a\"]")
	}
	if script != "" && len(list) > 0 {
		return nil, i18n.E("sql.script_args")
	}
	c.step.Request = q + script
	if len(list) > 0 {
		c.step.Request += "\nargs: " + clip(Repr(list), 1000)
	}
	t, err := target(raw, c.env.dir())
	if err != nil {
		return nil, err
	}
	c.step.Attrs = map[string]any{"db.system.name": t.system, "db.query.text": q + script}
	if err := t.checkMarks(q, list); err != nil {
		return nil, err
	}
	args := make([]any, len(list))
	for i, v := range list {
		if args[i], err = t.arg(v); err != nil {
			return nil, err
		}
	}
	db, err := c.x.eng.db(t, c.x.traceID)
	if err != nil {
		return nil, t.explain(ctx, err, false)
	}
	t0 := time.Now()
	conn, err := db.Conn(ctx)
	if err != nil {
		return nil, t.explain(ctx, err, false)
	}
	defer conn.Close()
	c.step.Phases = map[string]float64{"connect": ms(time.Since(t0))}
	t1 := time.Now()
	rows, aff, err := t.run(ctx, conn, q+script, args, script != "")
	d := time.Since(t1)
	c.step.Phases["query"] = ms(d)
	if err != nil {
		return nil, t.explain(ctx, err, true)
	}
	c.step.Response = clip(Repr(rows), 4000)
	return NewObj("rows", rows, "count", int64(len(rows)), "affected", aff, "time", d), nil
}
