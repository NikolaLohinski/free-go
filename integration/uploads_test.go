//go:build integration

package integration_test

import (
	"github.com/nikolalohinski/free-go/client"
	"github.com/nikolalohinski/free-go/types"
	"github.com/onsi/ginkgo/v2"
	"github.com/onsi/gomega"
	"github.com/onsi/gomega/gstruct"
)

const isolatedDeviceEnv = "FREEBOX_E2E_ISOLATED_DEVICE"

var _ = ginkgo.Describe("upload task scenarios", ginkgo.Label("mutating", "own-resources"), func() {
	var (
		fbClient  client.Client
		directory string
	)

	ginkgo.BeforeEach(func(ctx ginkgo.SpecContext) {
		requireWriteOptIn()
		expectNoLeakedGoroutines()

		var permissions types.Permissions
		fbClient, permissions = newAuthenticatedClient(ctx)
		requirePermission(permissions.Explorer, "explorer")

		directory = createScratchDirectory(ctx, fbClient, "uploads")
	})

	ginkgo.Context("full lifecycle of an upload task", func() {
		ginkgo.It("should upload a small file while reading and listing its task", func(ctx ginkgo.SpecContext) {
			filename := uniqueTestName("upload") + ".txt"
			content := []byte(filename + "\n")

			writer, closeWriter, identifier := startUpload(ctx, fbClient, directory, filename, len(content))

			gomega.Expect(writeUpload(ctx, writer, content)).To(gomega.Succeed())

			// Freebox OS v16 removes an upload task as soon as the upload is
			// finalized, so the task is inspected before closing the writer.
			task, err := fbClient.GetUploadTask(ctx, identifier)
			gomega.Expect(err).ToNot(gomega.HaveOccurred())
			gomega.Expect(task).To(gstruct.MatchFields(gstruct.IgnoreExtras, gstruct.Fields{
				"ID":         gomega.Equal(identifier),
				"UploadName": gomega.Equal(filename),
				"Size":       gomega.BeEquivalentTo(len(content)),
				"Uploaded":   gomega.BeEquivalentTo(len(content)),
				"Status":     gomega.Equal(types.UploadTaskStatusInProgress),
			}))

			tasks, err := fbClient.ListUploadTasks(ctx)
			gomega.Expect(err).ToNot(gomega.HaveOccurred())
			gomega.Expect(tasks).To(gomega.ContainElement(gomega.HaveField("ID", identifier)))

			gomega.Expect(closeUpload(ctx, writer, closeWriter)).To(gomega.Succeed())

			info, err := fbClient.GetFileInfo(ctx, directory+"/"+filename)
			gomega.Expect(err).ToNot(gomega.HaveOccurred())
			gomega.Expect(info.SizeBytes).To(gomega.BeEquivalentTo(len(content)))
		})

		ginkgo.It("should cancel and delete an upload that has not been written yet", func(ctx ginkgo.SpecContext) {
			filename := uniqueTestName("cancel") + ".txt"

			writer, closeWriter, identifier := startUpload(ctx, fbClient, directory, filename, len(filename))

			gomega.Expect(fbClient.CancelUploadTask(ctx, identifier)).To(gomega.Succeed())

			task, err := fbClient.GetUploadTask(ctx, identifier)
			gomega.Expect(err).ToNot(gomega.HaveOccurred())
			gomega.Expect(task.Status).To(gomega.Equal(types.UploadTaskStatusCancelled))

			gomega.Expect(fbClient.DeleteUploadTask(ctx, identifier)).To(gomega.Succeed())

			_, err = fbClient.GetUploadTask(ctx, identifier)
			gomega.Expect(err).To(gomega.MatchError(client.ErrTaskNotFound))

			// Nothing was written: closing sends an upload_cancel on the
			// websocket, which may legitimately report the task as already
			// canceled; only the websocket teardown matters here.
			_ = closeUpload(ctx, writer, closeWriter)
		})
	})
})
