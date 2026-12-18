package client_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"time"

	"github.com/gorilla/websocket"
	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	"github.com/onsi/gomega/ghttp"
	"github.com/onsi/gomega/gstruct"

	"github.com/nikolalohinski/free-go/client"
	"github.com/nikolalohinski/free-go/types"
)

var _ = Describe("events", func() {
	var (
		freeboxClient client.Client

		server   *ghttp.Server
		endpoint = new(string)

		sessionToken = new(string)

		ctx           context.Context
		cancelContext func()
		events        = new([]types.EventDescription)

		returnedChannel = new(chan types.Event)
		returnedErr     = new(error)
		// listened is closed once ListenEvents has returned.
		listened chan struct{}
	)
	BeforeEach(func() {
		ctx, cancelContext = context.WithCancel(context.Background())
		listened = make(chan struct{})
		server = ghttp.NewServer()
		DeferCleanup(server.Close)

		*endpoint = server.Addr()

		*returnedChannel = make(chan types.Event)

		freeboxClient = Must(client.New(*endpoint, version)).
			WithAppID(appID).
			WithPrivateToken(privateToken)

		*sessionToken = setupLoginFlow(server)
	})
	JustBeforeEach(func() {
		*returnedChannel, *returnedErr = freeboxClient.ListenEvents(ctx, *events)
		close(listened)
	})
	Context("default", func() {
		BeforeEach(func() {
			*events = []types.EventDescription{
				{
					Source: "foo",
					Name:   "bar",
				},
			}
			server.AppendHandlers(func(w http.ResponseWriter, r *http.Request) {
				Expect(r.Header[client.AuthHeader]).To(ContainElement(Equal(*sessionToken)))
				ws, err := (&websocket.Upgrader{}).Upgrade(w, r, nil)
				if err != nil {
					Expect(err).To(BeNil())
				}
				defer ws.Close()
				ws.SetCloseHandler(func(code int, text string) error {
					// Ignore default close handler to explicitly assert the websocket is closed correctly
					Expect(code).To(Equal(websocket.CloseNormalClosure))
					Expect(text).To(Equal(websocket.FormatCloseMessage(websocket.CloseNormalClosure, "")))

					Expect(ws.WriteMessage(websocket.CloseMessage, websocket.FormatCloseMessage(websocket.CloseNormalClosure, ""))).To(BeNil())
					return nil
				})

				messageType, message, err := ws.ReadMessage()
				Expect(err).To(BeNil())
				Expect(messageType).To(Equal(websocket.TextMessage))
				Expect(string(message)).To(MatchJSON(`{
					"action": "register",
					"events": [
						"foo_bar"
					]
				}`))
				Expect(ws.WriteMessage(websocket.TextMessage, []byte(`{
					"action": "register",
					"success": true
				}`))).To(BeNil())
				Expect(ws.WriteMessage(websocket.TextMessage, []byte(`{
					"action": "notification",
					"success": true,
					"source": "foo",
					"event": "bar",
					"result": {"not":"checked"}
				}`))).To(BeNil())
			})
		})
		It("should send the expected events through the returned channel", func() {
			Expect(*returnedErr).To(BeNil())
			var event types.Event
			Eventually(*returnedChannel).Should(Receive(&event))
			Expect(event).To(Equal(types.Event{
				Notification: types.WebSocketNotification{
					Action:  "notification",
					Success: true,
					Source:  "foo",
					Event:   "bar",
					Result:  json.RawMessage("{\"not\":\"checked\"}"),
				},
				Error: nil,
			}))
			cancelContext()
		})
	})
	Context("when the context is canceled before receiving a notification", func() {
		BeforeEach(func() {
			// The handler may outlive the spec, so it uses this spec's values
			// rather than the variables the next spec reassigns.
			cancel, registered := cancelContext, listened
			*events = []types.EventDescription{
				{
					Source: "foo",
					Name:   "bar",
				},
			}
			server.AppendHandlers(func(w http.ResponseWriter, r *http.Request) {
				Expect(r.Header[client.AuthHeader]).To(ContainElement(Equal(*sessionToken)))
				ws, err := (&websocket.Upgrader{}).Upgrade(w, r, nil)
				if err != nil {
					Expect(err).To(BeNil())
				}
				defer ws.Close()

				messageType, message, err := ws.ReadMessage()
				Expect(err).To(BeNil())
				Expect(messageType).To(Equal(websocket.TextMessage))
				Expect(string(message)).To(MatchJSON(`{
					"action": "register",
					"events": [
						"foo_bar"
					]
				}`))
				Expect(ws.WriteMessage(websocket.TextMessage, []byte(`{
					"action": "register",
					"success": true
				}`))).To(BeNil())

				// Cancel only once registration is over: a cancellation while the
				// client still reads the reply interrupts the registration.
				Eventually(registered, "5s").Should(BeClosed())
				cancel()

				_, _, err = ws.ReadMessage()
				Expect(websocket.IsCloseError(err, websocket.CloseNormalClosure)).To(BeTrue(), fmt.Sprintf("websocket should have been closed by client, got: %v", err))
			})
		})
		It("should not return an error", func() {
			Expect(*returnedErr).To(BeNil())
		})
	})
	Context("when the received notification is unexpected", func() {
		BeforeEach(func() {
			*events = []types.EventDescription{
				{
					Source: "foo",
					Name:   "bar",
				},
			}
			server.AppendHandlers(func(w http.ResponseWriter, r *http.Request) {
				Expect(r.Header[client.AuthHeader]).To(ContainElement(Equal(*sessionToken)))
				ws, err := (&websocket.Upgrader{}).Upgrade(w, r, nil)
				if err != nil {
					Expect(err).To(BeNil())
				}
				defer ws.Close()

				messageType, message, err := ws.ReadMessage()
				Expect(err).To(BeNil())
				Expect(messageType).To(Equal(websocket.TextMessage))
				Expect(string(message)).To(MatchJSON(`{
					"action": "register",
					"events": [
						"foo_bar"
					]
				}`))
				Expect(ws.WriteMessage(websocket.TextMessage, []byte(`{
					"action": "register",
					"success": true
				}`))).To(BeNil())

				Expect(ws.WriteMessage(websocket.TextMessage, []byte(`{
					"action": "error",
					"success": false
				}`))).To(BeNil())
			})
		})
		It("should return an error", func() {
			Expect(*returnedErr).To(BeNil())
			var event types.Event
			Eventually(*returnedChannel).Should(Receive(&event))
			Expect(event).To(gstruct.MatchFields(gstruct.IgnoreExtras, gstruct.Fields{
				"Error": Not(BeNil()),
			}))
		})
	})

	Context("when logging in fails", func() {
		BeforeEach(func() {
			// override the login flow
			server.SetHandler(0,
				ghttp.CombineHandlers(
					ghttp.VerifyRequest(http.MethodGet, fmt.Sprintf("/api/%s/login", version)),
					ghttp.RespondWith(http.StatusInternalServerError, nil),
				),
			)
		})

		It("should return an error", func() {
			Expect(*returnedErr).ToNot(BeNil())
		})
	})

	Context("when dialing the websocket fails", func() {
		BeforeEach(func() {
			server.AppendHandlers(func(w http.ResponseWriter, r *http.Request) {
				Expect(r.Header[client.AuthHeader]).To(ContainElement(Equal(*sessionToken)))
				w.WriteHeader(http.StatusInternalServerError)
			})
		})
		It("should return an error", func() {
			Expect(*returnedErr).ToNot(BeNil())
		})
	})
	Context("when registering for notifications fails", func() {
		BeforeEach(func() {
			*events = []types.EventDescription{
				{
					Source: "foo",
					Name:   "bar",
				},
			}
			server.AppendHandlers(func(w http.ResponseWriter, r *http.Request) {
				Expect(r.Header[client.AuthHeader]).To(ContainElement(Equal(*sessionToken)))
				ws, err := (&websocket.Upgrader{}).Upgrade(w, r, nil)
				if err != nil {
					Expect(err).To(BeNil())
				}
				defer ws.Close()

				messageType, message, err := ws.ReadMessage()
				Expect(err).To(BeNil())
				Expect(messageType).To(Equal(websocket.TextMessage))
				Expect(string(message)).To(MatchJSON(`{
					"action": "register",
					"events": [
						"foo_bar"
					]
				}`))
				ws.Close()
			})
		})
		It("should return an error", func() {
			Expect(*returnedErr).ToNot(BeNil())
		})
	})
	Context("when registering for notifications returns an unexpected result", func() {
		BeforeEach(func() {
			*events = []types.EventDescription{
				{
					Source: "foo",
					Name:   "bar",
				},
			}
			server.AppendHandlers(func(w http.ResponseWriter, r *http.Request) {
				Expect(r.Header[client.AuthHeader]).To(ContainElement(Equal(*sessionToken)))
				ws, err := (&websocket.Upgrader{}).Upgrade(w, r, nil)
				if err != nil {
					Expect(err).To(BeNil())
				}
				defer ws.Close()

				messageType, message, err := ws.ReadMessage()
				Expect(err).To(BeNil())
				Expect(messageType).To(Equal(websocket.TextMessage))
				Expect(string(message)).To(MatchJSON(`{
					"action": "register",
					"events": [
						"foo_bar"
					]
				}`))
				Expect(ws.WriteMessage(websocket.TextMessage, []byte(`{
					"action": "register",
					"success": false
				}`))).To(BeNil())
			})
		})
		It("should return an error", func() {
			Expect(*returnedErr).ToNot(BeNil())
		})
	})
})

