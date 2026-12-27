// Package trace records requests and sends them to an OpenTelemetry receiver
// as OTLP/JSON.
//
// The traces of the public site can be read by anyone, so a trace holds only
// the method, the route pattern, the status, the duration and query names
// such as "SELECT messages". There is no field for anything else: paths, IPs,
// bodies, SQL text, arguments and error messages never reach this package's
// output.
package trace

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"os"
	"path"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

const (
	maxQueries = 200 // per request
	queueSize  = 256
	maxBatch   = 50
	timeout    = 4 * time.Second
	// Vercel gives every request a short-lived token that proves which
	// project is calling, so there is no key to store.
	identityHeader = "X-Vercel-Oidc-Token"
)

// Home is the public site of this project and the Telusur that watches it.
// Copies run by others have another address and send nothing.
type Home struct{ Site, Endpoint string }

// Tracer is safe for concurrent use. A nil Tracer records nothing.
type Tracer struct {
	service, env, endpoint string
	header                 http.Header
	identity               bool
	log                    *slog.Logger
	client                 http.Client
	queue                  chan *request

	mu    sync.Mutex
	token string
}

type query struct {
	operation, table, failure string
	start, end                time.Time
}

type request struct {
	id, method, route string
	status            int
	start, end        time.Time

	mu      sync.Mutex
	done    bool
	queries []query
}

type requestKey struct{}
type queryKey struct{}

// FromEnv returns nil when there is nowhere to send traces.
func FromEnv(service string, home Home, log *slog.Logger) (*Tracer, error) {
	t := &Tracer{service: service, env: os.Getenv("VERCEL_ENV"), header: http.Header{}, log: log, client: http.Client{Timeout: timeout}, queue: make(chan *request, queueSize)}
	if t.env == "" {
		t.env = "development"
	}
	if t.endpoint = strings.TrimSpace(os.Getenv("OTEL_EXPORTER_OTLP_TRACES_ENDPOINT")); t.endpoint != "" {
		u, err := url.Parse(t.endpoint)
		if err != nil || u.Host == "" || (u.Scheme != "http" && u.Scheme != "https") {
			return nil, errors.New("OTEL_EXPORTER_OTLP_TRACES_ENDPOINT must be an http or https address")
		}
		for pair := range strings.SplitSeq(os.Getenv("OTEL_EXPORTER_OTLP_TRACES_HEADERS"), ",") {
			if k, v, ok := strings.Cut(pair, "="); ok {
				if v, err = url.PathUnescape(strings.TrimSpace(v)); err != nil {
					return nil, errors.New("OTEL_EXPORTER_OTLP_TRACES_HEADERS is not valid")
				}
				t.header.Set(strings.TrimSpace(k), v)
			}
		}
		return t, nil
	}
	if t.env == "production" && os.Getenv("VERCEL_PROJECT_PRODUCTION_URL") == home.Site && home.Site != "" {
		t.endpoint, t.identity = home.Endpoint, true
		return t, nil
	}
	return nil, nil
}

// skipped requests are health checks, event streams that stay open for as
// long as a page does, and files.
func skipped(p string) bool {
	return p == "/healthz" || strings.HasPrefix(p, "/api/") && strings.HasSuffix(p, "/live") || strings.HasPrefix(p, "/assets/") || (!strings.HasPrefix(p, "/api/") && !strings.HasPrefix(p, "/v1/") && !strings.HasPrefix(p, "/uji/") && !strings.HasPrefix(p, "/github/") && path.Ext(p) != "")
}

type recorder struct {
	http.ResponseWriter
	status int
}

func (r *recorder) WriteHeader(status int) {
	if r.status == 0 {
		r.status = status
	}
	r.ResponseWriter.WriteHeader(status)
}

func (r *recorder) Write(b []byte) (int, error) {
	if r.status == 0 {
		r.status = http.StatusOK
	}
	return r.ResponseWriter.Write(b)
}

func (r *recorder) Unwrap() http.ResponseWriter { return r.ResponseWriter }

