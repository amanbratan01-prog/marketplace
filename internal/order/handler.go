package order

import (
	"errors"
	"log/slog"
	"net/http"
	"strconv"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/amanbratan01-prog/marketplace/internal/auth"
	"github.com/amanbratan01-prog/marketplace/internal/platform/httpx"
)

type Handler struct {
	svc *Service
}

func NewHandler(svc *Service) *Handler {
	return &Handler{svc: svc}
}

type itemResponse struct {
	ProductID  string `json:"product_id"`
	Quantity   int    `json:"quantity"`
	PriceCents int64  `json:"price_cents"`
}

type orderResponse struct {
	ID         string         `json:"id"`
	Status     string         `json:"status"`
	TotalCents int64          `json:"total_cents"`
	Items      []itemResponse `json:"items"`
	CreatedAt  time.Time      `json:"created_at"`
}

func toResponse(o Order) orderResponse {
	resp := orderResponse{
		ID:         o.ID,
		Status:     string(o.Status),
		TotalCents: o.TotalCents,
		Items:      make([]itemResponse, 0, len(o.Items)),
		CreatedAt:  o.CreatedAt,
	}
	for _, it := range o.Items {
		resp.Items = append(resp.Items, itemResponse{ProductID: it.ProductID, Quantity: it.Quantity, PriceCents: it.PriceCents})
	}
	return resp
}

// Checkout: POST /orders with header "Idempotency-Key: <unique string>".
// 201 for a new order, 200 when the key was already used (the same order is returned).
func (h *Handler) Checkout(w http.ResponseWriter, r *http.Request) {
	p, ok := auth.FromContext(r.Context())
	if !ok {
		httpx.WriteError(w, http.StatusUnauthorized, "not authenticated")
		return
	}

	o, created, err := h.svc.Checkout(r.Context(), p.UserID, r.Header.Get("Idempotency-Key"))
	if err != nil {
		h.handleError(w, r, err)
		return
	}

	status := http.StatusCreated
	if !created {
		status = http.StatusOK
	}
	httpx.WriteJSON(w, status, toResponse(o))
}

// List: GET /orders?limit=
func (h *Handler) List(w http.ResponseWriter, r *http.Request) {
	p, ok := auth.FromContext(r.Context())
	if !ok {
		httpx.WriteError(w, http.StatusUnauthorized, "not authenticated")
		return
	}

	limit := 0
	if v := r.URL.Query().Get("limit"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n <= 0 {
			httpx.WriteError(w, http.StatusBadRequest, "limit must be a positive integer")
			return
		}
		limit = n
	}

	orders, err := h.svc.List(r.Context(), p.UserID, limit)
	if err != nil {
		h.handleError(w, r, err)
		return
	}

	resp := make([]orderResponse, 0, len(orders))
	for _, o := range orders {
		resp = append(resp, toResponse(o))
	}
	httpx.WriteJSON(w, http.StatusOK, map[string]any{"items": resp})
}

// Get: GET /orders/{id}
func (h *Handler) Get(w http.ResponseWriter, r *http.Request) {
	p, ok := auth.FromContext(r.Context())
	if !ok {
		httpx.WriteError(w, http.StatusUnauthorized, "not authenticated")
		return
	}

	o, err := h.svc.Get(r.Context(), chi.URLParam(r, "id"), p.UserID)
	if err != nil {
		h.handleError(w, r, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, toResponse(o))
}

// Pay: POST /orders/{id}/pay (simulated payment)
func (h *Handler) Pay(w http.ResponseWriter, r *http.Request) {
	p, ok := auth.FromContext(r.Context())
	if !ok {
		httpx.WriteError(w, http.StatusUnauthorized, "not authenticated")
		return
	}

	o, err := h.svc.Pay(r.Context(), chi.URLParam(r, "id"), p.UserID)
	if err != nil {
		h.handleError(w, r, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, toResponse(o))
}

// Cancel: POST /orders/{id}/cancel (only while the order is unpaid)
func (h *Handler) Cancel(w http.ResponseWriter, r *http.Request) {
	p, ok := auth.FromContext(r.Context())
	if !ok {
		httpx.WriteError(w, http.StatusUnauthorized, "not authenticated")
		return
	}

	o, err := h.svc.Cancel(r.Context(), chi.URLParam(r, "id"), p.UserID)
	if err != nil {
		h.handleError(w, r, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, toResponse(o))
}

func (h *Handler) handleError(w http.ResponseWriter, r *http.Request, err error) {
	switch {
	case errors.Is(err, ErrInvalidInput), errors.Is(err, ErrEmptyCart):
		httpx.WriteError(w, http.StatusBadRequest, err.Error())
	case errors.Is(err, ErrNotFound):
		httpx.WriteError(w, http.StatusNotFound, err.Error())
	case errors.Is(err, ErrInsufficientStock),
		errors.Is(err, ErrProductUnavailable),
		errors.Is(err, ErrInvalidState):
		httpx.WriteError(w, http.StatusConflict, err.Error())
	default:
		slog.Error("order: internal error", "err", err, "path", r.URL.Path)
		httpx.WriteError(w, http.StatusInternalServerError, "internal error")
	}
}
