package clientfake_test

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"time"

	"github.com/nikolalohinski/free-go/client"
	"github.com/nikolalohinski/free-go/clientfake"
	"github.com/nikolalohinski/free-go/types"
	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
)

var _ = Describe("Filesystem", func() {
	var fake *clientfake.Fake

	BeforeEach(func() {
		fake = clientfake.New()
	})

	It("manages directories, files, metadata, and typed errors", func(ctx SpecContext) {
		dirPath, err := fake.CreateDirectory(ctx, "/Freebox", "docs")
		Expect(err).NotTo(HaveOccurred())
		Expect(dirPath).To(Equal("/Freebox/docs"))

		_, err = fake.CreateDirectory(ctx, "/Freebox", "docs")
		Expect(err).To(Equal(client.ErrDestinationConflict))

		_, err = fake.CreateDirectory(ctx, "/Freebox/missing", "child")
		Expect(err).To(Equal(client.ErrPathNotFound))

		fake.SeedFile("/Freebox/docs/hello.txt", []byte("hello world"), "text/plain")

		info, err := fake.GetFileInfo(ctx, "/Freebox/docs/hello.txt")
		Expect(err).NotTo(HaveOccurred())
		Expect(info.Name).To(Equal("hello.txt"))
		Expect(info.Type).To(Equal(types.FileTypeFile))
		Expect(info.SizeBytes).To(Equal(uint64(11)))
		Expect(info.MimeType).To(Equal("text/plain"))

		file, err := fake.GetFile(ctx, "/Freebox/docs/hello.txt")
		Expect(err).NotTo(HaveOccurred())
		Expect(file.FileName).To(Equal("hello.txt"))
		data, err := io.ReadAll(file.Content)
		Expect(err).NotTo(HaveOccurred())
		Expect(string(data)).To(Equal("hello world"))

		_, err = fake.GetFile(ctx, "/Freebox/docs")
		Expect(err).To(Equal(client.ErrPathNotFound))

		_, err = fake.GetFileInfo(ctx, "/Freebox/does-not-exist")
		Expect(err).To(Equal(client.ErrPathNotFound))
	})

	Describe("ListFiles iterator", func() {
		BeforeEach(func() {
			fake.SeedDirectory("/Freebox/list")
			fake.SeedFile("/Freebox/list/c.txt", []byte("c"), "")
			fake.SeedFile("/Freebox/list/a.txt", []byte("a"), "")
			fake.SeedFile("/Freebox/list/b.txt", []byte("b"), "")
			fake.SeedFile("/Freebox/list/sub/deep.txt", []byte("d"), "")
		})

		It("yields sorted direct children only", func(ctx SpecContext) {
			var names []string
			for info, err := range fake.ListFiles(ctx, "/Freebox/list") {
				Expect(err).NotTo(HaveOccurred())
				names = append(names, info.Name)
			}
			Expect(names).To(Equal([]string{"a.txt", "b.txt", "c.txt", "sub"}))
		})

		It("stops immediately on early break", func(ctx SpecContext) {
			var names []string
			for info, err := range fake.ListFiles(ctx, "/Freebox/list") {
				Expect(err).NotTo(HaveOccurred())
				names = append(names, info.Name)
				if len(names) == 2 {
					break
				}
			}
			Expect(names).To(Equal([]string{"a.txt", "b.txt"}))
		})

		It("yields ErrPathNotFound once for missing or non-directory paths", func(ctx SpecContext) {
			for _, badPath := range []string{"/Freebox/nope", "/Freebox/list/a.txt"} {
				var errs []error
				for info, err := range fake.ListFiles(ctx, badPath) {
					Expect(info).To(BeZero())
					errs = append(errs, err)
				}
				Expect(errs).To(HaveLen(1))
				Expect(errs[0]).To(Equal(client.ErrPathNotFound))
			}
		})

		It("yields a context error on canceled context", func(ctx SpecContext) {
			canceledCtx, cancel := context.WithCancel(ctx)
			cancel()

			var errs []error
			for _, err := range fake.ListFiles(canceledCtx, "/Freebox/list") {
				errs = append(errs, err)
			}
			Expect(errs).To(HaveLen(1))
			Expect(errors.Is(errs[0], context.Canceled)).To(BeTrue())
		})

		It("stops and yields a context error when canceled after the first yielded entry", func(ctx SpecContext) {
			iterCtx, cancel := context.WithCancel(ctx)
			defer cancel()

			var names []string
			var errs []error

			for info, err := range fake.ListFiles(iterCtx, "/Freebox/list") {
				if err != nil {
					errs = append(errs, err)

					continue
				}

				names = append(names, info.Name)
				cancel()
			}

			Expect(names).To(Equal([]string{"a.txt"}))
			Expect(errs).To(HaveLen(1))
			Expect(errors.Is(errs[0], context.Canceled)).To(BeTrue())
		})

		It("yields injected error hook failures", func(ctx SpecContext) {
			injected := errors.New("list boom")
			fake.SetMethodErrorOnce("ListFiles", injected)

			var errs []error
			for _, err := range fake.ListFiles(ctx, "/Freebox/list") {
				errs = append(errs, err)
			}
			Expect(errs).To(Equal([]error{injected}))
		})

		It("allows re-entrant Fake mutations inside the range loop without deadlocking", func(ctx SpecContext) {
			var visited int
			for info, err := range fake.ListFiles(ctx, "/Freebox/list") {
				Expect(err).NotTo(HaveOccurred())
				if info.Type == types.FileTypeFile {
					_, createErr := fake.CreateDirectory(ctx, "/Freebox", "seen-"+info.Name)
					Expect(createErr).NotTo(HaveOccurred())
					visited++
				}
			}
			Expect(visited).To(Equal(3))
		})
	})

	It("supports copy, move, remove, extract, and conflict modes", func(ctx SpecContext) {
		now := time.Date(2025, 1, 1, 0, 0, 0, 0, time.UTC)
		fake = clientfake.New(clientfake.WithClock(func() time.Time { return now }))

		fake.SeedFile("/Freebox/src.txt", []byte("v1"), "text/plain")
		fake.SeedDirectory("/Freebox/dest")

		copyTask, err := fake.CopyFiles(ctx, []string{"/Freebox/src.txt"}, "/Freebox/dest", types.FileCopyModeOverwrite)
		Expect(err).NotTo(HaveOccurred())
		Expect(copyTask.State).To(Equal(types.FileTaskStateDone))

		now = now.Add(time.Minute)
		fake.SeedFile("/Freebox/src.txt", []byte("v2"), "text/plain")
		skipTask, err := fake.CopyFiles(ctx, []string{"/Freebox/src.txt"}, "/Freebox/dest/src.txt", types.FileCopyModeSkip)
		Expect(err).NotTo(HaveOccurred())
		Expect(skipTask.State).To(Equal(types.FileTaskStateDone))
		file, err := fake.GetFile(ctx, "/Freebox/dest/src.txt")
		Expect(err).NotTo(HaveOccurred())
		Expect(io.ReadAll(file.Content)).To(Equal([]byte("v1")))

		bothTask, err := fake.CopyFiles(ctx, []string{"/Freebox/src.txt"}, "/Freebox/dest/src.txt", types.FileCopyModeBoth)
		Expect(err).NotTo(HaveOccurred())
		Expect(bothTask.State).To(Equal(types.FileTaskStateDone))
		_, err = fake.GetFileInfo(ctx, "/Freebox/dest/src_copy.txt")
		Expect(err).NotTo(HaveOccurred())

		recentTask, err := fake.CopyFiles(ctx, []string{"/Freebox/src.txt"}, "/Freebox/dest/src.txt", types.FileCopyModeRecent)
		Expect(err).NotTo(HaveOccurred())
		Expect(recentTask.State).To(Equal(types.FileTaskStateDone))
		file, err = fake.GetFile(ctx, "/Freebox/dest/src.txt")
		Expect(err).NotTo(HaveOccurred())
		Expect(io.ReadAll(file.Content)).To(Equal([]byte("v2")))

		moveTask, err := fake.MoveFiles(ctx, []string{"/Freebox/src.txt"}, "/Freebox/moved.txt", types.FileMoveModeOverwrite)
		Expect(err).NotTo(HaveOccurred())
		Expect(moveTask.State).To(Equal(types.FileTaskStateDone))
		_, err = fake.GetFileInfo(ctx, "/Freebox/src.txt")
		Expect(err).To(Equal(client.ErrPathNotFound))

		sameTask, err := fake.CopyFiles(ctx, []string{"/Freebox/moved.txt"}, "/Freebox/moved.txt", types.FileCopyModeOverwrite)
		Expect(err).NotTo(HaveOccurred())
		Expect(sameTask.State).To(Equal(types.FileTaskStateFailed))
		Expect(sameTask.Error).To(Equal(types.FileTaskErrorSameFile))

		fake.SeedFile("/Freebox/archive.gz", []byte("payload"), "application/gzip")
		extractTask, err := fake.ExtractFile(ctx, types.ExtractFilePayload{
			Src:           types.Base64Path("/Freebox/archive.gz"),
			Dst:           types.Base64Path("/Freebox/out"),
			Overwrite:     true,
			DeleteArchive: true,
		})
		Expect(err).NotTo(HaveOccurred())
		Expect(extractTask.State).To(Equal(types.FileTaskStateDone))
		_, err = fake.GetFileInfo(ctx, "/Freebox/out/archive")
		Expect(err).NotTo(HaveOccurred())
		_, err = fake.GetFileInfo(ctx, "/Freebox/archive.gz")
		Expect(err).To(Equal(client.ErrPathNotFound))

		rmTask, err := fake.RemoveFiles(ctx, []string{"/Freebox/out/archive"})
		Expect(err).NotTo(HaveOccurred())
		Expect(rmTask.State).To(Equal(types.FileTaskStateDone))

		rmMissing, err := fake.RemoveFiles(ctx, []string{"/Freebox/missing"})
		Expect(err).NotTo(HaveOccurred())
		Expect(rmMissing.State).To(Equal(types.FileTaskStateFailed))
		Expect(rmMissing.Error).To(Equal(types.FileTaskErrorFileNotFound))
	})

	It("computes hashes, honors SeedFileHashes across copy/move, clears on overwrite, and manages FS tasks", func(ctx SpecContext) {
		content := []byte("hash-me")
		fake.SeedFile("/Freebox/file.bin", content, "application/octet-stream")

		expectedSum := sha256.Sum256(content)
		task, err := fake.AddHashFileTask(ctx, types.HashPayload{
			Path:     types.Base64Path("/Freebox/file.bin"),
			HashType: types.HashTypeSHA256,
		})
		Expect(err).NotTo(HaveOccurred())
		Expect(task.State).To(Equal(types.FileTaskStateDone))

		digest, err := fake.GetHashResult(ctx, task.ID)
		Expect(err).NotTo(HaveOccurred())
		Expect(digest).To(Equal(hex.EncodeToString(expectedSum[:])))

		const overrideDigest = "deadbeef"
		fake.SeedFileHashes("/Freebox/file.bin", map[types.HashType]string{
			types.HashTypeSHA256: "  DEADBEEF ",
		})
		_, err = fake.CopyFiles(ctx, []string{"/Freebox/file.bin"}, "/Freebox/file-copy.bin", types.FileCopyModeOverwrite)
		Expect(err).NotTo(HaveOccurred())

		copyHashTask, err := fake.AddHashFileTask(ctx, types.HashPayload{
			Path:     types.Base64Path("/Freebox/file-copy.bin"),
			HashType: types.HashTypeSHA256,
		})
		Expect(err).NotTo(HaveOccurred())
		Expect(fake.GetHashResult(ctx, copyHashTask.ID)).To(Equal(overrideDigest))

		_, err = fake.MoveFiles(ctx, []string{"/Freebox/file-copy.bin"}, "/Freebox/file-moved.bin", types.FileMoveModeOverwrite)
		Expect(err).NotTo(HaveOccurred())

		moveHashTask, err := fake.AddHashFileTask(ctx, types.HashPayload{
			Path:     types.Base64Path("/Freebox/file-moved.bin"),
			HashType: types.HashTypeSHA256,
		})
		Expect(err).NotTo(HaveOccurred())
		Expect(fake.GetHashResult(ctx, moveHashTask.ID)).To(Equal(overrideDigest))

		fake.SeedFile("/Freebox/file-moved.bin", content, "application/octet-stream")
		rehashTask, err := fake.AddHashFileTask(ctx, types.HashPayload{
			Path:     types.Base64Path("/Freebox/file-moved.bin"),
			HashType: types.HashTypeSHA256,
		})
		Expect(err).NotTo(HaveOccurred())
		Expect(fake.GetHashResult(ctx, rehashTask.ID)).To(Equal(hex.EncodeToString(expectedSum[:])))

		tasks, err := fake.ListFileSystemTasks(ctx)
		Expect(err).NotTo(HaveOccurred())
		Expect(len(tasks)).To(BeNumerically(">=", 3))

		updated, err := fake.UpdateFileSystemTask(ctx, task.ID, types.FileSytemTaskUpdate{State: types.FileTaskStatePaused})
		Expect(err).NotTo(HaveOccurred())
		Expect(updated.State).To(Equal(types.FileTaskStatePaused))

		fetched, err := fake.GetFileSystemTask(ctx, task.ID)
		Expect(err).NotTo(HaveOccurred())
		Expect(fetched.State).To(Equal(types.FileTaskStatePaused))

		Expect(fake.DeleteFileSystemTask(ctx, task.ID)).To(Succeed())
		_, err = fake.GetFileSystemTask(ctx, task.ID)
		Expect(err).To(Equal(client.ErrTaskNotFound))
		_, err = fake.GetHashResult(ctx, task.ID)
		Expect(err).To(Equal(client.ErrTaskNotFound))
		Expect(fake.DeleteFileSystemTask(ctx, task.ID)).To(Equal(client.ErrTaskNotFound))
	})
})
