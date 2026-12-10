package clientfake

import (
	"context"
	"encoding/json"
	"fmt"
	"reflect"
	"sync"

	"github.com/nikolalohinski/free-go/types"
)

// realEventChannelBuffer matches the buffered channel capacity used by the real
// client's ListenEvents implementation (client/events.go).
const realEventChannelBuffer = 10

type eventSubscriber struct {
	ch     chan types.Event
	done   chan struct{}
	filter map[string]struct{}

	sendMu sync.RWMutex
	closed bool
}

func (s *eventSubscriber) send(event types.Event) {
	s.sendMu.RLock()
	defer s.sendMu.RUnlock()

	if s.closed {
		return
	}

	select {
	case <-s.done:
		return
	default:
	}

	select {
	case s.ch <- event:
	case <-s.done:
	}
}

// ListenEvents subscribes to fake WebSocket events matching any of the
// requested EventDescription filters (or all events when events is empty).
// Each subscriber receives a 10-slot buffered channel matching the real client's
// ListenEvents capacity, with blocking backpressure (events are never dropped
// silently while the subscriber is active). When ctx is canceled, any blocked
// emitter is unblocked, the subscriber is unregistered, and the returned
// channel is closed without leaving a parked goroutine behind.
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
		ch:     make(chan types.Event, realEventChannelBuffer),
		done:   make(chan struct{}),
		filter: filter,
	}

	f.mu.Lock()
	f.nextSubID++
	subID := f.nextSubID
	f.subscribers[subID] = sub
	f.mu.Unlock()

	context.AfterFunc(ctx, func() {
		close(sub.done)

		f.mu.Lock()
		delete(f.subscribers, subID)
		f.mu.Unlock()

		sub.sendMu.Lock()
		sub.closed = true
		close(sub.ch)
		sub.sendMu.Unlock()
	})

	return sub.ch, nil
}

// EmitEvent marshals result into a successful WebSocketNotification matching
// desc and delivers it to every matching active subscriber. Delivery blocks on
// a full subscriber buffer until the consumer reads or cancels its context,
// matching the real client's backpressure semantics without silent drops.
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

// EmitRawEvent delivers a pre-constructed Event (including error events) to
// every matching active subscriber. Delivery occurs outside the fake's state
// mutex, clones mutable payload and error fields per subscriber, and blocks on
// a full subscriber buffer until the consumer reads or cancels its context.
func (f *Fake) EmitRawEvent(desc types.EventDescription, event types.Event) {
	f.mu.RLock()
	targets := f.matchingSubscribersLocked(desc)
	f.mu.RUnlock()

	deliverEvent(targets, event)
}

func buildNotificationEvent(desc types.EventDescription, result any) (types.Event, bool) {
	raw, err := json.Marshal(result)
	if err != nil {
		return types.Event{}, false
	}

	return types.Event{
		Notification: types.WebSocketNotification{
			Action:  types.WebSocketAction(desc.String()),
			Success: true,
			Source:  desc.Source,
			Event:   desc.Name,
			Result:  raw,
		},
	}, true
}

func (f *Fake) matchingSubscribersLocked(desc types.EventDescription) []*eventSubscriber {
	key := desc.String()
	targets := make([]*eventSubscriber, 0, len(f.subscribers))

	for _, sub := range f.subscribers {
		if len(sub.filter) > 0 {
			if _, ok := sub.filter[key]; !ok {
				continue
			}
		}

		targets = append(targets, sub)
	}

	return targets
}

func deliverEvent(targets []*eventSubscriber, event types.Event) {
	for _, sub := range targets {
		sub.send(cloneEvent(event))
	}
}

func hasExportedField(structType reflect.Type) bool {
	for idx := range structType.NumField() {
		if structType.Field(idx).IsExported() {
			return true
		}
	}

	return false
}

func cloneError(err error) error {
	if err == nil {
		return nil
	}

	val := reflect.ValueOf(err)
	if val.Kind() != reflect.Pointer || val.IsNil() || val.Elem().Kind() != reflect.Struct {
		return err
	}

	if !hasExportedField(val.Elem().Type()) {
		return err
	}

	cloned, cloneErr := cloneReflectValue(val, make(map[visitKey]struct{}))
	if cloneErr != nil {
		return err
	}

	if clonedErr, ok := cloned.Interface().(error); ok {
		return clonedErr
	}

	return err
}

func cloneEvent(event types.Event) types.Event {
	out := event

	if event.Notification.Result != nil {
		raw := make(json.RawMessage, len(event.Notification.Result))
		copy(raw, event.Notification.Result)
		out.Notification.Result = raw
	}

	out.Error = cloneError(event.Error)

	return out
}
