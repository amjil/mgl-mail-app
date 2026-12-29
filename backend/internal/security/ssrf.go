package security

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"net"
	"net/netip"
	"strconv"
	"strings"
	"syscall"
	"time"
)

var (
	ErrBlockedHost = errors.New("target host or IP address is not allowed")
	ErrBlockedPort = errors.New("target mail port is not allowed")
)

var (
	cgnatPrefix = netip.MustParsePrefix("100.64.0.0/10")

	allowedIMAPPorts = map[int]struct{}{
		143: {},
		993: {},
	}
	allowedSMTPPorts = map[int]struct{}{
		25:  {},
		465: {},
		587: {},
	}
)

type SafeDialer struct {
	AllowPrivate bool
	Timeout      time.Duration
}

func NewSafeDialer(allowPrivate bool, timeout time.Duration) *SafeDialer {
	if timeout <= 0 {
		timeout = 15 * time.Second
	}
	return &SafeDialer{
		AllowPrivate: allowPrivate,
		Timeout:      timeout,
	}
}

// ValidateMailTarget performs a basic hostname and port check before saving account config or connecting.
func (d *SafeDialer) ValidateMailTarget(host string, port int, protocol string) error {
	h := strings.TrimSpace(host)
	if h == "" || strings.ContainsAny(h, " \t\r\n/\\@") {
		return ErrBlockedHost
	}
	if !d.AllowPrivate {
		if port < 1 || port > 65535 {
			return ErrBlockedPort
		}
		switch protocol {
		case "imap":
			if _, ok := allowedIMAPPorts[port]; !ok {
				return ErrBlockedPort
			}
		case "smtp":
			if _, ok := allowedSMTPPorts[port]; !ok {
				return ErrBlockedPort
			}
		default:
			return ErrBlockedPort
		}

		lower := strings.ToLower(strings.TrimSuffix(h, "."))
		if lower == "localhost" || strings.HasSuffix(lower, ".localhost") || strings.HasSuffix(lower, ".local") {
			return ErrBlockedHost
		}
		if ip, err := netip.ParseAddr(h); err == nil {
			if IsBlockedAddr(ip) {
				return ErrBlockedHost
			}
		}
	} else if port < 1 || port > 65535 {
		return ErrBlockedPort
	}
	return nil
}

// IsBlockedAddr blocks loopback, private, link-local (including cloud metadata 169.254.169.254), CGNAT, multicast, and unspecified addresses.
func IsBlockedAddr(addr netip.Addr) bool {
	ip := addr.Unmap()
	if !ip.IsValid() {
		return true
	}
	if ip.IsLoopback() ||
		ip.IsPrivate() ||
		ip.IsLinkLocalUnicast() ||
		ip.IsLinkLocalMulticast() ||
		ip.IsMulticast() ||
		ip.IsUnspecified() ||
		ip.IsInterfaceLocalMulticast() {
		return true
	}
	if ip.Is4() && cgnatPrefix.Contains(ip) {
		return true
	}
	return false
}

func (d *SafeDialer) netDialer() *net.Dialer {
	return &net.Dialer{
		Timeout:   d.Timeout,
		KeepAlive: 30 * time.Second,
		Control: func(_, address string, _ syscall.RawConn) error {
			if d.AllowPrivate {
				return nil
			}
			host, _, err := net.SplitHostPort(address)
			if err != nil {
				return ErrBlockedHost
			}
			ip, err := netip.ParseAddr(host)
			if err != nil || IsBlockedAddr(ip) {
				return fmt.Errorf("%w: %s", ErrBlockedHost, host)
			}
			return nil
		},
	}
}

func (d *SafeDialer) DialContext(ctx context.Context, host string, port int, protocol string) (net.Conn, error) {
	if err := d.ValidateMailTarget(host, port, protocol); err != nil {
		return nil, err
	}
	addr := net.JoinHostPort(strings.TrimSpace(host), strconv.Itoa(port))
	return d.netDialer().DialContext(ctx, "tcp", addr)
}

func (d *SafeDialer) DialTLSContext(ctx context.Context, host string, port int, protocol string) (*tls.Conn, error) {
	conn, err := d.DialContext(ctx, host, port, protocol)
	if err != nil {
		return nil, err
	}
	tlsConn := tls.Client(conn, &tls.Config{
		ServerName: strings.TrimSpace(host),
		MinVersion: tls.VersionTLS12,
	})
	if err := tlsConn.HandshakeContext(ctx); err != nil {
		_ = conn.Close()
		return nil, err
	}
	return tlsConn, nil
}
