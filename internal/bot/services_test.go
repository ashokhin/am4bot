package bot

import (
	"context"
	"errors"
	"maps"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/prometheus/client_golang/prometheus"

	"github.com/ashokhin/am4bot/internal/config"
	"github.com/ashokhin/am4bot/internal/metrics"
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

	failed, err := runServices(t.Context(), []string{"company_stats", "no_such_service", "hubs", "buy_fuel", "depart"}, services,
		func(name string, err error) { calls = append(calls, "failed "+name) }, record("recover", nil))

	want := []string{"company_stats", "failed company_stats", "recover", "hubs", "failed hubs", "recover", "failed buy_fuel", "recover", "depart"}
	if !slices.Equal(calls, want) {
		t.Errorf("calls = %v, want %v", calls, want)
	}

	if !errors.Is(err, errStats) || !errors.Is(err, errHubs) || !strings.Contains(err.Error(), "buy_fuel: panic: unexpected page") {
		t.Errorf("error = %v, want all three failures", err)
	}

	wantFailed := map[string]bool{"company_stats": true, "hubs": true, "buy_fuel": true, "depart": false}
	if !maps.Equal(failed, wantFailed) {
		t.Errorf("failed = %v, want %v", failed, wantFailed)
	}
}

func TestRunServicesReturnsNilWhenAllSucceed(t *testing.T) {
	ok := func(context.Context) error { return nil }
	recoverPage := func(context.Context) error {
		t.Error("the page was refreshed without a failure")

		return nil
	}

	if _, err := runServices(t.Context(), []string{"depart"}, map[string]service{"depart": ok},
		func(string, error) { t.Error("a failure was reported") }, recoverPage); err != nil {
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

			var reported []string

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

			failed, err := runServices(ctx, []string{"hubs", "depart"}, services, func(name string, _ error) { reported = append(reported, name) }, func(context.Context) error {
				recovered = true

				return tt.recoverErr
			})

			if !errors.Is(err, tt.wantErr) || recovered != tt.wantRecover {
				t.Errorf("error = %v, recovered = %v; want %v, %v", err, recovered, tt.wantErr, tt.wantRecover)
			}

			if !slices.Equal(reported, []string{"hubs"}) {
				t.Errorf("reported failures = %v, want only hubs", reported)
			}

			if _, ran := failed["depart"]; ran || !failed["hubs"] {
				t.Errorf("failed = %v, want only hubs", failed)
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

func TestRecordServicesCountsFailuresInARow(t *testing.T) {
	b := &Bot{
		Conf:              &config.Config{Services: []string{"hubs", "depart"}},
		PrometheusMetrics: *metrics.New(),
	}

	steps := []struct {
		name     string
		services []string
		failed   map[string]bool
		want     map[string]float64
	}{
		{name: "first failure", failed: map[string]bool{"sign_in": false, "hubs": true, "depart": false}, want: map[string]float64{"sign_in": 0, "hubs": 1, "depart": 0}},
		{name: "second failure", failed: map[string]bool{"hubs": true, "depart": false}, want: map[string]float64{"sign_in": 0, "hubs": 2, "depart": 0}},
		{name: "services didn't run", failed: map[string]bool{"sign_in": true}, want: map[string]float64{"sign_in": 1, "hubs": 2, "depart": 0}},
		{name: "success", failed: map[string]bool{"sign_in": false, "hubs": false}, want: map[string]float64{"sign_in": 0, "hubs": 0, "depart": 0}},
		{name: "removed from the config", services: []string{"depart"}, failed: map[string]bool{"depart": true}, want: map[string]float64{"sign_in": 0, "depart": 1}},
	}

	for _, step := range steps {
		if step.services != nil {
			b.Conf.Services = step.services
		}

		b.recordServices(step.failed)

		if got := serviceFailureGauges(t, b); !maps.Equal(got, step.want) {
			t.Fatalf("%s: gauges = %v, want %v", step.name, got, step.want)
		}
	}
}

// serviceFailureGauges collects the metric's current value per service.
func serviceFailureGauges(t *testing.T, b *Bot) map[string]float64 {
	t.Helper()

	registry := prometheus.NewRegistry()
	registry.MustRegister(b.PrometheusMetrics.ServiceConsecutiveFailures)

	families, err := registry.Gather()
	if err != nil {
		t.Fatal(err)
	}

	gauges := make(map[string]float64)

	for _, family := range families {
		for _, m := range family.GetMetric() {
			gauges[m.GetLabel()[0].GetValue()] = m.GetGauge().GetValue()
		}
	}

	return gauges
}
