package main

import (
	"io"
	"net/http"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/soyyo-lang/soyyo/internal/lang"
)

const swagger2 = `swagger: "2.0"
info: { title: Shop, version: "1" }
host: shop.example.com
basePath: /v1
consumes: [application/json]
produces: [application/json]
security: [{ token: [] }]
securityDefinitions:
  token: { type: apiKey, in: header, name: Authorization }
  user: { type: basic }
  key: { type: apiKey, in: query, name: api-key }
parameters:
  Tenant: { name: tenant, in: query, required: true, type: string, enum: [north, south] }
  Order: { name: order, in: body, required: true, schema: { $ref: '#/definitions/NewOrder' } }
responses:
  Missing: { description: not found, schema: { $ref: '#/definitions/Problem' } }
paths:
  /orders/{id}:
    parameters:
      - { name: id, in: path, required: true, type: integer, format: int64, minimum: 1 }
      - { name: limit, in: query, type: string }
    get:
      operationId: getOrder
      summary: One order
      parameters:
        - { name: limit, in: query, required: true, type: integer, default: 5 }
        - { name: ids, in: query, type: array, items: { type: integer } }
        - { name: tags, in: query, type: array, items: { type: string }, collectionFormat: multi }
        - { name: names, in: query, type: array, items: { type: string }, collectionFormat: pipes }
      responses:
        200: { description: ok, schema: { $ref: '#/definitions/Order' } }
        404: { $ref: '#/responses/Missing' }
  /orders:
    post:
      operationId: createOrder
      parameters: [{ $ref: '#/parameters/Tenant' }, { $ref: '#/parameters/Order' }]
      responses:
        201: { description: ok, schema: { $ref: '#/definitions/Order' } }
        400: { description: refused, schema: { $ref: '#/definitions/Problem' } }
  /login:
    post:
      operationId: login
      security: [{ user: [] }]
      consumes: [application/x-www-form-urlencoded]
      parameters:
        - { name: user, in: formData, required: true, type: string, minLength: 3 }
        - { name: age, in: formData, type: integer }
      responses: { 204: { description: ok } }
  /photos:
    post:
      operationId: sendPhoto
      security: [{ key: [] }]
      consumes: [multipart/form-data]
      produces: [text/plain]
      parameters: [{ name: photo, in: formData, required: true, type: file }]
      responses: { 200: { description: ok, schema: { type: string } } }
definitions:
  NewOrder: { type: object, required: [item, quantity], properties: { item: { type: string }, quantity: { type: integer, minimum: 1 }, note: { type: string, x-nullable: true } } }
  Order: { allOf: [{ $ref: '#/definitions/NewOrder' }, { type: object, required: [id], properties: { id: { type: integer, readOnly: true } } }] }
  Problem: { type: object, required: [title], properties: { title: { type: string } } }
`

const openapi3 = `openapi: 3.0.3
info: { title: Shop, version: "1" }
servers: [{ url: "https://shop.example.com/v1" }]
security: [{ token: [] }]
paths:
  /orders/{id}:
    parameters:
      - { name: id, in: path, required: true, schema: { type: integer, format: int64, minimum: 1 } }
      - { name: limit, in: query, schema: { type: string } }
    get:
      operationId: getOrder
      summary: One order
      parameters:
        - { name: limit, in: query, required: true, schema: { type: integer, default: 5 } }
        - { name: ids, in: query, explode: false, schema: { type: array, items: { type: integer } } }
        - { name: tags, in: query, schema: { type: array, items: { type: string } } }
        - { name: names, in: query, style: pipeDelimited, explode: false, schema: { type: array, items: { type: string } } }
      responses:
        200: { description: ok, content: { application/json: { schema: { $ref: '#/components/schemas/Order' } } } }
        404: { $ref: '#/components/responses/Missing' }
  /orders:
    post:
      operationId: createOrder
      parameters: [{ $ref: '#/components/parameters/Tenant' }]
      requestBody: { required: true, content: { application/json: { schema: { $ref: '#/components/schemas/NewOrder' } } } }
      responses:
        201: { description: ok, content: { application/json: { schema: { $ref: '#/components/schemas/Order' } } } }
        400: { description: refused, content: { application/json: { schema: { $ref: '#/components/schemas/Problem' } } } }
  /login:
    post:
      operationId: login
      security: [{ user: [] }]
      requestBody: { content: { application/x-www-form-urlencoded: { schema: { type: object, required: [user], properties: { user: { type: string, minLength: 3 }, age: { type: integer } } } } } }
      responses: { 204: { description: ok } }
  /photos:
    post:
      operationId: sendPhoto
      security: [{ key: [] }]
      requestBody: { content: { multipart/form-data: { schema: { type: object, required: [photo], properties: { photo: { type: string, format: binary } } } } } }
      responses: { 200: { description: ok, content: { text/plain: { schema: { type: string } } } } }
components:
  securitySchemes:
    token: { type: http, scheme: bearer }
    user: { type: http, scheme: basic }
    key: { type: apiKey, in: query, name: api-key }
  parameters:
    Tenant: { name: tenant, in: query, required: true, schema: { type: string, enum: [north, south] } }
  responses:
    Missing: { description: not found, content: { application/json: { schema: { $ref: '#/components/schemas/Problem' } } } }
  schemas:
    NewOrder: { type: object, required: [item, quantity], properties: { item: { type: string }, quantity: { type: integer, minimum: 1 }, note: { type: string, nullable: true } } }
    Order: { allOf: [{ $ref: '#/components/schemas/NewOrder' }, { type: object, required: [id], properties: { id: { type: integer, readOnly: true } } }] }
    Problem: { type: object, required: [title], properties: { title: { type: string } } }
`

