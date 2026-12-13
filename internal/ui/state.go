package ui

import (
	"fmt"
	"strconv"
	"strings"
	"sync"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"

	"stereo-kit/internal/app"
	"stereo-kit/internal/browser"
	"stereo-kit/internal/driver"
	"stereo-kit/internal/voicemeeter"
)

// UIState bridges Coordinator state to MyGo reactive signals without untracked reads.
type UIState struct {
	Coord    *app.Coordinator
	Win      *mygo.Window
	uiCtx    *ui.Context
	SyncMode bool // true in headless ui.NewTester tests for deterministic execution

	lightTheme *ui.Theme
	darkTheme  *ui.Theme

	snap       *ui.Signal[app.AppSnapshot]
	draft      *ui.Signal[app.UserDraft]
	logs       *ui.Signal[[]app.LogEntry]
	activePage *ui.Signal[string]
	audioTab   *ui.Signal[int]
	browserTab *ui.Signal[int]
	darkMode   *ui.Signal[bool]
	theme      *ui.Signal[*ui.Theme]
	logOpen    *ui.Signal[bool]
	busy       *ui.Signal[bool]

	selectedA1Name *ui.Signal[string]
	a1Options      *ui.Signal[[]string]
	quickAlign     *ui.Signal[bool]
	quickAutoRoute *ui.Signal[bool]
	quickHide      *ui.Signal[bool]

	step1Open *ui.Signal[bool]
	step2Open *ui.Signal[bool]
	step3Open *ui.Signal[bool]

	writeLocalState *ui.Signal[bool]
	storageModeIdx  *ui.Signal[int]
	standaloneDir   *ui.Signal[string]
	dirPrefix       *ui.Signal[string]
	displayPrefix   *ui.Signal[string]
	startIndexText  *ui.Signal[string]
	skipExisting    *ui.Signal[bool]
	cleanClientID   *ui.Signal[bool]
	lastAutoStep    int

	masterBrowserID   *ui.Signal[string]
	masterTplName     *ui.Signal[string]
	masterWriteFlags  *ui.Signal[bool]
	masterSanitize    *ui.Signal[bool]
	masterWidevine    *ui.Signal[bool]
	selectedMasterKey *ui.Signal[string]
	lastTrimmedLabel  *ui.Signal[string]
	lastTrimErr       *ui.Signal[string]

	// Modals
	vbanOpen       *ui.Signal[bool]
	vbanPreview    *ui.Signal[voicemeeter.XMLPreview]
	addBrowserOpen *ui.Signal[bool]
	addName        *ui.Signal[string]
	addExe         *ui.Signal[string]
	addUD          *ui.Signal[string]
	addFromLnk     *ui.Signal[bool]
	addErr         *ui.Signal[string]

	delBrowserOpen *ui.Signal[bool]
	delBrowserID   *ui.Signal[string]
	delBrowserName *ui.Signal[string]

	localPkgOpen  *ui.Signal[bool]
	localPkgCheck *ui.Signal[driver.LocalPackageCheck]

	assignZipOpen *ui.Signal[bool]
	unassigned    *ui.Signal[[]browser.UnassignedTemplate]

	udOverrideOpen *ui.Signal[bool]
	udOverrideID   *ui.Signal[string]
	udOverridePath *ui.Signal[string]

	syncMu      sync.Mutex
	a1LabelToID map[string]string
	busyMu      sync.Mutex
	busyCount   int
}

