package auth

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/go-chi/chi/v5"
)

func TestTokenExpiry(t *testing.T) {
	issuer := NewTokenManager("test-secret-test-secret-test-secret-1", time.Hour)
	token, err := issuer.Issue("user-1", RoleBuyer)
	if err != nil {
		t.Fatal(err)
	}

	later := NewTokenManager("test-secret-test-secret-test-secret-1", time.Hour)
	later.now = func() time.Time { return time.Now().Add(2 * time.Hour) }

	if _, err := later.Parse(token); !errors.Is(err, ErrInvalidToken) {
		t.Fatalf("err = %v, want ErrInvalidToken for expired token", err)
	}
}

func TestTokenWrongSecret(t *testing.T) {
	a := NewTokenManager("secret-a-secret-a-secret-a-secret-a", time.Hour)
	b := NewTokenManager("secret-b-secret-b-secret-b-secret-b", time.Hour)

	token, _ := a.Issue("user-1", RoleBuyer)
	if _, err := b.Parse(token); !errors.Is(err, ErrInvalidToken) {
		t.Fatalf("err = %v, want ErrInvalidToken", err)
	}
}

func TestMiddleware(t *testing.T) {
	tm := NewTokenManager("test-secret-test-secret-test-secret-1", time.Hour)
	buyerToken, _ := tm.Issue("buyer-1", RoleBuyer)
	sellerToken, _ := tm.Issue("seller-1", RoleSeller)

	ok := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusOK) })

	r := chi.NewRouter()
	r.Group(func(r chi.Router) {
		r.Use(Required(tm))
		r.Get("/private", ok)

		r.Group(func(r chi.Router) {
			r.Use(RequireRole(RoleSeller))
			r.Get("/sellers-only", ok)
		})
	})

	tests := []struct {
		name   string
		path   string
		header string
		want   int
	}{
		{"no header", "/private", "", http.StatusUnauthorized},
		{"wrong scheme", "/private", "Token " + buyerToken, http.StatusUnauthorized},
		{"garbage token", "/private", "Bearer abc.def.ghi", http.StatusUnauthorized},
		{"valid buyer", "/private", "Bearer " + buyerToken, http.StatusOK},
		{"buyer on seller route", "/sellers-only", "Bearer " + buyerToken, http.StatusForbidden},
		{"seller on seller route", "/sellers-only", "Bearer " + sellerToken, http.StatusOK},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			rec := httptest.NewRecorder()
			req := httptest.NewRequest(http.MethodGet, tt.path, nil)
			if tt.header != "" {
				req.Header.Set("Authorization", tt.header)
			}

			r.ServeHTTP(rec, req)

			if rec.Code != tt.want {
				t.Fatalf("status = %d, want %d", rec.Code, tt.want)
			}
		})
	}
}
