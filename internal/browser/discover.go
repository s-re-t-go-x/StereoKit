// Package browser implements multi-browser discovery, custom .exe/.lnk parsing,
// master template creation/trimming, dual-mode Profile cloning (without .lnk creation),
// and safe single/bundle ZIP template import & export.
package browser

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"golang.org/x/sys/windows/registry"

	"stereo-kit/internal/filesafety"
	"stereo-kit/internal/shortcut"
)

// BrowserEntry represents a built-in or custom Chromium browser.
type BrowserEntry struct {
	ID                   string
	DisplayName          string
	ShortLabel           string
	ExePath              string
	NormalizedExePath    string
	Version              string
	MajorVersion         int
	DefaultUserDataDir   string
	EffectiveUserDataDir string
	UserDataOverridden   bool
	Installed            bool
	IsCustom             bool
}

// CustomBrowserRecord persists a user-added Chromium executable in custom_browsers.json.
type CustomBrowserRecord struct {
	ID           string    `json:"id"`
	Name         string    `json:"name"`
	ExePath      string    `json:"exe_path"`
	UserDataDir  string    `json:"user_data_dir"`
	AddedFromLnk bool      `json:"added_from_lnk"`
	AddedAt      time.Time `json:"added_at"`
}

// BrowserRegistryFile is the persisted custom_browsers.json ledger (including User Data overrides).
type BrowserRegistryFile struct {
	SchemaVersion     int                   `json:"schema_version"`
	CustomBrowsers    []CustomBrowserRecord `json:"custom_browsers"`
	UserDataOverrides map[string]string     `json:"user_data_overrides,omitempty"`
}

type browserSpec struct {
	ID             string
	Primary        bool
	DisplayName    string
	ShortLabel     string
	ExeNames       []string
	MatchKeywords  []string
	CandidatePaths []string
	UserDataRoot   string // "APPDATA" or empty (defaults to "LOCALAPPDATA")
	DefaultSubdir  string
	FlagScheme     string
}

