package clientfake

import (
	"context"
	"fmt"
	"sort"
	"strings"

	"github.com/nikolalohinski/free-go/client"
	"github.com/nikolalohinski/free-go/types"
)

func dhcpStaticLeaseNotFoundErr() error {
	return fmt.Errorf("%w: %w", client.ErrDHCPStaticLeaseNotFound, &client.APIError{
		Code:    "noent",
		Message: "dhcp static lease not found",
	})
}

func cloneLanHost(host types.LanInterfaceHost) types.LanInterfaceHost {
	out := host
	if host.Names != nil {
		out.Names = make([]types.HostName, len(host.Names))
		copy(out.Names, host.Names)
	}

	if host.L3Connectivities != nil {
		out.L3Connectivities = make([]types.LanHostL3Connectivity, len(host.L3Connectivities))
		copy(out.L3Connectivities, host.L3Connectivities)
	}

	if host.NetworkControl != nil {
		netControl := *host.NetworkControl
		out.NetworkControl = &netControl
	}

	if host.AccessPoint != nil {
		accessPoint := *host.AccessPoint

		if host.AccessPoint.WifiInformation != nil {
			wifi := *host.AccessPoint.WifiInformation
			accessPoint.WifiInformation = &wifi
		}

		if host.AccessPoint.EthernetInformation != nil {
			eth := *host.AccessPoint.EthernetInformation
			accessPoint.EthernetInformation = &eth
		}

		out.AccessPoint = &accessPoint
	}

	return out
}

func clonePortForwardRule(rule types.PortForwardingRule) types.PortForwardingRule {
	out := rule

	if rule.Enabled != nil {
		val := *rule.Enabled
		out.Enabled = &val
	}

	if rule.Host != nil {
		host := cloneLanHost(*rule.Host)
		out.Host = &host
	}

	return out
}

func cloneDHCPLease(lease types.DHCPStaticLeaseInfo) types.DHCPStaticLeaseInfo {
	out := lease
	out.Host = cloneLanHost(lease.Host)

	return out
}

func (f *Fake) sortedLanInterfaceNamesLocked() []string {
	ifaceNames := make([]string, 0, len(f.lanInterfaces))
	for name := range f.lanInterfaces {
		ifaceNames = append(ifaceNames, name)
	}

	sort.Strings(ifaceNames)

	return ifaceNames
}

func sortedHostIDs(hosts map[string]types.LanInterfaceHost) []string {
	hostIDs := make([]string, 0, len(hosts))
	for id := range hosts {
		hostIDs = append(hostIDs, id)
	}

	sort.Strings(hostIDs)

	return hostIDs
}

func (f *Fake) findHostLocked(match func(types.LanInterfaceHost) bool) *types.LanInterfaceHost {
	for _, name := range f.sortedLanInterfaceNamesLocked() {
		hosts := f.lanInterfaces[name]
		for _, id := range sortedHostIDs(hosts) {
			host := hosts[id]
			if match(host) {
				cloned := cloneLanHost(host)

				return &cloned
			}
		}
	}

	return nil
}

func (f *Fake) findHostByIPLocked(ipAddr string) *types.LanInterfaceHost {
	if ipAddr == "" {
		return nil
	}

	return f.findHostLocked(func(host types.LanInterfaceHost) bool {
		for _, connectivity := range host.L3Connectivities {
			if connectivity.Address == ipAddr {
				return true
			}
		}

		return false
	})
}

func (f *Fake) findHostByMACLocked(mac string) *types.LanInterfaceHost {
	upper := strings.ToUpper(mac)
	if upper == "" {
		return nil
	}

	return f.findHostLocked(func(host types.LanInterfaceHost) bool {
		return strings.EqualFold(host.L2Ident.ID, upper) || strings.EqualFold(host.ID, upper)
	})
}

func (f *Fake) enrichPortForwardRuleLocked(rule *types.PortForwardingRule) {
	if rule.SourceIP == "" {
		rule.SourceIP = "0.0.0.0"
	}

	rule.Valid = true

	if host := f.findHostByIPLocked(rule.LanIP); host != nil {
		rule.Host = host
		rule.Hostname = host.PrimaryName
	} else {
		rule.Host = nil
		rule.Hostname = ""
	}
}

