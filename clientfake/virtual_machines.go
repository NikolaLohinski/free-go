package clientfake

import (
	"context"
	"fmt"
	"sort"

	"github.com/nikolalohinski/free-go/client"
	"github.com/nikolalohinski/free-go/types"
)

const (
	maxVirtualMachineNameLength = 30
	vmMACByteShift              = 8
	vmMACByteMask               = 0xff
)

func cloneVM(machine types.VirtualMachine) types.VirtualMachine {
	out := machine
	if machine.BindUSBPorts != nil {
		out.BindUSBPorts = make(types.BindUSBPorts, len(machine.BindUSBPorts))
		copy(out.BindUSBPorts, machine.BindUSBPorts)
	}

	return out
}

func cloneVMInfo(info types.VirtualMachinesInfo) types.VirtualMachinesInfo {
	out := info
	if info.SATAPorts != nil {
		out.SATAPorts = make([]string, len(info.SATAPorts))
		copy(out.SATAPorts, info.SATAPorts)
	}

	if info.USBPorts != nil {
		out.USBPorts = make([]string, len(info.USBPorts))
		copy(out.USBPorts, info.USBPorts)
	}

	return out
}

// GetVirtualMachineInfo returns host virtual machine capacity metadata,
// accounting for CPUs and memory consumed by currently running VMs.
func (f *Fake) GetVirtualMachineInfo(ctx context.Context) (types.VirtualMachinesInfo, error) {
	if err := f.checkError(ctx, "GetVirtualMachineInfo"); err != nil {
		return types.VirtualMachinesInfo{}, err
	}

	f.mu.RLock()
	defer f.mu.RUnlock()

	info := cloneVMInfo(f.vmInfo)

	var runningCPUs, runningMemory int64

	for _, machine := range f.vms {
		if machine.Status == types.RunningStatus || machine.Status == types.StartingStatus {
			runningCPUs += machine.VCPUs
			runningMemory += machine.Memory
		}
	}

	info.UsedCPUs += runningCPUs
	info.UsedMemory += runningMemory

	return info, nil
}

// GetVirtualMachineDistributions returns the seeded or default list of VM
// distributions.
func (f *Fake) GetVirtualMachineDistributions(ctx context.Context) ([]types.VirtualMachineDistribution, error) {
	if err := f.checkError(ctx, "GetVirtualMachineDistributions"); err != nil {
		return nil, err
	}

	f.mu.RLock()
	defer f.mu.RUnlock()

	out := make([]types.VirtualMachineDistribution, len(f.vmDistributions))
	copy(out, f.vmDistributions)

	return out, nil
}

// ListVirtualMachines returns all virtual machines sorted by ID.
func (f *Fake) ListVirtualMachines(ctx context.Context) ([]types.VirtualMachine, error) {
	if err := f.checkError(ctx, "ListVirtualMachines"); err != nil {
		return nil, err
	}

	f.mu.RLock()
	defer f.mu.RUnlock()

	ids := make([]int64, 0, len(f.vms))
	for id := range f.vms {
		ids = append(ids, id)
	}

	sort.Slice(ids, func(i, j int) bool { return ids[i] < ids[j] })

	result := make([]types.VirtualMachine, 0, len(ids))
	for _, id := range ids {
		result = append(result, cloneVM(f.vms[id]))
	}

	return result, nil
}

// CreateVirtualMachine creates a new stopped virtual machine with an
// auto-incremented ID and deterministic MAC address. Returns
// client.ErrVirtualMachineNameTooLong if payload.Name exceeds 30 characters.
func (f *Fake) CreateVirtualMachine(
	ctx context.Context,
	payload types.VirtualMachinePayload,
) (types.VirtualMachine, error) {
	if err := f.checkError(ctx, "CreateVirtualMachine"); err != nil {
		return types.VirtualMachine{}, err
	}

	if len(payload.Name) > maxVirtualMachineNameLength {
		return types.VirtualMachine{}, client.ErrVirtualMachineNameTooLong
	}

	f.mu.Lock()
	defer f.mu.Unlock()

	f.nextVMID++
	vmID := f.nextVMID

	machine := types.VirtualMachine{
		VirtualMachinePayload: payload,
		ID:                    vmID,
		Mac:                   fmt.Sprintf("52:54:00:00:%02X:%02X", (vmID>>vmMACByteShift)&vmMACByteMask, vmID&vmMACByteMask),
		Status:                types.StoppedStatus,
	}
	if machine.OS == "" {
		machine.OS = types.UnknownOS
	}

	machine = cloneVM(machine)
	f.vms[vmID] = machine

	return cloneVM(machine), nil
}

