package auth

import (
	"testing"

	"golang.org/x/crypto/bcrypt"
)

func TestHashAndVerifyPasswordRoundTrip(t *testing.T) {
	hash, err := HashPassword("correct horse battery staple")
	if err != nil {
		t.Fatalf("HashPassword() error = %v", err)
	}

	if !VerifyPassword(hash, "correct horse battery staple") {
		t.Fatal("VerifyPassword() = false for the correct password, want true")
	}
}

func TestVerifyPasswordRejectsWrongPassword(t *testing.T) {
	hash, err := HashPassword("correct horse battery staple")
	if err != nil {
		t.Fatalf("HashPassword() error = %v", err)
	}

	if VerifyPassword(hash, "wrong password") {
		t.Fatal("VerifyPassword() = true for the wrong password, want false")
	}
}

func TestHashPasswordIsNotDeterministic(t *testing.T) {
	a, err := HashPassword("same password")
	if err != nil {
		t.Fatalf("HashPassword() error = %v", err)
	}

	b, err := HashPassword("same password")
	if err != nil {
		t.Fatalf("HashPassword() error = %v", err)
	}

	if a == b {
		t.Fatal("HashPassword() produced identical hashes for two calls; salt not applied")
	}
}

func TestVerifyNoAccountMatchesRealVerifyCost(t *testing.T) {
	if VerifyNoAccount("anything") {
		t.Fatal("VerifyNoAccount() = true, want always false")
	}

	cost, err := bcrypt.Cost(dummyPasswordHash())
	if err != nil {
		t.Fatalf("bcrypt.Cost(dummy) error = %v", err)
	}

	realHash, err := HashPassword("x")
	if err != nil {
		t.Fatalf("HashPassword() error = %v", err)
	}

	realCost, err := bcrypt.Cost([]byte(realHash))
	if err != nil {
		t.Fatalf("bcrypt.Cost(real) error = %v", err)
	}

	if cost != realCost {
		t.Fatalf("dummy hash cost = %d, real hash cost = %d; timings would differ", cost, realCost)
	}
}
