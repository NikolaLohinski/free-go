package clientfake

import (
	"context"
	"encoding/json"
	"fmt"
	"reflect"
	"sync"
	"unsafe"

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

func isErrorWrapper(err error) bool {
	type singleUnwrapper interface{ Unwrap() error }

	type multiUnwrapper interface{ Unwrap() []error }

	if _, ok := err.(singleUnwrapper); ok {
		return true
	}

	_, ok := err.(multiUnwrapper)

	return ok
}

func cloneError(err error) error {
	if err == nil {
		return nil
	}

	cloned, _, cloneErr := cloneErrorInternal(err, make(map[visitKey]struct{}))
	if cloneErr != nil {
		return err
	}

	return cloned
}

func cloneErrorInternal(err error, visiting map[visitKey]struct{}) (error, bool, error) {
	if err == nil {
		return nil, false, nil
	}

	val := reflect.ValueOf(err)

	if val.Kind() == reflect.Pointer {
		return cloneErrorPointer(err, val, visiting)
	}

	if val.Kind() == reflect.Struct {
		return cloneErrorStructValue(err, val, visiting)
	}

	return err, false, nil
}

func cloneErrorPointer(err error, val reflect.Value, visiting map[visitKey]struct{}) (error, bool, error) {
	if val.IsNil() || val.Elem().Kind() != reflect.Struct {
		return err, false, nil
	}

	mutable := hasExportedField(val.Elem().Type())
	if !mutable && !isErrorWrapper(err) {
		return err, false, nil
	}

	key := visitKey{ptr: val.Pointer(), typ: val.Type()}
	if _, seen := visiting[key]; seen {
		return err, false, fmt.Errorf("cyclic error pointer of type %q", val.Type().String())
	}

	visiting[key] = struct{}{}
	defer delete(visiting, key)

	clonedElem, innerChanged, cloneErr := cloneErrorStructFields(val.Elem(), visiting)
	if cloneErr != nil {
		return err, false, cloneErr
	}

	if !mutable && !innerChanged {
		return err, false, nil
	}

	dstPtr := reflect.New(val.Elem().Type())
	dstPtr.Elem().Set(clonedElem)

	if clonedErr, ok := dstPtr.Interface().(error); ok {
		return clonedErr, true, nil
	}

	return err, false, nil
}

func cloneErrorStructValue(err error, val reflect.Value, visiting map[visitKey]struct{}) (error, bool, error) {
	mutable := hasExportedField(val.Type())
	if !mutable && !isErrorWrapper(err) {
		return err, false, nil
	}

	clonedElem, innerChanged, cloneErr := cloneErrorStructFields(val, visiting)
	if cloneErr != nil {
		return err, false, cloneErr
	}

	if !mutable && !innerChanged {
		return err, false, nil
	}

	if clonedErr, ok := clonedElem.Interface().(error); ok {
		return clonedErr, true, nil
	}

	return err, false, nil
}

func cloneErrorStructFields(val reflect.Value, visiting map[visitKey]struct{}) (reflect.Value, bool, error) {
	dst := reflect.New(val.Type()).Elem()
	dst.Set(val)

	changed := false

	for idx := range dst.NumField() {
		dstField := dst.Field(idx)
		rwField := reflect.NewAt(dstField.Type(), unsafe.Pointer(dstField.UnsafeAddr())).Elem()

		clonedField, fieldChanged, err := cloneErrorReflectValue(rwField, visiting)
		if err != nil {
			return reflect.Value{}, false, err
		}

		if clonedField.IsValid() {
			rwField.Set(clonedField)
		}

		if fieldChanged {
			changed = true
		}
	}

	return dst, changed, nil
}

func cloneErrorReflectSlice(val reflect.Value, visiting map[visitKey]struct{}) (reflect.Value, bool, error) {
	if val.IsNil() {
		return reflect.Zero(val.Type()), false, nil
	}

	if val.Len() > 0 {
		key := visitKey{
			ptr:      val.Pointer(),
			length:   val.Len(),
			capacity: val.Cap(),
			typ:      val.Type(),
		}
		if _, seen := visiting[key]; seen {
			return reflect.Value{}, false, fmt.Errorf("cyclic error slice of type %q", val.Type().String())
		}

		visiting[key] = struct{}{}
		defer delete(visiting, key)
	}

	out := reflect.MakeSlice(val.Type(), val.Len(), val.Len())
	elemChanged := false

	for idx := range val.Len() {
		clonedElem, changed, err := cloneErrorReflectValue(val.Index(idx), visiting)
		if err != nil {
			return reflect.Value{}, false, err
		}

		if clonedElem.IsValid() {
			out.Index(idx).Set(clonedElem)
		}

		if changed {
			elemChanged = true
		}
	}

	return out, elemChanged, nil
}

func cloneErrorReflectMap(val reflect.Value, visiting map[visitKey]struct{}) (reflect.Value, bool, error) {
	if val.IsNil() {
		return reflect.Zero(val.Type()), false, nil
	}

	key := visitKey{ptr: val.Pointer(), typ: val.Type()}
	if _, seen := visiting[key]; seen {
		return reflect.Value{}, false, fmt.Errorf("cyclic error map of type %q", val.Type().String())
	}

	visiting[key] = struct{}{}
	defer delete(visiting, key)

	out := reflect.MakeMapWithSize(val.Type(), val.Len())
	iter := val.MapRange()

	for iter.Next() {
		clonedKey, _, err := cloneErrorReflectValue(iter.Key(), visiting)
		if err != nil {
			return reflect.Value{}, false, err
		}

		clonedVal, _, err := cloneErrorReflectValue(iter.Value(), visiting)
		if err != nil {
			return reflect.Value{}, false, err
		}

		out.SetMapIndex(clonedKey, clonedVal)
	}

	return out, true, nil
}

func cloneErrorReflectInterface(val reflect.Value, visiting map[visitKey]struct{}) (reflect.Value, bool, error) {
	if val.IsNil() {
		return val, false, nil
	}

	if innerErr, ok := val.Interface().(error); ok {
		clonedErr, changed, err := cloneErrorInternal(innerErr, visiting)
		if err != nil {
			return reflect.Value{}, false, err
		}

		if clonedErr == nil {
			return reflect.Zero(val.Type()), changed, nil
		}

		return reflect.ValueOf(clonedErr), changed, nil
	}

	cloned, err := cloneReflectValue(val.Elem(), visiting)
	if err != nil {
		return reflect.Value{}, false, err
	}

	return cloned, true, nil
}

func cloneErrorReflectPointer(val reflect.Value, visiting map[visitKey]struct{}) (reflect.Value, bool, error) {
	if val.IsNil() {
		return val, false, nil
	}

	if innerErr, ok := val.Interface().(error); ok {
		clonedErr, changed, err := cloneErrorInternal(innerErr, visiting)
		if err != nil {
			return reflect.Value{}, false, err
		}

		if clonedErr == nil {
			return reflect.Zero(val.Type()), changed, nil
		}

		return reflect.ValueOf(clonedErr), changed, nil
	}

	key := visitKey{ptr: val.Pointer(), typ: val.Type()}
	if _, seen := visiting[key]; seen {
		return reflect.Value{}, false, fmt.Errorf("cyclic error pointer of type %q", val.Type().String())
	}

	visiting[key] = struct{}{}
	defer delete(visiting, key)

	clonedElem, _, err := cloneErrorReflectValue(val.Elem(), visiting)
	if err != nil {
		return reflect.Value{}, false, err
	}

	out := reflect.New(val.Type().Elem())
	out.Elem().Set(clonedElem)

	return out, true, nil
}

func cloneErrorReflectStruct(val reflect.Value, visiting map[visitKey]struct{}) (reflect.Value, bool, error) {
	if innerErr, ok := val.Interface().(error); ok {
		clonedErr, changed, err := cloneErrorInternal(innerErr, visiting)
		if err != nil {
			return reflect.Value{}, false, err
		}

		return reflect.ValueOf(clonedErr), changed, nil
	}

	return cloneErrorStructFields(val, visiting)
}

func cloneErrorReflectArray(val reflect.Value, visiting map[visitKey]struct{}) (reflect.Value, bool, error) {
	out := reflect.New(val.Type()).Elem()
	elemChanged := false

	for idx := range val.Len() {
		clonedElem, changed, err := cloneErrorReflectValue(val.Index(idx), visiting)
		if err != nil {
			return reflect.Value{}, false, err
		}

		out.Index(idx).Set(clonedElem)

		if changed {
			elemChanged = true
		}
	}

	return out, elemChanged, nil
}

func cloneErrorReflectValue(val reflect.Value, visiting map[visitKey]struct{}) (reflect.Value, bool, error) {
	if !val.IsValid() {
		return val, false, nil
	}

	switch val.Kind() { //nolint:exhaustive // Remaining kinds are immutable scalars or opaque handles.
	case reflect.Interface:
		return cloneErrorReflectInterface(val, visiting)
	case reflect.Pointer:
		return cloneErrorReflectPointer(val, visiting)
	case reflect.Slice:
		return cloneErrorReflectSlice(val, visiting)
	case reflect.Map:
		return cloneErrorReflectMap(val, visiting)
	case reflect.Struct:
		return cloneErrorReflectStruct(val, visiting)
	case reflect.Array:
		return cloneErrorReflectArray(val, visiting)
	default:
		return val, false, nil
	}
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
