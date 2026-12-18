//go:build integration

package integration_test

import (
	"fmt"
	"os"
	"testing"

	"github.com/google/uuid"
	"github.com/nikolalohinski/free-go/client"
	"github.com/nikolalohinski/free-go/clientfake"
	"github.com/nikolalohinski/free-go/types"
	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	"github.com/onsi/gomega/gleak"
)

const (
	clientModeEnv    = "FREEBOX_E2E_CLIENT"
	clientModeDevice = "device"
	clientModeFake   = "fake"

	fakeAppID = "fake-e2e-app"
	fakeToken = "fake-e2e-token"
)

var (
	clientMode string
	version    string
	endpoint   string
	token      string
	appID      string
	root       string

	freeboxClient client.Client

	testRunPrefix = "free-go-e2e-" + uuid.New().String()[:8]
)

func init() {
	clientMode = os.Getenv(clientModeEnv)
	switch clientMode {
	case "", clientModeDevice:
		var ok bool
		endpoint, ok = os.LookupEnv("FREEBOX_ENDPOINT")
		if !ok {
			panic("FREEBOX_ENDPOINT environment variable must be set")
		}
		version, ok = os.LookupEnv("FREEBOX_VERSION")
		if !ok {
			panic("FREEBOX_VERSION environment variable must be set")
		}
		appID, ok = os.LookupEnv("FREEBOX_APP_ID")
		if !ok {
			panic("FREEBOX_APP_ID environment variable must be set")
		}
		token, ok = os.LookupEnv("FREEBOX_TOKEN")
		if !ok {
			panic("FREEBOX_TOKEN environment variable must be set")
		}
		root, ok = os.LookupEnv("FREEBOX_ROOT")
		if !ok {
			root = "Freebox"
		}
	case clientModeFake:
		appID = fakeAppID
		token = fakeToken
		root = os.Getenv("FREEBOX_ROOT")
		if root == "" {
			root = "Freebox"
		}
	default:
		panic(fmt.Sprintf("unsupported %q value %q: expected %q or %q", clientModeEnv, clientMode, clientModeDevice, clientModeFake))
	}

	freeboxClient = MustReturn(newClient())
}

var _ = BeforeSuite(func() {
	gleak.IgnoreGinkgoParallelClient()
})

func TestClient(t *testing.T) {
	RegisterFailHandler(Fail)
	RunSpecs(t, "integration")
}

func Must(err error) {
	if err != nil {
		panic(err)
	}
}

func MustReturn[T interface{}](r T, err error) T {
	Must(err)
	return r
}

func newClient() (client.Client, error) {
	if clientMode == clientModeFake {
		return newFakeClient(), nil
	}

	return client.New(endpoint, version)
}

func newFakeClient() *clientfake.Fake {
	fake := clientfake.New(clientfake.WithExpectedCredentials(appID, token))

	if root != "Freebox" {
		fake.SeedDirectory(root)
	}

	fake.SeedLanInterface("pub", types.LanInterfaceHost{
		ID:          "ether-02:00:00:00:00:01",
		PrimaryName: "fake-host",
		Active:      true,
		Reachable:   true,
		L2Ident: types.L2Ident{
			ID:   "02:00:00:00:00:01",
			Type: types.MacAddress,
		},
	})

	fake.SeedProfile(types.Profile{
		ID:   1,
		Name: "Home",
	})

	fake.SeedNetworkControl(types.NetworkControlInfo{
		ProfileID:   1,
		RuleMode:    types.RuleModeAllowed,
		CurrentMode: types.RuleModeAllowed,
	})

	diskPath := root + "/fake-vm.qcow2"
	fake.SeedVirtualDisk(diskPath, types.VirtualDiskInfo{
		Type:        types.QCow2Disk,
		VirtualSize: 1024 * 1024 * 1024,
		ActualSize:  196608,
	})
	fake.SeedVirtualMachine(types.VirtualMachine{
		ID:     1,
		Status: types.StoppedStatus,
		VirtualMachinePayload: types.VirtualMachinePayload{
			Name:     "fake-stopped-vm",
			DiskPath: types.Base64Path(diskPath),
			DiskType: types.QCow2Disk,
			Memory:   512,
			VCPUs:    1,
		},
	})

	return fake
}

func newAuthenticatedClient(ctx SpecContext) (client.Client, types.Permissions) {
	GinkgoHelper()

	fbClient, err := newClient()
	Expect(err).ToNot(HaveOccurred())

	fbClient = fbClient.WithAppID(appID).WithPrivateToken(token)

	permissions, err := fbClient.Login(ctx)
	Expect(err).ToNot(HaveOccurred())

	DeferCleanup(func(cleanupCtx SpecContext) {
		Expect(fbClient.Logout(cleanupCtx)).To(Succeed())
	})

	return fbClient, permissions
}

func requirePermission(granted bool, permission string) {
	GinkgoHelper()

	Expect(granted).To(
		BeTrue(),
		fmt.Sprintf("the token for the %q app does not have the %q permission", appID, permission),
	)
}

func uniqueTestName(suffix string) string {
	if suffix == "" {
		return fmt.Sprintf("%s-%s", testRunPrefix, uuid.New().String()[:8])
	}

	return fmt.Sprintf("%s-%s-%s", testRunPrefix, suffix, uuid.New().String()[:4])
}
