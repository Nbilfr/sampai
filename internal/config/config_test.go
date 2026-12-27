package config

import (
	"bytes"
	"encoding/base64"
	"strings"
	"testing"
)

func TestMasterKey(t *testing.T) {
	want := bytes.Repeat([]byte{7}, 32)
	if got, err := masterKey(base64.StdEncoding.EncodeToString(want)); err != nil || !bytes.Equal(got, want) {
		t.Errorf("base64 key: got %x, %v", got, err)
	}
	a, err := masterKey(strings.Repeat("0a", 16))
	if err != nil || len(a) != 32 {
		t.Errorf("hex key: got %x, %v", a, err)
	}
	if b, _ := masterKey(strings.Repeat("0b", 16)); bytes.Equal(a, b) {
		t.Error("different hex keys gave the same key")
	}
	for _, bad := range []string{"", "rahasia", strings.Repeat("0a", 15), base64.StdEncoding.EncodeToString(want[:31])} {
		if _, err := masterKey(bad); err == nil {
			t.Errorf("accepted %q", bad)
		}
	}
}

func TestUnpooledAddressWins(t *testing.T) {
	t.Setenv("MASTER_KEY", strings.Repeat("0a", 16))
	t.Setenv("DATABASE_URL", "postgres://pooler/db")
	t.Setenv("DATABASE_URL_UNPOOLED", "")
	if c, err := Load(); err != nil || c.DatabaseURL != "postgres://pooler/db" {
		t.Errorf("got %q, %v", c.DatabaseURL, err)
	}
	t.Setenv("DATABASE_URL_UNPOOLED", "postgres://direct/db")
	if c, err := Load(); err != nil || c.DatabaseURL != "postgres://direct/db" {
		t.Errorf("got %q, %v", c.DatabaseURL, err)
	}
}
