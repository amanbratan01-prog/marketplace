package product

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"
)

type fakeRepo struct {
	items map[string]Product
	seq   int
	page  []Product // what List returns (already ordered)
}

func newFakeRepo() *fakeRepo { return &fakeRepo{items: map[string]Product{}} }

func fakeID(n int) string { return fmt.Sprintf("00000000-0000-0000-0000-%012d", n) }

func (f *fakeRepo) Create(_ context.Context, p Product) (Product, error) {
	f.seq++
	p.ID = fakeID(f.seq)
	p.CreatedAt = time.Now().UTC()
	f.items[p.ID] = p
	return p, nil
}

func (f *fakeRepo) GetByID(_ context.Context, id string) (Product, error) {
	p, ok := f.items[id]
	if !ok {
		return Product{}, ErrNotFound
	}
	return p, nil
}

func (f *fakeRepo) Update(_ context.Context, id string, patch Patch) (Product, error) {
	p, ok := f.items[id]
	if !ok {
		return Product{}, ErrNotFound
	}
	if patch.Title != nil {
		p.Title = *patch.Title
	}
	if patch.Description != nil {
		p.Description = *patch.Description
	}
	if patch.PriceCents != nil {
		p.PriceCents = *patch.PriceCents
	}
	if patch.Stock != nil {
		p.Stock = *patch.Stock
	}
	if patch.IsActive != nil {
		p.IsActive = *patch.IsActive
	}
	f.items[id] = p
	return p, nil
}

func (f *fakeRepo) List(_ context.Context, flt ListFilter) ([]Product, error) {
	if len(f.page) > flt.Limit {
		return f.page[:flt.Limit], nil
	}
	return f.page, nil
}

const (
	sellerA = "aaaaaaaa-aaaa-aaaa-aaaa-aaaaaaaaaaaa"
	sellerB = "bbbbbbbb-bbbb-bbbb-bbbb-bbbbbbbbbbbb"
)

func validInput() CreateInput {
	return CreateInput{Title: "Keyboard", Description: "Mechanical", PriceCents: 4999, Stock: 10}
}

func TestCreateValidation(t *testing.T) {
	tests := []struct {
		name    string
		mutate  func(*CreateInput)
		wantErr error
	}{
		{"ok", func(*CreateInput) {}, nil},
		{"empty title", func(in *CreateInput) { in.Title = "   " }, ErrInvalidInput},
		{"title too long", func(in *CreateInput) { in.Title = strings.Repeat("a", 201) }, ErrInvalidInput},
		{"zero price", func(in *CreateInput) { in.PriceCents = 0 }, ErrInvalidInput},
		{"negative price", func(in *CreateInput) { in.PriceCents = -5 }, ErrInvalidInput},
		{"negative stock", func(in *CreateInput) { in.Stock = -1 }, ErrInvalidInput},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			svc := NewService(newFakeRepo())
			in := validInput()
			tt.mutate(&in)

			p, err := svc.Create(context.Background(), sellerA, in)
			if !errors.Is(err, tt.wantErr) {
				t.Fatalf("err = %v, want %v", err, tt.wantErr)
			}
			if err == nil && (p.SellerID != sellerA || !p.IsActive) {
				t.Fatalf("unexpected product: %+v", p)
			}
		})
	}
}

func TestUpdateOwnership(t *testing.T) {
	ctx := context.Background()
	svc := NewService(newFakeRepo())
	p, _ := svc.Create(ctx, sellerA, validInput())

	newTitle := "New title"
	badPrice := int64(0)

	t.Run("owner can update", func(t *testing.T) {
		got, err := svc.Update(ctx, p.ID, sellerA, Patch{Title: &newTitle})
		if err != nil {
			t.Fatal(err)
		}
		if got.Title != newTitle || got.PriceCents != 4999 {
			t.Fatalf("patch must change only the title: %+v", got)
		}
	})

	t.Run("other seller is forbidden", func(t *testing.T) {
		if _, err := svc.Update(ctx, p.ID, sellerB, Patch{Title: &newTitle}); !errors.Is(err, ErrForbidden) {
			t.Fatalf("err = %v, want ErrForbidden", err)
		}
	})

	t.Run("invalid patch", func(t *testing.T) {
		if _, err := svc.Update(ctx, p.ID, sellerA, Patch{PriceCents: &badPrice}); !errors.Is(err, ErrInvalidInput) {
			t.Fatalf("err = %v, want ErrInvalidInput", err)
		}
	})

	t.Run("unknown id", func(t *testing.T) {
		if _, err := svc.Update(ctx, fakeID(999), sellerA, Patch{Title: &newTitle}); !errors.Is(err, ErrNotFound) {
			t.Fatalf("err = %v, want ErrNotFound", err)
		}
	})

	t.Run("id that is not a uuid", func(t *testing.T) {
		if _, err := svc.Update(ctx, "123", sellerA, Patch{Title: &newTitle}); !errors.Is(err, ErrNotFound) {
			t.Fatalf("err = %v, want ErrNotFound", err)
		}
	})
}

