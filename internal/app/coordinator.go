package app

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"stereo-kit/internal/audio"
	"stereo-kit/internal/browser"
	"stereo-kit/internal/driver"
	"stereo-kit/internal/filesafety"
	"stereo-kit/internal/review"
	"stereo-kit/internal/shortcut"
	"stereo-kit/internal/startup"
	"stereo-kit/internal/voicemeeter"
)

// Deps supplies all domain adapters to the Coordinator (injected in Composition Root / tests).
type Deps struct {
	Paths    filesafety.Paths
	Enum     audio.DeviceEnumerator
	Policy   audio.PolicyController
	Router   audio.AppAudioRouter
	Remote   voicemeeter.RemoteClient
	Registry voicemeeter.RegistryWriter
	Startup  *startup.Manager
	Links    shortcut.LinkReader
	Verifier driver.Verifier

	// Optional overridable OS hooks for testing without real processes/network.
	DiscoverBrowsers           func(regStore *filesafety.JSONStore[browser.BrowserRegistryFile]) ([]browser.BrowserEntry, error)
	DetectMediaDrivers         func() driver.MediaDetectResult
	DetectEditions             func(vmDocsDir string, st startup.AutostartState) voicemeeter.EditionState
	FindProcessesByExe         func(normExe string) ([]voicemeeter.ProcessMatch, error)
	LaunchBanana               func(exePath string, hidden bool) error
	LaunchBrowserFirstRegister func(exePath, profileDirName, userDataDir string) error
	LaunchBrowserStandalone    func(exePath, userDataDir string) error
	StopBanana                 func(ed voicemeeter.EditionState, allowForce bool) error
	ElevatedAudioBatch         func(audio.AudioPolicyBatch) error
	ElevatedDriverInstall      func(driver.DriverID, string, string) error
	DownloadFile               func(ctx context.Context, rawURL, dest string) error
	RunWinGet                  func(ctx context.Context, mode driver.WinGetMode, exists func() bool) (driver.WinGetOutcome, error)
	QueryBananaManifest        func(ctx context.Context) (driver.WinGetManifest, error)
	ReadExeVersion             func(exePath string) (string, error)
	OpenReview                 func(id review.ReviewItemID, ctx review.LaunchContext) error
	Now                        func() time.Time
}

// Coordinator is the Single-Flight Facade coordinating all domain operations and immutable Snapshots.
type Coordinator struct {
	deps Deps
	logs *LogRing

	stateMu sync.RWMutex
	snap    AppSnapshot
	draft   UserDraft

	exclusiveOp sync.Mutex

	listenersMu sync.Mutex
	listeners   []func(AppSnapshot, UserDraft, []LogEntry)

	step3Generated    bool
	lastCloneOut      string
	lastCloneItems    []browser.CloneResultItem
	lastTrimReport    *browser.TrimReport
	pinnedPhysicalOut *audio.Endpoint
	pinnedPhysicalIn  *audio.Endpoint
}

// NewCoordinator constructs a Coordinator with sensible defaults and wired ledgers.
func NewCoordinator(deps Deps) *Coordinator {
	if deps.Now == nil {
		deps.Now = time.Now
	}
	if deps.DiscoverBrowsers == nil {
		deps.DiscoverBrowsers = browser.DiscoverBrowsers
	}
	if deps.DetectMediaDrivers == nil {
		deps.DetectMediaDrivers = driver.DetectMediaDrivers
	}
	if deps.DetectEditions == nil {
		deps.DetectEditions = func(vmDocsDir string, st startup.AutostartState) voicemeeter.EditionState {
			return voicemeeter.DetectEditions(voicemeeter.DefaultEditionProbe(vmDocsDir, st))
		}
	}
	if deps.FindProcessesByExe == nil {
		deps.FindProcessesByExe = voicemeeter.FindSessionProcessesByNormalizedExe
	}
	if deps.LaunchBanana == nil {
		deps.LaunchBanana = voicemeeter.DefaultLaunchBanana
	}
	if deps.LaunchBrowserFirstRegister == nil {
		deps.LaunchBrowserFirstRegister = browser.LaunchFirstRegister
	}
	if deps.LaunchBrowserStandalone == nil {
		deps.LaunchBrowserStandalone = browser.LaunchStandaloneTest
	}
	if deps.ElevatedAudioBatch == nil {
		deps.ElevatedAudioBatch = RunElevatedAudioBatchSelf
	}
	if deps.ElevatedDriverInstall == nil {
		deps.ElevatedDriverInstall = RunElevatedDriverInstallSelf
	}
	if deps.DownloadFile == nil {
		deps.DownloadFile = func(ctx context.Context, rawURL, dest string) error {
			return driver.DownloadTrustedFile(ctx, nil, rawURL, dest)
		}
	}
	if deps.RunWinGet == nil {
		deps.RunWinGet = driver.RunWinGetBanana
	}
	if deps.QueryBananaManifest == nil {
		deps.QueryBananaManifest = driver.QueryWinGetBananaManifest
	}
	if deps.ReadExeVersion == nil {
		deps.ReadExeVersion = driver.ReadPEFileVersion
	}
	if deps.OpenReview == nil {
		deps.OpenReview = review.OpenReviewItem
	}
	if deps.Verifier == nil {
		deps.Verifier = driver.Win32Verifier{}
	}

	c := &Coordinator{
		deps: deps,
		logs: NewLogRing(300),
		snap: AppSnapshot{
			Drivers:           make(map[driver.DriverID]driver.DriverStatus),
			ExclusiveStates:   make(map[string]audio.ExclusiveModeState),
			ImportedTemplates: make(map[string][]browser.TemplateMeta),
		},
		draft: UserDraft{
			QuickOptions: QuickSetupOptions{
				AlignDefaultAudio:        true,
				AutoRouteBrowsers:        true,
				HideUnreachableEndpoints: true,
			},
			StorageMode:   browser.ModeUserData,
			CloneItems:    make(map[string]browser.BrowserCloneItem),
			DirPrefix:     "Profile-Stereo",
			DisplayPrefix: "立体音",
			StartIndex:    1,
			SkipExisting:  true,
			CloneCount:    1,
			CleanClientID: true,
			ReviewStates:  review.DefaultReviewItems(),
			ActivePage:    "quick",
		},
	}
	c.logs.Add("info", "程序已就绪，正在等待首次环境感知", "")
	return c
}

// OnChange registers a UI listener invoked whenever Snapshot, Draft, or Logs update.
func (c *Coordinator) OnChange(fn func(AppSnapshot, UserDraft, []LogEntry)) {
	c.listenersMu.Lock()
	c.listeners = append(c.listeners, fn)
	c.listenersMu.Unlock()
}

func (c *Coordinator) notify() {
	snap, draft, logs := c.State()
	c.listenersMu.Lock()
	ls := append([]func(AppSnapshot, UserDraft, []LogEntry){}, c.listeners...)
	c.listenersMu.Unlock()
	for _, fn := range ls {
		fn(snap, draft, logs)
	}
}

// State returns shallow copies of Snapshot and Draft plus a copied slice of Logs under stateMu.
func (c *Coordinator) State() (AppSnapshot, UserDraft, []LogEntry) {
	c.stateMu.RLock()
	defer c.stateMu.RUnlock()
	return c.snap, c.draft, c.logs.Entries()
}

// Refresh performs concurrent non-blocking system detection (< 50ms target) and updates AppSnapshot.
func (c *Coordinator) Refresh() AppSnapshot {
	start := time.Now()

	var (
		wg           sync.WaitGroup
		startupSt    startup.AutostartState
		editionSt    voicemeeter.EditionState
		mediaRes     driver.MediaDetectResult
		renders      []audio.Endpoint
		captures     []audio.Endpoint
		renderErr    error
		captureErr   error
		browsers     []browser.BrowserEntry
		browserErr   error
		disabledLed  audio.DisabledEndpointsLedger
		routingLed   audio.AppRoutingLedger
		importedTpls map[string][]browser.TemplateMeta
	)

	// Startup must run before DetectEditions so Potato autostart feeds EditionState.
	wg.Add(1)
	go func() {
		defer wg.Done()
		if c.deps.Startup != nil {
			startupSt = c.deps.Startup.Scan()
		}
		editionSt = c.deps.DetectEditions(c.deps.Paths.VMDocumentsDir, startupSt)
	}()

	wg.Add(1)
	go func() {
		defer wg.Done()
		mediaRes = c.deps.DetectMediaDrivers()
	}()

	wg.Add(1)
	go func() {
		defer wg.Done()
		if c.deps.Enum != nil {
			renders, renderErr = c.deps.Enum.ListEndpoints(audio.FlowRender, true)
			captures, captureErr = c.deps.Enum.ListEndpoints(audio.FlowCapture, true)
		}
	}()

	wg.Add(1)
	go func() {
		defer wg.Done()
		regStore := &filesafety.JSONStore[browser.BrowserRegistryFile]{Path: c.deps.Paths.CustomBrowsersFile}
		browsers, browserErr = c.deps.DiscoverBrowsers(regStore)
		importedTpls = browser.ListImportedTemplates(c.deps.Paths.TemplatesDir)
	}()

	wg.Add(1)
	go func() {
		defer wg.Done()
		if c.deps.Paths.DisabledEndpointsFile != "" {
			dlStore := &filesafety.JSONStore[audio.DisabledEndpointsLedger]{Path: c.deps.Paths.DisabledEndpointsFile}
			disabledLed, _ = dlStore.Load()
		}
		if c.deps.Paths.AppAudioRoutingFile != "" {
			rlStore := &filesafety.JSONStore[audio.AppRoutingLedger]{Path: c.deps.Paths.AppAudioRoutingFile}
			routingLed, _ = rlStore.Load()
		}
	}()

	wg.Wait()

	allEndpoints := make([]audio.Endpoint, 0, len(renders)+len(captures))
	allEndpoints = append(allEndpoints, renders...)
	allEndpoints = append(allEndpoints, captures...)

	physOutputs := audio.FilterPhysicalOutputs(renders)
	physInputs := audio.FilterPhysicalInputs(captures)
	var defAudio audio.DefaultEndpoints
	if renderErr != nil || captureErr != nil {
		defAudio.ProbeError = errors.Join(renderErr, captureErr)
	} else if c.deps.Enum != nil {
		defAudio = audio.CaptureDefaultEndpoints(c.deps.Enum, renders, captures)
	}

	exclusiveMap := make(map[string]audio.ExclusiveModeState, len(physOutputs))
	if c.deps.Policy != nil {
		for _, ep := range physOutputs {
			exclusiveMap[ep.ID] = audio.ReadExclusiveMode(c.deps.Policy, ep)
		}
	}

	// Merge DriverReadiness (docs/05-data-model-and-structure.md §1).
	hasVMEndpoint := hasEndpointMatching(allEndpoints, func(ep audio.Endpoint) bool {
		return ep.Active && ep.Category == audio.CategoryVMBananaCore
	})
	hasCableEndpoint := hasEndpointMatching(allEndpoints, func(ep audio.Endpoint) bool {
		return ep.Active && ep.Category == audio.CategoryVBCable
	})
	hasVACEndpoint := hasEndpointMatching(allEndpoints, func(ep audio.Endpoint) bool {
		return ep.Active && ep.Category == audio.CategoryVACLine1
	})

	audioProbeErr := errors.Join(renderErr, captureErr)
	drivers := map[driver.DriverID]driver.DriverStatus{
		driver.DriverBanana: {
			ID:              driver.DriverBanana,
			DisplayName:     driver.Catalog[driver.DriverBanana].DisplayName,
			SetupAPIPresent: editionSt.BananaInstalled,
			EndpointPresent: hasVMEndpoint,
			ProbeError:      errors.Join(editionSt.ProbeError, audioProbeErr),
			Readiness:       driver.MergeDriverReadiness(editionSt.BananaInstalled, hasVMEndpoint, errors.Join(editionSt.ProbeError, audioProbeErr)),
		},
		driver.DriverVBCable: {
			ID:              driver.DriverVBCable,
			DisplayName:     driver.Catalog[driver.DriverVBCable].DisplayName,
			SetupAPIPresent: mediaRes.VBCablePresent,
			EndpointPresent: hasCableEndpoint,
			ProbeError:      errors.Join(mediaRes.ProbeError, audioProbeErr),
			Readiness:       driver.MergeDriverReadiness(mediaRes.VBCablePresent, hasCableEndpoint, errors.Join(mediaRes.ProbeError, audioProbeErr)),
		},
		driver.DriverVACLite: {
			ID:              driver.DriverVACLite,
			DisplayName:     driver.Catalog[driver.DriverVACLite].DisplayName,
			SetupAPIPresent: mediaRes.VACLitePresent,
			EndpointPresent: hasVACEndpoint,
			ProbeError:      errors.Join(mediaRes.ProbeError, audioProbeErr),
			Readiness:       driver.MergeDriverReadiness(mediaRes.VACLitePresent, hasVACEndpoint, errors.Join(mediaRes.ProbeError, audioProbeErr)),
		},
	}

	if browserErr != nil {
		c.logs.Add("warn", "浏览器扫描存在异常", browserErr.Error())
	}

	elapsedMs := time.Since(start).Milliseconds()

	c.stateMu.Lock()
	if defAudio.ProbeError == nil {
		if defAudio.Render[0].Category == audio.CategoryPhysical && defAudio.Render[0].ID != "" {
			cp := defAudio.Render[0]
			c.pinnedPhysicalOut = &cp
		} else if c.pinnedPhysicalOut != nil && endpointExists(physOutputs, c.pinnedPhysicalOut.ID) {
			cp := *c.pinnedPhysicalOut
			defAudio.PreCapturedPhysicalOut = &cp
		}
		if defAudio.Capture[0].Category == audio.CategoryPhysical && defAudio.Capture[0].ID != "" {
			cp := defAudio.Capture[0]
			c.pinnedPhysicalIn = &cp
		} else if c.pinnedPhysicalIn != nil && endpointExists(physInputs, c.pinnedPhysicalIn.ID) {
			cp := *c.pinnedPhysicalIn
			defAudio.PreCapturedPhysicalIn = &cp
		}
	}
	c.snap = AppSnapshot{
		RefreshedAt:             c.deps.Now(),
		RefreshDurationMs:       elapsedMs,
		Edition:                 editionSt,
		Drivers:                 drivers,
		PhysicalOutputs:         physOutputs,
		DefaultAudio:            defAudio,
		ExclusiveStates:         exclusiveMap,
		UnreachableEndpoints:    audio.SelectUnreachableCandidates(allEndpoints),
		DisabledLedger:          disabledLed,
		Startup:                 startupSt,
		Browsers:                browsers,
		ImportedTemplates:       importedTpls,
		LastSavedXMLPath:        c.snap.LastSavedXMLPath,
		LastAppliedRules:        routingLed.Rules,
		RoutingLedgerIncomplete: routingLed.Incomplete,
		AppRoutingSupported:     true,
	}

	// Preserve existing user selection for A1 if still present; else Scheme A pre-capture or first item.
	if !endpointExists(physOutputs, c.draft.SelectedA1ID) {
		if defAudio.PreCapturedPhysicalOut != nil {
			c.draft.SelectedA1ID = defAudio.PreCapturedPhysicalOut.ID
		} else if len(physOutputs) > 0 {
			c.draft.SelectedA1ID = physOutputs[0].ID
		} else {
			c.draft.SelectedA1ID = ""
		}
	}

	// Sync clone items & routing plan with newly discovered/custom browsers without clobbering user edits.
	c.syncBrowsersIntoDraftLocked(browsers, routingLed)
	c.updateReviewAutoStatusesLocked()
	c.stateMu.Unlock()

	c.logs.Add("info", summarizeSnapshot(c.snap), fmt.Sprintf("全量状态刷新耗时 %d ms", elapsedMs))
	c.notify()
	return c.snap
}

