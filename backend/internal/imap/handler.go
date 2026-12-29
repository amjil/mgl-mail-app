package imap

import (
	"encoding/json"
	"errors"
	"net/http"
	"strconv"
	"strings"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"

	"github.com/amjil/mgl-mail/backend/internal/account"
	"github.com/amjil/mgl-mail/backend/internal/auth"
)

type Handler struct {
	svc *Service
}

func NewHandler(svc *Service) *Handler {
	return &Handler{svc: svc}
}

func (h *Handler) ListFolders(w http.ResponseWriter, r *http.Request) {
	u, accID, ok := parseUserAccount(w, r)
	if !ok {
		return
	}
	folders, err := h.svc.ListFolders(r.Context(), u.ID, accID)
	if err != nil {
		handleErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "folders": folders})
}

func (h *Handler) Sync(w http.ResponseWriter, r *http.Request) {
	u, accID, ok := parseUserAccount(w, r)
	if !ok {
		return
	}
	var body struct {
		Folder       string `json:"folder"`
		Limit        int    `json:"limit"`
		MinCachedUID uint32 `json:"min_cached_uid"`
		ForceInitial bool   `json:"force_initial"`
	}
	if r.Body != nil {
		_ = json.NewDecoder(http.MaxBytesReader(w, r.Body, 8<<10)).Decode(&body)
	}
	res, err := h.svc.SyncFolder(r.Context(), u.ID, accID, body.Folder, body.Limit, body.MinCachedUID, body.ForceInitial)
	if err != nil {
		handleErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "sync": res})
}

func (h *Handler) SearchMessages(w http.ResponseWriter, r *http.Request) {
	u, accID, ok := parseUserAccount(w, r)
	if !ok {
		return
	}
	q := r.URL.Query()
	unreadOnly := strings.EqualFold(q.Get("unread"), "true") || q.Get("unread") == "1"
	starredOnly := strings.EqualFold(q.Get("starred"), "true") || q.Get("starred") == "1"
	limit := int(parseUint32(q.Get("limit")))

	res, err := h.svc.SearchMessages(r.Context(), u.ID, accID, q.Get("folder"), q.Get("q"), unreadOnly, starredOnly, limit)
	if err != nil {
		handleErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "data": res})
}

func (h *Handler) SyncStatus(w http.ResponseWriter, r *http.Request) {
	u, accID, ok := parseUserAccount(w, r)
	if !ok {
		return
	}
	states, err := h.svc.GetSyncStatus(r.Context(), u.ID, accID)
	if err != nil {
		handleErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "states": states})
}

func (h *Handler) ListMessages(w http.ResponseWriter, r *http.Request) {
	u, accID, ok := parseUserAccount(w, r)
	if !ok {
		return
	}
	q := r.URL.Query()
	folder := q.Get("folder")
	uidValidity := parseUint32(q.Get("uid_validity"))
	beforeUID := parseUint32(q.Get("before_uid"))
	limit := int(parseUint32(q.Get("limit")))

	res, err := h.svc.ListMessages(r.Context(), u.ID, accID, folder, uidValidity, beforeUID, limit)
	if err != nil {
		handleErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "data": res})
}

func (h *Handler) GetMessageBody(w http.ResponseWriter, r *http.Request) {
	u, accID, ok := parseUserAccount(w, r)
	if !ok {
		return
	}
	uid := parseUint32(chi.URLParam(r, "uid"))
	q := r.URL.Query()
	res, err := h.svc.GetMessageBody(r.Context(), u.ID, accID, q.Get("folder"), parseUint32(q.Get("uid_validity")), uid)
	if err != nil {
		handleErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "message": res})
}

func (h *Handler) ListAttachments(w http.ResponseWriter, r *http.Request) {
	u, accID, ok := parseUserAccount(w, r)
	if !ok {
		return
	}
	uid := parseUint32(chi.URLParam(r, "uid"))
	q := r.URL.Query()
	attachments, inline, err := h.svc.ListAttachments(r.Context(), u.ID, accID, q.Get("folder"), parseUint32(q.Get("uid_validity")), uid)
	if err != nil {
		handleErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":                 true,
		"attachments":        attachments,
		"inline_attachments": inline,
	})
}

func (h *Handler) DownloadAttachment(w http.ResponseWriter, r *http.Request) {
	u, accID, ok := parseUserAccount(w, r)
	if !ok {
		return
	}
	uid := parseUint32(chi.URLParam(r, "uid"))
	partID := chi.URLParam(r, "partId")
	q := r.URL.Query()
	err := h.svc.StreamAttachment(r.Context(), u.ID, accID, q.Get("folder"), parseUint32(q.Get("uid_validity")), uid, partID, w)
	if err != nil {
		// If headers were already written, abort the stream instead of writing JSON again.
		if w.Header().Get("Content-Disposition") == "" {
			handleErr(w, err)
		}
	}
}

func (h *Handler) BatchAction(w http.ResponseWriter, r *http.Request) {
	u, accID, ok := parseUserAccount(w, r)
	if !ok {
		return
	}
	var in BatchActionInput
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 32<<10)).Decode(&in); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_request", "invalid json body")
		return
	}
	if err := h.svc.BatchAction(r.Context(), u.ID, accID, in); err != nil {
		handleErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func parseUserAccount(w http.ResponseWriter, r *http.Request) (*auth.User, uuid.UUID, bool) {
	u, ok := auth.UserFromContext(r.Context())
	if !ok {
		writeError(w, http.StatusUnauthorized, "unauthorized", "authentication required")
		return nil, uuid.Nil, false
	}
	accID, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid_id", "invalid account id")
		return nil, uuid.Nil, false
	}
	return u, accID, true
}

func parseUint32(raw string) uint32 {
	n, err := strconv.ParseUint(strings.TrimSpace(raw), 10, 32)
	if err != nil {
		return 0
	}
	return uint32(n)
}

func handleErr(w http.ResponseWriter, err error) {
	var authErr *AuthError
	switch {
	case errors.Is(err, account.ErrNotFound):
		writeError(w, http.StatusNotFound, "not_found", "account not found")
	case errors.Is(err, ErrMessageNotFound), errors.Is(err, ErrPartNotFound):
		writeError(w, http.StatusNotFound, "not_found", err.Error())
	case errors.Is(err, ErrUIDValidityChanged):
		writeError(w, http.StatusConflict, "uid_validity_changed", err.Error())
	case errors.Is(err, ErrAttachmentTooLarge):
		writeError(w, http.StatusRequestEntityTooLarge, "attachment_too_large", err.Error())
	case errors.Is(err, ErrValidation):
		writeError(w, http.StatusBadRequest, "validation_error", err.Error())
	case errors.As(err, &authErr):
		writeError(w, http.StatusUnauthorized, "mail_auth_failed", authErr.Error())
	default:
		writeError(w, http.StatusBadGateway, "imap_error", err.Error())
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
