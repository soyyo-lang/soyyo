package main

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/soyyo-lang/soyyo/internal/engine"
	"github.com/soyyo-lang/soyyo/internal/lang"
	"github.com/soyyo-lang/soyyo/internal/report"
)

const shopContract = `openapi: 3.0.3
paths:
  /things/{id}/{account-id}:
    parameters:
      - { name: id, in: path, required: true, schema: { type: integer } }
      - $ref: '#/components/parameters/Account'
    get:
      operationId: getThing
      parameters:
        - { name: fields, in: query, explode: false, schema: { type: array, items: { type: string } } }
        - { name: tag, in: query, schema: { type: array, items: { type: string } } }
      responses:
        200:
          description: ok
          content: { application/json: { schema: { $ref: '#/components/schemas/Thing' } } }
        4XX: { $ref: '#/components/responses/Problem' }
  /things:
    post:
      operationId: addThing
      requestBody: { content: { application/vnd.shop+json: { schema: { $ref: '#/components/schemas/Thing' } } } }
      responses:
        201:
          description: ok
          content: { application/json: { schema: { $ref: '#/components/schemas/Thing' } } }
        204: { description: nothing }
        default: { $ref: '#/components/responses/Problem' }
components:
  parameters:
    Account: { name: account-id, in: path, required: true, schema: { type: string } }
  responses:
    Problem: { description: no, content: { application/problem+json: { schema: { type: object, required: [title], properties: { title: { type: string } } } } } }
  schemas:
    Thing:
      type: object
      required: [id, password]
      properties:
        id: { type: integer }
        kind: { type: string, enum: [a, b] }
        password: { type: string, writeOnly: true }
        token: { type: string, format: password }
`

// contractRun executa o corpo de um cenário contra um servidor que responde o que o teste mandar em /things.
func contractRun(t *testing.T, step string, answer func(w http.ResponseWriter, r *http.Request)) (*engine.Result, string) {
	t.Helper()
	return contractRunWith(t, shopContract, step, answer)
}

func contractRunWith(t *testing.T, contract, step string, answer func(w http.ResponseWriter, r *http.Request)) (*engine.Result, string) {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(answer))
	defer srv.Close()
	dir := t.TempDir()
	os.WriteFile(filepath.Join(dir, "api.yaml"), []byte(contract), 0o644)
	p := filepath.Join(dir, "t.soyyo")
	os.WriteFile(p, []byte("use \"api.yaml\" as api\nlet base = \""+srv.URL+"\"\nscenario \"x\" {\n"+step+"\n}\n"), 0o644)
	f, err := lang.Load(p)
	if err != nil {
		t.Fatal(err)
	}
	for _, q := range lang.CheckFile(f, engine.Registry()) {
		if q.Severity == "error" {
			t.Fatal(q)
		}
	}
	r := engine.New(engine.Options{Parallel: 1}).Run(context.Background(), []*lang.File{f})
	var c strings.Builder
	con := &report.Console{W: &c, Verbose: true}
	con.Done(r.Suites[0], r.Suites[0].Scenarios[0])
	b, _ := json.Marshal(r)
	return r, c.String() + string(b)
}