func (c *Coordinator) syncBrowsersIntoDraftLocked(browsers []browser.BrowserEntry, routingLed audio.AppRoutingLedger) {
	if c.draft.CloneItems == nil {
		c.draft.CloneItems = make(map[string]browser.BrowserCloneItem)
	}
	installedCands := browserCandidatesFromEntries(browsers)
	if len(c.draft.RoutingPlan.Slots) == 0 && len(c.draft.RoutingPlan.IsolatedPhysical) == 0 && !c.draft.RoutingPlan.Dirty {
		if len(routingLed.Rules) > 0 {
			c.draft.RoutingPlan = routingPlanFromRules(routingLed.Rules)
			if routingLed.Incomplete {
				c.draft.RoutingPlan.Applied = false
				c.draft.RoutingPlan.Dirty = true
			}
		} else {
			c.draft.RoutingPlan = audio.AutoAssignBrowsers(installedCands, nil)
			c.draft.RoutingPlan.Dirty = false
		}
	}

	for _, b := range browsers {
		item, exists := c.draft.CloneItems[b.ID]
		if !exists {
			defaultChecked := b.Installed && (b.ID == "chrome" || b.ID == "edge" || b.IsCustom)
			item = browser.BrowserCloneItem{
				BrowserID: b.ID,
				Checked:   defaultChecked,
				Source:    browser.SourceBuiltin,
				Count:     max(1, c.draft.CloneCount),
			}
		}
		tpls := c.snap.ImportedTemplates[b.ID]
		if item.Source == browser.SourceImported && item.TemplateID != "" {
			stillExists := false
			for _, tm := range tpls {
				if tm.ID == item.TemplateID {
					stillExists = true
					break
				}
			}
			if !stillExists {
				item.TemplateID = ""
				if len(tpls) > 0 {
					item.TemplateID = tpls[0].ID
				} else {
					item.Source = browser.SourceBuiltin
				}
			}
		} else if len(tpls) > 0 && item.TemplateID == "" {
			item.Source = browser.SourceImported
			item.TemplateID = tpls[0].ID
		}
		c.draft.CloneItems[b.ID] = item
	}
}

func (c *Coordinator) updateReviewAutoStatusesLocked() {
	snap := c.snap
	for i := range c.draft.ReviewStates {
		it := &c.draft.ReviewStates[i]
		switch it.ID {
		case review.ItemVMWindow:
			if snap.Edition.BananaRunning {
				it.AutoStatusText, it.AutoStatusLevel = "Banana 运行中", "ok"
			} else if snap.Edition.BananaInstalled {
				it.AutoStatusText, it.AutoStatusLevel = "已安装（未运行）", "warn"
			} else {
				it.AutoStatusText, it.AutoStatusLevel = "未安装", "warn"
			}
		case review.ItemSoundPlayback:
			exClosed := false
			if ex, ok := snap.ExclusiveStates[c.draft.SelectedA1ID]; ok && ex.ProbeError == nil && !ex.AllowExclusive {
				exClosed = true
			}
			if snap.DefaultAudio.RenderAlignedToBanana && exClosed {
				it.AutoStatusText, it.AutoStatusLevel = "已对齐 · A1 独占已关", "ok"
			} else if snap.DefaultAudio.RenderAlignedToBanana {
				it.AutoStatusText, it.AutoStatusLevel = "已对齐默认播放", "ok"
			} else if !c.draft.QuickOptions.AlignDefaultAudio {
				if exClosed {
					it.AutoStatusText, it.AutoStatusLevel = "保持原默认 · A1 独占已关", "ok"
				} else {
					it.AutoStatusText, it.AutoStatusLevel = "保持原默认播放", "neutral"
				}
			} else {
				it.AutoStatusText, it.AutoStatusLevel = "待对齐默认播放", "warn"
			}
		case review.ItemSoundRecording:
			if snap.DefaultAudio.CaptureAlignedToBanana {
				it.AutoStatusText, it.AutoStatusLevel = "Out B1 默认已就绪", "ok"
			} else if !c.draft.QuickOptions.AlignDefaultAudio {
				it.AutoStatusText, it.AutoStatusLevel = "保持原默认录制", "neutral"
			} else {
				it.AutoStatusText, it.AutoStatusLevel = "待对齐 Out B1", "warn"
			}
		case review.ItemAppsVolume:
			assigned := len(c.draft.RoutingPlan.Slots) + len(c.draft.RoutingPlan.IsolatedPhysical)
			if len(snap.LastAppliedRules) > 0 && !snap.RoutingLedgerIncomplete && !c.draft.RoutingPlan.Dirty {
				it.AutoStatusText, it.AutoStatusLevel = fmt.Sprintf("已分配 %d 路", len(snap.LastAppliedRules)), "ok"
			} else if snap.RoutingLedgerIncomplete && len(snap.LastAppliedRules) > 0 {
				it.AutoStatusText, it.AutoStatusLevel = "上次路由未完成，待重新应用/恢复", "warn"
			} else if assigned > 0 {
				it.AutoStatusText, it.AutoStatusLevel = fmt.Sprintf("草稿待应用 (%d 路)", assigned), "warn"
			} else {
				it.AutoStatusText, it.AutoStatusLevel = "未分配", "neutral"
			}
		case review.ItemStartupApps:
			it.AutoStatusText, it.AutoStatusLevel = startup.StatusLabel(snap.Startup.Status)
		case review.ItemOutputDirs:
			if snap.LastSavedXMLPath != "" || len(c.lastCloneItems) > 0 {
				it.AutoStatusText, it.AutoStatusLevel = "已生成文件", "ok"
			} else {
				it.AutoStatusText, it.AutoStatusLevel = "待生成目录", "neutral"
			}
		}
	}
}

// --- UI Draft setters ---

func (c *Coordinator) SetPage(page string) {
	c.stateMu.Lock()
	c.draft.ActivePage = page
	c.stateMu.Unlock()
	c.notify()
}

func (c *Coordinator) SetAudioSubTab(idx int) {
	c.stateMu.Lock()
	c.draft.AudioSubTab = idx
	c.stateMu.Unlock()
	c.notify()
}

func (c *Coordinator) SetBrowserSubTab(idx int) {
	c.stateMu.Lock()
	c.draft.BrowserSubTab = idx
	c.stateMu.Unlock()
	c.notify()
}

func (c *Coordinator) ToggleDarkMode() {
	c.stateMu.Lock()
	c.draft.DarkMode = !c.draft.DarkMode
	c.stateMu.Unlock()
	c.notify()
}

func (c *Coordinator) ToggleLogDrawer() {
	c.stateMu.Lock()
	c.draft.LogDrawerOpen = !c.draft.LogDrawerOpen
	c.stateMu.Unlock()
	c.notify()
}

func (c *Coordinator) ClearLogs() {
	c.logs.Clear()
	c.notify()
}

func (c *Coordinator) SelectA1(endpointID string) {
	c.stateMu.Lock()
	c.draft.SelectedA1ID = endpointID
	c.updateReviewAutoStatusesLocked()
	c.stateMu.Unlock()
	c.notify()
}

func (c *Coordinator) SetQuickOptions(opts QuickSetupOptions) {
	c.stateMu.Lock()
	c.draft.QuickOptions = opts
	c.updateReviewAutoStatusesLocked()
	c.stateMu.Unlock()
	c.notify()
}

func (c *Coordinator) ConfirmPotatoDiskOnly() {
	c.stateMu.Lock()
	c.draft.PotatoConfirmedOnce = true
	c.stateMu.Unlock()
	c.logs.Add("warn", "已确认残留 Potato 目录无需保护", "允许对 Banana 不可达端点执行清理")
	c.notify()
}

// --- Browser Routing Draft & Apply ---

func (c *Coordinator) AutoAssignRouting() {
	c.stateMu.Lock()
	cands := browserCandidatesFromEntries(c.snap.Browsers)
	c.draft.RoutingPlan = audio.AutoAssignBrowsers(cands, c.draft.RoutingPlan.IsolatedPhysical)
	c.updateReviewAutoStatusesLocked()
	c.stateMu.Unlock()
	c.logs.Add("info", "已按偏好顺延补位重算 4 通道分配", "")
	c.notify()
}

func (c *Coordinator) SetRoutingSlot(slot audio.ChannelSlot, browserID string) {
	c.stateMu.Lock()
	cands := browserCandidatesFromEntries(c.snap.Browsers)
	c.draft.RoutingPlan = audio.AssignSlot(c.draft.RoutingPlan, cands, slot, browserID)
	c.updateReviewAutoStatusesLocked()
	c.stateMu.Unlock()
	c.notify()
}

