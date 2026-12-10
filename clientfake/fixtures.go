package clientfake

import (
	"strings"

	"github.com/nikolalohinski/free-go/types"
)

// SeedAPIVersion replaces the APIVersion metadata returned by APIVersion.
func (f *Fake) SeedAPIVersion(version types.APIVersion) {
	f.mu.Lock()
	defer f.mu.Unlock()

	f.apiVersion = version
}

// SeedPermissions replaces the Permissions returned by Login.
func (f *Fake) SeedPermissions(permissions types.Permissions) {
	f.mu.Lock()
	defer f.mu.Unlock()

	f.permissions = permissions
}

// SeedSystemInfo replaces the SystemConfig returned by GetSystemInfo.
func (f *Fake) SeedSystemInfo(info types.SystemConfig) {
	f.mu.Lock()
	defer f.mu.Unlock()

	f.systemInfo = info
}

// SeedLanConfig replaces the LanConfig returned by GetLanConfig.
func (f *Fake) SeedLanConfig(cfg types.LanConfig) {
	f.mu.Lock()
	defer f.mu.Unlock()

	f.lanConfig = cfg
}

// SeedLanInterface registers or replaces a LAN interface and its hosts.
func (f *Fake) SeedLanInterface(name string, hosts ...types.LanInterfaceHost) {
	f.mu.Lock()
	defer f.mu.Unlock()

	hostMap := make(map[string]types.LanInterfaceHost, len(hosts))

	for _, host := range hosts {
		cloned := cloneLanHost(host)
		if cloned.Interface == "" {
			cloned.Interface = name
		}

		hostMap[cloned.ID] = cloned
	}

	f.lanInterfaces[name] = hostMap
}

// SeedDirectory creates a directory and any missing parent directories in the
// in-memory filesystem. It is a no-op if dirPath ends in "." or "..", if an
// ancestor is a regular file, and clears any virtual disk metadata previously
// registered at dirPath so a path is never both a directory and a virtual disk.
func (f *Fake) SeedDirectory(dirPath string) {
	if hasDotBaseSegment(dirPath) {
		return
	}

	modTime := f.nowUnixUint64()

	f.mu.Lock()
	defer f.mu.Unlock()

	key := normalizeFSKey(dirPath)
	if err := f.ensureParentDirsAtLocked(key, modTime); err != nil {
		return
	}

	delete(f.virtualDisks, key)

	if existing, ok := f.fsEntries[key]; ok && existing.isDir {
		existing.modTime = modTime

		return
	}

	f.fsEntries[key] = &fsEntry{
		isDir:      true,
		modTime:    modTime,
		generation: f.nextGenLocked(),
	}
}

// SeedFile creates or overwrites a file (and any missing parent directories) in
// the in-memory filesystem. If filePath currently names a directory, its
// descendants are removed first so no orphaned entries remain. It is a no-op
// for the root path "/", paths ending in "." or "..", or when an ancestor is a
// regular file.
func (f *Fake) SeedFile(filePath string, content []byte, contentType string) {
	if hasDotBaseSegment(filePath) {
		return
	}

	modTime := f.nowUnixUint64()

	f.mu.Lock()
	defer f.mu.Unlock()

	key := normalizeFSKey(filePath)
	_ = f.writeFileAtLocked(key, content, contentType, modTime, true)
}

// SeedVirtualDisk registers a virtual disk entry and ensures a backing file
// exists at diskPath in the in-memory filesystem. It is a no-op if diskPath is
// root, ends in "." or "..", names an existing directory, or has a regular-file
// ancestor.
func (f *Fake) SeedVirtualDisk(diskPath string, info types.VirtualDiskInfo) {
	if hasDotBaseSegment(diskPath) {
		return
	}

	modTime := f.nowUnixUint64()

	f.mu.Lock()
	defer f.mu.Unlock()

	key := normalizeFSKey(diskPath)
	if key == "" {
		return
	}

	if existing, exists := f.fsEntries[key]; exists {
		if existing.isDir {
			return
		}
	} else if err := f.writeFileAtLocked(
		key,
		[]byte("fake-virtual-disk"),
		"application/octet-stream",
		modTime,
		false,
	); err != nil {
		return
	}

	f.virtualDisks[key] = info
}

func cloneHashes(hashes map[types.HashType]string) map[types.HashType]string {
	if len(hashes) == 0 {
		return nil
	}

	out := make(map[types.HashType]string, len(hashes))

	for hashType, digest := range hashes {
		norm := strings.ToLower(strings.TrimSpace(digest))
		if norm != "" {
			out[hashType] = norm
		}
	}

	if len(out) == 0 {
		return nil
	}

	return out
}

// SeedFileHashes attaches precomputed cryptographic digest overrides to an
// existing non-directory file in the in-memory filesystem. Overrides are
// preserved across copies/moves and cleared when the file content is
// overwritten.
func (f *Fake) SeedFileHashes(filePath string, hashes map[types.HashType]string) {
	f.mu.Lock()
	defer f.mu.Unlock()

	key := normalizeFSKey(filePath)
	entry, ok := f.fsEntries[key]

	if !ok || entry.isDir {
		return
	}

	entry.hashes = cloneHashes(hashes)
}

// SeedDownloadURL registers deterministic payload bytes returned when
// AddDownloadTask downloads rawURL.
func (f *Fake) SeedDownloadURL(rawURL string, content []byte) {
	f.mu.Lock()
	defer f.mu.Unlock()

	buf := make([]byte, len(content))
	copy(buf, content)
	f.downloadURLData[rawURL] = buf
	delete(f.downloadURLHashes, rawURL)
}

