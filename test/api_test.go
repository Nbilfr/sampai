package test

import (
	"bufio"
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Nbilfr/sampai/internal/config"
)

func (c *client) withKey() *client {
	c.t.Helper()
	k := *c
	k.http = &http.Client{Timeout: 20 * time.Second}
	k.key = c.ok("POST", c.path("/keys"), map[string]string{"name": "server"})["token"].(string)
	return &k
}

func TestIdempotencyKey(t *testing.T) {
	t.Parallel()
	s := start(t)
	c := s.signUpWithApp("Ratna", "standar")
	c.endpoint(s.st, "https://contoh.id/a", 5)
	k := c.withKey()
	msg := map[string]any{"type": "pesanan.dibuat", "data": map[string]any{"id": 9007199254740993}}

	ids := make([]string, 12)
	var g sync.WaitGroup
	for i := range ids {
		g.Go(func() { ids[i], _ = k.ok("POST", "/v1/messages", msg, "Idempotency-Key", "pesanan-1")["id"].(string) })
	}
	g.Wait()
	for _, id := range ids {
		if id == "" || id != ids[0] {
			t.Fatalf("different answers: %v", ids)
		}
	}
	if n := query[int](t, s.st, `select count(*) from deliveries`); n != 1 {
		t.Errorf("%d deliveries", n)
	}
	k.want(200, "POST", "/v1/messages", msg, "Idempotency-Key", "pesanan-1")
	k.want(409, "POST", "/v1/messages", map[string]any{"type": "pesanan.dibuat", "data": 2}, "Idempotency-Key", "pesanan-1")
	k.want(202, "POST", "/v1/messages", msg)
	if body := query[string](t, s.st, `select convert_from(body, 'UTF8') from messages where id = $1`, ids[0]); !strings.Contains(body, "9007199254740993") {
		t.Errorf("a large number was changed: %s", body)
	}
}

func TestIngestRejects(t *testing.T) {
	t.Parallel()
	s := start(t, func(c *config.Config) { c.DailyMessages = 2 })
	c := s.signUpWithApp("Bagas", "standar")
	k := c.withKey()
	good := map[string]any{"type": "a.b", "data": 1}
	k.want(401, "POST", "/v1/messages", good, "Authorization", "Bearer smp_salah")
	k.want(401, "POST", "/v1/messages", good, "Authorization", "")
	for _, m := range []any{
		map[string]any{"type": "a b", "data": 1}, map[string]any{"type": "", "data": 1}, map[string]any{"type": "a..b", "data": 1},
		map[string]any{"type": "a.b"}, map[string]any{"type": "a.b", "data": 1, "lain": 1}, []int{1},
	} {
		k.want(400, "POST", "/v1/messages", m)
	}
	k.want(413, "POST", "/v1/messages", map[string]any{"type": "a.b", "data": strings.Repeat("x", 257<<10)})
	k.want(415, "POST", "/v1/messages", good, "Content-Type", "text/plain")
	k.want(202, "POST", "/v1/messages", good)
	k.want(202, "POST", "/v1/messages", good)
	k.want(429, "POST", "/v1/messages", good)
	if n := query[int](t, s.st, `select count(*) from messages`); n != 2 {
		t.Errorf("%d messages stored", n)
	}
	list := []map[string]any{}
	_, _, raw := c.try("GET", c.path("/keys"), nil)
	json.Unmarshal(raw, &list)
	c.ok("DELETE", c.path("/keys/"+list[0]["id"].(string)), nil)
	k.want(401, "POST", "/v1/messages", good)
}