// ListPortForwardingRules returns all port forwarding rules sorted by ID.
func (f *Fake) ListPortForwardingRules(ctx context.Context) ([]types.PortForwardingRule, error) {
	if err := f.checkError(ctx, "ListPortForwardingRules"); err != nil {
		return nil, err
	}

	f.mu.RLock()
	defer f.mu.RUnlock()

	ids := make([]int64, 0, len(f.portForwardRules))
	for id := range f.portForwardRules {
		ids = append(ids, id)
	}

	sort.Slice(ids, func(i, j int) bool { return ids[i] < ids[j] })

	result := make([]types.PortForwardingRule, 0, len(ids))
	for _, id := range ids {
		result = append(result, clonePortForwardRule(f.portForwardRules[id]))
	}

	return result, nil
}

// GetPortForwardingRule returns the port forwarding rule for identifier, or
// client.ErrPortForwardingRuleNotFound if it does not exist.
func (f *Fake) GetPortForwardingRule(ctx context.Context, identifier int64) (types.PortForwardingRule, error) {
	if err := f.checkError(ctx, "GetPortForwardingRule"); err != nil {
		return types.PortForwardingRule{}, err
	}

	f.mu.RLock()
	defer f.mu.RUnlock()

	rule, ok := f.portForwardRules[identifier]
	if !ok {
		return types.PortForwardingRule{}, client.ErrPortForwardingRuleNotFound
	}

	return clonePortForwardRule(rule), nil
}

// CreatePortForwardingRule creates a new port forwarding rule with an
// auto-incremented ID and links it to any matching seeded LAN host.
func (f *Fake) CreatePortForwardingRule(
	ctx context.Context,
	payload types.PortForwardingRulePayload,
) (types.PortForwardingRule, error) {
	if err := f.checkError(ctx, "CreatePortForwardingRule"); err != nil {
		return types.PortForwardingRule{}, err
	}

	f.mu.Lock()
	defer f.mu.Unlock()

	f.nextPortForwardID++
	rule := clonePortForwardRule(types.PortForwardingRule{
		PortForwardingRulePayload: payload,
		ID:                        f.nextPortForwardID,
	})
	f.enrichPortForwardRuleLocked(&rule)
	f.portForwardRules[rule.ID] = rule

	return clonePortForwardRule(rule), nil
}

// UpdatePortForwardingRule updates an existing port forwarding rule, or returns
// client.ErrPortForwardingRuleNotFound if it does not exist.
func (f *Fake) UpdatePortForwardingRule(
	ctx context.Context,
	identifier int64,
	payload types.PortForwardingRulePayload,
) (types.PortForwardingRule, error) {
	if err := f.checkError(ctx, "UpdatePortForwardingRule"); err != nil {
		return types.PortForwardingRule{}, err
	}

	f.mu.Lock()
	defer f.mu.Unlock()

	if _, ok := f.portForwardRules[identifier]; !ok {
		return types.PortForwardingRule{}, client.ErrPortForwardingRuleNotFound
	}

	rule := clonePortForwardRule(types.PortForwardingRule{
		PortForwardingRulePayload: payload,
		ID:                        identifier,
	})
	f.enrichPortForwardRuleLocked(&rule)
	f.portForwardRules[identifier] = rule

	return clonePortForwardRule(rule), nil
}

// DeletePortForwardingRule deletes the port forwarding rule for identifier, or
// returns client.ErrPortForwardingRuleNotFound if it does not exist.
func (f *Fake) DeletePortForwardingRule(ctx context.Context, identifier int64) error {
	if err := f.checkError(ctx, "DeletePortForwardingRule"); err != nil {
		return err
	}

	f.mu.Lock()
	defer f.mu.Unlock()

	if _, ok := f.portForwardRules[identifier]; !ok {
		return client.ErrPortForwardingRuleNotFound
	}

	delete(f.portForwardRules, identifier)

	return nil
}

// ListDHCPStaticLease returns all DHCP static leases sorted by ID.
func (f *Fake) ListDHCPStaticLease(ctx context.Context) ([]types.DHCPStaticLeaseInfo, error) {
	if err := f.checkError(ctx, "ListDHCPStaticLease"); err != nil {
		return nil, err
	}

	f.mu.RLock()
	defer f.mu.RUnlock()

	ids := make([]string, 0, len(f.dhcpLeases))
	for id := range f.dhcpLeases {
		ids = append(ids, id)
	}

	sort.Strings(ids)

	result := make([]types.DHCPStaticLeaseInfo, 0, len(ids))
	for _, id := range ids {
		result = append(result, cloneDHCPLease(f.dhcpLeases[id]))
	}

	return result, nil
}

