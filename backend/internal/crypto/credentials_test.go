package crypto

import (
	"crypto/rand"
	"encoding/base64"
	"testing"

	"github.com/google/uuid"
)

func genB64Key(t *testing.T) string {
	t.Helper()
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		t.Fatal(err)
	}
	return base64.StdEncoding.EncodeToString(b)
}

func TestKeyRing_EncryptDecryptAndAAD(t *testing.T) {
	k1 := genB64Key(t)
	k2 := genB64Key(t)
	kr, err := ParseKeyRing("1:"+k1+",2:"+k2, 1)
	if err != nil {
		t.Fatalf("ParseKeyRing: %v", err)
	}

	userA := uuid.New()
	userB := uuid.New()
	accID := uuid.New()

	ct, ver, err := kr.Encrypt(userA, accID, Credentials{Password: "secret-app-pass"})
	if err != nil {
		t.Fatalf("Encrypt: %v", err)
	}
	if ver != 1 {
		t.Fatalf("got ver %d, want 1", ver)
	}

	got, err := kr.Decrypt(userA, accID, ver, ct)
	if err != nil {
		t.Fatalf("Decrypt: %v", err)
	}
	if got.Password != "secret-app-pass" {
		t.Fatalf("unexpected password %q", got.Password)
	}

	// Cross-user AAD binding must reject decryption
	if _, err := kr.Decrypt(userB, accID, ver, ct); err == nil {
		t.Fatal("expected decryption with mismatched userID AAD to fail")
	}

	// After rotating to version 2, version 1 ciphertext must still decrypt and NeedsRotation must be true
	kr2, err := ParseKeyRing("1:"+k1+",2:"+k2, 2)
	if err != nil {
		t.Fatalf("ParseKeyRing v2: %v", err)
	}
	if !kr2.NeedsRotation(ver) {
		t.Fatal("expected ver 1 to need rotation when active is 2")
	}
	if _, err := kr2.Decrypt(userA, accID, ver, ct); err != nil {
		t.Fatalf("expected v2 keyring to decrypt v1 ciphertext: %v", err)
	}
}
