// Package runreport is how a hosted ambot tells the control plane about each
// finished run: the report itself and the client that sends it to apiserver's
// internal endpoint.
package runreport

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"
	"unicode"
)

const (
	// MaxErrorLength bounds one failure's error text, in characters.
	MaxErrorLength = 500
	// sendTimeout bounds one attempt to deliver a report.
	sendTimeout = 15 * time.Second
	// MaxScreenshotBytes bounds one screenshot.
	MaxScreenshotBytes = 1 << 20
)

// Failure is one service that didn't finish.
type Failure struct {
	// Service is the service's name in the config, or "sign_in" for
	// everything before the first one.
	Service string `json:"service"`
	// Error is the reason, as plain text.
	Error string `json:"error"`
	// Screenshot is what the game showed at that moment, as a JPEG, if it
	// could be captured. It is sent separately from the report.
	Screenshot []byte `json:"-"`
}

// Report describes one finished run.
type Report struct {
	StartedAt       time.Time `json:"started_at"`
	DurationSeconds float64   `json:"duration_seconds"`
	// Failures holds at most one entry per service.
	Failures []Failure `json:"failures"`
	// NotRun lists configured services the run ended without reaching.
	NotRun []string `json:"not_run"`
	// Skipped marks a scheduled run that didn't take place, because the
	// previous one was still going on. StartedAt is when it was due, and
	// nothing else is set.
	Skipped bool `json:"skipped,omitempty"`
}

// Fail records that service failed with err. A service listed twice in the
// config keeps the reason of its first failure.
func (r *Report) Fail(service string, err error) {
	if slices.ContainsFunc(r.Failures, func(f Failure) bool { return f.Service == service }) {
		return
	}

	r.Failures = append(r.Failures, Failure{Service: service, Error: CleanError(err.Error())})
}

// AddScreenshot attaches a JPEG to the failure of service, unless it has one.
func (r *Report) AddScreenshot(service string, jpeg []byte) {
	i := slices.IndexFunc(r.Failures, func(f Failure) bool { return f.Service == service })
	if i >= 0 && r.Failures[i].Screenshot == nil {
		r.Failures[i].Screenshot = jpeg
	}
}

// CleanError makes text fit for storing and showing on one line: control
// characters and runs of spaces become one space, and what is longer than
// MaxErrorLength is cut.
func CleanError(text string) string {
	text = strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return ' '
		}

		return r
	}, strings.ToValidUTF8(text, "?"))

	runes := []rune(strings.Join(strings.Fields(text), " "))
	if len(runes) > MaxErrorLength {
		runes = append(runes[:MaxErrorLength-1], '…')
	}

	return string(runes)
}

// Client sends reports for one node.
type Client struct {
	url        string
	token      string
	httpClient *http.Client
}

// NewClient returns a Client for the node nodeID, authenticated by the same
// bearer token the node fetches its config with.
func NewClient(baseURL string, nodeID int64, token string) *Client {
	return &Client{
		url:        fmt.Sprintf("%s/internal/nodes/%d/runs", strings.TrimSuffix(baseURL, "/"), nodeID),
		token:      token,
		httpClient: &http.Client{Timeout: sendTimeout},
	}
}

// Send delivers one report, and then the screenshots of its failures. The
// report counts without them: an apiserver older than the bot refuses them.
func (c *Client) Send(ctx context.Context, report Report) error {
	body, err := json.Marshal(report)
	if err != nil {
		return fmt.Errorf("encoding run report: %w", err)
	}

	if err := c.send(ctx, http.MethodPost, c.url, "application/json", body); err != nil {
		return fmt.Errorf("sending run report: %w", err)
	}

	startedAt := url.QueryEscape(report.StartedAt.Format(time.RFC3339Nano))

	for _, f := range report.Failures {
		if len(f.Screenshot) == 0 {
			continue
		}

		target := fmt.Sprintf("%s/screenshots/%s?started_at=%s", c.url, url.PathEscape(f.Service), startedAt)
		if err := c.send(ctx, http.MethodPut, target, "image/jpeg", f.Screenshot); err != nil {
			// the others would most likely fail in the same way
			return fmt.Errorf("sending the screenshot of %s: %w", f.Service, err)
		}
	}

	return nil
}

// send makes one request that is answered without content.
func (c *Client) send(ctx context.Context, method, target, contentType string, body []byte) error {
	req, err := http.NewRequestWithContext(ctx, method, target, bytes.NewReader(body))
	if err != nil {
		return err
	}

	req.Header.Set("Authorization", "Bearer "+c.token)
	req.Header.Set("Content-Type", contentType)

	resp, err := c.httpClient.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusNoContent {
		msg, _ := io.ReadAll(io.LimitReader(resp.Body, 512))

		return fmt.Errorf("unexpected status %d: %s", resp.StatusCode, bytes.TrimSpace(msg))
	}

	return nil
}
