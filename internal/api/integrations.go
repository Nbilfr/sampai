package api

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/Nbilfr/sampai/internal/auth"
	"github.com/Nbilfr/sampai/internal/chat"
	"github.com/Nbilfr/sampai/internal/delivery"
	"github.com/Nbilfr/sampai/internal/github"
	"github.com/Nbilfr/sampai/internal/store"
)

/* ---------- GitHub ---------- */

const maxGitHubBody = 4 << 20

type sourceView struct {
	store.Source
	URL string `json:"url"`
}

func (s *Server) githubSource(w http.ResponseWriter, r *http.Request) error {
	g, err := s.app(r, auth.Viewer)
	if err != nil {
		return err
	}
	return s.replySource(w, r, g, http.StatusOK)
}

func (s *Server) replySource(w http.ResponseWriter, r *http.Request, g grant, status int) error {
	src, err := s.store.GitHubSource(r.Context(), g.App)
	if errors.Is(err, store.ErrNotFound) {
		return reply(w, http.StatusOK, nil)
	} else if err != nil {
		return err
	}
	return reply(w, status, sourceView{src, s.cfg.PublicURL.String() + "/github/" + src.ID})
}

func (s *Server) createGitHubSource(w http.ResponseWriter, r *http.Request) error {
	g, err := s.app(r, auth.Developer)
	if err != nil {
		return err
	}
	if err := s.store.CreateGitHubSource(r.Context(), g.App); err != nil {
		return err
	}
	s.audit(r, g, "sumber.dibuat", "GitHub")
	return s.replySource(w, r, g, http.StatusCreated)
}

func (s *Server) deleteGitHubSource(w http.ResponseWriter, r *http.Request) error {
	g, err := s.app(r, auth.Developer)
	if err != nil {
		return err
	}
	if err := s.store.DeleteGitHubSource(r.Context(), g.App); err != nil {
		return err
	}
	s.audit(r, g, "sumber.dihapus", "GitHub")
	return done(w)
}

func (s *Server) githubSecret(w http.ResponseWriter, r *http.Request) error {
	g, err := s.app(r, auth.Developer)
	if err != nil {
		return err
	}
	src, err := s.store.GitHubSource(r.Context(), g.App)
	if err != nil {
		return err
	}
	_, secrets, err := s.store.SourceSecrets(r.Context(), src.ID)
	if err != nil {
		return err
	}
	s.audit(r, g, "rahasia.dilihat", "GitHub")
	return reply(w, http.StatusOK, map[string]string{"secret": string(secrets[0])})
}

func (s *Server) rotateGitHubSecret(w http.ResponseWriter, r *http.Request) error {
	g, err := s.app(r, auth.Developer)
	if err != nil {
		return err
	}
	if err := s.store.RotateSourceSecret(r.Context(), g.App, secretOverlap); err != nil {
		return err
	}
	s.audit(r, g, "rahasia.diganti", "GitHub")
	return done(w)
}

// receiveGitHub answers as soon as the event is stored. GitHub waits ten
// seconds and does not repeat what failed.
func (s *Server) receiveGitHub(w http.ResponseWriter, r *http.Request) error {
	id := r.PathValue("source")
	app, secrets, err := s.store.SourceSecrets(r.Context(), id)
	if err != nil {
		return err
	}
	if !s.ingest.allow(app) {
		return errSlow
	}
	raw, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxGitHubBody))
	if err != nil {
		var big *http.MaxBytesError
		if errors.As(err, &big) {
			return problem{http.StatusRequestEntityTooLarge, "terlalu-besar", "Isi event lebih dari 4 MB."}
		}
		return bad("Isi permintaan terputus.")
	}
	if !github.Verify(r.Header, raw, secrets...) {
		if err := s.store.SourceRejected(r.Context(), id); err != nil {
			s.log.Error("source", "error", err)
		}
		return problem{http.StatusUnauthorized, "tanda-tangan", "Tanda tangannya tidak cocok. Samakan Secret di GitHub dengan rahasia di Sampai."}
	}
	d, err := github.Parse(r.Header, raw)
	if err != nil {
		return bad("Bukan kiriman webhook GitHub yang bisa dibaca.")
	}
	var e github.Event
	_ = json.Unmarshal(d.Payload, &e) // an unknown shape is still passed on as it is
	if len(d.Payload) > maxPayload {
		if d.Payload, err = github.Shrink(d.Payload); err != nil {
			return bad("Event ini terlalu besar dan bentuknya tidak dikenal.")
		}
	}
	// A redelivery from GitHub has the id of the original.
	m, err := s.accept(r.Context(), app, d.Type, d.Payload, "github:"+d.ID)
	if err != nil {
		return err
	}
	if err := s.store.SourceReceived(r.Context(), id, d.Type, e.Repo()); err != nil {
		s.log.Error("source", "error", err)
	}
	if m.Repeated {
		return reply(w, http.StatusOK, m)
	}
	return reply(w, http.StatusAccepted, m)
}

/* ---------- Discord and Telegram ---------- */