func (c *Coordinator) ToggleIsolatedPhysical(browserID string, isolated bool) {
	c.stateMu.Lock()
	cands := browserCandidatesFromEntries(c.snap.Browsers)
	c.draft.RoutingPlan = audio.ToggleIsolatedPhysical(c.draft.RoutingPlan, cands, browserID, isolated)
	c.updateReviewAutoStatusesLocked()
	c.stateMu.Unlock()
	c.notify()
}

func (c *Coordinator) ApplyRouting() error {
	c.exclusiveOp.Lock()
	defer c.exclusiveOp.Unlock()
	return c.applyRoutingLocked()
}

func (c *Coordinator) applyRoutingLocked() error {
	if c.deps.Enum == nil || c.deps.Router == nil {
		return errors.New("音频路由接口未初始化")
	}
	renders, err := c.deps.Enum.ListEndpoints(audio.FlowRender, false)
	if err != nil {
		return err
	}
	captures, err := c.deps.Enum.ListEndpoints(audio.FlowCapture, false)
	if err != nil {
		return err
	}
	all := append(renders, captures...)

	c.stateMu.RLock()
	plan := c.draft.RoutingPlan
	cands := browserCandidatesFromEntries(c.snap.Browsers)
	a1ID := c.draft.SelectedA1ID
	physInID := ""
	if c.snap.DefaultAudio.PreCapturedPhysicalIn != nil {
		physInID = c.snap.DefaultAudio.PreCapturedPhysicalIn.ID
	}
	c.stateMu.RUnlock()

	rules, warns, err := audio.BuildAppAudioRules(plan, cands, all, a1ID, physInID)
	if err != nil {
		c.logs.Add("error", "生成 4 通道路由规则失败", err.Error())
		c.notify()
		return err
	}
	for _, w := range warns {
		c.logs.Add("warn", w, "")
	}
	if err := c.applyRoutingPlanWithLedgerLocked(rules); err != nil {
		return err
	}
	return nil
}

func (c *Coordinator) applyRoutingPlanWithLedgerLocked(rules []audio.AppAudioRule) error {
	rlStore := &filesafety.JSONStore[audio.AppRoutingLedger]{Path: c.deps.Paths.AppAudioRoutingFile}
	prevLed, err := rlStore.Load()
	if err != nil {
		c.logs.Add("error", "读取已有音频路由账本失败", err.Error())
		c.notify()
		return err
	}

	newByExe := make(map[string]struct{}, len(rules))
	for _, r := range rules {
		if k := normalizeRuleExeKey(r.ExePath); k != "" {
			newByExe[k] = struct{}{}
		}
	}
	var removed []audio.AppAudioRule
	for _, old := range prevLed.Rules {
		if k := normalizeRuleExeKey(old.ExePath); k != "" {
			if _, stillPresent := newByExe[k]; !stillPresent {
				removed = append(removed, old)
			}
		}
	}

	merged := mergeRoutingRulesByExe(prevLed.Rules, rules)
	if len(merged) > 0 {
		if err := audio.SaveAppRoutingLedgerState(rlStore, merged, true); err != nil {
			c.logs.Add("error", "持久化音频路由账本失败", err.Error())
			c.notify()
			return err
		}
	}

	if err := c.deps.Router.ApplyRoutingPlan(rules); err != nil {
		if errors.Is(err, audio.ErrAppRoutingUnsupported) {
			_ = audio.SaveAppRoutingLedgerState(rlStore, prevLed.Rules, prevLed.Incomplete)
			c.stateMu.Lock()
			c.snap.AppRoutingSupported = false
			c.stateMu.Unlock()
		} else {
			c.stateMu.Lock()
			c.snap.LastAppliedRules = merged
			c.snap.RoutingLedgerIncomplete = true
			c.draft.RoutingPlan.Applied = false
			c.draft.RoutingPlan.Dirty = true
			c.updateReviewAutoStatusesLocked()
			c.stateMu.Unlock()
		}
		c.logs.Add("error", "应用浏览器独立音频失败", audio.FormatHRESULT(err))
		c.notify()
		return err
	}

	if len(removed) > 0 {
		if err := c.deps.Router.ResetRoutingPlan(removed); err != nil {
			stillOld := removed
			var partial *audio.PartialResetError
			if errors.As(err, &partial) {
				stillOld = partial.Remaining
			}
			kept := mergeRoutingRulesByExe(stillOld, rules)
			_ = audio.SaveAppRoutingLedgerState(rlStore, kept, true)
			c.stateMu.Lock()
			c.snap.LastAppliedRules = kept
			c.snap.RoutingLedgerIncomplete = true
			c.draft.RoutingPlan.Applied = false
			c.draft.RoutingPlan.Dirty = true
			c.updateReviewAutoStatusesLocked()
			c.stateMu.Unlock()
			c.logs.Add("error", "清除已移除浏览器旧音频路由失败", audio.FormatHRESULT(err))
			c.notify()
			return err
		}
	}

	if err := audio.SaveAppRoutingLedger(rlStore, rules); err != nil {
		return err
	}
	c.stateMu.Lock()
	c.draft.RoutingPlan.Applied = len(rules) > 0
	c.draft.RoutingPlan.Dirty = false
	c.snap.LastAppliedRules = rules
	c.snap.RoutingLedgerIncomplete = false
	c.updateReviewAutoStatusesLocked()
	c.stateMu.Unlock()
	c.logs.Add("info", fmt.Sprintf("已应用 %d 路浏览器独立音频分配", len(rules)), "")
	c.notify()
	return nil
}

func normalizeRuleExeKey(exePath string) string {
	if norm := startup.NormalizeExePath(exePath); norm != "" {
		return norm
	}
	return strings.ToLower(strings.TrimSpace(exePath))
}

func mergeRoutingRulesByExe(base, override []audio.AppAudioRule) []audio.AppAudioRule {
	out := make([]audio.AppAudioRule, 0, len(override)+len(base))
	seen := make(map[string]struct{}, len(override)+len(base))
	for _, r := range override {
		k := normalizeRuleExeKey(r.ExePath)
		if k != "" {
			if _, ok := seen[k]; ok {
				continue
			}
			seen[k] = struct{}{}
		}
		out = append(out, r)
	}
	for _, r := range base {
		k := normalizeRuleExeKey(r.ExePath)
		if k != "" {
			if _, ok := seen[k]; ok {
				continue
			}
			seen[k] = struct{}{}
		}
		out = append(out, r)
	}
	return out
}

func (c *Coordinator) ResetRouting() error {
	c.exclusiveOp.Lock()
	defer c.exclusiveOp.Unlock()
	if c.deps.Router == nil {
		return errors.New("音频路由接口未初始化")
	}
	rlStore := &filesafety.JSONStore[audio.AppRoutingLedger]{Path: c.deps.Paths.AppAudioRoutingFile}
	led, err := rlStore.Load()
	if err != nil {
		return err
	}
	if err := c.deps.Router.ResetRoutingPlan(led.Rules); err != nil {
		var partial *audio.PartialResetError
		if errors.As(err, &partial) {
			_ = audio.SaveAppRoutingLedgerState(rlStore, partial.Remaining, true)
			c.stateMu.Lock()
			c.snap.LastAppliedRules = partial.Remaining
			c.snap.RoutingLedgerIncomplete = true
			c.draft.RoutingPlan.Applied = len(partial.Remaining) > 0
			c.draft.RoutingPlan.Dirty = true
			c.updateReviewAutoStatusesLocked()
			c.stateMu.Unlock()
		}
		c.logs.Add("error", "恢复浏览器默认音频失败", err.Error())
		c.notify()
		return err
	}
	_ = rlStore.Save(audio.AppRoutingLedger{SchemaVersion: 1})
	c.stateMu.Lock()
	c.snap.LastAppliedRules = nil
	c.snap.RoutingLedgerIncomplete = false
	c.draft.RoutingPlan.Applied = false
	c.updateReviewAutoStatusesLocked()
	c.stateMu.Unlock()
	c.logs.Add("info", "已恢复浏览器应用音频至系统默认", "")
	c.notify()
	return nil
}

// --- VoiceMeeter & System Audio Actions ---

func (c *Coordinator) ApplyQuickSetupStep2() error {
	c.exclusiveOp.Lock()
	defer c.exclusiveOp.Unlock()

	c.stateMu.RLock()
	snap := c.snap
	draft := c.draft
	c.stateMu.RUnlock()

	prog := EvaluateQuickSetup(snap, draft, c.step3Generated)
	if !prog.Step1Done {
		err := errors.New(prog.Step1BlockReason)
		c.logs.Add("warn", "第 1 步尚未就绪", err.Error())
		c.notify()
		return err
	}

	// 1. Build and apply Banana stereo XML.
	a1Sel, err := c.selectedA1Selection(snap, draft.SelectedA1ID)
	if err != nil {
		return err
	}
	spec := voicemeeter.DefaultStereoConfigSpec(a1Sel, c.deps.Paths.VMDocumentsDir, c.deps.Now())
	xmlPath, err := voicemeeter.ApplyStereoConfig(c.vmWorkflowDeps(), snap.Edition, c.deps.Paths.VMDocumentsDir, spec)
	if err != nil {
		c.logs.Add("error", "应用 Banana 立体音配置失败", err.Error())
		c.notify()
		return err
	}

	// 2. Align global defaults if checked.
	if draft.QuickOptions.AlignDefaultAudio {
		if err := audio.AlignDefaultEndpoints(c.deps.Enum, c.deps.Policy); err != nil {
			c.logs.Add("error", "对齐系统默认音频失败", audio.FormatHRESULT(err))
			c.notify()
			return err
		}
	}

	// 3. Disable ONLY selected A1 exclusive mode + optionally hide unreachable Banana endpoints (single merged UAC batch if needed!).
	var hideIDs []string
	if draft.QuickOptions.HideUnreachableEndpoints {
		freshEd := c.probeFreshEdition()
		c.stateMu.Lock()
		c.snap.Edition = freshEd
		c.stateMu.Unlock()
		if !c.isPotatoLocked(AppSnapshot{Edition: freshEd}, draft) {
			for _, ep := range snap.UnreachableEndpoints {
				hideIDs = append(hideIDs, ep.ID)
			}
		} else {
			c.logs.Add("warn", "实时检测到 Potato 保护锁激活，已跳过隐藏多余虚拟通道", "")
		}
	}
	if err := c.applyVisibilityAndA1ExclusiveLocked(draft.SelectedA1ID, hideIDs); err != nil {
		c.logs.Add("error", "调整设备独占模式/隐藏多余通道失败", audio.FormatHRESULT(err))
		c.notify()
		return err
	}

	// 4. Apply 4-channel browser routing if checked.
	if draft.QuickOptions.AutoRouteBrowsers {
		if err := c.applyRoutingLocked(); err != nil {
			return err
		}
	}

	c.stateMu.Lock()
	c.snap.LastSavedXMLPath = xmlPath
	c.stateMu.Unlock()
	c.logs.Add("info", "一键立体音配置已全部应用完成", xmlPath)
	c.Refresh()
	return nil
}

func (c *Coordinator) ApplyStereoXML() error {
	c.exclusiveOp.Lock()
	defer c.exclusiveOp.Unlock()

	c.stateMu.RLock()
	snap := c.snap
	draft := c.draft
	c.stateMu.RUnlock()

	a1Sel, err := c.selectedA1Selection(snap, draft.SelectedA1ID)
	if err != nil {
		return err
	}
	spec := voicemeeter.DefaultStereoConfigSpec(a1Sel, c.deps.Paths.VMDocumentsDir, c.deps.Now())
	xmlPath, err := voicemeeter.ApplyStereoConfig(c.vmWorkflowDeps(), snap.Edition, c.deps.Paths.VMDocumentsDir, spec)
	if err != nil {
		c.logs.Add("error", "生成并应用 Banana 配置失败", err.Error())
		c.notify()
		return err
	}
	c.stateMu.Lock()
	c.snap.LastSavedXMLPath = xmlPath
	c.stateMu.Unlock()
	c.logs.Add("info", "已生成并加载立体音配置", xmlPath)
	c.Refresh()
	return nil
}

