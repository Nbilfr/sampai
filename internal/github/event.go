package github

import "encoding/json"

// Event holds the payload fields that Sampai shows, for the events it has its
// own wording for.
type Event struct {
	Action     string `json:"action,omitempty"`
	Repository struct {
		Name     string `json:"name"`
		FullName string `json:"full_name"`
		URL      string `json:"html_url"`
		Private  bool   `json:"private"`
	} `json:"repository"`
	Organization *struct {
		Login string `json:"login"`
	} `json:"organization,omitempty"`
	Sender struct {
		Login  string `json:"login"`
		Avatar string `json:"avatar_url"`
		URL    string `json:"html_url"`
	} `json:"sender"`

	// push, create and delete
	Ref     string   `json:"ref,omitempty"`
	RefType string   `json:"ref_type,omitempty"`
	Created bool     `json:"created,omitempty"`
	Deleted bool     `json:"deleted,omitempty"`
	Forced  bool     `json:"forced,omitempty"`
	Compare string   `json:"compare,omitempty"`
	Commits []Commit `json:"commits,omitempty"`
	Total   int      `json:"commits_total,omitempty"` // set by Shrink only

	PullRequest *Item    `json:"pull_request,omitempty"`
	Issue       *Item    `json:"issue,omitempty"`
	Comment     *Remark  `json:"comment,omitempty"`
	Review      *Remark  `json:"review,omitempty"`
	Release     *Release `json:"release,omitempty"`
	WorkflowRun *Run     `json:"workflow_run,omitempty"`
	Forkee      *struct {
		FullName string `json:"full_name"`
		URL      string `json:"html_url"`
	} `json:"forkee,omitempty"`
}

type Commit struct {
	ID      string `json:"id"`
	Message string `json:"message"`
	URL     string `json:"url"`
}
type Item struct {
	Number int    `json:"number"`
	Title  string `json:"title"`
	URL    string `json:"html_url"`
	Merged bool   `json:"merged,omitempty"`
	Draft  bool   `json:"draft,omitempty"`
}
type Remark struct {
	Body  string `json:"body"`
	URL   string `json:"html_url"`
	State string `json:"state,omitempty"`
}
type Release struct {
	Name string `json:"name"`
	Tag  string `json:"tag_name"`
	URL  string `json:"html_url"`
	Body string `json:"body"`
}
type Run struct {
	Name       string `json:"name"`
	Conclusion string `json:"conclusion"`
	Branch     string `json:"head_branch"`
	URL        string `json:"html_url"`
}

// Repo names where the event happened.
func (e Event) Repo() string {
	if e.Repository.FullName == "" && e.Organization != nil {
		return e.Organization.Login
	}
	return e.Repository.FullName
}

const (
	shrunkCommits = 20
	shrunkText    = 2000 // runes
)

// Shrink keeps what Event knows of a payload that is too large to store. A
// push of two thousand commits is still announced instead of being refused.
func Shrink(payload json.RawMessage) (json.RawMessage, error) {
	var e Event
	if err := json.Unmarshal(payload, &e); err != nil {
		return nil, err
	}
	if len(e.Commits) > shrunkCommits {
		e.Total, e.Commits = len(e.Commits), e.Commits[:shrunkCommits]
	}
	for i := range e.Commits {
		cut(&e.Commits[i].Message)
	}
	for _, r := range []*Remark{e.Comment, e.Review} {
		if r != nil {
			cut(&r.Body)
		}
	}
	if e.Release != nil {
		cut(&e.Release.Body)
	}
	return json.Marshal(e)
}

func cut(s *string) {
	if r := []rune(*s); len(r) > shrunkText {
		*s = string(r[:shrunkText])
	}
}
