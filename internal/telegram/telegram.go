// Package telegram is a client for the few Telegram Bot API methods the
// control plane needs to send notifications.
package telegram

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"
)

// DefaultAPIURL is the public Bot API server.
const DefaultAPIURL = "https://api.telegram.org"

const (
	// PollTimeout is how long one GetUpdates call waits for a message.
	PollTimeout = 50 * time.Second
	// maxResponseBytes bounds one API response.
	maxResponseBytes = 4 << 20
)

// Client calls the Bot API as one bot.
type Client struct {
	baseURL    string
	httpClient *http.Client
}

// NewClient returns a Client for the bot token belongs to. The connection
// goes through a proxy if the usual HTTPS_PROXY variable names one.
func NewClient(apiURL, token string) *Client {
	return &Client{
		baseURL:    strings.TrimSuffix(apiURL, "/") + "/bot" + token,
		httpClient: &http.Client{Timeout: PollTimeout + 15*time.Second},
	}
}

// Error is a request the Bot API answered with a refusal.
type Error struct {
	Code        int
	Description string
	// RetryAfter is how long to wait before repeating the request, zero if
	// the answer didn't say.
	RetryAfter time.Duration
}

// Error implements error.
func (e *Error) Error() string {
	return fmt.Sprintf("telegram: %d %s", e.Code, e.Description)
}

// ChatGone reports whether err means the chat can't be written to any more:
// the person blocked the bot or deleted the account.
func ChatGone(err error) bool {
	var apiErr *Error
	if !errors.As(err, &apiErr) {
		return false
	}

	return apiErr.Code == http.StatusForbidden ||
		apiErr.Code == http.StatusBadRequest && strings.Contains(apiErr.Description, "chat not found")
}

// User is a Telegram account, the bot's own included.
type User struct {
	Username string `json:"username"`
}

// Chat is where a message was written.
type Chat struct {
	ID   int64  `json:"id"`
	Type string `json:"type"`
}

// Message is a text message somebody sent to the bot.
type Message struct {
	Chat Chat   `json:"chat"`
	Text string `json:"text"`
}

// Update is one incoming event.
type Update struct {
	ID      int64    `json:"update_id"`
	Message *Message `json:"message"`
}

// GetMe returns the bot's own account.
func (c *Client) GetMe(ctx context.Context) (User, error) {
	var u User

	return u, c.call(ctx, "getMe", struct{}{}, &u)
}

// GetUpdates waits up to PollTimeout for messages with an update id of at
// least offset. Asking for an offset confirms everything before it.
func (c *Client) GetUpdates(ctx context.Context, offset int64) ([]Update, error) {
	var updates []Update

	err := c.call(ctx, "getUpdates", map[string]any{
		"offset":          offset,
		"timeout":         int(PollTimeout.Seconds()),
		"allowed_updates": []string{"message"},
	}, &updates)

	return updates, err
}

// SendMessage sends text, as is, to a chat.
func (c *Client) SendMessage(ctx context.Context, chatID int64, text string) error {
	return c.call(ctx, "sendMessage", map[string]any{
		"chat_id":              chatID,
		"text":                 text,
		"link_preview_options": map[string]any{"is_disabled": true},
	}, nil)
}

// call runs one API method. The token is part of the URL, so no error it
// returns may include that.
func (c *Client) call(ctx context.Context, method string, params, result any) error {
	body, err := json.Marshal(params)
	if err != nil {
		return fmt.Errorf("telegram %s: encoding request: %w", method, err)
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.baseURL+"/"+method, bytes.NewReader(body))
	if err != nil {
		return fmt.Errorf("telegram %s: invalid API URL or token", method)
	}

	req.Header.Set("Content-Type", "application/json")

	resp, err := c.httpClient.Do(req)
	if err != nil {
		var urlErr *url.Error
		if errors.As(err, &urlErr) {
			err = urlErr.Err
		}

		return fmt.Errorf("telegram %s: %w", method, err)
	}
	defer resp.Body.Close()

	var envelope struct {
		OK          bool            `json:"ok"`
		Result      json.RawMessage `json:"result"`
		ErrorCode   int             `json:"error_code"`
		Description string          `json:"description"`
		Parameters  struct {
			RetryAfter int `json:"retry_after"`
		} `json:"parameters"`
	}

	if err := json.NewDecoder(io.LimitReader(resp.Body, maxResponseBytes)).Decode(&envelope); err != nil {
		return fmt.Errorf("telegram %s: status %d, unreadable answer: %w", method, resp.StatusCode, err)
	}

	if !envelope.OK {
		return &Error{
			Code:        envelope.ErrorCode,
			Description: envelope.Description,
			RetryAfter:  time.Duration(envelope.Parameters.RetryAfter) * time.Second,
		}
	}

	if result == nil {
		return nil
	}

	if err := json.Unmarshal(envelope.Result, result); err != nil {
		return fmt.Errorf("telegram %s: decoding result: %w", method, err)
	}

	return nil
}