func (c *Coordinator) ApplyExternalXML(xmlPath, confirmedSHA string) error {
	c.exclusiveOp.Lock()
	defer c.exclusiveOp.Unlock()

	c.stateMu.RLock()
	ed := c.snap.Edition
	c.stateMu.RUnlock()

	prev, err := voicemeeter.ApplyExternalXML(c.vmWorkflowDeps(), ed, xmlPath, confirmedSHA)
	if err != nil {
		c.logs.Add("error", "应用外部 XML 失败", err.Error())
		c.notify()
		return err
	}
	c.stateMu.Lock()
	c.snap.LastSavedXMLPath = prev.SourcePath
	c.stateMu.Unlock()
	c.logs.Add("info", "已导入并载入自定义 Banana XML", prev.SourcePath)
	c.Refresh()
	return nil
}

func (c *Coordinator) AlignDefaults() error {
	c.exclusiveOp.Lock()
	defer c.exclusiveOp.Unlock()
	if err := audio.AlignDefaultEndpoints(c.deps.Enum, c.deps.Policy); err != nil {
		c.logs.Add("error", "对齐默认声音失败", audio.FormatHRESULT(err))
		c.notify()
		return err
	}
	c.logs.Add("info", "系统默认播放与录制已对齐至 Voicemeeter", "")
	c.Refresh()
	return nil
}

func (c *Coordinator) RestorePhysicalDefaults() error {
	c.exclusiveOp.Lock()
	defer c.exclusiveOp.Unlock()
	c.stateMu.RLock()
	out := c.snap.DefaultAudio.PreCapturedPhysicalOut
	in := c.snap.DefaultAudio.PreCapturedPhysicalIn
	c.stateMu.RUnlock()
	var outID, inID string
	if out != nil {
		outID = out.ID
	}
	if in != nil {
		inID = in.ID
	}
	if outID == "" && inID == "" {
		return errors.New("未检测到可恢复的物理默认设备")
	}
	if err := audio.RestoreDefaultEndpoints(c.deps.Policy, outID, inID); err != nil {
		c.logs.Add("error", "恢复物理默认设备失败", audio.FormatHRESULT(err))
		c.notify()
		return err
	}
	c.logs.Add("info", "已将系统默认声音恢复为物理设备", "")
	c.Refresh()
	return nil
}

func (c *Coordinator) DisableA1Exclusive() error {
	c.exclusiveOp.Lock()
	defer c.exclusiveOp.Unlock()
	c.stateMu.RLock()
	a1ID := c.draft.SelectedA1ID
	c.stateMu.RUnlock()
	if a1ID == "" {
		return errors.New("尚未选定 Output A1 物理设备")
	}
	if err := c.applyVisibilityAndA1ExclusiveLocked(a1ID, nil); err != nil {
		c.logs.Add("error", "关闭 A1 独占模式失败", audio.FormatHRESULT(err))
		c.notify()
		return err
	}
	c.logs.Add("info", "已关闭当前所选 Output A1 独占模式", a1ID)
	c.Refresh()
	return nil
}

func (c *Coordinator) RestoreA1Exclusive() error {
	c.exclusiveOp.Lock()
	defer c.exclusiveOp.Unlock()
	c.stateMu.RLock()
	a1ID := c.draft.SelectedA1ID
	c.stateMu.RUnlock()
	if a1ID == "" {
		return errors.New("尚未选定 Output A1 物理设备")
	}
	exStore := &filesafety.JSONStore[audio.ExclusiveModeLedger]{Path: c.deps.Paths.ExclusiveModeFile}
	err := audio.RestoreA1ExclusiveMode(c.deps.Policy, exStore, a1ID)
	if audio.IsAccessDenied(err) && c.deps.ElevatedAudioBatch != nil {
		led, _ := exStore.Load()
		allow, prio := true, true
		if rec, ok := led.Records[a1ID]; ok {
			allow, prio = rec.OrigAllowExclusive, rec.OrigExclusivePriority
		}
		err = c.deps.ElevatedAudioBatch(audio.AudioPolicyBatch{
			ExclusiveChanges: []audio.ExclusiveChange{{EndpointID: a1ID, AllowExclusive: allow, ExclusivePriority: prio}},
		})
		if err == nil && led.Records != nil {
			delete(led.Records, a1ID)
			_ = exStore.Save(led)
		}
	}
	if err != nil {
		c.logs.Add("error", "恢复 A1 独占模式失败", audio.FormatHRESULT(err))
		c.notify()
		return err
	}
	c.logs.Add("info", "已恢复所选 Output A1 独占模式", a1ID)
	c.Refresh()
	return nil
}

func (c *Coordinator) HideUnreachableEndpoints() error {
	c.exclusiveOp.Lock()
	defer c.exclusiveOp.Unlock()
	c.stateMu.RLock()
	snap := c.snap
	draft := c.draft
	c.stateMu.RUnlock()
	if c.isPotatoLocked(snap, draft) {
		return errors.New("Potato 保护锁激活中，禁止隐藏 Voicemeeter 虚拟端点")
	}
	var ids []string
	for _, ep := range snap.UnreachableEndpoints {
		ids = append(ids, ep.ID)
	}
	if err := c.applyVisibilityAndA1ExclusiveLocked("", ids); err != nil {
		c.logs.Add("error", "隐藏多余虚拟通道失败", audio.FormatHRESULT(err))
		c.notify()
		return err
	}
	c.logs.Add("info", fmt.Sprintf("已可逆隐藏 %d 个 Banana 不可达虚拟端点", len(ids)), "")
	c.Refresh()
	return nil
}

func (c *Coordinator) RestoreDisabledEndpoints() error {
	c.exclusiveOp.Lock()
	defer c.exclusiveOp.Unlock()
	dlStore := &filesafety.JSONStore[audio.DisabledEndpointsLedger]{Path: c.deps.Paths.DisabledEndpointsFile}
	err := audio.RestoreDisabledEndpoints(c.deps.Policy, dlStore)
	if audio.IsAccessDenied(err) && c.deps.ElevatedAudioBatch != nil {
		led, lerr := dlStore.Load()
		if lerr != nil {
			return lerr
		}
		var ids []string
		for _, it := range led.Items {
			ids = append(ids, it.EndpointID)
		}
		if len(ids) > 0 {
			err = c.deps.ElevatedAudioBatch(audio.AudioPolicyBatch{RestoreEndpointIDs: ids})
			if err == nil {
				_ = dlStore.Save(audio.DisabledEndpointsLedger{SchemaVersion: 1})
			}
		}
	}
	if err != nil {
		c.logs.Add("error", "恢复已隐藏虚拟端点失败", audio.FormatHRESULT(err))
		c.notify()
		return err
	}
	c.logs.Add("info", "已恢复所有之前隐藏的虚拟端点", "")
	c.Refresh()
	return nil
}

// applyVisibilityAndA1ExclusiveLocked tries normal privileges first and merges into ONE
// SEC-11 UAC elevation batch on E_ACCESSDENIED (D8 / SEC-11).
func (c *Coordinator) applyVisibilityAndA1ExclusiveLocked(a1ID string, hideIDs []string) error {
	if c.deps.Enum == nil || c.deps.Policy == nil {
		return errors.New("audio dependencies not wired")
	}
	dlStore := &filesafety.JSONStore[audio.DisabledEndpointsLedger]{Path: c.deps.Paths.DisabledEndpointsFile}
	exStore := &filesafety.JSONStore[audio.ExclusiveModeLedger]{Path: c.deps.Paths.ExclusiveModeFile}

	var batch audio.AudioPolicyBatch

	if a1ID != "" {
		if _, err := audio.PrepareDisableA1Exclusive(c.deps.Enum, c.deps.Policy, exStore, a1ID); err != nil {
			return err
		}
		if err := c.deps.Policy.SetExclusiveMode(a1ID, false, false); err != nil {
			if !audio.IsAccessDenied(err) {
				return err
			}
			batch.ExclusiveChanges = append(batch.ExclusiveChanges, audio.ExclusiveChange{
				EndpointID: a1ID, AllowExclusive: false, ExclusivePriority: false,
			})
		}
	}

	if len(hideIDs) > 0 {
		freshEd := c.probeFreshEdition()
		c.stateMu.Lock()
		c.snap.Edition = freshEd
		draft := c.draft
		c.stateMu.Unlock()
		if c.isPotatoLocked(AppSnapshot{Edition: freshEd}, draft) {
			return errors.New("Potato 保护锁激活中，禁止隐藏 Voicemeeter 虚拟端点")
		}
		renders, err := c.deps.Enum.ListEndpoints(audio.FlowRender, true)
		if err != nil {
			return err
		}
		captures, err := c.deps.Enum.ListEndpoints(audio.FlowCapture, true)
		if err != nil {
			return err
		}
		targets, err := audio.ValidateDisableIDs(append(renders, captures...), hideIDs)
		if err != nil {
			return err
		}
		if err := audio.RecordDisabledEndpoints(dlStore, targets, c.deps.Now()); err != nil {
			return err
		}
		for _, ep := range targets {
			if err := c.deps.Policy.SetEndpointVisibility(ep.ID, false); err != nil {
				if !audio.IsAccessDenied(err) {
					return err
				}
				batch.DisableEndpointIDs = append(batch.DisableEndpointIDs, ep.ID)
			}
		}
	}

	if len(batch.ExclusiveChanges) > 0 || len(batch.DisableEndpointIDs) > 0 {
		if c.deps.ElevatedAudioBatch == nil {
			return audio.ErrAccessDenied
		}
		c.logs.Add("info", "普通权限受限，正在请求单次管理员授权合并执行", "")
		if err := c.deps.ElevatedAudioBatch(batch); err != nil {
			return err
		}
	}
	return nil
}

// --- Banana Engine & Autostart ---

func (c *Coordinator) StartBanana(hidden bool) error {
	c.exclusiveOp.Lock()
	defer c.exclusiveOp.Unlock()
	c.stateMu.RLock()
	ed := c.snap.Edition
	c.stateMu.RUnlock()
	if err := c.deps.LaunchBanana(ed.BananaExe, hidden); err != nil {
		c.logs.Add("error", "启动 Banana 失败", err.Error())
		c.notify()
		return err
	}
	c.logs.Add("info", "已启动 VoiceMeeter Banana", ed.BananaExe)
	time.AfterFunc(300*time.Millisecond, func() { c.Refresh() })
	return nil
}

func (c *Coordinator) StopBanana() error {
	c.exclusiveOp.Lock()
	defer c.exclusiveOp.Unlock()
	c.stateMu.RLock()
	ed := c.snap.Edition
	c.stateMu.RUnlock()
	var err error
	if c.deps.StopBanana != nil {
		err = c.deps.StopBanana(ed, true)
	} else {
		err = voicemeeter.StopBananaGraceful(c.vmWorkflowDeps(), ed, true)
	}
	if err != nil {
		c.logs.Add("error", "关闭 Banana 失败", err.Error())
		c.notify()
		return err
	}
	c.logs.Add("info", "已安全关闭 VoiceMeeter Banana", "")
	c.Refresh()
	return nil
}

func (c *Coordinator) RestartBanana() error {
	c.exclusiveOp.Lock()
	defer c.exclusiveOp.Unlock()
	if c.deps.Remote != nil {
		if err := c.deps.Remote.Restart(); err != nil {
			c.logs.Add("error", "重启音频引擎失败", err.Error())
			c.notify()
			return err
		}
		c.logs.Add("info", "已发送 Banana 重启音频引擎命令", "")
		c.notify()
	}
	return nil
}

func (c *Coordinator) EnsureBananaAutostart() error {
	c.exclusiveOp.Lock()
	defer c.exclusiveOp.Unlock()
	if c.deps.Startup == nil {
		return errors.New("startup manager not initialized")
	}
	c.stateMu.RLock()
	exe := c.snap.Edition.BananaExe
	c.stateMu.RUnlock()
	if err := c.deps.Startup.EnsureBananaHiddenAutostart(exe); err != nil {
		c.logs.Add("error", "设置 Banana 隐藏自启失败", err.Error())
		c.notify()
		return err
	}
	c.logs.Add("info", "已配置 Banana 开机隐藏自启 (-h)", exe)
	c.Refresh()
	return nil
}

// --- Browser Management, Cloning & Templates ---

func (c *Coordinator) AddCustomBrowser(draft browser.CustomBrowserDraft) (browser.CustomBrowserRecord, error) {
	c.exclusiveOp.Lock()
	defer c.exclusiveOp.Unlock()
	regStore := &filesafety.JSONStore[browser.BrowserRegistryFile]{Path: c.deps.Paths.CustomBrowsersFile}
	rec, err := browser.AddCustomBrowser(regStore, draft)
	if err != nil {
		c.logs.Add("error", "添加自定义浏览器失败", err.Error())
		c.notify()
		return rec, err
	}
	c.logs.Add("info", "已添加自定义浏览器："+rec.Name, rec.ExePath)
	c.Refresh()
	return rec, nil
}

