package main

import (
	"testing"
	"time"
)

func TestNextRunTracker(t *testing.T) {
	at := func(minute int) time.Time { return time.Date(2026, 1, 1, 10, minute, 0, 0, time.UTC) }

	var (
		trigger time.Time
		metric  float64
	)

	tracker := &nextRunTracker{
		set:  func(v float64) { metric = v },
		next: func() time.Time { return trigger },
	}

	check := func(when string, want time.Time) {
		t.Helper()

		if got := time.Unix(int64(metric), 0).UTC(); !got.Equal(want) {
			t.Errorf("%s: next run = %v, want %v", when, got, want)
		}
	}

	trigger = at(40)

	tracker.triggered(at(35))
	check("during the random delay", at(35))

	tracker.started()
	check("once the run has begun", at(40))

	// The 10:40 trigger comes while the run is still going on.
	trigger = at(50)

	tracker.triggered(at(45))
	check("at a trigger during a run", at(40))

	if next := tracker.finished(); !next.Equal(at(50)) {
		t.Errorf("finished() = %v, want %v", next, at(50))
	}

	check("after the run", at(50))

	tracker.triggered(at(55))
	check("during the next random delay", at(55))
}
