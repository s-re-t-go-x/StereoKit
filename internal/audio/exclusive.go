package audio

import (
	"errors"
	"fmt"
	"time"

	"stereo-kit/internal/filesafety"
)

// ValidatePhysicalPlaybackTarget validates that endpointID selects a Physical Render device
// from the caller-supplied endpoints slice (callers should pass includeDisabled=false).
func ValidatePhysicalPlaybackTarget(endpoints []Endpoint, endpointID string) (Endpoint, error) {
	for _, ep := range endpoints {
		if ep.ID == endpointID {
			if ep.Flow != FlowRender || ep.Category != CategoryPhysical {
				return Endpoint{}, fmt.Errorf("仅允许调整当前所选物理 Output A1 播放设备的独占模式，已拦截 %q", ep.FriendlyName)
			}
			return ep, nil
		}
	}
	return Endpoint{}, fmt.Errorf("未找到目标物理播放设备: %s", endpointID)
}

// ReadExclusiveMode reads live exclusive mode flags for ep.
func ReadExclusiveMode(policy PolicyController, ep Endpoint) ExclusiveModeState {
	st := ExclusiveModeState{
		EndpointID:   ep.ID,
		FriendlyName: ep.FriendlyName,
	}
	if policy == nil {
		st.ProbeError = errors.New("audio: policy controller is nil")
		return st
	}
	allow, prio, err := policy.GetExclusiveMode(ep.ID)
	st.AllowExclusive = allow
	st.ExclusivePriority = prio
	st.ProbeError = err
	return st
}

// PrepareDisableA1Exclusive validates the A1 physical playback device and persists its
// pre-change state into exclusive_mode_state.json BEFORE mutating or escalating (SEC-10 & SEC-11).
func PrepareDisableA1Exclusive(
	enum DeviceEnumerator,
	policy PolicyController,
	ledgerStore *filesafety.JSONStore[ExclusiveModeLedger],
	endpointID string,
) (Endpoint, error) {
	renders, err := enum.ListEndpoints(FlowRender, false)
	if err != nil {
		return Endpoint{}, err
	}
	target, err := ValidatePhysicalPlaybackTarget(renders, endpointID)
	if err != nil {
		return Endpoint{}, err
	}
	allow, prio, err := policy.GetExclusiveMode(target.ID)
	if err != nil {
		return Endpoint{}, err
	}
	if ledgerStore != nil {
		ledger, err := ledgerStore.Load()
		if err != nil {
			return Endpoint{}, err
		}
		if ledger.SchemaVersion == 0 {
			ledger.SchemaVersion = 1
		}
		if ledger.Records == nil {
			ledger.Records = make(map[string]ExclusiveModeRecord)
		}
		// Keep earliest recorded original values if already disabled earlier.
		if _, exists := ledger.Records[target.ID]; !exists {
			ledger.Records[target.ID] = ExclusiveModeRecord{
				EndpointID:            target.ID,
				FriendlyName:          target.FriendlyName,
				OrigAllowExclusive:    allow,
				OrigExclusivePriority: prio,
				ModifiedAt:            time.Now(),
			}
			if err := ledgerStore.Save(ledger); err != nil {
				return Endpoint{}, err
			}
		}
	}
	return target, nil
}

// DisableA1ExclusiveMode disables exclusive mode on the selected physical A1 device only.
func DisableA1ExclusiveMode(
	enum DeviceEnumerator,
	policy PolicyController,
	ledgerStore *filesafety.JSONStore[ExclusiveModeLedger],
	endpointID string,
) error {
	target, err := PrepareDisableA1Exclusive(enum, policy, ledgerStore, endpointID)
	if err != nil {
		return err
	}
	return policy.SetExclusiveMode(target.ID, false, false)
}

// RestoreA1ExclusiveMode restores original exclusive-mode flags for endpointID from ledger.
func RestoreA1ExclusiveMode(
	policy PolicyController,
	ledgerStore *filesafety.JSONStore[ExclusiveModeLedger],
	endpointID string,
) error {
	if policy == nil || ledgerStore == nil {
		return errors.New("audio: policy or ledger is nil")
	}
	ledger, err := ledgerStore.Load()
	if err != nil {
		return err
	}
	allow, prio := true, true
	if rec, ok := ledger.Records[endpointID]; ok {
		allow = rec.OrigAllowExclusive
		prio = rec.OrigExclusivePriority
	}
	if err := policy.SetExclusiveMode(endpointID, allow, prio); err != nil {
		return err
	}
	if ledger.Records != nil {
		delete(ledger.Records, endpointID)
		return ledgerStore.Save(ledger)
	}
	return nil
}