// IsBrowserBoundToAudio checks whether browserID currently occupies any 4-channel slot,
// isolated physical A1, or persisted Windows routing rule.
func (c *Coordinator) IsBrowserBoundToAudio(browserID string) bool {
	c.stateMu.RLock()
	defer c.stateMu.RUnlock()
	for _, bid := range c.draft.RoutingPlan.Slots {
		if bid == browserID {
			return true
		}
	}
	if slices.Contains(c.draft.RoutingPlan.IsolatedPhysical, browserID) {
		return true
	}
	for _, r := range c.snap.LastAppliedRules {
		if r.BrowserID == browserID {
			return true
		}
	}
	return false
}

func (c *Coordinator) RemoveCustomBrowser(browserID string) error {
	c.exclusiveOp.Lock()
	defer c.exclusiveOp.Unlock()

	c.stateMu.RLock()
	var normExe string
	for _, b := range c.snap.Browsers {
		if b.ID == browserID {
			normExe = normalizeRuleExeKey(b.ExePath)
			break
		}
	}
	c.stateMu.RUnlock()

	regStore := &filesafety.JSONStore[browser.BrowserRegistryFile]{Path: c.deps.Paths.CustomBrowsersFile}
	if err := browser.RemoveCustomBrowser(regStore, browserID); err != nil {
		return err
	}

	rlStore := &filesafety.JSONStore[audio.AppRoutingLedger]{Path: c.deps.Paths.AppAudioRoutingFile}
	led, lerr := rlStore.Load()
	var toReset, remaining []audio.AppAudioRule
	var resetWarn string
	if lerr != nil {
		resetWarn = fmt.Sprintf("读取音频路由账本失败: %v", lerr)
	} else {
		for _, r := range led.Rules {
			if r.BrowserID == browserID || (normExe != "" && normalizeRuleExeKey(r.ExePath) == normExe) {
				toReset = append(toReset, r)
			} else {
				remaining = append(remaining, r)
			}
		}
		if len(toReset) > 0 {
			if c.deps.Router == nil {
				resetWarn = "音频路由接口未初始化，无法清除系统路由"
			} else if rerr := c.deps.Router.ResetRoutingPlan(toReset); rerr != nil {
				stillOld := toReset
				var partial *audio.PartialResetError
				if errors.As(rerr, &partial) {
					stillOld = partial.Remaining
				}
				kept := mergeRoutingRulesByExe(stillOld, remaining)
				_ = audio.SaveAppRoutingLedgerState(rlStore, kept, true)
				c.stateMu.Lock()
				c.snap.LastAppliedRules = kept
				c.snap.RoutingLedgerIncomplete = true
				c.draft.RoutingPlan.Applied = false
				c.draft.RoutingPlan.Dirty = true
				c.stateMu.Unlock()
				resetWarn = audio.FormatHRESULT(rerr)
			} else if serr := audio.SaveAppRoutingLedgerState(rlStore, remaining, led.Incomplete); serr != nil {
				resetWarn = fmt.Sprintf("更新音频路由账本失败: %v", serr)
			} else {
				c.stateMu.Lock()
				c.snap.LastAppliedRules = remaining
				c.stateMu.Unlock()
			}
		}
	}

	c.stateMu.Lock()
	for k, v := range c.draft.RoutingPlan.Slots {
		if v == browserID {
			delete(c.draft.RoutingPlan.Slots, k)
			if resetWarn != "" || len(toReset) == 0 {
				c.draft.RoutingPlan.Dirty = true
			}
		}
	}
	iso := c.draft.RoutingPlan.IsolatedPhysical[:0]
	for _, id := range c.draft.RoutingPlan.IsolatedPhysical {
		if id != browserID {
			iso = append(iso, id)
		} else if resetWarn != "" || len(toReset) == 0 {
			c.draft.RoutingPlan.Dirty = true
		}
	}
	c.draft.RoutingPlan.IsolatedPhysical = iso
	if len(c.snap.LastAppliedRules) == 0 && !c.snap.RoutingLedgerIncomplete {
		c.draft.RoutingPlan.Applied = false
	}
	delete(c.draft.CloneItems, browserID)
	c.stateMu.Unlock()

	if resetWarn != "" {
		c.logs.Add("warn", "已移除自定义浏览器，但清除系统音频路由失败（可在系统声音页重试恢复）", resetWarn)
	} else if len(toReset) > 0 {
		c.logs.Add("info", "已移除自定义浏览器并清除关联 Windows 音频路由", browserID)
	} else {
		c.logs.Add("info", "已移除自定义浏览器", browserID)
	}
	c.Refresh()
	return nil
}

func (c *Coordinator) SetUserDataOverride(browserID, dir string) error {
	c.exclusiveOp.Lock()
	defer c.exclusiveOp.Unlock()
	regStore := &filesafety.JSONStore[browser.BrowserRegistryFile]{Path: c.deps.Paths.CustomBrowsersFile}
	if err := browser.SetUserDataOverride(regStore, browserID, dir); err != nil {
		return err
	}
	c.logs.Add("info", "已更新浏览器 User Data 目录", browserID+" -> "+dir)
	c.Refresh()
	return nil
}

func (c *Coordinator) SetCloneItem(item browser.BrowserCloneItem) {
	if item.Count > browser.MaxCloneCountPerBrowser {
		item.Count = browser.MaxCloneCountPerBrowser
	}
	c.stateMu.Lock()
	if c.draft.CloneItems == nil {
		c.draft.CloneItems = make(map[string]browser.BrowserCloneItem)
	}
	c.draft.CloneItems[item.BrowserID] = item
	c.stateMu.Unlock()
	c.notify()
}

func (c *Coordinator) SetBrowserStorageMode(mode browser.StorageMode) {
	c.stateMu.Lock()
	c.draft.StorageMode = mode
	c.stateMu.Unlock()
	c.notify()
}

func (c *Coordinator) SetWriteLocalStateFlags(on bool) {
	c.stateMu.Lock()
	c.draft.WriteLocalState = on
	c.stateMu.Unlock()
	c.notify()
}

func (c *Coordinator) SetStandaloneRootDir(dir string) {
	c.stateMu.Lock()
	c.draft.StandaloneRootDir = dir
	c.stateMu.Unlock()
	c.notify()
}

func (c *Coordinator) SetCloneNaming(dirPrefix, displayPrefix string, startIndex int) {
	c.stateMu.Lock()
	c.draft.DirPrefix = dirPrefix
	c.draft.DisplayPrefix = displayPrefix
	c.draft.StartIndex = max(1, startIndex)
	c.stateMu.Unlock()
	c.notify()
}

func (c *Coordinator) SetCloneOptions(skipExisting, cleanClientID bool) {
	c.stateMu.Lock()
	c.draft.SkipExisting = skipExisting
	c.draft.CleanClientID = cleanClientID
	c.stateMu.Unlock()
	c.notify()
}

func (c *Coordinator) SetAllCloneChecked(checked bool) {
	c.stateMu.Lock()
	if c.draft.CloneItems == nil {
		c.draft.CloneItems = make(map[string]browser.BrowserCloneItem)
	}
	for _, b := range c.snap.Browsers {
		if !b.Installed && !b.IsCustom {
			continue
		}
		it := c.draft.CloneItems[b.ID]
		it.BrowserID = b.ID
		it.Checked = checked
		if it.Count <= 0 {
			it.Count = max(1, c.draft.CloneCount)
		}
		if it.Source == "" {
			it.Source = browser.SourceBuiltin
		}
		c.draft.CloneItems[b.ID] = it
	}
	c.stateMu.Unlock()
	c.notify()
}

func (c *Coordinator) SetQuickCloneCount(count int) {
	count = min(browser.MaxCloneCountPerBrowser, max(1, count))
	c.stateMu.Lock()
	c.draft.CloneCount = count
	for id, it := range c.draft.CloneItems {
		it.Count = count
		c.draft.CloneItems[id] = it
	}
	c.stateMu.Unlock()
	c.notify()
}

func (c *Coordinator) ImportTemplateZips(zipPaths []string) browser.ImportBatchResult {
	c.exclusiveOp.Lock()
	defer c.exclusiveOp.Unlock()
	res := browser.ImportTemplateZips(zipPaths, c.deps.Paths.TemplatesDir)
	for _, m := range res.Imported {
		c.stateMu.Lock()
		it := c.draft.CloneItems[m.BrowserID]
		it.BrowserID = m.BrowserID
		it.Checked = true
		it.Source = browser.SourceImported
		it.TemplateID = m.ID
		if it.Count <= 0 {
			it.Count = 1
		}
		c.draft.CloneItems[m.BrowserID] = it
		c.stateMu.Unlock()
	}
	if len(res.Imported) > 0 {
		c.logs.Add("info", fmt.Sprintf("成功导入并自动归位 %d 份浏览器模板", len(res.Imported)), "")
	}
	for _, e := range res.Errors {
		c.logs.Add("error", "模板导入报错", e)
	}
	c.Refresh()
	return res
}

func (c *Coordinator) AssignUnassignedTemplate(u browser.UnassignedTemplate, browserID string) error {
	c.exclusiveOp.Lock()
	defer c.exclusiveOp.Unlock()
	m, err := browser.AssignUnassignedTemplate(u, browserID, c.deps.Paths.TemplatesDir)
	if err != nil {
		return err
	}
	c.stateMu.Lock()
	it := c.draft.CloneItems[browserID]
	it.BrowserID = browserID
	it.Checked = true
	it.Source = browser.SourceImported
	it.TemplateID = m.ID
	if it.Count <= 0 {
		it.Count = 1
	}
	c.draft.CloneItems[browserID] = it
	c.stateMu.Unlock()
	c.logs.Add("info", fmt.Sprintf("已将 %s 归类至 %s", u.ZipName, browserID), m.ID)
	c.Refresh()
	return nil
}

