package account

import (
	"errors"
	"fmt"
	"net/smtp"
	"strings"

	"github.com/emersion/go-sasl"
)

// xoauth2Client implements both sasl.Client (IMAP) and smtp.Auth (SMTP).
type xoauth2Client struct {
	username string
	token    string
}

func newXOAuth2Client(username, token string) *xoauth2Client {
	return &xoauth2Client{username: username, token: token}
}

// NewXOAuth2Client returns an XOAUTH2 SASL client that can be used with IMAP AUTHENTICATE.
func NewXOAuth2Client(username, token string) sasl.Client {
	return newXOAuth2Client(username, token)
}

func (c *xoauth2Client) payload() []byte {
	return []byte(fmt.Sprintf("user=%s\x01auth=Bearer %s\x01\x01", c.username, c.token))
}

// sasl.Client implementation
func (c *xoauth2Client) Start() (string, []byte, error) {
	return "XOAUTH2", c.payload(), nil
}

func (c *xoauth2Client) Next(challenge []byte) ([]byte, error) {
	if len(challenge) > 0 {
		return nil, fmt.Errorf("xoauth2 challenge error: %s", string(challenge))
	}
	return nil, nil
}

var _ sasl.Client = (*xoauth2Client)(nil)

// smtp.Auth implementation
type xoauth2SMTPAuth struct {
	username string
	token    string
}

func (a *xoauth2SMTPAuth) Start(server *smtp.ServerInfo) (string, []byte, error) {
	if !server.TLS {
		return "", nil, errors.New("unencrypted connection refused for XOAUTH2")
	}
	return "XOAUTH2", []byte(fmt.Sprintf("user=%s\x01auth=Bearer %s\x01\x01", a.username, a.token)), nil
}

func (a *xoauth2SMTPAuth) Next(fromServer []byte, more bool) ([]byte, error) {
	if more {
		return nil, fmt.Errorf("smtp xoauth2 rejected: %s", strings.TrimSpace(string(fromServer)))
	}
	return nil, nil
}

// loginSMTPAuth is used for legacy enterprise mail servers that only advertise AUTH LOGIN.
type loginSMTPAuth struct {
	username string
	password string
}

func (a *loginSMTPAuth) Start(server *smtp.ServerInfo) (string, []byte, error) {
	if !server.TLS {
		return "", nil, errors.New("unencrypted connection refused for LOGIN")
	}
	return "LOGIN", nil, nil
}

func (a *loginSMTPAuth) Next(fromServer []byte, more bool) ([]byte, error) {
	if !more {
		return nil, nil
	}
	prompt := strings.ToLower(strings.TrimSpace(string(fromServer)))
	switch {
	case strings.Contains(prompt, "username"), strings.Contains(prompt, "user"):
		return []byte(a.username), nil
	case strings.Contains(prompt, "password"), strings.Contains(prompt, "pass"):
		return []byte(a.password), nil
	default:
		return nil, fmt.Errorf("unexpected smtp login prompt")
	}
}

// NewXOAuth2SMTPAuth returns an authenticator for SMTP AUTH XOAUTH2.
func NewXOAuth2SMTPAuth(username, token string) smtp.Auth {
	return &xoauth2SMTPAuth{username: username, token: token}
}

// NewLoginSMTPAuth returns an authenticator for legacy enterprise SMTP AUTH LOGIN.
func NewLoginSMTPAuth(username, password string) smtp.Auth {
	return &loginSMTPAuth{username: username, password: password}
}
