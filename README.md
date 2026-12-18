<div align="center">
<img src="./free-go.svg" width="250"/>

<i><a href="https://en.wikipedia.org/wiki/Freebox" target="_blank">Freebox</a> client in Golang</i>
</div>


## Usage

First get the library locally:

```shell
go get github.com/nikolalohinski/free-go
```

And use it as follows:

```go
package main

import (
    "fmt"
    "context"

    "github.com/nikolalohinski/free-go/client"
)

func main() {
    var (
        endpoint     = "mafreebox.freebox.fr"
        version      = "latest" // Or pin a specific version such as v10.
        appID        = "..."    // See https://dev.freebox.fr/sdk/os/login/ and/or
        privateToken = "..."    // head to the next section of the documentation
    )

    ctx := context.Background()

    freebox, err := client.New(endpoint, version).
        WithAppID(appID).
        WithPrivateToken(privateToken)
    if err != nil {
        panic(err)
    }

    permissions, err := freebox.Login(ctx)
    if err != nil {
        panic(err)
    }

    fmt.Println(permissions)

    vms, err := freebox.ListVirtualMachines(ctx)
    if err != nil {
        panic(err)
    }

    fmt.Println(vms)
}
```

For details on how to use this client, please refer to the `Client` interface in [`client/client.go`](./client/client.go).

### Listing files

`ListFiles(ctx, path)` returns an `iter.Seq2[types.FileInfo, error]` and walks the listing page by page:

```go
for file, err := range freebox.ListFiles(ctx, "/Disque/Downloads") {
    if err != nil {
        panic(err)
    }

    fmt.Println(file.Name)
}
```

Since API v15 the `fs/ls/{path}` result is a paginated object, `{"entries": [...], "cursor": "..."}`, where the cursor is an opaque continuation value. The iterator requests the pages at the Freebox default page size, passing each cursor back, until a page comes back without one: an absent, empty or JSON `null` cursor all mean the listing is complete. There is no `limit` or filter parameter. Breaking out of the loop stops the requests, and the first error, such as `ErrPathNotFound`, is yielded once before the iteration ends.

The bare array `fs/ls/{path}` returns on API v10, such as `[{"name": "file.txt", ...}]`, is not supported: the iterator expects the v15+ object.

### Listening for events

`ListenEvents` returns a buffered stream of notifications. Keep draining it until it closes: a consumer that stops draining stops the listener from reading its websocket, which keeps the listener and its socket open and loses the notifications that follow. Cancel the context, then drain the stream to its end, to release both.

### Testing with the in-memory fake

To test code that depends on `client.Client` offline without real Freebox hardware, import `github.com/nikolalohinski/free-go/clientfake`:

```go
fake := clientfake.New()
fake.SeedFile("/Freebox/notes.txt", []byte("hello"), "text/plain")
fake.SeedProfile(types.Profile{ID: 1, Name: "Home"})
fake.SetMethodErrorOnce("GetSystemInfo", errors.New("temporary failure"))
```

`*clientfake.Fake` implements every method of `client.Client`, is safe for concurrent use, and supports constructor options (`WithClock`, `WithAPIVersion`, `WithPermissions`, `WithSystemInfo`, `WithErrorHook`), `Seed*` fixture helpers, and error-injection hooks (covering the 81 error-returning/iterator methods; fluent setters are not intercepted). See the `clientfake` package doc for the supported contract and known divergences (synchronous task completion, offline auth/payloads, unsupported upload resume, and clean event channel close on cancellation).

## Generating credentials

