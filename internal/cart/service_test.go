package cart

import (
	"context"
	"errors"
	"testing"

	"github.com/amanbratan01-prog/marketplace/internal/product"
)

type fakeStore struct {
	items map[string]int
}

func newFakeStore() *fakeStore { return &fakeStore{items: map[string]int{}} }

func (f *fakeStore) Set(_ context.Context, _, productID string, qty int) error {
	f.items[productID] = qty
	return nil
}

func (f *fakeStore) Remove(_ context.Context, _, productID string) error {
	delete(f.items, productID)
	return nil
}

func (f *fakeStore) Get(context.Context, string) ([]Item, error) {
	var out []Item
	for id, q := range f.items {
		out = append(out, Item{ProductID: id, Quantity: q})
	}
	return out, nil
}

func (f *fakeStore) Clear(context.Context, string) error {
	f.items = map[string]int{}
	return nil
}

type fakeProducts map[string]product.Product

func (f fakeProducts) Get(_ context.Context, id string) (product.Product, error) {
	p, ok := f[id]
	if !ok {
		return product.Product{}, product.ErrNotFound
	}
	return p, nil
}

func newTestService() (*Service, *fakeStore) {
	store := newFakeStore()
	products := fakeProducts{
		"p1": {ID: "p1", Title: "Keyboard", PriceCents: 5000, Stock: 5, IsActive: true},
		"p2": {ID: "p2", Title: "Mouse", PriceCents: 2000, Stock: 1, IsActive: true},
	}
	return NewService(store, products), store
}

func TestSetItem(t *testing.T) {
	ctx := context.Background()

	tests := []struct {
		name      string
		productID string
		quantity  int
		wantErr   error
	}{
		{"ok", "p1", 2, nil},
		{"zero quantity", "p1", 0, ErrInvalidInput},
		{"too many", "p1", 100, ErrInvalidInput},
		{"more than in stock", "p2", 2, ErrInvalidInput},
		{"unknown product", "nope", 1, ErrProductNotFound},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			svc, _ := newTestService()
			err := svc.SetItem(ctx, "user-1", tt.productID, tt.quantity)
			if !errors.Is(err, tt.wantErr) {
				t.Fatalf("err = %v, want %v", err, tt.wantErr)
			}
		})
	}
}

func TestViewTotal(t *testing.T) {
	ctx := context.Background()
	svc, store := newTestService()

	_ = svc.SetItem(ctx, "user-1", "p1", 2) // 2 x 50.00
	_ = svc.SetItem(ctx, "user-1", "p2", 1) // 1 x 20.00
	store.items["gone"] = 3                 // a product that no longer exists

	v, err := svc.View(ctx, "user-1")
	if err != nil {
		t.Fatal(err)
	}
	if v.TotalCents != 12000 {
		t.Fatalf("total = %d, want 12000 (unavailable lines must not be counted)", v.TotalCents)
	}
	if len(v.Lines) != 3 {
		t.Fatalf("lines = %d, want 3", len(v.Lines))
	}
}
