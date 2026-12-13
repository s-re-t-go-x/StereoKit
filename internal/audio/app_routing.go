package audio

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"syscall"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"

	"stereo-kit/internal/comthread"
	"stereo-kit/internal/filesafety"
)

// OrderedSlotIDs defines the fixed display and round-2 fill order of the 4 virtual slots.
var OrderedSlotIDs = [4]ChannelSlot{SlotVAIO, SlotAUX, SlotCABLE, SlotLine1}

type slotSpec struct {
	Slot             ChannelSlot
	DisplayName      string
	StripLabel       string
	PreferredBrowser string
	MatchRender      func(low string) bool
	MatchCapture     func(low string) bool
	RenderHint       string
	CaptureHint      string
}

var slotSpecs = map[ChannelSlot]slotSpec{
	SlotVAIO: {
		Slot:             SlotVAIO,
		DisplayName:      "虚拟 VAIO（极左）",
		StripLabel:       "Strip 4",
		PreferredBrowser: "chrome",
		RenderHint:       "Voicemeeter Input",
		CaptureHint:      "Voicemeeter Out B1",
		MatchRender: func(low string) bool {
			return strings.Contains(low, "voicemeeter input") && !strings.Contains(low, "aux") && !strings.Contains(low, "vaio3")
		},
		MatchCapture: func(low string) bool {
			return strings.Contains(low, "voicemeeter out b1") || (strings.Contains(low, "voicemeeter output") && !strings.Contains(low, "aux") && !strings.Contains(low, "vaio3"))
		},
	},
	SlotAUX: {
		Slot:             SlotAUX,
		DisplayName:      "虚拟 AUX（极右）",
		StripLabel:       "Strip 5",
		PreferredBrowser: "edge",
		RenderHint:       "Voicemeeter Aux Input",
		CaptureHint:      "Voicemeeter Out B2",
		MatchRender: func(low string) bool {
			return strings.Contains(low, "voicemeeter aux input")
		},
		MatchCapture: func(low string) bool {
			return strings.Contains(low, "voicemeeter out b2") || strings.Contains(low, "voicemeeter aux output")
		},
	},
	SlotCABLE: {
		Slot:             SlotCABLE,
		DisplayName:      "VB-CABLE（极左）",
		StripLabel:       "Strip 2",
		PreferredBrowser: "brave",
		RenderHint:       "CABLE Input",
		CaptureHint:      "CABLE Output",
		MatchRender: func(low string) bool {
			return strings.Contains(low, "cable input")
		},
		MatchCapture: func(low string) bool {
			return strings.Contains(low, "cable output")
		},
	},
	SlotLine1: {
		Slot:             SlotLine1,
		DisplayName:      "VAC Line 1（极右）",
		StripLabel:       "Strip 3",
		PreferredBrowser: "iron",
		RenderHint:       "Line 1 (Virtual Audio Cable)",
		CaptureHint:      "Line 1 (Virtual Audio Cable)",
		MatchRender: func(low string) bool {
			return strings.Contains(low, "line 1") && strings.Contains(low, "virtual audio cable")
		},
		MatchCapture: func(low string) bool {
			return strings.Contains(low, "line 1") && strings.Contains(low, "virtual audio cable")
		},
	},
}

// SlotLabel returns display metadata for a virtual ChannelSlot.
func SlotLabel(slot ChannelSlot) (name, strip, renderHint, captureHint string) {
	if sp, ok := slotSpecs[slot]; ok {
		return sp.DisplayName, sp.StripLabel, sp.RenderHint, sp.CaptureHint
	}
	return string(slot), "", "", ""
}

