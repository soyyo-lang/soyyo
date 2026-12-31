package lsp

import (
	"errors"
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strings"

	"github.com/soyyo-lang/soyyo/internal/i18n"
	"github.com/soyyo-lang/soyyo/internal/lang"
)

var (
	plainRE = regexp.MustCompile(`^[\p{L}_][\p{L}\p{N}_]*$`)
	fieldRE = regexp.MustCompile(`^[^"'\\$\s0-9][^"'\\$\n]*$`)
)

// text devolve o arquivo como o editor o vê.
func (s *server) text(path string) *doc {
	if d := s.byPath(path); d != nil {
		return d
	}
	b, err := os.ReadFile(path)
	if err != nil {
		return nil
	}
	return &doc{uri: toURI(path), path: path, text: string(b)}
}

// workspace lista os .soyyo que podem usar um nome de path.
func (s *server) workspace(path string) (out []string) {
	inside := false
	for _, r := range s.roots {
		out = append(out, soyyoFiles(r, true)...)
		inside = inside || within(path, r)
	}
	if !inside { // arquivo solto: só a pasta dele, para não percorrer o disco
		out = append(out, soyyoFiles(filepath.Dir(path), false)...)
	}
	for _, d := range s.docs {
		if strings.HasPrefix(d.uri, "file:") && !d.gone {
			out = append(out, filepath.Clean(d.path))
		}
	}
	slices.Sort(out)
	return slices.Compact(out)
}

func within(path, dir string) bool {
	r, err := filepath.Rel(dir, path)
	return err == nil && r != ".." && !strings.HasPrefix(r, ".."+string(filepath.Separator))
}

// under acha o nome sob o cursor e o trecho que ele ocupa.
func (s *server) under(d *doc, p position) (*index, *name, rng, error) {
	path := filepath.Clean(d.path)
	x := newIndex(append(s.workspace(path), path), s.reg, s.read)
	if err := x.broken[path]; err != nil {
		return nil, nil, rng{}, brokenFile(path, err)
	}
	off := d.offset(p)
	for at, n := range x.names {
		if at.path != path || at.line != p.Line+1 {
			continue
		}
		from := d.langOff(lang.Pos{Line: at.line, Col: at.col})
		to := from + len(written(d.text[from:]))
		if off < from || off > to {
			continue
		}
		g := n.root()
		if slices.Contains(g.file, at) {
			return nil, nil, rng{}, i18n.E("rename.file_name", "path", strings.Trim(d.text[from:to], `"'`))
		}
		r := rng{d.pos(from), d.pos(to)}
		if d.text[from] == '"' || d.text[from] == '\'' {
			r = rng{d.pos(from + 1), d.pos(to - 1)}
		}
		if g.owned {
			return nil, nil, rng{}, i18n.E("rename.owned", "name", g.text)
		}
		if i := slices.IndexFunc(g.at, func(a site) bool { return lang.IsSchema(a.path) }); i >= 0 {
			return nil, nil, rng{}, i18n.E("rename.schema", "name", g.text, "file", filepath.Base(g.at[i].path))
		}
		switch {
		case !g.declared:
			return nil, nil, rng{}, i18n.E("rename.outside", "name", g.text)
		}
		return x, g, r, nil
	}
	if t := s.target(d, p); t != nil && t.path != "" && t.pos.Line == 1 && t.pos.Col == 1 {
		return nil, nil, rng{}, i18n.E("rename.file_name", "path", filepath.Base(t.path))
	}
	return nil, nil, rng{}, i18n.E("rename.not_a_name")
}

// written é o nome como está escrito, com as aspas.
func written(s string) string {
	if s != "" && (s[0] == '"' || s[0] == '\'') {
		if n := strings.IndexByte(s[1:], s[0]); n >= 0 {
			return s[:n+2]
		}
	}
	return wordRE.FindString(s)
}

func brokenFile(path string, err error) error {
	line := 1
	var d *lang.Diag
	if errors.As(err, &d) {
		line = d.Line
	}
	return i18n.E("rename.broken_file", "file", filepath.Base(path), "line", line)
}

// explain junta o que houve e o que fazer: o editor mostra uma frase só.
func explain(err error) string {
	var e *i18n.Error
	if errors.As(err, &e) && e.Hint != "" {
		return e.Text + ". " + e.Hint
	}
	return err.Error()
}

func (s *server) prepareRename(d *doc, p position) (any, error) {
	_, n, r, err := s.under(d, p)
	if err != nil {
		return nil, err
	}
	return map[string]any{"range": r, "placeholder": n.text}, nil
}

func (s *server) rename(d *doc, p position, to string) (any, error) {
	x, n, _, err := s.under(d, p)
	if err != nil {
		return nil, err
	}
	if to == n.text {
		return map[string]any{"changes": map[string]any{}}, nil
	}
	edits, err := s.plan(x, n, to)
	if err != nil {
		return nil, err
	}
	return s.changes(edits), nil
}

