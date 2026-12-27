package chat

import (
	"encoding/json"
	"fmt"
	"regexp"
	"strings"
	"testing"
)

const (
	repo   = `"repository":{"name":"sampai","full_name":"Nbilfr/sampai","html_url":"https://github.com/Nbilfr/sampai"}`
	sender = `"sender":{"login":"Nbilfr","avatar_url":"https://avatars.githubusercontent.com/u/69070990?v=4"}`
)

func compose(t *testing.T, kind, data string) Note {
	t.Helper()
	n, err := Compose(fmt.Appendf(nil, `{"type":%q,"timestamp":"2026-12-27T06:30:00Z","data":%s}`, kind, data))
	if err != nil {
		t.Fatal(err)
	}
	return n
}

func TestTitles(t *testing.T) {
	pr := `"pull_request":{"number":7,"title":"Ganti antrean","html_url":"https://github.com/Nbilfr/sampai/pull/7"%s}`
	for _, c := range []struct{ kind, data, want string }{
		{"github.push", `"ref":"refs/heads/main","commits":[{"id":"abcdef1234","message":"Satu\n\nisi"},{"id":"1234567890","message":"Dua"}]`, "sampai: 2 commit baru di main"},
		{"github.push", `"ref":"refs/heads/main","forced":true,"commits":[]`, "sampai: riwayat main ditimpa (force push), 0 commit"},
		{"github.push", `"ref":"refs/heads/fitur/a","created":true,"commits":[]`, "sampai: branch fitur/a dibuat"},
		{"github.push", `"ref":"refs/heads/lama","deleted":true`, "sampai: branch lama dihapus"},
		{"github.push", `"ref":"refs/tags/v1.2","created":true,"commits":[]`, "sampai: tag v1.2 dibuat"},
		{"github.pull_request.opened", `"action":"opened",` + fmt.Sprintf(pr, ""), "sampai: PR #7 dibuka: Ganti antrean"},
		{"github.pull_request.closed", `"action":"closed",` + fmt.Sprintf(pr, `,"merged":true`), "sampai: PR #7 digabung: Ganti antrean"},
		{"github.pull_request.closed", `"action":"closed",` + fmt.Sprintf(pr, ""), "sampai: PR #7 ditutup: Ganti antrean"},
		{"github.issue_comment.created", `"action":"created","issue":{"number":3,"title":"Lambat"},"comment":{"body":"Sama"}`, "sampai: komentar di issue #3: Lambat"},
		{"github.workflow_run.completed", `"action":"completed","workflow_run":{"name":"test","conclusion":"failure","head_branch":"main"}`, "sampai: test gagal di main"},
		{"github.release.published", `"action":"published","release":{"tag_name":"v1"}`, "sampai: rilis v1 diterbitkan"},
		{"github.ping", `"zen":"x"`, "sampai: tersambung ke Sampai"},
		{"github.sesuatu_baru.muncul", `"action":"muncul"`, "sampai: sesuatu baru muncul"},
	} {
		if n := compose(t, c.kind, "{"+c.data+","+repo+","+sender+"}"); n.Title != c.want {
			t.Errorf("%s: %q, want %q", c.kind, n.Title, c.want)
		}
	}
	if n := compose(t, "deploy.selesai", `{"versi":"1.2"}`); n.Title != "deploy.selesai" || !strings.Contains(n.Code, `"versi": "1.2"`) {
		t.Errorf("own message: %+v", n)
	}
}

// Whatever people write into commits and issues must stay text.
func TestHostileText(t *testing.T) {
	evil := "@everyone <b>x</b> [klik](https://jahat.example) ```" + strings.Repeat("panjang ", 100)
	commits := make([]string, 30)
	for i := range commits {
		commits[i] = fmt.Sprintf(`{"id":"abcdef1234%d","message":%q,"url":"javascript:alert(1)"}`, i, evil)
	}
	n := compose(t, "github.push", `{"ref":"refs/heads/main","compare":"https://x\"onclick=","commits":[`+strings.Join(commits, ",")+`],`+repo+","+sender+`}`)
	n.Text, n.Code = strings.Repeat("*", maxText), strings.Repeat("```", maxCode/3)

	raw, _ := Target{Kind: Discord}.Payload(n)
	var d struct {
		Embeds          []struct{ Title, Description, URL string }
		AllowedMentions struct{ Parse []string } `json:"allowed_mentions"`
	}
	if err := json.Unmarshal(raw, &d); err != nil {
		t.Fatal(err)
	}
	e := d.Embeds[0]
	if d.AllowedMentions.Parse == nil || len(d.AllowedMentions.Parse) != 0 {
		t.Error("mentions are allowed")
	}
	if len([]rune(e.Description)) > 4096 || len([]rune(e.Title)) > 256 {
		t.Errorf("too long for Discord: %d", len([]rune(e.Description)))
	}
	unescaped := regexp.MustCompile(`\\.`).ReplaceAllString(e.Description, "")
	if strings.Contains(unescaped, "](https://jahat") || strings.Contains(e.Description, "javascript:") {
		t.Error("a link was smuggled into the Discord text")
	}

	raw, _ = Target{Kind: Discord}.Payload(Note{Title: "x", Code: n.Code})
	json.Unmarshal(raw, &d)
	if c := strings.Count(d.Embeds[0].Description, "```"); c != 2 {
		t.Errorf("the code block can be closed from inside: %d fences", c)
	}

	raw, _ = Target{Kind: Telegram, ID: "-100123", Thread: "7"}.Payload(n)
	var g map[string]any
	json.Unmarshal(raw, &g)
	text := g["text"].(string)
	if strings.Contains(text, "<b>x") || strings.Contains(text, "javascript:") || strings.Contains(text, "onclick") {
		t.Error("markup was smuggled into the Telegram text")
	}
	if g["message_thread_id"] != 7.0 || g["chat_id"] != "-100123" {
		t.Errorf("target: %v", g)
	}
}

func TestParseTargets(t *testing.T) {
	token := strings.Repeat("aB3_-", 13)
	good, err := ParseDiscord(" https://discord.com/api/webhooks/123456789012345678/" + token + "?thread_id=99 ")
	if err != nil || good.ID != "123456789012345678" || good.Token != token || good.Thread != "99" || strings.Contains(good.Name(), token) {
		t.Errorf("%+v %v", good, err)
	}
	for _, bad := range []string{
		"", "http://discord.com/api/webhooks/123456789/" + token, "https://discord.com.jahat.id/api/webhooks/123456789/" + token,
		"https://discord.com@127.0.0.1/api/webhooks/123456789/" + token, "https://discord.com/api/webhooks/123456789/" + token + "/../../x", "https://discord.com/api/webhooks/1",
	} {
		if _, err := ParseDiscord(bad); err == nil {
			t.Errorf("accepted %q", bad)
		}
	}
	bot := "123456789:" + strings.Repeat("a", 35)
	for chat, ok := range map[string]bool{"-1001234567890": true, "42": true, "@kanal_ku": true, "": false, "https://t.me/x": false, "1/2": false} {
		if _, err := ParseTelegram(bot, chat, ""); (err == nil) != ok {
			t.Errorf("chat %q: %v", chat, err)
		}
	}
	if _, err := ParseTelegram(bot+"/x", "42", ""); err == nil {
		t.Error("a token with a slash was accepted")
	}
}
