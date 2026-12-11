package product

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

type Repository interface {
	Create(ctx context.Context, p Product) (Product, error)
	GetByID(ctx context.Context, id string) (Product, error)
	Update(ctx context.Context, id string, patch Patch) (Product, error)
	List(ctx context.Context, f ListFilter) ([]Product, error)
}

type PgRepository struct {
	db *pgxpool.Pool
}

func NewPgRepository(db *pgxpool.Pool) *PgRepository {
	return &PgRepository{db: db}
}

const columns = `id::text, seller_id::text, title, description, price_cents, stock, is_active, created_at`

// scanner is satisfied by both pgx.Row and pgx.Rows.
type scanner interface {
	Scan(dest ...any) error
}

func scanProduct(s scanner) (Product, error) {
	var p Product
	err := s.Scan(&p.ID, &p.SellerID, &p.Title, &p.Description, &p.PriceCents, &p.Stock, &p.IsActive, &p.CreatedAt)
	return p, err
}

func (r *PgRepository) Create(ctx context.Context, p Product) (Product, error) {
	row := r.db.QueryRow(ctx, `
		INSERT INTO products (seller_id, title, description, price_cents, stock, is_active)
		VALUES ($1::uuid, $2, $3, $4, $5, $6)
		RETURNING `+columns,
		p.SellerID, p.Title, p.Description, p.PriceCents, p.Stock, p.IsActive)

	created, err := scanProduct(row)
	if err != nil {
		return Product{}, fmt.Errorf("insert product: %w", err)
	}
	return created, nil
}

func (r *PgRepository) GetByID(ctx context.Context, id string) (Product, error) {
	row := r.db.QueryRow(ctx, `SELECT `+columns+` FROM products WHERE id = $1::uuid`, id)

	p, err := scanProduct(row)
	if errors.Is(err, pgx.ErrNoRows) {
		return Product{}, ErrNotFound
	}
	if err != nil {
		return Product{}, fmt.Errorf("select product: %w", err)
	}
	return p, nil
}

// Update applies only the non-nil fields of the patch (COALESCE keeps the old value for NULL).
func (r *PgRepository) Update(ctx context.Context, id string, patch Patch) (Product, error) {
	row := r.db.QueryRow(ctx, `
		UPDATE products SET
			title       = COALESCE($2, title),
			description = COALESCE($3, description),
			price_cents = COALESCE($4, price_cents),
			stock       = COALESCE($5, stock),
			is_active   = COALESCE($6, is_active)
		WHERE id = $1::uuid
		RETURNING `+columns,
		id, patch.Title, patch.Description, patch.PriceCents, patch.Stock, patch.IsActive)

	p, err := scanProduct(row)
	if errors.Is(err, pgx.ErrNoRows) {
		return Product{}, ErrNotFound
	}
	if err != nil {
		return Product{}, fmt.Errorf("update product: %w", err)
	}
	return p, nil
}

// List returns active products, newest first. Pagination is keyset-based
// (created_at, id), so it stays fast and stable on large tables, unlike OFFSET.
func (r *PgRepository) List(ctx context.Context, f ListFilter) ([]Product, error) {
	where := []string{"is_active"}
	var args []any

	add := func(cond string, v any) {
		args = append(args, v)
		where = append(where, strings.ReplaceAll(cond, "?", fmt.Sprintf("$%d", len(args))))
	}

	if f.Query != "" {
		add("search @@ plainto_tsquery('simple', ?)", f.Query)
	}
	if f.MinPrice != nil {
		add("price_cents >= ?", *f.MinPrice)
	}
	if f.MaxPrice != nil {
		add("price_cents <= ?", *f.MaxPrice)
	}
	if f.SellerID != "" {
		add("seller_id = ?::uuid", f.SellerID)
	}
	if f.After != nil {
		args = append(args, f.After.CreatedAt, f.After.ID)
		n := len(args)
		where = append(where, fmt.Sprintf("(created_at, id) < ($%d, $%d::uuid)", n-1, n))
	}

	args = append(args, f.Limit)
	query := fmt.Sprintf(
		`SELECT %s FROM products WHERE %s ORDER BY created_at DESC, id DESC LIMIT $%d`,
		columns, strings.Join(where, " AND "), len(args))

	rows, err := r.db.Query(ctx, query, args...)
	if err != nil {
		return nil, fmt.Errorf("list products: %w", err)
	}
	defer rows.Close()

	var out []Product
	for rows.Next() {
		p, err := scanProduct(rows)
		if err != nil {
			return nil, fmt.Errorf("scan product: %w", err)
		}
		out = append(out, p)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("list products: %w", err)
	}
	return out, nil
}
