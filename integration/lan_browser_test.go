//go:build integration

package integration_test

import (
	"github.com/nikolalohinski/free-go/client"
	"github.com/nikolalohinski/free-go/types"
	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	. "github.com/onsi/gomega/gstruct"
)

var _ = Describe("lan browser scenarios", func() {
	var fbClient client.Client

	BeforeEach(func(ctx SpecContext) {
		fbClient, _ = newAuthenticatedClient(ctx)
	})

	Context("listing LAN interfaces and hosts", func() {
		It("should list interfaces, read hosts, and look up a host when present", func(ctx SpecContext) {
			interfaces, err := fbClient.ListLanInterfaceInfo(ctx)
			Expect(err).ToNot(HaveOccurred())
			Expect(interfaces).ToNot(BeEmpty())

			selected := interfaces[0]
			for _, iface := range interfaces {
				Expect(iface).To(MatchFields(IgnoreExtras, Fields{
					"Name":      Not(BeEmpty()),
					"HostCount": BeNumerically(">=", 0),
				}))

				if iface.HostCount > 0 && selected.HostCount == 0 {
					selected = iface
				}
			}

			hosts, err := fbClient.GetLanInterface(ctx, selected.Name)
			Expect(err).ToNot(HaveOccurred())
			Expect(hosts).To(BeAssignableToTypeOf([]types.LanInterfaceHost{}))

			if len(hosts) > 0 {
				host, err := fbClient.GetLanInterfaceHost(ctx, selected.Name, hosts[0].ID)
				Expect(err).ToNot(HaveOccurred())
				Expect(host).To(MatchFields(IgnoreExtras, Fields{
					"ID": Equal(hosts[0].ID),
					"L2Ident": MatchFields(IgnoreExtras, Fields{
						"ID": Not(BeEmpty()),
					}),
				}))
			}
		})

		It("should return ErrInterfaceNotFound for an unknown interface", func(ctx SpecContext) {
			_, err := fbClient.GetLanInterface(ctx, uniqueTestName("iface"))
			Expect(err).To(MatchError(client.ErrInterfaceNotFound))
		})
	})
})
