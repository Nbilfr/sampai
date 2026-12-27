package api

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"net/http"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/Nbilfr/sampai/internal/auth"
	"github.com/Nbilfr/sampai/internal/chat"
	"github.com/Nbilfr/sampai/internal/ids"
	"github.com/Nbilfr/sampai/internal/netguard"
	"github.com/Nbilfr/sampai/internal/retry"
	"github.com/Nbilfr/sampai/internal/store"
)

const (
	maxPayload    = 256 << 10
	guestMessages = 1000 // per day
	secretOverlap = 24 * time.Hour
)

var (
	eventType    = regexp.MustCompile(`^[a-zA-Z0-9_]+(\.[a-zA-Z0-9_]+)*$`)
	eventPattern = regexp.MustCompile(`^[a-zA-Z0-9_]+(\.[a-zA-Z0-9_]+)*(\.\*)?$`)
)

// accept builds the body once and stores it, so that every attempt sends and
// signs the same bytes.
func (s *Server) accept(ctx context.Context, app, kind string, data json.RawMessage, key string) (store.Message, error) {
	if len(kind) > 128 || !eventType.MatchString(kind) {
		return store.Message{}, bad(`"type" berisi huruf, angka, dan garis bawah yang dipisah titik, misalnya deploy.selesai.`)
	}
	if len(data) == 0 {
		return store.Message{}, bad(`"data" wajib diisi.`)
	}
	if len(key) > 200 {
		return store.Message{}, bad("Idempotency-Key paling panjang 200 karakter.")
	}
	var compact bytes.Buffer
	if err := json.Compact(&compact, data); err != nil {
		return store.Message{}, bad(`"data" bukan JSON yang sah.`)
	}
	if compact.Len() > maxPayload {
		return store.Message{}, problem{http.StatusRequestEntityTooLarge, "terlalu-besar", "Data paling besar 256 KB."}
	}
	now := time.Now().UTC().Truncate(time.Microsecond)
	n := store.NewMessage{
		AppID: app, ID: ids.New("psn"), EventType: kind, CreatedAt: now,
		IdempotencyKey: key, DailyLimit: s.cfg.DailyMessages, GuestLimit: guestMessages,
	}
	body, err := json.Marshal(struct {
		Type      string          `json:"type"`
		Timestamp time.Time       `json:"timestamp"`
		Data      json.RawMessage `json:"data"`
	}{kind, now, compact.Bytes()})
	if err != nil {
		return store.Message{}, err
	}
	n.Body = body
	if strings.HasPrefix(kind, "github.") {
		if note, err := chat.Compose(body); err == nil {
			n.Title = strings.ReplaceAll(note.Title, "\x00", "")
		}
	}
	sum := sha256.Sum256(append([]byte(kind+"\x00"), compact.Bytes()...))
	n.RequestHash = sum[:]
	m, err := s.store.Accept(ctx, n)
	switch {
	case errors.Is(err, store.ErrConflict):
		err = problem{http.StatusConflict, "kunci-dipakai", "Idempotency-Key itu sudah dipakai untuk pesan yang isinya berbeda."}
	case errors.Is(err, store.ErrLimit):
		err = problem{http.StatusTooManyRequests, "batas-harian", "Batas pesan harian tim sudah tercapai."}
	}
	return m, err
}

func (s *Server) byKey(r *http.Request) (string, error) {
	token, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
	unauthorized := problem{http.StatusUnauthorized, "kunci-salah", "Sertakan kunci API yang berlaku di header Authorization: Bearer."}
	if !ok {
		return "", unauthorized
	}
	app, err := s.store.AppByKey(r.Context(), strings.TrimSpace(token))
	if errors.Is(err, store.ErrNotFound) {
		return "", unauthorized
	}
	return app, err
}

type messageInput struct {
	Type string          `json:"type"`
	Data json.RawMessage `json:"data"`
}

