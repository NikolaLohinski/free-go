//go:build integration

package integration_test

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"time"

	"github.com/nikolalohinski/free-go/client"
	"github.com/nikolalohinski/free-go/types"
	"github.com/onsi/ginkgo/v2"
	"github.com/onsi/gomega"
)

const (
	taskTimeout      = 60 * time.Second
	taskPollInterval = 500 * time.Millisecond
)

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

		finished := waitForFileSystemTask(cleanupCtx, fbClient, removeTask.ID)
		gomega.Expect(finished.State).To(gomega.Equal(types.FileTaskStateDone), fmt.Sprintf("removal of scratch directory %q failed with %q", directory, finished.Error))
		gomega.Expect(fbClient.DeleteFileSystemTask(cleanupCtx, removeTask.ID)).To(gomega.Succeed())
	})

	return directory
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

// runFileSystemTask waits for a filesystem task to complete successfully and
// deletes it from the task list once the spec is over.
func runFileSystemTask(ctx context.Context, fbClient client.Client, task types.FileSystemTask) types.FileSystemTask {
	ginkgo.GinkgoHelper()

	ginkgo.DeferCleanup(func(cleanupCtx ginkgo.SpecContext) {
		err := fbClient.DeleteFileSystemTask(cleanupCtx, task.ID)
		if errors.Is(err, client.ErrTaskNotFound) {
			return
		}
		gomega.Expect(err).ToNot(gomega.HaveOccurred(), fmt.Sprintf("failed to delete filesystem task %d", task.ID))
	})

	finished := waitForFileSystemTask(ctx, fbClient, task.ID)
	gomega.Expect(finished.State).To(gomega.Equal(types.FileTaskStateDone), fmt.Sprintf("filesystem task %d failed with %q", task.ID, finished.Error))

	return finished
}

// uploadFile uploads content to directory/filename through the upload
// websocket and removes the resulting upload task once the spec is over. The
// uploaded file itself is expected to live in a scratch directory.
func uploadFile(ctx context.Context, fbClient client.Client, directory, filename string, content []byte) int64 {
	ginkgo.GinkgoHelper()

	writer, identifier, err := fbClient.FileUploadStart(ctx, types.FileUploadStartActionInput{
		Filename: filename,
		Dirname:  types.Base64Path(directory),
		Force:    types.FileUploadStartActionForceOverwrite,
		Size:     len(content),
	})
	gomega.Expect(err).ToNot(gomega.HaveOccurred())
	gomega.Expect(writer).ToNot(gomega.BeNil())

	ginkgo.DeferCleanup(func(cleanupCtx ginkgo.SpecContext) {
		err := fbClient.DeleteUploadTask(cleanupCtx, identifier)
		if errors.Is(err, client.ErrTaskNotFound) {
			return
		}
		gomega.Expect(err).ToNot(gomega.HaveOccurred(), fmt.Sprintf("failed to delete upload task %d", identifier))
	})

	written, err := writer.Write(content)
	gomega.Expect(err).ToNot(gomega.HaveOccurred())
	gomega.Expect(written).To(gomega.Equal(len(content)))
	gomega.Expect(writer.Close()).To(gomega.Succeed())

	return identifier
}

// randomHex returns n random bytes encoded as a hexadecimal string.
func randomHex(n int) string {
	ginkgo.GinkgoHelper()

	buffer := make([]byte, n)
	_, err := rand.Read(buffer)
	gomega.Expect(err).ToNot(gomega.HaveOccurred())

	return hex.EncodeToString(buffer)
}
