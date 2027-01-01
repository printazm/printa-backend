package attendance

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"
	"golang.org/x/crypto/bcrypt"
)

type Service interface {
	SetPIN(ctx context.Context, storeID, userID, pin string) error
	RequestOwnerPINReset(ctx context.Context, storeID string) error
	ConfirmOwnerPINReset(ctx context.Context, token, pin string) error
	Clock(ctx context.Context, storeID, userID, pin, createdBy string, action EventType) (*ClockResponse, error)
	ListRecent(ctx context.Context, storeID string, limit int) ([]*AttendanceEvent, error)
}

// ErrNotClockedIn is returned when clocking out someone who has no open shift.
var ErrNotClockedIn = errors.New("this staff member is not clocked in")

// forgottenShiftAfter is how old a clock-in must be before clocking in again is
// treated as a new arrival (the previous clock-out was forgotten) rather than
// as unlocking the store again during the same shift.
const forgottenShiftAfter = 16 * time.Hour

type service struct {
	repo        Repository
	resetMailer PINResetMailer
	portalURL   string
}

func NewService(repo Repository, options ...ServiceOption) Service {
	svc := &service{repo: repo}
	for _, option := range options {
		option(svc)
	}
	return svc
}

func (s *service) SetPIN(ctx context.Context, storeID, userID, pin string) error {
	if !isValidPIN(pin) {
		return errors.New("PIN must contain 4 to 6 digits")
	}
	hash, err := bcrypt.GenerateFromPassword([]byte(pin), bcrypt.DefaultCost)
	if err != nil {
		return fmt.Errorf("hash PIN: %w", err)
	}
	return s.repo.SetPIN(ctx, storeID, userID, string(hash))
}

func (s *service) Clock(ctx context.Context, storeID, userID, pin, createdBy string, action EventType) (*ClockResponse, error) {
	if !isValidPIN(pin) {
		return nil, errors.New("PIN must contain 4 to 6 digits")
	}
	if action != "" && action != EventClockIn && action != EventClockOut {
		return nil, errors.New("action must be CLOCK_IN or CLOCK_OUT")
	}
	hash, err := s.repo.GetPINHash(ctx, storeID, userID)
	if err != nil {
		return nil, err
	}
	if err := bcrypt.CompareHashAndPassword([]byte(hash), []byte(pin)); err != nil {
		return nil, errors.New("invalid staff PIN")
	}

	last, err := s.repo.GetLastEvent(ctx, storeID, userID)
	if err != nil {
		return nil, err
	}
	clockedIn := last != nil && last.EventType == EventClockIn
	eventType := action
	if eventType == "" {
		eventType = EventClockIn
		if clockedIn {
			eventType = EventClockOut
		}
	}
	nextAction := EventClockOut
	if eventType == EventClockOut {
		nextAction = EventClockIn
	}
	if eventType == EventClockIn && clockedIn && time.Since(last.OccurredAt) < forgottenShiftAfter {
		return &ClockResponse{Event: *last, NextAction: nextAction, Unchanged: true}, nil
	}
	if eventType == EventClockOut && !clockedIn {
		return nil, ErrNotClockedIn
	}

	storeUUID, staffUUID, err := parseIDs(storeID, userID)
	if err != nil {
		return nil, err
	}
	actorUUID, err := uuid.Parse(createdBy)
	if err != nil {
		return nil, fmt.Errorf("invalid authenticated user ID: %w", err)
	}
	event := &AttendanceEvent{
		ID:        uuid.New(),
		StoreID:   storeUUID,
		UserID:    staffUUID,
		EventType: eventType,
		CreatedBy: &actorUUID,
	}
	if err := s.repo.CreateEvent(ctx, event); err != nil {
		return nil, err
	}
	return &ClockResponse{Event: *event, NextAction: nextAction}, nil
}

func (s *service) ListRecent(ctx context.Context, storeID string, limit int) ([]*AttendanceEvent, error) {
	return s.repo.ListRecent(ctx, storeID, limit)
}
