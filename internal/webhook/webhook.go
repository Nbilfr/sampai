// Package webhook signs requests following the Standard Webhooks spec and its
// endpoint verification extension.
//
// https://github.com/standard-webhooks/standard-webhooks/blob/main/spec/standard-webhooks.md
package webhook

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"time"
)

const (
	HeaderID        = "webhook-id"
	HeaderTimestamp = "webhook-timestamp"
	HeaderSignature = "webhook-signature"
	HeaderChallenge = "webhook-challenge"
	HeaderResponse  = "webhook-challenge-response"

	Tolerance = 5 * time.Minute

	secretPrefix = "whsec_"
	secretSize   = 32
)

// Secret is the raw key. Its text form is whsec_ plus base64.
type Secret []byte

func NewSecret() Secret {
	s := make(Secret, secretSize)
	rand.Read(s)
	return s
}

func ParseSecret(text string) (Secret, error) {
	raw, err := base64.StdEncoding.DecodeString(strings.TrimPrefix(text, secretPrefix))
	if err != nil {
		return nil, errors.New("secret is not base64")
	}
	if len(raw) < 24 || len(raw) > 64 {
		return nil, errors.New("secret must be 24 to 64 bytes")
	}
	return raw, nil
}

func (s Secret) String() string { return secretPrefix + base64.StdEncoding.EncodeToString(s) }

func mac(key []byte, parts ...[]byte) []byte {
	h := hmac.New(sha256.New, key)
	for _, p := range parts {
		h.Write(p)
	}
	return h.Sum(nil)
}

func (s Secret) sign(id, timestamp string, body []byte) string {
	return "v1," + base64.StdEncoding.EncodeToString(mac(s, []byte(id+"."+timestamp+"."), body))
}

// SetHeaders signs body with every secret, newest first, so receivers keep
// working while a secret is being rotated.
func SetHeaders(h http.Header, id string, at time.Time, body []byte, secrets ...Secret) {
	ts := strconv.FormatInt(at.Unix(), 10)
	sigs := make([]string, len(secrets))
	for i, s := range secrets {
		sigs[i] = s.sign(id, ts, body)
	}
	h.Set(HeaderID, id)
	h.Set(HeaderTimestamp, ts)
	h.Set(HeaderSignature, strings.Join(sigs, " "))
}

var (
	ErrHeaders   = errors.New("signature headers are missing or malformed")
	ErrTimestamp = errors.New("timestamp is outside the tolerance")
	ErrSignature = errors.New("no signature matches")
)

// Verify checks a received request.
func (s Secret) Verify(h http.Header, body []byte, now time.Time) error {
	id, ts, sigs := h.Get(HeaderID), h.Get(HeaderTimestamp), h.Get(HeaderSignature)
	unix, err := strconv.ParseInt(ts, 10, 64)
	if id == "" || sigs == "" || err != nil {
		return ErrHeaders
	}
	if d := now.Sub(time.Unix(unix, 0)); d > Tolerance || d < -Tolerance {
		return ErrTimestamp
	}
	want := []byte(s.sign(id, ts, body))
	for _, got := range strings.Fields(sigs) {
		if subtle.ConstantTimeCompare(want, []byte(got)) == 1 {
			return nil
		}
	}
	return ErrSignature
}

func NewChallenge() string {
	var b [32]byte
	rand.Read(b[:])
	return base64.StdEncoding.EncodeToString(b[:])
}

// ChallengeResponse proves possession of the secret without signing anything
// an attacker could reuse as a webhook signature.
func (s Secret) ChallengeResponse(challenge string) string {
	key := mac(s, []byte("wev-v1"))
	return "v1," + base64.StdEncoding.EncodeToString(mac(key, []byte(challenge)))
}

// ChallengeOK reports whether response was made with one of the secrets.
func ChallengeOK(challenge, response string, secrets ...Secret) bool {
	ok := 0
	for _, s := range secrets {
		ok |= subtle.ConstantTimeCompare([]byte(s.ChallengeResponse(challenge)), []byte(response))
	}
	return ok == 1
}