// GetVirtualMachine returns the virtual machine with the given ID, or
// client.ErrVirtualMachineNotFound if it does not exist.
func (f *Fake) GetVirtualMachine(ctx context.Context, identifier int64) (types.VirtualMachine, error) {
	if err := f.checkError(ctx, "GetVirtualMachine"); err != nil {
		return types.VirtualMachine{}, err
	}

	f.mu.RLock()
	defer f.mu.RUnlock()

	machine, ok := f.vms[identifier]
	if !ok {
		return types.VirtualMachine{}, client.ErrVirtualMachineNotFound
	}

	return cloneVM(machine), nil
}

// UpdateVirtualMachine updates the configuration of an existing virtual
// machine, preserving its ID, MAC address, and current power status. Mirroring
// the real client, API rejections wrap *client.APIError rather than mapping to
// sentinel errors.
func (f *Fake) UpdateVirtualMachine(
	ctx context.Context,
	identifier int64,
	payload types.VirtualMachinePayload,
) (types.VirtualMachine, error) {
	if err := f.checkError(ctx, "UpdateVirtualMachine"); err != nil {
		return types.VirtualMachine{}, err
	}

	if len(payload.Name) > maxVirtualMachineNameLength {
		return types.VirtualMachine{}, fmt.Errorf("failed to PUT to vm/%d endpoint: %w", identifier, &client.APIError{
			Code:    "invalid_arg",
			Message: "virtual machine name must be less than 30 characters",
		})
	}

	f.mu.Lock()
	defer f.mu.Unlock()

	existing, ok := f.vms[identifier]
	if !ok {
		return types.VirtualMachine{}, fmt.Errorf("failed to PUT to vm/%d endpoint: %w", identifier, &client.APIError{
			Code:    "no_such_vm",
			Message: "virtual machine not found",
		})
	}

	updated := types.VirtualMachine{
		VirtualMachinePayload: payload,
		ID:                    existing.ID,
		Mac:                   existing.Mac,
		Status:                existing.Status,
	}
	if updated.OS == "" {
		updated.OS = existing.OS
	}

	updated = cloneVM(updated)
	f.vms[identifier] = updated

	return cloneVM(updated), nil
}

// DeleteVirtualMachine deletes the virtual machine with the given ID, or
// returns client.ErrVirtualMachineNotFound if it does not exist.
func (f *Fake) DeleteVirtualMachine(ctx context.Context, identifier int64) error {
	if err := f.checkError(ctx, "DeleteVirtualMachine"); err != nil {
		return err
	}

	f.mu.Lock()
	defer f.mu.Unlock()

	if _, ok := f.vms[identifier]; !ok {
		return client.ErrVirtualMachineNotFound
	}

	delete(f.vms, identifier)

	return nil
}

// StartVirtualMachine transitions the virtual machine to RunningStatus and
// emits a vm/state_changed WebSocket event.
func (f *Fake) StartVirtualMachine(ctx context.Context, identifier int64) error {
	if err := f.checkError(ctx, "StartVirtualMachine"); err != nil {
		return err
	}

	return f.setVMStatus(identifier, types.RunningStatus)
}

// StopVirtualMachine transitions the virtual machine to StoppedStatus and emits
// a vm/state_changed WebSocket event.
func (f *Fake) StopVirtualMachine(ctx context.Context, identifier int64) error {
	if err := f.checkError(ctx, "StopVirtualMachine"); err != nil {
		return err
	}

	return f.setVMStatus(identifier, types.StoppedStatus)
}

// KillVirtualMachine forcefully transitions the virtual machine to
// StoppedStatus and emits a vm/state_changed WebSocket event.
func (f *Fake) KillVirtualMachine(ctx context.Context, identifier int64) error {
	if err := f.checkError(ctx, "KillVirtualMachine"); err != nil {
		return err
	}

	return f.setVMStatus(identifier, types.StoppedStatus)
}

func (f *Fake) setVMStatus(identifier int64, status string) error {
	desc := types.EventDescription{
		Source: types.EventSourceVM,
		Name:   types.EventStateChanged,
	}

	f.mu.Lock()

	machine, ok := f.vms[identifier]
	if !ok {
		f.mu.Unlock()

		return client.ErrVirtualMachineNotFound
	}

	machine.Status = status
	f.vms[identifier] = machine
	targets := f.matchingSubscribersLocked(desc)

	f.mu.Unlock()

	if event, built := buildNotificationEvent(desc, types.VmStateChange{
		ID:     int(identifier),
		Status: status,
	}); built {
		deliverEvent(targets, event)
	}

	return nil
}
