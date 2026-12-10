//go:build integration

package integration_test

import (
	"context"
	"errors"
	"fmt"
	"net"
	"os"
	"slices"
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
		requireWriteOptIn()

		var permissions types.Permissions
		fbClient, permissions = newAuthenticatedClient(ctx)
		requirePermission(permissions.Settings, "settings")
	})

	ginkgo.Context("full lifecycle of a static lease", func() {
		ginkgo.It("should create, read, update, list and delete a lease for a fake host", func(ctx ginkgo.SpecContext) {
			mac := unusedLocallyAdministeredMAC(ctx, fbClient)
			address := dhcpLeaseAddress(ctx, fbClient)
			comment, updatedComment := uniqueTestName("dhcp"), uniqueTestName("dhcp-updated")

			// Registered before the lease is created: a create that fails
			// after the Freebox stored the lease leaves nothing behind.
			deferDeleteStaticLease(fbClient, mac, comment, updatedComment)

			_, err := fbClient.CreateDHCPStaticLease(ctx, types.DHCPStaticLeasePayload{
				Mac:     mac,
				IP:      address,
				Comment: comment,
			})
			gomega.Expect(err).ToNot(gomega.HaveOccurred())

			leaseID := findStaticLeaseID(ctx, fbClient, mac)

			lease, err := fbClient.GetDHCPStaticLease(ctx, leaseID)
			gomega.Expect(err).ToNot(gomega.HaveOccurred())
			gomega.Expect(lease).To(gstruct.MatchFields(gstruct.IgnoreExtras, gstruct.Fields{
				"ID":      gomega.Equal(leaseID),
				"Mac":     gomega.WithTransform(strings.ToUpper, gomega.Equal(mac)),
				"IP":      gomega.Equal(address),
				"Comment": gomega.Equal(comment),
			}))

			_, err = fbClient.UpdateDHCPStaticLease(ctx, leaseID, types.DHCPStaticLeasePayload{
				Comment: updatedComment,
			})
			gomega.Expect(err).ToNot(gomega.HaveOccurred())

			lease, err = fbClient.GetDHCPStaticLease(ctx, leaseID)
			gomega.Expect(err).ToNot(gomega.HaveOccurred())
			gomega.Expect(lease.Comment).To(gomega.Equal(updatedComment))
			gomega.Expect(lease.IP).To(gomega.Equal(address))

			leases, err := fbClient.ListDHCPStaticLease(ctx)
			gomega.Expect(err).ToNot(gomega.HaveOccurred())
			gomega.Expect(leases).To(gomega.ContainElement(gstruct.MatchFields(gstruct.IgnoreExtras, gstruct.Fields{
				"ID":      gomega.Equal(leaseID),
				"Comment": gomega.Equal(updatedComment),
			})))

			gomega.Expect(fbClient.DeleteDHCPStaticLease(ctx, leaseID)).To(gomega.Succeed())

			_, err = fbClient.GetDHCPStaticLease(ctx, leaseID)
			gomega.Expect(err).To(gomega.MatchError(client.ErrDHCPStaticLeaseNotFound))
		})
	})
})

// deferDeleteStaticLease registers the deletion of the static leases this spec
// created for mac: both the MAC and one of the exact comments it owns are
// matched, so a lease another host already had on that MAC, or one created by
// another spec of the same run, is never deleted. The leases are looked up
// again when the cleanup runs, so a failed create is a no-op and a lease the
// spec already deleted is not an error.
func deferDeleteStaticLease(fbClient client.Client, mac string, comments ...string) {
	ginkgo.GinkgoHelper()

	ginkgo.DeferCleanup(func(cleanupCtx ginkgo.SpecContext) {
		leases, err := fbClient.ListDHCPStaticLease(cleanupCtx)
		gomega.Expect(err).ToNot(gomega.HaveOccurred())

		var unidentified []string

		for _, lease := range leases {
			if !strings.EqualFold(lease.Mac, mac) || !slices.Contains(comments, lease.Comment) {
				continue
			}

			// Deleting with no identifier would target every static lease of
			// the Freebox rather than this one.
			if lease.ID == "" {
				unidentified = append(unidentified, fmt.Sprintf(
					"the Freebox returned no identifier for the static lease of %q with comment %q, which cannot be deleted", lease.Mac, lease.Comment,
				))

				continue
			}

			err := fbClient.DeleteDHCPStaticLease(cleanupCtx, lease.ID)
			if errors.Is(err, client.ErrDHCPStaticLeaseNotFound) {
				continue
			}
			gomega.Expect(err).ToNot(gomega.HaveOccurred(), fmt.Sprintf("failed to delete static lease %q", lease.ID))
		}

		gomega.Expect(unidentified).To(gomega.BeEmpty(), "failed to clean up the static leases of this spec")
	})
}

