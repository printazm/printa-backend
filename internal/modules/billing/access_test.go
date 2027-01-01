package billing

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/georgemunganga/printa-backend/internal/middleware"
	"github.com/go-chi/chi/v5"
)

func TestVendorsCannotGrantThemselvesAPlan(t *testing.T) {
	router := chi.NewRouter()
	NewHandler(nil, nil).RegisterRoutes(router)
	for _, route := range []struct{ method, path string }{
		{http.MethodPost, "/api/v1/billing/subscriptions"},
		{http.MethodPatch, "/api/v1/billing/subscriptions/vendor/v/tier"},
		{http.MethodPatch, "/api/v1/billing/subscriptions/vendor/v/status"},
		{http.MethodPost, "/api/v1/billing/invoices/i/pay"},
	} {
		request := httptest.NewRequest(route.method, route.path, strings.NewReader(`{}`))
		request = request.WithContext(context.WithValue(request.Context(), middleware.ContextKeyRole, string(middleware.RoleVendor)))
		response := httptest.NewRecorder()
		router.ServeHTTP(response, request)
		if response.Code != http.StatusForbidden {
			t.Errorf("%s %s: got %d, want 403", route.method, route.path, response.Code)
		}
	}
}
