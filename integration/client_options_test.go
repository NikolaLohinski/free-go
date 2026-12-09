//go:build integration

package integration_test

import (
	"context"
	"errors"
	"math"
	"net/http"
	"net/url"
	"sync"

	"github.com/nikolalohinski/free-go/client"
	"github.com/nikolalohinski/free-go/types"
	"github.com/onsi/ginkgo/v2"
	"github.com/onsi/gomega"
)

// recordingHTTPClient forwards requests to http.DefaultClient and records
// their URLs, proving the client really sends traffic through it.
type recordingHTTPClient struct {
	lock     sync.Mutex
	requests []*url.URL
}

func (r *recordingHTTPClient) Do(request *http.Request) (*http.Response, error) {
	r.lock.Lock()
	r.requests = append(r.requests, request.URL)
	r.lock.Unlock()

	return http.DefaultClient.Do(request)
}

func (r *recordingHTTPClient) recorded() []*url.URL {
	r.lock.Lock()
	defer r.lock.Unlock()

	return append([]*url.URL(nil), r.requests...)
}

type failingHTTPClient struct{ err error }

func (f failingHTTPClient) Do(*http.Request) (*http.Response, error) { return nil, f.err }

const unknownIdentifier int64 = math.MaxInt32

var _ = ginkgo.Describe("client options and error paths", ginkgo.Label("read-only"), func() {
	ginkgo.Context("using a custom HTTP client", func() {
		ginkgo.It("should send every request, including login, through the given HTTP client", func(ctx ginkgo.SpecContext) {
			recorder := new(recordingHTTPClient)

			fbClient, err := client.New(endpoint, version)
			gomega.Expect(err).ToNot(gomega.HaveOccurred())
			fbClient = fbClient.WithHTTPClient(recorder).WithAppID(appID).WithPrivateToken(token)

			_, err = fbClient.APIVersion(ctx)
			gomega.Expect(err).ToNot(gomega.HaveOccurred())
			gomega.Expect(recorder.recorded()).To(gomega.HaveLen(1))

			_, err = fbClient.Login(ctx)
			gomega.Expect(err).ToNot(gomega.HaveOccurred())
			ginkgo.DeferCleanup(func(cleanupCtx ginkgo.SpecContext) {
				gomega.Expect(fbClient.Logout(cleanupCtx)).To(gomega.Succeed())
			})

			_, err = fbClient.GetSystemInfo(ctx)
			gomega.Expect(err).ToNot(gomega.HaveOccurred())

			paths := []string{}
			for _, requestURL := range recorder.recorded() {
				paths = append(paths, requestURL.Path)
			}
			gomega.Expect(paths).To(gomega.ContainElements(
				gomega.HaveSuffix("/login"),
				gomega.HaveSuffix("/login/session"),
				gomega.HaveSuffix("/system/"),
			))
		})

		ginkgo.It("should surface the HTTP client error directly", func(ctx ginkgo.SpecContext) {
			transportErr := errors.New(uniqueTestName("transport-error"))

			fbClient, err := client.New(endpoint, version)
			gomega.Expect(err).ToNot(gomega.HaveOccurred())

			_, err = fbClient.WithHTTPClient(failingHTTPClient{err: transportErr}).APIVersion(ctx)
			gomega.Expect(err).To(gomega.MatchError(transportErr))
		})
	})

	ginkgo.Context("logging in with invalid credentials", func() {
		ginkgo.It("should return ErrAppIDIsNotSet without contacting the Freebox", func(ctx ginkgo.SpecContext) {
			fbClient, err := client.New(endpoint, version)
			gomega.Expect(err).ToNot(gomega.HaveOccurred())

			_, err = fbClient.WithHTTPClient(failingHTTPClient{err: errors.New("unexpected request")}).WithPrivateToken(token).Login(ctx)
			gomega.Expect(err).To(gomega.MatchError(client.ErrAppIDIsNotSet))
		})

		ginkgo.It("should surface the Freebox API error for a wrong private token", func(ctx ginkgo.SpecContext) {
			fbClient, err := client.New(endpoint, version)
			gomega.Expect(err).ToNot(gomega.HaveOccurred())

			_, err = fbClient.WithAppID(appID).WithPrivateToken(uniqueTestName("wrong-token")).Login(ctx)

			var apiErr *client.APIError
			gomega.Expect(errors.As(err, &apiErr)).To(gomega.BeTrue(), "expected a *client.APIError, got %v", err)
			gomega.Expect(apiErr.Code).To(gomega.Equal("invalid_token"))
		})
	})

	ginkgo.Context("looking up resources that do not exist", func() {
		var (
			fbClient    client.Client
			permissions types.Permissions
		)

		ginkgo.BeforeEach(func(ctx ginkgo.SpecContext) {
			fbClient, permissions = newAuthenticatedClient(ctx)
		})

		ginkgo.DescribeTable("should return the typed not-found error",
			func(ctx ginkgo.SpecContext, permission func(types.Permissions) (bool, string), lookup func(context.Context, client.Client) error, expected error) {
				granted, name := permission(permissions)
				requirePermission(granted, name)

				gomega.Expect(lookup(ctx, fbClient)).To(gomega.MatchError(expected))
			},
			ginkgo.Entry("GetPortForwardingRule", settingsPermission, func(ctx context.Context, c client.Client) error {
				_, err := c.GetPortForwardingRule(ctx, unknownIdentifier)
				return err
			}, client.ErrPortForwardingRuleNotFound),
			ginkgo.Entry("GetDHCPStaticLease", settingsPermission, func(ctx context.Context, c client.Client) error {
				_, err := c.GetDHCPStaticLease(ctx, randomLocallyAdministeredMAC())
				return err
			}, client.ErrDHCPStaticLeaseNotFound),
			ginkgo.Entry("GetVPNUser", settingsPermission, func(ctx context.Context, c client.Client) error {
				_, err := c.GetVPNUser(ctx, uniqueTestName("missing"))
				return err
			}, client.ErrVPNUserNotFound),
			ginkgo.Entry("GetNetworkControl", parentalPermission, func(ctx context.Context, c client.Client) error {
				_, err := c.GetNetworkControl(ctx, unknownIdentifier)
				return err
			}, client.ErrNetworkControlNotFound),
			ginkgo.Entry("GetDownloadTask", downloaderPermission, func(ctx context.Context, c client.Client) error {
				_, err := c.GetDownloadTask(ctx, unknownIdentifier)
				return err
			}, client.ErrTaskNotFound),
			ginkgo.Entry("GetUploadTask", explorerPermission, func(ctx context.Context, c client.Client) error {
				_, err := c.GetUploadTask(ctx, unknownIdentifier)
				return err
			}, client.ErrTaskNotFound),
			ginkgo.Entry("GetFileSystemTask", explorerPermission, func(ctx context.Context, c client.Client) error {
				_, err := c.GetFileSystemTask(ctx, unknownIdentifier)
				return err
			}, client.ErrTaskNotFound),
			ginkgo.Entry("GetFileInfo", explorerPermission, func(ctx context.Context, c client.Client) error {
				_, err := c.GetFileInfo(ctx, root+"/"+uniqueTestName("missing"))
				return err
			}, client.ErrPathNotFound),
			ginkgo.Entry("GetVirtualMachine", vmPermission, func(ctx context.Context, c client.Client) error {
				_, err := c.GetVirtualMachine(ctx, unknownIdentifier)
				return err
			}, client.ErrVirtualMachineNotFound),
			ginkgo.Entry("GetVirtualDiskTask", vmPermission, func(ctx context.Context, c client.Client) error {
				_, err := c.GetVirtualDiskTask(ctx, unknownIdentifier)
				return err
			}, client.ErrTaskNotFound),
		)

		ginkgo.It("should return ErrInterfaceHostNotFound for an unknown host of a known interface", func(ctx ginkgo.SpecContext) {
			interfaces, err := fbClient.ListLanInterfaceInfo(ctx)
			gomega.Expect(err).ToNot(gomega.HaveOccurred())
			gomega.Expect(interfaces).ToNot(gomega.BeEmpty())

			_, err = fbClient.GetLanInterfaceHost(ctx, interfaces[0].Name, "ether-"+randomLocallyAdministeredMAC())
			gomega.Expect(err).To(gomega.MatchError(client.ErrInterfaceHostNotFound))
		})

		ginkgo.It("should surface a *client.APIError for an unknown VPN server", func(ctx ginkgo.SpecContext) {
			requirePermission(permissions.Settings, "settings")

			_, err := fbClient.GetVPNServerConfig(ctx, types.VPNServerID(uniqueTestName("vpn-server")))

			var apiErr *client.APIError
			gomega.Expect(errors.As(err, &apiErr)).To(gomega.BeTrue(), "expected a *client.APIError, got %v", err)
			gomega.Expect(apiErr.Code).ToNot(gomega.BeEmpty())
		})
	})
})

func settingsPermission(p types.Permissions) (bool, string)   { return p.Settings, "settings" }
func parentalPermission(p types.Permissions) (bool, string)   { return p.Parental, "parental" }
func downloaderPermission(p types.Permissions) (bool, string) { return p.Downloader, "downloader" }
func explorerPermission(p types.Permissions) (bool, string)   { return p.Explorer, "explorer" }
func vmPermission(p types.Permissions) (bool, string)         { return p.VM, "vm" }
