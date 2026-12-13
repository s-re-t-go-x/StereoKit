package app

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"stereo-kit/internal/audio"
	"stereo-kit/internal/browser"
	"stereo-kit/internal/driver"
	"stereo-kit/internal/filesafety"
	"stereo-kit/internal/review"
	"stereo-kit/internal/startup"
	"stereo-kit/internal/voicemeeter"
)

type fakeAudioEnv struct {
	endpoints      []audio.Endpoint
	defaultR       [3]string
	defaultC       [3]string
	exclusive      map[string][2]bool
	denyVisibility bool
	denyExclusive  bool
	appliedRules   []audio.AppAudioRule
	applyErr       error
	resetErr       error
	resetCalls     [][]audio.AppAudioRule
	disabledCalls  []string
}

func newFakeAudioEnv() *fakeAudioEnv {
	return &fakeAudioEnv{
		endpoints: []audio.Endpoint{
			{ID: "phys-out", FriendlyName: "Realtek Speakers", Flow: audio.FlowRender, Active: true, Category: audio.CategoryPhysical},
			{ID: "phys-in", FriendlyName: "USB Mic", Flow: audio.FlowCapture, Active: true, Category: audio.CategoryPhysical},
			{ID: "vm-vaio", FriendlyName: "VoiceMeeter Input", Flow: audio.FlowRender, Active: true, Category: audio.CategoryVMBananaCore},
			{ID: "vm-aux", FriendlyName: "VoiceMeeter Aux Input", Flow: audio.FlowRender, Active: true, Category: audio.CategoryVMBananaCore},
			{ID: "vm-b1", FriendlyName: "VoiceMeeter Out B1", Flow: audio.FlowCapture, Active: true, Category: audio.CategoryVMBananaCore},
			{ID: "vm-b2", FriendlyName: "VoiceMeeter Out B2", Flow: audio.FlowCapture, Active: true, Category: audio.CategoryVMBananaCore},
			{ID: "vm-b3", FriendlyName: "VoiceMeeter Out B3", Flow: audio.FlowCapture, Active: true, Category: audio.CategoryVMBananaUnreachable},
			{ID: "cable-in", FriendlyName: "CABLE Input", Flow: audio.FlowRender, Active: true, Category: audio.CategoryVBCable},
			{ID: "cable-out", FriendlyName: "CABLE Output", Flow: audio.FlowCapture, Active: true, Category: audio.CategoryVBCable},
			{ID: "line1-in", FriendlyName: "Line 1 (Virtual Audio Cable)", Flow: audio.FlowRender, Active: true, Category: audio.CategoryVACLine1},
			{ID: "line1-out", FriendlyName: "Line 1 (Virtual Audio Cable)", Flow: audio.FlowCapture, Active: true, Category: audio.CategoryVACLine1},
		},
		defaultR:  [3]string{"phys-out", "phys-out", "phys-out"},
		defaultC:  [3]string{"phys-in", "phys-in", "phys-in"},
		exclusive: map[string][2]bool{"phys-out": {true, true}},
	}
}

func (f *fakeAudioEnv) ListEndpoints(flow audio.DataFlow, inc bool) ([]audio.Endpoint, error) {
	var out []audio.Endpoint
	for _, ep := range f.endpoints {
		if ep.Flow == flow && (inc || ep.Active) {
			out = append(out, ep)
		}
	}
	return out, nil
}
func (f *fakeAudioEnv) GetDefaultEndpoint(flow audio.DataFlow, role audio.Role) (audio.Endpoint, error) {
	id := f.defaultR[role]
	if flow == audio.FlowCapture {
		id = f.defaultC[role]
	}
	for _, ep := range f.endpoints {
		if ep.ID == id {
			return ep, nil
		}
	}
	return audio.Endpoint{}, errors.New("not found")
}
func (f *fakeAudioEnv) SetDefaultEndpoint(id string, role audio.Role) error {
	for _, ep := range f.endpoints {
		if ep.ID == id {
			if ep.Flow == audio.FlowRender {
				f.defaultR[role] = id
			} else {
				f.defaultC[role] = id
			}
			return nil
		}
	}
	return errors.New("not found")
}
func (f *fakeAudioEnv) SetEndpointVisibility(id string, vis bool) error {
	if f.denyVisibility {
		return audio.ErrAccessDenied
	}
	f.disabledCalls = append(f.disabledCalls, id)
	for i := range f.endpoints {
		if f.endpoints[i].ID == id {
			f.endpoints[i].Active = vis
		}
	}
	return nil
}
func (f *fakeAudioEnv) GetExclusiveMode(id string) (bool, bool, error) {
	v, ok := f.exclusive[id]
	if !ok {
		return true, true, nil
	}
	return v[0], v[1], nil
}
func (f *fakeAudioEnv) SetExclusiveMode(id string, a, p bool) error {
	if f.denyExclusive {
		return audio.ErrAccessDenied
	}
	f.exclusive[id] = [2]bool{a, p}
	return nil
}
func (f *fakeAudioEnv) GetAppAudioEndpoints(string) (string, string, error) { return "", "", nil }
func (f *fakeAudioEnv) ApplyRoutingPlan(rules []audio.AppAudioRule) error {
	if f.applyErr != nil {
		return f.applyErr
	}
	f.appliedRules = rules
	return nil
}
func (f *fakeAudioEnv) ResetRoutingPlan(rules []audio.AppAudioRule) error {
	cp := make([]audio.AppAudioRule, len(rules))
	copy(cp, rules)
	f.resetCalls = append(f.resetCalls, cp)
	if f.resetErr != nil {
		return f.resetErr
	}
	f.appliedRules = nil
	return nil
}

type fakeVMRemote struct{}

func (fakeVMRemote) Login() error                                                  { return nil }
func (fakeVMRemote) Logout()                                                       {}
func (fakeVMRemote) IsParametersDirty() (bool, error)                              { return false, nil }
func (fakeVMRemote) SetFloat(string, float32) error                                { return nil }
func (fakeVMRemote) SetStringW(string, string) error                               { return nil }
func (fakeVMRemote) GetFloat(string) (float32, error)                              { return 0, nil }
func (fakeVMRemote) ShowWindow() error                                             { return nil }
func (fakeVMRemote) Shutdown() error                                               { return nil }
func (fakeVMRemote) Restart() error                                                { return nil }
func (fakeVMRemote) LoadAndVerify(string, map[string]float32, time.Duration) error { return nil }

type fakeVMReg struct{ path string }

func (f *fakeVMReg) SetBananaStartupAndDefaults(p string) error { f.path = p; return nil }