func (c *Coordinator) GenerateProfiles() ([]browser.CloneResultItem, error) {
	c.exclusiveOp.Lock()
	defer c.exclusiveOp.Unlock()

	c.stateMu.RLock()
	snap := c.snap
	draft := c.draft
	c.stateMu.RUnlock()

	routingApplied := len(snap.LastAppliedRules) > 0 && !snap.RoutingLedgerIncomplete && !draft.RoutingPlan.Dirty
	var captures []audio.Endpoint
	if !routingApplied && c.deps.Enum != nil {
		captures, _ = c.deps.Enum.ListEndpoints(audio.FlowCapture, false)
	}

	bMap := make(map[string]browser.BrowserEntry, len(snap.Browsers))
	fallbackPrimary := make(map[string]string)
	var items []browser.BrowserCloneItem
	for _, b := range snap.Browsers {
		bMap[b.ID] = b
		if it, ok := draft.CloneItems[b.ID]; ok && it.Checked {
			if len(captures) > 0 {
				if ranking := audio.ResolveFallbackCaptureRanking(draft.RoutingPlan, b.ID, captures); len(ranking) > 0 {
					it.FallbackAudioInputRanking = ranking
					fallbackPrimary[b.ID] = ranking[0]
				}
			}
			items = append(items, it)
		}
	}
	if len(items) == 0 {
		return nil, errors.New("请至少勾选一个目标浏览器")
	}

	req := browser.CloneBatchRequest{
		Mode:                        draft.StorageMode,
		Items:                       items,
		DirPrefix:                   draft.DirPrefix,
		DisplayPrefix:               draft.DisplayPrefix,
		StartIndex:                  max(1, draft.StartIndex),
		SkipExisting:                draft.SkipExisting,
		WriteAudioFlagsToLocalState: draft.WriteLocalState,
		RegisterInLocalState:        true,
		StandaloneRootDir:           draft.StandaloneRootDir,
		CleanClientID:               draft.CleanClientID,
	}
	ctx := browser.CloneContext{
		Browsers:     bMap,
		TemplatesDir: c.deps.Paths.TemplatesDir,
		RunningCheck: func(exePath string) (bool, error) {
			matches, err := c.deps.FindProcessesByExe(exePath)
			return len(matches) > 0, err
		},
		Now: c.deps.Now(),
	}

	results, err := browser.ExecuteCloneBatch(ctx, req)
	if err != nil {
		c.logs.Add("error", "批量生成浏览器 Profile 失败", err.Error())
		c.notify()
		return results, err
	}

	var okCount, skipCount, errCount int
	var regWritten, regExisting, regNeedsLaunch, regFailed int
	var lastDir string
	var fallbackNotes []string
	var regFailNotes []string
	seenFallback := make(map[string]struct{})
	seenRegFail := make(map[string]bool)
	for _, r := range results {
		switch r.LocalStateStatus {
		case browser.LocalStateRegWritten:
			regWritten++
		case browser.LocalStateRegExisting:
			regExisting++
		case browser.LocalStateRegNeedsLaunch:
			regNeedsLaunch++
		case browser.LocalStateRegFailed:
			regFailed++
			if r.LocalStateNote != "" && !seenRegFail[r.BrowserID] {
				seenRegFail[r.BrowserID] = true
				regFailNotes = append(regFailNotes, fmt.Sprintf("%s: %s", r.BrowserID, r.LocalStateNote))
			}
		}
		if r.Err != nil {
			errCount++
			c.logs.Add("error", fmt.Sprintf("%s 生成失败", r.BrowserID), r.Err.Error())
		} else if r.Skipped {
			skipCount++
			lastDir = filepath.Dir(r.FullPath)
		} else {
			okCount++
			lastDir = filepath.Dir(r.FullPath)
			if mic := fallbackPrimary[r.BrowserID]; mic != "" {
				if _, seen := seenFallback[r.BrowserID]; !seen {
					seenFallback[r.BrowserID] = struct{}{}
					lbl := bMap[r.BrowserID].ShortLabel
					if lbl == "" {
						lbl = r.BrowserID
					}
					fallbackNotes = append(fallbackNotes, fmt.Sprintf("%s→%s", lbl, mic))
				}
			}
		}
	}

	c.stateMu.Lock()
	if okCount > 0 || skipCount > 0 {
		c.step3Generated = true
	}
	if lastDir != "" {
		c.lastCloneOut = lastDir
	}
	c.lastCloneItems = results
	c.updateReviewAutoStatusesLocked()
	c.stateMu.Unlock()

	c.logs.Add("info", fmt.Sprintf("Profile 生成完成：新建 %d，跳过已存在 %d，失败 %d", okCount, skipCount, errCount), lastDir)
	if regWritten > 0 || regExisting > 0 || regNeedsLaunch > 0 || regFailed > 0 {
		lvl := "info"
		if regFailed > 0 {
			lvl = "warn"
		}
		c.logs.Add(lvl, fmt.Sprintf("Local State 注册：新写入 %d，已存在 %d，运行中待拉起 %d，异常 %d", regWritten, regExisting, regNeedsLaunch, regFailed), strings.Join(regFailNotes, "；"))
	}
	if len(fallbackNotes) > 0 {
		c.logs.Add("info", "未应用系统 4 通道路由，已为新配置写入虚拟麦克风兜底（播放端仍需在「系统声音」应用路由）", strings.Join(fallbackNotes, "；"))
	}
	c.notify()
	if errCount > 0 && okCount == 0 && skipCount == 0 {
		return results, results[0].Err
	}
	return results, nil
}

// LastCloneResults returns the most recent batch generation results.
func (c *Coordinator) LastCloneResults() []browser.CloneResultItem {
	c.stateMu.RLock()
	defer c.stateMu.RUnlock()
	return append([]browser.CloneResultItem(nil), c.lastCloneItems...)
}

// --- Drivers ---

func (c *Coordinator) InstallOfficialDriver(id driver.DriverID) error {
	c.exclusiveOp.Lock()
	defer c.exclusiveOp.Unlock()
	entry, ok := driver.Catalog[id]
	if !ok || !entry.SupportsAutoDownload {
		return fmt.Errorf("%s 不支持固定哈希自动下载", id)
	}
	cacheDir := filepath.Join(c.deps.Paths.AppDataDir, "cache")
	zipDest := filepath.Join(cacheDir, string(id)+".zip")
	c.logs.Add("info", "正在下载 "+entry.DisplayName+"...", entry.DownloadURL)
	c.notify()

	if err := c.deps.DownloadFile(context.Background(), entry.DownloadURL, zipDest); err != nil {
		c.logs.Add("error", entry.DisplayName+" 下载失败", err.Error())
		c.notify()
		return err
	}
	if err := driver.VerifyOfficialArchive(c.deps.Verifier, entry, zipDest); err != nil {
		c.logs.Add("error", entry.DisplayName+" 校验失败", err.Error())
		c.notify()
		return err
	}
	if err := c.deps.ElevatedDriverInstall(id, zipDest, entry.ExpectedSHA256); err != nil {
		c.logs.Add("error", entry.DisplayName+" 安装失败", err.Error())
		c.notify()
		return err
	}
	c.logs.Add("info", entry.DisplayName+" 安装向导已结束（若尚未出现端点请重启电脑）", "")
	c.Refresh()
	return nil
}

func (c *Coordinator) CheckLocalDriver(id driver.DriverID, filePath string) (driver.LocalPackageCheck, error) {
	return driver.CheckLocalPackage(c.deps.Verifier, id, filePath)
}

func (c *Coordinator) InstallLocalDriver(id driver.DriverID, filePath, confirmedSHA string) error {
	c.exclusiveOp.Lock()
	defer c.exclusiveOp.Unlock()
	if err := c.deps.ElevatedDriverInstall(id, filePath, confirmedSHA); err != nil {
		c.logs.Add("error", "本地安装包安装失败", err.Error())
		c.notify()
		return err
	}
	c.logs.Add("info", "本地安装包安装完成（如为首次装驱动请重启电脑生效）", filePath)
	c.Refresh()
	return nil
}

func (c *Coordinator) installBananaFromManifestLocked(ctx context.Context, manifest driver.WinGetManifest) error {
	u, err := driver.ValidateDownloadURL(manifest.InstallerURL)
	if err != nil {
		return err
	}
	if !strings.EqualFold(u.Hostname(), "download.vb-audio.com") {
		return fmt.Errorf("拒绝从非官方主机下载 Banana: %s", u.Hostname())
	}
	if len(manifest.InstallerSHA256) != 64 {
		return fmt.Errorf("WinGet 清单 SHA-256 格式无效: %q", manifest.InstallerSHA256)
	}
	cacheDir := filepath.Join(c.deps.Paths.AppDataDir, "cache")
	zipDest := filepath.Join(cacheDir, "banana.zip")
	if err := c.deps.DownloadFile(ctx, manifest.InstallerURL, zipDest); err != nil {
		return err
	}
	gotSHA, err := c.deps.Verifier.FileSHA256(zipDest)
	if err != nil {
		return err
	}
	if !strings.EqualFold(gotSHA, manifest.InstallerSHA256) {
		return fmt.Errorf("Banana 官方包 SHA-256 校验失败 (got=%s, want=%s)", gotSHA, manifest.InstallerSHA256)
	}
	return c.deps.ElevatedDriverInstall(driver.DriverBanana, zipDest, manifest.InstallerSHA256)
}

func (c *Coordinator) InstallBananaWinGet(confirmedUpgrade bool) error {
	c.exclusiveOp.Lock()
	defer c.exclusiveOp.Unlock()
	mode := driver.WinGetInstallOnly
	if confirmedUpgrade {
		mode = driver.WinGetConfirmedUpgrade
	}
	out, err := c.deps.RunWinGet(context.Background(), mode, func() bool {
		st := c.deps.DetectEditions(c.deps.Paths.VMDocumentsDir, startup.AutostartState{})
		return st.BananaInstalled
	})
	if err != nil {
		if confirmedUpgrade && out.RawExitCode == driver.WinGetExitNoInstalledPackage && out.BananaExeFound {
			ed := c.deps.DetectEditions(c.deps.Paths.VMDocumentsDir, startup.AutostartState{})
			bananaExe := ed.BananaExe
			if bananaExe == "" {
				c.stateMu.RLock()
				bananaExe = c.snap.Edition.BananaExe
				c.stateMu.RUnlock()
			}
			manifest, merr := c.deps.QueryBananaManifest(context.Background())
			localVer, verr := c.deps.ReadExeVersion(bananaExe)
			if merr == nil && verr == nil {
				if driver.CompareDottedVersion(localVer, manifest.Version) >= 0 {
					c.logs.Add("info", fmt.Sprintf("VoiceMeeter Banana 已为最新版本 (v%s)", localVer), "本机为官网手动安装，已通过 WinGet 清单核对版本")
					c.Refresh()
					return nil
				}
				c.logs.Add("info", fmt.Sprintf("检测到 VoiceMeeter Banana 新版本 v%s（当前 v%s），正在从官方源校验下载...", manifest.Version, localVer), manifest.InstallerURL)
				c.notify()
				if ierr := c.installBananaFromManifestLocked(context.Background(), manifest); ierr != nil {
					c.logs.Add("error", "VoiceMeeter Banana 官方包升级失败", ierr.Error())
					c.notify()
					return ierr
				}
				c.logs.Add("info", fmt.Sprintf("VoiceMeeter Banana v%s 安装向导已结束（若旧版需先卸载，请按向导卸载并重启后再次运行）", manifest.Version), "")
				c.Refresh()
				return nil
			}
		}
		c.logs.Add("error", "WinGet 安装 VoiceMeeter Banana 失败", err.Error())
		c.notify()
		return err
	}
	c.logs.Add("info", out.Message, "")
	c.Refresh()
	return nil
}

// ReinstallBanana downloads the official VoiceMeeter Banana package listed by WinGet,
// verifies its SHA-256 and VB-Audio Authenticode signature, and launches the elevated installer.
func (c *Coordinator) ReinstallBanana() error {
	c.exclusiveOp.Lock()
	defer c.exclusiveOp.Unlock()
	manifest, err := c.deps.QueryBananaManifest(context.Background())
	if err != nil {
		c.logs.Add("error", "获取 VoiceMeeter Banana 官方清单失败", err.Error())
		c.notify()
		return err
	}
	c.logs.Add("info", fmt.Sprintf("正在下载 VoiceMeeter Banana v%s 官方安装包...", manifest.Version), manifest.InstallerURL)
	c.notify()
	if err := c.installBananaFromManifestLocked(context.Background(), manifest); err != nil {
		c.logs.Add("error", "VoiceMeeter Banana 重新安装失败", err.Error())
		c.notify()
		return err
	}
	c.logs.Add("info", fmt.Sprintf("VoiceMeeter Banana v%s 安装向导已结束（若提示卸载或需重启，请按向导提示完成）", manifest.Version), "")
	c.Refresh()
	return nil
}

// --- Review ---

func (c *Coordinator) OpenReviewItem(id review.ReviewItemID) error {
	c.stateMu.RLock()
	bananaRunning := c.snap.Edition.BananaRunning
	ctx := review.LaunchContext{
		BananaExe:      c.snap.Edition.BananaExe,
		VMDocumentsDir: c.deps.Paths.VMDocumentsDir,
		ProfileDir:     c.lastCloneOut,
	}
	if ctx.ProfileDir == "" && len(c.snap.Browsers) > 0 {
		ctx.ProfileDir = c.snap.Browsers[0].EffectiveUserDataDir
	}
	c.stateMu.RUnlock()

	openedViaRemote := false
	if id == review.ItemVMWindow && bananaRunning && c.deps.Remote != nil {
		if err := c.deps.Remote.ShowWindow(); err == nil {
			openedViaRemote = true
		}
	}
	if !openedViaRemote {
		if err := c.deps.OpenReview(id, ctx); err != nil {
			c.logs.Add("error", "打开复查项失败", err.Error())
			c.notify()
			return err
		}
	}
	c.stateMu.Lock()
	for i := range c.draft.ReviewStates {
		if c.draft.ReviewStates[i].ID == id {
			c.draft.ReviewStates[i].Opened = true
		}
	}
	c.stateMu.Unlock()
	c.notify()
	return nil
}

func (c *Coordinator) SetReviewChecked(id review.ReviewItemID, checked bool) {
	c.stateMu.Lock()
	for i := range c.draft.ReviewStates {
		if c.draft.ReviewStates[i].ID == id {
			c.draft.ReviewStates[i].Checked = checked
		}
	}
	c.stateMu.Unlock()
	c.notify()
}

