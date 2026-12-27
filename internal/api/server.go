// Package api serves the public API, the dashboard's API and the dashboard.
package api

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"log/slog"
	"net/http"
	"runtime/debug"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/Nbilfr/sampai/internal/auth"
	"github.com/Nbilfr/sampai/internal/config"
	"github.com/Nbilfr/sampai/internal/delivery"
	"github.com/Nbilfr/sampai/internal/receiver"
	"github.com/Nbilfr/sampai/internal/store"
	"github.com/Nbilfr/sampai/internal/trace"
)

type Server struct {
	cfg     config.Config
	store   *store.Store
	sender  delivery.Sender
	log     *slog.Logger
	hub     *hub
	closing chan struct{}
	trace   *trace.Tracer

	frontLog frontCache

	ingest, login, account, guest, verify *limiter
}

func New(cfg config.Config, st *store.Store, sender delivery.Sender, log *slog.Logger, tracer *trace.Tracer) *Server {
	return &Server{
		cfg: cfg, store: st, sender: sender, log: log, trace: tracer,
		hub:     &hub{subs: map[string]map[chan struct{}]struct{}{}},
		closing: make(chan struct{}),
		ingest:  newLimiter(200, 2*time.Second),
		login:   newLimiter(20, 5*time.Minute),
		account: newLimiter(10, 10*time.Minute),
		guest:   newLimiter(6, time.Hour),
		verify:  newLimiter(10, time.Minute),
	}
}

// Changed is called when an app's data changed; empty means any app.
func (s *Server) Changed(app string) { s.hub.publish(app) }

// Close ends the open event streams so that the HTTP server can shut down.
func (s *Server) Close() { close(s.closing) }

type problem struct {
	status  int
	code    string
	message string
}

func (p problem) Error() string { return p.code }

func bad(message string) error { return problem{http.StatusBadRequest, "tidak-valid", message} }

var (
	errLogin     = problem{http.StatusUnauthorized, "belum-masuk", "Kamu perlu masuk dulu."}
	errForbidden = problem{http.StatusForbidden, "tidak-boleh", "Peranmu di tim ini tidak mengizinkan tindakan itu."}
	errGuest     = problem{http.StatusForbidden, "khusus-akun", "Mode tamu hanya bisa memakai penerima uji bawaan. Buat akun untuk memakai alamat sendiri."}
	errNotFound  = problem{http.StatusNotFound, "tidak-ada", "Data itu tidak ada atau sudah dihapus."}
	errSlow      = problem{http.StatusTooManyRequests, "terlalu-sering", "Terlalu sering. Tunggu sebentar lalu coba lagi."}
)

func reply(w http.ResponseWriter, status int, v any) error {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	json.NewEncoder(w).Encode(v)
	return nil
}

func done(w http.ResponseWriter) error {
	w.WriteHeader(http.StatusNoContent)
	return nil
}

type handler func(http.ResponseWriter, *http.Request) error

func (s *Server) handle(h handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		err := h(w, r)
		if err == nil {
			return
		}
		var p problem
		switch {
		case errors.As(err, &p):
		case errors.Is(err, store.ErrNotFound):
			p = errNotFound
		case errors.Is(err, store.ErrLimit):
			p = problem{http.StatusTooManyRequests, "batas", "Batasnya sudah tercapai."}
		case r.Context().Err() != nil:
			return
		default:
			s.log.Error("request", "method", r.Method, "path", r.URL.Path, "error", err)
			p = problem{http.StatusInternalServerError, "gangguan", "Ada gangguan di server. Coba lagi sebentar."}
		}
		if p.status == http.StatusTooManyRequests {
			w.Header().Set("Retry-After", "10")
		}
		reply(w, p.status, map[string]any{"error": map[string]string{"code": p.code, "message": p.message}})
	})
}

func decode(w http.ResponseWriter, r *http.Request, v any) error {
	if !strings.HasPrefix(r.Header.Get("Content-Type"), "application/json") {
		return problem{http.StatusUnsupportedMediaType, "tidak-valid", "Content-Type harus application/json."}
	}
	d := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxPayload+8<<10))
	d.DisallowUnknownFields()
	if err := d.Decode(v); err != nil {
		var big *http.MaxBytesError
		if errors.As(err, &big) {
			return problem{http.StatusRequestEntityTooLarge, "terlalu-besar", "Isi permintaan terlalu besar."}
		}
		return bad("Isi permintaan bukan JSON yang sesuai: " + strings.TrimPrefix(err.Error(), "json: "))
	}
	if _, err := d.Token(); err != io.EOF {
		return bad("Isi permintaan harus satu objek JSON.")
	}
	return nil
}