func TestCoordinatorPendingRebootAndQuickSetupMergedUAC(t *testing.T) {
	root := t.TempDir()
	fa := newFakeAudioEnv()
	fa.denyVisibility = true
	fa.denyExclusive = true
	// Simulate VAC Line 1 driver installed via SetupAPI but endpoint missing -> InstalledPendingReboot!
	fa.endpoints = fa.endpoints[:len(fa.endpoints)-2]

	var uacBatches []audio.AudioPolicyBatch
	coord := NewCoordinator(Deps{
		Paths:    filesafety.NewPaths(filepath.Join(root, "app"), filepath.Join(root, "docs")),
		Enum:     fa,
		Policy:   fa,
		Router:   fa,
		Remote:   fakeVMRemote{},
		Registry: &fakeVMReg{},
		DetectMediaDrivers: func() driver.MediaDetectResult {
			return driver.MediaDetectResult{VBCablePresent: true, VACLitePresent: true}
		},
		DetectEditions: func(string, startup.AutostartState) voicemeeter.EditionState {
			return voicemeeter.EditionState{BananaInstalled: true, BananaRunning: true, BananaExe: `C:\VM\voicemeeterpro_x64.exe`}
		},
		ElevatedAudioBatch: func(b audio.AudioPolicyBatch) error {
			uacBatches = append(uacBatches, b)
			return nil
		},
		OpenReview: func(review.ReviewItemID, review.LaunchContext) error { return nil },
	})

	snap := coord.Refresh()
	if snap.Drivers[driver.DriverVACLite].Readiness != driver.ReadinessInstalledPendingReboot {
		t.Fatalf("expected VAC Lite InstalledPendingReboot, got %v", snap.Drivers[driver.DriverVACLite].Readiness)
	}
	if err := coord.ApplyQuickSetupStep2(); err == nil {
		t.Fatal("Step 2 must be blocked while VAC Lite is InstalledPendingReboot")
	}

	// Restore VAC Line 1 endpoints -> Step 1 Ready -> QuickSetup Step 2 runs & merges exclusive + visibility into ONE UAC batch.
	fa.endpoints = append(fa.endpoints,
		audio.Endpoint{ID: "line1-in", FriendlyName: "Line 1 (Virtual Audio Cable)", Flow: audio.FlowRender, Active: true, Category: audio.CategoryVACLine1},
		audio.Endpoint{ID: "line1-out", FriendlyName: "Line 1 (Virtual Audio Cable)", Flow: audio.FlowCapture, Active: true, Category: audio.CategoryVACLine1},
	)
	coord.Refresh()
	if err := coord.ApplyQuickSetupStep2(); err != nil {
		t.Fatalf("ApplyQuickSetupStep2: %v", err)
	}
	if len(uacBatches) != 1 || len(uacBatches[0].ExclusiveChanges) != 1 || len(uacBatches[0].DisableEndpointIDs) != 1 {
		t.Fatalf("expected 1 merged UAC batch with exclusive+disable, got %+v", uacBatches)
	}
}

func TestCoordinatorCustomBrowserBoundRemove(t *testing.T) {
	root := t.TempDir()
	fakeExe := filepath.Join(root, "CustomChrome", "chrome.exe")
	_ = filesafety.WriteFileAtomic(fakeExe, []byte("exe"), 0o644)

	fa := newFakeAudioEnv()
	coord := NewCoordinator(Deps{
		Paths:  filesafety.NewPaths(filepath.Join(root, "app"), filepath.Join(root, "docs")),
		Enum:   fa,
		Policy: fa,
		Router: fa,
		DetectMediaDrivers: func() driver.MediaDetectResult {
			return driver.MediaDetectResult{}
		},
		DetectEditions: func(string, startup.AutostartState) voicemeeter.EditionState {
			return voicemeeter.EditionState{}
		},
	})
	coord.Refresh()

	rec, err := coord.AddCustomBrowser(browser.CustomBrowserDraft{
		Name:        "MyPortable",
		ExePath:     fakeExe,
		UserDataDir: filepath.Join(root, "CustomChrome", "User Data"),
	})
	if err != nil {
		t.Fatalf("AddCustomBrowser: %v", err)
	}

	coord.SetRoutingSlot(audio.SlotCABLE, rec.ID)
	if !coord.IsBrowserBoundToAudio(rec.ID) {
		t.Fatal("expected custom browser to be reported as bound to audio slot")
	}

	if err := coord.RemoveCustomBrowser(rec.ID); err != nil {
		t.Fatalf("RemoveCustomBrowser: %v", err)
	}
	if coord.IsBrowserBoundToAudio(rec.ID) {
		t.Fatal("expected custom browser unbound after RemoveCustomBrowser")
	}
}

func TestCoordinatorNamingExportDiagnosticsAndExitCodes(t *testing.T) {
	root := t.TempDir()
	fa := newFakeAudioEnv()
	coord := NewCoordinator(Deps{
		Paths:  filesafety.NewPaths(filepath.Join(root, "app"), filepath.Join(root, "docs")),
		Enum:   fa,
		Policy: fa,
		Router: fa,
		DetectMediaDrivers: func() driver.MediaDetectResult {
			return driver.MediaDetectResult{VBCablePresent: true, VACLitePresent: true}
		},
		DetectEditions: func(string, startup.AutostartState) voicemeeter.EditionState {
			return voicemeeter.EditionState{BananaInstalled: true, BananaRunning: true, BananaExe: `C:\VM\voicemeeterpro_x64.exe`}
		},
	})
	coord.Refresh()

	coord.SetCloneNaming("StereoNode-", "立体分身", 5)
	coord.SetCloneOptions(false, false)
	coord.SetAllCloneChecked(false)
	_, draft, _ := coord.State()
	if draft.DirPrefix != "StereoNode-" || draft.DisplayPrefix != "立体分身" || draft.StartIndex != 5 || draft.SkipExisting || draft.CleanClientID {
		t.Fatalf("unexpected draft after naming/options update: %+v", draft)
	}

	outXML := filepath.Join(root, "export_test.xml")
	if err := coord.ExportStereoXML(outXML); err != nil {
		t.Fatalf("ExportStereoXML: %v", err)
	}
	raw, err := os.ReadFile(outXML)
	if err != nil || !strings.Contains(string(raw), "VoiceMeeter") {
		t.Fatalf("exported XML missing VoiceMeeter content: err=%v len=%d", err, len(raw))
	}

	diag := coord.FormatAudioDiagnostics()
	if !strings.Contains(diag, "VoiceMeeter Out B3") || !strings.Contains(diag, "Realtek Speakers") {
		t.Fatalf("diagnostics report missing expected endpoints:\n%s", diag)
	}

	for code, wantSub := range map[uint32]string{
		ElevatedExitInvalidArgs:      "exitCode=2",
		ElevatedExitPotatoBlocked:    "Potato",
		ElevatedExitWhitelistBlocked: "白名单",
		ElevatedExitAudioFailed:      "Core Audio",
		ElevatedExitDriverFailed:     "驱动安装",
		99:                           "exitCode=99",
	} {
		if got := DescribeElevatedExitCode(code); !strings.Contains(got, wantSub) {
			t.Fatalf("DescribeElevatedExitCode(%d) = %q, want substring %q", code, got, wantSub)
		}
	}
}

