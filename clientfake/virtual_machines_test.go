package clientfake_test

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"time"

	"github.com/nikolalohinski/free-go/client"
	"github.com/nikolalohinski/free-go/clientfake"
	"github.com/nikolalohinski/free-go/types"
	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
)

var _ = Describe("Virtual Machines", func() {
	var fake *clientfake.Fake

	BeforeEach(func(_ SpecContext) {
		fake = clientfake.New()
	})

	It("supports VM CRUD, capacity accounting, distributions, and power state events", func(ctx SpecContext) {
		dists, err := fake.GetVirtualMachineDistributions(ctx)
		Expect(err).NotTo(HaveOccurred())
		Expect(dists).To(HaveLen(2))

		fake.SeedVirtualMachineDistributions([]types.VirtualMachineDistribution{{Name: "Alpine", OS: types.DebianOS}})
		Expect(fake.GetVirtualMachineDistributions(ctx)).To(HaveLen(1))

		fake.SeedVirtualMachineInfo(types.VirtualMachinesInfo{TotalCPUs: 8, TotalMemory: 8192})

		// Name length validation.
		_, err = fake.CreateVirtualMachine(ctx, types.VirtualMachinePayload{
			Name: strings.Repeat("a", 31),
		})
		Expect(err).To(Equal(client.ErrVirtualMachineNameTooLong))

		vm, err := fake.CreateVirtualMachine(ctx, types.VirtualMachinePayload{
			Name:   "test-vm",
			VCPUs:  2,
			Memory: 1024,
		})
		Expect(err).NotTo(HaveOccurred())
		Expect(vm.ID).To(Equal(int64(1)))
		Expect(vm.Status).To(Equal(types.StoppedStatus))
		Expect(vm.OS).To(Equal(types.UnknownOS))
		Expect(vm.Mac).To(Equal("52:54:00:00:00:01"))

		// Seeded VM advances ID counter.
		fake.SeedVirtualMachine(types.VirtualMachine{ID: 5, Status: types.StoppedStatus})
		vm2, err := fake.CreateVirtualMachine(ctx, types.VirtualMachinePayload{Name: "second"})
		Expect(err).NotTo(HaveOccurred())
		Expect(vm2.ID).To(Equal(int64(6)))

		listed, err := fake.ListVirtualMachines(ctx)
		Expect(err).NotTo(HaveOccurred())
		Expect(listed).To(HaveLen(3))
		Expect(listed[0].ID).To(Equal(int64(1)))
		Expect(listed[1].ID).To(Equal(int64(5)))
		Expect(listed[2].ID).To(Equal(int64(6)))

		// Subscribe to VM state events before power transitions.
		evCtx, cancel := context.WithCancel(ctx)
		defer cancel()
		evCh, err := fake.ListenEvents(evCtx, []types.EventDescription{
			{Source: types.EventSourceVM, Name: types.EventStateChanged},
		})
		Expect(err).NotTo(HaveOccurred())

		Expect(fake.StartVirtualMachine(ctx, vm.ID)).To(Succeed())

		var ev types.Event
		Eventually(evCh).WithContext(ctx).WithTimeout(time.Second).Should(Receive(&ev))
		var change types.VmStateChange
		Expect(json.Unmarshal(ev.Notification.Result, &change)).To(Succeed())
		Expect(change).To(Equal(types.VmStateChange{ID: int(vm.ID), Status: types.RunningStatus}))

		// Running VM consumes CPU and memory in GetVirtualMachineInfo.
		info, err := fake.GetVirtualMachineInfo(ctx)
		Expect(err).NotTo(HaveOccurred())
		Expect(info.UsedCPUs).To(Equal(int64(2)))
		Expect(info.UsedMemory).To(Equal(int64(1024)))

		// Update preserves ID, MAC, and running status.
		updated, err := fake.UpdateVirtualMachine(ctx, vm.ID, types.VirtualMachinePayload{
			Name:   "renamed-vm",
			VCPUs:  3,
			Memory: 2048,
		})
		Expect(err).NotTo(HaveOccurred())
		Expect(updated.Mac).To(Equal(vm.Mac))
		Expect(updated.Status).To(Equal(types.RunningStatus))

		Expect(fake.StopVirtualMachine(ctx, vm.ID)).To(Succeed())
		Eventually(evCh).WithContext(ctx).WithTimeout(time.Second).Should(Receive(&ev))
		Expect(json.Unmarshal(ev.Notification.Result, &change)).To(Succeed())
		Expect(change.Status).To(Equal(types.StoppedStatus))

		Expect(fake.KillVirtualMachine(ctx, vm.ID)).To(Succeed())
		Eventually(evCh).WithContext(ctx).WithTimeout(time.Second).Should(Receive(&ev))

		cancel()
		expectEventChannelClosed(ctx, evCh)

		Expect(fake.DeleteVirtualMachine(ctx, vm.ID)).To(Succeed())
		_, err = fake.GetVirtualMachine(ctx, vm.ID)
		Expect(err).To(Equal(client.ErrVirtualMachineNotFound))
		Expect(fake.StartVirtualMachine(ctx, 999)).To(Equal(client.ErrVirtualMachineNotFound))
		Expect(fake.DeleteVirtualMachine(ctx, 999)).To(Equal(client.ErrVirtualMachineNotFound))

		// Mirroring client/virtual_machines.go, UpdateVirtualMachine wraps *client.APIError
		// rather than mapping to ErrVirtualMachineNotFound or ErrVirtualMachineNameTooLong.
		_, err = fake.UpdateVirtualMachine(ctx, 999, types.VirtualMachinePayload{Name: "missing"})
		Expect(errors.Is(err, client.ErrVirtualMachineNotFound)).To(BeFalse())
		var apiErr *client.APIError
		Expect(errors.As(err, &apiErr)).To(BeTrue())
		Expect(apiErr.Code).To(Equal("no_such_vm"))

		_, err = fake.UpdateVirtualMachine(ctx, vm2.ID, types.VirtualMachinePayload{
			Name: strings.Repeat("b", 31),
		})
		Expect(errors.Is(err, client.ErrVirtualMachineNameTooLong)).To(BeFalse())
		Expect(errors.As(err, &apiErr)).To(BeTrue())
		Expect(apiErr.Code).To(Equal("invalid_arg"))
	})
})
