package clientfake

import (
	"context"
	"sync"
	"time"

	"github.com/nikolalohinski/free-go/client"
	"github.com/nikolalohinski/free-go/types"
)

const (
	defaultHTTPSPort       = 443
	defaultUptimeSeconds   = 93600
	defaultTempCPUM        = 52
	defaultTempSW          = 45
	defaultTempCPUB        = 50
	defaultFanRPM          = 1400
	defaultTotalMemoryMiB  = 4096
	defaultTotalCPUs       = 4
	defaultMaxDownloadTask = 5
	defaultMaxBTPeers      = 100
	defaultVPNMinPort      = 1
	defaultVPNMaxPort      = 65535
	defaultPPTPPort        = 1723
	defaultOpenVPNPort     = 1194
	defaultOpenVPNBrPort   = 1195
)

// Compile-time interface check against free-go/client.Client.
var _ client.Client = (*Fake)(nil)

// ErrorHook intercepts fake API calls and may return an error to inject
// failures for a given client.Client method name. It covers the 81
// error-returning and iterator methods on client.Client (including ListFiles);
// the 3 fluent configuration setters (WithAppID, WithPrivateToken,
// WithHTTPClient) are not intercepted.
type ErrorHook func(ctx context.Context, method string) error

// Option configures a [Fake] created by [New]. Because its method is
// unexported, options can only be applied by [New] during construction.
type Option interface {
	apply(fake *Fake)
}

type optionFunc func(*Fake)

func (fn optionFunc) apply(fake *Fake) {
	fn(fake)
}

// WithClock overrides the clock used by the fake for generated timestamps.
// Passing nil leaves the default clock (time.Now) unchanged. The clock is
// stored immutably at construction time and evaluated outside the fake's
// internal mutex; callers should still keep the clock callback fast and
// non-reentrant with respect to timestamp-generating operations.
func WithClock(clock func() time.Time) Option {
	return optionFunc(func(fake *Fake) {
		if clock == nil {
			return
		}

		fake.clock = clock
		now := fake.nowUnixUint64()

		for _, key := range []string{"", "Freebox"} {
			if entry, ok := fake.fsEntries[key]; ok {
				entry.modTime = now
			}
		}
	})
}

// WithAPIVersion sets the initial APIVersion metadata returned by APIVersion.
func WithAPIVersion(version types.APIVersion) Option {
	return optionFunc(func(f *Fake) {
		f.apiVersion = version
	})
}

// WithPermissions sets the initial Permissions returned by Login.
func WithPermissions(permissions types.Permissions) Option {
	return optionFunc(func(f *Fake) {
		f.permissions = permissions
	})
}

// WithSystemInfo sets the initial SystemConfig returned by GetSystemInfo.
func WithSystemInfo(info types.SystemConfig) Option {
	return optionFunc(func(f *Fake) {
		f.systemInfo = info
	})
}

// WithErrorHook sets the initial global ErrorHook invoked before every
// error-returning or iterator method on client.Client (81 methods; excludes
// WithAppID, WithPrivateToken, and WithHTTPClient).
func WithErrorHook(hook ErrorHook) Option {
	return optionFunc(func(f *Fake) {
		f.errorHook = hook
	})
}

// WithExpectedCredentials configures expected credentials that [Fake.Login]
// validates when non-empty. Leaving this option unset (or passing empty
// strings) keeps [Fake.Login] accepting any non-empty app ID and private token.
func WithExpectedCredentials(appID string, token types.PrivateToken) Option {
	return optionFunc(func(f *Fake) {
		f.expectedAppID = appID
		f.expectedPrivateToken = token
	})
}

