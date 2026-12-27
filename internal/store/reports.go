package store

import (
	"context"
	"encoding/json"
	"time"
)

type MessageRow struct {
	ID        string    `json:"id"`
	EventType string    `json:"type"`
	Title     string    `json:"title"`
	CreatedAt time.Time `json:"created_at"`
	Total     int       `json:"total"`
	Delivered int       `json:"delivered"`
	Waiting   int       `json:"waiting"`
	Failed    int       `json:"failed"`
	Attempts  int       `json:"attempts"`
}

type MessageFilter struct {
	Status string // delivery status, empty for all
	Type   string // exact, or a prefix ending in .*
	ID     string
	Before string
	Limit  int
}

func (s *Store) Messages(ctx context.Context, app string, f MessageFilter) ([]MessageRow, error) {
	return many[MessageRow](ctx, s.Pool, `
		select m.id, m.event_type, m.title, m.created_at, count(d.id) as total,
			count(*) filter (where d.status = 'sampai') as delivered,
			count(*) filter (where d.status in ('menunggu', 'mengirim')) as waiting,
			count(*) filter (where d.status = 'gagal') as failed,
			coalesce(sum(d.attempts), 0)::int as attempts
		from (
			select id, event_type, title, created_at from messages m
			where app_id = $1
			  and ($2 = '' or id < $2)
			  and ($3 = '' or event_type = $3 or ($3 like '%.*' and starts_with(event_type, left($3, -1))))
			  and ($4 = '' or id = $4)
			  and ($5 = '' or exists (select 1 from deliveries d where d.message_id = m.id and d.status = $5))
			order by id desc limit $6
		) m left join deliveries d on d.message_id = m.id
		group by m.id, m.event_type, m.title, m.created_at order by m.id desc`,
		app, f.Before, f.Type, f.ID, f.Status, f.Limit)
}

type AttemptRow struct {
	Number     int       `json:"number"`
	StartedAt  time.Time `json:"started_at"`
	DurationMs int       `json:"duration_ms"`
	StatusCode *int      `json:"status_code"`
	Error      string    `json:"error"`
	Response   string    `json:"response"`
	OK         bool      `json:"ok"`
}

type DeliveryRow struct {
	ID             string       `json:"id"`
	EndpointID     string       `json:"endpoint"`
	Kind           string       `json:"kind"`
	URL            string       `json:"url"`
	EndpointStatus string       `json:"endpoint_status"`
	OpenUntil      *time.Time   `json:"open_until"`
	HoldUntil      *time.Time   `json:"hold_until"`
	Status         string       `json:"status"`
	Attempts       int          `json:"attempts"`
	Step           int          `json:"step"`
	NextAt         time.Time    `json:"next_at"`
	FinishedAt     *time.Time   `json:"finished_at"`
	CreatedAt      time.Time    `json:"created_at"`
	Log            []AttemptRow `json:"log" db:"log"`
}

type MessageDetail struct {
	ID             string          `json:"id"`
	EventType      string          `json:"type"`
	Title          string          `json:"title"`
	CreatedAt      time.Time       `json:"created_at"`
	IdempotencyKey *string         `json:"idempotency_key"`
	Body           json.RawMessage `json:"body"`
	Schedule       string          `json:"schedule"`
	Deliveries     []DeliveryRow   `json:"deliveries" db:"-"`
}

func (s *Store) MessageDetail(ctx context.Context, app, id string) (MessageDetail, error) {
	m, err := one[MessageDetail](ctx, s.Pool, `
		select m.id, m.event_type, m.title, m.created_at, m.idempotency_key, m.body, a.schedule
		from messages m join apps a on a.id = m.app_id where m.app_id = $1 and m.id = $2`, app, id)
	if err != nil {
		return m, err
	}
	m.Deliveries, err = many[DeliveryRow](ctx, s.Pool, `
		select d.id, d.endpoint_id, e.kind, e.url, e.status as endpoint_status,
			case when e.open_until > now() then e.open_until end as open_until,
			case when e.hold_until > now() then e.hold_until end as hold_until,
			d.status, d.attempts, d.step, d.next_at, d.finished_at, d.created_at,
			coalesce((
				select jsonb_agg(jsonb_build_object('number', a.number, 'started_at', a.started_at, 'duration_ms', a.duration_ms,
					'status_code', a.status_code, 'error', a.error, 'response', a.response, 'ok', a.ok) order by a.id)
				from (select * from attempts a where a.delivery_id = d.id order by a.id desc limit 100) a
			), '[]') as log
		from deliveries d join endpoints e on e.id = d.endpoint_id
		where d.message_id = $1 order by d.id`, id)
	return m, err
}

// Bucket counts the attempts of one endpoint in one slice of the window.
// Empty ones are left out.
type Bucket struct {
	Endpoint string `json:"endpoint"`
	Age      int    `json:"age"` // 0 is the slice that ends now
	OK       int    `json:"ok"`
	Failed   int    `json:"failed"`
}

type Overview struct {
	Messages  int      `json:"messages"`
	Delivered int      `json:"delivered"`
	Waiting   int      `json:"waiting"`
	Failed    int      `json:"failed"`
	Attempts  int      `json:"attempts"`
	Succeeded int      `json:"succeeded"`
	P50       *float64 `json:"p50"`
	P95       *float64 `json:"p95"`
	Types     []string `json:"types" db:"-"`
	Buckets   []Bucket `json:"buckets" db:"-"`
	Slices    int      `json:"slices" db:"-"`
	Seconds   float64  `json:"seconds" db:"-"` // length of the window
}

// Overview covers the given window, split into equal buckets.
func (s *Store) Overview(ctx context.Context, app string, window time.Duration, slices int) (Overview, error) {
	secs := window.Seconds()
	o, err := one[Overview](ctx, s.Pool, `
		select
			(select count(*) from messages where app_id = $1 and created_at > w.t) as messages,
			d.delivered, d.waiting, d.failed, a.attempts, a.succeeded, a.p50, a.p95
		from (select now() - make_interval(secs => $2) as t) w
		cross join lateral (
			select count(*) filter (where d.status = 'sampai') as delivered,
				count(*) filter (where d.status in ('menunggu', 'mengirim')) as waiting,
				count(*) filter (where d.status = 'gagal') as failed
			from messages m join deliveries d on d.message_id = m.id where m.app_id = $1 and m.created_at > w.t
		) d
		cross join lateral (
			select count(*) as attempts, count(*) filter (where ok) as succeeded,
				percentile_cont(0.5) within group (order by duration_ms) as p50,
				percentile_cont(0.95) within group (order by duration_ms) as p95
			from attempts where app_id = $1 and started_at > w.t
		) a`, app, secs)
	if err != nil {
		return o, err
	}
	o.Slices, o.Seconds = slices, secs
	o.Buckets, err = many[Bucket](ctx, s.Pool, `
		select endpoint_id as endpoint, least($3::int - 1, floor(extract(epoch from now() - started_at) / ($2::float8 / $3::int)))::int as age,
			count(*) filter (where ok) as ok, count(*) filter (where not ok) as failed
		from attempts where app_id = $1 and started_at > now() - make_interval(secs => $2)
		group by 1, 2 order by 1, 2 desc`, app, secs, slices)
	if err != nil {
		return o, err
	}
	o.Types = []string{}
	rows, err := many[struct{ T string }](ctx, s.Pool, `
		select distinct event_type as t from (select event_type from messages where app_id = $1 order by id desc limit 2000) x order by 1 limit 50`, app)
	for _, r := range rows {
		o.Types = append(o.Types, r.T)
	}
	return o, err
}
