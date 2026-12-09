//go:build integration

package integration_test

import (
	"github.com/nikolalohinski/free-go/client"
	"github.com/nikolalohinski/free-go/types"
	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	. "github.com/onsi/gomega/gstruct"
)

var _ = Describe("lan scenarios", func() {
	var fbClient client.Client

	BeforeEach(func(ctx SpecContext) {
		fbClient, _ = newAuthenticatedClient(ctx)
	})

	Context("getting LAN configuration", func() {
		It("should return valid LAN config", func(ctx SpecContext) {
			cfg, err := fbClient.GetLanConfig(ctx)
			Expect(err).ToNot(HaveOccurred())
			Expect(cfg).To(MatchFields(IgnoreExtras, Fields{
				"Name": Not(BeEmpty()),
				"Mode": Or(Equal(types.LanModeRouter), Equal(types.LanModeBridge)),
			}))

			if cfg.Mode == types.LanModeRouter {
				Expect(cfg.IP).ToNot(BeEmpty())
			}
		})
	})
})
