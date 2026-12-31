package main

import (
	"fmt"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"
)

var siteBlock = regexp.MustCompile("(?s)(?:<!-- (check|fails)(?:: (.*?))? -->\n)?```soyyo(?: \\[(.+?)\\])?\n(.*?)\n```")

var siteJSON = regexp.MustCompile("(?s)```json \\[(.+?)\\]\n(.*?)\n```") // um arquivo que o código usa

// O código das lições e receitas do site roda de verdade contra a loja de demonstração: quem copia não pode encontrar erro.
// Antes de um bloco, <!-- check --> só verifica (precisa de um serviço que não temos aqui), e <!-- fails: texto --> exige a falha.
func TestSite(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("as receitas usam sh")
	}
	tmp := t.TempDir()
	bin, api := filepath.Join(tmp, "soyyo"), filepath.Join(tmp, "api")
	for out, pkg := range map[string]string{bin: ".", api: "./examples/api"} {
		if b, err := exec.Command("go", "build", "-o", out, pkg).CombinedOutput(); err != nil {
			t.Fatalf("%v %s", err, b)
		}
	}
	l, _ := net.Listen("tcp", "127.0.0.1:0")
	addr := l.Addr().String()
	l.Close()
	shop := exec.Command(api, "-addr", addr)
	if err := shop.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { shop.Process.Kill(); shop.Wait() })
	for i := 0; ; i++ {
		if r, err := http.Get("http://" + addr + "/health"); err == nil {
			r.Body.Close()
			break
		} else if i > 100 {
			t.Fatal(err)
		}
		time.Sleep(50 * time.Millisecond)
	}

	count := map[string]int{}
	for _, lang := range []string{"en", "pt-BR"} {
		root := "site"
		if lang != "en" {
			root = "site/" + lang
		}
		dir := filepath.Join(tmp, lang) // a mesma pasta para todas as lições: umas usam arquivos das outras
		os.Mkdir(dir, 0o755)
		os.WriteFile(filepath.Join(dir, "catalog.json"), []byte("{}"), 0o644)
		contract, err := os.ReadFile("examples/api/openapi.yaml") // o que openapi.md manda baixar
		if err != nil {
			t.Fatal(err)
		}
		os.WriteFile(filepath.Join(dir, "openapi.yaml"), contract, 0o644)
		os.Mkdir(filepath.Join(dir, "schemas"), 0o755)
		for _, name := range []string{"customer.json", "cliente.json"} { // da página inicial
			os.WriteFile(filepath.Join(dir, "schemas", name), []byte(`{ "type": "object", "required": ["name"], "properties": { "name": { "type": "string" } } }`), 0o644)
		}
		pages, _ := filepath.Glob(root + "/learn/*.md")
		pages = append(pages, root+"/index.md", root+"/openapi.md", root+"/recipes.md", root+"/compare.md")
		type block struct{ page, mode, want, file string }
		var blocks []block
		for _, page := range pages {
			src, err := os.ReadFile(page)
			if err != nil {
				t.Fatal(err)
			}
			if regexp.MustCompile("`[^`\n]*\\{\\{").Match(src) {
				t.Errorf("%s: o VitePress apaga {{ }} de `código`; use <code v-pre>", page)
			}
			for _, m := range siteJSON.FindAllStringSubmatch(string(src), -1) {
				os.WriteFile(filepath.Join(dir, m[1]), []byte(m[2]+"\n"), 0o644)
			}
			for i, m := range siteBlock.FindAllStringSubmatch(string(src), -1) {
				b := block{page, m[1], m[2], m[3]}
				if b.file == "" {
					b.file = fmt.Sprintf("%s-%d.soyyo", strings.TrimSuffix(filepath.Base(page), ".md"), i)
				}
				if strings.HasSuffix(page, "index.md") {
					b.mode = "check"
				}
				code := strings.ReplaceAll(m[4], "127.0.0.1:8099", addr)
				if err := os.WriteFile(filepath.Join(dir, b.file), []byte(code+"\n"), 0o644); err != nil {
					t.Fatal(err)
				}
				blocks = append(blocks, b)
			}
		}
		for _, b := range blocks {
			count[lang]++
			cmd := "run"
			if b.mode == "check" {
				cmd = "check"
			}
			c := exec.Command(bin, "--lang", lang, cmd, filepath.Join(dir, b.file))
			c.Env = slices.DeleteFunc(os.Environ(), func(s string) bool {
				return strings.HasPrefix(s, "BASE_URL=") || strings.HasPrefix(s, "SHOP_PASSWORD=") || strings.HasPrefix(s, "DATABASE_URL=")
			})
			out, _ := c.CombinedOutput()
			switch code := c.ProcessState.ExitCode(); {
			case b.mode == "fails" && (code != 1 || !strings.Contains(string(out), b.want)):
				t.Errorf("%s (%s): devia falhar com %q; saiu com %d:\n%s", b.page, b.file, b.want, code, out)
			case b.mode != "fails" && code != 0 && !strings.HasSuffix(b.file, "shop.soyyo") && !strings.HasSuffix(b.file, "loja.soyyo"):
				t.Errorf("%s (%s): saiu com %d:\n%s", b.page, b.file, code, out)
			}
			if f, err := exec.Command(bin, "fmt", "--check", filepath.Join(dir, b.file)).CombinedOutput(); err != nil {
				t.Errorf("%s (%s) não está formatado: %s", b.page, b.file, f)
			}
		}
	}
	if count["en"] != count["pt-BR"] || count["en"] < 30 {
		t.Errorf("blocos por idioma: %v", count)
	}
}
