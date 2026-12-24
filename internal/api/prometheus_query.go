package api

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"
)

// queryAllMetrics runs one instant PromQL query per entry in
// exposedMetrics, concurrently (there are over a dozen, and each is a
// separate HTTP round trip to Prometheus), filtered by userUUID.
func (s *Server) queryAllMetrics(ctx context.Context, prometheusURL, userUUID string) ([]metricSeries, error) {
	var (
		mu sync.Mutex
		wg sync.WaitGroup
		// Never nil: a user with no matching series (e.g. no nodes
		// provisioned yet) must get back `"series": []`, not `null` --
		// the frontend range-iterates this directly.
		result   = []metricSeries{}
		firstErr error
	)

	for _, metric := range exposedMetrics {
		wg.Add(1)

		go func(metric string) {
			defer wg.Done()

			series, err := s.queryOneMetric(ctx, prometheusURL, metric, userUUID)

			mu.Lock()
			defer mu.Unlock()

			if err != nil {
				if firstErr == nil {
					firstErr = err
				}

				return
			}

			result = append(result, series...)
		}(metric)
	}

	wg.Wait()

	if firstErr != nil {
		return nil, firstErr
	}

	return result, nil
}

// queryAllMetricsDelta is queryAllMetrics' counterpart for deltaMetrics --
// one delta(...) instant query per entry, concurrently. period must
// already be validated against deltaPeriods by the caller.
func (s *Server) queryAllMetricsDelta(ctx context.Context, prometheusURL, userUUID, period string) ([]metricSeries, error) {
	var (
		mu       sync.Mutex
		wg       sync.WaitGroup
		result   = []metricSeries{}
		firstErr error
	)

	for _, metric := range deltaMetrics {
		wg.Add(1)

		go func(metric string) {
			defer wg.Done()

			series, err := s.queryOneMetricDelta(ctx, prometheusURL, metric, userUUID, period)

			mu.Lock()
			defer mu.Unlock()

			if err != nil {
				if firstErr == nil {
					firstErr = err
				}

				return
			}

			result = append(result, series...)
		}(metric)
	}

	wg.Wait()

	if firstErr != nil {
		return nil, firstErr
	}

	return result, nil
}

// queryBalanceRange runs one query_range call for balanceMetric, scoped
// to the caller's user_uuid and balanceAccountType, over [now-period, now]
// at rangeStepFor[period]'s resolution. period must already be validated
// against deltaPeriods by the caller.
func (s *Server) queryBalanceRange(ctx context.Context, prometheusURL, userUUID, period string) ([]metricSeries, error) {
	query := fmt.Sprintf(`%s{user_uuid=%q,type=%q}`, balanceMetric, userUUID, balanceAccountType)

	parsed, err := s.runRangeQuery(ctx, prometheusURL, query, period)
	if err != nil {
		return nil, err
	}

	return toMetricSeriesRange(parsed, balanceMetric), nil
}

// promQueryResponse is the subset of Prometheus' instant-query response
// (https://prometheus.io/docs/prometheus/latest/querying/api/#instant-queries)
// this cares about.
type promQueryResponse struct {
	Status string `json:"status"`
	Data   struct {
		Result []struct {
			Metric map[string]string `json:"metric"`
			Value  [2]any            `json:"value"` // [unix_timestamp(float64), value(string)]
		} `json:"result"`
	} `json:"data"`
	Error string `json:"error"`
}

func (s *Server) queryOneMetric(ctx context.Context, prometheusURL, metric, userUUID string) ([]metricSeries, error) {
	query := fmt.Sprintf(`%s{user_uuid=%q}`, metric, userUUID)

	parsed, err := s.runInstantQuery(ctx, prometheusURL, query)
	if err != nil {
		return nil, err
	}

	return toMetricSeries(parsed, metric), nil
}

