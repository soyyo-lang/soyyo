package engine

import (
	"fmt"
	"net"
	"os"
	"syscall"
	"testing"

	amqp "github.com/rabbitmq/amqp091-go"

	"github.com/soyyo-lang/soyyo/internal/i18n"
)

// Quem fecha a conexão no meio da escrita produz outro erro; a explicação tem de ser a mesma.
func TestClosedWhileWriting(t *testing.T) {
	pipe := &net.OpError{Op: "write", Net: "tcp", Err: os.NewSyscallError("write", syscall.EPIPE)}
	for _, x := range []struct {
		got  error
		code string
	}{
		{explain(fmt.Errorf("post: %w", pipe)), "net.closed"},
		{rabbitDialError("amqp://h", pipe), "rabbitmq.handshake"},
		{rabbitDialError("amqp://h", amqp.ErrClosed), "rabbitmq.handshake"},
	} {
		if e, ok := x.got.(*i18n.Error); !ok || e.Code != x.code {
			t.Errorf("%v, queria %s", x.got, x.code)
		}
	}
}
