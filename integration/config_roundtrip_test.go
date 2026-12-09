//go:build integration

package integration_test

import (
	"fmt"
	"slices"

	"github.com/nikolalohinski/free-go/client"
	"github.com/nikolalohinski/free-go/types"
	"github.com/onsi/ginkgo/v2"
	"github.com/onsi/gomega"
	"github.com/onsi/gomega/gstruct"
)

// Every spec in this file writes a Freebox-wide setting. Each one reads the
// original value, applies the smallest change it can (or an identical no-op
// write when any change could disrupt the network), and restores the exact
// original in DeferCleanup. They run serially so no other spec observes the
// temporary state.
var _ = ginkgo.Describe("global configuration round-trips", ginkgo.Serial, ginkgo.Label("mutating", "global-config"), func() {
	var (
		fbClient    client.Client
		permissions types.Permissions
	)

	ginkgo.BeforeEach(func(ctx ginkgo.SpecContext) {
		requireWriteOptIn()

		fbClient, permissions = newAuthenticatedClient(ctx)
	})

	ginkgo.Context("LAN configuration", func() {
		ginkgo.It("should accept an identical write and keep the configuration unchanged", func(ctx ginkgo.SpecContext) {
			requirePermission(permissions.Settings, "settings")

			original, err := fbClient.GetLanConfig(ctx)
			gomega.Expect(err).ToNot(gomega.HaveOccurred())

			ginkgo.DeferCleanup(func(cleanupCtx ginkgo.SpecContext) {
				restored, err := fbClient.GetLanConfig(cleanupCtx)
				gomega.Expect(err).ToNot(gomega.HaveOccurred())

				if restored != original {
					_, err = fbClient.UpdateLanConfig(cleanupCtx, original)
					gomega.Expect(err).ToNot(gomega.HaveOccurred(), "failed to restore the original LAN configuration")

					gomega.Expect(fbClient.GetLanConfig(cleanupCtx)).To(gomega.Equal(original), "the LAN configuration differs from the original after restoring it")
				}
			})

			// Never change the LAN address, mode or names of a real network:
			// the write is the exact configuration that was just read.
			updated, err := fbClient.UpdateLanConfig(ctx, original)
			gomega.Expect(err).ToNot(gomega.HaveOccurred())
			gomega.Expect(updated).To(gomega.Equal(original))

			reread, err := fbClient.GetLanConfig(ctx)
			gomega.Expect(err).ToNot(gomega.HaveOccurred())
			gomega.Expect(reread).To(gomega.Equal(original))
		})
	})

	ginkgo.Context("Samba configuration", func() {
		ginkgo.It("should toggle printer sharing and restore the original configuration", func(ctx ginkgo.SpecContext) {
			requirePermission(permissions.Settings, "settings")

			original, err := fbClient.GetSambaConfiguration(ctx)
			gomega.Expect(err).ToNot(gomega.HaveOccurred())

			skipUnlessNetsharePasswordIsUnset("Samba")

			if original.LogonEnabled {
				ginkgo.Skip(fmt.Sprintf("Samba logon is enabled for %q: restoring it would require the write-only logon password", original.LogonUser))
			}

			ginkgo.DeferCleanup(func(cleanupCtx ginkgo.SpecContext) {
				_, err := fbClient.UpdateSambaConfiguration(cleanupCtx, types.SambaConfigurationPayload{SambaConfiguration: original})
				gomega.Expect(err).ToNot(gomega.HaveOccurred(), "failed to restore the original Samba configuration")

				gomega.Expect(fbClient.GetSambaConfiguration(cleanupCtx)).To(gomega.Equal(original))
			})

			modified := original
			modified.PrintShareEnabled = !original.PrintShareEnabled

			updated, err := fbClient.UpdateSambaConfiguration(ctx, types.SambaConfigurationPayload{SambaConfiguration: modified})
			gomega.Expect(err).ToNot(gomega.HaveOccurred())
			gomega.Expect(updated).To(gomega.Equal(modified))

			gomega.Expect(fbClient.GetSambaConfiguration(ctx)).To(gomega.Equal(modified))
		})
	})

	ginkgo.Context("AFP configuration", func() {
		ginkgo.It("should change the advertised server type and restore the original configuration", func(ctx ginkgo.SpecContext) {
			requirePermission(permissions.Settings, "settings")

			original, err := fbClient.GetAFPConfiguration(ctx)
			gomega.Expect(err).ToNot(gomega.HaveOccurred())

			skipUnlessNetsharePasswordIsUnset("AFP")

			if original.LoginName != "" {
				ginkgo.Skip(fmt.Sprintf("an AFP login %q is configured: restoring it would require the write-only login password", original.LoginName))
			}

			ginkgo.DeferCleanup(func(cleanupCtx ginkgo.SpecContext) {
				_, err := fbClient.UpdateAFPConfiguration(cleanupCtx, types.AFPConfigurationPayload{AFPConfiguration: original})
				gomega.Expect(err).ToNot(gomega.HaveOccurred(), "failed to restore the original AFP configuration")

				gomega.Expect(fbClient.GetAFPConfiguration(cleanupCtx)).To(gomega.Equal(original))
			})

			// The server type only selects the icon shown by macOS clients.
			modified := original
			modified.ServerType = types.NetshareAFPServerTypeMacMini
			if original.ServerType == types.NetshareAFPServerTypeMacMini {
				modified.ServerType = types.NetshareAFPServerTypeIMac
			}

			updated, err := fbClient.UpdateAFPConfiguration(ctx, types.AFPConfigurationPayload{AFPConfiguration: modified})
			gomega.Expect(err).ToNot(gomega.HaveOccurred())
			gomega.Expect(updated).To(gomega.Equal(modified))

			gomega.Expect(fbClient.GetAFPConfiguration(ctx)).To(gomega.Equal(modified))
		})
	})

	ginkgo.Context("network control", func() {
		ginkgo.It("should accept an identical write for an existing profile", func(ctx ginkgo.SpecContext) {
			requirePermission(permissions.Parental, "parental")

			entries, err := fbClient.ListNetworkControl(ctx)
			gomega.Expect(err).ToNot(gomega.HaveOccurred())

			if len(entries) == 0 {
				ginkgo.Skip("no network control entry exists, and the client cannot create one")
			}

			// Re-read the entry so the restore baseline is the freshest state.
			original, err := fbClient.GetNetworkControl(ctx, entries[0].ProfileID)
			gomega.Expect(err).ToNot(gomega.HaveOccurred())

			payload := networkControlWritableFields(original)

			ginkgo.DeferCleanup(func(cleanupCtx ginkgo.SpecContext) {
				restored, err := fbClient.GetNetworkControl(cleanupCtx, original.ProfileID)
				gomega.Expect(err).ToNot(gomega.HaveOccurred())

				if networkControlWritableFieldsMatch(restored, payload) {
					return
				}

				_, err = fbClient.UpdateNetworkControl(cleanupCtx, payload)
				gomega.Expect(err).ToNot(gomega.HaveOccurred(), fmt.Sprintf("failed to restore network control of profile %d", original.ProfileID))

				restored, err = fbClient.GetNetworkControl(cleanupCtx, original.ProfileID)
				gomega.Expect(err).ToNot(gomega.HaveOccurred())
				gomega.Expect(networkControlWritableFieldsMatch(restored, payload)).To(gomega.BeTrue(),
					fmt.Sprintf("network control of profile %d differs from the original after restoring it", original.ProfileID))
			})

			// Any real change (override, rules) could cut a profile's access,
			// so the write is the exact configuration that was just read.
			updated, err := fbClient.UpdateNetworkControl(ctx, payload)
			gomega.Expect(err).ToNot(gomega.HaveOccurred())
			gomega.Expect(networkControlWritableFieldsMatch(updated, payload)).To(gomega.BeTrue())

			reread, err := fbClient.GetNetworkControl(ctx, original.ProfileID)
			gomega.Expect(err).ToNot(gomega.HaveOccurred())
			gomega.Expect(networkControlWritableFieldsMatch(reread, payload)).To(gomega.BeTrue())
		})
	})

	ginkgo.Context("download configuration", func() {
		ginkgo.It("should toggle BitTorrent peer exchange and restore the original configuration", func(ctx ginkgo.SpecContext) {
			requirePermission(permissions.Downloader, "downloader")

			if !envOptIn(downloadNoSavedNNTPPasswordEnv) {
				ginkgo.Skip(fmt.Sprintf("the NNTP password is write-only and cannot be read back to restore it: set %q to \"true\" only if no NNTP password is saved", downloadNoSavedNNTPPasswordEnv))
			}

			original, err := fbClient.GetDownloadConfiguration(ctx)
			gomega.Expect(err).ToNot(gomega.HaveOccurred())

			ginkgo.DeferCleanup(func(cleanupCtx ginkgo.SpecContext) {
				_, err := fbClient.UpdateDownloadConfiguration(cleanupCtx, original)
				gomega.Expect(err).ToNot(gomega.HaveOccurred(), "failed to restore the original download configuration")

				gomega.Expect(fbClient.GetDownloadConfiguration(cleanupCtx)).To(gomega.Equal(original))
			})

			modified := original
			modified.Bt.EnablePex = !original.Bt.EnablePex

			updated, err := fbClient.UpdateDownloadConfiguration(ctx, modified)
			gomega.Expect(err).ToNot(gomega.HaveOccurred())
			gomega.Expect(updated.Bt.EnablePex).To(gomega.Equal(modified.Bt.EnablePex))

			gomega.Expect(fbClient.GetDownloadConfiguration(ctx)).To(gomega.HaveField("Bt.EnablePex", modified.Bt.EnablePex))
		})
	})

	ginkgo.Context("OpenVPN routed server configuration", func() {
		ginkgo.It("should apply a minimal change and restore the original configuration", func(ctx ginkgo.SpecContext) {
			requirePermission(permissions.Settings, "settings")

			original, err := fbClient.GetVPNServerConfig(ctx, types.VPNServerIDOpenVPNRouted)
			gomega.Expect(err).ToNot(gomega.HaveOccurred())
			gomega.Expect(original.ID).To(gomega.Equal(types.VPNServerIDOpenVPNRouted))

			ginkgo.DeferCleanup(func(cleanupCtx ginkgo.SpecContext) {
				_, err := fbClient.UpdateVPNServerConfig(cleanupCtx, types.VPNServerIDOpenVPNRouted, original)
				gomega.Expect(err).ToNot(gomega.HaveOccurred(), "failed to restore the original VPN server configuration")

				gomega.Expect(fbClient.GetVPNServerConfig(cleanupCtx, types.VPNServerIDOpenVPNRouted)).To(gomega.Equal(original))
			})

			// Changing a setting restarts the server, so an enabled server
			// (possibly in use) only gets an identical, no-op write.
			modified := original
			if !original.Enabled {
				modified.EnableIPv6 = !original.EnableIPv6
			}

			updated, err := fbClient.UpdateVPNServerConfig(ctx, types.VPNServerIDOpenVPNRouted, modified)
			gomega.Expect(err).ToNot(gomega.HaveOccurred())
			gomega.Expect(updated).To(gstruct.MatchFields(gstruct.IgnoreExtras, gstruct.Fields{
				"ID":         gomega.Equal(original.ID),
				"Enabled":    gomega.Equal(original.Enabled),
				"EnableIPv6": gomega.Equal(modified.EnableIPv6),
			}))

			gomega.Expect(fbClient.GetVPNServerConfig(ctx, types.VPNServerIDOpenVPNRouted)).To(gomega.Equal(updated))
		})
	})
})