func TestManualBananaUpgradeFallback(t *testing.T) {
	payload := []byte("mock-banana-zip")
	sum := sha256.Sum256(payload)
	wantSHA := hex.EncodeToString(sum[:])

	manifest := driver.WinGetManifest{
		Version:         "2.1.2.2",
		InstallerURL:    "https://download.vb-audio.com/Download_CABLE/VoicemeeterSetup_v2122.zip",
		InstallerSHA256: wantSHA,
	}

	// Case 1: local version == manifest version -> reports latest without downloading or elevating.
	root1 := t.TempDir()
	downloaded := false
	elevated := false
	coord1 := NewCoordinator(Deps{
		Paths: filesafety.NewPaths(filepath.Join(root1, "app"), filepath.Join(root1, "docs")),
		DetectEditions: func(string, startup.AutostartState) voicemeeter.EditionState {
			return voicemeeter.EditionState{BananaInstalled: true, BananaExe: `C:\VM\voicemeeterpro_x64.exe`}
		},
		RunWinGet: func(context.Context, driver.WinGetMode, func() bool) (driver.WinGetOutcome, error) {
			return driver.WinGetOutcome{
				RawExitCode:    driver.WinGetExitNoInstalledPackage,
				BananaExeFound: true,
			}, errors.New("0x8A150014")
		},
		QueryBananaManifest: func(context.Context) (driver.WinGetManifest, error) {
			return manifest, nil
		},
		ReadExeVersion: func(string) (string, error) {
			return "2.1.2.2", nil
		},
		DownloadFile: func(context.Context, string, string) error {
			downloaded = true
			return nil
		},
		ElevatedDriverInstall: func(driver.DriverID, string, string) error {
			elevated = true
			return nil
		},
	})
	if err := coord1.InstallBananaWinGet(true); err != nil {
		t.Fatalf("InstallBananaWinGet same-version fallback: %v", err)
	}
	if downloaded || elevated {
		t.Fatalf("expected no download/install when already latest (downloaded=%v elevated=%v)", downloaded, elevated)
	}
	_, _, logs1 := coord1.State()
	foundLatest := false
	for _, entry := range logs1 {
		if strings.Contains(entry.ShortSummary, "已为最新版本") {
			foundLatest = true
		}
	}
	if !foundLatest {
		t.Fatalf("expected 已为最新版本 log entry, got %+v", logs1)
	}

	// Case 2: local version < manifest version -> downloads, checks SHA-256, and invokes elevated install.
	root2 := t.TempDir()
	var gotDriver driver.DriverID
	var gotSHA string
	coord2 := NewCoordinator(Deps{
		Paths: filesafety.NewPaths(filepath.Join(root2, "app"), filepath.Join(root2, "docs")),
		DetectEditions: func(string, startup.AutostartState) voicemeeter.EditionState {
			return voicemeeter.EditionState{BananaInstalled: true, BananaExe: `C:\VM\voicemeeterpro_x64.exe`}
		},
		RunWinGet: func(context.Context, driver.WinGetMode, func() bool) (driver.WinGetOutcome, error) {
			return driver.WinGetOutcome{
				RawExitCode:    driver.WinGetExitNoInstalledPackage,
				BananaExeFound: true,
			}, errors.New("0x8A150014")
		},
		QueryBananaManifest: func(context.Context) (driver.WinGetManifest, error) {
			return manifest, nil
		},
		ReadExeVersion: func(string) (string, error) {
			return "2.1.1.9", nil
		},
		DownloadFile: func(_ context.Context, _ string, dest string) error {
			if err := os.MkdirAll(filepath.Dir(dest), 0o755); err != nil {
				return err
			}
			return os.WriteFile(dest, payload, 0o644)
		},
		ElevatedDriverInstall: func(id driver.DriverID, _ string, sha string) error {
			gotDriver = id
			gotSHA = sha
			return nil
		},
	})
	if err := coord2.InstallBananaWinGet(true); err != nil {
		t.Fatalf("InstallBananaWinGet upgrade fallback: %v", err)
	}
	if gotDriver != driver.DriverBanana || gotSHA != wantSHA {
		t.Fatalf("unexpected elevated install call: driver=%s sha=%s want=%s", gotDriver, gotSHA, wantSHA)
	}
}

func TestRefreshPreservesPreCapturedPhysicalDefaultsWhenAligned(t *testing.T) {
	root := t.TempDir()
	fa := newFakeAudioEnv()
	fa.endpoints = append([]audio.Endpoint{
		{ID: "phys-out-1", FriendlyName: "Display Audio", Flow: audio.FlowRender, Active: true, Category: audio.CategoryPhysical},
		{ID: "phys-out-2", FriendlyName: "Headphones", Flow: audio.FlowRender, Active: true, Category: audio.CategoryPhysical},
		{ID: "phys-in-1", FriendlyName: "Webcam Mic", Flow: audio.FlowCapture, Active: true, Category: audio.CategoryPhysical},
		{ID: "phys-in-2", FriendlyName: "Desk Mic", Flow: audio.FlowCapture, Active: true, Category: audio.CategoryPhysical},
	}, fa.endpoints[2:]...)
	fa.defaultR = [3]string{"phys-out-2", "phys-out-2", "phys-out-2"}
	fa.defaultC = [3]string{"phys-in-2", "phys-in-2", "phys-in-2"}

	coord := NewCoordinator(Deps{
		Paths:  filesafety.NewPaths(filepath.Join(root, "app"), filepath.Join(root, "docs")),
		Enum:   fa,
		Policy: fa,
		Router: fa,
		Remote: fakeVMRemote{},
	})

	snap1 := coord.Refresh()
	if snap1.DefaultAudio.PreCapturedPhysicalOut == nil || snap1.DefaultAudio.PreCapturedPhysicalOut.ID != "phys-out-2" {
		t.Fatalf("expected initial pre-captured out phys-out-2, got %+v", snap1.DefaultAudio.PreCapturedPhysicalOut)
	}
	if snap1.DefaultAudio.PreCapturedPhysicalIn == nil || snap1.DefaultAudio.PreCapturedPhysicalIn.ID != "phys-in-2" {
		t.Fatalf("expected initial pre-captured in phys-in-2, got %+v", snap1.DefaultAudio.PreCapturedPhysicalIn)
	}

	// Switch defaults to Banana; subsequent Refresh must NOT overwrite pinned physical devices with index 0.
	fa.defaultR = [3]string{"vm-vaio", "vm-vaio", "vm-vaio"}
	fa.defaultC = [3]string{"vm-b1", "vm-b1", "vm-b1"}
	snap2 := coord.Refresh()
	if !snap2.DefaultAudio.AlignedToBanana {
		t.Fatal("expected AlignedToBanana=true")
	}
	if snap2.DefaultAudio.PreCapturedPhysicalOut == nil || snap2.DefaultAudio.PreCapturedPhysicalOut.ID != "phys-out-2" {
		t.Fatalf("expected sticky pre-captured out phys-out-2 after alignment, got %+v", snap2.DefaultAudio.PreCapturedPhysicalOut)
	}
	if snap2.DefaultAudio.PreCapturedPhysicalIn == nil || snap2.DefaultAudio.PreCapturedPhysicalIn.ID != "phys-in-2" {
		t.Fatalf("expected sticky pre-captured in phys-in-2 after alignment, got %+v", snap2.DefaultAudio.PreCapturedPhysicalIn)
	}
}

