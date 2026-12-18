//go:build integration

package integration_test

import (
	"github.com/nikolalohinski/free-go/client"
	"github.com/onsi/ginkgo/v2"
	"github.com/onsi/gomega"
	"github.com/onsi/gomega/gstruct"
)

var _ = ginkgo.Describe("lan browser scenarios", ginkgo.Label("read-only"), func() {
	var fbClient client.Client

	ginkgo.BeforeEach(func(ctx ginkgo.SpecContext) {
		fbClient, _ = newAuthenticatedClient(ctx)
	})

	ginkgo.Context("listing LAN interfaces and hosts", func() {
		ginkgo.It("should list interfaces, read hosts, and look up a host when present", func(ctx ginkgo.SpecContext) {
			interfaces, err := fbClient.ListLanInterfaceInfo(ctx)
			gomega.Expect(err).ToNot(gomega.HaveOccurred())
			gomega.Expect(interfaces).ToNot(gomega.BeEmpty())

			selected := interfaces[0]
			for _, iface := range interfaces {
				gomega.Expect(iface).To(gstruct.MatchFields(gstruct.IgnoreExtras, gstruct.Fields{
					"Name":      gomega.Not(gomega.BeEmpty()),
					"HostCount": gomega.BeNumerically(">=", 0),
				}))

				if iface.HostCount > 0 && selected.HostCount == 0 {
					selected = iface
				}
			}

			hosts, err := fbClient.GetLanInterface(ctx, selected.Name)
			gomega.Expect(err).ToNot(gomega.HaveOccurred())

			if len(hosts) > 0 {
				host, err := fbClient.GetLanInterfaceHost(ctx, selected.Name, hosts[0].ID)
				gomega.Expect(err).ToNot(gomega.HaveOccurred())
				gomega.Expect(host).To(gstruct.MatchFields(gstruct.IgnoreExtras, gstruct.Fields{
					"ID": gomega.Equal(hosts[0].ID),
					"L2Ident": gstruct.MatchFields(gstruct.IgnoreExtras, gstruct.Fields{
						"ID": gomega.Not(gomega.BeEmpty()),
					}),
				}))
			}
		})

		ginkgo.It("should return ErrInterfaceNotFound for an unknown interface", func(ctx ginkgo.SpecContext) {
			_, err := fbClient.GetLanInterface(ctx, uniqueTestName("iface"))
			gomega.Expect(err).To(gomega.MatchError(client.ErrInterfaceNotFound))
		})
	})
})
