package mail

import (
	"bytes"
	"encoding/base64"
	"fmt"
	"io"
	"mime/quotedprintable"
	"strings"

	"github.com/emersion/go-message"
)

const MaxBodyPartBytes int64 = 4 * 1024 * 1024 // 4MB cap for a single text/HTML body part

type AttachmentMeta struct {
	PartID      string `json:"part_id"`
	Filename    string `json:"filename"`
	ContentType string `json:"content_type"`
	Size        int64  `json:"size"`
	ContentID   string `json:"content_id,omitempty"`
	IsInline    bool   `json:"is_inline"`
	Dangerous   bool   `json:"dangerous"`
}

type ParsedBody struct {
	TextBody          string           `json:"text_body,omitempty"`
	HTMLBody          string           `json:"html_body,omitempty"`
	Snippet           string           `json:"snippet,omitempty"`
	InlineAttachments []AttachmentMeta `json:"inline_attachments"`
	Attachments       []AttachmentMeta `json:"attachments"`
}

// WrapTransferDecoder wraps a streaming decoder based on the MIME Content-Transfer-Encoding.
func WrapTransferDecoder(encodingName string, r io.Reader) io.Reader {
	switch strings.ToLower(strings.TrimSpace(encodingName)) {
	case "base64":
		return base64.NewDecoder(base64.StdEncoding, &stripWhitespaceReader{r: r})
	case "quoted-printable":
		return quotedprintable.NewReader(r)
	default:
		return r
	}
}

// DecodeTextPart applies transfer decoding and charset decoding to a fetched IMAP text/HTML part.
func DecodeTextPart(raw []byte, transferEncoding, cs string) (string, error) {
	r := WrapTransferDecoder(transferEncoding, bytes.NewReader(raw))
	r = DecodeCharset(cs, r)
	data, err := io.ReadAll(io.LimitReader(r, MaxBodyPartBytes))
	if err != nil {
		return "", err
	}
	return string(data), nil
}

// ParseMessage is a generic MIME tree parser used by tests and as a fallback when the server omits BODYSTRUCTURE.
func ParseMessage(r io.Reader) (*ParsedBody, error) {
	entity, err := message.Read(r)
	if err != nil && !message.IsUnknownCharset(err) {
		return nil, err
	}
	out := &ParsedBody{
		InlineAttachments: make([]AttachmentMeta, 0),
		Attachments:       make([]AttachmentMeta, 0),
	}
	walkEntity(entity, "", out)
	out.Snippet = MakeSnippet(out.TextBody, out.HTMLBody, 160)
	return out, nil
}

func walkEntity(e *message.Entity, partPath string, out *ParsedBody) {
	if e == nil {
		return
	}
	if mr := e.MultipartReader(); mr != nil {
		idx := 0
		for {
			part, err := mr.NextPart()
			if err == io.EOF {
				break
			}
			if err != nil && !message.IsUnknownCharset(err) {
				break
			}
			idx++
			childPath := fmt.Sprintf("%d", idx)
			if partPath != "" {
				childPath = fmt.Sprintf("%s.%d", partPath, idx)
			}
			walkEntity(part, childPath, out)
		}
		return
	}

	if partPath == "" {
		partPath = "1"
	}

	mediaType, ctParams, _ := e.Header.ContentType()
	if mediaType == "" {
		mediaType = "text/plain"
	}
	mediaType = strings.ToLower(mediaType)

	disp, dispParams, _ := e.Header.ContentDisposition()
	disp = strings.ToLower(disp)
	cid := strings.Trim(strings.TrimSpace(e.Header.Get("Content-ID")), "<>")

	filename := dispParams["filename"]
	if filename == "" {
		filename = ctParams["name"]
	}

	isInlineMedia := disp != "attachment" && (cid != "" || (disp == "inline" && !strings.HasPrefix(mediaType, "text/")))
	isAttachment := !isInlineMedia && (disp == "attachment" || (filename != "" && mediaType != "text/plain" && mediaType != "text/html"))

	if isAttachment || isInlineMedia {
		n, _ := io.Copy(io.Discard, io.LimitReader(e.Body, MaxAttachmentDownloadBytes+1))
		cleanName := SanitizeFilename(filename)
		meta := AttachmentMeta{
			PartID:      partPath,
			Filename:    cleanName,
			ContentType: mediaType,
			Size:        n,
			ContentID:   cid,
			IsInline:    isInlineMedia,
			Dangerous:   IsDangerousAttachment(cleanName, mediaType),
		}
		if isInlineMedia {
			out.InlineAttachments = append(out.InlineAttachments, meta)
		} else {
			out.Attachments = append(out.Attachments, meta)
		}
		return
	}

	switch mediaType {
	case "text/plain":
		if out.TextBody == "" {
			data, _ := io.ReadAll(io.LimitReader(e.Body, MaxBodyPartBytes))
			out.TextBody = string(data)
		}
	case "text/html":
		if out.HTMLBody == "" {
			data, _ := io.ReadAll(io.LimitReader(e.Body, MaxBodyPartBytes))
			out.HTMLBody = string(data)
		}
	}
}

// stripWhitespaceReader drops newlines and whitespace from a base64 stream so non-standard wrapping still decodes.
type stripWhitespaceReader struct {
	r io.Reader
}

func (s *stripWhitespaceReader) Read(p []byte) (int, error) {
	n, err := s.r.Read(p)
	w := 0
	for i := 0; i < n; i++ {
		c := p[i]
		if c == '\r' || c == '\n' || c == ' ' || c == '\t' {
			continue
		}
		p[w] = c
		w++
	}
	return w, err
}
