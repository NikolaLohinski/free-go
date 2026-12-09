//go:build integration

package integration_test

import (
	"context"
	"errors"
	"fmt"
	"net"
	"strings"

	"github.com/nikolalohinski/free-go/client"
	"github.com/nikolalohinski/free-go/types"
	"github.com/onsi/ginkgo/v2"
	"github.com/onsi/gomega"
	"github.com/onsi/gomega/gstruct"
)

var _ = ginkgo.Describe("dhcp static lease scenarios", ginkgo.Label("mutating", "own-resources"), func() {
	var fbClient client.Client

	ginkgo.BeforeEach(func(ctx ginkgo.SpecContext) {
		var permissions types.Permissions
		fbClient, permissions = newAuthenticatedClient(ctx)
		requirePermission(permissions.Settings, "settings")
	})

	ginkgo.Context("full lifecycle of a static lease", func() {
		ginkgo.It("should create, read, update, list and delete a lease for a fake host", func(ctx ginkgo.SpecContext) {
			address := findUnusedLanAddress(ctx, fbClient)
			mac := randomLocallyAdministeredMAC()
			comment := uniqueTestName("dhcp")

			created, err := fbClient.CreateDHCPStaticLease(ctx, types.DHCPStaticLeasePayload{
				Mac:     mac,
				IP:      address,
				Comment: comment,
			})
			gomega.Expect(err).ToNot(gomega.HaveOccurred())
			gomega.Expect(created.ID).ToNot(gomega.BeEmpty())

			ginkgo.DeferCleanup(func(cleanupCtx ginkgo.SpecContext) {
				err := fbClient.DeleteDHCPStaticLease(cleanupCtx, created.ID)
				if errors.Is(err, client.ErrDHCPStaticLeaseNotFound) {
					return
				}
				gomega.Expect(err).ToNot(gomega.HaveOccurred(), fmt.Sprintf("failed to delete static lease %q", created.ID))
			})

			lease, err := fbClient.GetDHCPStaticLease(ctx, created.ID)
			gomega.Expect(err).ToNot(gomega.HaveOccurred())
			gomega.Expect(lease).To(gstruct.MatchFields(gstruct.IgnoreExtras, gstruct.Fields{
				"ID":      gomega.Equal(created.ID),
				"Mac":     gomega.WithTransform(strings.ToUpper, gomega.Equal(mac)),
				"IP":      gomega.Equal(address),
				"Comment": gomega.Equal(comment),
			}))

			updatedComment := uniqueTestName("dhcp-updated")
			_, err = fbClient.UpdateDHCPStaticLease(ctx, created.ID, types.DHCPStaticLeasePayload{
				Comment: updatedComment,
			})
			gomega.Expect(err).ToNot(gomega.HaveOccurred())

			lease, err = fbClient.GetDHCPStaticLease(ctx, created.ID)
			gomega.Expect(err).ToNot(gomega.HaveOccurred())
			gomega.Expect(lease.Comment).To(gomega.Equal(updatedComment))
			gomega.Expect(lease.IP).To(gomega.Equal(address))

			leases, err := fbClient.ListDHCPStaticLease(ctx)
			gomega.Expect(err).ToNot(gomega.HaveOccurred())
			gomega.Expect(leases).To(gomega.ContainElement(gstruct.MatchFields(gstruct.IgnoreExtras, gstruct.Fields{
				"ID":      gomega.Equal(created.ID),
				"Comment": gomega.Equal(updatedComment),
			})))

			gomega.Expect(fbClient.DeleteDHCPStaticLease(ctx, created.ID)).To(gomega.Succeed())

			_, err = fbClient.GetDHCPStaticLease(ctx, created.ID)
			gomega.Expect(err).To(gomega.MatchError(client.ErrDHCPStaticLeaseNotFound))
		})
	})
})

// findUnusedLanAddress returns an IPv4 address of the Freebox LAN that is not
// the Freebox itself, not reserved by an existing static lease and not used by
// any host known to the LAN browser. The client exposes no DHCP configuration
// getter, so the subnet is derived from the LAN configuration (assumed /24).
func findUnusedLanAddress(ctx context.Context, fbClient client.Client) string {
	ginkgo.GinkgoHelper()

	lanConfig, err := fbClient.GetLanConfig(ctx)
	gomega.Expect(err).ToNot(gomega.HaveOccurred())

	if lanConfig.Mode != types.LanModeRouter {
		ginkgo.Skip(fmt.Sprintf("the Freebox LAN is in %q mode, static leases require %q mode", lanConfig.Mode, types.LanModeRouter))
	}

	freeboxAddress := net.ParseIP(lanConfig.IP).To4()
	gomega.Expect(freeboxAddress).ToNot(gomega.BeNil(), fmt.Sprintf("the Freebox LAN address %q is not an IPv4 address", lanConfig.IP))

	used := map[string]bool{freeboxAddress.String(): true}

	leases, err := fbClient.ListDHCPStaticLease(ctx)
	gomega.Expect(err).ToNot(gomega.HaveOccurred())

	for _, lease := range leases {
		used[lease.IP] = true
	}

	interfaces, err := fbClient.ListLanInterfaceInfo(ctx)
	gomega.Expect(err).ToNot(gomega.HaveOccurred())

	for _, iface := range interfaces {
		hosts, err := fbClient.GetLanInterface(ctx, iface.Name)
		gomega.Expect(err).ToNot(gomega.HaveOccurred())

		for _, host := range hosts {
			for _, connectivity := range host.L3Connectivities {
				used[connectivity.Address] = true
			}
		}
	}

	const (
		highestCandidate = 249
		lowestCandidate  = 2
	)

	for lastByte := highestCandidate; lastByte >= lowestCandidate; lastByte-- {
		candidate := net.IPv4(freeboxAddress[0], freeboxAddress[1], freeboxAddress[2], byte(lastByte)).String()
		if !used[candidate] {
			return candidate
		}
	}

	ginkgo.Fail(fmt.Sprintf("no unused address found in the LAN of %q", lanConfig.IP))

	return ""
}

// randomLocallyAdministeredMAC returns a random unicast MAC address with the
// locally administered bit set, so it can never collide with a real device.
func randomLocallyAdministeredMAC() string {
	ginkgo.GinkgoHelper()

	suffix := randomHex(5)

	octets := []string{"02"}
	for i := 0; i < len(suffix); i += 2 {
		octets = append(octets, suffix[i:i+2])
	}

	return strings.ToUpper(strings.Join(octets, ":"))
}
