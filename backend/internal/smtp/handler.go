package smtp

import (
	"encoding/json"
	"errors"
	"io"
	"mime/multipart"
	"net/http"
	"strings"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"

	"github.com/amjil/mgl-mail/backend/internal/account"
	"github.com/amjil/mgl-mail/backend/internal/auth"
	"github.com/amjil/mgl-mail/backend/internal/mail"
)

const maxMultipartRequestBytes = 35 * 1024 * 1024 // 35 MB including multipart boundary overhead

type sendMetadata struct {
	FromName   string   `json:"from_name,omitempty"`
	To         []string `json:"to"`
	CC         []string `json:"cc,omitempty"`
	BCC        []string `json:"bcc,omitempty"`
	ReplyTo    string   `json:"reply_to,omitempty"`
	InReplyTo  string   `json:"in_reply_to,omitempty"`
	References []string `json:"references,omitempty"`
	Subject    string   `json:"subject"`
	TextBody   string   `json:"text_body,omitempty"`
	HTMLBody   string   `json:"html_body,omitempty"`
	// InlineCIDs corresponds in order to multipart inline_files (for example ["img-1@mgl"]).
	InlineCIDs []string `json:"inline_cids,omitempty"`
}

type Handler struct {
	svc *Service
}

func NewHandler(svc *Service) *Handler {
	return &Handler{svc: svc}
}

func (h *Handler) Send(w http.ResponseWriter, r *http.Request) {
	u, ok := auth.UserFromContext(r.Context())
	if !ok {
		writeError(w, http.StatusUnauthorized, "unauthorized", "authentication required")
		return
	}
	accID, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid_id", "invalid account id")
		return
	}

	msg, err := parseSendRequest(w, r)
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid_request", err.Error())
		return
	}

	res, err := h.svc.Send(r.Context(), u.ID, accID, msg)
	if err != nil {
		switch {
		case errors.Is(err, account.ErrNotFound):
			writeError(w, http.StatusNotFound, "not_found", "account not found")
		case errors.Is(err, ErrValidation):
			writeError(w, http.StatusBadRequest, "validation_error", err.Error())
		default:
			writeError(w, http.StatusInternalServerError, "internal_error", err.Error())
		}
		return
	}

	httpStatus := http.StatusOK
	if res.Status == StatusFailed {
		httpStatus = http.StatusBadGateway
	} else if res.Status == StatusUnknown {
		httpStatus = http.StatusGatewayTimeout
	}
	writeJSON(w, httpStatus, map[string]any{
		"ok":     res.Status == StatusSubmitted,
		"result": res,
	})
}

func parseSendRequest(w http.ResponseWriter, r *http.Request) (OutgoingMessage, error) {
	ct := strings.ToLower(strings.TrimSpace(r.Header.Get("Content-Type")))

	// 1. Pure JSON send without attachments
	if strings.HasPrefix(ct, "application/json") {
		var meta sendMetadata
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4<<20)).Decode(&meta); err != nil {
			return OutgoingMessage{}, errors.New("invalid json body")
		}
		return metadataToOutgoing(meta), nil
	}

	// 2. multipart/form-data with metadata + inline_files + attachments
	r.Body = http.MaxBytesReader(w, r.Body, maxMultipartRequestBytes)
	if err := r.ParseMultipartForm(8 << 20); err != nil {
		return OutgoingMessage{}, errors.New("invalid multipart form or payload exceeds 35MB")
	}
	defer func() {
		if r.MultipartForm != nil {
			_ = r.MultipartForm.RemoveAll()
		}
	}()

	metaRaw := strings.TrimSpace(r.FormValue("metadata"))
	if metaRaw == "" {
		return OutgoingMessage{}, errors.New("missing metadata field in multipart form")
	}
	var meta sendMetadata
	if err := json.Unmarshal([]byte(metaRaw), &meta); err != nil {
		return OutgoingMessage{}, errors.New("invalid metadata json")
	}

	out := metadataToOutgoing(meta)

	if r.MultipartForm != nil {
		for _, fh := range r.MultipartForm.File["attachments"] {
			fileObj, err := readMultipartFile(fh, "")
			if err != nil {
				return OutgoingMessage{}, err
			}
			out.Attachments = append(out.Attachments, fileObj)
		}
		for idx, fh := range r.MultipartForm.File["inline_files"] {
			cid := ""
			if idx < len(meta.InlineCIDs) {
				cid = meta.InlineCIDs[idx]
			}
			fileObj, err := readMultipartFile(fh, cid)
			if err != nil {
				return OutgoingMessage{}, err
			}
			out.InlineFiles = append(out.InlineFiles, fileObj)
		}
	}
	return out, nil
}

func metadataToOutgoing(meta sendMetadata) OutgoingMessage {
	return OutgoingMessage{
		FromName:   meta.FromName,
		To:         meta.To,
		CC:         meta.CC,
		BCC:        meta.BCC,
		ReplyTo:    meta.ReplyTo,
		InReplyTo:  meta.InReplyTo,
		References: meta.References,
		Subject:    meta.Subject,
		TextBody:   meta.TextBody,
		HTMLBody:   meta.HTMLBody,
	}
}

func readMultipartFile(fh *multipart.FileHeader, cid string) (OutgoingFile, error) {
	if fh.Size > mail.MaxAttachmentDownloadBytes {
		return OutgoingFile{}, errors.New("single attachment exceeds 25MB limit")
	}
	f, err := fh.Open()
	if err != nil {
		return OutgoingFile{}, err
	}
	defer f.Close()

	data, err := io.ReadAll(io.LimitReader(f, mail.MaxAttachmentDownloadBytes+1))
	if err != nil {
		return OutgoingFile{}, err
	}
	if int64(len(data)) > mail.MaxAttachmentDownloadBytes {
		return OutgoingFile{}, errors.New("single attachment exceeds 25MB limit")
	}

	ct := fh.Header.Get("Content-Type")
	if ct == "" {
		ct = http.DetectContentType(data)
	}
	return OutgoingFile{
		Filename:    mail.SanitizeFilename(fh.Filename),
		ContentType: ct,
		ContentID:   cid,
		Data:        data,
	}, nil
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
