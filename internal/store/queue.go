package store

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/Nbilfr/sampai/internal/chat"
	"github.com/Nbilfr/sampai/internal/ids"
	"github.com/Nbilfr/sampai/internal/retry"
	"github.com/Nbilfr/sampai/internal/webhook"
)

// Job is one delivery leased to a worker.
type Job struct {
	ID         string
	Lease      string
	AppID      string
	EndpointID string
	MessageID  string
	URL        string
	Body       []byte
	Schedule   string
	Attempts   int
	Step       int
	Secrets    []webhook.Secret `db:"-"`
	Chat       *chat.Target     `db:"-"` // nil for a webhook

	Secret     []byte
	OldSecret  []byte
	Credential []byte
}

// Claim leases up to limit due deliveries.
//
// The endpoint row is the unit of scheduling. Locking it first means only one
// worker at a time decides how much that endpoint gets, so max_concurrency and
// the single probe of a half-open breaker hold across all workers. The second
// statement starts after the locks are held and therefore counts what earlier
// holders have committed. Taking endpoints by last_claimed_at and interleaving
// their deliveries keeps one busy endpoint from starving the others.
func (s *Store) Claim(ctx context.Context, limit int, lease time.Duration) ([]Job, error) {
	var jobs []Job
	err := s.tx(ctx, func(tx pgx.Tx) error {
		rows, _ := tx.Query(ctx, `
			select e.id from endpoints e
			where e.status = 'aktif' and (e.open_until is null or e.open_until <= now())
			  and (e.hold_until is null or e.hold_until <= now())
			  and exists (select 1 from deliveries d where d.endpoint_id = e.id and d.status = 'menunggu' and d.next_at <= now())
			order by e.last_claimed_at
			limit $1
			for no key update of e skip locked`, limit)
		endpoints, err := pgx.CollectRows(rows, pgx.RowTo[string])
		if err != nil || len(endpoints) == 0 {
			return err
		}
		jobs, err = many[Job](ctx, tx, `
			with due as (
				select p.id, p.n from endpoints e
				cross join lateral (
					select d.id, row_number() over (order by d.next_at, d.id) as n
					from (
						select id, next_at from deliveries
						where endpoint_id = e.id and status = 'menunggu' and next_at <= now()
						order by next_at, id
						limit greatest(0, case when e.open_until is null then e.max_concurrency else 1 end
							- (select count(*) from deliveries b where b.endpoint_id = e.id and b.status = 'mengirim'))
						for no key update skip locked
					) d
				) p
				where e.id = any($1)
				order by p.n
				limit $2
			), touched as (
				update endpoints set last_claimed_at = clock_timestamp() where id = any($1)
			), taken as (
				update deliveries d
				set status = 'mengirim', lease = gen_random_uuid(), lease_until = now() + make_interval(secs => $3)
				from due where d.id = due.id
				returning d.*
			)
			select d.id, d.lease::text as lease, d.app_id, d.endpoint_id, d.message_id, d.attempts, d.step,
				e.url, m.body, a.schedule, e.secret, e.credential,
				case when e.old_secret_until > now() then e.old_secret end as old_secret
			from taken d
			join endpoints e on e.id = d.endpoint_id
			join messages m on m.id = d.message_id
			join apps a on a.id = d.app_id`, endpoints, limit, lease.Seconds())
		return err
	})
	if err != nil {
		return nil, err
	}
	for i := range jobs {
		if jobs[i].Secrets, err = s.openSecrets(jobs[i].EndpointID, jobs[i].Secret, jobs[i].OldSecret); err != nil {
			return nil, err
		}
		if jobs[i].Credential != nil {
			t, err := s.openTarget(jobs[i].EndpointID, jobs[i].Credential)
			if err != nil {
				return nil, err
			}
			jobs[i].Chat = &t
		}
	}
	return jobs, nil
}

// NextDue returns how long until some delivery can be claimed, at most max.
func (s *Store) NextDue(ctx context.Context, max time.Duration) (time.Duration, error) {
	secs, err := scalar[*float64](ctx, s.Pool, `
		select extract(epoch from min(greatest(d.next_at, e.open_until, e.hold_until)) - now())::float8
		from endpoints e
		cross join lateral (
			select next_at from deliveries where endpoint_id = e.id and status = 'menunggu' order by next_at limit 1
		) d
		where e.status = 'aktif'`)
	if err != nil || secs == nil {
		return max, err
	}
	return min(max, time.Duration(*secs*float64(time.Second))), nil
}

