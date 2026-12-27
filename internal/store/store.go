// Package store holds every SQL statement of Sampai.
package store

import (
	"context"
	"embed"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"slices"
	"sync"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/Nbilfr/sampai/internal/seal"
)

//go:embed migrations/*.sql
var migrations embed.FS

const (
	// ChannelWork wakes workers, ChannelApp tells dashboards that an app changed.
	ChannelWork = "sampai_kerja"
	ChannelApp  = "sampai_aplikasi"
)

var (
	ErrNotFound = errors.New("not found")
	ErrConflict = errors.New("conflict")
	ErrLimit    = errors.New("limit reached")
)

type Store struct {
	Pool *pgxpool.Pool
	box  *seal.Box

	mu      sync.Mutex
	pending map[string]struct{} // apps to announce, nil when no timer runs
}

// Open connects to PostgreSQL. tracer may be nil.
func Open(ctx context.Context, url string, maxConns int32, box *seal.Box, tracer pgx.QueryTracer) (*Store, error) {
	cfg, err := pgxpool.ParseConfig(url)
	if err != nil {
		return nil, errors.New("DATABASE_URL is not a valid PostgreSQL address")
	}
	if maxConns > 0 {
		cfg.MaxConns = maxConns
	}
	cfg.ConnConfig.Tracer = tracer
	cfg.ConnConfig.RuntimeParams["application_name"] = "sampai"
	cfg.ConnConfig.RuntimeParams["timezone"] = "UTC"
	pool, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		return nil, err
	}
	if err := pool.Ping(ctx); err != nil {
		pool.Close()
		return nil, fmt.Errorf("connect to PostgreSQL: %w", err)
	}
	return &Store{Pool: pool, box: box}, nil
}

func (s *Store) Close() { s.Pool.Close() }

// Migrate applies missing migrations. The advisory lock lets several
// processes start at the same time.
func (s *Store) Migrate(ctx context.Context) error {
	return s.tx(ctx, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `select pg_advisory_xact_lock(727267242)`); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `create table if not exists schema_migrations (name text primary key, applied_at timestamptz not null default now())`); err != nil {
			return err
		}
		names, err := fs.Glob(migrations, "migrations/*.sql")
		if err != nil {
			return err
		}
		for _, name := range names {
			tag, err := tx.Exec(ctx, `insert into schema_migrations (name) values ($1) on conflict do nothing`, name)
			if err != nil {
				return err
			}
			if tag.RowsAffected() == 0 {
				continue
			}
			sql, err := migrations.ReadFile(name)
			if err != nil {
				return err
			}
			if _, err := tx.Exec(ctx, string(sql)); err != nil {
				return fmt.Errorf("%s: %w", name, err)
			}
		}
		return nil
	})
}

func (s *Store) tx(ctx context.Context, fn func(pgx.Tx) error) error {
	return pgx.BeginFunc(ctx, s.Pool, fn)
}

type querier interface {
	Exec(context.Context, string, ...any) (pgconn.CommandTag, error)
	Query(context.Context, string, ...any) (pgx.Rows, error)
	QueryRow(context.Context, string, ...any) pgx.Row
}

func one[T any](ctx context.Context, q querier, sql string, args ...any) (T, error) {
	rows, _ := q.Query(ctx, sql, args...)
	v, err := pgx.CollectExactlyOneRow(rows, pgx.RowToStructByNameLax[T])
	if errors.Is(err, pgx.ErrNoRows) {
		err = ErrNotFound
	}
	return v, err
}

// many never returns a nil slice, so lists are encoded as [] and not null.
func many[T any](ctx context.Context, q querier, sql string, args ...any) ([]T, error) {
	rows, _ := q.Query(ctx, sql, args...)
	v, err := pgx.CollectRows(rows, pgx.RowToStructByNameLax[T])
	if v == nil {
		v = []T{}
	}
	return v, err
}

func scalar[T any](ctx context.Context, q querier, sql string, args ...any) (T, error) {
	var v T
	err := q.QueryRow(ctx, sql, args...).Scan(&v)
	if errors.Is(err, pgx.ErrNoRows) {
		err = ErrNotFound
	}
	return v, err
}

// changed runs a statement that must touch a row.
func changed(ctx context.Context, q querier, sql string, args ...any) error {
	tag, err := q.Exec(ctx, sql, args...)
	if err == nil && tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return err
}

func isUnique(err error) bool {
	var pg *pgconn.PgError
	return errors.As(err, &pg) && pg.Code == "23505"
}

// notifyApp tells open dashboards to refresh. PostgreSQL drops duplicates
// within a transaction and delivers only after commit.
func notifyApp(ctx context.Context, q querier, app string) error {
	_, err := q.Exec(ctx, `select pg_notify($1, $2)`, ChannelApp, app)
	return err
}

// announce does the same for finished deliveries, at most a few times per
// second for all of them together. Commits that carry a NOTIFY wait for each
// other, which would limit how many deliveries can finish.
func (s *Store) announce(app string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.pending == nil {
		s.pending = map[string]struct{}{}
		time.AfterFunc(150*time.Millisecond, func() {
			s.mu.Lock()
			apps := slices.Collect(maps.Keys(s.pending))
			s.pending = nil
			s.mu.Unlock()
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			// A lost announcement only delays a refresh.
			_, _ = s.Pool.Exec(ctx, `select pg_notify($1, a) from unnest($2::text[]) a`, ChannelApp, apps)
		})
	}
	s.pending[app] = struct{}{}
}

func notifyWork(ctx context.Context, q querier) error {
	_, err := q.Exec(ctx, `select pg_notify($1, '')`, ChannelWork)
	return err
}

// Listen calls fn for each notification until ctx ends, reconnecting when the
// connection is lost. fn also gets an empty channel after each (re)connect,
// because notifications sent in between are gone.
func (s *Store) Listen(ctx context.Context, fn func(channel, payload string)) {
	listen := func() error {
		pc, err := s.Pool.Acquire(ctx)
		if err != nil {
			return err
		}
		conn := pc.Hijack() // a listening connection must not return to the pool
		defer conn.Close(context.WithoutCancel(ctx))
		for _, ch := range []string{ChannelWork, ChannelApp} {
			if _, err := conn.Exec(ctx, "listen "+ch); err != nil {
				return err
			}
		}
		fn("", "")
		for {
			n, err := conn.WaitForNotification(ctx)
			if err != nil {
				return err
			}
			fn(n.Channel, n.Payload)
		}
	}
	for ctx.Err() == nil {
		_ = listen()
		select {
		case <-ctx.Done():
		case <-time.After(2 * time.Second):
		}
	}
}

// Clean deletes what has passed its retention.
func (s *Store) Clean(ctx context.Context, keep time.Duration) error {
	for _, q := range []struct {
		sql  string
		args []any
	}{
		{`delete from sessions where expires_at < now()`, nil},
		{`delete from invites where expires_at < now()`, nil},
		{`delete from teams where expires_at < now()`, nil},
		{`delete from users u where email is null and not exists (select 1 from members m where m.user_id = u.id)`, nil},
		{`delete from usage where day < current_date - 7`, nil},
		{`delete from receipts where at < now() - interval '3 days'`, nil},
	} {
		if _, err := s.Pool.Exec(ctx, q.sql, q.args...); err != nil {
			return err
		}
	}
	for {
		tag, err := s.Pool.Exec(ctx, `delete from messages where id in (select id from messages where created_at < now() - make_interval(secs => $1) limit 1000)`, keep.Seconds())
		if err != nil || tag.RowsAffected() < 1000 {
			return err
		}
	}
}
