// Package rpc lê e escreve JSON-RPC 2.0 nos dois formatos usados aqui:
// Content-Length (LSP) e uma mensagem por linha (MCP).
package rpc

import (
	"bufio"
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"strconv"
	"strings"
	"sync"
)

type Msg struct {
	ID     json.RawMessage `json:"id,omitempty"`
	Method string          `json:"method,omitempty"`
	Params json.RawMessage `json:"params,omitempty"`
}

type Error struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
	Data    any    `json:"data,omitempty"`
}

func (e *Error) Error() string { return e.Message }

type Conn struct {
	r       *bufio.Reader
	w       io.Writer
	mu      sync.Mutex
	headers bool
}

func New(r io.Reader, w io.Writer, headers bool) *Conn {
	return &Conn{r: bufio.NewReaderSize(r, 64<<10), w: w, headers: headers}
}

const maxMsg = 64 << 20

// Read devolve a próxima mensagem. Um *Error indica JSON inválido: a conexão continua utilizável.
func (c *Conn) Read() (*Msg, error) {
	var b []byte
	if c.headers {
		n := -1
		for {
			ln, err := c.r.ReadString('\n')
			if err != nil {
				return nil, err
			}
			ln = strings.TrimSpace(ln)
			if ln == "" {
				break
			}
			if k, v, ok := strings.Cut(ln, ":"); ok && strings.EqualFold(k, "Content-Length") {
				n, _ = strconv.Atoi(strings.TrimSpace(v))
			}
		}
		if n < 0 || n > maxMsg {
			return nil, fmt.Errorf("invalid Content-Length")
		}
		b = make([]byte, n)
		if _, err := io.ReadFull(c.r, b); err != nil {
			return nil, err
		}
	} else {
		for len(b) == 0 {
			ln, err := c.r.ReadBytes('\n')
			b = bytes.TrimSpace(ln)
			if err != nil && len(b) == 0 {
				return nil, err
			}
		}
	}
	var m Msg
	if err := json.Unmarshal(b, &m); err != nil {
		return nil, &Error{Code: -32700, Message: "invalid JSON: " + err.Error()}
	}
	if string(m.ID) == "null" {
		m.ID = nil
	}
	return &m, nil
}

func (c *Conn) write(v any) {
	var buf bytes.Buffer
	e := json.NewEncoder(&buf)
	e.SetEscapeHTML(false)
	if e.Encode(v) != nil {
		return
	}
	b := bytes.TrimRight(buf.Bytes(), "\n")
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.headers {
		fmt.Fprintf(c.w, "Content-Length: %d\r\n\r\n%s", len(b), b)
	} else {
		c.w.Write(append(b, '\n'))
	}
}

func (c *Conn) Reply(id json.RawMessage, result any, err *Error) {
	if err != nil {
		if id == nil {
			id = json.RawMessage("null")
		}
		c.write(map[string]any{"jsonrpc": "2.0", "id": id, "error": err})
		return
	}
	c.write(map[string]any{"jsonrpc": "2.0", "id": id, "result": result})
}

// Request faz um pedido ao outro lado. A resposta chega por Read, sem Method.
func (c *Conn) Request(id, method string, params any) {
	c.write(map[string]any{"jsonrpc": "2.0", "id": id, "method": method, "params": params})
}

func (c *Conn) Notify(method string, params any) {
	c.write(map[string]any{"jsonrpc": "2.0", "method": method, "params": params})
}
