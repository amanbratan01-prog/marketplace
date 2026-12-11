package product

import (
	"context"
	"encoding/base64"
	"fmt"
	"strconv"
	"strings"
	"time"
)

const (
	defaultLimit   = 20
	maxLimit       = 100
	maxTitleLen    = 200
	maxDescription = 5000
)

type Service struct {
	repo Repository
}

func NewService(repo Repository) *Service {
	return &Service{repo: repo}
}

func (s *Service) Create(ctx context.Context, sellerID string, in CreateInput) (Product, error) {
	title, err := validateTitle(in.Title)
	if err != nil {
		return Product{}, err
	}
	if len(in.Description) > maxDescription {
		return Product{}, invalid("description is too long (max %d)", maxDescription)
	}
	if in.PriceCents <= 0 {
		return Product{}, invalid("price_cents must be positive")
	}
	if in.Stock < 0 {
		return Product{}, invalid("stock must not be negative")
	}

	return s.repo.Create(ctx, Product{
		SellerID:    sellerID,
		Title:       title,
		Description: in.Description,
		PriceCents:  in.PriceCents,
		Stock:       in.Stock,
		IsActive:    true,
	})
}

// Get returns a product for the public catalog: inactive products are hidden.
func (s *Service) Get(ctx context.Context, id string) (Product, error) {
	if !isUUID(id) {
		return Product{}, ErrNotFound
	}
	p, err := s.repo.GetByID(ctx, id)
	if err != nil {
		return Product{}, err
	}
	if !p.IsActive {
		return Product{}, ErrNotFound
	}
	return p, nil
}

func (s *Service) Update(ctx context.Context, id, sellerID string, patch Patch) (Product, error) {
	if _, err := s.owned(ctx, id, sellerID); err != nil {
		return Product{}, err
	}

	if patch.Title != nil {
		title, err := validateTitle(*patch.Title)
		if err != nil {
			return Product{}, err
		}
		patch.Title = &title
	}
	if patch.Description != nil && len(*patch.Description) > maxDescription {
		return Product{}, invalid("description is too long (max %d)", maxDescription)
	}
	if patch.PriceCents != nil && *patch.PriceCents <= 0 {
		return Product{}, invalid("price_cents must be positive")
	}
	if patch.Stock != nil && *patch.Stock < 0 {
		return Product{}, invalid("stock must not be negative")
	}

	return s.repo.Update(ctx, id, patch)
}

// Deactivate takes a product off sale. It is a soft delete: old orders keep referencing the row.
func (s *Service) Deactivate(ctx context.Context, id, sellerID string) error {
	if _, err := s.owned(ctx, id, sellerID); err != nil {
		return err
	}
	inactive := false
	_, err := s.repo.Update(ctx, id, Patch{IsActive: &inactive})
	return err
}

// List returns one page and an opaque cursor for the next one ("" if this is the last page).
func (s *Service) List(ctx context.Context, f ListFilter, cursor string) ([]Product, string, error) {
	if f.SellerID != "" && !isUUID(f.SellerID) {
		return nil, "", invalid("seller_id must be a UUID")
	}
	if f.MinPrice != nil && f.MaxPrice != nil && *f.MinPrice > *f.MaxPrice {
		return nil, "", invalid("min_price must not exceed max_price")
	}

	switch {
	case f.Limit <= 0:
		f.Limit = defaultLimit
	case f.Limit > maxLimit:
		f.Limit = maxLimit
	}

	if cursor != "" {
		c, err := decodeCursor(cursor)
		if err != nil {
			return nil, "", err
		}
		f.After = c
	}

	// Ask for one extra row: if it exists, there is a next page.
	limit := f.Limit
	f.Limit = limit + 1

	items, err := s.repo.List(ctx, f)
	if err != nil {
		return nil, "", err
	}

	next := ""
	if len(items) > limit {
		items = items[:limit]
		next = encodeCursor(items[limit-1])
	}
	return items, next, nil
}

// owned loads the product and checks that it belongs to the seller.
func (s *Service) owned(ctx context.Context, id, sellerID string) (Product, error) {
	if !isUUID(id) {
		return Product{}, ErrNotFound
	}
	p, err := s.repo.GetByID(ctx, id)
	if err != nil {
		return Product{}, err
	}
	if p.SellerID != sellerID {
		return Product{}, ErrForbidden
	}
	return p, nil
}

func validateTitle(title string) (string, error) {
	title = strings.TrimSpace(title)
	if title == "" {
		return "", invalid("title is required")
	}
	if len(title) > maxTitleLen {
		return "", invalid("title is too long (max %d)", maxTitleLen)
	}
	return title, nil
}

func invalid(format string, args ...any) error {
	return fmt.Errorf("%w: %s", ErrInvalidInput, fmt.Sprintf(format, args...))
}

// The cursor is "<created_at in microseconds>|<id>" in base64url.
// Microseconds match the precision of Postgres timestamptz, so no rows are skipped or repeated.
func encodeCursor(p Product) string {
	raw := fmt.Sprintf("%d|%s", p.CreatedAt.UnixMicro(), p.ID)
	return base64.RawURLEncoding.EncodeToString([]byte(raw))
}

func decodeCursor(s string) (*Cursor, error) {
	raw, err := base64.RawURLEncoding.DecodeString(s)
	if err != nil {
		return nil, invalid("bad cursor")
	}
	micros, id, ok := strings.Cut(string(raw), "|")
	if !ok || !isUUID(id) {
		return nil, invalid("bad cursor")
	}
	n, err := strconv.ParseInt(micros, 10, 64)
	if err != nil {
		return nil, invalid("bad cursor")
	}
	return &Cursor{CreatedAt: time.UnixMicro(n).UTC(), ID: id}, nil
}
