//go:build integration

package integration_test

import (
	"context"
	"errors"
	"time"

	"github.com/nikolalohinski/free-go/client"
	"github.com/nikolalohinski/free-go/types"
	"github.com/onsi/ginkgo/v2"
	"github.com/onsi/gomega"
	"github.com/onsi/gomega/gleak"
)

var _ = ginkgo.Describe("events websocket scenarios", func() {
	var fbClient client.Client

	ginkgo.BeforeEach(func(ctx ginkgo.SpecContext) {
		const leakCheckTimeout = 5 * time.Second

		fbClient, _ = newAuthenticatedClient(ctx)

		snapshot := gleak.Goroutines()
		ginkgo.DeferCleanup(func(cleanupCtx ginkgo.SpecContext) {
			gomega.Eventually(gleak.Goroutines).
				WithContext(cleanupCtx).
				WithTimeout(leakCheckTimeout).
				ShouldNot(gleak.HaveLeaked(
					snapshot,
					gleak.IgnoringInBacktrace("net/http.(*persistConn).readLoop"),
					gleak.IgnoringInBacktrace("net/http.(*persistConn).writeLoop"),
					gleak.IgnoringInBacktrace("net/http.(*http2ClientConn).readLoop"),
				))
		})
	})

	ginkgo.Context("subscribing to event notifications", func() {
		ginkgo.It("should subscribe and close the channel cleanly when canceled", func(ctx ginkgo.SpecContext) {
			const (
				openCheckDuration = 100 * time.Millisecond
				closeTimeout      = 5 * time.Second
			)

			listenCtx, cancel := context.WithCancel(ctx)
			ginkgo.DeferCleanup(cancel)

			stream, err := fbClient.ListenEvents(listenCtx, []types.EventDescription{
				{
					Source: types.EventSourceLANHost,
					Name:   types.EventHostL3AddrReachable,
				},
			})
			gomega.Expect(err).ToNot(gomega.HaveOccurred())
			gomega.Expect(stream).ToNot(gomega.BeNil())

			gomega.Consistently(stream).
				WithContext(ctx).
				WithTimeout(openCheckDuration).
				ShouldNot(gomega.BeClosed())

			cancel()

			gomega.Eventually(func(assertion gomega.Gomega) {
				for {
					var event types.Event

					received, matchErr := gomega.Receive(&event).Match(stream)
					assertion.Expect(matchErr).ToNot(gomega.HaveOccurred())

					if !received {
						break
					}

					if event.Error != nil &&
						!errors.Is(event.Error, context.Canceled) &&
						!errors.Is(event.Error, context.DeadlineExceeded) {
						gomega.StopTrying("received unexpected event error").
							Wrap(event.Error).
							Now()
					}
				}

				assertion.Expect(stream).To(gomega.BeClosed())
			}).WithContext(ctx).WithTimeout(closeTimeout).Should(gomega.Succeed())
		})
	})
})
