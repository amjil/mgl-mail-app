package account

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/amjil/mgl-mail/backend/internal/config"
	"github.com/amjil/mgl-mail/backend/internal/crypto"
)

var (
	ErrOAuthNotConfigured = errors.New("oauth provider is not configured on this server")
	ErrInvalidOAuthState  = errors.New("invalid or expired oauth state")
)

type oauthProviderSpec struct {
	AuthorizeURL string
	TokenURL     string
	UserInfoURL  string
	Scopes       string
	ClientID     string
	ClientSecret string
}

type OAuthManager struct {
	cfg            config.MailOAuthConfig
	allowedOrigins map[string]struct{}
	httpClient     *http.Client
}

func NewOAuthManager(cfg config.MailOAuthConfig, allowedOrigins []string) *OAuthManager {
	origins := make(map[string]struct{}, len(allowedOrigins))
	for _, o := range allowedOrigins {
		origins[strings.ToLower(strings.TrimRight(o, "/"))] = struct{}{}
	}
	return &OAuthManager{
		cfg:            cfg,
		allowedOrigins: origins,
		httpClient:     &http.Client{Timeout: 15 * time.Second},
	}
}

func (m *OAuthManager) specFor(provider string) (oauthProviderSpec, error) {
	switch strings.ToLower(strings.TrimSpace(provider)) {
	case "gmail":
		if m.cfg.GmailClientID == "" || m.cfg.GmailClientSecret == "" || m.cfg.CallbackURL == "" {
			return oauthProviderSpec{}, ErrOAuthNotConfigured
		}
		return oauthProviderSpec{
			AuthorizeURL: "https://accounts.google.com/o/oauth2/v2/auth",
			TokenURL:     "https://oauth2.googleapis.com/token",
			UserInfoURL:  "https://openidconnect.googleapis.com/v1/userinfo",
			Scopes:       "openid email profile https://mail.google.com/",
			ClientID:     m.cfg.GmailClientID,
			ClientSecret: m.cfg.GmailClientSecret,
		}, nil
	case "outlook":
		// Match the desktop Dart client: public client + PKCE, client_id only.
		if m.cfg.OutlookClientID == "" || m.cfg.CallbackURL == "" {
			return oauthProviderSpec{}, ErrOAuthNotConfigured
		}
		tenant := m.cfg.OutlookTenant
		if tenant == "" {
			tenant = "consumers"
		}
		return oauthProviderSpec{
			AuthorizeURL: fmt.Sprintf("https://login.microsoftonline.com/%s/oauth2/v2.0/authorize", tenant),
			TokenURL:     fmt.Sprintf("https://login.microsoftonline.com/%s/oauth2/v2.0/token", tenant),
			Scopes:       "openid email offline_access https://outlook.office.com/IMAP.AccessAsUser.All https://outlook.office.com/SMTP.Send",
			ClientID:     m.cfg.OutlookClientID,
			ClientSecret: m.cfg.OutlookClientSecret,
		}, nil
	default:
		return oauthProviderSpec{}, ErrOAuthNotConfigured
	}
}

func (m *OAuthManager) ValidateRedirectURI(raw string) error {
	u, err := url.Parse(raw)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return errors.New("redirect_uri origin is not allowed")
	}
	origin := strings.ToLower(fmt.Sprintf("%s://%s", u.Scheme, u.Host))
	if _, ok := m.allowedOrigins[origin]; !ok {
		return errors.New("redirect_uri origin is not allowed")
	}
	return nil
}

func (m *OAuthManager) BuildAuthorizeURL(provider, state, verifier string) (string, error) {
	spec, err := m.specFor(provider)
	if err != nil {
		return "", err
	}
	u, err := url.Parse(spec.AuthorizeURL)
	if err != nil {
		return "", err
	}
	q := u.Query()
	q.Set("response_type", "code")
	q.Set("client_id", spec.ClientID)
	q.Set("redirect_uri", m.cfg.CallbackURL)
	q.Set("scope", spec.Scopes)
	q.Set("state", state)
	q.Set("code_challenge", s256Challenge(verifier))
	q.Set("code_challenge_method", "S256")
	if provider == "gmail" {
		q.Set("access_type", "offline")
		q.Set("prompt", "consent")
	}
	if strings.EqualFold(strings.TrimSpace(provider), "outlook") {
		q.Set("prompt", "select_account")
	}
	u.RawQuery = q.Encode()
	return u.String(), nil
}

type oauthTokenResponse struct {
	AccessToken  string `json:"access_token"`
	RefreshToken string `json:"refresh_token"`
	IDToken      string `json:"id_token"`
	TokenType    string `json:"token_type"`
	ExpiresIn    int    `json:"expires_in"`
}

