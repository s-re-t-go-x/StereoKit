package audio

import (
	"errors"
	"path/filepath"
	"slices"
	"testing"
	"unsafe"

	"stereo-kit/internal/filesafety"
)

type fakeCoreAudio struct {
	endpoints       []Endpoint
	defaultRender   [3]string
	defaultCapture  [3]string
	failRole        Role
	failStep        int
	setDefaultCalls int
	visibilityCalls map[string]bool
	exclusive       map[string][2]bool
	denyVisibility  bool
	denyExclusive   bool
}

func newFakeCoreAudio() *fakeCoreAudio {
	return &fakeCoreAudio{
		endpoints: []Endpoint{
			{ID: "phys-out", FriendlyName: "Speakers (Realtek)", Flow: FlowRender, Active: true, Category: CategoryPhysical},
			{ID: "phys-in", FriendlyName: "Microphone (USB)", Flow: FlowCapture, Active: true, Category: CategoryPhysical},
			{ID: "vm-vaio-in", FriendlyName: "VoiceMeeter Input (VB-Audio VoiceMeeter VAIO)", Flow: FlowRender, Active: true, Category: CategoryVMBananaCore},
			{ID: "vm-aux-in", FriendlyName: "VoiceMeeter Aux Input (VB-Audio VoiceMeeter AUX VAIO)", Flow: FlowRender, Active: true, Category: CategoryVMBananaCore},
			{ID: "vm-b1", FriendlyName: "VoiceMeeter Out B1 (VB-Audio VoiceMeeter VAIO)", Flow: FlowCapture, Active: true, Category: CategoryVMBananaCore},
			{ID: "vm-b2", FriendlyName: "VoiceMeeter Out B2 (VB-Audio VoiceMeeter AUX VAIO)", Flow: FlowCapture, Active: true, Category: CategoryVMBananaCore},
			{ID: "vm-b3", FriendlyName: "VoiceMeeter Out B3 (VB-Audio VoiceMeeter VAIO3)", Flow: FlowCapture, Active: true, Category: CategoryVMBananaUnreachable},
			{ID: "cable-in", FriendlyName: "CABLE Input (VB-Audio Virtual Cable)", Flow: FlowRender, Active: true, Category: CategoryVBCable},
			{ID: "cable-out", FriendlyName: "CABLE Output (VB-Audio Virtual Cable)", Flow: FlowCapture, Active: true, Category: CategoryVBCable},
			{ID: "line1-in", FriendlyName: "Line 1 (Virtual Audio Cable)", Flow: FlowRender, Active: true, Category: CategoryVACLine1},
			{ID: "line1-out", FriendlyName: "Line 1 (Virtual Audio Cable)", Flow: FlowCapture, Active: true, Category: CategoryVACLine1},
		},
		defaultRender:   [3]string{"phys-out", "phys-out", "phys-out"},
		defaultCapture:  [3]string{"phys-in", "phys-in", "phys-in"},
		failRole:        99,
		visibilityCalls: map[string]bool{},
		exclusive:       map[string][2]bool{"phys-out": {true, true}},
	}
}

func (f *fakeCoreAudio) ListEndpoints(flow DataFlow, includeDisabled bool) ([]Endpoint, error) {
	var out []Endpoint
	for _, ep := range f.endpoints {
		if ep.Flow == flow && (includeDisabled || ep.Active) {
			out = append(out, ep)
		}
	}
	return out, nil
}

func (f *fakeCoreAudio) GetDefaultEndpoint(flow DataFlow, role Role) (Endpoint, error) {
	id := f.defaultRender[role]
	if flow == FlowCapture {
		id = f.defaultCapture[role]
	}
	for _, ep := range f.endpoints {
		if ep.ID == id {
			return ep, nil
		}
	}
	return Endpoint{}, errors.New("not found")
}

