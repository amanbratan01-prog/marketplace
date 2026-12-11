package order

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/amanbratan01-prog/marketplace/internal/cart"
)

type fakeRepo struct {
	byKey         map[string]Order
	creates       int
	expiredCutoff time.Time
}

func newFakeRepo() *fakeRepo { return &fakeRepo{byKey: map[string]Order{}} }

func fakeID(n int) string { return fmt.Sprintf("00000000-0000-0000-0000-%012d", n) }

func (f *fakeRepo) Create(_ context.Context, buyerID, key string, items []Item) (Order, bool, error) {
	if o, ok := f.byKey[buyerID+key]; ok {
		return o, false, nil
	}
	f.creates++
	o := Order{ID: fakeID(f.creates), BuyerID: buyerID, Status: StatusCreated, Items: items}
	f.byKey[buyerID+key] = o
	return o, true, nil
}

func (f *fakeRepo) GetByIdempotencyKey(_ context.Context, buyerID, key string) (Order, error) {
	if o, ok := f.byKey[buyerID+key]; ok {
		return o, nil
	}
	return Order{}, ErrNotFound
}

func (f *fakeRepo) Get(_ context.Context, id string) (Order, error) {
	for _, o := range f.byKey {
		if o.ID == id {
			return o, nil
		}
	}
	return Order{}, ErrNotFound
}

func (f *fakeRepo) ListByBuyer(context.Context, string, int) ([]Order, error) { return nil, nil }
func (f *fakeRepo) MarkPaid(context.Context, string, string) (Order, error)   { return Order{}, nil }
func (f *fakeRepo) Cancel(context.Context, string, string) (Order, error)     { return Order{}, nil }

func (f *fakeRepo) CancelExpired(_ context.Context, olderThan time.Time, _ int) (int, error) {
	f.expiredCutoff = olderThan
	return 0, nil
}

type fakeCart struct {
	items   []cart.Item
	cleared bool
}

func (f *fakeCart) Items(context.Context, string) ([]cart.Item, error) { return f.items, nil }

func (f *fakeCart) Clear(context.Context, string) error {
	f.items = nil
	f.cleared = true
	return nil
}

const buyer = "bbbbbbbb-bbbb-bbbb-bbbb-bbbbbbbbbbbb"

func TestCheckoutValidation(t *testing.T) {
	ctx := context.Background()

	tests := []struct {
		name    string
		key     string
		items   []cart.Item
		wantErr error
	}{
		{"missing key", "", []cart.Item{{ProductID: "p", Quantity: 1}}, ErrInvalidInput},
		{"key too long", strings.Repeat("k", 101), []cart.Item{{ProductID: "p", Quantity: 1}}, ErrInvalidInput},
		{"empty cart", "key-1", nil, ErrEmptyCart},
		{"ok", "key-1", []cart.Item{{ProductID: "p", Quantity: 1}}, nil},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			svc := NewService(newFakeRepo(), &fakeCart{items: tt.items})
			_, _, err := svc.Checkout(ctx, buyer, tt.key)
			if !errors.Is(err, tt.wantErr) {
				t.Fatalf("err = %v, want %v", err, tt.wantErr)
			}
		})
	}
}

func TestCheckoutIsIdempotent(t *testing.T) {
	ctx := context.Background()
	repo := newFakeRepo()
	c := &fakeCart{items: []cart.Item{{ProductID: "p", Quantity: 2}}}
	svc := NewService(repo, c)

	first, created, err := svc.Checkout(ctx, buyer, "key-1")
	if err != nil || !created {
		t.Fatalf("first call: created=%v err=%v", created, err)
	}
	if !c.cleared {
		t.Fatal("cart must be cleared after the order is created")
	}

	// A retry: the cart is already empty, but the same order must come back.
	second, created, err := svc.Checkout(ctx, buyer, "key-1")
	if err != nil {
		t.Fatalf("retry failed: %v", err)
	}
	if created || second.ID != first.ID {
		t.Fatalf("retry must return the same order: created=%v, %s vs %s", created, second.ID, first.ID)
	}
	if repo.creates != 1 {
		t.Fatalf("orders created = %d, want 1", repo.creates)
	}
}

func TestGetHidesForeignOrders(t *testing.T) {
	ctx := context.Background()
	repo := newFakeRepo()
	svc := NewService(repo, &fakeCart{items: []cart.Item{{ProductID: "p", Quantity: 1}}})

	o, _, err := svc.Checkout(ctx, buyer, "key-1")
	if err != nil {
		t.Fatal(err)
	}

	if _, err := svc.Get(ctx, o.ID, buyer); err != nil {
		t.Fatalf("owner must see the order: %v", err)
	}
	if _, err := svc.Get(ctx, o.ID, "aaaaaaaa-aaaa-aaaa-aaaa-aaaaaaaaaaaa"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("foreign order: err = %v, want ErrNotFound", err)
	}
	if _, err := svc.Get(ctx, "not-a-uuid", buyer); !errors.Is(err, ErrNotFound) {
		t.Fatalf("bad id: err = %v, want ErrNotFound", err)
	}
}

func TestWorkerUsesTTL(t *testing.T) {
	repo := newFakeRepo()
	w := NewWorker(repo, 15*time.Minute, time.Minute, 100)

	before := time.Now()
	w.tick(context.Background())

	want := before.Add(-15 * time.Minute)
	if d := repo.expiredCutoff.Sub(want); d < 0 || d > 5*time.Second {
		t.Fatalf("cutoff = %v, want about %v", repo.expiredCutoff, want)
	}
}