const dhcpLeaseAddressEnv = "FREEBOX_E2E_DHCP_LEASE_IP"

// dhcpLeaseAddress returns the address the static lease spec may reserve.
//
// Accepted scope exception: client.Client exposes no DHCP pool or dynamic
// lease read, so the spec cannot discover a free address itself. By setting
// FREEBOX_E2E_DHCP_LEASE_IP the operator asserts that the address is inside
// the DHCP pool and unused; the spec is skipped otherwise. The checks below
// only catch the conflicts the client can see: the Freebox address, every
// static lease and every address the LAN browser knows.
func dhcpLeaseAddress(ctx context.Context, fbClient client.Client) string {
	ginkgo.GinkgoHelper()

	value, ok := os.LookupEnv(dhcpLeaseAddressEnv)
	if !ok || value == "" {
		ginkgo.Skip(fmt.Sprintf("the DHCP pool and dynamic leases cannot be read through the client: set %q to an address you assert is inside the DHCP pool and unused to run this spec", dhcpLeaseAddressEnv))
	}

	address := net.ParseIP(value).To4()
	gomega.Expect(address).ToNot(gomega.BeNil(), fmt.Sprintf("%q must be an IPv4 address, got %q", dhcpLeaseAddressEnv, value))

	lanConfig, err := fbClient.GetLanConfig(ctx)
	gomega.Expect(err).ToNot(gomega.HaveOccurred())

	if lanConfig.Mode != types.LanModeRouter {
		ginkgo.Skip(fmt.Sprintf("the Freebox LAN is in %q mode, static leases require %q mode", lanConfig.Mode, types.LanModeRouter))
	}

	gomega.Expect(address.String()).ToNot(gomega.Equal(lanConfig.IP), fmt.Sprintf("%q must not be the Freebox address", dhcpLeaseAddressEnv))

	leases, err := fbClient.ListDHCPStaticLease(ctx)
	gomega.Expect(err).ToNot(gomega.HaveOccurred())

	for _, lease := range leases {
		gomega.Expect(lease.IP).ToNot(gomega.Equal(address.String()), fmt.Sprintf("%q is already reserved by static lease %q", address.String(), lease.ID))
	}

	for _, host := range listLanHosts(ctx, fbClient) {
		for _, connectivity := range host.L3Connectivities {
			gomega.Expect(connectivity.Address).ToNot(gomega.Equal(address.String()), fmt.Sprintf("%q is already used by LAN host %q", address.String(), host.ID))
		}
	}

	return address.String()
}

// unusedLocallyAdministeredMAC returns a random unicast MAC address with the
// locally administered bit set that no static lease or LAN host uses.
func unusedLocallyAdministeredMAC(ctx context.Context, fbClient client.Client) string {
	ginkgo.GinkgoHelper()

	known := map[string]bool{}

	leases, err := fbClient.ListDHCPStaticLease(ctx)
	gomega.Expect(err).ToNot(gomega.HaveOccurred())

	for _, lease := range leases {
		known[strings.ToUpper(lease.Mac)] = true
	}

	for _, host := range listLanHosts(ctx, fbClient) {
		known[strings.ToUpper(host.L2Ident.ID)] = true
	}

	const attempts = 10

	for range attempts {
		mac := randomLocallyAdministeredMAC()
		if !known[mac] {
			return mac
		}
	}

	ginkgo.Fail("could not generate a MAC address unknown to the Freebox")

	return ""
}

func listLanHosts(ctx context.Context, fbClient client.Client) []types.LanInterfaceHost {
	ginkgo.GinkgoHelper()

	interfaces, err := fbClient.ListLanInterfaceInfo(ctx)
	gomega.Expect(err).ToNot(gomega.HaveOccurred())

	hosts := []types.LanInterfaceHost{}

	for _, iface := range interfaces {
		interfaceHosts, err := fbClient.GetLanInterface(ctx, iface.Name)
		gomega.Expect(err).ToNot(gomega.HaveOccurred())

		hosts = append(hosts, interfaceHosts...)
	}

	return hosts
}

func findStaticLeaseID(ctx context.Context, fbClient client.Client, mac string) string {
	ginkgo.GinkgoHelper()

	leases, err := fbClient.ListDHCPStaticLease(ctx)
	gomega.Expect(err).ToNot(gomega.HaveOccurred())

	for _, lease := range leases {
		if strings.EqualFold(lease.Mac, mac) {
			gomega.Expect(lease.ID).ToNot(gomega.BeEmpty())

			return lease.ID
		}
	}

	ginkgo.Fail(fmt.Sprintf("no static lease found for %q after creating it", mac))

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
