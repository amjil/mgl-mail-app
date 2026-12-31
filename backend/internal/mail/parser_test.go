package mail

import (
	"bytes"
	"encoding/base64"
	"strings"
	"testing"

	"golang.org/x/text/encoding/simplifiedchinese"
)

func TestDecodeHeader_And_GB18030(t *testing.T) {
	gbkBytes, err := simplifiedchinese.GB18030.NewEncoder().Bytes([]byte("测试邮件标题"))
	if err != nil {
		t.Fatalf("encode gbk: %v", err)
	}
	encodedHeader := "=?GBK?B?" + base64.StdEncoding.EncodeToString(gbkBytes) + "?="
	if got := DecodeHeader(encodedHeader); got != "测试邮件标题" {
		t.Fatalf("DecodeHeader got %q, want 测试邮件标题", got)
	}

	bodyRaw := base64.StdEncoding.EncodeToString(gbkBytes)
	gotBody, err := DecodeTextPart([]byte(bodyRaw), "base64", "gb2312")
	if err != nil {
		t.Fatalf("DecodeTextPart: %v", err)
	}
	if gotBody != "测试邮件标题" {
		t.Fatalf("DecodeTextPart got %q, want 测试邮件标题", gotBody)
	}
}

func TestFilenameSafetyAndDangerousDetection(t *testing.T) {
	if got := SanitizeFilename("../../etc/passwd"); got != "passwd" {
		t.Fatalf("path traversal not stripped: %q", got)
	}
	if got := SanitizeFilename("..\\..\\evil.exe\r\nX-Inject: 1"); got != "evil.exeX-Inject: 1" {
		t.Fatalf("unexpected sanitized filename: %q", got)
	}
	if !IsDangerousAttachment("invoice.html", "text/plain") {
		t.Fatal("expected .html to be flagged dangerous")
	}
	if !IsDangerousAttachment("logo.bin", "image/svg+xml") {
		t.Fatal("expected image/svg+xml to be flagged dangerous")
	}
	if IsDangerousAttachment("report.pdf", "application/pdf") {
		t.Fatal("expected pdf not to be flagged dangerous")
	}

	cd := ContentDispositionAttachment("ᠮᠣᠩᠭᠣᠯ 报告.pdf")
	if !strings.Contains(cd, "attachment;") || !strings.Contains(cd, "filename*=UTF-8''") {
		t.Fatalf("unexpected Content-Disposition: %s", cd)
	}
}

func TestParseMessage_MultipartWithInlineAndAttachment(t *testing.T) {
	raw := strings.Join([]string{
		"From: Alice <alice@example.com>",
		"Subject: Test",
		"MIME-Version: 1.0",
		`Content-Type: multipart/mixed; boundary="outer"`,
		"",
		"--outer",
		`Content-Type: multipart/alternative; boundary="inner"`,
		"",
		"--inner",
		"Content-Type: text/plain; charset=utf-8",
		"",
		"Hello Mongolian ᠮᠣᠩᠭᠣᠯ",
		"--inner",
		"Content-Type: text/html; charset=utf-8",
		"",
		"<p>Hello <b>Mongolian</b></p>",
		"--inner--",
		"--outer",
		"Content-Type: image/png; name=inline.png",
		"Content-ID: <img1@amjil>",
		"Content-Disposition: inline; filename=inline.png",
		"Content-Transfer-Encoding: base64",
		"",
		"iVBORw0KGgo=",
		"--outer",
		"Content-Type: application/pdf; name=doc.pdf",
		"Content-Disposition: attachment; filename=doc.pdf",
		"Content-Transfer-Encoding: base64",
		"",
		"JVBERi0xLjQ=",
		"--outer--",
		"",
	}, "\r\n")

	parsed, err := ParseMessage(bytes.NewBufferString(raw))
	if err != nil {
		t.Fatalf("ParseMessage: %v", err)
	}
	if !strings.Contains(parsed.TextBody, "ᠮᠣᠩᠭᠣᠯ") {
		t.Fatalf("unexpected text body: %q", parsed.TextBody)
	}
	if !strings.Contains(parsed.HTMLBody, "<b>Mongolian</b>") {
		t.Fatalf("unexpected html body: %q", parsed.HTMLBody)
	}
	if len(parsed.InlineAttachments) != 1 || parsed.InlineAttachments[0].ContentID != "img1@amjil" || parsed.InlineAttachments[0].PartID != "2" {
		t.Fatalf("unexpected inline attachments: %+v", parsed.InlineAttachments)
	}
	if len(parsed.Attachments) != 1 || parsed.Attachments[0].Filename != "doc.pdf" || parsed.Attachments[0].PartID != "3" {
		t.Fatalf("unexpected attachments: %+v", parsed.Attachments)
	}
}

func TestMakeSnippet_StripsMSOCommentsAndXML(t *testing.T) {
	raw := `<!--[if gte mso 9]><xml><o:OfficeDocumentSettings><o:PixelsPerInch>96</o:PixelsPerInch></o:OfficeDocumentSettings></xml><![endif]--><p>十二月 28 过去数年</p>`
	got := MakeSnippet("", raw, 80)
	if got != "十二月 28 过去数年" {
		t.Fatalf("got %q, want 十二月 28 过去数年", got)
	}
}

func TestMakeSnippet_StripsDanglingCommentFragments(t *testing.T) {
	raw := `<!--[if gte mso 9]><xml><o:PixelsPerInch>96</o:PixelsPerInch></xml><![endif]-->-->--><p>Hello</p><!--`
	got := MakeSnippet("", raw, 80)
	if got != "Hello" {
		t.Fatalf("got %q, want Hello", got)
	}
}

func TestMakeSnippet_StripsMatchingNonContentBlocks(t *testing.T) {
	raw := `<html><head><title>Subject</title>hidden</head><body><header>Hello</header><xml>96</xml><noscript>no</noscript><style>p{}</style><p>World</p></body></html>`
	got := MakeSnippet("", raw, 80)
	if got != "Hello World" {
		t.Fatalf("got %q, want Hello World", got)
	}
}

func TestMakeSnippet_StripsDividerRuns(t *testing.T) {
	cases := []struct{ text, html, want string }{
		{"-----\nHello\n=====World____\n*** ~~~ e-mail a=b", "", "Hello World e-mail a=b"},
		{"", "<p>Hello</p><p>------</p><p>World</p>", "Hello World"},
		{"----------", "", ""},
	}
	for _, c := range cases {
		if got := MakeSnippet(c.text, c.html, 80); got != c.want {
			t.Errorf("MakeSnippet(%q, %q) = %q, want %q", c.text, c.html, got, c.want)
		}
	}
}
