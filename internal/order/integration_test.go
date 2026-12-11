package order

import (
	"context"
	"errors"
	"fmt"
	"os"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
)

// These tests run against a real PostgreSQL with migrations applied.
// Set TEST_DATABASE_URL (preferably a separate database), e.g. via `make test-integration`.
// Without it they are skipped.

var seq atomic.Int64

type fixture struct {
	t        *testing.T
	pool     *pgxpool.Pool
	repo     *PgRepository
	users    []string
	products []string
}

func newFixture(t *testing.T) *fixture {
	t.Helper()

	dsn := os.Getenv("TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("TEST_DATABASE_URL is not set; skipping integration test")
	}
	pool, err := pgxpool.New(context.Background(), dsn)
	if err != nil {
		t.Fatalf("connect: %v", err)
	}

	f := &fixture{t: t, pool: pool, repo: NewPgRepository(pool)}
	t.Cleanup(f.cleanup)
	return f
}

func (f *fixture) cleanup() {
	ctx := context.Background()
	// order_items are removed by ON DELETE CASCADE
	_, _ = f.pool.Exec(ctx, `DELETE FROM orders WHERE buyer_id = ANY($1::text[]::uuid[])`, f.users)
	_, _ = f.pool.Exec(ctx, `DELETE FROM products WHERE id = ANY($1::text[]::uuid[])`, f.products)
	_, _ = f.pool.Exec(ctx, `DELETE FROM users WHERE id = ANY($1::text[]::uuid[])`, f.users)
	f.pool.Close()
}

func (f *fixture) user(role string) string {
	f.t.Helper()
	var id string
	email := fmt.Sprintf("it-%d-%d@test.local", time.Now().UnixNano(), seq.Add(1))
	err := f.pool.QueryRow(context.Background(), `
		INSERT INTO users (email, password_hash, role) VALUES ($1, 'x', $2::user_role)
		RETURNING id::text`, email, role).Scan(&id)
	if err != nil {
		f.t.Fatalf("seed user: %v", err)
	}
	f.users = append(f.users, id)
	return id
}

func (f *fixture) product(sellerID string, stock int, price int64) string {
	f.t.Helper()
	var id string
	err := f.pool.QueryRow(context.Background(), `
		INSERT INTO products (seller_id, title, price_cents, stock)
		VALUES ($1::uuid, 'Test product', $2, $3)
		RETURNING id::text`, sellerID, price, stock).Scan(&id)
	if err != nil {
		f.t.Fatalf("seed product: %v", err)
	}
	f.products = append(f.products, id)
	return id
}

func (f *fixture) stock(productID string) int {
	f.t.Helper()
	var n int
	if err := f.pool.QueryRow(context.Background(),
		`SELECT stock FROM products WHERE id = $1::uuid`, productID).Scan(&n); err != nil {
		f.t.Fatalf("read stock: %v", err)
	}
	return n
}

// Many buyers fight for the last item: exactly one must win, nobody may oversell.
func TestCheckoutLastItemRace(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()

	const buyers = 20
	seller := f.user("seller")
	prod := f.product(seller, 1, 1000)

	buyerIDs := make([]string, buyers)
	for i := range buyerIDs {
		buyerIDs[i] = f.user("buyer")
	}

	errs := make([]error, buyers)
	start := make(chan struct{})
	var wg sync.WaitGroup
	for i := 0; i < buyers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			_, _, errs[i] = f.repo.Create(ctx, buyerIDs[i], "race-key", []Item{{ProductID: prod, Quantity: 1}})
		}()
	}
	close(start)
	wg.Wait()

	wins := 0
	for i, err := range errs {
		switch {
		case err == nil:
			wins++
		case errors.Is(err, ErrInsufficientStock):
		default:
			t.Errorf("buyer %d: unexpected error: %v", i, err)
		}
	}
	if wins != 1 {
		t.Fatalf("successful orders = %d, want exactly 1", wins)
	}
	if got := f.stock(prod); got != 0 {
		t.Fatalf("stock = %d, want 0", got)
	}
}

// The same request sent many times at once (a double click, a client retry) creates one order.
func TestCheckoutIdempotencyUnderConcurrency(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()

	const attempts = 10
	seller, buyer := f.user("seller"), f.user("buyer")
	prod := f.product(seller, 10, 500)

	orderIDs := make([]string, attempts)
	created := make([]bool, attempts)
	errs := make([]error, attempts)
	start := make(chan struct{})
	var wg sync.WaitGroup
	for i := 0; i < attempts; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			var o Order
			o, created[i], errs[i] = f.repo.Create(ctx, buyer, "same-key", []Item{{ProductID: prod, Quantity: 1}})
			orderIDs[i] = o.ID
		}()
	}
	close(start)
	wg.Wait()

	newOrders := 0
	for i := range errs {
		if errs[i] != nil {
			t.Fatalf("attempt %d failed: %v", i, errs[i])
		}
		if orderIDs[i] != orderIDs[0] {
			t.Fatalf("attempt %d returned another order: %s vs %s", i, orderIDs[i], orderIDs[0])
		}
		if created[i] {
			newOrders++
		}
	}
	if newOrders != 1 {
		t.Fatalf("created = %d, want exactly 1", newOrders)
	}
	if got := f.stock(prod); got != 9 {
		t.Fatalf("stock = %d, want 9 (stock must be decreased once)", got)
	}
}