At the time of this writing, generating credentials can only be done via the Freebox API. Please see [the documentation of this `terraform` provider](https://nikolalohinski.github.io/terraform-provider-freebox/provider.html#generating-credentials) which leverages `free-go` to provide a simple CLI to interact with the API and generate tokens.

## Supported and planned endpoints

- [x] [Authentication](https://dev.freebox.fr/sdk/os/login/) : `/login/*`
  - [x] Request authorization
  - [x] Track authorization progress (as part of the `Request authorization` process)
  - [x] Getting the challenge value
  - [x] Opening a session
  - [x] Closing the current session
- [x] [Discovery](https://dev.freebox.fr/sdk/os/#freebox-discovery)
  - [x] HTTP (`GET /api_version`)
  - [x] mDNS (`_fbx-api._tcp.local`)
  - [x] UPnP/SSDP (`urn:schemas-freebox-fr:device:Freebox:1`)
- [ ] [Connection](https://dev.freebox.fr/sdk/os/connection/) : `/connection/*`
  - [ ] Get the current Connection status
  - [ ] Get the current Connection configuration
  - [ ] Update the Connection configuration
  - [ ] Get the current IPv6 Connection configuration
  - [ ] Update the IPv6 Connection configuration
  - [ ] Get the status of a DynDNS service
  - [ ] Set the config of a DynDNS service
- [ ] [Lan](https://dev.freebox.fr/sdk/os/lan/#lan) : `/lan/*`
  - [x] Getting the list of browsable LAN interfaces
  - [x] Getting the list of hosts on a given interface
  - [x] Getting a host information
  - [ ] Updating a host information
  - [ ] Wake on LAN
  - [x] Get the current Lan configuration
  - [x] Update the current Lan configuration
- [ ] [DHCP](https://dev.freebox.fr/sdk/os/dhcp/#dhcp) : `/dhcp/*`
  - [ ] Get the current DHCP configuration
  - [ ] Update the current DHCP configuration
  - [x] List the DHCP static leases
  - [x] Get a given DHCP static lease
  - [x] Update DHCP static lease
  - [x] Delete a DHCP static lease
  - [x] Add a DHCP static lease
  - [ ] Get the list of DHCP dynamic leases
- [x] [Port forwarding](https://dev.freebox.fr/sdk/os/nat/#port-forwarding): `/fw/redir/*`
  - [x] Getting the list of port forwarding
  - [x] Getting a specific port forwarding
  - [x] Updating a port forwarding
  - [x] Add a port forwarding
  - [x] Delete a port forwarding
- [ ] [Incoming port configuration](https://dev.freebox.fr/sdk/os/nat/#incoming-port-configuration) : `/fw/incoming/*`
  - [ ] Getting the list of incoming ports
  - [ ] Getting a specific incoming port
  - [ ] Updating an incoming port
- [ ] [Virtual machines](http://mafreebox.freebox.fr/#Fbx.os.app.help.app) (UNSTABLE) : `/vm/*`
  - [x] Get VM System Info
  - [x] Get Installable VM distributions
  - [x] Get the list of all VMs
  - [x] Get a VM
  - [x] Add a VM
  - [x] Delete a VM
  - [x] Update a VM
  - [x] Start a VM
  - [x] Send a powerbutton signal to a VM
  - [x] Stop a VM
  - [ ] Reset a VM
  - [ ] VM virtual console
  - [ ] VM virtual screen
  - [x] Get information on a virtual disk
  - [x] Create a virtual disk
  - [x] Resize a virtual disk
  - [x] Get a virtual disk task
  - [x] Delete a virtual disk task
- [x] [Websocket API](https://dev.freebox.fr/sdk/os/) : `/ws/*`
  - [x] WebSocket event API
  - [x] WebSocket file Upload API
- [ ] [Download API](https://dev.freebox.fr/sdk/os/download/) : `/downloads/*`
  - [x] Get a download task
  - [x] List download tasks
  - [x] Delete a download task
  - [x] Update a download task
  - [ ] Get a download log
  - [x] Add a new download task
 - [ ] [Download Configuration API](https://dev.freebox.fr/sdk/os/download_config/) : `/downloads/config/`
   - [x] Get the download configuration
   - [x] Update the download configuration
   - [ ] Update the current throttling mode
- [x] [Upload API](https://dev.freebox.fr/sdk/os/upload/) : `/upload/*`
  - [x] Get an upload task
  - [x] List upload tasks
  - [x] Delete an upload task
  - [x] Cancel an upload task
  - [x] Cleanup upload tasks
  - [x] Start a new upload
- [ ] [Filesystem API](https://dev.freebox.fr/sdk/os/fs/) : `/fs/*`
  - [x] Get file information
  - [x] Download a file
  - [x] Remove files
  - [x] List files
  - [x] Move files
  - [x] Copy files
  - [ ] Concatenate files
  - [ ] Create an archive
  - [x] Extract a file
  - [ ] Repair a file
  - [x] Hash a file
  - [x] Get a hash value
  - [x] Create a directory
  - [ ] Rename a file/folder
  - [x] List every task
  - [x] Get a task
  - [x] Delete a task
  - [x] Update a task
- [ ] [File Sharing Link](https://dev.freebox.fr/sdk/os/share/) : `/share_link/*`
  - [ ] List File Sharing links
  - [ ] Create a File Sharing link
  - [ ] Retrieve a File Sharing link
  - [ ] Delete a File Sharing link
- [ ] [Wi-Fi](https://dev.freebox.fr/sdk/os/wifi/) : `/wifi/*`
  - [ ] Get the current Wi-Fi global configuration
  - [ ] Update the Wi-Fi global configuration
  - [ ] List the Wi-Fi Access Points
  - [ ] Get a specific Access Point
  - [ ] Update an Access Point configuration
  - [ ] Get the Wi-Fi allowed combinations for the given Access Point
  - [ ] List the Wi-Fi Stations (connected devices)
  - [ ] List the Basic Service Sets
  - [ ] Get a specific Basic Service Set
  - [ ] Update a Basic Service Set
  - [ ] List the neighbors for the given Access Point
  - [ ] List the Wi-Fi channels usages for the given Access Point
  - [ ] Refresh the radar informations
  - [ ] Get the Wi-Fi Planning configuration
  - [ ] Update the Wi-Fi Planning configuration
  - [ ] List the MAC Filter entries
  - [ ] Get a specific MAC Filter entry
  - [ ] Update a MAC Filter entry
  - [ ] Delete a MAC Filter entry
  - [ ] Create a MAC Filter entry
  - [ ] Reset the Wi-Fi configuration
- [ ] [System](https://dev.freebox.fr/sdk/os/system/) : `/system/*`
  - [x] Get the current system info [UNSTABLE]
  - [ ] Reboot the Freebox
- [ ] [AirMedia](https://dev.freebox.fr/sdk/os/airmedia/) : `/airmedia/*`
  - [ ] Get the AirMedia configuration
  - [ ] Update the AirMedia configuration
  - [ ] Get the list of AirMedia receivers
  - [ ] Sending a new request to an AirMedia receiver
- [ ] [Call](https://dev.freebox.fr/sdk/os/call/) : `/call/*`
  - [ ] List the calls
  - [ ] Delete all calls
  - [ ] Mark all calls as read
  - [ ] Get a call
  - [ ] Delete a call
  - [ ] Update a call entry
- [ ] [Contact](https://dev.freebox.fr/sdk/os/contacts/) : `/contact/*`
  - [ ] List the contacts
  - [ ] Get a contact
  - [ ] Create a contact
  - [ ] Delete a contact
  - [ ] Update a contact
  - [ ] List the contact numbers
  - [ ] Get a contact number
  - [ ] Create a contact number
  - [ ] Delete a contact number
  - [ ] Update a contact number
- [ ] [FreePlugs](https://dev.freebox.fr/sdk/os/freeplug/) : `/freeplug/*`
  - [ ] List the Freeplugs networks and its members
  - [ ] Get a specific Freeplug
  - [ ] Reset a Freeplug
- [ ] [Parental](https://dev.freebox.fr/sdk/os/parental/) : `/parental/*`
  - [ ] Get parental filter configuration
  - [ ] Update parental filter configuration
  - [ ] List the parental filter rules
  - [ ] Get a parental filter rule
  - [ ] Delete a parental filter rule
  - [ ] Update a parental filter rule
  - [ ] Create a parental filter rule
  - [ ] Get the planning for a parental filter rule
  - [ ] Update the planning for a parental filter rule
- [ ] [LCD](https://dev.freebox.fr/sdk/os/lcd/) : `/lcd/*`
  - [ ] Get the current LCD configuration
  - [ ] Update the LCD configuration
- [ ] [Switch](https://dev.freebox.fr/sdk/os/switch/) : `/switch/*`
  - [ ] Get the switch status and the list of ports
  - [ ] Get a specific port configuration
  - [ ] Update a port configuration
- [ ] [Universal Plug and Play Audio Video](https://dev.freebox.fr/sdk/os/upnpav/) : `/upnpav/*`
  - [ ] Get the UPnP AV configuration
  - [ ] Update UPnP AV configuration
- [x] [Network Share](https://dev.freebox.fr/sdk/os/network_share/) : `/netshare/*`
  - [x] Get the Samba configuration
  - [x] Update the Samba configuration
  - [x] Get the AFP configuration
  - [x] Update the AFP configuration
- [x] [VPN](https://dev.freebox.fr/sdk/os/vpn/) : `/vpn/*`
  - [x] Get the VPN configuration
  - [x] Update the VPN configuration
  - [x] Get the list of VPN clients
  - [x] Get a specific VPN client
  - [x] Update a VPN client
  - [x] Delete a VPN client
  - [x] Create a VPN client
- [ ] [Home](http://mafreebox.freebox.fr/#Fbx.os.app.help.app) (UNSTABLE) : `/home/*`
  - [ ] List all home nodes
  - [ ] Get a home node
  - [ ] Update a home node
  - [ ] Delete a home node
  - [ ] List home adapters
  - [ ] Get a home adapter
  - [ ] Delete a home adapter
  - [ ] Get an endpoint value
  - [ ] Set an endpoint value
  - [ ] Bulk-get endpoint values
  - [ ] List home links
  - [ ] Get a home link
  - [ ] Delete a home link
  - [ ] List available rules for a node
  - [ ] Get a rule template configuration
  - [ ] Get an existing rule configuration
  - [ ] Create a rule from a template
  - [ ] Update a rule
  - [ ] Get the security module (alarm)
  - [ ] List SMS numbers
  - [ ] Create an SMS number
  - [ ] Update an SMS number
  - [ ] Send validation SMS
  - [ ] Validate an SMS number
  - [ ] List home tilesets
  - [ ] Get a home tile
  - [ ] Get pairing state
  - [ ] Start/advance/stop pairing
- [ ] [Camera](http://mafreebox.freebox.fr/#Fbx.os.app.help.app) (UNSTABLE) : `/camera/*`
  - [ ] Get camera info and stream URLs
  - [ ] Get a camera snapshot
  - [ ] Get a camera stream (M3U8)

## Development

### Requirements

* Install `go` (`>= v1.20`) following the [official instructions](https://go.dev/doc/install) ;
* Install `mage` using the [online documentation](https://magefile.org/²) ;
* Run the following to fetch all the required tools:
  ```shell
  mage install
  ```
* Verify the previous steps by running:
  ```shell
  mage
  ```

### Tests

To run the unit tests:

```shell
mage go:test
```

To generate and open a coverage report:

```shell
mage go:cover
```

#### Integration test modes

The integration suite supports two client modes controlled by `FREEBOX_E2E_CLIENT`:

* **Real-device mode** (default, when `FREEBOX_E2E_CLIENT` is unset or `device`): runs against a live Freebox using the `FREEBOX_*` credentials and label filters (`read-only`, `mutating`) described below.
* **Offline `clientfake` mode** (`FREEBOX_E2E_CLIENT=fake`): runs the read-only specs in memory against `clientfake` with no Freebox credentials or network access:

  ```shell
  FREEBOX_E2E_CLIENT=fake go test -tags=integration ./integration \
    -ginkgo.v -ginkgo.fail-on-empty -ginkgo.fail-on-pending \
    -ginkgo.label-filter='read-only && !http-transport'
  ```

  Two `read-only` specs in `integration/client_options_test.go` carry the additional `http-transport` label and stay real-device-only because `clientfake` is an in-memory `client.Client` with no HTTP transport:
  * `"should send every request, including login, through the given HTTP client"`
  * `"should surface the HTTP client error directly"`

  In CI, `.github/workflows/build.yml` runs the remaining 28 read-only specs offline with all `FREEBOX_*` and `FREEBOX_E2E_*` variables unset and fails if any spec fails, is pending, or is skipped.

To run the integration tests against a real Freebox, you will first need the following environment variables defined:
* `FREEBOX_ENDPOINT`: IP Address or DNS name to reach out to your Freebox. Usually `mafreebox.freebox.fr` works ;
* `FREEBOX_VERSION`: API version of the freebox you want to run against. For example `v10` ;
* `FREEBOX_APP_ID`: The ID of the application you created to authenticate to the Freebox (see [the login documentation](https://dev.freebox.fr/sdk/os/login/)) ;
* `FREEBOX_TOKEN`: The private token to authenticate to the Freebox (see [the login documentation](https://dev.freebox.fr/sdk/os/login/)) ;
* `FREEBOX_ROOT` *(optional)*: Root disk name used for filesystem and VM disk tests (defaults to `Freebox`) ;

**Warning:** this suite mutates the Freebox it runs against. Run it against a Freebox you can afford to disturb, and do not treat `mage go:integration` as a safe default: it runs every spec, including the writing ones.

The older port forwarding, file management and virtual machine specs are unlabeled and always create resources. They remove most of what they create, but not all of it: the virtual machine fixture downloads a `Logiciels` disk image and can leave both the image and its download task behind once the specs are over.

Then, you should be able to run:

```shell
mage go:integration
```

New specs that write to the Freebox carry the `mutating` label plus one of:
* `own-resources`: create and remove their own `free-go-e2e-` resources ;
* `global-config`: serial round-trips of Freebox-wide settings that restore the original values.

Specs that only read carry the `read-only` label. A run is meant to select positively what it may do, for example:
* `ginkgo -tags=integration --label-filter='read-only' ./integration` runs the read-only baseline, currently 30 of the 59 specs ;
* `ginkgo -tags=integration --label-filter='mutating && own-resources' ./integration` runs the labeled specs that only touch resources they create; the few that need a value only the operator can give, listed below, skip unless it is set.

Leaving `FREEBOX_E2E_ALLOW_WRITES` unset is not enough on its own: that variable only skips the labeled writes, while the unlabeled legacy specs still run. Those carry no label, so no positive filter selects them, and an unfiltered run always picks them up.

The `integration` workflow applies the same split: its `workflow_dispatch` input `suite` defaults to `read-only`, which runs `-ginkgo.label-filter=read-only`, and an event that does not set the input (a `push` to `main`, for instance) resolves to the same selection; `full-including-writes` runs `mage go:integration` instead, unlabeled legacy writers included.

Every labeled write spec skips unless `FREEBOX_E2E_ALLOW_WRITES=true` is set, and a few of them need a value only the operator can give:
* `FREEBOX_E2E_ALLOW_WRITES=true`: required by every `mutating` spec, `own-resources` and `global-config` alike, which skip otherwise ;
* `FREEBOX_E2E_DHCP_LEASE_IP`: required by the static lease spec. The client cannot read the DHCP pool or dynamic leases, so by setting it you assert the address is inside the DHCP pool and unused; the spec only checks it against the Freebox address, static leases and LAN browser hosts ;
* `FREEBOX_E2E_NETSHARE_NO_SAVED_PASSWORD=true`: no Samba or AFP password is saved, required by the Samba and AFP round-trips ;
* `FREEBOX_E2E_DOWNLOAD_NO_SAVED_NNTP_PASSWORD=true`: no NNTP (news) password is saved, required by the download configuration round-trip ;
* `FREEBOX_E2E_ISOLATED_DEVICE=true`: the Freebox is dedicated to these tests, required by the VPN user update spec alone, which reserves an address of the live VPN client pool.

Known gaps in the cleanup of a real device:
* the suite removes the upload task of each upload it starts, and only that one: it does not remove upload tasks device-wide, which would also remove tasks it did not create ;
* the virtual machine fixture downloads a `Logiciels` disk image and can leave both the image and its download task behind after the specs are over.

## About

This project aims to provide the base Go components to create a `terraform` provider for the Freebox Delta to be able to leverage its VMs scheduling capabilities via infrastructure as code. It also aims to reach feature parity with [`juju2013/go-freebox`](https://github.com/juju2013/go-freebox), [`moul/go-freebox`](https://github.com/moul/go-freebox) and eventually [`hacf-fr/freebox-api`](https://github.com/hacf-fr/freebox-api) but with actual unit tests, maximal code coverage and integration testing.

Contributions are welcomed !
