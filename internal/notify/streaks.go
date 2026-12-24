package notify

import (
	"slices"

	"github.com/ashokhin/am4bot/internal/runreport"
	"github.com/ashokhin/am4bot/internal/store"
)

// signInService is what ambot reports a run that didn't get past signing in as.
const signInService = "sign_in"

const (
	// serviceFailuresInARow is how many runs in a row a service has to fail
	// before its owner is told: a single failure is usually a slow page.
	serviceFailuresInARow = 3
	// signInFailuresInARow is the same for signing in, which stops everything.
	signInFailuresInARow = 2
)

// historyNeeded is how many of the newest runs changes looks at. Runs that
// never reached a service are skipped over, hence more than the thresholds.
const historyNeeded = 50

// change is a service that has just started or stopped being broken.
type change struct {
	service string
	// recovered is false for a service that has just reached its threshold.
	recovered bool
	// failures is how many runs in a row failed.
	failures int
	// reason is the last failure's error text.
	reason string
}

// threshold returns how many failed runs in a row make service broken.
func threshold(service string) int {
	if service == signInService {
		return signInFailuresInARow
	}

	return serviceFailuresInARow
}

// failuresInARow counts service's failures from the newest run back. Runs
// that ended before the service had its turn say nothing about it.
func failuresInARow(runs []store.NodeRun, service string) (count int, reason string) {
	for _, run := range runs {
		if slices.Contains(run.NotRun, service) {
			continue
		}

		i := slices.IndexFunc(run.Failures, func(f runreport.Failure) bool { return f.Service == service })
		if i < 0 {
			break
		}

		if count == 0 {
			reason = run.Failures[i].Error
		}

		count++
	}

	return count, reason
}

// changes compares the newest run with the ones before it. runs is newest
// first; configured are the services the node runs now, so that one removed
// from the node doesn't look recovered. Skipped runs count for nothing.
func changes(runs []store.NodeRun, configured []string) []change {
	runs = slices.DeleteFunc(slices.Clone(runs), func(r store.NodeRun) bool { return r.Skipped })

	if len(runs) == 0 {
		return nil
	}

	var out []change

	services := append([]string{signInService}, configured...)

	for i, service := range services {
		// a service may be configured to run twice
		if slices.Contains(services[:i], service) || slices.Contains(runs[0].NotRun, service) {
			continue
		}

		if now, reason := failuresInARow(runs, service); now > 0 {
			if now == threshold(service) {
				out = append(out, change{service: service, failures: now, reason: reason})
			}

			continue
		}

		if before, _ := failuresInARow(runs[1:], service); before >= threshold(service) {
			out = append(out, change{service: service, recovered: true, failures: before})
		}
	}

	return out
}
