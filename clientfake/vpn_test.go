package clientfake_test

import (
	"context"
	"errors"

	"github.com/nikolalohinski/free-go/client"
	"github.com/nikolalohinski/free-go/clientfake"
	"github.com/nikolalohinski/free-go/types"
	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
)

var _ = Describe("VPN", func() {
	var (
		ctx  context.Context
		fake *clientfake.Fake
	)

	BeforeEach(func() {
		ctx = context.Background()
		fake = clientfake.New()
	})

	It("manages built-in VPN server configs and preserves read-only fields", func() {
		routed, err := fake.GetVPNServerConfig(ctx, types.VPNServerIDOpenVPNRouted)
		Expect(err).NotTo(HaveOccurred())
		Expect(routed.Port).To(Equal(int64(1194)))
		Expect(routed.IPStart).To(Equal("192.168.27.1"))

		updated, err := fake.UpdateVPNServerConfig(ctx, types.VPNServerIDOpenVPNRouted, types.VPNServerConfig{
			Enabled:    true,
			EnableIPv4: true,
			Port:       4443,
			IPStart:    "10.0.0.1", // read-only, must be preserved
			ConfOpenVPN: &types.OpenVPNConfig{
				UseTCP: true,
			},
		})
		Expect(err).NotTo(HaveOccurred())
		Expect(updated.Enabled).To(BeTrue())
		Expect(updated.Port).To(Equal(int64(4443)))
		Expect(updated.IPStart).To(Equal("192.168.27.1"))
		Expect(updated.ConfOpenVPN).NotTo(BeNil())
		Expect(updated.ConfOpenVPN.UseTCP).To(BeTrue())
		Expect(updated.ConfOpenVPN.Cipher).To(Equal(types.OpenVPNCipherAES256))

		// Unknown server ID returns APIError{Code: "noent"}.
		_, err = fake.GetVPNServerConfig(ctx, types.VPNServerID("unknown"))
		var apiErr *client.APIError
		Expect(errors.As(err, &apiErr)).To(BeTrue())
		Expect(apiErr.Code).To(Equal("noent"))

		fake.SeedVPNServerConfig(types.VPNServerIDPPTP, types.VPNServerConfig{
			Type:    types.VPNServerTypePPTP,
			Enabled: true,
			Port:    1723,
		})
		pptp, err := fake.GetVPNServerConfig(ctx, types.VPNServerIDPPTP)
		Expect(err).NotTo(HaveOccurred())
		Expect(pptp.ID).To(Equal(types.VPNServerIDPPTP))
		Expect(pptp.Enabled).To(BeTrue())
	})

	It("manages VPN users and generates deterministic .ovpn client configs", func() {
		created, err := fake.CreateVPNUser(ctx, types.VPNUserPayload{
			Login:         "alice",
			Password:      "super-secret",
			IPReservation: "192.168.27.10",
		})
		Expect(err).NotTo(HaveOccurred())
		Expect(created).To(Equal(types.VPNUser{
			Login:         "alice",
			PasswordSet:   true,
			IPReservation: "192.168.27.10",
		}))

		// Duplicate user returns APIError{Code: "exists"}.
		_, err = fake.CreateVPNUser(ctx, types.VPNUserPayload{Login: "alice"})
		var apiErr *client.APIError
		Expect(errors.As(err, &apiErr)).To(BeTrue())
		Expect(apiErr.Code).To(Equal("exists"))

		fake.SeedVPNUser(types.VPNUserPayload{Login: "bob", Password: "pw"})
		users, err := fake.ListVPNUsers(ctx)
		Expect(err).NotTo(HaveOccurred())
		Expect(users).To(HaveLen(2))
		Expect(users[0].Login).To(Equal("alice"))
		Expect(users[1].Login).To(Equal("bob"))

		updated, err := fake.UpdateVPNUser(ctx, "alice", types.VPNUserPayload{
			Password: "rotated",
		})
		Expect(err).NotTo(HaveOccurred())
		Expect(updated.PasswordSet).To(BeTrue())
		Expect(updated.IPReservation).To(Equal("192.168.27.10"))

		fetched, err := fake.GetVPNUser(ctx, "alice")
		Expect(err).NotTo(HaveOccurred())
		Expect(fetched).To(Equal(updated))

		ovpn, err := fake.GetVPNUserClientConfig(ctx, "alice")
		Expect(err).NotTo(HaveOccurred())
		Expect(ovpn).To(ContainSubstring("proto udp"))
		Expect(ovpn).To(ContainSubstring("remote fake.fbxos.fr 1194"))
		Expect(ovpn).To(ContainSubstring("cipher aes256"))
		Expect(ovpn).To(ContainSubstring("# user: alice"))

		Expect(fake.DeleteVPNUser(ctx, "alice")).To(Succeed())
		_, err = fake.GetVPNUser(ctx, "alice")
		Expect(err).To(Equal(client.ErrVPNUserNotFound))
		_, err = fake.UpdateVPNUser(ctx, "alice", types.VPNUserPayload{})
		Expect(err).To(Equal(client.ErrVPNUserNotFound))
		_, err = fake.GetVPNUserClientConfig(ctx, "alice")
		Expect(err).To(Equal(client.ErrVPNUserNotFound))
		Expect(fake.DeleteVPNUser(ctx, "alice")).To(Equal(client.ErrVPNUserNotFound))
	})
})
