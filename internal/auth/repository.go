package auth

import (
	"context"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
)

// Repository is what the service needs from storage.
// An interface lets us test the service without a real database.
type Repository interface {
	Create(ctx context.Context, email, passwordHash string, role Role) (User, error)
	GetByEmail(ctx context.Context, email string) (User, error)
}

type PgRepository struct {
	db *pgxpool.Pool
}

func NewPgRepository(db *pgxpool.Pool) *PgRepository {
	return &PgRepository{db: db}
}

const pgUniqueViolation = "23505"

func (r *PgRepository) Create(ctx context.Context, email, passwordHash string, role Role) (User, error) {
	u := User{Email: email, PasswordHash: passwordHash, Role: role}

	err := r.db.QueryRow(ctx, `
		INSERT INTO users (email, password_hash, role)
		VALUES ($1, $2, $3::user_role)
		RETURNING id::text, created_at`,
		email, passwordHash, string(role),
	).Scan(&u.ID, &u.CreatedAt)
	if err != nil {
		var pgErr *pgconn.PgError
		if errors.As(err, &pgErr) && pgErr.Code == pgUniqueViolation {
			return User{}, ErrEmailTaken
		}
		return User{}, fmt.Errorf("insert user: %w", err)
	}
	return u, nil
}

func (r *PgRepository) GetByEmail(ctx context.Context, email string) (User, error) {
	var u User
	var role string

	err := r.db.QueryRow(ctx, `
		SELECT id::text, email, password_hash, role::text, created_at
		FROM users
		WHERE email = $1`,
		email,
	).Scan(&u.ID, &u.Email, &u.PasswordHash, &role, &u.CreatedAt)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return User{}, ErrUserNotFound
		}
		return User{}, fmt.Errorf("select user: %w", err)
	}
	u.Role = Role(role)
	return u, nil
}
