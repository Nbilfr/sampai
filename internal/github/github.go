// Package github reads webhook deliveries from GitHub.
//
// https://docs.github.com/en/webhooks/using-webhooks/validating-webhook-deliveries
package github

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"mime"
	"net/http"
	"net/url"
	"regexp"
	"strings"
)

const (
	HeaderEvent     = "X-GitHub-Event"
	HeaderDelivery  = "X-GitHub-Delivery"
	HeaderSignature = "X-Hub-Signature-256"
)

// NewSecret returns the text to paste into GitHub's Secret field.
func NewSecret() []byte {
	b := make([]byte, 32)
	rand.Read(b)
	return []byte(hex.EncodeToString(b))
}

// Verify checks the signature over the raw body, before anything parses it.
func Verify(h http.Header, body []byte, secrets ...[]byte) bool {
	sig, ok := strings.CutPrefix(h.Get(HeaderSignature), "sha256=")
	got, err := hex.DecodeString(sig)
	if !ok || err != nil {
		return false
	}
	match := false
	for _, s := range secrets {
		m := hmac.New(sha256.New, s)
		m.Write(body)
		match = hmac.Equal(m.Sum(nil), got) || match
	}
	return match
}

type Delivery struct {
	ID, Type string // Type is github.push or github.issues.opened
	Payload  json.RawMessage
}

var (
	word     = regexp.MustCompile(`^[a-z0-9_]{1,60}$`)
	delivery = regexp.MustCompile(`^[a-zA-Z0-9-]{8,80}$`)
)

// Parse reads a verified delivery. GitHub's form preselects the URL-encoded
// content type, so both kinds are accepted.
func Parse(h http.Header, body []byte) (Delivery, error) {
	d := Delivery{ID: h.Get(HeaderDelivery), Payload: body}
	event := h.Get(HeaderEvent)
	if !word.MatchString(event) || !delivery.MatchString(d.ID) {
		return d, errors.New("the GitHub event headers are missing")
	}
	if kind, _, _ := mime.ParseMediaType(h.Get("Content-Type")); kind == "application/x-www-form-urlencoded" {
		form, err := url.ParseQuery(string(body))
		if err != nil {
			return d, errors.New("the form cannot be read")
		}
		d.Payload = json.RawMessage(form.Get("payload"))
	}
	var p struct{ Action string }
	if err := json.Unmarshal(d.Payload, &p); err != nil {
		return d, errors.New("the payload is not a JSON object")
	}
	d.Type = "github." + event
	if word.MatchString(p.Action) {
		d.Type += "." + p.Action
	}
	return d, nil
}