// AutoAssignBrowsers executes 2-round paired slot matching:
// 1) Exclude browsers marked for isolated physical A1 output;
// 2) Round 1: match preferred browser per slot (chrome->vaio, edge->aux, brave->cable, iron->line1);
// 3) Round 2: fill empty slots sequentially with remaining installed browsers (vivaldi, custom).
func AutoAssignBrowsers(candidates []BrowserCandidate, isolatedIDs []string) RoutingPlan {
	plan := RoutingPlan{
		Slots:            make(map[ChannelSlot]string, 4),
		IsolatedPhysical: append([]string(nil), isolatedIDs...),
		Dirty:            true,
	}
	isoSet := make(map[string]struct{}, len(isolatedIDs))
	for _, id := range isolatedIDs {
		isoSet[id] = struct{}{}
	}
	byID := make(map[string]BrowserCandidate, len(candidates))
	for _, c := range candidates {
		if c.ExePath != "" {
			byID[c.ID] = c
		}
	}

	usedExe := make(map[string]struct{})
	usedID := make(map[string]struct{})

	// Round 1: ideal preference mapping.
	for _, slot := range OrderedSlotIDs {
		pref := slotSpecs[slot].PreferredBrowser
		if _, iso := isoSet[pref]; iso {
			continue
		}
		if cand, ok := byID[pref]; ok {
			norm := normExeKey(cand.ExePath)
			if _, taken := usedExe[norm]; !taken {
				plan.Slots[slot] = cand.ID
				usedExe[norm] = struct{}{}
				usedID[cand.ID] = struct{}{}
			}
		}
	}

	// Round 2: fill remaining empty slots with remaining installed/custom browsers (e.g. Vivaldi, custom).
	for _, slot := range OrderedSlotIDs {
		if plan.Slots[slot] != "" {
			continue
		}
		for _, cand := range candidates {
			if cand.ExePath == "" {
				continue
			}
			if _, iso := isoSet[cand.ID]; iso {
				continue
			}
			if _, u := usedID[cand.ID]; u {
				continue
			}
			norm := normExeKey(cand.ExePath)
			if _, taken := usedExe[norm]; taken {
				continue
			}
			plan.Slots[slot] = cand.ID
			usedExe[norm] = struct{}{}
			usedID[cand.ID] = struct{}{}
			break
		}
	}
	return plan
}

// AssignSlot updates slot to browserID while enforcing same-.exe mutual exclusion via automatic swap.
func AssignSlot(plan RoutingPlan, candidates []BrowserCandidate, slot ChannelSlot, browserID string) RoutingPlan {
	next := RoutingPlan{
		Slots:            make(map[ChannelSlot]string, 4),
		IsolatedPhysical: append([]string(nil), plan.IsolatedPhysical...),
		Applied:          plan.Applied,
		Dirty:            true,
	}
	for k, v := range plan.Slots {
		next.Slots[k] = v
	}
	if browserID == "" {
		delete(next.Slots, slot)
		return next
	}

	exeByID := make(map[string]string, len(candidates))
	for _, c := range candidates {
		exeByID[c.ID] = normExeKey(c.ExePath)
	}
	targetExe := exeByID[browserID]
	prevAtTarget := next.Slots[slot]

	// Remove from isolated list if present.
	filteredIso := next.IsolatedPhysical[:0]
	for _, id := range next.IsolatedPhysical {
		if id == browserID || (targetExe != "" && exeByID[id] == targetExe) {
			continue
		}
		filteredIso = append(filteredIso, id)
	}
	next.IsolatedPhysical = filteredIso

	// Swap or evict colliding slot holding the same browserID or same normalized .exe.
	for _, s := range OrderedSlotIDs {
		if s == slot {
			continue
		}
		cur := next.Slots[s]
		if cur == "" {
			continue
		}
		if cur == browserID || (targetExe != "" && exeByID[cur] == targetExe) {
			if prevAtTarget != "" && prevAtTarget != cur {
				next.Slots[s] = prevAtTarget
			} else {
				delete(next.Slots, s)
			}
			break
		}
	}
	next.Slots[slot] = browserID
	return next
}

