//go:build integration

package auth

import "golang.org/x/crypto/bcrypt"

// passwordHashCost is the lowest cost there is, for the integration tests
// only: they log in all the time, and under the race detector a hash of the
// real cost takes about a second. Nothing that is shipped is built with the
// "integration" tag.
const passwordHashCost = bcrypt.MinCost
