// Package netguard keeps outgoing webhooks away from internal networks.
//
// Endpoint URLs come from users. Checking the host name when it is saved is
// not enough because DNS can answer differently later, so the check runs on
// the resolved address right before each connection is made.
package netguard

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"strings"
	"syscall"
	"time"
)

var ErrBlocked = errors.New("address is not on the public internet")

// Ranges that netip does not classify as private but that are not public:
// carrier-grade NAT, documentation, benchmarking, reserved, and IPv6 prefixes
// that embed an IPv4 address and could smuggle a private one.
var blocked = func() (out []netip.Prefix) {
	for _, s := range []string{
		"0.0.0.0/8", "100.64.0.0/10", "192.0.0.0/24", "192.0.2.0/24", "192.88.99.0/24",
		"198.18.0.0/15", "198.51.100.0/24", "203.0.113.0/24", "240.0.0.0/4",
		"::/96", "64:ff9b::/96", "64:ff9b:1::/48", "100::/64", "2001::/23", "2001:db8::/32", "2002::/16",
		"3fff::/20", "fec0::/10",
	} {
		out = append(out, netip.MustParsePrefix(s))
	}
	return out
}()

// Public reports whether ip may be contacted.
func Public(ip netip.Addr) bool {
	ip = ip.Unmap().WithZone("")
	if !ip.IsValid() || !ip.IsGlobalUnicast() || ip.IsPrivate() {
		return false
	}
	for _, p := range blocked {
		if p.Contains(ip) {
			return false
		}
	}
	return true
}

type Options struct {
	Timeout time.Duration
	// Self is the public address of this service. Requests for the built-in
	// test receiver are dialled to SelfDial directly, which lets the demo work
	// on localhost without opening any other private address.
	Self     *url.URL
	SelfDial string
	// AllowPrivate disables the guard. For tests only.
	AllowPrivate bool
}

func hostPort(u *url.URL) string {
	port := u.Port()
	if port == "" {
		port = map[string]string{"http": "80", "https": "443"}[u.Scheme]
	}
	return net.JoinHostPort(strings.ToLower(u.Hostname()), port)
}

// NewClient returns a client that never follows redirects, ignores proxy
// variables, and refuses to connect to non-public addresses.
func NewClient(o Options) *http.Client {
	d := &net.Dialer{Timeout: 5 * time.Second}
	if !o.AllowPrivate {
		d.Control = func(_, address string, _ syscall.RawConn) error {
			ap, err := netip.ParseAddrPort(address)
			if err != nil || !Public(ap.Addr()) {
				return fmt.Errorf("%w: %s", ErrBlocked, address)
			}
			return nil
		}
	}
	plain := &net.Dialer{Timeout: 5 * time.Second}
	t := &http.Transport{
		DialContext: func(ctx context.Context, network, addr string) (net.Conn, error) {
			if o.Self != nil && o.SelfDial != "" && o.Self.Scheme == "http" && strings.EqualFold(addr, hostPort(o.Self)) {
				return plain.DialContext(ctx, network, o.SelfDial)
			}
			return d.DialContext(ctx, network, addr)
		},
		ForceAttemptHTTP2:      true,
		TLSHandshakeTimeout:    5 * time.Second,
		MaxIdleConns:           256,
		MaxIdleConnsPerHost:    8,
		IdleConnTimeout:        60 * time.Second,
		MaxResponseHeaderBytes: 32 << 10,
	}
	return &http.Client{
		Transport:     t,
		Timeout:       o.Timeout,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
}

// CheckURL validates what can be known when an endpoint is saved.
func CheckURL(raw string, allowHTTP bool) (*url.URL, error) {
	u, err := url.Parse(raw)
	switch {
	case err != nil || u.Host == "" || u.Hostname() == "":
		return nil, errors.New("alamat tujuan tidak valid")
	case len(raw) > 2000:
		return nil, errors.New("alamat tujuan terlalu panjang")
	case u.Scheme != "https" && !(allowHTTP && u.Scheme == "http"):
		return nil, errors.New("alamat tujuan harus memakai https")
	case u.User != nil:
		return nil, errors.New("alamat tujuan tidak boleh memuat nama pengguna atau kata sandi")
	}
	if ip, err := netip.ParseAddr(u.Hostname()); err == nil && !Public(ip) && !allowHTTP {
		return nil, errors.New("alamat tujuan harus bisa dijangkau dari internet")
	}
	u.Fragment = ""
	return u, nil
}