func (f *fakeCoreAudio) SetDefaultEndpoint(endpointID string, role Role) error {
	f.setDefaultCalls++
	if f.failStep > 0 && f.setDefaultCalls == f.failStep {
		return errors.New("simulated failure")
	}
	for _, ep := range f.endpoints {
		if ep.ID == endpointID {
			if ep.Flow == FlowRender {
				f.defaultRender[role] = endpointID
			} else {
				f.defaultCapture[role] = endpointID
			}
			return nil
		}
	}
	return errors.New("unknown endpoint")
}

func (f *fakeCoreAudio) SetEndpointVisibility(endpointID string, visible bool) error {
	if f.denyVisibility {
		return ErrAccessDenied
	}
	f.visibilityCalls[endpointID] = visible
	for i := range f.endpoints {
		if f.endpoints[i].ID == endpointID {
			f.endpoints[i].Active = visible
		}
	}
	return nil
}

func (f *fakeCoreAudio) GetExclusiveMode(endpointID string) (bool, bool, error) {
	v, ok := f.exclusive[endpointID]
	if !ok {
		return true, true, nil
	}
	return v[0], v[1], nil
}

func (f *fakeCoreAudio) SetExclusiveMode(endpointID string, allow, priority bool) error {
	if f.denyExclusive {
		return ErrAccessDenied
	}
	f.exclusive[endpointID] = [2]bool{allow, priority}
	return nil
}

func TestPropVariantSize24Bytes(t *testing.T) {
	if got := unsafe.Sizeof(propVariant{}); got != 24 {
		t.Fatalf("PROPVARIANT size = %d bytes, want 24", got)
	}
}

func TestAlignDefaultsAmbiguityAndRollback(t *testing.T) {
	f := newFakeCoreAudio()
	// Success path: aligns all 3 roles.
	if err := AlignDefaultEndpoints(f, f); err != nil {
		t.Fatalf("AlignDefaultEndpoints: %v", err)
	}
	for _, role := range AllRoles {
		if f.defaultRender[role] != "vm-vaio-in" || f.defaultCapture[role] != "vm-b1" {
			t.Fatalf("role %d not aligned: render=%s capture=%s", role, f.defaultRender[role], f.defaultCapture[role])
		}
	}

	// Failure mid-way triggers rollback to phys-out / phys-in.
	f2 := newFakeCoreAudio()
	f2.failStep = 3
	if err := AlignDefaultEndpoints(f2, f2); err == nil {
		t.Fatal("expected rollback error")
	}
	for _, role := range AllRoles {
		if f2.defaultRender[role] != "phys-out" || f2.defaultCapture[role] != "phys-in" {
			t.Fatalf("role %d not rolled back: render=%s capture=%s", role, f2.defaultRender[role], f2.defaultCapture[role])
		}
	}

	// Duplicate friendly name ambiguity aborts cleanly.
	f3 := newFakeCoreAudio()
	f3.endpoints = append(f3.endpoints, Endpoint{
		ID: "vm-vaio-dup", FriendlyName: "VoiceMeeter Input (Duplicate)", Flow: FlowRender, Active: true, Category: CategoryVMBananaCore,
	})
	if err := AlignDefaultEndpoints(f3, f3); err == nil {
		t.Fatal("expected ambiguity abort")
	}
}

