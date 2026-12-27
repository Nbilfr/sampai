// Package test runs the whole service against a real PostgreSQL.
package test

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	embedded "github.com/fergusstrange/embedded-postgres"
	"github.com/jackc/pgx/v5"

	"github.com/Nbilfr/sampai/internal/api"
	"github.com/Nbilfr/sampai/internal/config"
	"github.com/Nbilfr/sampai/internal/delivery"
	"github.com/Nbilfr/sampai/internal/netguard"
	"github.com/Nbilfr/sampai/internal/seal"
	"github.com/Nbilfr/sampai/internal/store"
	"github.com/Nbilfr/sampai/web"
)

var (
	adminURL string
	dbCount  atomic.Int64
	quiet    = slog.New(slog.DiscardHandler)
)

// TEST_DATABASE_URL points at a server whose user may create databases.
// Without it PostgreSQL is downloaded once and run for the tests.
func TestMain(m *testing.M) {
	adminURL = os.Getenv("TEST_DATABASE_URL")
	stop := func() {}
	if adminURL == "" {
		l, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			panic(err)
		}
		port := l.Addr().(*net.TCPAddr).Port
		l.Close()
		dir, err := os.MkdirTemp("", "sampai-pg")
		if err != nil {
			panic(err)
		}
		pg := embedded.NewDatabase(embedded.DefaultConfig().Version(embedded.V17).Port(uint32(port)).
			RuntimePath(filepath.Join(dir, "run")).DataPath(filepath.Join(dir, "data")).Logger(io.Discard).
			StartParameters(map[string]string{"max_connections": "300", "fsync": "off"}))
		if err := pg.Start(); err != nil {
			panic(err)
		}
		adminURL = fmt.Sprintf("postgres://postgres:postgres@127.0.0.1:%d/postgres?sslmode=disable", port)
		stop = func() { pg.Stop(); os.RemoveAll(dir) }
	}
	code := m.Run()
	stop()
	os.Exit(code)
}

func newDatabase(t *testing.T) string {
	t.Helper()
	ctx := context.Background()
	c, err := pgx.Connect(ctx, adminURL)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close(ctx)
	name := fmt.Sprintf("uji_%d_%d", os.Getpid(), dbCount.Add(1))
	if _, err := c.Exec(ctx, "create database "+name); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if c, err := pgx.Connect(ctx, adminURL); err == nil {
			c.Exec(ctx, "drop database if exists "+name+" with (force)")
			c.Close(ctx)
		}
	})
	u, _ := url.Parse(adminURL)
	u.Path = "/" + name
	return u.String()
}

var masterKey = bytes.Repeat([]byte{7}, 32)

