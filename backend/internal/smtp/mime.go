package smtp

import (
	"bytes"
	"crypto/rand"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"mime"
	stdmail "net/mail"
	"strings"
	"time"

	"github.com/amjil/mgl-mail/backend/internal/mail"
)

const (
	MaxTotalSendBytes = 30 * 1024 * 1024 // 30MB cap for a single outbound message
	MaxRecipients     = 100
	base64LineLength  = 76
)

type OutgoingFile struct {
	Filename    string
	ContentType string
	ContentID   string // Non-empty means an inline cid: image
	Data        []byte
}

type OutgoingMessage struct {
	FromName    string
	FromAddress string
	To          []string
	CC          []string
	BCC         []string
	ReplyTo     string
	InReplyTo   string
	References  []string
	Subject     string
	TextBody    string
	HTMLBody    string
	InlineFiles []OutgoingFile
	Attachments []OutgoingFile
}

type BuiltMIME struct {
	MessageID  string
	EnvelopeTo []string
	Raw        []byte
}

// BuildMessage validates recipients and assembles a standard RFC 5322 + MIME message.
// BCC addresses are placed only in EnvelopeTo and never written to headers.
func BuildMessage(msg OutgoingMessage) (*BuiltMIME, error) {
	fromAddr, err := stdmail.ParseAddress(strings.TrimSpace(msg.FromAddress))
	if err != nil {
		return nil, fmt.Errorf("invalid from address: %w", err)
	}
	if name := stripCRLF(msg.FromName); name != "" && fromAddr.Name == "" {
		fromAddr.Name = name
	}

	toAddrs, err := parseAddressList(msg.To)
	if err != nil {
		return nil, fmt.Errorf("invalid to address: %w", err)
	}
	ccAddrs, err := parseAddressList(msg.CC)
	if err != nil {
		return nil, fmt.Errorf("invalid cc address: %w", err)
	}
	bccAddrs, err := parseAddressList(msg.BCC)
	if err != nil {
		return nil, fmt.Errorf("invalid bcc address: %w", err)
	}

	envelopeTo := collectUniqueEmails(toAddrs, ccAddrs, bccAddrs)
	if len(envelopeTo) == 0 {
		return nil, errors.New("at least one recipient (to/cc/bcc) is required")
	}
	if len(envelopeTo) > MaxRecipients {
		return nil, fmt.Errorf("too many recipients (max %d)", MaxRecipients)
	}

	textBody := strings.TrimSpace(msg.TextBody)
	htmlBody := strings.TrimSpace(msg.HTMLBody)
	if textBody == "" && htmlBody == "" {
		return nil, errors.New("email body (text_body or html_body) is required")
	}
	if textBody == "" && htmlBody != "" {
		// Generate a plain-text fallback for deliverability and text-only clients.
		textBody = mail.MakeSnippet(htmlBody, htmlBody, 4000)
	}

	var totalBytes int64 = int64(len(textBody) + len(htmlBody))
	for _, f := range msg.InlineFiles {
		totalBytes += int64(len(f.Data))
	}
	for _, f := range msg.Attachments {
		totalBytes += int64(len(f.Data))
	}
	if totalBytes > MaxTotalSendBytes {
		return nil, fmt.Errorf("message exceeds maximum size of %d bytes", MaxTotalSendBytes)
	}

	msgID := generateMessageID(fromAddr.Address)
	var buf bytes.Buffer

	writeHeader(&buf, "From", formatAddress(fromAddr))
	if len(toAddrs) > 0 {
		writeHeader(&buf, "To", formatAddresses(toAddrs))
	}
	if len(ccAddrs) > 0 {
		writeHeader(&buf, "Cc", formatAddresses(ccAddrs))
	}
	if replyTo := strings.TrimSpace(msg.ReplyTo); replyTo != "" {
		if rt, rtErr := stdmail.ParseAddress(replyTo); rtErr == nil {
			writeHeader(&buf, "Reply-To", formatAddress(rt))
		}
	}
	writeHeader(&buf, "Subject", encodeHeaderValue(msg.Subject))
	writeHeader(&buf, "Date", time.Now().Format(time.RFC1123Z))
	writeHeader(&buf, "Message-ID", msgID)
	if inReplyTo := sanitizeMsgIDToken(msg.InReplyTo); inReplyTo != "" {
		writeHeader(&buf, "In-Reply-To", inReplyTo)
	}
	if len(msg.References) > 0 {
		refs := make([]string, 0, len(msg.References))
		for _, r := range msg.References {
			if tok := sanitizeMsgIDToken(r); tok != "" {
				refs = append(refs, tok)
			}
		}
		if len(refs) > 0 {
			writeHeader(&buf, "References", strings.Join(refs, " "))
		}
	}
	writeHeader(&buf, "MIME-Version", "1.0")
	writeHeader(&buf, "X-Mailer", "mgl-mail/1.0")

	hasAttachments := len(msg.Attachments) > 0
	hasInline := len(msg.InlineFiles) > 0 && htmlBody != ""

	if hasAttachments {
		mixedBoundary := newBoundary("mixed")
		writeHeader(&buf, "Content-Type", fmt.Sprintf(`multipart/mixed; boundary="%s"`, mixedBoundary))
		buf.WriteString("\r\n")

		fmt.Fprintf(&buf, "--%s\r\n", mixedBoundary)
		writeBodyPart(&buf, textBody, htmlBody, msg.InlineFiles, hasInline)
		buf.WriteString("\r\n")

		for _, att := range msg.Attachments {
			fmt.Fprintf(&buf, "--%s\r\n", mixedBoundary)
			writeFilePart(&buf, att, false)
			buf.WriteString("\r\n")
		}
		fmt.Fprintf(&buf, "--%s--\r\n", mixedBoundary)
	} else {
		writeBodyPart(&buf, textBody, htmlBody, msg.InlineFiles, hasInline)
	}

	return &BuiltMIME{
		MessageID:  msgID,
		EnvelopeTo: envelopeTo,
		Raw:        buf.Bytes(),
	}, nil
}

