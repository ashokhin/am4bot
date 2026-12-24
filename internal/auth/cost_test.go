//go:build !integration

package auth

import (
	"testing"

	"golang.org/x/crypto/bcrypt"
)

// TestPasswordHashCostIsNotLowered checks that a regular build does not get
// the cheap hash meant for the integration tests.
func TestPasswordHashCostIsNotLowered(t *testing.T) {
	hash, err := HashPassword("correct horse battery staple")
	if err != nil {
		t.Fatalf("HashPassword() error = %v", err)
	}

	cost, err := bcrypt.Cost([]byte(hash))
	if err != nil {
		t.Fatalf("bcrypt.Cost() error = %v", err)
	}

	if cost < bcrypt.DefaultCost {
		t.Errorf("cost = %d, want at least %d", cost, bcrypt.DefaultCost)
	}
}
