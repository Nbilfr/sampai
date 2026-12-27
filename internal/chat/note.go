// Package chat turns stored messages into text for Discord and Telegram.
package chat

import (
	"bytes"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/Nbilfr/sampai/internal/github"
)

// Note is a message before it takes the form of one service.
type Note struct {
	Title, URL     string
	Lines          []Line
	Text           string // free text by a person
	Code           string // JSON of a message that has no wording of its own
	Author, Avatar string
	Tone           Tone
	At             time.Time
	Private        bool // from a private repository
}

type Line struct{ Code, URL, Text string }

type Tone int

const (
	Neutral Tone = iota
	Good
	Bad
)

const (
	maxCommits = 8
	maxTitle   = 200 // runes
	maxLine    = 160
	maxText    = 500
	maxCode    = 1500
)

// Compose reads a body as it is stored: type, timestamp and data.
func Compose(body []byte) (Note, error) {
	var m struct {
		Type      string
		Timestamp time.Time
		Data      json.RawMessage
	}
	if err := json.Unmarshal(body, &m); err != nil {
		return Note{}, err
	}
	n, ok := Note{}, false
	if kind, found := strings.CutPrefix(m.Type, "github."); found {
		var e github.Event
		if json.Unmarshal(m.Data, &e) == nil && e.Sender.Login != "" {
			event, _, _ := strings.Cut(kind, ".")
			n, ok = fromGitHub(event, e), true
		}
	}
	if !ok {
		n.Title = m.Type
		var out bytes.Buffer
		if json.Indent(&out, m.Data, "", "  ") == nil {
			n.Code = short(out.String(), maxCode)
		}
	}
	n.Title, n.Text, n.At = short(oneLine(n.Title), maxTitle), short(strings.TrimSpace(n.Text), maxText), m.Timestamp
	for i := range n.Lines {
		n.Lines[i].Text = short(oneLine(n.Lines[i].Text), maxLine)
	}
	for _, u := range []*string{&n.URL, &n.Avatar} { // both services refuse a message with a bad link
		if !linkable(*u) {
			*u = ""
		}
	}
	return n, nil
}

func fromGitHub(event string, e github.Event) Note {
	repo := e.Repository.Name
	if repo == "" {
		repo = e.Repo()
	}
	n := Note{URL: e.Repository.URL, Author: e.Sender.Login, Avatar: e.Sender.Avatar, Private: e.Repository.Private}
	title := func(format string, a ...any) { n.Title = repo + ": " + fmt.Sprintf(format, a...) }
	from := func(url string) {
		if url != "" {
			n.URL = url
		}
	}
	switch {
	case event == "ping":
		title("tersambung ke Sampai")
		n.Tone = Good
	case event == "push":
		push(&n, e, title)
	case event == "pull_request" && e.PullRequest != nil:
		p := e.PullRequest
		from(p.URL)
		what := verb(e.Action)
		if e.Action == "closed" && p.Merged {
			what, n.Tone = "digabung", Good
		} else if e.Action == "opened" && p.Draft {
			what = "dibuka sebagai draf"
		}
		title("PR #%d %s: %s", p.Number, what, p.Title)
	case event == "pull_request_review" && e.PullRequest != nil && e.Review != nil:
		from(e.Review.URL)
		n.Text = e.Review.Body
		what := "ditinjau"
		switch e.Review.State {
		case "approved":
			what, n.Tone = "disetujui", Good
		case "changes_requested":
			what, n.Tone = "diminta diubah", Bad
		}
		title("PR #%d %s: %s", e.PullRequest.Number, what, e.PullRequest.Title)
	case event == "issues" && e.Issue != nil:
		from(e.Issue.URL)
		title("issue #%d %s: %s", e.Issue.Number, verb(e.Action), e.Issue.Title)
	case e.Comment != nil && (e.Issue != nil || e.PullRequest != nil):
		item, kind := e.Issue, "issue"
		if item == nil {
			item, kind = e.PullRequest, "PR"
		}
		from(e.Comment.URL)
		n.Text = e.Comment.Body
		title("komentar di %s #%d: %s", kind, item.Number, item.Title)
		if e.Action != "created" {
			title("komentar %s di %s #%d: %s", verb(e.Action), kind, item.Number, item.Title)
		}
	case event == "release" && e.Release != nil:
		from(e.Release.URL)
		n.Text = e.Release.Body
		name := e.Release.Name
		if name == "" {
			name = e.Release.Tag
		}
		title("rilis %s %s", name, verb(e.Action))
	case event == "workflow_run" && e.WorkflowRun != nil:
		w := e.WorkflowRun
		from(w.URL)
		what := verb(e.Action)
		switch w.Conclusion {
		case "success":
			what, n.Tone = "berhasil", Good
		case "failure", "timed_out", "startup_failure":
			what, n.Tone = "gagal", Bad
		case "cancelled":
			what = "dibatalkan"
		}
		title("%s %s di %s", w.Name, what, w.Branch)
	case event == "create" && e.RefType != "":
		title("%s %s dibuat", e.RefType, e.Ref)
	case event == "delete" && e.RefType != "":
		title("%s %s dihapus", e.RefType, e.Ref)
	case event == "star":
		title("mendapat bintang")
		if e.Action == "deleted" {
			title("bintang dicabut")
		}
	case event == "fork" && e.Forkee != nil:
		from(e.Forkee.URL)
		title("disalin ke %s", e.Forkee.FullName)
	default:
		title("%s", strings.TrimSpace(strings.ReplaceAll(event, "_", " ")+" "+verb(e.Action)))
	}
	return n
}

