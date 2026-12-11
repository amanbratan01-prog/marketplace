package order

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

type Repository interface {
	// Create places an order atomically. created is false when an order with the same
	// idempotency key already existed (the existing order is returned, nothing is changed).
	Create(ctx context.Context, buyerID, key string, items []Item) (o Order, created bool, err error)
	GetByIdempotencyKey(ctx context.Context, buyerID, key string) (Order, error)
	Get(ctx context.Context, id string) (Order, error)
	ListByBuyer(ctx context.Context, buyerID string, limit int) ([]Order, error)
	MarkPaid(ctx context.Context, id, buyerID string) (Order, error)
	Cancel(ctx context.Context, id, buyerID string) (Order, error)
	// CancelExpired cancels unpaid orders created before olderThan and returns the stock.
	CancelExpired(ctx context.Context, olderThan time.Time, batch int) (int, error)
}

type PgRepository struct {
	db *pgxpool.Pool
}

func NewPgRepository(db *pgxpool.Pool) *PgRepository {
	return &PgRepository{db: db}
}

// querier is satisfied by both *pgxpool.Pool and pgx.Tx.
type querier interface {
	Query(ctx context.Context, sql string, args ...any) (pgx.Rows, error)
	QueryRow(ctx context.Context, sql string, args ...any) pgx.Row
}

const orderColumns = `id::text, buyer_id::text, status::text, total_cents, created_at`

type lockedProduct struct {
	price  int64
	stock  int
	active bool
}

