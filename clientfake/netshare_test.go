package clientfake_test

import (
	"context"

	"github.com/nikolalohinski/free-go/clientfake"
	"github.com/nikolalohinski/free-go/types"
	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
)

var _ = Describe("Netshare (Samba and AFP)", func() {
	var (
		ctx  context.Context
		fake *clientfake.Fake
	)

	BeforeEach(func() {
		ctx = context.Background()
		fake = clientfake.New()
	})

	It("gets, updates, and seeds Samba and AFP configurations", func() {
		smb, err := fake.GetSambaConfiguration(ctx)
		Expect(err).NotTo(HaveOccurred())
		Expect(smb.FileShareEnabled).To(BeTrue())
		Expect(smb.Workgroup).To(Equal("WORKGROUP"))

		updatedSMB, err := fake.UpdateSambaConfiguration(ctx, types.SambaConfigurationPayload{
			SambaConfiguration: types.SambaConfiguration{
				FileShareEnabled: true,
				LogonEnabled:     true,
				LogonUser:        "alice",
				Workgroup:        "HOME",
				V2Enabled:        true,
			},
			LoginPassword: "secret",
		})
		Expect(err).NotTo(HaveOccurred())
		Expect(updatedSMB.LogonUser).To(Equal("alice"))
		Expect(updatedSMB.Workgroup).To(Equal("HOME"))

		fake.SeedSambaConfiguration(types.SambaConfiguration{Workgroup: "SEEDED"})
		Expect(fake.GetSambaConfiguration(ctx)).To(Equal(types.SambaConfiguration{Workgroup: "SEEDED"}))

		afp, err := fake.GetAFPConfiguration(ctx)
		Expect(err).NotTo(HaveOccurred())
		Expect(afp.Enabled).To(BeFalse())
		Expect(afp.GuestAllow).To(BeFalse())

		updatedAFP, err := fake.UpdateAFPConfiguration(ctx, types.AFPConfigurationPayload{
			AFPConfiguration: types.AFPConfiguration{
				Enabled:    true,
				GuestAllow: true,
				ServerType: types.NetshareAFPServerTypeMacMini,
				LoginName:  "bob",
			},
			LoginPassword: "secret",
		})
		Expect(err).NotTo(HaveOccurred())
		Expect(updatedAFP.Enabled).To(BeTrue())
		Expect(updatedAFP.LoginName).To(Equal("bob"))

		fake.SeedAFPConfiguration(types.AFPConfiguration{LoginName: "seeded"})
		Expect(fake.GetAFPConfiguration(ctx)).To(Equal(types.AFPConfiguration{LoginName: "seeded"}))
	})
})
