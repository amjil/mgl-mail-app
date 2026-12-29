package config

import (
	"fmt"
	"os"
	"strconv"
	"strings"
	"time"
)

type Config struct {
	AppEnv                string
	ListenAddr            string
	DatabaseURL           string
	CORSOrigins           []string
	SessionTTL            time.Duration
	OIDC                  OIDCConfig
	CredKeysRaw           string
	CredActiveKeyVersion  int16
	AllowPrivateMailHosts bool
	MailOAuth             MailOAuthConfig
}

type OIDCConfig struct {
	Enabled        bool
	Issuer         string
	ClientID       string
	ClientSecret   string
	CallbackURL    string
	AuthorizeURL   string
	TokenURL       string
	JWKSURL        string
	UserInfoURL    string
	AllowDirectJWT bool
}

type MailOAuthConfig struct {
	CallbackURL         string
	GmailClientID       string
	GmailClientSecret   string
	OutlookClientID     string
	OutlookClientSecret string
	OutlookTenant       string
}

func Load() (*Config, error) {
	cfg := &Config{
		AppEnv:                envOr("APP_ENV", "development"),
		ListenAddr:            envOr("LISTEN_ADDR", ":8085"),
		DatabaseURL:           strings.TrimSpace(os.Getenv("DATABASE_URL")),
		CORSOrigins:           splitCSV(envOr("CORS_ORIGINS", "http://localhost:5180")),
		SessionTTL:            time.Duration(envInt("SESSION_TTL_HOURS", 168)) * time.Hour,
		CredKeysRaw:           strings.TrimSpace(os.Getenv("MGL_MAIL_CRED_KEYS")),
		CredActiveKeyVersion:  int16(envInt("MGL_MAIL_CRED_ACTIVE_KEY", 1)),
		AllowPrivateMailHosts: envBool("ALLOW_PRIVATE_MAIL_HOSTS", false),
		OIDC: OIDCConfig{
			Enabled:        envBool("MGL_ID_ENABLED", true),
			Issuer:         strings.TrimRight(strings.TrimSpace(os.Getenv("MGL_ID_ISSUER")), "/"),
			ClientID:       strings.TrimSpace(os.Getenv("MGL_ID_CLIENT_ID")),
			ClientSecret:   strings.TrimSpace(os.Getenv("MGL_ID_CLIENT_SECRET")),
			CallbackURL:    strings.TrimSpace(os.Getenv("MGL_ID_CALLBACK_URL")),
			AuthorizeURL:   strings.TrimSpace(os.Getenv("MGL_ID_AUTHORIZE_URL")),
			TokenURL:       strings.TrimSpace(os.Getenv("MGL_ID_TOKEN_URL")),
			JWKSURL:        strings.TrimSpace(os.Getenv("MGL_ID_JWKS_URL")),
			UserInfoURL:    strings.TrimSpace(os.Getenv("MGL_ID_USERINFO_URL")),
			AllowDirectJWT: envBool("MGL_ID_ALLOW_DIRECT_JWT", false),
		},
		MailOAuth: MailOAuthConfig{
			CallbackURL:         strings.TrimSpace(os.Getenv("MAIL_OAUTH_CALLBACK_URL")),
			GmailClientID:       strings.TrimSpace(os.Getenv("GMAIL_OAUTH_CLIENT_ID")),
			GmailClientSecret:   strings.TrimSpace(os.Getenv("GMAIL_OAUTH_CLIENT_SECRET")),
			OutlookClientID:     strings.TrimSpace(os.Getenv("OUTLOOK_OAUTH_CLIENT_ID")),
			OutlookClientSecret: strings.TrimSpace(os.Getenv("OUTLOOK_OAUTH_CLIENT_SECRET")),
			OutlookTenant:       envOr("OUTLOOK_OAUTH_TENANT", "consumers"),
		},
	}

	if cfg.DatabaseURL == "" {
		return nil, fmt.Errorf("DATABASE_URL is required")
	}
	if cfg.CredKeysRaw == "" {
		return nil, fmt.Errorf("MGL_MAIL_CRED_KEYS is required")
	}
	if cfg.OIDC.Enabled {
		if cfg.OIDC.Issuer == "" || cfg.OIDC.ClientID == "" || cfg.OIDC.CallbackURL == "" {
			return nil, fmt.Errorf("MGL_ID_ISSUER, MGL_ID_CLIENT_ID, and MGL_ID_CALLBACK_URL are required when MGL_ID_ENABLED=true")
		}
	}
	return cfg, nil
}

func envOr(key, fallback string) string {
	if v := strings.TrimSpace(os.Getenv(key)); v != "" {
		return v
	}
	return fallback
}

func envInt(key string, fallback int) int {
	v := strings.TrimSpace(os.Getenv(key))
	if v == "" {
		return fallback
	}
	n, err := strconv.Atoi(v)
	if err != nil || n <= 0 {
		return fallback
	}
	return n
}

func envBool(key string, fallback bool) bool {
	v := strings.ToLower(strings.TrimSpace(os.Getenv(key)))
	switch v {
	case "1", "true", "yes", "on":
		return true
	case "0", "false", "no", "off":
		return false
	default:
		return fallback
	}
}

func splitCSV(raw string) []string {
	parts := strings.Split(raw, ",")
	out := make([]string, 0, len(parts))
	for _, p := range parts {
		if s := strings.TrimRight(strings.TrimSpace(p), "/"); s != "" {
			out = append(out, s)
		}
	}
	return out
}
