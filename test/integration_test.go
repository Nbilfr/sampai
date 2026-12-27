package test

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Nbilfr/sampai/internal/config"
)

// chatService answers like Discord and Telegram do. An answer in next is used
// once, in front of the normal one.
type chatService struct {
	*httptest.Server
	mu    sync.Mutex
	texts []string
	times []time.Time
	next  []func(http.ResponseWriter)
}

const (
	hookToken = "tokenrahasia_tokenrahasia_tokenrahasia"
	botToken  = "123456789:botrahasia_botrahasia_botrahasia_bot"
)

func newChatService(t *testing.T) *chatService {
	c := &chatService{}
	c.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		c.mu.Lock()
		defer c.mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		if r.Method == http.MethodGet {
			switch r.URL.Path {
			case "/webhooks/123456/" + hookToken:
				fmt.Fprint(w, `{"id":"123456","name":"Kabar repo"}`)
			case "/bot" + botToken + "/getMe":
				fmt.Fprint(w, `{"ok":true,"result":{"username":"kabar_bot"}}`)
			case "/bot" + botToken + "/getUpdates":
				fmt.Fprint(w, `{"ok":true,"result":[
					{"update_id":1,"my_chat_member":{"chat":{"id":-5,"title":"Sudah keluar","type":"group"},"new_chat_member":{"status":"member"}}},
					{"update_id":2,"message":{"chat":{"id":42,"first_name":"Ratna","type":"private"}}},
					{"update_id":3,"my_chat_member":{"chat":{"id":-1007,"title":"Tim","type":"supergroup"},"new_chat_member":{"status":"member"}}},
					{"update_id":4,"my_chat_member":{"chat":{"id":-5,"title":"Sudah keluar","type":"group"},"new_chat_member":{"status":"kicked"}}},
					{"update_id":5,"message":{"chat":{"id":42,"first_name":"Ratna","type":"private"}}}]}`)
			default:
				w.WriteHeader(404)
				fmt.Fprint(w, `{"message":"Unknown Webhook","code":10015}`)
			}
			return
		}
		if len(c.next) > 0 {
			f := c.next[0]
			c.next = c.next[1:]
			f(w)
			return
		}
		body, _ := io.ReadAll(r.Body)
		c.texts, c.times = append(c.texts, string(body)), append(c.times, time.Now())
		if strings.HasPrefix(r.URL.Path, "/bot") {
			fmt.Fprint(w, `{"ok":true,"result":{"message_id":1,"chat":{"id":-1007,"title":"Tim"}}}`)
			return
		}
		if r.URL.Query().Get("wait") != "true" {
			t.Error("Discord was not asked to confirm")
		}
		fmt.Fprint(w, `{"id":"1"}`)
	}))
	t.Cleanup(c.Close)
	return c
}

func (c *chatService) answer(status int, body string, header ...string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.next = append(c.next, func(w http.ResponseWriter) {
		for i := 0; i < len(header); i += 2 {
			w.Header().Set(header[i], header[i+1])
		}
		w.WriteHeader(status)
		io.WriteString(w, body)
	})
}

func (c *chatService) got() ([]string, []time.Time) {
	c.mu.Lock()
	defer c.mu.Unlock()
	return append([]string{}, c.texts...), append([]time.Time{}, c.times...)
}

func (s *service) discord(c *client) string {
	s.t.Helper()
	return c.ok("POST", c.path("/endpoints"), map[string]any{
		"kind": "discord", "discord_url": "https://discord.com/api/webhooks/123456/" + hookToken, "description": "Kanal tim", "event_types": []string{}, "max_concurrency": 5,
	})["id"].(string)
}

