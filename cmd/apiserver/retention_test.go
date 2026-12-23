package main

import (
	"context"
	"errors"
	"sync/atomic"
	"testing"
	"time"

	"github.com/ashokhin/am4bot/internal/store"
)

func TestRunRetentionRepeatsSurvivesErrorsAndStops(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	var calls atomic.Int32
	prune := func(context.Context) (store.PruneResult, error) {
		// Fail every other run: a failure must not stop later runs.
		if calls.Add(1)%2 == 0 {
			return store.PruneResult{}, errors.New("database unavailable")
		}

		return store.PruneResult{LoginAttempts: 1}, nil
	}

	done := make(chan struct{})
	go func() {
		runRetention(ctx, prune, time.Millisecond)
		close(done)
	}()

	deadline := time.Now().Add(5 * time.Second)
	for calls.Load() < 4 {
		if time.Now().After(deadline) {
			t.Fatalf("prune ran %d times in 5s, want at least 4", calls.Load())
		}

		time.Sleep(time.Millisecond)
	}

	cancel()

	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("runRetention did not return after its context was cancelled")
	}
}
