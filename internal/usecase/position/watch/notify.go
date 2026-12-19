package watch

import (
	"context"

	"github.com/google/uuid"

	"github.com/npapaHAHA/tripgo/internal/domain/trip"
	"github.com/npapaHAHA/tripgo/internal/model"
)

type Saving struct {
	next positionCreator
	hub  *Hub
}

func WithPositions(next positionCreator, hub *Hub) *Saving { return &Saving{next: next, hub: hub} }
func (s *Saving) Execute(ctx context.Context, in model.CreatePositionInput) (trip.Position, error) {
	v, err := s.next.Execute(ctx, in)
	if err == nil {
		s.hub.Publish(v)
	}
	return v, err
}

type Finishing struct {
	next creator
	hub  *Hub
}

func WithFinish(next creator, hub *Hub) *Finishing { return &Finishing{next: next, hub: hub} }
func (f *Finishing) Execute(ctx context.Context, id uuid.UUID) (trip.Trip, error) {
	v, err := f.next.Execute(ctx, id)
	if err == nil {
		f.hub.Finish(id)
	}
	return v, err
}
