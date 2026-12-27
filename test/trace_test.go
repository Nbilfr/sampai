package test

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Nbilfr/sampai/internal/api"
	"github.com/Nbilfr/sampai/internal/config"
	"github.com/Nbilfr/sampai/internal/seal"
	"github.com/Nbilfr/sampai/internal/store"
	"github.com/Nbilfr/sampai/internal/trace"
	"github.com/Nbilfr/sampai/web"
)

type sentSpan struct {
	TraceID, SpanID, ParentSpanID, Name string
	Kind                                int
	Status                              struct{ Code int }
	Attributes                          []struct{ Key string }
}

// The traces of the public site can be read by anyone.
func TestTracesHoldNoPrivateData(t *testing.T) {
	var mu sync.Mutex
	var bodies, auth string
	var spans []sentSpan
	collector := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		var in struct {
			ResourceSpans []struct {
				ScopeSpans []struct{ Spans []sentSpan }
			}
		}
		if err := json.Unmarshal(b, &in); err != nil {
			t.Error(err)
			return
		}
		mu.Lock()
		defer mu.Unlock()
		bodies += string(b)
		auth = r.Header.Get("Authorization")
		for _, rs := range in.ResourceSpans {
			for _, ss := range rs.ScopeSpans {
				spans = append(spans, ss.Spans...)
			}
		}
	}))
	defer collector.Close()
	t.Setenv("OTEL_EXPORTER_OTLP_TRACES_ENDPOINT", collector.URL)
	t.Setenv("OTEL_EXPORTER_OTLP_TRACES_HEADERS", "authorization=Bearer%20kunci")
	tracer, err := trace.FromEnv("sampai", trace.Home{}, quiet)
	if err != nil {
		t.Fatal(err)
	}
	dsn := newDatabase(t)
	openStore(t, dsn)
	box, _ := seal.New(masterKey)
	st, err := store.Open(context.Background(), dsn, 5, box, tracer)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	srv := httptest.NewUnstartedServer(nil)
	public, _ := url.Parse("http://" + srv.Listener.Addr().String())
	cfg := config.Config{PublicURL: public, Guests: true, SignUp: true, AllowPrivate: true}
	if srv.Config.Handler, err = api.New(cfg, st, sender(), quiet, tracer).Handler(web.Files()); err != nil {
		t.Fatal(err)
	}
	srv.Start()
	defer srv.Close()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go tracer.Run(ctx)

	s := &service{t, st, dsn, srv.URL, cfg}
	c := s.signUpWithApp("Rahasia", "cepat")
	c.want(404, "GET", c.path("/messages/pesan-rahasia?q=0812"), nil)
	c.want(404, "GET", "/api/wp-login", nil)
	c.try("GET", "/healthz", nil)

	eventually(t, 5*time.Second, "all requests traced", func() bool {
		mu.Lock()
		defer mu.Unlock()
		n := 0
		for _, s := range spans {
			if s.ParentSpanID == "" {
				n++
			}
		}
		return n >= 5
	})
	mu.Lock()
	defer mu.Unlock()
	names, roots := map[string]bool{}, map[string]string{}
	for _, s := range spans {
		names[s.Name] = true
		if s.ParentSpanID == "" {
			roots[s.TraceID] = s.SpanID
		}
	}
	for _, want := range []string{"POST /api/register", "INSERT users", "GET /api/apps/{app}/messages/{id}", "GET rute tidak dikenal"} {
		if !names[want] {
			t.Errorf("missing %q in %v", want, names)
		}
	}
	allowed := " http.request.method http.route http.response.status_code db.system.name db.operation.name db.collection.name error.type "
	for _, s := range spans {
		if s.ParentSpanID != "" && roots[s.TraceID] != s.ParentSpanID {
			t.Errorf("%s has no parent", s.Name)
		}
		for _, a := range s.Attributes {
			if !strings.Contains(allowed, " "+a.Key+" ") {
				t.Errorf("unexpected attribute %s", a.Key)
			}
		}
	}
	for _, secret := range []string{"rahasia", "Rahasia", "contoh.id", "kuda-besi", "0812", "wp-login", "healthz", "127.0.0.1", "$1", c.app, c.team, c.id} {
		if strings.Contains(bodies, secret) {
			t.Errorf("leaked %q", secret)
		}
	}
	if auth != "Bearer kunci" {
		t.Errorf("authorization: %q", auth)
	}
}
