package main

import (
	"context"
	"log/slog"
	"os"
	"sync/atomic"
	"time"
)

const (
	// heartbeatInterval is how often the process says that it is alive.
	heartbeatInterval = 15 * time.Second
	// heartbeatTimeout bounds one attempt to say so.
	heartbeatTimeout = 10 * time.Second
	// stuckGrace is added to the longest a step of the poll loop may take.
	stuckGrace = 2 * time.Minute
)

// heartbeat tells apiserver, through the database, and the container's health
// check, through a file, that the poll loop is alive. It falls silent when the
// loop stops moving, not only when the process ends.
type heartbeat struct {
	// record stores a heartbeat in the database.
	record func(context.Context) error
	// file is touched after every stored heartbeat; empty means none.
	file string
	// stuckAfter is how long the loop may go without progress.
	stuckAfter time.Duration

	lastProgress atomic.Int64
}

// progress is called by the poll loop at every step. A nil heartbeat ignores it.
func (h *heartbeat) progress() {
	if h != nil {
		h.lastProgress.Store(time.Now().UnixNano())
	}
}

// run beats until ctx ends.
func (h *heartbeat) run(ctx context.Context) {
	h.progress()

	ticker := time.NewTicker(heartbeatInterval)
	defer ticker.Stop()

	for {
		h.beat(ctx)

		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

// beat says once that the loop is alive, if it is.
func (h *heartbeat) beat(ctx context.Context) {
	if idle := time.Since(time.Unix(0, h.lastProgress.Load())); idle > h.stuckAfter {
		slog.Error("the poll loop is stuck", "without_progress_for", idle.Round(time.Second))

		return
	}

	ctx, cancel := context.WithTimeout(ctx, heartbeatTimeout)
	defer cancel()

	if err := h.record(ctx); err != nil {
		slog.Error("heartbeat not recorded", "error", err)

		return
	}

	if h.file == "" {
		return
	}

	if err := os.WriteFile(h.file, nil, 0o600); err != nil {
		slog.Error("heartbeat file not written", "error", err)

		return
	}

	// Writing nothing into an empty file may leave its time as it was.
	now := time.Now()
	if err := os.Chtimes(h.file, now, now); err != nil {
		slog.Error("heartbeat file not written", "error", err)
	}
}
