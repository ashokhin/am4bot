package api

import (
	"context"
	"log/slog"
	"net/http"
	"time"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/collectors"
	"github.com/prometheus/client_golang/prometheus/promhttp"

	"github.com/ashokhin/am4bot/internal/store"
)

// metricsNamespace prefixes every control-plane metric name.
const metricsNamespace = "am4bot_controlplane"

// controlPlaneStatsTimeout bounds the database queries behind one scrape,
// so a slow database can't hold Prometheus' scrape open indefinitely.
const controlPlaneStatsTimeout = 5 * time.Second

// Sign-in methods and results, the label values of logins_total.
const (
	loginMethodPassword = "password"
	loginMethodPasskey  = "passkey"

	loginResultSuccess = "success"
	loginResultFailure = "failure"
	loginResultBanned  = "banned"
)

// controlPlaneMetrics is apiserver's own Prometheus registry: request-time
// counters plus gauges read from the database at scrape time. It is
// served on the internal listener only, next to the other endpoints that
// must never sit behind the public reverse proxy.
type controlPlaneMetrics struct {
	registry *prometheus.Registry
	logins   *prometheus.CounterVec
}

// newControlPlaneMetrics builds the registry, reading database-backed
// gauges from st on every scrape.
func newControlPlaneMetrics(st *store.Store) *controlPlaneMetrics {
	m := &controlPlaneMetrics{
		registry: prometheus.NewRegistry(),
		logins: prometheus.NewCounterVec(prometheus.CounterOpts{
			Namespace: metricsNamespace,
			Name:      "logins_total",
			Help:      "Sign-in attempts by method (password, passkey) and result (success, failure, banned).",
		}, []string{"method", "result"}),
	}

	for _, method := range []string{loginMethodPassword, loginMethodPasskey} {
		for _, result := range []string{loginResultSuccess, loginResultFailure} {
			m.logins.WithLabelValues(method, result)
		}
	}

	m.logins.WithLabelValues(loginMethodPassword, loginResultBanned)

	m.registry.MustRegister(
		m.logins,
		newStatsCollector(st),
		collectors.NewGoCollector(),
		collectors.NewProcessCollector(collectors.ProcessCollectorOpts{}),
	)

	return m
}

// countLogin records one sign-in attempt.
func (m *controlPlaneMetrics) countLogin(method, result string) {
	m.logins.WithLabelValues(method, result).Inc()
}

// handler serves the registry in the Prometheus exposition format.
func (m *controlPlaneMetrics) handler() http.Handler {
	return promhttp.HandlerFor(m.registry, promhttp.HandlerOpts{})
}

// statsCollector turns store.ControlPlaneStats into gauges, querying the
// database once per scrape rather than keeping counts in memory that
// could drift from what the database actually holds.
type statsCollector struct {
	st *store.Store

	operations           *prometheus.Desc
	oldestPending        *prometheus.Desc
	orchestratorAge      *prometheus.Desc
	users                *prometheus.Desc
	nodes                *prometheus.Desc
	activeLoginBans      *prometheus.Desc
	statsScrapeSucceeded *prometheus.Desc
}

// newStatsCollector describes every gauge statsCollector emits.
func newStatsCollector(st *store.Store) *statsCollector {
	name := func(n string) string { return prometheus.BuildFQName(metricsNamespace, "", n) }

	return &statsCollector{
		st:                   st,
		operations:           prometheus.NewDesc(name("node_operations"), "Node operations by status; finished ones only within the retention window.", []string{"status"}, nil),
		oldestPending:        prometheus.NewDesc(name("oldest_pending_operation_age_seconds"), "How long the oldest pending node operation has waited, 0 when none is pending. Keeps growing when no orchestrator drains the queue.", nil, nil),
		orchestratorAge:      prometheus.NewDesc(name("orchestrator_last_seen_age_seconds"), "How long ago the orchestrator last said it was alive, which it does every 15 seconds. Missing if it never has.", nil, nil),
		users:                prometheus.NewDesc(name("users"), "Regular (non-admin) accounts by state.", []string{"state"}, nil),
		nodes:                prometheus.NewDesc(name("nodes"), "Nodes by state.", []string{"state"}, nil),
		activeLoginBans:      prometheus.NewDesc(name("active_login_bans"), "Login bans currently in force, by key type.", []string{"key_type"}, nil),
		statsScrapeSucceeded: prometheus.NewDesc(name("stats_scrape_success"), "1 if the database-backed gauges were read on this scrape, 0 if the query failed.", nil, nil),
	}
}

// Describe implements prometheus.Collector.
func (c *statsCollector) Describe(ch chan<- *prometheus.Desc) {
	ch <- c.operations
	ch <- c.oldestPending
	ch <- c.orchestratorAge
	ch <- c.users
	ch <- c.nodes
	ch <- c.activeLoginBans
	ch <- c.statsScrapeSucceeded
}

// Collect implements prometheus.Collector. A failed query is reported
// through stats_scrape_success rather than failing the whole scrape, so
// the process and login metrics stay visible while the database is down.
func (c *statsCollector) Collect(ch chan<- prometheus.Metric) {
	ctx, cancel := context.WithTimeout(context.Background(), controlPlaneStatsTimeout)
	defer cancel()

	stats, err := c.st.GetControlPlaneStats(ctx)
	if err != nil {
		slog.Error("reading control plane stats for /metrics", "error", err)
		ch <- prometheus.MustNewConstMetric(c.statsScrapeSucceeded, prometheus.GaugeValue, 0)

		return
	}

	ch <- prometheus.MustNewConstMetric(c.statsScrapeSucceeded, prometheus.GaugeValue, 1)

	for status, n := range stats.OperationsByStatus {
		ch <- prometheus.MustNewConstMetric(c.operations, prometheus.GaugeValue, float64(n), status)
	}

	ch <- prometheus.MustNewConstMetric(c.oldestPending, prometheus.GaugeValue, stats.OldestPendingOperationSeconds)

	if stats.OrchestratorAgeSeconds != nil {
		ch <- prometheus.MustNewConstMetric(c.orchestratorAge, prometheus.GaugeValue, *stats.OrchestratorAgeSeconds)
	}

	ch <- prometheus.MustNewConstMetric(c.users, prometheus.GaugeValue, float64(stats.Users-stats.DisabledUsers), "active")
	ch <- prometheus.MustNewConstMetric(c.users, prometheus.GaugeValue, float64(stats.DisabledUsers), "disabled")
	ch <- prometheus.MustNewConstMetric(c.nodes, prometheus.GaugeValue, float64(stats.EnabledNodes), "enabled")
	ch <- prometheus.MustNewConstMetric(c.nodes, prometheus.GaugeValue, float64(stats.Nodes-stats.EnabledNodes), "disabled")

	for keyType, n := range stats.ActiveLoginBansByKeyType {
		ch <- prometheus.MustNewConstMetric(c.activeLoginBans, prometheus.GaugeValue, float64(n), keyType)
	}
}