var builtinSpecs = []browserSpec{
	{
		ID:            "chrome",
		Primary:       true,
		DisplayName:   "Google Chrome",
		ShortLabel:    "Chrome",
		ExeNames:      []string{"chrome.exe"},
		MatchKeywords: []string{"google chrome"},
		CandidatePaths: []string{
			`%ProgramFiles%\Google\Chrome\Application\chrome.exe`,
			`%ProgramFiles(x86)%\Google\Chrome\Application\chrome.exe`,
			`%LOCALAPPDATA%\Google\Chrome\Application\chrome.exe`,
		},
		DefaultSubdir: `Google\Chrome\User Data`,
		FlagScheme:    "chrome",
	},
	{
		ID:            "edge",
		Primary:       true,
		DisplayName:   "Microsoft Edge",
		ShortLabel:    "Edge",
		ExeNames:      []string{"msedge.exe"},
		MatchKeywords: []string{"microsoft edge"},
		CandidatePaths: []string{
			`%ProgramFiles(x86)%\Microsoft\Edge\Application\msedge.exe`,
			`%ProgramFiles%\Microsoft\Edge\Application\msedge.exe`,
			`%LOCALAPPDATA%\Microsoft\Edge\Application\msedge.exe`,
		},
		DefaultSubdir: `Microsoft\Edge\User Data`,
		FlagScheme:    "edge",
	},
	{
		ID:            "brave",
		Primary:       true,
		DisplayName:   "Brave Browser",
		ShortLabel:    "Brave",
		ExeNames:      []string{"brave.exe"},
		MatchKeywords: []string{"brave"},
		CandidatePaths: []string{
			`%ProgramFiles%\BraveSoftware\Brave-Browser\Application\brave.exe`,
			`%ProgramFiles(x86)%\BraveSoftware\Brave-Browser\Application\brave.exe`,
			`%LOCALAPPDATA%\BraveSoftware\Brave-Browser\Application\brave.exe`,
		},
		DefaultSubdir: `BraveSoftware\Brave-Browser\User Data`,
		FlagScheme:    "brave",
	},
	{
		ID:            "iron",
		Primary:       true,
		DisplayName:   "SRWare Iron",
		ShortLabel:    "Iron",
		ExeNames:      []string{"chrome.exe", "iron.exe"},
		MatchKeywords: []string{"srware iron", "srware", "iron browser", "iron"},
		CandidatePaths: []string{
			`%ProgramFiles%\SRWare Iron (64-Bit)\chrome.exe`,
			`%ProgramFiles%\SRWare Iron (64-Bit)\iron.exe`,
			`%ProgramFiles%\SRWare Iron\chrome.exe`,
			`%ProgramFiles%\SRWare Iron\iron.exe`,
			`%ProgramFiles(x86)%\SRWare Iron\chrome.exe`,
			`%ProgramFiles(x86)%\SRWare Iron\iron.exe`,
			`%LOCALAPPDATA%\SRWare Iron\chrome.exe`,
			`%LOCALAPPDATA%\SRWare Iron\iron.exe`,
		},
		DefaultSubdir: `Chromium\User Data`,
		FlagScheme:    "chrome",
	},
	{
		ID:            "vivaldi",
		Primary:       true,
		DisplayName:   "Vivaldi",
		ShortLabel:    "Vivaldi",
		ExeNames:      []string{"vivaldi.exe"},
		MatchKeywords: []string{"vivaldi"},
		CandidatePaths: []string{
			`%LOCALAPPDATA%\Vivaldi\Application\vivaldi.exe`,
			`%ProgramFiles%\Vivaldi\Application\vivaldi.exe`,
			`%ProgramFiles(x86)%\Vivaldi\Application\vivaldi.exe`,
		},
		DefaultSubdir: `Vivaldi\User Data`,
		FlagScheme:    "vivaldi",
	},
	{
		ID:            "whale",
		DisplayName:   "Naver Whale",
		ShortLabel:    "Whale",
		ExeNames:      []string{"whale.exe"},
		MatchKeywords: []string{"naver whale", "whale"},
		CandidatePaths: []string{
			`%ProgramFiles%\Naver\Naver Whale\Application\whale.exe`,
			`%ProgramFiles(x86)%\Naver\Naver Whale\Application\whale.exe`,
			`%LOCALAPPDATA%\Naver\Naver Whale\Application\whale.exe`,
		},
		DefaultSubdir: `Naver\Naver Whale\User Data`,
		FlagScheme:    "whale",
	},
	{
		ID:            "opera-gx",
		DisplayName:   "Opera GX",
		ShortLabel:    "Opera GX",
		ExeNames:      []string{"opera.exe", "launcher.exe"},
		MatchKeywords: []string{"opera gx"},
		CandidatePaths: []string{
			`%LOCALAPPDATA%\Programs\Opera GX\opera.exe`,
			`%LOCALAPPDATA%\Programs\Opera GX\launcher.exe`,
			`%ProgramFiles%\Opera GX\opera.exe`,
		},
		UserDataRoot:  "APPDATA",
		DefaultSubdir: `Opera Software\Opera GX Stable`,
		FlagScheme:    "opera",
	},
	{
		ID:            "opera",
		DisplayName:   "Opera",
		ShortLabel:    "Opera",
		ExeNames:      []string{"opera.exe", "launcher.exe"},
		MatchKeywords: []string{"opera"},
		CandidatePaths: []string{
			`%LOCALAPPDATA%\Programs\Opera\opera.exe`,
			`%LOCALAPPDATA%\Programs\Opera\launcher.exe`,
			`%ProgramFiles%\Opera\opera.exe`,
		},
		UserDataRoot:  "APPDATA",
		DefaultSubdir: `Opera Software\Opera Stable`,
		FlagScheme:    "opera",
	},
	{
		ID:            "cent",
		DisplayName:   "Cent Browser",
		ShortLabel:    "Cent",
		ExeNames:      []string{"chrome.exe"},
		MatchKeywords: []string{"cent browser", "centbrowser"},
		DefaultSubdir: `CentBrowser\User Data`,
		FlagScheme:    "chrome",
	},
	{
		ID:            "thorium",
		DisplayName:   "Thorium",
		ShortLabel:    "Thorium",
		ExeNames:      []string{"thorium.exe"},
		MatchKeywords: []string{"thorium"},
		DefaultSubdir: `Thorium\User Data`,
		FlagScheme:    "chrome",
	},
	{
		ID:            "chromium",
		DisplayName:   "Chromium",
		ShortLabel:    "Chromium",
		ExeNames:      []string{"chrome.exe"},
		MatchKeywords: []string{"chromium"},
		DefaultSubdir: `Chromium\User Data`,
		FlagScheme:    "chrome",
	},
}

var (
	versionDirRe  = regexp.MustCompile(`^([0-9]+)\.([0-9]+)(?:\.[0-9]+)+$`)
	envVarPattern = regexp.MustCompile(`%([^%]+)%`)
	genericExes   = map[string]bool{
		"chrome.exe":   true,
		"msedge.exe":   true,
		"browser.exe":  true,
		"launcher.exe": true,
	}
	skipParentFolders = map[string]bool{
		"application": true,
		"bin":         true,
		"app":         true,
		"program":     true,
		"chrome":      true,
	}
	skipInstallFolders = map[string]bool{
		"application": true,
		"bin":         true,
		"app":         true,
		"program":     true,
	}
	stopRootFolders = map[string]bool{
		"program files":       true,
		"program files (x86)": true,
		"programs":            true,
		"local":               true,
		"roaming":             true,
		"appdata":             true,
		"users":               true,
		"windows":             true,
		"windowsapps":         true,
	}
)

type regBrowserCandidate struct {
	Name    string
	ExePath string
}

type uninstallRecord struct {
	DisplayName     string
	InstallLocation string
	DisplayIcon     string
}

type discoveryEnv struct {
	localAppData   string
	appData        string
	lookupEnv      func(string) (string, bool)
	lookupAppPaths func(string) string
	scanStartMenu  func() []regBrowserCandidate
	scanUninstall  func() []uninstallRecord
}

func defaultDiscoveryEnv() discoveryEnv {
	return discoveryEnv{
		localAppData:   os.Getenv("LOCALAPPDATA"),
		appData:        os.Getenv("APPDATA"),
		lookupEnv:      os.LookupEnv,
		lookupAppPaths: lookupAppPathsRegistry,
		scanStartMenu:  func() []regBrowserCandidate { return scanStartMenuInternet(os.LookupEnv) },
		scanUninstall:  func() []uninstallRecord { return scanUninstallRegistry(os.LookupEnv) },
	}
}

