package engine

import (
	"encoding/hex"
	"unicode/utf8"

	"github.com/soyyo-lang/soyyo/internal/i18n"
	"github.com/soyyo-lang/soyyo/internal/lang"
)

// picker escolhe as mensagens que interessam a um consume, e lembra a que chegou mais perto para explicar a falta.
// Serve a toda ação de mensageria.
type picker struct {
	where   any
	count   int64
	read    int // as que não casaram
	closest string
	mm      []Mismatch
}

func newPicker(f *Object) (*picker, error) {
	p := &picker{where: f.M["where"], count: 1}
	if v, ok := f.M["count"]; ok {
		n, isInt := v.(int64)
		if !isInt || n < 0 {
			return nil, badField("count", v, "int", "count: 2")
		}
		p.count = n
	}
	return p, nil
}

func (p *picker) request() string {
	if p.where == nil {
		return ""
	}
	return "\nwhere: " + clip(Repr(p.where), 1000)
}

func (p *picker) match(m *Object) bool {
	if p.where == nil {
		return true
	}
	mm, _, lost := matchHidden(p.where, m, "", lang.Pos{})
	if len(mm) == 0 {
		return true
	}
	p.read++
	if p.mm == nil || len(mm) <= len(p.mm) {
		p.closest, p.mm = clip(Repr(m), 400), mm
		if lost {
			p.closest = clip(outline(m, 0), 400)
		}
	}
	return false
}

// explain acrescenta à falta de mensagens as que chegaram e não casaram.
func (p *picker) explain(e *i18n.Error) (*i18n.Error, bool) {
	if p.read == 0 {
		return e, false
	}
	e.Text += "\n" + i18n.T("messages.closest", "read", p.read, "message", p.closest)
	for i, m := range p.mm {
		if i == 3 {
			break
		}
		e.Text += "\n" + i18n.T("messages.differs", "path", m.Path, "want", m.Want, "got", m.Got)
	}
	return e.WithHint(i18n.T("messages.hint.no_match")), true
}

// payload: texto vai como está, null vai vazio, o resto vira JSON.
func payload(v any) (b []byte, isJSON bool, err error) {
	switch x := v.(type) {
	case nil:
		return nil, false, nil
	case string:
		return []byte(x), false, nil
	}
	b, err = marshal(v)
	return b, true, err
}

func messageValue(b []byte) any {
	v := messageText(b)
	if s, ok := v.(string); ok {
		if j, err := parseJSON([]byte(s)); err == nil {
			return j
		}
	}
	return v
}

func messageText(b []byte) any {
	if b == nil {
		return nil
	}
	if !utf8.Valid(b) {
		return `\x` + hex.EncodeToString(b)
	}
	return string(b)
}
