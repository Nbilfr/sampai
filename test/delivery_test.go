package test

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	standardwebhooks "github.com/standard-webhooks/standard-webhooks/libraries/go"

	"github.com/Nbilfr/sampai/internal/store"
	"github.com/Nbilfr/sampai/internal/webhook"
)

// target counts requests per webhook-id and answers with status().
type target struct {
	*httptest.Server
	mu   sync.Mutex
	seen map[string]int
	hits atomic.Int64
	busy atomic.Int64
	peak atomic.Int64
}

func newTarget(t *testing.T, answer func(w http.ResponseWriter, r *http.Request, body []byte)) *target {
	x := &target{seen: map[string]int{}}
	x.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n := x.busy.Add(1)
		defer x.busy.Add(-1)
		for p := x.peak.Load(); n > p && !x.peak.CompareAndSwap(p, n); p = x.peak.Load() {
		}
		body, _ := io.ReadAll(r.Body)
		x.hits.Add(1)
		x.mu.Lock()
		x.seen[r.Header.Get(webhook.HeaderID)]++
		x.mu.Unlock()
		answer(w, r, body)
	}))
	t.Cleanup(x.Close)
	return x
}

func (x *target) repeated() (n int) {
	x.mu.Lock()
	defer x.mu.Unlock()
	for _, c := range x.seen {
		if c > 1 {
			n++
		}
	}
	return n
}

func TestDeliveryIsSignedAndFiltered(t *testing.T) {
	t.Parallel()
	s := start(t)
	c := s.signUpWithApp("Ratna", "standar")
	var secret atomic.Value
	bad := atomic.Int64{}
	pay := newTarget(t, func(w http.ResponseWriter, r *http.Request, body []byte) {
		wh, err := standardwebhooks.NewWebhook(secret.Load().(string))
		if err != nil || wh.Verify(body, r.Header) != nil {
			bad.Add(1)
		}
		io.WriteString(w, "oke")
	})
	other := newTarget(t, func(http.ResponseWriter, *http.Request, []byte) {})
	id := c.endpoint(s.st, pay.URL, 5, "pembayaran.*")
	c.endpoint(s.st, other.URL, 5, "pesanan.dibuat")
	secret.Store(c.ok("GET", c.path("/endpoints/"+id+"/secret"), nil)["secret"])
	work(t, s.st, 8)

	msg := c.send("pembayaran.berhasil", map[string]any{"jumlah": 125000, "catatan": "<b>&\u2028</b>"})
	c.send("pembayaranlain.berhasil", 1)
	eventually(t, 5*time.Second, "one delivery", func() bool { return pay.hits.Load() == 1 })
	eventually(t, 5*time.Second, "status sampai", func() bool {
		return query[int](t, s.st, `select count(*) from deliveries where message_id = $1 and status = 'sampai' and attempts = 1`, msg) == 1
	})
	if bad.Load() != 0 {
		t.Error("the reference library rejected the signature")
	}
	if other.hits.Load() != 0 || pay.hits.Load() != 1 {
		t.Error("the type filter let a message through")
	}

	// During rotation both the old and the new secret must verify.
	c.ok("POST", c.path("/endpoints/"+id+"/secret"), nil)
	c.send("pembayaran.gagal", 2)
	eventually(t, 5*time.Second, "delivery with the old secret", func() bool { return pay.hits.Load() == 2 })
	secret.Store(c.ok("GET", c.path("/endpoints/"+id+"/secret"), nil)["secret"])
	c.send("pembayaran.gagal", 3)
	eventually(t, 5*time.Second, "delivery with the new secret", func() bool { return pay.hits.Load() == 3 })
	if bad.Load() != 0 {
		t.Error("signature rejected during rotation")
	}
}

