package browser

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"stereo-kit/internal/filesafety"
)

// StorageMode selects User Data sub-Profile (default) vs standalone --user-data-dir.
type StorageMode string

const (
	ModeUserData   StorageMode = "userdata"
	ModeStandalone StorageMode = "standalone"
)

// TemplateSourceKind selects built-in minimal template vs imported external template ZIP.
type TemplateSourceKind string

const (
	SourceBuiltin  TemplateSourceKind = "builtin"
	SourceImported TemplateSourceKind = "imported"
)

// MaxCloneCountPerBrowser caps how many profiles can be batch-created per browser in one run.
const MaxCloneCountPerBrowser = 3

// BrowserCloneItem specifies one browser row in the unified multi-browser clone list.
type BrowserCloneItem struct {
	BrowserID                 string
	Checked                   bool
	Source                    TemplateSourceKind
	TemplateID                string
	Count                     int      // default 1, range 1..MaxCloneCountPerBrowser
	FallbackAudioInputRanking []string `json:"-"`
}

// CloneBatchRequest configures a multi-browser Profile generation run.
type CloneBatchRequest struct {
	Mode                        StorageMode
	Items                       []BrowserCloneItem
	DirPrefix                   string // default "Profile-Stereo"
	DisplayPrefix               string // default "立体音"
	StartIndex                  int    // default 1 -> Profile-Stereo01 / 立体音 01
	SkipExisting                bool   // default true
	WriteAudioFlagsToLocalState bool   // default false (SEC-08)
	RegisterInLocalState        bool   // when true (ModeUserData), register in Local State if browser is closed
	StandaloneRootDir           string // required when Mode == ModeStandalone
	CleanClientID               bool   // applies to ModeStandalone
}

// CloneResultItem reports one generated (or skipped/failed) Profile directory.
type CloneResultItem struct {
	BrowserID        string
	Mode             StorageMode
	ProfileDirName   string
	DisplayName      string
	FullPath         string
	LaunchArgs       string
	Skipped          bool
	LocalStateStatus LocalStateRegStatus
	LocalStateNote   string
	Err              error
}

// CloneContext supplies browser discovery results and host hooks to CloneStrategy.
type CloneContext struct {
	Browsers     map[string]BrowserEntry
	TemplatesDir string
	RunningCheck func(exePath string) (bool, error)
	Now          time.Time
}

// CloneStrategy abstracts User Data sub-Profile vs standalone directory generation (OCP/LSP).
type CloneStrategy interface {
	ExecuteItem(ctx CloneContext, req CloneBatchRequest, item BrowserCloneItem) []CloneResultItem
}

// ExecuteCloneBatch validates req and runs the appropriate CloneStrategy across checked items.
// Never creates .lnk shortcuts and never kills user browsers.
func ExecuteCloneBatch(ctx CloneContext, req CloneBatchRequest) ([]CloneResultItem, error) {
	if req.DirPrefix == "" {
		req.DirPrefix = "Profile-Stereo"
	}
	if req.DisplayPrefix == "" {
		req.DisplayPrefix = "立体音"
	}
	if req.StartIndex <= 0 {
		req.StartIndex = 1
	}
	if ctx.Now.IsZero() {
		ctx.Now = time.Now()
	}

	var strat CloneStrategy
	switch req.Mode {
	case "", ModeUserData:
		req.Mode = ModeUserData
		strat = userDataSubProfileStrategy{}
	case ModeStandalone:
		if strings.TrimSpace(req.StandaloneRootDir) == "" {
			return nil, errors.New("独立目录模式必须选择输出根目录")
		}
		strat = standaloneDirStrategy{}
	default:
		return nil, fmt.Errorf("未知的存放模式: %s", req.Mode)
	}

	var results []CloneResultItem
	for _, it := range req.Items {
		if !it.Checked {
			continue
		}
		if it.Count <= 0 {
			it.Count = 1
		}
		if it.Count > MaxCloneCountPerBrowser {
			it.Count = MaxCloneCountPerBrowser
		}
		results = append(results, strat.ExecuteItem(ctx, req, it)...)
	}
	return results, nil
}

type userDataSubProfileStrategy struct{}