func (s *Server) ingestMessage(w http.ResponseWriter, r *http.Request) error {
	app, err := s.byKey(r)
	if err != nil {
		return err
	}
	if !s.ingest.allow(app) {
		return errSlow
	}
	var in messageInput
	if err := decode(w, r, &in); err != nil {
		return err
	}
	m, err := s.accept(r.Context(), app, in.Type, in.Data, r.Header.Get("Idempotency-Key"))
	if err != nil {
		return err
	}
	if m.Repeated {
		w.Header().Set("Idempotent-Replayed", "true")
		return reply(w, http.StatusOK, m)
	}
	return reply(w, http.StatusAccepted, m)
}

func (s *Server) readMessage(w http.ResponseWriter, r *http.Request) error {
	app, err := s.byKey(r)
	if err != nil {
		return err
	}
	m, err := s.store.MessageDetail(r.Context(), app, r.PathValue("id"))
	if err != nil {
		return err
	}
	return reply(w, http.StatusOK, m)
}

func (s *Server) appInput(w http.ResponseWriter, r *http.Request) (name, schedule string, err error) {
	var in struct{ Name, Schedule string }
	if err = decode(w, r, &in); err != nil {
		return
	}
	if _, ok := retry.Named(in.Schedule); !ok {
		return "", "", bad("Jadwal harus standar atau cepat.")
	}
	name, err = text(in.Name, "Nama aplikasi", 1, 80)
	return name, in.Schedule, err
}

func (s *Server) createApp(w http.ResponseWriter, r *http.Request) error {
	g, err := s.team(r, auth.Admin)
	if err != nil {
		return err
	}
	name, schedule, err := s.appInput(w, r)
	if err != nil {
		return err
	}
	a, err := s.store.CreateApp(r.Context(), g.TeamID, name, schedule)
	if err != nil {
		return err
	}
	s.audit(r, g, "aplikasi.dibuat", name)
	return reply(w, http.StatusCreated, a)
}

func (s *Server) updateApp(w http.ResponseWriter, r *http.Request) error {
	g, err := s.app(r, auth.Admin)
	if err != nil {
		return err
	}
	name, schedule, err := s.appInput(w, r)
	if err != nil {
		return err
	}
	if err := s.store.UpdateApp(r.Context(), g.App, name, schedule); err != nil {
		return err
	}
	s.audit(r, g, "aplikasi.diubah", name+", jadwal "+schedule)
	return done(w)
}

func (s *Server) deleteApp(w http.ResponseWriter, r *http.Request) error {
	g, err := s.app(r, auth.Admin)
	if err != nil {
		return err
	}
	name, err := s.store.DeleteApp(r.Context(), g.App)
	if err != nil {
		return err
	}
	s.audit(r, g, "aplikasi.dihapus", name)
	return done(w)
}

var windows = map[string]struct {
	size    time.Duration
	buckets int
}{"5m": {5 * time.Minute, 60}, "1j": {time.Hour, 60}, "24j": {24 * time.Hour, 72}, "7h": {7 * 24 * time.Hour, 84}}

func (s *Server) overview(w http.ResponseWriter, r *http.Request) error {
	g, err := s.app(r, auth.Viewer)
	if err != nil {
		return err
	}
	win, ok := windows[r.URL.Query().Get("window")]
	if !ok {
		return bad("Rentang harus 1j, 24j, atau 7h.")
	}
	o, err := s.store.Overview(r.Context(), g.App, win.size, win.buckets)
	if err != nil {
		return err
	}
	return reply(w, http.StatusOK, o)
}

func (s *Server) messages(w http.ResponseWriter, r *http.Request) error {
	g, err := s.app(r, auth.Viewer)
	if err != nil {
		return err
	}
	q := r.URL.Query()
	limit, _ := strconv.Atoi(q.Get("limit"))
	if limit < 1 || limit > 100 {
		limit = 40
	}
	list, err := s.store.Messages(r.Context(), g.App, store.MessageFilter{
		Status: q.Get("status"), Type: q.Get("type"), ID: q.Get("id"), Before: q.Get("before"), Limit: limit,
	})
	if err != nil {
		return err
	}
	return reply(w, http.StatusOK, list)
}