type partialResetRouter struct {
	remaining []audio.AppAudioRule
	err       error
}

func (p partialResetRouter) GetAppAudioEndpoints(string) (string, string, error) { return "", "", nil }
func (p partialResetRouter) ApplyRoutingPlan([]audio.AppAudioRule) error         { return nil }
func (p partialResetRouter) ResetRoutingPlan([]audio.AppAudioRule) error {
	return &audio.PartialResetError{Remaining: p.remaining, Err: p.err}
}

func TestResetRoutingPreservesRemainingLedgerOnPartialFailure(t *testing.T) {
	root := t.TempDir()
	paths := filesafety.NewPaths(filepath.Join(root, "app"), filepath.Join(root, "docs"))
	r1 := audio.AppAudioRule{BrowserID: "chrome", ExePath: `C:\Chrome\chrome.exe`, Slot: audio.SlotVAIO, PlaybackID: "vm-vaio", RecordingID: "vm-b1"}
	r2 := audio.AppAudioRule{BrowserID: "edge", ExePath: `C:\Edge\msedge.exe`, Slot: audio.SlotAUX, PlaybackID: "vm-aux", RecordingID: "vm-b2"}

	rlStore := &filesafety.JSONStore[audio.AppRoutingLedger]{Path: paths.AppAudioRoutingFile}
	if err := audio.SaveAppRoutingLedger(rlStore, []audio.AppAudioRule{r1, r2}); err != nil {
		t.Fatal(err)
	}

	coord := NewCoordinator(Deps{
		Paths:  paths,
		Router: partialResetRouter{remaining: []audio.AppAudioRule{r2}, err: errors.New("edge probe failed")},
	})
	if err := coord.ResetRouting(); err == nil {
		t.Fatal("expected partial reset error")
	}
	led, err := rlStore.Load()
	if err != nil {
		t.Fatal(err)
	}
	if len(led.Rules) != 1 || led.Rules[0].BrowserID != "edge" {
		t.Fatalf("expected only remaining rule preserved in ledger, got %+v", led.Rules)
	}
	snap, draft, _ := coord.State()
	if len(snap.LastAppliedRules) != 1 || snap.LastAppliedRules[0].BrowserID != "edge" || !draft.RoutingPlan.Applied {
		t.Fatalf("expected state updated with remaining rule, got snap=%+v applied=%v", snap.LastAppliedRules, draft.RoutingPlan.Applied)
	}
}

func TestCoordinatorGenerateProfilesFallbackAudioInput(t *testing.T) {
	root := t.TempDir()
	chromeExe := filepath.Join(root, "Chrome", "chrome.exe")
	edgeExe := filepath.Join(root, "Edge", "msedge.exe")
	_ = filesafety.WriteFileAtomic(chromeExe, []byte("exe"), 0o644)
	_ = filesafety.WriteFileAtomic(edgeExe, []byte("exe"), 0o644)
	chromeUD := filepath.Join(root, "ChromeUD")
	edgeUD := filepath.Join(root, "EdgeUD")

	fa := newFakeAudioEnv()
	coord := NewCoordinator(Deps{
		Paths:  filesafety.NewPaths(filepath.Join(root, "app"), filepath.Join(root, "docs")),
		Enum:   fa,
		Policy: fa,
		Router: fa,
		DiscoverBrowsers: func(*filesafety.JSONStore[browser.BrowserRegistryFile]) ([]browser.BrowserEntry, error) {
			return []browser.BrowserEntry{
				{ID: "chrome", DisplayName: "Google Chrome", ShortLabel: "Chrome", ExePath: chromeExe, NormalizedExePath: strings.ToLower(chromeExe), MajorVersion: 150, EffectiveUserDataDir: chromeUD, Installed: true},
				{ID: "edge", DisplayName: "Microsoft Edge", ShortLabel: "Edge", ExePath: edgeExe, NormalizedExePath: strings.ToLower(edgeExe), MajorVersion: 150, EffectiveUserDataDir: edgeUD, Installed: true},
			}, nil
		},
		DetectMediaDrivers: func() driver.MediaDetectResult {
			return driver.MediaDetectResult{VBCablePresent: true, VACLitePresent: true}
		},
		DetectEditions: func(string, startup.AutostartState) voicemeeter.EditionState {
			return voicemeeter.EditionState{BananaInstalled: true, BananaRunning: true}
		},
	})

	coord.Refresh()
	coord.SetAllCloneChecked(true)

	// 1. Routing NOT applied yet -> writes fallback virtual capture ranking + info log.
	res1, err := coord.GenerateProfiles()
	if err != nil || len(res1) != 2 {
		t.Fatalf("GenerateProfiles (unapplied routing): err=%v res=%+v", err, res1)
	}
	cPrefs1, err := os.ReadFile(filepath.Join(chromeUD, "Profile-Stereo01", "Preferences"))
	if err != nil || !strings.Contains(string(cPrefs1), `"VoiceMeeter Out B1"`) {
		t.Fatalf("expected Chrome fallback VoiceMeeter Out B1, err=%v got:\n%s", err, string(cPrefs1))
	}
	ePrefs1, err := os.ReadFile(filepath.Join(edgeUD, "Profile-Stereo01", "Preferences"))
	if err != nil || !strings.Contains(string(ePrefs1), `"VoiceMeeter Out B2"`) {
		t.Fatalf("expected Edge fallback VoiceMeeter Out B2, err=%v got:\n%s", err, string(ePrefs1))
	}

	fallbackLogCount := 0
	for _, l := range coord.Logs().Entries() {
		if strings.Contains(l.ShortSummary, "虚拟麦克风兜底") {
			fallbackLogCount++
		}
	}
	if fallbackLogCount != 1 {
		t.Fatalf("expected 1 fallback info log, got %d", fallbackLogCount)
	}

	// 2. Once routing IS applied, generating Profile-Stereo02 must leave media.audio_input clean.
	if err := coord.ApplyRouting(); err != nil {
		t.Fatalf("ApplyRouting: %v", err)
	}
	coord.SetCloneNaming("Profile-Stereo", "立体音", 2)
	res2, err := coord.GenerateProfiles()
	if err != nil || len(res2) != 2 {
		t.Fatalf("GenerateProfiles (applied routing): err=%v res=%+v", err, res2)
	}
	cPrefs2, err := os.ReadFile(filepath.Join(chromeUD, "Profile-Stereo02", "Preferences"))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(cPrefs2), "audio_input") || strings.Contains(string(cPrefs2), "user_preference_ranking") {
		t.Fatalf("expected no fallback audio_input once routing is applied, got:\n%s", string(cPrefs2))
	}
}