// These specs call ListenEvents from the It with a context derived from its
// spec context, which stays alive for the whole It, so that it can be canceled
// mid-registration or mid-stream. Every server-side read is bounded by a
// deadline, so a missing frame or a missing close fails the spec instead of
// hanging it.
var _ = Describe("events listener lifecycle", func() {
	var (
		freeboxClient client.Client
		server        *ghttp.Server
	)
	BeforeEach(func() {
		server = ghttp.NewServer()
		DeferCleanup(server.Close)

		freeboxClient = Must(client.New(server.Addr(), version)).
			WithAppID(appID).
			WithPrivateToken(privateToken)

		setupLoginFlow(server)
	})
	Context("when the context is canceled while waiting for the registration reply", func() {
		const withheldReplyTimeout = 5 * time.Second
		It("should return the context error promptly and close the connection", SpecTimeout(4*withheldReplyTimeout), func(ctx SpecContext) {
			listenCtx, cancel := context.WithCancel(ctx)
			defer cancel()
			serverReadErr := make(chan error, 1)
			server.AppendHandlers(func(w http.ResponseWriter, r *http.Request) {
				ws, err := (&websocket.Upgrader{}).Upgrade(w, r, nil)
				Expect(err).To(BeNil())
				defer ws.Close()

				// Fail rather than hang if the client never sends the register action.
				Expect(ws.SetReadDeadline(time.Now().Add(withheldReplyTimeout))).To(Succeed())
				messageType, _, err := ws.ReadMessage()
				Expect(err).To(BeNil())
				Expect(messageType).To(Equal(websocket.TextMessage))

				// Withhold the registration reply and cancel while the client waits for it.
				cancel()

				Expect(ws.SetReadDeadline(time.Now().Add(withheldReplyTimeout))).To(Succeed())
				_, _, err = ws.ReadMessage()
				serverReadErr <- err
			})

			start := time.Now()
			stream, err := freeboxClient.ListenEvents(listenCtx, []types.EventDescription{{Source: "foo", Name: "bar"}})
			listenDuration := time.Since(start)

			Expect(err).To(MatchError(context.Canceled))
			Expect(err).To(MatchError(ContainSubstring(`["foo_bar"]`)))
			Expect(stream).To(BeNil())
			Expect(listenDuration).To(BeNumerically("<", withheldReplyTimeout/2))

			var readErr error
			Eventually(serverReadErr, withheldReplyTimeout).Should(Receive(&readErr))
			var netErr net.Error
			Expect(errors.As(readErr, &netErr) && netErr.Timeout()).To(BeFalse(), "the server should see the client close the connection, not its read deadline: %v", readErr)
			Expect(readErr).To(HaveOccurred())
		})
	})
	Context("when the consumer stops draining the stream", func() {
		const (
			// streamTimeout bounds every wait of this spec.
			streamTimeout = 5 * time.Second
			// streamBuffer is the buffer ListenEvents allocates for the stream.
			streamBuffer = 10
			// unread exceeds it, so the listener itself blocks on the stream.
			unread = streamBuffer + 2
		)
		It("should keep the listener and its socket open until the stream is drained", SpecTimeout(4*streamTimeout), func(ctx SpecContext) {
			listenCtx, cancel := context.WithCancel(ctx)
			defer cancel()

			socketClosed := make(chan error, 1)
			server.AppendHandlers(func(w http.ResponseWriter, r *http.Request) {
				ws, err := (&websocket.Upgrader{}).Upgrade(w, r, nil)
				Expect(err).To(BeNil())
				defer ws.Close()

				// Fail rather than hang if the client never registers.
				Expect(ws.SetReadDeadline(time.Now().Add(streamTimeout))).To(Succeed())
				messageType, _, err := ws.ReadMessage()
				Expect(err).To(BeNil())
				Expect(messageType).To(Equal(websocket.TextMessage))
				Expect(ws.WriteMessage(websocket.TextMessage, []byte(`{"action": "register", "success": true}`))).To(Succeed())

				for range unread {
					Expect(ws.WriteMessage(websocket.TextMessage, []byte(`{
						"action": "notification",
						"success": true,
						"source": "foo",
						"event": "bar",
						"result": {"not": "checked"}
					}`))).To(Succeed())
				}

				// Nothing but the client closing the socket ends this read, and
				// the deadline keeps the handler from outliving the spec.
				Expect(ws.SetReadDeadline(time.Now().Add(4 * streamTimeout))).To(Succeed())
				for {
					if _, _, err = ws.ReadMessage(); err != nil {
						socketClosed <- err

						return
					}
				}
			})

			stream, err := freeboxClient.ListenEvents(listenCtx, []types.EventDescription{{Source: "foo", Name: "bar"}})
			Expect(err).To(BeNil())

			// Nobody drains the stream: the listener fills the buffer and then
			// blocks on it, without releasing the socket.
			Eventually(func() int { return len(stream) }, streamTimeout).Should(Equal(streamBuffer), "waiting for the stream buffer to fill")
			Consistently(socketClosed, 100*time.Millisecond).ShouldNot(Receive())

			// Canceling while the buffer is full releases nothing either: the
			// listener is still blocked on the stream nobody drains.
			cancel()
			Consistently(socketClosed, 100*time.Millisecond).ShouldNot(Receive())

			// Only draining the stream to its end releases the socket.
			notifications, closed := 0, false
			deadline := time.After(streamTimeout)
			for !closed {
				select {
				case event, open := <-stream:
					if !open {
						closed = true

						continue
					}
					// A cancellation error is not a notification.
					if event.Error == nil {
						notifications++
					}
				case <-deadline:
					Fail(fmt.Sprintf("the stream did not close within %s of draining it", streamTimeout))
				}
			}

			Expect(notifications).To(BeNumerically(">", 0))

			// The close the peer sees is the client's, not its own deadline.
			var readErr error
			Eventually(socketClosed, streamTimeout).Should(Receive(&readErr))
			var netErr net.Error
			Expect(errors.As(readErr, &netErr) && netErr.Timeout()).To(BeFalse(), "the server should see the client close the connection, not its read deadline: %v", readErr)
			Expect(readErr).To(HaveOccurred())
		})
	})
	Context("when the context is canceled while the registration write is blocked", func() {
		const releaseTimeout = 5 * time.Second
		It("should return the context error promptly and close the connection", SpecTimeout(4*releaseTimeout), func(ctx SpecContext) {
			listenCtx, cancel := context.WithCancel(ctx)
			defer cancel()
			// A register action far larger than the socket buffers blocks the
			// client's write as long as the server does not read it.
			events := make([]types.EventDescription, 1<<20)
			for i := range events {
				events[i] = types.EventDescription{Source: "foo", Name: "bar"}
			}
			serverReadErr, canceledAt := make(chan error, 1), make(chan time.Time, 1)
			// listened is closed once ListenEvents has returned.
			listened := make(chan struct{})
			server.AppendHandlers(func(w http.ResponseWriter, r *http.Request) {
				ws, err := (&websocket.Upgrader{}).Upgrade(w, r, nil)
				Expect(err).To(BeNil())
				defer ws.Close()

				// The first frame header proves the client is writing the
				// register action; stop reading and cancel mid-write. Fail
				// rather than hang if the client never starts writing it.
				Expect(ws.SetReadDeadline(time.Now().Add(releaseTimeout))).To(Succeed())
				_, _, err = ws.NextReader()
				Expect(err).To(BeNil())
				canceledAt <- time.Now()
				cancel()

				// Read nothing more until ListenEvents returned; past the
				// timeout, reading below unblocks the client and fails the spec.
				select {
				case <-listened:
				case <-time.After(releaseTimeout):
				}

				Expect(ws.SetReadDeadline(time.Now().Add(releaseTimeout))).To(Succeed())
				for {
					if _, _, err = ws.ReadMessage(); err != nil {
						serverReadErr <- err

						return
					}
				}
			})

			stream, err := freeboxClient.ListenEvents(listenCtx, events)
			returnedAt := time.Now()
			close(listened)

			Expect(err).To(MatchError(context.Canceled))
			Expect(stream).To(BeNil())
			var cancellation time.Time
			Expect(canceledAt).To(Receive(&cancellation))
			Expect(returnedAt.Sub(cancellation)).To(BeNumerically("<", releaseTimeout/2))

			var readErr error
			Eventually(serverReadErr, 2*releaseTimeout).Should(Receive(&readErr))
			var netErr net.Error
			Expect(errors.As(readErr, &netErr) && netErr.Timeout()).To(BeFalse(), "the server should see the client close the connection, not its read deadline: %v", readErr)
			Expect(readErr).To(HaveOccurred())
		})
	})
})
