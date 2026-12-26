package retry

import (
	"net/http"
	"testing"
	"time"
)

func TestNextStaysWithinJitter(t *testing.T) {
	for step, base := range Standard.Delays {
		for range 200 {
			d, ok := Standard.Next(step, 0)
			if !ok || d < base || d > base+base/5 {
				t.Fatalf("step %d: %v ok=%v", step, d, ok)
			}
		}
	}
	if _, ok := Standard.Next(len(Standard.Delays), 0); ok {
		t.Error("schedule must end")
	}
}

func TestRetryAfterOnlyLengthens(t *testing.T) {
	if d, _ := Standard.Next(0, time.Hour); d != time.Hour {
		t.Errorf("got %v", d)
	}
	if d, _ := Standard.Next(1, time.Second); d < 5*time.Minute {
		t.Errorf("shortened to %v", d)
	}
	if d, _ := Standard.Next(0, 1000*time.Hour); d != 24*time.Hour {
		t.Errorf("not capped: %v", d)
	}
}

func TestBreakerPause(t *testing.T) {
	want := []time.Duration{30 * time.Second, time.Minute, 2 * time.Minute}
	for i, w := range want {
		if d := Standard.BreakerPause(i + 1); d != w {
			t.Errorf("%d: %v", i+1, d)
		}
	}
	if d := Standard.BreakerPause(1000); d != time.Hour {
		t.Errorf("not capped: %v", d)
	}
}

func TestParseRetryAfter(t *testing.T) {
	now := time.Now().Truncate(time.Second)
	for v, want := range map[string]time.Duration{
		"120": 2 * time.Minute, " 5 ": 5 * time.Second, "": 0, "-1": 0, "soon": 0, "99999999999999": 0,
		now.Add(time.Minute).UTC().Format(http.TimeFormat):  time.Minute,
		now.Add(-time.Minute).UTC().Format(http.TimeFormat): 0,
	} {
		if got := ParseRetryAfter(v, now); got != want {
			t.Errorf("%q: got %v, want %v", v, got, want)
		}
	}
}
