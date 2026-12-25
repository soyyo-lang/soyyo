package engine

import (
	"bufio"
	"context"
	"crypto/hmac"
	"crypto/md5"
	"crypto/pbkdf2"
	"crypto/rand"
	"crypto/sha256"
	"crypto/tls"
	"encoding/base64"
	"encoding/binary"
	"encoding/hex"
	"io"
	"net"
	"net/url"
	"strconv"
	"strings"
	"time"

	"soyyo/internal/i18n"
)

// pgConn fala o protocolo 3.0 do PostgreSQL, o bastante para consultas de teste.
type pgConn struct {
	c    net.Conn
	r    *bufio.Reader
	dead bool
}

type pgError struct{ code, msg, detail, hint string }

// catalog junta à mensagem do banco uma dica para os enganos mais comuns.
func (e *pgError) catalog() *i18n.Error {
	x := i18n.E("pg.error", "message", e.msg, "state", e.code)
	if k := "pg.hint." + e.code; i18n.Has(k) {
		x.Hint = i18n.T(k)
	}
	if e.detail != "" {
		x.Text += "\n" + e.detail
	}
	if e.hint != "" { // a dica do próprio banco conhece o comando
		x.Hint = e.hint
	}
	return x
}

func (e *pgError) Error() string {
	return e.msg
}

func pgDial(ctx context.Context, dsn string) (*pgConn, error) {
	u, err := url.Parse(dsn)
	if err != nil {
		return nil, i18n.E("sql.bad_dsn") // url.Error traria a senha
	}
	if u.Scheme != "postgres" && u.Scheme != "postgresql" {
		return nil, i18n.E("sql.driver", "scheme", u.Scheme)
	}
	q := u.Query()
	host, port := u.Hostname(), u.Port()
	if h := q.Get("host"); h != "" {
		host = h
	}
	if host == "" {
		host = "localhost"
	}
	if port == "" {
		port = "5432"
	}
	netw, addr := "tcp", net.JoinHostPort(host, port)
	if strings.HasPrefix(host, "/") {
		netw, addr = "unix", host+"/.s.PGSQL."+port
	}
	c, err := (&net.Dialer{}).DialContext(ctx, netw, addr)
	if err != nil {
		return nil, err
	}
	p := &pgConn{c: c}
	ok := false
	defer func() {
		if !ok {
			p.c.Close()
		}
	}()
	defer context.AfterFunc(ctx, func() { c.SetDeadline(time.Unix(1, 0)) })()
	mode := q.Get("sslmode")
	if netw == "tcp" && mode != "disable" {
		if _, err := c.Write([]byte{0, 0, 0, 8, 4, 210, 22, 47}); err != nil {
			return nil, err
		}
		b := make([]byte, 1)
		if _, err := io.ReadFull(c, b); err != nil {
			return nil, err
		}
		if b[0] == 'S' {
			cfg := &tls.Config{ServerName: host, InsecureSkipVerify: mode != "verify-full"}
			t := tls.Client(c, cfg)
			if err := t.HandshakeContext(ctx); err != nil {
				return nil, err
			}
			p.c = t
		} else if mode != "" && mode != "prefer" && mode != "allow" {
			return nil, i18n.E("pg.no_tls", "mode", mode)
		}
	}
	p.r = bufio.NewReader(p.c)
	user := u.User.Username()
	if user == "" {
		user = "postgres"
	}
	pass, _ := u.User.Password()
	db := strings.TrimPrefix(u.Path, "/")
	if db == "" {
		db = user
	}
	body := []byte{0, 3, 0, 0}
	kv := []string{"user", user, "database", db, "client_encoding", "UTF8", "DateStyle", "ISO", "application_name", "soyyo"}
	for k := range q {
		if k != "sslmode" && k != "host" && k != "application_name" {
			kv = append(kv, k, q.Get(k))
		}
	}
	for _, s := range kv {
		body = append(append(body, s...), 0)
	}
	body = append(body, 0)
	msg := binary.BigEndian.AppendUint32(nil, uint32(len(body)+4))
	if _, err := p.c.Write(append(msg, body...)); err != nil {
		return nil, err
	}
	if err := p.auth(user, pass); err != nil {
		return nil, err
	}
	ok = true
	return p, nil
}

