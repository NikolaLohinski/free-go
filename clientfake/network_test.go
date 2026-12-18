package clientfake_test

import (
	"errors"

	"github.com/nikolalohinski/free-go/client"
	"github.com/nikolalohinski/free-go/clientfake"
	"github.com/nikolalohinski/free-go/types"
	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
)

var _ = Describe("Network, DHCP, LAN, and port forwarding", func() {
	var fake *clientfake.Fake

	BeforeEach(func(_ SpecContext) {
		fake = clientfake.New()
	})

	It("supports port forwarding CRUD with LAN host enrichment and typed errors", func(ctx SpecContext) {
		fake.SeedLanInterface("pub", types.LanInterfaceHost{
			ID:          "ether-aa:bb:cc:dd:ee:01",
			PrimaryName: "web-box",
			L2Ident:     types.L2Ident{ID: "AA:BB:CC:DD:EE:01", Type: types.MacAddress},
			L3Connectivities: []types.LanHostL3Connectivity{
				{Address: "192.168.1.10", Type: types.IPV4, Active: true},
			},
		})

		enabled := true
		created, err := fake.CreatePortForwardingRule(ctx, types.PortForwardingRulePayload{
			Enabled:      &enabled,
			IPProtocol:   types.TCP,
			WanPortStart: 443,
			WanPortEnd:   443,
			LanIP:        "192.168.1.10",
			LanPort:      8443,
			Comment:      "https",
		})
		Expect(err).NotTo(HaveOccurred())
		Expect(created.ID).To(Equal(int64(1)))
		Expect(created.Valid).To(BeTrue())
		Expect(created.SourceIP).To(Equal("0.0.0.0"))
		Expect(created.Hostname).To(Equal("web-box"))
		Expect(created.Host).NotTo(BeNil())

		fake.SeedPortForwardingRule(types.PortForwardingRule{
			ID: 10,
			PortForwardingRulePayload: types.PortForwardingRulePayload{
				LanIP: "192.168.1.20",
			},
		})
		next, err := fake.CreatePortForwardingRule(ctx, types.PortForwardingRulePayload{
			LanIP: "192.168.1.30",
		})
		Expect(err).NotTo(HaveOccurred())
		Expect(next.ID).To(Equal(int64(11)))

		rules, err := fake.ListPortForwardingRules(ctx)
		Expect(err).NotTo(HaveOccurred())
		Expect(rules).To(HaveLen(3))
		Expect(rules[0].ID).To(Equal(int64(1)))
		Expect(rules[1].ID).To(Equal(int64(10)))
		Expect(rules[2].ID).To(Equal(int64(11)))

		fetched, err := fake.GetPortForwardingRule(ctx, created.ID)
		Expect(err).NotTo(HaveOccurred())
		Expect(fetched.Comment).To(Equal("https"))

		updated, err := fake.UpdatePortForwardingRule(ctx, created.ID, types.PortForwardingRulePayload{
			LanIP:   "192.168.1.99",
			Comment: "updated",
		})
		Expect(err).NotTo(HaveOccurred())
		Expect(updated.Comment).To(Equal("updated"))
		Expect(updated.Host).To(BeNil())

		Expect(fake.DeletePortForwardingRule(ctx, created.ID)).To(Succeed())
		_, err = fake.GetPortForwardingRule(ctx, created.ID)
		Expect(err).To(Equal(client.ErrPortForwardingRuleNotFound))
		_, err = fake.UpdatePortForwardingRule(ctx, 999, types.PortForwardingRulePayload{})
		Expect(err).To(Equal(client.ErrPortForwardingRuleNotFound))
		Expect(fake.DeletePortForwardingRule(ctx, 999)).To(Equal(client.ErrPortForwardingRuleNotFound))
	})

	It("supports DHCP static leases with case-insensitive MACs and compound not-found errors", func(ctx SpecContext) {
		host, err := fake.CreateDHCPStaticLease(ctx, types.DHCPStaticLeasePayload{
			Mac:      "aa:bb:cc:dd:ee:11",
			IP:       "192.168.1.50",
			Hostname: "nas",
			Comment:  "storage",
		})
		Expect(err).NotTo(HaveOccurred())
		Expect(host.ID).To(Equal("AA:BB:CC:DD:EE:11"))

		// Duplicate MAC returns APIError{Code: "exists"}.
		_, err = fake.CreateDHCPStaticLease(ctx, types.DHCPStaticLeasePayload{
			Mac: "AA:BB:CC:DD:EE:11",
			IP:  "192.168.1.51",
		})
		var apiErr *client.APIError
		Expect(errors.As(err, &apiErr)).To(BeTrue())
		Expect(apiErr.Code).To(Equal("exists"))

		lease, err := fake.GetDHCPStaticLease(ctx, "aa:bb:cc:dd:ee:11")
		Expect(err).NotTo(HaveOccurred())
		Expect(lease.IP).To(Equal("192.168.1.50"))
		Expect(lease.Hostname).To(Equal("nas"))

		updatedHost, err := fake.UpdateDHCPStaticLease(ctx, "aa:bb:cc:dd:ee:11", types.DHCPStaticLeasePayload{
			IP:       "192.168.1.55",
			Hostname: "nas2",
			Comment:  "moved",
		})
		Expect(err).NotTo(HaveOccurred())
		Expect(updatedHost.PrimaryName).To(Equal("nas2"))
		Expect(updatedHost.L3Connectivities[0].Address).To(Equal("192.168.1.55"))

		fake.SeedDHCPStaticLease(types.DHCPStaticLeaseInfo{
			Mac: "00:11:22:33:44:55",
			IP:  "192.168.1.60",
		})
		leases, err := fake.ListDHCPStaticLease(ctx)
		Expect(err).NotTo(HaveOccurred())
		Expect(leases).To(HaveLen(2))
		Expect(leases[0].ID).To(Equal("00:11:22:33:44:55"))
		Expect(leases[1].ID).To(Equal("AA:BB:CC:DD:EE:11"))

		Expect(fake.DeleteDHCPStaticLease(ctx, "aa:bb:cc:dd:ee:11")).To(Succeed())

		// Missing lease matches both client.ErrDHCPStaticLeaseNotFound and *client.APIError{Code: "noent"}.
		_, err = fake.GetDHCPStaticLease(ctx, "aa:bb:cc:dd:ee:11")
		Expect(errors.Is(err, client.ErrDHCPStaticLeaseNotFound)).To(BeTrue())
		Expect(errors.As(err, &apiErr)).To(BeTrue())
		Expect(apiErr.Code).To(Equal("noent"))

		var updateAPIErr *client.APIError
		_, err = fake.UpdateDHCPStaticLease(ctx, "aa:bb:cc:dd:ee:11", types.DHCPStaticLeasePayload{})
		Expect(errors.Is(err, client.ErrDHCPStaticLeaseNotFound)).To(BeTrue())
		Expect(errors.As(err, &updateAPIErr)).To(BeTrue())
		Expect(updateAPIErr.Code).To(Equal("noent"))

		var deleteAPIErr *client.APIError
		err = fake.DeleteDHCPStaticLease(ctx, "aa:bb:cc:dd:ee:11")
		Expect(errors.Is(err, client.ErrDHCPStaticLeaseNotFound)).To(BeTrue())
		Expect(errors.As(err, &deleteAPIErr)).To(BeTrue())
		Expect(deleteAPIErr.Code).To(Equal("noent"))
	})

	It("supports LAN config and LAN browser operations", func(ctx SpecContext) {
		cfg, err := fake.GetLanConfig(ctx)
		Expect(err).NotTo(HaveOccurred())
		Expect(cfg.IP).To(Equal("192.168.1.254"))

		cfg.Name = "Updated Freebox"
		updated, err := fake.UpdateLanConfig(ctx, cfg)
		Expect(err).NotTo(HaveOccurred())
		Expect(updated.Name).To(Equal("Updated Freebox"))

		fake.SeedLanConfig(types.LanConfig{IP: "10.0.0.1", Mode: types.LanModeBridge})
		seeded, err := fake.GetLanConfig(ctx)
		Expect(err).NotTo(HaveOccurred())
		Expect(seeded.IP).To(Equal("10.0.0.1"))

		fake.SeedLanInterface("pub",
			types.LanInterfaceHost{ID: "h2", PrimaryName: "two"},
			types.LanInterfaceHost{ID: "h1", PrimaryName: "one"},
		)
		fake.SeedLanInterface("guest")

		infos, err := fake.ListLanInterfaceInfo(ctx)
		Expect(err).NotTo(HaveOccurred())
		Expect(infos).To(Equal([]types.LanInfo{
			{Name: "guest", HostCount: 0},
			{Name: "pub", HostCount: 2},
		}))

		hosts, err := fake.GetLanInterface(ctx, "pub")
		Expect(err).NotTo(HaveOccurred())
		Expect(hosts).To(HaveLen(2))
		Expect(hosts[0].ID).To(Equal("h1"))
		Expect(hosts[1].ID).To(Equal("h2"))

		host, err := fake.GetLanInterfaceHost(ctx, "pub", "h1")
		Expect(err).NotTo(HaveOccurred())
		Expect(host.PrimaryName).To(Equal("one"))

		Expect(fake.DeleteLanInterfaceHost(ctx, "pub", "h1")).To(Succeed())
		_, err = fake.GetLanInterfaceHost(ctx, "pub", "h1")
		Expect(err).To(Equal(client.ErrInterfaceHostNotFound))

		_, err = fake.GetLanInterface(ctx, "missing")
		Expect(err).To(Equal(client.ErrInterfaceNotFound))
		_, err = fake.GetLanInterfaceHost(ctx, "missing", "h1")
		Expect(err).To(Equal(client.ErrInterfaceNotFound))
		Expect(fake.DeleteLanInterfaceHost(ctx, "missing", "h1")).To(Equal(client.ErrInterfaceNotFound))
		Expect(fake.DeleteLanInterfaceHost(ctx, "pub", "missing")).To(Equal(client.ErrInterfaceHostNotFound))
	})
})
