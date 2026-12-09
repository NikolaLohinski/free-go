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
}

type uploadWriter struct {
	fake      *Fake
	taskID    int64
	targetKey string
	filename  string
	buf       bytes.Buffer
	closed    bool
	published bool
}

func (w *uploadWriter) Write(chunk []byte) (int, error) {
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

	written, err := w.buf.Write(chunk)
	entry.task.Uploaded += int64(written)
	entry.task.LastUpdate = types.Timestamp{Time: w.fake.now().UTC()}

	if entry.task.Size > 0 && entry.task.Uploaded >= entry.task.Size && !w.published {
		entry.task.Status = types.UploadTaskStatusDone
		w.published = true
		w.fake.writeFileLocked(w.targetKey, w.buf.Bytes(), detectContentType(w.filename))
	}

	if err != nil {
		return written, fmt.Errorf("buffer upload task %d bytes: %w", w.taskID, err)
	}

	return written, nil
}

func (w *uploadWriter) Close() error {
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

	entry.task.LastUpdate = types.Timestamp{Time: w.fake.now().UTC()}

	if entry.task.Size > 0 && entry.task.Uploaded < entry.task.Size {
		entry.task.Status = types.UploadTaskStatusCancelled

		return nil
	}

	entry.task.Status = types.UploadTaskStatusDone

	if !w.published {
		w.published = true
		w.fake.writeFileLocked(w.targetKey, w.buf.Bytes(), detectContentType(w.filename))
	}

	return nil
}

// FileUploadStart initiates an in-memory file upload and returns a writer and
// upload task ID. When input.Force is FileUploadStartActionForceMissing and the
// destination already exists, client.ErrDestinationConflict is returned.
func (f *Fake) FileUploadStart(
	ctx context.Context,
	input types.FileUploadStartActionInput,
) (io.WriteCloser, int64, error) {
	if err := f.checkError(ctx, "FileUploadStart"); err != nil {
		return nil, 0, err
	}

	f.mu.Lock()
	defer f.mu.Unlock()

	targetKey := joinFSKey(string(input.Dirname), input.Filename)
	if input.Force == types.FileUploadStartActionForceMissing {
		if _, exists := f.fsEntries[targetKey]; exists {
			return nil, 0, client.ErrDestinationConflict
		}
	}

	now := f.now().UTC()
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
	}

	writer := &uploadWriter{
		fake:      f,
		taskID:    taskID,
		targetKey: targetKey,
		filename:  input.Filename,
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

	f.mu.Lock()
	defer f.mu.Unlock()

	entry, ok := f.uploadTasks[identifier]
	if !ok {
		return client.ErrTaskNotFound
	}

	if entry.task.Status != types.UploadTaskStatusDone {
		entry.task.Status = types.UploadTaskStatusCancelled
	}

	entry.task.LastUpdate = types.Timestamp{Time: f.now().UTC()}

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
