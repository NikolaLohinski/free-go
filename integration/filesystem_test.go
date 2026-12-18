//go:build integration

package integration_test

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"

	"github.com/nikolalohinski/free-go/client"
	"github.com/nikolalohinski/free-go/types"
	"github.com/onsi/ginkgo/v2"
	"github.com/onsi/gomega"
	"github.com/onsi/gomega/gstruct"
)

var _ = ginkgo.Describe("filesystem scenarios", ginkgo.Label("mutating", "own-resources"), func() {
	var (
		fbClient  client.Client
		directory string
		filename  string
		filePath  string
		content   []byte
	)

	ginkgo.BeforeEach(func(ctx ginkgo.SpecContext) {
		requireWriteOptIn()
		expectNoLeakedGoroutines()

		var permissions types.Permissions
		fbClient, permissions = newAuthenticatedClient(ctx)
		requirePermission(permissions.Explorer, "explorer")

		directory = createScratchDirectory(ctx, fbClient, "fs")
		filename = uniqueTestName("file") + ".txt"
		filePath = directory + "/" + filename
		content = []byte(filename + "\n")

		uploadFile(ctx, fbClient, directory, filename, content)
	})

	ginkgo.Context("listing and reading files", func() {
		ginkgo.It("should list the scratch directory and download the file content", func(ctx ginkgo.SpecContext) {
			files, err := listFiles(ctx, fbClient, directory)
			gomega.Expect(err).ToNot(gomega.HaveOccurred())
			gomega.Expect(files).To(gomega.ContainElement(gstruct.MatchFields(gstruct.IgnoreExtras, gstruct.Fields{
				"Name":      gomega.Equal(filename),
				"Type":      gomega.Equal(types.FileTypeFile),
				"SizeBytes": gomega.BeEquivalentTo(len(content)),
			})))

			file, err := fbClient.GetFile(ctx, filePath)
			gomega.Expect(err).ToNot(gomega.HaveOccurred())
			gomega.Expect(file.FileName).To(gomega.Equal(filename))
			gomega.Expect(io.ReadAll(file.Content)).To(gomega.Equal(content))
		})

		ginkgo.It("should list every file of the scratch directory", func(ctx ginkgo.SpecContext) {
			expected := []string{filename}
			for _, suffix := range []string{"list-2", "list-3"} {
				name := uniqueTestName(suffix) + ".txt"
				uploadFile(ctx, fbClient, directory, name, []byte(name+"\n"))
				expected = append(expected, name)
			}

			files, err := listFiles(ctx, fbClient, directory)
			gomega.Expect(err).ToNot(gomega.HaveOccurred(), fmt.Sprintf("failed to list %q", directory))
			names := make([]string, 0, len(files))
			for _, file := range files {
				names = append(names, file.Name)
			}
			gomega.Expect(names).To(gomega.ConsistOf(expected))
		})

		ginkgo.It("should return ErrPathNotFound when listing a missing directory", func(ctx ginkgo.SpecContext) {
			_, err := listFiles(ctx, fbClient, directory+"/"+uniqueTestName("missing"))
			gomega.Expect(err).To(gomega.MatchError(client.ErrPathNotFound))
		})
	})

	ginkgo.Context("hashing a file", func() {
		ginkgo.It("should compute the SHA-256 of the file", func(ctx ginkgo.SpecContext) {
			task, err := fbClient.AddHashFileTask(ctx, types.HashPayload{
				HashType: types.HashTypeSHA256,
				Path:     types.Base64Path(filePath),
			})
			gomega.Expect(err).ToNot(gomega.HaveOccurred())
			deferDeleteFileSystemTask(fbClient, task.ID)

			gomega.Expect(task.Type).To(gomega.Equal(types.FileTaskTypeHash))
			waitForSuccessfulFileSystemTask(ctx, fbClient, task.ID)

			expected := sha256.Sum256(content)
			hash, err := fbClient.GetHashResult(ctx, task.ID)
			gomega.Expect(err).ToNot(gomega.HaveOccurred())
			gomega.Expect(hash).To(gomega.Equal(hex.EncodeToString(expected[:])))
		})
	})

	ginkgo.Context("copying, moving and removing files", func() {
		ginkgo.It("should copy then move the file into new directories and remove the copy", func(ctx ginkgo.SpecContext) {
			// Both child paths are computed up front and checked against what
			// the Freebox returns, so the copy, the move and the removal all
			// target a path this spec created.
			copyDirectoryName := uniqueTestName("copy")
			copyDirectory := createChildDirectory(ctx, fbClient, directory, copyDirectoryName)
			copiedPath := copyDirectory + "/" + filename

			_, err := fbClient.CreateDirectory(ctx, directory, copyDirectoryName)
			gomega.Expect(err).To(gomega.MatchError(client.ErrDestinationConflict))

			moveDirectory := createChildDirectory(ctx, fbClient, directory, uniqueTestName("move"))
			movedPath := moveDirectory + "/" + filename

			copyTask, err := fbClient.CopyFiles(ctx, []string{filePath}, copyDirectory, types.FileCopyModeOverwrite)
			gomega.Expect(err).ToNot(gomega.HaveOccurred())
			deferDeleteFileSystemTask(fbClient, copyTask.ID)

			gomega.Expect(copyTask.Type).To(gomega.Equal(types.FileTaskTypeCopy))
			waitForSuccessfulFileSystemTask(ctx, fbClient, copyTask.ID)

			copied, err := fbClient.GetFileInfo(ctx, copiedPath)
			gomega.Expect(err).ToNot(gomega.HaveOccurred())
			gomega.Expect(copied.SizeBytes).To(gomega.BeEquivalentTo(len(content)))

			moveTask, err := fbClient.MoveFiles(ctx, []string{filePath}, moveDirectory, types.FileMoveModeOverwrite)
			gomega.Expect(err).ToNot(gomega.HaveOccurred())
			deferDeleteFileSystemTask(fbClient, moveTask.ID)

			gomega.Expect(moveTask.Type).To(gomega.Equal(types.FileTaskTypeMove))
			waitForSuccessfulFileSystemTask(ctx, fbClient, moveTask.ID)

			_, err = fbClient.GetFileInfo(ctx, filePath)
			gomega.Expect(err).To(gomega.MatchError(client.ErrPathNotFound))

			_, err = fbClient.GetFileInfo(ctx, movedPath)
			gomega.Expect(err).ToNot(gomega.HaveOccurred())

			removeTask, err := fbClient.RemoveFiles(ctx, []string{copiedPath})
			gomega.Expect(err).ToNot(gomega.HaveOccurred())
			deferDeleteFileSystemTask(fbClient, removeTask.ID)

			gomega.Expect(removeTask.Type).To(gomega.Equal(types.FileTaskTypeRemove))
			waitForSuccessfulFileSystemTask(ctx, fbClient, removeTask.ID)

			_, err = fbClient.GetFileInfo(ctx, copiedPath)
			gomega.Expect(err).To(gomega.MatchError(client.ErrPathNotFound))
		})
	})

	ginkgo.Context("managing filesystem tasks", func() {
		ginkgo.It("should list, read and delete a task", func(ctx ginkgo.SpecContext) {
			task, err := fbClient.AddHashFileTask(ctx, types.HashPayload{
				HashType: types.HashTypeMD5,
				Path:     types.Base64Path(filePath),
			})
			gomega.Expect(err).ToNot(gomega.HaveOccurred())
			deferDeleteFileSystemTask(fbClient, task.ID)

			tasks, err := fbClient.ListFileSystemTasks(ctx)
			gomega.Expect(err).ToNot(gomega.HaveOccurred())
			gomega.Expect(tasks).To(gomega.ContainElement(gomega.HaveField("ID", task.ID)))

			waitForSuccessfulFileSystemTask(ctx, fbClient, task.ID)

			read, err := fbClient.GetFileSystemTask(ctx, task.ID)
			gomega.Expect(err).ToNot(gomega.HaveOccurred())
			gomega.Expect(read).To(gstruct.MatchFields(gstruct.IgnoreExtras, gstruct.Fields{
				"ID":    gomega.Equal(task.ID),
				"Type":  gomega.Equal(types.FileTaskTypeHash),
				"State": gomega.Equal(types.FileTaskStateDone),
			}))

			gomega.Expect(fbClient.DeleteFileSystemTask(ctx, task.ID)).To(gomega.Succeed())

			_, err = fbClient.GetFileSystemTask(ctx, task.ID)
			gomega.Expect(err).To(gomega.MatchError(client.ErrTaskNotFound))
		})

		ginkgo.It("should pause and resume a running task", func(ctx ginkgo.SpecContext) {
			// Large enough for the hash to still be running when the pause
			// request reaches the Freebox.
			largeName := uniqueTestName("large") + ".bin"
			uploadZeroFile(ctx, fbClient, directory, largeName, largeFileSize)

			task, err := fbClient.AddHashFileTask(ctx, types.HashPayload{
				HashType: types.HashTypeSHA512,
				Path:     types.Base64Path(directory + "/" + largeName),
			})
			gomega.Expect(err).ToNot(gomega.HaveOccurred())
			deferDeleteFileSystemTask(fbClient, task.ID)

			paused, err := fbClient.UpdateFileSystemTask(ctx, task.ID, types.FileSytemTaskUpdate{
				State: types.FileTaskStatePaused,
			})
			gomega.Expect(err).ToNot(gomega.HaveOccurred())
			gomega.Expect(paused.ID).To(gomega.Equal(task.ID))

			if paused.State == types.FileTaskStateDone {
				ginkgo.Skip(fmt.Sprintf("hashing %d bytes finished before the pause request was handled: pause and resume were not exercised", largeFileSize))
			}

			reread, err := fbClient.GetFileSystemTask(ctx, task.ID)
			gomega.Expect(err).ToNot(gomega.HaveOccurred())
			gomega.Expect(reread.State).To(gomega.Equal(types.FileTaskStatePaused))

			resumed, err := fbClient.UpdateFileSystemTask(ctx, task.ID, types.FileSytemTaskUpdate{
				State: types.FileTaskStateRunning,
			})
			gomega.Expect(err).ToNot(gomega.HaveOccurred())
			gomega.Expect(resumed.State).ToNot(gomega.Equal(types.FileTaskStatePaused))

			waitForSuccessfulFileSystemTask(ctx, fbClient, task.ID)
		})
	})
})

// largeFileSize is the size of the file hashed by the pause and resume spec.
const largeFileSize = 128 << 20

// uploadZeroFile uploads size zero bytes to directory/filename in chunks of
// 1 MiB. The file lives in a scratch directory removed after the spec.
func uploadZeroFile(ctx context.Context, fbClient client.Client, directory, filename string, size int) {
	ginkgo.GinkgoHelper()

	writer, shutdown, _ := startUpload(ctx, fbClient, directory, filename, size)

	chunk := make([]byte, 1<<20)
	for remaining := size; remaining > 0; remaining -= len(chunk) {
		if remaining < len(chunk) {
			chunk = chunk[:remaining]
		}

		gomega.Expect(writeUpload(ctx, writer, chunk)).To(gomega.Succeed())
	}

	gomega.Expect(shutdown(ctx)).To(gomega.Succeed())
}
