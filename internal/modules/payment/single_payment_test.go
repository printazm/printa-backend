package payment

import (
	"context"
	"errors"
	"testing"

	"github.com/google/uuid"
)

// memoryRepo is a minimal in-memory Repository for service tests.
type memoryRepo struct{ txs []*PaymentTransaction }

func (m *memoryRepo) Create(_ context.Context, tx *PaymentTransaction) error {
	copy := *tx
	m.txs = append(m.txs, &copy)
	return nil
}
func (m *memoryRepo) GetByID(_ context.Context, id string) (*PaymentTransaction, error) {
	for _, tx := range m.txs {
		if tx.ID.String() == id {
			return tx, nil
		}
	}
	return nil, errors.New("not found")
}
func (m *memoryRepo) GetByIdempotencyKey(_ context.Context, key string) (*PaymentTransaction, error) {
	for _, tx := range m.txs {
		if key != "" && tx.IdempotencyKey == key {
			return tx, nil
		}
	}
	return nil, errors.New("not found")
}
func (m *memoryRepo) GetByProviderRef(context.Context, Provider, string) (*PaymentTransaction, error) {
	return nil, errors.New("not found")
}
func (m *memoryRepo) ListByReference(_ context.Context, refType ReferenceType, refID string) ([]*PaymentTransaction, error) {
	var out []*PaymentTransaction
	for _, tx := range m.txs {
		if tx.ReferenceType == refType && tx.ReferenceID.String() == refID {
			out = append(out, tx)
		}
	}
	return out, nil
}
func (m *memoryRepo) ListByVendor(context.Context, string) ([]*PaymentTransaction, error) { return nil, nil }
func (m *memoryRepo) UpdateStatus(context.Context, string, TxStatus, string, string) error  { return nil }
func (m *memoryRepo) UpdateProviderRef(context.Context, string, string, string) error        { return nil }
func (m *memoryRepo) RecordWebhook(context.Context, string, interface{}) error              { return nil }
func (m *memoryRepo) IncrementRetry(context.Context, string, string) error                  { return nil }

func TestCashPaymentIsNotDuplicatedForOneOrder(t *testing.T) {
	repo := &memoryRepo{}
	svc := NewService(repo, GatewayRegistry{})
	orderID := uuid.NewString()
	req := InitiatePaymentRequest{Provider: "CASH", ReferenceType: "ORDER", ReferenceID: orderID, Amount: 95.24}

	req.IdempotencyKey = "click-1"
	first, err := svc.Initiate(context.Background(), req)
	if err != nil {
		t.Fatalf("first cash payment: %v", err)
	}
	req.IdempotencyKey = "click-2" // a second click with a different key
	second, err := svc.Initiate(context.Background(), req)
	if err != nil {
		t.Fatalf("second cash payment: %v", err)
	}
	if first.ID != second.ID || len(repo.txs) != 1 {
		t.Fatalf("got %d payment records (ids %s, %s), want one reused record", len(repo.txs), first.ID, second.ID)
	}
}

func TestCompletedOrderIsNeverChargedAgain(t *testing.T) {
	orderID := uuid.New()
	paid := &PaymentTransaction{ID: uuid.New(), ReferenceType: RefOrder, ReferenceID: orderID, Provider: ProviderCash, Status: TxCompleted, Amount: 10}
	repo := &memoryRepo{txs: []*PaymentTransaction{paid}}
	svc := NewService(repo, GatewayRegistry{})

	got, err := svc.Initiate(context.Background(), InitiatePaymentRequest{Provider: "CASH", ReferenceType: "ORDER", ReferenceID: orderID.String(), Amount: 10, IdempotencyKey: "new"})
	if err != nil {
		t.Fatalf("initiate: %v", err)
	}
	if got.ID != paid.ID || len(repo.txs) != 1 {
		t.Fatalf("a paid order produced a new payment record")
	}
}
