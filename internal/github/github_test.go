package github

import (
	"encoding/json"
	"net/http"
	"net/url"
	"strings"
	"testing"
)

// The values that GitHub publishes for testing an implementation.
func TestVerifyDocumentedExample(t *testing.T) {
	h := http.Header{}
	h.Set(HeaderSignature, "sha256=757107ea0eb2509fc211221cce984b8a37570b6d7586c22c46f4379c8b043e17")
	secret, body := []byte("It's a Secret to Everybody"), []byte("Hello, World!")
	if !Verify(h, body, secret) || !Verify(h, body, []byte("new"), secret) {
		t.Error("the documented signature was refused")
	}
	if Verify(h, []byte("Hello, World"), secret) || Verify(h, body, []byte("other")) || Verify(http.Header{}, body, secret) || Verify(h, body) {
		t.Error("a wrong signature was accepted")
	}
}

func TestParseBothContentTypes(t *testing.T) {
	h := http.Header{}
	h.Set(HeaderEvent, "issues")
	h.Set(HeaderDelivery, "72d3162e-cc78-11e3-81ab-4c9367dc0958")
	payload := `{"action":"opened","a":"x&y=%20"}`
	for kind, body := range map[string]string{"application/json": payload, "application/x-www-form-urlencoded": "payload=" + url.QueryEscape(payload)} {
		h.Set("Content-Type", kind)
		d, err := Parse(h, []byte(body))
		if err != nil || d.Type != "github.issues.opened" || string(d.Payload) != payload {
			t.Errorf("%s: %+v, %v", kind, d, err)
		}
	}
	if _, err := Parse(h, []byte("payload=[]")); err == nil {
		t.Error("an array was accepted")
	}
}

func TestShrink(t *testing.T) {
	commits := make([]Commit, 2048)
	for i := range commits {
		commits[i] = Commit{ID: strings.Repeat("a", 40), Message: strings.Repeat("é", 5000)}
	}
	in, _ := json.Marshal(map[string]any{"ref": "refs/heads/main", "commits": commits, "unknown": strings.Repeat("x", 1000)})
	out, err := Shrink(in)
	if err != nil || len(out) > 256<<10 {
		t.Fatalf("%d bytes, %v", len(out), err)
	}
	var e Event
	json.Unmarshal(out, &e)
	if e.Total != 2048 || len(e.Commits) != shrunkCommits || e.Ref != "refs/heads/main" {
		t.Errorf("total %d, kept %d", e.Total, len(e.Commits))
	}
}
