//go:build integration

package integration_test

import (
	"github.com/nikolalohinski/free-go/client"
	"github.com/nikolalohinski/free-go/types"
	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
)

var _ = Describe("netshare read-only scenarios", func() {
	var fbClient client.Client

	BeforeEach(func(ctx SpecContext) {
		var permissions types.Permissions
		fbClient, permissions = newAuthenticatedClient(ctx)
		requirePermission(permissions.Settings, "settings")
	})

	Context("getting Samba configuration", func() {
		It("should return the Samba configuration without error", func(ctx SpecContext) {
			cfg, err := fbClient.GetSambaConfiguration(ctx)
			Expect(err).ToNot(HaveOccurred())
			Expect(cfg).To(BeAssignableToTypeOf(types.SambaConfiguration{}))

			if cfg.FileShareEnabled {
				Expect(cfg.Workgroup).ToNot(BeEmpty())
			}
		})
	})

	Context("getting AFP configuration", func() {
		It("should return the AFP configuration without error", func(ctx SpecContext) {
			cfg, err := fbClient.GetAFPConfiguration(ctx)
			Expect(err).ToNot(HaveOccurred())
			Expect(cfg).To(BeAssignableToTypeOf(types.AFPConfiguration{}))
		})
	})
})
