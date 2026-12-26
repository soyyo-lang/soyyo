package engine

import (
	"context"
	"errors"
	"fmt"
	"io"
	"math/big"
	"net"
	"net/url"
	"strings"
	"time"

	"github.com/soyyo-lang/soyyo/internal/i18n"

	"github.com/redis/go-redis/v9"
)

type quiet struct{}

func (quiet) Printf(context.Context, string, ...any) {}

func init() {
	redis.SetLogger(quiet{}) // os erros já voltam para o passo
}

func redisOptions(raw string) (*redis.Options, error) {
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != "redis" && u.Scheme != "rediss" && u.Scheme != "unix" {
		return nil, i18n.E("redis.bad_url") // url.Error traria a senha
	}
	o, err := redis.ParseURL(raw)
	if err != nil {
		return nil, i18n.E("redis.bad_option", "err", strings.TrimPrefix(err.Error(), "redis: "))
	}
	if o.Protocol == 0 {
		o.Protocol = 2 // as respostas têm o mesmo formato em qualquer versão do servidor
	}
	o.MaxRetries = -1   // repetir por conta própria faria um INCR contar duas vezes; quem repete é eventually
	o.DialerRetries = 1 // servidor fora do ar aparece na hora
	o.ContextTimeoutEnabled = true
	o.ReadTimeout, o.WriteTimeout, o.DialTimeout = -1, -1, time.Minute // quem manda é o timeout do passo
	return o, nil
}

// Estes mudam o estado da conexão. Com o pool, o próximo passo, talvez de outro cenário, herdaria a mudança.
var redisStateful = map[string]bool{"MULTI": true, "WATCH": true, "SELECT": true, "AUTH": true, "HELLO": true, "CLIENT": true, "RESET": true,
	"QUIT": true, "MONITOR": true, "SUBSCRIBE": true, "PSUBSCRIBE": true, "SSUBSCRIBE": true, "READONLY": true, "ASKING": true, "SYNC": true, "PSYNC": true}

func (e *Engine) redis(raw, verb string) (c *redis.Client, done func(), err error) {
	if redisStateful[verb] {
		o, err := redisOptions(raw)
		if err != nil {
			return nil, nil, err
		}
		c := redis.NewClient(o)
		return c, func() { c.Close() }, nil
	}
	e.dbMu.Lock()
	defer e.dbMu.Unlock()
	if c = e.redises[raw]; c == nil {
		o, err := redisOptions(raw)
		if err != nil {
			return nil, nil, err
		}
		c = redis.NewClient(o)
		e.redises[raw] = c
	}
	return c, func() {}, nil
}

func (e *Engine) redisDo(ctx context.Context, raw string, argv []string) (any, error) {
	c, done, err := e.redis(raw, strings.ToUpper(argv[0]))
	if err != nil {
		return nil, err
	}
	args := make([]any, len(argv))
	for i, a := range argv {
		args[i] = a
	}
	type answer struct {
		v   any
		err error
	}
	ch := make(chan answer, 1)
	go func() {
		defer done()
		v, err := c.Do(ctx, args...).Result()
		ch <- answer{v, err}
	}()
	select {
	case <-ctx.Done(): // go-redis só olha o prazo; Ctrl-C em um BLPOP esperaria para sempre
		return nil, ctx.Err()
	case a := <-ch:
		if errors.Is(a.err, redis.Nil) {
			return nil, nil
		}
		if a.err != nil {
			return nil, redisExplain(ctx, a.err)
		}
		return redisValue(a.v), nil
	}
}

func redisExplain(ctx context.Context, err error) error {
	var re redis.Error
	var ne net.Error
	msg := err.Error()
	switch {
	case errors.As(err, &re):
		code, _, _ := strings.Cut(msg, " ")
		for _, k := range []string{"unknown command", "wrong number of arguments", "without any password", "DB index"} {
			if strings.Contains(msg, k) {
				code = strings.ReplaceAll(k, " ", "_")
			}
		}
		e := i18n.E("redis.error", "message", strings.TrimSpace(msg))
		if k := "redis.hint." + code; i18n.Has(k) {
			return e.WithHint(i18n.T(k))
		}
		return e
	case errors.As(err, &ne) && ne.Timeout():
		if d, ok := ctx.Deadline(); ok && time.Until(d) < 50*time.Millisecond {
			<-ctx.Done() // o prazo da conexão é o mesmo do passo e pode vencer um instante antes
			return ctx.Err()
		}
	case strings.Contains(msg, "invalid reply"), strings.Contains(msg, "can't parse"), strings.Contains(msg, "invalid line"):
		return i18n.E("redis.protocol")
	case errors.Is(err, io.EOF):
		return i18n.E("net.closed")
	}
	return err
}

func redisValue(v any) any {
	switch x := v.(type) {
	case []any:
		o := make([]any, len(x))
		for i, e := range x {
			o[i] = redisValue(e)
		}
		return o
	case map[any]any: // só com ?protocol=3
		o := NewObj()
		for k, e := range x {
			o.Set(fmt.Sprint(k), redisValue(e))
		}
		return o
	case float32:
		return float64(x)
	case *big.Int:
		return x.String()
	case error: // um comando que falhou dentro de EXEC
		if errors.Is(x, redis.Nil) {
			return nil
		}
		return x.Error()
	}
	return v
}
