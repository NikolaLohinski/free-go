package client

import (
	"context"
	"fmt"
	"io"
	"iter"
	"net/http"
	"net/url"
	"regexp"
	"time"

	"github.com/nikolalohinski/free-go/types"
)

//nolint:interfacebloat
type Client interface {
	// configuration
	WithAppID(string) Client
	WithPrivateToken(types.PrivateToken) Client
	WithHTTPClient(HTTPClient) Client
	// unauthenticated
	APIVersion(context.Context) (types.APIVersion, error)
	// authentication
	Authorize(context.Context, types.AuthorizationRequest) (types.PrivateToken, error)
	Login(context.Context) (types.Permissions, error)
	Logout(context.Context) error
	// port forwarding
	ListPortForwardingRules(context.Context) ([]types.PortForwardingRule, error)
	GetPortForwardingRule(ctx context.Context, identifier int64) (types.PortForwardingRule, error)
	CreatePortForwardingRule(ctx context.Context, payload types.PortForwardingRulePayload) (types.PortForwardingRule, error)
	UpdatePortForwardingRule(ctx context.Context, identifier int64, payload types.PortForwardingRulePayload) (types.PortForwardingRule, error)
	DeletePortForwardingRule(ctx context.Context, identifier int64) error
	// dhcp
	ListDHCPStaticLease(context.Context) ([]types.DHCPStaticLeaseInfo, error)
	GetDHCPStaticLease(ctx context.Context, identifier string) (types.DHCPStaticLeaseInfo, error)
	UpdateDHCPStaticLease(ctx context.Context, identifier string, payload types.DHCPStaticLeasePayload) (types.LanInterfaceHost, error)
	CreateDHCPStaticLease(ctx context.Context, payload types.DHCPStaticLeasePayload) (types.LanInterfaceHost, error)
	DeleteDHCPStaticLease(ctx context.Context, identifier string) error
	// lan
	GetLanConfig(ctx context.Context) (result types.LanConfig, err error)
	UpdateLanConfig(ctx context.Context, payload types.LanConfig) (result types.LanConfig, err error)
	// lan browser
	ListLanInterfaceInfo(context.Context) ([]types.LanInfo, error)
	GetLanInterface(ctx context.Context, name string) (result []types.LanInterfaceHost, err error)
	GetLanInterfaceHost(ctx context.Context, interfaceName, identifier string) (result types.LanInterfaceHost, err error)
	DeleteLanInterfaceHost(ctx context.Context, interfaceName, identifier string) error
	// virtual machines
	GetVirtualMachineInfo(context.Context) (result types.VirtualMachinesInfo, err error)
	GetVirtualMachineDistributions(context.Context) (result []types.VirtualMachineDistribution, err error)
	ListVirtualMachines(context.Context) (result []types.VirtualMachine, err error)
	CreateVirtualMachine(ctx context.Context, payload types.VirtualMachinePayload) (result types.VirtualMachine, err error)
	GetVirtualMachine(ctx context.Context, identifier int64) (result types.VirtualMachine, err error)
	UpdateVirtualMachine(ctx context.Context, identifier int64, payload types.VirtualMachinePayload) (result types.VirtualMachine, err error)
	DeleteVirtualMachine(ctx context.Context, identifier int64) error
	StartVirtualMachine(ctx context.Context, identifier int64) error
	KillVirtualMachine(ctx context.Context, identifier int64) error
	StopVirtualMachine(ctx context.Context, identifier int64) error
	// virtual machines disks
	GetVirtualDiskInfo(ctx context.Context, path string) (result types.VirtualDiskInfo, err error)
	GetVirtualDiskTask(ctx context.Context, identifier int64) (result types.VirtualMachineDiskTask, err error)
	CreateVirtualDisk(ctx context.Context, payload types.VirtualDisksCreatePayload) (result int64, err error)
	ResizeVirtualDisk(ctx context.Context, payload types.VirtualDisksResizePayload) (result int64, err error)
	DeleteVirtualDiskTask(ctx context.Context, identifier int64) error
	// websocket
	// ListenEvents registers for the given events and returns the stream of their notifications.
	// The caller must keep draining the stream until it closes: the stream is buffered, and a
	// consumer that stops draining stops the listener from reading, which keeps the listener and its
	// websocket open and loses the notifications that follow. Cancel ctx, then drain, to release them.
	ListenEvents(ctx context.Context, events []types.EventDescription) (chan types.Event, error)
	// filesystem
	GetFileInfo(ctx context.Context, path string) (types.FileInfo, error)
	RemoveFiles(ctx context.Context, paths []string) (types.FileSystemTask, error)
	UpdateFileSystemTask(ctx context.Context, identifier int64, payload types.FileSytemTaskUpdate) (types.FileSystemTask, error)
	ListFileSystemTasks(ctx context.Context) (task []types.FileSystemTask, err error)
	GetFileSystemTask(ctx context.Context, identifier int64) (types.FileSystemTask, error)
	DeleteFileSystemTask(ctx context.Context, identifier int64) error
	CreateDirectory(ctx context.Context, parent, name string) (path string, err error)
	AddHashFileTask(ctx context.Context, payload types.HashPayload) (task types.FileSystemTask, err error)
	GetHashResult(ctx context.Context, identifier int64) (result string, err error)
	GetFile(ctx context.Context, path string) (result types.File, err error)
	// ListFiles iterates over the files at path. It requests the listing one page at a time, at the
	// Freebox's default page size, and follows the cursor of each page until a page comes back without one.
	// No more pages are requested once the caller breaks out of the loop. The context is checked before
	// every page request; the first error, such as ErrPathNotFound or a canceled context, is yielded once
	// with a zero FileInfo and ends the iteration. A page whose cursor was already requested also ends the
	// iteration with an error, without requesting it again.
	ListFiles(ctx context.Context, path string) iter.Seq2[types.FileInfo, error]
	MoveFiles(ctx context.Context, sources []string, destination string, mode types.FileMoveMode) (result types.FileSystemTask, err error)
	CopyFiles(ctx context.Context, sources []string, destination string, mode types.FileCopyMode) (result types.FileSystemTask, err error)
	ExtractFile(ctx context.Context, payload types.ExtractFilePayload) (task types.FileSystemTask, err error)
	// system
	GetSystemInfo(ctx context.Context) (types.SystemConfig, error)
	// downloads
	ListDownloadTasks(ctx context.Context) ([]types.DownloadTask, error)
	GetDownloadTask(ctx context.Context, identifier int64) (types.DownloadTask, error)
	AddDownloadTask(ctx context.Context, request types.DownloadRequest) (identifier int64, err error)
	DeleteDownloadTask(ctx context.Context, identifier int64) error
	EraseDownloadTask(ctx context.Context, identifier int64) error
	UpdateDownloadTask(ctx context.Context, identifier int64, payload types.DownloadTaskUpdate) error
	GetDownloadConfiguration(ctx context.Context) (types.DownloadConfiguration, error)
	UpdateDownloadConfiguration(ctx context.Context, payload types.DownloadConfiguration) (types.DownloadConfiguration, error)
	// uploads
	FileUploadStart(ctx context.Context, input types.FileUploadStartActionInput) (io.WriteCloser, int64, error)
	GetUploadTask(ctx context.Context, identifier int64) (types.UploadTask, error)
	ListUploadTasks(ctx context.Context) ([]types.UploadTask, error)
	CancelUploadTask(ctx context.Context, identifier int64) error
	DeleteUploadTask(ctx context.Context, identifier int64) error
	CleanUploadTasks(ctx context.Context) error
	// vpn
	GetVPNServerConfig(ctx context.Context, id types.VPNServerID) (types.VPNServerConfig, error)
	UpdateVPNServerConfig(ctx context.Context, id types.VPNServerID, payload types.VPNServerConfig) (types.VPNServerConfig, error)
	ListVPNUsers(ctx context.Context) ([]types.VPNUser, error)
	GetVPNUser(ctx context.Context, login string) (types.VPNUser, error)
	CreateVPNUser(ctx context.Context, payload types.VPNUserPayload) (types.VPNUser, error)
	UpdateVPNUser(ctx context.Context, login string, payload types.VPNUserPayload) (types.VPNUser, error)
	DeleteVPNUser(ctx context.Context, login string) error
	GetVPNUserClientConfig(ctx context.Context, login string) (string, error)
	// netshare
	GetSambaConfiguration(ctx context.Context) (types.SambaConfiguration, error)
	UpdateSambaConfiguration(ctx context.Context, payload types.SambaConfigurationPayload) (types.SambaConfiguration, error)
	GetAFPConfiguration(ctx context.Context) (types.AFPConfiguration, error)
	UpdateAFPConfiguration(ctx context.Context, payload types.AFPConfigurationPayload) (types.AFPConfiguration, error)
	// network control
	ListNetworkControl(ctx context.Context) ([]types.NetworkControlInfo, error)
	GetNetworkControl(ctx context.Context, identifier int64) (types.NetworkControlInfo, error)
	UpdateNetworkControl(ctx context.Context, payload types.NetworkControlPayload) (types.NetworkControlInfo, error)
	// profile
	ListProfiles(context.Context) ([]types.Profile, error)
}

type HTTPClient interface {
	Do(*http.Request) (*http.Response, error)
}

var matchHTTPSRegex = regexp.MustCompile("^https?://.*")

func New(endpoint, version string) (Client, error) {
	if !matchHTTPSRegex.MatchString(endpoint) {
		endpoint = fmt.Sprintf("http://%s", endpoint)
	}

	base, err := url.Parse(fmt.Sprintf("%s/api/%s", endpoint, version))
	if err != nil {
		return nil, fmt.Errorf("can not build base url from endpoint \"%s\" and version \"%s\"", endpoint, version)
	}

	return &client{
		httpClient: http.DefaultClient,
		base:       base,
	}, nil
}

type client struct {
	httpClient   HTTPClient
	privateToken *string
	appID        *string

	session *session
	base    *url.URL
}

type session struct {
	token   string
	expires time.Time
}

func (c *client) WithAppID(appID string) Client {
	c.appID = &appID

	return c
}

func (c *client) WithPrivateToken(privateToken types.PrivateToken) Client {
	c.privateToken = &privateToken

	return c
}

func (c *client) WithHTTPClient(httpClient HTTPClient) Client {
	c.httpClient = httpClient

	return c
}
