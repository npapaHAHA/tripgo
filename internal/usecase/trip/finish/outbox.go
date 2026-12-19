package finish

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/google/uuid"
	"go.opentelemetry.io/otel/propagation"

	"github.com/npapaHAHA/tripgo/internal/domain/event"
	"github.com/npapaHAHA/tripgo/internal/domain/trip"
)

func WithOutbox(uc *UseCase, store eventStore, newID func() uuid.UUID) *UseCase {
	uc.outbox = store
	uc.newID = newID
	return uc
}

func (u *UseCase) saveEvent(ctx context.Context, value trip.Trip) error {
	if u.outbox == nil {
		return nil
	}
	id := u.newID()
	at := u.now().UTC()
	if value.FinishedAt == nil {
		return fmt.Errorf("completed trip requires finished_at")
	}
	payload, err := json.Marshal(event.Completed{EventID: id, EventType: "trip.completed", TripID: value.ID, UserID: value.UserID, DriverID: value.DriverID, Price: value.Price, StartedAt: value.StartedAt.UTC(), FinishedAt: value.FinishedAt.UTC(), OccurredAt: at})
	if err != nil {
		return err
	}
	carrier := propagation.MapCarrier{}
	propagation.TraceContext{}.Inject(ctx, carrier)
	return u.outbox.Save(ctx, event.Outbox{ID: id, TripID: value.ID, EventType: "trip.completed", Payload: payload, CreatedAt: at, TraceParent: carrier.Get("traceparent"), TraceState: carrier.Get("tracestate")})
}
