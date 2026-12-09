package clientfake

import (
	"context"
	"fmt"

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

func (f *Fake) recordDiskTaskLocked(isResize bool) int64 {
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

	f.emitEventLocked(types.EventDescription{
		Source: types.EventSourceVMDisk,
		Name:   types.EventDiskTaskDone,
	}, types.VmDiskTask{
		ID:   int(taskID),
		Type: taskType,
		Done: true,
	})

	return taskID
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

	f.mu.Lock()
	defer f.mu.Unlock()

	key := normalizeFSKey(string(payload.DiskPath))
	if key == "" {
		return 0, &client.APIError{
			Code:    string(types.DiskTaskErrorInternal),
			Message: "empty disk path",
		}
	}

	if _, exists := f.fsEntries[key]; exists {
		return 0, &client.APIError{
			Code:    string(types.DiskTaskErrorExists),
			Message: "disk already exists",
		}
	}

	if _, exists := f.virtualDisks[key]; exists {
		return 0, &client.APIError{
			Code:    string(types.DiskTaskErrorExists),
			Message: "disk already exists",
		}
	}

	diskType := payload.DiskType
	if diskType == "" {
		diskType = types.QCow2Disk
	}

	actualSize := int64(qcow2MinimalAllocationBytes)
	if diskType == types.RawDisk {
		actualSize = payload.Size
	}

	f.writeFileLocked(key, []byte("fake-virtual-disk"), "application/octet-stream")
	f.virtualDisks[key] = types.VirtualDiskInfo{
		Type:        diskType,
		ActualSize:  actualSize,
		VirtualSize: payload.Size,
	}

	return f.recordDiskTaskLocked(false), nil
}

// ResizeVirtualDisk resizes an existing virtual disk, adding the 1KB overhead
// exhibited by the Freebox API (VirtualSize = payload.NewSize + 1024), records
// a completed VirtualMachineDiskTask, and emits a vm/disk_task_done event.
func (f *Fake) ResizeVirtualDisk(ctx context.Context, payload types.VirtualDisksResizePayload) (int64, error) {
	if err := f.checkError(ctx, "ResizeVirtualDisk"); err != nil {
		return 0, err
	}

	if payload.NewSize < 0 {
		return 0, client.ErrVMDiskSizeInvalid
	}

	f.mu.Lock()
	defer f.mu.Unlock()

	key := normalizeFSKey(string(payload.DiskPath))
	disk, ok := f.virtualDisks[key]

	if !ok {
		return 0, client.ErrPathNotFound
	}

	newVirtualSize := payload.NewSize + freeboxResizeOverheadBytes
	if !payload.ShrinkAllow && newVirtualSize < disk.VirtualSize {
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

	return f.recordDiskTaskLocked(true), nil
}

// DeleteVirtualDiskTask removes a virtual disk task, or returns
// client.ErrTaskNotFound if it does not exist.
func (f *Fake) DeleteVirtualDiskTask(ctx context.Context, identifier int64) error {
	if err := f.checkError(ctx, "DeleteVirtualDiskTask"); err != nil {
		return err
	}

	f.mu.Lock()
	defer f.mu.Unlock()

	if _, ok := f.virtualDiskTasks[identifier]; !ok {
		return client.ErrTaskNotFound
	}

	delete(f.virtualDiskTasks, identifier)

	return nil
}
