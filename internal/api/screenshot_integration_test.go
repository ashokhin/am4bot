//go:build integration

package api

import (
	"bytes"
	"fmt"
	"image"
	"image/jpeg"
	"io"
	"net/http"
	"net/url"
	"testing"
	"time"

	"github.com/ashokhin/am4bot/internal/runreport"
)

// testJPEG returns a black picture.
func testJPEG(t *testing.T, width, height int) []byte {
	t.Helper()

	var out bytes.Buffer
	if err := jpeg.Encode(&out, image.NewGray(image.Rect(0, 0, width, height)), nil); err != nil {
		t.Fatal(err)
	}

	return out.Bytes()
}

// putScreenshot sends a screenshot as the node's container does.
func putScreenshot(t *testing.T, baseURL string, nodeID int64, token, service string, startedAt time.Time, body []byte) int {
	t.Helper()

	target := fmt.Sprintf("%s/internal/nodes/%d/runs/screenshots/%s?started_at=%s",
		baseURL, nodeID, service, url.QueryEscape(startedAt.Format(time.RFC3339Nano)))

	req, err := http.NewRequest(http.MethodPut, target, bytes.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}

	req.Header.Set("Authorization", "Bearer "+token)

	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()

	return resp.StatusCode
}

// getRaw returns the status, headers and body of a GET by c.
func getRaw(t *testing.T, c *client, path string) (int, http.Header, []byte) {
	t.Helper()

	req, err := http.NewRequest(http.MethodGet, c.base+path, nil)
	if err != nil {
		t.Fatal(err)
	}

	for name, value := range c.jar {
		req.AddCookie(&http.Cookie{Name: name, Value: value})
	}

	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()

	body, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatal(err)
	}

	return resp.StatusCode, resp.Header, body
}

func TestScreenshotsOfFailures(t *testing.T) {
	srv, admin, st, enc := testServerWithDeps(t)

	mustCreateAdmin(t, st, "admin1", "adminpass123")
	loginUser(t, admin, "admin1", "adminpass123")

	owner := mustSignInNewUser(t, srv.URL, admin, "owner1")
	other := mustSignInNewUser(t, srv.URL, admin, "other1")
	id := mustGiveFirstNodeToken(t, st, enc, "owner1", "owner-node-token")
	otherID := mustGiveFirstNodeToken(t, st, enc, "other1", "other-node-token")

	// a real start time has more digits than the database keeps
	start := time.Date(2026, 1, 31, 23, 59, 55, 123456789, time.UTC)
	if status := postRun(t, srv.URL, id, "owner-node-token", runreport.Report{
		StartedAt: start, DurationSeconds: 60,
		Failures: []runreport.Failure{{Service: "hubs", Error: "timed out"}, {Service: "depart", Error: "no planes"}},
	}); status != http.StatusNoContent {
		t.Fatalf("reporting the run = %d, want 204", status)
	}

	picture := testJPEG(t, 64, 48)

	for name, tt := range map[string]struct {
		node    int64
		token   string
		service string
		start   time.Time
		body    []byte
		want    int
	}{
		"of a failure":           {id, "owner-node-token", "hubs", start, picture, http.StatusNoContent},
		"another node's token":   {id, "other-node-token", "hubs", start, picture, http.StatusUnauthorized},
		"another node's run":     {otherID, "other-node-token", "hubs", start, picture, http.StatusNotFound},
		"service didn't fail":    {id, "owner-node-token", "buy_fuel", start, picture, http.StatusNotFound},
		"no such run":            {id, "owner-node-token", "hubs", start.Add(time.Second), picture, http.StatusNotFound},
		"not a picture":          {id, "owner-node-token", "depart", start, []byte("<script>alert(1)</script>"), http.StatusBadRequest},
		"enormous when unpacked": {id, "owner-node-token", "depart", start, testJPEG(t, 5000, 10), http.StatusBadRequest},
		"too many bytes":         {id, "owner-node-token", "depart", start, make([]byte, runreport.MaxScreenshotBytes+1), http.StatusRequestEntityTooLarge},
	} {
		if status := putScreenshot(t, srv.URL, tt.node, tt.token, tt.service, tt.start, tt.body); status != tt.want {
			t.Errorf("%s = %d, want %d", name, status, tt.want)
		}
	}

	_, page := owner.do(t, http.MethodGet, fmt.Sprintf("/api/nodes/%d/runs", id), nil)
	run := page["runs"].([]any)[0].(map[string]any)

	if shots := run["screenshots"].([]any); len(shots) != 1 || shots[0] != "hubs" {
		t.Fatalf("run = %v, want a screenshot of hubs only", run)
	}

	suffix := fmt.Sprintf("/runs/%d/screenshots/", int64(run["id"].(float64)))
	own := fmt.Sprintf("/api/nodes/%d%s", id, suffix)
	asAdmin := fmt.Sprintf("/api/admin/nodes/%d%s", id, suffix)
	anonymous := &client{base: srv.URL, jar: map[string]string{}}

	for name, tt := range map[string]struct {
		c    *client
		path string
		want int
	}{
		"owner":                     {owner, own + "hubs", http.StatusOK},
		"admin":                     {admin, asAdmin + "hubs", http.StatusOK},
		"none saved":                {owner, own + "depart", http.StatusNotFound},
		"another user":              {other, own + "hubs", http.StatusNotFound},
		"another user's own node":   {other, fmt.Sprintf("/api/nodes/%d%shubs", otherID, suffix), http.StatusNotFound},
		"a user on the admin route": {other, asAdmin + "hubs", http.StatusForbidden},
		"without a session":         {anonymous, own + "hubs", http.StatusUnauthorized},
		"anonymous on admin route":  {anonymous, asAdmin + "hubs", http.StatusUnauthorized},
	} {
		status, header, body := getRaw(t, tt.c, tt.path)
		if status != tt.want {
			t.Errorf("%s = %d, want %d", name, status, tt.want)

			continue
		}

		if (status == http.StatusOK) != bytes.Equal(body, picture) {
			t.Errorf("%s got %d bytes with status %d", name, len(body), status)
		}

		if status == http.StatusOK && (header.Get("Content-Type") != "image/jpeg" || header.Get("Cache-Control") != "no-store") {
			t.Errorf("%s got headers %v", name, header)
		}
	}
}