// chatInput is the part of endpointInput that describes a channel or chat.
type chatInput struct {
	Kind          string `json:"kind"`
	DiscordURL    string `json:"discord_url"`
	TelegramToken string `json:"telegram_token"`
	TelegramChat  string `json:"telegram_chat"`
	TelegramTopic string `json:"telegram_topic"`
}

func (in chatInput) target() (chat.Target, error) {
	var t chat.Target
	var err error
	if in.Kind == chat.Discord {
		t, err = chat.ParseDiscord(in.DiscordURL)
	} else {
		t, err = chat.ParseTelegram(in.TelegramToken, in.TelegramChat, in.TelegramTopic)
	}
	switch {
	case errors.Is(err, chat.ErrDiscordURL):
		return t, bad("Itu bukan alamat webhook Discord. Bentuknya https://discord.com/api/webhooks/… dan disalin dari pengaturan channel.")
	case errors.Is(err, chat.ErrTelegramToken):
		return t, bad("Itu bukan token bot Telegram. Bentuknya angka, titik dua, lalu huruf acak, dan didapat dari @BotFather.")
	case errors.Is(err, chat.ErrTelegramChat):
		return t, bad("Id chat Telegram berupa angka, atau @nama untuk grup dan kanal publik.")
	}
	return t, err
}

var chatNames = map[string]string{chat.Discord: "Discord", chat.Telegram: "Telegram"}

func (s *Server) connectChat(r *http.Request, g grant, t chat.Target) (string, error) {
	if !s.verify.allow(g.TeamID) {
		return "", errSlow
	}
	place, err := s.sender.Connect(r.Context(), t)
	return place, chatProblem(err, chatNames[t.Kind])
}

func chatProblem(err error, name string) error {
	var c delivery.ChatError
	if !errors.As(err, &c) {
		return err
	}
	text, known := map[string]string{
		"batas":       name + " sedang membatasi kiriman. Tunggu sebentar lalu coba lagi.",
		"status":      name + " sedang bermasalah. Coba lagi nanti.",
		"bot-dipakai": "Bot ini sudah memakai webhook di tempat lain, jadi daftar chatnya tidak bisa dibaca. Isi id chat sendiri, atau buat bot baru.",
	}[c.Code]
	if !known {
		text = name + " tidak bisa dihubungi dari server ini. Coba lagi sebentar."
	}
	if c.Code == "ditolak-layanan" {
		text = name + " menolak: " + strings.TrimSpace(c.Detail) + "."
		if c.Detail == "" {
			text = name + " menolak permintaan ini."
		}
	}
	return problem{http.StatusUnprocessableEntity, "layanan-" + c.Code, text}
}

func (s *Server) telegramChats(w http.ResponseWriter, r *http.Request) error {
	g, err := s.app(r, auth.Developer)
	if err != nil {
		return err
	}
	var in struct{ Token string }
	if err := decode(w, r, &in); err != nil {
		return err
	}
	token, err := chat.ParseTelegramToken(in.Token)
	if err != nil {
		return bad("Itu bukan token bot Telegram. Bentuknya angka, titik dua, lalu huruf acak, dan didapat dari @BotFather.")
	}
	if !s.verify.allow(g.TeamID) {
		return errSlow
	}
	found, err := s.sender.FindChats(r.Context(), token)
	if err != nil {
		return chatProblem(err, "Telegram")
	}
	return reply(w, http.StatusOK, found)
}

/* ---------- the log on the front page ---------- */

const (
	frontMessages = 6
	frontLife     = 5 * time.Second
)

type frontLine struct {
	Code string `json:"code"`
	URL  string `json:"url"`
	Text string `json:"text"`
}
type frontMessage struct {
	Type       string          `json:"type"`
	Title      string          `json:"title"`
	URL        string          `json:"url"`
	Lines      []frontLine     `json:"lines"`
	CreatedAt  time.Time       `json:"created_at"`
	Schedule   string          `json:"schedule"`
	Deliveries json.RawMessage `json:"deliveries"`
}

type frontCache struct {
	mu    sync.Mutex
	at    time.Time
	items []frontMessage
}

// front shows real deliveries of the one app that FRONT_APP names. Events of
// private repositories, comments and the names of targets are left out.
func (s *Server) front(w http.ResponseWriter, r *http.Request) error {
	if s.cfg.FrontApp == "" {
		return reply(w, http.StatusOK, []frontMessage{})
	}
	s.frontLog.mu.Lock()
	defer s.frontLog.mu.Unlock()
	if time.Since(s.frontLog.at) > frontLife {
		list, err := s.store.PublicLog(r.Context(), s.cfg.FrontApp, 3*frontMessages)
		if err != nil {
			return err
		}
		items := []frontMessage{}
		for _, m := range list {
			n, err := chat.Compose(m.Body)
			if err != nil || n.Private || len(items) == frontMessages {
				continue
			}
			f := frontMessage{m.EventType, n.Title, n.URL, []frontLine{}, m.CreatedAt, m.Schedule, m.Deliveries}
			for _, l := range n.Lines {
				f.Lines = append(f.Lines, frontLine{l.Code, l.URL, l.Text})
			}
			items = append(items, f)
		}
		s.frontLog.items, s.frontLog.at = items, time.Now()
	}
	return reply(w, http.StatusOK, s.frontLog.items)
}
