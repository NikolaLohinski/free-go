package clientfake_test

import (
	"context"
	"encoding/json"
	"errors"

	"github.com/nikolalohinski/free-go/client"
	"github.com/nikolalohinski/free-go/clientfake"
	"github.com/nikolalohinski/free-go/types"
	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
)

var _ = Describe("Virtual Disks", func() {
	var (
		ctx  context.Context
		fake *clientfake.Fake
	)

	BeforeEach(func() {
		ctx = context.Background()
		fake = clientfake.New()
	})

	It("creates, resizes with Freebox 1024B overhead, emits disk events, and returns typed errors", func() {
		// Missing disk returns compound error matching both ErrPathNotFound and APIError{Code: DiskErrorNotFound}.
		_, err := fake.GetVirtualDiskInfo(ctx, "/Freebox/VMs/missing.qcow2")
		Expect(errors.Is(err, client.ErrPathNotFound)).To(BeTrue())
		var apiErr *client.APIError
		Expect(errors.As(err, &apiErr)).To(BeTrue())
		Expect(apiErr.Code).To(Equal(types.DiskErrorNotFound))

		_, err = fake.CreateVirtualDisk(ctx, types.VirtualDisksCreatePayload{
			DiskPath: types.Base64Path("/Freebox/VMs/bad.qcow2"),
			Size:     -1,
		})
		Expect(err).To(Equal(client.ErrVMDiskSizeInvalid))

		evCtx, cancel := context.WithCancel(ctx)
		defer cancel()
		evCh, err := fake.ListenEvents(evCtx, []types.EventDescription{
			{Source: types.EventSourceVMDisk, Name: types.EventDiskTaskDone},
		})
		Expect(err).NotTo(HaveOccurred())

		createTaskID, err := fake.CreateVirtualDisk(ctx, types.VirtualDisksCreatePayload{
			DiskPath: types.Base64Path("/Freebox/VMs/root.qcow2"),
			Size:     10_000_000,
			DiskType: types.QCow2Disk,
		})
		Expect(err).NotTo(HaveOccurred())

		var ev types.Event
		Eventually(evCh).Should(Receive(&ev))
		var diskEvent types.VmDiskTask
		Expect(json.Unmarshal(ev.Notification.Result, &diskEvent)).To(Succeed())
		Expect(diskEvent.ID).To(Equal(int(createTaskID)))
		Expect(diskEvent.Type).To(Equal(types.DiskTaskTypeCreate))
		Expect(diskEvent.Done).To(BeTrue())

		task, err := fake.GetVirtualDiskTask(ctx, createTaskID)
		Expect(err).NotTo(HaveOccurred())
		Expect(task.Done).To(BeTrue())

		diskInfo, err := fake.GetVirtualDiskInfo(ctx, "/Freebox/VMs/root.qcow2")
		Expect(err).NotTo(HaveOccurred())
		Expect(diskInfo.VirtualSize).To(Equal(int64(10_000_000)))
		Expect(diskInfo.Type).To(Equal(types.QCow2Disk))

		// Duplicate create returns APIError{Code: DiskTaskErrorExists}.
		_, err = fake.CreateVirtualDisk(ctx, types.VirtualDisksCreatePayload{
			DiskPath: types.Base64Path("/Freebox/VMs/root.qcow2"),
			Size:     10_000_000,
		})
		Expect(errors.As(err, &apiErr)).To(BeTrue())
		Expect(apiErr.Code).To(Equal(string(types.DiskTaskErrorExists)))

		// Shrinking without ShrinkAllow fails with DiskTaskErrorTooSmall.
		_, err = fake.ResizeVirtualDisk(ctx, types.VirtualDisksResizePayload{
			DiskPath:    types.Base64Path("/Freebox/VMs/root.qcow2"),
			NewSize:     5_000_000,
			ShrinkAllow: false,
		})
		Expect(errors.As(err, &apiErr)).To(BeTrue())
		Expect(apiErr.Code).To(Equal(string(types.DiskTaskErrorTooSmall)))

		// Grow adds 1024-byte Freebox resize overhead.
		resizeTaskID, err := fake.ResizeVirtualDisk(ctx, types.VirtualDisksResizePayload{
			DiskPath: types.Base64Path("/Freebox/VMs/root.qcow2"),
			NewSize:  20_000_000,
		})
		Expect(err).NotTo(HaveOccurred())
		Eventually(evCh).Should(Receive(&ev))
		Expect(json.Unmarshal(ev.Notification.Result, &diskEvent)).To(Succeed())
		Expect(diskEvent.ID).To(Equal(int(resizeTaskID)))
		Expect(diskEvent.Type).To(Equal(types.DiskTaskTypeResize))

		resized, err := fake.GetVirtualDiskInfo(ctx, "/Freebox/VMs/root.qcow2")
		Expect(err).NotTo(HaveOccurred())
		Expect(resized.VirtualSize).To(Equal(int64(20_001_024)))

		cancel()
		Eventually(func() bool {
			_, ok := <-evCh

			return !ok
		}).Should(BeTrue())

		// SeedVirtualDisk creates backing file too.
		fake.SeedVirtualDisk("/Freebox/VMs/seeded.raw", types.VirtualDiskInfo{
			Type:        types.RawDisk,
			VirtualSize: 4096,
			ActualSize:  4096,
		})
		_, err = fake.GetFileInfo(ctx, "/Freebox/VMs/seeded.raw")
		Expect(err).NotTo(HaveOccurred())

		Expect(fake.DeleteVirtualDiskTask(ctx, createTaskID)).To(Succeed())
		_, err = fake.GetVirtualDiskTask(ctx, createTaskID)
		Expect(err).To(Equal(client.ErrTaskNotFound))
		Expect(fake.DeleteVirtualDiskTask(ctx, 9999)).To(Equal(client.ErrTaskNotFound))
	})
})