func openStore(t *testing.T, dsn string) *store.Store {
	t.Helper()
	box, _ := seal.New(masterKey)
	st, err := store.Open(context.Background(), dsn, 20, box, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(st.Close)
	if err := st.Migrate(context.Background()); err != nil {
		t.Fatal(err)
	}
	return st
}

// service is a running instance without a worker; tests start workers as
// they need them.
type service struct {
	t   *testing.T
	st  *store.Store
	dsn string
	url string
	cfg config.Config
}

func start(t *testing.T, change ...func(*config.Config)) *service {
	t.Helper()
	return startWith(t, nil, change...)
}

func startWith(t *testing.T, chat *chatService, change ...func(*config.Config)) *service {
	t.Helper()
	dsn := newDatabase(t)
	st := openStore(t, dsn)
	srv := httptest.NewUnstartedServer(nil)
	public, _ := url.Parse("http://" + srv.Listener.Addr().String())
	cfg := config.Config{PublicURL: public, Guests: true, SignUp: true, AllowPrivate: true}
	for _, f := range change {
		f(&cfg)
	}
	s := api.New(cfg, st, senderTo(chat), quiet, nil)
	h, err := s.Handler(web.Files())
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	go st.Listen(ctx, func(ch, app string) {
		if ch != store.ChannelWork {
			s.Changed(app)
		}
	})
	srv.Config.Handler = h
	srv.Start()
	t.Cleanup(func() { s.Close(); srv.Close(); cancel() })
	return &service{t, st, dsn, srv.URL, cfg}
}

func sender() delivery.Sender { return senderTo(nil) }

// senderTo uses chat in place of Discord and Telegram.
func senderTo(chat *chatService) delivery.Sender {
	s := delivery.Sender{Client: netguard.NewClient(netguard.Options{Timeout: 5 * time.Second, AllowPrivate: true})}
	if chat != nil {
		s.DiscordAPI, s.TelegramAPI = chat.URL, chat.URL
	}
	return s
}

// work runs a worker until the test ends or stop is called.
func work(t *testing.T, st *store.Store, slots int) (stop func()) {
	t.Helper()
	return workWith(t, st, slots, nil)
}

func workWith(t *testing.T, st *store.Store, slots int, chat *chatService) (stop func()) {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	w := &delivery.Worker{Store: st, Sender: senderTo(chat), Slots: slots, Lease: 20 * time.Second, Log: quiet}
	finished := make(chan struct{})
	go func() { w.Run(ctx); close(finished) }()
	go st.Listen(ctx, func(string, string) { w.Wake() })
	stop = func() { cancel(); <-finished }
	t.Cleanup(stop)
	return stop
}

type client struct {
	t    *testing.T
	base string
	http *http.Client
	key  string
	app  string
	team string
	id   string
}

func (s *service) client() *client {
	jar, _ := cookiejar.New(nil)
	return &client{t: s.t, base: s.url, http: &http.Client{Jar: jar, Timeout: 20 * time.Second}}
}

func (c *client) try(method, path string, in any, header ...string) (int, map[string]any, []byte) {
	c.t.Helper()
	var body io.Reader
	if in != nil {
		b, err := json.Marshal(in)
		if err != nil {
			c.t.Fatal(err)
		}
		body = bytes.NewReader(b)
	}
	req, err := http.NewRequest(method, c.base+path, body)
	if err != nil {
		c.t.Fatal(err)
	}
	if in != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if c.key != "" {
		req.Header.Set("Authorization", "Bearer "+c.key)
	}
	for i := 0; i < len(header); i += 2 {
		req.Header.Set(header[i], header[i+1])
	}
	res, err := c.http.Do(req)
	if err != nil {
		c.t.Fatal(err)
	}
	defer res.Body.Close()
	raw, _ := io.ReadAll(res.Body)
	var out map[string]any
	json.Unmarshal(raw, &out)
	return res.StatusCode, out, raw
}

func (c *client) ok(method, path string, in any, header ...string) map[string]any {
	c.t.Helper()
	status, out, raw := c.try(method, path, in, header...)
	if status > 299 {
		c.t.Fatalf("%s %s: %d %s", method, path, status, raw)
	}
	return out
}

func (c *client) want(status int, method, path string, in any, header ...string) map[string]any {
	c.t.Helper()
	got, out, raw := c.try(method, path, in, header...)
	if got != status {
		c.t.Fatalf("%s %s: got %d, want %d: %s", method, path, got, status, raw)
	}
	return out
}

// signUp registers a person and fetches the team made for them.
func (s *service) signUp(name string) *client {
	s.t.Helper()
	c := s.client()
	u := c.ok("POST", "/api/register", map[string]string{"name": name, "email": strings.ToLower(name) + "@contoh.id", "password": "kuda-besi-42"})
	c.id = u["id"].(string)
	me := c.ok("GET", "/api/me", nil)
	c.team = me["teams"].([]any)[0].(map[string]any)["id"].(string)
	return c
}

func (s *service) signUpWithApp(name, schedule string) *client {
	s.t.Helper()
	c := s.signUp(name)
	c.app = c.ok("POST", "/api/teams/"+c.team+"/apps", map[string]string{"name": "Toko", "schedule": schedule})["id"].(string)
	return c
}

func (c *client) path(rest string) string { return "/api/apps/" + c.app + rest }

// endpoint adds a target and activates it without the challenge.
func (c *client) endpoint(st *store.Store, target string, concurrency int, types ...string) string {
	c.t.Helper()
	if types == nil {
		types = []string{}
	}
	id := c.ok("POST", c.path("/endpoints"), map[string]any{"url": target, "description": "uji", "event_types": types, "max_concurrency": concurrency})["id"].(string)
	if err := st.ActivateEndpoint(context.Background(), c.app, id, target); err != nil {
		c.t.Fatal(err)
	}
	return id
}

func (c *client) send(kind string, data any) string {
	c.t.Helper()
	return c.ok("POST", c.path("/messages"), map[string]any{"type": kind, "data": data})["id"].(string)
}

// nudge changes times directly and wakes the workers, which otherwise sleep
// until the time they knew about.
func (s *service) nudge(sql string) {
	s.t.Helper()
	ctx := context.Background()
	tag, err := s.st.Pool.Exec(ctx, sql)
	if err == nil && tag.RowsAffected() > 0 {
		_, err = s.st.Pool.Exec(ctx, `select pg_notify($1, '')`, store.ChannelWork)
	}
	if err != nil {
		s.t.Fatal(err)
	}
}

func query[T any](t *testing.T, st *store.Store, sql string, args ...any) T {
	t.Helper()
	var v T
	if err := st.Pool.QueryRow(context.Background(), sql, args...).Scan(&v); err != nil {
		t.Fatalf("%s: %v", sql, err)
	}
	return v
}

func eventually(t *testing.T, limit time.Duration, what string, ok func() bool) {
	t.Helper()
	for end := time.Now().Add(limit); time.Now().Before(end); time.Sleep(25 * time.Millisecond) {
		if ok() {
			return
		}
	}
	t.Fatalf("did not happen within %v: %s", limit, what)
}
