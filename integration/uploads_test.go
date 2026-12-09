//go:build integration

package integration_test

import (
	"errors"
	"fmt"

	"github.com/nikolalohinski/free-go/client"
	"github.com/nikolalohinski/free-go/types"
	"github.com/onsi/ginkgo/v2"
	"github.com/onsi/gomega"
	"github.com/onsi/gomega/gstruct"
)

var _ = ginkgo.Describe("upload task scenarios", ginkgo.Label("mutating", "own-resources"), func() {
	var (
		fbClient  client.Client
		directory string
	)

	ginkgo.BeforeEach(func(ctx ginkgo.SpecContext) {
		var permissions types.Permissions
		fbClient, permissions = newAuthenticatedClient(ctx)
		requirePermission(permissions.Explorer, "explorer")

		directory = createScratchDirectory(ctx, fbClient, "uploads")
	})

	ginkgo.Context("full lifecycle of an upload task", func() {
		ginkgo.It("should upload a small file, read, list and delete its task", func(ctx ginkgo.SpecContext) {
			filename := uniqueTestName("upload") + ".txt"
			content := []byte(filename + "\n")

			identifier := uploadFile(ctx, fbClient, directory, filename, content)

			task, err := fbClient.GetUploadTask(ctx, identifier)
			gomega.Expect(err).ToNot(gomega.HaveOccurred())
			gomega.Expect(task).To(gstruct.MatchFields(gstruct.IgnoreExtras, gstruct.Fields{
				"ID":         gomega.Equal(identifier),
				"UploadName": gomega.Equal(filename),
				"Size":       gomega.BeEquivalentTo(len(content)),
				"Uploaded":   gomega.BeEquivalentTo(len(content)),
				"Status":     gomega.Equal(types.UploadTaskStatusDone),
			}))

			tasks, err := fbClient.ListUploadTasks(ctx)
			gomega.Expect(err).ToNot(gomega.HaveOccurred())
			gomega.Expect(tasks).To(gomega.ContainElement(gomega.HaveField("ID", identifier)))

			info, err := fbClient.GetFileInfo(ctx, directory+"/"+filename)
			gomega.Expect(err).ToNot(gomega.HaveOccurred())
			gomega.Expect(info.SizeBytes).To(gomega.BeEquivalentTo(len(content)))

			gomega.Expect(fbClient.DeleteUploadTask(ctx, identifier)).To(gomega.Succeed())

			_, err = fbClient.GetUploadTask(ctx, identifier)
			gomega.Expect(err).To(gomega.MatchError(client.ErrTaskNotFound))
		})

		ginkgo.It("should cancel an upload that has not been written yet", func(ctx ginkgo.SpecContext) {
			filename := uniqueTestName("cancel") + ".txt"

			writer, identifier, err := fbClient.FileUploadStart(ctx, types.FileUploadStartActionInput{
				Filename: filename,
				Dirname:  types.Base64Path(directory),
				Force:    types.FileUploadStartActionForceOverwrite,
				Size:     len(filename),
			})
			gomega.Expect(err).ToNot(gomega.HaveOccurred())

			ginkgo.DeferCleanup(func(cleanupCtx ginkgo.SpecContext) {
				err := fbClient.DeleteUploadTask(cleanupCtx, identifier)
				if errors.Is(err, client.ErrTaskNotFound) {
					return
				}
				gomega.Expect(err).ToNot(gomega.HaveOccurred(), fmt.Sprintf("failed to delete upload task %d", identifier))
			})

			gomega.Expect(fbClient.CancelUploadTask(ctx, identifier)).To(gomega.Succeed())

			task, err := fbClient.GetUploadTask(ctx, identifier)
			gomega.Expect(err).ToNot(gomega.HaveOccurred())
			gomega.Expect(task.Status).To(gomega.Equal(types.UploadTaskStatusCancelled))

			// Nothing was written: closing sends an upload_cancel on the
			// websocket, which may legitimately report the task as already
			// canceled; only the websocket teardown matters here.
			_ = writer.Close()
		})
	})

	ginkgo.Context("cleaning finished upload tasks", ginkgo.Serial, func() {
		ginkgo.It("should remove finished upload tasks when only this spec owns them", func(ctx ginkgo.SpecContext) {
			existing, err := fbClient.ListUploadTasks(ctx)
			gomega.Expect(err).ToNot(gomega.HaveOccurred())

			if len(existing) > 0 {
				ginkgo.Skip(fmt.Sprintf("CleanUploadTasks would remove %d upload task(s) not created by this spec", len(existing)))
			}

			filename := uniqueTestName("clean") + ".txt"
			identifier := uploadFile(ctx, fbClient, directory, filename, []byte(filename))

			gomega.Expect(fbClient.CleanUploadTasks(ctx)).To(gomega.Succeed())

			_, err = fbClient.GetUploadTask(ctx, identifier)
			gomega.Expect(err).To(gomega.MatchError(client.ErrTaskNotFound))
		})
	})
})