func TestContractAnswers(t *testing.T) {
	const get = `api.getThing { url: base, path: { id: 7, "account-id": "a" }`
	for _, x := range []struct{ name, step, status, ctype, body, want, not string }{
		{"certo", get + " }", "200", "application/json; charset=utf-8", `{"id":7,"kind":"a"}`, "", ""},
		{"campo errado", get + " }", "200", "application/json", `{"id":"7","kind":"c"}`, "body.id|int|\"7\"", ""},
		{"os dois lados", get + ", expect { body.kind: \"a\" } }", "200", "application/json", `{"id":"7","kind":"b"}`, "body.id|", ""},
		{"status fora do contrato", get + ", expect { status: 302 } }", "302", "application/json", `{}`, "the contract does not have the status 302", ""},
		{"faixa 4XX", get + ", expect { status: 404 } }", "404", "application/problem+json", `{"title":"no"}`, "", ""},
		{"faixa 4XX errada", get + ", expect { status: 404 } }", "404", "application/problem+json", `{"error":"no"}`, "body.title|string|", ""},
		{"default", `api.addThing { url: base, body: {}, expect { status: 500 } }`, "500", "application/problem+json", `{"title":"x"}`, "", ""},
		{"HTML no lugar de JSON", get + " }", "200", "text/html", `<html>`, `headers."content-type"|application/json|text/html`, "body.id"},
		{"corpo vazio", get + " }", "200", "application/json", ``, "body|application/json|an empty body", ""},
		{"204", `api.addThing { url: base, body: {} }`, "204", "", "", "", ""},
		{"status errado não confere o corpo", get + ", expect { status: 200 } }", "404", "application/problem+json", `{}`, "status|200|404", "body.title"},
		{"writeOnly na resposta", get + " }", "200", "application/json", `{"id":7,"password":"hunter2-hunter2"}`, "body.password|no value", "hunter2"},
		{"segredo pelo contrato", get + ", expect { body.kind: \"b\" } }", "200", "application/json", `{"id":7,"kind":"a","token":"tok-918273645"}`, "body.kind|\"b\"|\"a\"", "tok-918"},
		{"segredo no tipo errado", get + " }", "200", "application/json", `{"id":"x","token":"tok-918273645"}`, "body.id|int|", "tok-918"},
	} {
		t.Run(x.name, func(t *testing.T) {
			r, all := contractRun(t, x.step, func(w http.ResponseWriter, _ *http.Request) {
				if x.ctype != "" {
					w.Header().Set("content-type", x.ctype)
				}
				var n int
				json.Unmarshal([]byte(x.status), &n)
				w.WriteHeader(n)
				io.WriteString(w, x.body)
			})
			got := strings.Join(fails(r), "\n")
			if x.want == "" && got != "" || !strings.Contains(got, x.want) || x.want != "" && got == "" {
				t.Errorf("deu\n%s\ne devia ter %q", got, x.want)
			}
			if x.not != "" && strings.Contains(all, x.not) {
				t.Errorf("não devia mostrar %q:\n%s", x.not, all)
			}
			if x.name == "os dois lados" && !strings.Contains(got, `body.kind|"a"|"b"`) {
				t.Errorf("faltou o expect: %s", got)
			}
		})
	}
}

func TestContractRequests(t *testing.T) {
	for step, want := range map[string]string{
		`api.getThing { url: "${base}/v1/", path: { id: 7, "account-id": "a/b c" } }`:                                          "GET /v1/things/7/a%2Fb%20c ",
		`api."GET /things/{id}/{account-id}" { url: base, path: { id: 7, "account-id": "a" } }`:                                "GET /things/7/a ",
		`api.getThing { url: base, path.id: 7, path."account-id": "é" }`:                                                       "GET /things/7/%C3%A9 ",
		`api.getThing { url: base, path: { id: 1, "account-id": 2 }, query: { fields: ["id", "kind"], tag: ["x", "y"] } }`:     "GET /things/1/2?fields=id%2Ckind&tag=x&tag=y ",
		`api.addThing { url: base, body: { id: 1 }, expect { status: 200 } }`:                                                  "POST /things application/vnd.shop+json",
		`api.addThing { url: base, body: { id: 1 }, headers: { "Content-Type": "application/json" }, expect { status: 200 } }`: "POST /things application/json",
	} {
		got := ""
		contractRun(t, step, func(w http.ResponseWriter, r *http.Request) {
			got = r.Method + " " + r.URL.RequestURI() + " " + r.Header.Get("content-type")
			w.Header().Set("content-type", "application/json")
			io.WriteString(w, `{"id":1}`)
		})
		if got != want {
			t.Errorf("%s\n deu   %s\n queria %s", step, got, want)
		}
	}
	for step, want := range map[string]string{
		`let v = ""
 api.getThing { url: base, path: { id: v, "account-id": 2 } }`: "`id` is empty",
		`let p = { id: 1 }
 api.getThing { url: base, path: p }`: "needs `account-id`",
		`let p = { id: 1, "account-id": 2, x: 3 }
 api.getThing { url: base, path: p }`: "has no `x` in `path`",
		`api.getThing { url: "", path: { id: 1, "account-id": 2 } }`: "needs the address",
	} {
		r, _ := contractRun(t, step, func(w http.ResponseWriter, r *http.Request) { t.Error("não devia chamar a API") })
		if got := strings.Join(fails(r), "\n"); !strings.Contains(got, want) {
			t.Errorf("%s\n deu %s, e devia ter %q", step, got, want)
		}
	}
}