// change troca o trecho [from, to) de um arquivo.
type change struct {
	from, to int
	text     string
	name     int // onde o nome começa dentro de text
	at       site
}

func (s *server) changes(edits map[string][]change) any {
	out := map[string][]textEdit{}
	for p, l := range edits {
		d := s.text(p)
		for _, c := range l {
			out[d.uri] = append(out[d.uri], textEdit{rng{d.pos(c.from), d.pos(c.to)}, c.text})
		}
	}
	return map[string]any{"changes": out}
}

// plan monta as trocas e confere o resultado: os arquivos trocados são lidos de novo, e os mesmos
// lugares, nem um a mais nem a menos, precisam continuar sendo o mesmo nome.
func (s *server) plan(x *index, n *name, to string) (map[string][]change, error) {
	if n.word && !plainRE.MatchString(to) || !n.word && !fieldRE.MatchString(to) {
		return nil, i18n.E("rename.bad_name", "name", to)
	}
	edits := map[string][]change{}
	docs := map[string]*doc{}
	for _, a := range n.at {
		d := docs[a.path]
		if d == nil {
			if d = s.text(a.path); d == nil {
				return nil, i18n.E("rename.broken_file", "file", filepath.Base(a.path), "line", a.line)
			}
			docs[a.path] = d
		}
		from := d.langOff(lang.Pos{Line: a.line, Col: a.col})
		old := written(d.text[from:])
		c := change{from: from, to: from + len(old), text: to, at: a}
		switch {
		case slices.Contains(n.file, a): // use "lib/auth.soyyo" ganha um as
			c.from, c.text, c.name = c.to, " as "+to, 4
		case old != "" && !plainRE.MatchString(old):
			c.text = old[:1] + to + old[:1]
		case !plainRE.MatchString(to):
			c.text = `"` + to + `"`
		}
		edits[a.path] = append(edits[a.path], c)
	}
	for p, err := range x.broken { // um arquivo com erro pode usar o nome sem que dê para ver
		if d := s.text(p); d != nil && strings.Contains(d.text, n.text) {
			for q := range edits {
				if q != p && strings.Contains(d.text, filepath.Base(q)) {
					return nil, brokenFile(p, err)
				}
			}
		}
	}
	after, want := map[string]string{}, map[site]site{}
	for p, l := range edits {
		sort.Slice(l, func(i, j int) bool { return l[i].from < l[j].from })
		var b strings.Builder
		last := 0
		var at []int
		for _, c := range l {
			b.WriteString(docs[p].text[last:c.from])
			at = append(at, b.Len()+c.name)
			b.WriteString(c.text)
			last = c.to
		}
		b.WriteString(docs[p].text[last:])
		after[p] = b.String()
		for i, c := range l {
			want[siteAt(p, after[p], at[i])] = c.at
		}
	}
	y := newIndex(slices.Collect(maps.Keys(x.files)), s.reg, func(p string) ([]byte, error) {
		if t, ok := after[p]; ok {
			return []byte(t), nil
		}
		return s.read(p)
	})
	conflict := func(a site) error {
		return i18n.E("rename.conflict", "name", to, "file", filepath.Base(a.path), "line", a.line)
	}
	for p, l := range edits {
		if y.files[p] == nil {
			return nil, conflict(l[0].at)
		}
	}
	var g *name
	for a, before := range want {
		m := y.names[a]
		if m == nil || g != nil && m.root() != g {
			return nil, conflict(before)
		}
		g = m.root()
	}
	for _, a := range g.at {
		if _, ok := want[a]; !ok {
			return nil, conflict(a)
		}
	}
	for p := range edits {
		had := map[string]int{}
		for _, q := range lang.CheckFile(x.files[p], s.reg) {
			had[q.Code]++
		}
		for _, q := range lang.CheckFile(y.files[p], s.reg) {
			if had[q.Code]--; had[q.Code] < 0 {
				return nil, i18n.E("rename.new_error", "name", to, "message", q.Msg)
			}
		}
	}
	return edits, nil
}

func siteAt(path, text string, off int) site {
	s := strings.LastIndexByte(text[:off], '\n') + 1
	return site{path, strings.Count(text[:off], "\n") + 1, len([]rune(text[s:off])) + 1}
}

// ---- renomear ou mover arquivos ----

