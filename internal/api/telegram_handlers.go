package api

import (
	"errors"
	"log/slog"
	"net/http"

	"github.com/ashokhin/am4bot/internal/notify"
	"github.com/ashokhin/am4bot/internal/store"
)

// telegramStatus is GET /api/me/telegram's response.
type telegramStatus struct {
	// Available is false when this deployment has no Telegram bot.
	Available bool `json:"available"`
	Linked    bool `json:"linked"`
}

// handleGetTelegram tells whether the caller gets Telegram notifications.
func (s *Server) handleGetTelegram(w http.ResponseWriter, r *http.Request) {
	if s.opts.Notifier == nil {
		writeJSON(w, http.StatusOK, telegramStatus{})

		return
	}

	userID, err := s.currentUserID(r)
	if err == nil {
		_, err = s.store.GetTelegramLink(r.Context(), userID)
	}

	if err != nil && !errors.Is(err, store.ErrNotFound) {
		slog.Error("getting telegram link", "error", err)
		writeError(w, http.StatusInternalServerError, "failed to get telegram status")

		return
	}

	writeJSON(w, http.StatusOK, telegramStatus{Available: true, Linked: err == nil})
}

// linkTelegramRequest is POST /api/me/telegram/link's body.
type linkTelegramRequest struct {
	// Language is the interface language, used for the messages too.
	Language string `json:"language"`
}

// linkTelegramResponse is POST /api/me/telegram/link's response.
type linkTelegramResponse struct {
	// URL opens the bot's chat; pressing Start there completes the link.
	URL string `json:"url"`
}

// handleLinkTelegram hands out a one-time link that connects the caller's
// Telegram once they press Start in the chat it opens. Nothing is stored
// before that.
func (s *Server) handleLinkTelegram(w http.ResponseWriter, r *http.Request) {
	if s.opts.Notifier == nil {
		writeError(w, http.StatusServiceUnavailable, "telegram notifications are not configured")

		return
	}

	var req linkTelegramRequest
	if err := readJSON(w, r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid request body")

		return
	}

	userID, err := s.currentUserID(r)
	if err != nil {
		slog.Error("resolving current user", "error", err)
		writeError(w, http.StatusInternalServerError, "failed to create a telegram link")

		return
	}

	url, err := s.opts.Notifier.Link(userID, claimsFromContext(r.Context()).Login, req.Language)
	if err != nil {
		if errors.Is(err, notify.ErrNotReady) {
			writeError(w, http.StatusServiceUnavailable, "telegram can't be reached right now")

			return
		}

		slog.Error("creating telegram link", "error", err)
		writeError(w, http.StatusInternalServerError, "failed to create a telegram link")

		return
	}

	s.audit(r, "connect_telegram", "")
	writeJSON(w, http.StatusOK, linkTelegramResponse{URL: url})
}

// handleUnlinkTelegram stops the caller's Telegram notifications.
func (s *Server) handleUnlinkTelegram(w http.ResponseWriter, r *http.Request) {
	userID, err := s.currentUserID(r)
	if err == nil {
		err = s.store.DeleteTelegramLink(r.Context(), userID)
	}

	if err != nil {
		slog.Error("deleting telegram link", "error", err)
		writeError(w, http.StatusInternalServerError, "failed to disconnect telegram")

		return
	}

	s.audit(r, "disconnect_telegram", "")
	w.WriteHeader(http.StatusNoContent)
}
