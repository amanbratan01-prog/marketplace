package cart

import (
	"context"
	"errors"
	"fmt"

	"github.com/amanbratan01-prog/marketplace/internal/product"
)

const maxQuantity = 99

// ProductReader is implemented by *product.Service.
type ProductReader interface {
	Get(ctx context.Context, id string) (product.Product, error)
}

type Service struct {
	store    Store
	products ProductReader
}

func NewService(store Store, products ProductReader) *Service {
	return &Service{store: store, products: products}
}

// SetItem puts a product into the cart with the given quantity (replacing the old one).
func (s *Service) SetItem(ctx context.Context, userID, productID string, quantity int) error {
	if quantity < 1 || quantity > maxQuantity {
		return fmt.Errorf("%w: quantity must be between 1 and %d", ErrInvalidInput, maxQuantity)
	}

	p, err := s.products.Get(ctx, productID)
	if errors.Is(err, product.ErrNotFound) {
		return ErrProductNotFound
	}
	if err != nil {
		return err
	}
	if quantity > p.Stock {
		return fmt.Errorf("%w: only %d in stock", ErrInvalidInput, p.Stock)
	}

	return s.store.Set(ctx, userID, productID, quantity)
}

func (s *Service) RemoveItem(ctx context.Context, userID, productID string) error {
	return s.store.Remove(ctx, userID, productID)
}

func (s *Service) Clear(ctx context.Context, userID string) error {
	return s.store.Clear(ctx, userID)
}

// Items returns the raw cart content; it is used by checkout.
func (s *Service) Items(ctx context.Context, userID string) ([]Item, error) {
	return s.store.Get(ctx, userID)
}

// View returns the cart enriched with current titles and prices.
func (s *Service) View(ctx context.Context, userID string) (View, error) {
	items, err := s.store.Get(ctx, userID)
	if err != nil {
		return View{}, err
	}

	v := View{Lines: make([]Line, 0, len(items))}
	for _, it := range items {
		line := Line{ProductID: it.ProductID, Quantity: it.Quantity}

		p, err := s.products.Get(ctx, it.ProductID)
		switch {
		case err == nil:
			line.Title = p.Title
			line.PriceCents = p.PriceCents
			line.Available = true
			v.TotalCents += p.PriceCents * int64(it.Quantity)
		case errors.Is(err, product.ErrNotFound):
			// the product is gone or inactive: show the line but don't count it
		default:
			return View{}, err
		}
		v.Lines = append(v.Lines, line)
	}
	return v, nil
}
