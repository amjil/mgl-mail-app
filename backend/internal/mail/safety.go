package mail

import (
	"fmt"
	"html"
	"net/url"
	"path"
	"regexp"
	"strings"
	"unicode"
)

const MaxAttachmentDownloadBytes int64 = 25 * 1024 * 1024 // 25 MB

var dangerousExtensions = map[string]struct{}{
	".exe": {}, ".bat": {}, ".cmd": {}, ".com": {}, ".msi": {}, ".scr": {},
	".pif": {}, ".vbs": {}, ".vbe": {}, ".js": {}, ".jse": {}, ".mjs": {},
	".wsf": {}, ".wsh": {}, ".ps1": {}, ".psm1": {}, ".sh": {}, ".bash": {},
	".apk": {}, ".dmg": {}, ".pkg": {}, ".app": {}, ".hta": {}, ".jar": {},
	".html": {}, ".htm": {}, ".xhtml": {}, ".svg": {}, ".mhtml": {}, ".lnk": {},
}

var dangerousMediaTypes = map[string]struct{}{
	"text/html":                  {},
	"application/xhtml+xml":      {},
	"image/svg+xml":              {},
	"application/javascript":     {},
	"text/javascript":            {},
	"application/x-msdownload":   {},
	"application/x-sh":           {},
	"application/x-executable":   {},
	"application/vnd.android.package-archive": {},
}

// SanitizeFilename strips path traversal, newlines, and control characters so the name is safe for Content-Disposition.
func SanitizeFilename(raw string) string {
	decoded := DecodeHeader(raw)
	// Normalize backslashes and keep only the basename.
	decoded = strings.ReplaceAll(decoded, "\\", "/")
	base := path.Base(decoded)
	if base == "." || base == "/" || base == ".." {
		base = ""
	}

	var b strings.Builder
	b.Grow(len(base))
	for _, r := range base {
		if r < 0x20 || r == 0x7f || r == '"' || r == '/' || r == '\\' {
			continue
		}
		b.WriteRune(r)
	}
	clean := strings.TrimSpace(b.String())
	clean = strings.TrimLeft(clean, ".")
	if clean == "" {
		return "attachment"
	}
	// Truncate overly long names by rune, preserving the extension when possible.
	runes := []rune(clean)
	if len(runes) > 180 {
		ext := path.Ext(clean)
		extRunes := []rune(ext)
		if len(extRunes) > 0 && len(extRunes) < 20 {
			clean = string(runes[:180-len(extRunes)]) + ext
		} else {
			clean = string(runes[:180])
		}
	}
	return clean
}

// IsDangerousAttachment detects executables, installers, and HTML/SVG types that can carry script.
func IsDangerousAttachment(filename, contentType string) bool {
	ext := strings.ToLower(path.Ext(strings.TrimSpace(filename)))
	if _, ok := dangerousExtensions[ext]; ok {
		return true
	}
	mt := strings.ToLower(strings.TrimSpace(strings.Split(contentType, ";")[0]))
	_, ok := dangerousMediaTypes[mt]
	return ok
}

// ContentDispositionAttachment builds a download header with a legacy ASCII filename and an RFC 5987 UTF-8 filename.
func ContentDispositionAttachment(filename string) string {
	clean := SanitizeFilename(filename)
	var ascii strings.Builder
	for _, r := range clean {
		if r >= 0x20 && r <= 0x7e && r != '"' && r != '\\' && r != ';' {
			ascii.WriteRune(r)
		} else {
			ascii.WriteByte('_')
		}
	}
	fallback := strings.TrimSpace(ascii.String())
	if fallback == "" {
		fallback = "attachment"
	}
	// url.PathEscape keeps UTF-8 percent-encoding (spaces become %20).
	encoded := url.PathEscape(clean)
	return fmt.Sprintf(`attachment; filename="%s"; filename*=UTF-8''%s`, fallback, encoded)
}

var (
	htmlCommentRe     = regexp.MustCompile(`(?s)<!--.*?-->`)
	danglingCommentRe = regexp.MustCompile(`(?i)<!\[[^\]]*\]>|<!--|-->`)
	dividerRunRe      = regexp.MustCompile(`[-=_*~]{3,}`)
	styleScriptRe     = nonContentBlockRe("script", "style", "head", "title", "xml", "noscript")
	htmlTagRe         = regexp.MustCompile(`(?s)<[^>]+>`)
)

// nonContentBlockRe matches each block against its own closing tag, so a nested
// <title> does not end a <head> early and <header> is not mistaken for <head>.
func nonContentBlockRe(tags ...string) *regexp.Regexp {
	parts := make([]string, 0, len(tags))
	for _, tag := range tags {
		parts = append(parts, fmt.Sprintf(`<%s(?:\s[^>]*)?>.*?</%s\s*>`, tag, tag))
	}
	return regexp.MustCompile(`(?is)` + strings.Join(parts, "|"))
}

// MakeSnippet extracts a single-line preview from plain text or HTML, capped at maxRunes.
func MakeSnippet(textBody, htmlBody string, maxRunes int) string {
	if maxRunes <= 0 {
		maxRunes = 160
	}
	src := strings.TrimSpace(textBody)
	if src == "" && strings.TrimSpace(htmlBody) != "" {
		stripped := htmlCommentRe.ReplaceAllString(htmlBody, " ")
		stripped = styleScriptRe.ReplaceAllString(stripped, " ")
		stripped = htmlTagRe.ReplaceAllString(stripped, " ")
		stripped = danglingCommentRe.ReplaceAllString(stripped, " ")
		src = html.UnescapeString(stripped)
	}
	src = dividerRunRe.ReplaceAllString(src, " ")
	if src == "" {
		return ""
	}

	var b strings.Builder
	prevSpace := true
	count := 0
	for _, r := range src {
		if unicode.IsSpace(r) || r == '\u200b' || r == '\ufeff' {
			if !prevSpace {
				b.WriteByte(' ')
				prevSpace = true
				count++
			}
		} else if !unicode.IsControl(r) {
			b.WriteRune(r)
			prevSpace = false
			count++
		}
		if count >= maxRunes {
			break
		}
	}
	return strings.TrimSpace(b.String())
}
