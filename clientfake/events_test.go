package clientfake_test

import (
	"context"
	"encoding/json"
	"errors"

	"github.com/nikolalohinski/free-go/clientfake"
	"github.com/nikolalohinski/free-go/types"
	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
)

var _ = Describe("Events", func() {
	var fake *clientfake.Fake

	BeforeEach(func() {
		fake = clientfake.New()
	})

	It("fails immediately when context is already canceled", func() {
		canceledCtx, cancel := context.WithCancel(context.Background())
		cancel()

		ch, err := fake.ListenEvents(canceledCtx, nil)
		Expect(err).To(HaveOccurred())
		Expect(errors.Is(err, context.Canceled)).To(BeTrue())
		Expect(ch).To(BeNil())
	})

	It("respects ListenEvents error hooks", func() {
		injected := errors.New("ws down")
		fake.SetMethodErrorOnce("ListenEvents", injected)

		ch, err := fake.ListenEvents(context.Background(), nil)
		Expect(err).To(MatchError(injected))
		Expect(ch).To(BeNil())
	})

	It("filters, fans out, and closes channels cleanly on cancel without leaking goroutines", func() {
		vmDesc := types.EventDescription{Source: types.EventSourceVM, Name: types.EventStateChanged}
		diskDesc := types.EventDescription{Source: types.EventSourceVMDisk, Name: types.EventDiskTaskDone}

		ctx1, cancel1 := context.WithCancel(context.Background())
		defer cancel1()
		ctx2, cancel2 := context.WithCancel(context.Background())
		defer cancel2()

		vmOnlyCh, err := fake.ListenEvents(ctx1, []types.EventDescription{vmDesc})
		Expect(err).NotTo(HaveOccurred())

		allCh, err := fake.ListenEvents(ctx2, nil)
		Expect(err).NotTo(HaveOccurred())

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

		Eventually(func() bool {
			_, ok := <-vmOnlyCh

			return !ok
		}).Should(BeTrue())

		Eventually(func() bool {
			_, ok := <-allCh

			return !ok
		}).Should(BeTrue())

		fake.EmitRawEvent(vmDesc, types.Event{Error: errors.New("late")})
	})
})
