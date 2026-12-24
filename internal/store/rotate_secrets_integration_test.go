//go:build integration

package store

import (
	"context"
	"slices"
	"testing"
)

// A column left out of secretColumns would be unreadable after a rotation.
func TestSecretColumnsAreComplete(t *testing.T) {
	s := openTestStore(t)

	var inSchema []string
	if err := s.db.SelectContext(context.Background(), &inSchema, `
		SELECT table_name || '.' || column_name FROM information_schema.columns
		WHERE table_schema = 'public' AND column_name LIKE '%\_enc' ORDER BY 1`); err != nil {
		t.Fatal(err)
	}

	var known []string
	for _, c := range secretColumns {
		known = append(known, c.table+"."+c.column)
	}

	slices.Sort(known)
	slices.Sort(inSchema)

	if !slices.Equal(known, inSchema) {
		t.Errorf("secretColumns = %v, the schema has %v", known, inSchema)
	}
}
