package main

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/ashokhin/am4bot/internal/store"
)

// fakeDocker puts a "docker" that only writes down its arguments first in
// PATH and returns the file it writes them to.
func fakeDocker(t *testing.T) string {
	t.Helper()

	dir := t.TempDir()
	log := filepath.Join(dir, "calls")
	script := "#!/bin/sh\necho \"$@\" >> '" + log + "'\n"

	if err := os.WriteFile(filepath.Join(dir, "docker"), []byte(script), 0o700); err != nil { //nolint:gosec // has to be executable
		t.Fatal(err)
	}

	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))

	return log
}

func TestRunOperationSignalsTheNode(t *testing.T) {
	log := fakeDocker(t)
	r := &reconciler{composeDir: "/nodes", operationTimeout: time.Minute}
	id := int64(7)

	if err := r.runOperation(context.Background(), store.NodeOperation{NodeID: &id, OpType: store.OpRun}); err != nil {
		t.Fatalf("runOperation() error = %v", err)
	}

	calls, err := os.ReadFile(log)
	if err != nil {
		t.Fatal(err)
	}

	want := "compose -f /nodes/node-7/docker-compose.yml -p am4bot-node-7 exec -T ambot kill -USR1 1"
	if got := strings.TrimSpace(string(calls)); got != want {
		t.Errorf("docker was called with %q, want %q", got, want)
	}

	if err := r.runOperation(context.Background(), store.NodeOperation{OpType: store.OpRun}); err == nil {
		t.Error("runOperation() = nil for a deleted node, want an error")
	}
}
