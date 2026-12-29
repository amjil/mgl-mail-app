package security

import (
	"net/netip"
	"testing"
)

func TestIsBlockedAddr(t *testing.T) {
	blocked := []string{
		"127.0.0.1",
		"10.0.0.1",
		"172.16.0.1",
		"192.168.1.10",
		"169.254.169.254", // cloud metadata
		"100.64.0.1",      // CGNAT / Tailnet
		"0.0.0.0",
		"::1",
		"::ffff:127.0.0.1",
		"::ffff:169.254.169.254",
		"fc00::1",
		"fe80::1",
	}
	for _, raw := range blocked {
		if !IsBlockedAddr(netip.MustParseAddr(raw)) {
			t.Errorf("expected %s to be blocked", raw)
		}
	}

	allowed := []string{
		"142.250.190.109", // public Gmail IP
		"2607:f8b0:4005:80b::200e",
	}
	for _, raw := range allowed {
		if IsBlockedAddr(netip.MustParseAddr(raw)) {
			t.Errorf("expected %s to be allowed", raw)
		}
	}
}

func TestValidateMailTarget(t *testing.T) {
	prod := NewSafeDialer(false, 0)
	if err := prod.ValidateMailTarget("imap.gmail.com", 993, "imap"); err != nil {
		t.Fatalf("expected gmail imap to pass, got %v", err)
	}
	if err := prod.ValidateMailTarget("imap.gmail.com", 8080, "imap"); err == nil {
		t.Fatal("expected non-standard imap port 8080 to be blocked")
	}
	if err := prod.ValidateMailTarget("localhost", 993, "imap"); err == nil {
		t.Fatal("expected localhost to be blocked")
	}

	dev := NewSafeDialer(true, 0)
	if err := dev.ValidateMailTarget("127.0.0.1", 3143, "imap"); err != nil {
		t.Fatalf("expected private test server to be allowed in dev mode, got %v", err)
	}
}
