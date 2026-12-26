// Package config reads settings from the environment.
package config

import (
	"encoding/base64"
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
	c.DatabaseURL = str("DATABASE_URL", "")
	if c.DatabaseURL == "" {
		errs = append(errs, errors.New("DATABASE_URL is required"))
	}
	// Render sets RENDER_EXTERNAL_URL by itself.
	u, err := url.Parse(strings.TrimRight(str("PUBLIC_URL", str("RENDER_EXTERNAL_URL", "http://localhost:"+c.Port)), "/"))
	if err != nil || u.Host == "" || (u.Scheme != "http" && u.Scheme != "https") {
		errs = append(errs, errors.New("PUBLIC_URL must be an http or https address"))
	}
	c.PublicURL = u
	key, err := base64.StdEncoding.DecodeString(str("MASTER_KEY", ""))
	if err != nil || len(key) != 32 {
		errs = append(errs, errors.New("MASTER_KEY must be 32 random bytes in base64; make one with: sampai key"))
	}
	c.MasterKey = key
	c.Slots = num("SLOTS", 64, 1, 2000)
	c.MaxConns = int32(num("MAX_CONNS", 12, 4, 500))
	c.TrustedProxies = num("TRUSTED_PROXIES", 0, 0, 10)
	c.DailyMessages = num("DAILY_MESSAGES", 0, 0, 1_000_000_000)
	c.KeepDays = num("KEEP_DAYS", 14, 4, 3650) // longer than the retry schedule
	c.Guests = flag("GUESTS", true)
	c.SignUp = flag("SIGN_UP", true)
	c.AllowPrivate = flag("ALLOW_PRIVATE_TARGETS", false)
	return c, errors.Join(errs...)
}
