package clientfake_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/nikolalohinski/free-go/client"
	"github.com/nikolalohinski/free-go/clientfake"
	"github.com/nikolalohinski/free-go/types"
	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	"github.com/onsi/gomega/gleak"
)

var _ = Describe("Events", func() {
	var fake *clientfake.Fake

	BeforeEach(func(_ SpecContext) {
		fake = clientfake.New()
	})

	It("rejects already-canceled contexts immediately", func(ctx SpecContext) {
		canceledCtx, cancel := context.WithCancel(ctx)
		cancel()

		_, err := fake.ListenEvents(canceledCtx, nil)
		Expect(errors.Is(err, context.Canceled)).To(BeTrue())
	})

	It("delivers matching events to subscribers without leaking goroutines and closes cleanly on cancel", func(ctx SpecContext) {
		beforeSub := gleak.Goroutines()

		vmDesc := types.EventDescription{Source: types.EventSourceVM, Name: types.EventStateChanged}
		diskDesc := types.EventDescription{Source: types.EventSourceVMDisk, Name: types.EventDiskTaskDone}

		subCtx1, cancel1 := context.WithCancel(ctx)
		defer cancel1()
		vmOnlyCh, err := fake.ListenEvents(subCtx1, []types.EventDescription{vmDesc})
		Expect(err).NotTo(HaveOccurred())

		subCtx2, cancel2 := context.WithCancel(ctx)
		defer cancel2()
		allCh, err := fake.ListenEvents(subCtx2, nil)
		Expect(err).NotTo(HaveOccurred())

		// context.AfterFunc registers cleanup without parking a goroutine per subscriber.
		Expect(gleak.Goroutines()).NotTo(gleak.HaveLeaked(beforeSub))

		Expect(fake.EmitEvent(diskDesc, types.VmDiskTask{ID: 7, Done: true})).To(Succeed())
		Expect(fake.EmitEvent(vmDesc, types.VmStateChange{ID: 3, Status: types.RunningStatus})).To(Succeed())

		var vmEv types.Event
		Eventually(vmOnlyCh).WithContext(ctx).WithTimeout(time.Second).Should(Receive(&vmEv))
		Expect(vmEv.Notification.Source).To(Equal(types.EventSourceVM))
		var change types.VmStateChange
		Expect(json.Unmarshal(vmEv.Notification.Result, &change)).To(Succeed())
		Expect(change).To(Equal(types.VmStateChange{ID: 3, Status: types.RunningStatus}))

		var firstEv, secondEv types.Event
		Eventually(allCh).WithContext(ctx).WithTimeout(time.Second).Should(Receive(&firstEv))
		Expect(firstEv.Notification.Source).To(Equal(types.EventSourceVMDisk))
		Eventually(allCh).WithContext(ctx).WithTimeout(time.Second).Should(Receive(&secondEv))
		Expect(secondEv.Notification.Source).To(Equal(types.EventSourceVM))

		cancel1()
		cancel2()

		expectEventChannelClosed(ctx, vmOnlyCh)
		expectEventChannelClosed(ctx, allCh)

		fake.EmitRawEvent(vmDesc, types.Event{Error: errors.New("late")})
	})

	It("isolates mutable Event.Error pointers across subscribers", func(ctx SpecContext) {
		vmDesc := types.EventDescription{Source: types.EventSourceVM, Name: types.EventStateChanged}

		subCtx1, cancel1 := context.WithCancel(ctx)
		defer cancel1()
		ch1, err := fake.ListenEvents(subCtx1, []types.EventDescription{vmDesc})
		Expect(err).NotTo(HaveOccurred())

		subCtx2, cancel2 := context.WithCancel(ctx)
		defer cancel2()
		ch2, err := fake.ListenEvents(subCtx2, []types.EventDescription{vmDesc})
		Expect(err).NotTo(HaveOccurred())

		apiErr := &client.APIError{Code: "original_code", Message: "original_message"}
		fake.EmitRawEvent(vmDesc, types.Event{Error: apiErr})

		// Mutating the original pointer after emit does not affect delivered events.
		apiErr.Code = "mutated_caller"

		var ev1, ev2 types.Event
		Eventually(ch1).WithContext(ctx).WithTimeout(time.Second).Should(Receive(&ev1))
		Eventually(ch2).WithContext(ctx).WithTimeout(time.Second).Should(Receive(&ev2))

		var sub1Err, sub2Err *client.APIError
		Expect(errors.As(ev1.Error, &sub1Err)).To(BeTrue())
		Expect(errors.As(ev2.Error, &sub2Err)).To(BeTrue())
		Expect(sub1Err.Code).To(Equal("original_code"))
		Expect(sub2Err.Code).To(Equal("original_code"))

		// Mutating subscriber 1's error does not affect subscriber 2's copy.
		sub1Err.Code = "mutated_sub1"
		Expect(sub2Err.Code).To(Equal("original_code"))

		// Wrapped error chains (single %w, nested %w, and errors.Join) isolate mutable
		// causes per subscriber while preserving sentinel identity and emitter state.
		wrappedOrigin := &client.APIError{Code: "wrapped_code", Message: "wrapped_msg"}
		wrappedErr := fmt.Errorf("outer: %w", fmt.Errorf("inner: %w", wrappedOrigin))
		joinedErr := errors.Join(client.ErrPathNotFound, wrappedErr)
		fake.EmitRawEvent(vmDesc, types.Event{Error: joinedErr})

		var wEv1, wEv2 types.Event
		Eventually(ch1).WithContext(ctx).WithTimeout(time.Second).Should(Receive(&wEv1))
		Eventually(ch2).WithContext(ctx).WithTimeout(time.Second).Should(Receive(&wEv2))

		Expect(errors.Is(wEv1.Error, client.ErrPathNotFound)).To(BeTrue())
		Expect(errors.Is(wEv2.Error, client.ErrPathNotFound)).To(BeTrue())

		var wSub1, wSub2 *client.APIError
		Expect(errors.As(wEv1.Error, &wSub1)).To(BeTrue())
		Expect(errors.As(wEv2.Error, &wSub2)).To(BeTrue())
		Expect(wSub1.Code).To(Equal("wrapped_code"))
		Expect(wSub2.Code).To(Equal("wrapped_code"))

		wSub1.Code = "mutated_wrapped_sub1"
		wSub2.Message = "mutated_wrapped_sub2"
		Expect(wSub2.Code).To(Equal("wrapped_code"))
		Expect(wSub1.Message).To(Equal("wrapped_msg"))
		Expect(wrappedOrigin.Code).To(Equal("wrapped_code"))
		Expect(wrappedOrigin.Message).To(Equal("wrapped_msg"))

		// Sentinel-only errors.Join allocates a fresh join and backing slice per
		// subscriber so mutating one subscriber's Unwrap() slice cannot affect
		// other subscribers or the emitter while preserving sentinel identity.
		sentinelJoin := errors.Join(client.ErrPathNotFound, client.ErrTaskNotFound)
		fake.EmitRawEvent(vmDesc, types.Event{Error: sentinelJoin})

		var jEv1, jEv2 types.Event
		Eventually(ch1).WithContext(ctx).WithTimeout(time.Second).Should(Receive(&jEv1))
		Eventually(ch2).WithContext(ctx).WithTimeout(time.Second).Should(Receive(&jEv2))

		Expect(errors.Is(jEv1.Error, client.ErrPathNotFound)).To(BeTrue())
		Expect(errors.Is(jEv1.Error, client.ErrTaskNotFound)).To(BeTrue())
		Expect(errors.Is(jEv2.Error, client.ErrPathNotFound)).To(BeTrue())
		Expect(errors.Is(jEv2.Error, client.ErrTaskNotFound)).To(BeTrue())

		type multiUnwrapper interface{ Unwrap() []error }
		u1, ok := jEv1.Error.(multiUnwrapper)
		Expect(ok).To(BeTrue())
		u2, ok := jEv2.Error.(multiUnwrapper)
		Expect(ok).To(BeTrue())
		uOrig, ok := sentinelJoin.(multiUnwrapper)
		Expect(ok).To(BeTrue())

		u1.Unwrap()[0] = errors.New("mutated_join_entry")
		Expect(errors.Is(jEv2.Error, client.ErrPathNotFound)).To(BeTrue())
		Expect(u2.Unwrap()[0]).To(Equal(client.ErrPathNotFound))
		Expect(errors.Is(sentinelJoin, client.ErrPathNotFound)).To(BeTrue())
		Expect(uOrig.Unwrap()[0]).To(Equal(client.ErrPathNotFound))

		cancel1()
		cancel2()
		expectEventChannelClosed(ctx, ch1)
		expectEventChannelClosed(ctx, ch2)
	})

	It("applies blocking backpressure at 10 buffered events, delivers every event without loss, and unblocks on cancel", func(ctx SpecContext) {
		vmDesc := types.EventDescription{Source: types.EventSourceVM, Name: types.EventStateChanged}

		subCtx, cancel := context.WithCancel(ctx)
		defer cancel()

		ch, err := fake.ListenEvents(subCtx, []types.EventDescription{vmDesc})
		Expect(err).NotTo(HaveOccurred())

		const bufferCap = 10
		const totalEmitted = 15

		// Fill the 10-slot buffer from a goroutine so any buffer-size regression fails
		// with a bounded timeout instead of hanging.
		filled := make(chan struct{})
		go func() {
			defer GinkgoRecover()
			defer close(filled)

			for idx := range bufferCap {
				Expect(fake.EmitEvent(vmDesc, types.VmStateChange{
					ID:     idx,
					Status: types.RunningStatus,
				})).To(Succeed())
			}
		}()
		Eventually(filled).WithContext(ctx).WithTimeout(time.Second).Should(BeClosed())

		// The 11th..15th emits must block while the buffer is full, without holding
		// the state mutex (so other Fake methods stay responsive).
		emitStarted := make(chan struct{})
		emitDone := make(chan struct{})
		go func() {
			defer GinkgoRecover()
			defer close(emitDone)

			close(emitStarted)

			for idx := bufferCap; idx < totalEmitted; idx++ {
				Expect(fake.EmitEvent(vmDesc, types.VmStateChange{
					ID:     idx,
					Status: types.RunningStatus,
				})).To(Succeed())
			}
		}()

		Eventually(emitStarted).WithContext(ctx).WithTimeout(time.Second).Should(BeClosed())
		Consistently(emitDone).WithContext(ctx).WithTimeout(30 * time.Millisecond).WithPolling(5 * time.Millisecond).ShouldNot(BeClosed())

		// Probe state-lock responsiveness in a bounded goroutine while the emitter is
		// provably blocked on backpressure.
		probeDone := make(chan struct{})
		go func() {
			defer GinkgoRecover()
			defer close(probeDone)

			_, probeErr := fake.APIVersion(ctx)
			Expect(probeErr).NotTo(HaveOccurred())
		}()
		Eventually(probeDone).WithContext(ctx).WithTimeout(time.Second).Should(BeClosed())

		// Concurrent consumer drains all 15 events in order; nothing is lost and emitter unblocks.
		for idx := range totalEmitted {
			var ev types.Event
			Eventually(ch).WithContext(ctx).WithTimeout(time.Second).Should(Receive(&ev))

			var change types.VmStateChange
			Expect(json.Unmarshal(ev.Notification.Result, &change)).To(Succeed())
			Expect(change.ID).To(Equal(idx))
		}

		Eventually(emitDone).WithContext(ctx).WithTimeout(time.Second).Should(BeClosed())

		// Canceling a subscriber whose buffer is full cleanly unblocks a blocked emitter.
		refilled := make(chan struct{})
		go func() {
			defer GinkgoRecover()
			defer close(refilled)

			for idx := range bufferCap {
				Expect(fake.EmitEvent(vmDesc, types.VmStateChange{ID: idx, Status: types.RunningStatus})).To(Succeed())
			}
		}()
		Eventually(refilled).WithContext(ctx).WithTimeout(time.Second).Should(BeClosed())

		blockedStarted := make(chan struct{})
		blockedDone := make(chan struct{})
		go func() {
			defer GinkgoRecover()
			defer close(blockedDone)

			close(blockedStarted)
			Expect(fake.EmitEvent(vmDesc, types.VmStateChange{ID: 99, Status: types.StoppedStatus})).To(Succeed())
		}()

		Eventually(blockedStarted).WithContext(ctx).WithTimeout(time.Second).Should(BeClosed())
		Consistently(blockedDone).WithContext(ctx).WithTimeout(20 * time.Millisecond).WithPolling(5 * time.Millisecond).ShouldNot(BeClosed())

		cancel()

		Eventually(blockedDone).WithContext(ctx).WithTimeout(time.Second).Should(BeClosed())

		// Drain remaining buffered events until the channel closes cleanly.
		Eventually(func(g Gomega) {
			for {
				select {
				case _, ok := <-ch:
					if !ok {
						return
					}
				default:
					g.Expect(false).To(BeTrue(), "channel not closed yet")

					return
				}
			}
		}).WithContext(ctx).WithTimeout(time.Second).Should(Succeed())
	})
})
