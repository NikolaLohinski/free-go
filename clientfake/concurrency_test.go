package clientfake_test

import (
	"context"
	"fmt"
	"sync"

	"github.com/nikolalohinski/free-go/clientfake"
	"github.com/nikolalohinski/free-go/types"
	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
)

var _ = Describe("Concurrency", func() {
	It("handles concurrent reads, writes, ListFiles iterations, and event fan-out safely under -race", func() {
		ctx := context.Background()
		fake := clientfake.New()
		fake.SeedDirectory("/Freebox/concurrent")

		evCtx, cancelEvents := context.WithCancel(ctx)
		defer cancelEvents()

		evCh, err := fake.ListenEvents(evCtx, nil)
		Expect(err).NotTo(HaveOccurred())

		var drainWG sync.WaitGroup
		drainWG.Add(1)
		go func() {
			defer GinkgoRecover()
			defer drainWG.Done()
			for range evCh {
			}
		}()

		const workers = 8
		const iterations = 10

		var wg sync.WaitGroup
		wg.Add(workers)
		for workerIdx := range workers {
			go func(id int) {
				defer GinkgoRecover()
				defer wg.Done()

				for iterIdx := range iterations {
					filePath := fmt.Sprintf("/Freebox/concurrent/w%d-f%d.txt", id, iterIdx)
					fake.SeedFile(filePath, []byte("data"), "text/plain")

					for _, listErr := range fake.ListFiles(ctx, "/Freebox/concurrent") {
						Expect(listErr).NotTo(HaveOccurred())
					}

					vm, vmErr := fake.CreateVirtualMachine(ctx, types.VirtualMachinePayload{
						Name:   fmt.Sprintf("vm-%d-%d", id, iterIdx),
						VCPUs:  1,
						Memory: 256,
					})
					Expect(vmErr).NotTo(HaveOccurred())
					Expect(fake.StartVirtualMachine(ctx, vm.ID)).To(Succeed())
					Expect(fake.StopVirtualMachine(ctx, vm.ID)).To(Succeed())
				}
			}(workerIdx)
		}

		wg.Wait()
		cancelEvents()
		drainWG.Wait()

		vms, err := fake.ListVirtualMachines(ctx)
		Expect(err).NotTo(HaveOccurred())
		Expect(vms).To(HaveLen(workers * iterations))
	})
})
