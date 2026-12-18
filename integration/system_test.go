//go:build integration

package integration_test

import (
	"github.com/nikolalohinski/free-go/client"
	"github.com/onsi/ginkgo/v2"
	"github.com/onsi/gomega"
	"github.com/onsi/gomega/gstruct"
)

var _ = ginkgo.Describe("system scenarios", ginkgo.Label("read-only"), func() {
	var fbClient client.Client

	ginkgo.BeforeEach(func(ctx ginkgo.SpecContext) {
		fbClient, _ = newAuthenticatedClient(ctx)
	})

	ginkgo.Context("getting system information", func() {
		ginkgo.It("should return valid system info", func(ctx ginkgo.SpecContext) {
			info, err := fbClient.GetSystemInfo(ctx)
			gomega.Expect(err).ToNot(gomega.HaveOccurred())
			gomega.Expect(info).To(gstruct.MatchFields(gstruct.IgnoreExtras, gstruct.Fields{
				"FirmwareVersion":  gomega.Not(gomega.BeEmpty()),
				"Mac":              gomega.Not(gomega.BeEmpty()),
				"Serial":           gomega.Not(gomega.BeEmpty()),
				"BoardName":        gomega.Not(gomega.BeEmpty()),
				"UptimeVal":        gomega.BeNumerically(">", 0),
				"BoxAuthenticated": gomega.BeTrue(),
			}))
		})
	})
})