// ToggleIsolatedPhysical adds or removes browserID from physical A1 isolation (mutually exclusive with virtual slots).
func ToggleIsolatedPhysical(plan RoutingPlan, candidates []BrowserCandidate, browserID string, isolated bool) RoutingPlan {
	next := RoutingPlan{
		Slots:            make(map[ChannelSlot]string, 4),
		IsolatedPhysical: make([]string, 0, len(plan.IsolatedPhysical)+1),
		Applied:          plan.Applied,
		Dirty:            true,
	}
	for k, v := range plan.Slots {
		next.Slots[k] = v
	}
	exeByID := make(map[string]string, len(candidates))
	for _, c := range candidates {
		exeByID[c.ID] = normExeKey(c.ExePath)
	}
	targetExe := exeByID[browserID]

	for _, id := range plan.IsolatedPhysical {
		if id == browserID || (isolated && targetExe != "" && exeByID[id] == targetExe) {
			continue
		}
		next.IsolatedPhysical = append(next.IsolatedPhysical, id)
	}
	if isolated {
		for _, s := range OrderedSlotIDs {
			cur := next.Slots[s]
			if cur == browserID || (cur != "" && targetExe != "" && exeByID[cur] == targetExe) {
				delete(next.Slots, s)
			}
		}
		next.IsolatedPhysical = append(next.IsolatedPhysical, browserID)
	}
	return next
}

// BuildAppAudioRules resolves paired Render + Capture endpoint IDs for the routing plan.
// Returns non-fatal warnings (e.g. missing physical microphone for isolated browsers).
func BuildAppAudioRules(
	plan RoutingPlan,
	candidates []BrowserCandidate,
	endpoints []Endpoint,
	selectedA1ID string,
	physicalInID string,
) (rules []AppAudioRule, warnings []string, err error) {
	byID := make(map[string]BrowserCandidate, len(candidates))
	for _, c := range candidates {
		byID[c.ID] = c
	}

	for _, slot := range OrderedSlotIDs {
		bid := plan.Slots[slot]
		if bid == "" {
			continue
		}
		cand, ok := byID[bid]
		if !ok || cand.ExePath == "" {
			continue
		}
		sp := slotSpecs[slot]
		renderID := findFirstActiveID(endpoints, FlowRender, sp.MatchRender)
		captureID := findFirstActiveID(endpoints, FlowCapture, sp.MatchCapture)
		if renderID == "" || captureID == "" {
			return nil, nil, fmt.Errorf("通道 %s 缺少对应虚拟音频端点（请确认驱动已就绪且未重启缺失）", sp.DisplayName)
		}
		rules = append(rules, AppAudioRule{
			BrowserID:   cand.ID,
			ExePath:     cand.ExePath,
			Slot:        slot,
			PlaybackID:  renderID,
			RecordingID: captureID,
		})
	}

	for _, bid := range plan.IsolatedPhysical {
		cand, ok := byID[bid]
		if !ok || cand.ExePath == "" {
			continue
		}
		if selectedA1ID == "" {
			return nil, nil, fmt.Errorf("浏览器 %s 设为直出物理设备，但尚未选定 Output A1 物理播放设备", cand.DisplayName)
		}
		if physicalInID == "" {
			warnings = append(warnings, fmt.Sprintf("%s 设为独立直出物理设备，但未检测到可用物理麦克风，将仅绑定播放端 (%s)", cand.DisplayName, selectedA1ID))
		}
		rules = append(rules, AppAudioRule{
			BrowserID:   cand.ID,
			ExePath:     cand.ExePath,
			Slot:        SlotPhysicalA1,
			PlaybackID:  selectedA1ID,
			RecordingID: physicalInID,
		})
	}
	return rules, warnings, nil
}

// FormatManualReferenceTable formats a human-readable copyable guide for Fail-Closed fallback.
func FormatManualReferenceTable(plan RoutingPlan, candidates []BrowserCandidate, a1Name, physicalMicName string) string {
	byID := make(map[string]BrowserCandidate, len(candidates))
	for _, c := range candidates {
		byID[c.ID] = c
	}
	var b strings.Builder
	b.WriteString("StereoKit 浏览器 4 通道音频手工对照表（设置 → 系统 → 声音 → 音量合成器）\n")
	for _, slot := range OrderedSlotIDs {
		sp := slotSpecs[slot]
		bName := "（未分配）"
		if bid := plan.Slots[slot]; bid != "" {
			if c, ok := byID[bid]; ok {
				bName = c.DisplayName + " (" + filepath.Base(c.ExePath) + ")"
			}
		}
		fmt.Fprintf(&b, "- %-14s | 浏览器: %-28s | 输出: %-28s | 输入: %s\n",
			sp.DisplayName, bName, sp.RenderHint, sp.CaptureHint)
	}
	for _, bid := range plan.IsolatedPhysical {
		if c, ok := byID[bid]; ok {
			mic := physicalMicName
			if mic == "" {
				mic = "（无可用物理麦，保持默认）"
			}
			fmt.Fprintf(&b, "- %-14s | 浏览器: %-28s | 输出: %-28s | 输入: %s\n",
				"直出物理 A1", c.DisplayName+" ("+filepath.Base(c.ExePath)+")", a1Name, mic)
		}
	}
	return b.String()
}

