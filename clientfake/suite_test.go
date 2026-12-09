package clientfake_test

import (
	"testing"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	"github.com/onsi/gomega/gleak"
)

func TestClientFake(t *testing.T) {
	RegisterFailHandler(Fail)
	RunSpecs(t, "clientfake")
}

var _ = BeforeEach(func() {
	DeferCleanup(func(ctx SpecContext, existing []gleak.Goroutine) {
		Eventually(gleak.Goroutines).WithContext(ctx).ShouldNot(gleak.HaveLeaked(existing))
	}, gleak.Goroutines())
})
