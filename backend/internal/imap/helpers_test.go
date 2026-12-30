package imap

import (
	"testing"

	goimap "github.com/emersion/go-imap/v2"
)

func TestClassifyFolderRole(t *testing.T) {
	if got := classifyFolderRole("INBOX", '/', nil); got != "inbox" {
		t.Fatalf("got %q, want inbox", got)
	}
	if got := classifyFolderRole("[Gmail]/Sent Mail", '/', []goimap.MailboxAttr{goimap.MailboxAttrSent}); got != "sent" {
		t.Fatalf("got %q, want sent", got)
	}
	if got := classifyFolderRole("已删除", '/', nil); got != "trash" {
		t.Fatalf("got %q, want trash", got)
	}
	if got := classifyFolderRole("Work/2026", '/', nil); got != "custom" {
		t.Fatalf("got %q, want custom", got)
	}
	if got := classifyFolderRole("草稿夹", '/', nil); got != "drafts" {
		t.Fatalf("got %q, want drafts", got)
	}
}

func TestParseAndFormatPartPath(t *testing.T) {
	p, err := parsePartPath("1.2.3")
	if err != nil || len(p) != 3 || p[0] != 1 || p[1] != 2 || p[2] != 3 {
		t.Fatalf("unexpected part path: %v, err=%v", p, err)
	}
	if formatPartPath(p) != "1.2.3" {
		t.Fatalf("formatPartPath mismatch")
	}
	if _, err := parsePartPath("1.0"); err == nil {
		t.Fatal("expected segment 0 to fail")
	}
	if _, err := parsePartPath("../1"); err == nil {
		t.Fatal("expected non-numeric segment to fail")
	}
}

func TestInspectBodyStructure(t *testing.T) {
	bs := &goimap.BodyStructureMultiPart{
		Subtype: "mixed",
		Children: []goimap.BodyStructure{
			&goimap.BodyStructureMultiPart{
				Subtype: "alternative",
				Children: []goimap.BodyStructure{
					&goimap.BodyStructureSinglePart{
						Type:     "text",
						Subtype:  "plain",
						Params:   map[string]string{"charset": "gbk"},
						Encoding: "base64",
					},
					&goimap.BodyStructureSinglePart{
						Type:     "text",
						Subtype:  "html",
						Params:   map[string]string{"charset": "utf-8"},
						Encoding: "quoted-printable",
					},
				},
			},
			&goimap.BodyStructureSinglePart{
				Type:     "image",
				Subtype:  "png",
				ID:       "<cid-logo>",
				Encoding: "base64",
				Size:     2048,
				Extended: &goimap.BodyStructureSinglePartExt{
					Disposition: &goimap.BodyStructureDisposition{
						Value:  "inline",
						Params: map[string]string{"filename": "logo.png"},
					},
				},
			},
			&goimap.BodyStructureSinglePart{
				Type:     "application",
				Subtype:  "pdf",
				Encoding: "base64",
				Size:     102400,
				Extended: &goimap.BodyStructureSinglePartExt{
					Disposition: &goimap.BodyStructureDisposition{
						Value:  "attachment",
						Params: map[string]string{"filename": "contract.pdf"},
					},
				},
			},
		},
	}

	sum := inspectBodyStructure(bs)
	if sum.TextPart == nil || sum.TextPart.PartID != "1.1" || sum.TextPart.Charset != "gbk" {
		t.Fatalf("unexpected text part: %+v", sum.TextPart)
	}
	if sum.HTMLPart == nil || sum.HTMLPart.PartID != "1.2" {
		t.Fatalf("unexpected html part: %+v", sum.HTMLPart)
	}
	if len(sum.InlineAttachments) != 1 || sum.InlineAttachments[0].PartID != "2" || sum.InlineAttachments[0].ContentID != "cid-logo" {
		t.Fatalf("unexpected inline attachments: %+v", sum.InlineAttachments)
	}
	if len(sum.Attachments) != 1 || sum.Attachments[0].PartID != "3" || sum.Attachments[0].Filename != "contract.pdf" {
		t.Fatalf("unexpected attachments: %+v", sum.Attachments)
	}
}

func TestSeqTailWindow(t *testing.T) {
	s, e := seqTailWindow(1000, 100)
	if s != 901 || e != 1000 {
		t.Fatalf("got %d..%d, want 901..1000", s, e)
	}
	s, e = seqTailWindow(30, 100)
	if s != 1 || e != 30 {
		t.Fatalf("got %d..%d, want 1..30", s, e)
	}
}

func TestFilterUIDsAtLeast(t *testing.T) {
	got := filterUIDsAtLeast([]goimap.UID{12, 50, 51, 90}, 50)
	if len(got) != 3 || got[0] != 50 || got[2] != 90 {
		t.Fatalf("unexpected filtered uids: %v", got)
	}
}

func TestMatchesSearchHeader_AndIMAPCommandError(t *testing.T) {
	hdr := MessageHeader{
		Subject: "This is a Test · ᠮᠣᠩᠭᠣᠯ\u180B",
		From:    []AddressInfo{{Name: "Amjil Buhkee", Address: "sender@amjil.net"}},
		Flags:   []string{`\Flagged`},
	}

	if !matchesSearchHeader(hdr, "test buhkee", true, true) {
		t.Fatal("expected multi-token unread+starred header to match")
	}
	if !matchesSearchHeader(hdr, "ᠮᠣᠩᠭᠣᠯ", false, false) {
		t.Fatal("expected traditional Mongolian FVS folding to match")
	}
	if matchesSearchHeader(hdr, "nonexistent", false, false) {
		t.Fatal("unexpected match for nonexistent keyword")
	}

	badErr := &goimap.Error{Type: goimap.StatusResponseTypeBad, Text: "Missing or invalid or unimplemented argument to UID SEARCH"}
	if !isIMAPCommandError(badErr) {
		t.Fatal("expected *goimap.Error to be detected as IMAP command error")
	}
}