func (c *Coordinator) ResetReview() {
	c.stateMu.Lock()
	for i := range c.draft.ReviewStates {
		c.draft.ReviewStates[i].Opened = false
		c.draft.ReviewStates[i].Checked = false
	}
	c.updateReviewAutoStatusesLocked()
	c.stateMu.Unlock()
	c.notify()
}

// --- Helpers ---

func (c *Coordinator) QuickProgress() QuickSetupProgress {
	c.stateMu.RLock()
	defer c.stateMu.RUnlock()
	return EvaluateQuickSetup(c.snap, c.draft, c.step3Generated)
}

func (c *Coordinator) IsPotatoLocked() bool {
	c.stateMu.RLock()
	defer c.stateMu.RUnlock()
	return c.isPotatoLocked(c.snap, c.draft)
}

func (c *Coordinator) probeFreshEdition() voicemeeter.EditionState {
	var startupSt startup.AutostartState
	if c.deps.Startup != nil {
		startupSt = c.deps.Startup.Scan()
	}
	return c.deps.DetectEditions(c.deps.Paths.VMDocumentsDir, startupSt)
}

func (c *Coordinator) isPotatoLocked(snap AppSnapshot, draft UserDraft) bool {
	return isEditionPotatoLocked(snap.Edition, draft.PotatoConfirmedOnce)
}

func (c *Coordinator) selectedA1Selection(snap AppSnapshot, a1ID string) (voicemeeter.PhysicalOutputSelection, error) {
	for _, ep := range snap.PhysicalOutputs {
		if ep.ID == a1ID {
			src := "user_selected"
			if snap.DefaultAudio.PreCapturedPhysicalOut != nil && snap.DefaultAudio.PreCapturedPhysicalOut.ID == ep.ID {
				src = "pre_captured"
			}
			return voicemeeter.PhysicalOutputSelection{
				EndpointID:   ep.ID,
				FriendlyName: ep.FriendlyName,
				MMEName:      voicemeeter.TruncateMMEName(ep.FriendlyName),
				Source:       src,
			}, nil
		}
	}
	return voicemeeter.PhysicalOutputSelection{}, errors.New("请先在下拉列表选择有效物理监听设备 Output A1")
}

func (c *Coordinator) vmWorkflowDeps() voicemeeter.WorkflowDeps {
	return voicemeeter.WorkflowDeps{
		Remote:       c.deps.Remote,
		Registry:     c.deps.Registry,
		LaunchBanana: c.deps.LaunchBanana,
		StopBanana: func() error {
			c.stateMu.RLock()
			ed := c.snap.Edition
			c.stateMu.RUnlock()
			return voicemeeter.StopBananaGraceful(voicemeeter.WorkflowDeps{Remote: c.deps.Remote}, ed, false)
		},
		WaitRunning: func(timeout time.Duration) bool {
			deadline := time.Now().Add(timeout)
			for time.Now().Before(deadline) {
				ed := c.deps.DetectEditions(c.deps.Paths.VMDocumentsDir, startup.AutostartState{})
				if ed.BananaRunning {
					return true
				}
				time.Sleep(250 * time.Millisecond)
			}
			return false
		},
	}
}

func browserCandidatesFromEntries(entries []browser.BrowserEntry) []audio.BrowserCandidate {
	var out []audio.BrowserCandidate
	for _, b := range entries {
		if b.Installed && b.ExePath != "" {
			out = append(out, audio.BrowserCandidate{
				ID:          b.ID,
				DisplayName: b.DisplayName,
				ExePath:     b.ExePath,
			})
		}
	}
	return out
}

func routingPlanFromRules(rules []audio.AppAudioRule) audio.RoutingPlan {
	p := audio.RoutingPlan{
		Slots:   make(map[audio.ChannelSlot]string, 4),
		Applied: len(rules) > 0,
	}
	for _, r := range rules {
		if r.Slot == audio.SlotPhysicalA1 {
			p.IsolatedPhysical = append(p.IsolatedPhysical, r.BrowserID)
		} else {
			p.Slots[r.Slot] = r.BrowserID
		}
	}
	return p
}

func hasEndpointMatching(eps []audio.Endpoint, fn func(audio.Endpoint) bool) bool {
	for _, ep := range eps {
		if fn(ep) {
			return true
		}
	}
	return false
}

func endpointExists(eps []audio.Endpoint, id string) bool {
	if id == "" {
		return false
	}
	for _, ep := range eps {
		if ep.ID == id {
			return true
		}
	}
	return false
}

func summarizeSnapshot(s AppSnapshot) string {
	var missing []string
	for _, id := range []driver.DriverID{driver.DriverBanana, driver.DriverVBCable, driver.DriverVACLite} {
		st := s.Drivers[id]
		if st.Readiness == driver.ReadinessInstalledPendingReboot {
			return fmt.Sprintf("需重启生效：%s 已安装但尚无虚拟音频端点", st.DisplayName)
		}
		if st.Readiness != driver.ReadinessReady {
			missing = append(missing, st.DisplayName)
		}
	}
	if len(missing) > 0 {
		return "待准备：" + strings.Join(missing, "、")
	}
	if s.DefaultAudio.AlignedToBanana {
		return "就绪：驱动已齐备，系统声音已对齐 VoiceMeeter"
	}
	return "就绪：全部驱动已就绪，可应用立体音配置"
}

// Paths returns resolved workspace paths.
func (c *Coordinator) Paths() filesafety.Paths { return c.deps.Paths }

// Logs exposes LogRing for clipboard copy.
func (c *Coordinator) Logs() *LogRing { return c.logs }

// LaunchMasterTemplate creates (if needed) and launches an isolated browser window for master editing.
func (c *Coordinator) LaunchMasterTemplate(browserID string) (string, error) {
	return c.CreateMasterTemplate(browserID, "", true, true)
}

// CreateMasterTemplate initializes a browser master template (optionally writing audio flags and opening it).
func (c *Coordinator) CreateMasterTemplate(browserID, customName string, writeAudioFlags bool, launchWindow bool) (string, error) {
	c.exclusiveOp.Lock()
	defer c.exclusiveOp.Unlock()

	c.stateMu.RLock()
	var target browser.BrowserEntry
	for _, b := range c.snap.Browsers {
		if b.ID == browserID {
			target = b
			break
		}
	}
	c.stateMu.RUnlock()
	if !target.Installed {
		err := fmt.Errorf("未检测到 %s 可执行文件", browserID)
		c.logs.Add("error", "创建母版模板失败", err.Error())
		c.notify()
		return "", err
	}
	tplName := strings.TrimSpace(customName)
	if tplName == "" {
		tplName = target.DisplayName + " 母版"
	}
	tplDir, _, err := browser.InitMasterTemplate(c.deps.Paths.TemplatesDir, browserID, tplName, target.MajorVersion, writeAudioFlags)
	if err != nil {
		c.logs.Add("error", "创建母版模板失败", err.Error())
		c.notify()
		return "", err
	}
	ud := filepath.Join(tplDir, "user-data")
	if launchWindow {
		if err := browser.LaunchMasterWindow(target.ExePath, ud); err != nil {
			c.logs.Add("error", "打开母版窗口失败", err.Error())
			c.notify()
			return "", err
		}
		c.logs.Add("info", "已打开独立母版配置窗口", ud)
	} else {
		c.logs.Add("info", "已新建空白母版目录", ud)
	}
	c.Refresh()
	return tplDir, nil
}

// ExportStereoXML exports the generated Banana stereo XML template to destPath without modifying Banana.
func (c *Coordinator) ExportStereoXML(destPath string) error {
	if strings.TrimSpace(destPath) == "" {
		return errors.New("导出路径为空")
	}
	c.exclusiveOp.Lock()
	defer c.exclusiveOp.Unlock()

	c.stateMu.RLock()
	snap := c.snap
	draft := c.draft
	c.stateMu.RUnlock()

	a1Sel, err := c.selectedA1Selection(snap, draft.SelectedA1ID)
	if err != nil {
		return err
	}
	spec := voicemeeter.DefaultStereoConfigSpec(a1Sel, c.deps.Paths.VMDocumentsDir, c.deps.Now())
	data, err := voicemeeter.BuildBananaXML(spec)
	if err != nil {
		return err
	}
	if err := filesafety.WriteFileAtomic(destPath, data, 0o644); err != nil {
		c.logs.Add("error", "导出立体音 XML 失败", err.Error())
		c.notify()
		return err
	}
	c.logs.Add("info", "已导出立体音 XML 配置", destPath)
	c.notify()
	return nil
}

// OpenFolder opens an existing local folder in Windows Explorer.
func (c *Coordinator) OpenFolder(dir string) error {
	if err := review.OpenFolder(dir); err != nil {
		c.logs.Add("error", "打开目录失败", err.Error())
		c.notify()
		return err
	}
	return nil
}

// OpenStartupFolder opens the user's shell:startup folder in Windows Explorer.
func (c *Coordinator) OpenStartupFolder() error {
	if err := review.OpenStartupFolder(); err != nil {
		c.logs.Add("error", "打开开机启动文件夹失败", err.Error())
		c.notify()
		return err
	}
	return nil
}

// CloneLaunchPlan summarizes which results from the latest clone batch qualify for batch launch.
type CloneLaunchPlan struct {
	Targets         []browser.CloneResultItem
	RegisteredCount int
	DeferredByCap   int
	AllStandalone   bool
}

func selectCloneLaunchPlan(results []browser.CloneResultItem) CloneLaunchPlan {
	var plan CloneLaunchPlan
	allStandalone := true
	seenBrowser := make(map[string]bool)
	for _, r := range results {
		if r.Err != nil {
			continue
		}
		if r.Mode != browser.ModeStandalone &&
			(r.LocalStateStatus == browser.LocalStateRegWritten || r.LocalStateStatus == browser.LocalStateRegExisting) {
			plan.RegisteredCount++
			continue
		}
		if seenBrowser[r.BrowserID] {
			plan.DeferredByCap++
			continue
		}
		seenBrowser[r.BrowserID] = true
		if r.Mode != browser.ModeStandalone {
			allStandalone = false
		}
		plan.Targets = append(plan.Targets, r)
	}
	plan.AllStandalone = len(plan.Targets) > 0 && allStandalone
	return plan
}

// LastCloneLaunchPlan returns the capped per-browser launch plan for the most recent clone batch.
func (c *Coordinator) LastCloneLaunchPlan() CloneLaunchPlan {
	return selectCloneLaunchPlan(c.LastCloneResults())
}

func (c *Coordinator) launchProfileResultQuiet(item browser.CloneResultItem) error {
	b, _ := c.findBrowserEntry(item.BrowserID)
	if b.ExePath == "" {
		return errors.New("未找到该浏览器的可执行文件")
	}
	if item.Mode == browser.ModeStandalone {
		return c.deps.LaunchBrowserStandalone(b.ExePath, item.FullPath)
	}
	userDataDir := ""
	if b.IsCustom || b.UserDataOverridden {
		if fp := strings.TrimSpace(item.FullPath); fp != "" {
			userDataDir = strings.TrimSpace(filepath.Dir(fp))
		} else {
			userDataDir = strings.TrimSpace(b.EffectiveUserDataDir)
		}
	}
	return c.deps.LaunchBrowserFirstRegister(b.ExePath, item.ProfileDirName, userDataDir)
}

// LaunchProfileResult starts a browser window for one generated or skipped clone result.
func (c *Coordinator) LaunchProfileResult(item browser.CloneResultItem) error {
	err := c.launchProfileResultQuiet(item)
	if item.Mode == browser.ModeStandalone {
		if err != nil {
			c.logs.Add("error", "临时测试启动失败", err.Error())
		} else {
			c.logs.Add("info", "已拉起独立目录临时测试", item.FullPath)
		}
		c.notify()
		return err
	}
	if err != nil {
		c.logs.Add("error", "首次拉起注册失败", err.Error())
		c.notify()
		return err
	}
	b, _ := c.findBrowserEntry(item.BrowserID)
	c.logs.Add("info", "已拉起首次注册："+item.ProfileDirName, b.ExePath)
	c.notify()
	return nil
}