// Fake is a stateful, concurrency-safe in-memory Freebox API client fake.
type Fake struct {
	mu    sync.RWMutex
	clock func() time.Time

	// Auth and client configuration.
	appID                string
	privateToken         types.PrivateToken
	expectedAppID        string
	expectedPrivateToken types.PrivateToken
	httpClient           client.HTTPClient
	loggedIn             bool
	apiVersion           types.APIVersion
	permissions          types.Permissions
	systemInfo           types.SystemConfig

	// Error-injection hooks.
	errorHook        ErrorHook
	methodErrors     map[string]error
	methodErrorsOnce map[string]error

	// Event bus subscribers.
	nextSubID   int64
	subscribers map[int64]*eventSubscriber

	// Monotonic ID counters.
	nextPortForwardID int64
	nextVMID          int64
	nextDiskTaskID    int64
	nextFSTaskID      int64
	nextDownloadID    int64
	nextUploadID      int64
	nextFSGen         uint64

	// Network, LAN, DHCP, and port forwarding state.
	lanConfig        types.LanConfig
	lanInterfaces    map[string]map[string]types.LanInterfaceHost
	dhcpLeases       map[string]types.DHCPStaticLeaseInfo
	portForwardRules map[int64]types.PortForwardingRule

	// Virtual machines and virtual disks state.
	vmInfo           types.VirtualMachinesInfo
	vmDistributions  []types.VirtualMachineDistribution
	vms              map[int64]types.VirtualMachine
	virtualDisks     map[string]types.VirtualDiskInfo
	virtualDiskTasks map[int64]types.VirtualMachineDiskTask

	// Filesystem, hashing, downloads, and uploads state.
	fsEntries         map[string]*fsEntry
	fsTasks           map[int64]types.FileSystemTask
	hashResults       map[int64]string
	downloadConfig    types.DownloadConfiguration
	downloadTasks     map[int64]*downloadEntry
	downloadURLData   map[string][]byte
	downloadURLHashes map[string]map[types.HashType]string
	uploadTasks       map[int64]*uploadEntry

	// VPN state.
	vpnServers map[types.VPNServerID]types.VPNServerConfig
	vpnUsers   map[string]vpnUserEntry

	// Netshare state.
	sambaConfig types.SambaConfiguration
	afpConfig   types.AFPConfiguration

	// Network control and profiles state.
	profiles        map[types.ProfileID]types.Profile
	networkControls map[types.ProfileID]types.NetworkControlInfo
}

// New creates a new stateful in-memory fake Freebox client initialized with
// realistic default Freebox state and applies any provided options.
func New(opts ...Option) *Fake {
	fake := &Fake{
		clock:             time.Now,
		apiVersion:        defaultAPIVersion(),
		permissions:       defaultPermissions(),
		systemInfo:        defaultSystemInfo(),
		methodErrors:      make(map[string]error),
		methodErrorsOnce:  make(map[string]error),
		subscribers:       make(map[int64]*eventSubscriber),
		lanConfig:         defaultLanConfig(),
		lanInterfaces:     map[string]map[string]types.LanInterfaceHost{"pub": {}},
		dhcpLeases:        make(map[string]types.DHCPStaticLeaseInfo),
		portForwardRules:  make(map[int64]types.PortForwardingRule),
		vmInfo:            defaultVMInfo(),
		vmDistributions:   defaultVMDistributions(),
		vms:               make(map[int64]types.VirtualMachine),
		virtualDisks:      make(map[string]types.VirtualDiskInfo),
		virtualDiskTasks:  make(map[int64]types.VirtualMachineDiskTask),
		fsTasks:           make(map[int64]types.FileSystemTask),
		hashResults:       make(map[int64]string),
		downloadConfig:    defaultDownloadConfig(),
		downloadTasks:     make(map[int64]*downloadEntry),
		downloadURLData:   make(map[string][]byte),
		downloadURLHashes: make(map[string]map[types.HashType]string),
		uploadTasks:       make(map[int64]*uploadEntry),
		vpnServers:        defaultVPNServers(),
		vpnUsers:          make(map[string]vpnUserEntry),
		sambaConfig:       defaultSambaConfig(),
		afpConfig:         defaultAFPConfig(),
		profiles:          make(map[types.ProfileID]types.Profile),
		networkControls:   make(map[types.ProfileID]types.NetworkControlInfo),
	}

	now := fake.nowUnixUint64()
	fake.fsEntries = map[string]*fsEntry{
		"": {
			isDir:      true,
			modTime:    now,
			generation: fake.nextGenLocked(),
		},
		"Freebox": {
			isDir:      true,
			modTime:    now,
			generation: fake.nextGenLocked(),
		},
	}

	for _, opt := range opts {
		if opt != nil {
			opt.apply(fake)
		}
	}

	return fake
}

