package engine

import (
	crand "crypto/rand"
	"crypto/sha256"
	"encoding/binary"
	"fmt"
	"math/rand/v2"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/soyyo-lang/soyyo/internal/i18n"
)

// dice é a fonte dos sorteios da linguagem: fake, uuid, random_int e random_string. Tudo sai da semente da execução, e
// cada cenário tem a sua fonte, tirada do arquivo e do nome: nem o paralelismo nem a escolha de um cenário só mudam os dados.
// Nomes internos, como as filas do RabbitMQ e os ids de trace, usam randomString e hexID, que nunca seguem a semente.
type dice struct {
	mu    sync.Mutex
	key   [32]byte
	forks uint64
	r     *rand.Rand   // criado no primeiro sorteio: a maioria dos passos não sorteia nada
	used  *atomic.Bool // avisa o dono, para a falha dizer como repetir os dados
}

func newDice(used *atomic.Bool, parts ...string) *dice {
	h := sha256.New()
	for _, p := range parts {
		fmt.Fprintf(h, "%d:%s", len(p), p)
	}
	d := &dice{used: used}
	h.Sum(d.key[:0])
	return d
}

// fork tira uma fonte independente. Um passo que tenta de novo, ou um ramo de parallel, não muda o que vem depois dele.
func (d *dice) fork() *dice {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.forks++
	return &dice{key: sha256.Sum256(binary.BigEndian.AppendUint64(d.key[:], d.forks)), used: d.used}
}

func (d *dice) draw(f func(r *rand.Rand)) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.r == nil {
		d.r = rand.New(rand.NewChaCha8(d.key))
	}
	d.used.Store(true)
	f(d.r)
}

// n sorteia de 0 a max-1; max 0 vale 2^64.
func (d *dice) n(max uint64) (v uint64) {
	d.draw(func(r *rand.Rand) {
		if max == 0 {
			v = r.Uint64()
		} else {
			v = r.Uint64N(max)
		}
	})
	return
}

func (d *dice) intn(max int) int { return int(d.n(uint64(max))) }

// between sorteia de lo a hi, com os dois inclusos.
func (d *dice) between(lo, hi int64) int64 { return lo + int64(d.n(uint64(hi)-uint64(lo)+1)) }

func (d *dice) from(chars string, n int) string {
	b := make([]byte, n)
	d.draw(func(r *rand.Rand) {
		for i := range b {
			b[i] = chars[r.IntN(len(chars))]
		}
	})
	return string(b)
}

const (
	lower  = "abcdefghijklmnopqrstuvwxyz"
	alnum  = lower + "0123456789"
	oneDay = 24 * time.Hour
)

func (d *dice) uuid() string {
	b := make([]byte, 16)
	binary.BigEndian.PutUint64(b, d.n(0))
	binary.BigEndian.PutUint64(b[8:], d.n(0))
	b[6], b[8] = b[6]&15|64, b[8]&63|128
	return fmt.Sprintf("%x-%x-%x-%x-%x", b[:4], b[4:6], b[6:8], b[8:10], b[10:])
}

// randomString é para nomes internos: não segue a semente.
func randomString(n int) string {
	b := make([]byte, n)
	crand.Read(b)
	for i := range b {
		b[i] = alnum[int(b[i])%len(alnum)]
	}
	return string(b)
}

var seedRE = regexp.MustCompile(`^([0-9A-Za-z]+)(?:@(\d{4}-\d{2}-\d{2}))?$`)

// Seed separa a semente do dia dela, como em k3f9x2m7qa@2026-12-29. As datas de fake são relativas a esse dia; sem ele,
// vale hoje. Vazia, sorteia uma nova: longa, porque os uuid de duas execuções com a mesma semente seriam iguais.
func Seed(s string) (seed string, day time.Time, err error) {
	day = time.Now().UTC().Truncate(oneDay)
	if s == "" {
		return randomString(10), day, nil
	}
	m := seedRE.FindStringSubmatch(s)
	if m == nil {
		return "", day, i18n.E("cli.bad_seed", "value", s)
	}
	if m[2] != "" {
		if day, err = time.Parse(time.DateOnly, m[2]); err != nil {
			return "", day, i18n.E("cli.bad_seed", "value", s)
		}
	}
	return m[1], day, nil
}

// place identifica um arquivo pelo caminho a partir da pasta atual: dois arquivos com os mesmos nomes de cenário têm dados diferentes.
func place(path string) string {
	if a, err := filepath.Abs(path); err == nil {
		if wd, err := filepath.Abs("."); err == nil {
			if r, err := filepath.Rel(wd, a); err == nil {
				path = r
			}
		}
	}
	return filepath.ToSlash(path)
}

// Seed é o que passar em --seed para repetir os dados desta execução.
func (e *Engine) Seed() string { return e.seed + "@" + e.day.Format(time.DateOnly) }

// rerun é o comando que repete uma falha com os mesmos dados.
func (e *Engine) rerun(path string, line int) string {
	at := path
	if line > 0 {
		at += ":" + strconv.Itoa(line)
	}
	if strings.ContainsAny(at, " '&()") {
		at = `"` + at + `"`
	}
	c := "soyyo run " + at + " --seed " + e.Seed()
	if e.opt.Repeat > 1 {
		c += " --repeat " + strconv.Itoa(e.opt.Repeat)
	}
	return c
}
