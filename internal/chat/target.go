package chat

import (
	"encoding/json"
	"errors"
	"html"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"
)

const (
	Discord  = "discord"
	Telegram = "telegram"
)

// Target is a channel or chat together with the token that gives access to
// it. It is only stored sealed.
type Target struct {
	Kind   string `json:"kind"`
	ID     string `json:"id"` // Discord: webhook id. Telegram: chat id or @name
	Token  string `json:"token"`
	Thread string `json:"thread,omitempty"`
}

// Name identifies the target without its token.
func (t Target) Name() string {
	name := t.Kind + ":" + t.ID
	if t.Thread != "" {
		name += "/" + t.Thread
	}
	return name
}

var (
	discordPath   = regexp.MustCompile(`^/api(?:/v\d+)?/webhooks/(\d{5,25})/([A-Za-z0-9_-]{20,200})/?$`)
	telegramToken = regexp.MustCompile(`^\d{5,20}:[A-Za-z0-9_-]{30,100}$`)
	telegramChat  = regexp.MustCompile(`^(?:-?\d{1,20}|@[A-Za-z][A-Za-z0-9_]{3,31})$`)
	number        = regexp.MustCompile(`^\d{1,25}$`)

	ErrDiscordURL    = errors.New("bukan alamat webhook Discord")
	ErrTelegramToken = errors.New("bukan token bot Telegram")
	ErrTelegramChat  = errors.New("bukan id chat Telegram")
)

// ParseDiscord takes the address that Discord's Copy Webhook URL button gives.
// Only the id and token are kept, so requests can go nowhere but to Discord.
func ParseDiscord(raw string) (Target, error) {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || u.Scheme != "https" || u.User != nil || u.Port() != "" {
		return Target{}, ErrDiscordURL
	}
	switch strings.ToLower(u.Hostname()) {
	case "discord.com", "discordapp.com", "ptb.discord.com", "canary.discord.com":
	default:
		return Target{}, ErrDiscordURL
	}
	m := discordPath.FindStringSubmatch(u.Path)
	thread := u.Query().Get("thread_id")
	if m == nil || (thread != "" && !number.MatchString(thread)) {
		return Target{}, ErrDiscordURL
	}
	return Target{Kind: Discord, ID: m[1], Token: m[2], Thread: thread}, nil
}

func ParseTelegramToken(raw string) (string, error) {
	if raw = strings.TrimSpace(raw); !telegramToken.MatchString(raw) {
		return "", ErrTelegramToken
	}
	return raw, nil
}

func ParseTelegram(token, chat, topic string) (Target, error) {
	token, err := ParseTelegramToken(token)
	if err != nil {
		return Target{}, err
	}
	chat, topic = strings.TrimSpace(chat), strings.TrimSpace(topic)
	if !telegramChat.MatchString(chat) || (topic != "" && !number.MatchString(topic)) {
		return Target{}, ErrTelegramChat
	}
	return Target{Kind: Telegram, ID: chat, Token: token, Thread: topic}, nil
}

// Pace is the pause that Telegram asks for between messages to one chat: one
// per second in a private chat and 20 per minute in a group. Discord says it
// in its response headers instead.
//
// https://core.telegram.org/bots/faq#my-bot-is-hitting-limits-how-do-i-avoid-this
func (t Target) Pace() time.Duration {
	switch {
	case t.Kind != Telegram:
		return 0
	case strings.HasPrefix(t.ID, "-"), strings.HasPrefix(t.ID, "@"):
		return 3 * time.Second
	}
	return time.Second
}

// Payload is the request body for the target's send call.
func (t Target) Payload(n Note) ([]byte, error) {
	if t.Kind == Discord {
		return json.Marshal(discordMessage(n))
	}
	m := map[string]any{
		"chat_id": t.ID, "text": telegramText(n), "parse_mode": "HTML",
		"link_preview_options": map[string]bool{"is_disabled": true},
	}
	if t.Thread != "" {
		m["message_thread_id"], _ = strconv.ParseInt(t.Thread, 10, 64)
	}
	return json.Marshal(m)
}

var markdown = strings.NewReplacer(`\`, `\\`, `*`, `\*`, `_`, `\_`, `~`, `\~`, "`", "\\`", `|`, `\|`, `[`, `\[`, `]`, `\]`, `<`, `\<`, `>`, `\>`, `@`, `\@`, `#`, `\#`)

func discordMessage(n Note) any {
	type person struct {
		Name string `json:"name"`
		Icon string `json:"icon_url,omitempty"`
	}
	type embed struct {
		Title       string  `json:"title"`
		URL         string  `json:"url,omitempty"`
		Description string  `json:"description,omitempty"`
		Color       int     `json:"color"`
		Timestamp   string  `json:"timestamp,omitempty"`
		Author      *person `json:"author,omitempty"`
	}
	var parts []string
	for _, l := range n.Lines {
		s := markdown.Replace(l.Text)
		if l.Code != "" {
			code := "`" + strings.ReplaceAll(l.Code, "`", "") + "`"
			if l.URL != "" {
				code = "[" + code + "](" + l.URL + ")"
			}
			s = code + " " + s
		}
		parts = append(parts, s)
	}
	if n.Text != "" {
		parts = append(parts, markdown.Replace(n.Text))
	}
	if n.Code != "" {
		// A zero-width space keeps the text from closing its own block.
		parts = append(parts, "```json\n"+strings.ReplaceAll(n.Code, "``", "`\u200b`")+"\n```")
	}
	for len(parts) > 1 && len([]rune(strings.Join(parts, "\n"))) > 4000 { // Discord allows 4096
		parts = parts[:len(parts)-1]
	}
	e := embed{
		Title: short(markdown.Replace(n.Title), 256), URL: n.URL, Description: strings.Join(parts, "\n"),
		Color: map[Tone]int{Neutral: 0x15171c, Good: 0x0a7549, Bad: 0xcc1f32}[n.Tone],
	}
	if !n.At.IsZero() {
		e.Timestamp = n.At.UTC().Format(time.RFC3339)
	}
	if n.Author != "" {
		e.Author = &person{short(n.Author, 200), n.Avatar}
	}
	return map[string]any{
		"embeds": []embed{e},
		// Text written by strangers must not ping @everyone.
		"allowed_mentions": map[string]any{"parse": []string{}},
	}
}

func telegramText(n Note) string {
	link := func(text, url string) string {
		if url == "" {
			return text
		}
		return `<a href="` + html.EscapeString(url) + `">` + text + `</a>`
	}
	parts := []string{"<b>" + link(html.EscapeString(n.Title), n.URL) + "</b>"}
	for _, l := range n.Lines {
		s := html.EscapeString(l.Text)
		if l.Code != "" {
			s = link(html.EscapeString(l.Code), l.URL) + " " + s
		}
		parts = append(parts, s)
	}
	if n.Text != "" {
		parts = append(parts, "<blockquote>"+html.EscapeString(n.Text)+"</blockquote>")
	}
	if n.Code != "" {
		parts = append(parts, "<pre>"+html.EscapeString(n.Code)+"</pre>")
	}
	if n.Author != "" {
		parts = append(parts, "oleh "+html.EscapeString(n.Author))
	}
	return strings.Join(parts, "\n")
}
