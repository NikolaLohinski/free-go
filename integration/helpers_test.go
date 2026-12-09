//go:build integration

package integration_test

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"time"

	"github.com/nikolalohinski/free-go/client"
	"github.com/nikolalohinski/free-go/types"
	"github.com/onsi/ginkgo/v2"
	"github.com/onsi/gomega"
	"github.com/onsi/gomega/gleak"
)

const (
	taskTimeout      = 60 * time.Second
	taskPollInterval = 500 * time.Millisecond
)

// envOptIn reports whether the given environment variable is set to "true".
// Specs whose safety cannot be established through the API stay skipped
// unless the operator explicitly opts in.
func envOptIn(name string) bool {
	return os.Getenv(name) == "true"
}

// allowWritesEnv must be set to "true" for any spec labeled own-resources or
// global-config to run. It is off by default so that an unfiltered run (such
// as the integration workflow on push to main) never performs these writes.
const allowWritesEnv = "FREEBOX_E2E_ALLOW_WRITES"

// requireWriteOptIn skips the current spec unless the operator allowed specs
// that write to the Freebox. Call it first in the BeforeEach of every
// container labeled own-resources or global-config.
func requireWriteOptIn() {
	ginkgo.GinkgoHelper()

	if !envOptIn(allowWritesEnv) {
		ginkgo.Skip(fmt.Sprintf("this spec writes to the Freebox: set %q to \"true\" to run it", allowWritesEnv))
	}
}

// createScratchDirectory creates a uniquely named directory under the
// configured root and removes it (and everything created inside it) once the
// current spec is over.
func createScratchDirectory(ctx context.Context, fbClient client.Client, suffix string) string {
	ginkgo.GinkgoHelper()

	directory, err := fbClient.CreateDirectory(ctx, root, uniqueTestName(suffix))
	gomega.Expect(err).ToNot(gomega.HaveOccurred())

	ginkgo.DeferCleanup(func(cleanupCtx ginkgo.SpecContext) {
		removeTask, err := fbClient.RemoveFiles(cleanupCtx, []string{directory})
		gomega.Expect(err).ToNot(gomega.HaveOccurred(), fmt.Sprintf("failed to remove scratch directory %q", directory))

		// Deferred so the removal task is deleted even if waiting for it fails.
		defer deleteFileSystemTask(cleanupCtx, fbClient, removeTask.ID)

		finished := waitForFileSystemTask(cleanupCtx, fbClient, removeTask.ID)
		gomega.Expect(finished.State).To(gomega.Equal(types.FileTaskStateDone), fmt.Sprintf("removal of scratch directory %q failed with %q", directory, finished.Error))
	})

	return directory
}

// deferDeleteFileSystemTask registers the deletion of a filesystem task. Call
// it right after the task is created, before any assertion on it.
func deferDeleteFileSystemTask(fbClient client.Client, identifier int64) {
	ginkgo.GinkgoHelper()

	ginkgo.DeferCleanup(func(cleanupCtx ginkgo.SpecContext) {
		deleteFileSystemTask(cleanupCtx, fbClient, identifier)
	})
}

// deleteFileSystemTask deletes a filesystem task; a task already deleted by
// the spec is not an error.
func deleteFileSystemTask(ctx context.Context, fbClient client.Client, identifier int64) {
	ginkgo.GinkgoHelper()

	err := fbClient.DeleteFileSystemTask(ctx, identifier)
	if err == nil {
		return
	}

	_, getErr := fbClient.GetFileSystemTask(ctx, identifier)
	gomega.Expect(getErr).To(gomega.MatchError(client.ErrTaskNotFound), fmt.Sprintf("failed to delete filesystem task %d: %v", identifier, err))
}

// waitForFileSystemTask polls a filesystem task until it is either done or
// failed, and returns its final state.
func waitForFileSystemTask(ctx context.Context, fbClient client.Client, identifier int64) types.FileSystemTask {
	ginkgo.GinkgoHelper()

	var task types.FileSystemTask

	gomega.Eventually(func(g gomega.Gomega) types.FileSystemTask {
		var err error
		task, err = fbClient.GetFileSystemTask(ctx, identifier)
		g.Expect(err).ToNot(gomega.HaveOccurred())

		return task
	}).WithContext(ctx).WithTimeout(taskTimeout).WithPolling(taskPollInterval).Should(
		gomega.HaveField("State", gomega.BeElementOf(types.FileTaskStateDone, types.FileTaskStateFailed)),
	)

	return task
}

// waitForSuccessfulFileSystemTask waits for a filesystem task to complete and
// fails the spec if it did not succeed. Its deletion must already be
// registered with deferDeleteFileSystemTask.
func waitForSuccessfulFileSystemTask(ctx context.Context, fbClient client.Client, identifier int64) types.FileSystemTask {
	ginkgo.GinkgoHelper()

	finished := waitForFileSystemTask(ctx, fbClient, identifier)
	gomega.Expect(finished.State).To(gomega.Equal(types.FileTaskStateDone), fmt.Sprintf("filesystem task %d failed with %q", identifier, finished.Error))

	return finished
}

