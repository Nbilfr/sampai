package delivery

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/Nbilfr/sampai/internal/chat"
	"github.com/Nbilfr/sampai/internal/retry"
	"github.com/Nbilfr/sampai/internal/store"
)

const (
	discordAPI  = "https://discord.com/api/v10"
	telegramAPI = "https://api.telegram.org"

	maxAnswer = 1 << 20
	// A limit without a time still means to slow down.
	defaultHold = 5 * time.Second
	maxHold     = 24 * time.Hour
)

// Deliver sends a job the way its endpoint wants it.
func (s Sender) Deliver(ctx context.Context, j store.Job) store.Result {
	if j.Chat == nil {
		return s.Send(ctx, j.URL, j.MessageID, j.Body, j.Secrets)
	}
	note, err := chat.Compose(j.Body)
	if err != nil {
		return store.Result{Started: time.Now(), Error: "isi", Verdict: store.Refused}
	}
	r, _ := s.post(ctx, *j.Chat, note)
	return r
}

// answer covers the parts of both services' responses that matter here.
type answer struct {
	// Discord
	Code       int     `json:"code"`
	Message    string  `json:"message"`
	RetryAfter float64 `json:"retry_after"`
	Name       string  `json:"name"`
	// Telegram
	Description string `json:"description"`
	Parameters  struct {
		RetryAfter float64 `json:"retry_after"`
		MigrateTo  int64   `json:"migrate_to_chat_id"`
	} `json:"parameters"`
	Result json.RawMessage `json:"result"`
}

func (s Sender) api(kind string) string {
	switch {
	case kind == chat.Discord && s.DiscordAPI != "":
		return s.DiscordAPI
	case kind == chat.Discord:
		return discordAPI
	case s.TelegramAPI != "":
		return s.TelegramAPI
	}
	return telegramAPI
}

// call makes one API request. The address holds a token, so it must not end
// up in the result: errors are reduced to a word.
func (s Sender) call(ctx context.Context, method, url string, body []byte) (store.Result, answer, http.Header) {
	r := store.Result{Started: time.Now()}
	var a answer
	req, err := http.NewRequestWithContext(ctx, method, url, bytes.NewReader(body))
	if err != nil {
		r.Error = "alamat"
		return r, a, nil
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("User-Agent", userAgent)
	res, err := s.Client.Do(req)
	if err != nil {
		r.Duration, r.Error = time.Since(r.Started), classify(err)
		return r, a, nil
	}
	defer res.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(res.Body, maxAnswer))
	r.Duration, r.StatusCode = time.Since(r.Started), res.StatusCode
	_ = json.Unmarshal(raw, &a) // proxies answer with HTML, and then the status decides
	if !r.OK() {
		text := a.Message + a.Description
		if a.Code != 0 {
			text += " (" + strconv.Itoa(a.Code) + ")"
		}
		r.Response = printable([]byte(text))
	}
	return r, a, res.Header
}

func seconds(v float64) time.Duration {
	return min(time.Duration(max(v, 0)*float64(time.Second)), maxHold)
}

func (s Sender) post(ctx context.Context, t chat.Target, note chat.Note) (store.Result, answer) {
	body, err := t.Payload(note)
	if err != nil {
		return store.Result{Started: time.Now(), Error: "isi", Verdict: store.Refused}, answer{}
	}
	url := s.api(t.Kind)
	if t.Kind == chat.Discord {
		// wait makes Discord answer only after the message is really stored.
		url += "/webhooks/" + t.ID + "/" + t.Token + "?wait=true"
		if t.Thread != "" {
			url += "&thread_id=" + t.Thread
		}
	} else {
		url += "/bot" + t.Token + "/sendMessage"
	}
	r, a, h := s.call(ctx, http.MethodPost, url, body)
	switch {
	case r.StatusCode == 0:
	case r.OK():
		r.Hold = t.Pace()
		if h.Get("X-RateLimit-Remaining") == "0" {
			v, _ := strconv.ParseFloat(h.Get("X-RateLimit-Reset-After"), 64)
			r.Hold = seconds(v)
		}
	case r.StatusCode == http.StatusTooManyRequests:
		r.Verdict = store.Limited
		r.Hold = max(seconds(a.RetryAfter), seconds(a.Parameters.RetryAfter), min(retry.ParseRetryAfter(h.Get("Retry-After"), time.Now()), maxHold))
		if r.Hold == 0 {
			r.Hold = defaultHold
		}
	case denied(t, r.StatusCode, a):
		r.Verdict = store.Denied
	case r.StatusCode == http.StatusBadRequest, r.StatusCode == http.StatusRequestEntityTooLarge:
		r.Verdict = store.Refused
	}
	return r, a
}

