package clientfake

import (
	"context"

	"github.com/nikolalohinski/free-go/types"
)

// GetSambaConfiguration returns the current Samba netshare configuration.
func (f *Fake) GetSambaConfiguration(ctx context.Context) (types.SambaConfiguration, error) {
	if err := f.checkError(ctx, "GetSambaConfiguration"); err != nil {
		return types.SambaConfiguration{}, err
	}

	f.mu.RLock()
	defer f.mu.RUnlock()

	return f.sambaConfig, nil
}

// UpdateSambaConfiguration updates the Samba netshare configuration from the
// embedded SambaConfiguration struct (treating LoginPassword as write-only).
func (f *Fake) UpdateSambaConfiguration(
	ctx context.Context,
	payload types.SambaConfigurationPayload,
) (types.SambaConfiguration, error) {
	if err := f.checkError(ctx, "UpdateSambaConfiguration"); err != nil {
		return types.SambaConfiguration{}, err
	}

	f.mu.Lock()
	defer f.mu.Unlock()

	f.sambaConfig = payload.SambaConfiguration

	return f.sambaConfig, nil
}

// GetAFPConfiguration returns the current AFP netshare configuration.
func (f *Fake) GetAFPConfiguration(ctx context.Context) (types.AFPConfiguration, error) {
	if err := f.checkError(ctx, "GetAFPConfiguration"); err != nil {
		return types.AFPConfiguration{}, err
	}

	f.mu.RLock()
	defer f.mu.RUnlock()

	return f.afpConfig, nil
}

// UpdateAFPConfiguration updates the AFP netshare configuration from the
// embedded AFPConfiguration struct (treating LoginPassword as write-only).
func (f *Fake) UpdateAFPConfiguration(
	ctx context.Context,
	payload types.AFPConfigurationPayload,
) (types.AFPConfiguration, error) {
	if err := f.checkError(ctx, "UpdateAFPConfiguration"); err != nil {
		return types.AFPConfiguration{}, err
	}

	f.mu.Lock()
	defer f.mu.Unlock()

	f.afpConfig = payload.AFPConfiguration

	return f.afpConfig, nil
}