// GetDHCPStaticLease returns the DHCP static lease for identifier
// (case-insensitive MAC). When missing, the returned error matches both
// client.ErrDHCPStaticLeaseNotFound and *client.APIError with Code == "noent".
func (f *Fake) GetDHCPStaticLease(ctx context.Context, identifier string) (types.DHCPStaticLeaseInfo, error) {
	if err := f.checkError(ctx, "GetDHCPStaticLease"); err != nil {
		return types.DHCPStaticLeaseInfo{}, err
	}

	f.mu.RLock()
	defer f.mu.RUnlock()

	key := strings.ToUpper(identifier)
	lease, ok := f.dhcpLeases[key]

	if !ok {
		return types.DHCPStaticLeaseInfo{}, dhcpStaticLeaseNotFoundErr()
	}

	return cloneDHCPLease(lease), nil
}

// CreateDHCPStaticLease stores a new DHCP static lease keyed by uppercase MAC
// and returns a LanInterfaceHost whose ID matches the stored lease ID.
func (f *Fake) CreateDHCPStaticLease(
	ctx context.Context,
	payload types.DHCPStaticLeasePayload,
) (types.LanInterfaceHost, error) {
	if err := f.checkError(ctx, "CreateDHCPStaticLease"); err != nil {
		return types.LanInterfaceHost{}, err
	}

	f.mu.Lock()
	defer f.mu.Unlock()

	mac := strings.ToUpper(payload.Mac)
	if _, exists := f.dhcpLeases[mac]; exists {
		return types.LanInterfaceHost{}, &client.APIError{
			Code:    "exists",
			Message: "dhcp static lease already exists",
		}
	}

	hostname := payload.Hostname
	if hostname == "" {
		hostname = mac
	}

	host := f.buildDHCPLeaseHostLocked(mac, hostname, payload)
	f.dhcpLeases[mac] = types.DHCPStaticLeaseInfo{
		ID:       mac,
		Mac:      mac,
		Comment:  payload.Comment,
		Hostname: hostname,
		IP:       payload.IP,
		Host:     cloneLanHost(host),
	}

	return cloneLanHost(host), nil
}

func (f *Fake) buildDHCPLeaseHostLocked(
	mac, hostname string,
	payload types.DHCPStaticLeasePayload,
) types.LanInterfaceHost {
	if existing := f.findHostByMACLocked(mac); existing != nil {
		host := *existing
		host.ID = mac

		if payload.Hostname != "" {
			host.PrimaryName = payload.Hostname
		}

		return host
	}

	return types.LanInterfaceHost{
		ID:          mac,
		PrimaryName: hostname,
		Persistent:  true,
		Interface:   "pub",
		L2Ident: types.L2Ident{
			ID:   mac,
			Type: types.MacAddress,
		},
		L3Connectivities: []types.LanHostL3Connectivity{
			{
				Address:   payload.IP,
				Active:    true,
				Reachable: true,
				Type:      types.IPV4,
			},
		},
	}
}

func updateLeaseHostIPv4(host *types.LanInterfaceHost, ipAddr string) {
	for idx := range host.L3Connectivities {
		if host.L3Connectivities[idx].Type == types.IPV4 {
			host.L3Connectivities[idx].Address = ipAddr

			return
		}
	}

	host.L3Connectivities = append(host.L3Connectivities, types.LanHostL3Connectivity{
		Address:   ipAddr,
		Active:    true,
		Reachable: true,
		Type:      types.IPV4,
	})
}

// UpdateDHCPStaticLease updates an existing DHCP static lease and returns the
// associated LanInterfaceHost whose ID matches the lease ID.
func (f *Fake) UpdateDHCPStaticLease(
	ctx context.Context,
	identifier string,
	payload types.DHCPStaticLeasePayload,
) (types.LanInterfaceHost, error) {
	if err := f.checkError(ctx, "UpdateDHCPStaticLease"); err != nil {
		return types.LanInterfaceHost{}, err
	}

	f.mu.Lock()
	defer f.mu.Unlock()

	key := strings.ToUpper(identifier)
	lease, ok := f.dhcpLeases[key]

	if !ok {
		return types.LanInterfaceHost{}, dhcpStaticLeaseNotFoundErr()
	}

	lease.Comment = payload.Comment

	if payload.Hostname != "" {
		lease.Hostname = payload.Hostname
		lease.Host.PrimaryName = payload.Hostname
	}

	if payload.IP != "" {
		lease.IP = payload.IP
		updateLeaseHostIPv4(&lease.Host, payload.IP)
	}

	lease.Host.ID = lease.ID
	f.dhcpLeases[key] = lease

	return cloneLanHost(lease.Host), nil
}

