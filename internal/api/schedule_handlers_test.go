package api

import (
	"testing"
	"time"

	"github.com/robfig/cron/v3"
)

func TestShortestGap(t *testing.T) {
	newYork, err := time.LoadLocation("America/New_York")
	if err != nil {
		t.Fatal(err)
	}

	winter := time.Date(2026, 1, 1, 0, 0, 0, 0, newYork)
	// The clocks go forward within the checked period.
	spring := time.Date(2026, 2, 1, 0, 0, 0, 0, newYork)

	tests := []struct {
		name      string
		from      time.Time
		schedules []string
		want      time.Duration // 0: none
	}{
		{"one frequent schedule", winter, []string{"*/10 * * * *"}, 10 * time.Minute},
		{"an interval that doesn't divide the hour", winter, []string{"*/45 * * * *"}, 15 * time.Minute},
		{"two schedules that come close together", winter, []string{"0 9 * * *", "50 8 * * 1"}, 10 * time.Minute},
		{"schedules of different days meeting at midnight", winter, []string{"40 23 * * 1", "5 0 * * 2"}, 25 * time.Minute},
		{"the same moment twice is one trigger", spring, []string{"0 9 * * *", "0 9 * * *"}, 23 * time.Hour},
		{"once a month", winter, []string{"0 9 1 * *", "30 9 1 * *"}, 30 * time.Minute},
		{"a date that never comes", winter, []string{"0 9 30 2 *"}, 0},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var parsed []cron.Schedule

			for _, spec := range tt.schedules {
				sched, err := cron.ParseStandard(spec)
				if err != nil {
					t.Fatal(err)
				}

				parsed = append(parsed, sched)
			}

			if got, ok := shortestGap(parsed, tt.from); got != tt.want || ok != (tt.want != 0) {
				t.Errorf("shortestGap() = %v, %v, want %v", got, ok, tt.want)
			}
		})
	}
}

// BenchmarkShortestGap covers the slowest input a caller can send.
func BenchmarkShortestGap(b *testing.B) {
	parsed := make([]cron.Schedule, maxCheckedSchedules)

	for i := range parsed {
		sched, err := cron.ParseStandard("* * * * *")
		if err != nil {
			b.Fatal(err)
		}

		parsed[i] = sched
	}

	for b.Loop() {
		shortestGap(parsed, time.Now())
	}
}