// NewUIState initializes all reactive signals from coord and subscribes to future changes.
func NewUIState(coord *app.Coordinator) *UIState {
	snap, draft, logs := coord.State()
	lt := BuildLightTheme()
	dt := BuildDarkTheme()
	curTheme := lt
	if draft.DarkMode {
		curTheme = dt
	}

	st := &UIState{
		Coord:             coord,
		lightTheme:        lt,
		darkTheme:         dt,
		snap:              ui.NewSignalFunc(snap, nil),
		draft:             ui.NewSignalFunc(draft, nil),
		logs:              ui.NewSignalFunc(logs, nil),
		activePage:        ui.NewSignal(draft.ActivePage),
		audioTab:          ui.NewSignal(draft.AudioSubTab),
		browserTab:        ui.NewSignal(draft.BrowserSubTab),
		darkMode:          ui.NewSignal(draft.DarkMode),
		theme:             ui.NewSignalFunc(curTheme, nil),
		logOpen:           ui.NewSignal(draft.LogDrawerOpen),
		busy:              ui.NewSignal(false),
		selectedA1Name:    ui.NewSignal(""),
		a1Options:         ui.NewSignalFunc[[]string](nil, nil),
		quickAlign:        ui.NewSignal(draft.QuickOptions.AlignDefaultAudio),
		quickAutoRoute:    ui.NewSignal(draft.QuickOptions.AutoRouteBrowsers),
		quickHide:         ui.NewSignal(draft.QuickOptions.HideUnreachableEndpoints),
		step1Open:         ui.NewSignal(true),
		step2Open:         ui.NewSignal(false),
		step3Open:         ui.NewSignal(false),
		writeLocalState:   ui.NewSignal(draft.WriteLocalState),
		storageModeIdx:    ui.NewSignal(0),
		standaloneDir:     ui.NewSignal(draft.StandaloneRootDir),
		dirPrefix:         ui.NewSignal(draft.DirPrefix),
		displayPrefix:     ui.NewSignal(draft.DisplayPrefix),
		startIndexText:    ui.NewSignal("1"),
		skipExisting:      ui.NewSignal(draft.SkipExisting),
		cleanClientID:     ui.NewSignal(draft.CleanClientID),
		masterBrowserID:   ui.NewSignal(""),
		masterTplName:     ui.NewSignal(""),
		masterWriteFlags:  ui.NewSignal(true),
		masterSanitize:    ui.NewSignal(true),
		masterWidevine:    ui.NewSignal(false),
		selectedMasterKey: ui.NewSignal(""),
		lastTrimmedLabel:  ui.NewSignal(""),
		lastTrimErr:       ui.NewSignal(""),

		vbanOpen:       ui.NewSignal(false),
		vbanPreview:    ui.NewSignalFunc(voicemeeter.XMLPreview{}, nil),
		addBrowserOpen: ui.NewSignal(false),
		addName:        ui.NewSignal(""),
		addExe:         ui.NewSignal(""),
		addUD:          ui.NewSignal(""),
		addFromLnk:     ui.NewSignal(false),
		addErr:         ui.NewSignal(""),
		delBrowserOpen: ui.NewSignal(false),
		delBrowserID:   ui.NewSignal(""),
		delBrowserName: ui.NewSignal(""),
		localPkgOpen:   ui.NewSignal(false),
		localPkgCheck:  ui.NewSignalFunc(driver.LocalPackageCheck{}, nil),
		assignZipOpen:  ui.NewSignal(false),
		unassigned:     ui.NewSignalFunc[[]browser.UnassignedTemplate](nil, nil),
		udOverrideOpen: ui.NewSignal(false),
		udOverrideID:   ui.NewSignal(""),
		udOverridePath: ui.NewSignal(""),
	}

	st.applySnapshotToSignals(snap, draft, logs)

	coord.OnChange(func(s app.AppSnapshot, d app.UserDraft, l []app.LogEntry) {
		st.dispatchToUI(func() {
			st.applySnapshotToSignals(s, d, l)
		})
	})

	return st
}

// AttachWindow attaches the live MyGo window so background callbacks marshal via Win.Update.
func (st *UIState) AttachWindow(w *mygo.Window) {
	st.Win = w
	st.syncWindowButtonsTheme(st.darkMode.Peek())
}

func (st *UIState) syncWindowButtonsTheme(dark bool) {
	if st.Win == nil {
		return
	}
	if dark {
		st.Win.SetWindowButtonsTheme(mygo.ThemeDark)
	} else {
		st.Win.SetWindowButtonsTheme(mygo.ThemeLight)
	}
}

func (st *UIState) dispatchToUI(fn func()) {
	if st.Win != nil && !st.SyncMode {
		st.Win.Update(fn)
		return
	}
	fn()
}

