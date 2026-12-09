package clientfake

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/nikolalohinski/free-go/types"
)

const eventChannelBuffer = 64

type eventSubscriber struct {
	ch     chan types.Event
	filter map[string]struct{}
	closed bool
}

// ListenEvents subscribes to fake WebSocket events matching any of the
// requested EventDescription filters (or all events when events is empty).
// Each subscriber receives a 64-slot buffered channel; events emitted while
// the buffer is full are dropped without blocking. When ctx is canceled, the
// subscriber is unregistered and the returned channel is closed without
// leaving a parked goroutine behind.
func (f *Fake) ListenEvents(ctx context.Context, events []types.EventDescription) (chan types.Event, error) {
	if err := f.checkError(ctx, "ListenEvents"); err != nil {
		return nil, err
	}

	if err := ctx.Err(); err != nil {
		return nil, fmt.Errorf("listen events: %w", err)
	}

	filter := make(map[string]struct{}, len(events))

	for _, ev := range events {
		desc := ev
		filter[desc.String()] = struct{}{}
	}

	sub := &eventSubscriber{
		ch:     make(chan types.Event, eventChannelBuffer),
		filter: filter,
	}

	f.mu.Lock()
	f.nextSubID++
	subID := f.nextSubID
	f.subscribers[subID] = sub
	f.mu.Unlock()

	context.AfterFunc(ctx, func() {
		f.mu.Lock()
		defer f.mu.Unlock()

		if existing, ok := f.subscribers[subID]; ok {
			delete(f.subscribers, subID)

			if !existing.closed {
				existing.closed = true
				close(existing.ch)
			}
		}
	})

	return sub.ch, nil
}

// EmitEvent marshals result into a successful WebSocketNotification matching
// desc and delivers it nonblockingly into each matching active subscriber's
// 64-slot buffer, dropping the event for any subscriber whose buffer is full.
func (f *Fake) EmitEvent(desc types.EventDescription, result any) error {
	raw, err := json.Marshal(result)
	if err != nil {
		return fmt.Errorf("marshal event payload: %w", err)
	}

	event := types.Event{
		Notification: types.WebSocketNotification{
			Action:  types.WebSocketAction(desc.String()),
			Success: true,
			Source:  desc.Source,
			Event:   desc.Name,
			Result:  raw,
		},
	}

	f.EmitRawEvent(desc, event)

	return nil
}

// EmitRawEvent delivers a pre-constructed Event nonblockingly into each
// matching active subscriber's 64-slot buffer, dropping the event for any
// subscriber whose buffer is full.
func (f *Fake) EmitRawEvent(desc types.EventDescription, event types.Event) {
	f.mu.Lock()
	defer f.mu.Unlock()

	f.emitRawEventLocked(desc, event)
}

func (f *Fake) emitEventLocked(desc types.EventDescription, result any) {
	raw, err := json.Marshal(result)
	if err != nil {
		return
	}

	f.emitRawEventLocked(desc, types.Event{
		Notification: types.WebSocketNotification{
			Action:  types.WebSocketAction(desc.String()),
			Success: true,
			Source:  desc.Source,
			Event:   desc.Name,
			Result:  raw,
		},
	})
}

func cloneEvent(event types.Event) types.Event {
	out := event

	if event.Notification.Result != nil {
		raw := make(json.RawMessage, len(event.Notification.Result))
		copy(raw, event.Notification.Result)
		out.Notification.Result = raw
	}

	return out
}

func (f *Fake) emitRawEventLocked(desc types.EventDescription, event types.Event) {
	key := desc.String()

	for _, sub := range f.subscribers {
		if sub.closed {
			continue
		}

		if len(sub.filter) > 0 {
			if _, ok := sub.filter[key]; !ok {
				continue
			}
		}

		select {
		case sub.ch <- cloneEvent(event):
		default:
		}
	}
}
