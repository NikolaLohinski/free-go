//go:build integration

package integration_test

import (
	"context"
	"errors"
	"fmt"
	"path"
	"time"

	"github.com/nikolalohinski/free-go/client"
	"github.com/nikolalohinski/free-go/types"
	"github.com/onsi/ginkgo/v2"
	"github.com/onsi/gomega"
	"github.com/onsi/gomega/gstruct"
)

const (
	virtualDiskSize      int64 = 1 << 30
	virtualDiskResize    int64 = 2 << 30
	virtualMachineMemory int64 = 512
	vmStateTimeout             = 60 * time.Second

	// virtualDiskResizeTolerance bounds how much larger than requested the
	// reported virtual size of a resized disk may be.
	virtualDiskResizeTolerance int64 = 1 << 20

	// vmNoMemoryCode is returned by a VM start when the Freebox lacks free
	// memory, typically because other VMs are running.
	vmNoMemoryCode = "nomem"
)

var _ = ginkgo.Describe("virtual machine and disk lifecycle scenarios", ginkgo.Label("mutating", "own-resources"), func() {
	var (
		fbClient  client.Client
		directory string
	)

	ginkgo.BeforeEach(func(ctx ginkgo.SpecContext) {
		requireWriteOptIn()

		var permissions types.Permissions
		fbClient, permissions = newAuthenticatedClient(ctx)
		requirePermission(permissions.VM, "vm")
		requirePermission(permissions.Explorer, "explorer")

		// Errors surface directly; only a Freebox that answers but reports
		// no VM resources at all is treated as lacking VM support.
		info, err := fbClient.GetVirtualMachineInfo(ctx)
		gomega.Expect(err).ToNot(gomega.HaveOccurred())

		if info.TotalCPUs == 0 || info.TotalMemory == 0 {
			ginkgo.Skip(fmt.Sprintf("this Freebox reports no VM resources (%d CPUs, %d MiB)", info.TotalCPUs, info.TotalMemory))
		}

		directory = createScratchDirectory(ctx, fbClient, "vm")
	})

	ginkgo.Context("full lifecycle of a virtual disk and a virtual machine", func() {
		ginkgo.It("should create, inspect and resize a disk, then create, read, update and delete a VM using it", func(ctx ginkgo.SpecContext) {
			diskPath := createVirtualDisk(ctx, fbClient, directory)

			// The disk is not attached to any VM yet, so it holds no QEMU lock.
			info, err := fbClient.GetVirtualDiskInfo(ctx, diskPath)
			gomega.Expect(err).ToNot(gomega.HaveOccurred())
			gomega.Expect(info).To(gstruct.MatchFields(gstruct.IgnoreExtras, gstruct.Fields{
				"Type":        gomega.Equal(types.QCow2Disk),
				"VirtualSize": gomega.Equal(virtualDiskSize),
			}))

			resizeTaskID, err := fbClient.ResizeVirtualDisk(ctx, types.VirtualDisksResizePayload{
				DiskPath: types.Base64Path(diskPath),
				NewSize:  virtualDiskResize,
			})
			gomega.Expect(err).ToNot(gomega.HaveOccurred())
			runVirtualDiskTask(ctx, fbClient, resizeTaskID, types.DiskTaskTypeResize)

			info, err = fbClient.GetVirtualDiskInfo(ctx, diskPath)
			gomega.Expect(err).ToNot(gomega.HaveOccurred())
			// The Freebox reports a slightly larger virtual size after a
			// resize (4 KiB more was observed for a 2 GiB target), so only
			// require the requested size within a small tolerance.
			gomega.Expect(info.VirtualSize).To(gomega.And(
				gomega.BeNumerically(">=", virtualDiskResize),
				gomega.BeNumerically("<=", virtualDiskResize+virtualDiskResizeTolerance),
			))

			payload := virtualMachinePayload(diskPath)
			created := createVirtualMachine(ctx, fbClient, payload)

			machine, err := fbClient.GetVirtualMachine(ctx, created.ID)
			gomega.Expect(err).ToNot(gomega.HaveOccurred())
			gomega.Expect(machine).To(gstruct.MatchFields(gstruct.IgnoreExtras, gstruct.Fields{
				"ID":     gomega.Equal(created.ID),
				"Status": gomega.Equal(types.StoppedStatus),
				"VirtualMachinePayload": gstruct.MatchFields(gstruct.IgnoreExtras, gstruct.Fields{
					"Name":     gomega.Equal(payload.Name),
					"DiskPath": gomega.Equal(payload.DiskPath),
					"Memory":   gomega.Equal(payload.Memory),
				}),
			}))

			updatedPayload := machine.VirtualMachinePayload
			updatedPayload.Name = uniqueTestName("vm2")

			updated, err := fbClient.UpdateVirtualMachine(ctx, created.ID, updatedPayload)
			gomega.Expect(err).ToNot(gomega.HaveOccurred())
			gomega.Expect(updated.Name).To(gomega.Equal(updatedPayload.Name))

			machine, err = fbClient.GetVirtualMachine(ctx, created.ID)
			gomega.Expect(err).ToNot(gomega.HaveOccurred())
			gomega.Expect(machine.Name).To(gomega.Equal(updatedPayload.Name))

			gomega.Expect(fbClient.DeleteVirtualMachine(ctx, created.ID)).To(gomega.Succeed())

			_, err = fbClient.GetVirtualMachine(ctx, created.ID)
			gomega.Expect(err).To(gomega.MatchError(client.ErrVirtualMachineNotFound))
		})
	})

	ginkgo.Context("powering a virtual machine", func() {
		// The disk is blank, so there is no guest OS to honor the ACPI power
		// button: this only asserts that StopVirtualMachine is accepted for a
		// running VM, not that the guest shuts down. The cleanup kills and
		// deletes this spec's VM only.
		ginkgo.It("should start a VM and accept an ACPI stop request for it", func(ctx ginkgo.SpecContext) {
			diskPath := createVirtualDisk(ctx, fbClient, directory)
			created := createVirtualMachine(ctx, fbClient, virtualMachinePayload(diskPath))

			err := fbClient.StartVirtualMachine(ctx, created.ID)

			var apiErr *client.APIError
			if errors.As(err, &apiErr) && apiErr.Code == vmNoMemoryCode {
				ginkgo.Skip(fmt.Sprintf("the Freebox has not enough free memory to start a %d MiB VM (error code %q): stop other VMs to run this spec", virtualMachineMemory, apiErr.Code))
			}
			gomega.Expect(err).ToNot(gomega.HaveOccurred())

			waitForVirtualMachineStatus(ctx, fbClient, created.ID, types.RunningStatus, vmStateTimeout)

			gomega.Expect(fbClient.StopVirtualMachine(ctx, created.ID)).To(gomega.Succeed())
		})
	})
})

