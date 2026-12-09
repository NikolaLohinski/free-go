//go:build integration

package integration_test

import (
	"context"
	"fmt"
	"os"
	"testing"

	"github.com/google/uuid"
	"github.com/nikolalohinski/free-go/client"
	"github.com/nikolalohinski/free-go/types"
	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	"github.com/onsi/gomega/gleak"
)

var (
	version  string
	endpoint string
	token    string
	appID    string
	root     string

	freeboxClient client.Client

	testRunPrefix = "free-go-e2e-" + uuid.New().String()[:8]
)

func init() {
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

	freeboxClient = MustReturn(client.New(endpoint, version))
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

func newAuthenticatedClient(ctx context.Context) (client.Client, types.Permissions) {
	GinkgoHelper()

	fbClient, err := client.New(endpoint, version)
	Expect(err).ToNot(HaveOccurred())

	fbClient = fbClient.WithAppID(appID).WithPrivateToken(token)

	permissions, err := fbClient.Login(ctx)
	Expect(err).ToNot(HaveOccurred())

	DeferCleanup(func(cleanupCtx context.Context) {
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
