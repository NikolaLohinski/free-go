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

var _ = ginkgo.Describe("vpn scenarios", ginkgo.Label("mutating", "own-resources"), func() {
	var fbClient client.Client

	ginkgo.BeforeEach(func(ctx ginkgo.SpecContext) {
		requireWriteOptIn()

		var permissions types.Permissions
		fbClient, permissions = newAuthenticatedClient(ctx)
		requirePermission(permissions.Settings, "settings")
	})

	ginkgo.Context("full lifecycle of a VPN user", func() {
		ginkgo.It("should create, read, list, download the client config of and delete a user", func(ctx ginkgo.SpecContext) {
			login := createVPNUser(ctx, fbClient)

			user, err := fbClient.GetVPNUser(ctx, login)
			gomega.Expect(err).ToNot(gomega.HaveOccurred())
			gomega.Expect(user).To(gstruct.MatchFields(gstruct.IgnoreExtras, gstruct.Fields{
				"Login":       gomega.Equal(login),
				"PasswordSet": gomega.BeTrue(),
			}))

			users, err := fbClient.ListVPNUsers(ctx)
			gomega.Expect(err).ToNot(gomega.HaveOccurred())
			gomega.Expect(users).To(gomega.ContainElement(gomega.HaveField("Login", login)))

			clientConfig, err := fbClient.GetVPNUserClientConfig(ctx, login)
			// Neither the raw error (which may carry the response body) nor
			// the profile (which embeds credentials) is ever printed.
			gomega.Expect(err == nil).To(gomega.BeTrue(), safeErrorDescription(err))
			gomega.Expect(strings.Contains(clientConfig, "remote ")).To(gomega.BeTrue(), "the VPN client config has no remote directive")

			gomega.Expect(fbClient.DeleteVPNUser(ctx, login)).To(gomega.Succeed())

			_, err = fbClient.GetVPNUser(ctx, login)
			gomega.Expect(err).To(gomega.MatchError(client.ErrVPNUserNotFound))
		})

		// The password is write-only and the IP reservation is the only other
		// writable field, so an update is only observable by reserving an
		// address of the live VPN client pool. That only runs on a Freebox
		// dedicated to these tests.
		ginkgo.It("should update the password and IP reservation of a user", func(ctx ginkgo.SpecContext) {
			if !envOptIn(isolatedDeviceEnv) {
				ginkgo.Skip(fmt.Sprintf("observing a VPN user update requires reserving an address of the live VPN client pool: set %q to \"true\" only on a Freebox dedicated to these tests", isolatedDeviceEnv))
			}

			reservation := unusedVPNReservation(ctx, fbClient)
			login := createVPNUser(ctx, fbClient)

			user, err := fbClient.GetVPNUser(ctx, login)
			gomega.Expect(err).ToNot(gomega.HaveOccurred())
			gomega.Expect(user.IPReservation).ToNot(gomega.Equal(reservation))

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
		})
	})
})

// createVPNUser creates a uniquely named VPN user and deletes it once the
// spec is over, unless the spec already did.
func createVPNUser(ctx context.Context, fbClient client.Client) string {
	ginkgo.GinkgoHelper()

	login := uniqueTestName("vpn")

	// Registered before the user is created: a create that fails after the
	// Freebox stored the user leaves nothing behind.
	deferDeleteVPNUser(fbClient, login)

	created, err := fbClient.CreateVPNUser(ctx, types.VPNUserPayload{
		Login:    login,
		Password: randomHex(8),
	})
	gomega.Expect(err).ToNot(gomega.HaveOccurred())

	gomega.Expect(created.Login).To(gomega.Equal(login))

	return login
}

// deferDeleteVPNUser registers the deletion of the VPN user this run created
// under login. The user is looked up again when the cleanup runs, so a failed
// create is a no-op and a user the spec already deleted is not an error.
func deferDeleteVPNUser(fbClient client.Client, login string) {
	ginkgo.GinkgoHelper()

	ginkgo.DeferCleanup(func(cleanupCtx ginkgo.SpecContext) {
		if !isOwnTestName(login) {
			return
		}

		users, err := fbClient.ListVPNUsers(cleanupCtx)
		gomega.Expect(err).ToNot(gomega.HaveOccurred())

		var unidentified []string

		for _, user := range users {
			if user.Login != login {
				continue
			}

			// Deleting with no login would target every VPN user of the
			// Freebox rather than this one.
			if user.Login == "" {
				unidentified = append(unidentified, missingIdentifier("VPN user", login))

				continue
			}

			err := fbClient.DeleteVPNUser(cleanupCtx, login)
			if errors.Is(err, client.ErrVPNUserNotFound) {
				continue
			}
			gomega.Expect(err).ToNot(gomega.HaveOccurred(), fmt.Sprintf("failed to delete VPN user %q", login))
		}

		gomega.Expect(unidentified).To(gomega.BeEmpty(), "failed to clean up the VPN users of this spec")
	})
}

// safeErrorDescription describes err without its text, which may include a
// raw response body: only the typed API error code is kept.
func safeErrorDescription(err error) string {
	var apiErr *client.APIError
	if errors.As(err, &apiErr) {
		return fmt.Sprintf("the Freebox API returned error code %q", apiErr.Code)
	}

	return "the request failed with a non-API error (details withheld)"
}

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
