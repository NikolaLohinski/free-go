package clientfake_test

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/nikolalohinski/free-go/types"
	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	"github.com/onsi/gomega/gleak"
)

func TestClientFake(t *testing.T) {
	RegisterFailHandler(Fail)
	RunSpecs(t, "clientfake")
}

var _ = BeforeEach(func(_ SpecContext) {
	DeferCleanup(func(ctx SpecContext, existing []gleak.Goroutine) {
		Eventually(gleak.Goroutines).WithContext(ctx).WithTimeout(time.Second).ShouldNot(gleak.HaveLeaked(existing))
	}, gleak.Goroutines())
})

func expectEventChannelClosed(ctx context.Context, ch <-chan types.Event) {
	GinkgoHelper()

	Eventually(func() error {
		select {
		case ev, ok := <-ch:
			if ok {
				return StopTrying(fmt.Sprintf("unexpected event received before channel closed: %+v", ev))
			}

			return nil
		default:
			return errors.New("event channel is still open")
		}
	}).WithContext(ctx).WithTimeout(time.Second).Should(Succeed())
}
