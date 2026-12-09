//go:build integration

package integration_test

import (
	"context"
	"encoding/binary"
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

var _ = ginkgo.Describe("vpn scenarios", func() {
	var fbClient client.Client

	ginkgo.BeforeEach(func(ctx ginkgo.SpecContext) {
		var permissions types.Permissions
		fbClient, permissions = newAuthenticatedClient(ctx)
		requirePermission(permissions.Settings, "settings")
	})

	ginkgo.Context("full lifecycle of a VPN user", ginkgo.Label("mutating", "own-resources"), func() {
		ginkgo.BeforeEach(func() {
			requireWriteOptIn()
		})

		ginkgo.It("should create, read, update, list, download the client config of and delete a user", func(ctx ginkgo.SpecContext) {
			login := uniqueTestName("vpn")
			reservation := unusedVPNReservation(ctx, fbClient)

			created, err := fbClient.CreateVPNUser(ctx, types.VPNUserPayload{
				Login:    login,
				Password: randomHex(8),
			})
			gomega.Expect(err).ToNot(gomega.HaveOccurred())

			ginkgo.DeferCleanup(func(cleanupCtx ginkgo.SpecContext) {
				err := fbClient.DeleteVPNUser(cleanupCtx, login)
				if errors.Is(err, client.ErrVPNUserNotFound) {
					return
				}
				gomega.Expect(err).ToNot(gomega.HaveOccurred(), fmt.Sprintf("failed to delete VPN user %q", login))
			})

			gomega.Expect(created.Login).To(gomega.Equal(login))

			user, err := fbClient.GetVPNUser(ctx, login)
			gomega.Expect(err).ToNot(gomega.HaveOccurred())
			gomega.Expect(user).To(gstruct.MatchFields(gstruct.IgnoreExtras, gstruct.Fields{
				"Login":       gomega.Equal(login),
				"PasswordSet": gomega.BeTrue(),
			}))

			gomega.Expect(user.IPReservation).ToNot(gomega.Equal(reservation))

			// The password is write-only, so the update also sets an IP
			// reservation: re-reading it proves the update was applied.
			updated, err := fbClient.UpdateVPNUser(ctx, login, types.VPNUserPayload{
				Login:         login,
				Password:      randomHex(8),
				IPReservation: reservation,
			})
			gomega.Expect(err).ToNot(gomega.HaveOccurred())
			gomega.Expect(updated.Login).To(gomega.Equal(login))

			reread, err := fbClient.GetVPNUser(ctx, login)
			gomega.Expect(err).ToNot(gomega.HaveOccurred())
			gomega.Expect(reread).To(gstruct.MatchFields(gstruct.IgnoreExtras, gstruct.Fields{
				"Login":         gomega.Equal(login),
				"PasswordSet":   gomega.BeTrue(),
				"IPReservation": gomega.Equal(reservation),
			}))

			users, err := fbClient.ListVPNUsers(ctx)
			gomega.Expect(err).ToNot(gomega.HaveOccurred())
			gomega.Expect(users).To(gomega.ContainElement(gomega.HaveField("Login", login)))

			clientConfig, err := fbClient.GetVPNUserClientConfig(ctx, login)
			gomega.Expect(err).ToNot(gomega.HaveOccurred())
			// The profile embeds credentials: never hand it to a matcher
			// that would print it on failure.
			gomega.Expect(strings.Contains(clientConfig, "remote ")).To(gomega.BeTrue(), "the VPN client config has no remote directive")

			gomega.Expect(fbClient.DeleteVPNUser(ctx, login)).To(gomega.Succeed())

			_, err = fbClient.GetVPNUser(ctx, login)
			gomega.Expect(err).To(gomega.MatchError(client.ErrVPNUserNotFound))
		})
	})
})

// unusedVPNReservation returns an address of the OpenVPN routed client pool
// that no VPN user has reserved, starting from the end of the pool. The spec
// is skipped when the Freebox exposes no IPv4 client pool.
func unusedVPNReservation(ctx context.Context, fbClient client.Client) string {
	ginkgo.GinkgoHelper()

	serverConfig, err := fbClient.GetVPNServerConfig(ctx, types.VPNServerIDOpenVPNRouted)
	gomega.Expect(err).ToNot(gomega.HaveOccurred())

	start := net.ParseIP(serverConfig.IPStart).To4()
	end := net.ParseIP(serverConfig.IPEnd).To4()
	if start == nil || end == nil {
		ginkgo.Skip(fmt.Sprintf("the OpenVPN routed server exposes no IPv4 client pool (start %q, end %q) to reserve an address from", serverConfig.IPStart, serverConfig.IPEnd))
	}

	users, err := fbClient.ListVPNUsers(ctx)
	gomega.Expect(err).ToNot(gomega.HaveOccurred())

	reserved := make(map[string]bool, len(users))
	for _, user := range users {
		reserved[user.IPReservation] = true
	}

	first := binary.BigEndian.Uint32(start)
	for candidate := binary.BigEndian.Uint32(end); candidate >= first && candidate > 0; candidate-- {
		address := make(net.IP, net.IPv4len)
		binary.BigEndian.PutUint32(address, candidate)

		if !reserved[address.String()] {
			return address.String()
		}
	}

	ginkgo.Skip(fmt.Sprintf("every address of the OpenVPN routed client pool %q-%q is reserved", serverConfig.IPStart, serverConfig.IPEnd))

	return ""
}