func TestCancelReturnsStock(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()

	seller, buyer, stranger := f.user("seller"), f.user("buyer"), f.user("buyer")
	prod := f.product(seller, 5, 1000)

	o, _, err := f.repo.Create(ctx, buyer, "k1", []Item{{ProductID: prod, Quantity: 3}})
	if err != nil {
		t.Fatal(err)
	}
	if o.TotalCents != 3000 {
		t.Fatalf("total = %d, want 3000", o.TotalCents)
	}
	if got := f.stock(prod); got != 2 {
		t.Fatalf("stock after order = %d, want 2", got)
	}

	if _, err := f.repo.Cancel(ctx, o.ID, stranger); !errors.Is(err, ErrNotFound) {
		t.Fatalf("foreign cancel: err = %v, want ErrNotFound", err)
	}

	cancelled, err := f.repo.Cancel(ctx, o.ID, buyer)
	if err != nil {
		t.Fatal(err)
	}
	if cancelled.Status != StatusCancelled {
		t.Fatalf("status = %s, want cancelled", cancelled.Status)
	}
	if got := f.stock(prod); got != 5 {
		t.Fatalf("stock after cancel = %d, want 5", got)
	}

	if _, err := f.repo.Cancel(ctx, o.ID, buyer); !errors.Is(err, ErrInvalidState) {
		t.Fatalf("second cancel: err = %v, want ErrInvalidState (stock must not be returned twice)", err)
	}
	if got := f.stock(prod); got != 5 {
		t.Fatalf("stock after second cancel = %d, want 5", got)
	}
}

func TestPaidOrderCannotBeCancelled(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()

	seller, buyer := f.user("seller"), f.user("buyer")
	prod := f.product(seller, 5, 1000)

	o, _, err := f.repo.Create(ctx, buyer, "k1", []Item{{ProductID: prod, Quantity: 1}})
	if err != nil {
		t.Fatal(err)
	}
	paid, err := f.repo.MarkPaid(ctx, o.ID, buyer)
	if err != nil {
		t.Fatal(err)
	}
	if paid.Status != StatusPaid {
		t.Fatalf("status = %s, want paid", paid.Status)
	}
	if _, err := f.repo.Cancel(ctx, o.ID, buyer); !errors.Is(err, ErrInvalidState) {
		t.Fatalf("err = %v, want ErrInvalidState", err)
	}
	if got := f.stock(prod); got != 4 {
		t.Fatalf("stock = %d, want 4", got)
	}
}

// What the background worker does: an old unpaid order is cancelled, a paid one is not.
func TestCancelExpired(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()

	seller, buyer := f.user("seller"), f.user("buyer")
	prod := f.product(seller, 10, 1000)

	unpaid, _, err := f.repo.Create(ctx, buyer, "unpaid", []Item{{ProductID: prod, Quantity: 2}})
	if err != nil {
		t.Fatal(err)
	}
	paid, _, err := f.repo.Create(ctx, buyer, "paid", []Item{{ProductID: prod, Quantity: 3}})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.repo.MarkPaid(ctx, paid.ID, buyer); err != nil {
		t.Fatal(err)
	}
	if got := f.stock(prod); got != 5 {
		t.Fatalf("stock = %d, want 5", got)
	}

	// make both orders look one hour old
	if _, err := f.pool.Exec(ctx,
		`UPDATE orders SET created_at = now() - interval '1 hour' WHERE id = ANY($1::text[]::uuid[])`,
		[]string{unpaid.ID, paid.ID}); err != nil {
		t.Fatal(err)
	}

	if _, err := f.repo.CancelExpired(ctx, time.Now().Add(-30*time.Minute), 100); err != nil {
		t.Fatal(err)
	}

	got, err := f.repo.Get(ctx, unpaid.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.Status != StatusCancelled {
		t.Fatalf("unpaid order status = %s, want cancelled", got.Status)
	}
	got, err = f.repo.Get(ctx, paid.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.Status != StatusPaid {
		t.Fatalf("paid order status = %s, want paid (the worker must not touch it)", got.Status)
	}
	if s := f.stock(prod); s != 7 {
		t.Fatalf("stock = %d, want 7 (only the unpaid order's 2 items return)", s)
	}
}