func TestVisibilityWhitelistAndPotatoLockAndExclusive(t *testing.T) {
	f := newFakeCoreAudio()
	dir := t.TempDir()
	visLedger := &filesafety.JSONStore[DisabledEndpointsLedger]{Path: filepath.Join(dir, "disabled.json")}
	exLedger := &filesafety.JSONStore[ExclusiveModeLedger]{Path: filepath.Join(dir, "exclusive.json")}

	// Potato safe lock blocks disabling.
	if err := DisableUnreachableEndpoints(f, f, visLedger, true, []string{"vm-b3"}); err == nil {
		t.Fatal("Potato lock must block disabling")
	}

	// Whitelist protects physical/VB-CABLE/VAC/BananaCore.
	for _, protected := range []string{"phys-out", "phys-in", "vm-vaio-in", "vm-b1", "cable-in", "line1-in"} {
		if err := DisableUnreachableEndpoints(f, f, visLedger, false, []string{protected}); err == nil {
			t.Fatalf("expected protection error for %s", protected)
		}
	}

	// Allowed unreachable endpoint disables and restores via ledger.
	if err := DisableUnreachableEndpoints(f, f, visLedger, false, []string{"vm-b3"}); err != nil {
		t.Fatalf("disable vm-b3: %v", err)
	}
	if f.visibilityCalls["vm-b3"] != false {
		t.Fatal("expected vm-b3 disabled")
	}
	if err := RestoreDisabledEndpoints(f, visLedger); err != nil {
		t.Fatalf("restore vm-b3: %v", err)
	}
	if f.visibilityCalls["vm-b3"] != true {
		t.Fatal("expected vm-b3 restored")
	}

	// Exclusive mode rejects virtual endpoints and restores A1 properly.
	if err := DisableA1ExclusiveMode(f, f, exLedger, "vm-vaio-in"); err == nil {
		t.Fatal("expected exclusive mode rejection for virtual endpoint")
	}
	if err := DisableA1ExclusiveMode(f, f, exLedger, "phys-out"); err != nil {
		t.Fatalf("disable A1 exclusive: %v", err)
	}
	if f.exclusive["phys-out"] != ([2]bool{false, false}) {
		t.Fatalf("unexpected exclusive flags: %+v", f.exclusive["phys-out"])
	}
	if err := RestoreA1ExclusiveMode(f, exLedger, "phys-out"); err != nil {
		t.Fatalf("restore A1 exclusive: %v", err)
	}
	if f.exclusive["phys-out"] != ([2]bool{true, true}) {
		t.Fatalf("exclusive flags not restored: %+v", f.exclusive["phys-out"])
	}
}

func TestAppRoutingAutoAssignSwapAndPhysicalIsolation(t *testing.T) {
	cands := []BrowserCandidate{
		{ID: "chrome", DisplayName: "Google Chrome", ExePath: `C:\Chrome\chrome.exe`},
		{ID: "edge", DisplayName: "Microsoft Edge", ExePath: `C:\Edge\msedge.exe`},
		{ID: "vivaldi", DisplayName: "Vivaldi", ExePath: `C:\Vivaldi\vivaldi.exe`},
		{ID: "custom-1", DisplayName: "Portable Iron", ExePath: `D:\Portable\iron.exe`},
		{ID: "custom-dup", DisplayName: "Chrome Dup", ExePath: `c:\chrome\chrome.exe`},
	}

	// Edge isolated to physical A1; Vivaldi & Portable Iron fill empty cable/line1 slots; dup exe ignored.
	plan := AutoAssignBrowsers(cands, []string{"edge"})
	if plan.Slots[SlotVAIO] != "chrome" || plan.Slots[SlotAUX] != "vivaldi" || plan.Slots[SlotCABLE] != "custom-1" || plan.Slots[SlotLine1] != "" {
		t.Fatalf("unexpected auto-assign slots: %+v", plan.Slots)
	}

	// Assign chrome into cable -> swaps with custom-1.
	swapped := AssignSlot(plan, cands, SlotCABLE, "chrome")
	if swapped.Slots[SlotCABLE] != "chrome" || swapped.Slots[SlotVAIO] != "custom-1" {
		t.Fatalf("expected swap on collision, got %+v", swapped.Slots)
	}

	// Build rules with physical microphone bound and with missing physical mic warning.
	f := newFakeCoreAudio()
	rules, warns, err := BuildAppAudioRules(plan, cands, f.endpoints, "phys-out", "phys-in")
	if err != nil || len(warns) != 0 {
		t.Fatalf("BuildAppAudioRules err=%v warns=%v", err, warns)
	}
	var edgeRule AppAudioRule
	for _, r := range rules {
		if r.BrowserID == "edge" {
			edgeRule = r
		}
	}
	if edgeRule.PlaybackID != "phys-out" || edgeRule.RecordingID != "phys-in" {
		t.Fatalf("unexpected isolated edge rule: %+v", edgeRule)
	}

	_, warnsNoMic, err := BuildAppAudioRules(plan, cands, f.endpoints, "phys-out", "")
	if err != nil || len(warnsNoMic) != 1 {
		t.Fatalf("expected 1 no-mic warning, got err=%v warns=%v", err, warnsNoMic)
	}
}

