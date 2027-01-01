package middleware

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestRequireActiveAccount(t *testing.T) {
	tests := []struct {
		name   string
		active bool
		err    error
		want   int
	}{
		{"active account passes", true, nil, http.StatusOK},
		{"deactivated account is signed out", false, nil, http.StatusUnauthorized},
		{"lookup failure fails closed", true, errors.New("db down"), http.StatusInternalServerError},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			h := RequireActiveAccount(func(context.Context, string) (bool, error) { return test.active, test.err })(
				http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusOK) }))
			w := httptest.NewRecorder()
			h.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/", nil))
			if w.Code != test.want {
				t.Fatalf("got %d want %d", w.Code, test.want)
			}
			// The vendor, customer and admin apps sign out on this wording.
			if w.Code == http.StatusUnauthorized && !strings.Contains(w.Body.String(), "invalid or expired token") {
				t.Fatalf("apps will not recognise %s as a dead session", w.Body.String())
			}
		})
	}
}

func TestClientDisconnectDuringAccountLookup(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	req := httptest.NewRequest(http.MethodGet, "/", nil).WithContext(ctx)
	rec := httptest.NewRecorder()
	h := RequireActiveAccount(func(context.Context, string) (bool, error) {
		cancel()
		return false, errors.New("query canceled")
	})(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { t.Fatal("unexpected access") }))
	h.ServeHTTP(rec, req)
	if rec.Code != 499 || rec.Body.Len() != 0 {
		t.Fatalf("status %d, response %q", rec.Code, rec.Body.String())
	}
}
