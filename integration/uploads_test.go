//go:build integration

package integration_test

import (
	"fmt"
	"slices"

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

		var permissions types.Permissions
		fbClient, permissions = newAuthenticatedClient(ctx)
		requirePermission(permissions.Explorer, "explorer")
		expectNoLeakedGoroutines()

		directory = createScratchDirectory(ctx, fbClient, "uploads")
	})

	ginkgo.Context("full lifecycle of an upload task", func() {
		ginkgo.It("should upload a small file while reading and listing its task", func(ctx ginkgo.SpecContext) {
			filename := uniqueTestName("upload") + ".txt"
			content := []byte(filename + "\n")

			writer, closeWriter, identifier := startUpload(ctx, fbClient, directory, filename, len(content))

			written, err := writer.Write(content)
			gomega.Expect(err).ToNot(gomega.HaveOccurred())
			gomega.Expect(written).To(gomega.Equal(len(content)))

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

			gomega.Expect(closeWriter()).To(gomega.Succeed())

			info, err := fbClient.GetFileInfo(ctx, directory+"/"+filename)
			gomega.Expect(err).ToNot(gomega.HaveOccurred())
			gomega.Expect(info.SizeBytes).To(gomega.BeEquivalentTo(len(content)))
		})

		ginkgo.It("should cancel and delete an upload that has not been written yet", func(ctx ginkgo.SpecContext) {
			filename := uniqueTestName("cancel") + ".txt"

			_, closeWriter, identifier := startUpload(ctx, fbClient, directory, filename, len(filename))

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
			_ = closeWriter()
		})
	})

	// CleanUploadTasks removes every finished upload task of the device, not
	// only the ones created here, so it only runs on a device the operator
	// declares as dedicated to these tests.
	ginkgo.Context("cleaning finished upload tasks", ginkgo.Serial, func() {
		ginkgo.It("should remove finished upload tasks on an isolated test device", func(ctx ginkgo.SpecContext) {
			if !envOptIn(isolatedDeviceEnv) {
				ginkgo.Skip(fmt.Sprintf("CleanUploadTasks is device-wide: set %q to \"true\" only on a Freebox dedicated to these tests", isolatedDeviceEnv))
			}

			filename := uniqueTestName("clean") + ".txt"
			identifier := uploadFile(ctx, fbClient, directory, filename, []byte(filename))

			// Checked right before the sweep rather than before the upload,
			// so a task created by someone else meanwhile is not removed.
			tasks, err := fbClient.ListUploadTasks(ctx)
			gomega.Expect(err).ToNot(gomega.HaveOccurred())

			for _, task := range tasks {
				if task.ID != identifier {
					ginkgo.Skip(fmt.Sprintf("CleanUploadTasks would remove upload task %d (%q) not created by this spec", task.ID, task.UploadName))
				}
			}

			// The sweep must have something to remove, or a no-op would pass.
			// Freebox OS v16 already removes finished upload tasks by itself.
			index := slices.IndexFunc(tasks, func(task types.UploadTask) bool {
				return task.ID == identifier
			})
			if index < 0 {
				ginkgo.Skip(fmt.Sprintf("the Freebox removed finished upload task %d by itself: CleanUploadTasks has nothing of this spec's to sweep", identifier))
			}
			gomega.Expect(tasks[index].Status).To(gomega.Equal(types.UploadTaskStatusDone))

			gomega.Expect(fbClient.CleanUploadTasks(ctx)).To(gomega.Succeed())

			_, err = fbClient.GetUploadTask(ctx, identifier)
			gomega.Expect(err).To(gomega.MatchError(client.ErrTaskNotFound))
		})
	})
})
