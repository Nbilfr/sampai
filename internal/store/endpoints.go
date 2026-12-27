package store

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/Nbilfr/sampai/internal/chat"
	"github.com/Nbilfr/sampai/internal/ids"
	"github.com/Nbilfr/sampai/internal/webhook"
)

type Endpoint struct {
	ID             string     `json:"id"`
	Kind           string     `json:"kind"`
	Place          string     `json:"place"` // name of the channel or chat
	URL            string     `json:"url"`
	Description    string     `json:"description"`
	EventTypes     []string   `json:"event_types"`
	Status         string     `json:"status"`
	StatusReason   string     `json:"status_reason"`
	MaxConcurrency int        `json:"max_concurrency"`
	Failures       int        `json:"failures"`
	OpenUntil      *time.Time `json:"open_until"`
	HoldUntil      *time.Time `json:"hold_until"` // rate limit
	FailingSince   *time.Time `json:"failing_since"`
	OldSecretUntil *time.Time `json:"old_secret_until"`
	CreatedAt      time.Time  `json:"created_at"`

	Receiver *string `json:"receiver"` // mode of the built-in receiver, if any
	Token    *string `json:"receiver_token"`

	Waiting   int      `json:"waiting"`
	Failed    int      `json:"failed"`
	Attempts  int      `json:"attempts"` // last 24 hours
	Succeeded int      `json:"succeeded"`
	P95       *float64 `json:"p95"`
}

const endpointColumns = `
	select e.id, e.kind, e.place, e.url, e.description, e.event_types, e.status, e.status_reason, e.max_concurrency, e.failures,
		case when e.open_until > now() then e.open_until end as open_until, e.failing_since,
		case when e.hold_until > now() then e.hold_until end as hold_until,
		case when e.old_secret_until > now() then e.old_secret_until end as old_secret_until, e.created_at,
		r.mode as receiver, r.token,
		(select count(*) from deliveries d where d.endpoint_id = e.id and d.status = 'menunggu') as waiting,
		(select count(*) from deliveries d where d.endpoint_id = e.id and d.status = 'gagal') as failed,
		x.attempts, x.succeeded, x.p95
	from endpoints e
	left join receivers r on r.endpoint_id = e.id
	cross join lateral (
		select count(*) as attempts, count(*) filter (where ok) as succeeded,
			percentile_cont(0.95) within group (order by duration_ms) as p95
		from attempts a where a.endpoint_id = e.id and a.started_at > now() - interval '24 hours'
	) x
	where e.app_id = $1`

func (s *Store) Endpoints(ctx context.Context, app string) ([]Endpoint, error) {
	return many[Endpoint](ctx, s.Pool, endpointColumns+` order by e.id`, app)
}

func (s *Store) Endpoint(ctx context.Context, app, id string) (Endpoint, error) {
	return one[Endpoint](ctx, s.Pool, endpointColumns+` and e.id = $2`, app, id)
}

type EndpointInput struct {
	URL            string
	Description    string
	EventTypes     []string
	MaxConcurrency int
}

const maxEndpoints = 20

func (s *Store) CreateEndpoint(ctx context.Context, app string, in EndpointInput) (string, error) {
	id := ids.New("tuj")
	return id, s.createEndpoint(ctx, s.Pool, app, id, "belum", in)
}

func (s *Store) createEndpoint(ctx context.Context, q querier, app, id, status string, in EndpointInput) error {
	err := changed(ctx, q, `
		insert into endpoints (id, app_id, url, description, event_types, max_concurrency, secret, status)
		select $1, $2, $3, $4, $5, $6, $7, $8 where (select count(*) from endpoints where app_id = $2) < $9`,
		id, app, in.URL, in.Description, in.EventTypes, in.MaxConcurrency, s.box.Seal(id, webhook.NewSecret()), status, maxEndpoints)
	if err == ErrNotFound {
		err = ErrLimit
	}
	return err
}

