//go:build integration

package main

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/ashokhin/am4bot/internal/secrets"
	"github.com/ashokhin/am4bot/internal/store"
	"github.com/ashokhin/am4bot/internal/store/storetest"
)

// mustKey returns a new master key and its Encryptor.
func mustKey(t *testing.T) (string, *secrets.Encryptor) {
	t.Helper()

	key, err := secrets.GenerateKey()
	if err != nil {
		t.Fatal(err)
	}

	enc, err := encryptor(key)
	if err != nil {
		t.Fatal(err)
	}

	return key, enc
}

func TestRotate(t *testing.T) {
	ctx := context.Background()
	dsn := storetest.FreshDSN(t)
	oldKey, oldEnc := mustKey(t)
	newKey, newEnc := mustKey(t)
	otherKey, _ := mustKey(t)

	st, err := store.Open(ctx, dsn)
	if err != nil {
		t.Fatal(err)
	}

	encrypt := func(plaintext string) string {
		t.Helper()

		value, err := oldEnc.Encrypt(plaintext)
		if err != nil {
			t.Fatal(err)
		}

		return value
	}

	u, err := st.CreateUser(ctx, "user1", "hash", false)
	if err != nil {
		t.Fatal(err)
	}

	// one node with everything set and one as created, with no secrets
	node, err := st.CreateNode(ctx, store.NewNodeParams{UserID: u.ID, Name: "full", GamePasswordEnc: encrypt("game")})
	if err != nil {
		t.Fatal(err)
	}

	if err := st.SetNodeConfigToken(ctx, node.ID, encrypt("token")); err != nil {
		t.Fatal(err)
	}

	empty, err := st.CreateNode(ctx, store.NewNodeParams{UserID: u.ID, Name: "empty"})
	if err != nil {
		t.Fatal(err)
	}

	region, err := st.CreateVPNRegion(ctx, "region1", encrypt("ovpn"))
	if err != nil {
		t.Fatal(err)
	}

	if _, err := st.SetVPNProviderCredentials(ctx, "custom", encrypt("vpnuser"), encrypt("vpnpass")); err != nil {
		t.Fatal(err)
	}

	if _, err := rotate(ctx, dsn, oldKey, newKey); !errors.Is(err, store.ErrDatabaseInUse) {
		t.Fatalf("rotate() next to an open connection = %v, want ErrDatabaseInUse", err)
	}

	st.Close()

	check := func(name string, enc *secrets.Encryptor) {
		t.Helper()

		st, err := store.Open(ctx, dsn)
		if err != nil {
			t.Fatal(err)
		}
		defer st.Close()

		n, err := st.GetNodeByID(ctx, node.ID)
		if err != nil {
			t.Fatal(err)
		}

		r, err := st.GetVPNRegionByID(ctx, region.ID)
		if err != nil {
			t.Fatal(err)
		}

		c, err := st.GetVPNProviderCredentials(ctx)
		if err != nil {
			t.Fatal(err)
		}

		for want, value := range map[string]string{
			"game": n.GamePasswordEnc, "token": *n.ConfigTokenEnc, "ovpn": r.OVPNConfigEnc,
			"vpnuser": c.VPNUsernameEnc, "vpnpass": c.VPNPasswordEnc,
		} {
			if got, err := enc.Decrypt(value); err != nil || got != want {
				t.Errorf("%s: %q decrypts to %q, %v", name, want, got, err)
			}
		}

		if e, err := st.GetNodeByID(ctx, empty.ID); err != nil || e.GamePasswordEnc != "" || e.ConfigTokenEnc != nil {
			t.Errorf("%s: a node without secrets = %+v, %v", name, e, err)
		}
	}

	for _, tt := range []struct{ name, from, to string }{
		{"wrong current key", otherKey, newKey},
		{"same key", oldKey, oldKey},
		{"short new key", oldKey, "c2hvcnQ="},
	} {
		if _, err := rotate(ctx, dsn, tt.from, tt.to); err == nil {
			t.Errorf("%s: rotate() = nil, want an error", tt.name)
		}
	}

	check("after failed attempts", oldEnc)

	count, err := rotate(ctx, dsn, oldKey, newKey)
	if err != nil || count != 5 {
		t.Fatalf("rotate() = %d, %v; want 5 secrets", count, err)
	}

	check("after rotation", newEnc)

	if _, err := rotate(ctx, dsn, oldKey, newKey); err == nil || !strings.Contains(err.Error(), "done before") {
		t.Errorf("second rotate() = %v, want it to say the key is already changed", err)
	}
}