func virtualMachinePayload(diskPath string) types.VirtualMachinePayload {
	return types.VirtualMachinePayload{
		Name:     uniqueTestName("vm"),
		DiskPath: types.Base64Path(diskPath),
		DiskType: types.QCow2Disk,
		Memory:   virtualMachineMemory,
		OS:       types.DebianOS,
		VCPUs:    1,
	}
}

// createVirtualDisk creates a blank qcow2 disk in directory, which the
// scratch directory cleanup removes.
func createVirtualDisk(ctx context.Context, fbClient client.Client, directory string) string {
	ginkgo.GinkgoHelper()

	diskPath := directory + "/" + uniqueTestName("disk") + ".qcow2"

	taskID, err := fbClient.CreateVirtualDisk(ctx, types.VirtualDisksCreatePayload{
		DiskPath: types.Base64Path(diskPath),
		Size:     virtualDiskSize,
		DiskType: types.QCow2Disk,
	})
	gomega.Expect(err).ToNot(gomega.HaveOccurred())
	runVirtualDiskTask(ctx, fbClient, taskID, types.DiskTaskTypeCreate)

	return diskPath
}

// createVirtualMachine creates a VM from payload and deletes it once the spec
// is over, unless the spec already did.
func createVirtualMachine(ctx context.Context, fbClient client.Client, payload types.VirtualMachinePayload) types.VirtualMachine {
	ginkgo.GinkgoHelper()

	// Registered before the VM is created: a create that fails after the
	// Freebox stored the VM leaves nothing behind, and the identifier it
	// returns is not usable until it does.
	deferDeleteVirtualMachine(fbClient, payload.DiskPath)

	created, err := fbClient.CreateVirtualMachine(ctx, payload)
	gomega.Expect(err).ToNot(gomega.HaveOccurred())
	// No identifier is unusable: every later call of the spec and the cleanup
	// of the other machines key on it.
	gomega.Expect(created.ID).ToNot(gomega.BeZero(), "the Freebox returned no virtual machine identifier")

	return created
}

