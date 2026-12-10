package clientfake

import (
	"context"
	"fmt"
	"sort"

	"github.com/nikolalohinski/free-go/client"
	"github.com/nikolalohinski/free-go/types"
)

type vpnUserEntry struct {
	login         string
	password      string
	ipReservation string
}

func (u vpnUserEntry) toVPNUser() types.VPNUser {
	return types.VPNUser{
		Login:         u.login,
		PasswordSet:   u.password != "",
		IPReservation: u.ipReservation,
	}
}

func applyOpenVPNUpdate(updated *types.VPNServerConfig, existing, payload types.VPNServerConfig) {
	if existing.Type != types.VPNServerTypeOpenVPN {
		updated.ConfOpenVPN = nil

		return
	}

	if payload.Port != 0 {
		updated.Port = payload.Port
	}

	if payload.ConfOpenVPN == nil {
		return
	}

	ovpn := *payload.ConfOpenVPN
	if ovpn.Cipher == "" && existing.ConfOpenVPN != nil {
		ovpn.Cipher = existing.ConfOpenVPN.Cipher
	}

	updated.ConfOpenVPN = &ovpn
}

func cloneVPNServerConfig(cfg types.VPNServerConfig) types.VPNServerConfig {
	out := cfg

	if cfg.ConfOpenVPN != nil {
		ovpn := *cfg.ConfOpenVPN
		out.ConfOpenVPN = &ovpn
	}

	return out
}

// GetVPNServerConfig returns the configuration for the built-in VPN server slot
// identified by serverID (pptp, openvpn_routed, or openvpn_bridge).
func (f *Fake) GetVPNServerConfig(ctx context.Context, serverID types.VPNServerID) (types.VPNServerConfig, error) {
	if err := f.checkError(ctx, "GetVPNServerConfig"); err != nil {
		return types.VPNServerConfig{}, err
	}

	f.mu.RLock()
	defer f.mu.RUnlock()

	cfg, ok := f.vpnServers[serverID]
	if !ok {
		return types.VPNServerConfig{}, &client.APIError{
			Code:    "noent",
			Message: fmt.Sprintf("unknown vpn server %q", serverID),
		}
	}

	return cloneVPNServerConfig(cfg), nil
}

// UpdateVPNServerConfig updates mutable settings of the built-in VPN server
// slot identified by serverID while preserving read-only fields (ID, Type,
// MinPort, MaxPort, IPStart, IPEnd, IP6Start, IP6End) and OpenVPN cipher
// defaults.
func (f *Fake) UpdateVPNServerConfig(
	ctx context.Context,
	serverID types.VPNServerID,
	payload types.VPNServerConfig,
) (types.VPNServerConfig, error) {
	if err := f.checkError(ctx, "UpdateVPNServerConfig"); err != nil {
		return types.VPNServerConfig{}, err
	}

	f.mu.Lock()
	defer f.mu.Unlock()

	existing, ok := f.vpnServers[serverID]
	if !ok {
		return types.VPNServerConfig{}, &client.APIError{
			Code:    "noent",
			Message: fmt.Sprintf("unknown vpn server %q", serverID),
		}
	}

	updated := cloneVPNServerConfig(existing)
	updated.Enabled = payload.Enabled
	updated.EnableIPv4 = payload.EnableIPv4
	updated.EnableIPv6 = payload.EnableIPv6

	applyOpenVPNUpdate(&updated, existing, payload)

	f.vpnServers[serverID] = updated

	return cloneVPNServerConfig(updated), nil
}

// ListVPNUsers returns all VPN users sorted by login, with write-only passwords
// omitted.
func (f *Fake) ListVPNUsers(ctx context.Context) ([]types.VPNUser, error) {
	if err := f.checkError(ctx, "ListVPNUsers"); err != nil {
		return nil, err
	}

	f.mu.RLock()
	defer f.mu.RUnlock()

	logins := make([]string, 0, len(f.vpnUsers))
	for login := range f.vpnUsers {
		logins = append(logins, login)
	}

	sort.Strings(logins)

	result := make([]types.VPNUser, 0, len(logins))
	for _, login := range logins {
		result = append(result, f.vpnUsers[login].toVPNUser())
	}

	return result, nil
}