func TestRetryUntilAccepted(t *testing.T) {
	t.Parallel()
	s := start(t)
	c := s.signUpWithApp("Bagas", "cepat")
	var n atomic.Int64
	x := newTarget(t, func(w http.ResponseWriter, _ *http.Request, _ []byte) {
		if n.Add(1) < 3 {
			w.WriteHeader(503)
			io.WriteString(w, "sedang perawatan\x00\xff")
		}
	})
	c.endpoint(s.st, x.URL, 5)
	work(t, s.st, 4)
	id := c.send("a.b", 1)
	eventually(t, 15*time.Second, "third attempt accepted", func() bool {
		return query[string](t, s.st, `select status from deliveries where message_id = $1`, id) == "sampai"
	})
	m := c.ok("GET", c.path("/messages/"+id), nil)
	log := m["deliveries"].([]any)[0].(map[string]any)["log"].([]any)
	if len(log) != 3 {
		t.Fatalf("%d attempts recorded", len(log))
	}
	first := log[0].(map[string]any)
	if first["status_code"].(float64) != 503 || !strings.HasPrefix(first["response"].(string), "sedang perawatan") {
		t.Errorf("first attempt: %v", first)
	}
	gap := query[float64](t, s.st, `select extract(epoch from max(started_at) - min(started_at))::float8 from attempts`)
	if gap < 7 { // 2 s and then 5 s
		t.Errorf("retried too early: %.1f s", gap)
	}
	if query[int](t, s.st, `select failures from endpoints`) != 0 {
		t.Error("a success must reset the failure count")
	}
}

func TestScheduleEndsInFailureAndCanBeRedelivered(t *testing.T) {
	t.Parallel()
	s := start(t)
	c := s.signUpWithApp("Wulan", "cepat")
	var up atomic.Bool
	x := newTarget(t, func(w http.ResponseWriter, _ *http.Request, _ []byte) {
		if !up.Load() {
			w.WriteHeader(500)
		}
	})
	ep := c.endpoint(s.st, x.URL, 5)
	work(t, s.st, 4)
	id := c.send("a.b", 1)
	// Pull the schedule forward instead of waiting for it.
	eventually(t, 20*time.Second, "schedule used up", func() bool {
		s.nudge(`update deliveries set next_at = now() where status = 'menunggu'`)
		s.nudge(`update endpoints set open_until = now() where open_until > now()`)
		return query[string](t, s.st, `select status from deliveries where message_id = $1`, id) == "gagal"
	})
	if n := query[int](t, s.st, `select attempts from deliveries`); n != 6 {
		t.Errorf("%d attempts, want 6", n)
	}
	up.Store(true)
	if n := c.ok("POST", c.path("/endpoints/"+ep+"/redeliver"), map[string]any{"since": time.Now().Add(-time.Hour)})["count"].(float64); n != 1 {
		t.Fatalf("%v redelivered", n)
	}
	eventually(t, 15*time.Second, "redelivered", func() bool {
		s.nudge(`update endpoints set open_until = now() where open_until > now()`)
		return query[string](t, s.st, `select status from deliveries`) == "sampai"
	})
	if x.repeated() != 1 || len(x.seen) != 1 {
		t.Error("a redelivery must keep its webhook-id")
	}
}