// Wrap records the requests to mux. It must wrap the mux directly, because
// the mux leaves the matched pattern on the request it was given.
func (t *Tracer) Wrap(mux http.Handler) http.Handler {
	if t == nil {
		return mux
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if skipped(r.URL.Path) {
			mux.ServeHTTP(w, r)
			return
		}
		if t.identity {
			if token := r.Header.Get(identityHeader); token != "" {
				t.mu.Lock()
				t.token = token
				t.mu.Unlock()
			}
		}
		q := &request{id: randomHex(16), method: method(r.Method), start: time.Now()}
		rec := &recorder{ResponseWriter: w}
		r = r.WithContext(context.WithValue(r.Context(), requestKey{}, q))
		finished := false
		defer func() {
			if rec.status == 0 {
				rec.status = http.StatusOK
			}
			if !finished { // a panic, answered further out
				rec.status = http.StatusInternalServerError
			}
			q.finish(route(r.Pattern), rec.status)
			select {
			case t.queue <- q:
			default: // the receiver is slow or gone; the site matters more
			}
		}()
		mux.ServeHTTP(rec, r)
		finished = true
	})
}

func (q *request) finish(route string, status int) {
	q.mu.Lock()
	defer q.mu.Unlock()
	q.route, q.status, q.end, q.done = route, status, time.Now(), true
}

func method(m string) string {
	switch m {
	case http.MethodGet, http.MethodHead, http.MethodPost, http.MethodPut, http.MethodPatch, http.MethodDelete, http.MethodOptions:
		return m
	}
	return "_OTHER"
}

// route is the pattern without its method, or empty for paths nobody handles.
func route(pattern string) string {
	if _, p, ok := strings.Cut(pattern, " "); ok {
		pattern = p
	}
	if pattern != "/" && strings.HasSuffix(pattern, "/") {
		return ""
	}
	return pattern
}

/* ---------- queries ---------- */

// TraceQueryStart and TraceQueryEnd make Tracer a pgx.QueryTracer. Queries
// outside a recorded request, such as the worker's, are left out.
func (t *Tracer) TraceQueryStart(ctx context.Context, _ *pgx.Conn, d pgx.TraceQueryStartData) context.Context {
	if _, ok := ctx.Value(requestKey{}).(*request); !ok {
		return ctx
	}
	operation, table := describe(d.SQL)
	if operation == "" {
		return ctx
	}
	return context.WithValue(ctx, queryKey{}, &query{operation: operation, table: table, start: time.Now()})
}