func (s *Server) sendMessage(w http.ResponseWriter, r *http.Request) error {
	g, err := s.app(r, auth.Developer)
	if err != nil {
		return err
	}
	if !s.ingest.allow(g.App) {
		return errSlow
	}
	var in messageInput
	if err := decode(w, r, &in); err != nil {
		return err
	}
	m, err := s.accept(r.Context(), g.App, in.Type, in.Data, "")
	if err != nil {
		return err
	}
	return reply(w, http.StatusAccepted, m)
}

func (s *Server) message(w http.ResponseWriter, r *http.Request) error {
	g, err := s.app(r, auth.Viewer)
	if err != nil {
		return err
	}
	m, err := s.store.MessageDetail(r.Context(), g.App, r.PathValue("id"))
	if err != nil {
		return err
	}
	return reply(w, http.StatusOK, m)
}

func (s *Server) redeliver(w http.ResponseWriter, r *http.Request) error {
	g, err := s.app(r, auth.Developer)
	if err != nil {
		return err
	}
	if !s.ingest.allow(g.App) {
		return errSlow
	}
	if err := s.store.Redeliver(r.Context(), g.App, r.PathValue("id")); errors.Is(err, store.ErrNotFound) {
		return problem{http.StatusConflict, "tidak-bisa", "Kiriman ini sedang dikirim, atau tujuannya mati."}
	} else if err != nil {
		return err
	}
	return done(w)
}

func (s *Server) cancelDelivery(w http.ResponseWriter, r *http.Request) error {
	g, err := s.app(r, auth.Developer)
	if err != nil {
		return err
	}
	if err := s.store.CancelDelivery(r.Context(), g.App, r.PathValue("id")); errors.Is(err, store.ErrNotFound) {
		return problem{http.StatusConflict, "tidak-bisa", "Hanya kiriman yang masih menunggu yang bisa dibatalkan."}
	} else if err != nil {
		return err
	}
	return done(w)
}

func (s *Server) endpoints(w http.ResponseWriter, r *http.Request) error {
	g, err := s.app(r, auth.Viewer)
	if err != nil {
		return err
	}
	list, err := s.store.Endpoints(r.Context(), g.App)
	if err != nil {
		return err
	}
	return reply(w, http.StatusOK, list)
}

func (s *Server) endpoint(w http.ResponseWriter, r *http.Request) error {
	g, err := s.app(r, auth.Viewer)
	if err != nil {
		return err
	}
	e, err := s.store.Endpoint(r.Context(), g.App, r.PathValue("id"))
	if err != nil {
		return err
	}
	return reply(w, http.StatusOK, e)
}

func (s *Server) receiverPrefix() string { return s.cfg.PublicURL.String() + "/uji/" }

type endpointInput struct {
	URL            string   `json:"url"`
	Description    string   `json:"description"`
	EventTypes     []string `json:"event_types"`
	MaxConcurrency int      `json:"max_concurrency"`
	Receiver       string   `json:"receiver"` // mode, instead of a URL
	chatInput
}

var receiverModes = []string{"terima", "tolak", "lambat", "sibuk", "acak"}

func (in endpointInput) check() (store.EndpointInput, error) {
	out := store.EndpointInput{EventTypes: []string{}, MaxConcurrency: in.MaxConcurrency}
	var err error
	if out.Description, err = text(in.Description, "Nama tujuan", 1, 80); err != nil {
		return out, err
	}
	if out.MaxConcurrency < 1 || out.MaxConcurrency > 50 {
		return out, bad("Kiriman bersamaan harus 1 sampai 50.")
	}
	if len(in.EventTypes) > 50 {
		return out, bad("Paling banyak 50 jenis pesan per tujuan.")
	}
	for _, t := range in.EventTypes {
		t = strings.TrimSpace(t)
		if len(t) > 128 || !eventPattern.MatchString(t) {
			return out, bad("Jenis pesan " + strconv.Quote(t) + " tidak valid. Contoh: github.push atau github.issues.*")
		}
		if !slices.Contains(out.EventTypes, t) {
			out.EventTypes = append(out.EventTypes, t)
		}
	}
	return out, nil
}

