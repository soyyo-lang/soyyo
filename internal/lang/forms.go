package lang

import (
	"slices"
	"strings"
)

// As formas de uma operação: api.createOrder.request é o corpo do pedido, e api.createOrder.response.201, o da resposta 201.
// No módulo, cada uma é um let com o nome "createOrder.request", e o Select do teste passa a apontar para ele. Assim, quem
// percorre as formas não precisa saber de operações.

// chain separa api.createOrder.response.201 em api e nos Select, do primeiro ao último.
func chain(e Expr) (base *Ident, l []*Select) {
	for {
		switch x := e.(type) {
		case *Select:
			l = append(l, x)
			e = x.X
		case *Ident:
			slices.Reverse(l)
			return x, l
		default:
			return nil, nil
		}
	}
}

// formParts são as partes da forma que o teste escreveu: operação, request, ou operação, response, 201.
func (x *Select) formParts() []string {
	if x.form != nil {
		return x.form
	}
	_, l := chain(x)
	var out []string
	for _, s := range l {
		out = append(out, s.Name)
	}
	return out
}

func formName(parts []string) string { return strings.Join(parts, ".") }

// forms liga o que o arquivo f cita das formas de operações no módulo as. O que estiver errado fica em Forms, para o verificador
// apontar junto com os outros erros.
func (t *translator) forms(f *File, u *Use, doc *schemaDoc) {
	if !doc.whole {
		return
	}
	as := u.As
	var found []*Select
	f.exprs(func(e Expr) bool {
		if s, ok := e.(*Select); ok {
			if s.form != nil { // já ligado, em uma leitura anterior
				if id, ok := s.X.(*Ident); ok && id.Name == as {
					found = append(found, s)
				}
				return false
			}
			if id, l := chain(s); id != nil {
				if id.Name == as && len(l) > 1 {
					found = append(found, s)
				}
				return false
			}
		}
		return true
	})
	if len(found) == 0 {
		return
	}
	all := t.operations(doc)
	t.out.ops = all
	for _, s := range found {
		parts, at := s.formParts(), []Pos{s.Pos}
		target := s // o Select que termina na forma: depois dele pode vir um campo
		if s.form == nil {
			_, l := chain(s)
			at = nil
			for _, x := range l {
				at = append(at, x.Pos)
			}
			n := 2
			if parts[1] == "response" {
				n = 3
			}
			if len(parts) > n {
				parts, target = parts[:n], l[n-1]
			}
		} else {
			at = []Pos{s.Pos, s.Pos, s.Pos}
		}
		var ops []operation
		for _, o := range all {
			if _, ok := o.called(parts[0]); ok {
				ops = append(ops, o)
			}
		}
		if len(ops) == 0 && (slices.Contains(t.out.Members, parts[0]) || parts[1] != "request" && parts[1] != "response") {
			continue // um campo de um esquema, ou um nome que não existe
		}
		if d := t.form(u, target, parts, at, ops); d != nil {
			t.out.Forms = append(t.out.Forms, d)
			s.bad = true
		}
	}
}