// Create is the core of the marketplace. In ONE transaction it:
//  1. takes an advisory lock on (buyer, idempotency key), so retries of the same request
//     are executed one after another and the second one sees the first one's order;
//  2. locks the product rows with SELECT ... FOR UPDATE (always ordered by id, so two
//     checkouts can't deadlock), which makes concurrent buyers queue up for the last item;
//  3. checks stock, decrements it, and writes the order with a price snapshot.
func (r *PgRepository) Create(ctx context.Context, buyerID, key string, items []Item) (Order, bool, error) {
	if len(items) == 0 {
		return Order{}, false, fmt.Errorf("%w: no items", ErrInvalidInput)
	}
	seen := make(map[string]struct{}, len(items))
	ids := make([]string, 0, len(items))
	for _, it := range items {
		if _, dup := seen[it.ProductID]; dup || it.Quantity < 1 {
			return Order{}, false, fmt.Errorf("%w: duplicate product or bad quantity", ErrInvalidInput)
		}
		seen[it.ProductID] = struct{}{}
		ids = append(ids, it.ProductID)
	}

	tx, err := r.db.Begin(ctx)
	if err != nil {
		return Order{}, false, fmt.Errorf("begin tx: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }() // no-op after a successful commit

	if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtext($1))`, buyerID+":"+key); err != nil {
		return Order{}, false, fmt.Errorf("advisory lock: %w", err)
	}

	existing, err := getOrder(ctx, tx,
		`SELECT `+orderColumns+` FROM orders WHERE buyer_id = $1::uuid AND idempotency_key = $2`, buyerID, key)
	switch {
	case err == nil:
		return existing, false, nil
	case !errors.Is(err, ErrNotFound):
		return Order{}, false, err
	}

	rows, err := tx.Query(ctx, `
		SELECT id::text, price_cents, stock, is_active
		FROM products
		WHERE id = ANY($1::text[]::uuid[])
		ORDER BY id
		FOR UPDATE`, ids)
	if err != nil {
		return Order{}, false, fmt.Errorf("lock products: %w", err)
	}
	locked := make(map[string]lockedProduct, len(ids))
	for rows.Next() {
		var id string
		var p lockedProduct
		if err := rows.Scan(&id, &p.price, &p.stock, &p.active); err != nil {
			rows.Close()
			return Order{}, false, fmt.Errorf("scan product: %w", err)
		}
		locked[id] = p
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return Order{}, false, fmt.Errorf("lock products: %w", err)
	}

	final := make([]Item, 0, len(items))
	var total int64
	for _, it := range items {
		p, ok := locked[it.ProductID]
		if !ok || !p.active {
			return Order{}, false, fmt.Errorf("%w: %s", ErrProductUnavailable, it.ProductID)
		}
		if p.stock < it.Quantity {
			return Order{}, false, fmt.Errorf("%w: product %s has %d left, requested %d",
				ErrInsufficientStock, it.ProductID, p.stock, it.Quantity)
		}
		final = append(final, Item{ProductID: it.ProductID, Quantity: it.Quantity, PriceCents: p.price})
		total += p.price * int64(it.Quantity)
	}

	o := Order{BuyerID: buyerID, Status: StatusCreated, TotalCents: total, Items: final}
	err = tx.QueryRow(ctx, `
		INSERT INTO orders (buyer_id, total_cents, idempotency_key)
		VALUES ($1::uuid, $2, $3)
		RETURNING id::text, created_at`,
		buyerID, total, key).Scan(&o.ID, &o.CreatedAt)
	if err != nil {
		return Order{}, false, fmt.Errorf("insert order: %w", err)
	}

	for _, it := range final {
		if _, err := tx.Exec(ctx,
			`UPDATE products SET stock = stock - $2 WHERE id = $1::uuid`, it.ProductID, it.Quantity); err != nil {
			return Order{}, false, fmt.Errorf("decrease stock: %w", err)
		}
		if _, err := tx.Exec(ctx, `
			INSERT INTO order_items (order_id, product_id, quantity, price_cents)
			VALUES ($1::uuid, $2::uuid, $3, $4)`,
			o.ID, it.ProductID, it.Quantity, it.PriceCents); err != nil {
			return Order{}, false, fmt.Errorf("insert order item: %w", err)
		}
	}

	if err := tx.Commit(ctx); err != nil {
		return Order{}, false, fmt.Errorf("commit: %w", err)
	}
	return o, true, nil
}

func (r *PgRepository) GetByIdempotencyKey(ctx context.Context, buyerID, key string) (Order, error) {
	return getOrder(ctx, r.db,
		`SELECT `+orderColumns+` FROM orders WHERE buyer_id = $1::uuid AND idempotency_key = $2`, buyerID, key)
}

func (r *PgRepository) Get(ctx context.Context, id string) (Order, error) {
	return getOrder(ctx, r.db, `SELECT `+orderColumns+` FROM orders WHERE id = $1::uuid`, id)
}

// ListByBuyer returns the buyer's orders, newest first, without items (a summary list).
func (r *PgRepository) ListByBuyer(ctx context.Context, buyerID string, limit int) ([]Order, error) {
	rows, err := r.db.Query(ctx, `
		SELECT `+orderColumns+` FROM orders
		WHERE buyer_id = $1::uuid
		ORDER BY created_at DESC, id DESC
		LIMIT $2`, buyerID, limit)
	if err != nil {
		return nil, fmt.Errorf("list orders: %w", err)
	}
	defer rows.Close()

	var out []Order
	for rows.Next() {
		var o Order
		var status string
		if err := rows.Scan(&o.ID, &o.BuyerID, &status, &o.TotalCents, &o.CreatedAt); err != nil {
			return nil, fmt.Errorf("scan order: %w", err)
		}
		o.Status = Status(status)
		out = append(out, o)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("list orders: %w", err)
	}
	return out, nil
}

// MarkPaid simulates a successful payment: created -> paid.
func (r *PgRepository) MarkPaid(ctx context.Context, id, buyerID string) (Order, error) {
	tx, err := r.db.Begin(ctx)
	if err != nil {
		return Order{}, fmt.Errorf("begin tx: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	owner, status, err := lockOrder(ctx, tx, id)
	if err != nil {
		return Order{}, err
	}
	if owner != buyerID {
		return Order{}, ErrNotFound // don't reveal other people's orders
	}
	if status != StatusCreated {
		return Order{}, ErrInvalidState
	}

	if _, err := tx.Exec(ctx, `UPDATE orders SET status = 'paid' WHERE id = $1::uuid`, id); err != nil {
		return Order{}, fmt.Errorf("mark paid: %w", err)
	}
	if err := tx.Commit(ctx); err != nil {
		return Order{}, fmt.Errorf("commit: %w", err)
	}
	return r.Get(ctx, id)
}

func (r *PgRepository) Cancel(ctx context.Context, id, buyerID string) (Order, error) {
	if err := r.cancelTx(ctx, id, buyerID, false); err != nil {
		return Order{}, err
	}
	return r.Get(ctx, id)
}

func (r *PgRepository) CancelExpired(ctx context.Context, olderThan time.Time, batch int) (int, error) {
	rows, err := r.db.Query(ctx, `
		SELECT id::text FROM orders
		WHERE status = 'created' AND created_at < $1
		ORDER BY created_at
		LIMIT $2`, olderThan, batch)
	if err != nil {
		return 0, fmt.Errorf("find expired orders: %w", err)
	}
	var ids []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			rows.Close()
			return 0, fmt.Errorf("scan order id: %w", err)
		}
		ids = append(ids, id)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return 0, fmt.Errorf("find expired orders: %w", err)
	}

	cancelled := 0
	var errs []error
	for _, id := range ids {
		// Each order has its own transaction: one failure doesn't block the others.
		switch err := r.cancelTx(ctx, id, "", true); {
		case err == nil:
			cancelled++
		case errors.Is(err, ErrInvalidState), errors.Is(err, ErrNotFound):
			// someone paid or cancelled it between our SELECT and the lock: nothing to do
		default:
			errs = append(errs, err)
		}
	}
	return cancelled, errors.Join(errs...)
}

// cancelTx locks the order, re-checks its status under the lock (so it can't race with
// payment), returns the stock and marks the order cancelled.
// system=true skips the owner check (used by the background worker).
func (r *PgRepository) cancelTx(ctx context.Context, id, buyerID string, system bool) error {
	tx, err := r.db.Begin(ctx)
	if err != nil {
		return fmt.Errorf("begin tx: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	owner, status, err := lockOrder(ctx, tx, id)
	if err != nil {
		return err
	}
	if !system && owner != buyerID {
		return ErrNotFound
	}
	if status != StatusCreated {
		return ErrInvalidState
	}

	if _, err := tx.Exec(ctx, `
		UPDATE products p SET stock = p.stock + oi.quantity
		FROM order_items oi
		WHERE oi.order_id = $1::uuid AND p.id = oi.product_id`, id); err != nil {
		return fmt.Errorf("return stock: %w", err)
	}
	if _, err := tx.Exec(ctx, `UPDATE orders SET status = 'cancelled' WHERE id = $1::uuid`, id); err != nil {
		return fmt.Errorf("mark cancelled: %w", err)
	}
	if err := tx.Commit(ctx); err != nil {
		return fmt.Errorf("commit: %w", err)
	}
	return nil
}

func lockOrder(ctx context.Context, tx pgx.Tx, id string) (buyerID string, status Status, err error) {
	var s string
	err = tx.QueryRow(ctx,
		`SELECT buyer_id::text, status::text FROM orders WHERE id = $1::uuid FOR UPDATE`, id).Scan(&buyerID, &s)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", "", ErrNotFound
	}
	if err != nil {
		return "", "", fmt.Errorf("lock order: %w", err)
	}
	return buyerID, Status(s), nil
}

func getOrder(ctx context.Context, q querier, query string, args ...any) (Order, error) {
	var o Order
	var status string
	err := q.QueryRow(ctx, query, args...).Scan(&o.ID, &o.BuyerID, &status, &o.TotalCents, &o.CreatedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return Order{}, ErrNotFound
	}
	if err != nil {
		return Order{}, fmt.Errorf("select order: %w", err)
	}
	o.Status = Status(status)

	o.Items, err = loadItems(ctx, q, o.ID)
	if err != nil {
		return Order{}, err
	}
	return o, nil
}

func loadItems(ctx context.Context, q querier, orderID string) ([]Item, error) {
	rows, err := q.Query(ctx, `
		SELECT product_id::text, quantity, price_cents
		FROM order_items
		WHERE order_id = $1::uuid
		ORDER BY product_id`, orderID)
	if err != nil {
		return nil, fmt.Errorf("select order items: %w", err)
	}
	defer rows.Close()

	var items []Item
	for rows.Next() {
		var it Item
		if err := rows.Scan(&it.ProductID, &it.Quantity, &it.PriceCents); err != nil {
			return nil, fmt.Errorf("scan order item: %w", err)
		}
		items = append(items, it)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("select order items: %w", err)
	}
	return items, nil
}