func (p *pgConn) send(t byte, b []byte) error {
	m := binary.BigEndian.AppendUint32([]byte{t}, uint32(len(b)+4))
	_, err := p.c.Write(append(m, b...))
	return err
}

func (p *pgConn) read() (byte, []byte, error) {
	h := make([]byte, 5)
	if _, err := io.ReadFull(p.r, h); err != nil {
		return 0, nil, err
	}
	n := int(binary.BigEndian.Uint32(h[1:])) - 4
	if n < 0 || n > 1<<30 {
		return 0, nil, i18n.E("pg.protocol")
	}
	b := make([]byte, n)
	_, err := io.ReadFull(p.r, b)
	return h[0], b, err
}

func parsePGErr(b []byte) error {
	e := &pgError{}
	for len(b) > 1 {
		k := b[0]
		s, rest, _ := strings.Cut(string(b[1:]), "\x00")
		b = []byte(rest)
		switch k {
		case 'C':
			e.code = s
		case 'M':
			e.msg = s
		case 'D':
			e.detail = s
		case 'H':
			e.hint = s
		}
	}
	return e
}

func (p *pgConn) auth(user, pass string) error {
	var nonce, first string
	var sig []byte
	for {
		t, b, err := p.read()
		if err != nil {
			return err
		}
		switch t {
		case 'E':
			return parsePGErr(b)
		case 'Z':
			return nil
		case 'R':
			if len(b) < 4 {
				return i18n.E("pg.protocol")
			}
			switch code, d := binary.BigEndian.Uint32(b), b[4:]; code {
			case 0:
			case 3:
				err = p.send('p', append([]byte(pass), 0))
			case 5:
				h := func(s string) string { x := md5.Sum([]byte(s)); return hex.EncodeToString(x[:]) }
				err = p.send('p', append([]byte("md5"+h(h(pass+user)+string(d))), 0))
			case 10:
				if !strings.Contains(string(d), "SCRAM-SHA-256\x00") {
					return i18n.E("pg.auth_unsupported", "method", strings.Trim(strings.ReplaceAll(string(d), "\x00", " "), " "))
				}
				r := make([]byte, 18)
				rand.Read(r)
				nonce = base64.StdEncoding.EncodeToString(r)
				first = "n=,r=" + nonce
				m := append([]byte("SCRAM-SHA-256\x00"), binary.BigEndian.AppendUint32(nil, uint32(len(first)+3))...)
				err = p.send('p', append(m, "n,,"+first...))
			case 11:
				a := map[string]string{}
				for _, x := range strings.Split(string(d), ",") {
					k, v, _ := strings.Cut(x, "=")
					a[k] = v
				}
				salt, e1 := base64.StdEncoding.DecodeString(a["s"])
				it, e2 := strconv.Atoi(a["i"])
				if e1 != nil || e2 != nil || it < 1 || !strings.HasPrefix(a["r"], nonce) {
					return i18n.E("pg.server_proof")
				}
				key, e := pbkdf2.Key(sha256.New, pass, salt, it, 32)
				if e != nil {
					return e
				}
				mac := func(k []byte, s string) []byte { h := hmac.New(sha256.New, k); h.Write([]byte(s)); return h.Sum(nil) }
				ck := mac(key, "Client Key")
				sk := sha256.Sum256(ck)
				final := "c=biws,r=" + a["r"]
				am := first + "," + string(d) + "," + final
				cs := mac(sk[:], am)
				for i := range ck {
					ck[i] ^= cs[i]
				}
				sig = mac(mac(key, "Server Key"), am)
				err = p.send('p', []byte(final+",p="+base64.StdEncoding.EncodeToString(ck)))
			case 12:
				if string(d) != "v="+base64.StdEncoding.EncodeToString(sig) {
					return i18n.E("pg.server_proof")
				}
			default:
				return i18n.E("pg.auth_unsupported", "method", code)
			}
			if err != nil {
				return err
			}
		}
	}
}