func TestCaptureDefaultEndpointsPerDirectionAlignment(t *testing.T) {
	f := newFakeCoreAudio()
	// Set Render defaults to VoiceMeeter Aux Input (same CategoryVMBananaCore, wrong channel!).
	f.defaultRender = [3]string{"vm-aux-in", "vm-aux-in", "vm-aux-in"}
	f.defaultCapture = [3]string{"vm-b1", "vm-b1", "vm-b1"}

	allR, _ := f.ListEndpoints(FlowRender, false)
	allC, _ := f.ListEndpoints(FlowCapture, false)
	got := CaptureDefaultEndpoints(f, allR, allC)

	if got.RenderAlignedToBanana {
		t.Fatal("expected RenderAlignedToBanana=false when default is VoiceMeeter Aux Input")
	}
	if !got.CaptureAlignedToBanana {
		t.Fatal("expected CaptureAlignedToBanana=true when all 3 capture roles are Out B1")
	}
	if got.AlignedToBanana {
		t.Fatal("expected AlignedToBanana=false when render is on Aux Input")
	}

	// Switch all 3 render roles to VoiceMeeter Input -> both directions become aligned.
	f.defaultRender = [3]string{"vm-vaio-in", "vm-vaio-in", "vm-vaio-in"}
	got2 := CaptureDefaultEndpoints(f, allR, allC)
	if !got2.RenderAlignedToBanana || !got2.CaptureAlignedToBanana || !got2.AlignedToBanana {
		t.Fatalf("expected full alignment when render=VAIO & capture=Out B1, got %+v", got2)
	}
}

func TestPolicyEndpointIDFormatting(t *testing.T) {
	rawRender := "{0.0.0.00000000}.{ec293ee6-ed7d-4f33-9bcf-70f064f8ab6d}"
	wantRender := `\\?\SWD#MMDEVAPI#{0.0.0.00000000}.{ec293ee6-ed7d-4f33-9bcf-70f064f8ab6d}#{e6327cad-dcec-4949-ae8a-991e976a79d2}`
	if got := formatPolicyEndpointID(FlowRender, rawRender); got != wantRender {
		t.Fatalf("formatPolicyEndpointID(Render) = %q, want %q", got, wantRender)
	}
	if got := formatPolicyEndpointID(FlowRender, wantRender); got != wantRender {
		t.Fatalf("formatPolicyEndpointID idempotent = %q, want %q", got, wantRender)
	}
	if got := parsePolicyEndpointID(wantRender); got != rawRender {
		t.Fatalf("parsePolicyEndpointID(Render) = %q, want %q", got, rawRender)
	}

	rawCapture := "{0.0.1.00000000}.{d73c39e5-f81c-4ea9-a79a-92b4283ebbfd}"
	wantCapture := `\\?\SWD#MMDEVAPI#{0.0.1.00000000}.{d73c39e5-f81c-4ea9-a79a-92b4283ebbfd}#{2eef81be-33fa-4800-9670-1cd474972c3f}`
	if got := formatPolicyEndpointID(FlowCapture, rawCapture); got != wantCapture {
		t.Fatalf("formatPolicyEndpointID(Capture) = %q, want %q", got, wantCapture)
	}
	if got := parsePolicyEndpointID(wantCapture); got != rawCapture {
		t.Fatalf("parsePolicyEndpointID(Capture) = %q, want %q", got, rawCapture)
	}

	if got := formatPolicyEndpointID(FlowRender, ""); got != "" {
		t.Fatalf("expected empty string, got %q", got)
	}
	if got := parsePolicyEndpointID(""); got != "" {
		t.Fatalf("expected empty string, got %q", got)
	}
}