// DiscoverBrowsers scans known Chromium specs, Windows StartMenuInternet / Uninstall registry
// entries, custom_browsers.json, and User Data overrides.
func DiscoverBrowsers(regStore *filesafety.JSONStore[BrowserRegistryFile]) ([]BrowserEntry, error) {
	return discoverBrowsers(regStore, defaultDiscoveryEnv())
}

func discoverBrowsers(regStore *filesafety.JSONStore[BrowserRegistryFile], env discoveryEnv) ([]BrowserEntry, error) {
	var reg BrowserRegistryFile
	if regStore != nil {
		loaded, err := regStore.Load()
		if err != nil {
			return nil, err
		}
		reg = loaded
	}

	customExeSet := make(map[string]bool, len(reg.CustomBrowsers))
	for _, cb := range reg.CustomBrowsers {
		if norm := normalizePathKey(cb.ExePath); norm != "" {
			customExeSet[norm] = true
		}
	}

	var startMenu []regBrowserCandidate
	if env.scanStartMenu != nil {
		startMenu = append(startMenu, env.scanStartMenu()...)
	}
	sort.SliceStable(startMenu, func(i, j int) bool {
		ni := strings.ToLower(strings.TrimSpace(startMenu[i].Name))
		nj := strings.ToLower(strings.TrimSpace(startMenu[j].Name))
		if ni != nj {
			return ni < nj
		}
		return normalizePathKey(startMenu[i].ExePath) < normalizePathKey(startMenu[j].ExePath)
	})

	var (
		uninstallLoaded  bool
		uninstallRecords []uninstallRecord
	)
	getUninstall := func() []uninstallRecord {
		if !uninstallLoaded {
			uninstallLoaded = true
			if env.scanUninstall != nil {
				uninstallRecords = env.scanUninstall()
			}
		}
		return uninstallRecords
	}

	seenExe := make(map[string]bool)
	matchedSpecDir := make(map[string]string)
	entries := make([]BrowserEntry, 0, len(builtinSpecs)+len(startMenu)+len(reg.CustomBrowsers))

	// Pass A: Match known browser specs (candidate paths -> StartMenuInternet -> App Paths -> Uninstall).
	for _, sp := range builtinSpecs {
		exe := findBuiltinSpecExe(sp, env, startMenu, getUninstall)
		if exe == "" && !sp.Primary {
			continue
		}
		norm := normalizePathKey(exe)
		if norm != "" {
			seenExe[norm] = true
			matchedSpecDir[sp.ID] = normalizePathKey(filepath.Dir(exe))
			if customExeSet[norm] {
				continue
			}
		}
		defUD := resolveSpecUserDataDir(sp, env)
		effUD, overridden := applyUserDataOverride(defUD, reg.UserDataOverrides[sp.ID])
		ver, major := detectBrowserVersion(exe)
		entries = append(entries, BrowserEntry{
			ID:                   sp.ID,
			DisplayName:          sp.DisplayName,
			ShortLabel:           sp.ShortLabel,
			ExePath:              exe,
			NormalizedExePath:    norm,
			Version:              ver,
			MajorVersion:         major,
			DefaultUserDataDir:   defUD,
			EffectiveUserDataDir: effUD,
			UserDataOverridden:   overridden,
			Installed:            exe != "",
			IsCustom:             false,
		})
	}

	// Pass B: Auto-discover remaining Chromium browsers from StartMenuInternet.
	for _, sm := range startMenu {
		if !isRegularExe(sm.ExePath) {
			continue
		}
		norm := normalizePathKey(sm.ExePath)
		if norm == "" || seenExe[norm] || customExeSet[norm] {
			continue
		}
		if m := matchKnownSpec(sm.Name, sm.ExePath); m != nil && matchedSpecDir[m.ID] != "" && matchedSpecDir[m.ID] == normalizePathKey(filepath.Dir(sm.ExePath)) {
			// Skip secondary binaries in the same folder of an already matched dual-binary install (e.g. iron.exe + chrome.exe).
			continue
		}
		if !isChromiumBrowserExe(sm.ExePath) {
			continue
		}
		seenExe[norm] = true

		sum := sha256.Sum256([]byte(norm))
		id := "auto-" + hex.EncodeToString(sum[:4])
		displayName := strings.TrimSpace(sm.Name)
		if displayName == "" || strings.HasPrefix(displayName, "@") {
			displayName = deriveCollisionFreeName(sm.ExePath, "")
		}
		defUD := guessUserDataDir(sm.ExePath, env.localAppData, env.appData)
		effUD, overridden := applyUserDataOverride(defUD, reg.UserDataOverrides[id])
		ver, major := detectBrowserVersion(sm.ExePath)
		entries = append(entries, BrowserEntry{
			ID:                   id,
			DisplayName:          displayName,
			ShortLabel:           displayName,
			ExePath:              sm.ExePath,
			NormalizedExePath:    norm,
			Version:              ver,
			MajorVersion:         major,
			DefaultUserDataDir:   defUD,
			EffectiveUserDataDir: effUD,
			UserDataOverridden:   overridden,
			Installed:            true,
			IsCustom:             false,
		})
	}

	// Pass C: Append manual custom browsers.
	for _, cb := range reg.CustomBrowsers {
		installed := isRegularFile(cb.ExePath)
		effUD, overridden := applyUserDataOverride(cb.UserDataDir, reg.UserDataOverrides[cb.ID])
		ver, major := detectBrowserVersion(cb.ExePath)
		entries = append(entries, BrowserEntry{
			ID:                   cb.ID,
			DisplayName:          cb.Name,
			ShortLabel:           cb.Name,
			ExePath:              cb.ExePath,
			NormalizedExePath:    normalizePathKey(cb.ExePath),
			Version:              ver,
			MajorVersion:         major,
			DefaultUserDataDir:   cb.UserDataDir,
			EffectiveUserDataDir: effUD,
			UserDataOverridden:   overridden,
			Installed:            installed,
			IsCustom:             true,
		})
	}
	return entries, nil
}

