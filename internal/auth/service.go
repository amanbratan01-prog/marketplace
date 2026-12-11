package auth

import (
	"context"
	"errors"
	"fmt"
	"net/mail"
	"strings"

	"golang.org/x/crypto/bcrypt"
)

const (
	minPasswordLen = 8
	maxPasswordLen = 72 // bcrypt ignores everything after 72 bytes
)

type Service struct {
	repo      Repository
	tokens    *TokenManager
	cost      int
	dummyHash []byte // compared when the user doesn't exist, so response time doesn't reveal it
}

func NewService(repo Repository, tokens *TokenManager) *Service {
	return newService(repo, tokens, bcrypt.DefaultCost)
}

func newService(repo Repository, tokens *TokenManager, cost int) *Service {
	dummy, _ := bcrypt.GenerateFromPassword([]byte("dummy-password"), cost) // only fails for >72 byte input
	return &Service{repo: repo, tokens: tokens, cost: cost, dummyHash: dummy}
}

func (s *Service) Register(ctx context.Context, email, password string, role Role) (User, error) {
	email, err := normalizeEmail(email)
	if err != nil {
		return User{}, err
	}
	if n := len(password); n < minPasswordLen || n > maxPasswordLen {
		return User{}, fmt.Errorf("%w: password must be %d-%d bytes", ErrInvalidInput, minPasswordLen, maxPasswordLen)
	}
	if !role.Valid() {
		return User{}, fmt.Errorf("%w: role must be %q or %q", ErrInvalidInput, RoleBuyer, RoleSeller)
	}

	hash, err := bcrypt.GenerateFromPassword([]byte(password), s.cost)
	if err != nil {
		return User{}, fmt.Errorf("hash password: %w", err)
	}

	return s.repo.Create(ctx, email, string(hash), role)
}

// Login returns a signed access token.
func (s *Service) Login(ctx context.Context, email, password string) (string, error) {
	email = strings.ToLower(strings.TrimSpace(email))

	u, err := s.repo.GetByEmail(ctx, email)
	if errors.Is(err, ErrUserNotFound) {
		_ = bcrypt.CompareHashAndPassword(s.dummyHash, []byte(password))
		return "", ErrInvalidCredentials
	}
	if err != nil {
		return "", err
	}

	if err := bcrypt.CompareHashAndPassword([]byte(u.PasswordHash), []byte(password)); err != nil {
		return "", ErrInvalidCredentials
	}

	return s.tokens.Issue(u.ID, u.Role)
}

func normalizeEmail(email string) (string, error) {
	email = strings.ToLower(strings.TrimSpace(email))
	addr, err := mail.ParseAddress(email)
	// the Address != email check rejects forms like "Name <a@b.c>"
	if err != nil || addr.Address != email {
		return "", fmt.Errorf("%w: invalid email", ErrInvalidInput)
	}
	return email, nil
}
