package httpapi

import (
	"context"
	"net/http"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/go-chi/chi/v5/middleware"

	"github.com/amanbratan01-prog/marketplace/internal/auth"
	"github.com/amanbratan01-prog/marketplace/internal/cart"
	"github.com/amanbratan01-prog/marketplace/internal/order"
	"github.com/amanbratan01-prog/marketplace/internal/product"
)

// Pinger is implemented by *pgxpool.Pool; an interface keeps the router testable.
type Pinger interface {
	Ping(ctx context.Context) error
}

// Deps holds everything the router needs. A nil handler means "module not mounted".
type Deps struct {
	DB       Pinger
	Auth     *auth.Handler
	Tokens   *auth.TokenManager
	Products *product.Handler
	Cart     *cart.Handler
	Orders   *order.Handler
}

func NewRouter(d Deps) http.Handler {
	r := chi.NewRouter()

	r.Use(middleware.RequestID)
	r.Use(middleware.RealIP)
	r.Use(middleware.Logger)
	r.Use(middleware.Recoverer)
	r.Use(middleware.Timeout(30 * time.Second))

	r.Get("/health", healthHandler(d.DB))

	r.Route("/api/v1", func(r chi.Router) {
		if d.Auth != nil {
			// public
			r.Post("/auth/register", d.Auth.Register)
			r.Post("/auth/login", d.Auth.Login)

			// any authenticated user
			r.Group(func(r chi.Router) {
				r.Use(auth.Required(d.Tokens))
				r.Get("/me", d.Auth.Me)
			})
		}

		if d.Products != nil {
			// public catalog
			r.Get("/products", d.Products.List)
			r.Get("/products/{id}", d.Products.Get)

			// sellers only; ownership of a product is checked in the service
			r.Group(func(r chi.Router) {
				r.Use(auth.Required(d.Tokens))
				r.Use(auth.RequireRole(auth.RoleSeller))
				r.Post("/products", d.Products.Create)
				r.Patch("/products/{id}", d.Products.Update)
				r.Delete("/products/{id}", d.Products.Delete)
			})
		}

		// buyers only
		if d.Cart != nil || d.Orders != nil {
			r.Group(func(r chi.Router) {
				r.Use(auth.Required(d.Tokens))
				r.Use(auth.RequireRole(auth.RoleBuyer))

				if d.Cart != nil {
					r.Get("/cart", d.Cart.Get)
					r.Delete("/cart", d.Cart.Clear)
					r.Put("/cart/items/{productID}", d.Cart.SetItem)
					r.Delete("/cart/items/{productID}", d.Cart.RemoveItem)
				}
				if d.Orders != nil {
					r.Post("/orders", d.Orders.Checkout)
					r.Get("/orders", d.Orders.List)
					r.Get("/orders/{id}", d.Orders.Get)
					r.Post("/orders/{id}/pay", d.Orders.Pay)
					r.Post("/orders/{id}/cancel", d.Orders.Cancel)
				}
			})
		}
	})

	return r
}
