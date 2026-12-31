package lang

import (
	"encoding/json/jsontext"
	"errors"
	"math"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"

	"go.yaml.in/yaml/v4"
)

// Um esquema em YAML vira JSON ao ser lido, e o tradutor não sabe a diferença. place guarda de onde veio cada parte.

type place struct{ off, line, col int }

const (
	maxYAML     = 16 << 20 // a árvore ocupa umas 11 vezes o arquivo
	yamlGrowth  = 8 << 20  // âncoras repetem partes: um arquivo pequeno pode virar gigabytes
	maxYAMLDeep = 500
)

func isYAML(path string) bool {
	e := strings.ToLower(filepath.Ext(path))
	return e == ".yaml" || e == ".yml"
}

type yamlReader struct {
	path   string
	out    []byte
	places []place
	max    int
	open   map[*yaml.Node]bool // para achar uma âncora que cita a si mesma
}

func (y *yamlReader) at(n *yaml.Node) Pos { return Pos{File: y.path, Line: n.Line, Col: n.Column} }

func (d *schemaDoc) fromYAML() *Diag {
	if len(d.src) > maxYAML {
		return NewDiag(Pos{File: d.path, Line: 1, Col: 1}, "schema.too_big", "max", "16 MB")
	}
	var n yaml.Node
	if err := yaml.Load(d.src, &n, yaml.WithV4Defaults()); err != nil {
		return yamlError(d.path, string(d.src), err)
	}
	if n.Kind == yaml.DocumentNode && len(n.Content) == 1 {
		n = *n.Content[0]
	}
	y := &yamlReader{path: d.path, max: 4*len(d.src) + yamlGrowth, open: map[*yaml.Node]bool{}}
	if bad := y.value(&n, 0); bad != nil {
		return bad
	}
	d.src, d.places = y.out, y.places
	return nil
}

func (y *yamlReader) mark(n *yaml.Node) {
	y.places = append(y.places, place{len(y.out), n.Line, n.Column})
}

func (y *yamlReader) text(s string) {
	y.out, _ = jsontext.AppendQuote(y.out, strings.ToValidUTF8(s, "\uFFFD"))
}

func (y *yamlReader) value(n *yaml.Node, depth int) *Diag {
	if depth > maxYAMLDeep {
		return NewDiag(y.at(n), "schema.yaml_deep", "max", maxYAMLDeep)
	}
	if len(y.out) > y.max {
		return NewDiag(y.at(n), "schema.yaml_expands", "max", strconv.Itoa(y.max>>20)+" MB")
	}
	if n.Kind == yaml.AliasNode {
		if y.open[n.Alias] {
			return NewDiag(y.at(n), "schema.yaml_loop", "name", n.Value)
		}
		return y.value(n.Alias, depth+1)
	}
	if n.Anchor != "" {
		y.open[n] = true
		defer delete(y.open, n)
	}
	y.mark(n)
	switch n.Kind {
	case yaml.MappingNode:
		l, bad := y.pairs(n, 0)
		if bad != nil {
			return bad
		}
		y.out = append(y.out, '{')
		for i, p := range l {
			if i > 0 {
				y.out = append(y.out, ',')
			}
			y.mark(p.key)
			y.text(p.name)
			y.out = append(y.out, ':')
			if bad := y.value(p.val, depth+1); bad != nil {
				return bad
			}
		}
		y.out = append(y.out, '}')
	case yaml.SequenceNode:
		y.out = append(y.out, '[')
		for i, x := range n.Content {
			if i > 0 {
				y.out = append(y.out, ',')
			}
			if bad := y.value(x, depth+1); bad != nil {
				return bad
			}
		}
		y.out = append(y.out, ']')
	default:
		return y.scalar(n)
	}
	return nil
}

type yamlPair struct {
	key  *yaml.Node
	name string // 200: e "200": são o mesmo campo
	val  *yaml.Node
	own  bool // escrito ali, e não trazido por <<
}

// pairs são os campos de um objeto, já com os que <<: *ancora traz. O que está escrito ali vence.
func (y *yamlReader) pairs(n *yaml.Node, depth int) (out []yamlPair, bad *Diag) {
	at := map[string]int{}
	add := func(p yamlPair) *Diag {
		i, old := at[p.name]
		switch {
		case !old:
			at[p.name] = len(out)
			out = append(out, p)
		case p.own && out[i].own:
			return NewDiag(y.at(p.key), "schema.twice", "name", p.name, "line", out[i].key.Line)
		case p.own:
			out[i] = p
		}
		return nil
	}
	for i := 0; i+1 < len(n.Content); i += 2 {
		k, v := n.Content[i], n.Content[i+1]
		if k.Kind == yaml.AliasNode {
			k = k.Alias
		}
		if k.Kind != yaml.ScalarNode {
			return nil, NewDiag(y.at(n.Content[i]), "schema.yaml_key")
		}
		if k.ShortTag() != "!!merge" {
			if bad := add(yamlPair{k, k.Value, v, true}); bad != nil {
				return nil, bad
			}
			continue
		}
		from := []*yaml.Node{v}
		if v.Kind == yaml.SequenceNode {
			from = v.Content
		}
		for _, x := range from {
			m := x
			if m.Kind == yaml.AliasNode {
				m = m.Alias
			}
			if m.Kind != yaml.MappingNode {
				return nil, NewDiag(y.at(x), "schema.yaml_merge")
			}
			if y.open[m] || depth > maxYAMLDeep {
				return nil, NewDiag(y.at(x), "schema.yaml_loop", "name", x.Value)
			}
			y.open[m] = true
			l, bad := y.pairs(m, depth+1)
			delete(y.open, m)
			if bad != nil {
				return nil, bad
			}
			for _, p := range l {
				p.own = false
				add(p)
			}
		}
	}
	return out, nil
}

