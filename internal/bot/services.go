package bot

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"runtime/debug"
	"slices"
	"time"
)

// service is one named task from the config's "services" list.
type service func(context.Context) error

// runServices runs the named services in order. One that fails doesn't stop
// the rest: recoverPage puts the page back into a known state (the failed
// service may have left a pop-up open) and the next one runs. It stops early
// only when ctx ends or the page can't be recovered, and returns every
// failure joined.
func runServices(ctx context.Context, names []string, services map[string]service, recoverPage func(context.Context) error) error {
	var failures []error

	for _, name := range names {
		run, ok := services[name]
		if !ok {
			slog.Warn("unknown service", "service", name, "available_services", slices.Sorted(maps.Keys(services)))

			continue
		}

		err := callService(ctx, run)
		if err == nil {
			continue
		}

		slog.Error("service failed", "service", name, "error", err)
		failures = append(failures, fmt.Errorf("%s: %w", name, err))

		if ctx.Err() != nil {
			slog.Error("run ended before all services were done", "last_service", name, "error", ctx.Err())

			break
		}

		if err := recoverPage(ctx); err != nil {
			failures = append(failures, fmt.Errorf("refreshing the page after %s: %w", name, err))

			break
		}
	}

	return errors.Join(failures...)
}

// callService runs one service, turning a panic into an error so that a page
// the parsing code didn't expect fails that service and not the process.
func callService(ctx context.Context, run service) (err error) {
	defer func() {
		if r := recover(); r != nil {
			slog.Error("service panicked", "panic", r, "stack", string(debug.Stack()))
			err = fmt.Errorf("panic: %v", r)
		}
	}()

	return run(ctx)
}

// sleepOrDone waits for d, or less if ctx ends first.
func sleepOrDone(ctx context.Context, d time.Duration) {
	timer := time.NewTimer(d)
	defer timer.Stop()

	select {
	case <-ctx.Done():
	case <-timer.C:
	}
}
