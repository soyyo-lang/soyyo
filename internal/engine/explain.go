package engine

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"io"
	"net"
	"net/url"
	"os"
	"strings"
	"syscall"

	"soyyo/internal/i18n"
)

// explain transforma um erro do sistema em algo que diz o que fazer.
// "dial tcp 127.0.0.1:8080: connect: connection refused" vira "nothing is listening at 127.0.0.1:8080".
func explain(err error) *i18n.Error {
	var known *i18n.Error
	if errors.As(err, &known) {
		return known
	}
	var pg *pgError
	if errors.As(err, &pg) {
		return pg.catalog()
	}
	addr := "?"
	var op *net.OpError
	if errors.As(err, &op) && op.Addr != nil {
		addr = op.Addr.String()
	}
	var ue *url.Error
	if errors.As(err, &ue) {
		if u, e := url.Parse(ue.URL); e == nil {
			addr = u.Host
		}
		err = ue.Err
	}
	var dns *net.DNSError
	var cert *tls.CertificateVerificationError
	var rec tls.RecordHeaderError
	var host x509.HostnameError
	const wsaRefused = syscall.Errno(10061) // no Windows o número é outro
	switch {
	case errors.Is(err, context.DeadlineExceeded), errors.Is(err, context.Canceled):
		return i18n.E("net.other", "err", err) // quem chamou conhece o limite e troca a mensagem
	case errors.As(err, &dns):
		return i18n.E("net.dns", "host", dns.Name)
	case errors.Is(err, syscall.ECONNREFUSED), errors.Is(err, wsaRefused):
		return i18n.E("net.refused", "address", addr)
	case errors.As(err, &cert), errors.As(err, &host), errors.As(err, &rec):
		return i18n.E("net.tls", "err", strings.TrimPrefix(err.Error(), "tls: "))
	case errors.Is(err, io.EOF), errors.Is(err, io.ErrUnexpectedEOF), errors.Is(err, syscall.ECONNRESET):
		return i18n.E("net.closed")
	case errors.Is(err, os.ErrNotExist):
		var pe *os.PathError
		if errors.As(err, &pe) {
			return i18n.E("file.not_found", "path", pe.Path)
		}
	}
	return i18n.E("net.other", "err", err)
}
