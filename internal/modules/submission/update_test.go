package submission

import (
	"context"
	"strings"
	"testing"
)

type updateRepository struct {
	Repository
	status, reply string
}

func (r *updateRepository) Update(_ context.Context, id, _, status, reply string) (*Record, error) {
	r.status, r.reply = status, reply
	return &Record{ID: id, Status: status, AdminReply: reply}, nil
}

func TestUpdateValidatesStatusAndReply(t *testing.T) {
	repo := &updateRepository{}
	service := NewService(repo)
	for name, req := range map[string]UpdateRequest{
		"unknown status": {Status: "DONE"},
		"missing status": {Reply: "hello"},
		"long reply":     {Status: "RESOLVED", Reply: strings.Repeat("x", 5001)},
	} {
		if _, err := service.Update(context.Background(), "id", "admin", req); err == nil {
			t.Errorf("%s must be refused", name)
		}
	}
	if repo.status != "" {
		t.Fatal("refused updates must not be saved")
	}
	if _, err := service.Update(context.Background(), "id", "admin", UpdateRequest{Status: "resolved", Reply: " Fixed "}); err != nil {
		t.Fatal(err)
	}
	if repo.status != "RESOLVED" || repo.reply != "Fixed" {
		t.Fatalf("saved %q %q", repo.status, repo.reply)
	}
}