// denied reports whether the service will not take anything from this token
// for this place any more. Discord asks not to call a webhook again after a
// 404.
func denied(t chat.Target, status int, a answer) bool {
	switch status {
	case http.StatusUnauthorized, http.StatusForbidden, http.StatusNotFound:
		// Discord's own errors have a code. A block page of its firewall has
		// none and goes away by itself.
		return t.Kind == chat.Telegram || a.Code != 0 || status == http.StatusUnauthorized
	case http.StatusBadRequest:
		d := strings.ToLower(a.Description)
		return t.Kind == chat.Telegram && (a.Parameters.MigrateTo != 0 || strings.Contains(d, "chat not found") ||
			strings.Contains(d, "thread not found") || strings.Contains(d, "topic_closed") || strings.Contains(d, "not enough rights"))
	}
	return false
}

// ChatError says why a channel or chat could not be connected.
type ChatError struct{ Code, Detail string }

func (e ChatError) Error() string { return e.Code }

func chatError(r store.Result) error {
	switch {
	case r.StatusCode == 0:
		return ChatError{r.Error, ""}
	case r.Verdict == store.Limited:
		return ChatError{"batas", ""}
	case r.StatusCode >= 500:
		return ChatError{"status", r.Response}
	}
	return ChatError{"ditolak-layanan", r.Response}
}

// Connect posts a short message, which proves that the token works and shows
// the person where messages will arrive. It returns the name of the place.
func (s Sender) Connect(ctx context.Context, t chat.Target) (string, error) {
	place := ""
	if t.Kind == chat.Discord {
		r, a, _ := s.call(ctx, http.MethodGet, s.api(t.Kind)+"/webhooks/"+t.ID+"/"+t.Token, nil)
		if !r.OK() {
			if r.StatusCode == http.StatusTooManyRequests {
				r.Verdict = store.Limited
			}
			return "", chatError(r)
		}
		place = a.Name
	}
	r, a := s.post(ctx, t, chat.Note{Title: "Sampai tersambung ke sini", Tone: chat.Good, At: time.Now()})
	if !r.OK() {
		return "", chatError(r)
	}
	if t.Kind == chat.Telegram {
		var m struct{ Chat telegramChat }
		_ = json.Unmarshal(a.Result, &m)
		place = m.Chat.name()
	}
	if p := []rune(printable([]byte(place))); len(p) > 100 {
		place = string(p[:100])
	}
	return place, nil
}

type telegramChat struct {
	ID        int64  `json:"id"`
	Type      string `json:"type"`
	Title     string `json:"title"`
	FirstName string `json:"first_name"`
	Username  string `json:"username"`
}

func (c telegramChat) name() string {
	for _, n := range []string{c.Title, c.FirstName, c.Username} {
		if n != "" {
			return n
		}
	}
	return ""
}

type FoundChat struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	Type string `json:"type"` // private, group, supergroup or channel
}

// Found is what a bot token gives access to.
type Found struct {
	Bot   string      `json:"bot"` // username, for the t.me link
	Chats []FoundChat `json:"chats"`
}

// FindChats lists the chats that recently wrote to a bot, because Telegram
// shows chat ids nowhere. It confirms no updates, so none are lost to others.
func (s Sender) FindChats(ctx context.Context, token string) (Found, error) {
	out := Found{Chats: []FoundChat{}}
	base := s.api(chat.Telegram) + "/bot" + token
	r, a, _ := s.call(ctx, http.MethodGet, base+"/getMe", nil)
	if !r.OK() {
		return out, chatError(r)
	}
	var me struct {
		Username string `json:"username"`
	}
	_ = json.Unmarshal(a.Result, &me)
	out.Bot = me.Username
	r, a, _ = s.call(ctx, http.MethodGet, base+"/getUpdates", nil)
	if r.StatusCode == http.StatusConflict {
		return out, ChatError{"bot-dipakai", ""}
	} else if !r.OK() {
		return out, chatError(r)
	}
	type holder struct{ Chat *telegramChat }
	var updates []struct {
		Message      *holder
		ChannelPost  *holder `json:"channel_post"`
		MyChatMember *struct {
			Chat *telegramChat
			New  struct {
				Status string `json:"status"`
			} `json:"new_chat_member"`
		} `json:"my_chat_member"`
	}
	if err := json.Unmarshal(a.Result, &updates); err != nil {
		return out, errors.New("Telegram's list of updates cannot be read")
	}
	gone := map[int64]bool{}
	seen := map[int64]bool{}
	for i := len(updates) - 1; i >= 0; i-- { // newest first
		u := updates[i]
		var c *telegramChat
		switch {
		case u.MyChatMember != nil:
			c = u.MyChatMember.Chat
			if st := u.MyChatMember.New.Status; c != nil && !seen[c.ID] && (st == "left" || st == "kicked") {
				gone[c.ID] = true
			}
		case u.Message != nil:
			c = u.Message.Chat
		case u.ChannelPost != nil:
			c = u.ChannelPost.Chat
		}
		if c == nil || seen[c.ID] || gone[c.ID] {
			continue
		}
		seen[c.ID] = true
		out.Chats = append(out.Chats, FoundChat{strconv.FormatInt(c.ID, 10), c.name(), c.Type})
	}
	return out, nil
}
