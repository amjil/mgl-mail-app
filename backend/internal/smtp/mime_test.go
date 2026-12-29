package smtp

import (
	"bytes"
	"io"
	"net/textproto"
	"strings"
	"testing"

	"github.com/amjil/mgl-mail/backend/internal/mail"
)

func TestBuildMessage_FullMultipartAndBCCIsolation(t *testing.T) {
	built, err := BuildMessage(OutgoingMessage{
		FromName:    "ᠠᠮᠵᠢᠯᠲᠤ",
		FromAddress: "sender@amjil.net",
		To:          []string{"Alice <alice@example.com>"},
		CC:          []string{"cc@example.com"},
		BCC:         []string{"secret-bcc@example.com"},
		Subject:     "ᠮᠣᠩᠭᠣᠯ ᠰᠢᠤᠳᠠᠨ\r\nX-Evil: injected",
		TextBody:    "ᠰᠠᠢᠨ ᠪᠠᠢᠨ᠎ᠠ ᠤᠤ",
		HTMLBody:    `<div style="writing-mode:vertical-lr"><p>ᠰᠠᠢᠨ ᠪᠠᠢᠨ᠎ᠠ ᠤᠤ</p><img src="cid:img1@mgl"></div>`,
		InlineFiles: []OutgoingFile{
			{Filename: "logo.png", ContentType: "image/png", ContentID: "img1@mgl", Data: []byte("fake-png-bytes")},
		},
		Attachments: []OutgoingFile{
			{Filename: "../../report.pdf", ContentType: "application/pdf", Data: []byte("fake-pdf-bytes")},
		},
	})
	if err != nil {
		t.Fatalf("BuildMessage: %v", err)
	}

	// Envelope must include To + CC + BCC
	if len(built.EnvelopeTo) != 3 {
		t.Fatalf("expected 3 envelope recipients, got %v", built.EnvelopeTo)
	}

	rawStr := string(built.Raw)
	// BCC must never appear in the raw MIME headers
	if strings.Contains(rawStr, "secret-bcc@example.com") {
		t.Fatal("BCC address leaked into MIME headers")
	}
	// CRLF injection must be stripped so no standalone X-Evil header appears
	if strings.Contains(rawStr, "\r\nX-Evil:") {
		t.Fatal("header injection detected")
	}
	parsed, err := mail.ParseMessage(bytes.NewReader(built.Raw))
	if err != nil {
		t.Fatalf("round-trip ParseMessage: %v", err)
	}
	if !strings.Contains(parsed.TextBody, "ᠰᠠᠢᠨ ᠪᠠᠢᠨ᠎ᠠ ᠤᠤ") {
		t.Fatalf("unexpected text body: %q", parsed.TextBody)
	}
	if !strings.Contains(parsed.HTMLBody, `cid:img1@mgl`) {
		t.Fatalf("unexpected html body: %q", parsed.HTMLBody)
	}
	if len(parsed.InlineAttachments) != 1 || parsed.InlineAttachments[0].ContentID != "img1@mgl" {
		t.Fatalf("unexpected inline attachments: %+v", parsed.InlineAttachments)
	}
	if len(parsed.Attachments) != 1 || parsed.Attachments[0].Filename != "report.pdf" {
		t.Fatalf("unexpected attachments: %+v", parsed.Attachments)
	}
}

func TestClassifyDataStageError(t *testing.T) {
	// Explicit server reject -> failed (retry is allowed)
	if got := classifyDataStageError(&textproto.Error{Code: 550, Msg: "Mailbox unavailable"}); got != StatusFailed {
		t.Fatalf("got %q, want failed", got)
	}
	// Mid-transfer disconnect -> unknown (must not auto-resend)
	if got := classifyDataStageError(io.ErrUnexpectedEOF); got != StatusUnknown {
		t.Fatalf("got %q, want unknown", got)
	}
}
