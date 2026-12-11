package order

import (
	"errors"
	"regexp"
	"time"
)

type Status string

const (
	StatusCreated   Status = "created"
	StatusPaid      Status = "paid"
	StatusShipped   Status = "shipped"
	StatusDelivered Status = "delivered"
	StatusCancelled Status = "cancelled"
)

var (
	ErrInvalidInput       = errors.New("invalid input")
	ErrNotFound           = errors.New("order not found")
	ErrEmptyCart          = errors.New("cart is empty")
	ErrInsufficientStock  = errors.New("insufficient stock")
	ErrProductUnavailable = errors.New("product unavailable")
	ErrInvalidState       = errors.New("order state does not allow this action")
)

// Item is a line of an order. PriceCents is a snapshot taken at purchase time.
type Item struct {
	ProductID  string
	Quantity   int
	PriceCents int64
}

type Order struct {
	ID         string
	BuyerID    string
	Status     Status
	TotalCents int64
	Items      []Item
	CreatedAt  time.Time
}

var uuidRe = regexp.MustCompile(`^[0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{12}$`)

func isUUID(s string) bool {
	return uuidRe.MatchString(s)
}
