package store

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/Nbilfr/sampai/internal/github"
	"github.com/Nbilfr/sampai/internal/ids"
)

// Source is a place that sends events to an app. GitHub is the only one.
type Source struct {
	ID             string     `json:"id"`
	LastAt         *time.Time `json:"last_at"`
	LastType       string     `json:"last_type"`
	LastRepo       string     `json:"last_repo"`
	RejectedAt     *time.Time `json:"rejected_at"`
	OldSecretUntil *time.Time `json:"old_secret_until"`
}

func (s *Store) GitHubSource(ctx context.Context, app string) (Source, error) {
	return one[Source](ctx, s.Pool, `
		select id, last_at, last_type, last_repo, rejected_at, case when old_secret_until > now() then old_secret_until end as old_secret_until
		from sources where app_id = $1 and kind = 'github'`, app)
}

// CreateGitHubSource does nothing when the app already has one.
func (s *Store) CreateGitHubSource(ctx context.Context, app string) error {
	id := ids.New("smb")
	_, err := s.Pool.Exec(ctx, `insert into sources (id, app_id, kind, secret) values ($1, $2, 'github', $3) on conflict (app_id, kind) do nothing`,
		id, app, s.box.Seal(id, github.NewSecret()))
	return err
}

func (s *Store) DeleteGitHubSource(ctx context.Context, app string) error {
	return changed(ctx, s.Pool, `delete from sources where app_id = $1 and kind = 'github'`, app)
}

// RotateSourceSecret accepts the previous secret for a while longer: GitHub
// does not repeat deliveries that were refused.
func (s *Store) RotateSourceSecret(ctx context.Context, app string, overlap time.Duration) error {
	src, err := s.GitHubSource(ctx, app)
	if err != nil {
		return err
	}
	return changed(ctx, s.Pool, `
		update sources set old_secret = secret, old_secret_until = now() + make_interval(secs => $3), secret = $2 where id = $1`,
		src.ID, s.box.Seal(src.ID, github.NewSecret()), overlap.Seconds())
}

// SourceSecrets returns the app that a source feeds and its valid secrets,
// newest first.
func (s *Store) SourceSecrets(ctx context.Context, id string) (string, [][]byte, error) {
	var app string
	var current, old []byte
	err := s.Pool.QueryRow(ctx, `
		select app_id, secret, case when old_secret_until > now() then old_secret end from sources where id = $1`, id).Scan(&app, &current, &old)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", nil, ErrNotFound
	} else if err != nil {
		return "", nil, err
	}
	opened, err := s.openSecrets(id, current, old)
	out := make([][]byte, len(opened))
	for i, o := range opened {
		out[i] = o
	}
	return app, out, err
}

func (s *Store) SourceReceived(ctx context.Context, id, kind, repo string) error {
	_, err := s.Pool.Exec(ctx, `update sources set last_at = now(), last_type = $2, last_repo = $3, rejected_at = null where id = $1`, id, kind, repo)
	return err
}

// SourceRejected notes a wrong signature, at most once a minute because
// anyone who knows the address can cause it.
func (s *Store) SourceRejected(ctx context.Context, id string) error {
	_, err := s.Pool.Exec(ctx, `
		update sources set rejected_at = now() where id = $1 and (rejected_at is null or rejected_at < now() - interval '1 minute')`, id)
	return err
}