// O mesmo contrato nas duas versões tem de dar os mesmos passos, os mesmos pedidos e as mesmas falhas.
func TestSwagger2(t *testing.T) {
	list := func(src string) *lang.Contract {
		p := filepath.Join(t.TempDir(), "x.yaml")
		os.WriteFile(p, []byte(src), 0o644)
		c, err := lang.ListContract(p, "x.yaml", nil, os.ReadFile)
		if err != nil {
			t.Fatal(err)
		}
		for i := range c.Operations {
			c.Operations[i].Line = 0
		}
		return c
	}
	if a, b := list(swagger2), list(openapi3); !reflect.DeepEqual(a, b) || a.Total != 4 {
		t.Errorf("%+v\n\n%+v", a, b)
	}

	const get = `api.getOrder { url: base + "/v1", path.id: 7, query: { limit: 5, ids: [1, 2], tags: ["a", "b"], names: ["c", "d"] }`
	const create = `api.createOrder { url: base + "/v1", query.tenant: "north", body: { item: "x", quantity: 1 }`
	for _, x := range []struct{ name, step, status, ctype, body, want, at string }{
		{"certo", get + " }", "200", "application/json", `{"id":7,"item":"x","quantity":1,"note":null}`, "", ""},
		{"campo errado", get + " }", "200", "application/json", `{"id":7,"item":"x","quantity":"1"}`, "body.quantity", ""},
		{"resposta compartilhada", get + ", expect { status: 404 } }", "404", "application/json", `{}`, "body.title", ""},
		{"status fora", get + ", expect { status: 302 } }", "302", "", ``, "302", ""},
		{"cria", create + " }", "201", "application/json", `{"id":1,"item":"x","quantity":1}`, "", ""},
		{"não é JSON", create + " }", "201", "text/html", `<p>`, "content-type", ""},
		{"dica do corpo", `api.createOrder { url: base + "/v1", query.tenant: "north", body: { item: "x" }, expect { status: 201 } }`, "400", "application/json", `{"title":"no"}`, "without `body.quantity`", ""},
		{"dica do login", create + ", expect { status: 201 } }", "401", "application/json", `{}`, "bearer", "[{ token: [] }]"},
		{"dica do prefixo", `api.sendPhoto { url: base, multipart: { photo: "x" }, expect { status: 200 } }`, "404", "application/json", `{"title":"x"}`, "/v1", "/v1"},
		{"form", `api.login { url: base, form: { user: "ana", age: 3 } }`, "204", "", "", "", ""},
		{"texto", `api.sendPhoto { url: base, multipart: { photo: "x" } }`, "200", "text/plain", "ok", "", ""},
		{"forma do form", `http { get: base, expect { body: api.login.request } }`, "200", "application/json", `{"user":"an"}`, "body.user", ""},
		{"forma do corpo", `http { get: base, expect { body: api.createOrder.request } }`, "200", "application/json", `{"item":"x","quantity":0}`, "body.quantity", ""},
		{"forma da resposta", `http { get: base, expect { body: api.createOrder.response.201 } }`, "200", "application/json", `{"item":"x","quantity":1}`, "body.id", ""},
		{"fake", `let sent = [fake(api.createOrder.request), fake(api.login.request), fake(api.getOrder.response.200)]
http { get: base, expect { status: 200 } }`, "200", "application/json", `{}`, "", ""},
	} {
		var asked [2]string
		var failed [2][]string
		for i, src := range []string{swagger2, openapi3} {
			r, out := contractRunWith(t, src, x.step, func(w http.ResponseWriter, r *http.Request) {
				b, _ := io.ReadAll(r.Body)
				if !strings.HasPrefix(r.Header.Get("content-type"), "multipart/") { // a divisa é sorteada
					asked[i] = r.Method + " " + r.URL.String() + " " + r.Header.Get("content-type") + " " + string(b)
				}
				if x.ctype != "" {
					w.Header().Set("content-type", x.ctype)
				}
				code, _ := strconv.Atoi(x.status)
				w.WriteHeader(code)
				io.WriteString(w, x.body)
			})
			for _, s := range r.Suites[0].Scenarios[0].Steps {
				for _, f := range s.Failures {
					if x.at != "" && i == 0 {
						want := "api.yaml:" + strconv.Itoa(1+strings.Count(swagger2[:strings.Index(swagger2, x.at)], "\n"))
						if !regexp.MustCompile(regexp.QuoteMeta(want) + `\b`).MatchString(f.Hint) {
							t.Errorf("%s: a dica devia apontar %s: %s", x.name, want, f.Hint)
						}
					}
					failed[i] = append(failed[i], f.Code, f.Path, f.Expected, f.Actual, f.Message, regexp.MustCompile(`\S*api.yaml(:\d+)?`).ReplaceAllString(f.Hint, "api.yaml"))
				}
			}
			if ok := r.Status == "passed"; ok != (x.want == "") || !strings.Contains(out, x.want) {
				t.Errorf("%s %d:\n%s", x.name, i, out)
			}
		}
		if asked[0] != asked[1] || !reflect.DeepEqual(failed[0], failed[1]) {
			t.Errorf("%s:\n%q\n%q", x.name, []any{asked[0], failed[0]}, []any{asked[1], failed[1]})
		}
		if x.name == "certo" && !strings.Contains(asked[0], "ids=1,2&") && !strings.Contains(asked[0], "ids=1%2C2") {
			t.Error(asked[0])
		}
	}
}