// moveFiles corrige os caminhos escritos nos arquivos antes de o editor mover arquivos ou pastas.
func (s *server) moveFiles(moves map[string]string) any {
	moved := func(p string) string {
		for old, to := range moves {
			if p == old {
				return to
			}
			if within(p, old) {
				return filepath.Join(to, strings.TrimPrefix(p, old))
			}
		}
		return p
	}
	var files []string
	for old := range moves {
		files = append(files, s.workspace(old)...)
	}
	slices.Sort(files)
	files = slices.Compact(files)
	edits := map[string][]change{}
	var x *index
	for _, p := range files {
		d := s.text(p)
		if d == nil {
			continue
		}
		toks, _ := lang.LexTolerant(d.text, lang.Pos{Line: 1, Col: 1})
		for _, r := range pathsIn(toks) {
			from := d.langOff(r.pos)
			full := target(p, r.path)
			if _, err := os.Stat(full); err != nil {
				continue // um caminho que não existe hoje não é nosso para corrigir
			}
			to := moved(full)
			if to == full && filepath.Dir(moved(p)) == filepath.Dir(p) {
				continue
			}
			w := filepath.ToSlash(to)
			if !filepath.IsAbs(filepath.FromSlash(r.path)) {
				rel, err := filepath.Rel(filepath.Dir(moved(p)), to)
				if err != nil { // outro disco do Windows
					rel = to
				}
				w = filepath.ToSlash(rel)
				if strings.HasPrefix(r.path, "./") && !strings.HasPrefix(w, "../") {
					w = "./" + w
				}
			}
			if w != r.path && target(moved(p), r.path) != to {
				from += r.skip + 1
				edits[p] = append(edits[p], change{from: from, to: from + len(r.path), text: w})
			}
			old, now := strings.TrimSuffix(filepath.Base(full), filepath.Ext(full)), strings.TrimSuffix(filepath.Base(to), filepath.Ext(to))
			if !r.use || r.named || old == now || !plainRE.MatchString(old) {
				continue
			}
			// O nome do módulo vem do arquivo: troca auth.login por conta.login ou, se não der, mantém com as.
			if x == nil {
				x = newIndex(files, s.reg, s.read)
			}
			at := site{p, r.pos.Line, r.pos.Col}
			var more map[string][]change
			if n := x.names[at]; n != nil && plainRE.MatchString(now) {
				more, _ = s.plan(x, n.root(), now)
			}
			if more == nil {
				end := d.langOff(r.pos) + len(r.path) + 2
				more = map[string][]change{p: {{from: end, to: end, text: " as " + old}}}
			}
			for q, l := range more {
				for _, c := range l {
					if c.at != at {
						edits[q] = append(edits[q], c)
					}
				}
			}
		}
	}
	if len(edits) == 0 {
		return nil
	}
	return s.changes(edits)
}

type pathRef struct {
	path  string
	pos   lang.Pos
	skip  int  // o @ do multipart
	use   bool // use "..."
	named bool // use "..." as nome
}

// pathsIn acha os caminhos de arquivo escritos por inteiro, também dentro de ${}. Trabalha com
// palavras soltas, e não com a árvore, para valer em arquivos com erro.
func pathsIn(toks []lang.Token) (out []pathRef) {
	var open []string // o que abriu cada bloco: multipart, proto, cmd
	for i, t := range toks {
		before := func(n int) lang.Token {
			if i-n < 0 {
				return lang.Token{}
			}
			return toks[i-n]
		}
		if isOp(t, "{", "[", "(") {
			k := before(1)
			if isOp(k, ":", "=") {
				k = before(2)
			}
			open = append(open, k.Text)
			continue
		}
		if isOp(t, "}", "]", ")") && len(open) > 0 {
			open = open[:len(open)-1]
			continue
		}
		if t.Kind != lang.STRING {
			continue
		}
		for _, p := range t.Parts {
			if p.Expr != "" {
				in, _ := lang.LexTolerant(p.Expr, p.Pos)
				out = append(out, pathsIn(in)...)
			}
		}
		if len(t.Parts) != 1 || t.Parts[0].Expr != "" || len(t.Text) != len(t.Parts[0].Lit)+2 || strings.Contains(t.Text, `\`) {
			continue
		}
		in := ""
		if len(open) > 0 {
			in = open[len(open)-1]
		}
		w := pathRef{path: t.Parts[0].Lit, pos: t.Pos}
		value := isOp(before(1), ":", "=")
		dotted := strings.HasPrefix(w.path, "./") || strings.HasPrefix(w.path, "../")
		switch {
		case len(open) == 0 && isID(before(1), "use"):
			w.use, w.named = true, i+1 < len(toks) && isID(toks[i+1], "as")
		case in == "file" && isOp(before(1), "("):
		case in == "proto" || value && isID(before(2), "proto", "dir"):
		case in == "multipart" && value && strings.HasPrefix(w.path, "@"):
			w.path, w.skip = w.path[1:], 1
		case dotted && (in == "cmd" && isOp(before(1), "[") || len(open) == 0 && value && isID(before(3), "plugin")):
		default:
			continue
		}
		out = append(out, w)
	}
	return
}