// LaunchLastCloneResults launches at most one pending Profile per browser from the most recent clone batch.
func (c *Coordinator) LaunchLastCloneResults() (int, error) {
	plan := c.LastCloneLaunchPlan()
	if len(plan.Targets) == 0 {
		if plan.RegisteredCount > 0 {
			return 0, nil
		}
		return 0, errors.New("当前没有可启动的已生成 Profile")
	}

	launched := 0
	var errs []error
	for _, item := range plan.Targets {
		if err := c.launchProfileResultQuiet(item); err != nil {
			errs = append(errs, fmt.Errorf("%s/%s: %w", item.BrowserID, item.ProfileDirName, err))
			c.logs.Add("error", fmt.Sprintf("启动 %s/%s 失败", item.BrowserID, item.ProfileDirName), err.Error())
			continue
		}
		launched++
	}

	if len(errs) > 0 {
		c.logs.Add("warn", fmt.Sprintf("批量启动完成：成功 %d，失败 %d", launched, len(errs)), "")
	} else if plan.AllStandalone {
		c.logs.Add("info", fmt.Sprintf("已批量启动 %d 个独立目录测试窗口（每浏览器最多 1 个）", launched), "")
	} else if plan.DeferredByCap > 0 {
		c.logs.Add("info", fmt.Sprintf("已批量启动 %d 个待注册 Profile（每浏览器最多 1 个；其余 %d 个可逐行启动或关闭浏览器后重新生成静默注册）", launched, plan.DeferredByCap), "")
	} else {
		c.logs.Add("info", fmt.Sprintf("已批量启动 %d 个待注册 Profile（窗口加载后关闭即可写入 Local State）", launched), "")
	}
	c.notify()
	return launched, errors.Join(errs...)
}

// LaunchProfileFirstRegister starts a target browser with --profile-directory to register a sub-Profile.
func (c *Coordinator) LaunchProfileFirstRegister(browserID, profileDirName string) error {
	return c.LaunchProfileResult(browser.CloneResultItem{
		BrowserID:      browserID,
		Mode:           browser.ModeUserData,
		ProfileDirName: profileDirName,
	})
}

// LaunchProfileStandaloneTest starts a standalone --user-data-dir browser instance for temporary testing.
func (c *Coordinator) LaunchProfileStandaloneTest(browserID, fullPath string) error {
	return c.LaunchProfileResult(browser.CloneResultItem{
		BrowserID: browserID,
		Mode:      browser.ModeStandalone,
		FullPath:  fullPath,
	})
}

func (c *Coordinator) findBrowserEntry(browserID string) (browser.BrowserEntry, bool) {
	c.stateMu.RLock()
	defer c.stateMu.RUnlock()
	for _, b := range c.snap.Browsers {
		if b.ID == browserID {
			return b, true
		}
	}
	return browser.BrowserEntry{}, false
}

// FormatAudioDiagnostics returns a structured system audio + HRESULT diagnostic report for clipboard copy.
func (c *Coordinator) FormatAudioDiagnostics() string {
	c.stateMu.RLock()
	snap := c.snap
	draft := c.draft
	c.stateMu.RUnlock()

	var b strings.Builder
	b.WriteString("=== StereoKit 系统声音诊断信息 ===\n")
	if snap.DefaultAudio.ProbeError != nil {
		fmt.Fprintf(&b, "默认端点探测异常: %s\n", audio.FormatHRESULT(snap.DefaultAudio.ProbeError))
	}
	roles := []string{"Console", "Multimedia", "Communications"}
	for i, name := range roles {
		fmt.Fprintf(&b, "默认播放[%s]: %s\n", name, snap.DefaultAudio.Render[i].FriendlyName)
		fmt.Fprintf(&b, "默认录制[%s]: %s\n", name, snap.DefaultAudio.Capture[i].FriendlyName)
	}
	fmt.Fprintf(&b, "全局对齐 Banana: %v\n", snap.DefaultAudio.AlignedToBanana)
	if ex, ok := snap.ExclusiveStates[draft.SelectedA1ID]; ok {
		if ex.ProbeError != nil {
			fmt.Fprintf(&b, "A1 独占探测 (%s): ERROR %s\n", ex.FriendlyName, audio.FormatHRESULT(ex.ProbeError))
		} else {
			fmt.Fprintf(&b, "A1 独占 (%s): AllowExclusive=%v, Priority=%v\n", ex.FriendlyName, ex.AllowExclusive, ex.ExclusivePriority)
		}
	} else {
		b.WriteString("A1 独占: 未选择有效物理 A1\n")
	}
	fmt.Fprintf(&b, "Potato 保护锁: %v (DiskOnly=%v)\n", c.isPotatoLocked(snap, draft), snap.Edition.PotatoDiskOnly())
	fmt.Fprintf(&b, "不可达虚拟端点: 活跃 %d 个 / 已隐藏账本 %d 个\n", len(snap.UnreachableEndpoints), len(snap.DisabledLedger.Items))
	for _, ep := range snap.UnreachableEndpoints {
		flowName := "Playback"
		if ep.Flow == audio.FlowCapture {
			flowName = "Recording"
		}
		fmt.Fprintf(&b, "  - [%s] %s (%s)\n", flowName, ep.FriendlyName, ep.ID)
	}
	b.WriteString("\n--- 最近警告/错误日志 ---\n")
	for _, e := range c.logs.Entries() {
		if e.Level == "warn" || e.Level == "error" {
			fmt.Fprintf(&b, "[%s] [%s] %s | %s\n", e.Timestamp.Format("15:04:05"), strings.ToUpper(e.Level), e.ShortSummary, e.Detail)
		}
	}
	return b.String()
}

// TrimMasterTemplate trims and optionally sanitizes a template directory.
func (c *Coordinator) TrimMasterTemplate(tplDir string, opts browser.TrimOptions) (browser.TrimReport, error) {
	c.exclusiveOp.Lock()
	defer c.exclusiveOp.Unlock()

	rep, err := browser.TrimTemplateUserData(filepath.Join(tplDir, "user-data"), opts)
	if err != nil {
		c.logs.Add("error", "母版瘦身失败", err.Error())
		c.notify()
		return rep, err
	}
	var updatedMeta *browser.TemplateMeta
	if meta, merr := browser.LoadTemplateMeta(tplDir); merr == nil {
		meta.TrimmedAt = c.deps.Now()
		meta.SizeBeforeBytes = rep.BytesBefore
		meta.SizeAfterBytes = rep.BytesAfter
		meta.Sanitized = opts.SanitizeIdentity
		_ = browser.SaveTemplateMeta(tplDir, meta)
		updatedMeta = &meta
	}
	c.stateMu.Lock()
	c.lastTrimReport = &rep
	if updatedMeta != nil {
		if list, ok := c.snap.ImportedTemplates[updatedMeta.BrowserID]; ok {
			cp := append([]browser.TemplateMeta(nil), list...)
			for i := range cp {
				if cp[i].ID == updatedMeta.ID {
					cp[i] = *updatedMeta
				}
			}
			c.snap.ImportedTemplates[updatedMeta.BrowserID] = cp
		}
	}
	c.stateMu.Unlock()
	c.logs.Add("info", fmt.Sprintf("母版瘦身完成：节省 %.1f%%", rep.SavedPercent), tplDir)
	c.warnUnpackedExtensions(rep.UnpackedExtensions)
	c.notify()
	return rep, nil
}

// LastTrimReport returns the latest trim summary if any.
func (c *Coordinator) LastTrimReport() *browser.TrimReport {
	c.stateMu.RLock()
	defer c.stateMu.RUnlock()
	return c.lastTrimReport
}

// OpenExistingMasterWindow launches a browser window against an existing master template user-data directory.
func (c *Coordinator) OpenExistingMasterWindow(browserID, templateID string) error {
	b, _ := c.findBrowserEntry(browserID)
	exe := b.ExePath
	if exe == "" {
		err := fmt.Errorf("未检测到 %s 可执行文件", browserID)
		c.logs.Add("error", "打开已有母版窗口失败", err.Error())
		c.notify()
		return err
	}
	tplDir, rerr := browser.ResolveTemplateDir(c.deps.Paths.TemplatesDir, browserID, templateID)
	if rerr != nil {
		c.logs.Add("error", "打开已有母版窗口失败", rerr.Error())
		c.notify()
		return rerr
	}
	ud := filepath.Join(tplDir, "user-data")
	if _, err := os.Stat(ud); err != nil {
		err = fmt.Errorf("母版目录不存在: %s", ud)
		c.logs.Add("error", "打开已有母版窗口失败", err.Error())
		c.notify()
		return err
	}
	if err := browser.LaunchMasterWindow(exe, ud); err != nil {
		c.logs.Add("error", "打开已有母版窗口失败", err.Error())
		c.notify()
		return err
	}
	c.logs.Add("info", "已打开母版窗口："+templateID, ud)
	c.notify()
	return nil
}

// DeleteMasterTemplate removes a specific template and clears any clone references pointing to it.
func (c *Coordinator) DeleteMasterTemplate(browserID, templateID string) error {
	c.exclusiveOp.Lock()
	defer c.exclusiveOp.Unlock()
	if err := browser.DeleteTemplate(c.deps.Paths.TemplatesDir, browserID, templateID); err != nil {
		c.logs.Add("error", "删除母版失败", err.Error())
		c.notify()
		return err
	}
	c.stateMu.Lock()
	if it, ok := c.draft.CloneItems[browserID]; ok && it.TemplateID == templateID {
		it.Source = browser.SourceBuiltin
		it.TemplateID = ""
		c.draft.CloneItems[browserID] = it
	}
	c.stateMu.Unlock()
	c.logs.Add("info", "已删除母版模板："+templateID, browserID)
	c.Refresh()
	return nil
}

// ResolveCustomBrowserSelection parses a .exe or .lnk using LinkReader only.
func (c *Coordinator) ResolveCustomBrowserSelection(path string) (browser.CustomBrowserDraft, error) {
	return browser.ResolveCustomSelection(path, c.deps.Links)
}

// ParseExternalXML parses and validates a user-chosen VoiceMeeter Banana XML file via the Facade.
func (c *Coordinator) ParseExternalXML(xmlPath string) (voicemeeter.XMLPreview, error) {
	prev, err := voicemeeter.LoadAndParseXML(xmlPath)
	if err != nil {
		c.logs.Add("error", "解析外部 XML 失败", err.Error())
		c.notify()
		return prev, err
	}
	return prev, nil
}

// ExportSingleTemplateZip exports one master template directory to a ZIP file via the Facade.
func (c *Coordinator) ExportSingleTemplateZip(tplDir, outZipPath string) error {
	c.exclusiveOp.Lock()
	defer c.exclusiveOp.Unlock()
	if err := browser.ExportSingleTemplateZip(tplDir, outZipPath); err != nil {
		c.logs.Add("error", "导出单浏览器模板失败", err.Error())
		c.notify()
		return err
	}
	c.logs.Add("info", "已导出单浏览器模板 ZIP", outZipPath)
	c.warnUnpackedExtensions(browser.DetectUnpackedExtensions(filepath.Join(tplDir, "user-data")))
	c.notify()
	return nil
}

// ExportBundleZip exports multiple browsers' master templates into a bundle ZIP via the Facade.
func (c *Coordinator) ExportBundleZip(templatesByBrowser map[string]string, outZipPath string) error {
	c.exclusiveOp.Lock()
	defer c.exclusiveOp.Unlock()
	if err := browser.ExportBundleZip(templatesByBrowser, outZipPath); err != nil {
		c.logs.Add("error", "导出合集包失败", err.Error())
		c.notify()
		return err
	}
	c.logs.Add("info", "已导出多浏览器合集包 ZIP", outZipPath)
	for _, tplDir := range templatesByBrowser {
		c.warnUnpackedExtensions(browser.DetectUnpackedExtensions(filepath.Join(tplDir, "user-data")))
	}
	c.notify()
	return nil
}

func (c *Coordinator) warnUnpackedExtensions(unpacked []string) {
	if len(unpacked) > 0 {
		c.logs.Add("warn", "检测到未打包本地扩展（含本机路径且未包含本体，外发前建议先在母版移除）", strings.Join(unpacked, "; "))
	}
}

// DiscardUnassignedTemplates cleans up temp staging folders when the user closes the assignment modal.
func (c *Coordinator) DiscardUnassignedTemplates(items []browser.UnassignedTemplate) {
	browser.CleanupUnassignedTemplates(items)
}
