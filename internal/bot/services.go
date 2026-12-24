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
// only when ctx ends or the page can't be recovered. onFailure gets to see the
// page as the failed service left it. It returns whether each service that ran
// has failed, and every failure joined.
func runServices(ctx context.Context, names []string, services map[string]service, onFailure func(name string, err error), recoverPage func(context.Context) error) (map[string]bool, error) {
	var failures []error

	failed := make(map[string]bool)

	for _, name := range names {
		run, ok := services[name]
		if !ok {
			slog.Warn("unknown service", "service", name, "available_services", slices.Sorted(maps.Keys(services)))

			continue
		}

		err := callService(ctx, run)
		// a service listed twice fails if either of its turns does
		failed[name] = failed[name] || err != nil

		if err == nil {
			continue
		}

		slog.Error("service failed", "service", name, "error", err)
		failures = append(failures, fmt.Errorf("%s: %w", name, err))
		onFailure(name, err)

		if ctx.Err() != nil {
			slog.Error("run ended before all services were done", "last_service", name, "error", ctx.Err())

			break
		}

		if err := recoverPage(ctx); err != nil {
			failures = append(failures, fmt.Errorf("refreshing the page after %s: %w", name, err))

			break
		}
	}

	return failed, errors.Join(failures...)
}

// signInService is the "service" label under which the steps before the first
// service (starting Chrome, signing in, reading the balance) are counted.
const signInService = "sign_in"

// recordServices updates the count of consecutive failures of the services
// that ran, leaving alone those that didn't, and forgets the ones no longer
// in the config.
func (b *Bot) recordServices(failed map[string]bool) {
	if b.serviceFailures == nil {
		b.serviceFailures = make(map[string]int)
	}

	for name, hasFailed := range failed {
		if hasFailed {
			b.serviceFailures[name]++
		} else {
			b.serviceFailures[name] = 0
		}

		b.PrometheusMetrics.ServiceConsecutiveFailures.WithLabelValues(name).Set(float64(b.serviceFailures[name]))
	}

	for name := range b.serviceFailures {
		if name != signInService && !slices.Contains(b.Conf.Services, name) {
			delete(b.serviceFailures, name)
			b.PrometheusMetrics.ServiceConsecutiveFailures.DeleteLabelValues(name)
		}
	}
}

// servicesNotRun returns the configured services missing from ran, each once.
func servicesNotRun(configured []string, ran map[string]bool) []string {
	var notRun []string

	for _, name := range configured {
		if _, ok := ran[name]; !ok && !slices.Contains(notRun, name) {
			notRun = append(notRun, name)
		}
	}

	return notRun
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