// ResolveFallbackCaptureRanking resolves a live virtual capture preference ranking
// ([assignedSlotFriendlyName, "default", <other active virtual slot capture names>])
// for browserID when 4-channel OS routing is not yet applied. Returns nil if browserID
// is unassigned, isolated to physical A1, or its assigned slot's virtual capture device is absent.
func ResolveFallbackCaptureRanking(plan RoutingPlan, browserID string, captures []Endpoint) []string {
	if browserID == "" || slices.Contains(plan.IsolatedPhysical, browserID) {
		return nil
	}
	var assigned ChannelSlot
	for _, slot := range OrderedSlotIDs {
		if plan.Slots[slot] == browserID {
			assigned = slot
			break
		}
	}
	if assigned == "" {
		return nil
	}

	nameByID := make(map[string]string, len(captures))
	for _, ep := range captures {
		if ep.Flow == FlowCapture && ep.Active && ep.FriendlyName != "" {
			nameByID[ep.ID] = ep.FriendlyName
		}
	}
	slotName := make(map[ChannelSlot]string, len(OrderedSlotIDs))
	for _, slot := range OrderedSlotIDs {
		if id := findFirstActiveID(captures, FlowCapture, slotSpecs[slot].MatchCapture); id != "" {
			slotName[slot] = nameByID[id]
		}
	}

	primary := slotName[assigned]
	if primary == "" {
		return nil
	}
	out := make([]string, 0, len(OrderedSlotIDs)+1)
	seen := map[string]struct{}{primary: {}, "default": {}}
	out = append(out, primary, "default")
	for _, slot := range OrderedSlotIDs {
		if slot == assigned {
			continue
		}
		if name := slotName[slot]; name != "" {
			if _, dup := seen[name]; !dup {
				seen[name] = struct{}{}
				out = append(out, name)
			}
		}
	}
	return out
}

func findFirstActiveID(endpoints []Endpoint, flow DataFlow, pred func(string) bool) string {
	for _, ep := range endpoints {
		if ep.Active && ep.Flow == flow && pred(strings.ToLower(ep.FriendlyName)) {
			return ep.ID
		}
	}
	return ""
}

func normExeKey(p string) string {
	return strings.ToLower(filepath.Clean(strings.TrimSpace(p)))
}

// WinRTAppAudioRouter implements AppAudioRouter using WinRT IAudioPolicyConfigFactory
// over an MTA comthread worker and ordered IID probing (OCP).
type WinRTAppAudioRouter struct {
	MTA             *comthread.Worker
	FindRunningPIDs func(normExePath string) []uint32
}

type policyConfigIIDEntry struct {
	Name    string
	IID     windows.GUID
	SetSlot uintptr
	GetSlot uintptr
}

// Ordered Win11 / Win10 IID table (OCP: append future Windows versions without altering control flow).
var audioPolicyConfigIIDs = []policyConfigIIDEntry{
	{
		Name:    "Win11-22H2+",
		IID:     windows.GUID{Data1: 0xab3d4648, Data2: 0xe242, Data3: 0x459f, Data4: [8]byte{0xb0, 0x2f, 0x54, 0x1c, 0x70, 0x30, 0x63, 0x24}},
		SetSlot: 25,
		GetSlot: 26,
	},
	{
		Name:    "Win10-1903+",
		IID:     windows.GUID{Data1: 0x2a59116d, Data2: 0x6c4f, Data3: 0x45e0, Data4: [8]byte{0xa7, 0x4f, 0x70, 0x7e, 0x3f, 0xef, 0x92, 0x58}},
		SetSlot: 22,
		GetSlot: 23,
	},
}

