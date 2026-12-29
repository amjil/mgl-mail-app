package auth

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/golang-jwt/jwt/v5"

	"github.com/amjil/mgl-mail/backend/internal/config"
)

const oidcStateTTL = 10 * time.Minute

var (
	ErrOIDCDisabled    = errors.New("oidc is disabled")
	ErrInvalidRedirect = errors.New("redirect_uri origin is not allowed")
	ErrInvalidState    = errors.New("invalid oidc state")
	ErrStateExpired    = errors.New("oidc state expired")
	ErrStatePending    = errors.New("oidc exchange pending")
	ErrInvalidVerifier = errors.New("invalid pkce code_verifier")
)

type OIDCLoginFailedError struct {
	Code string
}

func (e *OIDCLoginFailedError) Error() string {
	return "oidc login failed: " + e.Code
}

type oidcEndpoints struct {
	AuthorizeURL string `json:"authorization_endpoint"`
	TokenURL     string `json:"token_endpoint"`
	JWKSURL      string `json:"jwks_uri"`
	UserInfoURL  string `json:"userinfo_endpoint"`
}

type idTokenClaims struct {
	jwt.RegisteredClaims
	Nonce             string `json:"nonce"`
	PreferredUsername string `json:"preferred_username"`
	Name              string `json:"name"`
	Email             string `json:"email"`
	Picture           string `json:"picture"`
}

type Service struct {
	cfg            config.OIDCConfig
	sessionTTL     time.Duration
	allowedOrigins map[string]struct{}
	store          *Store
	httpClient     *http.Client

	mu        sync.Mutex
	endpoints *oidcEndpoints
	verifier  *JWKSVerifier
}

func NewService(cfg config.OIDCConfig, sessionTTL time.Duration, allowedOrigins []string, store *Store) *Service {
	origins := make(map[string]struct{}, len(allowedOrigins))
	for _, o := range allowedOrigins {
		origins[strings.ToLower(strings.TrimRight(o, "/"))] = struct{}{}
	}
	return &Service{
		cfg:            cfg,
		sessionTTL:     sessionTTL,
		allowedOrigins: origins,
		store:          store,
		httpClient:     &http.Client{Timeout: 12 * time.Second},
	}
}

func (s *Service) Enabled() bool {
	return s.cfg.Enabled
}

func (s *Service) resolveEndpoints(ctx context.Context) (*oidcEndpoints, *JWKSVerifier, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	if s.endpoints != nil && s.verifier != nil {
		return s.endpoints, s.verifier, nil
	}

	ep := &oidcEndpoints{
		AuthorizeURL: s.cfg.AuthorizeURL,
		TokenURL:     s.cfg.TokenURL,
		JWKSURL:      s.cfg.JWKSURL,
		UserInfoURL:  s.cfg.UserInfoURL,
	}

	if ep.AuthorizeURL == "" || ep.TokenURL == "" || ep.JWKSURL == "" {
		discURL := s.cfg.Issuer + "/.well-known/openid-configuration"
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, discURL, nil)
		if err != nil {
			return nil, nil, err
		}
		resp, err := s.httpClient.Do(req)
		if err != nil {
			return nil, nil, fmt.Errorf("oidc discovery: %w", err)
		}
		defer resp.Body.Close()
		if resp.StatusCode != http.StatusOK {
			return nil, nil, fmt.Errorf("oidc discovery: http %d", resp.StatusCode)
		}
		var disc oidcEndpoints
		if err := json.NewDecoder(resp.Body).Decode(&disc); err != nil {
			return nil, nil, fmt.Errorf("decode oidc discovery: %w", err)
		}
		if ep.AuthorizeURL == "" {
			ep.AuthorizeURL = disc.AuthorizeURL
		}
		if ep.TokenURL == "" {
			ep.TokenURL = disc.TokenURL
		}
		if ep.JWKSURL == "" {
			ep.JWKSURL = disc.JWKSURL
		}
		if ep.UserInfoURL == "" {
			ep.UserInfoURL = disc.UserInfoURL
		}
	}

	if ep.AuthorizeURL == "" || ep.TokenURL == "" || ep.JWKSURL == "" {
		return nil, nil, errors.New("incomplete oidc endpoints")
	}

	s.endpoints = ep
	s.verifier = NewJWKSVerifier(ep.JWKSURL, s.httpClient)
	return s.endpoints, s.verifier, nil
}

