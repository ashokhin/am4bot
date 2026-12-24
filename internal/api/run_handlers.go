package api

import (
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"regexp"
	"strconv"

	"github.com/ashokhin/am4bot/internal/runreport"
	"github.com/ashokhin/am4bot/internal/store"
)

// Page sizes for the run history endpoints.
const (
	defaultRunsPageSize = 20
	maxRunsPageSize     = 200
)

// Bounds on what a node may put into one run report.
const (
	maxReportedServices   = 64
	maxRunDurationSeconds = 24 * 60 * 60
)

// serviceNamePattern is what a service name in a run report must look like.
var serviceNamePattern = regexp.MustCompile(`^[a-z][a-z0-9_]{0,63}$`)

// handleInternalReportRun stores the report a node's own ambot container
// sends after each run. Authenticated like handleInternalGetNodeConfig, so a
// node can only ever write its own history.
func (s *Server) handleInternalReportRun(w http.ResponseWriter, r *http.Request) {
	n, ok := s.nodeFromToken(w, r)
	if !ok {
		return
	}

	var report runreport.Report
	if err := readJSON(w, r, &report); err != nil {
		writeError(w, http.StatusBadRequest, "invalid request body")

		return
	}

	if err := normalizeRunReport(&report); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())

		return
	}

	if err := s.store.RecordNodeRun(r.Context(), n.ID, report); err != nil {
		slog.Error("recording node run", "node_id", n.ID, "error", err)
		writeError(w, http.StatusInternalServerError, "failed to record the run")

		return
	}

	// a skipped run says nothing about the services
	if s.opts.Notifier != nil && !report.Skipped {
		if err := s.opts.Notifier.RunReported(r.Context(), n); err != nil {
			slog.Error("notifying about a run", "node_id", n.ID, "error", err)
		}
	}

	w.WriteHeader(http.StatusNoContent)
}

// normalizeRunReport rejects a report no ambot would send and cleans the
// error texts, which are shown to people.
func normalizeRunReport(report *runreport.Report) error {
	if report.StartedAt.IsZero() {
		return errors.New("started_at is required")
	}

	if report.DurationSeconds < 0 || report.DurationSeconds > maxRunDurationSeconds {
		return errors.New("duration_seconds is out of range")
	}

	if report.Skipped && (report.DurationSeconds != 0 || len(report.Failures) > 0 || len(report.NotRun) > 0) {
		return errors.New("a skipped run has no result")
	}

	if len(report.Failures) > maxReportedServices || len(report.NotRun) > maxReportedServices {
		return errors.New("too many services")
	}

	for i := range report.Failures {
		if !serviceNamePattern.MatchString(report.Failures[i].Service) {
			return errors.New("invalid service name")
		}

		report.Failures[i].Error = runreport.CleanError(report.Failures[i].Error)
	}

	for _, name := range report.NotRun {
		if !serviceNamePattern.MatchString(name) {
			return errors.New("invalid service name")
		}
	}

	return nil
}

// runsPage is the run history endpoints' response. NextBefore is the
// "before" value for the next (older) page, 0 when there is none.
type runsPage struct {
	Runs       []store.NodeRun `json:"runs"`
	NextBefore int64           `json:"next_before"`
}

// handleListNodeRuns returns the run history of one of the caller's own
// nodes, newest first, paged with ?before=<id>&limit=<n>.
func (s *Server) handleListNodeRuns(w http.ResponseWriter, r *http.Request) {
	s.writeNodeRuns(w, r, s.ownNode)
}

// handleRunNode queues a run of one of the caller's own nodes, outside its
// schedule. It answers before the run starts; the result shows up in the
// run history like any other.
func (s *Server) handleRunNode(w http.ResponseWriter, r *http.Request) {
	userID, err := s.currentUserID(r)
	if err != nil {
		slog.Error("resolving current user", "error", err)
		writeError(w, http.StatusInternalServerError, "failed to start a run")

		return
	}

	id, err := nodeIDFromPath(r)
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid node id")

		return
	}

	n, err := s.store.GetNode(r.Context(), userID, id)
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			writeError(w, http.StatusNotFound, "node not found")

			return
		}

		slog.Error("getting node", "error", err)
		writeError(w, http.StatusInternalServerError, "failed to start a run")

		return
	}

	if !n.Enabled {
		writeError(w, http.StatusConflict, "the node is disabled")

		return
	}

	if err := s.store.EnqueueRun(r.Context(), n.ID); err != nil {
		slog.Error("enqueueing a run", "node_id", n.ID, "error", err)
		writeError(w, http.StatusInternalServerError, "failed to start a run")

		return
	}

	s.audit(r, "run_node", strconv.FormatInt(n.ID, 10))
	w.WriteHeader(http.StatusAccepted)
}

// handleAdminListNodeRuns is handleListNodeRuns for any user's node.
func (s *Server) handleAdminListNodeRuns(w http.ResponseWriter, r *http.Request) {
	s.writeNodeRuns(w, r, s.anyNode)
}

// nodeFinder checks that the caller of a request may see the runs of a node.
// It returns store.ErrNotFound if not, the same as for a node that isn't there.
type nodeFinder func(r *http.Request, id int64) error

// ownNode is the nodeFinder for users: they see their own nodes only.
func (s *Server) ownNode(r *http.Request, id int64) error {
	userID, err := s.currentUserID(r)
	if err != nil {
		return fmt.Errorf("resolving current user: %w", err)
	}

	_, err = s.store.GetNode(r.Context(), userID, id)

	return err
}

// anyNode is the nodeFinder for admins.
func (s *Server) anyNode(r *http.Request, id int64) error {
	_, err := s.store.GetNodeByID(r.Context(), id)

	return err
}

// nodeForRuns returns the id of the node the path names, provided findNode
// finds it for this caller. Otherwise it has answered the request.
func nodeForRuns(w http.ResponseWriter, r *http.Request, findNode nodeFinder) (int64, bool) {
	id, err := nodeIDFromPath(r)
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid node id")

		return 0, false
	}

	err = findNode(r, id)
	if errors.Is(err, store.ErrNotFound) {
		writeError(w, http.StatusNotFound, "node not found")

		return 0, false
	}

	if err != nil {
		slog.Error("getting node", "node_id", id, "error", err)
		writeError(w, http.StatusInternalServerError, "failed to get node")

		return 0, false
	}

	return id, true
}

// writeNodeRuns answers with a page of the runs of the node the path names,
// provided findNode finds it for this caller.
func (s *Server) writeNodeRuns(w http.ResponseWriter, r *http.Request, findNode nodeFinder) {
	before, limit, ok := pageParams(w, r, defaultRunsPageSize, maxRunsPageSize)
	if !ok {
		return
	}

	id, ok := nodeForRuns(w, r, findNode)
	if !ok {
		return
	}

	runs, err := s.store.ListNodeRuns(r.Context(), id, before, limit)
	if err != nil {
		slog.Error("listing node runs", "node_id", id, "error", err)
		writeError(w, http.StatusInternalServerError, "failed to list runs")

		return
	}

	page := runsPage{Runs: runs}
	if len(runs) == limit {
		page.NextBefore = runs[len(runs)-1].ID
	}

	writeJSON(w, http.StatusOK, page)
}
