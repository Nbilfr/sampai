package api

import (
	"errors"
	"net/http"
	"net/mail"
	"strconv"
	"strings"
	"time"

	"github.com/Nbilfr/sampai/internal/auth"
	"github.com/Nbilfr/sampai/internal/store"
)

const (
	guestLife     = 24 * time.Hour
	maxGuestTeams = 400
)

func (s *Server) startSession(w http.ResponseWriter, r *http.Request, user string) error {
	token, until, err := s.store.CreateSession(r.Context(), user)
	if err != nil {
		return err
	}
	http.SetCookie(w, &http.Cookie{
		Name: s.cookieName(), Value: token, Path: "/", Expires: until,
		HttpOnly: true, SameSite: http.SameSiteLaxMode, Secure: s.cfg.PublicURL.Scheme == "https",
	})
	return nil
}

func (s *Server) me(w http.ResponseWriter, r *http.Request) error {
	out := map[string]any{"guests": s.cfg.Guests, "sign_up": s.cfg.SignUp, "public_url": s.cfg.PublicURL.String(), "user": nil}
	u, err := s.user(r)
	if err == errLogin {
		return reply(w, http.StatusOK, out)
	} else if err != nil {
		return err
	}
	teams, err := s.store.Teams(r.Context(), u.ID)
	if err != nil {
		return err
	}
	out["user"], out["teams"] = u, teams
	return reply(w, http.StatusOK, out)
}

func (s *Server) register(w http.ResponseWriter, r *http.Request) error {
	if !s.cfg.SignUp {
		return problem{http.StatusForbidden, "tertutup", "Pendaftaran sedang ditutup."}
	}
	if !s.login.allow(clientIP(r, s.cfg.TrustedProxies)) {
		return errSlow
	}
	var in struct{ Name, Email, Password string }
	if err := decode(w, r, &in); err != nil {
		return err
	}
	name, err := text(in.Name, "Nama", 1, 80)
	if err != nil {
		return err
	}
	email := strings.ToLower(strings.TrimSpace(in.Email))
	if a, err := mail.ParseAddress(email); err != nil || a.Address != email || len(email) > 254 || !strings.Contains(email[strings.LastIndex(email, "@"):], ".") {
		return bad("Alamat email tidak valid.")
	}
	if n := len(in.Password); n < 10 || n > 200 {
		return bad("Kata sandi harus 10 sampai 200 karakter.")
	}
	u, err := s.store.CreateUser(r.Context(), email, name, auth.HashPassword(in.Password), "Tim "+name)
	if errors.Is(err, store.ErrConflict) {
		return problem{http.StatusConflict, "sudah-ada", "Email itu sudah terdaftar. Masuk saja."}
	} else if err != nil {
		return err
	}
	if err := s.startSession(w, r, u.ID); err != nil {
		return err
	}
	return reply(w, http.StatusCreated, u)
}

func (s *Server) signIn(w http.ResponseWriter, r *http.Request) error {
	var in struct{ Email, Password string }
	if err := decode(w, r, &in); err != nil {
		return err
	}
	email := strings.ToLower(strings.TrimSpace(in.Email))
	if !s.login.allow(clientIP(r, s.cfg.TrustedProxies)) || !s.account.allow(email) {
		return errSlow
	}
	if len(in.Password) > 200 {
		return problem{http.StatusUnauthorized, "salah", "Email atau kata sandi salah."}
	}
	u, hash, err := s.store.PasswordHash(r.Context(), email)
	if err != nil {
		return err
	}
	if !auth.CheckPassword(hash, in.Password) {
		return problem{http.StatusUnauthorized, "salah", "Email atau kata sandi salah."}
	}
	if err := s.startSession(w, r, u.ID); err != nil {
		return err
	}
	return reply(w, http.StatusOK, u)
}

func (s *Server) signOut(w http.ResponseWriter, r *http.Request) error {
	if c, err := r.Cookie(s.cookieName()); err == nil {
		if err := s.store.DeleteSession(r.Context(), c.Value); err != nil {
			return err
		}
	}
	http.SetCookie(w, &http.Cookie{Name: s.cookieName(), Path: "/", MaxAge: -1, HttpOnly: true, SameSite: http.SameSiteLaxMode, Secure: s.cfg.PublicURL.Scheme == "https"})
	return done(w)
}

