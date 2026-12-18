//go:build integration

package integration_test

import (
	"context"
	"errors"
	"fmt"

	"github.com/nikolalohinski/free-go/client"
	"github.com/nikolalohinski/free-go/types"
	"github.com/onsi/ginkgo/v2"
	"github.com/onsi/gomega"
	"github.com/onsi/gomega/gstruct"
)

const downloadTestURL = "https://raw.githubusercontent.com/NikolaLohinski/free-go/main/free-go.svg"

var _ = ginkgo.Describe("download task scenarios", ginkgo.Label("mutating", "own-resources"), func() {
	var (
		fbClient  client.Client
		directory string
	)

	ginkgo.BeforeEach(func(ctx ginkgo.SpecContext) {
		requireWriteOptIn()

		var permissions types.Permissions
		fbClient, permissions = newAuthenticatedClient(ctx)
		requirePermission(permissions.Downloader, "downloader")
		requirePermission(permissions.Explorer, "explorer")

		directory = createScratchDirectory(ctx, fbClient, "downloads")
	})

	ginkgo.Context("full lifecycle of a download task", func() {
		ginkgo.It("should add, read, update, list and delete a task while keeping the downloaded file", func(ctx ginkgo.SpecContext) {
			filename := uniqueTestName("download") + ".svg"
			identifier := addDownloadTask(ctx, fbClient, directory, filename)

			task, err := fbClient.GetDownloadTask(ctx, identifier)
			gomega.Expect(err).ToNot(gomega.HaveOccurred())
			gomega.Expect(task).To(gstruct.MatchFields(gstruct.IgnoreExtras, gstruct.Fields{
				"ID":   gomega.Equal(identifier),
				"Type": gomega.Equal(types.DownloadTaskTypeHTTP),
			}))

			gomega.Expect(fbClient.UpdateDownloadTask(ctx, identifier, types.DownloadTaskUpdate{
				IOPriority: types.DownloadTaskIOPriorityHigh,
			})).To(gomega.Succeed())

			task, err = fbClient.GetDownloadTask(ctx, identifier)
			gomega.Expect(err).ToNot(gomega.HaveOccurred())
			gomega.Expect(task.IOPriority).To(gomega.Equal(types.DownloadTaskIOPriorityHigh))

			tasks, err := fbClient.ListDownloadTasks(ctx)
			gomega.Expect(err).ToNot(gomega.HaveOccurred())
			gomega.Expect(tasks).To(gomega.ContainElement(gomega.HaveField("ID", identifier)))

			waitForDownloadTask(ctx, fbClient, identifier)

			filePath := directory + "/" + filename
			info, err := fbClient.GetFileInfo(ctx, filePath)
			gomega.Expect(err).ToNot(gomega.HaveOccurred())
			gomega.Expect(info.Type).To(gomega.Equal(types.FileTypeFile))

			gomega.Expect(fbClient.DeleteDownloadTask(ctx, identifier)).To(gomega.Succeed())

			_, err = fbClient.GetDownloadTask(ctx, identifier)
			gomega.Expect(err).To(gomega.MatchError(client.ErrTaskNotFound))

			_, err = fbClient.GetFileInfo(ctx, filePath)
			gomega.Expect(err).ToNot(gomega.HaveOccurred(), fmt.Sprintf("deleting the task must keep %q", filePath))
		})

		ginkgo.It("should erase a task together with its downloaded file", func(ctx ginkgo.SpecContext) {
			filename := uniqueTestName("erase") + ".svg"
			identifier := addDownloadTask(ctx, fbClient, directory, filename)

			waitForDownloadTask(ctx, fbClient, identifier)

			filePath := directory + "/" + filename
			_, err := fbClient.GetFileInfo(ctx, filePath)
			gomega.Expect(err).ToNot(gomega.HaveOccurred())

			gomega.Expect(fbClient.EraseDownloadTask(ctx, identifier)).To(gomega.Succeed())

			_, err = fbClient.GetDownloadTask(ctx, identifier)
			gomega.Expect(err).To(gomega.MatchError(client.ErrTaskNotFound))

			gomega.Eventually(func() error {
				_, err := fbClient.GetFileInfo(ctx, filePath)

				return err
			}).WithContext(ctx).WithTimeout(taskTimeout).WithPolling(taskPollInterval).Should(gomega.MatchError(client.ErrPathNotFound))
		})
	})
})

// addDownloadTask downloads the test file into directory/filename and deletes
// the download task once the spec is over.
func addDownloadTask(ctx context.Context, fbClient client.Client, directory, filename string) int64 {
	ginkgo.GinkgoHelper()

	// Registered before the task is added: a create that fails after the
	// Freebox stored the task leaves nothing behind, and the identifier it
	// returns is not usable until it does.
	deferDeleteDownloadTask(fbClient, directory, filename)

	identifier, err := fbClient.AddDownloadTask(ctx, types.DownloadRequest{
		DownloadURLs:      []string{downloadTestURL},
		DownloadDirectory: directory,
		Filename:          filename,
	})
	gomega.Expect(err).ToNot(gomega.HaveOccurred())
	gomega.Expect(identifier).ToNot(gomega.BeZero(), "the Freebox returned no download task identifier")

	return identifier
}

// deferDeleteDownloadTask registers the deletion of the download tasks this
// run created for directory/filename. The tasks are looked up again when the
// cleanup runs, so a failed create is a no-op and a task the spec already
// deleted is not an error; a task without an identifier is never a target.
func deferDeleteDownloadTask(fbClient client.Client, directory, filename string) {
	ginkgo.GinkgoHelper()

	ginkgo.DeferCleanup(func(cleanupCtx ginkgo.SpecContext) {
		if !isOwnTestName(filename) {
			return
		}

		tasks, err := fbClient.ListDownloadTasks(cleanupCtx)
		gomega.Expect(err).ToNot(gomega.HaveOccurred())

		var unidentified []string

		for _, task := range tasks {
			if task.Name != filename || string(task.DownloadDirectory) != directory {
				continue
			}

			// A task without an identifier is never a delete target.
			if task.ID == 0 {
				unidentified = append(unidentified, missingIdentifier("download task", filename))

				continue
			}

			err := fbClient.DeleteDownloadTask(cleanupCtx, task.ID)
			if errors.Is(err, client.ErrTaskNotFound) {
				continue
			}
			gomega.Expect(err).ToNot(gomega.HaveOccurred(), fmt.Sprintf("failed to delete download task %d of %q", task.ID, filename))
		}

		gomega.Expect(unidentified).To(gomega.BeEmpty(), "failed to clean up the download tasks of this spec")
	})
}

// waitForDownloadTask waits until the download task is done and fails fast
// when the Freebox reports an error for it.
func waitForDownloadTask(ctx context.Context, fbClient client.Client, identifier int64) {
	ginkgo.GinkgoHelper()

	gomega.Eventually(func(g gomega.Gomega) types.DownloadTask {
		task, err := fbClient.GetDownloadTask(ctx, identifier)
		g.Expect(err).ToNot(gomega.HaveOccurred())
		if task.Status == types.DownloadTaskStatusError {
			gomega.StopTrying(fmt.Sprintf("download task %d failed with %q", identifier, task.Error)).Now()
		}

		return task
	}).WithContext(ctx).WithTimeout(taskTimeout).WithPolling(taskPollInterval).Should(
		gomega.HaveField("Status", gomega.BeEquivalentTo(types.DownloadTaskStatusDone)),
	)
}
