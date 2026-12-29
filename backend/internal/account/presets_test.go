package account

import (
	"strings"
	"testing"

	"github.com/amjil/mgl-mail/backend/internal/config"
)

func TestPresetsAndIMAPID(t *testing.T) {
	p, ok := FindPreset("163")
	if !ok || !p.RequireIMAPID || !p.AutoSavesSent {
		t.Fatalf("unexpected 163 preset: %+v", p)
	}
	if !RequiresIMAPID("custom", "imap.yeah.net") {
		t.Fatal("expected imap.yeah.net to require IMAP ID")
	}
	if RequiresIMAPID("gmail", "imap.gmail.com") {
		t.Fatal("gmail should not force IMAP ID")
	}
	sina, ok := FindPreset("sina")
	if !ok || sina.IMAPHost != "imap.sina.com" || sina.SMTPHost != "smtp.sina.com" || sina.RequireIMAPID {
		t.Fatalf("unexpected sina preset: %+v", sina)
	}
}

func TestEmailFromIDToken(t *testing.T) {
	// header.{"preferred_username":"amjil@outlook.com"}.sig
	jwt := "eyJhbGciOiJSUzI1NiJ9.eyJwcmVmZXJyZWRfdXNlcm5hbWUiOiJhbWppbEBvdXRsb29rLmNvbSJ9.sig"
	if got := emailFromIDToken(jwt); got != "amjil@outlook.com" {
		t.Fatalf("got %q, want amjil@outlook.com", got)
	}
}

func TestOutlookPublicClientSpec(t *testing.T) {
	m := NewOAuthManager(config.MailOAuthConfig{
		CallbackURL:     "https://mail.amjil.net/api/accounts/oauth/callback",
		OutlookClientID: "b891e5ab-aac3-4dc2-b0de-f02625755ef4",
		OutlookTenant:   "consumers",
	}, nil)
	spec, err := m.specFor("outlook")
	if err != nil {
		t.Fatalf("public outlook client should be configured: %v", err)
	}
	if spec.ClientSecret != "" {
		t.Fatal("dart outlook client does not use a client secret")
	}
	if spec.AuthorizeURL != "https://login.microsoftonline.com/consumers/oauth2/v2.0/authorize" {
		t.Fatalf("authorize url = %q", spec.AuthorizeURL)
	}
	wantScope := "openid email offline_access https://outlook.office.com/IMAP.AccessAsUser.All https://outlook.office.com/SMTP.Send"
	if spec.Scopes != wantScope {
		t.Fatalf("scopes = %q", spec.Scopes)
	}
	authURL, err := m.BuildAuthorizeURL("outlook", "state", "verifier")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(authURL, "prompt=select_account") {
		t.Fatalf("authorize url missing select_account: %s", authURL)
	}
}
