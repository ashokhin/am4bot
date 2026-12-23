//go:build integration

package main

import (
	"context"
	"errors"
	"testing"

	"github.com/ashokhin/am4bot/internal/auth"
	"github.com/ashokhin/am4bot/internal/store"
	"github.com/ashokhin/am4bot/internal/store/storetest"
)

func testStore(t *testing.T) *store.Store {
	t.Helper()

	dsn := storetest.FreshDSN(t)

	st, err := store.Open(context.Background(), dsn)
	if err != nil {
		t.Fatalf("store.Open() error = %v", err)
	}
	t.Cleanup(func() { st.Close() })

	return st
}

func TestEnsureBootstrapAdminCreatesOneOnAnEmptyDatabase(t *testing.T) {
	st := testStore(t)
	ctx := context.Background()

	password, err := ensureBootstrapAdmin(ctx, st)
	if err != nil {
		t.Fatalf("ensureBootstrapAdmin() error = %v", err)
	}

	if err := auth.ValidateNewPassword(password); err != nil {
		t.Fatalf("generated password %q is not a valid password: %v", password, err)
	}

	u, err := st.GetUserByLogin(ctx, bootstrapAdminLogin)
	if err != nil {
		t.Fatalf("GetUserByLogin() error = %v", err)
	}
	if !u.IsAdmin {
		t.Fatal("bootstrap account is not an admin")
	}
	if !u.MustChangePassword {
		t.Fatal("bootstrap account does not require a password change")
	}
	if !auth.VerifyPassword(u.PasswordHash, password) {
		t.Fatal("bootstrap account's password does not verify against the returned one")
	}
	if auth.VerifyPassword(u.PasswordHash, "admin") {
		t.Fatal("bootstrap account still accepts the old well-known password")
	}
}

func TestEnsureBootstrapAdminIsANoOpOnceAnyUserExists(t *testing.T) {
	st := testStore(t)
	ctx := context.Background()

	hash, err := auth.HashPassword("whatever123")
	if err != nil {
		t.Fatalf("HashPassword() error = %v", err)
	}
	if _, err := st.CreateUser(ctx, "someone", hash, false); err != nil {
		t.Fatalf("CreateUser() error = %v", err)
	}

	password, err := ensureBootstrapAdmin(ctx, st)
	if err != nil {
		t.Fatalf("ensureBootstrapAdmin() error = %v", err)
	}
	if password != "" {
		t.Fatalf("ensureBootstrapAdmin() returned a password %q without creating an account", password)
	}

	if _, err := st.GetUserByLogin(ctx, bootstrapAdminLogin); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("expected no bootstrap admin to have been created, GetUserByLogin() error = %v", err)
	}
}
