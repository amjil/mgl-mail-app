package security

import (
	"crypto/rand"
	"crypto/rsa"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"math/big"
	"net"
	"testing"
	"time"
)

func TestMailTLSConfigDefaults(t *testing.T) {
	for _, host := range []string{"imap.gmail.com", "smtp.sina.com", "imap.sina.com.example.org"} {
		cfg := MailTLSConfig(host)
		if cfg.CipherSuites != nil {
			t.Errorf("%s: expected default cipher suites, got %v", host, cfg.CipherSuites)
		}
		if cfg.ServerName != host || cfg.MinVersion != tls.VersionTLS12 || cfg.InsecureSkipVerify {
			t.Errorf("%s: unexpected TLS config", host)
		}
	}
}

func TestMailTLSConfigSinaRSAKeyExchange(t *testing.T) {
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	tmpl := &x509.Certificate{
		SerialNumber: big.NewInt(1),
		Subject:      pkix.Name{CommonName: "imap.sina.com"},
		DNSNames:     []string{"imap.sina.com"},
		NotBefore:    time.Now().Add(-time.Hour),
		NotAfter:     time.Now().Add(time.Hour),
		KeyUsage:     x509.KeyUsageKeyEncipherment | x509.KeyUsageDigitalSignature,
		ExtKeyUsage:  []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	cert, err := x509.ParseCertificate(der)
	if err != nil {
		t.Fatal(err)
	}
	roots := x509.NewCertPool()
	roots.AddCert(cert)

	ln, err := tls.Listen("tcp", "127.0.0.1:0", &tls.Config{
		Certificates: []tls.Certificate{{Certificate: [][]byte{der}, PrivateKey: key}},
		MaxVersion:   tls.VersionTLS12,
		CipherSuites: []uint16{tls.TLS_RSA_WITH_AES_128_GCM_SHA256},
	})
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	go func() {
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			_ = conn.(*tls.Conn).Handshake()
			_ = conn.Close()
		}
	}()

	dial := func(cfg *tls.Config) (*tls.Conn, error) {
		cfg.RootCAs = roots
		return tls.DialWithDialer(&net.Dialer{Timeout: 5 * time.Second}, "tcp", ln.Addr().String(), cfg)
	}

	if conn, err := dial(&tls.Config{ServerName: "imap.sina.com", MinVersion: tls.VersionTLS12}); err == nil {
		_ = conn.Close()
		t.Skip("default Go cipher suites already allow RSA key exchange")
	}

	conn, err := dial(MailTLSConfig(" IMAP.sina.com "))
	if err != nil {
		t.Fatalf("expected Sina IMAP handshake to succeed: %v", err)
	}
	defer conn.Close()
	if got := conn.ConnectionState().CipherSuite; got != tls.TLS_RSA_WITH_AES_128_GCM_SHA256 {
		t.Fatalf("unexpected cipher suite %s", tls.CipherSuiteName(got))
	}
}