func (m *OAuthManager) ExchangeCode(ctx context.Context, provider, code, verifier string) (crypto.Credentials, string, error) {
	spec, err := m.specFor(provider)
	if err != nil {
		return crypto.Credentials{}, "", err
	}

	form := url.Values{}
	form.Set("grant_type", "authorization_code")
	form.Set("code", code)
	form.Set("redirect_uri", m.cfg.CallbackURL)
	form.Set("client_id", spec.ClientID)
	if spec.ClientSecret != "" {
		form.Set("client_secret", spec.ClientSecret)
	}
	form.Set("code_verifier", verifier)
	if strings.EqualFold(strings.TrimSpace(provider), "outlook") {
		form.Set("scope", spec.Scopes)
	}

	tok, err := m.postToken(ctx, spec.TokenURL, form)
	if err != nil {
		return crypto.Credentials{}, "", err
	}

	// Match the desktop Dart client: read email from the OIDC id_token; do not call Graph UserInfo with the Outlook access_token.
	email := emailFromIDToken(tok.IDToken)
	if email == "" && spec.UserInfoURL != "" && !strings.EqualFold(strings.TrimSpace(provider), "outlook") {
		email, err = m.fetchUserEmail(ctx, spec.UserInfoURL, tok.AccessToken)
		if err != nil {
			return crypto.Credentials{}, "", err
		}
	}
	if email == "" {
		return crypto.Credentials{}, "", errors.New("oauth response missing user email")
	}

	expiry := time.Now().Add(time.Duration(max(tok.ExpiresIn, 300)) * time.Second)
	return crypto.Credentials{
		AccessToken:  tok.AccessToken,
		RefreshToken: tok.RefreshToken,
		TokenType:    tok.TokenType,
		Expiry:       expiry,
	}, email, nil
}

func (m *OAuthManager) RefreshAccessToken(ctx context.Context, provider, refreshToken string) (crypto.Credentials, error) {
	if refreshToken == "" {
		return crypto.Credentials{}, errors.New("missing refresh token")
	}
	spec, err := m.specFor(provider)
	if err != nil {
		return crypto.Credentials{}, err
	}

	form := url.Values{}
	form.Set("grant_type", "refresh_token")
	form.Set("refresh_token", refreshToken)
	form.Set("client_id", spec.ClientID)
	if spec.ClientSecret != "" {
		form.Set("client_secret", spec.ClientSecret)
	}
	if strings.EqualFold(strings.TrimSpace(provider), "outlook") {
		form.Set("scope", spec.Scopes)
	}

	tok, err := m.postToken(ctx, spec.TokenURL, form)
	if err != nil {
		return crypto.Credentials{}, err
	}
	nextRefresh := tok.RefreshToken
	if nextRefresh == "" {
		nextRefresh = refreshToken
	}
	expiry := time.Now().Add(time.Duration(max(tok.ExpiresIn, 300)) * time.Second)
	return crypto.Credentials{
		AccessToken:  tok.AccessToken,
		RefreshToken: nextRefresh,
		TokenType:    tok.TokenType,
		Expiry:       expiry,
	}, nil
}

func (m *OAuthManager) postToken(ctx context.Context, tokenURL string, form url.Values) (*oauthTokenResponse, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, tokenURL, strings.NewReader(form.Encode()))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Accept", "application/json")

	resp, err := m.httpClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		errBody, _ := io.ReadAll(io.LimitReader(resp.Body, 512))
		return nil, fmt.Errorf("oauth token endpoint http %d: %s", resp.StatusCode, strings.TrimSpace(string(errBody)))
	}
	var out oauthTokenResponse
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
		return nil, err
	}
	if out.AccessToken == "" {
		return nil, errors.New("oauth response missing access_token")
	}
	return &out, nil
}

func emailFromIDToken(rawJWT string) string {
	parts := strings.Split(strings.TrimSpace(rawJWT), ".")
	if len(parts) < 2 {
		return ""
	}
	payload, err := base64.RawURLEncoding.DecodeString(parts[1])
	if err != nil {
		return ""
	}
	var claims struct {
		Email             string `json:"email"`
		PreferredUsername string `json:"preferred_username"`
		UPN               string `json:"upn"`
	}
	if err := json.Unmarshal(payload, &claims); err != nil {
		return ""
	}
	for _, candidate := range []string{claims.Email, claims.PreferredUsername, claims.UPN} {
		s := strings.TrimSpace(candidate)
		if strings.Contains(s, "@") {
			return s
		}
	}
	return ""
}

func (m *OAuthManager) fetchUserEmail(ctx context.Context, userInfoURL, accessToken string) (string, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, userInfoURL, nil)
	if err != nil {
		return "", err
	}
	req.Header.Set("Authorization", "Bearer "+accessToken)
	req.Header.Set("Accept", "application/json")

	resp, err := m.httpClient.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("userinfo endpoint http %d", resp.StatusCode)
	}
	var payload struct {
		Email string `json:"email"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&payload); err != nil {
		return "", err
	}
	email := strings.TrimSpace(payload.Email)
	if email == "" {
		return "", errors.New("provider userinfo missing email")
	}
	return email, nil
}

func newRandomToken(nBytes int) (string, error) {
	b := make([]byte, nBytes)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(b), nil
}

func s256Challenge(verifier string) string {
	sum := sha256.Sum256([]byte(verifier))
	return base64.RawURLEncoding.EncodeToString(sum[:])
}

func appendAccountOAuthResult(redirectURI string, accountID *uuid.UUID, status, errCode string) string {
	params := url.Values{}
	params.Set("oauth_status", status)
	if accountID != nil {
		params.Set("account_id", accountID.String())
	}
	if errCode != "" {
		params.Set("oauth_error", errCode)
	}
	encoded := params.Encode()

	u, err := url.Parse(redirectURI)
	if err != nil {
		return redirectURI
	}
	if u.Fragment != "" {
		sep := "?"
		if strings.Contains(u.Fragment, "?") {
			sep = "&"
		}
		u.Fragment = u.Fragment + sep + encoded
		return u.String()
	}
	q := u.Query()
	for k, vals := range params {
		for _, v := range vals {
			q.Set(k, v)
		}
	}
	u.RawQuery = q.Encode()
	return u.String()
}
