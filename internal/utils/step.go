package utils

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/chromedp/chromedp"
)

// stepTimeout bounds one browser step. chromedp waits for a missing or
// hidden element until its context ends, so without a bound of its own a
// single changed selector would use up the whole run's timeout_seconds.
const stepTimeout = 30 * time.Second

// Do runs the steps in order like chromedp.Do, giving each one at most
// stepTimeout.
func Do(ctx context.Context, steps ...chromedp.Action[chromedp.Void]) error {
	bounded := make([]chromedp.Action[chromedp.Void], len(steps))
	for i, step := range steps {
		bounded[i] = within(stepTimeout, step)
	}

	return chromedp.Do(ctx, bounded...)
}

// Run runs one action like chromedp.Run, giving it at most stepTimeout.
func Run[T any](ctx context.Context, action chromedp.Action[T]) (T, error) {
	return chromedp.Run(ctx, within(stepTimeout, action))
}

// within returns the action with a deadline of its own. The error says so
// when that deadline, rather than the caller's context, ended the action.
func within[T any](timeout time.Duration, action chromedp.Action[T]) chromedp.Action[T] {
	return func(ctx context.Context, t *chromedp.Target) (T, error) {
		stepCtx, cancel := context.WithTimeout(ctx, timeout)
		defer cancel()

		result, err := action(stepCtx, t)
		if err != nil && ctx.Err() == nil && errors.Is(stepCtx.Err(), context.DeadlineExceeded) {
			err = fmt.Errorf("page element not ready within %s: %w", timeout, err)
		}

		return result, err
	}
}