// Every route under an app or a team is called by a stranger.
func TestTeamsAreIsolated(t *testing.T) {
	t.Parallel()
	s := start(t)
	a, b := s.signUpWithApp("Ayu", "standar"), s.signUpWithApp("Budi", "standar")
	ep := a.endpoint(s.st, "https://contoh.id/a", 5)
	msg := a.send("a.b", 1)
	krm := query[string](t, s.st, `select id from deliveries`)
	input := map[string]any{"url": "https://contoh.id/b", "description": "x", "event_types": []string{}, "max_concurrency": 1}
	routes := []struct {
		method, path string
		body         any
	}{
		{"GET", "/live", nil}, {"GET", "/overview?window=1j", nil}, {"GET", "/messages", nil}, {"GET", "/messages/" + msg, nil},
		{"POST", "/messages", map[string]any{"type": "a", "data": 1}}, {"POST", "/deliveries/" + krm + "/redeliver", nil}, {"POST", "/deliveries/" + krm + "/cancel", nil},
		{"GET", "/endpoints", nil}, {"POST", "/endpoints", input}, {"GET", "/endpoints/" + ep, nil}, {"PATCH", "/endpoints/" + ep, input},
		{"DELETE", "/endpoints/" + ep, nil}, {"POST", "/endpoints/" + ep + "/activate", nil}, {"POST", "/endpoints/" + ep + "/pause", nil},
		{"POST", "/endpoints/" + ep + "/redeliver", map[string]any{"since": time.Now()}}, {"GET", "/endpoints/" + ep + "/secret", nil},
		{"POST", "/endpoints/" + ep + "/secret", nil}, {"PUT", "/endpoints/" + ep + "/receiver", map[string]any{"mode": "terima"}},
		{"GET", "/endpoints/" + ep + "/receipts", nil}, {"GET", "/github", nil}, {"POST", "/github", nil}, {"DELETE", "/github", nil},
		{"GET", "/github/secret", nil}, {"POST", "/github/secret", nil}, {"POST", "/telegram/chats", map[string]any{"token": "1"}},
		{"GET", "/keys", nil}, {"POST", "/keys", map[string]any{"name": "x"}},
		{"PATCH", "", map[string]any{"name": "x", "schedule": "cepat"}}, {"DELETE", "", nil},
	}
	for _, r := range routes {
		b.want(404, r.method, "/api/apps/"+a.app+r.path, r.body)
		s.client().want(401, r.method, "/api/apps/"+a.app+r.path, r.body)
	}
	// Someone else's ids inside one's own app must not work either.
	for _, p := range []string{"/messages/" + msg, "/endpoints/" + ep, "/endpoints/" + ep + "/secret"} {
		b.want(404, "GET", b.path(p), nil)
	}
	b.want(409, "POST", b.path("/deliveries/"+krm+"/redeliver"), nil)
	b.want(404, "DELETE", b.path("/endpoints/"+ep), nil)
	for _, p := range []string{"/members", "/audit"} {
		b.want(404, "GET", "/api/teams/"+a.team+p, nil)
	}
	b.want(404, "DELETE", "/api/teams/"+a.team, nil)
	b.want(404, "POST", "/api/teams/"+a.team+"/invites", map[string]string{"role": "pengelola"})
	k := b.withKey()
	k.want(404, "GET", "/v1/messages/"+msg, nil)
}

func TestRoles(t *testing.T) {
	t.Parallel()
	s := start(t)
	owner := s.signUpWithApp("Citra", "standar")
	join := func(name, role string) *client {
		link := owner.ok("POST", "/api/teams/"+owner.team+"/invites", map[string]string{"role": role})["url"].(string)
		token := link[strings.LastIndex(link, "/")+1:]
		c := s.signUp(name)
		c.ok("POST", "/api/invites/"+token, nil)
		c.want(404, "POST", "/api/invites/"+token, nil) // used up
		c.app, c.team = owner.app, owner.team
		return c
	}
	admin, dev, viewer := join("Dewi", "pengelola"), join("Eko", "pengembang"), join("Fitri", "pembaca")

	viewer.ok("GET", viewer.path("/messages"), nil)
	viewer.want(403, "POST", viewer.path("/messages"), map[string]any{"type": "a", "data": 1})
	dev.ok("POST", dev.path("/messages"), map[string]any{"type": "a", "data": 1})
	dev.want(403, "POST", dev.path("/keys"), map[string]string{"name": "x"})
	admin.ok("POST", admin.path("/keys"), map[string]string{"name": "x"})
	dev.want(403, "GET", "/api/teams/"+dev.team+"/audit", nil)
	admin.want(403, "DELETE", "/api/teams/"+owner.team, nil)

	member := func(c *client) string { return "/api/teams/" + owner.team + "/members/" + c.id }
	admin.want(403, "PATCH", member(admin), map[string]string{"role": "pemilik"})
	admin.want(403, "PATCH", member(owner), map[string]string{"role": "pembaca"})
	admin.want(403, "DELETE", member(owner), nil)
	admin.ok("PATCH", member(viewer), map[string]string{"role": "pengembang"})
	owner.want(409, "PATCH", member(owner), map[string]string{"role": "pembaca"})
	owner.want(409, "DELETE", member(owner), nil)
	dev.ok("DELETE", member(dev), nil) // leaves
	dev.want(404, "GET", dev.path("/messages"), nil)

	// Two owners stepping down at once must not leave the team without one.
	owner.ok("PATCH", member(admin), map[string]string{"role": "pemilik"})
	var g sync.WaitGroup
	for _, c := range []*client{owner, admin} {
		g.Go(func() { c.try("PATCH", member(c), map[string]string{"role": "pembaca"}) })
	}
	g.Wait()
	if n := query[int](t, s.st, `select count(*) from members where team_id = $1 and role = 'pemilik'`, owner.team); n != 1 {
		t.Errorf("%d owners left", n)
	}
}

