package tripgrpc

import (
	"context"
	"errors"
	"time"

	"github.com/google/uuid"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/npapaHAHA/tripgo/internal/domain/trip"
	pb "github.com/npapaHAHA/tripgo/internal/generated/trip/v1"
)

func Error(err error) error {
	if err == nil {
		return nil
	}
	var validation *trip.ValidationError
	switch {
	case errors.As(err, &validation):
		return status.Error(codes.InvalidArgument, validation.Error())
	case errors.Is(err, trip.ErrTripNotFound):
		return status.Error(codes.NotFound, "trip not found")
	case errors.Is(err, trip.ErrTripCompleted):
		return status.Error(codes.FailedPrecondition, "trip completed")
	case errors.Is(err, trip.ErrDriverBusy):
		return status.Error(codes.AlreadyExists, "driver busy")
	case errors.Is(err, context.Canceled):
		return status.Error(codes.Canceled, "request canceled")
	case errors.Is(err, context.DeadlineExceeded):
		return status.Error(codes.DeadlineExceeded, "request deadline exceeded")
	default:
		return status.Error(codes.Internal, "internal error")
	}
}

func ID(value string) (uuid.UUID, error) {
	id, err := uuid.Parse(value)
	if err != nil {
		return uuid.Nil, status.Error(codes.InvalidArgument, "invalid UUID")
	}
	return id, nil
}

func Coordinates(value *pb.Coordinates) (trip.Coordinates, error) {
	if value == nil {
		return trip.Coordinates{}, status.Error(codes.InvalidArgument, "coordinates required")
	}
	return trip.Coordinates{Latitude: value.Latitude, Longitude: value.Longitude}, nil
}

func timestamp(t time.Time) *timestamppb.Timestamp {
	if t.IsZero() {
		return nil
	}
	return timestamppb.New(t)
}

func optional(t *time.Time) *timestamppb.Timestamp {
	if t == nil {
		return nil
	}
	return timestamp(*t)
}

func Trip(t trip.Trip) *pb.Trip {
	state := pb.TripStatus_TRIP_STATUS_UNSPECIFIED
	switch t.Status {
	case trip.StatusActive:
		state = pb.TripStatus_TRIP_STATUS_ACTIVE
	case trip.StatusCompleted:
		state = pb.TripStatus_TRIP_STATUS_COMPLETED
	}
	return &pb.Trip{Id: t.ID.String(), UserId: t.UserID.String(), DriverId: t.DriverID.String(), Price: t.Price, Status: state, StartedAt: timestamp(t.StartedAt), FinishedAt: optional(t.FinishedAt), LastPositionAt: optional(t.LastPositionAt), StartPoint: &pb.Coordinates{Latitude: t.StartPoint.Latitude, Longitude: t.StartPoint.Longitude}, EndPoint: &pb.Coordinates{Latitude: t.EndPoint.Latitude, Longitude: t.EndPoint.Longitude}}
}

func Position(p trip.Position) *pb.Position {
	return &pb.Position{Id: p.ID, TripId: p.TripID.String(), Coordinates: &pb.Coordinates{Latitude: p.Coordinates.Latitude, Longitude: p.Coordinates.Longitude}, RecordedAt: timestamp(p.RecordedAt)}
}
