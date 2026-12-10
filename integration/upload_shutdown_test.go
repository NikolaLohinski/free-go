//go:build integration

package integration_test

import (
	"context"
	"errors"
	"io"
	"slices"
	"sync/atomic"
	"testing"
	"time"

	"github.com/onsi/gomega"

	"github.com/nikolalohinski/free-go/client"
	"github.com/nikolalohinski/free-go/types"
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

// unidentifiedUploadClient answers an upload start the way the Freebox does
// when the socket opens but the task stays unidentified, and records the
// deletions it is asked for, with the number of closes seen at that point.
type unidentifiedUploadClient struct {
	client.Client

	writer          *blockingWriter
	deleted         []int64
	closesAtDeletes []int64
}

func (c *unidentifiedUploadClient) FileUploadStart(context.Context, types.FileUploadStartActionInput) (io.WriteCloser, int64, error) {
	return c.writer, 0, nil
}

func (c *unidentifiedUploadClient) DeleteUploadTask(_ context.Context, identifier int64) error {
	c.deleted = append(c.deleted, identifier)
	c.closesAtDeletes = append(c.closesAtDeletes, c.writer.closes.Load())

	return nil
}

// TestUploadTeardownClosesSocketBeforeDeleting covers the cleanup startUpload
// registers: the socket it owns is closed whether or not the Freebox named the
// task, and nothing is deleted when it did not, so a start the Freebox answered
// with no identifier leaves no open socket behind.
func TestUploadTeardownClosesSocketBeforeDeleting(t *testing.T) {
	t.Run("closes an unidentified upload and deletes nothing", func(t *testing.T) {
		writer := &blockingWriter{release: make(chan struct{})}
		close(writer.release)

		fake := &unidentifiedUploadClient{writer: writer}

		uploadTeardown(t.Context(), fake, 0, onceShutdown(writer, writer.Close))()

		if got := writer.closes.Load(); got != 1 {
			t.Fatalf("the upload was closed %d times, want 1", got)
		}

		if len(fake.deleted) != 0 {
			t.Fatalf("the teardown deleted %v, want nothing for an upload with no identifier", fake.deleted)
		}
	})

	t.Run("closes an identified upload before deleting its task", func(t *testing.T) {
		gomega.RegisterTestingT(t)

		writer := &blockingWriter{release: make(chan struct{})}
		close(writer.release)

		fake := &unidentifiedUploadClient{writer: writer}

		uploadTeardown(t.Context(), fake, 42, onceShutdown(writer, writer.Close))()

		if !slices.Equal(fake.deleted, []int64{42}) {
			t.Fatalf("the teardown deleted %v, want the identified task 42", fake.deleted)
		}

		if !slices.Equal(fake.closesAtDeletes, []int64{1}) {
			t.Fatalf("the teardown had closed the socket %v times when it deleted, want 1", fake.closesAtDeletes)
		}
	})
}

// TestUploadShutdownRunsOnce covers the canceled shutdown path without a
// Freebox: a shutdown whose context is already canceled gives up at once, and
// the cleanup that follows does not start a second close on the same writer
// while the first one is still blocked.
func TestUploadShutdownRunsOnce(t *testing.T) {
	writer := &blockingWriter{release: make(chan struct{})}
	shutdown := onceShutdown(writer, writer.Close)

	canceledCtx, cancel := context.WithCancel(t.Context())
	cancel()

	if err := shutdown(canceledCtx); !errors.Is(err, context.Canceled) {
		t.Fatalf("the canceled shutdown returned %v, want a context cancellation", err)
	}

	// The first shutdown is still blocked in the writer's close.
	if err := shutdown(t.Context()); err != nil {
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