func defaultAPIVersion() types.APIVersion {
	return types.APIVersion{
		UID:            "fake-freebox-uid",
		DeviceName:     "Freebox Server",
		DeviceType:     "FreeboxServer8,1",
		APIVersion:     "10.0",
		APIDomain:      "fake.fbxos.fr",
		APIBaseURL:     "/api/",
		BoxModelName:   "Freebox Server (r1)",
		BoxModel:       "fbxgw8r",
		HTTPSPort:      defaultHTTPSPort,
		HTTPSAvailable: true,
	}
}

func defaultPermissions() types.Permissions {
	return types.Permissions{
		Parental:   true,
		Player:     true,
		Explorer:   true,
		TV:         true,
		Wdo:        true,
		Downloader: true,
		Profile:    true,
		Camera:     true,
		Settings:   true,
		Calls:      true,
		Home:       true,
		PVR:        true,
		VM:         true,
		Contacts:   true,
	}
}

func defaultSystemInfo() types.SystemConfig {
	return types.SystemConfig{
		FirmwareVersion:  "4.8.15",
		Mac:              "AA:BB:CC:DD:EE:FF",
		Serial:           "FAKE-SERIAL-0001",
		Uptime:           "1 jour 2 heures",
		UptimeVal:        defaultUptimeSeconds,
		BoardName:        "fbxgw8r",
		TempCPUM:         defaultTempCPUM,
		TempSW:           defaultTempSW,
		TempCPUB:         defaultTempCPUB,
		FanRPM:           defaultFanRPM,
		BoxAuthenticated: true,
		DiskStatus:       types.DiskStatusActive,
		BoxFlavor:        types.BoxFlavorFull,
		UserMainStorage:  "Freebox",
	}
}

func defaultLanConfig() types.LanConfig {
	return types.LanConfig{
		IP:          "192.168.1.254",
		Name:        "Freebox Server",
		NameDNS:     "freebox-server",
		NameMDNS:    "Freebox-Server",
		NameNetBIOS: "Freebox",
		Mode:        types.LanModeRouter,
	}
}

func defaultVMInfo() types.VirtualMachinesInfo {
	return types.VirtualMachinesInfo{
		SATAPorts:   []string{"sata-0"},
		USBPorts:    []string{"usb-external-type-a"},
		TotalMemory: defaultTotalMemoryMiB,
		TotalCPUs:   defaultTotalCPUs,
	}
}

func defaultVMDistributions() []types.VirtualMachineDistribution {
	return []types.VirtualMachineDistribution{
		{
			Hash: "sha256:0000000000000000000000000000000000000000000000000000000000000001",
			OS:   types.DebianOS,
			URL:  "https://cdimage.debian.org/images/cloud/bookworm/latest/debian-12-generic-arm64.qcow2",
			Name: "Debian 12",
		},
		{
			Hash: "sha256:0000000000000000000000000000000000000000000000000000000000000002",
			OS:   types.UbuntuOS,
			URL:  "https://cloud-images.ubuntu.com/noble/current/noble-server-cloudimg-arm64.img",
			Name: "Ubuntu 24.04",
		},
	}
}

func defaultDownloadConfig() types.DownloadConfiguration {
	return types.DownloadConfiguration{
		MaxDownloadingTasks: defaultMaxDownloadTask,
		DownloadDir:         types.Base64Path("/Freebox/Téléchargements"),
		WatchDir:            types.Base64Path("/Freebox/Téléchargements"),
		Throttling: types.DlThrottlingConfig{
			Mode: types.DlThrottlingModeNormal,
		},
		Bt: types.DlBtConfig{
			MaxPeers:      defaultMaxBTPeers,
			CryptoSupport: types.DlBtCryptoSupportAllowed,
		},
	}
}

