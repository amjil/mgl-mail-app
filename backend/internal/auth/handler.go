package auth

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
)

type ctxKey struct{}

func UserFromContext(ctx context.Context) (*User, bool) {
	u, ok := ctx.Value(ctxKey{}).(*User)
	return u, ok && u != nil
}

type Handler struct {
	svc *Service
}

func NewHandler(svc *Service) *Handler {
	return &Handler{svc: svc}
}

func (h *Handler) Config(w http.ResponseWriter, r *http.Request) {
	if !h.svc.Enabled() {
		writeJSON(w, http.StatusServiceUnavailable, map[string]any{
			"ok":      false,
			"enabled": false,
			"error":   "mgl id login is disabled",
		})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":       true,
		"enabled":  true,
		"provider": "mgl_id",
	})
}

func (h *Handler) Start(w http.ResponseWriter, r *http.Request) {
	var body struct {
		CodeChallenge string `json:"code_challenge"`
		RedirectURI   string `json:"redirect_uri"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 8<<10)).Decode(&body); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_request", "invalid json body")
		return
	}

	authURL, state, expiresIn, err := h.svc.StartOIDC(r.Context(), body.CodeChallenge, body.RedirectURI)
	if err != nil {
		switch {
		case errors.Is(err, ErrOIDCDisabled):
			writeError(w, http.StatusServiceUnavailable, "provider_unavailable", err.Error())
		case errors.Is(err, ErrInvalidRedirect), errors.Is(err, ErrInvalidVerifier):
			writeError(w, http.StatusBadRequest, "invalid_request", err.Error())
		default:
			writeError(w, http.StatusBadGateway, "provider_unavailable", "failed to contact mgl-id")
		}
		return
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"ok":            true,
		"authorize_url": authURL,
		"state":         state,
		"expires_in":    expiresIn,
	})
}

func (h *Handler) Callback(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	redirectTarget, err := h.svc.HandleCallback(r.Context(), q.Get("state"), q.Get("code"), q.Get("error"))
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid_state", "invalid or expired login state")
		return
	}
	http.Redirect(w, r, redirectTarget, http.StatusFound)
}

func (h *Handler) Exchange(w http.ResponseWriter, r *http.Request) {
	var body struct {
		State        string `json:"state"`
		CodeVerifier string `json:"code_verifier"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 8<<10)).Decode(&body); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_request", "invalid json body")
		return
	}

	tok, user, err := h.svc.ExchangeOIDC(r.Context(), body.State, body.CodeVerifier, r.UserAgent(), r.RemoteAddr)
	if err != nil {
		var failed *OIDCLoginFailedError
		switch {
		case errors.Is(err, ErrStatePending):
			writeJSON(w, http.StatusAccepted, map[string]any{"ok": false, "pending": true})
		case errors.Is(err, ErrInvalidState):
			writeError(w, http.StatusNotFound, "invalid_state", "login state not found or already used")
		case errors.Is(err, ErrStateExpired):
			writeError(w, http.StatusGone, "expired", "login request expired")
		case errors.Is(err, ErrInvalidVerifier):
			writeError(w, http.StatusUnauthorized, "invalid_verifier", "pkce verification failed")
		case errors.As(err, &failed):
			writeError(w, http.StatusUnauthorized, failed.Code, failed.Error())
		default:
			writeError(w, http.StatusInternalServerError, "internal_error", "exchange failed")
		}
		return
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"ok":    true,
		"token": tok,
		"user":  user,
	})
}

func (h *Handler) Logout(w http.ResponseWriter, r *http.Request) {
	_ = h.svc.Logout(r.Context(), bearerToken(r))
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (h *Handler) Me(w http.ResponseWriter, r *http.Request) {
	u, ok := UserFromContext(r.Context())
	if !ok {
		writeError(w, http.StatusUnauthorized, "unauthorized", "authentication required")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "user": u})
}

func (h *Handler) Middleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		token := bearerToken(r)
		if token == "" {
			writeError(w, http.StatusUnauthorized, "unauthorized", "missing bearer token")
			return
		}
		u, err := h.svc.AuthenticateBearer(r.Context(), token)
		if err != nil {
			writeError(w, http.StatusUnauthorized, "unauthorized", "invalid or expired token")
			return
		}
		ctx := context.WithValue(r.Context(), ctxKey{}, u)
		next.ServeHTTP(w, r.WithContext(ctx))
	})
}

func bearerToken(r *http.Request) string {
	hdr := strings.TrimSpace(r.Header.Get("Authorization"))
	if len(hdr) < 8 || !strings.EqualFold(hdr[:7], "Bearer ") {
		return ""
	}
	return strings.TrimSpace(hdr[7:])
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func writeError(w http.ResponseWriter, status int, code, msg string) {
	writeJSON(w, status, map[string]any{
		"ok":    false,
		"code":  code,
		"error": msg,
	})
}