func (userDataSubProfileStrategy) ExecuteItem(ctx CloneContext, req CloneBatchRequest, item BrowserCloneItem) []CloneResultItem {
	b, ok := ctx.Browsers[item.BrowserID]
	if !ok {
		return []CloneResultItem{{BrowserID: item.BrowserID, Err: fmt.Errorf("未知浏览器: %s", item.BrowserID)}}
	}
	if strings.TrimSpace(b.EffectiveUserDataDir) == "" {
		return []CloneResultItem{{BrowserID: item.BrowserID, Err: fmt.Errorf("%s 缺少 User Data 目录配置", b.DisplayName)}}
	}

	// Optional Local State audio flags merge (SEC-08): only when explicitly requested and browser is closed.
	if req.WriteAudioFlagsToLocalState {
		if _, err := MergeAudioFlagsIntoLocalState(b.EffectiveUserDataDir, b.ExePath, b.MajorVersion, ctx.RunningCheck, ctx.Now); err != nil {
			return []CloneResultItem{{BrowserID: item.BrowserID, Err: err}}
		}
	}

	srcUserData, cleanupSrc, err := resolveTemplateUserData(ctx.TemplatesDir, item)
	if err != nil {
		return []CloneResultItem{{BrowserID: item.BrowserID, Err: err}}
	}
	defer cleanupSrc()

	srcDefault := filepath.Join(srcUserData, "Default")
	if st, serr := os.Stat(srcDefault); serr != nil || !st.IsDir() {
		return []CloneResultItem{{BrowserID: item.BrowserID, Err: fmt.Errorf("模板缺少 Default 子目录: %s", srcDefault)}}
	}

	var out []CloneResultItem
	for i := 0; i < item.Count; i++ {
		num := req.StartIndex + i
		dirName := fmt.Sprintf("%s%02d", req.DirPrefix, num)
		dispName := fmt.Sprintf("%s %02d", req.DisplayPrefix, num)
		targetDir, verr := validateCloneDirName(b.EffectiveUserDataDir, req.DirPrefix, dirName, ModeUserData)
		if verr != nil {
			out = append(out, CloneResultItem{BrowserID: item.BrowserID, Mode: ModeUserData, ProfileDirName: dirName, Err: verr})
			continue
		}
		args := fmt.Sprintf("--profile-directory=%s --disable-features=WebRtcAllowInputVolumeAdjustment,ChromeWideEchoCancellation", dirName)

		if _, serr := os.Lstat(targetDir); serr == nil {
			if req.SkipExisting {
				out = append(out, CloneResultItem{
					BrowserID:      item.BrowserID,
					Mode:           ModeUserData,
					ProfileDirName: dirName,
					DisplayName:    dispName,
					FullPath:       targetDir,
					LaunchArgs:     args,
					Skipped:        true,
				})
				continue
			}
			out = append(out, CloneResultItem{
				BrowserID:      item.BrowserID,
				Mode:           ModeUserData,
				ProfileDirName: dirName,
				FullPath:       targetDir,
				Err:            fmt.Errorf("默认 User Data 模式禁止覆盖已存在目录 %s（请勾选跳过已存在同名目录或手动移走后重试）", dirName),
			})
			continue
		} else if !errors.Is(serr, os.ErrNotExist) {
			out = append(out, CloneResultItem{BrowserID: item.BrowserID, Mode: ModeUserData, ProfileDirName: dirName, FullPath: targetDir, Err: serr})
			continue
		}

		if err := copyDirRecursive(srcDefault, targetDir); err != nil {
			out = append(out, CloneResultItem{BrowserID: item.BrowserID, Mode: ModeUserData, ProfileDirName: dirName, FullPath: targetDir, Err: err})
			continue
		}
		if err := setPreferencesProfileName(filepath.Join(targetDir, "Preferences"), dispName, item.FallbackAudioInputRanking); err != nil {
			out = append(out, CloneResultItem{BrowserID: item.BrowserID, Mode: ModeUserData, ProfileDirName: dirName, FullPath: targetDir, Err: err})
			continue
		}
		out = append(out, CloneResultItem{
			BrowserID:      item.BrowserID,
			Mode:           ModeUserData,
			ProfileDirName: dirName,
			DisplayName:    dispName,
			FullPath:       targetDir,
			LaunchArgs:     args,
		})
	}

	if req.RegisterInLocalState {
		var regs []ProfileRegistration
		var idxs []int
		for idx, r := range out {
			if r.Err != nil {
				continue
			}
			regs = append(regs, ProfileRegistration{
				DirName:     r.ProfileDirName,
				DisplayName: r.DisplayName,
			})
			idxs = append(idxs, idx)
		}
		if len(regs) > 0 {
			statuses, _, rerr := RegisterProfilesInLocalState(b.EffectiveUserDataDir, b.ExePath, regs, ctx.RunningCheck, ctx.Now)
			if rerr != nil {
				if errors.Is(rerr, ErrBrowserRunning) {
					for _, idx := range idxs {
						out[idx].LocalStateStatus = LocalStateRegNeedsLaunch
					}
				} else {
					for _, idx := range idxs {
						out[idx].LocalStateStatus = LocalStateRegFailed
						out[idx].LocalStateNote = rerr.Error()
					}
				}
			} else {
				for _, idx := range idxs {
					out[idx].LocalStateStatus = statuses[out[idx].ProfileDirName]
				}
			}
		}
	}
	return out
}

