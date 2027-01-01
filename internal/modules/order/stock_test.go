package order

import (
	"context"
	"errors"
	"testing"

	"github.com/google/uuid"
)

type stockRepository struct {
	deliveryTotalRepository
	createErr error
}

func (*stockRepository) GetStoreProduct(context.Context, string, string) (*StoreProduct, error) {
	return &StoreProduct{Name: "Mug", Price: 10, Available: true, Stock: 5}, nil
}

func (r *stockRepository) CreateOrder(ctx context.Context, order *Order) error {
	if r.createErr != nil {
		return r.createErr
	}
	return r.deliveryTotalRepository.CreateOrder(ctx, order)
}

func TestOrderCannotExceedStock(t *testing.T) {
	product := uuid.NewString()
	for name, test := range map[string]struct {
		quantities []int
		short      bool
	}{
		"all that is left":        {[]int{5}, false},
		"one too many":            {[]int{6}, true},
		"too many across lines":   {[]int{3, 3}, true},
		"exactly all in two rows": {[]int{2, 3}, false},
	} {
		repo := &stockRepository{}
		items := []CartItem{}
		for _, quantity := range test.quantities {
			items = append(items, CartItem{VendorStoreProductID: product, Quantity: quantity})
		}
		_, err := NewService(repo).PlaceOrder(context.Background(), PlaceOrderRequest{StoreID: uuid.NewString(), Items: items})
		var short *StockError
		if errors.As(err, &short) != test.short || (repo.created == nil) != test.short {
			t.Errorf("%s: error %v, created %v", name, err, repo.created != nil)
		}
	}
}

func TestLosingTheRaceForTheLastItemReadsAsAStockMessage(t *testing.T) {
	repo := &stockRepository{createErr: &StockError{Name: "Mug", Left: 0}}
	_, err := NewService(repo).PlaceOrder(context.Background(), PlaceOrderRequest{
		StoreID: uuid.NewString(), Items: []CartItem{{VendorStoreProductID: uuid.NewString(), Quantity: 1}},
	})
	if err == nil || err.Error() != "Mug is out of stock at this store" {
		t.Fatalf("got %v", err)
	}
}
