//go:build !integration

package auth

import "golang.org/x/crypto/bcrypt"

// passwordHashCost is the bcrypt cost of every password hash.
const passwordHashCost = bcrypt.DefaultCost