func writeBodyPart(w *bytes.Buffer, textBody, htmlBody string, inlineFiles []OutgoingFile, hasInline bool) {
	if hasInline {
		relBoundary := newBoundary("rel")
		writeHeader(w, "Content-Type", fmt.Sprintf(`multipart/related; boundary="%s"`, relBoundary))
		w.WriteString("\r\n")

		fmt.Fprintf(w, "--%s\r\n", relBoundary)
		writeAlternativePart(w, textBody, htmlBody)
		w.WriteString("\r\n")

		for _, inf := range inlineFiles {
			fmt.Fprintf(w, "--%s\r\n", relBoundary)
			writeFilePart(w, inf, true)
			w.WriteString("\r\n")
		}
		fmt.Fprintf(w, "--%s--\r\n", relBoundary)
		return
	}
	writeAlternativePart(w, textBody, htmlBody)
}

func writeAlternativePart(w *bytes.Buffer, textBody, htmlBody string) {
	if htmlBody == "" {
		writeTextSegment(w, "text/plain", textBody)
		return
	}
	altBoundary := newBoundary("alt")
	writeHeader(w, "Content-Type", fmt.Sprintf(`multipart/alternative; boundary="%s"`, altBoundary))
	w.WriteString("\r\n")

	fmt.Fprintf(w, "--%s\r\n", altBoundary)
	writeTextSegment(w, "text/plain", textBody)
	w.WriteString("\r\n")

	fmt.Fprintf(w, "--%s\r\n", altBoundary)
	writeTextSegment(w, "text/html", htmlBody)
	w.WriteString("\r\n")

	fmt.Fprintf(w, "--%s--\r\n", altBoundary)
}

func writeTextSegment(w *bytes.Buffer, mediaType, body string) {
	writeHeader(w, "Content-Type", mediaType+`; charset="UTF-8"`)
	writeHeader(w, "Content-Transfer-Encoding", "base64")
	w.WriteString("\r\n")
	writeBase64Lines(w, []byte(body))
}