func TestSaveAppRoutingLedgerPopulatesAppliedAt(t *testing.T) {
	store := &filesafety.JSONStore[AppRoutingLedger]{Path: filepath.Join(t.TempDir(), "app_audio_routing.json")}
	rules := []AppAudioRule{{BrowserID: "chrome", ExePath: `C:\Chrome\chrome.exe`, Slot: SlotVAIO, PlaybackID: "vm-vaio", RecordingID: "vm-b1"}}
	if err := SaveAppRoutingLedgerState(store, rules, true); err != nil {
		t.Fatalf("SaveAppRoutingLedgerState: %v", err)
	}
	ledInc, err := store.Load()
	if err != nil || !ledInc.Incomplete {
		t.Fatalf("expected Incomplete=true persisted, err=%v led=%+v", err, ledInc)
	}
	if err := SaveAppRoutingLedger(store, rules); err != nil {
		t.Fatalf("SaveAppRoutingLedger: %v", err)
	}
	led, err := store.Load()
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if led.AppliedAt.IsZero() || led.Incomplete {
		t.Fatalf("expected AppliedAt non-zero and Incomplete=false, got %+v", led)
	}
	if len(led.Rules) != 1 || led.Rules[0].BrowserID != "chrome" {
		t.Fatalf("unexpected rules: %+v", led.Rules)
	}
}

func TestResolveFallbackCaptureRanking(t *testing.T) {
	captures := []Endpoint{
		{ID: "vm-b1", FriendlyName: "2- Voicemeeter Out B1 (VB-Audio Voicemeeter VAIO)", Flow: FlowCapture, Active: true, Category: CategoryVMBananaCore},
		{ID: "vm-b2", FriendlyName: "Voicemeeter Out B2 (VB-Audio Voicemeeter VAIO)", Flow: FlowCapture, Active: true, Category: CategoryVMBananaCore},
		{ID: "cable-out", FriendlyName: "CABLE Output (VB-Audio Virtual Cable)", Flow: FlowCapture, Active: true, Category: CategoryVBCable},
		{ID: "line1-out", FriendlyName: "Line 1 (Virtual Audio Cable)", Flow: FlowCapture, Active: false, Category: CategoryVACLine1},
		{ID: "phys-in", FriendlyName: "USB Mic", Flow: FlowCapture, Active: true, Category: CategoryPhysical},
	}
	plan := RoutingPlan{
		Slots: map[ChannelSlot]string{
			SlotVAIO:  "chrome",
			SlotAUX:   "edge",
			SlotCABLE: "brave",
			SlotLine1: "iron",
		},
		IsolatedPhysical: []string{"vivaldi"},
	}

	gotChrome := ResolveFallbackCaptureRanking(plan, "chrome", captures)
	wantChrome := []string{
		"2- Voicemeeter Out B1 (VB-Audio Voicemeeter VAIO)",
		"default",
		"Voicemeeter Out B2 (VB-Audio Voicemeeter VAIO)",
		"CABLE Output (VB-Audio Virtual Cable)",
	}
	if !slices.Equal(gotChrome, wantChrome) {
		t.Fatalf("chrome ranking = %v, want %v", gotChrome, wantChrome)
	}

	gotEdge := ResolveFallbackCaptureRanking(plan, "edge", captures)
	if len(gotEdge) != 4 || gotEdge[0] != "Voicemeeter Out B2 (VB-Audio Voicemeeter VAIO)" || gotEdge[1] != "default" {
		t.Fatalf("unexpected edge ranking: %v", gotEdge)
	}

	gotBrave := ResolveFallbackCaptureRanking(plan, "brave", captures)
	if len(gotBrave) != 4 || gotBrave[0] != "CABLE Output (VB-Audio Virtual Cable)" || gotBrave[1] != "default" {
		t.Fatalf("unexpected brave ranking: %v", gotBrave)
	}

	if got := ResolveFallbackCaptureRanking(plan, "iron", captures); got != nil {
		t.Fatalf("expected nil for inactive Line 1 capture endpoint, got %v", got)
	}
	if got := ResolveFallbackCaptureRanking(plan, "vivaldi", captures); got != nil {
		t.Fatalf("expected nil for isolated physical browser, got %v", got)
	}
	if got := ResolveFallbackCaptureRanking(plan, "whale", captures); got != nil {
		t.Fatalf("expected nil for unassigned browser, got %v", got)
	}
}