func (s *Server) checkURL(raw string) (string, error) {
	u, err := netguard.CheckURL(strings.TrimSpace(raw), s.cfg.PublicURL.Scheme == "http" || s.cfg.AllowPrivate)
	if err != nil {
		return "", bad(strings.ToUpper(err.Error()[:1]) + err.Error()[1:] + ".")
	}
	if strings.HasPrefix(u.String(), s.cfg.PublicURL.String()+"/") {
		return "", bad("Alamat itu milik Sampai sendiri. Pilih penerima uji kalau hanya ingin mencoba.")
	}
	return u.String(), nil
}

func (s *Server) createEndpoint(w http.ResponseWriter, r *http.Request) error {
	g, err := s.app(r, auth.Developer)
	if err != nil {
		return err
	}
	var in endpointInput
	if err := decode(w, r, &in); err != nil {
		return err
	}
	out, err := in.check()
	if err != nil {
		return err
	}
	var id string
	switch {
	case chatNames[in.Kind] != "":
		// Guests may do this too: only the holder of the token can send there.
		t, err := in.target()
		if err != nil {
			return err
		}
		place, err := s.connectChat(r, g, t)
		if err != nil {
			return err
		}
		id, err = s.store.CreateChat(r.Context(), g.App, t, place, out)
		if err != nil {
			return endpointLimit(err)
		}
	case in.Kind != "" && in.Kind != "webhook":
		return bad("Jenis tujuan tidak dikenal.")
	case in.Receiver != "":
		if !slices.Contains(receiverModes, in.Receiver) {
			return bad("Perilaku penerima uji tidak dikenal.")
		}
		id, err = s.store.CreateReceiver(r.Context(), g.App, s.receiverPrefix(), in.Receiver, out)
	case g.Guest:
		return errGuest
	default:
		if out.URL, err = s.checkURL(in.URL); err != nil {
			return err
		}
		id, err = s.store.CreateEndpoint(r.Context(), g.App, out)
	}
	if err != nil {
		return endpointLimit(err)
	}
	s.audit(r, g, "tujuan.dibuat", out.Description)
	return reply(w, http.StatusCreated, map[string]string{"id": id})
}

func endpointLimit(err error) error {
	if errors.Is(err, store.ErrLimit) {
		return problem{http.StatusConflict, "batas", "Paling banyak 20 tujuan per aplikasi."}
	}
	return err
}

// updateChat replaces the token or place when new ones are given. Telegram
// needs only the changed part, as the token is never sent to the browser.
func (s *Server) updateChat(r *http.Request, g grant, old store.Endpoint, in chatInput) error {
	if in.DiscordURL == "" && in.TelegramToken == "" && in.TelegramChat == "" {
		return nil
	}
	in.Kind = old.Kind
	if in.Kind == chat.Telegram && (in.TelegramToken == "" || in.TelegramChat == "") {
		now, err := s.store.Chat(r.Context(), g.App, old.ID)
		if err != nil {
			return err
		}
		if in.TelegramToken == "" {
			in.TelegramToken = now.Token
		}
		if in.TelegramChat == "" {
			in.TelegramChat, in.TelegramTopic = now.ID, now.Thread
		}
	}
	t, err := in.target()
	if err != nil {
		return err
	}
	place, err := s.connectChat(r, g, t)
	if err != nil {
		return err
	}
	if err := s.store.SetChat(r.Context(), g.App, old.ID, t, place); err != nil {
		return err
	}
	if old.Status == "jeda" {
		return nil
	}
	return s.store.ActivateEndpoint(r.Context(), g.App, old.ID, t.Name())
}

