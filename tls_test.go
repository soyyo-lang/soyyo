package main

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"io"
	"log"
	"math/big"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/soyyo-lang/soyyo/internal/engine"
	"github.com/soyyo-lang/soyyo/internal/i18n"
	"github.com/soyyo-lang/soyyo/internal/lang"
)

type testCA struct {
	cert *x509.Certificate
	key  *ecdsa.PrivateKey
	pem  string
}

func newCA(t *testing.T) *testCA {
	key, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	c := &x509.Certificate{SerialNumber: big.NewInt(time.Now().UnixNano()), Subject: pkix.Name{CommonName: "test CA"}, NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(time.Hour),
		IsCA: true, BasicConstraintsValid: true, KeyUsage: x509.KeyUsageCertSign}
	der, err := x509.CreateCertificate(rand.Reader, c, c, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	c, _ = x509.ParseCertificate(der)
	return &testCA{c, key, string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}))}
}

// issue devolve certificado e chave em PEM. Sem nomes, é um certificado de cliente.
func (ca *testCA) issue(t *testing.T, name string, until time.Time, hosts ...string) (string, string) {
	key, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	c := &x509.Certificate{SerialNumber: big.NewInt(time.Now().UnixNano()), Subject: pkix.Name{CommonName: name}, NotBefore: time.Now().Add(-2 * time.Hour), NotAfter: until,
		KeyUsage: x509.KeyUsageDigitalSignature, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth}}
	for _, h := range hosts {
		c.ExtKeyUsage[0] = x509.ExtKeyUsageServerAuth
		if ip := net.ParseIP(h); ip != nil {
			c.IPAddresses = append(c.IPAddresses, ip)
		} else {
			c.DNSNames = append(c.DNSNames, h)
		}
	}
	der, err := x509.CreateCertificate(rand.Reader, c, ca.cert, &key.PublicKey, ca.key)
	if err != nil {
		t.Fatal(err)
	}
	k, _ := x509.MarshalPKCS8PrivateKey(key)
	return string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})), string(pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: k}))
}

