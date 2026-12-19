package event

import (
	"time"

	"github.com/google/uuid"
)

type Completed struct {
	EventID    uuid.UUID `json:"event_id"`
	EventType  string    `json:"event_type"`
	TripID     uuid.UUID `json:"trip_id"`
	UserID     uuid.UUID `json:"user_id"`
	DriverID   uuid.UUID `json:"driver_id"`
	Price      int64     `json:"price"`
	StartedAt  time.Time `json:"started_at"`
	FinishedAt time.Time `json:"finished_at"`
	OccurredAt time.Time `json:"occurred_at"`
}
type Outbox struct {
	ID, TripID              uuid.UUID
	EventType               string
	Payload                 []byte
	CreatedAt               time.Time
	Attempts                int
	TraceParent, TraceState string
}
