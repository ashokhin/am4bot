// Package storetest holds helpers shared by the integration tests of every
// package that needs a real Postgres database behind a store.Store.
//
// It deliberately does not import internal/store, so internal/store's own
// tests can use it too without an import cycle.
package storetest

import (
	"database/sql"
	"os"
	"testing"

	// registers the "pgx" driver with database/sql
	_ "github.com/jackc/pgx/v5/stdlib"
)

// DSNEnvVar names the environment variable holding the scratch database's
// connection string. Integration tests skip themselves when it is unset.
const DSNEnvVar = "TEST_DATABASE_URL"

// FreshDSN returns the scratch database's DSN after wiping everything in
// its public schema, so the caller's next store.Open re-applies every
// migration from scratch. It skips t when DSNEnvVar is unset.
//
// The whole schema is dropped and recreated instead of a hand-maintained
// list of tables, so adding a migration can never leave a stale table
// behind that makes the next run fail with "relation already exists".
// Never point DSNEnvVar at a database whose contents matter.
func FreshDSN(t testing.TB) string {
	t.Helper()

	dsn := os.Getenv(DSNEnvVar)
	if dsn == "" {
		t.Skip(DSNEnvVar + " not set, skipping integration test")
	}

	db, err := sql.Open("pgx", dsn)
	if err != nil {
		t.Fatalf("sql.Open() error = %v", err)
	}
	defer db.Close()

	if _, err := db.Exec(`DROP SCHEMA IF EXISTS public CASCADE; CREATE SCHEMA public`); err != nil {
		t.Fatalf("resetting schema: %v", err)
	}

	return dsn
}