const (
	netshareNoSavedPasswordEnv     = "FREEBOX_E2E_NETSHARE_NO_SAVED_PASSWORD"
	downloadNoSavedNNTPPasswordEnv = "FREEBOX_E2E_DOWNLOAD_NO_SAVED_NNTP_PASSWORD"
)

// skipUnlessNetsharePasswordIsUnset skips Samba and AFP writes unless the
// operator states that no password is saved for the service. The client
// always sends login_password, the API never returns the saved one, so an
// empty write could erase a saved password without the spec noticing.
func skipUnlessNetsharePasswordIsUnset(service string) {
	ginkgo.GinkgoHelper()

	if !envOptIn(netshareNoSavedPasswordEnv) {
		ginkgo.Skip(fmt.Sprintf("a %s write always sends login_password and the saved one cannot be read back: set %q to \"true\" only if no %s password is saved", service, netshareNoSavedPasswordEnv, service))
	}
}

// networkControlWritableFields returns the writable part of a network
// control entry, as sent back by UpdateNetworkControl.
func networkControlWritableFields(info types.NetworkControlInfo) types.NetworkControlPayload {
	return types.NetworkControlPayload{
		ProfileID:       info.ProfileID,
		OverrideMode:    info.OverrideMode,
		OverrideUntil:   info.OverrideUntil,
		Override:        info.Override,
		Macs:            info.Macs,
		Resolution:      info.Resolution,
		CustomDayRanges: info.CustomDayRanges,
	}
}

// networkControlWritableFieldsMatch compares every writable field, treating
// lists as unordered and nil lists as empty.
func networkControlWritableFieldsMatch(info types.NetworkControlInfo, expected types.NetworkControlPayload) bool {
	actual := networkControlWritableFields(info)

	return actual.ProfileID == expected.ProfileID &&
		actual.OverrideMode == expected.OverrideMode &&
		actual.OverrideUntil == expected.OverrideUntil &&
		actual.Override == expected.Override &&
		actual.Resolution == expected.Resolution &&
		sameElements(actual.Macs, expected.Macs) &&
		sameElements(actual.CustomDayRanges, expected.CustomDayRanges)
}

func sameElements(a, b []string) bool {
	return slices.Equal(slices.Sorted(slices.Values(a)), slices.Sorted(slices.Values(b)))
}