// Result is what happened to one HTTP request.
type Result struct {
	Started    time.Time
	Duration   time.Duration
	StatusCode int    // 0 when there was no response
	Error      string // set when there was no response
	Response   string
	RetryAfter time.Duration

	Hold    time.Duration // send nothing to this endpoint for so long
	Verdict Verdict       // why a failure is not an outage
}

// Verdict sets apart the failures that say nothing about whether the other
// side is up. They leave the breaker alone.
type Verdict int

const (
	Outage  Verdict = iota // try again on schedule
	Limited                // too fast: repeat after Hold, without using up a retry
	Denied                 // the token was withdrawn: wait for a new one
	Refused                // this message will never be accepted
)

func (r Result) OK() bool { return r.StatusCode >= 200 && r.StatusCode < 300 }

func (r Result) insert(ctx context.Context, tx pgx.Tx, j Job, number int) error {
	var code *int
	if r.StatusCode != 0 {
		code = &r.StatusCode
	}
	_, err := tx.Exec(ctx, `
		insert into attempts (delivery_id, app_id, endpoint_id, number, started_at, duration_ms, status_code, error, response, ok)
		values ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10)`,
		j.ID, j.AppID, j.EndpointID, number, r.Started, r.Duration.Milliseconds(), code, r.Error, r.Response, r.OK())
	return err
}

// Complete records the result of a job, schedules the next attempt and moves
// the endpoint's breaker.
//
// The lease works as a fence: when it was lost in the meantime, the result no
// longer decides anything, except that a success still counts because the
// receiver did accept the message.
func (s *Store) Complete(ctx context.Context, j Job, r Result) error {
	sched, ok := retry.Named(j.Schedule)
	if !ok {
		return errors.New("unknown schedule " + j.Schedule)
	}
	if r.OK() {
		if done, err := s.completeHealthy(ctx, j, r); err != nil {
			return err
		} else if done {
			s.announce(j.AppID)
			return nil
		}
	}
	defer s.announce(j.AppID)
	return s.tx(ctx, func(tx pgx.Tx) error {
		// Endpoint before delivery, the same order as Claim.
		var e struct {
			failures, trips int
			openUntil       *time.Time
			failingSince    *time.Time
			now             time.Time
		}
		err := tx.QueryRow(ctx, `select failures, trips, open_until, failing_since, now() from endpoints where id = $1 for no key update`, j.EndpointID).
			Scan(&e.failures, &e.trips, &e.openUntil, &e.failingSince, &e.now)
		if errors.Is(err, pgx.ErrNoRows) {
			return nil // deleted while the request was running
		} else if err != nil {
			return err
		}

		var status string
		var lease *string
		var attempts int
		err = tx.QueryRow(ctx, `select status, lease::text, attempts from deliveries where id = $1 for no key update`, j.ID).Scan(&status, &lease, &attempts)
		if errors.Is(err, pgx.ErrNoRows) {
			return nil
		} else if err != nil {
			return err
		}
		held := status == "mengirim" && lease != nil && *lease == j.Lease
		if err := r.insert(ctx, tx, j, attempts+1); err != nil {
			return err
		}
		if r.Hold > 0 {
			if _, err := tx.Exec(ctx, `update endpoints set hold_until = now() + make_interval(secs => $2) where id = $1`, j.EndpointID, r.Hold.Seconds()); err != nil {
				return err
			}
		}
		if !r.OK() && r.Verdict != Outage {
			return s.settle(ctx, tx, j, r, held)
		}

		switch {
		case r.OK() && (held || status == "menunggu"):
			_, err = tx.Exec(ctx, `
				update deliveries set status = 'sampai', attempts = attempts + 1, lease = null, lease_until = null, finished_at = now()
				where id = $1`, j.ID)
		case held:
			err = s.reschedule(ctx, tx, j, sched, r.RetryAfter)
		default:
			_, err = tx.Exec(ctx, `update deliveries set attempts = attempts + 1 where id = $1`, j.ID)
		}
		if err != nil {
			return err
		}

		if r.OK() {
			_, err = tx.Exec(ctx, `
				update endpoints set failures = 0, trips = 0, open_until = null, failing_since = null
				where id = $1 and (failures > 0 or open_until is not null)`, j.EndpointID)
			return err
		}

		if e.failingSince == nil {
			e.failingSince = &e.now
		}
		e.failures++
		// Requests already on their way when the breaker opened must not open
		// it again, so only a closed breaker or a finished pause can trip.
		waiting := e.openUntil != nil && e.openUntil.After(e.now)
		probe := e.openUntil != nil && !waiting
		if !waiting && (probe || e.failures >= sched.BreakerAfter) {
			e.trips++
			until := e.now.Add(sched.BreakerPause(e.trips))
			e.openUntil = &until
		}
		if _, err := tx.Exec(ctx, `update endpoints set failures = $2, trips = $3, open_until = $4, failing_since = $5 where id = $1`,
			j.EndpointID, e.failures, e.trips, e.openUntil, e.failingSince); err != nil {
			return err
		}
		reason := ""
		if r.StatusCode == 410 {
			reason = "410"
		} else if e.now.Sub(*e.failingSince) >= sched.DisableAfter {
			reason = "gagal-terus"
		}
		if reason != "" {
			if _, err := tx.Exec(ctx, `update endpoints set status = 'mati', status_reason = $2 where id = $1 and status = 'aktif'`, j.EndpointID, reason); err != nil {
				return err
			}
		}
		return nil
	})
}

