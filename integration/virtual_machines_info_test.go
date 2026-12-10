//go:build integration

package integration_test

import (
	"fmt"

	"github.com/nikolalohinski/free-go/client"
	"github.com/nikolalohinski/free-go/types"
	"github.com/onsi/ginkgo/v2"
	"github.com/onsi/gomega"
	"github.com/onsi/gomega/gstruct"
)

var _ = ginkgo.Describe("virtual machines read-only scenarios", ginkgo.Label("read-only"), func() {
	var fbClient client.Client

	ginkgo.BeforeEach(func(ctx ginkgo.SpecContext) {
		var permissions types.Permissions
		fbClient, permissions = newAuthenticatedClient(ctx)
		requirePermission(permissions.VM, "vm")
	})

	ginkgo.Context("getting virtual machine host capabilities", func() {
		ginkgo.It("should return valid VM info", func(ctx ginkgo.SpecContext) {
			info, err := fbClient.GetVirtualMachineInfo(ctx)
			gomega.Expect(err).ToNot(gomega.HaveOccurred())
			gomega.Expect(info).To(gstruct.MatchFields(gstruct.IgnoreExtras, gstruct.Fields{
				"TotalCPUs":   gomega.BeNumerically(">", 0),
				"TotalMemory": gomega.BeNumerically(">", 0),
				"UsedCPUs":    gomega.BeNumerically(">=", 0),
				"UsedMemory":  gomega.BeNumerically(">=", 0),
			}))
		})
	})

	ginkgo.Context("getting available VM distributions", func() {
		ginkgo.It("should return a list of distributions", func(ctx ginkgo.SpecContext) {
			distros, err := fbClient.GetVirtualMachineDistributions(ctx)
			gomega.Expect(err).ToNot(gomega.HaveOccurred())
			gomega.Expect(distros).ToNot(gomega.BeEmpty())

			for _, distro := range distros {
				gomega.Expect(distro).To(gstruct.MatchFields(gstruct.IgnoreExtras, gstruct.Fields{
					"Name": gomega.Not(gomega.BeEmpty()),
					"OS":   gomega.Not(gomega.BeEmpty()),
					"URL":  gomega.Not(gomega.BeEmpty()),
				}))
			}
		})
	})

	ginkgo.Context("listing VMs and inspecting virtual disk info", func() {
		ginkgo.It("should list virtual machines without error", func(ctx ginkgo.SpecContext) {
			_, err := fbClient.ListVirtualMachines(ctx)
			gomega.Expect(err).ToNot(gomega.HaveOccurred())
		})

		ginkgo.It("should inspect an existing stopped VM disk", func(ctx ginkgo.SpecContext) {
			vms, err := fbClient.ListVirtualMachines(ctx)
			gomega.Expect(err).ToNot(gomega.HaveOccurred())

			for _, machine := range vms {
				// Running VMs hold a QEMU lock on their qcow2 image, causing vm/disk/info/ to fail.
				if machine.Status != types.StoppedStatus || machine.DiskPath == "" {
					continue
				}

				diskInfo, err := fbClient.GetVirtualDiskInfo(ctx, string(machine.DiskPath))
				gomega.Expect(err).ToNot(gomega.HaveOccurred())
				gomega.Expect(diskInfo).To(gstruct.MatchFields(gstruct.IgnoreExtras, gstruct.Fields{
					"Type":        gomega.Or(gomega.Equal(types.RawDisk), gomega.Equal(types.QCow2Disk)),
					"VirtualSize": gomega.BeNumerically(">", 0),
					"ActualSize":  gomega.BeNumerically(">=", 0),
				}))

				return
			}

			ginkgo.Skip("no stopped virtual machine with a disk path found")
		})

		ginkgo.It("should return ErrPathNotFound for a non-existent virtual disk", func(ctx ginkgo.SpecContext) {
			missingPath := fmt.Sprintf("%s/%s.qcow2", root, uniqueTestName("missing-disk"))
			_, err := fbClient.GetVirtualDiskInfo(ctx, missingPath)
			gomega.Expect(err).To(gomega.MatchError(client.ErrPathNotFound))
		})
	})
})