// text trims and checks a short user-supplied field.
func text(v, field string, min, max int) (string, error) {
	v = strings.TrimSpace(v)
	if n := utf8.RuneCountInString(v); n < min || n > max || strings.ContainsAny(v, "\x00\r\n") {
		if min > 0 && n < min {
			return "", bad(field + " wajib diisi.")
		}
		return "", bad(field + " terlalu panjang atau memuat karakter yang tidak didukung.")
	}
	return v, nil
}

type userKey struct{}

func (s *Server) cookieName() string {
	if s.cfg.PublicURL.Scheme == "https" {
		return "__Host-sampai"
	}
	return "sampai"
}

func (s *Server) user(r *http.Request) (store.User, error) {
	c, err := r.Cookie(s.cookieName())
	if err != nil {
		return store.User{}, errLogin
	}
	u, err := s.store.SessionUser(r.Context(), c.Value)
	if errors.Is(err, store.ErrNotFound) {
		err = errLogin
	}
	return u, err
}

// grant is a checked permission: who, where, and as what.
type grant struct {
	store.Access
	User store.User
	App  string
}

// app checks membership in the team that owns the app in the path. Apps of
// other teams look the same as apps that do not exist.
func (s *Server) app(r *http.Request, min auth.Role) (grant, error) {
	return s.grant(r, min, r.PathValue("app"), s.store.AppAccess)
}

func (s *Server) team(r *http.Request, min auth.Role) (grant, error) {
	return s.grant(r, min, r.PathValue("team"), s.store.TeamAccess)
}

func (s *Server) grant(r *http.Request, min auth.Role, id string, lookup func(ctx context.Context, user, id string) (store.Access, error)) (grant, error) {
	u, err := s.user(r)
	if err != nil {
		return grant{}, err
	}
	a, err := lookup(r.Context(), u.ID, id)
	if err != nil {
		return grant{}, err
	}
	if !a.Role.AtLeast(min) {
		return grant{}, errForbidden
	}
	return grant{Access: a, User: u, App: r.PathValue("app")}, nil
}

func (s *Server) audit(r *http.Request, g grant, action, subject string) {
	if err := s.store.Audit(context.WithoutCancel(r.Context()), g.TeamID, g.User.ID, action, subject); err != nil {
		s.log.Error("audit", "action", action, "error", err)
	}
}

// auditEndpoint names the endpoint of the request, as ids mean little to people.
func (s *Server) auditEndpoint(r *http.Request, g grant, action, prefix string) {
	name := r.PathValue("id")
	if e, err := s.store.Endpoint(context.WithoutCancel(r.Context()), g.App, name); err == nil {
		name = e.Description
	}
	s.audit(r, g, action, prefix+name)
}

