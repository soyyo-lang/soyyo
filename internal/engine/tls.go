package engine

import (
	"crypto/tls"
	"crypto/x509"
	"encoding/pem"
	"errors"
	"net"
	"net/http"
	"strings"

	"github.com/soyyo-lang/soyyo/internal/i18n"
	"github.com/soyyo-lang/soyyo/internal/lang"
)

// tlsOpts identifica uma forma de conectar. É a chave do mapa de transportes:
// passos com os mesmos certificados reaproveitam conexões, e os outros nunca as dividem.
type tlsOpts struct {
	insecure bool
	// Só HTTP/2, para gRPC. São dois transportes de propósito: o Go guarda as conexões HTTP/2 por host e porta,
	// sem o esquema, e com um só uma chamada grpcs:// poderia sair por uma conexão grpc:// já aberta.
	h2, h2c       bool
	ca, cert, key string // PEM
}

var errNotHTTP2 = errors.New("no HTTP/2")

var tlsFields = []string{"ca", "cert", "key"}

// config monta a configuração. nil quer dizer o padrão do Go.
func (o tlsOpts) config() (*tls.Config, error) {
	if o == (tlsOpts{h2: o.h2, h2c: o.h2c}) && !o.h2 {
		return nil, nil
	}
	c := &tls.Config{InsecureSkipVerify: o.insecure}
	if o.h2 {
		c.VerifyConnection = func(s tls.ConnectionState) error {
			if s.NegotiatedProtocol != "h2" {
				return errNotHTTP2
			}
			return nil
		}
	}
	if o.ca != "" {
		// Soma às autoridades do sistema: um redirecionamento para um endereço público continua valendo.
		pool, err := x509.SystemCertPool()
		if err != nil {
			pool = x509.NewCertPool()
		}
		if !pool.AppendCertsFromPEM([]byte(o.ca)) {
			return nil, i18n.E("http.tls_pem", "field", "ca")
		}
		c.RootCAs = pool
	}
	if o.cert != "" {
		pair, err := tls.X509KeyPair([]byte(o.cert), []byte(o.key))
		if err != nil {
			return nil, i18n.E("http.tls_pair", "err", strings.TrimPrefix(err.Error(), "tls: "))
		}
		// Sem Certificates: o Go deixa de enviar, calado, um certificado que o servidor não listou como aceito.
		c.GetClientCertificate = func(*tls.CertificateRequestInfo) (*tls.Certificate, error) { return &pair, nil }
	}
	return c, nil
}

// tlsField lê { ca, cert, key }. Os erros nunca mostram o valor, que pode ser a chave.
func (e *Engine) tlsField(f *Object) (o tlsOpts, err error) {
	if o.insecure, err = boolField(f, "insecure", false); err != nil {
		return o, err
	}
	v, ok := f.M["tls"]
	if !ok {
		return o, nil
	}
	t, ok := v.(*Object)
	if !ok {
		return o, badField("tls", v, "object", `tls: { ca: file("ca.pem") }`)
	}
	for _, k := range t.Keys {
		dst := map[string]*string{"ca": &o.ca, "cert": &o.cert, "key": &o.key}[k]
		if dst == nil {
			err := i18n.E("http.tls_field", "name", k)
			if n := lang.Nearest(k, tlsFields); n != "" {
				err = err.WithHint(i18n.T("did_you_mean", "name", n))
			}
			return o, err
		}
		s, ok := t.M[k].(string)
		if !ok {
			return o, badField("tls."+k, t.M[k], "string", k+`: file("`+k+`.pem")`)
		}
		if k == "key" {
			e.addSecret(s)
		}
		if b, _ := pem.Decode([]byte(s)); b == nil {
			return o, i18n.E("http.tls_pem", "field", k)
		}
		*dst = s
	}
	if o.key != "" && o.cert == "" {
		return o, i18n.E("http.tls_no_cert")
	}
	if o.cert != "" && o.key == "" {
		if !strings.Contains(o.cert, "PRIVATE KEY-----") {
			return o, i18n.E("http.tls_no_key")
		}
		o.key = o.cert // um arquivo com os dois
		e.addSecret(o.cert)
	}
	if strings.Contains(o.key, "BEGIN ENCRYPTED PRIVATE KEY") || strings.Contains(o.key, "Proc-Type: 4,ENCRYPTED") {
		return o, i18n.E("http.tls_encrypted")
	}
	return o, nil
}

// explainHTTP dá a dica certa para cada falha de certificado.
func explainHTTP(err error, o tlsOpts) error {
	x := explain(err)
	if errors.Is(err, http.ErrSchemeMismatch) {
		return i18n.E("net.tls", "err", i18n.T("http.tls_plain")).WithHint(i18n.T("http.hint.tls_plain"))
	}
	var remote *net.OpError
	if errors.As(err, &remote) && remote.Op == "remote error" { // o servidor recusou a conexão com um alerta TLS
		x = i18n.E("net.tls_refused", "err", strings.TrimPrefix(remote.Err.Error(), "tls: "))
		if o.cert != "" {
			x = x.WithHint(i18n.T("http.hint.tls_cert"))
		}
		return x
	}
	if x.Code != "net.tls" {
		return x
	}
	var unknown x509.UnknownAuthorityError
	var rec tls.RecordHeaderError
	var host x509.HostnameError
	var bad x509.CertificateInvalidError
	var check *tls.CertificateVerificationError
	switch {
	case errors.As(err, &rec):
		return x.WithHint(i18n.T("http.hint.tls_plain"))
	case errors.As(err, &unknown) && o.ca != "":
		return x.WithHint(i18n.T("http.hint.tls_other_ca"))
	case errors.As(err, &host):
		return x.WithHint(i18n.T("http.hint.tls_host"))
	case errors.As(err, &bad) && bad.Reason == x509.Expired:
		return x.WithHint(i18n.T("http.hint.tls_expired"))
	case errors.As(err, &unknown), errors.As(err, &check) && o.ca == "":
		// Sem ca, quem confere no macOS é o sistema, e o Go repassa só o texto dele, que pode vir em outro idioma.
		return x.WithHint(i18n.T("http.hint.tls_ca"))
	}
	return x
}
