package api

import (
	"bytes"
	"errors"
	"image/jpeg"
	"io"
	"log/slog"
	"net/http"
	"strconv"
	"time"

	"github.com/ashokhin/am4bot/internal/runreport"
	"github.com/ashokhin/am4bot/internal/store"
)

// maxScreenshotSide bounds a screenshot's width and height, in pixels, so that
// a small file can't make a browser unpack an enormous picture.
const maxScreenshotSide = 4096

// handleInternalReportScreenshot stores what the game showed when a service
// failed. The node's own ambot sends it after the report of the run, which
// ?started_at= names. Authenticated like handleInternalReportRun.
func (s *Server) handleInternalReportScreenshot(w http.ResponseWriter, r *http.Request) {
	n, ok := s.nodeFromToken(w, r)
	if !ok {
		return
	}

	startedAt, err := time.Parse(time.RFC3339Nano, r.URL.Query().Get("started_at"))
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid started_at")

		return
	}

	image, err := io.ReadAll(http.MaxBytesReader(w, r.Body, runreport.MaxScreenshotBytes))

	var tooLarge *http.MaxBytesError
	if errors.As(err, &tooLarge) {
		writeError(w, http.StatusRequestEntityTooLarge, "the screenshot is too large")

		return
	}

	if err != nil {
		writeError(w, http.StatusBadRequest, "failed to read the screenshot")

		return
	}

	size, err := jpeg.DecodeConfig(bytes.NewReader(image))
	if err != nil || size.Width > maxScreenshotSide || size.Height > maxScreenshotSide {
		writeError(w, http.StatusBadRequest, "not a JPEG of a reasonable size")

		return
	}

	err = s.store.SaveRunScreenshot(r.Context(), n.ID, startedAt, r.PathValue("service"), image)
	if errors.Is(err, store.ErrNotFound) {
		writeError(w, http.StatusNotFound, "no such failure")

		return
	}

	if err != nil {
		slog.Error("saving a screenshot", "node_id", n.ID, "error", err)
		writeError(w, http.StatusInternalServerError, "failed to save the screenshot")

		return
	}

	w.WriteHeader(http.StatusNoContent)
}

// handleGetRunScreenshot answers with the screenshot of a failure in a run of
// one of the caller's own nodes.
func (s *Server) handleGetRunScreenshot(w http.ResponseWriter, r *http.Request) {
	s.writeRunScreenshot(w, r, s.ownNode)
}

// handleAdminGetRunScreenshot is handleGetRunScreenshot for any user's node.
func (s *Server) handleAdminGetRunScreenshot(w http.ResponseWriter, r *http.Request) {
	s.writeRunScreenshot(w, r, s.anyNode)
}

// writeRunScreenshot answers with the JPEG the path names, provided findNode
// finds its node for this caller.
func (s *Server) writeRunScreenshot(w http.ResponseWriter, r *http.Request, findNode nodeFinder) {
	id, ok := nodeForRuns(w, r, findNode)
	if !ok {
		return
	}

	runID, err := strconv.ParseInt(r.PathValue("run"), 10, 64)
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid run id")

		return
	}

	image, err := s.store.RunScreenshot(r.Context(), id, runID, r.PathValue("service"))
	if errors.Is(err, store.ErrNotFound) {
		writeError(w, http.StatusNotFound, "screenshot not found")

		return
	}

	if err != nil {
		slog.Error("getting a screenshot", "node_id", id, "run_id", runID, "error", err)
		writeError(w, http.StatusInternalServerError, "failed to get the screenshot")

		return
	}

	w.Header().Set("Content-Type", "image/jpeg")
	// it shows a player's account: nothing of it stays behind after signing out
	w.Header().Set("Cache-Control", "no-store")

	if _, err := w.Write(image); err != nil {
		slog.Debug("sending a screenshot", "error", err)
	}
}
