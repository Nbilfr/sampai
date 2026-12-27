package store

import (
	"context"
	"encoding/json"
	"time"
)

// LogMessage is a message as the public front page may use it. Names and
// addresses of targets are not even read.
type LogMessage struct {
	ID         string
	EventType  string
	Body       []byte
	CreatedAt  time.Time
	Schedule   string
	Deliveries json.RawMessage
}

// PublicLog returns the latest messages of an app that went to a chat.
func (s *Store) PublicLog(ctx context.Context, app string, limit int) ([]LogMessage, error) {
	return many[LogMessage](ctx, s.Pool, `
		select m.id, m.event_type, m.body, m.created_at, a.schedule, x.deliveries
		from messages m join apps a on a.id = m.app_id
		cross join lateral (
			select jsonb_agg(jsonb_build_object('kind', e.kind, 'status', d.status, 'finished_at', d.finished_at,
				'attempts', coalesce((
					select jsonb_agg(jsonb_build_object('at', greatest(0, extract(epoch from t.started_at - m.created_at)), 'ok', t.ok) order by t.id)
					from (select * from attempts t where t.delivery_id = d.id order by t.id desc limit 30) t
				), '[]')) order by e.kind, d.id) as deliveries
			from deliveries d join endpoints e on e.id = d.endpoint_id
			where d.message_id = m.id and e.kind <> 'webhook'
		) x
		where m.app_id = $1 and x.deliveries is not null and starts_with(m.event_type, 'github.')
		order by m.id desc limit $2`, app, limit)
}
