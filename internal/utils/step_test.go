package utils

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/chromedp/chromedp"
)

// waitForever stands in for a query whose element never appears.
func waitForever(ctx context.Context, _ *chromedp.Target) (string, error) {
	<-ctx.Done()

	return "", ctx.Err()
}

func TestWithinEndsAStuckStepButNotTheRun(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), time.Minute)
	defer cancel()

	_, err := within(10*time.Millisecond, waitForever)(ctx, nil)
	if !errors.Is(err, context.DeadlineExceeded) || !strings.Contains(err.Error(), "not ready within 10ms") {
		t.Errorf("error = %v, want one naming the step's own 10ms limit", err)
	}

	if ctx.Err() != nil {
		t.Errorf("the run's context ended too: %v", ctx.Err())
	}
}

func TestWithinReportsTheRunsOwnEndUnchanged(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	cancel()

	if _, err := within(time.Minute, waitForever)(ctx, nil); err != context.Canceled {
		t.Errorf("error = %v, want context.Canceled as is", err)
	}
}

func TestWithinPassesResultsThrough(t *testing.T) {
	got, err := within(time.Minute, func(context.Context, *chromedp.Target) (int, error) { return 42, nil })(t.Context(), nil)
	if got != 42 || err != nil {
		t.Errorf("got %v, %v; want 42, nil", got, err)
	}
}
