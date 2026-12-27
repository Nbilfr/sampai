// Package delivery sends webhooks and records what came back.
package delivery

import (
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"io"
	"net"
	"net/http"
	"strings"
	"syscall"
	"time"
	"unicode/utf8"

	"github.com/Nbilfr/sampai/internal/ids"
	"github.com/Nbilfr/sampai/internal/netguard"
	"github.com/Nbilfr/sampai/internal/retry"
	"github.com/Nbilfr/sampai/internal/store"
	"github.com/Nbilfr/sampai/internal/webhook"
)

const (
	keptResponse  = 2 << 10
	drainResponse = 64 << 10
)

const userAgent = "Sampai/1 (+https://github.com/Nbilfr/sampai)"

// Sender makes single requests.
type Sender struct {
	Client *http.Client
	// Where to reach the chat services, empty for the real ones.
	DiscordAPI, TelegramAPI string
}

func request(ctx context.Context, url string, body []byte) (*http.Request, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, url, bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("User-Agent", userAgent)
	return req, nil
}

func (s Sender) Send(ctx context.Context, url, messageID string, body []byte, secrets []webhook.Secret) store.Result {
	r := store.Result{Started: time.Now()}
	req, err := request(ctx, url, body)
	if err != nil {
		r.Error = "alamat"
		return r
	}
	webhook.SetHeaders(req.Header, messageID, r.Started, body, secrets...)
	res, err := s.Client.Do(req)
	if err != nil {
		r.Duration = time.Since(r.Started)
		r.Error = classify(err)
		return r
	}
	defer res.Body.Close()
	// The status decides. A body that breaks off or never ends does not turn
	// an accepted webhook into a failure.
	kept, _ := io.ReadAll(io.LimitReader(res.Body, keptResponse))
	io.Copy(io.Discard, io.LimitReader(res.Body, drainResponse)) // lets the connection be reused
	r.Duration = time.Since(r.Started)
	r.StatusCode = res.StatusCode
	r.Response = printable(kept)
	r.RetryAfter = retry.ParseRetryAfter(res.Header.Get("Retry-After"), time.Now())
	return r
}

// Verify runs the endpoint verification challenge. The returned text is empty
// on success and otherwise says what went wrong.
func (s Sender) Verify(ctx context.Context, url string, secrets []webhook.Secret) string {
	body := []byte(`{"type":"sampai.verifikasi"}`)
	req, err := request(ctx, url, body)
	if err != nil {
		return "alamat"
	}
	challenge := webhook.NewChallenge()
	webhook.SetHeaders(req.Header, ids.New("ver"), time.Now(), body, secrets...)
	req.Header.Set(webhook.HeaderChallenge, challenge)
	res, err := s.Client.Do(req)
	if err != nil {
		return classify(err)
	}
	defer res.Body.Close()
	switch answer := res.Header.Values(webhook.HeaderResponse); {
	case res.StatusCode < 200 || res.StatusCode > 299:
		return "status"
	case len(answer) != 1:
		return "tanpa-jawaban"
	case !webhook.ChallengeOK(challenge, answer[0], secrets...):
		return "jawaban-salah"
	}
	return ""
}

func classify(err error) string {
	var dns *net.DNSError
	var timeout net.Error
	var cert *tls.CertificateVerificationError
	var record tls.RecordHeaderError
	var unknown x509.UnknownAuthorityError
	switch {
	case errors.Is(err, netguard.ErrBlocked):
		return "alamat-internal"
	case errors.As(err, &dns) && !dns.IsTimeout:
		return "dns"
	case errors.Is(err, context.DeadlineExceeded), errors.As(err, &timeout) && timeout.Timeout():
		return "batas-waktu"
	case errors.As(err, &cert), errors.As(err, &record), errors.As(err, &unknown):
		return "tls"
	case errors.Is(err, syscall.ECONNREFUSED), strings.Contains(err.Error(), "refused"):
		return "ditolak"
	}
	return "koneksi"
}

// printable makes a response safe to store: valid UTF-8 without NUL, which
// PostgreSQL text cannot hold.
func printable(b []byte) string {
	for i := 0; i < utf8.UTFMax && len(b) > 0; i++ { // a rune cut off by the limit
		if r, n := utf8.DecodeLastRune(b); r != utf8.RuneError || n != 1 {
			break
		}
		b = b[:len(b)-1]
	}
	return strings.ReplaceAll(strings.ToValidUTF8(string(b), "\uFFFD"), "\x00", "\uFFFD")
}
