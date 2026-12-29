package security

import (
	"crypto/tls"
	"strings"
)

// rsaKeyExchangeHosts lists mail servers that offer neither ECDHE nor TLS 1.3.
// Go does not implement DHE and disables RSA key exchange by default, so these
// hosts reject the default ClientHello with a handshake_failure alert.
var rsaKeyExchangeHosts = map[string]struct{}{
	"imap.sina.com":     {},
	"imap.vip.sina.com": {},
	"imap.vip.sina.cn":  {},
}

var rsaKeyExchangeCipherSuites = func() []uint16 {
	defaults := tls.CipherSuites()
	suites := make([]uint16, 0, len(defaults)+2)
	for _, s := range defaults {
		suites = append(suites, s.ID)
	}
	return append(suites,
		tls.TLS_RSA_WITH_AES_128_GCM_SHA256,
		tls.TLS_RSA_WITH_AES_256_GCM_SHA384,
	)
}()

// MailTLSConfig returns the TLS client configuration for an IMAP or SMTP host.
func MailTLSConfig(host string) *tls.Config {
	host = strings.TrimSpace(host)
	cfg := &tls.Config{
		ServerName: host,
		MinVersion: tls.VersionTLS12,
	}
	if _, ok := rsaKeyExchangeHosts[strings.ToLower(strings.TrimSuffix(host, "."))]; ok {
		cfg.CipherSuites = append([]uint16(nil), rsaKeyExchangeCipherSuites...)
	}
	return cfg
}
