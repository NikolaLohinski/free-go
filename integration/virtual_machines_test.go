//go:build integration

package integration_test

import (
	"context"
	"errors"
	"fmt"
	"path"
	"strconv"

	"github.com/google/uuid"
	"github.com/nikolalohinski/free-go/client"
	"github.com/nikolalohinski/free-go/types"
	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	. "github.com/onsi/gomega/gstruct"
)

var _ = Describe("virtual machines", Ordered, func() {
	var (
		rootDirectory = root + "/Logiciels"
		diskImagePath = rootDirectory + "/" + "free-go-debian-11-aarch64.qcow2"
		ctx           context.Context
	)
	BeforeAll(func() {
		ctx = context.Background()

		freeboxClient = freeboxClient.WithAppID(appID).WithPrivateToken(token)
		permissions := MustReturn(freeboxClient.Login(ctx))
		Expect(permissions.Settings).To(BeTrue(), fmt.Sprintf("the token for the '%s' app does not appear to have the permissions to modify freebox settings", appID))

		_, err := freeboxClient.CreateDirectory(ctx, root, "Logiciels")
		Expect(err).To(Or(BeNil(), Equal(client.ErrDestinationConflict)))

		// Check that the image exists and if not pre-download it
		_, err = freeboxClient.GetFileInfo(ctx, diskImagePath)
		if err == nil {
			return
		}
		if err != nil && err == client.ErrPathNotFound {
			taskID, err := freeboxClient.AddDownloadTask(ctx, types.DownloadRequest{
				DownloadURLs: []string{
					"https://cloud.debian.org/images/cloud/bullseye/daily/latest/debian-11-generic-arm64-daily.qcow2",
				},
				Hash:              "https://cloud.debian.org/images/cloud/bullseye/daily/latest/SHA512SUMS",
				DownloadDirectory: path.Dir(diskImagePath),
				Filename:          path.Base(diskImagePath),
			})
			Expect(err).To(BeNil())
			Eventually(func() types.DownloadTask {
				downloadTask, err := freeboxClient.GetDownloadTask(ctx, taskID)
				Expect(err).To(BeNil())

				return downloadTask
			}, "5m").Should(MatchFields(IgnoreExtras, Fields{
				"Status": BeEquivalentTo(types.DownloadTaskStatusDone),
			}))
		} else {
			Expect(err).To(BeNil())
		}
	})
	Context("full lifecycle for a virtual machine", func() {
		It("should not return an error nor unexpected responses", func(ctx SpecContext) {
			// Registered before the leak check, so LIFO deletes a virtual
			// machine left behind by a failing spec once the leak check and
			// the event listener teardown below are over.
			var virtualMachineID int64
			DeferCleanup(func(cleanupCtx SpecContext) {
				if virtualMachineID == 0 {
					return
				}

				deleteVirtualMachine(cleanupCtx, freeboxClient, virtualMachineID)
			})

			// Registered second so it runs after the event listener teardown below.
			expectNoLeakedGoroutines()

			// create the virtual machine
			virtualMachine, err := freeboxClient.CreateVirtualMachine(ctx, types.VirtualMachinePayload{
				Name:     fmt.Sprintf("free-go.integration.tests.%s", uuid.New().String())[:30],
				DiskPath: types.Base64Path(diskImagePath),
				DiskType: types.QCow2Disk,
				Memory:   512,
				OS:       types.DebianOS,
				VCPUs:    1,
			})
			Expect(err).To(BeNil())
			virtualMachineID = virtualMachine.ID

			// register for state change, and stop listening once the spec is over
			// (the spec context is canceled as soon as the spec returns);
			// like the events spec, a stalled registration fails after a timeout
			// instead of hanging the spec
			type listenResult struct {
				stream chan types.Event
				err    error
			}
			listenCtx, stopListening := context.WithCancel(ctx)
			listenCh := make(chan listenResult, 1)
			var (
				eventStream chan types.Event
				// received tells whether the spec took the registration result;
				// both it and the cleanup run on the Ginkgo goroutine.
				received bool
			)
			// Registered before waiting for the registration, so it also owns a
			// result that arrives after the wait below timed out.
			DeferCleanup(func(cleanupCtx SpecContext) {
				stopListening()
				if !received {
					var late listenResult
					Eventually(listenCh, "10s").WithContext(cleanupCtx).Should(Receive(&late))
					eventStream = late.stream
				}
				if eventStream == nil {
					return
				}
				// Drain the events sent while the listener shuts down without
				// losing any, until the stream is closed.
				Eventually(func(g Gomega) {
					for {
						event, received, closed := pollStream(eventStream)
						if closed {
							return
						}
						if !received {
							g.Expect(closed).To(BeTrue(), "waiting for the event stream to close")

							return
						}
						if event.Error != nil &&
							!errors.Is(event.Error, context.Canceled) &&
							!errors.Is(event.Error, context.DeadlineExceeded) {
							StopTrying("received an unexpected event error").Wrap(event.Error).Now()
						}
					}
				}, "10s").WithContext(cleanupCtx).Should(Succeed())
			})
			go func() {
				defer GinkgoRecover()

				stream, err := freeboxClient.ListenEvents(listenCtx, []types.EventDescription{
					{
						Source: "vm",
						Name:   "state_changed",
					},
				})
				listenCh <- listenResult{stream: stream, err: err}
			}()
			var listened listenResult
			Eventually(listenCh, "10s").Should(Receive(&listened))
			received, eventStream = true, listened.stream
			Expect(listened.err).To(BeNil())

			// start the virtual machine
			Expect(freeboxClient.StartVirtualMachine(ctx, virtualMachine.ID)).To(BeNil())

			// wait for the virtual machine to be running
			var event types.Event
			Eventually(eventStream, "30s").Should(Receive(&event))
			Expect(event.Error).To(BeNil())
			Expect(string(event.Notification.Source)).To(Equal("vm"))
			Expect(string(event.Notification.Event)).To(Equal("state_changed"))
			Expect(event.Notification.Result).To(MatchJSON(`{
				"id": ` + strconv.Itoa(int(virtualMachine.ID)) + `,
				"status": "` + types.RunningStatus + `"
			}`))

			// stop the virtual machine
			Expect(freeboxClient.KillVirtualMachine(ctx, virtualMachine.ID)).To(BeNil())

			// wait for the virtual machine to be stopped
			Eventually(eventStream, "30s").Should(Receive(&event))
			Expect(event.Error).To(BeNil())
			Expect(string(event.Notification.Source)).To(Equal("vm"))
			Expect(string(event.Notification.Event)).To(Equal("state_changed"))
			Expect(event.Notification.Result).To(MatchJSON(`{
				"id": ` + strconv.Itoa(int(virtualMachine.ID)) + `,
				"status": "` + types.StoppedStatus + `"
			}`))

			// delete the virtual machine
			Expect(freeboxClient.DeleteVirtualMachine(ctx, virtualMachine.ID)).To(BeNil())
		})
	})
})