// settle handles the failures that are not outages.
func (s *Store) settle(ctx context.Context, tx pgx.Tx, j Job, r Result, held bool) error {
	var err error
	switch {
	case !held:
		_, err = tx.Exec(ctx, `update deliveries set attempts = attempts + 1 where id = $1`, j.ID)
	case r.Verdict == Refused:
		_, err = tx.Exec(ctx, `
			update deliveries set status = 'gagal', attempts = attempts + 1, lease = null, lease_until = null, finished_at = now()
			where id = $1`, j.ID)
	default:
		_, err = tx.Exec(ctx, `
			update deliveries set status = 'menunggu', attempts = attempts + 1, lease = null, lease_until = null where id = $1`, j.ID)
	}
	if err != nil || r.Verdict != Denied {
		return err
	}
	// Messages keep queueing for it, unlike for an endpoint that is off. A
	// token that was replaced while the request ran is not to blame.
	_, err = tx.Exec(ctx, `
		update endpoints set status = 'belum', status_reason = 'akses' where id = $1 and status = 'aktif' and credential = $2`, j.EndpointID, j.Credential)
	return err
}

// completeHealthy records a success without locking the endpoint, which would
// make all deliveries to it wait for each other's commit. It declines when the
// lease is gone or the breaker has something to forget. A failure that commits
// at the same moment simply counts as the later of the two.
func (s *Store) completeHealthy(ctx context.Context, j Job, r Result) (bool, error) {
	tag, err := s.Pool.Exec(ctx, `
		with d as (
			update deliveries set status = 'sampai', attempts = attempts + 1, lease = null, lease_until = null, finished_at = now()
			where id = $1 and status = 'mengirim' and lease::text = $2
			  and exists (select 1 from endpoints where id = $3 and failures = 0 and open_until is null)
			returning id, app_id, endpoint_id, attempts
		), held as (
			update endpoints set hold_until = now() + make_interval(secs => $8::float8) where id = $3 and $8::float8 > 0
		)
		insert into attempts (delivery_id, app_id, endpoint_id, number, started_at, duration_ms, status_code, error, response, ok)
		select id, app_id, endpoint_id, attempts, $4, $5, $6, '', $7, true from d`,
		j.ID, j.Lease, j.EndpointID, r.Started, r.Duration.Milliseconds(), r.StatusCode, r.Response, r.Hold.Seconds())
	return tag.RowsAffected() == 1, err
}

