package runreport

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestFailKeepsOneCleanReasonPerService(t *testing.T) {
	var r Report

	r.Fail("depart", errors.New("first\n\treason\x00"))
	r.Fail("depart", errors.New("second"))
	r.Fail("hubs", errors.New(strings.Repeat("я", 2*MaxErrorLength)))

	if len(r.Failures) != 2 {
		t.Fatalf("Failures = %+v, want one entry per service", r.Failures)
	}

	if got := r.Failures[0].Error; got != "first reason" {
		t.Errorf("first reason = %q, want it cleaned and kept", got)
	}

	if got := len([]rune(r.Failures[1].Error)); got != MaxErrorLength {
		t.Errorf("long reason has %d characters, want %d", got, MaxErrorLength)
	}
}

func TestClientSendsTheReportWithTheNodeToken(t *testing.T) {
	want := Report{StartedAt: time.Now().UTC().Truncate(time.Second), DurationSeconds: 12.5, NotRun: []string{"depart"}}

	var (
		got        Report
		path, auth string
	)

	status := http.StatusNoContent
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		path, auth = r.URL.Path, r.Header.Get("Authorization")
		_ = json.NewDecoder(r.Body).Decode(&got)
		w.WriteHeader(status)
	}))
	defer srv.Close()

	client := NewClient(srv.URL+"/", 7, "secret")

	if err := client.Send(context.Background(), want); err != nil {
		t.Fatalf("Send() error = %v", err)
	}

	if path != "/internal/nodes/7/runs" || auth != "Bearer secret" {
		t.Errorf("request went to %q with %q", path, auth)
	}

	if !got.StartedAt.Equal(want.StartedAt) || got.DurationSeconds != want.DurationSeconds || len(got.NotRun) != 1 {
		t.Errorf("server got %+v, want %+v", got, want)
	}

	// an apiserver older than the bot doesn't have the endpoint
	status = http.StatusNotFound
	if err := client.Send(context.Background(), want); err == nil {
		t.Error("Send() = nil for a 404, want an error")
	}
}
