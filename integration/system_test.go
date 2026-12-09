//go:build integration

package integration_test

import (
	"github.com/nikolalohinski/free-go/client"
	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	. "github.com/onsi/gomega/gstruct"
)

var _ = Describe("system scenarios", func() {
	var fbClient client.Client

	BeforeEach(func(ctx SpecContext) {
		fbClient, _ = newAuthenticatedClient(ctx)
	})

	Context("getting system information", func() {
		It("should return valid system info", func(ctx SpecContext) {
			info, err := fbClient.GetSystemInfo(ctx)
			Expect(err).ToNot(HaveOccurred())
			Expect(info).To(MatchFields(IgnoreExtras, Fields{
				"FirmwareVersion":  Not(BeEmpty()),
				"Mac":              Not(BeEmpty()),
				"Serial":           Not(BeEmpty()),
				"BoardName":        Not(BeEmpty()),
				"UptimeVal":        BeNumerically(">", 0),
				"BoxAuthenticated": BeTrue(),
			}))
		})
	})
})