func TestCoordinatorLaunchLastCloneResults(t *testing.T) {
	root := t.TempDir()
	chromeExe := filepath.Join(root, "Chrome", "chrome.exe")
	edgeExe := filepath.Join(root, "Edge", "msedge.exe")
	customExe := filepath.Join(root, "Custom", "custom.exe")
	brokenExe := filepath.Join(root, "Broken", "broken.exe")
	for _, p := range []string{chromeExe, edgeExe, customExe, brokenExe} {
		_ = filesafety.WriteFileAtomic(p, []byte("exe"), 0o644)
	}
	chromeUD := filepath.Join(root, "ChromeUD")
	edgeUD := filepath.Join(root, "EdgeUD")
	customUD := filepath.Join(root, "CustomUD")
	// Pre-create CustomUD/Profile-Stereo01 so GenerateProfiles marks it Skipped: true.
	if err := os.MkdirAll(filepath.Join(customUD, "Profile-Stereo01"), 0o755); err != nil {
		t.Fatal(err)
	}

	type firstRegCall struct {
		exe string
		dir string
		ud  string
	}
	type standaloneCall struct {
		exe string
		ud  string
	}
	var regCalls []firstRegCall
	var standaloneCalls []standaloneCall
	failChrome := true

	fa := newFakeAudioEnv()
	coord := NewCoordinator(Deps{
		Paths:  filesafety.NewPaths(filepath.Join(root, "app"), filepath.Join(root, "docs")),
		Enum:   fa,
		Policy: fa,
		Router: fa,
		DiscoverBrowsers: func(*filesafety.JSONStore[browser.BrowserRegistryFile]) ([]browser.BrowserEntry, error) {
			return []browser.BrowserEntry{
				{ID: "edge", DisplayName: "Microsoft Edge", ShortLabel: "Edge", ExePath: edgeExe, NormalizedExePath: strings.ToLower(edgeExe), MajorVersion: 150, EffectiveUserDataDir: edgeUD, Installed: true},
				{ID: "chrome", DisplayName: "Google Chrome", ShortLabel: "Chrome", ExePath: chromeExe, NormalizedExePath: strings.ToLower(chromeExe), MajorVersion: 150, EffectiveUserDataDir: chromeUD, Installed: true},
				{ID: "custom-1", DisplayName: "CustomBrowser", ShortLabel: "Custom", ExePath: customExe, NormalizedExePath: strings.ToLower(customExe), MajorVersion: 150, EffectiveUserDataDir: customUD, Installed: true, IsCustom: true},
				{ID: "broken", DisplayName: "BrokenBrowser", ShortLabel: "Broken", ExePath: brokenExe, NormalizedExePath: strings.ToLower(brokenExe), MajorVersion: 150, EffectiveUserDataDir: "", Installed: true},
			}, nil
		},
		FindProcessesByExe: func(exe string) ([]voicemeeter.ProcessMatch, error) {
			// chrome & custom-1 are running; edge (closed) registers straight into Local State.
			if exe == chromeExe || exe == customExe {
				return []voicemeeter.ProcessMatch{{PID: 1234, ExePath: exe}}, nil
			}
			return nil, nil
		},
		DetectMediaDrivers: func() driver.MediaDetectResult {
			return driver.MediaDetectResult{VBCablePresent: true, VACLitePresent: true}
		},
		DetectEditions: func(string, startup.AutostartState) voicemeeter.EditionState {
			return voicemeeter.EditionState{BananaInstalled: true, BananaRunning: true}
		},
		LaunchBrowserFirstRegister: func(exePath, profileDirName, userDataDir string) error {
			regCalls = append(regCalls, firstRegCall{exe: exePath, dir: profileDirName, ud: userDataDir})
			if failChrome && exePath == chromeExe {
				return errors.New("simulated launch failure")
			}
			return nil
		},
		LaunchBrowserStandalone: func(exePath, userDataDir string) error {
			standaloneCalls = append(standaloneCalls, standaloneCall{exe: exePath, ud: userDataDir})
			return nil
		},
	})

	coord.Refresh()
	coord.SetQuickCloneCount(99)
	_, draftAfterCap, _ := coord.State()
	if draftAfterCap.CloneCount != browser.MaxCloneCountPerBrowser {
		t.Fatalf("CloneCount after SetQuickCloneCount(99) = %d, want %d", draftAfterCap.CloneCount, browser.MaxCloneCountPerBrowser)
	}

	coord.SetCloneItem(browser.BrowserCloneItem{BrowserID: "edge", Checked: true, Source: browser.SourceBuiltin, Count: 2})
	coord.SetCloneItem(browser.BrowserCloneItem{BrowserID: "chrome", Checked: true, Source: browser.SourceBuiltin, Count: 3})
	coord.SetCloneItem(browser.BrowserCloneItem{BrowserID: "custom-1", Checked: true, Source: browser.SourceBuiltin, Count: 2})
	coord.SetCloneItem(browser.BrowserCloneItem{BrowserID: "broken", Checked: true, Source: browser.SourceBuiltin, Count: 1})

	res, err := coord.GenerateProfiles()
	if err != nil {
		t.Fatalf("GenerateProfiles: err=%v res=%+v", err, res)
	}
	if len(res) != 8 {
		t.Fatalf("expected 8 result items (2 edge + 3 chrome + 2 custom + 1 broken), got %+v", res)
	}

	// Verify closed edge wrote Local State while running chrome left Local State absent.
	edgeLS, err := os.ReadFile(filepath.Join(edgeUD, "Local State"))
	if err != nil {
		t.Fatalf("expected closed edge Local State written: %v", err)
	}
	if !strings.Contains(string(edgeLS), `"Profile-Stereo01"`) || !strings.Contains(string(edgeLS), `"Profile-Stereo02"`) {
		t.Fatalf("expected both edge profiles in Local State, got:\n%s", string(edgeLS))
	}
	if _, err := os.Stat(filepath.Join(chromeUD, "Local State")); !os.IsNotExist(err) {
		t.Fatalf("expected running chrome Local State untouched, stat err=%v", err)
	}

	for _, r := range res {
		switch r.BrowserID {
		case "edge":
			if r.LocalStateStatus != browser.LocalStateRegWritten {
				t.Fatalf("edge status = %q, want %q", r.LocalStateStatus, browser.LocalStateRegWritten)
			}
		case "chrome", "custom-1":
			if r.LocalStateStatus != browser.LocalStateRegNeedsLaunch {
				t.Fatalf("%s status = %q, want %q", r.BrowserID, r.LocalStateStatus, browser.LocalStateRegNeedsLaunch)
			}
		case "broken":
			if r.Err == nil {
				t.Fatal("expected error for broken browser missing EffectiveUserDataDir")
			}
		}
	}

	plan := coord.LastCloneLaunchPlan()
	if plan.RegisteredCount != 2 || len(plan.Targets) != 2 || plan.DeferredByCap != 3 || plan.AllStandalone {
		t.Fatalf("unexpected LastCloneLaunchPlan: %+v", plan)
	}

	// Partial failure: chrome fails, custom-1 still launches (1 per browser).
	launched, err := coord.LaunchLastCloneResults()
	if err == nil || launched != 1 {
		t.Fatalf("LaunchLastCloneResults partial: launched=%d err=%v", launched, err)
	}
	wantCalls := []firstRegCall{
		{exe: chromeExe, dir: "Profile-Stereo01", ud: ""},
		{exe: customExe, dir: "Profile-Stereo01", ud: customUD},
	}
	if len(regCalls) != len(wantCalls) {
		t.Fatalf("expected %d launch calls (max 1 per running browser), got %+v", len(wantCalls), regCalls)
	}
	for i, w := range wantCalls {
		if regCalls[i] != w {
			t.Fatalf("call[%d] = %+v, want %+v", i, regCalls[i], w)
		}
	}

	// Standalone mode caps batch launch to 1 per browser via LaunchBrowserStandalone.
	regCalls = nil
	standaloneRoot := filepath.Join(root, "Standalone")
	coord.SetBrowserStorageMode(browser.ModeStandalone)
	coord.SetStandaloneRootDir(standaloneRoot)
	coord.SetCloneItem(browser.BrowserCloneItem{BrowserID: "edge", Checked: false, Source: browser.SourceBuiltin, Count: 1})
	coord.SetCloneItem(browser.BrowserCloneItem{BrowserID: "chrome", Checked: true, Source: browser.SourceBuiltin, Count: 2})
	coord.SetCloneItem(browser.BrowserCloneItem{BrowserID: "custom-1", Checked: false, Source: browser.SourceBuiltin, Count: 1})
	coord.SetCloneItem(browser.BrowserCloneItem{BrowserID: "broken", Checked: false, Source: browser.SourceBuiltin, Count: 1})

	if _, err := coord.GenerateProfiles(); err != nil {
		t.Fatalf("GenerateProfiles standalone: %v", err)
	}
	launched, err = coord.LaunchLastCloneResults()
	if err != nil || launched != 1 {
		t.Fatalf("LaunchLastCloneResults standalone: launched=%d err=%v", launched, err)
	}
	if len(regCalls) != 0 {
		t.Fatalf("expected no first-register calls in standalone mode, got %+v", regCalls)
	}
	wantSA := standaloneCall{exe: chromeExe, ud: filepath.Join(standaloneRoot, "Chrome", "Profile-Stereo01")}
	if len(standaloneCalls) != 1 || standaloneCalls[0] != wantSA {
		t.Fatalf("standaloneCalls = %+v, want [%+v]", standaloneCalls, wantSA)
	}
}