// github sends a delivery the way GitHub does.
func (s *service) github(url, secret, event, id, payload string) int {
	s.t.Helper()
	req, _ := http.NewRequest("POST", url, strings.NewReader(payload))
	m := hmac.New(sha256.New, []byte(secret))
	m.Write([]byte(payload))
	req.Header.Set("X-Hub-Signature-256", "sha256="+hex.EncodeToString(m.Sum(nil)))
	req.Header.Set("X-GitHub-Event", event)
	req.Header.Set("X-GitHub-Delivery", id)
	req.Header.Set("Content-Type", "application/json")
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		s.t.Fatal(err)
	}
	res.Body.Close()
	return res.StatusCode
}

func pushPayload(n int, private bool) string {
	return fmt.Sprintf(`{"ref":"refs/heads/main","compare":"https://github.com/Nbilfr/sampai/compare/a...b","commits":[{"id":"abcdef1234567","message":"Perubahan %d","url":"https://github.com/Nbilfr/sampai/commit/abcdef1"}],
		"repository":{"name":"sampai","full_name":"Nbilfr/sampai","html_url":"https://github.com/Nbilfr/sampai","private":%v},"sender":{"login":"Nbilfr"}}`, n, private)
}

// A push reaches the channel, including the ones that happened while the
// endpoint was paused, in order and once each.
func TestGitHubToDiscord(t *testing.T) {
	t.Parallel()
	chat := newChatService(t)
	s := startWith(t, chat)
	c := s.signUpWithApp("Ratna", "cepat")
	src := c.want(201, "POST", c.path("/github"), nil)
	address := src["url"].(string)
	secret := c.ok("GET", c.path("/github/secret"), nil)["secret"].(string)
	ep := s.discord(c)
	workWith(t, s.st, 8, chat)

	if n := s.github(address, "salah", "push", "aaaaaaaa-1", pushPayload(1, false)); n != 401 {
		t.Errorf("wrong secret: %d", n)
	}
	if c.ok("GET", c.path("/github"), nil)["rejected_at"] == nil {
		t.Error("the wrong signature is not shown")
	}
	if n := s.github(address+"x", secret, "push", "aaaaaaaa-1", pushPayload(1, false)); n != 404 {
		t.Errorf("unknown address: %d", n)
	}
	if n := s.github(address, secret, "push", "aaaaaaaa-1", pushPayload(1, false)); n != 202 {
		t.Fatalf("push: %d", n)
	}
	if n := s.github(address, secret, "push", "aaaaaaaa-1", pushPayload(1, false)); n != 200 {
		t.Errorf("redelivery: %d", n)
	}
	eventually(t, 10*time.Second, "first push in the channel", func() bool { texts, _ := chat.got(); return len(texts) == 2 })

	c.ok("POST", c.path("/endpoints/"+ep+"/pause"), nil)
	for i := 2; i <= 4; i++ {
		s.github(address, secret, "push", fmt.Sprintf("aaaaaaaa-%d", i), pushPayload(i, false))
	}
	time.Sleep(400 * time.Millisecond)
	if texts, _ := chat.got(); len(texts) != 2 {
		t.Fatalf("sent while paused: %d", len(texts))
	}
	c.ok("POST", c.path("/endpoints/"+ep+"/activate"), nil)
	eventually(t, 15*time.Second, "waiting pushes in the channel", func() bool { texts, _ := chat.got(); return len(texts) == 5 })
	texts, _ := chat.got()
	for i, want := range []string{"Sampai tersambung ke sini", "Perubahan 1", "Perubahan 2", "Perubahan 3", "Perubahan 4"} {
		if !strings.Contains(texts[i], want) {
			t.Errorf("message %d is %s, want %q", i, texts[i], want)
		}
	}
	got := c.ok("GET", c.path("/github"), nil)
	if got["last_repo"] != "Nbilfr/sampai" || got["last_type"] != "github.push" || got["rejected_at"] != nil {
		t.Errorf("source: %v", got)
	}

	// Both secrets work for a while after a change.
	c.ok("POST", c.path("/github/secret"), nil)
	newer := c.ok("GET", c.path("/github/secret"), nil)["secret"].(string)
	if newer == secret || s.github(address, secret, "push", "bbbbbbbb-1", pushPayload(5, false)) != 202 || s.github(address, newer, "push", "bbbbbbbb-2", pushPayload(6, false)) != 202 {
		t.Error("changing the secret lost events")
	}
}