// RunAction executes fn asynchronously in production (or synchronously when SyncMode is true).
// A mutex-guarded reference count ensures overlapping operations never prematurely clear busy.
func (st *UIState) RunAction(fn func()) {
	st.busyMu.Lock()
	st.busyCount++
	st.busy.Set(true)
	st.busyMu.Unlock()

	finish := func() {
		st.busyMu.Lock()
		if st.busyCount > 0 {
			st.busyCount--
		}
		stillBusy := st.busyCount > 0
		st.busyMu.Unlock()
		st.busy.Set(stillBusy)
	}

	if st.SyncMode {
		defer finish()
		fn()
		return
	}
	go func() {
		defer st.dispatchToUI(finish)
		fn()
	}()
}

// SyncNow pulls current state from Coordinator into signals (safe in SyncMode/UI thread).
func (st *UIState) SyncNow() {
	s, d, l := st.Coord.State()
	st.applySnapshotToSignals(s, d, l)
}

func (st *UIState) applySnapshotToSignals(s app.AppSnapshot, d app.UserDraft, l []app.LogEntry) {
	st.syncMu.Lock()
	defer st.syncMu.Unlock()

	st.snap.Set(s)
	st.draft.Set(d)
	st.logs.Set(l)
	if d.ActivePage != "" {
		st.activePage.Set(d.ActivePage)
	}
	st.audioTab.Set(d.AudioSubTab)
	st.browserTab.Set(d.BrowserSubTab)
	st.darkMode.Set(d.DarkMode)
	if d.DarkMode {
		st.theme.Set(st.darkTheme)
	} else {
		st.theme.Set(st.lightTheme)
	}
	st.syncWindowButtonsTheme(d.DarkMode)
	st.logOpen.Set(d.LogDrawerOpen)
	st.quickAlign.Set(d.QuickOptions.AlignDefaultAudio)
	st.quickAutoRoute.Set(d.QuickOptions.AutoRouteBrowsers)
	st.quickHide.Set(d.QuickOptions.HideUnreachableEndpoints)
	st.writeLocalState.Set(d.WriteLocalState)
	if d.StorageMode == browser.ModeStandalone {
		st.storageModeIdx.Set(1)
	} else {
		st.storageModeIdx.Set(0)
	}
	st.standaloneDir.Set(d.StandaloneRootDir)
	st.skipExisting.Set(d.SkipExisting)
	st.cleanClientID.Set(d.CleanClientID)

	nameCount := make(map[string]int, len(s.PhysicalOutputs))
	for _, ep := range s.PhysicalOutputs {
		nameCount[ep.FriendlyName]++
	}
	opts := make([]string, 0, len(s.PhysicalOutputs))
	labelToID := make(map[string]string, len(s.PhysicalOutputs))
	selName := ""
	for _, ep := range s.PhysicalOutputs {
		label := ep.FriendlyName
		if nameCount[ep.FriendlyName] > 1 {
			suffix := ep.ID
			if len(suffix) > 6 {
				suffix = suffix[len(suffix)-6:]
			}
			label = fmt.Sprintf("%s (%s)", ep.FriendlyName, suffix)
		}
		opts = append(opts, label)
		labelToID[label] = ep.ID
		if ep.ID == d.SelectedA1ID {
			selName = label
		}
	}
	st.a1LabelToID = labelToID
	st.a1Options.Set(opts)
	st.selectedA1Name.Set(selName)

	prog := app.EvaluateQuickSetup(s, d, st.Coord.QuickProgress().Step3Done)
	if prog.CurrentExpandedStep != st.lastAutoStep {
		st.lastAutoStep = prog.CurrentExpandedStep
		switch prog.CurrentExpandedStep {
		case 1:
			st.step1Open.Set(true)
			st.step2Open.Set(false)
			st.step3Open.Set(false)
		case 2:
			st.step1Open.Set(false)
			st.step2Open.Set(true)
			st.step3Open.Set(false)
		case 3:
			st.step1Open.Set(false)
			st.step2Open.Set(false)
			st.step3Open.Set(true)
		}
	}
}

