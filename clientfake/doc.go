// Package clientfake provides a concurrency-safe, stateful in-memory fake
// implementation of [github.com/nikolalohinski/free-go/client.Client] for
// testing Freebox API callers offline without real hardware.
//
// Construct a fake with [New], optionally passing functional [Option] values
// such as [WithClock], [WithAPIVersion], [WithPermissions], [WithSystemInfo],
// or [WithErrorHook]. Seed additional state through the Seed* fixture methods
// and inject transient or persistent failures with [Fake.SetErrorHook],
// [Fake.SetMethodError], and [Fake.SetMethodErrorOnce].
package clientfake