func (t *Tracer) TraceQueryEnd(ctx context.Context, _ *pgx.Conn, d pgx.TraceQueryEndData) {
	q, ok := ctx.Value(queryKey{}).(*query)
	if !ok {
		return
	}
	r := ctx.Value(requestKey{}).(*request)
	q.end = time.Now()
	if d.Err != nil && !errors.Is(d.Err, pgx.ErrNoRows) {
		q.failure = "error"
		var pg *pgconn.PgError
		if errors.As(d.Err, &pg) && len(pg.Code) == 5 {
			q.failure = pg.Code
		}
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if !r.done && len(r.queries) < maxQueries {
		r.queries = append(r.queries, *q)
	}
}

/* ---------- sending ---------- */

// Run sends finished requests until ctx ends, then sends what is left.
func (t *Tracer) Run(ctx context.Context) {
	if t == nil {
		return
	}
	for {
		select {
		case <-ctx.Done():
			if batch := t.take(nil); len(batch) > 0 {
				t.send(batch)
			}
			return
		case r := <-t.queue:
			t.send(t.take([]*request{r}))
		}
	}
}

func (t *Tracer) take(batch []*request) []*request {
	for len(batch) < maxBatch {
		select {
		case r := <-t.queue:
			batch = append(batch, r)
		default:
			return batch
		}
	}
	return batch
}

// send makes one attempt. A lost trace is a gap in a chart, nothing more.
func (t *Tracer) send(batch []*request) {
	body, err := json.Marshal(t.payload(batch))
	if err != nil {
		t.log.Warn("traces not sent", "error", err)
		return
	}
	req, err := http.NewRequest(http.MethodPost, t.endpoint, bytes.NewReader(body))
	if err != nil {
		t.log.Warn("traces not sent", "error", err)
		return
	}
	req.Header = t.header.Clone()
	req.Header.Set("Content-Type", "application/json")
	if t.identity {
		t.mu.Lock()
		token := t.token
		t.mu.Unlock()
		if token == "" {
			t.log.Warn("traces not sent", "error", "no identity token from Vercel")
			return
		}
		req.Header.Set("Authorization", "Bearer "+token)
	}
	res, err := t.client.Do(req)
	if err != nil {
		t.log.Warn("traces not sent", "error", err)
		return
	}
	defer res.Body.Close()
	io.Copy(io.Discard, io.LimitReader(res.Body, 64<<10))
	if res.StatusCode != http.StatusOK {
		t.log.Warn("traces not sent", "status", res.StatusCode)
	}
}

type value struct {
	String string `json:"stringValue,omitempty"`
	Int    string `json:"intValue,omitempty"` // OTLP/JSON writes 64-bit numbers as text
}
type attribute struct {
	Key   string `json:"key"`
	Value value  `json:"value"`
}
type status struct {
	Code int `json:"code"`
}
type span struct {
	Trace  string      `json:"traceId"`
	ID     string      `json:"spanId"`
	Parent string      `json:"parentSpanId,omitempty"`
	Name   string      `json:"name"`
	Kind   int         `json:"kind"`
	Start  string      `json:"startTimeUnixNano"`
	End    string      `json:"endTimeUnixNano"`
	Status status      `json:"status"`
	Attrs  []attribute `json:"attributes"`
}

const (
	kindServer = 2
	kindClient = 3
	failed     = 2
)

func str(k, v string) attribute { return attribute{k, value{String: v}} }

func nano(t time.Time) string { return strconv.FormatInt(t.UnixNano(), 10) }

// ending keeps the measured duration when the wall clock was adjusted.
func ending(start, end time.Time) string {
	return strconv.FormatInt(start.UnixNano()+int64(end.Sub(start)), 10)
}

func (t *Tracer) payload(batch []*request) any {
	var spans []span
	for _, r := range batch {
		root := randomHex(8)
		for _, q := range r.queries {
			s := span{Trace: r.id, ID: randomHex(8), Parent: root, Name: q.operation, Kind: kindClient, Start: nano(q.start), End: ending(q.start, q.end),
				Attrs: []attribute{str("db.system.name", "postgresql"), str("db.operation.name", q.operation)}}
			if q.table != "" {
				s.Name += " " + q.table
				s.Attrs = append(s.Attrs, str("db.collection.name", q.table))
			}
			if q.failure != "" {
				s.Status.Code = failed
				s.Attrs = append(s.Attrs, str("error.type", q.failure))
			}
			spans = append(spans, s)
		}
		s := span{Trace: r.id, ID: root, Name: r.method + " rute tidak dikenal", Kind: kindServer, Start: nano(r.start), End: ending(r.start, r.end),
			Attrs: []attribute{str("http.request.method", r.method), {"http.response.status_code", value{Int: strconv.Itoa(r.status)}}}}
		if r.route != "" {
			s.Name = r.method + " " + r.route
			s.Attrs = append(s.Attrs, str("http.route", r.route))
		}
		if r.status >= 500 {
			s.Status.Code = failed
		}
		spans = append(spans, s)
	}
	return map[string]any{"resourceSpans": []any{map[string]any{
		"resource":   map[string]any{"attributes": []attribute{str("service.name", t.service), str("deployment.environment.name", t.env)}},
		"scopeSpans": []any{map[string]any{"scope": map[string]string{"name": "permintaan"}, "spans": spans}},
	}}}
}

func randomHex(n int) string {
	b := make([]byte, n)
	rand.Read(b)
	return hex.EncodeToString(b)
}

// String keeps the token and headers out of logs.
func (t *Tracer) String() string {
	if t == nil {
		return "off"
	}
	return fmt.Sprintf("%s to %s", t.service, t.endpoint)
}
