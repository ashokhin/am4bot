package main

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/collectors"

	"github.com/ashokhin/am4bot/internal/metrics"
)

// TestExporterHoldsBotMetricsUntilReleased checks that the exporter answers
// during the first run, without the bot's still empty gauges, and publishes
// them afterwards.
func TestExporterHoldsBotMetricsUntilReleased(t *testing.T) {
	processRegistry := prometheus.NewRegistry()
	processRegistry.MustRegister(collectors.NewGoCollector())

	botRegistry := prometheus.NewRegistry()
	metrics.New().RegisterMetrics(botRegistry)

	botMetrics := &heldGatherer{gatherer: botRegistry}
	handler := newExporterHandler(prometheus.Gatherers{processRegistry, botMetrics}, "/metrics")

	scrape := func() string {
		t.Helper()

		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/metrics", nil))

		if rec.Code != http.StatusOK {
			t.Fatalf("status = %d, want %d", rec.Code, http.StatusOK)
		}

		return rec.Body.String()
	}

	botSeries := []string{"\nup ", "\nam4_next_scheduled_run_timestamp_seconds ", "\nam4_flights_departed_total "}

	before := scrape()
	if !strings.Contains(before, "\ngo_goroutines ") {
		t.Error("process metrics are missing before the release")
	}

	for _, series := range botSeries {
		if strings.Contains(before, series) {
			t.Errorf("%q is published before the release", strings.TrimSpace(series))
		}
	}

	botMetrics.release()

	after := scrape()
	for _, series := range append(botSeries, "\ngo_goroutines ") {
		if !strings.Contains(after, series) {
			t.Errorf("%q is missing after the release", strings.TrimSpace(series))
		}
	}
}