func (s *Server) updateEndpoint(w http.ResponseWriter, r *http.Request) error {
	g, err := s.app(r, auth.Developer)
	if err != nil {
		return err
	}
	var in endpointInput
	if err := decode(w, r, &in); err != nil {
		return err
	}
	out, err := in.check()
	if err != nil {
		return err
	}
	old, err := s.store.Endpoint(r.Context(), g.App, r.PathValue("id"))
	if err != nil {
		return err
	}
	if old.Kind != "webhook" {
		if err := s.updateChat(r, g, old, in.chatInput); err != nil {
			return err
		}
		if old, err = s.store.Endpoint(r.Context(), g.App, old.ID); err != nil {
			return err
		}
		out.URL, out.MaxConcurrency = old.URL, 1
	} else if in.URL == old.URL || old.Receiver != nil {
		out.URL = old.URL // a receiver's address is fixed
	} else if g.Guest {
		return errGuest
	} else if out.URL, err = s.checkURL(in.URL); err != nil {
		return err
	}
	if err := s.store.UpdateEndpoint(r.Context(), g.App, old.ID, out); err != nil {
		return err
	}
	s.audit(r, g, "tujuan.diubah", out.Description)
	return done(w)
}

func (s *Server) deleteEndpoint(w http.ResponseWriter, r *http.Request) error {
	g, err := s.app(r, auth.Developer)
	if err != nil {
		return err
	}
	e, err := s.store.Endpoint(r.Context(), g.App, r.PathValue("id"))
	if err != nil {
		return err
	}
	if err := s.store.DeleteEndpoint(r.Context(), g.App, e.ID); err != nil {
		return err
	}
	s.audit(r, g, "tujuan.dihapus", e.Description)
	return done(w)
}

// activateEndpoint verifies an address that has not proved its consent yet.
// Resuming a paused endpoint needs no new proof.
func (s *Server) activateEndpoint(w http.ResponseWriter, r *http.Request) error {
	g, err := s.app(r, auth.Developer)
	if err != nil {
		return err
	}
	e, err := s.store.Endpoint(r.Context(), g.App, r.PathValue("id"))
	if err != nil {
		return err
	}
	if e.Kind != "webhook" && e.Status != "jeda" {
		t, err := s.store.Chat(r.Context(), g.App, e.ID)
		if err != nil {
			return err
		}
		if _, err := s.connectChat(r, g, t); err != nil {
			return err
		}
	} else if e.Receiver == nil && e.Status != "jeda" {
		if !s.verify.allow(g.TeamID) {
			return errSlow
		}
		secrets, err := s.store.Secrets(r.Context(), g.App, e.ID)
		if err != nil {
			return err
		}
		if why := s.sender.Verify(r.Context(), e.URL, secrets); why != "" {
			return problem{http.StatusUnprocessableEntity, "verifikasi-" + why, verifyMessages[why]}
		}
	}
	if err := s.store.ActivateEndpoint(r.Context(), g.App, e.ID, e.URL); err != nil {
		return err
	}
	s.audit(r, g, "tujuan.diaktifkan", e.Description)
	return done(w)
}

var verifyMessages = map[string]string{
	"alamat":          "Alamatnya tidak bisa dibaca.",
	"alamat-internal": "Alamat itu mengarah ke jaringan internal, jadi tidak dihubungi.",
	"dns":             "Nama domainnya tidak ditemukan.",
	"batas-waktu":     "Servernya tidak menjawab dalam 15 detik.",
	"tls":             "Sertifikat HTTPS-nya bermasalah.",
	"ditolak":         "Servernya menolak koneksi.",
	"koneksi":         "Koneksinya terputus.",
	"status":          "Servernya menjawab, tapi bukan dengan status 2xx.",
	"tanpa-jawaban":   "Servernya menjawab tanpa header webhook-challenge-response.",
	"jawaban-salah":   "Jawabannya dihitung dengan rahasia yang berbeda. Periksa rahasia yang dipasang di servermu.",
}

