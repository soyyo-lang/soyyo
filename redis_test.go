package main

import (
	"bufio"
	"context"
	"io"
	"net"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/soyyo-lang/soyyo/internal/engine"
	"github.com/soyyo-lang/soyyo/internal/lang"
)

// fakeRedis responde o que o teste mandar e anota cada comando com a conexão em que chegou.
func fakeRedis(t *testing.T, replies map[string]string) (addr string, log func() []string) {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { l.Close() })
	var mu sync.Mutex
	var seen []string
	go func() {
		for n := 1; ; n++ {
			c, err := l.Accept()
			if err != nil {
				return
			}
			go func() {
				defer c.Close()
				r := bufio.NewReader(c)
				line := func() string { s, _ := r.ReadString('\n'); return strings.TrimSpace(s) }
				for {
					n1, err := strconv.Atoi(strings.TrimPrefix(line(), "*"))
					if err != nil {
						return
					}
					var a []string
					for i := 0; i < n1; i++ {
						size, _ := strconv.Atoi(strings.TrimPrefix(line(), "$"))
						b := make([]byte, size+2)
						io.ReadFull(r, b)
						a = append(a, string(b[:size]))
					}
					cmd := strings.Join(a, " ")
					verb := strings.ToUpper(a[0])
					if verb == "HELLO" || verb == "CLIENT" { // o cumprimento do cliente ao conectar
						io.WriteString(c, "-ERR unknown command\r\n")
						continue
					}
					mu.Lock()
					seen = append(seen, strconv.Itoa(n)+" "+cmd)
					mu.Unlock()
					switch reply := replies[cmd]; reply {
					case "":
						io.WriteString(c, "+OK\r\n")
					case "close":
						return
					case "hang":
						io.Copy(io.Discard, c)
						return
					default:
						io.WriteString(c, reply)
					}
				}
			}()
		}
	}()
	return l.Addr().String(), func() []string { mu.Lock(); defer mu.Unlock(); return append([]string{}, seen...) }
}

func TestRedis(t *testing.T) {
	addr, log := fakeRedis(t, map[string]string{
		"GET a": "$1\r\n1\r\n", "GET none": "$-1\r\n", "LRANGE l 0 -1": "*3\r\n$1\r\nx\r\n:2\r\n*1\r\n$-1\r\n", "INCR n": "close",
		"LPUSH a 1": "-WRONGTYPE Operation against a key holding the wrong kind of value\r\n", "GET http": "HTTP/1.1 400 Bad\r\n",
	})
	url := "redis://:senha@" + addr + "/3"
	r := exec1(t, `let u = "`+url+`"
scenario "values" {
  redis { url: u, cmd: ["GET", "a"], expect { value: "1" } }
  redis { url: u, cmd: ["GET", "none"], expect { value: null } }
  redis { url: u, cmd: ["LRANGE", "l", 0, -1], expect { value: ["x", 2, [null]] } }
  redis { url: u, cmd: ["multi"], expect { value: "OK" } }
  redis { url: u, cmd: ["GET", "a"], expect { value: "1" } }
}`, engine.Options{Parallel: 1})
	if r.Status != engine.Passed {
		t.Fatal(fails(r))
	}
	conn := map[string]string{}
	for _, s := range log() {
		n, cmd, _ := strings.Cut(s, " ")
		conn[strings.ToLower(cmd)] += n
	}
	if conn["get a"] != "11" || conn["lrange l 0 -1"] != "1" || conn["multi"] != "2" {
		t.Error("os passos reaproveitam a conexão, menos os que mudam o estado dela:", log())
	}
	if conn["auth senha"] != "12" || conn["select 3"] != "12" {
		t.Error("cada conexão entra com a senha e escolhe o banco:", log())
	}

	for cmd, want := range map[string]string{
		`["INCR", "n"]`: "net.closed", `["LPUSH", "a", 1]`: "uuid()", `["GET", "http"]`: "redis.protocol",
	} {
		if s := dump(exec1(t, `scenario "x" { redis { url: "`+url+`", cmd: `+cmd+` } }`, engine.Options{})); !strings.Contains(s, want) {
			t.Errorf("%s: queria %s\n%s", cmd, want, s)
		}
	}
	if n := strings.Count(strings.Join(log(), "\n"), "INCR n"); n != 1 {
		t.Errorf("INCR foi enviado %d vezes: o cliente não pode repetir sozinho", n)
	}
	for in, want := range map[string]string{"http://x": "redis.bad_url", "redis://x/um": "redis.bad_option", "redis://x?foo=1": "redis.bad_option", "redis://:segredo%zz@x": "redis.bad_url"} {
		if s := dump(exec1(t, `scenario "x" { redis { url: "`+in+`", cmd: ["PING"] } }`, engine.Options{})); !strings.Contains(s, want) || strings.Contains(s, "segredo") {
			t.Errorf("%s: queria %s\n%s", in, want, s)
		}
	}
}

// Ctrl-C em um BLPOP sem limite precisa sair na hora, e o timeout do passo vale.
func TestRedisStopsWaiting(t *testing.T) {
	addr, _ := fakeRedis(t, map[string]string{"BLPOP q 0": "hang"})
	src := `scenario "x" { redis { url: "redis://` + addr + `", cmd: ["BLPOP", "q", 0], timeout: `
	if s := dump(exec1(t, src+`100ms } }`, engine.Options{})); !strings.Contains(s, "step.timeout") {
		t.Error(s)
	}
	f, err := lang.Load(write1(t, "t.soyyo", src+`1m } }`))
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	time.AfterFunc(100*time.Millisecond, cancel)
	t0 := time.Now()
	engine.New(engine.Options{Parallel: 1}).Run(ctx, []*lang.File{f})
	if d := time.Since(t0); d > 2*time.Second {
		t.Errorf("levou %s para parar", d)
	}
}
