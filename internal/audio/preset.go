package audio

import (
	"errors"
	"fmt"
	"strings"
)

// AllRoles lists the three Core Audio roles verified during default alignment.
var AllRoles = [3]Role{RoleConsole, RoleMultimedia, RoleCommunications}

// ClassifyEndpoint strictly categorizes an endpoint into Physical, VB-CABLE,
// VAC Line 1, Banana reachable core, or Banana unreachable virtual channels.
func ClassifyEndpoint(friendlyName string, flow DataFlow) EndpointCategory {
	low := strings.ToLower(strings.TrimSpace(friendlyName))
	if low == "" {
		return CategoryPhysical
	}

	if strings.Contains(low, "vb-audio virtual cable") ||
		(strings.Contains(low, "cable input") || strings.Contains(low, "cable output")) {
		return CategoryVBCable
	}
	if strings.Contains(low, "virtual audio cable") && strings.Contains(low, "line 1") {
		return CategoryVACLine1
	}

	if strings.Contains(low, "voicemeeter") || strings.Contains(low, "vb-audio voicemeeter") {
		switch flow {
		case FlowRender:
			if strings.Contains(low, "voicemeeter input") && !strings.Contains(low, "vaio3") && !strings.Contains(low, "aux") {
				return CategoryVMBananaCore
			}
			if strings.Contains(low, "voicemeeter aux input") {
				return CategoryVMBananaCore
			}
		case FlowCapture:
			if strings.Contains(low, "voicemeeter out b1") ||
				(strings.Contains(low, "voicemeeter output") && !strings.Contains(low, "aux") && !strings.Contains(low, "vaio3")) {
				return CategoryVMBananaCore
			}
			if strings.Contains(low, "voicemeeter out b2") || strings.Contains(low, "voicemeeter aux output") {
				return CategoryVMBananaCore
			}
		}

		// Explicitly unreachable Banana virtual channels (never touching physical devices).
		if strings.Contains(low, "b3") || strings.Contains(low, "b4") || strings.Contains(low, "b5") ||
			strings.Contains(low, "vaio3") ||
			strings.Contains(low, "voicemeeter in ") ||
			strings.Contains(low, "voicemeeter out a") {
			return CategoryVMBananaUnreachable
		}
		return CategoryVMOther
	}

	return CategoryPhysical
}

// FilterPhysicalOutputs returns active physical playback endpoints (excluding virtual drivers).
func FilterPhysicalOutputs(endpoints []Endpoint) []Endpoint {
	var out []Endpoint
	for _, ep := range endpoints {
		if ep.Flow == FlowRender && ep.Active && ep.Category == CategoryPhysical {
			out = append(out, ep)
		}
	}
	return out
}

// FilterPhysicalInputs returns active physical capture endpoints (excluding virtual drivers).
func FilterPhysicalInputs(endpoints []Endpoint) []Endpoint {
	var out []Endpoint
	for _, ep := range endpoints {
		if ep.Flow == FlowCapture && ep.Active && ep.Category == CategoryPhysical {
			out = append(out, ep)
		}
	}
	return out
}

// CaptureDefaultEndpoints reads all 3 Render/Capture default roles, checks Banana alignment,
// and pre-captures physical fallback defaults before any global switch (Scheme A + D4).
func CaptureDefaultEndpoints(enum DeviceEnumerator, allRender, allCapture []Endpoint) DefaultEndpoints {
	var out DefaultEndpoints
	if enum == nil {
		out.ProbeError = errors.New("audio: enumerator is nil")
		return out
	}

	for i, role := range AllRoles {
		rEp, err := enum.GetDefaultEndpoint(FlowRender, role)
		if err != nil {
			out.ProbeError = fmt.Errorf("query default render role %d: %w", role, err)
			return out
		}
		cEp, err := enum.GetDefaultEndpoint(FlowCapture, role)
		if err != nil {
			out.ProbeError = fmt.Errorf("query default capture role %d: %w", role, err)
			return out
		}
		out.Render[i] = rEp
		out.Capture[i] = cEp
	}

	out.RenderAlignedToBanana = isBananaRenderDefault(out.Render)
	out.CaptureAlignedToBanana = isBananaCaptureDefault(out.Capture)
	out.AlignedToBanana = out.RenderAlignedToBanana && out.CaptureAlignedToBanana

	if out.Render[0].Category == CategoryPhysical {
		cp := out.Render[0]
		out.PreCapturedPhysicalOut = &cp
	} else if phys := FilterPhysicalOutputs(allRender); len(phys) > 0 {
		cp := phys[0]
		out.PreCapturedPhysicalOut = &cp
	}

	if out.Capture[0].Category == CategoryPhysical {
		cp := out.Capture[0]
		out.PreCapturedPhysicalIn = &cp
	} else if physIn := FilterPhysicalInputs(allCapture); len(physIn) > 0 {
		cp := physIn[0]
		out.PreCapturedPhysicalIn = &cp
	}

	return out
}

func isBananaRenderDefault(roles [3]Endpoint) bool {
	for _, ep := range roles {
		if ep.Category != CategoryVMBananaCore || !strings.Contains(strings.ToLower(ep.FriendlyName), "voicemeeter input") {
			return false
		}
	}
	return true
}