func TestCoordinatorRoutingLedgerRetentionAndRemoval(t *testing.T) {
	root := t.TempDir()
	chromeExe := filepath.Join(root, "Chrome", "chrome.exe")
	edgeExe := filepath.Join(root, "Edge", "msedge.exe")
	_ = filesafety.WriteFileAtomic(chromeExe, []byte("exe"), 0o644)
	_ = filesafety.WriteFileAtomic(edgeExe, []byte("exe"), 0o644)

	fa := newFakeAudioEnv()
	paths := filesafety.NewPaths(filepath.Join(root, "app"), filepath.Join(root, "docs"))
	coord := NewCoordinator(Deps{
		Paths:  paths,
		Enum:   fa,
		Policy: fa,
		Router: fa,
		DiscoverBrowsers: func(*filesafety.JSONStore[browser.BrowserRegistryFile]) ([]browser.BrowserEntry, error) {
			return []browser.BrowserEntry{
				{ID: "chrome", DisplayName: "Google Chrome", ShortLabel: "Chrome", ExePath: chromeExe, NormalizedExePath: strings.ToLower(chromeExe), Installed: true},
				{ID: "edge", DisplayName: "Microsoft Edge", ShortLabel: "Edge", ExePath: edgeExe, NormalizedExePath: strings.ToLower(edgeExe), Installed: true},
			}, nil
		},
		DetectMediaDrivers: func() driver.MediaDetectResult {
			return driver.MediaDetectResult{VBCablePresent: true, VACLitePresent: true}
		},
		DetectEditions: func(string, startup.AutostartState) voicemeeter.EditionState {
			return voicemeeter.EditionState{BananaInstalled: true, BananaRunning: true}
		},
	})

	coord.Refresh()
	if err := coord.ApplyRouting(); err != nil {
		t.Fatalf("initial ApplyRouting: %v", err)
	}
	rlStore := &filesafety.JSONStore[audio.AppRoutingLedger]{Path: paths.AppAudioRoutingFile}
	led, err := rlStore.Load()
	if err != nil || len(led.Rules) != 2 {
		t.Fatalf("expected 2 rules in ledger, got err=%v rules=%+v", err, led.Rules)
	}

	// Unassign Edge and re-apply -> ResetRoutingPlan clears removed Edge, ledger converges to Chrome only.
	coord.SetRoutingSlot(audio.SlotAUX, "")
	if err := coord.ApplyRouting(); err != nil {
		t.Fatalf("ApplyRouting after unassigning Edge: %v", err)
	}
	if len(fa.resetCalls) != 1 || len(fa.resetCalls[0]) != 1 || fa.resetCalls[0][0].BrowserID != "edge" {
		t.Fatalf("expected ResetRoutingPlan called for removed edge rule, got %+v", fa.resetCalls)
	}
	led, err = rlStore.Load()
	if err != nil || len(led.Rules) != 1 || led.Rules[0].BrowserID != "chrome" {
		t.Fatalf("expected only chrome in ledger, got err=%v rules=%+v", err, led.Rules)
	}

	// Simulate mid-loop ApplyRoutingPlan failure -> merged ledger retains both old Chrome and attempted Edge.
	coord.SetRoutingSlot(audio.SlotAUX, "edge")
	fa.applyErr = errors.New("mid-loop failure")
	if err := coord.ApplyRouting(); err == nil {
		t.Fatal("expected ApplyRouting error on applyErr")
	}
	led, err = rlStore.Load()
	if err != nil || len(led.Rules) != 2 {
		t.Fatalf("expected merged 2 rules retained on mid-loop failure, got err=%v rules=%+v", err, led.Rules)
	}

	// Simulate ResetRoutingPlan failure when removing Edge -> old Edge rule remains in ledger for recovery.
	fa.applyErr = nil
	if err := coord.ApplyRouting(); err != nil {
		t.Fatalf("ApplyRouting recovery: %v", err)
	}
	coord.SetRoutingSlot(audio.SlotAUX, "")
	fa.resetErr = errors.New("edge reset failed")
	if err := coord.ApplyRouting(); err == nil {
		t.Fatal("expected ApplyRouting error when reset of removed rule fails")
	}
	led, err = rlStore.Load()
	if err != nil || len(led.Rules) != 2 || !led.Incomplete {
		t.Fatalf("expected unreset edge rule retained with Incomplete=true, got err=%v led=%+v", err, led)
	}

	// Simulate app restart after incomplete routing update: fresh Coordinator must keep Dirty=true and Applied=false.
	fa.resetErr = nil
	coordRestart := NewCoordinator(Deps{
		Paths:  paths,
		Enum:   fa,
		Policy: fa,
		Router: fa,
		DiscoverBrowsers: func(*filesafety.JSONStore[browser.BrowserRegistryFile]) ([]browser.BrowserEntry, error) {
			return []browser.BrowserEntry{
				{ID: "chrome", DisplayName: "Google Chrome", ShortLabel: "Chrome", ExePath: chromeExe, NormalizedExePath: strings.ToLower(chromeExe), Installed: true},
				{ID: "edge", DisplayName: "Microsoft Edge", ShortLabel: "Edge", ExePath: edgeExe, NormalizedExePath: strings.ToLower(edgeExe), Installed: true},
			}, nil
		},
		DetectMediaDrivers: func() driver.MediaDetectResult {
			return driver.MediaDetectResult{VBCablePresent: true, VACLitePresent: true}
		},
		DetectEditions: func(string, startup.AutostartState) voicemeeter.EditionState {
			return voicemeeter.EditionState{BananaInstalled: true, BananaRunning: true}
		},
	})
	snapAfter := coordRestart.Refresh()
	_, draftAfter, _ := coordRestart.State()
	if !snapAfter.RoutingLedgerIncomplete || draftAfter.RoutingPlan.Applied || !draftAfter.RoutingPlan.Dirty {
		t.Fatalf("expected incomplete routing state preserved across restart, got incomplete=%v applied=%v dirty=%v",
			snapAfter.RoutingLedgerIncomplete, draftAfter.RoutingPlan.Applied, draftAfter.RoutingPlan.Dirty)
	}
	if err := coordRestart.ResetRouting(); err != nil {
		t.Fatalf("ResetRouting after incomplete restart: %v", err)
	}
}

