// Package config reads settings from the environment.
package config

import (
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"net/url"
	"os"
	"strconv"
	"strings"
)

type Config struct {
	DatabaseURL    string
	PublicURL      *url.URL
	Port           string
	SelfAddr       string // where PublicURL is reached from inside, for plain http only
	MasterKey      []byte
	Slots          int
	MaxConns       int32
	TrustedProxies int
	DailyMessages  int
	KeepDays       int
	Guests         bool
	SignUp         bool
	AllowPrivate   bool
	FrontApp       string // app whose deliveries the front page shows
}

func Load() (Config, error) {
	var c Config
	var errs []error
	str := func(key, def string) string {
		if v := strings.TrimSpace(os.Getenv(key)); v != "" {
			return v
		}
		return def
	}
	num := func(key string, def, min, max int) int {
		n, err := strconv.Atoi(str(key, strconv.Itoa(def)))
		if err != nil || n < min || n > max {
			errs = append(errs, fmt.Errorf("%s must be a number from %d to %d", key, min, max))
		}
		return n
	}
	flag := func(key string, def bool) bool {
		b, err := strconv.ParseBool(str(key, strconv.FormatBool(def)))
		if err != nil {
			errs = append(errs, fmt.Errorf("%s must be true or false", key))
		}
		return b
	}

	c.Port = str("PORT", "8080")
	c.SelfAddr = str("SELF_ADDR", "127.0.0.1:"+c.Port)
	// Neon hands out both; LISTEN needs the address without PgBouncer.
	c.DatabaseURL = str("DATABASE_URL_UNPOOLED", str("DATABASE_URL", ""))
	if c.DatabaseURL == "" {
		errs = append(errs, errors.New("DATABASE_URL is required"))
	}
	public := "http://localhost:" + c.Port
	if host := os.Getenv("VERCEL_PROJECT_PRODUCTION_URL"); host != "" { // set by Vercel, without a scheme
		public = "https://" + host
	}
	u, err := url.Parse(strings.TrimRight(str("PUBLIC_URL", public), "/"))
	if err != nil || u.Host == "" || (u.Scheme != "http" && u.Scheme != "https") {
		errs = append(errs, errors.New("PUBLIC_URL must be an http or https address"))
	}
	c.PublicURL = u
	if c.MasterKey, err = masterKey(str("MASTER_KEY", "")); err != nil {
		errs = append(errs, err)
	}
	c.Slots = num("SLOTS", 64, 1, 2000)
	c.MaxConns = int32(num("MAX_CONNS", 12, 4, 500))
	c.TrustedProxies = num("TRUSTED_PROXIES", 0, 0, 10)
	c.DailyMessages = num("DAILY_MESSAGES", 0, 0, 1_000_000_000)
	c.KeepDays = num("KEEP_DAYS", 14, 4, 3650) // longer than the retry schedule
	c.Guests = flag("GUESTS", true)
	c.SignUp = flag("SIGN_UP", true)
	c.FrontApp = str("FRONT_APP", "")
	c.AllowPrivate = flag("ALLOW_PRIVATE_TARGETS", false)
	return c, errors.Join(errs...)
}

// masterKey takes 32 bytes in base64. It also takes at least 16 random bytes in
// hex, as many hosts generate them, and stretches those to 32.
func masterKey(s string) ([]byte, error) {
	if key, err := base64.StdEncoding.DecodeString(s); err == nil && len(key) == 32 {
		return key, nil
	}
	if raw, err := hex.DecodeString(s); err == nil && len(raw) >= 16 {
		key := sha256.Sum256(raw)
		return key[:], nil
	}
	return nil, errors.New("MASTER_KEY must be 32 random bytes in base64; make one with: sampai key")
}
