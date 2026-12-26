package netguard

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"net/url"
	"strings"
	"testing"
	"time"
)

func TestPublic(t *testing.T) {
	for _, s := range []string{
		"127.0.0.1", "10.1.2.3", "172.16.0.1", "192.168.1.1", "169.254.169.254", "100.100.100.200",
		"0.0.0.0", "224.0.0.1", "255.255.255.255", "198.18.0.1", "::1", "::", "fe80::1", "fd00:ec2::254",
		"::ffff:127.0.0.1", "::ffff:169.254.169.254", "::7f00:1", "64:ff9b::a9fe:a9fe", "2002:7f00:1::", "ff02::1",
	} {
		if Public(netip.MustParseAddr(s)) {
			t.Errorf("%s must be blocked", s)
		}
	}
	for _, s := range []string{"1.1.1.1", "103.10.66.1", "2606:4700:4700::1111", "::ffff:8.8.8.8"} {
		if !Public(netip.MustParseAddr(s)) {
			t.Errorf("%s must be allowed", s)
		}
	}
}

// localhost stands in for any name that resolves to an internal address after
// the URL was saved.
func TestClientBlocksResolvedAddress(t *testing.T) {
	hit := false
	srv := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { hit = true }))
	defer srv.Close()
	c := NewClient(Options{Timeout: 3 * time.Second})
	_, err := c.Get(strings.Replace(srv.URL, "127.0.0.1", "localhost", 1))
	if !errors.Is(err, ErrBlocked) || hit {
		t.Fatalf("err=%v hit=%v", err, hit)
	}
}

func TestSelfIsReachableButNothingElse(t *testing.T) {
	ok := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(204) }))
	defer ok.Close()
	other := httptest.NewServer(http.NotFoundHandler())
	defer other.Close()
	self, _ := url.Parse("http://sampai.test:8080")
	c := NewClient(Options{Timeout: 3 * time.Second, Self: self, SelfDial: strings.TrimPrefix(ok.URL, "http://")})
	res, err := c.Get("http://sampai.test:8080/uji/x")
	if err != nil || res.StatusCode != 204 {
		t.Fatalf("self: %v", err)
	}
	res.Body.Close()
	if _, err := c.Get(other.URL); !errors.Is(err, ErrBlocked) {
		t.Fatalf("other loopback port: %v", err)
	}
}

func TestRedirectIsNotFollowed(t *testing.T) {
	hits := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits++
		http.Redirect(w, r, "/lain", http.StatusFound)
	}))
	defer srv.Close()
	res, err := NewClient(Options{Timeout: 3 * time.Second, AllowPrivate: true}).Get(srv.URL)
	if err != nil {
		t.Fatal(err)
	}
	res.Body.Close()
	if res.StatusCode != 302 || hits != 1 {
		t.Fatalf("status=%d hits=%d", res.StatusCode, hits)
	}
}

func TestCheckURL(t *testing.T) {
	for _, bad := range []string{"", "contoh.id", "http://contoh.id", "ftp://contoh.id", "https://a:b@contoh.id", "https://127.0.0.1/x", "https://[::1]/", "https:///x"} {
		if _, err := CheckURL(bad, false); err == nil {
			t.Errorf("accepted %q", bad)
		}
	}
	if _, err := CheckURL("https://contoh.id/webhook?x=1", false); err != nil {
		t.Error(err)
	}
}