func (st *UIState) selectA1ByFriendlyName(name string) {
	st.syncMu.Lock()
	id := st.a1LabelToID[name]
	st.syncMu.Unlock()
	if id != "" {
		st.Coord.SelectA1(id)
		return
	}
	snap := st.snap.Peek()
	for _, ep := range snap.PhysicalOutputs {
		if ep.FriendlyName == name {
			st.Coord.SelectA1(ep.ID)
			return
		}
	}
}

func (st *UIState) pushQuickOptions() {
	st.Coord.SetQuickOptions(app.QuickSetupOptions{
		AlignDefaultAudio:        st.quickAlign.Peek(),
		AutoRouteBrowsers:        st.quickAutoRoute.Peek(),
		HideUnreachableEndpoints: st.quickHide.Peek(),
	})
}

func (st *UIState) toast(msg string) {
	if st.uiCtx != nil {
		st.uiCtx.Toast(msg)
	}
}

func (st *UIState) copyWithToast(text, toastMsg string) {
	if st.uiCtx != nil {
		st.uiCtx.WriteClipboard(text)
		st.uiCtx.Toast(toastMsg)
	}
}

func (st *UIState) pickFiles(title, filterName string, exts []string, multiple bool, onPicked func([]string)) {
	if st.Win == nil {
		return
	}
	go func() {
		paths, err := mygo.Dialog.Open(mygo.OpenDialogOptions{
			Parent:   st.Win,
			Title:    title,
			Multiple: multiple,
			Filters:  []mygo.FileFilter{{Name: filterName, Extensions: exts}},
		})
		if err == nil && len(paths) > 0 {
			onPicked(paths)
		}
	}()
}

func (st *UIState) saveFile(title, defaultPath, filterName string, exts []string, onPicked func(string)) {
	if st.Win == nil {
		return
	}
	go func() {
		out, err := mygo.Dialog.Save(mygo.SaveDialogOptions{
			Parent:      st.Win,
			Title:       title,
			DefaultPath: defaultPath,
			Filters:     []mygo.FileFilter{{Name: filterName, Extensions: exts}},
		})
		if err == nil && out != "" {
			onPicked(out)
		}
	}()
}

func (st *UIState) pickDirectory(title string, createDirs bool, onChosen func(string)) {
	if st.Win == nil {
		return
	}
	go func() {
		paths, err := mygo.Dialog.Open(mygo.OpenDialogOptions{
			Parent:            st.Win,
			Title:             title,
			Directory:         true,
			CreateDirectories: createDirs,
		})
		if err == nil && len(paths) > 0 {
			st.dispatchToUI(func() { onChosen(paths[0]) })
		}
	}()
}

func (st *UIState) openAddBrowserModal() {
	st.addErr.Set("")
	st.addName.Set("")
	st.addExe.Set("")
	st.addUD.Set("")
	st.addFromLnk.Set(false)
	st.addBrowserOpen.Set(true)
}

func (st *UIState) previewProfileNaming() (dirName, dispName string) {
	dp := strings.TrimSpace(st.dirPrefix.Get())
	if dp == "" {
		dp = "Profile-Stereo"
	}
	disp := strings.TrimSpace(st.displayPrefix.Get())
	if disp == "" {
		disp = "立体音"
	}
	idx, err := strconv.Atoi(strings.TrimSpace(st.startIndexText.Get()))
	if err != nil || idx < 1 {
		idx = 1
	}
	return fmt.Sprintf("%s%02d", dp, idx), fmt.Sprintf("%s %02d", disp, idx)
}

func reviewCompletedCount(d app.UserDraft) int {
	n := 0
	for _, it := range d.ReviewStates {
		if it.Checked {
			n++
		}
	}
	return n
}

func formatBytes(b int64) string {
	switch {
	case b >= 1<<20:
		return fmt.Sprintf("%.1f MB", float64(b)/(1<<20))
	case b >= 1<<10:
		return fmt.Sprintf("%.1f KB", float64(b)/(1<<10))
	default:
		return fmt.Sprintf("%d B", b)
	}
}
