package vendor

import (
	"context"
	"database/sql"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/georgemunganga/printa-backend/internal/middleware"
)

type profileFailure struct {
	Service
	err error
}

func (s profileFailure) GetVendor(context.Context, string) (*Vendor, error) { return nil, s.err }

func TestProfileLookupErrors(t *testing.T) {
	for _, tc := range []struct {
		err  error
		code int
	}{
		{sql.ErrNoRows, http.StatusNotFound},
		{errors.New("private database details"), http.StatusInternalServerError},
	} {
		req := httptest.NewRequest(http.MethodGet, "/api/v1/vendor/profile", nil)
		ctx := context.WithValue(req.Context(), middleware.ContextKeyRole, string(middleware.RoleVendor))
		ctx = context.WithValue(ctx, middleware.ContextKeyUserID, "test-user")
		rec := httptest.NewRecorder()
		NewHandler(profileFailure{err: tc.err}, nil).getVendor(rec, req.WithContext(ctx))
		if rec.Code != tc.code || strings.Contains(rec.Body.String(), "private") {
			t.Fatalf("unexpected profile response: %d %s", rec.Code, rec.Body.String())
		}
	}
}
