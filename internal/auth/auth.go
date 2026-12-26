// Package auth hashes passwords and tokens and defines team roles.
package auth

import (
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"fmt"
	"runtime"

	"golang.org/x/crypto/argon2"
)

const (
	argonMemory  = 19 * 1024 // KiB; with two passes this is the OWASP minimum
	argonTime    = 2
	argonThreads = 1
)

// Each hash takes 19 MiB, so only a few may run at once.
var slots = make(chan struct{}, max(2, runtime.NumCPU()/2))

func derive(password string, salt []byte, m, t uint32, p uint8) []byte {
	slots <- struct{}{}
	defer func() { <-slots }()
	return argon2.IDKey([]byte(password), salt, t, m, p, 32)
}

func HashPassword(password string) string {
	salt := make([]byte, 16)
	rand.Read(salt)
	b := base64.RawStdEncoding
	return fmt.Sprintf("$argon2id$v=%d$m=%d,t=%d,p=%d$%s$%s", argon2.Version, argonMemory, argonTime, argonThreads,
		b.EncodeToString(salt), b.EncodeToString(derive(password, salt, argonMemory, argonTime, argonThreads)))
}

var dummy = HashPassword("tidak dipakai")

// CheckPassword takes as long for an unknown account (empty hash) as for a
// known one, so timing does not reveal which emails are registered.
func CheckPassword(hash, password string) bool {
	known := hash != ""
	if !known {
		hash = dummy
	}
	var version int
	var m, t uint32
	var p uint8
	var rest string
	if _, err := fmt.Sscanf(hash, "$argon2id$v=%d$m=%d,t=%d,p=%d$%s", &version, &m, &t, &p, &rest); err != nil {
		return false
	}
	var salt, want []byte
	for i := range rest {
		if rest[i] == '$' {
			salt, _ = base64.RawStdEncoding.DecodeString(rest[:i])
			want, _ = base64.RawStdEncoding.DecodeString(rest[i+1:])
			break
		}
	}
	if len(want) != 32 {
		return false
	}
	return subtle.ConstantTimeCompare(derive(password, salt, m, t, p), want) == 1 && known
}

// HashToken is for random tokens, which need no slow hash.
func HashToken(token string) []byte {
	h := sha256.Sum256([]byte(token))
	return h[:]
}

// Role orders what a member may do. Each level includes the ones below it.
type Role string

const (
	Viewer    Role = "pembaca"
	Developer Role = "pengembang"
	Admin     Role = "pengelola"
	Owner     Role = "pemilik"
)

var rank = map[Role]int{Viewer: 1, Developer: 2, Admin: 3, Owner: 4}

func (r Role) Valid() bool           { return rank[r] > 0 }
func (r Role) AtLeast(min Role) bool { return rank[r] >= rank[min] && rank[r] > 0 }
