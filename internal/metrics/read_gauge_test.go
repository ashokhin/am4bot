package metrics

import (
	"slices"
	"testing"

	"github.com/prometheus/client_golang/prometheus"
)

// gather returns the values of all unlabeled gauges and counters by name.
func gather(t *testing.T, registry *prometheus.Registry) map[string]float64 {
	t.Helper()

	families, err := registry.Gather()
	if err != nil {
		t.Fatal(err)
	}

	values := make(map[string]float64)
	for _, family := range families {
		for _, metric := range family.GetMetric() {
			values[family.GetName()] = metric.GetGauge().GetValue() + metric.GetCounter().GetValue()
		}
	}

	return values
}

// TestReadGaugePublishedOnFirstSet checks that a ReadGauge is absent until
// it is set, and that a 0 which was set is published like any other value.
func TestReadGaugePublishedOnFirstSet(t *testing.T) {
	registry := prometheus.NewRegistry()
	gauge := NewReadGauge(prometheus.GaugeOpts{Name: "points", Help: "Points."})
	registry.MustRegister(gauge)

	// Asking for the descriptor must not publish the gauge.
	if gauge.Desc() == nil {
		t.Fatal("Desc() = nil")
	}

	if got := gather(t, registry); len(got) != 0 {
		t.Fatalf("published before the first Set: %v", got)
	}

	for _, want := range []float64{0, 7} {
		gauge.Set(want)

		if got, ok := gather(t, registry)["points"]; !ok || got != want {
			t.Errorf("after Set(%v): value %v, published %v", want, got, ok)
		}
	}
}

// TestNoUnreadValuesPublished checks that a bot which has read nothing yet
// publishes only what is true without reading: its own state and counters.
func TestNoUnreadValuesPublished(t *testing.T) {
	registry := prometheus.NewRegistry()
	New().RegisterMetrics(registry)

	want := []string{
		"am4_flights_departed_total",
		"am4_next_scheduled_run_timestamp_seconds",
		"process_start_time_seconds",
		"up",
	}

	var got []string
	for name := range gather(t, registry) {
		got = append(got, name)
	}

	slices.Sort(got)

	if !slices.Equal(got, want) {
		t.Errorf("published = %v, want %v", got, want)
	}
}