func TestActivateNeedsChallenge(t *testing.T) {
	t.Parallel()
	s := start(t)
	c := s.signUpWithApp("Sari", "standar")
	var secret atomic.Value
	secret.Store("")
	x := newTarget(t, func(w http.ResponseWriter, r *http.Request, _ []byte) {
		if ch := r.Header.Get(webhook.HeaderChallenge); ch != "" && secret.Load() != "" {
			k, _ := webhook.ParseSecret(secret.Load().(string))
			w.Header().Set(webhook.HeaderResponse, k.ChallengeResponse(ch))
		}
	})
	id := c.ok("POST", c.path("/endpoints"), map[string]any{"url": x.URL + "/a", "description": "uji", "event_types": []string{}, "max_concurrency": 5})["id"].(string)
	work(t, s.st, 4)
	c.send("a.b", 1)
	activate := c.path("/endpoints/" + id + "/activate")
	if e := c.want(422, "POST", activate, nil)["error"].(map[string]any)["code"]; e != "verifikasi-tanpa-jawaban" {
		t.Errorf("code %v", e)
	}
	secret.Store(webhook.NewSecret().String())
	if e := c.want(422, "POST", activate, nil)["error"].(map[string]any)["code"]; e != "verifikasi-jawaban-salah" {
		t.Errorf("code %v", e)
	}
	if n := query[int](t, s.st, `select count(*) from attempts`); n != 0 {
		t.Fatal("delivered before verification")
	}
	secret.Store(c.ok("GET", c.path("/endpoints/"+id+"/secret"), nil)["secret"])
	c.ok("POST", activate, nil)
	eventually(t, 5*time.Second, "kept message delivered", func() bool {
		return query[int](t, s.st, `select count(*) from deliveries where status = 'sampai'`) == 1
	})
	// A new address has to prove itself again.
	c.ok("PATCH", c.path("/endpoints/"+id), map[string]any{"url": x.URL + "/b", "description": "uji", "event_types": []string{}, "max_concurrency": 5})
	if st := query[string](t, s.st, `select status from endpoints`); st != "belum" {
		t.Errorf("status after URL change: %s", st)
	}
}

func TestBreakerOpensAndProbesOnce(t *testing.T) {
	t.Parallel()
	s := start(t)
	c := s.signUpWithApp("Dimas", "standar")
	var up atomic.Bool
	x := newTarget(t, func(w http.ResponseWriter, _ *http.Request, _ []byte) {
		if !up.Load() {
			w.WriteHeader(500)
		}
	})
	c.endpoint(s.st, x.URL, 1)
	for i := range 40 {
		c.send("a.b", i)
	}
	work(t, s.st, 16)
	eventually(t, 10*time.Second, "breaker open", func() bool {
		return query[bool](t, s.st, `select open_until > now() from endpoints where open_until is not null union all select false limit 1`)
	})
	time.Sleep(700 * time.Millisecond)
	if n := x.hits.Load(); n != 5 {
		t.Fatalf("%d requests, want 5 before the breaker opened", n)
	}
	if n := query[int](t, s.st, `select count(*) from deliveries where attempts = 0`); n != 35 {
		t.Errorf("%d deliveries untouched, want 35", n)
	}
	// The pause ends: one probe, which fails and doubles the pause.
	end := func() { s.nudge(`update endpoints set open_until = now()`) }
	end()
	eventually(t, 12*time.Second, "probe", func() bool { return x.hits.Load() == 6 })
	time.Sleep(500 * time.Millisecond)
	if n := x.hits.Load(); n != 6 {
		t.Fatalf("%d requests, only one probe allowed", n)
	}
	pause := query[float64](t, s.st, `select extract(epoch from open_until - now())::float8 from endpoints`)
	if pause < 50 || pause > 60 {
		t.Errorf("second pause %.0f s, want about 60", pause)
	}
	up.Store(true)
	end()
	eventually(t, 15*time.Second, "untouched deliveries sent after recovery", func() bool {
		return query[int](t, s.st, `select count(*) from deliveries where status = 'sampai'`) >= 34
	})
}

func TestGoneDisablesEndpoint(t *testing.T) {
	t.Parallel()
	s := start(t)
	c := s.signUpWithApp("Eka", "standar")
	x := newTarget(t, func(w http.ResponseWriter, _ *http.Request, _ []byte) { w.WriteHeader(410) })
	c.endpoint(s.st, x.URL, 1)
	work(t, s.st, 4)
	c.send("a.b", 1)
	eventually(t, 5*time.Second, "endpoint off", func() bool {
		return query[string](t, s.st, `select status || status_reason from endpoints`) == "mati410"
	})
	if n := c.ok("POST", c.path("/messages"), map[string]any{"type": "a.b", "data": 2})["endpoints"].(float64); n != 0 {
		t.Errorf("message still routed to %v endpoints", n)
	}
}

