//go:generate go tool mockgen -source handler.go -destination mocks_test.go -package tripcommands_test
package tripcommands

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	"github.com/google/uuid"

	"github.com/npapaHAHA/tripgo/internal/domain/trip"
	"github.com/npapaHAHA/tripgo/internal/model"
)

type creator interface {
	Execute(context.Context, model.CreateTripInput) (trip.Trip, error)
}
type repository interface {
	CommandProcessed(context.Context, uuid.UUID) (bool, error)
	SaveCommand(context.Context, uuid.UUID, uuid.UUID) error
}
type txManager interface {
	Do(context.Context, func(context.Context) error) error
}
type Handler struct {
	create creator
	repo   repository
	tx     txManager
}

func New(create creator, repo repository, tx txManager) *Handler {
	return &Handler{create: create, repo: repo, tx: tx}
}

type command struct {
	CommandID uuid.UUID    `json:"command_id"`
	UserID    uuid.UUID    `json:"user_id"`
	DriverID  uuid.UUID    `json:"driver_id"`
	Start     *coordinates `json:"start_point"`
	End       *coordinates `json:"end_point"`
	Price     *int64       `json:"price"`
	IssuedAt  time.Time    `json:"issued_at"`
}
type coordinates struct {
	Latitude  *float64 `json:"latitude"`
	Longitude *float64 `json:"longitude"`
}

func (h *Handler) Handle(ctx context.Context, key, value []byte) (string, error) {
	var c command
	if err := json.Unmarshal(value, &c); err != nil {
		return "", fmt.Errorf("invalid JSON: %w", err)
	}
	if c.CommandID == uuid.Nil || c.UserID == uuid.Nil || c.DriverID == uuid.Nil || c.IssuedAt.IsZero() || c.Price == nil || c.Start == nil || c.End == nil || c.Start.Latitude == nil || c.Start.Longitude == nil || c.End.Latitude == nil || c.End.Longitude == nil {
		return "", fmt.Errorf("required command field missing")
	}
	if string(key) != c.DriverID.String() {
		return "", fmt.Errorf("command key must match driver_id")
	}
	input := model.CreateTripInput{UserID: c.UserID, DriverID: c.DriverID, StartPoint: trip.Coordinates{Latitude: *c.Start.Latitude, Longitude: *c.Start.Longitude}, EndPoint: trip.Coordinates{Latitude: *c.End.Latitude, Longitude: *c.End.Longitude}, Price: *c.Price}
	result := "ok"
	err := h.tx.Do(ctx, func(ctx context.Context) error {
		exists, err := h.repo.CommandProcessed(ctx, c.CommandID)
		if err != nil {
			return err
		}
		if exists {
			result = "duplicate"
			return nil
		}
		value, err := h.create.Execute(ctx, input)
		if err != nil {
			return err
		}
		return h.repo.SaveCommand(ctx, c.CommandID, value.ID)
	})
	return result, err
}
