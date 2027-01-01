package admin

import (
	"context"
	"strings"
	"testing"
)

type vendorStatusRepository struct {
	Repository
	status, reason string
	audit          *AuditLog
}

func (r *vendorStatusRepository) UpdateVendorStatus(_ context.Context, id, status, reason string) (*AdminVendor, error) {
	r.status, r.reason = status, reason
	return &AdminVendor{ID: id, Status: status, StatusReason: reason}, nil
}

func (r *vendorStatusRepository) CreateAuditLog(_ context.Context, log AuditLog) error {
	r.audit = &log
	return nil
}

func TestSuspendingAVendorRequiresAReason(t *testing.T) {
	for _, status := range []string{"SUSPENDED", "BANNED"} {
		repo := &vendorStatusRepository{}
		_, err := NewService(repo).UpdateVendorStatus(context.Background(), "admin", "vendor", UpdateVendorStatusRequest{Status: status, Reason: "  "})
		if err == nil || !strings.Contains(err.Error(), "invalid") {
			t.Fatalf("%s without a reason must be refused as invalid, got %v", status, err)
		}
		if repo.status != "" {
			t.Fatalf("%s without a reason must not be saved", status)
		}
	}
}

func TestVendorStatusChangeIsSavedAndAudited(t *testing.T) {
	repo := &vendorStatusRepository{}
	service := NewService(repo)
	if _, err := service.UpdateVendorStatus(context.Background(), "admin", "vendor", UpdateVendorStatusRequest{Status: "suspended", Reason: " Fraud report "}); err != nil {
		t.Fatal(err)
	}
	if repo.status != "SUSPENDED" || repo.reason != "Fraud report" {
		t.Fatalf("saved %q %q", repo.status, repo.reason)
	}
	if repo.audit == nil || !strings.Contains(repo.audit.Details, "Fraud report") {
		t.Fatalf("the audit entry must carry the reason, got %#v", repo.audit)
	}
	if _, err := service.UpdateVendorStatus(context.Background(), "admin", "vendor", UpdateVendorStatusRequest{Status: "ACTIVE", Reason: "ignored"}); err != nil {
		t.Fatal(err)
	}
	if repo.status != "ACTIVE" || repo.reason != "" {
		t.Fatalf("reactivating must clear the reason, saved %q %q", repo.status, repo.reason)
	}
}
