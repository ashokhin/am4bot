//go:build integration

package store

import (
	"context"
	"testing"
	"time"

	"github.com/ashokhin/am4bot/internal/runreport"
)

func TestScreenshotsOfOneNodeAreLimited(t *testing.T) {
	s := openTestStore(t)
	ctx := context.Background()

	u, err := s.CreateUser(ctx, "user1", "hash", false)
	if err != nil {
		t.Fatal(err)
	}

	quiet, err := s.CreateNode(ctx, NewNodeParams{UserID: u.ID, Name: "quiet"})
	if err != nil {
		t.Fatal(err)
	}

	failing, err := s.CreateNode(ctx, NewNodeParams{UserID: u.ID, Name: "failing"})
	if err != nil {
		t.Fatal(err)
	}

	start := time.Now()
	fail := func(nodeID int64, at time.Time) {
		t.Helper()

		report := runreport.Report{StartedAt: at, Failures: []runreport.Failure{{Service: "hubs"}}}
		if err := s.RecordNodeRun(ctx, nodeID, report); err != nil {
			t.Fatal(err)
		}

		if err := s.SaveRunScreenshot(ctx, nodeID, at, "hubs", []byte("x")); err != nil {
			t.Fatal(err)
		}
	}

	fail(quiet.ID, start)

	const extra = 2
	for i := range maxNodeScreenshots + extra {
		fail(failing.ID, start.Add(time.Duration(i)*time.Minute))
	}

	runs, err := s.ListNodeRuns(ctx, failing.ID, 0, maxNodeScreenshots+extra)
	if err != nil {
		t.Fatal(err)
	}

	for i, run := range runs {
		if kept := len(run.Screenshots) == 1; kept != (i < maxNodeScreenshots) {
			t.Errorf("run %d from the newest: screenshot kept = %v", i, kept)
		}
	}

	runs, err = s.ListNodeRuns(ctx, quiet.ID, 0, 1)
	if err != nil || len(runs[0].Screenshots) != 1 {
		t.Errorf("the other node's run = %+v, %v; want its screenshot kept", runs, err)
	}
}
