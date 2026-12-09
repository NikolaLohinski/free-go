//go:build integration

package integration_test

import (
	"github.com/nikolalohinski/free-go/client"
	"github.com/nikolalohinski/free-go/types"
	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	. "github.com/onsi/gomega/gstruct"
)

var _ = Describe("network control read-only scenarios", func() {
	var fbClient client.Client

	BeforeEach(func(ctx SpecContext) {
		var permissions types.Permissions
		fbClient, permissions = newAuthenticatedClient(ctx)
		requirePermission(permissions.Parental, "parental")
	})

	Context("listing and reading network control entries", func() {
		It("should list network control entries and read one when present", func(ctx SpecContext) {
			entries, err := fbClient.ListNetworkControl(ctx)
			Expect(err).ToNot(HaveOccurred())
			Expect(entries).To(BeAssignableToTypeOf([]types.NetworkControlInfo{}))

			if len(entries) > 0 {
				entry, err := fbClient.GetNetworkControl(ctx, entries[0].ProfileID)
				Expect(err).ToNot(HaveOccurred())
				Expect(entry).To(MatchFields(IgnoreExtras, Fields{
					"ProfileID": Equal(entries[0].ProfileID),
					"CurrentMode": Or(
						Equal(types.RuleModeAllowed),
						Equal(types.RuleModeDenied),
						Equal(types.RuleModeWebOnly),
					),
				}))
			}
		})
	})
})