func TestHugePushIsShortened(t *testing.T) {
	t.Parallel()
	s := startWith(t, newChatService(t))
	c := s.signUpWithApp("Bagas", "cepat")
	address := c.ok("POST", c.path("/github"), nil)["url"].(string)
	secret := c.ok("GET", c.path("/github/secret"), nil)["secret"].(string)
	commit := `{"id":"abcdef1234567","message":"` + strings.Repeat("x", 1000) + `"}`
	big := `{"ref":"refs/heads/main","commits":[` + strings.Repeat(commit+",", 999) + commit + `],"repository":{"name":"r","full_name":"a/r"},"sender":{"login":"a"}}`
	if n := s.github(address, secret, "push", "cccccccc-1", big); n != 202 {
		t.Fatalf("status %d", n)
	}
	if n := query[int](t, s.st, `select (convert_from(body, 'UTF8')::jsonb #>> '{data,commits_total}')::int from messages`); n != 1000 {
		t.Errorf("total %d", n)
	}
	if n := s.github(address, secret, "push", "cccccccc-2", strings.Repeat("x", 5<<20)); n != 413 {
		t.Errorf("oversized: %d", n)
	}
}

// A rate limit pauses the channel for exactly as long as asked. It is neither
// a failure nor a used-up retry.
func TestRateLimits(t *testing.T) {
	t.Parallel()
	chat := newChatService(t)
	s := startWith(t, chat)
	c := s.signUpWithApp("Citra", "cepat")
	ep := s.discord(c)
	chat.answer(429, `{"message":"You are being rate limited.","retry_after":1.5,"global":false}`, "Retry-After", "2")
	began := time.Now()
	workWith(t, s.st, 8, chat)
	first := c.send("deploy.selesai", map[string]any{"versi": 1})
	c.send("deploy.selesai", map[string]any{"versi": 2})
	eventually(t, 15*time.Second, "both arrived", func() bool { texts, _ := chat.got(); return len(texts) == 3 })
	texts, times := chat.got()
	if times[1].Sub(began) < 1500*time.Millisecond {
		t.Errorf("sent again after %v", times[1].Sub(began))
	}
	if !strings.Contains(texts[1], `versi\": 1`) {
		t.Errorf("order changed: %s", texts[1])
	}
	eventually(t, 5*time.Second, "recorded", func() bool {
		return query[int](t, s.st, `select count(*) from deliveries where status = 'sampai'`) == 2
	})
	if f, n, step := query[int](t, s.st, `select failures from endpoints where id = $1`, ep), query[int](t, s.st, `select attempts from deliveries where message_id = $1`, first), query[int](t, s.st, `select step from deliveries where message_id = $1`, first); f != 0 || n != 2 || step != 0 {
		t.Errorf("failures %d, attempts %d, step %d", f, n, step)
	}

	// An empty bucket on a success is respected before any 429.
	chat.answer(200, `{"id":"1"}`, "X-RateLimit-Remaining", "0", "X-RateLimit-Reset-After", "1.2")
	c.send("deploy.selesai", 3)
	began = time.Now()
	c.send("deploy.selesai", 4)
	eventually(t, 10*time.Second, "fourth arrived", func() bool { texts, _ := chat.got(); return len(texts) == 4 })
	if _, times := chat.got(); times[3].Sub(began) < time.Second {
		t.Errorf("did not wait for the bucket: %v", times[3].Sub(began))
	}
}