// deferDeleteVirtualMachine registers the deletion of the VMs this run created
// on diskPath, which is a scratch disk of this run and survives a rename of the
// VM. The VMs are looked up again when the cleanup runs, so a failed create is a
// no-op and a VM the spec already deleted is not an error.
func deferDeleteVirtualMachine(fbClient client.Client, diskPath types.Base64Path) {
	ginkgo.GinkgoHelper()

	ginkgo.DeferCleanup(func(cleanupCtx ginkgo.SpecContext) {
		if !isOwnTestName(path.Base(string(diskPath))) {
			return
		}

		machines, err := fbClient.ListVirtualMachines(cleanupCtx)
		gomega.Expect(err).ToNot(gomega.HaveOccurred())

		var unidentified []string

		for _, machine := range machines {
			if machine.DiskPath != diskPath || !isOwnTestName(machine.Name) {
				continue
			}

			// A machine without an identifier is never a delete target.
			if machine.ID == 0 {
				unidentified = append(unidentified, missingIdentifier("virtual machine", machine.Name))

				continue
			}

			deleteVirtualMachine(cleanupCtx, fbClient, machine.ID)
		}

		gomega.Expect(unidentified).To(gomega.BeEmpty(), "failed to clean up the virtual machines of this spec")
	})
}

// runVirtualDiskTask waits for a virtual disk task to finish without error,
// then deletes it.
func runVirtualDiskTask(ctx context.Context, fbClient client.Client, identifier int64, taskType any) {
	ginkgo.GinkgoHelper()

	ginkgo.DeferCleanup(func(cleanupCtx ginkgo.SpecContext) {
		// The spec fails below when the Freebox identified no task, so there is
		// nothing to delete here.
		if identifier == 0 {
			return
		}

		err := fbClient.DeleteVirtualDiskTask(cleanupCtx, identifier)
		if err == nil {
			return
		}

		_, getErr := fbClient.GetVirtualDiskTask(cleanupCtx, identifier)
		gomega.Expect(getErr).To(gomega.MatchError(client.ErrTaskNotFound), fmt.Sprintf("failed to delete virtual disk task %d: %v", identifier, err))
	})

	// Asserted after the cleanup and before the first read: an identifier the
	// Freebox did not return would poll, then delete, task 0.
	gomega.Expect(identifier).ToNot(gomega.BeZero(), "the Freebox returned no virtual disk task identifier")

	gomega.Eventually(func(g gomega.Gomega) types.VirtualMachineDiskTask {
		task, err := fbClient.GetVirtualDiskTask(ctx, identifier)
		g.Expect(err).ToNot(gomega.HaveOccurred())

		return task
	}).WithContext(ctx).WithTimeout(taskTimeout).WithPolling(taskPollInterval).Should(gstruct.MatchFields(gstruct.IgnoreExtras, gstruct.Fields{
		"ID":   gomega.Equal(identifier),
		"Type": gomega.BeEquivalentTo(taskType),
		"Done": gomega.BeTrue(),
	}))

	task, err := fbClient.GetVirtualDiskTask(ctx, identifier)
	gomega.Expect(err).ToNot(gomega.HaveOccurred())
	gomega.Expect(task.Error).To(gomega.BeFalse(), fmt.Sprintf("virtual disk task %d reported an error", identifier))

	gomega.Expect(fbClient.DeleteVirtualDiskTask(ctx, identifier)).To(gomega.Succeed())

	_, err = fbClient.GetVirtualDiskTask(ctx, identifier)
	gomega.Expect(err).To(gomega.MatchError(client.ErrTaskNotFound))
}

func waitForVirtualMachineStatus(ctx context.Context, fbClient client.Client, identifier int64, status string, timeout time.Duration) {
	ginkgo.GinkgoHelper()

	gomega.Eventually(func(g gomega.Gomega) string {
		machine, err := fbClient.GetVirtualMachine(ctx, identifier)
		g.Expect(err).ToNot(gomega.HaveOccurred())

		return machine.Status
	}).WithContext(ctx).WithTimeout(timeout).WithPolling(taskPollInterval).Should(gomega.Equal(status))
}

// deleteVirtualMachine kills the given VM if it is not stopped and deletes
// it; a VM already deleted by the spec is not an error.
func deleteVirtualMachine(ctx context.Context, fbClient client.Client, identifier int64) {
	ginkgo.GinkgoHelper()

	machine, err := fbClient.GetVirtualMachine(ctx, identifier)
	if errors.Is(err, client.ErrVirtualMachineNotFound) {
		return
	}
	gomega.Expect(err).ToNot(gomega.HaveOccurred())

	if machine.Status != types.StoppedStatus {
		gomega.Expect(fbClient.KillVirtualMachine(ctx, identifier)).To(gomega.Succeed())
		waitForVirtualMachineStatus(ctx, fbClient, identifier, types.StoppedStatus, vmStateTimeout)
	}

	gomega.Expect(fbClient.DeleteVirtualMachine(ctx, identifier)).To(gomega.Succeed())
}