// CustomBrowserDraft holds pre-filled values parsed from a user-selected .exe or .lnk.
type CustomBrowserDraft struct {
	Name          string
	ExePath       string
	UserDataDir   string
	UserDataFound bool
	AddedFromLnk  bool
}

// ResolveCustomSelection inspects a .exe or .lnk path (strictly using LinkReader only, never LinkWriter!),
// validates a regular .exe target, derives a collision-free name, and auto-detects User Data.
func ResolveCustomSelection(selectedPath string, lnkReader shortcut.LinkReader) (CustomBrowserDraft, error) {
	if strings.TrimSpace(selectedPath) == "" {
		return CustomBrowserDraft{}, errors.New("请选择浏览器可执行文件 (.exe) 或快捷方式 (.lnk)")
	}
	var draft CustomBrowserDraft
	exePath := selectedPath
	shortcutName := ""

	if strings.EqualFold(filepath.Ext(selectedPath), ".lnk") {
		if lnkReader == nil {
			return CustomBrowserDraft{}, errors.New("无法解析 .lnk 快捷方式：LinkReader 未初始化")
		}
		info, err := lnkReader.ReadLink(selectedPath)
		if err != nil {
			return CustomBrowserDraft{}, fmt.Errorf("解析快捷方式失败: %w", err)
		}
		if info.TargetPath == "" {
			return CustomBrowserDraft{}, errors.New("快捷方式未指向有效程序")
		}
		exePath = info.TargetPath
		draft.AddedFromLnk = true
		shortcutName = strings.TrimSuffix(filepath.Base(selectedPath), filepath.Ext(selectedPath))
		if info.UserDataDirArg != "" {
			draft.UserDataDir = info.UserDataDirArg
			if st, serr := os.Stat(draft.UserDataDir); serr == nil && st.IsDir() {
				draft.UserDataFound = true
			}
		}
	}

	absExe, err := filepath.Abs(exePath)
	if err != nil {
		return CustomBrowserDraft{}, err
	}
	st, err := os.Stat(absExe)
	if err != nil || st.IsDir() {
		return CustomBrowserDraft{}, fmt.Errorf("目标浏览器文件不存在或不是常规文件: %s", absExe)
	}
	if !strings.EqualFold(filepath.Ext(absExe), ".exe") {
		return CustomBrowserDraft{}, fmt.Errorf("目标必须是 .exe 可执行文件: %s", absExe)
	}

	draft.ExePath = absExe
	draft.Name = deriveCollisionFreeName(absExe, shortcutName)
	if draft.UserDataDir == "" {
		ud, found := detectPortableUserDataDir(absExe)
		draft.UserDataDir = ud
		draft.UserDataFound = found
	}
	return draft, nil
}

// AddCustomBrowser validates, deduplicates by normalized full .exe path, and persists to custom_browsers.json.
func AddCustomBrowser(regStore *filesafety.JSONStore[BrowserRegistryFile], draft CustomBrowserDraft) (CustomBrowserRecord, error) {
	if regStore == nil {
		return CustomBrowserRecord{}, errors.New("browser: registry store is nil")
	}
	st, err := os.Stat(draft.ExePath)
	if err != nil || st.IsDir() || !strings.EqualFold(filepath.Ext(draft.ExePath), ".exe") {
		return CustomBrowserRecord{}, fmt.Errorf("无效的浏览器程序路径: %s", draft.ExePath)
	}
	norm := normalizePathKey(draft.ExePath)
	reg, err := regStore.Load()
	if err != nil {
		return CustomBrowserRecord{}, err
	}
	if reg.SchemaVersion == 0 {
		reg.SchemaVersion = 1
	}
	for _, existing := range reg.CustomBrowsers {
		if normalizePathKey(existing.ExePath) == norm {
			return existing, fmt.Errorf("该浏览器路径已添加: %s (%s)", existing.Name, existing.ExePath)
		}
	}

	sum := sha256.Sum256([]byte(norm))
	id := "custom-" + hex.EncodeToString(sum[:4])
	name := strings.TrimSpace(draft.Name)
	if name == "" {
		name = deriveCollisionFreeName(draft.ExePath, "")
	}
	ud := strings.TrimSpace(draft.UserDataDir)
	if ud == "" {
		ud, _ = detectPortableUserDataDir(draft.ExePath)
	}
	rec := CustomBrowserRecord{
		ID:           id,
		Name:         name,
		ExePath:      draft.ExePath,
		UserDataDir:  ud,
		AddedFromLnk: draft.AddedFromLnk,
		AddedAt:      time.Now(),
	}
	reg.CustomBrowsers = append(reg.CustomBrowsers, rec)
	if err := regStore.Save(reg); err != nil {
		return CustomBrowserRecord{}, err
	}
	return rec, nil
}

