package clientfake_test

import (
	"context"

	"github.com/nikolalohinski/free-go/client"
	"github.com/nikolalohinski/free-go/clientfake"
	"github.com/nikolalohinski/free-go/types"
	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
)

var _ = Describe("Profiles and Network Control", func() {
	var (
		ctx  context.Context
		fake *clientfake.Fake
	)

	BeforeEach(func() {
		ctx = context.Background()
		fake = clientfake.New()
	})

	It("lists seeded profiles sorted by ID and manages network control rules", func() {
		fake.SeedProfile(types.Profile{ID: 2, Name: "Kids"})
		fake.SeedProfile(types.Profile{ID: 1, Name: "Adults"})

		profiles, err := fake.ListProfiles(ctx)
		Expect(err).NotTo(HaveOccurred())
		Expect(profiles).To(Equal([]types.Profile{
			{ID: 1, Name: "Adults"},
			{ID: 2, Name: "Kids"},
		}))

		fake.SeedLanInterface("pub", types.LanInterfaceHost{
			ID:          "tablet",
			PrimaryName: "Kids Tablet",
			L2Ident:     types.L2Ident{ID: "11:22:33:44:55:66", Type: types.MacAddress},
		})
		fake.SeedNetworkControl(types.NetworkControlInfo{
			ProfileID:   2,
			CurrentMode: types.RuleModeAllowed,
			RuleMode:    types.RuleModeAllowed,
			Macs:        []string{"11:22:33:44:55:66"},
		})

		listed, err := fake.ListNetworkControl(ctx)
		Expect(err).NotTo(HaveOccurred())
		Expect(listed).To(HaveLen(1))
		Expect(listed[0].Hosts).To(HaveLen(1))
		Expect(listed[0].Hosts[0].PrimaryName).To(Equal("Kids Tablet"))

		got, err := fake.GetNetworkControl(ctx, 2)
		Expect(err).NotTo(HaveOccurred())
		Expect(got.CurrentMode).To(Equal(types.RuleModeAllowed))

		updated, err := fake.UpdateNetworkControl(ctx, types.NetworkControlPayload{
			ProfileID:    2,
			Override:     true,
			OverrideMode: types.RuleModeDenied,
			RuleMode:     types.RuleModeAllowed,
		})
		Expect(err).NotTo(HaveOccurred())
		Expect(updated.CurrentMode).To(Equal(types.RuleModeDenied))

		clearedOverride, err := fake.UpdateNetworkControl(ctx, types.NetworkControlPayload{
			ProfileID: 2,
			Override:  false,
			RuleMode:  types.RuleModeWebOnly,
		})
		Expect(err).NotTo(HaveOccurred())
		Expect(clearedOverride.CurrentMode).To(Equal(types.RuleModeWebOnly))

		_, err = fake.GetNetworkControl(ctx, 99)
		Expect(err).To(Equal(client.ErrNetworkControlNotFound))
		_, err = fake.UpdateNetworkControl(ctx, types.NetworkControlPayload{ProfileID: 99})
		Expect(err).To(Equal(client.ErrNetworkControlNotFound))
	})
})
