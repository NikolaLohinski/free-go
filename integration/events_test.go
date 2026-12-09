//go:build integration

package integration_test

import (
	"context"
	"errors"
	"time"

	"github.com/nikolalohinski/free-go/client"
	"github.com/nikolalohinski/free-go/types"
	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
)

var _ = Describe("events websocket scenarios", func() {
	var fbClient client.Client

	BeforeEach(func(ctx SpecContext) {
		fbClient, _ = newAuthenticatedClient(ctx)
	})

	Context("subscribing to event notifications", func() {
		It("should subscribe and close the channel cleanly when canceled", func(ctx SpecContext) {
			listenCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
			DeferCleanup(cancel)

			eventStream, err := fbClient.ListenEvents(listenCtx, []types.EventDescription{
				{
					Source: types.EventSourceLANHost,
					Name:   types.EventHostL3AddrReachable,
				},
			})
			Expect(err).ToNot(HaveOccurred())
			Expect(eventStream).ToNot(BeNil())

			closed := make(chan struct{})
			var unexpectedErr error

			go func() {
				defer close(closed)

				for event := range eventStream {
					if event.Error != nil &&
						!errors.Is(event.Error, context.Canceled) &&
						!errors.Is(event.Error, context.DeadlineExceeded) {
						unexpectedErr = event.Error
					}
				}
			}()

			cancel()

			Eventually(closed, 5*time.Second).Should(BeClosed())
			Expect(unexpectedErr).ToNot(HaveOccurred())
		})
	})
})
