package clientfake_test

import (
	"context"
	"fmt"
	"sync"
	"time"

	"github.com/nikolalohinski/free-go/clientfake"
	"github.com/nikolalohinski/free-go/types"
	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
)

var _ = Describe("Concurrency", func() {
	It("handles parallel reads, writes, ListFiles, and event cancellation under active publishers without data races or leaks", func(ctx SpecContext) {
		fake := clientfake.New()
		fake.SeedDirectory("/Freebox/concurrent")

		evCtx, cancelEv := context.WithCancel(ctx)
		defer cancelEv()

		evCh, err := fake.ListenEvents(evCtx, nil)
		Expect(err).NotTo(HaveOccurred())

		const workers = 8
		const iterations = 20

		// Start draining events in parallel so blocking backpressure flows smoothly
		// until evCtx is canceled mid-flight while publishers are still running.
		drainDone := make(chan struct{})
		go func() {
			defer GinkgoRecover()
			defer close(drainDone)

			for range evCh {
			}
		}()

		var wg sync.WaitGroup
		wg.Add(workers)

		midFlight := make(chan struct{})
		var cancelOnce sync.Once

		for workerIdx := range workers {
			go func(id int) {
				defer GinkgoRecover()
				defer wg.Done()

				for iterIdx := range iterations {
					if iterIdx == iterations/2 {
						cancelOnce.Do(func() {
							cancelEv()
							close(midFlight)
						})
					}

					filePath := fmt.Sprintf("/Freebox/concurrent/w%d-%d.txt", id, iterIdx)
					fake.SeedFile(filePath, []byte("payload"), "text/plain")

					for _, listErr := range fake.ListFiles(ctx, "/Freebox/concurrent") {
						Expect(listErr).NotTo(HaveOccurred())
					}

					vm, createErr := fake.CreateVirtualMachine(ctx, types.VirtualMachinePayload{
						Name:     fmt.Sprintf("vm-%d-%d", id, iterIdx),
						Memory:   128,
						VCPUs:    1,
						DiskPath: types.Base64Path(filePath),
						DiskType: types.QCow2Disk,
						OS:       types.DebianOS,
					})
					Expect(createErr).NotTo(HaveOccurred())
					Expect(fake.StartVirtualMachine(ctx, vm.ID)).To(Succeed())
					Expect(fake.KillVirtualMachine(ctx, vm.ID)).To(Succeed())
					Expect(fake.DeleteVirtualMachine(ctx, vm.ID)).To(Succeed())
				}
			}(workerIdx)
		}

		workersDone := make(chan struct{})
		go func() {
			defer GinkgoRecover()
			defer close(workersDone)

			wg.Wait()
		}()

		Eventually(midFlight).WithContext(ctx).WithTimeout(5 * time.Second).Should(BeClosed())
		Eventually(drainDone).WithContext(ctx).WithTimeout(5 * time.Second).Should(BeClosed())
		Eventually(workersDone).WithContext(ctx).WithTimeout(10 * time.Second).Should(BeClosed())
	})
})
