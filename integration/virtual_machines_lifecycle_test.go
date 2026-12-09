//go:build integration

package integration_test

import (
	"context"
	"errors"
	"fmt"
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
	vmACPIStopTimeout          = 30 * time.Second
)

var _ = ginkgo.Describe("virtual machine and disk lifecycle scenarios", ginkgo.Label("mutating", "own-resources"), func() {
	var (
		fbClient  client.Client
		directory string
	)

	ginkgo.BeforeEach(func(ctx ginkgo.SpecContext) {
		var permissions types.Permissions
		fbClient, permissions = newAuthenticatedClient(ctx)
		requirePermission(permissions.VM, "vm")
		requirePermission(permissions.Explorer, "explorer")

		_, err := fbClient.GetVirtualMachineInfo(ctx)

		var apiErr *client.APIError
		if errors.As(err, &apiErr) {
			ginkgo.Skip(fmt.Sprintf("this Freebox does not support virtual machines: %q", apiErr.Error()))
		}
		gomega.Expect(err).ToNot(gomega.HaveOccurred())

		directory = createScratchDirectory(ctx, fbClient, "vm")
	})

	ginkgo.Context("full lifecycle of a virtual disk and a virtual machine", func() {
		ginkgo.It("should create, inspect and resize a disk, then create, read, update, start, stop and delete a VM using it", func(ctx ginkgo.SpecContext) {
			diskPath := directory + "/" + uniqueTestName("disk") + ".qcow2"

			createTaskID, err := fbClient.CreateVirtualDisk(ctx, types.VirtualDisksCreatePayload{
				DiskPath: types.Base64Path(diskPath),
				Size:     virtualDiskSize,
				DiskType: types.QCow2Disk,
			})
			gomega.Expect(err).ToNot(gomega.HaveOccurred())
			runVirtualDiskTask(ctx, fbClient, createTaskID, types.DiskTaskTypeCreate)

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
			gomega.Expect(info.VirtualSize).To(gomega.Equal(virtualDiskResize))

			payload := types.VirtualMachinePayload{
				Name:     uniqueTestName("vm"),
				DiskPath: types.Base64Path(diskPath),
				DiskType: types.QCow2Disk,
				Memory:   virtualMachineMemory,
				OS:       types.DebianOS,
				VCPUs:    1,
			}

			created, err := fbClient.CreateVirtualMachine(ctx, payload)
			gomega.Expect(err).ToNot(gomega.HaveOccurred())

			ginkgo.DeferCleanup(func(cleanupCtx ginkgo.SpecContext) {
				deleteVirtualMachine(cleanupCtx, fbClient, created.ID)
			})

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

			gomega.Expect(fbClient.StartVirtualMachine(ctx, created.ID)).To(gomega.Succeed())
			waitForVirtualMachineStatus(ctx, fbClient, created.ID, types.RunningStatus, vmStateTimeout)

			// StopVirtualMachine presses the ACPI power button: the request must
			// be accepted, but an empty disk has no guest OS to honor it.
			gomega.Expect(fbClient.StopVirtualMachine(ctx, created.ID)).To(gomega.Succeed())

			if !virtualMachineReachesStatus(ctx, fbClient, created.ID, types.StoppedStatus, vmACPIStopTimeout) {
				ginkgo.AddReportEntry("vm-stop", fmt.Sprintf("VM %d ignored the ACPI stop request, killing it", created.ID))
				gomega.Expect(fbClient.KillVirtualMachine(ctx, created.ID)).To(gomega.Succeed())
				waitForVirtualMachineStatus(ctx, fbClient, created.ID, types.StoppedStatus, vmStateTimeout)
			}

			gomega.Expect(fbClient.DeleteVirtualMachine(ctx, created.ID)).To(gomega.Succeed())

			_, err = fbClient.GetVirtualMachine(ctx, created.ID)
			gomega.Expect(err).To(gomega.MatchError(client.ErrVirtualMachineNotFound))
		})
	})
})

// runVirtualDiskTask waits for a virtual disk task to finish without error,
// then deletes it.
func runVirtualDiskTask(ctx context.Context, fbClient client.Client, identifier int64, taskType any) {
	ginkgo.GinkgoHelper()

	ginkgo.DeferCleanup(func(cleanupCtx ginkgo.SpecContext) {
		err := fbClient.DeleteVirtualDiskTask(cleanupCtx, identifier)
		if err == nil {
			return
		}

		_, getErr := fbClient.GetVirtualDiskTask(cleanupCtx, identifier)
		gomega.Expect(getErr).To(gomega.MatchError(client.ErrTaskNotFound), fmt.Sprintf("failed to delete virtual disk task %d: %v", identifier, err))
	})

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

// virtualMachineReachesStatus polls the VM status without failing the spec
// when the status is not reached before the timeout.
func virtualMachineReachesStatus(ctx context.Context, fbClient client.Client, identifier int64, status string, timeout time.Duration) bool {
	ginkgo.GinkgoHelper()

	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		machine, err := fbClient.GetVirtualMachine(ctx, identifier)
		gomega.Expect(err).ToNot(gomega.HaveOccurred())

		if machine.Status == status {
			return true
		}

		select {
		case <-ctx.Done():
			return false
		case <-time.After(taskPollInterval):
		}
	}

	return false
}

// deleteVirtualMachine kills the VM if needed and deletes it; a VM already
// deleted by the spec is not an error.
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
