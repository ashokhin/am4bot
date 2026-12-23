//go:build integration

package main

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/ashokhin/am4bot/internal/store"
)

// A shutdown signal arriving mid-batch must hand both the interrupted
// operation and the ones not started yet back to the queue: recording
// them as failed would silently drop the node changes they carry.
func TestPollOnceReleasesOperationsInterruptedByShutdown(t *testing.T) {
	st := openTestStoreForSD(t)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	u, err := st.CreateUser(ctx, "owner@example.com", "hash", false)
	if err != nil {
		t.Fatalf("CreateUser() error = %v", err)
	}

	n, err := st.CreateNode(ctx, store.NewNodeParams{
		UserID:       u.ID,
		Name:         "departure",
		GameURL:      "https://www.airlinemanager.com/",
		GameUsername: "player1",
	})
	if err != nil {
		t.Fatalf("CreateNode() error = %v", err)
	}

	for range 2 {
		if _, err := st.EnqueueOperation(ctx, n.ID, store.OpReconcile, nil); err != nil {
			t.Fatalf("EnqueueOperation() error = %v", err)
		}
	}

	// Stands in for apiserver: the shutdown signal arrives while the first
	// operation is still waiting on it.
	api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		cancel()
		w.WriteHeader(http.StatusServiceUnavailable)
	}))
	defer api.Close()

	r := &reconciler{
		store:            st,
		apiBaseURL:       api.URL,
		composeDir:       t.TempDir(),
		operationTimeout: time.Minute,
		httpClient:       defaultHTTPClient(),
	}

	if got := r.pollOnce(ctx, 10); got != 2 {
		t.Fatalf("pollOnce() = %d, want 2 claimed", got)
	}

	reclaimed, err := st.ClaimPendingOperations(context.Background(), 10)
	if err != nil {
		t.Fatalf("ClaimPendingOperations() error = %v", err)
	}
	if len(reclaimed) != 2 {
		t.Fatalf("reclaimed %d operations after shutdown, want both back in the queue", len(reclaimed))
	}
}
