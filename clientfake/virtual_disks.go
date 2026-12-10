package clientfake

import (
	"context"
	"fmt"
	"math"

	"github.com/nikolalohinski/free-go/client"
	"github.com/nikolalohinski/free-go/types"
)

const (
	freeboxResizeOverheadBytes  = 1_024
	qcow2MinimalAllocationBytes = 196_608
)

func virtualDiskNotFoundErr() error {
	return fmt.Errorf("%w: %w", client.ErrPathNotFound, &client.APIError{
		Code:    types.DiskErrorNotFound,
		Message: "file not found",
	})
}

// GetVirtualDiskInfo returns metadata for the virtual disk at path. When the
// disk does not exist, the returned error matches both client.ErrPathNotFound
// and *client.APIError with Code == types.DiskErrorNotFound.
func (f *Fake) GetVirtualDiskInfo(ctx context.Context, rawPath string) (types.VirtualDiskInfo, error) {
	if err := f.checkError(ctx, "GetVirtualDiskInfo"); err != nil {
		return types.VirtualDiskInfo{}, err
	}

	f.mu.RLock()
	defer f.mu.RUnlock()

	key := normalizeFSKey(rawPath)
	disk, ok := f.virtualDisks[key]

	if !ok {
		return types.VirtualDiskInfo{}, virtualDiskNotFoundErr()
	}

	return disk, nil
}

// GetVirtualDiskTask returns the virtual disk task for identifier, or
// client.ErrTaskNotFound if it does not exist.
func (f *Fake) GetVirtualDiskTask(ctx context.Context, identifier int64) (types.VirtualMachineDiskTask, error) {
	if err := f.checkError(ctx, "GetVirtualDiskTask"); err != nil {
		return types.VirtualMachineDiskTask{}, err
	}

	f.mu.RLock()
	defer f.mu.RUnlock()

	task, ok := f.virtualDiskTasks[identifier]
	if !ok {
		return types.VirtualMachineDiskTask{}, client.ErrTaskNotFound
	}

	return task, nil
}

func (f *Fake) recordDiskTaskLocked(isResize bool) (int64, []*eventSubscriber, types.Event, bool) {
	f.nextDiskTaskID++
	taskID := f.nextDiskTaskID

	taskType := types.DiskTaskTypeCreate
	if isResize {
		taskType = types.DiskTaskTypeResize
	}

	f.virtualDiskTasks[taskID] = types.VirtualMachineDiskTask{
		ID:    taskID,
		Type:  taskType,
		Done:  true,
		Error: false,
	}

	desc := types.EventDescription{
		Source: types.EventSourceVMDisk,
		Name:   types.EventDiskTaskDone,
	}

	targets := f.matchingSubscribersLocked(desc)
	event, built := buildNotificationEvent(desc, types.VmDiskTask{
		ID:   int(taskID),
		Type: taskType,
		Done: true,
	})

	return taskID, targets, event, built
}

func (f *Fake) validateCreateDiskPathLocked(key string) error {
	if key == "" {
		return &client.APIError{
			Code:    string(types.DiskTaskErrorInternal),
			Message: "empty disk path",
		}
	}

	if _, exists := f.fsEntries[key]; exists {
		return &client.APIError{
			Code:    string(types.DiskTaskErrorExists),
			Message: "disk already exists",
		}
	}

	if _, exists := f.virtualDisks[key]; exists {
		return &client.APIError{
			Code:    string(types.DiskTaskErrorExists),
			Message: "disk already exists",
		}
	}

	return nil
}

