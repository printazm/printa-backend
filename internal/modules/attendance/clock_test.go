package attendance

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/google/uuid"
	"golang.org/x/crypto/bcrypt"
)

type clockRepositoryStub struct {
	Repository
	hash   string
	events []*AttendanceEvent
}

func (s *clockRepositoryStub) GetPINHash(context.Context, string, string) (string, error) {
	return s.hash, nil
}

func (s *clockRepositoryStub) GetLastEvent(context.Context, string, string) (*AttendanceEvent, error) {
	if len(s.events) == 0 {
		return nil, nil
	}
	return s.events[len(s.events)-1], nil
}

func (s *clockRepositoryStub) CreateEvent(_ context.Context, event *AttendanceEvent) error {
	event.OccurredAt = time.Now()
	s.events = append(s.events, event)
	return nil
}

func TestClockActions(t *testing.T) {
	hash, err := bcrypt.GenerateFromPassword([]byte("1234"), bcrypt.MinCost)
	if err != nil {
		t.Fatal(err)
	}
	repo := &clockRepositoryStub{hash: string(hash)}
	svc := NewService(repo)
	store, user := uuid.NewString(), uuid.NewString()
	clock := func(action EventType) (*ClockResponse, error) {
		return svc.Clock(context.Background(), store, user, "1234", user, action)
	}
	expect := func(step string, action, want EventType, unchanged bool, total int) {
		t.Helper()
		got, err := clock(action)
		if err != nil {
			t.Fatalf("%s: %v", step, err)
		}
		if got.Event.EventType != want || got.Unchanged != unchanged || len(repo.events) != total {
			t.Fatalf("%s: event=%s unchanged=%v total=%d", step, got.Event.EventType, got.Unchanged, len(repo.events))
		}
	}

	if _, err := clock(EventClockOut); !errors.Is(err, ErrNotClockedIn) {
		t.Fatalf("clock out before clocking in: %v", err)
	}
	expect("arrive", EventClockIn, EventClockIn, false, 1)
	expect("unlock again in the same shift", EventClockIn, EventClockIn, true, 1)
	expect("leave", EventClockOut, EventClockOut, false, 2)
	expect("return", EventClockIn, EventClockIn, false, 3)

	repo.events[2].OccurredAt = time.Now().Add(-24 * time.Hour)
	expect("arrive after a forgotten clock-out", EventClockIn, EventClockIn, false, 4)
	expect("older app version toggles", "", EventClockOut, false, 5)

	if _, err := clock("LUNCH"); err == nil {
		t.Fatal("unknown action accepted")
	}
}