// startGuest opens a temporary team with three receivers and a few messages.
// Nothing in it is made up: the messages go through the same queue and over
// HTTP to the receivers.
func (s *Server) startGuest(w http.ResponseWriter, r *http.Request) error {
	if !s.cfg.Guests {
		return problem{http.StatusForbidden, "tertutup", "Mode tamu sedang ditutup."}
	}
	if !s.guest.allow(clientIP(r, s.cfg.TrustedProxies)) {
		return errSlow
	}
	ctx := r.Context()
	u, app, err := s.store.CreateGuest(ctx, guestLife, maxGuestTeams)
	if errors.Is(err, store.ErrLimit) {
		return problem{http.StatusServiceUnavailable, "penuh", "Mode tamu sedang penuh. Coba lagi nanti atau buat akun."}
	} else if err != nil {
		return err
	}
	for _, e := range []struct {
		name, mode string
		types      []string
	}{
		{"Gudang", "terima", []string{"pesanan.*", "stok.*"}},
		{"Pembukuan", "acak", []string{"pembayaran.*"}},
		{"Notifikasi pelanggan", "tolak", []string{}},
	} {
		if _, err := s.store.CreateReceiver(ctx, app, s.receiverPrefix(), e.mode, store.EndpointInput{Description: e.name, EventTypes: e.types, MaxConcurrency: 5}); err != nil {
			return err
		}
	}
	for _, m := range samples {
		if _, err := s.accept(ctx, app, m.kind, []byte(m.data), ""); err != nil {
			return err
		}
	}
	if err := s.startSession(w, r, u.ID); err != nil {
		return err
	}
	return reply(w, http.StatusCreated, map[string]string{"app": app})
}

var samples = []struct{ kind, data string }{
	{"pesanan.dibuat", `{"pesanan":"TK-1042","pelanggan":"Ratna","total":185000}`},
	{"pembayaran.berhasil", `{"pesanan":"TK-1042","metode":"qris","jumlah":185000}`},
	{"pesanan.dibuat", `{"pesanan":"TK-1043","pelanggan":"Bagas","total":72000}`},
	{"stok.menipis", `{"barang":"Kopi Gayo 250 g","sisa":4}`},
	{"pembayaran.berhasil", `{"pesanan":"TK-1043","metode":"transfer","jumlah":72000}`},
	{"pesanan.dikirim", `{"pesanan":"TK-1042","kurir":"JNE"}`},
	{"pembayaran.gagal", `{"pesanan":"TK-1044","metode":"kartu","alasan":"saldo kurang"}`},
	{"pesanan.dibuat", `{"pesanan":"TK-1045","pelanggan":"Wulan","total":240000}`},
}

func (s *Server) createTeam(w http.ResponseWriter, r *http.Request) error {
	u, err := s.user(r)
	if err != nil {
		return err
	}
	if u.Email == nil {
		return errGuest
	}
	var in struct{ Name string }
	if err := decode(w, r, &in); err != nil {
		return err
	}
	name, err := text(in.Name, "Nama tim", 1, 80)
	if err != nil {
		return err
	}
	id, err := s.store.CreateTeam(r.Context(), u.ID, name)
	if err != nil {
		return err
	}
	return reply(w, http.StatusCreated, map[string]string{"id": id})
}

func (s *Server) deleteTeam(w http.ResponseWriter, r *http.Request) error {
	g, err := s.team(r, auth.Owner)
	if err != nil {
		return err
	}
	if err := s.store.DeleteTeam(r.Context(), g.TeamID); err != nil {
		return err
	}
	return done(w)
}

func (s *Server) members(w http.ResponseWriter, r *http.Request) error {
	g, err := s.team(r, auth.Viewer)
	if err != nil {
		return err
	}
	members, err := s.store.Members(r.Context(), g.TeamID)
	if err != nil {
		return err
	}
	invites := []store.Invite{}
	if g.Role.AtLeast(auth.Admin) {
		if invites, err = s.store.Invites(r.Context(), g.TeamID); err != nil {
			return err
		}
	}
	return reply(w, http.StatusOK, map[string]any{"members": members, "invites": invites})
}

// manages reports whether g may change a member who has or gets role. Only
// owners deal with owners, and admins cannot raise anyone above themselves.
func manages(g grant, role auth.Role) bool {
	return g.Role == auth.Owner || (g.Role == auth.Admin && role != auth.Owner)
}

