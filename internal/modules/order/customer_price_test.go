package order

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/georgemunganga/printa-backend/internal/middleware"
	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
)

type customerPriceRepository struct {
	Repository
	created *Order
}

func (r *customerPriceRepository) CreateOrder(_ context.Context, order *Order) error {
	r.created = order
	return nil
}

func (*customerPriceRepository) GetStoreProduct(context.Context, string, string) (*StoreProduct, error) {
	return &StoreProduct{Name: "A4", Price: 100, Available: true, Stock: 10}, nil
}

func TestCustomerCannotDiscountTheirOwnOrder(t *testing.T) {
	repo := &customerPriceRepository{}
	router := chi.NewRouter()
	NewHandler(NewService(repo), nil, nil).RegisterRoutes(router)
	for _, channel := range []string{"ONLINE", "POS", ""} {
		repo.created = nil
		body := fmt.Sprintf(`{"store_id":%q,"channel":%q,"discount":100,"items":[{"vendor_store_product_id":%q,"quantity":1}]}`, uuid.NewString(), channel, uuid.NewString())
		request := httptest.NewRequest(http.MethodPost, "/api/v1/orders/", strings.NewReader(body))
		ctx := context.WithValue(request.Context(), middleware.ContextKeyUserID, uuid.NewString())
		ctx = context.WithValue(ctx, middleware.ContextKeyRole, string(middleware.RoleCustomer))
		response := httptest.NewRecorder()
		router.ServeHTTP(response, request.WithContext(ctx))
		if response.Code != http.StatusCreated || repo.created == nil {
			t.Fatalf("channel %q: got %d %s", channel, response.Code, response.Body)
		}
		if repo.created.Discount != 0 || repo.created.Total != 116 || repo.created.Channel != ChannelOnline {
			t.Errorf("channel %q: saved discount %v, total %v, channel %s", channel, repo.created.Discount, repo.created.Total, repo.created.Channel)
		}
	}
}
