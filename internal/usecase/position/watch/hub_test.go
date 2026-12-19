package watch

import (
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
	"go.uber.org/goleak"

	"github.com/npapaHAHA/tripgo/internal/domain/trip"
)

func TestMain(m *testing.M) { goleak.VerifyTestMain(m) }
func TestSubscribersReceivePosition(t *testing.T) {
	h := New(2)
	id := uuid.New()
	a, closeA := h.Subscribe(id)
	defer closeA()
	b, closeB := h.Subscribe(id)
	defer closeB()
	p := trip.Position{ID: 1, TripID: id}
	h.Publish(p)
	require.Equal(t, p, <-a.Points)
	require.Equal(t, p, <-b.Points)
	h.Finish(id)
	select {
	case <-a.Done:
	default:
		t.Fatal("first subscription is open")
	}
	select {
	case <-b.Done:
	default:
		t.Fatal("second subscription is open")
	}
}

func TestSlowSubscriber(t *testing.T) {
	h := New(1)
	id := uuid.New()
	slow, stopSlow := h.Subscribe(id)
	defer stopSlow()
	fast, stopFast := h.Subscribe(id)
	defer stopFast()
	p := trip.Position{ID: 1, TripID: id}
	h.Publish(p)
	require.Equal(t, p, <-fast.Points)
	p.ID = 2
	h.Publish(p)
	require.Equal(t, p, <-fast.Points)
	select {
	case <-slow.Done:
		require.ErrorIs(t, slow.Err(), ErrSlowSubscriber)
	default:
		t.Fatal("slow subscriber remained open")
	}
}

func TestCancelAndShutdown(t *testing.T) {
	h := New(1)
	id := uuid.New()
	s, cancel := h.Subscribe(id)
	cancel()
	cancel()
	select {
	case <-s.Done:
	default:
		t.Fatal("subscription open")
	}
	require.Empty(t, h.subscribers)
	s, _ = h.Subscribe(id)
	h.Close()
	select {
	case <-s.Done:
	default:
		t.Fatal("subscription open after shutdown")
	}
	require.Empty(t, h.subscribers)
}
