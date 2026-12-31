package i18n

import (
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"testing"
)

var param = regexp.MustCompile(`\{[a-z_]+\}`)

func params(s string) []string {
	l := param.FindAllString(s, -1)
	sort.Strings(l)
	return slices.Compact(l)
}

// Todo idioma tem exatamente as mesmas chaves, com os mesmos parâmetros.
func TestCatalogsMatch(t *testing.T) {
	base := locales[Default]
	for tag, l := range locales {
		for k, x := range base.errors {
			y, ok := l.errors[k]
			if !ok {
				t.Errorf("%s: falta o erro %s", tag, k)
				continue
			}
			// Exemplos dentro do texto podem mudar de nome entre idiomas; só contam os parâmetros usados no código.
			if a, b := params(x.Message), params(y.Message); !slices.Equal(a, b) {
				t.Errorf("%s: %s: parâmetros da mensagem %v, no inglês %v", tag, k, b, a)
			}
			if a, b := params(x.Hint), params(y.Hint); !slices.Equal(a, b) {
				t.Errorf("%s: %s: parâmetros da dica %v, no inglês %v", tag, k, b, a)
			}
		}
		for k, x := range base.ui {
			y, ok := l.ui[k]
			if !ok {
				t.Errorf("%s: falta o rótulo %s", tag, k)
			} else if a, b := params(x), params(y); !slices.Equal(a, b) {
				t.Errorf("%s: %s: parâmetros %v, no inglês %v", tag, k, b, a)
			}
		}
		if len(l.errors) != len(base.errors) || len(l.ui) != len(base.ui) {
			t.Errorf("%s tem chaves que não existem em inglês", tag)
		}
		for _, a := range []string{"guide.md", "usage.txt", "starter.soyyo"} {
			if asset(tag, a) == "" {
				t.Errorf("%s/%s está vazio", tag, a)
			}
		}
	}
}

// A regra do projeto: todo erro diz o que houve e o que fazer, em frases curtas e sem jargão de compilador.
func TestEveryErrorIsHelpful(t *testing.T) {
	jargon := regexp.MustCompile(`(?i)\b(token|lexer|parser|AST|nil|EOF|panic|identifier|identificador|expression expected|unexpected token|invalid syntax|sintaxe inválida)\b`)
	for tag, l := range locales {
		for k, x := range l.errors {
			switch {
			case x.Message == "":
				t.Errorf("%s: %s não tem mensagem", tag, k)
			case x.Hint == "":
				t.Errorf("%s: %s não tem dica: diga o que a pessoa deve fazer", tag, k)
			case x.Hint == x.Message:
				t.Errorf("%s: %s: a dica repete a mensagem", tag, k)
			case k != "http.auth" && jargon.MatchString(x.Message+" "+x.Hint):
				t.Errorf("%s: %s usa jargão: %s", tag, k, jargon.FindString(x.Message+" "+x.Hint))
			case endsInDot(x.Message) || endsInDot(x.Hint):
				t.Errorf("%s: %s termina com ponto; o resto não termina", tag, k)
			case len([]rune(x.Message)) > 120:
				t.Errorf("%s: %s: mensagem longa demais (%d); mova parte para a dica", tag, k, len([]rune(x.Message)))
			}
		}
	}
}

func endsInDot(s string) bool { return strings.HasSuffix(s, ".") && !strings.HasSuffix(s, "...") }

// As chaves usadas no código existem, as que existem são usadas, e nenhum texto ficou fora do catálogo.
func TestCodeAndCatalogAgree(t *testing.T) {
	used := map[string]bool{}
	accents := regexp.MustCompile(`[áéíóúãõçâêôàÁÉÍÓÚÃÕÇ]`)
	allowed := []string{"La garantía soy yo."} // a assinatura é igual em todo idioma
	keyFuncs := map[string]int{"E": 0, "T": 0, "N": 0, "fail": 1, "NewDiag": 1, "err": 1, "warn": 1, "miss": 0}
	err := filepath.WalkDir("../..", func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() && slices.Contains([]string{"node_modules", ".git", "examples", "dist", "testdata", "target", "grammars"}, d.Name()) { // em grammars, o Zed guarda uma cópia antiga do repositório
			return filepath.SkipDir
		}
		if !strings.HasSuffix(p, ".go") || strings.HasSuffix(p, "_test.go") {
			return nil
		}
		f, err := parser.ParseFile(token.NewFileSet(), p, nil, 0)
		if err != nil {
			return err
		}
		ast.Inspect(f, func(n ast.Node) bool {
			switch x := n.(type) {
			case *ast.BasicLit:
				if x.Kind == token.STRING {
					s, _ := strconv.Unquote(x.Value)
					used[s] = true
					if accents.MatchString(s) && !slices.Contains(allowed, s) {
						t.Errorf("%s: texto fora do catálogo: %s", p, s)
					}
				}
			case *ast.CallExpr:
				name := ""
				switch f := x.Fun.(type) {
				case *ast.Ident:
					name = f.Name
				case *ast.SelectorExpr:
					name = f.Sel.Name
				}
				i, ok := keyFuncs[name]
				if !ok || i >= len(x.Args) {
					return true
				}
				l, ok := x.Args[i].(*ast.BasicLit)
				if !ok || l.Kind != token.STRING {
					return true
				}
				k, _ := strconv.Unquote(l.Value)
				if !strings.Contains(k, ".") || strings.ContainsAny(k, " /%") {
					return true
				}
				_, isErr := locales[Default].errors[k]
				_, isUI := locales[Default].ui[k]
				_, isN := locales[Default].ui[k+".other"]
				if !isErr && !isUI && !isN {
					t.Errorf("%s: a chave %q não existe no catálogo", p, k)
				}
			}
			return true
		})
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	for k := range locales[Default].errors {
		if !used[k] {
			t.Errorf("o erro %s não é usado", k)
		}
	}
	page, _ := os.ReadFile("../report/report.html")
	dynamic := []string{"what.", "kind.", "action.", "type.", "function.", "keyword.", "field.", "pg.hint.", "mysql.hint.", "sqlite.hint.", "redis.hint.", "mongo.hint."} // chaves montadas em tempo de execução
	for k := range locales[Default].ui {
		k = strings.TrimSuffix(strings.TrimSuffix(k, ".one"), ".other")
		h, isHTML := strings.CutPrefix(k, "html.")
		if used[k] || slices.ContainsFunc(dynamic, func(p string) bool { return strings.HasPrefix(k, p) }) || isHTML && strings.Contains(string(page), "'"+h+"'") {
			continue
		}
		t.Errorf("o rótulo %s não é usado", k)
	}
}

func TestMatchAndFallback(t *testing.T) {
	for in, want := range map[string]string{"pt_BR.UTF-8": "pt-BR", "pt": "pt-BR", "PT-br": "pt-BR", "en-US": "en", "en": "en", "fr": "", "": ""} {
		if g, _ := Match(in); g != want {
			t.Errorf("%q deu %q, queria %q", in, g, want)
		}
	}
	if Lang() != "en" {
		t.Error("o padrão precisa ser inglês")
	}
	if Set("xx") == nil {
		t.Error("idioma inexistente deveria dar erro")
	}
}

func TestFill(t *testing.T) {
	// Um valor que contém outro marcador não pode ser expandido de novo.
	if g := fill("{a} {b} ${x} { ... }", []any{"a", "{b}", "b", 2}); g != "{b} 2 ${x} { ... }" {
		t.Error(g)
	}
}