func (s *Service) StartOIDC(ctx context.Context, feChallenge, feRedirectURI string) (authorizeURL, state string, expiresIn int, err error) {
	if !s.cfg.Enabled {
		return "", "", 0, ErrOIDCDisabled
	}
	if len(feChallenge) < 32 || len(feChallenge) > 128 {
		return "", "", 0, ErrInvalidVerifier
	}
	if err := s.validateRedirectURI(feRedirectURI); err != nil {
		return "", "", 0, err
	}

	ep, _, err := s.resolveEndpoints(ctx)
	if err != nil {
		return "", "", 0, err
	}

	state, err = randomBase64URL(32)
	if err != nil {
		return "", "", 0, err
	}
	oidcVerifier, err := randomBase64URL(32)
	if err != nil {
		return "", "", 0, err
	}
	oidcNonce, err := randomBase64URL(24)
	if err != nil {
		return "", "", 0, err
	}

	if err := s.store.CreateOIDCState(ctx, OIDCState{
		State:         state,
		FEChallenge:   feChallenge,
		FERedirectURI: feRedirectURI,
		OIDCVerifier:  oidcVerifier,
		OIDCNonce:     oidcNonce,
		ExpiresAt:     time.Now().Add(oidcStateTTL),
	}); err != nil {
		return "", "", 0, err
	}

	u, err := url.Parse(ep.AuthorizeURL)
	if err != nil {
		return "", "", 0, err
	}
	q := u.Query()
	q.Set("response_type", "code")
	q.Set("client_id", s.cfg.ClientID)
	q.Set("redirect_uri", s.cfg.CallbackURL)
	q.Set("scope", "openid profile email")
	q.Set("state", state)
	q.Set("nonce", oidcNonce)
	q.Set("code_challenge", PKCEChallengeS256(oidcVerifier))
	q.Set("code_challenge_method", "S256")
	u.RawQuery = q.Encode()

	return u.String(), state, int(oidcStateTTL.Seconds()), nil
}

// HandleCallback handles the mgl-id callback and returns the final redirect URL back to the frontend.
func (s *Service) HandleCallback(ctx context.Context, state, code, providerErr string) (string, error) {
	if state == "" {
		return "", ErrInvalidState
	}
	st, err := s.store.GetOIDCState(ctx, state)
	if err != nil {
		return "", ErrInvalidState
	}
	if time.Now().After(st.ExpiresAt) {
		return AppendCallbackParams(st.FERedirectURI, state, "error", "expired"), nil
	}

	if providerErr != "" {
		_ = s.store.CompleteOIDCStateError(ctx, state, providerErr)
		return AppendCallbackParams(st.FERedirectURI, state, "error", providerErr), nil
	}
	if code == "" {
		_ = s.store.CompleteOIDCStateError(ctx, state, "missing_code")
		return AppendCallbackParams(st.FERedirectURI, state, "error", "login_failed"), nil
	}

	ep, verifier, err := s.resolveEndpoints(ctx)
	if err != nil {
		_ = s.store.CompleteOIDCStateError(ctx, state, "provider_unavailable")
		return AppendCallbackParams(st.FERedirectURI, state, "error", "provider_unavailable"), nil
	}

	idToken, err := s.exchangeCodeWithProvider(ctx, ep.TokenURL, code, st.OIDCVerifier)
	if err != nil {
		_ = s.store.CompleteOIDCStateError(ctx, state, "provider_unavailable")
		return AppendCallbackParams(st.FERedirectURI, state, "error", "provider_unavailable"), nil
	}

	var claims idTokenClaims
	if err := verifier.VerifyToken(ctx, idToken, s.cfg.Issuer, s.cfg.ClientID, &claims); err != nil {
		_ = s.store.CompleteOIDCStateError(ctx, state, "invalid_id_token")
		return AppendCallbackParams(st.FERedirectURI, state, "error", "login_failed"), nil
	}
	if subtle.ConstantTimeCompare([]byte(claims.Nonce), []byte(st.OIDCNonce)) != 1 {
		_ = s.store.CompleteOIDCStateError(ctx, state, "invalid_nonce")
		return AppendCallbackParams(st.FERedirectURI, state, "error", "login_failed"), nil
	}
	if claims.Subject == "" {
		_ = s.store.CompleteOIDCStateError(ctx, state, "missing_sub")
		return AppendCallbackParams(st.FERedirectURI, state, "error", "login_failed"), nil
	}

	username := claims.PreferredUsername
	if username == "" {
		if claims.Email != "" {
			username = strings.Split(claims.Email, "@")[0]
		} else {
			username = "u_" + claims.Subject
		}
	}

	user, err := s.store.UpsertUserBySub(ctx, claims.Subject, username, claims.Name, claims.Email, claims.Picture)
	if err != nil {
		_ = s.store.CompleteOIDCStateError(ctx, state, "internal_error")
		return AppendCallbackParams(st.FERedirectURI, state, "error", "login_failed"), nil
	}

	if err := s.store.CompleteOIDCStateOK(ctx, state, user.ID); err != nil {
		return AppendCallbackParams(st.FERedirectURI, state, "error", "expired"), nil
	}

	return AppendCallbackParams(st.FERedirectURI, state, "ok", "ok"), nil
}

