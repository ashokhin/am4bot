// Package api's metrics endpoint proxies a fixed set of PromQL queries to
// the admin-configured Prometheus instance (store.PrometheusSettings),
// always with a server-side `{user_uuid="<caller's own uuid>"}` selector
// - never a client-supplied one - so a signed-in user can only ever see
// their own nodes' metrics. Every node's metrics carry that label because
// cmd/orchestrator's file_sd targets file tags each scrape target with
// its owning user's uuid (see cmd/orchestrator/prometheus_sd.go); ambot
// itself never needs to know its own tenant.
//
// Only a fixed, hardcoded list of metric names is ever queried - the
// caller supplies no PromQL of their own - which is also what makes the
// server-side label injection safe without needing a real PromQL parser:
// every query this builds is `<our own fixed metric name>{user_uuid="<a
// uuid.UUID's own .String() form>"}`, never user-controlled text.
package api

import (
	"errors"
	"fmt"
	"log/slog"
	"net/http"

	"github.com/google/uuid"

	"github.com/ashokhin/am4bot/internal/store"
)

// exposedMetrics is every scalar (non-vector) gauge internal/metrics
// publishes that's useful on a per-user dashboard - see
// internal/metrics/prometheus.go. GaugeVec metrics (labeled by aircraft,
// currency, etc.) are deliberately left out of this first version; they
// need a richer widget than a single stat tile.
var exposedMetrics = []string{
	"up",
	// Bare name, no "am4_" prefix - see its own doc comment in
	// internal/metrics/prometheus.go (StartTimeSeconds).
	"process_start_time_seconds",
	"am4_duration_seconds",
	"am4_last_run_timestamp_seconds",
	"am4_next_scheduled_run_timestamp_seconds",
	"am4_company_rank",
	"am4_company_training_points",
	"am4_ac_fleet_size",
	"am4_ac_routes",
	"am4_company_hubs",
	"am4_ac_hangar_capacity",
	"am4_company_share_value",
	"am4_stats_flights_operated_total",
	"am4_alliance_contributed_total",
	"am4_alliance_contributed_per_day",
	"am4_alliance_flights_total",
	"am4_alliance_season_money",
	// The one labeled metric here: one series per service, told apart by
	// metricSeries.Service.
	"am4_service_consecutive_failures",
}

// deltaMetrics is the metrics worth showing as a "how much changed over
// this window" delta - currently just am4_flights_departed_total, a
// real Counter this node's own depart service increments locally (see
// internal/bot/depart.go and internal/metrics/prometheus.go's doc
// comment on it). Deliberately NOT am4_stats_flights_operated_total (an
// early version of this widget used that instead): it's the whole
// airline account's lifetime flights, read off a game page, identical
// across every node logged into the same account regardless of which
// services that node runs - so a node with only e.g. a maintenance
// service enabled, no depart at all, showed a nonzero "flights
// dispatched" delta simply because ANOTHER node on the same account had
// depart enabled. am4_flights_departed_total has no such cross-node
// leakage: it only ever grows when THIS node's own depart() dispatches
// aircraft, and reads 0/no-data for a node that never runs depart.
var deltaMetrics = []string{
	"am4_flights_departed_total",
}

// deltaPeriods is the fixed set of lookback windows both the delta
// widget's and the balance chart's period buttons offer - validated
// against, never passed through client-supplied text straight into a
// PromQL range vector or a query_range start time, even though a plain
// duration string couldn't inject anything unsafe on its own; keeping
// this list authoritative also means the UI can't ask for a window the
// backend didn't intend to support.
var deltaPeriods = map[string]bool{
	"1h":  true,
	"6h":  true,
	"12h": true,
	"24h": true,
	"3d":  true,
	"7d":  true,
	"14d": true,
	"30d": true,
}

// rangeStepFor is query_range's resolution for each of deltaPeriods --
// chosen to keep every period at roughly 150-350 points, plenty smooth
// for a line chart without asking Prometheus (or the browser) to push
// thousands of points for a 30-day window.
var rangeStepFor = map[string]string{
	"1h":  "30s",
	"6h":  "2m",
	"12h": "5m",
	"24h": "5m",
	"3d":  "20m",
	"7d":  "1h",
	"14d": "2h",
	"30d": "4h",
}

// balanceMetric is the one gauge the balance-over-time chart plots --
// am4_company_money is a GaugeVec keyed by in-game account name (see
// internal/bot/money.go), and "Airline account" is the company's main
// balance, the same figure a player watches in-game; the bot's other
// tracked accounts (maintenance/marketing/training reserves, ...) aren't
// exposed here.
const balanceMetric = "am4_company_money"
const balanceAccountType = "Airline account"