func writeFilePart(w *bytes.Buffer, f OutgoingFile, inline bool) {
	cleanName := mail.SanitizeFilename(f.Filename)
	ct := strings.TrimSpace(strings.Split(f.ContentType, ";")[0])
	if ct == "" {
		ct = "application/octet-stream"
	}
	ct = stripCRLF(ct)

	encodedName := mime.BEncoding.Encode("UTF-8", cleanName)
	writeHeader(w, "Content-Type", fmt.Sprintf(`%s; name="%s"`, ct, encodedName))
	writeHeader(w, "Content-Transfer-Encoding", "base64")

	if inline {
		cid := strings.Trim(stripCRLF(f.ContentID), "<>")
		if cid == "" {
			cid = newBoundary("cid")
		}
		writeHeader(w, "Content-ID", "<"+cid+">")
		writeHeader(w, "Content-Disposition", fmt.Sprintf(`inline; filename="%s"`, encodedName))
	} else {
		writeHeader(w, "Content-Disposition", mail.ContentDispositionAttachment(cleanName))
	}
	w.WriteString("\r\n")
	writeBase64Lines(w, f.Data)
}

func writeBase64Lines(w io.Writer, data []byte) {
	if len(data) == 0 {
		return
	}
	encoded := base64.StdEncoding.EncodeToString(data)
	for i := 0; i < len(encoded); i += base64LineLength {
		end := i + base64LineLength
		if end > len(encoded) {
			end = len(encoded)
		}
		_, _ = io.WriteString(w, encoded[i:end])
		_, _ = io.WriteString(w, "\r\n")
	}
}

func writeHeader(w *bytes.Buffer, key, val string) {
	w.WriteString(stripCRLF(key))
	w.WriteString(": ")
	w.WriteString(stripCRLF(val))
	w.WriteString("\r\n")
}

func encodeHeaderValue(raw string) string {
	clean := stripCRLF(strings.TrimSpace(raw))
	if clean == "" {
		return ""
	}
	return mime.BEncoding.Encode("UTF-8", clean)
}

func formatAddress(a *stdmail.Address) string {
	if a.Name == "" {
		return "<" + stripCRLF(a.Address) + ">"
	}
	return fmt.Sprintf("%s <%s>", mime.BEncoding.Encode("UTF-8", stripCRLF(a.Name)), stripCRLF(a.Address))
}

func formatAddresses(list []*stdmail.Address) string {
	out := make([]string, len(list))
	for i, a := range list {
		out[i] = formatAddress(a)
	}
	return strings.Join(out, ", ")
}

func parseAddressList(raw []string) ([]*stdmail.Address, error) {
	out := make([]*stdmail.Address, 0, len(raw))
	for _, item := range raw {
		s := strings.TrimSpace(item)
		if s == "" {
			continue
		}
		parsed, err := stdmail.ParseAddressList(s)
		if err != nil {
			single, sErr := stdmail.ParseAddress(s)
			if sErr != nil {
				return nil, fmt.Errorf("%q: %w", s, sErr)
			}
			out = append(out, single)
			continue
		}
		out = append(out, parsed...)
	}
	return out, nil
}

func collectUniqueEmails(groups ...[]*stdmail.Address) []string {
	seen := make(map[string]struct{})
	out := make([]string, 0)
	for _, g := range groups {
		for _, a := range g {
			addr := strings.TrimSpace(a.Address)
			key := strings.ToLower(addr)
			if addr == "" {
				continue
			}
			if _, ok := seen[key]; ok {
				continue
			}
			seen[key] = struct{}{}
			out = append(out, addr)
		}
	}
	return out
}

func generateMessageID(fromEmail string) string {
	domain := "amjil.net"
	if parts := strings.SplitN(fromEmail, "@", 2); len(parts) == 2 && strings.TrimSpace(parts[1]) != "" {
		domain = stripCRLF(strings.TrimSpace(parts[1]))
	}
	b := make([]byte, 12)
	_, _ = rand.Read(b)
	return fmt.Sprintf("<%d.%s@%s>", time.Now().UnixNano(), hex.EncodeToString(b), domain)
}

func newBoundary(prefix string) string {
	b := make([]byte, 12)
	_, _ = rand.Read(b)
	return fmt.Sprintf("mgl-%s-%s", prefix, hex.EncodeToString(b))
}

func stripCRLF(s string) string {
	return strings.NewReplacer("\r", "", "\n", "").Replace(s)
}

func sanitizeMsgIDToken(raw string) string {
	s := strings.TrimSpace(stripCRLF(raw))
	if s == "" {
		return ""
	}
	if !strings.HasPrefix(s, "<") {
		s = "<" + s
	}
	if !strings.HasSuffix(s, ">") {
		s = s + ">"
	}
	return s
}