// queryOneMetricDelta is queryOneMetric's counterpart for the "how much
// changed over this window" widget: how much a counter gained over the last
// `period`. period must already be validated against deltaPeriods by the
// caller.
//
// This is increase(metric[period]), not "current value minus the value
// `period` ago". deltaMetrics are real Counters that restart from zero
// whenever a node's container is recreated (an image update, a config
// change), and subtraction across such a restart goes negative (a widget
// once showed "+-1569"); increase() detects the drop as a reset and counts
// the counter from zero again, so restarts inside the window don't matter.
//
// A node with less history than `period` (a brand-new metric, a young node)
// is handled without any special case: Prometheus only extrapolates a
// series to the window edges when its samples come close to them, so
// increase() over a window longer than the history is simply the gain over
// the history that exists. Those nodes additionally get Since, the time
// that history starts, so the UI can say "since 15:59" instead of implying
// the number spans the whole period. It undercounts by whatever happened
// before the first scrape.
func (s *Server) queryOneMetricDelta(ctx context.Context, prometheusURL, metric, userUUID, period string) ([]metricSeries, error) {
	dur, err := parsePromDuration(period)
	if err != nil {
		return nil, fmt.Errorf("parsing period %q: %w", period, err)
	}

	selector := fmt.Sprintf(`%s{user_uuid=%q}`, metric, userUUID)

	parsed, err := s.runInstantQuery(ctx, prometheusURL, fmt.Sprintf(`increase(%s[%s])`, selector, period))
	if err != nil {
		return nil, err
	}

	series := toMetricSeries(parsed, metric)

	// min_over_time(timestamp(...)) over a 1m subquery: the earliest
	// evaluation step at which the series has a sample, i.e. when its
	// history in this window begins (accurate to about a minute).
	sinceParsed, err := s.runInstantQuery(ctx, prometheusURL, fmt.Sprintf(`min_over_time(timestamp(%s)[%s:1m])`, selector, period))
	if err != nil {
		return nil, err
	}

	sinceByNode := make(map[int64]float64)

	for _, p := range toMetricSeries(sinceParsed, metric) {
		if p.NodeID != nil {
			sinceByNode[*p.NodeID] = p.Value
		}
	}

	windowStart := time.Now().Add(-dur)

	for i := range series {
		if series[i].NodeID == nil {
			continue
		}

		since, ok := sinceByNode[*series[i].NodeID]
		if !ok || !time.Unix(int64(since), 0).After(windowStart.Add(partialHistoryTolerance)) {
			continue
		}

		series[i].Since = &since
	}

	return series, nil
}

// partialHistoryTolerance is how far after the window's start a series' first
// sample may fall before its delta is reported as covering only part of the
// window (Since): enough to absorb the subquery's 1m resolution and scrape
// jitter, so a node with a full window of history isn't mislabeled.
const partialHistoryTolerance = 3 * time.Minute

// runInstantQuery is the shared HTTP/JSON plumbing behind an instant
// PromQL query (https://prometheus.io/docs/prometheus/latest/querying/api/#instant-queries)
// - query is either a bare metric selector or a full PromQL expression
// (e.g. wrapped in delta(...)); either way Prometheus' /api/v1/query
// handles it the same way.
func (s *Server) runInstantQuery(ctx context.Context, prometheusURL, query string) (promQueryResponse, error) {
	reqURL := prometheusURL + "/api/v1/query?" + url.Values{"query": {query}}.Encode()

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, reqURL, nil)
	if err != nil {
		return promQueryResponse{}, fmt.Errorf("building prometheus request: %w", err)
	}

	resp, err := s.httpClient.Do(req)
	if err != nil {
		return promQueryResponse{}, fmt.Errorf("calling prometheus: %w", err)
	}
	defer resp.Body.Close()

	var parsed promQueryResponse
	if err := json.NewDecoder(resp.Body).Decode(&parsed); err != nil {
		return promQueryResponse{}, fmt.Errorf("decoding prometheus response: %w", err)
	}

	if parsed.Status != "success" {
		return promQueryResponse{}, fmt.Errorf("prometheus query %q failed: %s", query, parsed.Error)
	}

	return parsed, nil
}

// toMetricSeries maps a parsed instant-query response onto our own
// metricSeries shape, tagging every point with the metric name the
// caller queried under (a delta(...)-wrapped query's result labels don't
// carry a __name__, so this can't be recovered from parsed itself).
func toMetricSeries(parsed promQueryResponse, metric string) []metricSeries {
	series := make([]metricSeries, 0, len(parsed.Data.Result))

	for _, r := range parsed.Data.Result {
		ts, _ := r.Value[0].(float64)

		valStr, _ := r.Value[1].(string)

		val, err := strconv.ParseFloat(valStr, 64)
		if err != nil {
			continue
		}

		point := metricSeries{Metric: metric, Service: r.Metric["service"], Value: val, Timestamp: ts}

		if nodeIDStr, ok := r.Metric["node_id"]; ok {
			if nodeID, err := strconv.ParseInt(nodeIDStr, 10, 64); err == nil {
				point.NodeID = &nodeID
			}
		}

		series = append(series, point)
	}

	return series
}