// CreateReceiver makes an endpoint that points at the built-in receiver. It
// needs no verification because this service answers for it.
func (s *Store) CreateReceiver(ctx context.Context, app, urlPrefix, mode string, in EndpointInput) (string, error) {
	id, token := ids.New("tuj"), ids.Token("uji")[:30]
	in.URL = urlPrefix + token
	err := s.tx(ctx, func(tx pgx.Tx) error {
		if err := s.createEndpoint(ctx, tx, app, id, "aktif", in); err != nil {
			return err
		}
		_, err := tx.Exec(ctx, `insert into receivers (token, app_id, endpoint_id, mode) values ($1, $2, $3, $4)`, token, app, id, mode)
		return err
	})
	return id, err
}

func (s *Store) SetReceiverMode(ctx context.Context, app, endpoint, mode string) error {
	if err := changed(ctx, s.Pool, `update receivers set mode = $3 where app_id = $1 and endpoint_id = $2`, app, endpoint, mode); err != nil {
		return err
	}
	return notifyApp(ctx, s.Pool, app)
}

// CreateChat adds a channel or chat that has already accepted a message.
func (s *Store) CreateChat(ctx context.Context, app string, t chat.Target, place string, in EndpointInput) (string, error) {
	id := ids.New("tuj")
	sealed, err := s.sealTarget(id, t)
	if err != nil {
		return "", err
	}
	err = changed(ctx, s.Pool, `
		insert into endpoints (id, app_id, url, description, event_types, max_concurrency, secret, status, kind, credential, place)
		select $1, $2, $3, $4, $5, 1, $6, 'aktif', $7, $8, $9 where (select count(*) from endpoints where app_id = $2) < $10`,
		id, app, t.Name(), in.Description, in.EventTypes, s.box.Seal(id, webhook.NewSecret()), t.Kind, sealed, place, maxEndpoints)
	if err == ErrNotFound {
		err = ErrLimit
	}
	return id, err
}

// SetChat replaces where a chat endpoint sends to and with which token. What
// was waiting goes to the new place.
func (s *Store) SetChat(ctx context.Context, app, id string, t chat.Target, place string) error {
	sealed, err := s.sealTarget(id, t)
	if err != nil {
		return err
	}
	return changed(ctx, s.Pool, `
		update endpoints set url = $4, credential = $5, place = $6, hold_until = null where app_id = $1 and id = $2 and kind = $3`,
		app, id, t.Kind, t.Name(), sealed, place)
}

func (s *Store) Chat(ctx context.Context, app, id string) (chat.Target, error) {
	sealed, err := scalar[[]byte](ctx, s.Pool, `select credential from endpoints where app_id = $1 and id = $2 and kind <> 'webhook'`, app, id)
	if err != nil {
		return chat.Target{}, err
	}
	return s.openTarget(id, sealed)
}

func (s *Store) sealTarget(id string, t chat.Target) ([]byte, error) {
	b, err := json.Marshal(t)
	return s.box.Seal(id+":tujuan", b), err
}

func (s *Store) openTarget(id string, sealed []byte) (t chat.Target, err error) {
	b, err := s.box.Open(id+":tujuan", sealed)
	if err != nil {
		return t, errors.New("chat token cannot be decrypted; was MASTER_KEY changed?")
	}
	return t, json.Unmarshal(b, &t)
}

// UpdateEndpoint pauses deliveries when the URL changes, because the new one
// may belong to somebody else.
func (s *Store) UpdateEndpoint(ctx context.Context, app, id string, in EndpointInput) error {
	if err := changed(ctx, s.Pool, `
		update endpoints set description = $4, event_types = $5, max_concurrency = $6,
			status = case when url = $3 then status else 'belum' end,
			status_reason = case when url = $3 then status_reason else '' end,
			failures = case when url = $3 then failures else 0 end,
			trips = case when url = $3 then trips else 0 end,
			open_until = case when url = $3 then open_until end,
			failing_since = case when url = $3 then failing_since end,
			url = $3
		where app_id = $1 and id = $2`, app, id, in.URL, in.Description, in.EventTypes, in.MaxConcurrency); err != nil {
		return err
	}
	return notifyApp(ctx, s.Pool, app)
}