func (s *Store) reschedule(ctx context.Context, tx pgx.Tx, j Job, sched retry.Schedule, retryAfter time.Duration) error {
	wait, more := sched.Next(j.Step, retryAfter)
	if !more {
		_, err := tx.Exec(ctx, `
			update deliveries set status = 'gagal', attempts = attempts + 1, lease = null, lease_until = null, finished_at = now()
			where id = $1`, j.ID)
		return err
	}
	_, err := tx.Exec(ctx, `
		update deliveries set status = 'menunggu', attempts = attempts + 1, step = step + 1, lease = null, lease_until = null,
			next_at = now() + make_interval(secs => $2)
		where id = $1`, j.ID, wait.Seconds())
	return err
}

// Reclaim takes back deliveries whose worker disappeared. The receiver may or
// may not have got the request, so it is recorded as an attempt and retried.
func (s *Store) Reclaim(ctx context.Context) (int, error) {
	var n int
	err := s.tx(ctx, func(tx pgx.Tx) error {
		type lost struct {
			Job
			Started time.Time
			Ms      int64
		}
		rows, err := many[lost](ctx, tx, `
			select d.id, d.app_id, d.endpoint_id, d.attempts, d.step, a.schedule,
				now() as started, 0::bigint as ms
			from deliveries d join apps a on a.id = d.app_id
			where d.status = 'mengirim' and d.lease_until < now()
			order by d.id limit 200
			for no key update of d skip locked`)
		if err != nil {
			return err
		}
		n = len(rows)
		for _, l := range rows {
			sched, _ := retry.Named(l.Schedule)
			if err := (Result{Started: l.Started, Error: "pekerja-hilang"}).insert(ctx, tx, l.Job, l.Attempts+1); err != nil {
				return err
			}
			if err := s.reschedule(ctx, tx, l.Job, sched, 0); err != nil {
				return err
			}
			if err := notifyApp(ctx, tx, l.AppID); err != nil {
				return err
			}
		}
		return nil
	})
	return n, err
}

func (s *Store) openSecrets(owner string, sealed ...[]byte) ([]webhook.Secret, error) {
	var out []webhook.Secret
	for _, c := range sealed {
		if c == nil {
			continue
		}
		p, err := s.box.Open(owner, c)
		if err != nil {
			return nil, errors.New("signing secret cannot be decrypted; was MASTER_KEY changed?")
		}
		out = append(out, p)
	}
	return out, nil
}

// Message is what the public API returns.
type Message struct {
	ID        string    `json:"id"`
	EventType string    `json:"type"`
	CreatedAt time.Time `json:"timestamp"`
	Endpoints int       `json:"endpoints"`
	Repeated  bool      `json:"-"`
}

type NewMessage struct {
	AppID          string
	ID             string
	EventType      string
	Title          string
	Body           []byte
	CreatedAt      time.Time
	IdempotencyKey string
	RequestHash    []byte
	DailyLimit     int // per team, 0 means none
	GuestLimit     int // the same for guest teams
}

