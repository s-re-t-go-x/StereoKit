package app

import (
	"fmt"
	"path/filepath"
	"strings"

	"stereo-kit/internal/audio"
	"stereo-kit/internal/driver"
	"stereo-kit/internal/voicemeeter"
)

// QuickSetupProgress summarizes the 3-step quick-setup wizard completion and blocking conditions.
type QuickSetupProgress struct {
	Step1Done           bool
	Step1PendingReboot  bool
	Step1BlockReason    string
	Step2Done           bool
	Step3Done           bool
	CompletedSteps      int
	CurrentExpandedStep int
	ReadyForReview      bool
}

// EvaluateQuickSetup computes the 0/3..3/3 wizard progress from AppSnapshot and UserDraft.
func EvaluateQuickSetup(snap AppSnapshot, draft UserDraft, step3Generated bool) QuickSetupProgress {
	var p QuickSetupProgress

	banana := snap.Drivers[driver.DriverBanana]
	cable := snap.Drivers[driver.DriverVBCable]
	vac := snap.Drivers[driver.DriverVACLite]

	p.Step1Done = banana.Readiness == driver.ReadinessReady &&
		cable.Readiness == driver.ReadinessReady &&
		vac.Readiness == driver.ReadinessReady

	var pendingNames []string
	var missingNames []string
	for _, st := range []driver.DriverStatus{banana, cable, vac} {
		switch st.Readiness {
		case driver.ReadinessInstalledPendingReboot:
			pendingNames = append(pendingNames, st.DisplayName)
		case driver.ReadinessMissing, driver.ReadinessUnknown:
			if st.DisplayName != "" {
				missingNames = append(missingNames, st.DisplayName)
			}
		}
	}
	if len(pendingNames) > 0 {
		p.Step1PendingReboot = true
		p.Step1BlockReason = fmt.Sprintf("检测到 %v 已安装但尚需重启电脑生效，请先重启系统后再执行第 2 步", pendingNames)
	} else if len(missingNames) > 0 {
		p.Step1BlockReason = fmt.Sprintf("请先在第 1 步完成安装：%v", missingNames)
	}

	hasXML := snap.LastSavedXMLPath != "" || strings.HasPrefix(filepath.Base(snap.Edition.BananaStartupXML), "立体音_")
	alignedOK := !draft.QuickOptions.AlignDefaultAudio || snap.DefaultAudio.AlignedToBanana
	routingOK := !draft.QuickOptions.AutoRouteBrowsers || (!snap.RoutingLedgerIncomplete && (!hasAssignedRouting(draft.RoutingPlan) || (!draft.RoutingPlan.Dirty && routingRulesCoverPlan(snap.LastAppliedRules, draft.RoutingPlan))))
	hideOK := true
	if draft.QuickOptions.HideUnreachableEndpoints && !isEditionPotatoLocked(snap.Edition, draft.PotatoConfirmedOnce) {
		for _, ep := range snap.UnreachableEndpoints {
			if ep.Active {
				hideOK = false
				break
			}
		}
	}
	exclusiveOK := true
	if ex, ok := snap.ExclusiveStates[draft.SelectedA1ID]; ok {
		exclusiveOK = ex.ProbeError == nil && !ex.AllowExclusive && !ex.ExclusivePriority
	}
	p.Step2Done = p.Step1Done && hasXML && alignedOK && routingOK && hideOK && exclusiveOK && draft.SelectedA1ID != ""

	p.Step3Done = step3Generated

	if p.Step1Done {
		p.CompletedSteps++
	}
	if p.Step2Done {
		p.CompletedSteps++
	}
	if p.Step3Done {
		p.CompletedSteps++
	}

	switch {
	case !p.Step1Done:
		p.CurrentExpandedStep = 1
	case !p.Step2Done:
		p.CurrentExpandedStep = 2
	case !p.Step3Done:
		p.CurrentExpandedStep = 3
	default:
		p.CurrentExpandedStep = 0
	}

	p.ReadyForReview = p.Step2Done
	return p
}

func isEditionPotatoLocked(ed voicemeeter.EditionState, confirmedOnce bool) bool {
	if ed.PotatoSafeLock() {
		return true
	}
	if ed.PotatoDiskOnly() && !confirmedOnce {
		return true
	}
	return false
}

func hasAssignedRouting(plan audio.RoutingPlan) bool {
	if len(plan.IsolatedPhysical) > 0 {
		return true
	}
	for _, id := range plan.Slots {
		if strings.TrimSpace(id) != "" {
			return true
		}
	}
	return false
}

func routingRulesCoverPlan(rules []audio.AppAudioRule, plan audio.RoutingPlan) bool {
	hasRule := func(slot audio.ChannelSlot, bid string) bool {
		for _, r := range rules {
			if r.Slot == slot && r.BrowserID == bid {
				return true
			}
		}
		return false
	}
	for slot, bid := range plan.Slots {
		if strings.TrimSpace(bid) != "" && !hasRule(slot, bid) {
			return false
		}
	}
	for _, bid := range plan.IsolatedPhysical {
		if strings.TrimSpace(bid) != "" && !hasRule(audio.SlotPhysicalA1, bid) {
			return false
		}
	}
	return true
}