func TestDeactivate(t *testing.T) {
	ctx := context.Background()
	svc := NewService(newFakeRepo())
	p, _ := svc.Create(ctx, sellerA, validInput())

	if err := svc.Deactivate(ctx, p.ID, sellerB); !errors.Is(err, ErrForbidden) {
		t.Fatalf("other seller: err = %v, want ErrForbidden", err)
	}
	if _, err := svc.Get(ctx, p.ID); err != nil {
		t.Fatalf("product must still be visible: %v", err)
	}

	if err := svc.Deactivate(ctx, p.ID, sellerA); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.Get(ctx, p.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("deactivated product must be hidden, err = %v", err)
	}
}

func TestListPagination(t *testing.T) {
	ctx := context.Background()
	repo := newFakeRepo()
	base := time.Date(2026, 11, 29, 12, 0, 0, 0, time.UTC)
	for i := 3; i >= 1; i-- { // newest first
		repo.page = append(repo.page, Product{ID: fakeID(i), CreatedAt: base.Add(time.Duration(i) * time.Minute)})
	}
	svc := NewService(repo)

	t.Run("has next page", func(t *testing.T) {
		items, next, err := svc.List(ctx, ListFilter{Limit: 2}, "")
		if err != nil {
			t.Fatal(err)
		}
		if len(items) != 2 || next == "" {
			t.Fatalf("items = %d, next = %q; want 2 items and a cursor", len(items), next)
		}

		c, err := decodeCursor(next)
		if err != nil {
			t.Fatal(err)
		}
		last := items[len(items)-1]
		if c.ID != last.ID || !c.CreatedAt.Equal(last.CreatedAt) {
			t.Fatalf("cursor %+v does not point to the last item %+v", c, last)
		}
	})

	t.Run("last page has no cursor", func(t *testing.T) {
		items, next, err := svc.List(ctx, ListFilter{Limit: 3}, "")
		if err != nil {
			t.Fatal(err)
		}
		if len(items) != 3 || next != "" {
			t.Fatalf("items = %d, next = %q; want 3 items and no cursor", len(items), next)
		}
	})

	t.Run("bad cursor", func(t *testing.T) {
		if _, _, err := svc.List(ctx, ListFilter{}, "%%%"); !errors.Is(err, ErrInvalidInput) {
			t.Fatalf("err = %v, want ErrInvalidInput", err)
		}
	})

	t.Run("bad filters", func(t *testing.T) {
		lo, hi := int64(500), int64(100)
		if _, _, err := svc.List(ctx, ListFilter{MinPrice: &lo, MaxPrice: &hi}, ""); !errors.Is(err, ErrInvalidInput) {
			t.Fatalf("min>max: err = %v, want ErrInvalidInput", err)
		}
		if _, _, err := svc.List(ctx, ListFilter{SellerID: "nope"}, ""); !errors.Is(err, ErrInvalidInput) {
			t.Fatalf("bad seller_id: err = %v, want ErrInvalidInput", err)
		}
	})
}

func TestCursorRoundTrip(t *testing.T) {
	p := Product{ID: fakeID(7), CreatedAt: time.Date(2026, 11, 29, 12, 0, 0, 123456000, time.UTC)}

	c, err := decodeCursor(encodeCursor(p))
	if err != nil {
		t.Fatal(err)
	}
	if c.ID != p.ID || !c.CreatedAt.Equal(p.CreatedAt) {
		t.Fatalf("round trip changed the cursor: %+v vs %+v", c, p)
	}
}
