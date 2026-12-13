package ui

import (
	"bytes"
	"errors"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"stereo-kit/internal/app"
	"stereo-kit/internal/audio"
	"stereo-kit/internal/browser"
	"stereo-kit/internal/driver"
	"stereo-kit/internal/filesafety"
	"stereo-kit/internal/review"
	"stereo-kit/internal/startup"
	"stereo-kit/internal/voicemeeter"
)

type testAudio struct {
	endpoints    []audio.Endpoint
	defaultR     [3]string
	defaultC     [3]string
	exclusive    map[string][2]bool
	appliedRules []audio.AppAudioRule
}

func newTestAudio() *testAudio {
	return &testAudio{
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

func (f *testAudio) ListEndpoints(flow audio.DataFlow, inc bool) ([]audio.Endpoint, error) {
	var out []audio.Endpoint
	for _, ep := range f.endpoints {
		if ep.Flow == flow && (inc || ep.Active) {
			out = append(out, ep)
		}
	}
	return out, nil
}
func (f *testAudio) GetDefaultEndpoint(flow audio.DataFlow, role audio.Role) (audio.Endpoint, error) {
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
func (f *testAudio) SetDefaultEndpoint(id string, role audio.Role) error {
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
func (f *testAudio) SetEndpointVisibility(id string, vis bool) error { return nil }
func (f *testAudio) GetExclusiveMode(id string) (bool, bool, error) {
	v, ok := f.exclusive[id]
	if !ok {
		return true, true, nil
	}
	return v[0], v[1], nil
}
func (f *testAudio) SetExclusiveMode(id string, a, p bool) error {
	f.exclusive[id] = [2]bool{a, p}
	return nil
}
func (f *testAudio) GetAppAudioEndpoints(string) (string, string, error) { return "", "", nil }
func (f *testAudio) ApplyRoutingPlan(rules []audio.AppAudioRule) error {
	f.appliedRules = rules
	return nil
}
func (f *testAudio) ResetRoutingPlan([]audio.AppAudioRule) error { f.appliedRules = nil; return nil }

type testRemote struct{}

func (testRemote) Login() error                                                  { return nil }
func (testRemote) Logout()                                                       {}
func (testRemote) IsParametersDirty() (bool, error)                              { return false, nil }
func (testRemote) SetFloat(string, float32) error                                { return nil }
func (testRemote) SetStringW(string, string) error                               { return nil }
func (testRemote) GetFloat(string) (float32, error)                              { return 0, nil }
func (testRemote) ShowWindow() error                                             { return nil }
func (testRemote) Shutdown() error                                               { return nil }
func (testRemote) Restart() error                                                { return nil }
func (testRemote) LoadAndVerify(string, map[string]float32, time.Duration) error { return nil }

type testReg struct{}

func (testReg) SetBananaStartupAndDefaults(string) error { return nil }

func newHeadlessTestHarness(t *testing.T, potatoRunning bool, pendingReboot bool, opts ...func(*app.Deps)) (*app.Coordinator, *UIState, *ui.Tester) {
	t.Helper()
	root := t.TempDir()
	fa := newTestAudio()
	if pendingReboot {
		fa.endpoints = fa.endpoints[:len(fa.endpoints)-2] // remove VAC Line 1 endpoints
	}
	deps := app.Deps{
		Paths:    filesafety.NewPaths(filepath.Join(root, "app"), filepath.Join(root, "docs")),
		Enum:     fa,
		Policy:   fa,
		Router:   fa,
		Remote:   testRemote{},
		Registry: testReg{},
		DiscoverBrowsers: func(regStore *filesafety.JSONStore[browser.BrowserRegistryFile]) ([]browser.BrowserEntry, error) {
			if regStore == nil {
				return nil, nil
			}
			reg, err := regStore.Load()
			if err != nil {
				return nil, err
			}
			out := make([]browser.BrowserEntry, 0, len(reg.CustomBrowsers))
			for _, cb := range reg.CustomBrowsers {
				effUD := cb.UserDataDir
				overridden := false
				if ov, ok := reg.UserDataOverrides[cb.ID]; ok && strings.TrimSpace(ov) != "" {
					effUD = strings.TrimSpace(ov)
					overridden = true
				}
				out = append(out, browser.BrowserEntry{
					ID:                   cb.ID,
					DisplayName:          cb.Name,
					ShortLabel:           cb.Name,
					ExePath:              cb.ExePath,
					DefaultUserDataDir:   cb.UserDataDir,
					EffectiveUserDataDir: effUD,
					UserDataOverridden:   overridden,
					Installed:            true,
					IsCustom:             true,
				})
			}
			return out, nil
		},
		DetectMediaDrivers: func() driver.MediaDetectResult {
			return driver.MediaDetectResult{VBCablePresent: true, VACLitePresent: true}
		},
		DetectEditions: func(string, startup.AutostartState) voicemeeter.EditionState {
			return voicemeeter.EditionState{
				BananaInstalled: true,
				BananaRunning:   true,
				BananaExe:       `C:\VM\voicemeeterpro_x64.exe`,
				PotatoInstalled: potatoRunning,
				PotatoRunning:   potatoRunning,
			}
		},
		OpenReview: func(review.ReviewItemID, review.LaunchContext) error { return nil },
	}
	for _, opt := range opts {
		if opt != nil {
			opt(&deps)
		}
	}
	coord := app.NewCoordinator(deps)
	coord.Refresh()

	st := NewUIState(coord)
	st.SyncMode = true
	tt := ui.NewTester(st.View, 1000, 700)
	t.Cleanup(func() {
		if got := tt.Untracked(); len(got) != 0 {
			t.Fatalf("detected untracked signal reads: %v", got)
		}
		if got := tt.StaticEffects(); len(got) != 0 {
			t.Fatalf("detected static effects: %v", got)
		}
	})
	return coord, st, tt
}

func TestShellNavigationAndPendingRebootAndPotatoLock(t *testing.T) {
	_, st, tt := newHeadlessTestHarness(t, true, true)

	if _, ok := tt.Find("Potato 保护锁已开启"); !ok {
		t.Fatal("expected Potato lock badge in sidebar")
	}
	if _, ok := tt.Find("已安装（需重启电脑生效）"); !ok {
		t.Fatal("expected InstalledPendingReboot label on quick setup")
	}

	// Switch to all 6 pages and verify rendering.
	for _, item := range []struct {
		nav  string
		want string
	}{
		{"立体音配置", "导出配置"},
		{"系统声音", "4 个成对固定通道槽位（输出 + 麦克风成对绑定）"},
		{"浏览器模板", "命名预览：Profile-Stereo01 → 浏览器内显示「立体音 01」"},
		{"驱动与工具", "常用目录快捷入口"},
		{"统一复查", "逐项核验清单"},
		{"快速配置", "配置收尾 · 统一手动复查"},
	} {
		if err := tt.Click(item.nav); err != nil {
			t.Fatalf("click %s: %v", item.nav, err)
		}
		tt.Frame()
		if _, ok := tt.Find(item.want); !ok {
			t.Fatalf("after clicking %s, could not find %q", item.nav, item.want)
		}
	}

	// Check System Audio segmented tab switch, unreachable endpoint row & Potato lock.
	_ = tt.Click("系统声音")
	tt.Frame()
	if err := tt.Click("设备对齐与清理"); err != nil {
		t.Fatalf("click device subtab: %v", err)
	}
	tt.Frame()
	if _, ok := tt.Find("已触发 VoiceMeeter Potato 保护锁：禁止隐藏 B3/B4/B5/VAIO3 等虚拟端点。"); !ok {
		t.Fatal("expected Potato lock banner in system audio device tab")
	}
	if _, ok := tt.Find("VoiceMeeter Out B3"); !ok {
		t.Fatal("expected explicit unreachable endpoint row VoiceMeeter Out B3")
	}
	_ = st
}

func TestBrowserBoundDeleteConfirmAndReviewCompletion(t *testing.T) {
	coord, st, tt := newHeadlessTestHarness(t, false, false)

	// Add a custom browser and bind it to CABLE slot.
	root := t.TempDir()
	fakeExe := filepath.Join(root, "CustomBrowser", "chrome.exe")
	_ = os.MkdirAll(filepath.Dir(fakeExe), 0o755)
	_ = os.WriteFile(fakeExe, []byte("exe"), 0o644)
	rec, err := coord.AddCustomBrowser(browser.CustomBrowserDraft{
		Name:        "MyTestBrowser",
		ExePath:     fakeExe,
		UserDataDir: filepath.Join(root, "CustomBrowser", "User Data"),
	})
	if err != nil {
		t.Fatal(err)
	}
	coord.SetRoutingSlot(audio.SlotCABLE, rec.ID)

	_ = tt.Click("浏览器模板")
	tt.Frame()
	if _, ok := tt.Find("MyTestBrowser"); !ok {
		t.Fatal("expected custom browser in browser table")
	}
	if err := tt.Click("删除"); err != nil {
		t.Fatalf("click delete custom browser: %v", err)
	}
	tt.Frame()
	if !st.delBrowserOpen.Peek() {
		t.Fatal("expected bound custom browser delete confirmation modal to open")
	}
	if err := tt.Click("确认移除并解绑"); err != nil {
		t.Fatalf("confirm delete: %v", err)
	}
	tt.Frame()
	if coord.IsBrowserBoundToAudio(rec.ID) {
		t.Fatal("expected custom browser unbound after confirmation")
	}

	// Review page 6/6 completion banner.
	_ = tt.Click("统一复查")
	tt.Frame()
	for _, it := range review.DefaultReviewItems() {
		coord.SetReviewChecked(it.ID, true)
	}
	tt.Frame()
	if _, ok := tt.Find("已复核 6 / 6"); !ok {
		t.Fatal("expected 6 / 6 review badge")
	}
	if _, ok := tt.Find("全部 6 项系统声音、VoiceMeeter Banana 路由、开机自启与浏览器 Profile 已人工复核完成！"); !ok {
		t.Fatal("expected 6/6 completion banner")
	}
}

func TestBrowserBatchGenerateAndAudioAutoAssign(t *testing.T) {
	coord, st, tt := newHeadlessTestHarness(t, false, false)

	// Add a custom browser with a real temp User Data dir and generate Profile-Stereo01.
	root := t.TempDir()
	fakeExe := filepath.Join(root, "PortableBrowser", "chrome.exe")
	udDir := filepath.Join(root, "PortableBrowser", "User Data")
	_ = os.MkdirAll(filepath.Dir(fakeExe), 0o755)
	_ = os.MkdirAll(udDir, 0o755)
	_ = os.WriteFile(fakeExe, []byte("exe"), 0o644)

	rec, err := coord.AddCustomBrowser(browser.CustomBrowserDraft{
		Name:        "TestBatchBrowser",
		ExePath:     fakeExe,
		UserDataDir: udDir,
	})
	if err != nil {
		t.Fatal(err)
	}
	coord.SetCloneItem(browser.BrowserCloneItem{
		BrowserID: rec.ID,
		Checked:   true,
		Source:    browser.SourceBuiltin,
		Count:     1,
	})

	_ = tt.Click("浏览器模板")
	tt.Frame()
	if err := tt.Click("独立目录 (--user-data-dir)"); err != nil {
		t.Fatalf("switch standalone mode: %v", err)
	}
	tt.Frame()
	if st.storageModeIdx.Peek() != 1 {
		t.Fatalf("expected standalone mode index 1, got %d", st.storageModeIdx.Peek())
	}
	if err := tt.Click("默认 User Data（子 Profile）"); err != nil {
		t.Fatalf("switch userdata mode: %v", err)
	}
	tt.Frame()
	if err := tt.Click("批量生成 Profile"); err != nil {
		t.Fatalf("click batch generate: %v", err)
	}
	tt.Frame()

	if _, err := os.Stat(filepath.Join(udDir, "Profile-Stereo01", "Preferences")); err != nil {
		t.Fatalf("expected generated Profile-Stereo01/Preferences: %v", err)
	}

	// System audio auto-assign + apply routing.
	_ = tt.Click("系统声音")
	tt.Frame()
	if err := tt.Click("智能自动分配"); err != nil {
		t.Fatalf("click auto-assign: %v", err)
	}
	tt.Frame()
	if err := tt.Click("应用浏览器独立路由"); err != nil {
		t.Fatalf("click apply routing: %v", err)
	}
	tt.Frame()
}

func TestAppIconValid(t *testing.T) {
	if unsup := iconBrand.Unsupported(); len(unsup) > 0 {
		t.Fatalf("icon.svg has unsupported SVG features: %v", unsup)
	}
	data, err := AppIconPNG(256)
	if err != nil {
		t.Fatalf("AppIconPNG(256): %v", err)
	}
	img, err := png.Decode(bytes.NewReader(data))
	if err != nil {
		t.Fatalf("decode AppIconPNG: %v", err)
	}
	if b := img.Bounds(); b.Dx() != 256 || b.Dy() != 256 {
		t.Fatalf("icon bounds = %v, want 256x256", b)
	}
	_, _, _, a := img.At(128, 128).RGBA()
	if a == 0 {
		t.Fatal("expected opaque pixel at icon center")
	}
}

func TestBrowserMasterMultiTemplateSelection(t *testing.T) {
	coord, st, tt := newHeadlessTestHarness(t, false, false)

	// Register a custom browser so at least one browser is always present regardless of host machine.
	root := t.TempDir()
	fakeExe := filepath.Join(root, "MasterBrowser", "chrome.exe")
	_ = os.MkdirAll(filepath.Dir(fakeExe), 0o755)
	_ = os.WriteFile(fakeExe, []byte("exe"), 0o644)
	rec, err := coord.AddCustomBrowser(browser.CustomBrowserDraft{
		Name:        "MasterBrowser",
		ExePath:     fakeExe,
		UserDataDir: filepath.Join(root, "MasterBrowser", "User Data"),
	})
	if err != nil {
		t.Fatal(err)
	}

	dir1, meta1, err := browser.InitMasterTemplate(coord.Paths().TemplatesDir, rec.ID, "母版甲", 150, true)
	if err != nil {
		t.Fatal(err)
	}
	dir2, meta2, err := browser.InitMasterTemplate(coord.Paths().TemplatesDir, rec.ID, "母版乙", 150, true)
	if err != nil {
		t.Fatal(err)
	}
	// Seed a large cache file in template 2 to verify trimming targets it explicitly.
	cacheDir2 := filepath.Join(dir2, "user-data", "Default", "Cache")
	_ = os.MkdirAll(cacheDir2, 0o755)
	_ = os.WriteFile(filepath.Join(cacheDir2, "dump.bin"), bytes.Repeat([]byte("Z"), 8192), 0o644)

	coord.Refresh()

	if err := tt.Click("浏览器模板"); err != nil {
		t.Fatalf("click browser nav: %v", err)
	}
	tt.Frame()
	if err := tt.Click("母版制作（附带工具）"); err != nil {
		t.Fatalf("click master subtab: %v", err)
	}
	tt.Frame()

	if _, ok := tt.Find("母版甲"); !ok {
		t.Fatal("expected 母版甲 in master template list")
	}
	if _, ok := tt.Find("母版乙"); !ok {
		t.Fatal("expected 母版乙 in master template list")
	}

	if err := tt.Click("母版乙"); err != nil {
		t.Fatalf("select 母版乙: %v", err)
	}
	tt.Frame()
	wantKey := rec.ID + "/" + meta2.ID
	if st.selectedMasterKey.Peek() != wantKey {
		t.Fatalf("selectedMasterKey = %q, want %q", st.selectedMasterKey.Peek(), wantKey)
	}

	if err := tt.Click("一键瘦身选中母版"); err != nil {
		t.Fatalf("click trim selected master: %v", err)
	}
	tt.Frame()
	rep := coord.LastTrimReport()
	if rep == nil || rep.SavedBytes < 8192 {
		t.Fatalf("expected trim report with >=8192 saved bytes on 母版乙, got %+v", rep)
	}
	loaded2, err := browser.LoadTemplateMeta(dir2)
	if err != nil || loaded2.TrimmedAt.IsZero() {
		t.Fatalf("expected 母版乙 (%s) TrimmedAt persisted, got err=%v meta=%+v", meta2.ID, err, loaded2)
	}
	loaded1, err := browser.LoadTemplateMeta(dir1)
	if err != nil || !loaded1.TrimmedAt.IsZero() {
		t.Fatalf("expected 母版甲 (%s) untouched, got err=%v meta=%+v", meta1.ID, err, loaded1)
	}
	if _, ok := tt.Find("已瘦身 · " + formatBytes(rep.BytesAfter)); !ok {
		t.Fatalf("expected updated trimmed badge on 母版乙 row; rep=%+v", rep)
	}
}

func TestAudioAlignToggleStatusBadge(t *testing.T) {
	_, _, tt := newHeadlessTestHarness(t, false, false)

	if err := tt.Click("系统声音"); err != nil {
		t.Fatalf("click system audio nav: %v", err)
	}
	tt.Frame()
	if err := tt.Click("设备对齐与清理"); err != nil {
		t.Fatalf("click device tab: %v", err)
	}
	tt.Frame()

	if _, ok := tt.Find("待对齐"); !ok {
		t.Fatal("expected 待对齐 badge initially when AlignDefaultAudio is true")
	}

	if err := tt.Click("快速配置时默认对齐系统播放与录制设备"); err != nil {
		t.Fatalf("uncheck align toggle: %v", err)
	}
	tt.Frame()

	if _, ok := tt.Find("保持原默认"); !ok {
		t.Fatal("expected 保持原默认 badge after unchecking AlignDefaultAudio")
	}
	if _, ok := tt.Find("待对齐"); ok {
		t.Fatal("did not expect 待对齐 badge when AlignDefaultAudio is unchecked")
	}
}

func TestSystematicAuditFixes(t *testing.T) {
	coord, st, tt := newHeadlessTestHarness(t, false, false)

	// 1. VM page must show Chinese autostart status (never raw enum "not_configured").
	if err := tt.Click("立体音配置"); err != nil {
		t.Fatalf("click vm nav: %v", err)
	}
	tt.Frame()
	if _, ok := tt.Find("未配置自启"); !ok {
		t.Fatal("expected Chinese autostart status badge 未配置自启 on VM page")
	}
	if _, ok := tt.Find("not_configured"); ok {
		t.Fatal("did not expect raw enum string not_configured on VM page")
	}

	// 2. Clearing startIndexText while typing must NOT be overwritten by applySnapshotToSignals,
	//    and toggling storage mode AFTER generating User Data results keeps "首次拉起注册".
	root := t.TempDir()
	fakeExe := filepath.Join(root, "AuditBrowser", "chrome.exe")
	udDir := filepath.Join(root, "AuditBrowser", "User Data")
	_ = os.MkdirAll(filepath.Dir(fakeExe), 0o755)
	_ = os.MkdirAll(udDir, 0o755)
	_ = os.WriteFile(fakeExe, []byte("exe"), 0o644)
	rec, err := coord.AddCustomBrowser(browser.CustomBrowserDraft{
		Name:        "AuditBrowser",
		ExePath:     fakeExe,
		UserDataDir: udDir,
	})
	if err != nil {
		t.Fatal(err)
	}
	coord.SetCloneItem(browser.BrowserCloneItem{
		BrowserID: rec.ID,
		Checked:   true,
		Source:    browser.SourceBuiltin,
		Count:     1,
	})

	_ = tt.Click("浏览器模板")
	tt.Frame()
	if err := tt.Click("批量生成 Profile"); err != nil {
		t.Fatalf("click batch generate: %v", err)
	}
	tt.Frame()
	if _, ok := tt.Find("首次拉起注册"); !ok {
		t.Fatal("expected 首次拉起注册 button for User Data generated result")
	}

	// Switch mode to Standalone -> existing User Data result must retain "首次拉起注册" (bound to resItem.Mode).
	if err := tt.Click("独立目录 (--user-data-dir)"); err != nil {
		t.Fatalf("switch standalone mode: %v", err)
	}
	tt.Frame()
	if _, ok := tt.Find("首次拉起注册"); !ok {
		t.Fatal("existing User Data result should still show 首次拉起注册 after toggling mode")
	}

	// Simulate user backspacing startIndexText to "" -> Coordinator notify must NOT overwrite it with "1".
	st.startIndexText.Set("")
	coord.SetCloneNaming("Custom-", "定制", 3)
	tt.Frame()
	if got := st.startIndexText.Peek(); got != "" {
		t.Fatalf("startIndexText overwritten while editing: got %q, want empty", got)
	}
}

func TestDriversPageReadyAndNotReadyButtons(t *testing.T) {
	// All 3 ready -> shows 重新安装 and no 官网校验安装 / WinGet 安装.
	_, _, ttReady := newHeadlessTestHarness(t, false, false)
	if err := ttReady.Click("驱动与工具"); err != nil {
		t.Fatalf("click drivers nav: %v", err)
	}
	ttReady.Frame()
	if _, ok := ttReady.Find("重新安装"); !ok {
		t.Fatal("expected 重新安装 button when drivers are ready")
	}
	if _, ok := ttReady.Find("官网校验安装"); ok {
		t.Fatal("did not expect 官网校验安装 when all drivers are ready")
	}
	if _, ok := ttReady.Find("WinGet 安装"); ok {
		t.Fatal("did not expect WinGet 安装 when Banana is ready")
	}

	// VAC Lite pending reboot (not ready) -> shows 官网校验安装 for VAC Lite alongside 重新安装 for ready drivers.
	_, _, ttPending := newHeadlessTestHarness(t, false, true)
	if err := ttPending.Click("驱动与工具"); err != nil {
		t.Fatalf("click drivers nav: %v", err)
	}
	ttPending.Frame()
	if _, ok := ttPending.Find("官网校验安装"); !ok {
		t.Fatal("expected 官网校验安装 button when VAC Lite is not ready")
	}
}

func TestMasterTemplateTrimErrorShowsBannerAndLog(t *testing.T) {
	coord, _, tt := newHeadlessTestHarness(t, false, false)

	root := t.TempDir()
	fakeExe := filepath.Join(root, "LockBrowser", "chrome.exe")
	_ = os.MkdirAll(filepath.Dir(fakeExe), 0o755)
	_ = os.WriteFile(fakeExe, []byte("exe"), 0o644)
	rec, err := coord.AddCustomBrowser(browser.CustomBrowserDraft{
		Name:        "LockBrowser",
		ExePath:     fakeExe,
		UserDataDir: filepath.Join(root, "LockBrowser", "User Data"),
	})
	if err != nil {
		t.Fatal(err)
	}

	dir, _, err := browser.InitMasterTemplate(coord.Paths().TemplatesDir, rec.ID, "锁定母版", 150, true)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "user-data", "SingletonLock"), []byte("lock"), 0o644); err != nil {
		t.Fatal(err)
	}

	coord.Refresh()

	if err := tt.Click("浏览器模板"); err != nil {
		t.Fatalf("click browser nav: %v", err)
	}
	tt.Frame()
	if err := tt.Click("母版制作（附带工具）"); err != nil {
		t.Fatalf("click master subtab: %v", err)
	}
	tt.Frame()

	if err := tt.Click("一键瘦身选中母版"); err != nil {
		t.Fatalf("click trim selected master: %v", err)
	}
	tt.Frame()

	if !tt.HasText("母版瘦身失败：") || !tt.HasText("SingletonLock") {
		t.Fatalf("expected trim error banner with SingletonLock, got texts: %v", tt.Texts())
	}

	foundLog := false
	for _, e := range coord.Logs().Entries() {
		if e.Level == "error" && e.ShortSummary == "母版瘦身失败" {
			foundLog = true
			break
		}
	}
	if !foundLog {
		t.Fatalf("expected error log entry for 母版瘦身失败, got %+v", coord.Logs().Entries())
	}
}

func TestQuickSetupGenerateAndLaunchProfiles(t *testing.T) {
	root := t.TempDir()
	chromeExe := filepath.Join(root, "QuickChrome", "chrome.exe")
	chromeUD := filepath.Join(root, "QuickChrome", "User Data")
	edgeExe := filepath.Join(root, "QuickEdge", "msedge.exe")
	edgeUD := filepath.Join(root, "QuickEdge", "User Data")
	for _, dir := range []string{filepath.Dir(chromeExe), chromeUD, filepath.Dir(edgeExe), edgeUD} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(chromeExe, []byte("exe"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(edgeExe, []byte("exe"), 0o644); err != nil {
		t.Fatal(err)
	}

	type launchCall struct {
		exePath        string
		profileDirName string
		userDataDir    string
	}
	var calls []launchCall

	coord, st, tt := newHeadlessTestHarness(t, false, false, func(deps *app.Deps) {
		deps.FindProcessesByExe = func(normExe string) ([]voicemeeter.ProcessMatch, error) {
			if normExe == chromeExe {
				return []voicemeeter.ProcessMatch{{PID: 4321, ExePath: chromeExe}}, nil
			}
			return nil, nil
		}
		deps.LaunchBrowserFirstRegister = func(exePath, profileDirName, userDataDir string) error {
			calls = append(calls, launchCall{
				exePath:        exePath,
				profileDirName: profileDirName,
				userDataDir:    userDataDir,
			})
			return nil
		}
	})

	recChrome, err := coord.AddCustomBrowser(browser.CustomBrowserDraft{
		Name:        "QuickChrome",
		ExePath:     chromeExe,
		UserDataDir: chromeUD,
	})
	if err != nil {
		t.Fatal(err)
	}
	recEdge, err := coord.AddCustomBrowser(browser.CustomBrowserDraft{
		Name:        "QuickEdge",
		ExePath:     edgeExe,
		UserDataDir: edgeUD,
	})
	if err != nil {
		t.Fatal(err)
	}
	coord.SetCloneItem(browser.BrowserCloneItem{
		BrowserID: recChrome.ID,
		Checked:   true,
		Source:    browser.SourceBuiltin,
		Count:     2,
	})
	coord.SetCloneItem(browser.BrowserCloneItem{
		BrowserID: recEdge.ID,
		Checked:   true,
		Source:    browser.SourceBuiltin,
		Count:     2,
	})
	tt.Frame()

	// Expand Step 3 on Quick Setup page.
	if err := tt.Click("批量生成浏览器 Profile 目录（可选）"); err != nil {
		t.Fatalf("expand quick setup step 3: %v", err)
	}
	tt.Frame()
	if !st.step3Open.Peek() {
		t.Fatal("expected step3Open to be true after clicking step 3 header")
	}

	if err := tt.Click("生成 Profile-Stereo01"); err != nil {
		t.Fatalf("click generate button in step 3: %v", err)
	}
	tt.Frame()

	if !st.step3Open.Peek() {
		t.Fatal("expected step3Open to remain open after generating profiles")
	}
	edgeLS, err := os.ReadFile(filepath.Join(edgeUD, "Local State"))
	if err != nil {
		t.Fatalf("expected closed QuickEdge Local State written: %v", err)
	}
	if !strings.Contains(string(edgeLS), `"Profile-Stereo01"`) || !strings.Contains(string(edgeLS), `"Profile-Stereo02"`) {
		t.Fatalf("expected both QuickEdge profiles in Local State, got:\n%s", string(edgeLS))
	}
	if _, err := os.Stat(filepath.Join(chromeUD, "Local State")); !os.IsNotExist(err) {
		t.Fatalf("expected running QuickChrome Local State untouched, stat err=%v", err)
	}

	for _, wantText := range []string{"已注册到 Local State", "运行中 · 待拉起注册", "拉起待注册 (1)"} {
		if _, ok := tt.Find(wantText); !ok {
			t.Fatalf("expected %q in quick setup step 3, texts: %v", wantText, tt.Texts())
		}
	}

	tt.Scroll(ui.Point{X: 600, Y: 400}, 0, 400)
	tt.Frame()

	if err := tt.Click("拉起待注册 (1)"); err != nil {
		t.Fatalf("click batch launch button: %v", err)
	}
	tt.Frame()

	want := []launchCall{
		{exePath: chromeExe, profileDirName: "Profile-Stereo01", userDataDir: chromeUD},
	}
	if len(calls) != len(want) {
		t.Fatalf("launch calls count = %d, want %d; got=%+v", len(calls), len(want), calls)
	}
	if calls[0] != want[0] {
		t.Fatalf("call[0] = %+v, want %+v", calls[0], want[0])
	}
}