// form define uma forma. O erro é do teste, e não do contrato.
func (t *translator) form(u *Use, s *Select, parts []string, at []Pos, ops []operation) *Diag {
	name := Dotted([]string{u.As, parts[0]})
	switch {
	case len(ops) == 0:
		return noOperation(u, t.out.ops, parts[0], at[0])
	case t.out.doc.api == "2.0":
		return NewDiag(at[0], "contract.swagger", "name", parts[0])
	case len(ops) > 1:
		return NewDiag(at[0], "contract.twice", "name", parts[0], "line", ops[0].at.Line, "example", Dotted([]string{u.As, ops[0].route()}))
	}
	forms := t.formsOf(ops[0])
	var have []string
	for _, x := range forms {
		have = append(have, name+"."+x.written())
	}
	if parts[1] != "request" && parts[1] != "response" {
		return NewDiag(at[1], "contract.form_part", "name", name, "part", parts[1], "forms", list(have)).Closest(parts[1], []string{"request", "response"})
	}
	if len(have) == 0 {
		return NewDiag(at[1], "contract.no_forms", "name", name)
	}
	if parts[1] == "response" && len(parts) == 2 {
		if forms[0].status == "" {
			have = have[1:]
		}
		if len(have) == 0 {
			return NewDiag(at[1], "contract.no_forms", "name", name+".response")
		}
		return NewDiag(at[1], "contract.which_status", "name", name, "forms", list(have))
	}
	want := formName(parts[1:])
	i := slices.IndexFunc(forms, func(x form) bool { return strings.EqualFold(x.name(), want) })
	if i < 0 {
		if parts[1] == "request" {
			return NewDiag(at[1], "contract.no_request", "name", name, "forms", list(have))
		}
		return NewDiag(at[2], "contract.no_answer", "name", name, "status", parts[2], "forms", list(have))
	}
	x := forms[i]
	was := t.mode
	t.mode = x.mode
	t.need = use{at[len(parts)-1], name + "." + x.written()}
	full := parts[0] + "." + x.name()
	if got := t.define(x.schema, full); got != full && !t.taken[full] { // o mesmo esquema, com outro nome
		t.taken[full] = true
		t.out.Vars = append(t.out.Vars, &VarDecl{Pos: x.at, Name: full, Val: &Ident{Pos: x.at, Name: got}})
	}
	t.drain()
	t.mode = was
	id, _ := chain(s)
	if s.form == nil {
		s.form = parts
		s.X, s.Name = id, full
	}
	return nil
}

// form é um corpo que o contrato descreve em uma operação.
type form struct {
	status string // "" no pedido
	mode   string
	kind   string // form ou multipart; "" para o corpo comum
	at     Pos
	schema node
}

func (x form) name() string {
	if x.status == "" {
		return "request"
	}
	return "response." + x.status
}

// written é o nome como se escreve no teste: 4XX precisa de aspas.
func (x form) written() string {
	if strings.HasSuffix(x.status, "XX") {
		return `response."` + x.status + `"`
	}
	return x.name()
}

func (t *translator) formsOf(o operation) (out []form) {
	kind := ""
	body := func(n node) (node, Pos, bool) {
		x, _ := t.deref(n)
		c, ok := x.get("content")
		if !ok {
			return node{}, Pos{}, false
		}
		rank := func(m member) int {
			switch typ := strings.ToLower(m.name); {
			case isJSON(typ):
				return 0
			case strings.HasPrefix(typ, "application/x-www-form-urlencoded"):
				return 1
			case strings.HasPrefix(typ, "multipart/"):
				return 2
			case strings.Contains(typ, "*"):
				return 3
			}
			return 4
		}
		l := c.val.members()
		slices.SortStableFunc(l, func(a, b member) int { return rank(a) - rank(b) })
		for _, m := range l {
			if s, ok := m.val.get("schema"); ok && rank(m) < 4 {
				kind = []string{"", "form", "multipart", ""}[rank(m)]
				return s.val, c.val.at(m.key), true
			}
		}
		return node{}, Pos{}, false
	}
	if b, ok := o.node.get("requestBody"); ok {
		if n, at, ok := body(b.val); ok {
			x := form{at: at, schema: n, kind: kind}
			if t.marks(o.node.doc, "readOnly") {
				x.mode = "request"
			}
			out = append(out, x)
		}
	}
	rs, _ := o.node.get("responses")
	if rs.val.doc == nil {
		return
	}
	for _, r := range rs.val.members() {
		if strings.HasPrefix(r.name, "x-") {
			continue
		}
		if n, at, ok := body(r.val); ok {
			x := form{status: strings.ToUpper(r.name), at: at, schema: n}
			if x.status == "DEFAULT" {
				x.status = "default"
			}
			if t.marks(o.node.doc, "writeOnly") {
				x.mode = "response"
			}
			out = append(out, x)
		}
	}
	return
}
