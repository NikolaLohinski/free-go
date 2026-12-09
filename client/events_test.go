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
		listenDuration  time.Duration
		returnedAt      time.Time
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
		start := time.Now()
		*returnedChannel, *returnedErr = freeboxClient.ListenEvents(ctx, *events)
		returnedAt = time.Now()
		listenDuration = returnedAt.Sub(start)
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
	Context("when the context is canceled while waiting for the registration reply", func() {
		const withheldReplyTimeout = 5 * time.Second
		var serverReadErr chan error
		BeforeEach(func() {
			*events = []types.EventDescription{
				{
					Source: "foo",
					Name:   "bar",
				},
			}
			serverReadErr = make(chan error, 1)
			readErr, cancel := serverReadErr, cancelContext
			server.AppendHandlers(func(w http.ResponseWriter, r *http.Request) {
				ws, err := (&websocket.Upgrader{}).Upgrade(w, r, nil)
				Expect(err).To(BeNil())
				defer ws.Close()

				messageType, _, err := ws.ReadMessage()
				Expect(err).To(BeNil())
				Expect(messageType).To(Equal(websocket.TextMessage))

				// Withhold the registration reply and cancel while the client waits for it.
				cancel()

				Expect(ws.SetReadDeadline(time.Now().Add(withheldReplyTimeout))).To(Succeed())
				_, _, err = ws.ReadMessage()
				readErr <- err
			})
		})
		It("should return the context error promptly and close the connection", func() {
			Expect(*returnedErr).To(MatchError(context.Canceled))
			Expect(*returnedErr).To(MatchError(ContainSubstring(`["foo_bar"]`)))
			Expect(*returnedChannel).To(BeNil())
			Expect(listenDuration).To(BeNumerically("<", withheldReplyTimeout/2))

			var err error
			Eventually(serverReadErr, withheldReplyTimeout).Should(Receive(&err))
			var netErr net.Error
			Expect(errors.As(err, &netErr) && netErr.Timeout()).To(BeFalse(), "the server should see the client close the connection, not its read deadline: %v", err)
			Expect(err).To(HaveOccurred())
		})
	})
	Context("when the context is canceled while the registration write is blocked", func() {
		const releaseTimeout = 5 * time.Second
		var (
			serverReadErr chan error
			canceledAt    chan time.Time
		)
		BeforeEach(func() {
			// A register action far larger than the socket buffers blocks the
			// client's write as long as the server does not read it.
			*events = make([]types.EventDescription, 1<<20)
			for i := range *events {
				(*events)[i] = types.EventDescription{Source: "foo", Name: "bar"}
			}
			serverReadErr, canceledAt = make(chan error, 1), make(chan time.Time, 1)
			readErr, canceled, cancel, registered := serverReadErr, canceledAt, cancelContext, listened
			server.AppendHandlers(func(w http.ResponseWriter, r *http.Request) {
				ws, err := (&websocket.Upgrader{}).Upgrade(w, r, nil)
				Expect(err).To(BeNil())
				defer ws.Close()

				// The first frame header proves the client is writing the
				// register action; stop reading and cancel mid-write.
				_, _, err = ws.NextReader()
				Expect(err).To(BeNil())
				canceled <- time.Now()
				cancel()

				// Read nothing more until ListenEvents returned; past the
				// timeout, reading below unblocks the client and fails the spec.
				select {
				case <-registered:
				case <-time.After(releaseTimeout):
				}

				Expect(ws.SetReadDeadline(time.Now().Add(releaseTimeout))).To(Succeed())
				for {
					if _, _, err = ws.ReadMessage(); err != nil {
						readErr <- err

						return
					}
				}
			})
		})
		It("should return the context error promptly and close the connection", func() {
			Expect(*returnedErr).To(MatchError(context.Canceled))
			Expect(*returnedChannel).To(BeNil())
			var cancellation time.Time
			Expect(canceledAt).To(Receive(&cancellation))
			Expect(returnedAt.Sub(cancellation)).To(BeNumerically("<", releaseTimeout/2))

			var err error
			Eventually(serverReadErr, 2*releaseTimeout).Should(Receive(&err))
			var netErr net.Error
			Expect(errors.As(err, &netErr) && netErr.Timeout()).To(BeFalse(), "the server should see the client close the connection, not its read deadline: %v", err)
			Expect(err).To(HaveOccurred())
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