type metricsResponse struct {
	Configured bool           `json:"configured"`
	Series     []metricSeries `json:"series"`
}

type metricSeries struct {
	Metric string `json:"metric"`
	NodeID *int64 `json:"node_id,omitempty"`
	// Service is set for metrics kept per bot service.
	Service   string  `json:"service,omitempty"`
	Value     float64 `json:"value"`
	Timestamp float64 `json:"timestamp"`
	// Since is set only on a delta value computed from less history than
	// the requested period (see queryOneMetricDelta): the unix time that
	// value counts from, so the UI can say "since 15:59" instead of
	// implying it spans the whole period.
	Since *float64 `json:"since,omitempty"`
}

func (s *Server) handleGetMetrics(w http.ResponseWriter, r *http.Request) {
	claims := claimsFromContext(r.Context())

	settings, err := s.store.GetPrometheusSettings(r.Context())
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			writeJSON(w, http.StatusOK, metricsResponse{Configured: false})

			return
		}

		slog.Error("getting prometheus settings", "error", err)
		writeError(w, http.StatusInternalServerError, "failed to load metrics")

		return
	}

	series, err := s.queryAllMetrics(r.Context(), settings.URL, claims.UserUUID.String())
	if err != nil {
		slog.Error("querying prometheus", "error", err)
		writeError(w, http.StatusInternalServerError, "failed to query metrics")

		return
	}

	writeJSON(w, http.StatusOK, metricsResponse{Configured: true, Series: series})
}

// parseDeltaPeriod reads and validates the "period" query parameter
// against deltaPeriods - shared by handleGetMetricsDelta and
// handleAdminGetMetricsDelta.
func parseDeltaPeriod(r *http.Request) (string, error) {
	period := r.URL.Query().Get("period")
	if !deltaPeriods[period] {
		return "", fmt.Errorf("period must be one of 1h, 6h, 12h, 24h, 3d, 7d, 14d, 30d")
	}

	return period, nil
}

func (s *Server) handleGetMetricsDelta(w http.ResponseWriter, r *http.Request) {
	claims := claimsFromContext(r.Context())

	period, err := parseDeltaPeriod(r)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())

		return
	}

	settings, err := s.store.GetPrometheusSettings(r.Context())
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			writeJSON(w, http.StatusOK, metricsResponse{Configured: false})

			return
		}

		slog.Error("getting prometheus settings", "error", err)
		writeError(w, http.StatusInternalServerError, "failed to load metrics")

		return
	}

	series, err := s.queryAllMetricsDelta(r.Context(), settings.URL, claims.UserUUID.String(), period)
	if err != nil {
		slog.Error("querying prometheus", "error", err)
		writeError(w, http.StatusInternalServerError, "failed to query metrics")

		return
	}

	writeJSON(w, http.StatusOK, metricsResponse{Configured: true, Series: series})
}

// handleAdminGetMetricsDelta is the admin counterpart of
// handleGetMetricsDelta, mirroring handleAdminGetMetrics' user_uuid
// query parameter.
func (s *Server) handleAdminGetMetricsDelta(w http.ResponseWriter, r *http.Request) {
	userUUID := r.URL.Query().Get("user_uuid")
	if userUUID == "" {
		writeError(w, http.StatusBadRequest, "user_uuid query parameter is required")

		return
	}

	parsedUUID, err := uuid.Parse(userUUID)
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid user_uuid")

		return
	}

	period, err := parseDeltaPeriod(r)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())

		return
	}

	if _, err := s.store.GetUserByUUID(r.Context(), parsedUUID); err != nil {
		if errors.Is(err, store.ErrNotFound) {
			writeError(w, http.StatusNotFound, "user not found")

			return
		}

		slog.Error("looking up user for admin metrics", "error", err)
		writeError(w, http.StatusInternalServerError, "failed to load metrics")

		return
	}

	settings, err := s.store.GetPrometheusSettings(r.Context())
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			writeJSON(w, http.StatusOK, metricsResponse{Configured: false})

			return
		}

		slog.Error("getting prometheus settings", "error", err)
		writeError(w, http.StatusInternalServerError, "failed to load metrics")

		return
	}

	series, err := s.queryAllMetricsDelta(r.Context(), settings.URL, userUUID, period)
	if err != nil {
		slog.Error("querying prometheus", "error", err)
		writeError(w, http.StatusInternalServerError, "failed to query metrics")

		return
	}

	writeJSON(w, http.StatusOK, metricsResponse{Configured: true, Series: series})
}