var (
	combaseDLL              = windows.NewLazySystemDLL("combase.dll")
	procWindowsCreateString = combaseDLL.NewProc("WindowsCreateString")
	procWindowsDeleteString = combaseDLL.NewProc("WindowsDeleteString")
	procWindowsGetStringRaw = combaseDLL.NewProc("WindowsGetStringRawBuffer")
	procRoGetActivationFact = combaseDLL.NewProc("RoGetActivationFactory")
)

const (
	createSuspendedAndNoWindow uint32 = windows.CREATE_SUSPENDED | windows.CREATE_NO_WINDOW
	swdMMDevAPIPrefix                 = `\\?\SWD#MMDEVAPI#`
	devInterfaceAudioRender           = "{e6327cad-dcec-4949-ae8a-991e976a79d2}"
	devInterfaceAudioCapture          = "{2eef81be-33fa-4800-9670-1cd474972c3f}"
	headlessAudioProbePage            = "data:text/html,<script>const c=new AudioContext();c.resume();const g=c.createGain();g.gain.value=0;const o=c.createOscillator();o.connect(g);g.connect(c.destination);o.start();</script>"
)

func formatPolicyEndpointID(flow DataFlow, deviceID string) string {
	id := strings.TrimSpace(deviceID)
	if id == "" {
		return ""
	}
	if strings.HasPrefix(strings.ToLower(id), `\\?\swd#mmdevapi#`) {
		return id
	}
	iface := devInterfaceAudioRender
	if flow == FlowCapture {
		iface = devInterfaceAudioCapture
	}
	return swdMMDevAPIPrefix + id + "#" + iface
}

func parsePolicyEndpointID(raw string) string {
	s := strings.TrimSpace(raw)
	if s == "" {
		return ""
	}
	if !strings.HasPrefix(strings.ToLower(s), `\\?\swd#mmdevapi#`) {
		return s
	}
	rest := s[len(swdMMDevAPIPrefix):]
	if head, _, ok := strings.Cut(rest, "#"); ok {
		return head
	}
	return rest
}

// GetAppAudioEndpoints reads persisted per-app playback and recording endpoints if supported.
func (r *WinRTAppAudioRouter) GetAppAudioEndpoints(exePath string) (string, string, error) {
	if r == nil || r.MTA == nil {
		return "", "", errors.New("audio: MTA worker is nil")
	}
	var playID, recID string
	err := r.MTA.Do(context.Background(), func() error {
		fac, spec, err := createAudioPolicyFactory()
		if err != nil {
			return err
		}
		defer fac.release()

		pid, ok := r.findAcceptedRunningPID(fac, spec, exePath)
		if !ok {
			return nil
		}

		playID, _ = getPersistedEndpoint(fac, spec.GetSlot, pid, FlowRender, RoleMultimedia)
		recID, _ = getPersistedEndpoint(fac, spec.GetSlot, pid, FlowCapture, RoleMultimedia)
		return nil
	})
	return playID, recID, err
}

// ApplyRoutingPlan writes persisted per-browser render and capture audio endpoints.
func (r *WinRTAppAudioRouter) ApplyRoutingPlan(rules []AppAudioRule) error {
	if r == nil || r.MTA == nil {
		return errors.New("audio: MTA worker is nil")
	}
	if len(rules) == 0 {
		return nil
	}
	return r.MTA.Do(context.Background(), func() error {
		fac, spec, err := createAudioPolicyFactory()
		if err != nil {
			return err
		}
		defer fac.release()

		for _, rule := range rules {
			pid, cleanup, err := r.acquireAcceptedPID(fac, spec, rule.ExePath)
			if err != nil {
				return fmt.Errorf("%s 获取有效音频会话 PID 失败: %w", filepath.Base(rule.ExePath), err)
			}
			for _, role := range AllRoles {
				if rule.PlaybackID != "" {
					if e := setPersistedEndpoint(fac, spec.SetSlot, pid, FlowRender, role, rule.PlaybackID); e != nil {
						cleanup()
						return fmt.Errorf("%s 写入播放通道失败: %w", filepath.Base(rule.ExePath), e)
					}
				}
				if rule.RecordingID != "" {
					if e := setPersistedEndpoint(fac, spec.SetSlot, pid, FlowCapture, role, rule.RecordingID); e != nil {
						cleanup()
						return fmt.Errorf("%s 写入录制通道失败: %w", filepath.Base(rule.ExePath), e)
					}
				} else if rule.Slot == SlotPhysicalA1 {
					// Clear any prior virtual mic override when switching to physical A1 without a physical mic.
					if e := setPersistedEndpoint(fac, spec.SetSlot, pid, FlowCapture, role, ""); e != nil {
						cleanup()
						return fmt.Errorf("%s 清除旧录制通道失败: %w", filepath.Base(rule.ExePath), e)
					}
				}
			}
			cleanup()
		}
		return nil
	})
}

