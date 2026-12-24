package metrics

import (
	"github.com/prometheus/client_golang/prometheus"
)

// ReadGauge is a gauge that is not published until its first Set.
//
// A plain gauge starts at 0, so a value the bot has not read yet (its first
// run failed, or the service that reads it is not configured) would look
// like a real one: an airline without aircraft, a share price of $0.
type ReadGauge struct {
	// vec has no labels: it holds no series until the first Set creates
	// its only one.
	vec *prometheus.GaugeVec
}

// NewReadGauge creates a ReadGauge.
func NewReadGauge(opts prometheus.GaugeOpts) *ReadGauge {
	return &ReadGauge{vec: prometheus.NewGaugeVec(opts, nil)}
}

// Set publishes value.
func (g *ReadGauge) Set(value float64) {
	g.vec.WithLabelValues().Set(value)
}

// SetToCurrentTime publishes the current Unix time in seconds.
func (g *ReadGauge) SetToCurrentTime() {
	g.vec.WithLabelValues().SetToCurrentTime()
}

// Desc returns the descriptor of the gauge.
func (g *ReadGauge) Desc() *prometheus.Desc {
	ch := make(chan *prometheus.Desc, 1)
	g.vec.Describe(ch)

	return <-ch
}

// Describe implements prometheus.Collector.
func (g *ReadGauge) Describe(ch chan<- *prometheus.Desc) {
	g.vec.Describe(ch)
}

// Collect implements prometheus.Collector.
func (g *ReadGauge) Collect(ch chan<- prometheus.Metric) {
	g.vec.Collect(ch)
}
