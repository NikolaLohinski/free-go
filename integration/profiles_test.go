//go:build integration

package integration_test

import (
	"github.com/nikolalohinski/free-go/client"
	"github.com/nikolalohinski/free-go/types"
	"github.com/onsi/ginkgo/v2"
	"github.com/onsi/gomega"
	"github.com/onsi/gomega/gstruct"
)

var _ = ginkgo.Describe("profiles scenarios", ginkgo.Label("read-only"), func() {
	var fbClient client.Client

	ginkgo.BeforeEach(func(ctx ginkgo.SpecContext) {
		var permissions types.Permissions
		fbClient, permissions = newAuthenticatedClient(ctx)
		requirePermission(permissions.Profile, "profile")
	})

	ginkgo.Context("listing profiles", func() {
		ginkgo.It("should return profiles without error", func(ctx ginkgo.SpecContext) {
			profiles, err := fbClient.ListProfiles(ctx)
			gomega.Expect(err).ToNot(gomega.HaveOccurred())

			for _, profile := range profiles {
				gomega.Expect(profile).To(gstruct.MatchFields(gstruct.IgnoreExtras, gstruct.Fields{
					"ID":   gomega.Not(gomega.BeZero()),
					"Name": gomega.Not(gomega.BeEmpty()),
				}))
			}
		})
	})
})