var zerosRE = regexp.MustCompile(`^([-+]?)0+([0-9]+)$`)

func (y *yamlReader) scalar(n *yaml.Node) *Diag {
	switch tag := n.ShortTag(); tag {
	case "!!str", "!!timestamp", "!!binary": // 2020-01-01 continua texto
		y.text(n.Value)
	case "!!null":
		y.out = append(y.out, "null"...)
	case "!!bool", "!!int", "!!float":
		if jsontext.Value(n.Value).IsValid() && n.Value[0] != '"' {
			y.out = append(y.out, n.Value...)
			return nil
		}
		if m := zerosRE.FindStringSubmatch(n.Value); m != nil { // 010 é dez; a biblioteca leria oito
			y.out = append(y.out, strings.TrimPrefix(m[1], "+")+m[2]...)
			return nil
		}
		var v any
		if err := n.Decode(&v); err != nil {
			return NewDiag(y.at(n), "schema.yaml_number", "value", n.Value)
		}
		switch x := v.(type) {
		case bool:
			y.out = strconv.AppendBool(y.out, x)
		case int:
			y.out = strconv.AppendInt(y.out, int64(x), 10)
		case int64:
			y.out = strconv.AppendInt(y.out, x, 10)
		case uint64:
			y.out = strconv.AppendUint(y.out, x, 10)
		case float64:
			if math.IsInf(x, 0) || math.IsNaN(x) {
				return NewDiag(y.at(n), "schema.yaml_number", "value", n.Value)
			}
			y.out = strconv.AppendFloat(y.out, x, 'g', -1, 64)
		default:
			return NewDiag(y.at(n), "schema.yaml_number", "value", n.Value)
		}
	default:
		return NewDiag(y.at(n), "schema.yaml_tag", "tag", tag)
	}
	return nil
}

// placed acha de onde veio uma posição do JSON.
func (d *schemaDoc) placed(p int) Pos {
	i := sort.Search(len(d.places), func(i int) bool { return d.places[i].off > p })
	if i == 0 {
		return Pos{File: d.path, Line: 1, Col: 1}
	}
	return Pos{File: d.path, Line: d.places[i-1].line, Col: d.places[i-1].col}
}

// yamlError troca o jargão da biblioteca pelo engano mais provável.
func yamlError(path, src string, err error) *Diag {
	p := Pos{File: path, Line: 1, Col: 1}
	var e *yaml.LoadError
	if !errors.As(err, &e) {
		return NewDiag(p, "schema.not_yaml")
	}
	mark := func(m yaml.Mark) Pos {
		return Pos{File: path, Line: max(m.Line, 1), Col: max(m.Column, 1)}
	}
	p = mark(e.Mark)
	line := ""
	if l := strings.Split(src, "\n"); p.Line <= len(l) {
		line = l[p.Line-1]
	}
	has := func(s string) bool { return strings.Contains(e.Message, s) }
	switch {
	case has("no documents"):
		return NewDiag(p, "schema.empty")
	case has("found multiple"):
		return NewDiag(p, "schema.yaml_documents")
	case strings.HasPrefix(strings.TrimLeft(line, " "), "\t"):
		return NewDiag(p, "schema.yaml_tab")
	case has("unknown anchor"):
		name := e.Message
		if a := strings.Split(e.Message, "'"); len(a) > 1 {
			name = a[1]
		}
		return NewDiag(p, "schema.yaml_anchor", "name", name)
	case has("mapping values are not allowed"):
		return NewDiag(p, "schema.yaml_colon")
	case has("unexpected end of stream") && e.ContextMark.Line > 0:
		return NewDiag(mark(e.ContextMark), "schema.yaml_quote")
	case (has("',' or ']'") || has("',' or '}'")) && e.ContextMark.Line > 0:
		return NewDiag(mark(e.ContextMark), "schema.yaml_open")
	case has("did not find expected key") || has("did not find expected '-' indicator"):
		return NewDiag(p, "schema.yaml_indent")
	}
	return NewDiag(p, "schema.not_yaml")
}