// A deleted webhook is asked once. Messages wait for a new address.
func TestWithdrawnAccessWaitsForANewToken(t *testing.T) {
	t.Parallel()
	chat := newChatService(t)
	s := startWith(t, chat)
	c := s.signUpWithApp("Dewi", "cepat")
	ep := s.discord(c)
	workWith(t, s.st, 8, chat)
	chat.answer(404, `{"message":"Unknown Webhook","code":10015}`)
	c.send("deploy.selesai", 1)
	status := func() map[string]any { return c.ok("GET", c.path("/endpoints/"+ep), nil) }
	eventually(t, 10*time.Second, "marked", func() bool { e := status(); return e["status"] == "belum" && e["status_reason"] == "akses" })
	c.send("deploy.selesai", 2)
	time.Sleep(500 * time.Millisecond)
	if texts, _ := chat.got(); len(texts) != 1 {
		t.Fatalf("called a deleted webhook again")
	}
	if e := status(); e["waiting"] != 2.0 {
		t.Errorf("waiting: %v", e["waiting"])
	}
	c.ok("PATCH", c.path("/endpoints/"+ep), map[string]any{
		"discord_url": "https://discord.com/api/webhooks/123456/" + hookToken, "description": "Kanal baru", "event_types": []string{}, "max_concurrency": 9,
	})
	eventually(t, 10*time.Second, "waiting messages arrived", func() bool { texts, _ := chat.got(); return len(texts) == 4 })
	if e := status(); e["status"] != "aktif" || e["max_concurrency"] != 1.0 || e["place"] != "Kabar repo" {
		t.Errorf("endpoint: %v", e)
	}

	// A message that Discord cannot read fails alone.
	chat.answer(400, `{"message":"Invalid Form Body","code":50035}`)
	c.send("deploy.selesai", 3)
	c.send("deploy.selesai", 4)
	eventually(t, 10*time.Second, "one refused, one sent", func() bool {
		return query[int](t, s.st, `select count(*) from deliveries where status = 'gagal' and attempts = 1`) == 1 &&
			query[int](t, s.st, `select count(*) from deliveries where status = 'sampai'`) == 3
	})
	// An outage is retried like for any other endpoint.
	chat.answer(502, `<html>bad gateway</html>`)
	c.send("deploy.selesai", 5)
	eventually(t, 15*time.Second, "sent after an outage", func() bool {
		return query[int](t, s.st, `select count(*) from deliveries where status = 'sampai' and attempts = 2 and step = 1`) == 1
	})
}

func TestTelegram(t *testing.T) {
	t.Parallel()
	chat := newChatService(t)
	s := startWith(t, chat)
	c := s.client() // guests can connect a real chat as well
	c.app = c.ok("POST", "/api/guest", nil)["app"].(string)

	found := c.ok("POST", c.path("/telegram/chats"), map[string]string{"token": botToken})
	if b, _ := json.Marshal(found); string(b) != `{"bot":"kabar_bot","chats":[{"id":"42","name":"Ratna","type":"private"},{"id":"-1007","name":"Tim","type":"supergroup"}]}` {
		t.Errorf("chats: %s", b)
	}
	input := map[string]any{"kind": "telegram", "telegram_token": botToken, "telegram_chat": "-1007", "description": "Grup", "event_types": []string{}, "max_concurrency": 1}
	chat.answer(403, `{"ok":false,"error_code":403,"description":"Forbidden: bot was kicked from the supergroup chat"}`)
	if e := c.want(422, "POST", c.path("/endpoints"), input)["error"].(map[string]any); !strings.Contains(e["message"].(string), "bot was kicked") {
		t.Errorf("error: %v", e)
	}
	ep := c.ok("POST", c.path("/endpoints"), input)["id"].(string)
	workWith(t, s.st, 8, chat)
	chat.answer(429, `{"ok":false,"error_code":429,"description":"Too Many Requests: retry after 1","parameters":{"retry_after":1}}`)
	c.send("deploy.selesai", map[string]any{"catatan": "<b>&"})
	c.send("deploy.selesai", 2)
	eventually(t, 20*time.Second, "both arrived", func() bool { texts, _ := chat.got(); return len(texts) == 3 })
	texts, times := chat.got()
	if gap := times[2].Sub(times[1]); gap < 2900*time.Millisecond {
		t.Errorf("a group got two messages within %v", gap)
	}
	var m struct{ Text string }
	if json.Unmarshal([]byte(texts[1]), &m); !strings.Contains(m.Text, "&lt;b&gt;&amp;") && !strings.Contains(m.Text, `\u003c`) {
		t.Errorf("not escaped: %s", m.Text)
	}
	// The token stays when only the chat changes.
	c.ok("PATCH", c.path("/endpoints/"+ep), map[string]any{"telegram_chat": "42", "description": "Ratna", "event_types": []string{}, "max_concurrency": 1})
	if e := c.ok("GET", c.path("/endpoints/"+ep), nil); e["url"] != "telegram:42" {
		t.Errorf("url: %v", e["url"])
	}
}

