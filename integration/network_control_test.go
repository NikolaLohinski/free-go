//go:build integration

package integration_test

import (
	"github.com/nikolalohinski/free-go/client"
	"github.com/nikolalohinski/free-go/types"
	"github.com/onsi/ginkgo/v2"
	"github.com/onsi/gomega"
	"github.com/onsi/gomega/gstruct"
)

var _ = ginkgo.Describe("network control read-only scenarios", ginkgo.Label("read-only"), func() {
	var fbClient client.Client

	ginkgo.BeforeEach(func(ctx ginkgo.SpecContext) {
		var permissions types.Permissions
		fbClient, permissions = newAuthenticatedClient(ctx)
		requirePermission(permissions.Parental, "parental")
	})

	ginkgo.Context("listing and reading network control entries", func() {
		ginkgo.It("should list network control entries and read one when present", func(ctx ginkgo.SpecContext) {
			entries, err := fbClient.ListNetworkControl(ctx)
			gomega.Expect(err).ToNot(gomega.HaveOccurred())

			if len(entries) > 0 {
				entry, err := fbClient.GetNetworkControl(ctx, entries[0].ProfileID)
				gomega.Expect(err).ToNot(gomega.HaveOccurred())
				gomega.Expect(entry).To(gstruct.MatchFields(gstruct.IgnoreExtras, gstruct.Fields{
					"ProfileID": gomega.Equal(entries[0].ProfileID),
					"CurrentMode": gomega.Or(
						gomega.Equal(types.RuleModeAllowed),
						gomega.Equal(types.RuleModeDenied),
						gomega.Equal(types.RuleModeWebOnly),
					),
				}))
			}
		})
	})
})