func defaultVPNServers() map[types.VPNServerID]types.VPNServerConfig {
	return map[types.VPNServerID]types.VPNServerConfig{
		types.VPNServerIDPPTP: {
			ID:       types.VPNServerIDPPTP,
			Type:     types.VPNServerTypePPTP,
			Enabled:  false,
			Port:     defaultPPTPPort,
			MinPort:  defaultVPNMinPort,
			MaxPort:  defaultVPNMaxPort,
			IPStart:  "192.168.27.64",
			IPEnd:    "192.168.27.94",
			IP6Start: "",
			IP6End:   "",
		},
		types.VPNServerIDOpenVPNRouted: {
			ID:         types.VPNServerIDOpenVPNRouted,
			Type:       types.VPNServerTypeOpenVPN,
			Enabled:    false,
			EnableIPv4: true,
			EnableIPv6: false,
			Port:       defaultOpenVPNPort,
			MinPort:    defaultVPNMinPort,
			MaxPort:    defaultVPNMaxPort,
			ConfOpenVPN: &types.OpenVPNConfig{
				Cipher:          types.OpenVPNCipherAES256,
				DisableFragment: false,
				UseTCP:          false,
			},
			IPStart:  "192.168.27.1",
			IPEnd:    "192.168.27.30",
			IP6Start: "fd00:27::1",
			IP6End:   "fd00:27::ffff",
		},
		types.VPNServerIDOpenVPNBridge: {
			ID:      types.VPNServerIDOpenVPNBridge,
			Type:    types.VPNServerTypeOpenVPN,
			Enabled: false,
			Port:    defaultOpenVPNBrPort,
			MinPort: defaultVPNMinPort,
			MaxPort: defaultVPNMaxPort,
			ConfOpenVPN: &types.OpenVPNConfig{
				Cipher:          types.OpenVPNCipherAES256,
				DisableFragment: false,
				UseTCP:          false,
			},
			IPStart:  "192.168.1.100",
			IPEnd:    "192.168.1.120",
			IP6Start: "",
			IP6End:   "",
		},
	}
}

func defaultSambaConfig() types.SambaConfiguration {
	return types.SambaConfiguration{
		FileShareEnabled:  true,
		PrintShareEnabled: false,
		LogonEnabled:      false,
		LogonUser:         "freebox",
		Workgroup:         "WORKGROUP",
		V2Enabled:         true,
	}
}

func defaultAFPConfig() types.AFPConfiguration {
	return types.AFPConfiguration{
		Enabled:    false,
		GuestAllow: false,
		ServerType: types.NetshareAFPServerTypeMacPro,
		LoginName:  "freebox",
	}
}

func (f *Fake) now() time.Time {
	if f.clock == nil {
		return time.Now()
	}

	return f.clock()
}

func (f *Fake) nowUnix() int64 {
	return f.now().Unix()
}

func unixUint64(ts time.Time) uint64 {
	sec := ts.Unix()
	if sec < 0 {
		return 0
	}

	return uint64(sec)
}

func (f *Fake) nowUnixUint64() uint64 {
	return unixUint64(f.now())
}

func (f *Fake) nextGenLocked() uint64 {
	f.nextFSGen++

	return f.nextFSGen
}

// SetErrorHook registers a global error-injection hook invoked before every
// error-returning or iterator method on client.Client (81 methods; excludes
// WithAppID, WithPrivateToken, and WithHTTPClient). Passing nil removes the hook.
func (f *Fake) SetErrorHook(hook ErrorHook) {
	f.mu.Lock()
	defer f.mu.Unlock()

	f.errorHook = hook
}

// SetMethodError registers a persistent error returned on every call to the
// named client.Client method (any of the 81 error-returning/iterator methods;
// fluent setters WithAppID, WithPrivateToken, and WithHTTPClient are not
// intercepted). Passing a nil error clears the entry.
func (f *Fake) SetMethodError(method string, err error) {
	f.mu.Lock()
	defer f.mu.Unlock()

	if err == nil {
		delete(f.methodErrors, method)

		return
	}

	f.methodErrors[method] = err
}

// SetMethodErrorOnce registers a one-shot error returned on the next call to
// the named client.Client method (any of the 81 error-returning/iterator
// methods) and then automatically cleared. Passing a nil error clears any
// pending one-shot error for that method.
func (f *Fake) SetMethodErrorOnce(method string, err error) {
	f.mu.Lock()
	defer f.mu.Unlock()

	if err == nil {
		delete(f.methodErrorsOnce, method)

		return
	}

	f.methodErrorsOnce[method] = err
}

