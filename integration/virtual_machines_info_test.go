//go:build integration

package integration_test

import (
	"fmt"

	"github.com/nikolalohinski/free-go/client"
	"github.com/nikolalohinski/free-go/types"
	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	. "github.com/onsi/gomega/gstruct"
)

var _ = Describe("virtual machines read-only scenarios", func() {
	var fbClient client.Client

	BeforeEach(func(ctx SpecContext) {
		var permissions types.Permissions
		fbClient, permissions = newAuthenticatedClient(ctx)
		requirePermission(permissions.VM, "vm")
	})

	Context("getting virtual machine host capabilities", func() {
		It("should return valid VM info", func(ctx SpecContext) {
			info, err := fbClient.GetVirtualMachineInfo(ctx)
			Expect(err).ToNot(HaveOccurred())
			Expect(info).To(MatchFields(IgnoreExtras, Fields{
				"TotalCPUs":   BeNumerically(">", 0),
				"TotalMemory": BeNumerically(">", 0),
				"UsedCPUs":    BeNumerically(">=", 0),
				"UsedMemory":  BeNumerically(">=", 0),
			}))
		})
	})

	Context("getting available VM distributions", func() {
		It("should return a list of distributions", func(ctx SpecContext) {
			distros, err := fbClient.GetVirtualMachineDistributions(ctx)
			Expect(err).ToNot(HaveOccurred())
			Expect(distros).ToNot(BeEmpty())

			for _, distro := range distros {
				Expect(distro).To(MatchFields(IgnoreExtras, Fields{
					"Name": Not(BeEmpty()),
					"OS":   Not(BeEmpty()),
					"URL":  Not(BeEmpty()),
				}))
			}
		})
	})

	Context("listing VMs and inspecting virtual disk info", func() {
		It("should list VMs and inspect an existing VM disk when present", func(ctx SpecContext) {
			vms, err := fbClient.ListVirtualMachines(ctx)
			Expect(err).ToNot(HaveOccurred())
			Expect(vms).To(BeAssignableToTypeOf([]types.VirtualMachine{}))

			for _, vm := range vms {
				if vm.DiskPath == "" {
					continue
				}

				diskInfo, err := fbClient.GetVirtualDiskInfo(ctx, string(vm.DiskPath))
				Expect(err).ToNot(HaveOccurred())
				Expect(diskInfo).To(MatchFields(IgnoreExtras, Fields{
					"Type":        Or(Equal(types.RawDisk), Equal(types.QCow2Disk)),
					"VirtualSize": BeNumerically(">", 0),
					"ActualSize":  BeNumerically(">=", 0),
				}))

				break
			}
		})

		It("should return ErrPathNotFound for a non-existent virtual disk", func(ctx SpecContext) {
			missingPath := fmt.Sprintf("%s/%s.qcow2", root, uniqueTestName("missing-disk"))
			_, err := fbClient.GetVirtualDiskInfo(ctx, missingPath)
			Expect(err).To(MatchError(client.ErrPathNotFound))
		})
	})
})
