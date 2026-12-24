package api

import (
	"net/http"
	"time"

	"github.com/robfig/cron/v3"
)

const (
	// maxCheckedSchedules bounds one schedule check, far above what a node needs.
	maxCheckedSchedules = 50
	// scheduleCheckPeriod and maxScheduleSteps bound how far ahead a schedule
	// check looks: over a month for one that repeats monthly, less for frequent
	// ones, which show their shortest gap long before.
	scheduleCheckPeriod = 62 * 24 * time.Hour
	maxScheduleSteps    = 20000
)

// scheduleCheckResponse is what GET /api/schedule-check answers.
type scheduleCheckResponse struct {
	// ShortestGapSeconds is the shortest time between two triggers of all the
	// schedules together, null if there aren't two within the checked period.
	ShortestGapSeconds *int64 `json:"shortest_gap_seconds"`
}

// handleCheckSchedule tells how close together the triggers of the cron
// schedules in ?schedule= (repeated) come in ?timezone=, so that the node form
// can warn about runs that overlap. It stores nothing.
func (s *Server) handleCheckSchedule(w http.ResponseWriter, r *http.Request) {
	schedules := r.URL.Query()["schedule"]
	if len(schedules) > maxCheckedSchedules {
		writeError(w, http.StatusBadRequest, "too many schedules")

		return
	}

	if err := validateCronSchedules(schedules, 0); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())

		return
	}

	loc, err := time.LoadLocation(r.URL.Query().Get("timezone"))
	if err != nil {
		writeError(w, http.StatusBadRequest, "unknown timezone")

		return
	}

	parsed := make([]cron.Schedule, len(schedules))

	for i, spec := range schedules {
		if parsed[i], err = cron.ParseStandard(spec); err != nil {
			writeError(w, http.StatusBadRequest, "invalid schedule")

			return
		}
	}

	var resp scheduleCheckResponse

	if gap, ok := shortestGap(parsed, time.Now().In(loc)); ok {
		seconds := int64(gap.Seconds())
		resp.ShortestGapSeconds = &seconds
	}

	writeJSON(w, http.StatusOK, resp)
}

// shortestGap returns the shortest time between two triggers of schedules
// taken together, after from. Triggers at the same moment count as one. It
// returns false if there are fewer than two within the checked period.
func shortestGap(schedules []cron.Schedule, from time.Time) (time.Duration, bool) {
	upcoming := make([]time.Time, len(schedules))
	for i, sched := range schedules {
		upcoming[i] = sched.Next(from)
	}

	var (
		previous time.Time
		shortest time.Duration
		found    bool
	)

	for steps := 0; steps < maxScheduleSteps; {
		var next time.Time

		for _, t := range upcoming {
			if !t.IsZero() && (next.IsZero() || t.Before(next)) {
				next = t
			}
		}

		if next.IsZero() || next.Sub(from) > scheduleCheckPeriod {
			break
		}

		if gap := next.Sub(previous); !previous.IsZero() && (!found || gap < shortest) {
			shortest, found = gap, true
		}

		previous = next

		for i, t := range upcoming {
			if t.Equal(next) {
				upcoming[i] = schedules[i].Next(t)
				steps++
			}
		}
	}

	return shortest, found
}
