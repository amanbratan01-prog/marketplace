package order

import (
	"context"
	"errors"
	"fmt"
	"log/slog"

	"github.com/amanbratan01-prog/marketplace/internal/cart"
)

const (
	maxKeyLen    = 100
	defaultLimit = 20
	maxLimit     = 100
)

// CartSource is implemented by *cart.Service.
type CartSource interface {
	Items(ctx context.Context, userID string) ([]cart.Item, error)
	Clear(ctx context.Context, userID string) error
}

type Service struct {
	repo Repository
	cart CartSource
}

func NewService(repo Repository, carts CartSource) *Service {
	return &Service{repo: repo, cart: carts}
}

// Checkout turns the buyer's cart into an order.
// The idempotency key makes retries safe: repeating a request with the same key
// returns the same order (created=false) instead of creating a duplicate.
func (s *Service) Checkout(ctx context.Context, buyerID, key string) (Order, bool, error) {
	if key == "" || len(key) > maxKeyLen {
		return Order{}, false, fmt.Errorf("%w: Idempotency-Key header is required (max %d chars)", ErrInvalidInput, maxKeyLen)
	}

	// A retry must work even though the cart was already cleared by the first attempt.
	existing, err := s.repo.GetByIdempotencyKey(ctx, buyerID, key)
	if err == nil {
		return existing, false, nil
	}
	if !errors.Is(err, ErrNotFound) {
		return Order{}, false, err
	}

	cartItems, err := s.cart.Items(ctx, buyerID)
	if err != nil {
		return Order{}, false, err
	}
	if len(cartItems) == 0 {
		return Order{}, false, ErrEmptyCart
	}

	items := make([]Item, 0, len(cartItems))
	for _, ci := range cartItems {
		items = append(items, Item{ProductID: ci.ProductID, Quantity: ci.Quantity})
	}

	o, created, err := s.repo.Create(ctx, buyerID, key, items)
	if err != nil {
		return Order{}, false, err
	}

	// The order is already saved; a failure here must not fail the request.
	if err := s.cart.Clear(ctx, buyerID); err != nil {
		slog.Warn("order: could not clear cart", "err", err, "order_id", o.ID)
	}
	return o, created, nil
}

// Get returns the order only to its owner.
func (s *Service) Get(ctx context.Context, id, buyerID string) (Order, error) {
	if !isUUID(id) {
		return Order{}, ErrNotFound
	}
	o, err := s.repo.Get(ctx, id)
	if err != nil {
		return Order{}, err
	}
	if o.BuyerID != buyerID {
		return Order{}, ErrNotFound
	}
	return o, nil
}

func (s *Service) List(ctx context.Context, buyerID string, limit int) ([]Order, error) {
	switch {
	case limit <= 0:
		limit = defaultLimit
	case limit > maxLimit:
		limit = maxLimit
	}
	return s.repo.ListByBuyer(ctx, buyerID, limit)
}

// Pay simulates a payment. A real integration would be a webhook from the payment provider.
func (s *Service) Pay(ctx context.Context, id, buyerID string) (Order, error) {
	if !isUUID(id) {
		return Order{}, ErrNotFound
	}
	return s.repo.MarkPaid(ctx, id, buyerID)
}

func (s *Service) Cancel(ctx context.Context, id, buyerID string) (Order, error) {
	if !isUUID(id) {
		return Order{}, ErrNotFound
	}
	return s.repo.Cancel(ctx, id, buyerID)
}
