package clientfake_test

import (
	"errors"
	"io"

	"github.com/nikolalohinski/free-go/client"
	"github.com/nikolalohinski/free-go/clientfake"
	"github.com/nikolalohinski/free-go/types"
	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
)

var _ = Describe("Uploads", func() {
	var fake *clientfake.Fake

	BeforeEach(func(_ SpecContext) {
		fake = clientfake.New()
	})

	It("streams uploads into the in-memory filesystem and enforces conflict and lifecycle rules", func(ctx SpecContext) {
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

		// File is not published until Close() finalizes the upload.
		_, err = fake.GetFileInfo(ctx, "/Freebox/uploads/note.txt")
		Expect(err).To(Equal(client.ErrPathNotFound))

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

		// ForceMissing against an existing file returns a WebSocketResponseError conflict.
		_, _, err = fake.FileUploadStart(ctx, types.FileUploadStartActionInput{
			Dirname:  types.Base64Path("/Freebox/uploads"),
			Filename: "note.txt",
			Size:     1,
			Force:    types.FileUploadStartActionForceMissing,
		})
		Expect(err).To(HaveOccurred())
		var wsErr *types.WebSocketResponseError
		Expect(errors.As(err, &wsErr)).To(BeTrue())
		Expect(wsErr.ErrorCode).To(Equal("conflict"))

		// Undersized write cancels on Close() and publishes nothing.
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
		DeferCleanup(func(_ SpecContext) { _ = liveWriter.Close() })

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

	It("rejects competing ForceMissing writers, oversized writes, and unsupported ForceResume", func(ctx SpecContext) {
		// Two competing ForceMissing writers targeting the same path.
		w1, id1, err := fake.FileUploadStart(ctx, types.FileUploadStartActionInput{
			Dirname:  types.Base64Path("/Freebox/uploads"),
			Filename: "race.txt",
			Size:     5,
			Force:    types.FileUploadStartActionForceMissing,
		})
		Expect(err).NotTo(HaveOccurred())

		_, _, err = fake.FileUploadStart(ctx, types.FileUploadStartActionInput{
			Dirname:  types.Base64Path("/Freebox/uploads"),
			Filename: "race.txt",
			Size:     5,
			Force:    types.FileUploadStartActionForceMissing,
		})
		Expect(err).To(HaveOccurred())
		var wsErr *types.WebSocketResponseError
		Expect(errors.As(err, &wsErr)).To(BeTrue())
		Expect(wsErr.ErrorCode).To(Equal("conflict"))

		_, err = w1.Write([]byte("first"))
		Expect(err).NotTo(HaveOccurred())
		Expect(w1.Close()).To(Succeed())

		t1, err := fake.GetUploadTask(ctx, id1)
		Expect(err).NotTo(HaveOccurred())
		Expect(t1.Status).To(Equal(types.UploadTaskStatusDone))
		file, err := fake.GetFile(ctx, "/Freebox/uploads/race.txt")
		Expect(err).NotTo(HaveOccurred())
		Expect(io.ReadAll(file.Content)).To(Equal([]byte("first")))

		// Oversized single write returns io.ErrShortWrite, does not advance Uploaded,
		// and Close() cancels without publishing a truncated file.
		overWriter, overID, err := fake.FileUploadStart(ctx, types.FileUploadStartActionInput{
			Dirname:  types.Base64Path("/Freebox/uploads"),
			Filename: "oversized.txt",
			Size:     4,
			Force:    types.FileUploadStartActionForceOverwrite,
		})
		Expect(err).NotTo(HaveOccurred())

		n, err := overWriter.Write([]byte("123456"))
		Expect(err).To(Equal(io.ErrShortWrite))
		Expect(n).To(Equal(0))

		overTask, err := fake.GetUploadTask(ctx, overID)
		Expect(err).NotTo(HaveOccurred())
		Expect(overTask.Uploaded).To(Equal(int64(0)))

		Expect(overWriter.Close()).To(Succeed())

		overTask, err = fake.GetUploadTask(ctx, overID)
		Expect(err).NotTo(HaveOccurred())
		Expect(overTask.Status).To(Equal(types.UploadTaskStatusCancelled))
		_, err = fake.GetFileInfo(ctx, "/Freebox/uploads/oversized.txt")
		Expect(err).To(Equal(client.ErrPathNotFound))

		// Exact write followed by an extra oversized write before Close() also cancels.
		extraWriter, extraID, err := fake.FileUploadStart(ctx, types.FileUploadStartActionInput{
			Dirname:  types.Base64Path("/Freebox/uploads"),
			Filename: "extra.txt",
			Size:     4,
			Force:    types.FileUploadStartActionForceOverwrite,
		})
		Expect(err).NotTo(HaveOccurred())
		_, err = extraWriter.Write([]byte("1234"))
		Expect(err).NotTo(HaveOccurred())
		n, err = extraWriter.Write([]byte("5"))
		Expect(err).To(Equal(io.ErrShortWrite))
		Expect(n).To(Equal(0))
		Expect(extraWriter.Close()).To(Succeed())

		extraTask, err := fake.GetUploadTask(ctx, extraID)
		Expect(err).NotTo(HaveOccurred())
		Expect(extraTask.Status).To(Equal(types.UploadTaskStatusCancelled))
		_, err = fake.GetFileInfo(ctx, "/Freebox/uploads/extra.txt")
		Expect(err).To(Equal(client.ErrPathNotFound))

		// ForceResume returns an explicit typed WebSocketResponseError.
		_, _, err = fake.FileUploadStart(ctx, types.FileUploadStartActionInput{
			Dirname:  types.Base64Path("/Freebox/uploads"),
			Filename: "resume.txt",
			Size:     4,
			Force:    types.FileUploadStartActionForceResume,
		})
		Expect(err).To(HaveOccurred())
		Expect(errors.As(err, &wsErr)).To(BeTrue())
		Expect(wsErr.ErrorCode).To(Equal("unsupported"))
	})
})
