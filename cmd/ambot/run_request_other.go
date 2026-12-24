//go:build !unix

package main

import "os"

// notifyRunRequests does nothing: there is no signal to ask for a run with.
func notifyRunRequests(chan<- os.Signal) {}
