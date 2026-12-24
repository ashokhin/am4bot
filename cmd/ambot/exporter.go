package main

import (
	"net/http"
	"sync/atomic"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/promhttp"
	dto "github.com/prometheus/client_model/go"
	"github.com/prometheus/common/version"
)

// heldGatherer keeps the metrics of a registry back until release is called.
//
// The exporter answers from the start of the process, but the bot's gauges
// are all 0 until its first run ends. Published that early, they would read
// as a failed run ("up"), a schedule missed since 1970 and a drop to zero in
// every graph.
type heldGatherer struct {
	gatherer prometheus.Gatherer
	released atomic.Bool
}

// release lets the metrics through from now on.
func (g *heldGatherer) release() {
	g.released.Store(true)
}

// Gather implements prometheus.Gatherer.
func (g *heldGatherer) Gather() ([]*dto.MetricFamily, error) {
	if !g.released.Load() {
		return nil, nil
	}

	return g.gatherer.Gather()
}

// newExporterHandler serves the metrics of gatherer under telemetryPath, and
// a page with the version and a link to them everywhere else.
func newExporterHandler(gatherer prometheus.Gatherer, telemetryPath string) http.Handler {
	mux := http.NewServeMux()

	mux.HandleFunc("/", func(w http.ResponseWriter, _ *http.Request) {
		w.Write([]byte(`<html>
			<head><title>AM4Bot Exporter</title></head>
			<body>
			<h1>AM4Bot Exporter</h1>
			<p>` + version.Info() + `</p>
			<p>` + version.BuildContext() + `</p>
			<p>For Prometheus scraping use the metrics endpoint:</p>
			<p><a href="` + telemetryPath + `">` + telemetryPath + `</a></p>
			</body>
			</html>`))
	})
	mux.Handle(telemetryPath, promhttp.HandlerFor(gatherer, promhttp.HandlerOpts{}))

	return mux
}