// O que um Swagger 2.0 guarda em outro arquivo não é convertido: melhor avisar que parecer conferido.
func TestSwagger2InPieces(t *testing.T) {
	dir := t.TempDir()
	for name, src := range map[string]string{
		"api.yaml": "swagger: '2.0'\npaths:\n  /a:\n    post:\n      operationId: add\n      parameters:\n        - { $ref: 'p.yaml#/Body' }\n      responses:\n        200: { $ref: 'p.yaml#/Ok' }\n  /b: { get: { operationId: b, responses: { 200: { description: ok, schema: { $ref: 'p.yaml#/Item' } } } } }\n  /c: { $ref: 'p.yaml#/C' }\n",
		"p.yaml":   "Body: { in: body, name: b, schema: { type: object } }\nOk: { description: ok, schema: { type: object } }\nItem: { type: object, required: [x], properties: { x: { type: string, x-nullable: true } } }\nC: { get: { operationId: c, responses: { 200: { description: ok, schema: { type: object } } } } }\n",
		"t.soyyo":  "use \"api.yaml\" as api\nscenario \"x\" {\n  api.add { url: \"http://a\", body: {} }\n  api.b { url: \"http://a\" }\n  api.c { url: \"http://a\" }\n}\n",
	} {
		os.WriteFile(filepath.Join(dir, name), []byte(src), 0o644)
	}
	_, probs, err := load([]string{filepath.Join(dir, "t.soyyo")})
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, p := range probs {
		got = append(got, p.Code+" "+filepath.Base(p.File)+":"+strconv.Itoa(p.Line))
	}
	slices.Sort(got)
	if want := []string{"contract.elsewhere api.yaml:7", "contract.elsewhere api.yaml:9", "contract.elsewhere p.yaml:4"}; !slices.Equal(got, want) {
		t.Errorf("deu %q, e devia dar %q", got, want)
	}
}
