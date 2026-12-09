//go:build integration

package integration_test

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/nikolalohinski/free-go/client"
	"github.com/nikolalohinski/free-go/types"
	"github.com/onsi/ginkgo/v2"
	"github.com/onsi/gomega"
)

var _ = ginkgo.Describe("events websocket scenarios", func() {
	var fbClient client.Client

	ginkgo.BeforeEach(func(ctx ginkgo.SpecContext) {
		fbClient, _ = newAuthenticatedClient(ctx)
	})

	ginkgo.Context("subscribing to event notifications", func() {
		ginkgo.It("should subscribe and close the channel cleanly when canceled", func(ctx ginkgo.SpecContext) {
			const (
				listenTimeout     = 10 * time.Second
				openCheckDuration = 100 * time.Millisecond
				closeTimeout      = 5 * time.Second
			)

			listenCtx, cancel := context.WithTimeout(ctx, listenTimeout)
			ginkgo.DeferCleanup(cancel)

			type listenResult struct {
				stream chan types.Event
				err    error
			}

			resultCh := make(chan listenResult, 1)

			go func() {
				stream, err := fbClient.ListenEvents(listenCtx, []types.EventDescription{
					{
						Source: types.EventSourceLANHost,
						Name:   types.EventHostL3AddrReachable,
					},
				})
				resultCh <- listenResult{stream: stream, err: err}
			}()

			var res listenResult
			select {
			case res = <-resultCh:
			case <-listenCtx.Done():
				ginkgo.Fail(fmt.Sprintf("ListenEvents did not return before context timeout: %v", listenCtx.Err()))
			}

			gomega.Expect(res.err).ToNot(gomega.HaveOccurred())
			gomega.Expect(res.stream).ToNot(gomega.BeNil())

			closed := make(chan struct{})
			var unexpectedErr error

			go func() {
				defer close(closed)

				for event := range res.stream {
					if event.Error != nil &&
						!errors.Is(event.Error, context.Canceled) &&
						!errors.Is(event.Error, context.DeadlineExceeded) {
						unexpectedErr = event.Error
					}
				}
			}()

			gomega.Consistently(closed, openCheckDuration).ShouldNot(gomega.BeClosed())

			cancel()

			gomega.Eventually(closed, closeTimeout).Should(gomega.BeClosed())
			gomega.Expect(unexpectedErr).ToNot(gomega.HaveOccurred())
		})
	})
})