// Um contrato sem operationId, ou com nomes que não servem no Soyyo: o caminho sempre vale.
func TestContractByPath(t *testing.T) {
	r, all := contractRun(t, `let r = api."GET /things/{id}/{account-id}" { url: base, path: { id: 7, "account-id": 2 } }
 api."GET /things/{id}/{account-id}" "with a name" { url: base, path: { id: r.body.id, "account-id": 2 }, expect { status: 418 } }
 api.getThing { url: base, path: { id: 1, "account-id": 2 } }`, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("content-type", "application/json")
		io.WriteString(w, `{"id":1}`)
	})
	s := r.Suites[0].Scenarios[0].Steps
	if s[0].Action != "api" || s[0].Name != "GET /things/7/2" || s[1].Name != "with a name" || !strings.Contains(all, "api with a name") {
		t.Errorf("%+v\n%s", s, all)
	}
	r, all = contractRun(t, `api."GET /things/{id}/{account-id}" { url: base, path: { id: 7, "account-id": 2 } }`, func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(302) })
	if got := strings.Join(fails(r), ""); !strings.Contains(got, "302 for `api.\"GET /things/{id}/{account-id}\"`") {
		t.Error(got, all)
	}
}

// O passo agrupa pela rota do contrato, seja qual for o id.
func TestContractInReports(t *testing.T) {
	r, _ := contractRun(t, `api.getThing for i in [1, 2] { url: base, path: { id: i, "account-id": 2 } }`, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("content-type", "application/json")
		io.WriteString(w, `{"id":1}`)
	})
	s := r.Suites[0].Scenarios[0].Steps
	if len(r.StepStats) != 1 || r.StepStats[0].Key != "x › GET /things/{id}/{account-id}" || len(s) != 2 || s[1].Name != "GET /things/2/2" || s[0].Attrs["http.route"] != "/things/{id}/{account-id}" {
		t.Errorf("%+v %+v", r.StepStats, s)
	}
}

const hintContract = `openapi: 3.1.0
servers: [{ url: "https://{env}.shop.test/api/{v}", variables: { v: { default: v1 } } }]
security: [{ token: [] }]
paths:
  /orders:
    post:
      operationId: addOrder
      parameters:
        - { name: tenant, in: query, required: true, schema: { type: string } }
        - { name: X-Trace, in: header, required: true, schema: { type: string } }
      requestBody:
        content:
          application/json:
            schema:
              allOf: [{ $ref: '#/components/schemas/Order' }]
      responses: { 201: { description: ok } }
  /form:
    post:
      operationId: sendForm
      security: [{ key: [] }, { user: [] }]
      requestBody:
        content:
          application/x-www-form-urlencoded:
            schema: { type: object, required: [a, b], properties: { a: { type: integer } } }
      responses: { 201: { description: ok } }
  /open: { get: { operationId: open, security: [{}, { token: [] }], responses: { 200: { description: ok } } } }
  /key: { get: { operationId: byKey, security: [{ inQuery: [] }], responses: { 200: { description: ok } } } }
  /found: { get: { operationId: find, responses: { 200: { description: ok }, 404: { description: no, content: { application/json: { schema: { type: object, required: [error] } } } } } } }
components:
  securitySchemes:
    token: { type: http, scheme: bearer }
    user: { type: http, scheme: basic }
    key: { type: apiKey, in: header, name: X-Key }
    inQuery: { type: apiKey, in: query, name: api_key }
  schemas:
    Order:
      type: object
      required: [id, item, quantity]
      properties:
        id: { type: integer, readOnly: true }
        item: { type: string }
        quantity: { type: [integer, "null"] }
        size: { enum: [s, m] }
        lines: { type: array, items: { type: object, additionalProperties: false, required: [sku], properties: { sku: { type: string }, next: { $ref: '#/components/schemas/Order' } } } }
`