func push(n *Note, e github.Event, title func(string, ...any)) {
	if linkable(e.Compare) {
		n.URL = e.Compare
	}
	name, tag := strings.CutPrefix(e.Ref, "refs/tags/")
	kind := "tag"
	if !tag {
		name, kind = strings.TrimPrefix(e.Ref, "refs/heads/"), "branch"
	}
	total := max(e.Total, len(e.Commits))
	switch {
	case e.Deleted:
		title("%s %s dihapus", kind, name)
		n.URL = e.Repository.URL
		return
	case tag, total == 0 && e.Created:
		title("%s %s dibuat", kind, name)
		return
	case e.Forced:
		title("riwayat %s ditimpa (force push), %d commit", name, total)
		n.Tone = Bad
	default:
		title("%d commit baru di %s", total, name)
	}
	for _, c := range e.Commits[:min(len(e.Commits), maxCommits)] {
		subject, _, _ := strings.Cut(strings.TrimSpace(c.Message), "\n")
		l := Line{Code: c.ID[:min(len(c.ID), 7)], Text: subject}
		if linkable(c.URL) {
			l.URL = c.URL
		}
		n.Lines = append(n.Lines, l)
	}
	if rest := total - len(n.Lines); rest > 0 {
		n.Lines = append(n.Lines, Line{Text: fmt.Sprintf("dan %d commit lain", rest)})
	}
}

// verb translates the common actions and leaves the others as GitHub names
// them, because GitHub keeps adding new ones.
func verb(action string) string {
	switch action {
	case "opened", "reopened":
		return map[string]string{"opened": "dibuka", "reopened": "dibuka lagi"}[action]
	case "closed":
		return "ditutup"
	case "created":
		return "dibuat"
	case "edited":
		return "diubah"
	case "deleted":
		return "dihapus"
	case "published", "released":
		return "diterbitkan"
	case "completed":
		return "selesai"
	case "synchronize":
		return "diperbarui"
	case "ready_for_review":
		return "siap ditinjau"
	case "assigned":
		return "ditugaskan"
	case "labeled":
		return "diberi label"
	}
	return strings.ReplaceAll(action, "_", " ")
}

func linkable(u string) bool {
	return strings.HasPrefix(u, "https://") && len(u) <= 500 && !strings.ContainsAny(u, " \t\r\n\"<>()")
}

func oneLine(s string) string { return strings.Join(strings.Fields(s), " ") }

func short(s string, limit int) string {
	if r := []rune(s); len(r) > limit {
		return strings.TrimRight(string(r[:limit-1]), " \n") + "…"
	}
	return s
}