// Accept stores a message and its deliveries in one transaction, so a message
// that was answered with success can no longer be lost.
func (s *Store) Accept(ctx context.Context, n NewMessage) (Message, error) {
	out := Message{ID: n.ID, EventType: n.EventType, CreatedAt: n.CreatedAt}
	err := s.tx(ctx, func(tx pgx.Tx) error {
		var key *string
		if n.IdempotencyKey != "" {
			key = &n.IdempotencyKey
		}
		// A concurrent request with the same key waits here until the first
		// one commits.
		tag, err := tx.Exec(ctx, `
			insert into messages (id, app_id, event_type, body, idempotency_key, request_hash, created_at, title)
			values ($1, $2, $3, $4, $5, $6, $7, $8) on conflict (app_id, idempotency_key) do nothing`,
			n.ID, n.AppID, n.EventType, n.Body, key, n.RequestHash, n.CreatedAt, n.Title)
		if err != nil {
			return err
		}
		if tag.RowsAffected() == 0 {
			var hash []byte
			err := tx.QueryRow(ctx, `
				select m.id, m.event_type, m.created_at, m.request_hash, (select count(*) from deliveries d where d.message_id = m.id)
				from messages m where m.app_id = $1 and m.idempotency_key = $2`, n.AppID, key).
				Scan(&out.ID, &out.EventType, &out.CreatedAt, &hash, &out.Endpoints)
			if err != nil {
				return err
			}
			if string(hash) != string(n.RequestHash) {
				return ErrConflict
			}
			out.Repeated = true
			return nil
		}
		if n.DailyLimit > 0 || n.GuestLimit > 0 {
			over, err := scalar[bool](ctx, tx, `
				with t as (
					select t.id, case when t.expires_at is null then $2::int else $3::int end as allowed
					from apps a join teams t on t.id = a.team_id where a.id = $1
				), u as (
					insert into usage (team_id, day, messages) select id, current_date, 1 from t where allowed > 0
					on conflict (team_id, day) do update set messages = usage.messages + 1
					returning messages
				)
				select coalesce((select messages from u) > allowed, false) from t`, n.AppID, n.DailyLimit, n.GuestLimit)
			if err != nil {
				return err
			}
			if over {
				return ErrLimit
			}
		}
		// "github.issues.*" matches every type below github.issues.
		rows, _ := tx.Query(ctx, `
			select id from endpoints
			where app_id = $1 and status <> 'mati' and (event_types = '{}' or exists (
				select 1 from unnest(event_types) t
				where t = $2 or (t like '%.*' and starts_with($2, left(t, -1)))))`, n.AppID, n.EventType)
		targets, err := pgx.CollectRows(rows, pgx.RowTo[string])
		if err != nil {
			return err
		}
		out.Endpoints = len(targets)
		for _, t := range targets {
			if _, err := tx.Exec(ctx, `insert into deliveries (id, app_id, message_id, endpoint_id) values ($1, $2, $3, $4)`,
				ids.New("krm"), n.AppID, n.ID, t); err != nil {
				return err
			}
		}
		if err := notifyWork(ctx, tx); err != nil {
			return err
		}
		return notifyApp(ctx, tx, n.AppID)
	})
	return out, err
}

// Redeliver starts a new round for finished or waiting deliveries. The
// webhook-id stays the same, so receivers can still recognise repeats.
func (s *Store) Redeliver(ctx context.Context, app, delivery string) error {
	return s.tx(ctx, func(tx pgx.Tx) error {
		if err := changed(ctx, tx, `
			update deliveries d set status = 'menunggu', step = 0, next_at = now(), finished_at = null
			from endpoints e
			where d.id = $1 and d.app_id = $2 and d.status <> 'mengirim' and e.id = d.endpoint_id and e.status <> 'mati'`, delivery, app); err != nil {
			return err
		}
		if err := notifyWork(ctx, tx); err != nil {
			return err
		}
		return notifyApp(ctx, tx, app)
	})
}

// RedeliverFailed does the same for every failed delivery of an endpoint
// since a point in time. They are spread out so the receiver is not flooded.
func (s *Store) RedeliverFailed(ctx context.Context, app, endpoint string, since time.Time) (int64, error) {
	var n int64
	err := s.tx(ctx, func(tx pgx.Tx) error {
		tag, err := tx.Exec(ctx, `
			update deliveries d
			set status = 'menunggu', step = 0, finished_at = null, next_at = now() + make_interval(secs => x.n / 20.0)
			from (
				select d.id, row_number() over (order by d.id) - 1 as n from deliveries d
				join endpoints e on e.id = d.endpoint_id and e.status <> 'mati'
				where d.app_id = $1 and d.endpoint_id = $2 and d.status = 'gagal' and d.created_at >= $3
				limit 10000
			) x where d.id = x.id and d.status = 'gagal'`, app, endpoint, since)
		if err != nil {
			return err
		}
		n = tag.RowsAffected()
		if err := notifyWork(ctx, tx); err != nil {
			return err
		}
		return notifyApp(ctx, tx, app)
	})
	return n, err
}

func (s *Store) CancelDelivery(ctx context.Context, app, delivery string) error {
	if err := changed(ctx, s.Pool, `
		update deliveries set status = 'batal', finished_at = now()
		where id = $1 and app_id = $2 and status = 'menunggu'`, delivery, app); err != nil {
		return err
	}
	return notifyApp(ctx, s.Pool, app)
}
