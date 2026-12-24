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

func TestRetry(t *testing.T) {
	errLost := errors.New("click lost")

	ended, cancel := context.WithCancel(t.Context())
	cancel()

	tests := []struct {
		name      string
		ctx       context.Context
		failures  int
		wantCalls int
		wantErr   error
	}{
		{name: "first attempt", ctx: t.Context(), failures: 0, wantCalls: 1},
		{name: "second attempt", ctx: t.Context(), failures: 1, wantCalls: 2},
		{name: "never", ctx: t.Context(), failures: 9, wantCalls: 3, wantErr: errLost},
		{name: "the run ended", ctx: ended, failures: 9, wantCalls: 1, wantErr: errLost},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			calls := 0
			err := retry(tt.ctx, 3, func() error {
				calls++
				if calls <= tt.failures {
					return errLost
				}

				return nil
			})

			if calls != tt.wantCalls || !errors.Is(err, tt.wantErr) {
				t.Errorf("calls = %d, error = %v; want %d, %v", calls, err, tt.wantCalls, tt.wantErr)
			}
		})
	}
}
