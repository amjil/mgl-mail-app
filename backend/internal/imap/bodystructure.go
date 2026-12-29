package imap

import (
	"errors"
	"fmt"
	"strconv"
	"strings"

	goimap "github.com/emersion/go-imap/v2"

	"github.com/amjil/mgl-mail/backend/internal/mail"
)

type leafPart struct {
	PartID      string
	PartPath    []int
	ContentType string
	Charset     string
	Encoding    string
	Filename    string
	ContentID   string
	Size        int64
	IsInline    bool
	IsAttach    bool
	Dangerous   bool
}

type structureSummary struct {
	TextPart          *leafPart
	HTMLPart          *leafPart
	InlineAttachments []leafPart
	Attachments       []leafPart
	ByPartID          map[string]leafPart
}

func inspectBodyStructure(bs goimap.BodyStructure) structureSummary {
	sum := structureSummary{
		InlineAttachments: make([]leafPart, 0),
		Attachments:       make([]leafPart, 0),
		ByPartID:          make(map[string]leafPart),
	}
	if bs == nil {
		return sum
	}
	walkBodyStructure(bs, nil, &sum)
	return sum
}

func walkBodyStructure(bs goimap.BodyStructure, prefix []int, sum *structureSummary) {
	switch node := bs.(type) {
	case *goimap.BodyStructureMultiPart:
		for i, child := range node.Children {
			next := make([]int, len(prefix)+1)
			copy(next, prefix)
			next[len(prefix)] = i + 1
			walkBodyStructure(child, next, sum)
		}
	case *goimap.BodyStructureSinglePart:
		path := prefix
		if len(path) == 0 {
			path = []int{1}
		}
		partID := formatPartPath(path)
		ct := strings.ToLower(strings.TrimSpace(node.Type + "/" + node.Subtype))
		cs := paramLookup(node.Params, "charset")
		cid := strings.Trim(strings.TrimSpace(node.ID), "<>")

		dispVal := ""
		var dispParams map[string]string
		if node.Extended != nil && node.Extended.Disposition != nil {
			dispVal = strings.ToLower(strings.TrimSpace(node.Extended.Disposition.Value))
			dispParams = node.Extended.Disposition.Params
		}

		rawFilename := paramLookup(dispParams, "filename")
		if rawFilename == "" {
			rawFilename = paramLookup(node.Params, "name")
		}

		isInline := dispVal != "attachment" && (cid != "" || (dispVal == "inline" && !strings.HasPrefix(ct, "text/")))
		isAttach := !isInline && (dispVal == "attachment" || (rawFilename != "" && ct != "text/plain" && ct != "text/html"))

		cleanName := ""
		if isAttach || isInline || rawFilename != "" {
			cleanName = mail.SanitizeFilename(rawFilename)
		}

		lp := leafPart{
			PartID:      partID,
			PartPath:    path,
			ContentType: ct,
			Charset:     cs,
			Encoding:    strings.ToLower(strings.TrimSpace(node.Encoding)),
			Filename:    cleanName,
			ContentID:   cid,
			Size:        int64(node.Size),
			IsInline:    isInline,
			IsAttach:    isAttach,
			Dangerous:   mail.IsDangerousAttachment(cleanName, ct),
		}
		sum.ByPartID[partID] = lp

		if isAttach {
			sum.Attachments = append(sum.Attachments, lp)
			return
		}
		if isInline {
			sum.InlineAttachments = append(sum.InlineAttachments, lp)
			return
		}
		if ct == "text/plain" && sum.TextPart == nil {
			cp := lp
			sum.TextPart = &cp
		} else if ct == "text/html" && sum.HTMLPart == nil {
			cp := lp
			sum.HTMLPart = &cp
		}
	}
}

func (s structureSummary) hasAttachments() bool {
	return len(s.Attachments) > 0
}

func (s structureSummary) toAttachmentMeta(parts []leafPart) []mail.AttachmentMeta {
	out := make([]mail.AttachmentMeta, 0, len(parts))
	for _, p := range parts {
		out = append(out, mail.AttachmentMeta{
			PartID:      p.PartID,
			Filename:    p.Filename,
			ContentType: p.ContentType,
			Size:        p.Size,
			ContentID:   p.ContentID,
			IsInline:    p.IsInline,
			Dangerous:   p.Dangerous,
		})
	}
	return out
}

func paramLookup(params map[string]string, key string) string {
	for k, v := range params {
		if strings.EqualFold(k, key) {
			return v
		}
	}
	return ""
}

func formatPartPath(path []int) string {
	parts := make([]string, len(path))
	for i, n := range path {
		parts[i] = strconv.Itoa(n)
	}
	return strings.Join(parts, ".")
}

func parsePartPath(partID string) ([]int, error) {
	raw := strings.TrimSpace(partID)
	if raw == "" {
		return nil, errors.New("empty part_id")
	}
	segs := strings.Split(raw, ".")
	if len(segs) > 16 {
		return nil, errors.New("part_id nesting too deep")
	}
	out := make([]int, len(segs))
	for i, seg := range segs {
		n, err := strconv.Atoi(seg)
		if err != nil || n <= 0 {
			return nil, fmt.Errorf("invalid part_id segment %q", seg)
		}
		out[i] = n
	}
	return out, nil
}
