package account

import (
	"encoding/json"
	"errors"
	"net/http"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"

	"github.com/amjil/mgl-mail/backend/internal/auth"
)

type Handler struct {
	svc *Service
}

func NewHandler(svc *Service) *Handler {
	return &Handler{svc: svc}
}

func (h *Handler) Providers(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":        true,
		"providers": ListPresets(),
	})
}

func (h *Handler) List(w http.ResponseWriter, r *http.Request) {
	u, ok := auth.UserFromContext(r.Context())
	if !ok {
		writeError(w, http.StatusUnauthorized, "unauthorized", "authentication required")
		return
	}
	items, err := h.svc.List(r.Context(), u.ID)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "internal_error", "failed to list accounts")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "accounts": items})
}

func (h *Handler) Get(w http.ResponseWriter, r *http.Request) {
	u, accID, ok := parseUserAndAccountID(w, r)
	if !ok {
		return
	}
	acc, err := h.svc.Get(r.Context(), u.ID, accID)
	if err != nil {
		handleServiceErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "account": acc})
}

func (h *Handler) Create(w http.ResponseWriter, r *http.Request) {
	u, ok := auth.UserFromContext(r.Context())
	if !ok {
		writeError(w, http.StatusUnauthorized, "unauthorized", "authentication required")
		return
	}
	var in CreateInput
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 32<<10)).Decode(&in); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_request", "invalid json body")
		return
	}

	acc, probe, err := h.svc.CreatePasswordAccount(r.Context(), u.ID, in)
	if err != nil {
		if probe != nil {
			writeJSON(w, http.StatusBadRequest, map[string]any{
				"ok":    false,
				"code":  "connection_failed",
				"error": err.Error(),
				"probe": probe,
			})
			return
		}
		handleServiceErr(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, map[string]any{
		"ok":      true,
		"account": acc,
		"probe":   probe,
	})
}

func (h *Handler) Update(w http.ResponseWriter, r *http.Request) {
	u, accID, ok := parseUserAndAccountID(w, r)
	if !ok {
		return
	}
	var in UpdateInput
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 32<<10)).Decode(&in); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_request", "invalid json body")
		return
	}

	acc, err := h.svc.Update(r.Context(), u.ID, accID, in)
	if err != nil {
		handleServiceErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "account": acc})
}

func (h *Handler) Delete(w http.ResponseWriter, r *http.Request) {
	u, accID, ok := parseUserAndAccountID(w, r)
	if !ok {
		return
	}
	if err := h.svc.Delete(r.Context(), u.ID, accID); err != nil {
		handleServiceErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (h *Handler) Test(w http.ResponseWriter, r *http.Request) {
	u, accID, ok := parseUserAndAccountID(w, r)
	if !ok {
		return
	}
	acc, res, err := h.svc.TestAndUpdateStatus(r.Context(), u.ID, accID)
	if err != nil {
		handleServiceErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":      res.IMAPOK && res.SMTPOK,
		"account": acc,
		"probe":   res,
	})
}

func (h *Handler) Reconnect(w http.ResponseWriter, r *http.Request) {
	_, accID, ok := parseUserAndAccountID(w, r)
	if !ok {
		return
	}
	h.svc.EvictConnection(accID)
	h.Test(w, r)
}

func (h *Handler) OAuthStart(w http.ResponseWriter, r *http.Request) {
	u, ok := auth.UserFromContext(r.Context())
	if !ok {
		writeError(w, http.StatusUnauthorized, "unauthorized", "authentication required")
		return
	}
	var body struct {
		Provider    string `json:"provider"`
		AccountName string `json:"account_name"`
		AccountID   string `json:"account_id,omitempty"`
		RedirectURI string `json:"redirect_uri"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 8<<10)).Decode(&body); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_request", "invalid json body")
		return
	}

	var accID *uuid.UUID
	if body.AccountID != "" {
		parsed, err := uuid.Parse(body.AccountID)
		if err != nil {
			writeError(w, http.StatusBadRequest, "invalid_request", "invalid account_id")
			return
		}
		accID = &parsed
	}

	authURL, err := h.svc.StartOAuthBind(r.Context(), u.ID, body.Provider, body.AccountName, body.RedirectURI, accID)
	if err != nil {
		if errors.Is(err, ErrOAuthNotConfigured) {
			writeError(w, http.StatusServiceUnavailable, "oauth_not_configured", err.Error())
			return
		}
		handleServiceErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "authorize_url": authURL})
}

func (h *Handler) OAuthCallback(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	target, err := h.svc.HandleOAuthCallback(r.Context(), q.Get("state"), q.Get("code"), q.Get("error"))
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid_state", "invalid or expired oauth state")
		return
	}
	http.Redirect(w, r, target, http.StatusFound)
}

func parseUserAndAccountID(w http.ResponseWriter, r *http.Request) (*auth.User, uuid.UUID, bool) {
	u, ok := auth.UserFromContext(r.Context())
	if !ok {
		writeError(w, http.StatusUnauthorized, "unauthorized", "authentication required")
		return nil, uuid.Nil, false
	}
	id, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid_id", "invalid account id")
		return nil, uuid.Nil, false
	}
	return u, id, true
}

func handleServiceErr(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, ErrNotFound):
		writeError(w, http.StatusNotFound, "not_found", "account not found")
	case errors.Is(err, ErrValidation):
		writeError(w, http.StatusBadRequest, "validation_error", err.Error())
	default:
		writeError(w, http.StatusInternalServerError, "internal_error", "request failed")
	}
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