// RemoveCustomBrowser deletes a custom browser entry from custom_browsers.json (never touches files on disk).
func RemoveCustomBrowser(regStore *filesafety.JSONStore[BrowserRegistryFile], browserID string) error {
	if regStore == nil {
		return errors.New("browser: registry store is nil")
	}
	reg, err := regStore.Load()
	if err != nil {
		return err
	}
	filtered := reg.CustomBrowsers[:0]
	for _, cb := range reg.CustomBrowsers {
		if cb.ID != browserID {
			filtered = append(filtered, cb)
		}
	}
	reg.CustomBrowsers = filtered
	if reg.UserDataOverrides != nil {
		delete(reg.UserDataOverrides, browserID)
	}
	return regStore.Save(reg)
}

// SetUserDataOverride updates or clears a per-browser User Data directory override.
func SetUserDataOverride(regStore *filesafety.JSONStore[BrowserRegistryFile], browserID, dir string) error {
	if regStore == nil {
		return errors.New("browser: registry store is nil")
	}
	reg, err := regStore.Load()
	if err != nil {
		return err
	}
	if reg.SchemaVersion == 0 {
		reg.SchemaVersion = 1
	}
	if reg.UserDataOverrides == nil {
		reg.UserDataOverrides = make(map[string]string)
	}
	clean := strings.TrimSpace(dir)
	if clean == "" {
		delete(reg.UserDataOverrides, browserID)
	} else {
		reg.UserDataOverrides[browserID] = clean
	}
	return regStore.Save(reg)
}

func deriveCollisionFreeName(exePath, shortcutName string) string {
	if s := strings.TrimSpace(shortcutName); s != "" {
		return s
	}
	base := filepath.Base(exePath)
	if !genericExes[strings.ToLower(base)] {
		return strings.TrimSuffix(base, filepath.Ext(base))
	}
	// Walk upward skipping generic folder names (Application/bin/app) to avoid multiple "chrome.exe" collisions.
	dir := filepath.Dir(exePath)
	for i := 0; i < 4 && dir != "" && dir != filepath.Dir(dir); i++ {
		folder := filepath.Base(dir)
		if !skipParentFolders[strings.ToLower(folder)] {
			return folder
		}
		dir = filepath.Dir(dir)
	}
	return strings.TrimSuffix(base, filepath.Ext(base))
}

func detectPortableUserDataDir(exePath string) (string, bool) {
	exeDir := filepath.Dir(exePath)
	parent := filepath.Dir(exeDir)
	candidates := []string{
		filepath.Join(exeDir, "User Data"),
		filepath.Join(exeDir, "Data", "profile"),
		filepath.Join(exeDir, "Profile"),
		filepath.Join(parent, "User Data"),
		filepath.Join(parent, "Data", "profile"),
	}
	for _, c := range candidates {
		if st, err := os.Stat(c); err == nil && st.IsDir() {
			return c, true
		}
	}
	return filepath.Join(exeDir, "User Data"), false
}

type regView struct {
	root   registry.Key
	access uint32
}

var registryViews = []regView{
	{root: registry.LOCAL_MACHINE, access: registry.WOW64_64KEY},
	{root: registry.LOCAL_MACHINE, access: registry.WOW64_32KEY},
	{root: registry.CURRENT_USER, access: 0},
}

func applyUserDataOverride(defUD, override string) (string, bool) {
	if trimmed := strings.TrimSpace(override); trimmed != "" {
		return trimmed, true
	}
	return defUD, false
}

func resolveSpecUserDataDir(sp browserSpec, env discoveryEnv) string {
	if sp.DefaultSubdir == "" {
		return ""
	}
	root := env.localAppData
	if sp.UserDataRoot == "APPDATA" {
		root = env.appData
	}
	if root == "" {
		return ""
	}
	return filepath.Join(root, sp.DefaultSubdir)
}

func findBuiltinSpecExe(sp browserSpec, env discoveryEnv, startMenu []regBrowserCandidate, getUninstall func() []uninstallRecord) string {
	for _, raw := range sp.CandidatePaths {
		p := expandWinEnvWith(raw, env.lookupEnv)
		if isRegularExe(p) {
			return p
		}
	}
	for _, sm := range startMenu {
		if isRegularExe(sm.ExePath) && isChromiumBrowserExe(sm.ExePath) {
			if m := matchKnownSpec(sm.Name, sm.ExePath); m != nil && m.ID == sp.ID {
				return sm.ExePath
			}
		}
	}
	if env.lookupAppPaths != nil {
		for _, exeName := range sp.ExeNames {
			p := env.lookupAppPaths(exeName)
			if p == "" || !isRegularExe(p) {
				continue
			}
			matched := matchKnownSpec("", p)
			if genericExes[strings.ToLower(exeName)] {
				if matched == nil || matched.ID != sp.ID {
					continue
				}
			} else {
				if matched != nil && matched.ID != sp.ID {
					continue
				}
				if matched == nil && isPreviewChannel("", productSegments(p)) {
					continue
				}
			}
			return p
		}
	}
	if getUninstall != nil {
		if p := findSpecExeInUninstall(sp, getUninstall(), env.lookupEnv); p != "" {
			return p
		}
	}
	return ""
}