func (s *Server) pauseEndpoint(w http.ResponseWriter, r *http.Request) error {
	g, err := s.app(r, auth.Developer)
	if err != nil {
		return err
	}
	if err := s.store.PauseEndpoint(r.Context(), g.App, r.PathValue("id")); err != nil {
		return err
	}
	s.auditEndpoint(r, g, "tujuan.dijeda", "")
	return done(w)
}

func (s *Server) redeliverFailed(w http.ResponseWriter, r *http.Request) error {
	g, err := s.app(r, auth.Developer)
	if err != nil {
		return err
	}
	var in struct{ Since time.Time }
	if err := decode(w, r, &in); err != nil {
		return err
	}
	n, err := s.store.RedeliverFailed(r.Context(), g.App, r.PathValue("id"), in.Since)
	if err != nil {
		return err
	}
	s.auditEndpoint(r, g, "tujuan.kirim-ulang", strconv.FormatInt(n, 10)+" kiriman ke ")
	return reply(w, http.StatusOK, map[string]int64{"count": n})
}

func (s *Server) secret(w http.ResponseWriter, r *http.Request) error {
	g, err := s.app(r, auth.Developer)
	if err != nil {
		return err
	}
	secrets, err := s.store.Secrets(r.Context(), g.App, r.PathValue("id"))
	if err != nil {
		return err
	}
	s.auditEndpoint(r, g, "rahasia.dilihat", "")
	return reply(w, http.StatusOK, map[string]string{"secret": secrets[0].String()})
}

func (s *Server) rotateSecret(w http.ResponseWriter, r *http.Request) error {
	g, err := s.app(r, auth.Developer)
	if err != nil {
		return err
	}
	if err := s.store.RotateSecret(r.Context(), g.App, r.PathValue("id"), secretOverlap); err != nil {
		return err
	}
	s.auditEndpoint(r, g, "rahasia.diganti", "")
	return done(w)
}

func (s *Server) setReceiver(w http.ResponseWriter, r *http.Request) error {
	g, err := s.app(r, auth.Developer)
	if err != nil {
		return err
	}
	var in struct{ Mode string }
	if err := decode(w, r, &in); err != nil {
		return err
	}
	if !slices.Contains(receiverModes, in.Mode) {
		return bad("Perilaku penerima uji tidak dikenal.")
	}
	if err := s.store.SetReceiverMode(r.Context(), g.App, r.PathValue("id"), in.Mode); err != nil {
		return err
	}
	return done(w)
}

func (s *Server) receipts(w http.ResponseWriter, r *http.Request) error {
	g, err := s.app(r, auth.Viewer)
	if err != nil {
		return err
	}
	list, err := s.store.Receipts(r.Context(), g.App, r.PathValue("id"))
	if err != nil {
		return err
	}
	return reply(w, http.StatusOK, list)
}

func (s *Server) keys(w http.ResponseWriter, r *http.Request) error {
	g, err := s.app(r, auth.Viewer)
	if err != nil {
		return err
	}
	list, err := s.store.Keys(r.Context(), g.App)
	if err != nil {
		return err
	}
	return reply(w, http.StatusOK, list)
}

func (s *Server) createKey(w http.ResponseWriter, r *http.Request) error {
	g, err := s.app(r, auth.Admin)
	if err != nil {
		return err
	}
	var in struct{ Name string }
	if err := decode(w, r, &in); err != nil {
		return err
	}
	name, err := text(in.Name, "Nama kunci", 1, 80)
	if err != nil {
		return err
	}
	token, err := s.store.CreateKey(r.Context(), g.App, name)
	if err != nil {
		return err
	}
	s.audit(r, g, "kunci.dibuat", name)
	return reply(w, http.StatusCreated, map[string]string{"token": token})
}

func (s *Server) deleteKey(w http.ResponseWriter, r *http.Request) error {
	g, err := s.app(r, auth.Admin)
	if err != nil {
		return err
	}
	name, err := s.store.DeleteKey(r.Context(), g.App, r.PathValue("id"))
	if err != nil {
		return err
	}
	s.audit(r, g, "kunci.dicabut", name)
	return done(w)
}
