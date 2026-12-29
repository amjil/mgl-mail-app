package account

import "strings"

type ProviderPreset struct {
	ID            string   `json:"id"`
	Name          string   `json:"name"`
	IMAPHost      string   `json:"imap_host"`
	IMAPPort      int      `json:"imap_port"`
	IMAPTLSMode   string   `json:"imap_tls_mode"` // ssl | starttls
	SMTPHost      string   `json:"smtp_host"`
	SMTPPort      int      `json:"smtp_port"`
	SMTPTLSMode   string   `json:"smtp_tls_mode"` // ssl | starttls
	AuthTypes     []string `json:"auth_types"`    // oauth2, password
	AutoSavesSent bool     `json:"auto_saves_sent"`
	RequireIMAPID bool     `json:"require_imap_id"`
}

var builtInPresets = []ProviderPreset{
	{
		ID:            "gmail",
		Name:          "Gmail",
		IMAPHost:      "imap.gmail.com",
		IMAPPort:      993,
		IMAPTLSMode:   "ssl",
		SMTPHost:      "smtp.gmail.com",
		SMTPPort:      465,
		SMTPTLSMode:   "ssl",
		AuthTypes:     []string{"oauth2", "password"},
		AutoSavesSent: true,
		RequireIMAPID: false,
	},
	{
		ID:            "outlook",
		Name:          "Outlook / Office 365",
		IMAPHost:      "outlook.office365.com",
		IMAPPort:      993,
		IMAPTLSMode:   "ssl",
		SMTPHost:      "smtp.office365.com",
		SMTPPort:      587,
		SMTPTLSMode:   "starttls",
		AuthTypes:     []string{"oauth2"},
		AutoSavesSent: true,
		RequireIMAPID: false,
	},
	{
		ID:            "qq",
		Name:          "QQ Mail",
		IMAPHost:      "imap.qq.com",
		IMAPPort:      993,
		IMAPTLSMode:   "ssl",
		SMTPHost:      "smtp.qq.com",
		SMTPPort:      465,
		SMTPTLSMode:   "ssl",
		AuthTypes:     []string{"password"},
		AutoSavesSent: true,
		RequireIMAPID: false,
	},
	{
		ID:            "163",
		Name:          "NetEase 163 Mail",
		IMAPHost:      "imap.163.com",
		IMAPPort:      993,
		IMAPTLSMode:   "ssl",
		SMTPHost:      "smtp.163.com",
		SMTPPort:      465,
		SMTPTLSMode:   "ssl",
		AuthTypes:     []string{"password"},
		AutoSavesSent: true,
		RequireIMAPID: true,
	},
	{
		ID:            "126",
		Name:          "NetEase 126 Mail",
		IMAPHost:      "imap.126.com",
		IMAPPort:      993,
		IMAPTLSMode:   "ssl",
		SMTPHost:      "smtp.126.com",
		SMTPPort:      465,
		SMTPTLSMode:   "ssl",
		AuthTypes:     []string{"password"},
		AutoSavesSent: true,
		RequireIMAPID: true,
	},
	{
		ID:            "sina",
		Name:          "Sina Mail",
		IMAPHost:      "imap.sina.com",
		IMAPPort:      993,
		IMAPTLSMode:   "ssl",
		SMTPHost:      "smtp.sina.com",
		SMTPPort:      465,
		SMTPTLSMode:   "ssl",
		AuthTypes:     []string{"password"},
		AutoSavesSent: false,
		RequireIMAPID: false,
	},
	{
		ID:            "custom",
		Name:          "Business Mail / Custom IMAP",
		IMAPPort:      993,
		IMAPTLSMode:   "ssl",
		SMTPPort:      465,
		SMTPTLSMode:   "ssl",
		AuthTypes:     []string{"password"},
		AutoSavesSent: false,
		RequireIMAPID: false,
	},
}

func ListPresets() []ProviderPreset {
	out := make([]ProviderPreset, len(builtInPresets))
	copy(out, builtInPresets)
	return out
}

func FindPreset(id string) (ProviderPreset, bool) {
	needle := strings.ToLower(strings.TrimSpace(id))
	for _, p := range builtInPresets {
		if p.ID == needle {
			return p, true
		}
	}
	return ProviderPreset{}, false
}

// RequiresIMAPID reports whether 163/126/yeah.net and similar servers require an RFC 2971 ID handshake.
func RequiresIMAPID(provider, imapHost string) bool {
	p := strings.ToLower(strings.TrimSpace(provider))
	if p == "163" || p == "126" {
		return true
	}
	h := strings.ToLower(strings.TrimSpace(imapHost))
	return strings.HasSuffix(h, ".163.com") ||
		strings.HasSuffix(h, ".126.com") ||
		strings.HasSuffix(h, ".yeah.net")
}
