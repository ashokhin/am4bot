package utils

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"github.com/chromedp/chromedp"

	"github.com/ashokhin/am4bot/internal/model"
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

// OnFailure returns a context with which Do, Run and the functions that
// open a view call hook with the error they are about to return. At that moment
// the page still looks the way it did when the step failed; the caller may
// close the pop-up next.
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

// ErrNotListed is returned by OpenListItem for an item that is not in the list.
var ErrNotListed = errors.New("not in the list")

// ListItem is what OpenListItem opens. All fields are selectors.
type ListItem struct {
	// Tab is the button that loads the list anew.
	Tab string
	// Rows matches any row of the list and shows that it is loaded.
	Rows string
	// Row matches the row of the item.
	Row string
	// Button is the button to click within Row.
	Button string
}

// OpenListItem opens the list, clicks the button of the item and waits for the
// view it leads to. It repeats all of that like OpenView, but gives up at once
// with ErrNotListed if the loaded list doesn't have the item.
func OpenListItem(ctx context.Context, arrived chromedp.Action[chromedp.Void], item ListItem) error {
	listed := chromedp.Func(func(ctx context.Context, t *chromedp.Target) error {
		rows, err := chromedp.Nodes(chromedp.CSSAll(item.Row), chromedp.AtLeast(0))(ctx, t)
		if err == nil && len(rows) == 0 {
			err = ErrNotListed
		}

		return err
	})

	err := retry(ctx, openViewAttempts, func() error {
		return chromedp.Do(ctx,
			within(openViewTimeout, ClickElement(item.Tab)),
			within(openViewTimeout, chromedp.WaitReady(chromedp.CSS(item.Rows))),
			within(openViewTimeout, listed),
			within(openViewTimeout, ClickElement(item.Row+" "+item.Button)),
			within(openViewTimeout, arrived),
		)
	})
	if !errors.Is(err, ErrNotListed) {
		reportFailure(ctx, err)
	}

	return err
}

// OpenPopup clicks button, which opens a pop-up of the game, and waits until the
// pop-up is there with content, a selector, in it. An empty content stands for
// any. The click is repeated if it had no effect, but not while the pop-up is
// open and only slow to load: it covers the button then.
func OpenPopup(ctx context.Context, button, content string) error {
	first := true

	err := retry(ctx, openViewAttempts, func() error {
		var steps []chromedp.Action[chromedp.Void]

		if first || !IsElementVisible(ctx, model.BUTTON_COMMON_CLOSE_POPUP) {
			steps = append(steps, within(openViewTimeout, ClickElement(button)))
		}

		first = false

		// What an earlier pop-up contained stays in the page after it is
		// closed, so content alone doesn't show that this one is open.
		steps = append(steps, within(openViewTimeout, chromedp.WaitVisible(chromedp.CSS(model.BUTTON_COMMON_CLOSE_POPUP))))

		if content != "" {
			steps = append(steps, within(openViewTimeout, chromedp.WaitReady(chromedp.CSS(content))))
		}

		return chromedp.Do(ctx, steps...)
	})
	reportFailure(ctx, err)

	return err
}

// SwitchView clicks button, which replaces what an open pop-up shows, and waits
// for content, a selector that matches nothing before. The click is repeated if
// it had no effect, but not once the button is gone: the new view is only slow
// to load then. Like OpenView, use it only for navigation.
func SwitchView(ctx context.Context, button, content string) error {
	first := true

	err := retry(ctx, openViewAttempts, func() error {
		var steps []chromedp.Action[chromedp.Void]

		if first || IsElementVisible(ctx, button) {
			steps = append(steps, within(openViewTimeout, ClickElement(button)))
		}

		first = false

		steps = append(steps, within(openViewTimeout, chromedp.WaitReady(chromedp.CSS(content))))

		return chromedp.Do(ctx, steps...)
	})
	reportFailure(ctx, err)

	return err
}

// ClosePopup closes the pop-up of the game that is open, if any. Clicking the
// close button without looking would wait for it until the step's time is up.
func ClosePopup(ctx context.Context) {
	if !IsElementVisible(ctx, model.BUTTON_COMMON_CLOSE_POPUP) {
		slog.Debug("no pop-up to close")

		return
	}

	// DoClickElement logs the error, and there is nothing else to do about it:
	// what the pop-up was opened for is done.
	_ = DoClickElement(ctx, model.BUTTON_COMMON_CLOSE_POPUP)
}

// retry calls f up to attempts times until it succeeds, ctx ends or there is
// nothing to repeat it for (ErrNotListed), and returns the last error.
func retry(ctx context.Context, attempts int, f func() error) error {
	var err error

	for attempt := 1; attempt <= attempts; attempt++ {
		if err = f(); err == nil || ctx.Err() != nil || errors.Is(err, ErrNotListed) {
			return err
		}

		slog.Warn("view didn't open", "attempt", attempt, "max_attempts", attempts, "error", err)
	}

	return err
}