func (s *Service) ExchangeOIDC(ctx context.Context, state, feVerifier, userAgent, remoteAddr string) (string, *User, error) {
	if state == "" || feVerifier == "" {
		return "", nil, ErrInvalidState
	}

	// Read the state first to distinguish pending / expired / not_found
	peek, err := s.store.GetOIDCState(ctx, state)
	if err != nil {
		return "", nil, ErrInvalidState
	}
	if peek.ConsumedAt != nil {
		return "", nil, ErrInvalidState
	}
	if time.Now().After(peek.ExpiresAt) {
		return "", nil, ErrStateExpired
	}
	if !VerifyPKCES256(feVerifier, peek.FEChallenge) {
		return "", nil, ErrInvalidVerifier
	}
	if peek.Status == "pending" {
		return "", nil, ErrStatePending
	}

	consumed, err := s.store.ConsumeOIDCState(ctx, state)
	if err != nil {
		return "", nil, ErrInvalidState
	}
	if consumed.Status != "ok" || consumed.UserID == nil {
		code := consumed.ErrorCode
		if code == "" {
			code = "login_failed"
		}
		return "", nil, &OIDCLoginFailedError{Code: code}
	}

	user, err := s.store.GetUserByID(ctx, *consumed.UserID)
	if err != nil {
		return "", nil, err
	}

	rawToken, err := randomBase64URL(32)
	if err != nil {
		return "", nil, err
	}
	tokenHash := hashToken(rawToken)
	ip := extractIP(remoteAddr)

	if err := s.store.CreateSession(ctx, user.ID, tokenHash, userAgent, ip, time.Now().Add(s.sessionTTL)); err != nil {
		return "", nil, err
	}
	return rawToken, user, nil
}

func (s *Service) AuthenticateBearer(ctx context.Context, bearer string) (*User, error) {
	if bearer == "" {
		return nil, ErrNotFound
	}
	if u, err := s.store.FindSessionUser(ctx, hashToken(bearer)); err == nil {
		return u, nil
	}

	// Optional: accept a JWT issued directly by mgl-id
	if s.cfg.AllowDirectJWT && strings.Count(bearer, ".") == 2 {
		_, verifier, err := s.resolveEndpoints(ctx)
		if err != nil {
			return nil, ErrNotFound
		}
		var claims idTokenClaims
		if err := verifier.VerifyToken(ctx, bearer, s.cfg.Issuer, s.cfg.ClientID, &claims); err != nil || claims.Subject == "" {
			return nil, ErrNotFound
		}
		username := claims.PreferredUsername
		if username == "" {
			username = "u_" + claims.Subject
		}
		return s.store.UpsertUserBySub(ctx, claims.Subject, username, claims.Name, claims.Email, claims.Picture)
	}

	return nil, ErrNotFound
}

func (s *Service) Logout(ctx context.Context, bearer string) error {
	if bearer == "" {
		return nil
	}
	return s.store.RevokeSession(ctx, hashToken(bearer))
}

func (s *Service) exchangeCodeWithProvider(ctx context.Context, tokenURL, code, oidcVerifier string) (string, error) {
	form := url.Values{}
	form.Set("grant_type", "authorization_code")
	form.Set("code", code)
	form.Set("redirect_uri", s.cfg.CallbackURL)
	form.Set("client_id", s.cfg.ClientID)
	form.Set("code_verifier", oidcVerifier)
	if s.cfg.ClientSecret != "" {
		form.Set("client_secret", s.cfg.ClientSecret)
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, tokenURL, strings.NewReader(form.Encode()))
	if err != nil {
		return "", err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Accept", "application/json")

	resp, err := s.httpClient.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("token endpoint http %d", resp.StatusCode)
	}

	var payload struct {
		IDToken string `json:"id_token"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&payload); err != nil {
		return "", err
	}
	if payload.IDToken == "" {
		return "", errors.New("token response missing id_token")
	}
	return payload.IDToken, nil
}

func (s *Service) validateRedirectURI(raw string) error {
	u, err := url.Parse(raw)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return ErrInvalidRedirect
	}
	origin := strings.ToLower(fmt.Sprintf("%s://%s", u.Scheme, u.Host))
	if _, ok := s.allowedOrigins[origin]; !ok {
		return ErrInvalidRedirect
	}
	return nil
}

// AppendCallbackParams supports frontend hash routes (e.g. https://mail.amjil.net/#/login) and regular routes.
func AppendCallbackParams(redirectURI, state, status, result string) string {
	params := url.Values{}
	params.Set("state", state)
	params.Set("status", status)
	params.Set("result", result)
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
	q.Set("state", state)
	q.Set("status", status)
	q.Set("result", result)
	u.RawQuery = q.Encode()
	return u.String()
}

func PKCEChallengeS256(verifier string) string {
	sum := sha256.Sum256([]byte(verifier))
	return base64.RawURLEncoding.EncodeToString(sum[:])
}

func VerifyPKCES256(verifier, expectedChallenge string) bool {
	actual := PKCEChallengeS256(verifier)
	return subtle.ConstantTimeCompare([]byte(actual), []byte(expectedChallenge)) == 1
}

func hashToken(raw string) []byte {
	sum := sha256.Sum256([]byte(raw))
	return sum[:]
}

func randomBase64URL(nBytes int) (string, error) {
	b := make([]byte, nBytes)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(b), nil
}

func extractIP(remoteAddr string) string {
	host, _, err := net.SplitHostPort(strings.TrimSpace(remoteAddr))
	if err != nil {
		host = strings.TrimSpace(remoteAddr)
	}
	if ip := net.ParseIP(host); ip != nil {
		return ip.String()
	}
	return ""
}
