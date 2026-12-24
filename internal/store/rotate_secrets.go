package store

import (
	"context"
	"errors"
	"fmt"
	"time"
)

// ErrDatabaseInUse is returned by RotateSecrets while anything else is
// connected to the database.
var ErrDatabaseInUse = errors.New("store: the database has other connections")

// secretColumn is one column holding values encrypted with the master key.
type secretColumn struct {
	table, column string
}

// secretColumns is every such column. TestSecretColumnsAreComplete keeps it
// in step with the schema.
var secretColumns = []secretColumn{
	{"vpn_regions", "ovpn_config_enc"},
	{"vpn_provider_credentials", "vpn_username_enc"},
	{"vpn_provider_credentials", "vpn_password_enc"},
	{"nodes", "game_password_enc"},
	{"nodes", "config_token_enc"},
}

// RotateSecrets replaces every encrypted value with what reencrypt makes of
// it and returns how many there were. Either all of them change or, on any
// error, none.
//
// It refuses to run while anything else is connected: an apiserver still
// using the old key would keep writing values the new one can't read.
func (s *Store) RotateSecrets(ctx context.Context, reencrypt func(string) (string, error)) (int, error) {
	if err := s.waitToBeAlone(ctx); err != nil {
		return 0, err
	}

	tx, err := s.db.BeginTxx(ctx, nil)
	if err != nil {
		return 0, fmt.Errorf("beginning transaction: %w", err)
	}
	defer tx.Rollback() //nolint:errcheck // no-op if Commit already ran

	total := 0

	for _, c := range secretColumns {
		// keeps anything that connects in the meantime out
		if _, err := tx.ExecContext(ctx, `LOCK TABLE `+c.table+` IN ACCESS EXCLUSIVE MODE`); err != nil {
			return 0, fmt.Errorf("locking %s: %w", c.table, err)
		}

		var rows []struct {
			ID    int64  `db:"id"`
			Value string `db:"value"`
		}

		// an empty value is a secret that was never set
		if err := tx.SelectContext(ctx, &rows, fmt.Sprintf(
			`SELECT id, %[2]s AS value FROM %[1]s WHERE %[2]s <> '' ORDER BY id`, c.table, c.column)); err != nil {
			return 0, fmt.Errorf("reading %s.%s: %w", c.table, c.column, err)
		}

		for _, row := range rows {
			value, err := reencrypt(row.Value)
			if err != nil {
				return 0, fmt.Errorf("%s.%s of row %d: %w", c.table, c.column, row.ID, err)
			}

			if _, err := tx.ExecContext(ctx, fmt.Sprintf(
				`UPDATE %s SET %s = $2 WHERE id = $1`, c.table, c.column), row.ID, value); err != nil {
				return 0, fmt.Errorf("updating %s.%s: %w", c.table, c.column, err)
			}

			total++
		}
	}

	if err := tx.Commit(); err != nil {
		return 0, fmt.Errorf("committing: %w", err)
	}

	return total, nil
}

// waitToBeAlone returns ErrDatabaseInUse if other connections to the database
// stay open. One that has just been closed takes a moment to disappear.
func (s *Store) waitToBeAlone(ctx context.Context) error {
	const (
		attempts = 10
		interval = 300 * time.Millisecond
	)

	for attempt := 1; ; attempt++ {
		var others int
		if err := s.db.GetContext(ctx, &others, `
			SELECT count(*) FROM pg_stat_activity
			WHERE datname = current_database() AND backend_type = 'client backend' AND pid <> pg_backend_pid()
		`); err != nil {
			return fmt.Errorf("checking for other connections: %w", err)
		}

		if others == 0 {
			return nil
		}

		if attempt == attempts {
			return fmt.Errorf("%w (%d): stop apiserver and orchestrator first", ErrDatabaseInUse, others)
		}

		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(interval):
		}
	}
}