// ResetRoutingPlan clears persisted per-app audio endpoint overrides back to Windows default.
// On partial failure, it returns *PartialResetError containing rules that still need clearing.
func (r *WinRTAppAudioRouter) ResetRoutingPlan(rules []AppAudioRule) error {
	if r == nil || r.MTA == nil {
		return errors.New("audio: MTA worker is nil")
	}
	if len(rules) == 0 {
		return nil
	}
	return r.MTA.Do(context.Background(), func() error {
		fac, spec, err := createAudioPolicyFactory()
		if err != nil {
			return err
		}
		defer fac.release()

		var remaining []AppAudioRule
		var firstErr error
		for _, rule := range rules {
			pid, cleanup, err := r.acquireAcceptedPID(fac, spec, rule.ExePath)
			if err != nil {
				remaining = append(remaining, rule)
				if firstErr == nil {
					firstErr = fmt.Errorf("%s 恢复默认路由失败: %w", filepath.Base(rule.ExePath), err)
				}
				continue
			}
			var ruleErr error
			for _, role := range AllRoles {
				if e := setPersistedEndpoint(fac, spec.SetSlot, pid, FlowRender, role, ""); e != nil && ruleErr == nil {
					ruleErr = fmt.Errorf("%s 清除播放路由失败: %w", filepath.Base(rule.ExePath), e)
				}
				if e := setPersistedEndpoint(fac, spec.SetSlot, pid, FlowCapture, role, ""); e != nil && ruleErr == nil {
					ruleErr = fmt.Errorf("%s 清除录制路由失败: %w", filepath.Base(rule.ExePath), e)
				}
			}
			cleanup()
			if ruleErr != nil {
				remaining = append(remaining, rule)
				if firstErr == nil {
					firstErr = ruleErr
				}
			}
		}
		if len(remaining) > 0 {
			return &PartialResetError{Remaining: remaining, Err: firstErr}
		}
		return nil
	})
}

func (r *WinRTAppAudioRouter) findAcceptedRunningPID(fac *comVtbl, spec policyConfigIIDEntry, exePath string) (uint32, bool) {
	if r.FindRunningPIDs == nil {
		return 0, false
	}
	for _, pid := range r.FindRunningPIDs(exePath) {
		if pid == 0 {
			continue
		}
		if _, err := getPersistedEndpoint(fac, spec.GetSlot, pid, FlowRender, RoleConsole); err == nil {
			return pid, true
		}
	}
	return 0, false
}

