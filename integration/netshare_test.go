//go:build integration

package integration_test

import (
	"github.com/nikolalohinski/free-go/client"
	"github.com/nikolalohinski/free-go/types"
	"github.com/onsi/ginkgo/v2"
	"github.com/onsi/gomega"
)

var _ = ginkgo.Describe("netshare read-only scenarios", ginkgo.Label("read-only"), func() {
	var fbClient client.Client

	ginkgo.BeforeEach(func(ctx ginkgo.SpecContext) {
		var permissions types.Permissions
		fbClient, permissions = newAuthenticatedClient(ctx)
		requirePermission(permissions.Settings, "settings")
	})

	ginkgo.Context("getting Samba configuration", func() {
		ginkgo.It("should return the Samba configuration without error", func(ctx ginkgo.SpecContext) {
			cfg, err := fbClient.GetSambaConfiguration(ctx)
			gomega.Expect(err).ToNot(gomega.HaveOccurred())
			gomega.Expect(cfg.Workgroup).ToNot(gomega.BeEmpty())

			if cfg.LogonEnabled {
				gomega.Expect(cfg.LogonUser).ToNot(gomega.BeEmpty())
			}
		})
	})

	ginkgo.Context("getting AFP configuration", func() {
		ginkgo.It("should return the AFP configuration without error", func(ctx ginkgo.SpecContext) {
			cfg, err := fbClient.GetAFPConfiguration(ctx)
			gomega.Expect(err).ToNot(gomega.HaveOccurred())
			gomega.Expect(cfg.ServerType).To(gomega.BeElementOf(
				types.NetshareAFPServerTypePowerBook,
				types.NetshareAFPServerTypePowerMac,
				types.NetshareAFPServerTypeMacMini,
				types.NetshareAFPServerTypeIMac,
				types.NetshareAFPServerTypeMacBook,
				types.NetshareAFPServerTypeMacBookPro,
				types.NetshareAFPServerTypeMacBookAir,
				types.NetshareAFPServerTypeMacPro,
				types.NetshareAFPServerTypeAppleTV,
				types.NetshareAFPServerTypeAirport,
				types.NetshareAFPServerTypeXServe,
			))
		})
	})
})