func TestCoordinatorRemoveCustomBrowserClearsAppliedRouting(t *testing.T) {
	root := t.TempDir()
	fakeExe := filepath.Join(root, "CustomBrowser", "browser.exe")
	_ = filesafety.WriteFileAtomic(fakeExe, []byte("exe"), 0o644)

	fa := newFakeAudioEnv()
	paths := filesafety.NewPaths(filepath.Join(root, "app"), filepath.Join(root, "docs"))
	coord := NewCoordinator(Deps{
		Paths:  paths,
		Enum:   fa,
		Policy: fa,
		Router: fa,
		DiscoverBrowsers: func(regStore *filesafety.JSONStore[browser.BrowserRegistryFile]) ([]browser.BrowserEntry, error) {
			reg, err := regStore.Load()
			if err != nil {
				return nil, err
			}
			out := make([]browser.BrowserEntry, 0, len(reg.CustomBrowsers))
			for _, cb := range reg.CustomBrowsers {
				out = append(out, browser.BrowserEntry{
					ID:                cb.ID,
					DisplayName:       cb.Name,
					ShortLabel:        cb.Name,
					ExePath:           cb.ExePath,
					NormalizedExePath: strings.ToLower(cb.ExePath),
					Installed:         true,
					IsCustom:          true,
				})
			}
			return out, nil
		},
		DetectMediaDrivers: func() driver.MediaDetectResult {
			return driver.MediaDetectResult{VBCablePresent: true, VACLitePresent: true}
		},
		DetectEditions: func(string, startup.AutostartState) voicemeeter.EditionState {
			return voicemeeter.EditionState{BananaInstalled: true, BananaRunning: true}
		},
	})
	coord.Refresh()

	rec, err := coord.AddCustomBrowser(browser.CustomBrowserDraft{
		Name:        "CustomA",
		ExePath:     fakeExe,
		UserDataDir: filepath.Join(root, "CustomBrowser", "User Data"),
	})
	if err != nil {
		t.Fatalf("AddCustomBrowser: %v", err)
	}
	coord.SetRoutingSlot(audio.SlotCABLE, rec.ID)
	if err := coord.ApplyRouting(); err != nil {
		t.Fatalf("ApplyRouting: %v", err)
	}

	// 1. Removing when ResetRoutingPlan fails keeps rule in ledger with Incomplete=true.
	fa.resetErr = errors.New("reset failed")
	if err := coord.RemoveCustomBrowser(rec.ID); err != nil {
		t.Fatalf("RemoveCustomBrowser with resetErr: %v", err)
	}
	rlStore := &filesafety.JSONStore[audio.AppRoutingLedger]{Path: paths.AppAudioRoutingFile}
	led, err := rlStore.Load()
	if err != nil || len(led.Rules) != 1 || !led.Incomplete || !coord.IsBrowserBoundToAudio(rec.ID) {
		t.Fatalf("expected failed reset rule kept with Incomplete=true, err=%v led=%+v bound=%v", err, led, coord.IsBrowserBoundToAudio(rec.ID))
	}

	// 2. Successful ResetRoutingPlan on RemoveCustomBrowser removes rule from Windows & ledger.
	fa.resetErr = nil
	fa.resetCalls = nil
	fakeExe2 := filepath.Join(root, "CustomBrowser2", "browser.exe")
	_ = filesafety.WriteFileAtomic(fakeExe2, []byte("exe"), 0o644)
	rec2, err := coord.AddCustomBrowser(browser.CustomBrowserDraft{
		Name:        "CustomB",
		ExePath:     fakeExe2,
		UserDataDir: filepath.Join(root, "CustomBrowser2", "User Data"),
	})
	if err != nil {
		t.Fatalf("AddCustomBrowser 2: %v", err)
	}
	coord.SetRoutingSlot(audio.SlotCABLE, rec2.ID)
	if err := coord.ApplyRouting(); err != nil {
		t.Fatalf("ApplyRouting 2: %v", err)
	}
	if err := coord.RemoveCustomBrowser(rec2.ID); err != nil {
		t.Fatalf("RemoveCustomBrowser 2: %v", err)
	}
	if len(fa.resetCalls) == 0 {
		t.Fatal("expected ResetRoutingPlan called on RemoveCustomBrowser")
	}
	led, err = rlStore.Load()
	if err != nil || coord.IsBrowserBoundToAudio(rec2.ID) {
		t.Fatalf("expected custom2 unbound everywhere, err=%v bound=%v", err, coord.IsBrowserBoundToAudio(rec2.ID))
	}
	for _, r := range led.Rules {
		if r.BrowserID == rec2.ID {
			t.Fatalf("expected %s removed from ledger, got %+v", rec2.ID, led.Rules)
		}
	}
}

