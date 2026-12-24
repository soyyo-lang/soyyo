// API de pedidos em memória, só para os exemplos.
package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"log"
	"math/rand"
	"net/http"
	"strings"
	"sync"
	"time"
)

type pedido struct {
	ID       int       `json:"id"`
	Item     string    `json:"item"`
	Qtd      int       `json:"qtd"`
	Total    float64   `json:"total"`
	Situacao string    `json:"situacao"`
	CriadoEm time.Time `json:"criado_em"`
}

func main() {
	addr := flag.String("addr", "127.0.0.1:8099", "")
	flag.Parse()
	var mu sync.Mutex
	db, next := map[int]*pedido{}, 0
	out := func(w http.ResponseWriter, code int, v any) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(code)
		json.NewEncoder(w).Encode(v)
	}
	auth := func(h http.HandlerFunc) http.HandlerFunc {
		return func(w http.ResponseWriter, r *http.Request) {
			if !strings.HasPrefix(r.Header.Get("Authorization"), "Bearer tok-") {
				out(w, 401, map[string]string{"erro": "não autorizado"})
				return
			}
			time.Sleep(time.Duration(5+rand.Intn(20)) * time.Millisecond)
			h(w, r)
		}
	}
	http.HandleFunc("GET /saude", func(w http.ResponseWriter, r *http.Request) { out(w, 200, map[string]bool{"ok": true}) })
	http.HandleFunc("GET /eco", func(w http.ResponseWriter, r *http.Request) {
		out(w, 200, map[string]string{"traceparent": r.Header.Get("Traceparent"), "q": r.URL.RawQuery})
	})
	http.HandleFunc("POST /login", func(w http.ResponseWriter, r *http.Request) {
		var c struct{ Usuario, Senha string }
		json.NewDecoder(r.Body).Decode(&c)
		if c.Senha != "segredo123" {
			out(w, 401, map[string]string{"erro": "credenciais inválidas"})
			return
		}
		out(w, 200, map[string]string{"token": "tok-" + c.Usuario})
	})
	http.HandleFunc("POST /pedidos", auth(func(w http.ResponseWriter, r *http.Request) {
		var p pedido
		if json.NewDecoder(r.Body).Decode(&p) != nil || p.Item == "" || p.Qtd < 1 {
			out(w, 422, map[string]string{"erro": "item e qtd são obrigatórios"})
			return
		}
		mu.Lock()
		next++
		p.ID, p.Total, p.Situacao, p.CriadoEm = next, float64(p.Qtd)*10, "novo", time.Now()
		db[p.ID] = &p
		mu.Unlock()
		id := p.ID
		time.AfterFunc(700*time.Millisecond, func() { // pagamento assíncrono
			mu.Lock()
			if q := db[id]; q != nil {
				q.Situacao = "pago"
			}
			mu.Unlock()
		})
		out(w, 201, p)
	}))
	http.HandleFunc("GET /pedidos/{id}", auth(func(w http.ResponseWriter, r *http.Request) {
		var id int
		fmt.Sscan(r.PathValue("id"), &id)
		mu.Lock()
		defer mu.Unlock()
		if p := db[id]; p != nil {
			out(w, 200, p)
			return
		}
		out(w, 404, map[string]string{"erro": "pedido não existe"})
	}))
	http.HandleFunc("DELETE /pedidos/{id}", auth(func(w http.ResponseWriter, r *http.Request) {
		var id int
		fmt.Sscan(r.PathValue("id"), &id)
		mu.Lock()
		delete(db, id)
		mu.Unlock()
		w.WriteHeader(204)
	}))
	log.Fatal(http.ListenAndServe(*addr, nil))
}
