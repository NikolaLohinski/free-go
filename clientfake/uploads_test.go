package clientfake_test

import (
	"context"
	"io"

	"github.com/nikolalohinski/free-go/client"
	"github.com/nikolalohinski/free-go/clientfake"
	"github.com/nikolalohinski/free-go/types"
	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
)

var _ = Describe("Uploads", func() {
	var (
		ctx  context.Context
		fake *clientfake.Fake
	)

	BeforeEach(func() {
		ctx = context.Background()
		fake = clientfake.New()
	})

	It("streams uploads into the in-memory filesystem and enforces conflict and lifecycle rules", func() {
		payload := []byte("uploaded content")
		writer, taskID, err := fake.FileUploadStart(ctx, types.FileUploadStartActionInput{
			Dirname:  types.Base64Path("/Freebox/uploads"),
			Filename: "note.txt",
			Size:     len(payload),
			Force:    types.FileUploadStartActionForceMissing,
		})
		Expect(err).NotTo(HaveOccurred())

		n, err := writer.Write(payload)
		Expect(err).NotTo(HaveOccurred())
		Expect(n).To(Equal(len(payload)))
		Expect(writer.Close()).To(Succeed())

		_, err = writer.Write([]byte("more"))
		Expect(err).To(Equal(io.ErrClosedPipe))

		task, err := fake.GetUploadTask(ctx, taskID)
		Expect(err).NotTo(HaveOccurred())
		Expect(task.Status).To(Equal(types.UploadTaskStatusDone))
		Expect(task.Uploaded).To(Equal(int64(len(payload))))

		file, err := fake.GetFile(ctx, "/Freebox/uploads/note.txt")
		Expect(err).NotTo(HaveOccurred())
		Expect(io.ReadAll(file.Content)).To(Equal(payload))

		_, _, err = fake.FileUploadStart(ctx, types.FileUploadStartActionInput{
			Dirname:  types.Base64Path("/Freebox/uploads"),
			Filename: "note.txt",
			Size:     1,
			Force:    types.FileUploadStartActionForceMissing,
		})
		Expect(err).To(Equal(client.ErrDestinationConflict))

		shortWriter, shortID, err := fake.FileUploadStart(ctx, types.FileUploadStartActionInput{
			Dirname:  types.Base64Path("/Freebox/uploads"),
			Filename: "partial.txt",
			Size:     100,
			Force:    types.FileUploadStartActionForceOverwrite,
		})
		Expect(err).NotTo(HaveOccurred())
		_, err = shortWriter.Write([]byte("half"))
		Expect(err).NotTo(HaveOccurred())
		Expect(shortWriter.Close()).To(Succeed())

		shortTask, err := fake.GetUploadTask(ctx, shortID)
		Expect(err).NotTo(HaveOccurred())
		Expect(shortTask.Status).To(Equal(types.UploadTaskStatusCancelled))
		_, err = fake.GetFileInfo(ctx, "/Freebox/uploads/partial.txt")
		Expect(err).To(Equal(client.ErrPathNotFound))

		inProgWriter, inProgID, err := fake.FileUploadStart(ctx, types.FileUploadStartActionInput{
			Dirname:  types.Base64Path("/Freebox/uploads"),
			Filename: "live.txt",
			Size:     50,
			Force:    types.FileUploadStartActionForceOverwrite,
		})
		Expect(err).NotTo(HaveOccurred())

		liveWriter, liveID, err := fake.FileUploadStart(ctx, types.FileUploadStartActionInput{
			Dirname:  types.Base64Path("/Freebox/uploads"),
			Filename: "still-running.txt",
			Size:     50,
			Force:    types.FileUploadStartActionForceOverwrite,
		})
		Expect(err).NotTo(HaveOccurred())
		DeferCleanup(func() { _ = liveWriter.Close() })

		Expect(fake.CancelUploadTask(ctx, inProgID)).To(Succeed())
		_, err = inProgWriter.Write([]byte("late"))
		Expect(err).To(HaveOccurred())
		Expect(err.Error()).To(ContainSubstring(`"cancelled"`))
		Expect(inProgWriter.Close()).To(Succeed())

		Expect(fake.CancelUploadTask(ctx, taskID)).To(Succeed())
		doneTask, err := fake.GetUploadTask(ctx, taskID)
		Expect(err).NotTo(HaveOccurred())
		Expect(doneTask.Status).To(Equal(types.UploadTaskStatusDone))

		Expect(fake.CleanUploadTasks(ctx)).To(Succeed())
		remaining, err := fake.ListUploadTasks(ctx)
		Expect(err).NotTo(HaveOccurred())
		Expect(remaining).To(HaveLen(1))
		Expect(remaining[0].ID).To(Equal(liveID))

		Expect(fake.DeleteUploadTask(ctx, liveID)).To(Succeed())
		_, err = fake.GetUploadTask(ctx, liveID)
		Expect(err).To(Equal(client.ErrTaskNotFound))
		Expect(fake.CancelUploadTask(ctx, 9999)).To(Equal(client.ErrTaskNotFound))
		Expect(fake.DeleteUploadTask(ctx, 9999)).To(Equal(client.ErrTaskNotFound))
	})
})