func (s *Server) setRole(w http.ResponseWriter, r *http.Request) error {
	g, err := s.team(r, auth.Admin)
	if err != nil {
		return err
	}
	var in struct{ Role auth.Role }
	if err := decode(w, r, &in); err != nil {
		return err
	}
	if !in.Role.Valid() {
		return bad("Peran itu tidak dikenal.")
	}
	user := r.PathValue("user")
	current, err := s.store.MemberRole(r.Context(), g.TeamID, user)
	if err != nil {
		return err
	}
	if !manages(g, current) || !manages(g, in.Role) {
		return errForbidden
	}
	if err := s.store.SetRole(r.Context(), g.TeamID, user, in.Role); err != nil {
		return lastOwner(err)
	}
	s.audit(r, g, "peran.diubah", user+" menjadi "+string(in.Role))
	return done(w)
}

func (s *Server) removeMember(w http.ResponseWriter, r *http.Request) error {
	g, err := s.team(r, auth.Viewer)
	if err != nil {
		return err
	}
	user := r.PathValue("user")
	current, err := s.store.MemberRole(r.Context(), g.TeamID, user)
	if err != nil {
		return err
	}
	if user != g.User.ID && !manages(g, current) { // anyone may leave
		return errForbidden
	}
	if err := s.store.RemoveMember(r.Context(), g.TeamID, user); err != nil {
		return lastOwner(err)
	}
	s.audit(r, g, "anggota.dikeluarkan", user)
	return done(w)
}

func lastOwner(err error) error {
	if errors.Is(err, store.ErrConflict) {
		return problem{http.StatusConflict, "pemilik-terakhir", "Tim harus punya minimal satu pemilik."}
	}
	return err
}

func (s *Server) createInvite(w http.ResponseWriter, r *http.Request) error {
	g, err := s.team(r, auth.Admin)
	if err != nil {
		return err
	}
	if g.Guest {
		return errGuest
	}
	var in struct{ Role auth.Role }
	if err := decode(w, r, &in); err != nil {
		return err
	}
	if !in.Role.Valid() || in.Role == auth.Owner {
		return bad("Undangan hanya untuk peran pengelola, pengembang, atau pembaca.")
	}
	token, err := s.store.CreateInvite(r.Context(), g.TeamID, g.User.ID, in.Role)
	if err != nil {
		return err
	}
	s.audit(r, g, "undangan.dibuat", string(in.Role))
	return reply(w, http.StatusCreated, map[string]string{"url": s.cfg.PublicURL.String() + "/undangan/" + token})
}

func (s *Server) deleteInvite(w http.ResponseWriter, r *http.Request) error {
	g, err := s.team(r, auth.Admin)
	if err != nil {
		return err
	}
	if err := s.store.DeleteInvite(r.Context(), g.TeamID, r.PathValue("id")); err != nil {
		return err
	}
	s.audit(r, g, "undangan.dicabut", "")
	return done(w)
}

func (s *Server) showInvite(w http.ResponseWriter, r *http.Request) error {
	i, err := s.store.Invite(r.Context(), r.PathValue("token"))
	if err != nil {
		return err
	}
	return reply(w, http.StatusOK, i)
}

func (s *Server) acceptInvite(w http.ResponseWriter, r *http.Request) error {
	u, err := s.user(r)
	if err != nil {
		return err
	}
	if u.Email == nil {
		return problem{http.StatusForbidden, "khusus-akun", "Masuk dengan akun untuk bergabung ke tim."}
	}
	team, err := s.store.AcceptInvite(r.Context(), r.PathValue("token"), u.ID)
	if err != nil {
		return err
	}
	if err := s.store.Audit(r.Context(), team, u.ID, "anggota.bergabung", ""); err != nil {
		return err
	}
	return reply(w, http.StatusOK, map[string]string{"team": team})
}

func (s *Server) auditLog(w http.ResponseWriter, r *http.Request) error {
	g, err := s.team(r, auth.Admin)
	if err != nil {
		return err
	}
	before, _ := strconv.ParseInt(r.URL.Query().Get("before"), 10, 64)
	log, err := s.store.AuditLog(r.Context(), g.TeamID, before)
	if err != nil {
		return err
	}
	return reply(w, http.StatusOK, log)
}
