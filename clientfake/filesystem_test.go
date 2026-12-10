package clientfake_test

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"sync/atomic"
	"time"

	"github.com/nikolalohinski/free-go/client"
	"github.com/nikolalohinski/free-go/clientfake"
	"github.com/nikolalohinski/free-go/types"
	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
)

var _ = Describe("Filesystem", func() {
	var fake *clientfake.Fake

	BeforeEach(func(_ SpecContext) {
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

		// Mirroring client/filesystem.go, GetFile on a directory or missing path
		// returns an HTTP-status error rather than client.ErrPathNotFound.
		_, err = fake.GetFile(ctx, "/Freebox/docs")
		Expect(err).To(HaveOccurred())
		Expect(errors.Is(err, client.ErrPathNotFound)).To(BeFalse())
		Expect(err.Error()).To(ContainSubstring("400"))

		_, err = fake.GetFile(ctx, "/Freebox/does-not-exist")
		Expect(err).To(HaveOccurred())
		Expect(errors.Is(err, client.ErrPathNotFound)).To(BeFalse())
		Expect(err.Error()).To(ContainSubstring("404"))

		_, err = fake.GetFileInfo(ctx, "/Freebox/does-not-exist")
		Expect(err).To(Equal(client.ErrPathNotFound))
	})

	Describe("ListFiles iterator", func() {
		BeforeEach(func(_ SpecContext) {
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

		It("yields context.Canceled when cancellation occurs during snapshotDirChildren even on a missing path", func(ctx SpecContext) {
			snapCtx := &cancelOnErrCallContext{Context: ctx, cancelAt: 3}

			var errs []error
			for _, err := range fake.ListFiles(snapCtx, "/Freebox/does-not-exist") {
				errs = append(errs, err)
			}

			Expect(errs).To(HaveLen(1))
			Expect(errors.Is(errs[0], context.Canceled)).To(BeTrue())
			Expect(errors.Is(errs[0], client.ErrPathNotFound)).To(BeFalse())
		})

		It("re-checks context cancellation after the error hook even on an empty directory", func(ctx SpecContext) {
			fake.SeedDirectory("/Freebox/empty")
			listCtx, cancel := context.WithCancel(ctx)
			defer cancel()

			fake.SetErrorHook(func(_ context.Context, method string) error {
				if method == "ListFiles" {
					cancel()
				}

				return nil
			})

			var yieldedErr error
			count := 0
			for _, err := range fake.ListFiles(listCtx, "/Freebox/empty") {
				count++
				yieldedErr = err
			}
			Expect(count).To(Equal(1))
			Expect(errors.Is(yieldedErr, context.Canceled)).To(BeTrue())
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

	It("enforces per-method destination-conflict semantics, rejects unknown modes, and preserves filesystem invariants", func(ctx SpecContext) {
		// Regular-file destination ancestor case (Final Semantics B):
		// - CreateDirectory -> errors.Is(err, client.ErrDestinationConflict) == true
		// - MoveFiles       -> errors.Is(err, client.ErrDestinationConflict) == true (source preserved)
		// - CopyFiles       -> errors.Is(err, client.ErrDestinationConflict) == false,
		//                      errors.As(err, &apiErr) == true with Code "destination_conflict" (source preserved)
		fake.SeedFile("/Freebox/blocker.txt", []byte("file"), "text/plain")
		fake.SeedFile("/Freebox/source.txt", []byte("keep-me"), "text/plain")

		_, err := fake.CreateDirectory(ctx, "/Freebox/blocker.txt", "child")
		Expect(errors.Is(err, client.ErrDestinationConflict)).To(BeTrue())

		_, err = fake.MoveFiles(ctx, []string{"/Freebox/source.txt"}, "/Freebox/blocker.txt/child.txt", types.FileMoveModeOverwrite)
		Expect(errors.Is(err, client.ErrDestinationConflict)).To(BeTrue())
		_, err = fake.GetFileInfo(ctx, "/Freebox/source.txt")
		Expect(err).NotTo(HaveOccurred())

		_, err = fake.CopyFiles(ctx, []string{"/Freebox/source.txt"}, "/Freebox/blocker.txt/child.txt", types.FileCopyModeOverwrite)
		Expect(errors.Is(err, client.ErrDestinationConflict)).To(BeFalse())
		var apiErr *client.APIError
		Expect(errors.As(err, &apiErr)).To(BeTrue())
		Expect(apiErr.Code).To(Equal("destination_conflict"))
		_, err = fake.GetFileInfo(ctx, "/Freebox/source.txt")
		Expect(err).NotTo(HaveOccurred())

		// Existing destination with empty mode follows the same per-method mapping.
		fake.SeedFile("/Freebox/existing.txt", []byte("old"), "text/plain")
		_, err = fake.MoveFiles(ctx, []string{"/Freebox/source.txt"}, "/Freebox/existing.txt", "")
		Expect(errors.Is(err, client.ErrDestinationConflict)).To(BeTrue())
		_, err = fake.GetFileInfo(ctx, "/Freebox/source.txt")
		Expect(err).NotTo(HaveOccurred())

		_, err = fake.CopyFiles(ctx, []string{"/Freebox/source.txt"}, "/Freebox/existing.txt", "")
		Expect(errors.Is(err, client.ErrDestinationConflict)).To(BeFalse())
		Expect(errors.As(err, &apiErr)).To(BeTrue())
		Expect(apiErr.Code).To(Equal("destination_conflict"))

		// Unrecognized transfer modes are rejected without overwriting existing entries.
		_, err = fake.MoveFiles(ctx, []string{"/Freebox/source.txt"}, "/Freebox/existing.txt", types.FileMoveMode("bogus"))
		Expect(errors.As(err, &apiErr)).To(BeTrue())
		Expect(apiErr.Code).To(Equal("invalid_arg"))
		_, err = fake.CopyFiles(ctx, []string{"/Freebox/source.txt"}, "/Freebox/existing.txt", types.FileCopyMode("bogus"))
		Expect(errors.As(err, &apiErr)).To(BeTrue())
		Expect(apiErr.Code).To(Equal("invalid_arg"))

		// SeedFile/SeedDirectory beneath a regular file are refused (no children under a file).
		fake.SeedFile("/Freebox/blocker.txt/nested.txt", []byte("nope"), "text/plain")
		fake.SeedDirectory("/Freebox/blocker.txt/subdir")
		_, err = fake.GetFileInfo(ctx, "/Freebox/blocker.txt/nested.txt")
		Expect(err).To(Equal(client.ErrPathNotFound))
		_, err = fake.GetFileInfo(ctx, "/Freebox/blocker.txt/subdir")
		Expect(err).To(Equal(client.ErrPathNotFound))

		// Replacing a directory with a file removes all descendants (no orphans).
		fake.SeedFile("/Freebox/tree/sub/leaf.txt", []byte("leaf"), "text/plain")
		fake.SeedFile("/Freebox/tree", []byte("now-a-file"), "text/plain")
		_, err = fake.GetFileInfo(ctx, "/Freebox/tree/sub")
		Expect(err).To(Equal(client.ErrPathNotFound))
		_, err = fake.GetFileInfo(ctx, "/Freebox/tree/sub/leaf.txt")
		Expect(err).To(Equal(client.ErrPathNotFound))

		// A path cannot be both a directory and a virtual disk.
		fake.SeedDirectory("/Freebox/vd-dir")
		fake.SeedVirtualDisk("/Freebox/vd-dir", types.VirtualDiskInfo{Type: types.QCow2Disk, VirtualSize: 1024})
		_, err = fake.GetVirtualDiskInfo(ctx, "/Freebox/vd-dir")
		Expect(errors.Is(err, client.ErrPathNotFound)).To(BeTrue())

		fake.SeedVirtualDisk("/Freebox/vd-file.qcow2", types.VirtualDiskInfo{Type: types.QCow2Disk, VirtualSize: 1024})
		fake.SeedDirectory("/Freebox/vd-file.qcow2")
		_, err = fake.GetVirtualDiskInfo(ctx, "/Freebox/vd-file.qcow2")
		Expect(errors.Is(err, client.ErrPathNotFound)).To(BeTrue())

		// Extensionless archive extract onto its own source fails with FileTaskErrorSameFile
		// without overwriting or deleting the source even when DeleteArchive is true.
		fake.SeedFile("/Freebox/rawarchive", []byte("keep-archive"), "application/octet-stream")
		sameExtract, err := fake.ExtractFile(ctx, types.ExtractFilePayload{
			Src:           types.Base64Path("/Freebox/rawarchive"),
			Dst:           types.Base64Path("/Freebox"),
			Overwrite:     true,
			DeleteArchive: true,
		})
		Expect(err).NotTo(HaveOccurred())
		Expect(sameExtract.State).To(Equal(types.FileTaskStateFailed))
		Expect(sameExtract.Error).To(Equal(types.FileTaskErrorSameFile))
		f, err := fake.GetFile(ctx, "/Freebox/rawarchive")
		Expect(err).NotTo(HaveOccurred())
		Expect(io.ReadAll(f.Content)).To(Equal([]byte("keep-archive")))

		// Removing "/" clears all descendants (including virtual disks) while
		// preserving the root directory so new top-level entries stay listable.
		fake.SeedVirtualDisk("/Freebox/VMs/root-removed.qcow2", types.VirtualDiskInfo{
			Type:        types.QCow2Disk,
			VirtualSize: 4096,
			ActualSize:  1024,
		})
		rmRoot, err := fake.RemoveFiles(ctx, []string{"/"})
		Expect(err).NotTo(HaveOccurred())
		Expect(rmRoot.State).To(Equal(types.FileTaskStateDone))
		_, err = fake.GetFileInfo(ctx, "/Freebox/rawarchive")
		Expect(err).To(Equal(client.ErrPathNotFound))
		_, err = fake.GetVirtualDiskInfo(ctx, "/Freebox/VMs/root-removed.qcow2")
		Expect(errors.Is(err, client.ErrPathNotFound)).To(BeTrue())

		createdTop, err := fake.CreateDirectory(ctx, "/", "new")
		Expect(err).NotTo(HaveOccurred())
		Expect(createdTop).To(Equal("/new"))

		var topNames []string
		for info, listErr := range fake.ListFiles(ctx, "/") {
			Expect(listErr).NotTo(HaveOccurred())
			topNames = append(topNames, info.Name)
		}
		Expect(topNames).To(Equal([]string{"new"}))
	})

	It("handles overlapping multi-source MoveFiles and CopyFiles without panicking or clobbering results", func(ctx SpecContext) {
		// (a) Parent + child in one MoveFiles: [parent, child] rejects cleanly without nil-deref
		// and rolls back so all sources stay intact.
		fake.SeedFile("/Freebox/dir/child.txt", []byte("child-data"), "text/plain")
		fake.SeedDirectory("/Freebox/dst")

		moveParentChild, err := fake.MoveFiles(
			ctx,
			[]string{"/Freebox/dir", "/Freebox/dir/child.txt"},
			"/Freebox/dst",
			types.FileMoveModeOverwrite,
		)
		Expect(err).NotTo(HaveOccurred())
		Expect(moveParentChild.State).To(Equal(types.FileTaskStateFailed))
		Expect(moveParentChild.Error).To(Equal(types.FileTaskErrorFileNotFound))

		// Sources are preserved and destination was rolled back cleanly.
		srcChild, err := fake.GetFile(ctx, "/Freebox/dir/child.txt")
		Expect(err).NotTo(HaveOccurred())
		Expect(io.ReadAll(srcChild.Content)).To(Equal([]byte("child-data")))
		_, err = fake.GetFileInfo(ctx, "/Freebox/dst/dir")
		Expect(err).To(Equal(client.ErrPathNotFound))

		// Reverse order [child, parent] moves child out, then moves remaining parent cleanly.
		moveChildParent, err := fake.MoveFiles(
			ctx,
			[]string{"/Freebox/dir/child.txt", "/Freebox/dir"},
			"/Freebox/dst",
			"",
		)
		Expect(err).NotTo(HaveOccurred())
		Expect(moveChildParent.State).To(Equal(types.FileTaskStateDone))
		movedChild, err := fake.GetFile(ctx, "/Freebox/dst/child.txt")
		Expect(err).NotTo(HaveOccurred())
		Expect(io.ReadAll(movedChild.Content)).To(Equal([]byte("child-data")))
		_, err = fake.GetFileInfo(ctx, "/Freebox/dst/dir")
		Expect(err).NotTo(HaveOccurred())
		_, err = fake.GetFileInfo(ctx, "/Freebox/dir")
		Expect(err).To(Equal(client.ErrPathNotFound))

		// (b) Parent + child in one CopyFiles succeeds without clobbering either destination.
		fake.SeedFile("/Freebox/cdir/leaf.txt", []byte("leaf-data"), "text/plain")
		fake.SeedDirectory("/Freebox/cdst")

		copyParentChild, err := fake.CopyFiles(
			ctx,
			[]string{"/Freebox/cdir", "/Freebox/cdir/leaf.txt"},
			"/Freebox/cdst",
			"",
		)
		Expect(err).NotTo(HaveOccurred())
		Expect(copyParentChild.State).To(Equal(types.FileTaskStateDone))
		f1, err := fake.GetFile(ctx, "/Freebox/cdst/cdir/leaf.txt")
		Expect(err).NotTo(HaveOccurred())
		Expect(io.ReadAll(f1.Content)).To(Equal([]byte("leaf-data")))
		f2, err := fake.GetFile(ctx, "/Freebox/cdst/leaf.txt")
		Expect(err).NotTo(HaveOccurred())
		Expect(io.ReadAll(f2.Content)).To(Equal([]byte("leaf-data")))

		// (c) Overlapping sources across directories sharing the same basename.
		fake.SeedFile("/Freebox/a/shared.txt", []byte("from-a"), "text/plain")
		fake.SeedFile("/Freebox/b/shared.txt", []byte("from-b"), "text/plain")
		fake.SeedDirectory("/Freebox/merge")

		// Empty mode fails with per-method destination conflict and rolls back both sources & dest.
		_, err = fake.MoveFiles(ctx, []string{"/Freebox/a/shared.txt", "/Freebox/b/shared.txt"}, "/Freebox/merge", "")
		Expect(errors.Is(err, client.ErrDestinationConflict)).To(BeTrue())
		_, err = fake.GetFileInfo(ctx, "/Freebox/a/shared.txt")
		Expect(err).NotTo(HaveOccurred())
		_, err = fake.GetFileInfo(ctx, "/Freebox/b/shared.txt")
		Expect(err).NotTo(HaveOccurred())
		_, err = fake.GetFileInfo(ctx, "/Freebox/merge/shared.txt")
		Expect(err).To(Equal(client.ErrPathNotFound))

		var apiErr *client.APIError
		_, err = fake.CopyFiles(ctx, []string{"/Freebox/a/shared.txt", "/Freebox/b/shared.txt"}, "/Freebox/merge", "")
		Expect(errors.Is(err, client.ErrDestinationConflict)).To(BeFalse())
		Expect(errors.As(err, &apiErr)).To(BeTrue())
		Expect(apiErr.Code).To(Equal("destination_conflict"))
		_, err = fake.GetFileInfo(ctx, "/Freebox/merge/shared.txt")
		Expect(err).To(Equal(client.ErrPathNotFound))

		// Skip mode preserves first transfer's result and skips the colliding second transfer.
		skipCopy, err := fake.CopyFiles(
			ctx,
			[]string{"/Freebox/a/shared.txt", "/Freebox/b/shared.txt"},
			"/Freebox/merge",
			types.FileCopyModeSkip,
		)
		Expect(err).NotTo(HaveOccurred())
		Expect(skipCopy.State).To(Equal(types.FileTaskStateDone))
		kept, err := fake.GetFile(ctx, "/Freebox/merge/shared.txt")
		Expect(err).NotTo(HaveOccurred())
		Expect(io.ReadAll(kept.Content)).To(Equal([]byte("from-a")))

		// Both mode preserves both colliding sources without clobbering.
		fake.SeedDirectory("/Freebox/merge-both")
		bothCopy, err := fake.CopyFiles(
			ctx,
			[]string{"/Freebox/a/shared.txt", "/Freebox/b/shared.txt"},
			"/Freebox/merge-both",
			types.FileCopyModeBoth,
		)
		Expect(err).NotTo(HaveOccurred())
		Expect(bothCopy.State).To(Equal(types.FileTaskStateDone))
		firstFile, err := fake.GetFile(ctx, "/Freebox/merge-both/shared.txt")
		Expect(err).NotTo(HaveOccurred())
		Expect(io.ReadAll(firstFile.Content)).To(Equal([]byte("from-a")))
		secondFile, err := fake.GetFile(ctx, "/Freebox/merge-both/shared_copy.txt")
		Expect(err).NotTo(HaveOccurred())
		Expect(io.ReadAll(secondFile.Content)).To(Equal([]byte("from-b")))

		// Earlier destination overlapping a later source rejects cleanly and preserves all sources.
		fake.SeedFile("/Freebox/src1/sub/file.txt", []byte("from-src1"), "text/plain")
		fake.SeedFile("/Freebox/src2/sub/file.txt", []byte("from-src2"), "text/plain")
		overlapTask, err := fake.CopyFiles(
			ctx,
			[]string{"/Freebox/src1/sub", "/Freebox/src2/sub/file.txt"},
			"/Freebox/src2",
			types.FileCopyModeOverwrite,
		)
		Expect(err).NotTo(HaveOccurred())
		Expect(overlapTask.State).To(Equal(types.FileTaskStateFailed))
		Expect(overlapTask.Error).To(Equal(types.FileTaskErrorCopyIntoItself))
		intact, err := fake.GetFile(ctx, "/Freebox/src2/sub/file.txt")
		Expect(err).NotTo(HaveOccurred())
		Expect(io.ReadAll(intact.Content)).To(Equal([]byte("from-src2")))

		// Same-basename parent + child pair under Overwrite rejects destination
		// self-collision cleanly with atomic rollback for both CopyFiles and MoveFiles.
		fake.SeedFile("/Freebox/same/same", []byte("child-same"), "text/plain")
		fake.SeedDirectory("/Freebox/same-dst")

		var copyCollideErr *client.APIError
		_, err = fake.CopyFiles(
			ctx,
			[]string{"/Freebox/same", "/Freebox/same/same"},
			"/Freebox/same-dst",
			types.FileCopyModeOverwrite,
		)
		Expect(errors.Is(err, client.ErrDestinationConflict)).To(BeFalse())
		Expect(errors.As(err, &copyCollideErr)).To(BeTrue())
		Expect(copyCollideErr.Code).To(Equal("destination_conflict"))
		_, err = fake.GetFileInfo(ctx, "/Freebox/same-dst/same")
		Expect(err).To(Equal(client.ErrPathNotFound))
		sameOrig, err := fake.GetFile(ctx, "/Freebox/same/same")
		Expect(err).NotTo(HaveOccurred())
		Expect(io.ReadAll(sameOrig.Content)).To(Equal([]byte("child-same")))

		_, err = fake.MoveFiles(
			ctx,
			[]string{"/Freebox/same/same", "/Freebox/same"},
			"/Freebox/same-dst",
			types.FileMoveModeOverwrite,
		)
		Expect(errors.Is(err, client.ErrDestinationConflict)).To(BeTrue())
		_, err = fake.GetFileInfo(ctx, "/Freebox/same-dst/same")
		Expect(err).To(Equal(client.ErrPathNotFound))
		sameStill, err := fake.GetFile(ctx, "/Freebox/same/same")
		Expect(err).NotTo(HaveOccurred())
		Expect(io.ReadAll(sameStill.Content)).To(Equal([]byte("child-same")))

		_, err = fake.MoveFiles(
			ctx,
			[]string{"/Freebox/same", "/Freebox/same/same"},
			"/Freebox/same-dst",
			types.FileMoveModeOverwrite,
		)
		Expect(errors.Is(err, client.ErrDestinationConflict)).To(BeTrue())
		_, err = fake.GetFileInfo(ctx, "/Freebox/same-dst/same")
		Expect(err).To(Equal(client.ErrPathNotFound))
		_, err = fake.GetFileInfo(ctx, "/Freebox/same")
		Expect(err).NotTo(HaveOccurred())
		sameAfter, err := fake.GetFile(ctx, "/Freebox/same/same")
		Expect(err).NotTo(HaveOccurred())
		Expect(io.ReadAll(sameAfter.Content)).To(Equal([]byte("child-same")))
	})

	It("handles multi-source Recent mode per live staged destination mtime in both orders", func(ctx SpecContext) {
		newRecentFake := func(aTime, bTime, dstTime int64) *clientfake.Fake {
			now := time.Unix(aTime, 0).UTC()
			f := clientfake.New(clientfake.WithClock(func() time.Time { return now }))
			f.SeedFile("/Freebox/a/shared.txt", []byte("from-a"), "text/plain")
			now = time.Unix(bTime, 0).UTC()
			f.SeedFile("/Freebox/b/shared.txt", []byte("from-b"), "text/plain")
			now = time.Unix(dstTime, 0).UTC()
			f.SeedFile("/Freebox/dst/shared.txt", []byte("existing-dst"), "text/plain")

			return f
		}

		// Straddling mtimes (a=10, b=30, dst=20): both source orders succeed; newer lands, older skipped.
		for _, sources := range [][]string{
			{"/Freebox/a/shared.txt", "/Freebox/b/shared.txt"},
			{"/Freebox/b/shared.txt", "/Freebox/a/shared.txt"},
		} {
			mvFake := newRecentFake(10, 30, 20)
			task, err := mvFake.MoveFiles(ctx, sources, "/Freebox/dst", types.FileMoveModeRecent)
			Expect(err).NotTo(HaveOccurred())
			Expect(task.State).To(Equal(types.FileTaskStateDone))

			dstFile, err := mvFake.GetFile(ctx, "/Freebox/dst/shared.txt")
			Expect(err).NotTo(HaveOccurred())
			Expect(io.ReadAll(dstFile.Content)).To(Equal([]byte("from-b")))
			olderStill, err := mvFake.GetFile(ctx, "/Freebox/a/shared.txt")
			Expect(err).NotTo(HaveOccurred())
			Expect(io.ReadAll(olderStill.Content)).To(Equal([]byte("from-a")))
			_, err = mvFake.GetFileInfo(ctx, "/Freebox/b/shared.txt")
			Expect(err).To(Equal(client.ErrPathNotFound))

			cpFake := newRecentFake(10, 30, 20)
			cpTask, err := cpFake.CopyFiles(ctx, sources, "/Freebox/dst", types.FileCopyModeRecent)
			Expect(err).NotTo(HaveOccurred())
			Expect(cpTask.State).To(Equal(types.FileTaskStateDone))
			cpDst, err := cpFake.GetFile(ctx, "/Freebox/dst/shared.txt")
			Expect(err).NotTo(HaveOccurred())
			Expect(io.ReadAll(cpDst.Content)).To(Equal([]byte("from-b")))
			_, err = cpFake.GetFileInfo(ctx, "/Freebox/a/shared.txt")
			Expect(err).NotTo(HaveOccurred())
			_, err = cpFake.GetFileInfo(ctx, "/Freebox/b/shared.txt")
			Expect(err).NotTo(HaveOccurred())
		}

		// Both sources older than destination (a=10, b=15, dst=20): both orders skip both without conflict.
		for _, sources := range [][]string{
			{"/Freebox/a/shared.txt", "/Freebox/b/shared.txt"},
			{"/Freebox/b/shared.txt", "/Freebox/a/shared.txt"},
		} {
			oldFake := newRecentFake(10, 15, 20)
			task, err := oldFake.MoveFiles(ctx, sources, "/Freebox/dst", types.FileMoveModeRecent)
			Expect(err).NotTo(HaveOccurred())
			Expect(task.State).To(Equal(types.FileTaskStateDone))

			keptDst, err := oldFake.GetFile(ctx, "/Freebox/dst/shared.txt")
			Expect(err).NotTo(HaveOccurred())
			Expect(io.ReadAll(keptDst.Content)).To(Equal([]byte("existing-dst")))
			_, err = oldFake.GetFileInfo(ctx, "/Freebox/a/shared.txt")
			Expect(err).NotTo(HaveOccurred())
			_, err = oldFake.GetFileInfo(ctx, "/Freebox/b/shared.txt")
			Expect(err).NotTo(HaveOccurred())
		}

		// Both sources newer, descending order (a=30 then b=25, dst=20): 30 writes, live dst becomes 30, 25 skips.
		descMoveFake := newRecentFake(30, 25, 20)
		descTask, err := descMoveFake.MoveFiles(
			ctx,
			[]string{"/Freebox/a/shared.txt", "/Freebox/b/shared.txt"},
			"/Freebox/dst",
			types.FileMoveModeRecent,
		)
		Expect(err).NotTo(HaveOccurred())
		Expect(descTask.State).To(Equal(types.FileTaskStateDone))
		descDst, err := descMoveFake.GetFile(ctx, "/Freebox/dst/shared.txt")
		Expect(err).NotTo(HaveOccurred())
		Expect(io.ReadAll(descDst.Content)).To(Equal([]byte("from-a")))
		_, err = descMoveFake.GetFileInfo(ctx, "/Freebox/a/shared.txt")
		Expect(err).To(Equal(client.ErrPathNotFound))
		descSkipped, err := descMoveFake.GetFile(ctx, "/Freebox/b/shared.txt")
		Expect(err).NotTo(HaveOccurred())
		Expect(io.ReadAll(descSkipped.Content)).To(Equal([]byte("from-b")))

		descCopyFake := newRecentFake(30, 25, 20)
		descCopyTask, err := descCopyFake.CopyFiles(
			ctx,
			[]string{"/Freebox/a/shared.txt", "/Freebox/b/shared.txt"},
			"/Freebox/dst",
			types.FileCopyModeRecent,
		)
		Expect(err).NotTo(HaveOccurred())
		Expect(descCopyTask.State).To(Equal(types.FileTaskStateDone))
		descCopyDst, err := descCopyFake.GetFile(ctx, "/Freebox/dst/shared.txt")
		Expect(err).NotTo(HaveOccurred())
		Expect(io.ReadAll(descCopyDst.Content)).To(Equal([]byte("from-a")))
		_, err = descCopyFake.GetFileInfo(ctx, "/Freebox/a/shared.txt")
		Expect(err).NotTo(HaveOccurred())
		_, err = descCopyFake.GetFileInfo(ctx, "/Freebox/b/shared.txt")
		Expect(err).NotTo(HaveOccurred())

		// Both sources newer, ascending order (a=25 then b=30, dst=20): both would write -> method-specific conflict + rollback.
		ascFake := newRecentFake(25, 30, 20)
		_, err = ascFake.MoveFiles(
			ctx,
			[]string{"/Freebox/a/shared.txt", "/Freebox/b/shared.txt"},
			"/Freebox/dst",
			types.FileMoveModeRecent,
		)
		Expect(errors.Is(err, client.ErrDestinationConflict)).To(BeTrue())

		_, err = ascFake.CopyFiles(
			ctx,
			[]string{"/Freebox/a/shared.txt", "/Freebox/b/shared.txt"},
			"/Freebox/dst",
			types.FileCopyModeRecent,
		)
		Expect(err).To(HaveOccurred())
		Expect(errors.Is(err, client.ErrDestinationConflict)).To(BeFalse())
		var copyErr *client.APIError
		Expect(errors.As(err, &copyErr)).To(BeTrue())
		Expect(copyErr.Code).To(Equal("destination_conflict"))

		baseDst, err := ascFake.GetFile(ctx, "/Freebox/dst/shared.txt")
		Expect(err).NotTo(HaveOccurred())
		Expect(io.ReadAll(baseDst.Content)).To(Equal([]byte("existing-dst")))
		_, err = ascFake.GetFileInfo(ctx, "/Freebox/a/shared.txt")
		Expect(err).NotTo(HaveOccurred())
		_, err = ascFake.GetFileInfo(ctx, "/Freebox/b/shared.txt")
		Expect(err).NotTo(HaveOccurred())
	})

	It("never lists dot or dot-dot entries while preserving dotfiles in ListFiles", func(ctx SpecContext) {
		fake.SeedDirectory("/Freebox/dots")
		fake.SeedFile("/Freebox/dots/.thumbs", []byte("thumb"), "application/octet-stream")
		fake.SeedFile("/Freebox/dots/.hidden", []byte("secret"), "text/plain")
		fake.SeedFile("/Freebox/dots/..foo", []byte("two-dots"), "text/plain")
		fake.SeedFile("/Freebox/dots/a..b", []byte("mid-dots"), "text/plain")
		fake.SeedFile("/Freebox/dots/notes.txt", []byte("hello"), "text/plain")

		// Seeding "." or ".." must be a no-op: neither clobbering existing directories
		// nor creating normalized target directories or virtual disks at absent paths.
		fake.SeedFile("/Freebox/dots/.", []byte("clobber-self"), "text/plain")
		fake.SeedFile("/Freebox/dots/..", []byte("clobber-parent"), "text/plain")
		fake.SeedDirectory("/Freebox/dots/.")
		fake.SeedDirectory("/Freebox/dots/..")
		fake.SeedDirectory("/Freebox/dots/ghost-dir/.")
		fake.SeedDirectory("/Freebox/dots/ghost-parent/sub/..")
		fake.SeedVirtualDisk("/Freebox/dots/ghost-disk/.", types.VirtualDiskInfo{
			Type:        types.QCow2Disk,
			VirtualSize: 4096,
		})
		fake.SeedVirtualDisk("/Freebox/dots/ghost-disk-parent/sub/..", types.VirtualDiskInfo{
			Type:        types.QCow2Disk,
			VirtualSize: 4096,
		})

		for _, absentPath := range []string{
			"/Freebox/dots/ghost-dir",
			"/Freebox/dots/ghost-parent",
			"/Freebox/dots/ghost-disk",
			"/Freebox/dots/ghost-disk-parent",
		} {
			_, err := fake.GetFileInfo(ctx, absentPath)
			Expect(errors.Is(err, client.ErrPathNotFound)).To(BeTrue())
		}
		for _, absentDisk := range []string{
			"/Freebox/dots/ghost-disk",
			"/Freebox/dots/ghost-disk-parent",
		} {
			_, err := fake.GetVirtualDiskInfo(ctx, absentDisk)
			Expect(errors.Is(err, client.ErrPathNotFound)).To(BeTrue())
		}

		// Creating "." or ".." via CreateDirectory must be rejected with ErrDestinationConflict,
		// while a real dot-prefixed directory succeeds and is listed.
		_, err := fake.CreateDirectory(ctx, "/Freebox/dots", ".")
		Expect(errors.Is(err, client.ErrDestinationConflict)).To(BeTrue())
		_, err = fake.CreateDirectory(ctx, "/Freebox/dots", "..")
		Expect(errors.Is(err, client.ErrDestinationConflict)).To(BeTrue())
		_, err = fake.CreateDirectory(ctx, "/Freebox/missing", ".")
		Expect(errors.Is(err, client.ErrPathNotFound)).To(BeTrue())

		dotDirPath, err := fake.CreateDirectory(ctx, "/Freebox/dots", ".fbxgrabberd")
		Expect(err).NotTo(HaveOccurred())
		Expect(dotDirPath).To(Equal("/Freebox/dots/.fbxgrabberd"))

		var (
			names  []string
			hidden = map[string]bool{}
		)
		for info, listErr := range fake.ListFiles(ctx, "/Freebox/dots") {
			Expect(listErr).NotTo(HaveOccurred())
			names = append(names, info.Name)
			hidden[info.Name] = info.Hidden
		}

		Expect(names).To(Equal([]string{
			"..foo",
			".fbxgrabberd",
			".hidden",
			".thumbs",
			"a..b",
			"notes.txt",
		}))
		Expect(names).NotTo(ContainElement("."))
		Expect(names).NotTo(ContainElement(".."))
		Expect(hidden["..foo"]).To(BeTrue())
		Expect(hidden[".fbxgrabberd"]).To(BeTrue())
		Expect(hidden[".hidden"]).To(BeTrue())
		Expect(hidden[".thumbs"]).To(BeTrue())
		Expect(hidden["a..b"]).To(BeFalse())
		Expect(hidden["notes.txt"]).To(BeFalse())
	})
})

type cancelOnErrCallContext struct {
	context.Context
	calls    atomic.Int32
	cancelAt int32
}

func (c *cancelOnErrCallContext) Err() error {
	if c.calls.Add(1) >= c.cancelAt {
		return context.Canceled
	}

	return c.Context.Err()
}
