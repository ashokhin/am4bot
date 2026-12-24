package main

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestHeartbeat(t *testing.T) {
	var (
		recorded  int
		recordErr error
	)

	file := filepath.Join(t.TempDir(), "alive")
	h := &heartbeat{
		record: func(context.Context) error {
			recorded++

			return recordErr
		},
		file:       file,
		stuckAfter: time.Minute,
	}

	h.progress()
	h.beat(context.Background())

	if _, err := os.Stat(file); recorded != 1 || err != nil {
		t.Fatalf("a moving loop: recorded %d times, file: %v; want both", recorded, err)
	}

	old := time.Now().Add(-time.Hour)
	age := func() time.Duration {
		info, err := os.Stat(file)
		if err != nil {
			t.Fatal(err)
		}

		return time.Since(info.ModTime())
	}

	if err := os.Chtimes(file, old, old); err != nil {
		t.Fatal(err)
	}

	recordErr = errors.New("no database")

	h.beat(context.Background())

	if age() < time.Minute {
		t.Error("the file is fresh although the database wasn't reached")
	}

	recordErr = nil

	h.beat(context.Background())

	if age() > time.Minute {
		t.Error("the file is old after a heartbeat")
	}

	h.lastProgress.Store(time.Now().Add(-2 * time.Minute).UnixNano())

	before := recorded

	h.beat(context.Background())

	if recorded != before {
		t.Error("a stuck loop still sends heartbeats")
	}

	var none *heartbeat
	none.progress()
}
