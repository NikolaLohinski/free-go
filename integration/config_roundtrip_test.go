//go:build integration

package integration_test

import (
	"fmt"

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

			original := entries[0]
			payload := types.NetworkControlPayload{
				ProfileID:       original.ProfileID,
				OverrideMode:    original.OverrideMode,
				OverrideUntil:   original.OverrideUntil,
				Override:        original.Override,
				Macs:            original.Macs,
				Resolution:      original.Resolution,
				CustomDayRanges: original.CustomDayRanges,
			}

			ginkgo.DeferCleanup(func(cleanupCtx ginkgo.SpecContext) {
				restored, err := fbClient.GetNetworkControl(cleanupCtx, original.ProfileID)
				gomega.Expect(err).ToNot(gomega.HaveOccurred())

				if restored.Override != original.Override || restored.OverrideMode != original.OverrideMode || restored.OverrideUntil != original.OverrideUntil {
					_, err = fbClient.UpdateNetworkControl(cleanupCtx, payload)
					gomega.Expect(err).ToNot(gomega.HaveOccurred(), fmt.Sprintf("failed to restore network control of profile %d", original.ProfileID))
				}
			})

			// Any real change (override, rules) could cut a profile's access,
			// so the write is the exact configuration that was just read.
			updated, err := fbClient.UpdateNetworkControl(ctx, payload)
			gomega.Expect(err).ToNot(gomega.HaveOccurred())
			gomega.Expect(updated).To(gstruct.MatchFields(gstruct.IgnoreExtras, gstruct.Fields{
				"ProfileID":       gomega.Equal(original.ProfileID),
				"Override":        gomega.Equal(original.Override),
				"OverrideMode":    gomega.Equal(original.OverrideMode),
				"OverrideUntil":   gomega.Equal(original.OverrideUntil),
				"Macs":            gomega.ConsistOf(original.Macs),
				"CustomDayRanges": gomega.ConsistOf(original.CustomDayRanges),
			}))
		})
	})

	ginkgo.Context("download configuration", func() {
		ginkgo.It("should toggle BitTorrent peer exchange and restore the original configuration", func(ctx ginkgo.SpecContext) {
			requirePermission(permissions.Downloader, "downloader")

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
