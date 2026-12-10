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

// pollStream performs a non-blocking read on stream without discarding events.
// It returns (event, true, false) when an event is ready, (zero, false, true)
// when stream is closed and drained, and (zero, false, false) when stream is
// still open with no event currently buffered.
func pollStream(stream <-chan types.Event) (types.Event, bool, bool) {
	select {
	case event, ok := <-stream:
		if !ok {
			return types.Event{}, false, true
		}

		return event, true, false
	default:
		return types.Event{}, false, false
	}
}

var _ = ginkgo.Describe("events websocket scenarios", ginkgo.Label("read-only"), func() {
	var fbClient client.Client

	ginkgo.BeforeEach(func(ctx ginkgo.SpecContext) {
		const leakCheckTimeout = 5 * time.Second

		// Register the goroutine-leak assertion first so LIFO executes it LAST,
		// after both the stream cleanup owner and Logout have finished.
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

		fbClient, _ = newAuthenticatedClient(ctx)
	})

	ginkgo.Context("subscribing to event notifications", func() {
		ginkgo.It("should subscribe and close the channel cleanly when canceled", func(ctx ginkgo.SpecContext) {
			const (
				listenTimeout           = 10 * time.Second
				lateRegistrationTimeout = 5 * time.Second
				openCheckDuration       = 100 * time.Millisecond
				closeTimeout            = 5 * time.Second
			)

			type listenResult struct {
				stream chan types.Event
				err    error
			}

			listenCtx, cancel := context.WithCancel(ctx)
			listenCh := make(chan listenResult, 1)

			var (
				listenReceived bool
				stream         chan types.Event
			)

			// Registered after BeforeEach cleanups so LIFO executes it FIRST,
			// ensuring listenCtx is canceled and any stream (including a late
			// registration result) is drained before Logout and the gleak check.
			ginkgo.DeferCleanup(func(cleanupCtx ginkgo.SpecContext) {
				cancel()

				cleanupStream := stream
				if !listenReceived {
					var lateRes listenResult
					gomega.Eventually(listenCh).
						WithContext(cleanupCtx).
						WithTimeout(lateRegistrationTimeout).
						Should(gomega.Receive(&lateRes), "waiting for ListenEvents goroutine to finish during cleanup")
					cleanupStream = lateRes.stream
				}

				if cleanupStream == nil {
					return
				}

				gomega.Eventually(func(assertion gomega.Gomega) {
					for {
						_, received, closed := pollStream(cleanupStream)
						if closed {
							return
						}

						if !received {
							assertion.Expect(closed).To(gomega.BeTrue(), "waiting for event stream to close during cleanup")

							return
						}
					}
				}).WithContext(cleanupCtx).WithTimeout(closeTimeout).Should(gomega.Succeed())
			})

			go func() {
				defer ginkgo.GinkgoRecover()

				eventStream, err := fbClient.ListenEvents(listenCtx, []types.EventDescription{
					{
						Source: types.EventSourceLANHost,
						Name:   types.EventHostL3AddrReachable,
					},
				})
				listenCh <- listenResult{stream: eventStream, err: err}
			}()

			var res listenResult
			gomega.Eventually(listenCh).
				WithContext(ctx).
				WithTimeout(listenTimeout).
				Should(gomega.Receive(&res))
			listenReceived = true
			stream = res.stream
			gomega.Expect(res.err).ToNot(gomega.HaveOccurred())
			gomega.Expect(stream).ToNot(gomega.BeNil())

			gomega.Consistently(func(assertion gomega.Gomega) {
				for {
					event, received, closed := pollStream(stream)
					assertion.Expect(closed).To(gomega.BeFalse(), "event stream closed unexpectedly before cancel")

					if !received {
						return
					}

					assertion.Expect(event.Error).ToNot(gomega.HaveOccurred())
				}
			}).WithContext(ctx).WithTimeout(openCheckDuration).Should(gomega.Succeed())

			cancel()

			gomega.Eventually(func(assertion gomega.Gomega) {
				for {
					event, received, closed := pollStream(stream)
					if closed {
						return
					}

					if !received {
						assertion.Expect(closed).To(gomega.BeTrue(), "waiting for event stream to close")

						return
					}

					if event.Error != nil &&
						!errors.Is(event.Error, context.Canceled) &&
						!errors.Is(event.Error, context.DeadlineExceeded) {
						gomega.StopTrying("received unexpected event error").
							Wrap(event.Error).
							Now()
					}
				}
			}).WithContext(ctx).WithTimeout(closeTimeout).Should(gomega.Succeed())
		})
	})
})