func pgText(v any) (string, error) {
	switch x := v.(type) {
	case time.Duration:
		return strconv.FormatFloat(x.Seconds(), 'f', -1, 64) + " seconds", nil
	case []any: // literal de array: {"a","b"}
		var p []string
		for _, e := range x {
			if e == nil {
				p = append(p, "NULL")
				continue
			}
			s, err := pgText(e)
			if err != nil {
				return "", err
			}
			if _, nested := e.([]any); !nested {
				s = `"` + strings.NewReplacer(`\`, `\\`, `"`, `\"`).Replace(s) + `"`
			}
			p = append(p, s)
		}
		return "{" + strings.Join(p, ",") + "}", nil
	case *Object, Shape:
		b, err := marshal(x)
		return string(b), err
	}
	return Text(v), nil
}

type pgCol struct {
	name string
	oid  uint32
}

func (p *pgConn) query(ctx context.Context, sql string, args []any, script bool) (rows []any, affected int64, err error) {
	defer context.AfterFunc(ctx, func() { p.c.SetDeadline(time.Unix(1, 0)) })()
	defer func() {
		if _, isPG := err.(*pgError); err != nil && !isPG {
			p.dead = true
			if ctx.Err() != nil {
				err = i18n.E("sql.interrupted", "err", ctx.Err())
			}
		}
	}()
	rows = []any{}
	if script {
		if err = p.send('Q', append([]byte(sql), 0)); err != nil {
			return
		}
	} else {
		bind := []byte{0, 0, 0, 0}
		bind = binary.BigEndian.AppendUint16(bind, uint16(len(args)))
		for _, a := range args {
			if a == nil {
				bind = append(bind, 255, 255, 255, 255)
				continue
			}
			s, e := pgText(a)
			if e != nil {
				return nil, 0, e
			}
			bind = append(binary.BigEndian.AppendUint32(bind, uint32(len(s))), s...)
		}
		bind = append(bind, 0, 0)
		for _, m := range []struct {
			t byte
			b []byte
		}{{'P', append(append([]byte{0}, sql...), 0, 0, 0)}, {'B', bind}, {'D', []byte{'P', 0}}, {'E', []byte{0, 0, 0, 0, 0}}, {'S', nil}} {
			if err = p.send(m.t, m.b); err != nil {
				return
			}
		}
	}
	var cols []pgCol
	var qerr error
	for {
		t, b, e := p.read()
		if e != nil {
			return nil, 0, e
		}
		switch t {
		case 'E':
			if qerr == nil {
				qerr = parsePGErr(b)
			}
		case 'G': // COPY FROM STDIN não é suportado; recusa para não travar
			p.send('f', []byte("COPY is not supported\x00"))
		case 'T':
			cols = nil
			n := int(binary.BigEndian.Uint16(b))
			b = b[2:]
			for i := 0; i < n; i++ {
				k := strings.IndexByte(string(b), 0)
				cols = append(cols, pgCol{string(b[:k]), binary.BigEndian.Uint32(b[k+7:])})
				b = b[k+19:]
			}
		case 'D':
			o := NewObj()
			b = b[2:]
			for _, c := range cols {
				n := int32(binary.BigEndian.Uint32(b))
				b = b[4:]
				if n < 0 {
					o.Set(c.name, nil)
					continue
				}
				o.Set(c.name, pgValue(c.oid, string(b[:n])))
				b = b[n:]
			}
			if !script {
				rows = append(rows, o)
			}
		case 'C':
			w := strings.Fields(strings.TrimRight(string(b), "\x00"))
			if len(w) > 1 && w[0] != "SELECT" {
				if n, e := strconv.ParseInt(w[len(w)-1], 10, 64); e == nil {
					affected += n
				}
			}
		case 'Z':
			if len(b) > 0 && b[0] != 'I' { // não reutiliza conexão com transação aberta
				p.dead = true
			}
			return rows, affected, qerr
		}
	}
}

func pgValue(oid uint32, s string) any {
	switch oid {
	case 16:
		return s == "t"
	case 20, 21, 23, 26:
		if n, err := strconv.ParseInt(s, 10, 64); err == nil {
			return n
		}
	case 700, 701, 1700:
		if f, err := strconv.ParseFloat(s, 64); err == nil {
			return f
		}
	case 114, 3802:
		if v, err := parseJSON([]byte(s)); err == nil {
			return v
		}
	case 1114, 1184: // vira RFC 3339 para funcionar com `datetime`
		for _, l := range []string{"2006-01-02 15:04:05.999999999Z07", "2006-01-02 15:04:05.999999999Z07:00", "2006-01-02 15:04:05.999999999"} {
			if t, err := time.Parse(l, s); err == nil {
				return t.Format(time.RFC3339Nano)
			}
		}
	}
	return s
}
