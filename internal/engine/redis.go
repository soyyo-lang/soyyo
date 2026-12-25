package engine

import (
	"bufio"
	"context"
	"crypto/tls"
	"fmt"
	"io"
	"net"
	"net/url"
	"strconv"
	"strings"
	"time"

	"soyyo/internal/i18n"
)

// redisDo abre uma conexão, autentica, escolhe o banco e roda um comando (protocolo RESP2).
func redisDo(ctx context.Context, raw string, argv []string) (any, error) {
	u, err := url.Parse(raw)
	if err != nil || (u.Scheme != "redis" && u.Scheme != "rediss") {
		return nil, i18n.E("redis.bad_url")
	}
	host := u.Host
	if u.Port() == "" {
		host = net.JoinHostPort(u.Hostname(), "6379")
	}
	var c net.Conn
	if u.Scheme == "rediss" {
		c, err = (&tls.Dialer{}).DialContext(ctx, "tcp", host)
	} else {
		c, err = (&net.Dialer{}).DialContext(ctx, "tcp", host)
	}
	if err != nil {
		return nil, err
	}
	defer c.Close()
	defer context.AfterFunc(ctx, func() { c.SetDeadline(time.Unix(1, 0)) })()
	r := bufio.NewReader(c)
	do := func(a ...string) (any, error) {
		var b strings.Builder
		fmt.Fprintf(&b, "*%d\r\n", len(a))
		for _, s := range a {
			fmt.Fprintf(&b, "$%d\r\n%s\r\n", len(s), s)
		}
		if _, err := io.WriteString(c, b.String()); err != nil {
			return nil, err
		}
		return resp(r)
	}
	if p, ok := u.User.Password(); ok {
		a := []string{"AUTH"}
		if n := u.User.Username(); n != "" {
			a = append(a, n)
		}
		if _, err := do(append(a, p)...); err != nil {
			return nil, err
		}
	}
	if db := strings.Trim(u.Path, "/"); db != "" && db != "0" {
		if _, err := do("SELECT", db); err != nil {
			return nil, err
		}
	}
	return do(argv...)
}

func resp(r *bufio.Reader) (any, error) {
	ln, err := r.ReadString('\n')
	if err != nil {
		return nil, err
	}
	ln = strings.TrimRight(ln, "\r\n")
	if ln == "" {
		return nil, i18n.E("redis.protocol")
	}
	switch s := ln[1:]; ln[0] {
	case '+':
		return s, nil
	case '-':
		return nil, i18n.E("redis.error", "message", s)
	case ':':
		return strconv.ParseInt(s, 10, 64)
	case '$':
		n, err := strconv.Atoi(s)
		if err != nil || n < 0 {
			return nil, err
		}
		if n > 512<<20 {
			return nil, i18n.E("response.too_large", "max", "512 MB")
		}
		b := make([]byte, n+2)
		if _, err := io.ReadFull(r, b); err != nil {
			return nil, err
		}
		return string(b[:n]), nil
	case '*':
		n, err := strconv.Atoi(s)
		if err != nil || n < 0 {
			return nil, err
		}
		l := []any{}
		for i := 0; i < n; i++ {
			v, err := resp(r)
			if err != nil {
				return nil, err
			}
			l = append(l, v)
		}
		return l, nil
	}
	return nil, i18n.E("redis.protocol")
}
