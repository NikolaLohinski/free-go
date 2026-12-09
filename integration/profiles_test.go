//go:build integration

package integration_test

import (
	"github.com/nikolalohinski/free-go/client"
	"github.com/nikolalohinski/free-go/types"
	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	. "github.com/onsi/gomega/gstruct"
)

var _ = Describe("profiles scenarios", func() {
	var fbClient client.Client

	BeforeEach(func(ctx SpecContext) {
		var permissions types.Permissions
		fbClient, permissions = newAuthenticatedClient(ctx)
		requirePermission(permissions.Profile, "profile")
	})

	Context("listing profiles", func() {
		It("should return profiles without error", func(ctx SpecContext) {
			profiles, err := fbClient.ListProfiles(ctx)
			Expect(err).ToNot(HaveOccurred())
			Expect(profiles).To(BeAssignableToTypeOf([]types.Profile{}))

			for _, profile := range profiles {
				Expect(profile).To(MatchFields(IgnoreExtras, Fields{
					"ID":   Not(BeZero()),
					"Name": Not(BeEmpty()),
				}))
			}
		})
	})
})
