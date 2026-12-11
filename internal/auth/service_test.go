package auth

import (
	"context"
	"errors"
	"fmt"
	"testing"

	"golang.org/x/crypto/bcrypt"
)

type fakeRepo struct {
	users map[string]User
}

func newFakeRepo() *fakeRepo { return &fakeRepo{users: map[string]User{}} }

func (f *fakeRepo) Create(_ context.Context, email, hash string, role Role) (User, error) {
	if _, ok := f.users[email]; ok {
		return User{}, ErrEmailTaken
	}
	u := User{ID: fmt.Sprintf("user-%d", len(f.users)+1), Email: email, PasswordHash: hash, Role: role}
	f.users[email] = u
	return u, nil
}

func (f *fakeRepo) GetByEmail(_ context.Context, email string) (User, error) {
	u, ok := f.users[email]
	if !ok {
		return User{}, ErrUserNotFound
	}
	return u, nil
}

func testService() (*Service, *TokenManager) {
	tm := NewTokenManager("test-secret-test-secret-test-secret-1", 0)
	tm.ttl = 3600e9 // 1h
	return newService(newFakeRepo(), tm, bcrypt.MinCost), tm
}

func TestRegister(t *testing.T) {
	ctx := context.Background()

	tests := []struct {
		name     string
		email    string
		password string
		role     Role
		wantErr  error
	}{
		{"ok buyer", "Buyer@Example.com", "password123", RoleBuyer, nil},
		{"ok seller", "seller@example.com", "password123", RoleSeller, nil},
		{"bad email", "not-an-email", "password123", RoleBuyer, ErrInvalidInput},
		{"email with display name", "Bob <bob@example.com>", "password123", RoleBuyer, ErrInvalidInput},
		{"short password", "a@example.com", "short", RoleBuyer, ErrInvalidInput},
		{"too long password", "a@example.com", string(make([]byte, 73)), RoleBuyer, ErrInvalidInput},
		{"unknown role", "a@example.com", "password123", Role("admin"), ErrInvalidInput},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			svc, _ := testService()
			u, err := svc.Register(ctx, tt.email, tt.password, tt.role)
			if !errors.Is(err, tt.wantErr) {
				t.Fatalf("err = %v, want %v", err, tt.wantErr)
			}
			if err == nil && u.PasswordHash == tt.password {
				t.Fatal("password stored in plain text")
			}
		})
	}
}

func TestRegisterDuplicateEmail(t *testing.T) {
	svc, _ := testService()
	ctx := context.Background()

	if _, err := svc.Register(ctx, "a@example.com", "password123", RoleBuyer); err != nil {
		t.Fatal(err)
	}
	// same email in a different case is still the same account
	_, err := svc.Register(ctx, "A@EXAMPLE.com", "password123", RoleBuyer)
	if !errors.Is(err, ErrEmailTaken) {
		t.Fatalf("err = %v, want ErrEmailTaken", err)
	}
}

func TestLogin(t *testing.T) {
	svc, tm := testService()
	ctx := context.Background()

	if _, err := svc.Register(ctx, "a@example.com", "password123", RoleSeller); err != nil {
		t.Fatal(err)
	}

	t.Run("ok", func(t *testing.T) {
		token, err := svc.Login(ctx, " A@example.com ", "password123")
		if err != nil {
			t.Fatal(err)
		}
		p, err := tm.Parse(token)
		if err != nil {
			t.Fatal(err)
		}
		if p.Role != RoleSeller || p.UserID == "" {
			t.Fatalf("unexpected principal: %+v", p)
		}
	})

	t.Run("wrong password", func(t *testing.T) {
		if _, err := svc.Login(ctx, "a@example.com", "wrong-password"); !errors.Is(err, ErrInvalidCredentials) {
			t.Fatalf("err = %v, want ErrInvalidCredentials", err)
		}
	})

	t.Run("unknown user gives the same error", func(t *testing.T) {
		if _, err := svc.Login(ctx, "nobody@example.com", "password123"); !errors.Is(err, ErrInvalidCredentials) {
			t.Fatalf("err = %v, want ErrInvalidCredentials", err)
		}
	})
}