func readRegString(k registry.Key, name string) string {
	val, _, err := k.GetStringValue(name)
	if err != nil {
		return ""
	}
	return strings.TrimSpace(val)
}

func scanStartMenuInternet(lookup func(string) (string, bool)) []regBrowserCandidate {
	const base = `Software\Clients\StartMenuInternet`
	var out []regBrowserCandidate
	for _, v := range registryViews {
		parent, err := registry.OpenKey(v.root, base, registry.QUERY_VALUE|registry.ENUMERATE_SUB_KEYS|v.access)
		if err != nil {
			continue
		}
		subs, err := parent.ReadSubKeyNames(-1)
		_ = parent.Close()
		if err != nil {
			continue
		}
		for _, sub := range subs {
			subPath := base + `\` + sub
			cmdKey, err := registry.OpenKey(v.root, subPath+`\shell\open\command`, registry.QUERY_VALUE|v.access)
			if err != nil {
				continue
			}
			rawCmd := readRegString(cmdKey, "")
			_ = cmdKey.Close()
			if isSingleSiteAppCommand(rawCmd) {
				continue
			}
			exe := parseCommandExePath(rawCmd, lookup)
			if exe == "" {
				continue
			}
			name := ""
			if k, err := registry.OpenKey(v.root, subPath, registry.QUERY_VALUE|v.access); err == nil {
				name = readRegString(k, "")
				_ = k.Close()
			}
			if name == "" || strings.HasPrefix(name, "@") {
				if capKey, err := registry.OpenKey(v.root, subPath+`\Capabilities`, registry.QUERY_VALUE|v.access); err == nil {
					if appName := readRegString(capKey, "ApplicationName"); appName != "" && !strings.HasPrefix(appName, "@") {
						name = appName
					}
					_ = capKey.Close()
				}
			}
			if name == "" || strings.HasPrefix(name, "@") {
				if !strings.HasSuffix(strings.ToLower(sub), ".exe") && !(strings.HasPrefix(sub, "{") && strings.HasSuffix(sub, "}")) {
					name = sub
				} else {
					name = ""
				}
			}
			out = append(out, regBrowserCandidate{Name: name, ExePath: exe})
		}
	}
	return out
}

func scanUninstallRegistry(lookup func(string) (string, bool)) []uninstallRecord {
	const base = `Software\Microsoft\Windows\CurrentVersion\Uninstall`
	var out []uninstallRecord
	for _, v := range registryViews {
		parent, err := registry.OpenKey(v.root, base, registry.QUERY_VALUE|registry.ENUMERATE_SUB_KEYS|v.access)
		if err != nil {
			continue
		}
		subs, err := parent.ReadSubKeyNames(-1)
		_ = parent.Close()
		if err != nil {
			continue
		}
		for _, sub := range subs {
			k, err := registry.OpenKey(v.root, base+`\`+sub, registry.QUERY_VALUE|v.access)
			if err != nil {
				continue
			}
			displayName := readRegString(k, "DisplayName")
			if displayName == "" || matchKnownSpec(displayName, "") == nil {
				_ = k.Close()
				continue
			}
			installLoc := readRegString(k, "InstallLocation")
			displayIcon := readRegString(k, "DisplayIcon")
			_ = k.Close()
			out = append(out, uninstallRecord{
				DisplayName:     displayName,
				InstallLocation: installLoc,
				DisplayIcon:     displayIcon,
			})
		}
	}
	return out
}

func findSpecExeInUninstall(sp browserSpec, records []uninstallRecord, lookup func(string) (string, bool)) string {
	for _, rec := range records {
		matched := matchKnownSpec(rec.DisplayName, "")
		if matched == nil || matched.ID != sp.ID {
			continue
		}
		if loc := strings.TrimSpace(strings.Trim(expandWinEnvWith(rec.InstallLocation, lookup), `"`)); loc != "" {
			for _, exeName := range sp.ExeNames {
				for _, cand := range []string{
					filepath.Join(loc, exeName),
					filepath.Join(loc, "Application", exeName),
				} {
					if isRegularExe(cand) && isChromiumBrowserExe(cand) {
						return cand
					}
				}
			}
		}
		if icon := parseDisplayIcon(rec.DisplayIcon, lookup); icon != "" {
			if !isInstallerExe(icon) && isRegularExe(icon) && isChromiumBrowserExe(icon) {
				return icon
			}
			iconDir := filepath.Dir(icon)
			for _, exeName := range sp.ExeNames {
				for _, cand := range []string{
					filepath.Join(iconDir, exeName),
					filepath.Join(iconDir, "Application", exeName),
				} {
					if isRegularExe(cand) && isChromiumBrowserExe(cand) {
						return cand
					}
				}
			}
		}
	}
	return ""
}

func parseCommandExePath(raw string, lookup func(string) (string, bool)) string {
	s := strings.TrimSpace(expandWinEnvWith(raw, lookup))
	if s == "" {
		return ""
	}
	if strings.HasPrefix(s, `"`) {
		end := strings.IndexByte(s[1:], '"')
		if end < 0 {
			return ""
		}
		return strings.TrimSpace(s[1 : 1+end])
	}
	lower := strings.ToLower(s)
	first := ""
	offset := 0
	for {
		idx := strings.Index(lower[offset:], ".exe")
		if idx < 0 {
			break
		}
		end := offset + idx + 4
		if end == len(s) || s[end] == ' ' || s[end] == '\t' {
			cand := strings.TrimSpace(s[:end])
			if first == "" {
				first = cand
			}
			if isRegularExe(cand) {
				return cand
			}
		}
		offset = end
	}
	return first
}

