package audio

import (
	"errors"
	"fmt"
	"time"

	"stereo-kit/internal/filesafety"
)

// SelectUnreachableCandidates filters strictly to active Banana-unreachable virtual endpoints (SEC-10).
func SelectUnreachableCandidates(endpoints []Endpoint) []Endpoint {
	var out []Endpoint
	for _, ep := range endpoints {
		if ep.Active && ep.Category == CategoryVMBananaUnreachable {
			out = append(out, ep)
		}
	}
	return out
}

// ValidateDisableIDs verifies every requested ID is an allowed Banana-unreachable endpoint.
// Used both by the main process and independently by the SEC-11 elevated child process.
func ValidateDisableIDs(endpoints []Endpoint, ids []string) ([]Endpoint, error) {
	byID := make(map[string]Endpoint, len(endpoints))
	for _, ep := range endpoints {
		byID[ep.ID] = ep
	}
	out := make([]Endpoint, 0, len(ids))
	seen := make(map[string]struct{}, len(ids))
	for _, id := range ids {
		if _, dup := seen[id]; dup {
			continue
		}
		seen[id] = struct{}{}
		ep, ok := byID[id]
		if !ok {
			return nil, fmt.Errorf("未找到目标音频端点: %s", id)
		}
		if ep.Category != CategoryVMBananaUnreachable {
			return nil, fmt.Errorf("安全策略禁止禁用受保护端点 %q (category=%d)", ep.FriendlyName, ep.Category)
		}
		out = append(out, ep)
	}
	return out, nil
}

// RecordDisabledEndpoints persists the reversible ledger BEFORE disabling or escalating (SEC-10 & SEC-11).
func RecordDisabledEndpoints(ledgerStore *filesafety.JSONStore[DisabledEndpointsLedger], targets []Endpoint, now time.Time) error {
	if ledgerStore == nil {
		return errors.New("audio: disabled endpoints ledger is nil")
	}
	ledger, err := ledgerStore.Load()
	if err != nil {
		return err
	}
	if ledger.SchemaVersion == 0 {
		ledger.SchemaVersion = 1
	}
	existing := make(map[string]int, len(ledger.Items))
	for i, it := range ledger.Items {
		existing[it.EndpointID] = i
	}
	if now.IsZero() {
		now = time.Now()
	}
	for _, ep := range targets {
		rec := DisabledEndpointRecord{
			EndpointID:   ep.ID,
			FriendlyName: ep.FriendlyName,
			Flow:         ep.Flow,
			DisabledAt:   now,
		}
		if idx, ok := existing[ep.ID]; ok {
			ledger.Items[idx] = rec
		} else {
			existing[ep.ID] = len(ledger.Items)
			ledger.Items = append(ledger.Items, rec)
		}
	}
	return ledgerStore.Save(ledger)
}

// DisableUnreachableEndpoints validates Potato lock + whitelist, saves ledger, then disables endpoints.
// Returns ErrAccessDenied when normal privileges cannot call SetEndpointVisibility.
func DisableUnreachableEndpoints(
	enum DeviceEnumerator,
	policy PolicyController,
	ledgerStore *filesafety.JSONStore[DisabledEndpointsLedger],
	potatoLocked bool,
	ids []string,
) error {
	if potatoLocked {
		return errors.New("检测到 VoiceMeeter Potato 正在使用或已设自启，已锁定禁止禁用虚拟端点")
	}
	if len(ids) == 0 {
		return nil
	}
	all, err := listAllEndpoints(enum)
	if err != nil {
		return err
	}
	targets, err := ValidateDisableIDs(all, ids)
	if err != nil {
		return err
	}
	if err := RecordDisabledEndpoints(ledgerStore, targets, time.Now()); err != nil {
		return err
	}
	for _, ep := range targets {
		if err := policy.SetEndpointVisibility(ep.ID, false); err != nil {
			return err
		}
	}
	return nil
}

// RestoreDisabledEndpoints re-enables all endpoints recorded in disabled_endpoints.json.
func RestoreDisabledEndpoints(
	policy PolicyController,
	ledgerStore *filesafety.JSONStore[DisabledEndpointsLedger],
) error {
	if ledgerStore == nil || policy == nil {
		return errors.New("audio: nil policy or ledger")
	}
	ledger, err := ledgerStore.Load()
	if err != nil {
		return err
	}
	var remaining []DisabledEndpointRecord
	var firstErr error
	for _, rec := range ledger.Items {
		if err := policy.SetEndpointVisibility(rec.EndpointID, true); err != nil {
			remaining = append(remaining, rec)
			if firstErr == nil {
				firstErr = err
			}
		}
	}
	ledger.Items = remaining
	if err := ledgerStore.Save(ledger); err != nil && firstErr == nil {
		return err
	}
	return firstErr
}

func listAllEndpoints(enum DeviceEnumerator) ([]Endpoint, error) {
	if enum == nil {
		return nil, errors.New("audio: enumerator is nil")
	}
	r, err := enum.ListEndpoints(FlowRender, true)
	if err != nil {
		return nil, err
	}
	c, err := enum.ListEndpoints(FlowCapture, true)
	if err != nil {
		return nil, err
	}
	return append(r, c...), nil
}