type standaloneDirStrategy struct{}

func (standaloneDirStrategy) ExecuteItem(ctx CloneContext, req CloneBatchRequest, item BrowserCloneItem) []CloneResultItem {
	b, ok := ctx.Browsers[item.BrowserID]
	if !ok {
		return []CloneResultItem{{BrowserID: item.BrowserID, Err: fmt.Errorf("未知浏览器: %s", item.BrowserID)}}
	}
	srcUserData, cleanupSrc, err := resolveTemplateUserData(ctx.TemplatesDir, item)
	if err != nil {
		return []CloneResultItem{{BrowserID: item.BrowserID, Err: err}}
	}
	defer cleanupSrc()

	browserFolder := sanitizeFolderTitle(b.ShortLabel)
	if browserFolder == "" {
		browserFolder = sanitizeSlug(item.BrowserID)
	}

	baseBrowserDir := filepath.Join(req.StandaloneRootDir, browserFolder)
	var out []CloneResultItem
	for i := 0; i < item.Count; i++ {
		num := req.StartIndex + i
		dirName := fmt.Sprintf("%s%02d", req.DirPrefix, num)
		dispName := fmt.Sprintf("%s %02d", req.DisplayPrefix, num)
		targetDir, verr := validateCloneDirName(baseBrowserDir, req.DirPrefix, dirName, ModeStandalone)
		if verr != nil {
			out = append(out, CloneResultItem{BrowserID: item.BrowserID, Mode: ModeStandalone, ProfileDirName: dirName, Err: verr})
			continue
		}
		args := fmt.Sprintf(`--user-data-dir="%s" --disable-features=WebRtcAllowInputVolumeAdjustment,ChromeWideEchoCancellation`, targetDir)

		if _, serr := os.Lstat(targetDir); serr == nil && req.SkipExisting {
			out = append(out, CloneResultItem{
				BrowserID:      item.BrowserID,
				Mode:           ModeStandalone,
				ProfileDirName: dirName,
				DisplayName:    dispName,
				FullPath:       targetDir,
				LaunchArgs:     args,
				Skipped:        true,
			})
			continue
		}
		if err := copyDirRecursive(srcUserData, targetDir); err != nil {
			out = append(out, CloneResultItem{BrowserID: item.BrowserID, Mode: ModeStandalone, ProfileDirName: dirName, FullPath: targetDir, Err: err})
			continue
		}
		if item.Source != SourceImported {
			if err := seedStandaloneAudioExperiments(filepath.Join(targetDir, "Local State"), b.MajorVersion); err != nil {
				out = append(out, CloneResultItem{BrowserID: item.BrowserID, Mode: ModeStandalone, ProfileDirName: dirName, FullPath: targetDir, Err: err})
				continue
			}
		}
		if req.CleanClientID {
			if err := cleanLocalStateClientID(filepath.Join(targetDir, "Local State")); err != nil {
				out = append(out, CloneResultItem{BrowserID: item.BrowserID, Mode: ModeStandalone, ProfileDirName: dirName, FullPath: targetDir, Err: err})
				continue
			}
		}
		if err := setPreferencesProfileName(filepath.Join(targetDir, "Default", "Preferences"), dispName, item.FallbackAudioInputRanking); err != nil {
			out = append(out, CloneResultItem{BrowserID: item.BrowserID, Mode: ModeStandalone, ProfileDirName: dirName, FullPath: targetDir, Err: err})
			continue
		}
		out = append(out, CloneResultItem{
			BrowserID:      item.BrowserID,
			Mode:           ModeStandalone,
			ProfileDirName: dirName,
			DisplayName:    dispName,
			FullPath:       targetDir,
			LaunchArgs:     args,
		})
	}
	return out
}

