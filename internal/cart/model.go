package cart

import "errors"

var (
	ErrInvalidInput    = errors.New("invalid input")
	ErrProductNotFound = errors.New("product not found")
)

// Item is what is stored in the cart: only the product and the quantity.
// Prices are read from the catalog at the moment of viewing or checkout.
type Item struct {
	ProductID string
	Quantity  int
}

type Line struct {
	ProductID  string
	Title      string
	PriceCents int64
	Quantity   int
	Available  bool // false if the product was removed from sale after being added
}

type View struct {
	Lines      []Line
	TotalCents int64
}
