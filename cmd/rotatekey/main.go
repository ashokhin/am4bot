// Command rotatekey re-encrypts every secret in the control plane's database
// (game passwords, VPN credentials and configs, nodes' tokens) with a new
// master key. apiserver has to be stopped while it runs and started with the
// new key afterwards; see "Replacing the master key" in
// docs/multi-tenant-hosting.md.
package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/signal"
	"syscall"

	"github.com/alecthomas/kingpin/v2"

	"github.com/ashokhin/am4bot/internal/secrets"
	"github.com/ashokhin/am4bot/internal/store"
)

var (
	databaseURL = kingpin.Flag("database-url", "Postgres connection string.").
			Envar("DATABASE_URL").Required().String()
	oldKey = kingpin.Flag("secrets-master-key", "The key in use now. Prefer the environment variable so it doesn't appear in `ps`.").
		Envar("SECRETS_MASTER_KEY").Required().String()
	newKey = kingpin.Flag("new-secrets-master-key", "The key to change to (generate with `openssl rand -base64 32`). Prefer the environment variable.").
		Envar("NEW_SECRETS_MASTER_KEY").Required().String()
)

func main() {
	kingpin.CommandLine.Help = "Re-encrypts every stored secret with a new master key. Stop apiserver and orchestrator first."
	kingpin.Parse()

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	count, err := rotate(ctx, *databaseURL, *oldKey, *newKey)
	if err != nil {
		fmt.Fprintf(os.Stderr, "Nothing was changed: %v\n", err)
		os.Exit(1)
	}

	fmt.Printf("Re-encrypted %d secrets. Put the new key into SECRETS_MASTER_KEY and into your backup before starting apiserver.\n", count)
}

// rotate changes the key every secret in the database is encrypted with and
// returns how many there were.
func rotate(ctx context.Context, databaseURL, oldKey, newKey string) (int, error) {
	from, err := encryptor(oldKey)
	if err != nil {
		return 0, fmt.Errorf("the current key: %w", err)
	}

	to, err := encryptor(newKey)
	if err != nil {
		return 0, fmt.Errorf("the new key: %w", err)
	}

	if oldKey == newKey {
		return 0, errors.New("the new key is the same as the current one")
	}

	st, err := store.Open(ctx, databaseURL)
	if err != nil {
		return 0, err
	}
	defer st.Close()

	return st.RotateSecrets(ctx, func(value string) (string, error) {
		plaintext, err := from.Decrypt(value)
		if err != nil {
			if _, newErr := to.Decrypt(value); newErr == nil {
				return "", errors.New("already encrypted with the new key: this was done before, only SECRETS_MASTER_KEY is left to change")
			}

			return "", err
		}

		return to.Encrypt(plaintext)
	})
}

// encryptor returns an Encryptor for a base64 key.
func encryptor(key string) (*secrets.Encryptor, error) {
	raw, err := secrets.KeyFromBase64(key)
	if err != nil {
		return nil, err
	}

	return secrets.NewEncryptor(raw)
}
