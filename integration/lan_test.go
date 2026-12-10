//go:build integration

package integration_test

import (
	"github.com/nikolalohinski/free-go/client"
	"github.com/nikolalohinski/free-go/types"
	"github.com/onsi/ginkgo/v2"
	"github.com/onsi/gomega"
	"github.com/onsi/gomega/gstruct"
)

var _ = ginkgo.Describe("lan scenarios", ginkgo.Label("read-only"), func() {
	var fbClient client.Client

	ginkgo.BeforeEach(func(ctx ginkgo.SpecContext) {
		fbClient, _ = newAuthenticatedClient(ctx)
	})

	ginkgo.Context("getting LAN configuration", func() {
		ginkgo.It("should return valid LAN config", func(ctx ginkgo.SpecContext) {
			cfg, err := fbClient.GetLanConfig(ctx)
			gomega.Expect(err).ToNot(gomega.HaveOccurred())
			gomega.Expect(cfg).To(gstruct.MatchFields(gstruct.IgnoreExtras, gstruct.Fields{
				"Name": gomega.Not(gomega.BeEmpty()),
				"Mode": gomega.Or(gomega.Equal(types.LanModeRouter), gomega.Equal(types.LanModeBridge)),
			}))

			if cfg.Mode == types.LanModeRouter {
				gomega.Expect(cfg.IP).ToNot(gomega.BeEmpty())
			}
		})
	})
})