// startUpload opens an upload of size bytes to directory/filename. Once the
// spec is over, the writer is closed first if the spec did not close it
// (which cancels an incomplete upload), then the upload task is deleted.
// The returned close function must be used instead of writer.Close().
func startUpload(ctx context.Context, fbClient client.Client, directory, filename string, size int) (io.Writer, func() error, int64) {
	ginkgo.GinkgoHelper()

	// Registered before the upload starts, so it also runs if FileUploadStart
	// fails after the Freebox created a task or a partial file. DeferCleanup
	// is LIFO: this runs after the cleanup registered below.
	ginkgo.DeferCleanup(func(cleanupCtx ginkgo.SpecContext) {
		deleteUploadLeftovers(cleanupCtx, fbClient, directory, filename)
	})

	writer, identifier, err := fbClient.FileUploadStart(ctx, types.FileUploadStartActionInput{
		Filename: filename,
		Dirname:  types.Base64Path(directory),
		Force:    types.FileUploadStartActionForceOverwrite,
		Size:     size,
	})
	gomega.Expect(err).ToNot(gomega.HaveOccurred())

	closed := false
	closeWriter := func() error {
		closed = true

		return writer.Close()
	}

	ginkgo.DeferCleanup(func(cleanupCtx ginkgo.SpecContext) {
		if !closed {
			// The upload may already be canceled server-side; only the
			// websocket teardown matters here.
			_ = writer.Close()
		}

		err := fbClient.DeleteUploadTask(cleanupCtx, identifier)
		if errors.Is(err, client.ErrTaskNotFound) {
			return
		}
		gomega.Expect(err).ToNot(gomega.HaveOccurred(), fmt.Sprintf("failed to delete upload task %d", identifier))
	})

	return writer, closeWriter, identifier
}

// deleteUploadLeftovers deletes every upload task for directory/filename and the
// uploaded file directory/filename, if they still exist. filename is always
// a unique free-go-e2e- name, so nothing else can match.
func deleteUploadLeftovers(ctx context.Context, fbClient client.Client, directory, filename string) {
	ginkgo.GinkgoHelper()

	tasks, err := fbClient.ListUploadTasks(ctx)
	gomega.Expect(err).ToNot(gomega.HaveOccurred())

	// Compared the same way FileUploadStart matches its own task.
	dirname := string(types.Base64Path(directory))

	for _, task := range tasks {
		if task.UploadName != filename || task.Dirname != dirname {
			continue
		}

		err := fbClient.DeleteUploadTask(ctx, task.ID)
		if errors.Is(err, client.ErrTaskNotFound) {
			continue
		}
		gomega.Expect(err).ToNot(gomega.HaveOccurred(), fmt.Sprintf("failed to delete upload task %d of %q", task.ID, filename))
	}

	path := directory + "/" + filename

	_, err = fbClient.GetFileInfo(ctx, path)
	if errors.Is(err, client.ErrPathNotFound) {
		return
	}
	gomega.Expect(err).ToNot(gomega.HaveOccurred())

	removeTask, err := fbClient.RemoveFiles(ctx, []string{path})
	gomega.Expect(err).ToNot(gomega.HaveOccurred(), fmt.Sprintf("failed to remove uploaded file %q", path))

	defer deleteFileSystemTask(ctx, fbClient, removeTask.ID)

	waitForSuccessfulFileSystemTask(ctx, fbClient, removeTask.ID)
}

// uploadFile uploads content to directory/filename through the upload
// websocket and removes the resulting upload task once the spec is over. The
// uploaded file itself is expected to live in a scratch directory.
func uploadFile(ctx context.Context, fbClient client.Client, directory, filename string, content []byte) int64 {
	ginkgo.GinkgoHelper()

	writer, closeWriter, identifier := startUpload(ctx, fbClient, directory, filename, len(content))

	written, err := writer.Write(content)
	gomega.Expect(err).ToNot(gomega.HaveOccurred())
	gomega.Expect(written).To(gomega.Equal(len(content)))
	gomega.Expect(closeWriter()).To(gomega.Succeed())

	return identifier
}

// expectNoLeakedGoroutines snapshots the running goroutines and, once the spec
// and every cleanup registered after this call are over, fails if a goroutine
// started since is still running. Ginkgo runs cleanups in reverse order, so
// call it before authenticating or opening anything: the logout, websocket,
// event listener and scratch directory teardowns then all run before the check.
// Creating and logging in a client starts no goroutine of its own. The
// filters match the events spec: http.DefaultClient keeps idle keep-alive
// connections open, each served by HTTP/1.1 read and write loops or an
// HTTP/2 read loop. The Ginkgo parallel client is ignored in BeforeSuite.
func expectNoLeakedGoroutines() {
	ginkgo.GinkgoHelper()

	snapshot := gleak.Goroutines()

	ginkgo.DeferCleanup(func(cleanupCtx ginkgo.SpecContext) {
		gomega.Eventually(gleak.Goroutines).
			WithContext(cleanupCtx).
			WithTimeout(10 * time.Second).
			ShouldNot(gleak.HaveLeaked(
				snapshot,
				gleak.IgnoringInBacktrace("net/http.(*persistConn).readLoop"),
				gleak.IgnoringInBacktrace("net/http.(*persistConn).writeLoop"),
				gleak.IgnoringInBacktrace("net/http.(*http2ClientConn).readLoop"),
			))
	})
}

// listFiles collects every file ListFiles yields at path, stopping at the first error.
func listFiles(ctx context.Context, fbClient client.Client, path string) ([]types.FileInfo, error) {
	var files []types.FileInfo

	for file, err := range fbClient.ListFiles(ctx, path) {
		if err != nil {
			return files, err
		}

		files = append(files, file)
	}

	return files, nil
}

// randomHex returns n random bytes encoded as a hexadecimal string.
func randomHex(n int) string {
	ginkgo.GinkgoHelper()

	buffer := make([]byte, n)
	_, err := rand.Read(buffer)
	gomega.Expect(err).ToNot(gomega.HaveOccurred())

	return hex.EncodeToString(buffer)
}
