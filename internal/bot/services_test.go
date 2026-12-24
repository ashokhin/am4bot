package bot

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"
)

func TestRunServicesContinuesAfterAFailure(t *testing.T) {
	errStats, errHubs := errors.New("no rank"), errors.New("no hubs")

	var calls []string

	record := func(name string, err error) service {
		return func(context.Context) error {
			calls = append(calls, name)

			return err
		}
	}

	services := map[string]service{
		"company_stats": record("company_stats", errStats),
		"hubs":          record("hubs", errHubs),
		"buy_fuel":      func(context.Context) error { panic("unexpected page") },
		"depart":        record("depart", nil),
	}

	err := runServices(t.Context(), []string{"company_stats", "no_such_service", "hubs", "buy_fuel", "depart"}, services, record("recover", nil))

	want := []string{"company_stats", "recover", "hubs", "recover", "recover", "depart"}
	if !slices.Equal(calls, want) {
		t.Errorf("calls = %v, want %v", calls, want)
	}

	if !errors.Is(err, errStats) || !errors.Is(err, errHubs) || !strings.Contains(err.Error(), "buy_fuel: panic: unexpected page") {
		t.Errorf("error = %v, want all three failures", err)
	}
}

func TestRunServicesReturnsNilWhenAllSucceed(t *testing.T) {
	ok := func(context.Context) error { return nil }
	recoverPage := func(context.Context) error {
		t.Error("the page was refreshed without a failure")

		return nil
	}

	if err := runServices(t.Context(), []string{"depart"}, map[string]service{"depart": ok}, recoverPage); err != nil {
		t.Errorf("error = %v, want nil", err)
	}
}

func TestRunServicesStopsWhenItCannotGoOn(t *testing.T) {
	errRefresh := errors.New("page is gone")

	tests := []struct {
		name        string
		endRun      bool
		recoverErr  error
		wantRecover bool
		wantErr     error
	}{
		{name: "the run timed out or was cancelled", endRun: true, wantErr: context.Canceled},
		{name: "the page can't be refreshed", recoverErr: errRefresh, wantRecover: true, wantErr: errRefresh},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()

			recovered := false
			services := map[string]service{
				"hubs": func(ctx context.Context) error {
					if tt.endRun {
						cancel()

						return ctx.Err()
					}

					return errors.New("no hubs")
				},
				"depart": func(context.Context) error {
					t.Error("the next service ran")

					return nil
				},
			}

			err := runServices(ctx, []string{"hubs", "depart"}, services, func(context.Context) error {
				recovered = true

				return tt.recoverErr
			})

			if !errors.Is(err, tt.wantErr) || recovered != tt.wantRecover {
				t.Errorf("error = %v, recovered = %v; want %v, %v", err, recovered, tt.wantErr, tt.wantRecover)
			}
		})
	}
}

func TestSleepOrDoneEndsWithTheContext(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Millisecond)
	defer cancel()

	start := time.Now()
	sleepOrDone(ctx, time.Minute)

	if elapsed := time.Since(start); elapsed > 10*time.Second {
		t.Errorf("slept %v after the context ended", elapsed)
	}
}
