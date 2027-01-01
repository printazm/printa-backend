package admin

import (
	"context"
	"strings"
	"testing"

	"github.com/google/uuid"
)

type subscriptionRepository struct {
	Repository
	saved *ActivateSubscriptionRequest
}

func (r *subscriptionRepository) ActivateSubscription(_ context.Context, _, vendorID string, req ActivateSubscriptionRequest) (*AdminVendor, error) {
	r.saved = &req
	return &AdminVendor{ID: vendorID}, nil
}

func TestActivateSubscriptionValidatesTheRequest(t *testing.T) {
	plan := uuid.NewString()
	for name, req := range map[string]ActivateSubscriptionRequest{
		"no plan":         {Months: 1, Note: "ref"},
		"no months":       {TierID: plan, Note: "ref"},
		"too many months": {TierID: plan, Months: 25, Note: "ref"},
		"blank note":      {TierID: plan, Months: 1, Note: "  "},
	} {
		repo := &subscriptionRepository{}
		_, err := NewService(repo).ActivateSubscription(context.Background(), "admin", "vendor", req)
		if err == nil || !strings.Contains(err.Error(), "invalid") {
			t.Errorf("%s: must be refused as invalid, got %v", name, err)
		}
		if repo.saved != nil {
			t.Errorf("%s: must not be saved", name)
		}
	}
	repo := &subscriptionRepository{}
	if _, err := NewService(repo).ActivateSubscription(context.Background(), "admin", "vendor", ActivateSubscriptionRequest{TierID: plan, Months: 3, Note: " ref 12 "}); err != nil {
		t.Fatal(err)
	}
	if repo.saved == nil || repo.saved.Note != "ref 12" || repo.saved.Months != 3 {
		t.Fatalf("saved %#v", repo.saved)
	}
}