// LaunchFirstRegister starts the target browser once with --profile-directory so it registers the sub-Profile.
// When userDataDir is non-empty, --user-data-dir is included (for custom/portable or overridden User Data dirs).
func LaunchFirstRegister(exePath, profileDirName, userDataDir string) error {
	if exePath == "" {
		return errors.New("未找到该浏览器的可执行文件")
	}
	args := make([]string, 0, 3)
	if ud := strings.TrimSpace(userDataDir); ud != "" {
		args = append(args, "--user-data-dir="+ud)
	}
	args = append(args,
		"--profile-directory="+profileDirName,
		"--disable-features=WebRtcAllowInputVolumeAdjustment,ChromeWideEchoCancellation",
	)
	return exec.Command(exePath, args...).Start()
}

// LaunchStandaloneTest starts a standalone --user-data-dir browser instance for temporary testing.
func LaunchStandaloneTest(exePath, userDataDir string) error {
	if exePath == "" {
		return errors.New("未找到该浏览器的可执行文件")
	}
	return exec.Command(
		exePath,
		"--user-data-dir="+userDataDir,
		"--no-first-run",
		"--no-default-browser-check",
		"--disable-features=WebRtcAllowInputVolumeAdjustment,ChromeWideEchoCancellation",
	).Start()
}

func resolveTemplateUserData(templatesDir string, item BrowserCloneItem) (string, func(), error) {
	if item.Source == SourceImported && item.TemplateID != "" {
		tplDir, err := ResolveTemplateDir(templatesDir, item.BrowserID, item.TemplateID)
		if err != nil {
			return "", func() {}, err
		}
		ud := filepath.Join(tplDir, "user-data")
		if st, err := os.Stat(ud); err == nil && st.IsDir() {
			if cerr := CheckTemplateInUse(ud); cerr != nil {
				return "", func() {}, cerr
			}
			return ud, func() {}, nil
		}
		return "", func() {}, fmt.Errorf("未找到外部导入模板: %s/%s", item.BrowserID, item.TemplateID)
	}
	tmp, err := os.MkdirTemp("", "stereokit-builtin-*")
	if err != nil {
		return "", func() {}, err
	}
	if err := copyBuiltinEmbedToDir(tmp, item.BrowserID); err != nil {
		_ = os.RemoveAll(tmp)
		return "", func() {}, err
	}
	return tmp, func() { _ = os.RemoveAll(tmp) }, nil
}

func setPreferencesProfileName(prefsPath, dispName string, fallbackAudioInput []string) error {
	root := make(map[string]any)
	if raw, err := os.ReadFile(prefsPath); err == nil && len(strings.TrimSpace(string(raw))) > 0 {
		if uerr := json.Unmarshal(raw, &root); uerr != nil {
			return uerr
		}
	}
	prof, ok := root["profile"].(map[string]any)
	if !ok || prof == nil {
		prof = make(map[string]any)
		root["profile"] = prof
	}
	prof["name"] = dispName

	if len(fallbackAudioInput) > 0 && !hasNonEmptyRanking(root) {
		med, ok := root["media"].(map[string]any)
		if !ok || med == nil {
			med = make(map[string]any)
			root["media"] = med
		}
		ai, ok := med["audio_input"].(map[string]any)
		if !ok || ai == nil {
			ai = make(map[string]any)
			med["audio_input"] = ai
		}
		ai["user_preference_ranking"] = append([]string(nil), fallbackAudioInput...)
	}

	data, err := json.MarshalIndent(root, "", "  ")
	if err != nil {
		return err
	}
	return filesafety.WriteFileAtomic(prefsPath, append(data, '\n'), 0o644)
}

