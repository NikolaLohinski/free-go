// Package clientfake provides a concurrency-safe, stateful in-memory fake
// implementation of [github.com/nikolalohinski/free-go/client.Client] for
// testing Freebox API callers offline without real hardware.
//
// Construct a fake with [New], optionally passing constructor-only [Option]
// values such as [WithClock], [WithAPIVersion], [WithPermissions],
// [WithSystemInfo], [WithErrorHook], or [WithExpectedCredentials]. Seed
// additional state through the Seed* fixture methods and inject transient or
// persistent failures with
// [Fake.SetErrorHook], [Fake.SetMethodError], and [Fake.SetMethodErrorOnce].
// Error hooks intercept the 81 error-returning and iterator methods on
// client.Client (including ListFiles); the 3 fluent setters (WithAppID,
// WithPrivateToken, WithHTTPClient) are not intercepted.
//
// # Supported contract and known divergences
//
// The fake mirrors the real free-go client's error types, sentinels, and state
// transitions wherever practical, with the following deliberate simplifications:
//
//   - Offline auth & transport: Authorize and Login validate appID and
//     privateToken in memory without network I/O or session expiry (optionally
//     checking expected values when [WithExpectedCredentials] is supplied);
//     WithHTTPClient stores the value without performing HTTP requests.
//   - Synchronous task completion: Filesystem, download, and virtual disk
//     tasks finish immediately rather than progressing through queued/running
//     states.
//   - Compound not-found errors: On GetDHCPStaticLease, UpdateDHCPStaticLease,
//     DeleteDHCPStaticLease, and GetVirtualDiskInfo, the fake returns compound
//     errors wrapping both the client.Err* sentinel
//     (ErrDHCPStaticLeaseNotFound / ErrPathNotFound) and the corresponding
//     *client.APIError ("noent" / DiskErrorNotFound), whereas the real client
//     returns bare sentinels on those branches.
//   - Upload resume and oversized writes: FileUploadStartActionForceResume is
//     rejected with a wrapped *types.WebSocketResponseError
//     (ErrorCode "unsupported"), because client.Client.FileUploadStart discards
//     server file_size offsets and only matches tasks with Uploaded == 0.
//     Oversized UploadWriter.Write calls are strictly rejected with
//     io.ErrShortWrite without advancing Uploaded and cancel on Close() without
//     publishing a file, whereas the real client relies on server-side rejection
//     and can publish a truncated upload if a server accepts it.
//   - Event stream cancellation (ListenEvents): Matches the real client's
//     10-slot buffered channel and blocking backpressure (no silent drops).
//     Unlike the real WebSocket reader, canceling ctx closes the channel
//     cleanly without emitting a synthetic WebSocket close/cancel Event.Error
//     so cancellation never blocks or leaks goroutines when a consumer stops
//     reading.
//   - Simulated payloads: AddDownloadTask uses seeded URL bytes (or
//     deterministic fallback bytes) instead of real HTTP/BitTorrent transfers;
//     ExtractFile writes the archive entry bytes without real decompression;
//     virtual disks store metadata and placeholder files; GetVPNUserClientConfig
//     generates a deterministic .ovpn template.
package clientfake
