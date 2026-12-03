# AGENTS.md — working with the Freebox API in this repo

`free-go` is a Go client for the Freebox OS HTTP/WebSocket API. If you're an
AI coding agent (or a human) adding or verifying API coverage here, read
this first.

## The public docs at dev.freebox.fr are outdated — don't rely on them alone

https://dev.freebox.fr is the obvious, official-looking place to look up the
Freebox API, and most of this repo's own README links point there. But it
lags behind what's actually shipped on real firmware: fields and endpoints
that exist and work on current Freebox OS can be entirely missing from it.

Concrete example: the VPN Server API page documents the OpenVPN-specific
settings but says nothing about WireGuard (`conf_wireguard`, `VPNUserType`),
even though that whole page is marked `[UNSTABLE]` — yet WireGuard VPN
servers/users are a real, queryable feature on current firmware (see #59).
Absence from the public docs is not evidence a feature doesn't exist.

**The authoritative, up-to-date reference is the Freebox itself.** Every
Freebox serves its own current API documentation locally — reachable from
your LAN, or through the Freebox OS web UI — which stays in sync with
whatever that box's firmware actually implements, unlike the public site.

When a field name, type, or endpoint shape doesn't match (or isn't in) the
public docs:

1. Query a real Freebox directly (e.g. via `curl` against its local API, or
   by inspecting requests/responses through the Freebox OS web UI) instead
   of assuming the public docs are complete.
2. Note which Freebox OS/firmware version you confirmed it against — `GET
   /api_version` on the box returns this.
3. Leave a short provenance comment in the code next to the new
   struct/field, in the same spirit as the existing one above
   `GetVPNUserClientConfig` in `client/vpn.go`: how it was confirmed, and
   against what version — e.g. "observed via direct query against a live
   Freebox running OS `<version>`", not "reverse engineered".
4. Where practical, add a test fixture built from a real captured
   request/response shape, not just a type definition with no coverage.

## Build and test commands

- `go build ./...` and `go vet ./...` are safe and fast.
- `go test ./client/... ./types/...` is safe and fast — these packages use
  a mocked HTTP server (`ghttp`), not a live Freebox.
- Do NOT run `go test ./integration/...` (or a bare `go test ./...`, which
  includes it) without a live, credentialed Freebox.
  `integration/suite_test.go` requires `FREEBOX_TOKEN` (plus
  `FREEBOX_ENDPOINT`/`FREEBOX_VERSION`/`FREEBOX_APP_ID`) and does real
  network calls against it — it panics immediately if `FREEBOX_TOKEN` is
  unset, but will attempt real requests (and can hang/time out) if a stale
  or unrelated value is set in the environment.

## Supported API version isn't stated anywhere visible

Today the only version signals in this repo are the `latest` default in the
README's usage example (with a comment suggesting pinning e.g. `v10`) and a
`FREEBOX_VERSION` CI secret used for integration tests — neither is a
visible, explicit statement of what API version range this client actually
targets or has been verified against. Real current Freebox firmware reports
API versions well past `v10`. If you're touching version-sensitive
behavior, state the Freebox OS/API version you verified against in your
PR, and consider whether the supported version range belongs somewhere more
visible than an unstated CI secret.