// SeedDownloadURLWithHashes registers deterministic payload bytes along with
// precomputed digest overrides for AddDownloadTask verification and subsequent
// AddHashFileTask calls on the downloaded file.
func (f *Fake) SeedDownloadURLWithHashes(rawURL string, content []byte, hashes map[types.HashType]string) {
	f.mu.Lock()
	defer f.mu.Unlock()

	buf := make([]byte, len(content))
	copy(buf, content)
	f.downloadURLData[rawURL] = buf

	if cloned := cloneHashes(hashes); len(cloned) > 0 {
		f.downloadURLHashes[rawURL] = cloned
	} else {
		delete(f.downloadURLHashes, rawURL)
	}
}

// SeedDownloadConfiguration replaces the stored DownloadConfiguration. Returns
// an error without modifying stored state if BlockList.Sources contains a
// cyclic graph.
func (f *Fake) SeedDownloadConfiguration(cfg types.DownloadConfiguration) error {
	cloned, err := cloneDownloadConfig(cfg)
	if err != nil {
		return err
	}

	f.mu.Lock()
	defer f.mu.Unlock()

	f.downloadConfig = cloned

	return nil
}

// SeedVirtualMachineInfo replaces the base VirtualMachinesInfo host capacities.
func (f *Fake) SeedVirtualMachineInfo(info types.VirtualMachinesInfo) {
	f.mu.Lock()
	defer f.mu.Unlock()

	f.vmInfo = cloneVMInfo(info)
}

// SeedVirtualMachineDistributions replaces the list of VM distributions
// returned by GetVirtualMachineDistributions.
func (f *Fake) SeedVirtualMachineDistributions(dists []types.VirtualMachineDistribution) {
	f.mu.Lock()
	defer f.mu.Unlock()

	out := make([]types.VirtualMachineDistribution, len(dists))
	copy(out, dists)
	f.vmDistributions = out
}

// SeedVirtualMachine inserts or replaces a virtual machine fixture and advances
// the internal VM ID counter past vm.ID.
func (f *Fake) SeedVirtualMachine(machine types.VirtualMachine) {
	f.mu.Lock()
	defer f.mu.Unlock()

	if machine.ID > f.nextVMID {
		f.nextVMID = machine.ID
	}

	f.vms[machine.ID] = cloneVM(machine)
}

// SeedPortForwardingRule inserts or replaces a port forwarding rule fixture and
// advances the internal rule ID counter past rule.ID.
func (f *Fake) SeedPortForwardingRule(rule types.PortForwardingRule) {
	f.mu.Lock()
	defer f.mu.Unlock()

	if rule.ID > f.nextPortForwardID {
		f.nextPortForwardID = rule.ID
	}

	f.portForwardRules[rule.ID] = clonePortForwardRule(rule)
}

// SeedDHCPStaticLease inserts or replaces a DHCP static lease fixture, keyed by
// uppercase normalized MAC/ID.
func (f *Fake) SeedDHCPStaticLease(lease types.DHCPStaticLeaseInfo) {
	f.mu.Lock()
	defer f.mu.Unlock()

	key := strings.ToUpper(lease.ID)
	if key == "" {
		key = strings.ToUpper(lease.Mac)
	}

	cloned := cloneDHCPLease(lease)
	cloned.ID = key

	if cloned.Mac == "" {
		cloned.Mac = key
	} else {
		cloned.Mac = strings.ToUpper(cloned.Mac)
	}

	f.dhcpLeases[key] = cloned
}

// SeedVPNServerConfig inserts or replaces a VPN server slot configuration.
func (f *Fake) SeedVPNServerConfig(serverID types.VPNServerID, cfg types.VPNServerConfig) {
	f.mu.Lock()
	defer f.mu.Unlock()

	cloned := cloneVPNServerConfig(cfg)
	if cloned.ID == "" {
		cloned.ID = serverID
	}

	f.vpnServers[serverID] = cloned
}

// SeedVPNUser inserts or replaces a VPN user fixture.
func (f *Fake) SeedVPNUser(payload types.VPNUserPayload) {
	f.mu.Lock()
	defer f.mu.Unlock()

	f.vpnUsers[payload.Login] = vpnUserEntry{
		login:         payload.Login,
		password:      payload.Password,
		ipReservation: payload.IPReservation,
	}
}

// SeedSambaConfiguration replaces the stored SambaConfiguration.
func (f *Fake) SeedSambaConfiguration(cfg types.SambaConfiguration) {
	f.mu.Lock()
	defer f.mu.Unlock()

	f.sambaConfig = cfg
}

// SeedAFPConfiguration replaces the stored AFPConfiguration.
func (f *Fake) SeedAFPConfiguration(cfg types.AFPConfiguration) {
	f.mu.Lock()
	defer f.mu.Unlock()

	f.afpConfig = cfg
}

// SeedProfile inserts or replaces a Profile fixture.
func (f *Fake) SeedProfile(profile types.Profile) {
	f.mu.Lock()
	defer f.mu.Unlock()

	f.profiles[profile.ID] = profile
}

// SeedNetworkControl inserts or replaces a NetworkControlInfo fixture.
func (f *Fake) SeedNetworkControl(info types.NetworkControlInfo) {
	f.mu.Lock()
	defer f.mu.Unlock()

	f.networkControls[info.ProfileID] = cloneNetworkControl(info)
}