// handleGetMetricsBalance backs the balance-over-time chart: one
// query_range call for balanceMetric across the whole selected period,
// per node. Unlike the scalar/delta endpoints above (one point per
// metric per node), each metricSeries entry in the response is one POINT
// of a node's line - the frontend groups by node_id itself.
func (s *Server) handleGetMetricsBalance(w http.ResponseWriter, r *http.Request) {
	claims := claimsFromContext(r.Context())

	period, err := parseDeltaPeriod(r)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())

		return
	}

	settings, err := s.store.GetPrometheusSettings(r.Context())
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			writeJSON(w, http.StatusOK, metricsResponse{Configured: false})

			return
		}

		slog.Error("getting prometheus settings", "error", err)
		writeError(w, http.StatusInternalServerError, "failed to load metrics")

		return
	}

	series, err := s.queryBalanceRange(r.Context(), settings.URL, claims.UserUUID.String(), period)
	if err != nil {
		slog.Error("querying prometheus", "error", err)
		writeError(w, http.StatusInternalServerError, "failed to query metrics")

		return
	}

	writeJSON(w, http.StatusOK, metricsResponse{Configured: true, Series: series})
}

// handleAdminGetMetricsBalance is the admin counterpart of
// handleGetMetricsBalance, mirroring handleAdminGetMetrics' user_uuid
// query parameter.
func (s *Server) handleAdminGetMetricsBalance(w http.ResponseWriter, r *http.Request) {
	userUUID := r.URL.Query().Get("user_uuid")
	if userUUID == "" {
		writeError(w, http.StatusBadRequest, "user_uuid query parameter is required")

		return
	}

	parsedUUID, err := uuid.Parse(userUUID)
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid user_uuid")

		return
	}

	period, err := parseDeltaPeriod(r)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())

		return
	}

	if _, err := s.store.GetUserByUUID(r.Context(), parsedUUID); err != nil {
		if errors.Is(err, store.ErrNotFound) {
			writeError(w, http.StatusNotFound, "user not found")

			return
		}

		slog.Error("looking up user for admin metrics", "error", err)
		writeError(w, http.StatusInternalServerError, "failed to load metrics")

		return
	}

	settings, err := s.store.GetPrometheusSettings(r.Context())
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			writeJSON(w, http.StatusOK, metricsResponse{Configured: false})

			return
		}

		slog.Error("getting prometheus settings", "error", err)
		writeError(w, http.StatusInternalServerError, "failed to load metrics")

		return
	}

	series, err := s.queryBalanceRange(r.Context(), settings.URL, userUUID, period)
	if err != nil {
		slog.Error("querying prometheus", "error", err)
		writeError(w, http.StatusInternalServerError, "failed to query metrics")

		return
	}

	writeJSON(w, http.StatusOK, metricsResponse{Configured: true, Series: series})
}

// handleAdminGetMetrics is the admin counterpart of handleGetMetrics: an
// admin has no nodes of their own (see requireNonAdminUser's doc
// comment), but can look up any user's metrics by uuid - still always a
// hard server-side label filter, just parameterized by an admin-supplied
// user_uuid instead of the caller's own.
func (s *Server) handleAdminGetMetrics(w http.ResponseWriter, r *http.Request) {
	userUUID := r.URL.Query().Get("user_uuid")
	if userUUID == "" {
		writeError(w, http.StatusBadRequest, "user_uuid query parameter is required")

		return
	}

	// Validate it's a real user's uuid - not because an invalid one would
	// be unsafe to embed in the PromQL selector (see this file's own doc
	// comment on why that's already safe), just so a typo returns a clear
	// 404 instead of a silently-empty series list.
	parsedUUID, err := uuid.Parse(userUUID)
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid user_uuid")

		return
	}

	if _, err := s.store.GetUserByUUID(r.Context(), parsedUUID); err != nil {
		if errors.Is(err, store.ErrNotFound) {
			writeError(w, http.StatusNotFound, "user not found")

			return
		}

		slog.Error("looking up user for admin metrics", "error", err)
		writeError(w, http.StatusInternalServerError, "failed to load metrics")

		return
	}

	settings, err := s.store.GetPrometheusSettings(r.Context())
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			writeJSON(w, http.StatusOK, metricsResponse{Configured: false})

			return
		}

		slog.Error("getting prometheus settings", "error", err)
		writeError(w, http.StatusInternalServerError, "failed to load metrics")

		return
	}

	series, err := s.queryAllMetrics(r.Context(), settings.URL, userUUID)
	if err != nil {
		slog.Error("querying prometheus", "error", err)
		writeError(w, http.StatusInternalServerError, "failed to query metrics")

		return
	}

	writeJSON(w, http.StatusOK, metricsResponse{Configured: true, Series: series})
}
