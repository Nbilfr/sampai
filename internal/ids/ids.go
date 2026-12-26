// Package ids makes prefixed identifiers that sort by creation time.
package ids

import (
	"crypto/rand"
	"encoding/base32"
	"encoding/binary"
	"time"
)

var enc = base32.NewEncoding("0123456789abcdefghjkmnpqrstvwxyz").WithPadding(base32.NoPadding)

// New returns prefix_ followed by 26 characters: 48 bits of Unix milliseconds
// and 80 random bits. The alphabet is in ASCII order, so ids sort by time and
// lists can be paged by id alone.
func New(prefix string) string {
	var b [16]byte
	binary.BigEndian.PutUint64(b[:8], uint64(time.Now().UnixMilli())<<16)
	rand.Read(b[6:]) // never fails since Go 1.24
	return prefix + "_" + enc.EncodeToString(b[:])
}

// Token returns 256 random bits for secrets that are handed out once.
func Token(prefix string) string {
	var b [32]byte
	rand.Read(b[:])
	return prefix + "_" + enc.EncodeToString(b[:])
}