func (s *Store) DeleteEndpoint(ctx context.Context, app, id string) error {
	return changed(ctx, s.Pool, `delete from endpoints where app_id = $1 and id = $2`, app, id)
}

func (s *Store) PauseEndpoint(ctx context.Context, app, id string) error {
	return changed(ctx, s.Pool, `update endpoints set status = 'jeda', status_reason = '' where app_id = $1 and id = $2 and status = 'aktif'`, app, id)
}

// ActivateEndpoint closes the breaker and wakes the workers. url guards
// against activating an address that was changed while it was being verified.
func (s *Store) ActivateEndpoint(ctx context.Context, app, id, url string) error {
	return s.tx(ctx, func(tx pgx.Tx) error {
		if err := changed(ctx, tx, `
			update endpoints set status = 'aktif', status_reason = '', failures = 0, trips = 0, open_until = null, failing_since = null, hold_until = null
			where app_id = $1 and id = $2 and url = $3`, app, id, url); err != nil {
			return err
		}
		if err := notifyWork(ctx, tx); err != nil {
			return err
		}
		return notifyApp(ctx, tx, app)
	})
}

// Secrets returns the active signing secrets, newest first.
func (s *Store) Secrets(ctx context.Context, app, id string) ([]webhook.Secret, error) {
	var current, old []byte
	err := s.Pool.QueryRow(ctx, `
		select secret, case when old_secret_until > now() then old_secret end from endpoints where app_id = $1 and id = $2`, app, id).Scan(&current, &old)
	if err == pgx.ErrNoRows {
		return nil, ErrNotFound
	} else if err != nil {
		return nil, err
	}
	return s.openSecrets(id, current, old)
}

// RotateSecret keeps signing with the previous secret as well for a while.
func (s *Store) RotateSecret(ctx context.Context, app, id string, overlap time.Duration) error {
	return changed(ctx, s.Pool, `
		update endpoints set old_secret = secret, old_secret_until = now() + make_interval(secs => $4), secret = $3
		where app_id = $1 and id = $2`, app, id, s.box.Seal(id, webhook.NewSecret()), overlap.Seconds())
}

type Receiver struct {
	Token   string
	AppID   string
	Mode    string
	Secrets []webhook.Secret `db:"-"`

	EndpointID string
	Secret     []byte
}

func (s *Store) Receiver(ctx context.Context, token string) (Receiver, error) {
	r, err := one[Receiver](ctx, s.Pool, `
		select r.token, r.app_id, r.mode, r.endpoint_id, e.secret from receivers r join endpoints e on e.id = r.endpoint_id where r.token = $1`, token)
	if err == nil {
		r.Secrets, err = s.openSecrets(r.EndpointID, r.Secret)
	}
	return r, err
}

type Receipt struct {
	ID          int64     `json:"id"`
	WebhookID   string    `json:"webhook_id"`
	EventType   string    `json:"event_type"`
	SignatureOK bool      `json:"signature_ok"`
	Repeat      bool      `json:"repeat"`
	Responded   int       `json:"responded"`
	At          time.Time `json:"at"`
}

// AddReceipt marks a message as a repeat when it was accepted before, which
// is what an idempotent receiver would do.
func (s *Store) AddReceipt(ctx context.Context, token string, r Receipt) error {
	_, err := s.Pool.Exec(ctx, `
		insert into receipts (token, webhook_id, event_type, signature_ok, responded, repeat)
		values ($1, $2, $3, $4, $5, exists (select 1 from receipts where token = $1 and webhook_id = $2 and responded < 300))`,
		token, r.WebhookID, r.EventType, r.SignatureOK, r.Responded)
	return err
}

func (s *Store) Receipts(ctx context.Context, app, endpoint string) ([]Receipt, error) {
	return many[Receipt](ctx, s.Pool, `
		select c.id, c.webhook_id, c.event_type, c.signature_ok, c.repeat, c.responded, c.at
		from receipts c join receivers r on r.token = c.token
		where r.app_id = $1 and r.endpoint_id = $2 order by c.id desc limit 30`, app, endpoint)
}
