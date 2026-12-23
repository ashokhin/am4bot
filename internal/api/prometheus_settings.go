package api

import (
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/url"
	"strings"

	"github.com/ashokhin/am4bot/internal/store"
)

type prometheusSettingsResponse struct {
	Configured bool   `json:"configured"`
	URL        string `json:"url,omitempty"`
}

// handleGetPrometheusSettings is admin-only.
func (s *Server) handleGetPrometheusSettings(w http.ResponseWriter, r *http.Request) {
	settings, err := s.store.GetPrometheusSettings(r.Context())
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			writeJSON(w, http.StatusOK, prometheusSettingsResponse{Configured: false})

			return
		}

		slog.Error("getting prometheus settings", "error", err)
		writeError(w, http.StatusInternalServerError, "failed to load prometheus settings")

		return
	}

	writeJSON(w, http.StatusOK, prometheusSettingsResponse{Configured: true, URL: settings.URL})
}

type setPrometheusSettingsRequest struct {
	URL string `json:"url"`
}

// handleSetPrometheusSettings is admin-only.
func (s *Server) handleSetPrometheusSettings(w http.ResponseWriter, r *http.Request) {
	var req setPrometheusSettingsRequest
	if err := readJSON(w, r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid request body")

		return
	}

	if req.URL == "" {
		writeError(w, http.StatusBadRequest, "url is required")

		return
	}

	prometheusURL, err := normalizePrometheusURL(req.URL)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())

		return
	}

	settings, err := s.store.SetPrometheusSettings(r.Context(), prometheusURL)
	if err != nil {
		slog.Error("setting prometheus settings", "error", err)
		writeError(w, http.StatusInternalServerError, "failed to set prometheus settings")

		return
	}

	s.audit(r, "set_prometheus_settings", settings.URL)
	writeJSON(w, http.StatusOK, prometheusSettingsResponse{Configured: true, URL: settings.URL})
}

// normalizePrometheusURL checks raw is an http(s) base URL that the
// query helpers can append "/api/v1/query" to, and strips any trailing
// slash so that append never produces a double slash. A query string or
// fragment is refused: it would end up in the middle of every request
// URL and silently break all metrics queries.
func normalizePrometheusURL(raw string) (string, error) {
	u, err := url.Parse(raw)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return "", fmt.Errorf("url must be an absolute http or https URL")
	}

	if u.RawQuery != "" || u.ForceQuery || u.Fragment != "" {
		return "", fmt.Errorf("url must not contain a query string or fragment")
	}

	return strings.TrimRight(raw, "/"), nil
}