func isBananaCaptureDefault(roles [3]Endpoint) bool {
	for _, ep := range roles {
		low := strings.ToLower(ep.FriendlyName)
		if ep.Category != CategoryVMBananaCore || (!strings.Contains(low, "out b1") && !strings.Contains(low, "voicemeeter output")) {
			return false
		}
	}
	return true
}

// AlignDefaultEndpoints switches all 3 Render and Capture roles to Voicemeeter Input / Out B1,
// rejecting ambiguous matches and rolling back automatically to the pre-change Memento on any error.
func AlignDefaultEndpoints(enum DeviceEnumerator, policy PolicyController) error {
	if enum == nil || policy == nil {
		return errors.New("audio: enum or policy controller is nil")
	}

	renders, err := enum.ListEndpoints(FlowRender, false)
	if err != nil {
		return err
	}
	captures, err := enum.ListEndpoints(FlowCapture, false)
	if err != nil {
		return err
	}

	targetRender, err := findUniqueEndpoint(renders, func(ep Endpoint) bool {
		return ep.Category == CategoryVMBananaCore && strings.Contains(strings.ToLower(ep.FriendlyName), "voicemeeter input")
	}, "VoiceMeeter Input (VAIO)")
	if err != nil {
		return err
	}

	targetCapture, err := findUniqueEndpoint(captures, func(ep Endpoint) bool {
		low := strings.ToLower(ep.FriendlyName)
		return ep.Category == CategoryVMBananaCore && (strings.Contains(low, "out b1") || strings.Contains(low, "voicemeeter output"))
	}, "VoiceMeeter Out B1")
	if err != nil {
		return err
	}

	// Memento capture before mutating any role.
	var prevRender, prevCapture [3]string
	for i, role := range AllRoles {
		rEp, err := enum.GetDefaultEndpoint(FlowRender, role)
		if err != nil {
			return fmt.Errorf("预捕获默认播放设备失败 (role=%d): %w", role, err)
		}
		cEp, err := enum.GetDefaultEndpoint(FlowCapture, role)
		if err != nil {
			return fmt.Errorf("预捕获默认录制设备失败 (role=%d): %w", role, err)
		}
		prevRender[i] = rEp.ID
		prevCapture[i] = cEp.ID
	}

	rollback := func(cause error) error {
		var rbErrs []string
		for i, role := range AllRoles {
			if prevRender[i] != "" {
				if e := policy.SetDefaultEndpoint(prevRender[i], role); e != nil {
					rbErrs = append(rbErrs, e.Error())
				}
			}
			if prevCapture[i] != "" {
				if e := policy.SetDefaultEndpoint(prevCapture[i], role); e != nil {
					rbErrs = append(rbErrs, e.Error())
				}
			}
		}
		if len(rbErrs) > 0 {
			return fmt.Errorf("%w (回滚出现异常: %s)", cause, strings.Join(rbErrs, "; "))
		}
		return fmt.Errorf("%w (已自动回滚至原默认设备)", cause)
	}

	for _, role := range AllRoles {
		if err := policy.SetDefaultEndpoint(targetRender.ID, role); err != nil {
			return rollback(err)
		}
		if err := policy.SetDefaultEndpoint(targetCapture.ID, role); err != nil {
			return rollback(err)
		}
	}

	// 3-role readback verification.
	for _, role := range AllRoles {
		gotR, err := enum.GetDefaultEndpoint(FlowRender, role)
		if err != nil || gotR.ID != targetRender.ID {
			return rollback(fmt.Errorf("默认播放设备复核失败 (role=%d)", role))
		}
		gotC, err := enum.GetDefaultEndpoint(FlowCapture, role)
		if err != nil || gotC.ID != targetCapture.ID {
			return rollback(fmt.Errorf("默认录制设备复核失败 (role=%d)", role))
		}
	}
	return nil
}

// RestoreDefaultEndpoints switches all 3 roles back to explicit physical playback/capture endpoints.
func RestoreDefaultEndpoints(policy PolicyController, renderID, captureID string) error {
	if policy == nil {
		return errors.New("audio: policy controller is nil")
	}
	for _, role := range AllRoles {
		if renderID != "" {
			if err := policy.SetDefaultEndpoint(renderID, role); err != nil {
				return err
			}
		}
		if captureID != "" {
			if err := policy.SetDefaultEndpoint(captureID, role); err != nil {
				return err
			}
		}
	}
	return nil
}

func findUniqueEndpoint(list []Endpoint, match func(Endpoint) bool, label string) (Endpoint, error) {
	var hits []Endpoint
	for _, ep := range list {
		if ep.Active && match(ep) {
			hits = append(hits, ep)
		}
	}
	switch len(hits) {
	case 0:
		return Endpoint{}, fmt.Errorf("未找到活跃的 %s 音频端点", label)
	case 1:
		return hits[0], nil
	default:
		return Endpoint{}, fmt.Errorf("检测到 %d 个同名 %s 端点存在歧义，已安全中止默认设备切换", len(hits), label)
	}
}