func parseDisplayIcon(raw string, lookup func(string) (string, bool)) string {
	s := strings.TrimSpace(expandWinEnvWith(raw, lookup))
	if s == "" {
		return ""
	}
	if strings.HasPrefix(s, `"`) {
		end := strings.IndexByte(s[1:], '"')
		if end < 0 {
			return ""
		}
		return strings.TrimSpace(s[1 : 1+end])
	}
	if comma := strings.LastIndexByte(s, ','); comma >= 0 {
		rest := strings.TrimSpace(s[comma+1:])
		rest = strings.TrimPrefix(rest, "-")
		if rest != "" && isAllDigits(rest) {
			s = s[:comma]
		}
	}
	return strings.TrimSpace(s)
}

func isAllDigits(s string) bool {
	for i := 0; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			return false
		}
	}
	return true
}

func isRegularFile(p string) bool {
	p = strings.TrimSpace(p)
	if p == "" {
		return false
	}
	st, err := os.Stat(p)
	return err == nil && !st.IsDir()
}

func isRegularExe(p string) bool {
	p = strings.TrimSpace(p)
	return strings.EqualFold(filepath.Ext(p), ".exe") && isRegularFile(p)
}

func isInstallerExe(p string) bool {
	base := strings.ToLower(filepath.Base(strings.TrimSpace(p)))
	return strings.HasPrefix(base, "unins") || base == "setup.exe" || base == "installer.exe"
}

func isSingleSiteAppCommand(raw string) bool {
	lower := strings.ToLower(strings.TrimSpace(raw))
	for _, flag := range []string{"--app=", "--app-id="} {
		offset := 0
		for {
			idx := strings.Index(lower[offset:], flag)
			if idx < 0 {
				break
			}
			pos := offset + idx
			if pos == 0 || lower[pos-1] == ' ' || lower[pos-1] == '\t' {
				return true
			}
			offset = pos + len(flag)
		}
	}
	return false
}

func hasEmbeddedRuntimeMarkers(dir string) bool {
	if strings.TrimSpace(dir) == "" {
		return false
	}
	for _, rel := range []string{
		"LICENSE.electron.txt",
		"libcef.dll",
		"nw.dll",
		"Qt5WebEngineCore.dll",
		"Qt6WebEngineCore.dll",
		filepath.Join("resources", "app", "package.json"),
	} {
		if isRegularFile(filepath.Join(dir, rel)) {
			return true
		}
	}
	entries, err := os.ReadDir(filepath.Join(dir, "resources"))
	if err == nil {
		for _, e := range entries {
			name := strings.ToLower(e.Name())
			if strings.HasSuffix(name, ".asar") || strings.HasSuffix(name, ".asar.unpacked") {
				return true
			}
		}
	}
	return false
}

func hasChromiumMarkers(dir string) bool {
	if hasEmbeddedRuntimeMarkers(dir) {
		return false
	}
	if !isRegularFile(filepath.Join(dir, "icudtl.dat")) {
		return false
	}
	for _, marker := range []string{"resources.pak", "chrome_100_percent.pak", "v8_context_snapshot.bin", "snapshot_blob.bin"} {
		if isRegularFile(filepath.Join(dir, marker)) {
			return true
		}
	}
	return false
}

func isChromiumBrowserExe(exePath string) bool {
	if strings.TrimSpace(exePath) == "" {
		return false
	}
	exeDir := filepath.Dir(exePath)
	if hasEmbeddedRuntimeMarkers(exeDir) {
		return false
	}
	if hasChromiumMarkers(exeDir) {
		return true
	}
	entries, err := os.ReadDir(exeDir)
	if err != nil {
		return false
	}
	for _, e := range entries {
		if e.IsDir() && versionDirRe.MatchString(e.Name()) {
			if hasChromiumMarkers(filepath.Join(exeDir, e.Name())) {
				return true
			}
		}
	}
	return false
}

func productSegments(exePath string) []string {
	if strings.TrimSpace(exePath) == "" {
		return nil
	}
	dir := filepath.Dir(filepath.Clean(exePath))
	var segs []string
	for len(segs) < 2 && dir != "" && dir != filepath.Dir(dir) {
		folder := filepath.Base(dir)
		low := strings.ToLower(folder)
		if stopRootFolders[low] {
			break
		}
		if !skipInstallFolders[low] && !versionDirRe.MatchString(folder) {
			segs = append(segs, folder)
		}
		dir = filepath.Dir(dir)
	}
	return segs
}

func isASCIIAlphaNum(b byte) bool {
	return (b >= 'a' && b <= 'z') || (b >= 'A' && b <= 'Z') || (b >= '0' && b <= '9')
}

func hasToken(haystack, needle string) bool {
	if needle == "" || haystack == "" {
		return false
	}
	offset := 0
	for {
		idx := strings.Index(haystack[offset:], needle)
		if idx < 0 {
			return false
		}
		start := offset + idx
		end := start + len(needle)
		leftOK := start == 0 || !isASCIIAlphaNum(haystack[start-1])
		rightOK := end == len(haystack) || !isASCIIAlphaNum(haystack[end])
		if leftOK && rightOK {
			return true
		}
		offset = start + 1
	}
}

