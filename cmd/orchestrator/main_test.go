package main

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/ashokhin/am4bot/internal/store"
)

// A panicking handler must become that operation's error instead of
// crashing the orchestrator, and the panic's details must stay out of the
// error that gets stored.
func TestRunOperationRecoversPanics(t *testing.T) {
	// A nil httpClient makes fetchProvisionBundle dereference nil.
	r := &reconciler{apiBaseURL: "http://127.0.0.1:1", operationTimeout: time.Minute}
	nodeID := int64(1)

	err := r.runOperation(context.Background(), store.NodeOperation{ID: 7, NodeID: &nodeID, OpType: store.OpReconcile})
	if err == nil {
		t.Fatal("runOperation() = nil, want the recovered panic as an error")
	}

	if strings.Contains(err.Error(), "nil pointer") {
		t.Fatalf("runOperation() error = %q leaks the panic value into the stored message", err)
	}
}
