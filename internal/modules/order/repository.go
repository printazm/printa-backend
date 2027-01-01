package order

import (
	"context"
	"fmt"
)

// StoreProduct is what pricing an order line needs to know about a store item.
type StoreProduct struct {
	Name      string
	Price     float64
	Available bool
	Stock     int
}

// StockError reports an order asking for more than the store has left.
type StockError struct {
	Name string
	Left int
}

func (e *StockError) Error() string {
	if e.Left <= 0 {
		return fmt.Sprintf("%s is out of stock at this store", e.Name)
	}
	return fmt.Sprintf("only %d of %s left in stock at this store", e.Left, e.Name)
}

// Repository defines data access for orders.
type Repository interface {
	// CreateOrder persists a new order and its items atomically in a transaction,
	// taking the items out of stock. It returns *StockError when too few are left.
	CreateOrder(ctx context.Context, o *Order) error

	// GetOrderByID retrieves an order with its items by UUID.
	GetOrderByID(ctx context.Context, id string) (*Order, error)

	// GetOrderByNumber retrieves an order by its human-readable order number.
	GetOrderByNumber(ctx context.Context, orderNumber string) (*Order, error)
	GetByIdempotencyKey(ctx context.Context, key string) (*Order, error)

	// ListOrdersByStore returns all orders for a given store, optionally filtered by status.
	ListOrdersByStore(ctx context.Context, storeID string, status string) ([]*Order, error)

	// ListOrdersByCustomer returns all orders placed by a specific customer.
	ListOrdersByCustomer(ctx context.Context, customerID string) ([]*Order, error)

	// UpdateStatus advances an order to a new status if its current status allows
	// it. Cancelling returns the order's items to stock.
	UpdateStatus(ctx context.Context, id string, status OrderStatus) error

	// GetStoreProduct fetches the current price, availability and stock of a store product.
	GetStoreProduct(ctx context.Context, storeID, vendorStoreProductID string) (*StoreProduct, error)
}