// Handler wires all routes. dashboard is the built web app.
func (s *Server) Handler(dashboard fs.FS) (http.Handler, error) {
	mux := http.NewServeMux()
	on := func(pattern string, h handler) { mux.Handle(pattern, s.handle(h)) }

	// Public API, authenticated by key.
	on("POST /v1/messages", s.ingestMessage)
	on("GET /v1/messages/{id}", s.readMessage)
	mux.Handle("POST /uji/{token}", receiver.Handler{Store: s.store, Log: s.log})
	on("GET /healthz", func(w http.ResponseWriter, r *http.Request) error {
		ctx, cancel := context.WithTimeout(r.Context(), 3*time.Second)
		defer cancel()
		if err := s.store.Pool.Ping(ctx); err != nil {
			return problem{http.StatusServiceUnavailable, "database", "Database tidak bisa dihubungi."}
		}
		return reply(w, http.StatusOK, map[string]bool{"ok": true})
	})

	on("POST /github/{source}", s.receiveGitHub)

	on("GET /api/front", s.front)
	on("GET /api/me", s.me)
	on("POST /api/register", s.register)
	on("POST /api/login", s.signIn)
	on("POST /api/logout", s.signOut)
	on("POST /api/guest", s.startGuest)

	on("POST /api/teams", s.createTeam)
	on("DELETE /api/teams/{team}", s.deleteTeam)
	on("GET /api/teams/{team}/members", s.members)
	on("PATCH /api/teams/{team}/members/{user}", s.setRole)
	on("DELETE /api/teams/{team}/members/{user}", s.removeMember)
	on("POST /api/teams/{team}/invites", s.createInvite)
	on("DELETE /api/teams/{team}/invites/{id}", s.deleteInvite)
	on("GET /api/teams/{team}/audit", s.auditLog)
	on("GET /api/invites/{token}", s.showInvite)
	on("POST /api/invites/{token}", s.acceptInvite)
	on("POST /api/teams/{team}/apps", s.createApp)

	on("PATCH /api/apps/{app}", s.updateApp)
	on("DELETE /api/apps/{app}", s.deleteApp)
	on("GET /api/apps/{app}/live", s.live)
	on("GET /api/apps/{app}/overview", s.overview)
	on("GET /api/apps/{app}/messages", s.messages)
	on("POST /api/apps/{app}/messages", s.sendMessage)
	on("GET /api/apps/{app}/messages/{id}", s.message)
	on("POST /api/apps/{app}/deliveries/{id}/redeliver", s.redeliver)
	on("POST /api/apps/{app}/deliveries/{id}/cancel", s.cancelDelivery)
	on("GET /api/apps/{app}/endpoints", s.endpoints)
	on("POST /api/apps/{app}/endpoints", s.createEndpoint)
	on("GET /api/apps/{app}/endpoints/{id}", s.endpoint)
	on("PATCH /api/apps/{app}/endpoints/{id}", s.updateEndpoint)
	on("DELETE /api/apps/{app}/endpoints/{id}", s.deleteEndpoint)
	on("POST /api/apps/{app}/endpoints/{id}/activate", s.activateEndpoint)
	on("POST /api/apps/{app}/endpoints/{id}/pause", s.pauseEndpoint)
	on("POST /api/apps/{app}/endpoints/{id}/redeliver", s.redeliverFailed)
	on("GET /api/apps/{app}/endpoints/{id}/secret", s.secret)
	on("POST /api/apps/{app}/endpoints/{id}/secret", s.rotateSecret)
	on("PUT /api/apps/{app}/endpoints/{id}/receiver", s.setReceiver)
	on("GET /api/apps/{app}/endpoints/{id}/receipts", s.receipts)
	on("GET /api/apps/{app}/github", s.githubSource)
	on("POST /api/apps/{app}/github", s.createGitHubSource)
	on("DELETE /api/apps/{app}/github", s.deleteGitHubSource)
	on("GET /api/apps/{app}/github/secret", s.githubSecret)
	on("POST /api/apps/{app}/github/secret", s.rotateGitHubSecret)
	on("POST /api/apps/{app}/telegram/chats", s.telegramChats)
	on("GET /api/apps/{app}/keys", s.keys)
	on("POST /api/apps/{app}/keys", s.createKey)
	on("DELETE /api/apps/{app}/keys/{id}", s.deleteKey)

	missing := func(http.ResponseWriter, *http.Request) error { return errNotFound }
	on("/api/", missing)
	on("/v1/", missing)
	on("/github/", missing)

	web, err := static(dashboard)
	if err != nil {
		return nil, err
	}
	mux.Handle("/", web)

	// Browsers cannot be tricked into sending a cookie-carrying request from
	// another site. Requests without browser headers pass.
	csrf := http.NewCrossOriginProtection()
	csrf.AddInsecureBypassPattern("/v1/")
	csrf.AddInsecureBypassPattern("/uji/")
	csrf.AddInsecureBypassPattern("/github/")
	return s.outer(csrf.Handler(s.trace.Wrap(mux))), nil
}

func (s *Server) outer(next http.Handler) http.Handler {
	https := s.cfg.PublicURL.Scheme == "https"
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("Content-Security-Policy", "default-src 'self'; script-src 'self'; style-src 'self'; img-src 'self' data:; font-src 'self'; connect-src 'self'; object-src 'none'; base-uri 'none'; form-action 'self'; frame-ancestors 'none'")
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("Referrer-Policy", "no-referrer") // invite links hold a token
		h.Set("Permissions-Policy", "camera=(), microphone=(), geolocation=()")
		if https {
			h.Set("Strict-Transport-Security", "max-age=31536000")
		}
		defer func() {
			if v := recover(); v != nil {
				if v == http.ErrAbortHandler {
					panic(v)
				}
				s.log.Error("panic", "path", r.URL.Path, "value", v, "stack", string(debug.Stack()))
				w.WriteHeader(http.StatusInternalServerError)
			}
		}()
		next.ServeHTTP(w, r)
	})
}