func isPreviewChannel(lowerName string, segs []string) bool {
	lowerSegs := strings.ToLower(strings.Join(segs, " "))
	for _, ch := range []string{"canary", "beta", "nightly", "dev"} {
		if hasToken(lowerName, ch) || hasToken(lowerSegs, ch) {
			return true
		}
	}
	return false
}

func matchKnownSpec(name, exePath string) *browserSpec {
	lowerName := strings.ToLower(strings.TrimSpace(name))
	var segs []string
	lowerBase := ""
	if strings.TrimSpace(exePath) != "" {
		segs = productSegments(exePath)
		lowerBase = strings.ToLower(filepath.Base(exePath))
	}
	if isPreviewChannel(lowerName, segs) {
		return nil
	}
	revSegs := make([]string, len(segs))
	for i := range segs {
		revSegs[i] = segs[len(segs)-1-i]
	}
	lowerSegs := strings.ToLower(strings.Join(revSegs, " "))
	for i := range builtinSpecs {
		for _, kw := range builtinSpecs[i].MatchKeywords {
			if hasToken(lowerName, kw) || hasToken(lowerSegs, kw) {
				return &builtinSpecs[i]
			}
		}
	}
	if lowerBase != "" && !genericExes[lowerBase] {
		for i := range builtinSpecs {
			for _, en := range builtinSpecs[i].ExeNames {
				if strings.EqualFold(en, lowerBase) {
					return &builtinSpecs[i]
				}
			}
		}
	}
	return nil
}

func guessUserDataDir(exePath, localAppData, appData string) string {
	if ud, found := detectPortableUserDataDir(exePath); found {
		return ud
	}
	segs := productSegments(exePath)
	if localAppData != "" {
		if len(segs) >= 2 {
			cand := filepath.Join(localAppData, segs[1], segs[0], "User Data")
			if isDir(cand) {
				return cand
			}
		}
		if len(segs) >= 1 {
			cand := filepath.Join(localAppData, segs[0], "User Data")
			if isDir(cand) {
				return cand
			}
		}
	}
	if appData != "" {
		var appCands []string
		if len(segs) >= 2 {
			appCands = append(appCands,
				filepath.Join(appData, segs[1], segs[0], "User Data"),
				filepath.Join(appData, segs[1], segs[0]),
			)
		}
		if len(segs) >= 1 {
			appCands = append(appCands,
				filepath.Join(appData, segs[0], "User Data"),
				filepath.Join(appData, segs[0]),
			)
		}
		for _, cand := range appCands {
			if isDir(cand) && (isRegularFile(filepath.Join(cand, "Local State")) || isDir(filepath.Join(cand, "Default"))) {
				return cand
			}
		}
	}
	return ""
}

func isDir(p string) bool {
	if strings.TrimSpace(p) == "" {
		return false
	}
	st, err := os.Stat(p)
	return err == nil && st.IsDir()
}

func lookupAppPathsRegistry(exeName string) string {
	sub := `Software\Microsoft\Windows\CurrentVersion\App Paths\` + exeName
	for _, v := range registryViews {
		k, err := registry.OpenKey(v.root, sub, registry.QUERY_VALUE|v.access)
		if err != nil {
			continue
		}
		val, _, err := k.GetStringValue("")
		_ = k.Close()
		if err == nil && strings.TrimSpace(val) != "" {
			return strings.TrimSpace(expandWinEnv(strings.Trim(strings.TrimSpace(val), `"`)))
		}
	}
	return ""
}

func expandWinEnvWith(s string, lookup func(string) (string, bool)) string {
	if s == "" || !strings.Contains(s, "%") || lookup == nil {
		return s
	}
	return envVarPattern.ReplaceAllStringFunc(s, func(m string) string {
		name := m[1 : len(m)-1]
		if v, ok := lookup(name); ok && v != "" {
			return v
		}
		return m
	})
}

func expandWinEnv(s string) string {
	return expandWinEnvWith(s, os.LookupEnv)
}

func detectBrowserVersion(exePath string) (string, int) {
	if exePath == "" {
		return "", 0
	}
	dir := filepath.Dir(exePath)
	if entries, err := os.ReadDir(dir); err == nil {
		for _, e := range entries {
			if !e.IsDir() {
				continue
			}
			if m := versionDirRe.FindStringSubmatch(e.Name()); len(m) >= 2 {
				maj, _ := strconv.Atoi(m[1])
				return e.Name(), maj
			}
		}
	}
	if ver, maj := readPEFileVersion(exePath); ver != "" {
		return ver, maj
	}
	return "", 0
}

func readPEFileVersion(exePath string) (string, int) {
	ver, err := filesafety.ReadPEFileVersion(exePath)
	if err != nil || ver == "" {
		return "", 0
	}
	head, _, _ := strings.Cut(ver, ".")
	maj, err := strconv.Atoi(head)
	if err != nil || maj <= 0 {
		return "", 0
	}
	return ver, maj
}

func normalizePathKey(p string) string {
	if strings.TrimSpace(p) == "" {
		return ""
	}
	return strings.ToLower(filepath.Clean(strings.TrimSpace(p)))
}
