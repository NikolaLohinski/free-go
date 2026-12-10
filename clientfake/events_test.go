package clientfake_test

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"github.com/nikolalohinski/free-go/clientfake"
	"github.com/nikolalohinski/free-go/types"
	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	"github.com/onsi/gomega/gleak"
)

var _ = Describe("Events", func() {
	var fake *clientfake.Fake

	BeforeEach(func() {
		fake = clientfake.New()
	})

	It("fails immediately when context is already canceled", func(ctx SpecContext) {
		canceledCtx, cancel := context.WithCancel(ctx)
		cancel()

		ch, err := fake.ListenEvents(canceledCtx, nil)
		Expect(err).To(HaveOccurred())
		Expect(errors.Is(err, context.Canceled)).To(BeTrue())
		Expect(ch).To(BeNil())
	})

	It("respects ListenEvents error hooks", func(ctx SpecContext) {
		injected := errors.New("ws down")
		fake.SetMethodErrorOnce("ListenEvents", injected)

		ch, err := fake.ListenEvents(ctx, nil)
		Expect(err).To(MatchError(injected))
		Expect(ch).To(BeNil())
	})

	It("filters, fans out, and closes channels cleanly on cancel without leaking goroutines", func(ctx SpecContext) {
		vmDesc := types.EventDescription{Source: types.EventSourceVM, Name: types.EventStateChanged}
		diskDesc := types.EventDescription{Source: types.EventSourceVMDisk, Name: types.EventDiskTaskDone}

		ctx1, cancel1 := context.WithCancel(ctx)
		defer cancel1()
		ctx2, cancel2 := context.WithCancel(ctx)
		defer cancel2()

		beforeSub := gleak.Goroutines()

		vmOnlyCh, err := fake.ListenEvents(ctx1, []types.EventDescription{vmDesc})
		Expect(err).NotTo(HaveOccurred())

		allCh, err := fake.ListenEvents(ctx2, nil)
		Expect(err).NotTo(HaveOccurred())

		// ListenEvents must not park extra goroutines while subscriptions are active.
		Expect(gleak.Goroutines()).NotTo(gleak.HaveLeaked(beforeSub))

		Expect(fake.EmitEvent(diskDesc, types.VmDiskTask{ID: 7, Done: true})).To(Succeed())
		Expect(fake.EmitEvent(vmDesc, types.VmStateChange{ID: 3, Status: types.RunningStatus})).To(Succeed())

		var vmEv types.Event
		Eventually(vmOnlyCh).Should(Receive(&vmEv))
		Expect(vmEv.Notification.Source).To(Equal(types.EventSourceVM))
		var change types.VmStateChange
		Expect(json.Unmarshal(vmEv.Notification.Result, &change)).To(Succeed())
		Expect(change).To(Equal(types.VmStateChange{ID: 3, Status: types.RunningStatus}))

		var firstEv, secondEv types.Event
		Eventually(allCh).Should(Receive(&firstEv))
		Expect(firstEv.Notification.Source).To(Equal(types.EventSourceVMDisk))
		Eventually(allCh).Should(Receive(&secondEv))
		Expect(secondEv.Notification.Source).To(Equal(types.EventSourceVM))

		cancel1()
		cancel2()

		expectEventChannelClosed(ctx, vmOnlyCh)
		expectEventChannelClosed(ctx, allCh)

		fake.EmitRawEvent(vmDesc, types.Event{Error: errors.New("late")})
	})

	It("drops excess events without blocking when a subscriber's 64-slot buffer is full", func(ctx SpecContext) {
		vmDesc := types.EventDescription{Source: types.EventSourceVM, Name: types.EventStateChanged}
		subCtx, cancel := context.WithCancel(ctx)
		defer cancel()

		ch, err := fake.ListenEvents(subCtx, []types.EventDescription{vmDesc})
		Expect(err).NotTo(HaveOccurred())

		const bufferCap = 64
		const totalEmitted = 70

		done := make(chan struct{})

		DeferCleanup(func(cleanupCtx SpecContext) {
			cancel()

			drainCtx, cancelDrain := context.WithTimeout(cleanupCtx, time.Second)
			defer cancelDrain()

			for {
				select {
				case <-done:
					return
				case <-drainCtx.Done():
					return
				case _, ok := <-ch:
					if !ok {
						select {
						case <-done:
						case <-drainCtx.Done():
						}

						return
					}
				}
			}
		})

		go func() {
			defer GinkgoRecover()
			defer close(done)

			for idx := range totalEmitted {
				Expect(fake.EmitEvent(vmDesc, types.VmStateChange{
					ID:     idx,
					Status: types.RunningStatus,
				})).To(Succeed())
			}
		}()

		Eventually(done).Should(BeClosed())

		for idx := range bufferCap {
			var ev types.Event
			Eventually(ch).Should(Receive(&ev))

			var change types.VmStateChange
			Expect(json.Unmarshal(ev.Notification.Result, &change)).To(Succeed())
			Expect(change.ID).To(Equal(idx))
		}

		// Overflow events beyond the 64-slot buffer were dropped.
		Consistently(ch, "20ms", "5ms").ShouldNot(Receive())

		cancel()
		expectEventChannelClosed(ctx, ch)
	})
})