func TestRetryAfterIsHonoured(t *testing.T) {
	t.Parallel()
	s := start(t)
	c := s.signUpWithApp("Fajar", "standar")
	x := newTarget(t, func(w http.ResponseWriter, _ *http.Request, _ []byte) {
		w.Header().Set("Retry-After", "600")
		w.WriteHeader(429)
	})
	c.endpoint(s.st, x.URL, 1)
	work(t, s.st, 4)
	c.send("a.b", 1)
	eventually(t, 5*time.Second, "attempt", func() bool { return query[int](t, s.st, `select attempts from deliveries`) == 1 })
	if wait := query[float64](t, s.st, `select extract(epoch from next_at - now())::float8 from deliveries`); wait < 590 {
		t.Errorf("next attempt in %.0f s, want 600", wait)
	}
}

// Four workers share 600 messages for two endpoints. Nothing may be sent
// twice, the limit per endpoint holds across workers, and a slow endpoint
// must not hold up a fast one.
func TestManyWorkers(t *testing.T) {
	t.Parallel()
	s := start(t)
	c := s.signUpWithApp("Gita", "standar")
	slow := newTarget(t, func(http.ResponseWriter, *http.Request, []byte) { time.Sleep(60 * time.Millisecond) })
	fast := newTarget(t, func(http.ResponseWriter, *http.Request, []byte) { time.Sleep(2 * time.Millisecond) })
	c.endpoint(s.st, slow.URL, 3)
	c.endpoint(s.st, fast.URL, 10)
	const n = 300
	var g sync.WaitGroup
	for w := range 6 {
		g.Go(func() {
			for i := range n / 6 {
				if _, err := s.st.Accept(context.Background(), store.NewMessage{AppID: c.app, ID: fmt.Sprintf("psn_%d_%d", w, i), EventType: "a", Body: []byte(`{}`), CreatedAt: time.Now()}); err != nil {
					t.Error(err)
				}
			}
		})
	}
	g.Wait()
	for range 4 {
		work(t, openStore(t, s.dsn), 8)
	}
	eventually(t, 20*time.Second, "fast endpoint done", func() bool { return fast.hits.Load() >= n })
	if slow.hits.Load() >= n {
		t.Error("the slow endpoint finished first, so nothing was tested")
	}
	eventually(t, 40*time.Second, "all delivered", func() bool {
		return query[int](t, s.st, `select count(*) from deliveries where status = 'sampai'`) == 2*n
	})
	if slow.repeated()+fast.repeated() != 0 {
		t.Error("a message was sent twice")
	}
	if slow.peak.Load() > 3 || fast.peak.Load() > 10 {
		t.Errorf("limits exceeded: %d and %d at once", slow.peak.Load(), fast.peak.Load())
	}
}