// DeleteDHCPStaticLease removes a DHCP static lease by identifier
// (case-insensitive MAC), or returns a not-found error matching both
// client.ErrDHCPStaticLeaseNotFound and *client.APIError{Code: "noent"}.
func (f *Fake) DeleteDHCPStaticLease(ctx context.Context, identifier string) error {
	if err := f.checkError(ctx, "DeleteDHCPStaticLease"); err != nil {
		return err
	}

	f.mu.Lock()
	defer f.mu.Unlock()

	key := strings.ToUpper(identifier)
	if _, ok := f.dhcpLeases[key]; !ok {
		return dhcpStaticLeaseNotFoundErr()
	}

	delete(f.dhcpLeases, key)

	return nil
}

// GetLanConfig returns the current Freebox LAN configuration.
func (f *Fake) GetLanConfig(ctx context.Context) (types.LanConfig, error) {
	if err := f.checkError(ctx, "GetLanConfig"); err != nil {
		return types.LanConfig{}, err
	}

	f.mu.RLock()
	defer f.mu.RUnlock()

	return f.lanConfig, nil
}

// UpdateLanConfig replaces the Freebox LAN configuration and returns the
// updated value.
func (f *Fake) UpdateLanConfig(ctx context.Context, payload types.LanConfig) (types.LanConfig, error) {
	if err := f.checkError(ctx, "UpdateLanConfig"); err != nil {
		return types.LanConfig{}, err
	}

	f.mu.Lock()
	defer f.mu.Unlock()

	f.lanConfig = payload

	return f.lanConfig, nil
}

// ListLanInterfaceInfo returns all LAN interfaces sorted by name with live
// host counts.
func (f *Fake) ListLanInterfaceInfo(ctx context.Context) ([]types.LanInfo, error) {
	if err := f.checkError(ctx, "ListLanInterfaceInfo"); err != nil {
		return nil, err
	}

	f.mu.RLock()
	defer f.mu.RUnlock()

	names := f.sortedLanInterfaceNamesLocked()

	result := make([]types.LanInfo, 0, len(names))
	for _, name := range names {
		result = append(result, types.LanInfo{
			Name:      name,
			HostCount: len(f.lanInterfaces[name]),
		})
	}

	return result, nil
}

// GetLanInterface returns all hosts on the named LAN interface sorted by host
// ID, or client.ErrInterfaceNotFound if the interface does not exist.
func (f *Fake) GetLanInterface(ctx context.Context, name string) ([]types.LanInterfaceHost, error) {
	if err := f.checkError(ctx, "GetLanInterface"); err != nil {
		return nil, err
	}

	f.mu.RLock()
	defer f.mu.RUnlock()

	hosts, ok := f.lanInterfaces[name]
	if !ok {
		return nil, client.ErrInterfaceNotFound
	}

	ids := sortedHostIDs(hosts)

	result := make([]types.LanInterfaceHost, 0, len(ids))
	for _, id := range ids {
		result = append(result, cloneLanHost(hosts[id]))
	}

	return result, nil
}

// GetLanInterfaceHost returns a single host on interfaceName by identifier, or
// client.ErrInterfaceNotFound / client.ErrInterfaceHostNotFound if missing.
func (f *Fake) GetLanInterfaceHost(
	ctx context.Context,
	interfaceName, identifier string,
) (types.LanInterfaceHost, error) {
	if err := f.checkError(ctx, "GetLanInterfaceHost"); err != nil {
		return types.LanInterfaceHost{}, err
	}

	f.mu.RLock()
	defer f.mu.RUnlock()

	hosts, found := f.lanInterfaces[interfaceName]
	if !found {
		return types.LanInterfaceHost{}, client.ErrInterfaceNotFound
	}

	host, ok := hosts[identifier]
	if !ok {
		return types.LanInterfaceHost{}, client.ErrInterfaceHostNotFound
	}

	return cloneLanHost(host), nil
}

// DeleteLanInterfaceHost deletes a host from interfaceName, or returns
// client.ErrInterfaceNotFound / client.ErrInterfaceHostNotFound if missing.
func (f *Fake) DeleteLanInterfaceHost(ctx context.Context, interfaceName, identifier string) error {
	if err := f.checkError(ctx, "DeleteLanInterfaceHost"); err != nil {
		return err
	}

	f.mu.Lock()
	defer f.mu.Unlock()

	hosts, ok := f.lanInterfaces[interfaceName]
	if !ok {
		return client.ErrInterfaceNotFound
	}

	if _, ok := hosts[identifier]; !ok {
		return client.ErrInterfaceHostNotFound
	}

	delete(hosts, identifier)

	return nil
}