// acquireAcceptedPID reuses a running AudioSrv-registered PID if available, or spawns a temporary
// headless instance with an isolated --user-data-dir and silent WebAudio inside a Job Object.
func (r *WinRTAppAudioRouter) acquireAcceptedPID(fac *comVtbl, spec policyConfigIIDEntry, exePath string) (uint32, func(), error) {
	if pid, ok := r.findAcceptedRunningPID(fac, spec, exePath); ok {
		return pid, func() {}, nil
	}

	tmpDir, err := os.MkdirTemp("", "stereokit-audio-probe-*")
	if err != nil {
		return 0, func() {}, fmt.Errorf("创建临时探测目录失败: %w", err)
	}
	hJob, err := windows.CreateJobObject(nil, nil)
	if err != nil {
		_ = os.RemoveAll(tmpDir)
		return 0, func() {}, fmt.Errorf("CreateJobObject: %w", err)
	}
	var limits windows.JOBOBJECT_EXTENDED_LIMIT_INFORMATION
	limits.BasicLimitInformation.LimitFlags = windows.JOB_OBJECT_LIMIT_KILL_ON_JOB_CLOSE
	_, _ = windows.SetInformationJobObject(hJob, windows.JobObjectExtendedLimitInformation, uintptr(unsafe.Pointer(&limits)), uint32(unsafe.Sizeof(limits)))

	exePtr, err := windows.UTF16PtrFromString(exePath)
	if err != nil {
		_ = windows.CloseHandle(hJob)
		_ = os.RemoveAll(tmpDir)
		return 0, func() {}, err
	}
	cmdLine := strings.Join([]string{
		windows.EscapeArg(exePath),
		"--headless=new",
		windows.EscapeArg("--user-data-dir=" + tmpDir),
		"--no-first-run",
		"--no-default-browser-check",
		"--disable-gpu",
		"--disable-extensions",
		"--autoplay-policy=no-user-gesture-required",
		windows.EscapeArg(headlessAudioProbePage),
	}, " ")
	cmdPtr, err := windows.UTF16PtrFromString(cmdLine)
	if err != nil {
		_ = windows.CloseHandle(hJob)
		_ = os.RemoveAll(tmpDir)
		return 0, func() {}, err
	}

	var si windows.StartupInfo
	si.Cb = uint32(unsafe.Sizeof(si))
	si.Flags = windows.STARTF_USESHOWWINDOW
	si.ShowWindow = windows.SW_HIDE
	var pi windows.ProcessInformation
	if err := windows.CreateProcess(
		exePtr,
		cmdPtr,
		nil,
		nil,
		false,
		createSuspendedAndNoWindow,
		nil,
		nil,
		&si,
		&pi,
	); err != nil {
		_ = windows.CloseHandle(hJob)
		_ = os.RemoveAll(tmpDir)
		return 0, func() {}, fmt.Errorf("CreateProcess: %w", err)
	}

	var once sync.Once
	cleanup := func() {
		once.Do(func() {
			_ = windows.TerminateJobObject(hJob, 0)
			_, _ = windows.WaitForSingleObject(pi.Process, 1000)
			_ = windows.CloseHandle(hJob)
			_ = windows.CloseHandle(pi.Thread)
			_ = windows.CloseHandle(pi.Process)
			_ = os.RemoveAll(tmpDir)
		})
	}

	if err := windows.AssignProcessToJobObject(hJob, pi.Process); err != nil {
		cleanup()
		return 0, func() {}, fmt.Errorf("AssignProcessToJobObject: %w", err)
	}
	if _, err := windows.ResumeThread(pi.Thread); err != nil {
		cleanup()
		return 0, func() {}, fmt.Errorf("ResumeThread: %w", err)
	}

	deadline := time.Now().Add(4 * time.Second)
	for time.Now().Before(deadline) {
		for _, pid := range queryJobPIDs(hJob) {
			if pid == 0 {
				continue
			}
			if _, gerr := getPersistedEndpoint(fac, spec.GetSlot, pid, FlowRender, RoleConsole); gerr == nil {
				return pid, cleanup, nil
			}
		}
		time.Sleep(50 * time.Millisecond)
	}

	cleanup()
	return 0, func() {}, fmt.Errorf("%s 未能在 4 秒内向 Windows 音频服务注册会话，请先打开该浏览器播放任意声音后重试，或点击「打开应用音量」手动设置", filepath.Base(exePath))
}

type jobBasicProcessIDListHeader struct {
	NumberOfAssignedProcesses uint32
	NumberOfProcessIdsInList  uint32
}

func queryJobPIDs(hJob windows.Handle) []uint32 {
	buf := make([]uintptr, 256)
	var retLen uint32
	err := windows.QueryInformationJobObject(
		hJob,
		windows.JobObjectBasicProcessIdList,
		uintptr(unsafe.Pointer(&buf[0])),
		uint32(len(buf))*uint32(unsafe.Sizeof(buf[0])),
		&retLen,
	)
	if err != nil {
		return nil
	}
	hdr := (*jobBasicProcessIDListHeader)(unsafe.Pointer(&buf[0]))
	count := min(int(hdr.NumberOfProcessIdsInList), len(buf)-1)
	if count <= 0 {
		return nil
	}
	pids := make([]uint32, 0, count)
	for i := 0; i < count; i++ {
		pids = append(pids, uint32(buf[1+i]))
	}
	return pids
}