// A worker that lost its lease must not overwrite what happened since.
func TestLostLease(t *testing.T) {
	t.Parallel()
	s := start(t)
	ctx := context.Background()
	c := s.signUpWithApp("Hana", "standar")
	c.endpoint(s.st, "http://127.0.0.1:9/", 5)
	c.send("a.b", 1)

	claim := func() store.Job {
		t.Helper()
		jobs, err := s.st.Claim(ctx, 10, time.Second)
		if err != nil || len(jobs) != 1 {
			t.Fatalf("claimed %d: %v", len(jobs), err)
		}
		return jobs[0]
	}
	first := claim()
	if jobs, _ := s.st.Claim(ctx, 10, time.Second); len(jobs) != 0 {
		t.Fatal("claimed twice")
	}
	s.st.Pool.Exec(ctx, `update deliveries set lease_until = now() - interval '1 second'`)
	if n, err := s.st.Reclaim(ctx); n != 1 || err != nil {
		t.Fatalf("reclaimed %d: %v", n, err)
	}
	s.st.Pool.Exec(ctx, `update deliveries set next_at = now()`)
	second := claim()
	now := time.Now()
	if err := s.st.Complete(ctx, first, store.Result{Started: now, StatusCode: 500}); err != nil {
		t.Fatal(err)
	}
	if st := query[string](t, s.st, `select status from deliveries`); st != "mengirim" {
		t.Fatalf("the late failure changed the status to %s", st)
	}
	if err := s.st.Complete(ctx, second, store.Result{Started: now, StatusCode: 200}); err != nil {
		t.Fatal(err)
	}
	if err := s.st.Complete(ctx, first, store.Result{Started: now, StatusCode: 500}); err != nil {
		t.Fatal(err)
	}
	if st := query[string](t, s.st, `select status from deliveries`); st != "sampai" {
		t.Fatalf("status %s after a late failure", st)
	}
	if n := query[int](t, s.st, `select attempts - (select count(*) from attempts)::int from deliveries`); n != 0 {
		t.Errorf("counter and log differ by %d", n)
	}
}

// The real binary is killed again and again without warning. Every accepted
// message must still arrive; some may arrive more than once.
func TestKilledWorkerLosesNothing(t *testing.T) {
	if testing.Short() {
		t.Skip("builds and kills processes")
	}
	t.Parallel()
	s := start(t)
	c := s.signUpWithApp("Indra", "cepat")
	x := newTarget(t, func(http.ResponseWriter, *http.Request, []byte) { time.Sleep(150 * time.Millisecond) })
	c.endpoint(s.st, x.URL, 10)
	bin := filepath.Join(t.TempDir(), "sampai")
	if runtime.GOOS == "windows" {
		bin += ".exe"
	}
	if out, err := exec.Command("go", "build", "-o", bin, "../cmd/sampai").CombinedOutput(); err != nil {
		t.Fatalf("%v: %s", err, out)
	}
	const n = 200
	for i := range n {
		if _, err := s.st.Accept(context.Background(), store.NewMessage{AppID: c.app, ID: fmt.Sprintf("psn_%d", i), EventType: "a", Body: []byte(`{}`), CreatedAt: time.Now()}); err != nil {
			t.Fatal(err)
		}
	}
	run := func() *exec.Cmd {
		cmd := exec.Command(bin, "worker")
		cmd.Env = append(os.Environ(), "DATABASE_URL="+s.dsn, "MASTER_KEY=BwcHBwcHBwcHBwcHBwcHBwcHBwcHBwcHBwcHBwcHBwc=", "ALLOW_PRIVATE_TARGETS=true")
		if err := cmd.Start(); err != nil {
			t.Fatal(err)
		}
		return cmd
	}
	orphans := 0
	for range 4 {
		before := x.hits.Load()
		cmd := run()
		eventually(t, 15*time.Second, "worker sending", func() bool { return x.hits.Load() >= before+15 })
		cmd.Process.Kill()
		cmd.Wait()
		orphans += query[int](t, s.st, `select count(*) from deliveries where status = 'mengirim'`)
		s.nudge(`update deliveries set lease_until = now() where status = 'mengirim'`)
	}
	if orphans == 0 {
		t.Error("no request was interrupted, so nothing was tested")
	}
	cmd := run()
	defer func() { cmd.Process.Kill(); cmd.Wait() }()
	eventually(t, 60*time.Second, "everything delivered", func() bool {
		return query[int](t, s.st, `select count(*) from deliveries where status = 'sampai'`) == n
	})
	x.mu.Lock()
	defer x.mu.Unlock()
	if len(x.seen) != n {
		t.Errorf("%d of %d messages arrived", len(x.seen), n)
	}
	t.Logf("interrupted requests: %d, requests in total: %d for %d messages", orphans, x.hits.Load(), n)
}
