package clientfake

import (
	"context"
	"sort"

	"github.com/nikolalohinski/free-go/client"
	"github.com/nikolalohinski/free-go/types"
)

func cloneNetworkControl(info types.NetworkControlInfo) types.NetworkControlInfo {
	out := info
	if info.Macs != nil {
		out.Macs = make([]string, len(info.Macs))
		copy(out.Macs, info.Macs)
	}

	if info.Hosts != nil {
		out.Hosts = make([]types.LanInterfaceHost, len(info.Hosts))
		for idx, host := range info.Hosts {
			out.Hosts[idx] = cloneLanHost(host)
		}
	}

	if info.CustomDayRanges != nil {
		out.CustomDayRanges = make([]types.DayRange, len(info.CustomDayRanges))
		copy(out.CustomDayRanges, info.CustomDayRanges)
	}

	return out
}

func (f *Fake) resolveNetworkControlLocked(info types.NetworkControlInfo) types.NetworkControlInfo {
	out := cloneNetworkControl(info)
	if len(out.Hosts) == 0 && len(out.Macs) > 0 {
		derived := make([]types.LanInterfaceHost, 0, len(out.Macs))

		for _, mac := range out.Macs {
			if host := f.findHostByMACLocked(mac); host != nil {
				derived = append(derived, *host)
			}
		}

		if len(derived) > 0 {
			out.Hosts = derived
		}
	}

	return out
}

// ListProfiles returns all seeded user profiles sorted by ProfileID.
func (f *Fake) ListProfiles(ctx context.Context) ([]types.Profile, error) {
	if err := f.checkError(ctx, "ListProfiles"); err != nil {
		return nil, err
	}

	f.mu.RLock()
	defer f.mu.RUnlock()

	ids := make([]types.ProfileID, 0, len(f.profiles))
	for id := range f.profiles {
		ids = append(ids, id)
	}

	sort.Slice(ids, func(i, j int) bool { return ids[i] < ids[j] })

	result := make([]types.Profile, 0, len(ids))
	for _, id := range ids {
		result = append(result, f.profiles[id])
	}

	return result, nil
}

// ListNetworkControl returns all network control configurations sorted by
// ProfileID.
func (f *Fake) ListNetworkControl(ctx context.Context) ([]types.NetworkControlInfo, error) {
	if err := f.checkError(ctx, "ListNetworkControl"); err != nil {
		return nil, err
	}

	f.mu.RLock()
	defer f.mu.RUnlock()

	ids := make([]types.ProfileID, 0, len(f.networkControls))
	for id := range f.networkControls {
		ids = append(ids, id)
	}

	sort.Slice(ids, func(i, j int) bool { return ids[i] < ids[j] })

	result := make([]types.NetworkControlInfo, 0, len(ids))
	for _, id := range ids {
		result = append(result, f.resolveNetworkControlLocked(f.networkControls[id]))
	}

	return result, nil
}

// GetNetworkControl returns the network control configuration for identifier,
// or client.ErrNetworkControlNotFound if it does not exist.
func (f *Fake) GetNetworkControl(ctx context.Context, identifier int64) (types.NetworkControlInfo, error) {
	if err := f.checkError(ctx, "GetNetworkControl"); err != nil {
		return types.NetworkControlInfo{}, err
	}

	f.mu.RLock()
	defer f.mu.RUnlock()

	info, ok := f.networkControls[identifier]
	if !ok {
		return types.NetworkControlInfo{}, client.ErrNetworkControlNotFound
	}

	return f.resolveNetworkControlLocked(info), nil
}

// UpdateNetworkControl updates an existing network control entry and recomputes
// CurrentMode from Override and OverrideMode/RuleMode. Returns
// client.ErrNetworkControlNotFound if payload.ProfileID does not exist.
func (f *Fake) UpdateNetworkControl(
	ctx context.Context,
	payload types.NetworkControlPayload,
) (types.NetworkControlInfo, error) {
	if err := f.checkError(ctx, "UpdateNetworkControl"); err != nil {
		return types.NetworkControlInfo{}, err
	}

	f.mu.Lock()
	defer f.mu.Unlock()

	existing, ok := f.networkControls[payload.ProfileID]
	if !ok {
		return types.NetworkControlInfo{}, client.ErrNetworkControlNotFound
	}

	updated := applyNetworkControlPayload(existing, payload)
	f.networkControls[payload.ProfileID] = updated

	return f.resolveNetworkControlLocked(updated), nil
}

func applyNetworkControlPayload(
	existing types.NetworkControlInfo,
	payload types.NetworkControlPayload,
) types.NetworkControlInfo {
	updated := cloneNetworkControl(existing)
	if payload.NextChange != 0 {
		updated.NextChange = payload.NextChange
	}

	updated.Override = payload.Override
	updated.OverrideMode = payload.OverrideMode
	updated.OverrideUntil = payload.OverrideUntil

	if payload.RuleMode != "" {
		updated.RuleMode = payload.RuleMode
	}

	if payload.Resolution != 0 {
		updated.Resolution = payload.Resolution
	}

	if payload.Macs != nil {
		updated.Macs = make([]string, len(payload.Macs))
		copy(updated.Macs, payload.Macs)
		updated.Hosts = nil
	}

	if payload.CustomDayRanges != nil {
		updated.CustomDayRanges = make([]types.DayRange, len(payload.CustomDayRanges))
		copy(updated.CustomDayRanges, payload.CustomDayRanges)
	}

	if updated.Override {
		updated.CurrentMode = updated.OverrideMode
	} else {
		updated.CurrentMode = updated.RuleMode
	}

	return updated
}