// promRangeQueryResponse is the subset of Prometheus' range-query
// response (https://prometheus.io/docs/prometheus/latest/querying/api/#range-queries)
// this cares about - Values (plural, a whole series of [timestamp,
// value] pairs) in place of instant-query's single Value.
type promRangeQueryResponse struct {
	Status string `json:"status"`
	Data   struct {
		Result []struct {
			Metric map[string]string `json:"metric"`
			Values [][2]any          `json:"values"`
		} `json:"result"`
	} `json:"data"`
	Error string `json:"error"`
}

// runRangeQuery is runInstantQuery's counterpart for /api/v1/query_range,
// covering [now-period, now] at rangeStepFor[period]'s resolution. period
// must already be validated against deltaPeriods (and therefore
// rangeStepFor) by the caller.
func (s *Server) runRangeQuery(ctx context.Context, prometheusURL, query, period string) (promRangeQueryResponse, error) {
	now := time.Now()

	dur, err := parsePromDuration(period)
	if err != nil {
		return promRangeQueryResponse{}, fmt.Errorf("parsing period %q: %w", period, err)
	}

	params := url.Values{
		"query": {query},
		"start": {strconv.FormatInt(now.Add(-dur).Unix(), 10)},
		"end":   {strconv.FormatInt(now.Unix(), 10)},
		"step":  {rangeStepFor[period]},
	}

	reqURL := prometheusURL + "/api/v1/query_range?" + params.Encode()

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, reqURL, nil)
	if err != nil {
		return promRangeQueryResponse{}, fmt.Errorf("building prometheus request: %w", err)
	}

	resp, err := s.httpClient.Do(req)
	if err != nil {
		return promRangeQueryResponse{}, fmt.Errorf("calling prometheus: %w", err)
	}
	defer resp.Body.Close()

	var parsed promRangeQueryResponse
	if err := json.NewDecoder(resp.Body).Decode(&parsed); err != nil {
		return promRangeQueryResponse{}, fmt.Errorf("decoding prometheus response: %w", err)
	}

	if parsed.Status != "success" {
		return promRangeQueryResponse{}, fmt.Errorf("prometheus query %q failed: %s", query, parsed.Error)
	}

	return parsed, nil
}

// parsePromDuration parses one of deltaPeriods' fixed strings ("24h",
// "3d", ...) as a Go time.Duration - time.ParseDuration itself doesn't
// accept a "d" (day) unit, so the day-based periods get expanded to
// hours first. Only ever called with an already-validated period, so an
// error here would be a programming error (a new deltaPeriods entry
// added without a matching case), not a runtime condition.
func parsePromDuration(period string) (time.Duration, error) {
	if days, ok := strings.CutSuffix(period, "d"); ok {
		n, err := strconv.Atoi(days)
		if err != nil {
			return 0, err
		}

		return time.Duration(n) * 24 * time.Hour, nil
	}

	return time.ParseDuration(period)
}

// toMetricSeriesRange is toMetricSeries' counterpart for a range-query
// response: one metricSeries entry per [timestamp, value] point (not one
// per series), tagged with the metric name and node_id the same way.
func toMetricSeriesRange(parsed promRangeQueryResponse, metric string) []metricSeries {
	series := []metricSeries{}

	for _, r := range parsed.Data.Result {
		var nodeID *int64

		if nodeIDStr, ok := r.Metric["node_id"]; ok {
			if id, err := strconv.ParseInt(nodeIDStr, 10, 64); err == nil {
				nodeID = &id
			}
		}

		for _, v := range r.Values {
			ts, _ := v[0].(float64)

			valStr, _ := v[1].(string)

			val, err := strconv.ParseFloat(valStr, 64)
			if err != nil {
				continue
			}

			series = append(series, metricSeries{Metric: metric, NodeID: nodeID, Value: val, Timestamp: ts})
		}
	}

	return series
}

// defaultMetricsHTTPClient is a short-timeout client for the Prometheus
// round trips above - a hung or unreachable Prometheus must not hang the
// request indefinitely.
func defaultMetricsHTTPClient() *http.Client {
	return &http.Client{Timeout: 10 * time.Second}
}
