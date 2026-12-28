package bot

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/chromedp/chromedp"
	dto "github.com/prometheus/client_model/go"

	"github.com/ashokhin/am4bot/internal/config"
)

// departedTotal reads the counter of dispatched flights.
func departedTotal(t *testing.T, b *Bot) float64 {
	t.Helper()

	var m dto.Metric
	if err := b.PrometheusMetrics.FlightsDepartedTotal.Write(&m); err != nil {
		t.Fatal(err)
	}

	return m.GetCounter().GetValue()
}

func TestDepartSendsEveryReadyAircraft(t *testing.T) {
	t.Parallel()

	ctx := browserAt(t, "depart.html")
	b := botWithBudget(&config.Config{}, 0)

	if err := b.depart(ctx); err != nil {
		t.Fatalf("depart() error = %v", err)
	}

	clicks, err := chromedp.Run(ctx, chromedp.Evaluate[int](`window.departClicks`))
	if err != nil {
		t.Fatal(err)
	}

	if departed := departedTotal(t, b); departed != 25 || clicks != 2 {
		t.Errorf("departed %v aircraft in %d clicks, want 25 in 2", departed, clicks)
	}
}

// The run may end while the tanks are filled up after the last aircraft left.
func TestDepartSucceedsIfOnlyTheLastRefuelWasCutShort(t *testing.T) {
	t.Parallel()

	ctx, cancel := context.WithTimeout(browserAt(t, "depart.html?no-fuel"), 10*time.Second)
	defer cancel()

	b := botWithBudget(&config.Config{}, 0)

	if err := b.depart(ctx); err != nil {
		t.Errorf("depart() error = %v, want none with every aircraft gone", err)
	}

	if ctx.Err() == nil {
		t.Error("the run didn't end during the refuel, so this test shows nothing")
	}

	if departed := departedTotal(t, b); departed != 5 {
		t.Errorf("departed = %v, want 5", departed)
	}
}

func TestDepartReportsARunThatEndedMidway(t *testing.T) {
	t.Parallel()

	ctx, cancel := context.WithTimeout(browserAt(t, "depart.html"), 1500*time.Millisecond)
	defer cancel()

	b := botWithBudget(&config.Config{}, 0)

	if err := b.depart(ctx); !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("depart() error = %v, want deadline exceeded", err)
	}

	// only 20 left; an unreadable list must not count as "all departed"
	if departed := departedTotal(t, b); departed > 20 {
		t.Errorf("departed = %v, want at most 20", departed)
	}
}
