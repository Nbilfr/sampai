package webhook

import (
	"bytes"
	"errors"
	"net/http"
	"testing"
	"time"

	standardwebhooks "github.com/standard-webhooks/standard-webhooks/libraries/go"
)

// Secret, challenge and answer from the endpoint verification extension.
func TestChallengeMatchesSpec(t *testing.T) {
	s, err := ParseSecret("whsec_MfKQ9r8GKYqrTwjUPD8ILPZIo2LaLaSw")
	if err != nil {
		t.Fatal(err)
	}
	const challenge = "0njH7N3kV5eXPB+/eh+eoA2Ahvz2JgNp0iC/BLOl6yM="
	const want = "v1,2WoO4Z1kjgoudcvk4PX/8LDD6FNJDEUHMtYqZpNx/FA="
	if got := s.ChallengeResponse(challenge); got != want {
		t.Fatalf("got %s, want %s", got, want)
	}
	if !ChallengeOK(challenge, want, NewSecret(), s) {
		t.Error("an older active secret must still be accepted")
	}
	for _, bad := range []string{"", challenge, want + " " + want, "v2a" + want[2:]} {
		if ChallengeOK(challenge, bad, s) {
			t.Errorf("accepted %q", bad)
		}
	}
}

// The official Go library must accept what we send, including mid-rotation.
func TestReferenceLibraryAcceptsSignature(t *testing.T) {
	body := []byte(`{"type":"pembayaran.berhasil","data":{"jumlah":125000}}`)
	current, old := NewSecret(), NewSecret()
	h := http.Header{}
	SetHeaders(h, "msg_1", time.Now(), body, current, old)
	for name, s := range map[string]Secret{"current": current, "old": old} {
		wh, err := standardwebhooks.NewWebhook(s.String())
		if err != nil {
			t.Fatal(err)
		}
		if err := wh.Verify(body, h); err != nil {
			t.Errorf("%s secret: %v", name, err)
		}
	}
}

func TestVerifyRejects(t *testing.T) {
	now := time.Now()
	body := []byte(`{"a":1}`)
	s := NewSecret()
	h := http.Header{}
	SetHeaders(h, "msg_1", now, body, s)

	if err := s.Verify(h, body, now); err != nil {
		t.Fatal(err)
	}
	check := func(name string, want, got error) {
		if !errors.Is(got, want) {
			t.Errorf("%s: got %v, want %v", name, got, want)
		}
	}
	check("changed body", ErrSignature, s.Verify(h, bytes.ToUpper(body), now))
	check("other secret", ErrSignature, NewSecret().Verify(h, body, now))
	check("replayed later", ErrTimestamp, s.Verify(h, body, now.Add(6*time.Minute)))
	check("from the future", ErrTimestamp, s.Verify(h, body, now.Add(-6*time.Minute)))
	check("no headers", ErrHeaders, s.Verify(http.Header{}, body, now))
}
