//go:build unix

package main

import (
	"os"
	"os/signal"
	"syscall"
)

// notifyRunRequests delivers every request for a run outside the schedule
// (SIGUSR1) to c.
func notifyRunRequests(c chan<- os.Signal) {
	signal.Notify(c, syscall.SIGUSR1)
}
