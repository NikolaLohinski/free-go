//go:build integration

package integration_test

import (
	"errors"
	"fmt"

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

			updated, err := fbClient.UpdateVPNUser(ctx, login, types.VPNUserPayload{
				Login:    login,
				Password: randomHex(8),
			})
			gomega.Expect(err).ToNot(gomega.HaveOccurred())
			gomega.Expect(updated.Login).To(gomega.Equal(login))

			users, err := fbClient.ListVPNUsers(ctx)
			gomega.Expect(err).ToNot(gomega.HaveOccurred())
			gomega.Expect(users).To(gomega.ContainElement(gomega.HaveField("Login", login)))

			clientConfig, err := fbClient.GetVPNUserClientConfig(ctx, login)
			gomega.Expect(err).ToNot(gomega.HaveOccurred())
			gomega.Expect(clientConfig).To(gomega.ContainSubstring("remote "))

			gomega.Expect(fbClient.DeleteVPNUser(ctx, login)).To(gomega.Succeed())

			_, err = fbClient.GetVPNUser(ctx, login)
			gomega.Expect(err).To(gomega.MatchError(client.ErrVPNUserNotFound))
		})
	})
})