func TestCoordinatorLivePotatoRecheckBeforeHide(t *testing.T) {
	root := t.TempDir()
	fa := newFakeAudioEnv()
	potatoLive := false

	coord := NewCoordinator(Deps{
		Paths:    filesafety.NewPaths(filepath.Join(root, "app"), filepath.Join(root, "docs")),
		Enum:     fa,
		Policy:   fa,
		Router:   fa,
		Remote:   fakeVMRemote{},
		Registry: &fakeVMReg{},
		DetectMediaDrivers: func() driver.MediaDetectResult {
			return driver.MediaDetectResult{VBCablePresent: true, VACLitePresent: true}
		},
		DetectEditions: func(string, startup.AutostartState) voicemeeter.EditionState {
			return voicemeeter.EditionState{
				BananaInstalled: true,
				BananaRunning:   true,
				BananaExe:       `C:\VM\voicemeeterpro_x64.exe`,
				PotatoRunning:   potatoLive,
			}
		},
	})

	coord.Refresh()
	// Potato starts running AFTER Refresh() without another Refresh call.
	potatoLive = true

	if err := coord.HideUnreachableEndpoints(); err == nil || !strings.Contains(err.Error(), "Potato") {
		t.Fatalf("expected live Potato lock error, got %v", err)
	}
	if len(fa.disabledCalls) != 0 {
		t.Fatalf("expected 0 hidden endpoints when Potato went live, got %v", fa.disabledCalls)
	}

	// ApplyQuickSetupStep2 must skip hiding unreachable endpoints while still finishing XML + A1 exclusive.
	if err := coord.ApplyQuickSetupStep2(); err != nil {
		t.Fatalf("ApplyQuickSetupStep2 with live Potato: %v", err)
	}
	if len(fa.disabledCalls) != 0 {
		t.Fatalf("expected quick setup to skip hiding endpoints on live Potato, got %v", fa.disabledCalls)
	}
}

func TestEvaluateQuickSetupStrictStep2(t *testing.T) {
	baseSnap := AppSnapshot{
		Drivers: map[driver.DriverID]driver.DriverStatus{
			driver.DriverBanana:  {ID: driver.DriverBanana, Readiness: driver.ReadinessReady},
			driver.DriverVBCable: {ID: driver.DriverVBCable, Readiness: driver.ReadinessReady},
			driver.DriverVACLite: {ID: driver.DriverVACLite, Readiness: driver.ReadinessReady},
		},
		DefaultAudio: audio.DefaultEndpoints{AlignedToBanana: true},
		ExclusiveStates: map[string]audio.ExclusiveModeState{
			"phys-out": {EndpointID: "phys-out", AllowExclusive: false, ExclusivePriority: false},
		},
		LastSavedXMLPath: `C:\Docs\Voicemeeter\立体音_20261211000000.xml`,
		LastAppliedRules: []audio.AppAudioRule{{BrowserID: "chrome", Slot: audio.SlotVAIO}},
	}
	baseDraft := UserDraft{
		SelectedA1ID: "phys-out",
		QuickOptions: QuickSetupOptions{
			AlignDefaultAudio:        true,
			AutoRouteBrowsers:        true,
			HideUnreachableEndpoints: true,
		},
		RoutingPlan: audio.RoutingPlan{
			Slots: map[audio.ChannelSlot]string{audio.SlotVAIO: "chrome"},
		},
	}

	if p := EvaluateQuickSetup(baseSnap, baseDraft, false); !p.Step2Done {
		t.Fatalf("expected Step2Done=true when all checks pass, got %+v", p)
	}

	// 1. Non-StereoKit BananaStartupXML without LastSavedXMLPath must NOT satisfy Step2Done.
	s1 := baseSnap
	s1.LastSavedXMLPath = ""
	s1.Edition.BananaStartupXML = `C:\Docs\Voicemeeter\OtherConfig.xml`
	if p := EvaluateQuickSetup(s1, baseDraft, false); p.Step2Done {
		t.Fatalf("expected Step2Done=false for foreign BananaStartupXML, got %+v", p)
	}

	// 2. Dirty, incomplete ledger, or uncovered slot must NOT satisfy Step2Done.
	d2 := baseDraft
	d2.RoutingPlan.Dirty = true
	if p := EvaluateQuickSetup(baseSnap, d2, false); p.Step2Done {
		t.Fatalf("expected Step2Done=false when RoutingPlan.Dirty=true, got %+v", p)
	}
	s2b := baseSnap
	s2b.RoutingLedgerIncomplete = true
	if p := EvaluateQuickSetup(s2b, baseDraft, false); p.Step2Done {
		t.Fatalf("expected Step2Done=false when RoutingLedgerIncomplete=true, got %+v", p)
	}
	s2c := baseSnap
	s2c.LastAppliedRules = []audio.AppAudioRule{{BrowserID: "edge", Slot: audio.SlotAUX}}
	if p := EvaluateQuickSetup(s2c, baseDraft, false); p.Step2Done {
		t.Fatalf("expected Step2Done=false when LastAppliedRules does not cover plan, got %+v", p)
	}

	// 3. Active unreachable endpoint when HideUnreachableEndpoints=true and Potato unlocked.
	s3 := baseSnap
	s3.UnreachableEndpoints = []audio.Endpoint{{ID: "vm-b3", Active: true}}
	if p := EvaluateQuickSetup(s3, baseDraft, false); p.Step2Done {
		t.Fatalf("expected Step2Done=false with active unreachable endpoint, got %+v", p)
	}

	// 4. A1 exclusive mode still enabled or probe failed.
	s4 := baseSnap
	s4.ExclusiveStates = map[string]audio.ExclusiveModeState{
		"phys-out": {EndpointID: "phys-out", AllowExclusive: true, ExclusivePriority: true},
	}
	if p := EvaluateQuickSetup(s4, baseDraft, false); p.Step2Done {
		t.Fatalf("expected Step2Done=false while A1 exclusive mode is enabled, got %+v", p)
	}
	s5 := baseSnap
	s5.ExclusiveStates = map[string]audio.ExclusiveModeState{
		"phys-out": {EndpointID: "phys-out", ProbeError: errors.New("probe failed")},
	}
	if p := EvaluateQuickSetup(s5, baseDraft, false); p.Step2Done {
		t.Fatalf("expected Step2Done=false when A1 exclusive probe failed, got %+v", p)
	}
}
