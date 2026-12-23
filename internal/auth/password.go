// Package auth handles login-password hashing and session tokens for the
// multi-tenant control plane's own accounts - unrelated to the game
// account credentials stored (encrypted) on each node, which is
// internal/secrets' job instead.
package auth

import (
	"errors"
	"fmt"
	"sync"
	"unicode/utf8"

	"golang.org/x/crypto/bcrypt"
)

// HashPassword returns a bcrypt hash of plaintext, suitable for storing in
// users.password_hash. bcrypt's own per-hash random salt means hashing the
// same password twice yields different output - expected, not a bug.
func HashPassword(plaintext string) (string, error) {
	hash, err := bcrypt.GenerateFromPassword([]byte(plaintext), bcrypt.DefaultCost)
	if err != nil {
		return "", fmt.Errorf("auth: hashing password: %w", err)
	}

	return string(hash), nil
}

// VerifyPassword reports whether plaintext matches the given bcrypt hash.
// It never returns a useful error for a mismatch - only bad input (e.g. a
// corrupted hash) does - so callers should treat any error as "login
// failed" without echoing it back to the user.
func VerifyPassword(hash, plaintext string) bool {
	return bcrypt.CompareHashAndPassword([]byte(hash), []byte(plaintext)) == nil
}

// dummyPasswordHash is a bcrypt hash of a random value nobody knows, at
// the same cost HashPassword uses, so comparing against it costs exactly
// as much CPU time as checking a real account's password.
var dummyPasswordHash = sync.OnceValue(func() []byte {
	hash, err := bcrypt.GenerateFromPassword([]byte("am4bot timing-equalization dummy"), bcrypt.DefaultCost)
	if err != nil {
		// GenerateFromPassword only fails for an invalid cost or an
		// over-long password, neither of which can happen here.
		panic(fmt.Sprintf("auth: generating dummy password hash: %v", err))
	}

	return hash
})

// VerifyNoAccount spends the same time VerifyPassword spends on a real
// account, and always reports false. Login handlers call it when there is
// no usable account to check plaintext against (no such login, or a
// disabled one), so response timing can't tell a caller which logins
// exist.
func VerifyNoAccount(plaintext string) bool {
	_ = bcrypt.CompareHashAndPassword(dummyPasswordHash(), []byte(plaintext))

	return false
}

// MinPasswordLength is the fewest characters a new login password may
// have. Login attempts are rate-limited (see internal/api's LoginGuard),
// so length rather than composition rules is what keeps guessing out of
// reach.
const MinPasswordLength = 10

// MaxPasswordBytes is the longest password bcrypt can hash: it rejects
// anything longer outright.
const MaxPasswordBytes = 72

// ErrPasswordTooShort and ErrPasswordTooLong are ValidateNewPassword's
// errors, worded to be shown to the user as is.
var (
	ErrPasswordTooShort = fmt.Errorf("password must be at least %d characters", MinPasswordLength)
	ErrPasswordTooLong  = fmt.Errorf("password must be at most %d bytes", MaxPasswordBytes)
)

// ValidateNewPassword checks a password someone is about to set (not one
// being checked at login, where any input is simply compared).
func ValidateNewPassword(plaintext string) error {
	switch {
	case utf8.RuneCountInString(plaintext) < MinPasswordLength:
		return ErrPasswordTooShort
	case len(plaintext) > MaxPasswordBytes:
		return ErrPasswordTooLong
	default:
		return nil
	}
}

// IsPasswordPolicyError reports whether err came from ValidateNewPassword.
func IsPasswordPolicyError(err error) bool {
	return errors.Is(err, ErrPasswordTooShort) || errors.Is(err, ErrPasswordTooLong)
}
