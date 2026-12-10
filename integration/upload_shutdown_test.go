//go:build integration

package integration_test

import (
	"context"
	"errors"
	"sync/atomic"
	"testing"
	"time"
)

// blockingWriter stands in for an upload writer whose close waits for a Freebox
// reply that never comes. It has no NetConn, so closing an underlying
// connection cannot interrupt it.
type blockingWriter struct {
	release chan struct{}
	closes  atomic.Int64
}

func (w *blockingWriter) Write([]byte) (int, error) {
	return 0, nil
}

func (w *blockingWriter) Close() error {
	<-w.release
	w.closes.Add(1)

	return nil
}

// TestUploadShutdownRunsOnce covers the canceled shutdown path without a
// Freebox: a shutdown whose context is already canceled gives up at once, and
// the cleanup that follows does not start a second close on the same writer
// while the first one is still blocked.
func TestUploadShutdownRunsOnce(t *testing.T) {
	writer := &blockingWriter{release: make(chan struct{})}
	shutdown := onceShutdown(writer, writer.Close)

	canceledCtx, cancel := context.WithCancel(context.Background())
	cancel()

	if err := shutdown(canceledCtx); !errors.Is(err, context.Canceled) {
		t.Fatalf("the canceled shutdown returned %v, want a context cancellation", err)
	}

	// The first shutdown is still blocked in the writer's close.
	if err := shutdown(context.Background()); err != nil {
		t.Fatalf("the repeated shutdown returned %v, want nothing", err)
	}

	close(writer.release)

	deadline := time.Now().Add(5 * time.Second)
	for writer.closes.Load() == 0 {
		if time.Now().After(deadline) {
			t.Fatal("the upload was never closed")
		}

		time.Sleep(time.Millisecond)
	}

	if got := writer.closes.Load(); got != 1 {
		t.Fatalf("the upload was closed %d times, want 1", got)
	}
}
