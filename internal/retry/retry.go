// Package retry decides when a failed delivery is tried again.
package retry

import (
	"math/rand/v2"
	"net/http"
	"strconv"
	"strings"
	"time"
)

type Schedule struct {
	Name   string
	Delays []time.Duration
	// The breaker opens after BreakerAfter failures in a row and stays open
	// for BreakerBase, doubling up to BreakerMax while probes keep failing.
	BreakerAfter            int
	BreakerBase, BreakerMax time.Duration
	// An endpoint that has failed without a single success for DisableAfter is
	// switched off.
	DisableAfter time.Duration
}

var (
	// Standard is the example schedule of the Standard Webhooks spec: ten
	// attempts over a little more than three days.
	Standard = Schedule{
		Name: "standar",
		Delays: []time.Duration{
			5 * time.Second, 5 * time.Minute, 30 * time.Minute, 2 * time.Hour, 5 * time.Hour,
			10 * time.Hour, 14 * time.Hour, 20 * time.Hour, 24 * time.Hour,
		},
		BreakerAfter: 5, BreakerBase: 30 * time.Second, BreakerMax: time.Hour,
		DisableAfter: 5 * 24 * time.Hour,
	}
	// Quick is for trying things out: six attempts in under two minutes.
	Quick = Schedule{
		Name: "cepat",
		Delays: []time.Duration{
			2 * time.Second, 5 * time.Second, 10 * time.Second, 20 * time.Second, 40 * time.Second,
		},
		BreakerAfter: 5, BreakerBase: 5 * time.Second, BreakerMax: 40 * time.Second,
		DisableAfter: 24 * time.Hour,
	}
)

func Named(name string) (Schedule, bool) {
	switch name {
	case Standard.Name:
		return Standard, true
	case Quick.Name:
		return Quick, true
	}
	return Schedule{}, false
}

const maxRetryAfter = 24 * time.Hour

// Next returns the wait after the failed attempt number step (from 0), and
// false when the schedule is used up. Up to 20% is added at random so that
// deliveries that failed together do not come back together. retryAfter can
// lengthen the wait but never shorten it.
func (s Schedule) Next(step int, retryAfter time.Duration) (time.Duration, bool) {
	if step < 0 || step >= len(s.Delays) {
		return 0, false
	}
	d := s.Delays[step]
	d += time.Duration(rand.Float64() * 0.2 * float64(d))
	return max(d, min(retryAfter, maxRetryAfter)), true
}

// BreakerPause is how long the breaker stays open on its nth opening in a row
// (from 1).
func (s Schedule) BreakerPause(n int) time.Duration {
	d := s.BreakerBase
	for i := 1; i < n && d < s.BreakerMax; i++ {
		d *= 2
	}
	return min(d, s.BreakerMax)
}

// ParseRetryAfter reads both forms of the header: seconds and an HTTP date.
func ParseRetryAfter(v string, now time.Time) time.Duration {
	v = strings.TrimSpace(v)
	if s, err := strconv.ParseUint(v, 10, 31); err == nil {
		return time.Duration(s) * time.Second
	}
	if t, err := http.ParseTime(v); err == nil && t.After(now) {
		return t.Sub(now)
	}
	return 0
}
