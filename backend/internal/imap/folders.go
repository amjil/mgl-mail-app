package imap

import (
	"sort"
	"strings"

	goimap "github.com/emersion/go-imap/v2"
)

type FolderInfo struct {
	RawName     string `json:"raw_name"`
	DisplayName string `json:"display_name"`
	Role        string `json:"role"` // inbox | sent | drafts | trash | spam | archive | custom
	Delimiter   string `json:"delimiter,omitempty"`
	Selectable  bool   `json:"selectable"`
	Total       uint32 `json:"total"`
	Unread      uint32 `json:"unread"`
	UIDValidity uint32 `json:"uid_validity,omitempty"`
}

var roleOrder = map[string]int{
	"inbox":   1,
	"sent":    2,
	"drafts":  3,
	"archive": 4,
	"spam":    5,
	"trash":   6,
	"custom":  7,
}

func classifyFolderRole(rawName string, delim rune, attrs []goimap.MailboxAttr) string {
	if strings.EqualFold(strings.TrimSpace(rawName), "INBOX") {
		return "inbox"
	}
	for _, attr := range attrs {
		switch attr {
		case goimap.MailboxAttrSent:
			return "sent"
		case goimap.MailboxAttrDrafts:
			return "drafts"
		case goimap.MailboxAttrTrash:
			return "trash"
		case goimap.MailboxAttrJunk:
			return "spam"
		case goimap.MailboxAttrArchive:
			return "archive"
		}
	}

	leaf := leafFolderName(rawName, delim)
	lower := strings.ToLower(strings.TrimSpace(leaf))
	switch lower {
	case "sent", "sent items", "sent messages", "sent mail", "已发送", "发件箱", "已发邮件":
		return "sent"
	case "drafts", "draft", "草稿", "草稿箱", "草稿夹":
		return "drafts"
	case "trash", "deleted", "deleted items", "deleted messages", "bin", "已删除", "废纸篓", "回收站", "废件箱":
		return "trash"
	case "spam", "junk", "junk e-mail", "junk email", "bulk mail", "垃圾邮件", "广告邮件", "垃圾箱":
		return "spam"
	case "archive", "all mail", "归档", "所有邮件":
		return "archive"
	default:
		return "custom"
	}
}

func leafFolderName(rawName string, delim rune) string {
	if delim == 0 {
		return rawName
	}
	parts := strings.Split(rawName, string(delim))
	for i := len(parts) - 1; i >= 0; i-- {
		if strings.TrimSpace(parts[i]) != "" {
			return parts[i]
		}
	}
	return rawName
}

func isSelectable(attrs []goimap.MailboxAttr) bool {
	for _, attr := range attrs {
		if attr == goimap.MailboxAttrNoSelect {
			return false
		}
	}
	return true
}

func sortFolders(folders []FolderInfo) {
	sort.SliceStable(folders, func(i, j int) bool {
		ri := roleOrder[folders[i].Role]
		rj := roleOrder[folders[j].Role]
		if ri != rj {
			return ri < rj
		}
		return strings.ToLower(folders[i].DisplayName) < strings.ToLower(folders[j].DisplayName)
	})
}
