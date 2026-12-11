package cart

import (
	"errors"
	"log/slog"
	"net/http"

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

type lineResponse struct {
	ProductID  string `json:"product_id"`
	Title      string `json:"title"`
	PriceCents int64  `json:"price_cents"`
	Quantity   int    `json:"quantity"`
	Available  bool   `json:"available"`
}

type viewResponse struct {
	Items      []lineResponse `json:"items"`
	TotalCents int64          `json:"total_cents"`
}

func toResponse(v View) viewResponse {
	resp := viewResponse{Items: make([]lineResponse, 0, len(v.Lines)), TotalCents: v.TotalCents}
	for _, l := range v.Lines {
		resp.Items = append(resp.Items, lineResponse{
			ProductID:  l.ProductID,
			Title:      l.Title,
			PriceCents: l.PriceCents,
			Quantity:   l.Quantity,
			Available:  l.Available,
		})
	}
	return resp
}

// Get: GET /cart
func (h *Handler) Get(w http.ResponseWriter, r *http.Request) {
	p, ok := auth.FromContext(r.Context())
	if !ok {
		httpx.WriteError(w, http.StatusUnauthorized, "not authenticated")
		return
	}
	h.respondWithCart(w, r, p.UserID)
}

// SetItem: PUT /cart/items/{productID}  body: {"quantity": 2}
func (h *Handler) SetItem(w http.ResponseWriter, r *http.Request) {
	p, ok := auth.FromContext(r.Context())
	if !ok {
		httpx.WriteError(w, http.StatusUnauthorized, "not authenticated")
		return
	}

	var req struct {
		Quantity int `json:"quantity"`
	}
	if err := httpx.DecodeJSON(w, r, &req); err != nil {
		httpx.WriteError(w, http.StatusBadRequest, "invalid JSON body")
		return
	}

	if err := h.svc.SetItem(r.Context(), p.UserID, chi.URLParam(r, "productID"), req.Quantity); err != nil {
		h.handleError(w, r, err)
		return
	}
	h.respondWithCart(w, r, p.UserID)
}

// RemoveItem: DELETE /cart/items/{productID}
func (h *Handler) RemoveItem(w http.ResponseWriter, r *http.Request) {
	p, ok := auth.FromContext(r.Context())
	if !ok {
		httpx.WriteError(w, http.StatusUnauthorized, "not authenticated")
		return
	}

	if err := h.svc.RemoveItem(r.Context(), p.UserID, chi.URLParam(r, "productID")); err != nil {
		h.handleError(w, r, err)
		return
	}
	h.respondWithCart(w, r, p.UserID)
}

// Clear: DELETE /cart
func (h *Handler) Clear(w http.ResponseWriter, r *http.Request) {
	p, ok := auth.FromContext(r.Context())
	if !ok {
		httpx.WriteError(w, http.StatusUnauthorized, "not authenticated")
		return
	}

	if err := h.svc.Clear(r.Context(), p.UserID); err != nil {
		h.handleError(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (h *Handler) respondWithCart(w http.ResponseWriter, r *http.Request, userID string) {
	v, err := h.svc.View(r.Context(), userID)
	if err != nil {
		h.handleError(w, r, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, toResponse(v))
}

func (h *Handler) handleError(w http.ResponseWriter, r *http.Request, err error) {
	switch {
	case errors.Is(err, ErrInvalidInput):
		httpx.WriteError(w, http.StatusBadRequest, err.Error())
	case errors.Is(err, ErrProductNotFound):
		httpx.WriteError(w, http.StatusNotFound, err.Error())
	default:
		slog.Error("cart: internal error", "err", err, "path", r.URL.Path)
		httpx.WriteError(w, http.StatusInternalServerError, "internal error")
	}
}
