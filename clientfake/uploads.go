package clientfake

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"sort"

	"github.com/nikolalohinski/free-go/client"
	"github.com/nikolalohinski/free-go/types"
)

type uploadEntry struct {
	task      types.UploadTask
	targetKey string
	force     string
}

type uploadWriter struct {
	fake      *Fake
	taskID    int64
	targetKey string
	filename  string
	force     string
	buf       bytes.Buffer
	closed    bool
	oversized bool
}

func uploadConflictErr(message string) error {
	return fmt.Errorf("start confirmation: %w", &types.WebSocketResponseError{
		ErrorCode: "conflict",
		Message:   message,
	})
}

func (w *uploadWriter) Write(chunk []byte) (int, error) {
	now := w.fake.now().UTC()

	w.fake.mu.Lock()
	defer w.fake.mu.Unlock()

	if w.closed {
		return 0, io.ErrClosedPipe
	}

	entry, ok := w.fake.uploadTasks[w.taskID]
	if !ok {
		return 0, client.ErrTaskNotFound
	}

	if entry.task.Status != types.UploadTaskStatusInProgress {
		return 0, fmt.Errorf("upload task %d is %q", w.taskID, entry.task.Status)
	}

	// Reject any write that would exceed the declared upload size without
	// advancing the written counter or buffering bytes. In the real client
	// (client/file_upload.go), ChunkWriter.Write advances w.written only by
	// what the box accepted and returns io.ErrShortWrite when written !=
	// len(data). Note a real-client caveat: a caller ignoring io.ErrShortWrite
	// on a partial acceptance could still reach w.written == w.expected and
	// finalize a truncated upload; the fake intentionally refuses the entire
	// oversized write without advancing Uploaded so Close() always takes the
	// cancel branch and never publishes a truncated file.
	if entry.task.Uploaded+int64(len(chunk)) > entry.task.Size {
		w.oversized = true
		entry.task.LastUpdate = types.Timestamp{Time: now}

		return 0, io.ErrShortWrite
	}

	written, err := w.buf.Write(chunk)
	entry.task.Uploaded += int64(written)
	entry.task.LastUpdate = types.Timestamp{Time: now}

	if err != nil {
		return written, fmt.Errorf("buffer upload task %d bytes: %w", w.taskID, err)
	}

	return written, nil
}

func (w *uploadWriter) Close() error {
	now := w.fake.now().UTC()
	modTime := unixUint64(now)

	w.fake.mu.Lock()
	defer w.fake.mu.Unlock()

	if w.closed {
		return nil
	}

	w.closed = true

	entry, ok := w.fake.uploadTasks[w.taskID]
	if !ok || entry.task.Status != types.UploadTaskStatusInProgress {
		return nil
	}

	entry.task.LastUpdate = types.Timestamp{Time: now}

	// Mirror client/file_upload.go ChunkWriter.Close: finalize only when
	// written == expected (and no oversized write occurred); otherwise cancel
	// without publishing any file.
	if w.oversized || entry.task.Uploaded != entry.task.Size {
		entry.task.Status = types.UploadTaskStatusCancelled

		return nil
	}

	if w.force == string(types.FileUploadStartActionForceMissing) {
		if _, exists := w.fake.fsEntries[w.targetKey]; exists {
			entry.task.Status = types.UploadTaskStatusConflict

			return uploadConflictErr("destination already exists")
		}
	}

	contentType := detectContentType(w.filename)
	if err := w.fake.writeFileAtLocked(w.targetKey, w.buf.Bytes(), contentType, modTime, false); err != nil {
		entry.task.Status = types.UploadTaskStatusFailed

		return fmt.Errorf("finalize upload: %w", err)
	}

	entry.task.Status = types.UploadTaskStatusDone

	return nil
}

func (f *Fake) validateUploadDestLocked(targetKey, force string) error {
	if targetKey == "" {
		return uploadConflictErr("destination is a directory")
	}

	if f.hasFileAncestorLocked(targetKey) {
		return fmt.Errorf("start confirmation: %w", &types.WebSocketResponseError{
			ErrorCode: "not_a_dir",
			Message:   "parent path is not a directory",
		})
	}

	if existing, exists := f.fsEntries[targetKey]; exists {
		if existing.isDir {
			return uploadConflictErr("destination is a directory")
		}

		if force == string(types.FileUploadStartActionForceMissing) {
			return uploadConflictErr("destination already exists")
		}
	}

	if force == string(types.FileUploadStartActionForceMissing) && f.hasInProgressUploadLocked(targetKey) {
		return uploadConflictErr("upload already in progress for destination")
	}

	return nil
}

func (f *Fake) hasInProgressUploadLocked(targetKey string) bool {
	for _, entry := range f.uploadTasks {
		if entry.targetKey == targetKey && entry.task.Status == types.UploadTaskStatusInProgress {
			return true
		}
	}

	return false
}

func validateUploadStartInput(input types.FileUploadStartActionInput) error {
	if input.Size < 0 {
		return fmt.Errorf("start confirmation: %w", &types.WebSocketResponseError{
			ErrorCode: "invalid_size",
			Message:   "upload size must be non-negative",
		})
	}

	switch input.Force {
	case "", types.FileUploadStartActionForceOverwrite, types.FileUploadStartActionForceMissing:
		return nil
	case types.FileUploadStartActionForceResume:
		return fmt.Errorf("start confirmation: %w", &types.WebSocketResponseError{
			ErrorCode: "unsupported",
			Message:   "upload resume is not supported",
		})
	default:
		return fmt.Errorf("start confirmation: %w", &types.WebSocketResponseError{
			ErrorCode: "invalid_arg",
			Message:   fmt.Sprintf("unsupported upload force mode %q", input.Force),
		})
	}
}

