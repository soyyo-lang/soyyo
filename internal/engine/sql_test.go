package engine

import (
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/go-sql-driver/mysql"
	"github.com/jackc/pgx/v5"
)

func TestTargetPicksDatabaseByScheme(t *testing.T) {
	for in, want := range map[string]string{
		"postgres://u:p@h/db":            "pgx",
		"postgresql://u:p@h/db":          "pgx",
		"mysql://u:p@h/db":               "mysql",
		"mariadb://u:p@h/db":             "mysql",
		"sqlite:app.db":                  "sqlite " + filepath.Join("tests", "app.db"),
		"sqlite3://app.db":               "sqlite " + filepath.Join("tests", "app.db"),
		"sqlite:../app.db?x=1":           "sqlite app.db",
		"sqlite::memory:":                "sqlite :memory:",
		"sqlite://:memory:":              "sqlite :memory:",
		"sqlite:file:x?mode=memory":      "sqlite file:x",
		"SQLite:app.db":                  "sqlite " + filepath.Join("tests", "app.db"),
		"sqlite:":                        "sqlite.no_file",
		"mongodb://h/db":                 "sql.driver",
		"postgre://h/db":                 "sql.driver",
		"u:p@tcp(h:3306)/db":             "sql.no_scheme",
		"host=h user=u":                  "sql.no_scheme",
		"mysql:u:p@h/db":                 "sql.bad_url",
		"mysql://u:p@h/db?parseTime=x":   "sql.bad_option",
		"postgres://u:segredo%zz@h:1/db": "sql.bad_url",
	} {
		x, err := target(in, "tests")
		got := ""
		if err != nil {
			got = explain(err).Code
			if strings.Contains(err.Error(), "segredo") {
				t.Errorf("%s: a senha vazou: %v", in, err)
			}
		} else {
			got = strings.TrimSpace(x.driver + " " + x.file)
		}
		if got != want {
			t.Errorf("%s: deu %q, queria %q", in, got, want)
		}
	}
	x, err := target("sqlite:///dados/app.db", "tests")
	if err != nil || filepath.ToSlash(x.file) != "/dados/app.db" && !filepath.IsAbs(x.file) {
		t.Error(x, err)
	}
}

func TestDSNReachesDriver(t *testing.T) {
	x, err := target("mysql://ana:p%40ss%2Fw:rd@db.local/loja?charset=utf8mb4&clientFoundRows=false", "")
	if err != nil {
		t.Fatal(err)
	}
	c, err := mysql.ParseDSN(x.dsn)
	if err != nil {
		t.Fatal(err)
	}
	if c.User != "ana" || c.Passwd != "p@ss/w:rd" || c.Addr != "db.local:3306" || c.Net != "tcp" || c.DBName != "loja" ||
		!c.ParseTime || !c.MultiStatements || c.ClientFoundRows || c.Params["time_zone"] != "'+00:00'" {
		t.Errorf("%+v", c)
	}
	x, err = target("postgres://ana:p%40ss%2Fw@db.local/loja?sslmode=disable&search_path=vendas", "")
	if err != nil {
		t.Fatal(err)
	}
	p, err := pgx.ParseConfig(x.dsn)
	if err != nil {
		t.Fatal(err)
	}
	if p.User != "ana" || p.Password != "p@ss/w" || p.Host != "db.local" || p.Port != 5432 || p.Database != "loja" || p.TLSConfig != nil ||
		p.DefaultQueryExecMode != pgx.QueryExecModeDescribeExec || p.RuntimeParams["search_path"] != "vendas" || p.RuntimeParams["application_name"] != "soyyo" {
		t.Errorf("%+v", p)
	}
}

func TestSQLVerb(t *testing.T) {
	for q, want := range map[string]string{
		"select 'insert returning'":                                   "select",
		"  -- cria\n/* x */ INSERT into t values (1)":                 "insert",
		"insert into t values (1) returning id":                       "insert returning",
		"with a as (select 1) insert into t select * from a":          "insert",
		"with a as (insert into t values (1) returning id) select id": "select",
		"with recursive a(x) as (select 1) select x from a":           "select",
		"(select 1) union (select 2)":                                 "union",
		"update t set \"returning\" = 1":                              "update",
		"update t set a = 1 where b in (select 1) returning a":        "update returning",
		"show tables": "show", "pragma foreign_keys": "pragma", "": "",
	} {
		v, r := sqlVerb(q)
		if r {
			v += " returning"
		}
		if v != want {
			t.Errorf("%q: deu %q, queria %q", q, v, want)
		}
	}
}

// Cada driver devolve tipos diferentes para a mesma coisa; na linguagem têm de ser iguais.
func TestSQLValue(t *testing.T) {
	at := time.Date(2026, 1, 2, 3, 4, 5, 0, time.FixedZone("", -3*3600))
	for i, c := range []struct {
		typ      string
		in, want any
	}{
		{"VARCHAR", []byte("é"), "é"}, {"TEXT", "1", "1"}, {"DECIMAL", []byte("12.50"), 12.5}, {"DECIMAL(10,2)", "7", 7.0},
		{"FLOAT", float32(1.1), 1.1}, {"FLOAT4", float64(float32(1.1)), 1.1}, {"UNSIGNED BIGINT", uint64(5), int64(5)},
		{"UNSIGNED BIGINT", uint64(1) << 63, "9223372036854775808"}, {"BOOLEAN", int64(1), true}, {"TINYINT", int64(1), int64(1)},
		{"BLOB", []byte{0, 255}, `\x00ff`}, {"VARBINARY", []byte("a"), `\x61`}, {"DATE", at, "2026-01-02"},
		{"DATETIME", at, "2026-01-02T06:04:05Z"}, {"JSON", []byte("[1]"), []any{int64(1)}}, {"JSON", "x{", "x{"}, {"INT", nil, nil},
	} {
		if got := sqlValue(c.typ, c.in); !reflect.DeepEqual(got, c.want) {
			t.Errorf("%d %s: deu %#v, queria %#v", i, c.typ, got, c.want)
		}
	}
}

func TestMemoryDatabaseBelongsToOneScenario(t *testing.T) {
	e := New(Options{Parallel: 2})
	x, _ := target("sqlite::memory:", "")
	a, _ := e.db(x, "a")
	b, _ := e.db(x, "b")
	again, _ := e.db(x, "a")
	if a == b || a != again {
		t.Error("o banco em memória tem de ser um por cenário")
	}
	e.closeMemory("a")
	if len(e.dbs) != 1 || a.Ping() == nil || b.Ping() != nil {
		t.Error("só o banco do cenário que acabou devia fechar")
	}
}
