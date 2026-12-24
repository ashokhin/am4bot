package notify

import (
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/ashokhin/am4bot/internal/runreport"
	"github.com/ashokhin/am4bot/internal/store"
)

// history turns one letter per run, oldest first, into runs of a node with
// the services hubs and depart: "." all fine, "h" hubs failed, "s" signing in
// failed, "t" depart failed and hubs wasn't reached, "-" skipped.
func history(letters string) []store.NodeRun {
	var runs []store.NodeRun

	for i, letter := range letters {
		var r store.NodeRun

		switch letter {
		case 'h':
			r.Failures = []runreport.Failure{{Service: "hubs", Error: fmt.Sprint("error ", i)}}
		case 's':
			r.Failures = []runreport.Failure{{Service: signInService}}
			r.NotRun = []string{"depart", "hubs"}
		case '-':
			r.Skipped = true
		case 't':
			r.Failures = []runreport.Failure{{Service: "depart"}}
			r.NotRun = []string{"hubs"}
		}

		runs = append(runs, r)
	}

	slices.Reverse(runs)

	return runs
}

func TestChanges(t *testing.T) {
	tests := []struct {
		name, history string
		want          []change
	}{
		{"no runs", "", nil},
		{"all fine", "....", nil},
		{"two failures are not news", "..hh", nil},
		{"the third is", "..hhh", []change{{service: "hubs", failures: 3, reason: "error 4"}}},
		{"the fourth is not", "hhhh", nil},
		{"works after a short trouble", ".hh.", nil},
		{"works after a reported one", "hhhh.", []change{{service: "hubs", recovered: true, failures: 4}}},
		{"recovery is reported once", "hhh..", nil},
		{"one failed sign-in", ".s", nil},
		{"two failed sign-ins", ".ss", []change{{service: signInService, failures: 2}}},
		{"runs without the service don't count", "hhssh", []change{
			{service: signInService, recovered: true, failures: 2},
			{service: "hubs", failures: 3, reason: "error 4"},
		}},
		{"another service's failure is not a recovery", "hhhtt", nil},
		{"skipped runs don't interrupt a row", "h-h--h", []change{{service: "hubs", failures: 3, reason: "error 5"}}},
		{"a skipped run is not a recovery", "hhh.-", []change{{service: "hubs", recovered: true, failures: 3}}},
		{"sign-in works, the rest is unknown", "sst", []change{{service: signInService, recovered: true, failures: 2}}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := changes(history(tt.history), []string{"depart", "hubs", "depart"}); !slices.Equal(got, tt.want) {
				t.Errorf("changes(%q) = %+v, want %+v", tt.history, got, tt.want)
			}
		})
	}

	if got := changes(history("hhh."), []string{"depart"}); got != nil {
		t.Errorf("a service removed from the node: changes() = %+v, want none", got)
	}
}

func TestChangesMessage(t *testing.T) {
	list := []change{{service: "hubs", failures: 3, reason: "timed out"}, {service: signInService, recovered: true}}

	for _, language := range []string{"ru", "en", "xx"} {
		text := changesMessage(language, "player", "https://example.com/nodes/1", list)

		for _, want := range []string{"player", "hubs", "3", "timed out", "https://example.com/nodes/1"} {
			if !strings.Contains(text, want) {
				t.Errorf("%s message lacks %q:\n%s", language, want, text)
			}
		}

		if strings.Contains(text, "%!") {
			t.Errorf("%s message is badly formatted:\n%s", language, text)
		}
	}
}
