package auth

import (
	"context"
	"crypto"
	"crypto/rand"
	"crypto/rsa"
	"testing"
	"time"

	"github.com/golang-jwt/jwt/v5"

	"github.com/amjil/mgl-mail/backend/internal/config"
)

func TestPKCEChallengeS256_RFC7636(t *testing.T) {
	verifier := "dBjftJeZ4CVP-mB92K27uhbUJU1p1r_wW1gFWFOEjXk"
	want := "E9Melhoa2OwvFrEMTJguCHaoeK1t8URWbuGJSstw-cM"
	got := PKCEChallengeS256(verifier)
	if got != want {
		t.Fatalf("got %q, want %q", got, want)
	}
	if !VerifyPKCES256(verifier, want) {
		t.Fatal("expected VerifyPKCES256 to succeed")
	}
	if VerifyPKCES256("wrong-verifier", want) {
		t.Fatal("expected VerifyPKCES256 to fail on wrong verifier")
	}
}

func TestAppendCallbackParams(t *testing.T) {
	gotHash := AppendCallbackParams("https://mail.amjil.net/#/login", "s1", "ok", "ok")
	wantHash := "https://mail.amjil.net/#/login?result=ok&state=s1&status=ok"
	if gotHash != wantHash {
		t.Fatalf("hash redirect: got %q, want %q", gotHash, wantHash)
	}

	gotStd := AppendCallbackParams("https://mail.amjil.net/login", "s2", "error", "expired")
	wantStd := "https://mail.amjil.net/login?result=expired&state=s2&status=error"
	if gotStd != wantStd {
		t.Fatalf("std redirect: got %q, want %q", gotStd, wantStd)
	}
}

func TestValidateRedirectURI(t *testing.T) {
	svc := NewService(config.OIDCConfig{}, time.Hour, []string{"https://mail.amjil.net", "http://localhost:5180"}, nil)

	if err := svc.validateRedirectURI("https://mail.amjil.net/#/login"); err != nil {
		t.Fatalf("expected valid redirect, got %v", err)
	}
	if err := svc.validateRedirectURI("https://evil.example.com/#/login"); err == nil {
		t.Fatal("expected evil origin to be rejected")
	}
	if err := svc.validateRedirectURI("javascript:alert(1)"); err == nil {
		t.Fatal("expected javascript scheme to be rejected")
	}
}

func TestJWKSVerifier_RS256(t *testing.T) {
	priv, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatalf("generate rsa key: %v", err)
	}

	verifier := NewStaticJWKSVerifier(map[string]crypto.PublicKey{
		"k1": &priv.PublicKey,
	})

	tok := jwt.NewWithClaims(jwt.SigningMethodRS256, idTokenClaims{
		RegisteredClaims: jwt.RegisteredClaims{
			Issuer:    "https://id.amjil.net",
			Subject:   "user-sub-123",
			Audience:  jwt.ClaimStrings{"mgl-mail"},
			ExpiresAt: jwt.NewNumericDate(time.Now().Add(5 * time.Minute)),
		},
		Nonce:             "n-abc",
		PreferredUsername: "amjil",
	})
	tok.Header["kid"] = "k1"

	signed, err := tok.SignedString(priv)
	if err != nil {
		t.Fatalf("sign token: %v", err)
	}

	var claims idTokenClaims
	if err := verifier.VerifyToken(context.Background(), signed, "https://id.amjil.net", "mgl-mail", &claims); err != nil {
		t.Fatalf("verify token failed: %v", err)
	}
	if claims.Subject != "user-sub-123" || claims.Nonce != "n-abc" {
		t.Fatalf("unexpected claims: %+v", claims)
	}
}