// FileUploadStart initiates an in-memory file upload and returns a writer and
// upload task ID. It mirrors client/file_upload.go: conflicts return a wrapped
// *types.WebSocketResponseError with ErrorCode "conflict" (including competing
// in-progress ForceMissing uploads), ForceResume is rejected as unsupported,
// oversized writes return io.ErrShortWrite without advancing Uploaded, and the
// file is published on Close only when Uploaded == Size.
func (f *Fake) FileUploadStart(
	ctx context.Context,
	input types.FileUploadStartActionInput,
) (io.WriteCloser, int64, error) {
	if err := f.checkError(ctx, "FileUploadStart"); err != nil {
		return nil, 0, err
	}

	if err := validateUploadStartInput(input); err != nil {
		return nil, 0, err
	}

	now := f.now().UTC()

	f.mu.Lock()
	defer f.mu.Unlock()

	targetKey := joinFSKey(string(input.Dirname), input.Filename)
	if err := f.validateUploadDestLocked(targetKey, string(input.Force)); err != nil {
		return nil, 0, err
	}

	f.nextUploadID++
	taskID := f.nextUploadID

	task := types.UploadTask{
		ID:         taskID,
		Size:       int64(input.Size),
		Uploaded:   0,
		Status:     types.UploadTaskStatusInProgress,
		StartDate:  types.Timestamp{Time: now},
		LastUpdate: types.Timestamp{Time: now},
		UploadName: input.Filename,
		Dirname:    string(input.Dirname),
	}

	f.uploadTasks[taskID] = &uploadEntry{
		task:      task,
		targetKey: targetKey,
		force:     string(input.Force),
	}

	writer := &uploadWriter{
		fake:      f,
		taskID:    taskID,
		targetKey: targetKey,
		filename:  input.Filename,
		force:     string(input.Force),
	}

	return writer, taskID, nil
}

// GetUploadTask returns the upload task for identifier, or
// client.ErrTaskNotFound if it does not exist.
func (f *Fake) GetUploadTask(ctx context.Context, identifier int64) (types.UploadTask, error) {
	if err := f.checkError(ctx, "GetUploadTask"); err != nil {
		return types.UploadTask{}, err
	}

	f.mu.RLock()
	defer f.mu.RUnlock()

	entry, ok := f.uploadTasks[identifier]
	if !ok {
		return types.UploadTask{}, client.ErrTaskNotFound
	}

	return entry.task, nil
}

// ListUploadTasks returns all upload tasks sorted by ID.
func (f *Fake) ListUploadTasks(ctx context.Context) ([]types.UploadTask, error) {
	if err := f.checkError(ctx, "ListUploadTasks"); err != nil {
		return nil, err
	}

	f.mu.RLock()
	defer f.mu.RUnlock()

	ids := make([]int64, 0, len(f.uploadTasks))
	for id := range f.uploadTasks {
		ids = append(ids, id)
	}

	sort.Slice(ids, func(i, j int) bool { return ids[i] < ids[j] })

	result := make([]types.UploadTask, 0, len(ids))
	for _, id := range ids {
		result = append(result, f.uploadTasks[id].task)
	}

	return result, nil
}

// CancelUploadTask marks an in-progress upload task as canceled. Calling it on
// an already-completed task succeeds without error, matching Freebox cleanup
// semantics. Returns client.ErrTaskNotFound if the task does not exist.
func (f *Fake) CancelUploadTask(ctx context.Context, identifier int64) error {
	if err := f.checkError(ctx, "CancelUploadTask"); err != nil {
		return err
	}

	now := f.now().UTC()

	f.mu.Lock()
	defer f.mu.Unlock()

	entry, ok := f.uploadTasks[identifier]
	if !ok {
		return client.ErrTaskNotFound
	}

	if entry.task.Status != types.UploadTaskStatusDone {
		entry.task.Status = types.UploadTaskStatusCancelled
	}

	entry.task.LastUpdate = types.Timestamp{Time: now}

	return nil
}

// DeleteUploadTask deletes an upload task, or returns client.ErrTaskNotFound if
// it does not exist.
func (f *Fake) DeleteUploadTask(ctx context.Context, identifier int64) error {
	if err := f.checkError(ctx, "DeleteUploadTask"); err != nil {
		return err
	}

	f.mu.Lock()
	defer f.mu.Unlock()

	if _, ok := f.uploadTasks[identifier]; !ok {
		return client.ErrTaskNotFound
	}

	delete(f.uploadTasks, identifier)

	return nil
}

// CleanUploadTasks removes all upload tasks that are no longer in progress.
func (f *Fake) CleanUploadTasks(ctx context.Context) error {
	if err := f.checkError(ctx, "CleanUploadTasks"); err != nil {
		return err
	}

	f.mu.Lock()
	defer f.mu.Unlock()

	for id, entry := range f.uploadTasks {
		if entry.task.Status != types.UploadTaskStatusInProgress {
			delete(f.uploadTasks, id)
		}
	}

	return nil
}