func TestSignIn(t *testing.T) {
	t.Parallel()
	s := start(t)
	s.signUp("Gilang")
	c := s.client()
	in := map[string]string{"email": " GILANG@contoh.id ", "password": "kuda-besi-42"}
	c.want(401, "POST", "/api/login", map[string]string{"email": "gilang@contoh.id", "password": "salah-sekali"})
	c.want(401, "POST", "/api/login", map[string]string{"email": "tidakada@contoh.id", "password": "salah-sekali"})
	c.want(403, "POST", "/api/login", in, "Origin", "https://jahat.example", "Sec-Fetch-Site", "cross-site")
	c.ok("POST", "/api/login", in)
	if c.ok("GET", "/api/me", nil)["user"] == nil {
		t.Fatal("not signed in")
	}
	c.want(409, "POST", "/api/register", map[string]string{"name": "x", "email": "gilang@contoh.id", "password": "kuda-besi-42"})
	c.want(400, "POST", "/api/register", map[string]string{"name": "x", "email": "lain@contoh.id", "password": "pendek"})
	c.ok("POST", "/api/logout", nil)
	if c.ok("GET", "/api/me", nil)["user"] != nil {
		t.Fatal("still signed in")
	}
	limited := false
	for range 15 {
		status, _, _ := c.try("POST", "/api/login", map[string]string{"email": "gilang@contoh.id", "password": "tebakan-ke-n"})
		limited = limited || status == 429
	}
	if !limited {
		t.Error("guessing is not limited")
	}
	if n := query[int](t, s.st, `select count(*) from users where password_hash like '%kuda%'`); n != 0 {
		t.Error("password stored in the clear")
	}
}

// The guest mode end to end: real requests to the built-in receivers, a
// failing one that opens its breaker, and recovery after it is repaired.
func TestGuest(t *testing.T) {
	t.Parallel()
	s := start(t)
	c := s.client()
	c.app = c.ok("POST", "/api/guest", nil)["app"].(string)
	work(t, s.st, 16)
	if n := query[int](t, s.st, `select (select count(*) from messages) + (select count(*) from endpoints)`); n != 0 {
		t.Errorf("a new guest starts with %d invented rows", n)
	}
	c.ok("POST", c.path("/endpoints"), map[string]any{"receiver": "tolak", "description": "Rusak", "event_types": []string{}, "max_concurrency": 5})
	for i := range 8 {
		c.send("deploy.selesai", i)
	}
	c.want(403, "POST", c.path("/endpoints"), map[string]any{"url": "https://contoh.id", "description": "x", "event_types": []string{}, "max_concurrency": 1})

	broken := query[string](t, s.st, `select endpoint_id from receivers where mode = 'tolak'`)
	eventually(t, 10*time.Second, "breaker open", func() bool {
		return query[int](t, s.st, `select failures from endpoints where id = $1`, broken) >= 5
	})
	c.ok("PUT", c.path("/endpoints/"+broken+"/receiver"), map[string]string{"mode": "terima"})
	eventually(t, 60*time.Second, "all eight messages accepted after the repair", func() bool {
		return query[int](t, s.st, `select count(*) from deliveries where endpoint_id = $1 and status = 'sampai'`, broken) == 8
	})
	_, _, raw := c.try("GET", c.path("/endpoints/"+broken+"/receipts"), nil)
	var receipts []map[string]any
	json.Unmarshal(raw, &receipts)
	if len(receipts) < 13 || receipts[0]["signature_ok"] != true {
		t.Errorf("receipts: %d", len(receipts))
	}
	o := c.ok("GET", c.path("/overview?window=1j"), nil)
	if o["messages"].(float64) != 8 || o["slices"].(float64) != 60 {
		t.Errorf("overview: %v", o)
	}
	sum := 0.0
	for _, b := range o["buckets"].([]any) {
		sum += b.(map[string]any)["ok"].(float64) + b.(map[string]any)["failed"].(float64)
	}
	if sum != o["attempts"].(float64) {
		t.Errorf("buckets add up to %v, attempts are %v", sum, o["attempts"])
	}

	// Guest teams vanish with everything in them.
	s.st.Pool.Exec(context.Background(), `update teams set expires_at = now()`)
	c.want(404, "GET", c.path("/messages"), nil)
	if err := s.st.Clean(context.Background(), 24*time.Hour); err != nil {
		t.Fatal(err)
	}
	if n := query[int](t, s.st, `select (select count(*) from users) + (select count(*) from attempts) + (select count(*) from receipts)`); n != 0 {
		t.Errorf("%d rows left behind", n)
	}
}

func TestLiveUpdates(t *testing.T) {
	t.Parallel()
	s := start(t)
	c := s.signUpWithApp("Hadi", "standar")
	res, err := c.http.Get(s.url + c.path("/live"))
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	lines := make(chan string, 16)
	go func() {
		sc := bufio.NewScanner(res.Body)
		for sc.Scan() {
			lines <- sc.Text()
		}
	}()
	<-lines
	time.Sleep(300 * time.Millisecond) // let the listener connect and settle
	for len(lines) > 0 {
		<-lines
	}
	c.send("a.b", 1)
	for {
		select {
		case l := <-lines:
			if l == "event: berubah" {
				return
			}
		case <-time.After(5 * time.Second):
			t.Fatal("no event")
		}
	}
}