// GetVPNUser returns the VPN user with the given login (omitting the write-only
// password), or client.ErrVPNUserNotFound directly if missing.
func (f *Fake) GetVPNUser(ctx context.Context, login string) (types.VPNUser, error) {
	if err := f.checkError(ctx, "GetVPNUser"); err != nil {
		return types.VPNUser{}, err
	}

	f.mu.RLock()
	defer f.mu.RUnlock()

	user, ok := f.vpnUsers[login]
	if !ok {
		return types.VPNUser{}, client.ErrVPNUserNotFound
	}

	return user.toVPNUser(), nil
}

// CreateVPNUser creates a new VPN user account. Returns *client.APIError with
// Code == "exists" if a user with the same login already exists.
func (f *Fake) CreateVPNUser(ctx context.Context, payload types.VPNUserPayload) (types.VPNUser, error) {
	if err := f.checkError(ctx, "CreateVPNUser"); err != nil {
		return types.VPNUser{}, err
	}

	f.mu.Lock()
	defer f.mu.Unlock()

	if _, exists := f.vpnUsers[payload.Login]; exists {
		return types.VPNUser{}, &client.APIError{
			Code:    "exists",
			Message: fmt.Sprintf("vpn user %q already exists", payload.Login),
		}
	}

	entry := vpnUserEntry{
		login:         payload.Login,
		password:      payload.Password,
		ipReservation: payload.IPReservation,
	}
	f.vpnUsers[payload.Login] = entry

	return entry.toVPNUser(), nil
}

// UpdateVPNUser updates an existing VPN user's password and IP reservation, or
// returns client.ErrVPNUserNotFound directly if missing.
func (f *Fake) UpdateVPNUser(ctx context.Context, login string, payload types.VPNUserPayload) (types.VPNUser, error) {
	if err := f.checkError(ctx, "UpdateVPNUser"); err != nil {
		return types.VPNUser{}, err
	}

	f.mu.Lock()
	defer f.mu.Unlock()

	existing, ok := f.vpnUsers[login]
	if !ok {
		return types.VPNUser{}, client.ErrVPNUserNotFound
	}

	if payload.Password != "" {
		existing.password = payload.Password
	}

	if payload.IPReservation != "" {
		existing.ipReservation = payload.IPReservation
	}

	f.vpnUsers[login] = existing

	return existing.toVPNUser(), nil
}

// DeleteVPNUser removes the VPN user with the given login, or returns
// client.ErrVPNUserNotFound directly if missing.
func (f *Fake) DeleteVPNUser(ctx context.Context, login string) error {
	if err := f.checkError(ctx, "DeleteVPNUser"); err != nil {
		return err
	}

	f.mu.Lock()
	defer f.mu.Unlock()

	if _, ok := f.vpnUsers[login]; !ok {
		return client.ErrVPNUserNotFound
	}

	delete(f.vpnUsers, login)

	return nil
}

// GetVPNUserClientConfig returns a deterministic OpenVPN (.ovpn) client
// configuration for login, or client.ErrVPNUserNotFound directly if missing.
func (f *Fake) GetVPNUserClientConfig(ctx context.Context, login string) (string, error) {
	if err := f.checkError(ctx, "GetVPNUserClientConfig"); err != nil {
		return "", err
	}

	f.mu.RLock()
	defer f.mu.RUnlock()

	if _, ok := f.vpnUsers[login]; !ok {
		return "", client.ErrVPNUserNotFound
	}

	serverCfg := f.vpnServers[types.VPNServerIDOpenVPNRouted]
	proto := "udp"
	cipher := string(types.OpenVPNCipherAES256)
	port := serverCfg.Port

	if port == 0 {
		port = defaultOpenVPNPort
	}

	if serverCfg.ConfOpenVPN != nil {
		if serverCfg.ConfOpenVPN.UseTCP {
			proto = "tcp"
		}

		if serverCfg.ConfOpenVPN.Cipher != "" {
			cipher = string(serverCfg.ConfOpenVPN.Cipher)
		}
	}

	return fmt.Sprintf(
		"client\ndev tun\nproto %s\nremote %s %d\ncipher %s\nauth-user-pass\n# user: %s\n",
		proto,
		f.apiVersion.APIDomain,
		port,
		cipher,
		login,
	), nil
}
