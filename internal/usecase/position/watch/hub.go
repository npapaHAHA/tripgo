package watch

import (
	"context"
	"errors"
	"sync"

	"github.com/google/uuid"

	"github.com/npapaHAHA/tripgo/internal/domain/trip"
	"github.com/npapaHAHA/tripgo/internal/model"
)

var ErrSlowSubscriber = errors.New("position subscriber is too slow")

type (
	Subscription struct {
		Points chan trip.Position
		Done   chan struct{}
		err    error
	}
	Hub struct {
		mu          sync.Mutex
		subscribers map[uuid.UUID]map[*Subscription]struct{}
		size        int
		closed      bool
	}
)

func New(size int) *Hub {
	return &Hub{subscribers: make(map[uuid.UUID]map[*Subscription]struct{}), size: size}
}

func (h *Hub) Subscribe(id uuid.UUID) (*Subscription, func()) {
	h.mu.Lock()
	defer h.mu.Unlock()
	s := &Subscription{Points: make(chan trip.Position, h.size), Done: make(chan struct{})}
	if h.closed {
		close(s.Done)
		return s, func() {}
	}
	if h.subscribers[id] == nil {
		h.subscribers[id] = make(map[*Subscription]struct{})
	}
	h.subscribers[id][s] = struct{}{}
	return s, func() { h.mu.Lock(); defer h.mu.Unlock(); h.remove(id, s, nil) }
}

func (h *Hub) remove(id uuid.UUID, s *Subscription, err error) {
	if _, ok := h.subscribers[id][s]; !ok {
		return
	}
	delete(h.subscribers[id], s)
	if len(h.subscribers[id]) == 0 {
		delete(h.subscribers, id)
	}
	s.err = err
	close(s.Done)
}

func (h *Hub) Publish(value trip.Position) {
	h.mu.Lock()
	defer h.mu.Unlock()
	for s := range h.subscribers[value.TripID] {
		select {
		case s.Points <- value:
		default:
			h.remove(value.TripID, s, ErrSlowSubscriber)
		}
	}
}

func (h *Hub) Finish(id uuid.UUID) {
	h.mu.Lock()
	defer h.mu.Unlock()
	for s := range h.subscribers[id] {
		h.remove(id, s, nil)
	}
}

func (h *Hub) Close() {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.closed = true
	for id, subs := range h.subscribers {
		for s := range subs {
			h.remove(id, s, nil)
		}
	}
}
func (s *Subscription) Err() error { <-s.Done; return s.err }

type (
	creator interface {
		Execute(context.Context, uuid.UUID) (trip.Trip, error)
	}
	positionCreator interface {
		Execute(context.Context, model.CreatePositionInput) (trip.Position, error)
	}
)