func createAudioPolicyFactory() (*comVtbl, policyConfigIIDEntry, error) {
	hs, err := newHString("Windows.Media.Internal.AudioPolicyConfig")
	if err != nil {
		return nil, policyConfigIIDEntry{}, err
	}
	defer deleteHString(hs)

	for _, entry := range audioPolicyConfigIIDs {
		var fac *comVtbl
		hr, _, _ := procRoGetActivationFact.Call(hs, uintptr(unsafe.Pointer(&entry.IID)), uintptr(unsafe.Pointer(&fac)))
		if int32(hr) >= 0 && fac != nil {
			return fac, entry, nil
		}
	}
	return nil, policyConfigIIDEntry{}, ErrAppRoutingUnsupported
}

func setPersistedEndpoint(fac *comVtbl, slot uintptr, pid uint32, flow DataFlow, role Role, deviceID string) error {
	var hs uintptr
	var err error
	if formatted := formatPolicyEndpointID(flow, deviceID); formatted != "" {
		hs, err = newHString(formatted)
		if err != nil {
			return err
		}
		defer deleteHString(hs)
	}
	hr, _, _ := syscall.SyscallN(fac.vtbl[slot], uintptr(unsafe.Pointer(fac)), uintptr(pid), uintptr(flow), uintptr(role), hs)
	return hrErr("IAudioPolicyConfigFactory::SetPersistedDefaultAudioEndpoint", hr)
}

func getPersistedEndpoint(fac *comVtbl, slot uintptr, pid uint32, flow DataFlow, role Role) (string, error) {
	var hs uintptr
	hr, _, _ := syscall.SyscallN(fac.vtbl[slot], uintptr(unsafe.Pointer(fac)), uintptr(pid), uintptr(flow), uintptr(role), uintptr(unsafe.Pointer(&hs)))
	if err := hrErr("IAudioPolicyConfigFactory::GetPersistedDefaultAudioEndpoint", hr); err != nil {
		return "", err
	}
	if hs == 0 {
		return "", nil
	}
	defer deleteHString(hs)
	var length uint32
	ptr, _, _ := procWindowsGetStringRaw.Call(hs, uintptr(unsafe.Pointer(&length)))
	if ptr == 0 || length == 0 {
		return "", nil
	}
	slice := make([]uint16, length)
	_, _, _ = procRtlMoveMemory.Call(uintptr(unsafe.Pointer(&slice[0])), ptr, uintptr(length)*2)
	return parsePolicyEndpointID(windows.UTF16ToString(slice)), nil
}

func newHString(s string) (uintptr, error) {
	u16, err := syscall.UTF16FromString(s)
	if err != nil {
		return 0, err
	}
	var hs uintptr
	hr, _, _ := procWindowsCreateString.Call(uintptr(unsafe.Pointer(&u16[0])), uintptr(len(u16)-1), uintptr(unsafe.Pointer(&hs)))
	if err := hrErr("WindowsCreateString", hr); err != nil {
		return 0, err
	}
	return hs, nil
}

func deleteHString(hs uintptr) {
	if hs != 0 {
		_, _, _ = procWindowsDeleteString.Call(hs)
	}
}

// SaveAppRoutingLedgerState persists applied rules and incomplete status atomically to app_audio_routing.json.
func SaveAppRoutingLedgerState(store *filesafety.JSONStore[AppRoutingLedger], rules []AppAudioRule, incomplete bool) error {
	if store == nil {
		return nil
	}
	return store.Save(AppRoutingLedger{
		SchemaVersion: 1,
		AppliedAt:     time.Now(),
		Incomplete:    incomplete,
		Rules:         rules,
	})
}

// SaveAppRoutingLedger persists completed per-browser audio rules atomically to app_audio_routing.json.
func SaveAppRoutingLedger(store *filesafety.JSONStore[AppRoutingLedger], rules []AppAudioRule) error {
	return SaveAppRoutingLedgerState(store, rules, false)
}
