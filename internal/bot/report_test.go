package bot

import (
	"context"
	"slices"
	"strings"
	"testing"

	"github.com/chromedp/chromedp"

	"github.com/ashokhin/am4bot/internal/config"
	"github.com/ashokhin/am4bot/internal/metrics"
	"github.com/ashokhin/am4bot/internal/runreport"
)

func TestServicesNotRun(t *testing.T) {
	configured := []string{"buy_fuel", "depart", "buy_fuel", "hubs"}

	if got := servicesNotRun(configured, map[string]bool{"depart": true}); !slices.Equal(got, []string{"buy_fuel", "hubs"}) {
		t.Errorf("servicesNotRun() = %v, want each missing service once", got)
	}
}

func TestRunReportsARunThatCouldNotStart(t *testing.T) {
	var reports []runreport.Report

	b := &Bot{
		Conf:       &config.Config{TimeoutSeconds: 5, Services: []string{"hubs"}},
		chromeOpts: []chromedp.ExecAllocatorOption{chromedp.ExecPath("/nonexistent/chrome")},
	}
	b.PrometheusMetrics = *metrics.New()
	b.OnRunFinished = func(_ context.Context, r runreport.Report) { reports = append(reports, r) }

	if err := b.Run(context.Background()); err == nil {
		t.Fatal("Run() = nil without a browser, want an error")
	}

	if len(reports) != 1 {
		t.Fatalf("got %d reports, want 1", len(reports))
	}

	r := reports[0]
	if len(r.Failures) != 1 || r.Failures[0].Service != signInService || !strings.Contains(r.Failures[0].Error, "starting chrome") {
		t.Errorf("Failures = %+v, want sign_in with the reason", r.Failures)
	}

	if !slices.Equal(r.NotRun, []string{"hubs"}) || r.StartedAt.IsZero() {
		t.Errorf("report = %+v, want hubs as not run and a start time", r)
	}

	// shutting the bot down says nothing about its services
	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	_ = b.Run(ctx)

	if len(reports) != 1 {
		t.Error("an interrupted run was reported")
	}
}
