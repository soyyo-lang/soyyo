package engine

import (
	"crypto/tls"
	"crypto/x509"
	"errors"
	"net/url"
	"testing"

	"github.com/soyyo-lang/soyyo/internal/i18n"
)

// Os erros têm a forma que cada sistema devolve, para o Linux do CI também cobrir o macOS.
func TestExplainHTTPOnEverySystem(t *testing.T) {
	leaf := &x509.Certificate{}
	macOS := errors.New("x509: “server” certificate is not trusted")
	for _, c := range []struct {
		name string
		err  error
		o    tlsOpts
		hint string
	}{
		{"Linux e Windows", x509.UnknownAuthorityError{Cert: leaf}, tlsOpts{}, "http.hint.tls_ca"},
		{"macOS", macOS, tlsOpts{}, "http.hint.tls_ca"},
		{"macOS, com certificado de cliente", macOS, tlsOpts{cert: "x", key: "y"}, "http.hint.tls_ca"},
		{"com ca", x509.UnknownAuthorityError{Cert: leaf}, tlsOpts{ca: "x"}, "http.hint.tls_other_ca"},
		{"expirado", x509.CertificateInvalidError{Cert: leaf, Reason: x509.Expired}, tlsOpts{}, "http.hint.tls_expired"},
		{"outro nome", x509.HostnameError{Certificate: leaf, Host: "a"}, tlsOpts{}, "http.hint.tls_host"},
	} {
		err := &url.Error{Op: "Get", URL: "https://a", Err: &tls.CertificateVerificationError{UnverifiedCertificates: []*x509.Certificate{leaf}, Err: c.err}}
		var x *i18n.Error
		if !errors.As(explainHTTP(err, c.o), &x) || x.Code != "net.tls" || x.Hint != i18n.T(c.hint) {
			t.Errorf("%s: %+v", c.name, x)
		}
	}
}