func TestHTTPTLS(t *testing.T) {
	i18n.Set("en")
	ca, other := newCA(t), newCA(t)
	later := time.Now().Add(time.Hour)
	serve := func(cert, key string, mutual bool, max uint16) string {
		pair, err := tls.X509KeyPair([]byte(cert), []byte(key))
		if err != nil {
			t.Fatal(err)
		}
		s := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			who := ""
			if len(r.TLS.PeerCertificates) > 0 {
				who = r.TLS.PeerCertificates[0].Subject.CommonName
			}
			io.WriteString(w, `{"who":"`+who+`"}`)
		}))
		s.Config.ErrorLog = log.New(io.Discard, "", 0)
		s.TLS = &tls.Config{Certificates: []tls.Certificate{pair}, MaxVersion: max}
		if mutual {
			p := x509.NewCertPool()
			p.AddCert(ca.cert)
			s.TLS.ClientAuth, s.TLS.ClientCAs = tls.RequireAndVerifyClientCert, p
		}
		s.StartTLS()
		t.Cleanup(s.Close)
		return s.URL
	}
	sc, sk := ca.issue(t, "server", later, "127.0.0.1")
	hc, hk := ca.issue(t, "server", later, "example.com")
	ec, ek := ca.issue(t, "server", time.Now().Add(-time.Hour), "127.0.0.1")
	cc, ck := ca.issue(t, "ana", later)
	oc, ok := other.issue(t, "intruder", later)

	dir := t.TempDir()
	for n, v := range map[string]string{"ca": ca.pem, "other": other.pem, "client": cc, "client.key": ck, "both": cc + ck, "intruder": oc, "intruder.key": ok,
		"locked.key": "-----BEGIN ENCRYPTED PRIVATE KEY-----\nAAAA\n-----END ENCRYPTED PRIVATE KEY-----\n"} {
		os.WriteFile(filepath.Join(dir, n), []byte(v), 0o600)
	}
	plain := httptest.NewServer(http.NotFoundHandler())
	defer plain.Close()
	one, mutual, mutual12 := serve(sc, sk, false, 0), serve(sc, sk, true, 0), serve(sc, sk, true, tls.VersionTLS12)
	wrongHost, expired := serve(hc, hk, false, 0), serve(ec, ek, false, 0)

	for _, c := range []struct{ name, url, fields, code, hint string }{
		{"autoridade própria", one, `tls: { ca: file("ca") }, expect { body.who: "" }`, "", ""},
		{"sem a autoridade", one, ``, "net.tls", `tls: { ca: file("ca.pem") }`},
		{"outra autoridade", one, `tls: { ca: file("other") }`, "net.tls", "did not issue"},
		{"insecure", one, `insecure: true`, "", ""},
		{"mTLS", mutual, `tls: { ca: file("ca"), cert: file("client"), key: secret(file("client.key")) }, expect { body.who: "ana" }`, "", ""},
		{"mTLS 1.2", mutual12, `tls: { ca: file("ca"), cert: file("client"), key: file("client.key") }, expect { body.who: "ana" }`, "", ""},
		{"certificado e chave no mesmo arquivo", mutual, `tls: { ca: file("ca"), cert: file("both") }, expect { body.who: "ana" }`, "", ""},
		{"mTLS com insecure", mutual, `insecure: true, tls: { cert: file("client"), key: file("client.key") }, expect { body.who: "ana" }`, "", ""},
		{"mTLS sem certificado", mutual, `tls: { ca: file("ca") }`, "net.tls_refused", "add tls: { cert:"},
		{"mTLS 1.2 sem certificado", mutual12, `tls: { ca: file("ca") }`, "net.tls_refused", "add tls: { cert:"},
		{"mTLS com certificado de outra autoridade", mutual, `tls: { ca: file("ca"), cert: file("intruder"), key: file("intruder.key") }`, "net.tls_refused", "does not accept"},
		{"nome errado", wrongHost, `tls: { ca: file("ca") }`, "net.tls", "by a name that is in its certificate"},
		{"expirado", expired, `tls: { ca: file("ca") }`, "net.tls", "renew"},
		{"http em vez de https", strings.Replace(plain.URL, "http:", "https:", 1), ``, "net.tls", "instead of https://"},
		{"caminho em vez do conteúdo", one, `tls: { ca: "ca" }`, "http.tls_pem", `file("ca.pem")`},
		{"par trocado", mutual, `tls: { cert: file("client"), key: file("intruder.key") }`, "http.tls_pair", "same pair"},
		{"falta a chave", mutual, `tls: { cert: file("client") }`, "http.tls_no_key", "key:"},
		{"falta o certificado", mutual, `tls: { key: file("client.key") }`, "http.tls_no_cert", "cert:"},
		{"chave com senha", mutual, `tls: { cert: file("client"), key: file("locked.key") }`, "http.tls_encrypted", "openssl"},
		{"campo errado", one, `tls: { cer: file("client") }`, "http.tls_field", "cert"},
		{"tipo errado", one, `tls: true`, "field.type", ""},
	} {
		t.Run(c.name, func(t *testing.T) {
			p := filepath.Join(dir, "t.soyyo")
			os.WriteFile(p, []byte(`scenario "x" { http { get: "`+c.url+`", `+c.fields+` } }`), 0o644)
			f, err := lang.Load(p)
			if err != nil {
				t.Fatal(err)
			}
			for _, x := range lang.CheckFile(f, engine.Registry()) {
				t.Fatal(x)
			}
			r := engine.New(engine.Options{Parallel: 1}).Run(t.Context(), []*lang.File{f})
			var got engine.Failure
			if l := r.Suites[0].Scenarios[0].Steps[0].Failures; len(l) > 0 {
				got = l[0]
			}
			if got.Code != c.code || !strings.Contains(got.Hint, c.hint) {
				t.Errorf("código %q, dica %q; mensagem %q", got.Code, got.Hint, got.Message)
			}
		})
	}
}

// A chave nunca aparece, nem sem secret(...), nem quando o servidor a devolve.
func TestTLSKeyIsMasked(t *testing.T) {
	ca := newCA(t)
	c, k := ca.issue(t, "ana", time.Now().Add(time.Hour))
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { io.Copy(w, r.Body) }))
	defer s.Close()
	src := `let c = """` + "\n" + c + `"""
let k = """` + "\n" + k + `"""
scenario "x" { http { post: "` + s.URL + `", body: k, tls: { cert: c, key: k }, expect { body: "other" } } }`
	r := exec1(t, src, engine.Options{})
	p := filepath.Join(t.TempDir(), "r.json")
	if err := write("json", p, r); err != nil {
		t.Fatal(err)
	}
	b, _ := os.ReadFile(p)
	if line := strings.Split(k, "\n")[1]; strings.Contains(string(b), line) || !strings.Contains(string(b), "***") {
		t.Error(string(b))
	}
}