// CreateVirtualDisk creates a new virtual disk file and metadata entry, records
// a completed VirtualMachineDiskTask, and emits a vm/disk_task_done event.
func (f *Fake) CreateVirtualDisk(ctx context.Context, payload types.VirtualDisksCreatePayload) (int64, error) {
	if err := f.checkError(ctx, "CreateVirtualDisk"); err != nil {
		return 0, err
	}

	if payload.Size < 0 {
		return 0, client.ErrVMDiskSizeInvalid
	}

	now := f.nowUnixUint64()

	f.mu.Lock()

	key := normalizeFSKey(string(payload.DiskPath))
	if err := f.validateCreateDiskPathLocked(key); err != nil {
		f.mu.Unlock()

		return 0, err
	}

	diskType := payload.DiskType
	if diskType == "" {
		diskType = types.QCow2Disk
	}

	actualSize := int64(qcow2MinimalAllocationBytes)
	if diskType == types.RawDisk {
		actualSize = payload.Size
	}

	if err := f.writeFileAtLocked(key, []byte("fake-virtual-disk"), "application/octet-stream", now, false); err != nil {
		f.mu.Unlock()

		return 0, fmt.Errorf("failed to POST vm/disk/create/ endpoint: %w", &client.APIError{
			Code:    string(types.DiskTaskErrorInternal),
			Message: err.Error(),
		})
	}

	f.virtualDisks[key] = types.VirtualDiskInfo{
		Type:        diskType,
		ActualSize:  actualSize,
		VirtualSize: payload.Size,
	}

	taskID, targets, event, built := f.recordDiskTaskLocked(false)

	f.mu.Unlock()

	if built {
		deliverEvent(targets, event)
	}

	return taskID, nil
}

// ResizeVirtualDisk resizes an existing virtual disk, adding the 1KB overhead
// exhibited by the Freebox API (VirtualSize = payload.NewSize + 1024), records
// a completed VirtualMachineDiskTask, and emits a vm/disk_task_done event.
// Negative sizes or sizes that would overflow int64 after adding the 1KB
// overhead return client.ErrVMDiskSizeInvalid without mutating state.
func (f *Fake) ResizeVirtualDisk(ctx context.Context, payload types.VirtualDisksResizePayload) (int64, error) {
	if err := f.checkError(ctx, "ResizeVirtualDisk"); err != nil {
		return 0, err
	}

	if payload.NewSize < 0 || payload.NewSize > math.MaxInt64-freeboxResizeOverheadBytes {
		return 0, client.ErrVMDiskSizeInvalid
	}

	f.mu.Lock()

	key := normalizeFSKey(string(payload.DiskPath))
	disk, ok := f.virtualDisks[key]

	if !ok {
		f.mu.Unlock()

		return 0, fmt.Errorf("failed to POST vm/disk/resize/ endpoint: %w", &client.APIError{
			Code:    types.DiskErrorNotFound,
			Message: "file not found",
		})
	}

	newVirtualSize := payload.NewSize + freeboxResizeOverheadBytes
	if !payload.ShrinkAllow && newVirtualSize < disk.VirtualSize {
		f.mu.Unlock()

		return 0, &client.APIError{
			Code:    string(types.DiskTaskErrorTooSmall),
			Message: "shrinking disk requires shrink_allow",
		}
	}

	disk.VirtualSize = newVirtualSize
	if disk.Type == types.RawDisk {
		disk.ActualSize = newVirtualSize
	}

	f.virtualDisks[key] = disk

	taskID, targets, event, built := f.recordDiskTaskLocked(true)

	f.mu.Unlock()

	if built {
		deliverEvent(targets, event)
	}

	return taskID, nil
}

// DeleteVirtualDiskTask removes a virtual disk task. Mirroring the real client,
// deleting a non-existent task returns an error wrapping *client.APIError with
// Code == types.DiskTaskErrorNotFound.
func (f *Fake) DeleteVirtualDiskTask(ctx context.Context, identifier int64) error {
	if err := f.checkError(ctx, "DeleteVirtualDiskTask"); err != nil {
		return err
	}

	f.mu.Lock()
	defer f.mu.Unlock()

	if _, ok := f.virtualDiskTasks[identifier]; !ok {
		return fmt.Errorf("failed to DELETE vm/disk/task/%d endpoint: %w", identifier, &client.APIError{
			Code:    types.DiskTaskErrorNotFound,
			Message: "task not found",
		})
	}

	delete(f.virtualDiskTasks, identifier)

	return nil
}