// Tokens are stored sealed and shown to nobody, whatever goes wrong.
func TestTokensStayHidden(t *testing.T) {
	t.Parallel()
	chat := newChatService(t)
	s := startWith(t, chat)
	c := s.signUpWithApp("Eko", "cepat")
	ep := s.discord(c)
	msg := c.send("deploy.selesai", 1)
	chat.CloseClientConnections()
	chat.Close() // every request fails with an error that names the address
	workWith(t, s.st, 4, chat)
	eventually(t, 10*time.Second, "a failed attempt", func() bool { return query[int](t, s.st, `select count(*) from attempts where not ok`) > 0 })
	for _, p := range []string{c.path("/endpoints"), c.path("/endpoints/" + ep), c.path("/messages/" + msg), "/api/teams/" + c.team + "/audit"} {
		if _, _, raw := c.try("GET", p, nil); strings.Contains(string(raw), hookToken) {
			t.Errorf("%s shows the token", p)
		}
	}
	dump := query[string](t, s.st, `select (select string_agg(e::text, '') from endpoints e) || (select string_agg(a::text, '') from attempts a)`)
	if strings.Contains(dump, hookToken) || strings.Contains(dump, hex.EncodeToString([]byte(hookToken))) {
		t.Error("the token is stored in the clear")
	}
	if a := query[string](t, s.st, `select kind from endpoints where credential is not null`); a != "discord" {
		t.Error(a)
	}
}

func TestFrontLog(t *testing.T) {
	t.Parallel()
	chat := newChatService(t)
	app := ""
	s := startWith(t, chat, func(cfg *config.Config) { cfg.FrontApp = "app_utama" })
	c := s.signUpWithApp("Fitri", "cepat")
	c.ok("POST", c.path("/github"), nil)
	app = c.app
	if _, err := s.st.Pool.Exec(context.Background(), `insert into apps select 'app_utama', team_id, 'Utama', schedule from apps where id = $1`, app); err != nil {
		t.Fatal(err)
	}
	c.app = "app_utama"
	address := c.ok("POST", c.path("/github"), nil)["url"].(string)
	secret := c.ok("GET", c.path("/github/secret"), nil)["secret"].(string)
	s.discord(c)
	s.github(address, secret, "push", "dddddddd-1", pushPayload(1, false))
	s.github(address, secret, "push", "dddddddd-2", pushPayload(2, true))
	c.send("rahasia.internal", map[string]string{"gaji": "9 juta"})
	_, _, raw := s.client().try("GET", "/api/front", nil)
	out := string(raw)
	if !strings.Contains(out, "Perubahan 1") || !strings.Contains(out, `"kind": "discord"`) && !strings.Contains(out, `"kind":"discord"`) {
		t.Errorf("log: %s", out)
	}
	for _, secret := range []string{"Perubahan 2", "gaji", "Kanal tim", "Kabar repo", "123456", hookToken, "app_utama"} {
		if strings.Contains(out, secret) {
			t.Errorf("the public log shows %q", secret)
		}
	}
}