func hasNonEmptyRanking(root map[string]any) bool {
	med, ok := root["media"].(map[string]any)
	if !ok || med == nil {
		return false
	}
	ai, ok := med["audio_input"].(map[string]any)
	if !ok || ai == nil {
		return false
	}
	arr, ok := ai["user_preference_ranking"].([]any)
	return ok && len(arr) > 0
}

func seedStandaloneAudioExperiments(lsPath string, major int) error {
	root := make(map[string]any)
	if raw, err := os.ReadFile(lsPath); err == nil {
		if len(strings.TrimSpace(string(raw))) > 0 {
			if uerr := json.Unmarshal(raw, &root); uerr != nil {
				return fmt.Errorf("解析独立目录 Local State 失败: %w", uerr)
			}
		}
	} else if !os.IsNotExist(err) {
		return err
	}

	browserMap, ok := root["browser"].(map[string]any)
	if !ok || browserMap == nil {
		browserMap = make(map[string]any)
		root["browser"] = browserMap
	}

	var existingFlags []string
	if arr, ok := browserMap["enabled_labs_experiments"].([]any); ok {
		for _, item := range arr {
			if s, ok := item.(string); ok {
				existingFlags = append(existingFlags, s)
			}
		}
	}
	seen := make(map[string]struct{}, len(existingFlags))
	for _, f := range existingFlags {
		seen[f] = struct{}{}
	}
	for _, add := range AudioExperiments(major) {
		if _, exists := seen[add]; !exists {
			existingFlags = append(existingFlags, add)
			seen[add] = struct{}{}
		}
	}
	browserMap["enabled_labs_experiments"] = existingFlags

	data, err := json.MarshalIndent(root, "", "  ")
	if err != nil {
		return err
	}
	return filesafety.WriteFileAtomic(lsPath, append(data, '\n'), 0o644)
}

func cleanLocalStateClientID(lsPath string) error {
	raw, err := os.ReadFile(lsPath)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		return err
	}
	root := make(map[string]any)
	if err := json.Unmarshal(raw, &root); err != nil {
		return err
	}
	stripLocalStateIdentifiers(root)
	data, err := json.MarshalIndent(root, "", "  ")
	if err != nil {
		return err
	}
	return filesafety.WriteFileAtomic(lsPath, append(data, '\n'), 0o644)
}

type copyTask struct {
	src string
	dst string
}

func copyDirRecursive(src, dst string) error {
	_, statErr := os.Stat(dst)
	dstExisted := statErr == nil

	var tasks []copyTask
	walkErr := filepath.WalkDir(src, func(path string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(src, path)
		if err != nil {
			return err
		}
		target := dst
		if rel != "." {
			target = filepath.Join(dst, rel)
		}
		if d.IsDir() {
			return os.MkdirAll(target, 0o755)
		}
		if d.Type()&os.ModeSymlink != 0 || !d.Type().IsRegular() {
			return nil
		}
		// Never copy .lnk or runtime locks.
		low := strings.ToLower(d.Name())
		if strings.HasSuffix(low, ".lnk") || low == "singletonlock" || low == "singletonsocket" || low == "singletoncookie" || low == "lockfile" {
			return nil
		}
		tasks = append(tasks, copyTask{src: path, dst: target})
		return nil
	})
	if walkErr != nil {
		if !dstExisted {
			_ = os.RemoveAll(dst)
		}
		return walkErr
	}
	if len(tasks) == 0 {
		return nil
	}

	var copyErr error
	if len(tasks) == 1 {
		buf := make([]byte, 64*1024)
		copyErr = copyFileStream(tasks[0].src, tasks[0].dst, buf)
	} else {
		workers := min(len(tasks), min(8, max(2, runtime.GOMAXPROCS(0))))
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()

		var nextIdx atomic.Int64
		var errOnce sync.Once
		var wg sync.WaitGroup

		for w := 0; w < workers; w++ {
			wg.Add(1)
			go func() {
				defer wg.Done()
				buf := make([]byte, 64*1024)
				for {
					if ctx.Err() != nil {
						return
					}
					idx := int(nextIdx.Add(1) - 1)
					if idx >= len(tasks) {
						return
					}
					t := tasks[idx]
					if err := copyFileStream(t.src, t.dst, buf); err != nil {
						errOnce.Do(func() {
							copyErr = err
							cancel()
						})
						return
					}
				}
			}()
		}
		wg.Wait()
	}

	if copyErr != nil {
		if !dstExisted {
			_ = os.RemoveAll(dst)
		}
		return copyErr
	}
	return nil
}

