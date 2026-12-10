package clientfake_test

import (
	"context"
	"encoding/json"
	"errors"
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

		// Fill the 10-slot buffer synchronously without a consumer.
		for idx := range bufferCap {
			Expect(fake.EmitEvent(vmDesc, types.VmStateChange{
				ID:     idx,
				Status: types.RunningStatus,
			})).To(Succeed())
		}

		// The 11th..15th emits must block while the buffer is full, without holding
		// the state mutex (so other Fake methods stay responsive).
		emitDone := make(chan struct{})
		go func() {
			defer GinkgoRecover()
			defer close(emitDone)

			for idx := bufferCap; idx < totalEmitted; idx++ {
				Expect(fake.EmitEvent(vmDesc, types.VmStateChange{
					ID:     idx,
					Status: types.RunningStatus,
				})).To(Succeed())
			}
		}()

		// Fake methods remain unblocked while the emitter is blocked on backpressure.
		_, err = fake.APIVersion(ctx)
		Expect(err).NotTo(HaveOccurred())

		Consistently(emitDone, 30*time.Millisecond, 5*time.Millisecond).ShouldNot(BeClosed())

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
		for idx := range bufferCap {
			Expect(fake.EmitEvent(vmDesc, types.VmStateChange{ID: idx, Status: types.RunningStatus})).To(Succeed())
		}

		blockedDone := make(chan struct{})
		go func() {
			defer GinkgoRecover()
			defer close(blockedDone)

			Expect(fake.EmitEvent(vmDesc, types.VmStateChange{ID: 99, Status: types.StoppedStatus})).To(Succeed())
		}()

		Consistently(blockedDone, 20*time.Millisecond, 5*time.Millisecond).ShouldNot(BeClosed())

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