// ClearErrors removes the global error hook and all persistent and one-shot
// method errors.
func (f *Fake) ClearErrors() {
	f.mu.Lock()
	defer f.mu.Unlock()

	f.errorHook = nil
	f.methodErrors = make(map[string]error)
	f.methodErrorsOnce = make(map[string]error)
}

func (f *Fake) checkError(ctx context.Context, method string) error {
	f.mu.RLock()
	hook := f.errorHook
	f.mu.RUnlock()

	if hook != nil {
		if err := hook(ctx, method); err != nil {
			return err
		}
	}

	f.mu.Lock()
	defer f.mu.Unlock()

	if err, ok := f.methodErrorsOnce[method]; ok {
		delete(f.methodErrorsOnce, method)

		if err != nil {
			return err
		}
	}

	if err, ok := f.methodErrors[method]; ok && err != nil {
		return err
	}

	return nil
}

// WithAppID sets the application ID used by Authorize and Login.
func (f *Fake) WithAppID(appID string) client.Client {
	f.mu.Lock()
	defer f.mu.Unlock()

	f.appID = appID

	return f
}

// WithPrivateToken sets the private token used by Login.
func (f *Fake) WithPrivateToken(token types.PrivateToken) client.Client {
	f.mu.Lock()
	defer f.mu.Unlock()

	f.privateToken = token

	return f
}

// WithHTTPClient stores the configured HTTP client on the fake.
func (f *Fake) WithHTTPClient(httpClient client.HTTPClient) client.Client {
	f.mu.Lock()
	defer f.mu.Unlock()

	f.httpClient = httpClient

	return f
}

// APIVersion returns the seeded or default Freebox API version metadata.
func (f *Fake) APIVersion(ctx context.Context) (types.APIVersion, error) {
	if err := f.checkError(ctx, "APIVersion"); err != nil {
		return types.APIVersion{}, err
	}

	f.mu.RLock()
	defer f.mu.RUnlock()

	return f.apiVersion, nil
}

// Authorize validates that an app ID is configured and returns a private token.
func (f *Fake) Authorize(ctx context.Context, _ types.AuthorizationRequest) (types.PrivateToken, error) {
	if err := f.checkError(ctx, "Authorize"); err != nil {
		return "", err
	}

	f.mu.Lock()
	defer f.mu.Unlock()

	if f.appID == "" {
		return "", client.ErrAppIDIsNotSet
	}

	if f.privateToken == "" {
		f.privateToken = "fake-private-token-" + f.appID
	}

	return f.privateToken, nil
}

// Login validates that both app ID and private token are configured (and match
// any credentials configured with [WithExpectedCredentials]) and returns the
// fake session permissions.
func (f *Fake) Login(ctx context.Context) (types.Permissions, error) {
	if err := f.checkError(ctx, "Login"); err != nil {
		return types.Permissions{}, err
	}

	f.mu.Lock()
	defer f.mu.Unlock()

	if f.appID == "" {
		return types.Permissions{}, client.ErrAppIDIsNotSet
	}

	if f.privateToken == "" {
		return types.Permissions{}, client.ErrPrivateTokenIsNotSet
	}

	if (f.expectedAppID != "" && f.appID != f.expectedAppID) ||
		(f.expectedPrivateToken != "" && f.privateToken != f.expectedPrivateToken) {
		return types.Permissions{}, &client.APIError{
			Code:    "invalid_token",
			Message: "invalid token",
		}
	}

	f.loggedIn = true

	return f.permissions, nil
}

// Logout clears the fake session login flag.
func (f *Fake) Logout(ctx context.Context) error {
	if err := f.checkError(ctx, "Logout"); err != nil {
		return err
	}

	f.mu.Lock()
	defer f.mu.Unlock()

	f.loggedIn = false

	return nil
}

// GetSystemInfo returns the seeded or default Freebox system configuration.
func (f *Fake) GetSystemInfo(ctx context.Context) (types.SystemConfig, error) {
	if err := f.checkError(ctx, "GetSystemInfo"); err != nil {
		return types.SystemConfig{}, err
	}

	f.mu.RLock()
	defer f.mu.RUnlock()

	return f.systemInfo, nil
}
