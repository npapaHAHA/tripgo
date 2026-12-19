package outbox

import (
	"context"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/npapaHAHA/tripgo/internal/domain/event"
	"github.com/npapaHAHA/tripgo/internal/infra/postgres/transaction"
)

type Repository struct{ pool *pgxpool.Pool }

func New(pool *pgxpool.Pool) *Repository { return &Repository{pool: pool} }
func (r *Repository) Save(ctx context.Context, e event.Outbox) error {
	_, err := transaction.Executor(ctx, r.pool).Exec(ctx,
		"INSERT INTO outbox_events(id,aggregate_type,aggregate_id,event_type,payload,created_at,next_attempt_at,traceparent,tracestate) VALUES($1,'trip',$2,$3,$4,$5,$5,$6,$7)", e.ID, e.TripID, e.EventType, e.Payload, e.CreatedAt, e.TraceParent, e.TraceState)
	return err
}

func (r *Repository) Pending(ctx context.Context, limit int) ([]event.Outbox, error) {
	rows, err := transaction.Executor(ctx, r.pool).Query(ctx,
		`SELECT e.id,e.aggregate_id,e.event_type,e.payload,e.created_at,e.attempts,e.traceparent,e.tracestate
 FROM outbox_events e
 WHERE e.published_at IS NULL AND e.next_attempt_at<=now()
 AND NOT EXISTS (SELECT 1 FROM outbox_events older WHERE older.aggregate_id=e.aggregate_id AND older.published_at IS NULL AND (older.created_at,older.id)<(e.created_at,e.id))
 ORDER BY e.created_at,e.id LIMIT $1 FOR UPDATE OF e SKIP LOCKED`, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	events := make([]event.Outbox, 0)
	for rows.Next() {
		var e event.Outbox
		if err := rows.Scan(&e.ID, &e.TripID, &e.EventType, &e.Payload, &e.CreatedAt, &e.Attempts, &e.TraceParent, &e.TraceState); err != nil {
			return nil, err
		}
		events = append(events, e)
	}
	return events, rows.Err()
}

func (r *Repository) Published(ctx context.Context, id uuid.UUID, at time.Time) error {
	_, err := transaction.Executor(ctx, r.pool).Exec(ctx, "UPDATE outbox_events SET published_at=$2,attempts=attempts+1,last_error=NULL WHERE id=$1", id, at)
	return err
}

func (r *Repository) Failed(ctx context.Context, id uuid.UUID, message string, next time.Time) error {
	_, err := transaction.Executor(ctx, r.pool).Exec(ctx, "UPDATE outbox_events SET attempts=attempts+1,last_error=$2,next_attempt_at=$3 WHERE id=$1", id, message, next)
	return err
}

func (r *Repository) Stats(ctx context.Context) (int64, time.Time, error) {
	var count int64
	var oldest time.Time
	err := r.pool.QueryRow(ctx, "SELECT count(*),COALESCE(min(created_at),now()) FROM outbox_events WHERE published_at IS NULL").Scan(&count, &oldest)
	return count, oldest, err
}