func copyFileStream(src, dst string, buf []byte) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()

	out, err := os.OpenFile(dst, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o644)
	if err != nil {
		return err
	}
	_, copyErr := io.CopyBuffer(out, in, buf)
	closeErr := out.Close()
	if copyErr != nil {
		return copyErr
	}
	return closeErr
}

func sanitizeFolderTitle(s string) string {
	var b strings.Builder
	for _, r := range strings.TrimSpace(s) {
		if strings.ContainsRune(`<>:"/\|?*`, r) || r < 0x20 || r == 0x7f {
			continue
		}
		b.WriteRune(r)
	}
	clean := strings.TrimRight(b.String(), " .")
	if clean == "" || clean == "." || clean == ".." {
		return ""
	}
	stem := strings.ToUpper(clean)
	if dot := strings.IndexByte(stem, '.'); dot >= 0 {
		stem = stem[:dot]
	}
	stem = strings.TrimRight(stem, " ")
	if isWinReservedFolderStem(stem) {
		return ""
	}
	return clean
}

func isWinReservedFolderStem(upperStem string) bool {
	switch upperStem {
	case "CON", "PRN", "AUX", "NUL", "CONIN$", "CONOUT$",
		"COM1", "COM2", "COM3", "COM4", "COM5", "COM6", "COM7", "COM8", "COM9",
		"LPT1", "LPT2", "LPT3", "LPT4", "LPT5", "LPT6", "LPT7", "LPT8", "LPT9":
		return true
	default:
		return false
	}
}

func validateCloneDirName(baseDir, dirPrefix, dirName string, mode StorageMode) (string, error) {
	if strings.TrimSpace(dirPrefix) == "" || strings.TrimSpace(dirName) == "" {
		return "", errors.New("Profile 目录前缀不能为空")
	}
	for _, s := range []string{dirPrefix, dirName} {
		if strings.Contains(s, "..") || strings.ContainsAny(s, `/\<>:"|?*`) {
			return "", fmt.Errorf("非法的 Profile 目录名: %q", s)
		}
		for _, r := range s {
			if r < 0x20 || r == 0x7f {
				return "", fmt.Errorf("非法的 Profile 目录名: %q", s)
			}
		}
	}
	if dirName == "." || dirName == ".." || strings.HasSuffix(dirName, " ") || strings.HasSuffix(dirName, ".") {
		return "", fmt.Errorf("非法的 Profile 目录名: %q", dirName)
	}
	if filepath.Dir(dirName) != "." || filepath.Base(dirName) != dirName {
		return "", fmt.Errorf("Profile 目录名不能包含多级路径: %q", dirName)
	}
	stem := strings.ToUpper(dirName)
	if dot := strings.IndexByte(stem, '.'); dot >= 0 {
		stem = stem[:dot]
	}
	stem = strings.TrimRight(stem, " ")
	if isWinReservedFolderStem(stem) {
		return "", fmt.Errorf("Profile 目录名不能使用 Windows 保留设备名: %q", dirName)
	}
	if mode == ModeUserData {
		low := strings.ToLower(strings.TrimSpace(dirName))
		if low == "default" || low == "system profile" || low == "guest profile" || strings.HasPrefix(low, "profile ") {
			return "", fmt.Errorf("默认 User Data 模式禁止使用 Chromium 日常/保留目录名 %q", dirName)
		}
	}
	absBase, err := filepath.Abs(baseDir)
	if err != nil {
		return "", err
	}
	absTarget := filepath.Join(absBase, dirName)
	if !strings.EqualFold(filepath.Dir(absTarget), absBase) {
		return "", fmt.Errorf("Profile 目标路径越界: %s", absTarget)
	}
	return absTarget, nil
}
