package product

import (
	"errors"
	"regexp"
	"time"
)

var (
	ErrInvalidInput = errors.New("invalid input")
	ErrNotFound     = errors.New("product not found")
	ErrForbidden    = errors.New("not your product")
)

type Product struct {
	ID          string
	SellerID    string
	Title       string
	Description string
	PriceCents  int64
	Stock       int
	IsActive    bool
	CreatedAt   time.Time
}

type CreateInput struct {
	Title       string
	Description string
	PriceCents  int64
	Stock       int
}

// Patch is a partial update: nil fields are left unchanged.
type Patch struct {
	Title       *string
	Description *string
	PriceCents  *int64
	Stock       *int
	IsActive    *bool
}

// Cursor points to the last item of a page; the next page starts right after it.
type Cursor struct {
	CreatedAt time.Time
	ID        string
}

type ListFilter struct {
	Query    string // full-text search
	MinPrice *int64
	MaxPrice *int64
	SellerID string
	Limit    int
	After    *Cursor
}

var uuidRe = regexp.MustCompile(`^[0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{12}$`)

func isUUID(s string) bool {
	return uuidRe.MatchString(s)
}
