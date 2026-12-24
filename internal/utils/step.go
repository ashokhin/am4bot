package utils

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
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

	err := chromedp.Do(ctx, bounded...)
	reportFailure(ctx, err)

	return err
}

// Run runs one action like chromedp.Run, giving it at most stepTimeout.
func Run[T any](ctx context.Context, action chromedp.Action[T]) (T, error) {
	result, err := chromedp.Run(ctx, within(stepTimeout, action))
	reportFailure(ctx, err)

	return result, err
}

// failureHookKey is the context key of the func set by OnFailure.
type failureHookKey struct{}

// OnFailure returns a context with which Do, Run and OpenView call hook with
// the error they are about to return. At that moment the page still looks the
// way it did when the step failed; the caller may close the pop-up next.
func OnFailure(ctx context.Context, hook func(err error)) context.Context {
	return context.WithValue(ctx, failureHookKey{}, hook)
}

// reportFailure passes err, if any, to the hook of the context.
func reportFailure(ctx context.Context, err error) {
	if err == nil {
		return
	}

	if hook, ok := ctx.Value(failureHookKey{}).(func(error)); ok {
		hook(err)
	}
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

const (
	// openViewAttempts is how many times OpenView goes through its clicks.
	openViewAttempts = 3
	// openViewTimeout bounds each click, and the wait for the view itself.
	openViewTimeout = 10 * time.Second
)

// OpenView clicks the elements in order and waits for the view they lead to.
// The game loads its pop-ups piece by piece and re-renders what is already
// there, so a click can be lost; the whole sequence is then repeated. Use it
// only for navigation: a click that buys something must not be repeated.
func OpenView(ctx context.Context, arrived chromedp.Action[chromedp.Void], clicks ...string) error {
	steps := make([]chromedp.Action[chromedp.Void], 0, len(clicks)+1)
	for _, sel := range clicks {
		steps = append(steps, within(openViewTimeout, ClickElement(sel)))
	}

	steps = append(steps, within(openViewTimeout, arrived))

	err := retry(ctx, openViewAttempts, func() error { return chromedp.Do(ctx, steps...) })
	reportFailure(ctx, err)

	return err
}

// retry calls f up to attempts times until it succeeds or ctx ends, and
// returns the last error.
func retry(ctx context.Context, attempts int, f func() error) error {
	var err error

	for attempt := 1; attempt <= attempts; attempt++ {
		if err = f(); err == nil || ctx.Err() != nil {
			return err
		}

		slog.Warn("view didn't open", "attempt", attempt, "max_attempts", attempts, "error", err)
	}

	return err
}