// Quando a API recusa o que devia dar certo, a dica vem do contrato; nunca com os valores enviados.
func TestContractExplainsRefusal(t *testing.T) {
	const order = `api.addOrder { url: base, query: { tenant: "a" }, headers: { "x-trace": "1" }, body: `
	for _, x := range []struct {
		step   string
		status int
		want   []string // vazio: sem dica do contrato
	}{
		{order + `{ item: "a" } }`, 422, []string{"without `body.quantity`", "api.yaml:"}},
		{order + `{} }`, 400, []string{"without `body.item`, `body.quantity`"}},
		{order + `{ item: 7, quantity: null } }`, 400, []string{"`body.item` went as an integer, and the contract asks for `string`"}},
		{order + `{ item: "a", quantity: 2.0 } }`, 400, nil},
		{order + `{ item: "a", quantity: 2.5 } }`, 400, []string{"`body.quantity` went as a number", "`int` | `null`"}},
		{order + `{ item: "a", quantity: 1, size: "hunter2" } }`, 400, []string{"`body.size` went with a value", `it accepts "s", "m"`}},
		{order + `{ item: "a", quantity: 1, lines: [{ sku: "1" }, { skuu: "1" }] } }`, 422, []string{"without `body.lines[1].sku`", "does not have `body.lines[1].skuu`", "did you mean `sku`"}},
		{order + `{ item: "a", quantity: 1, lines: [{ sku: "1", next: {} }] } }`, 422, []string{"`body.lines[0].next.item`"}},
		{`api.sendForm { url: base, form: { a: "x", bb: 1 } }`, 422, []string{"without `form.b`", "does not have `form.bb`; did you mean `b`"}},
		{order + `'{ "item": "a" }' } `, 422, []string{"without `body.quantity`"}},
		{order + `"not json" }`, 422, nil},
		{order + `{} , expect { status: 422 } }`, 422, nil},
		{order + `{}, expect { status: 201 } }`, 422, []string{"without `body.item`"}},
		{order + `{} }`, 409, nil},
		{order + `{} }`, 500, nil},
		{`api.addOrder { url: base }`, 400, []string{"without `query.tenant`, `headers.\"X-Trace\"`", "without a body"}},
		{`api.sendForm { url: base, form: { a: "1" } }`, 400, []string{"without `form.b`"}},
		{`api.addOrder { url: base, body: {} }`, 401, []string{"asks for authentication", "auth: { bearer: token }"}},
		{`api.addOrder { url: base, body: {}, auth: { bearer: "x" } }`, 401, nil},
		{`api.addOrder { url: base, body: {}, headers: { Authorization: "x" } }`, 403, nil},
		{`api.sendForm { url: base }`, 401, []string{`headers: { "X-Key": key }`}},
		{`api.sendForm { url: base, auth: { basic: ["a", "b"] } }`, 401, nil},
		{`api.byKey { url: base }`, 401, []string{`query: { api_key: key }`}},
		{`api.byKey { url: base, query: { api_key: "k" } }`, 401, nil},
		{`api.open { url: base }`, 401, nil},
		{`api.open { url: base }`, 404, []string{"ends in /api/v1", "api.yaml:2"}},
		{`api.open { url: "${base}/api/v1/" }`, 404, nil},
		{`api.find { url: base }`, 404, nil},
	} {
		r, all := contractRunWith(t, hintContract, x.step, func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("content-type", "application/json")
			w.WriteHeader(x.status)
			io.WriteString(w, `{"error":"no"}`)
		})
		hint := ""
		for _, f := range r.Suites[0].Scenarios[0].Steps[0].Failures {
			hint += f.Hint
		}
		for _, w := range x.want {
			if !strings.Contains(hint, w) {
				t.Errorf("%s -> %d\n dica %s\n faltou %s", x.step, x.status, hint, w)
			}
		}
		if len(x.want) == 0 && strings.Contains(hint, "contract") && !strings.Contains(hint, "add the status") {
			t.Errorf("%s -> %d: dica sobrando: %s", x.step, x.status, hint)
		}
		if strings.Contains(hint, "hunter2") {
			t.Errorf("a dica mostra o valor: %s\n%s", hint, all)
		}
	}
}
