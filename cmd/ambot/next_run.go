package main

import (
	"sync"
	"time"
)

// nextRunTracker keeps the next run's time in a metric. While a run is in
// progress the time stays where it is: a run that never ends leaves it further
// and further in the past, which is what the AmbotMissedSchedule alert is for.
type nextRunTracker struct {
	// set stores a Unix timestamp in the metric.
	set func(float64)
	// next returns the schedule's next trigger.
	next func() time.Time

	mu      sync.Mutex
	running bool
}

// triggered records that the schedule started a random delay which ends, and
// the run with it, at startsAt.
func (t *nextRunTracker) triggered(startsAt time.Time) {
	t.mu.Lock()
	defer t.mu.Unlock()

	if !t.running {
		t.set(float64(startsAt.Unix()))
	}
}

// started records that a run has begun.
func (t *nextRunTracker) started() {
	t.mu.Lock()
	defer t.mu.Unlock()

	t.running = true
	t.set(float64(t.next().Unix()))
}

// finished records that the run is over and returns the next trigger's time.
// The one set at the start may have passed since, its trigger skipped.
func (t *nextRunTracker) finished() time.Time {
	t.mu.Lock()
	defer t.mu.Unlock()

	next := t.next()

	t.running = false
	t.set(float64(next.Unix()))

	return next
}
