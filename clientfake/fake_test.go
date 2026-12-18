package clientfake_test

import (
	"context"
	"errors"
	"net/http"
	"sync/atomic"
	"time"

	"github.com/nikolalohinski/free-go/client"
	"github.com/nikolalohinski/free-go/clientfake"
	"github.com/nikolalohinski/free-go/types"
	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
)

var _ client.Client = (*clientfake.Fake)(nil)

type stubHTTPClient struct{}

func (stubHTTPClient) Do(*http.Request) (*http.Response, error) {
	return nil, errors.New("unused")
}

var _ = Describe("Fake core, options, auth, and error hooks", func() {
	It("applies functional options and deterministic clock", func(ctx SpecContext) {
		fixedTime := time.Date(2025, 3, 15, 10, 30, 0, 0, time.UTC)
		customVersion := types.APIVersion{
			UID:        "custom-uid",
			APIVersion: "12.0",
			APIDomain:  "custom.fbxos.fr",
		}
		customPerms := types.Permissions{Explorer: true, VM: false}
		customSys := types.SystemConfig{FirmwareVersion: "5.0.0", Serial: "SER-42"}

		var hookCalled []string
		fake := clientfake.New(
			nil,
			clientfake.WithClock(func() time.Time { return fixedTime }),
			clientfake.WithAPIVersion(customVersion),
			clientfake.WithPermissions(customPerms),
			clientfake.WithSystemInfo(customSys),
			clientfake.WithErrorHook(func(_ context.Context, method string) error {
				hookCalled = append(hookCalled, method)

				return nil
			}),
		)

		version, err := fake.APIVersion(ctx)
		Expect(err).NotTo(HaveOccurred())
		Expect(version).To(Equal(customVersion))

		sysInfo, err := fake.GetSystemInfo(ctx)
		Expect(err).NotTo(HaveOccurred())
		Expect(sysInfo).To(Equal(customSys))

		fake.WithAppID("app-1").WithPrivateToken("tok-1").WithHTTPClient(stubHTTPClient{})
		perms, err := fake.Login(ctx)
		Expect(err).NotTo(HaveOccurred())
		Expect(perms).To(Equal(customPerms))

		rootInfo, err := fake.GetFileInfo(ctx, "/Freebox")
		Expect(err).NotTo(HaveOccurred())
		Expect(rootInfo.Modification).To(Equal(uint64(fixedTime.Unix())))

		Expect(hookCalled).To(Equal([]string{"APIVersion", "GetSystemInfo", "Login", "GetFileInfo"}))
	})

	It("evaluates WithClock outside the state mutex so a re-entrant clock read cannot deadlock", func(ctx SpecContext) {
		fixed := time.Date(2025, 6, 1, 12, 0, 0, 0, time.UTC)

		var reentrantCalls atomic.Int32
		var fake *clientfake.Fake
		fake = clientfake.New(clientfake.WithClock(func() time.Time {
			if fake != nil {
				probeDone := make(chan struct{})
				go func() {
					defer GinkgoRecover()
					defer close(probeDone)

					_, probeErr := fake.APIVersion(ctx)
					Expect(probeErr).NotTo(HaveOccurred())
					reentrantCalls.Add(1)
				}()
				Eventually(probeDone).WithContext(ctx).WithTimeout(time.Second).Should(BeClosed())
			}

			return fixed
		}))

		opDone := make(chan struct{})
		go func() {
			defer GinkgoRecover()
			defer close(opDone)

			dirPath, err := fake.CreateDirectory(ctx, "/Freebox", "clock-check")
			Expect(err).NotTo(HaveOccurred())
			Expect(dirPath).To(Equal("/Freebox/clock-check"))

			fake.SeedFile("/Freebox/clock-check/note.txt", []byte("ok"), "text/plain")
		}()
		Eventually(opDone).WithContext(ctx).WithTimeout(time.Second).Should(BeClosed())

		Expect(reentrantCalls.Load()).To(BeNumerically(">=", 2))

		info, err := fake.GetFileInfo(ctx, "/Freebox/clock-check/note.txt")
		Expect(err).NotTo(HaveOccurred())
		Expect(info.Modification).To(Equal(uint64(fixed.Unix())))
	})

	It("enforces app ID and private token during Authorize, Login, and Logout", func(ctx SpecContext) {
		fake := clientfake.New()

		_, err := fake.Authorize(ctx, types.AuthorizationRequest{})
		Expect(err).To(Equal(client.ErrAppIDIsNotSet))

		_, err = fake.Login(ctx)
		Expect(err).To(Equal(client.ErrAppIDIsNotSet))

		fake.WithAppID("my-app")
		_, err = fake.Login(ctx)
		Expect(err).To(Equal(client.ErrPrivateTokenIsNotSet))

		token, err := fake.Authorize(ctx, types.AuthorizationRequest{Name: "my-app"})
		Expect(err).NotTo(HaveOccurred())
		Expect(token).To(Equal("fake-private-token-my-app"))

		perms, err := fake.Login(ctx)
		Expect(err).NotTo(HaveOccurred())
		Expect(perms.VM).To(BeTrue())
		Expect(perms.Explorer).To(BeTrue())

		Expect(fake.Logout(ctx)).To(Succeed())
	})

	It("validates expected credentials only when WithExpectedCredentials is configured", func(ctx SpecContext) {
		fake := clientfake.New(clientfake.WithExpectedCredentials("expected-app", "expected-token"))

		// Sentinel checks run before credential matching.
		_, err := fake.Login(ctx)
		Expect(err).To(Equal(client.ErrAppIDIsNotSet))

		fake.WithAppID("wrong-app")
		_, err = fake.Login(ctx)
		Expect(err).To(Equal(client.ErrPrivateTokenIsNotSet))

		// Wrong private token surfaces *client.APIError with Code "invalid_token".
		fake.WithAppID("expected-app").WithPrivateToken("wrong-token")
		_, err = fake.Login(ctx)
		Expect(err).To(HaveOccurred())
		var tokenErr *client.APIError
		Expect(errors.As(err, &tokenErr)).To(BeTrue(), "expected *client.APIError for wrong token, got %q", err)
		Expect(tokenErr.Code).To(Equal("invalid_token"))

		// Wrong app ID surfaces *client.APIError with Code "invalid_token".
		fake.WithAppID("wrong-app").WithPrivateToken("expected-token")
		_, err = fake.Login(ctx)
		Expect(err).To(HaveOccurred())
		var appErr *client.APIError
		Expect(errors.As(err, &appErr)).To(BeTrue(), "expected *client.APIError for wrong app ID, got %q", err)
		Expect(appErr.Code).To(Equal("invalid_token"))

		// Exact match succeeds.
		fake.WithAppID("expected-app").WithPrivateToken("expected-token")
		perms, err := fake.Login(ctx)
		Expect(err).NotTo(HaveOccurred())
		Expect(perms.VM).To(BeTrue())

		// Empty WithExpectedCredentials keeps default permissive login behavior.
		permissive := clientfake.New(clientfake.WithExpectedCredentials("", ""))
		permissive.WithAppID("any-app").WithPrivateToken("any-token")
		_, err = permissive.Login(ctx)
		Expect(err).NotTo(HaveOccurred())
	})

	It("supports SeedAPIVersion, SeedPermissions, and SeedSystemInfo", func(ctx SpecContext) {
		fake := clientfake.New()

		fake.SeedAPIVersion(types.APIVersion{UID: "seeded"})
		fake.SeedPermissions(types.Permissions{Settings: true})
		fake.SeedSystemInfo(types.SystemConfig{Serial: "SEEDED"})

		v, err := fake.APIVersion(ctx)
		Expect(err).NotTo(HaveOccurred())
		Expect(v.UID).To(Equal("seeded"))

		fake.WithAppID("a").WithPrivateToken("t")
		p, err := fake.Login(ctx)
		Expect(err).NotTo(HaveOccurred())
		Expect(p).To(Equal(types.Permissions{Settings: true}))

		s, err := fake.GetSystemInfo(ctx)
		Expect(err).NotTo(HaveOccurred())
		Expect(s.Serial).To(Equal("SEEDED"))
	})

	It("applies error hook precedence, one-shot consumption, persistent errors, and ClearErrors", func(ctx SpecContext) {
		fake := clientfake.New()
		hookErr := errors.New("global hook error")
		onceErr := errors.New("one-shot error")
		persistErr := errors.New("persistent error")

		fake.SetErrorHook(func(_ context.Context, method string) error {
			if method == "APIVersion" {
				return hookErr
			}

			return nil
		})
		fake.SetMethodErrorOnce("APIVersion", onceErr)
		fake.SetMethodError("APIVersion", persistErr)

		// Global error hook takes precedence and leaves one-shot unconsumed.
		_, err := fake.APIVersion(ctx)
		Expect(err).To(MatchError(hookErr))

		// Removing global hook lets one-shot fire next.
		fake.SetErrorHook(nil)
		_, err = fake.APIVersion(ctx)
		Expect(err).To(MatchError(onceErr))

		// Subsequent call hits persistent method error.
		_, err = fake.APIVersion(ctx)
		Expect(err).To(MatchError(persistErr))

		// Clearing with nil removes individual entries.
		fake.SetMethodErrorOnce("GetSystemInfo", onceErr)
		fake.SetMethodErrorOnce("GetSystemInfo", nil)
		_, err = fake.GetSystemInfo(ctx)
		Expect(err).NotTo(HaveOccurred())

		fake.SetMethodError("APIVersion", nil)
		_, err = fake.APIVersion(ctx)
		Expect(err).NotTo(HaveOccurred())

		// ClearErrors resets everything at once.
		fake.SetErrorHook(func(context.Context, string) error { return hookErr })
		fake.SetMethodError("GetSystemInfo", persistErr)
		fake.SetMethodErrorOnce("Logout", onceErr)
		fake.ClearErrors()

		_, err = fake.APIVersion(ctx)
		Expect(err).NotTo(HaveOccurred())
		_, err = fake.GetSystemInfo(ctx)
		Expect(err).NotTo(HaveOccurred())
		Expect(fake.Logout(ctx)).To(Succeed())
	})
})
