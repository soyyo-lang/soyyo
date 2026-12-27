// A small in-memory shop API, only for the examples.
package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"log"
	"math/rand"
	"net/http"
	"strings"
	"sync"
	"time"
)

type order struct {
	ID        int       `json:"id"`
	Item      string    `json:"item"`
	Quantity  int       `json:"quantity"`
	Total     float64   `json:"total"`
	Status    string    `json:"status"`
	CreatedAt time.Time `json:"created_at"`
}

func main() {
	addr := flag.String("addr", "127.0.0.1:8099", "address to listen on")
	flag.Parse()
	var mu sync.Mutex
	db, next, stock, calls := map[int]*order{}, 0, 100, map[string]int{}
	send := func(w http.ResponseWriter, code int, v any) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(code)
		json.NewEncoder(w).Encode(v)
	}
	private := func(h http.HandlerFunc) http.HandlerFunc {
		return func(w http.ResponseWriter, r *http.Request) {
			if !strings.HasPrefix(r.Header.Get("Authorization"), "Bearer tok-") {
				send(w, 401, map[string]string{"error": "not authorized"})
				return
			}
			time.Sleep(time.Duration(2+rand.Intn(10)) * time.Millisecond)
			h(w, r)
		}
	}
	id := func(r *http.Request) (n int) { fmt.Sscan(r.PathValue("id"), &n); return }

	http.HandleFunc("GET /health", func(w http.ResponseWriter, r *http.Request) { send(w, 200, map[string]bool{"ok": true}) })
	http.HandleFunc("POST /login", func(w http.ResponseWriter, r *http.Request) {
		var c struct{ User, Password string }
		json.NewDecoder(r.Body).Decode(&c)
		if c.Password != "secret123" {
			send(w, 401, map[string]string{"error": "wrong user or password"})
			return
		}
		http.SetCookie(w, &http.Cookie{Name: "session", Value: c.User, Path: "/"})
		send(w, 200, map[string]string{"token": "tok-" + c.User})
	})
	http.HandleFunc("GET /me", func(w http.ResponseWriter, r *http.Request) {
		c, err := r.Cookie("session")
		if err != nil {
			send(w, 401, map[string]string{"error": "no session"})
			return
		}
		send(w, 200, map[string]string{"user": c.Value})
	})
	create := func(o order) order {
		mu.Lock()
		defer mu.Unlock()
		next++
		o.ID, o.Total, o.Status, o.CreatedAt = next, float64(o.Quantity)*10, "new", time.Now()
		db[o.ID] = &o
		n := o.ID
		time.AfterFunc(500*time.Millisecond, func() { // the payment is confirmed later
			mu.Lock()
			if x := db[n]; x != nil {
				x.Status = "paid"
			}
			mu.Unlock()
		})
		return o
	}
	find := func(id int) (order, bool) {
		mu.Lock()
		defer mu.Unlock()
		if o := db[id]; o != nil {
			return *o, true
		}
		return order{}, false
	}
	http.HandleFunc("POST /orders", private(func(w http.ResponseWriter, r *http.Request) {
		var o order
		if json.NewDecoder(r.Body).Decode(&o) != nil || o.Item == "" || o.Quantity < 1 {
			send(w, 422, map[string]string{"error": "item and quantity are required"})
			return
		}
		send(w, 201, create(o))
	}))
	http.HandleFunc("GET /orders", private(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		l := []*order{}
		for i := 1; i <= next; i++ {
			if o := db[i]; o != nil && (r.URL.Query().Get("item") == "" || r.URL.Query().Get("item") == o.Item) {
				l = append(l, o)
			}
		}
		send(w, 200, map[string]any{"orders": l, "count": len(l)})
	}))
	http.HandleFunc("GET /orders/{id}", private(func(w http.ResponseWriter, r *http.Request) {
		if o, ok := find(id(r)); ok {
			send(w, 200, o)
			return
		}
		send(w, 404, map[string]string{"error": "no such order"})
	}))
	http.HandleFunc("DELETE /orders/{id}", private(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		delete(db, id(r))
		mu.Unlock()
		w.WriteHeader(204)
	}))
	http.HandleFunc("GET /stock", func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		send(w, 200, map[string]int{"units": stock})
	})
	http.HandleFunc("PUT /stock", func(w http.ResponseWriter, r *http.Request) {
		var b struct{ Units int }
		json.NewDecoder(r.Body).Decode(&b)
		mu.Lock()
		stock = b.Units
		mu.Unlock()
		send(w, 200, b)
	})
	// Fails twice for each key and then works, like a service that is still starting.
	http.HandleFunc("GET /unstable/{key}", func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		calls[r.PathValue("key")]++
		n := calls[r.PathValue("key")]
		mu.Unlock()
		if n < 3 {
			send(w, 503, map[string]int{"attempt": n})
			return
		}
		send(w, 200, map[string]int{"attempt": n})
	})
	http.HandleFunc("GET /old", func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "/health", http.StatusMovedPermanently)
	})
	http.HandleFunc("/echo", func(w http.ResponseWriter, r *http.Request) {
		files := map[string]string{}
		if strings.HasPrefix(r.Header.Get("Content-Type"), "multipart/") {
			r.ParseMultipartForm(1 << 20)
			for k, l := range r.MultipartForm.File {
				if f, err := l[0].Open(); err == nil {
					b, _ := io.ReadAll(f)
					files[k] = l[0].Filename + ": " + strings.TrimSpace(string(b))
				}
			}
		}
		r.ParseForm()
		form := map[string]string{}
		for k := range r.PostForm {
			form[k] = r.PostForm.Get(k)
		}
		user, _, _ := r.BasicAuth()
		send(w, 200, map[string]any{"method": r.Method, "query": r.URL.Query(), "form": form, "files": files, "basic_user": user,
			"traceparent": r.Header.Get("Traceparent"), "language": r.Header.Get("Accept-Language")})
	})
	mutual := startMutualTLS(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		send(w, 200, map[string]string{"client": r.TLS.PeerCertificates[0].Subject.CommonName})
	}))
	http.HandleFunc("GET /mtls", func(w http.ResponseWriter, r *http.Request) { send(w, 200, mutual) })

	// HTTP and gRPC on the same port.
	srv := &http.Server{Addr: *addr, Handler: startGRPC(create, find).Wrap(http.DefaultServeMux), Protocols: new(http.Protocols)}
	srv.Protocols.SetHTTP1(true)
	srv.Protocols.SetUnencryptedHTTP2(true)
	log.Fatal(srv.ListenAndServe())
}
