package client

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/gorilla/websocket"
	"github.com/nikolalohinski/free-go/types"
)

const (
	actionNotification = "notification"
	actionRegister     = "register"
)

type registerAction struct {
	RequestID types.WebSocketRequestID `json:"request_id,omitempty"`
	Action    string                   `json:"action"`
	Events    []string                 `json:"events"`
}

type registerResponse struct {
	RequestID string          `json:"request_id,omitempty"`
	Action    string          `json:"action"`
	Success   bool            `json:"success"`
	Result    json.RawMessage `json:"result,omitempty"`
	ErrorCode string          `json:"error_code"`
	Message   string          `json:"msg,omitempty"`
}

// ListenEvents implements Client.
func (c *client) ListenEvents(ctx context.Context, events []types.EventDescription) (chan types.Event, error) {
	ws, err := c.webSocket(ctx, "/ws/event")
	if err != nil {
		return nil, fmt.Errorf("websocket connection: %w", err)
	}

	registerActionPayload := registerAction{
		Action: actionRegister,
		Events: make([]string, len(events)),
	}
	for i, event := range events {
		registerActionPayload.Events[i] = fmt.Sprintf("%s_%s", event.Source, event.Name)
	}

	// The registration write and read do not watch ctx, and gorilla resets the
	// connection deadlines on every frame, so closing the connection is what
	// interrupts them once ctx is done.
	interrupted := make(chan struct{})
	stopInterrupting := context.AfterFunc(ctx, func() {
		_ = ws.NetConn().Close()
		close(interrupted)
	})
	err = register(ws, registerActionPayload)

	if !stopInterrupting() {
		// The cancellation won: the callback closes the connection, even when
		// the registration got through first, so wait for it and give up.
		<-interrupted

		if err != nil {
			return nil, fmt.Errorf("stopped registering to the %q websocket notifications: %w: %w", registerActionPayload.Events, ctx.Err(), err)
		}

		return nil, fmt.Errorf("stopped registering to the %q websocket notifications: %w", registerActionPayload.Events, ctx.Err())
	}

	// The registration won: the callback will never run, so the listener below
	// owns the connection and closes it gracefully once ctx is done.

	if err != nil {
		ws.Close()

		return nil, err
	}

	channel := make(chan types.Event, 10)

	go func() {
		var finalErr error

		// This goroutine only returns once the caller drains the stream: each
		// send below blocks while the channel buffer is full, so a consumer
		// that stops draining keeps the listener and its socket open, and
		// misses the notifications that follow, until it drains to the end.
		defer func() {
			if finalErr != nil {
				channel <- types.Event{
					Error: fmt.Errorf("encountered error while handling the event notification: %w", finalErr),
				}
			}

			err := ws.WriteMessage(websocket.CloseMessage, websocket.FormatCloseMessage(websocket.CloseNormalClosure, ""))
			if err != nil && !websocket.IsCloseError(err, websocket.CloseNormalClosure) {
				channel <- types.Event{
					Error: fmt.Errorf("failed to gracefully close websocket connection: %w", err),
				}
			}

			if err := ws.Close(); err != nil {
				channel <- types.Event{
					Error: fmt.Errorf("closing websocket returned an error: %w", err),
				}
			}

			close(channel)
		}()

		for {
			eventPayload, err := waitEventNotification(ctx, ws, actionNotification)
			if err != nil {
				finalErr = fmt.Errorf("wait json response: %w", err)

				return
			}

			if !eventPayload.Success {
				finalErr = fmt.Errorf("received unexpected event payload with success=%t", eventPayload.Success)

				return
			}
			// Blocks while the stream buffer is full: the caller must keep
			// draining it, or the listener stops reading the socket below.
			channel <- types.Event{
				Notification: *eventPayload,
			}
		}
	}()

	return channel, nil
}

func register(ws *websocket.Conn, payload registerAction) error {
	if err := ws.WriteJSON(payload); err != nil {
		return fmt.Errorf("failed to register action: %w", err)
	}

	var response registerResponse
	if err := ws.ReadJSON(&response); err != nil {
		return fmt.Errorf("failed to read register response from websocket: %w", err)
	}

	if !response.Success {
		return fmt.Errorf("registering to websocket notifications failed with error code %q: %q", response.ErrorCode, response.Message)
	}

	return nil
}

func waitEventNotification(ctx context.Context, ws *websocket.Conn, action types.WebSocketAction) (*types.WebSocketNotification, error) {
	for {
		message, err := waitJSONResponse[types.WebSocketNotification](ctx, ws)
		if err != nil {
			return nil, err
		}

		if message.Action == action {
			return message, nil
		}
	}
}
