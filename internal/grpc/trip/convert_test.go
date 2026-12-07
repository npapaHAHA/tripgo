package tripgrpc

import (
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/npapaHAHA/tripgo/internal/domain/trip"
	pb "github.com/npapaHAHA/tripgo/internal/generated/trip/v1"
)

func TestTimesAndCoordinates(t *testing.T) {
	require.Nil(t, timestamp(time.Time{}))
	require.Nil(t, optional(nil))
	require.Nil(t, Trip(trip.Trip{}).FinishedAt)
	at := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)
	require.Equal(t, at, optional(&at).AsTime())
	_, err := Coordinates(nil)
	require.Error(t, err)
	c, err := Coordinates(&pb.Coordinates{Latitude: 1, Longitude: 2})
	require.NoError(t, err)
	require.Equal(t, trip.Coordinates{Latitude: 1, Longitude: 2}, c)
	require.Nil(t, Position(trip.Position{}).RecordedAt)
}
