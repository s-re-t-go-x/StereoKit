package browser

import (
	"bytes"
	"embed"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"stereo-kit/internal/filesafety"
)

//go:embed all:embed all:embed_overrides
var builtinEmbedFS embed.FS

// TemplateMeta holds template.meta.json metadata for master & imported ZIP packages.
type TemplateMeta struct {
	ID               string    `json:"id"`
	Name             string    `json:"name"`
	BrowserID        string    `json:"browser_id"`
	CreatedAt        time.Time `json:"created_at"`
	TrimmedAt        time.Time `json:"trimmed_at,omitempty"`
	SizeBeforeBytes  int64     `json:"size_before_bytes"`
	SizeAfterBytes   int64     `json:"size_after_bytes"`
	AudioFlagsSeeded bool      `json:"audio_flags_seeded"`
	Sanitized        bool      `json:"sanitized"`
	Notes            string    `json:"notes"`
}

// FlagsGuideItem describes one manual browser://flags instruction for copy-paste.
type FlagsGuideItem struct {
	FlagID    string
	URL       string
	TargetVal string
	Explain   string
}

// FlagsGuide holds per-browser manual flags instructions.
type FlagsGuide struct {
	BrowserID   string
	BrowserName string
	Items       []FlagsGuideItem
	CopyText    string
}

// BuildUnexpireFlags generates [max(145, major-4)..major] temporary-unexpire-flags entries.
func BuildUnexpireFlags(major int) []string {
	if major < 145 {
		major = 150
	}
	start := max(145, major-4)
	out := make([]string, 0, major-start+1)
	for m := start; m <= major; m++ {
		out = append(out, "temporary-unexpire-flags-m"+strconv.Itoa(m)+"@1")
	}
	return out
}

// AudioExperiments returns the full set of audio labs experiments for a browser major version.
func AudioExperiments(major int) []string {
	flags := BuildUnexpireFlags(major)
	return append(flags,
		"enable-webrtc-allow-input-volume-adjustment@2",
		"chrome-wide-echo-cancellation@2",
	)
}

// BuildManualFlagsGuide creates the per-browser manual flags table (docs/03-browser-profile-spec.md §3.4).
func BuildManualFlagsGuide(browserID, displayName string) FlagsGuide {
	scheme := "chrome"
	for _, sp := range builtinSpecs {
		if sp.ID == browserID {
			scheme = sp.FlagScheme
			if displayName == "" {
				displayName = sp.DisplayName
			}
			break
		}
	}
	if displayName == "" {
		displayName = browserID
	}

	items := []FlagsGuideItem{
		{
			FlagID:    "enable-webrtc-allow-input-volume-adjustment",
			URL:       scheme + "://flags/#enable-webrtc-allow-input-volume-adjustment",
			TargetVal: "Disabled",
			Explain:   "禁止网页/WebRTC 自动拉低或拉高麦克风音量（防混音串音音量漂移）",
		},
		{
			FlagID:    "chrome-wide-echo-cancellation",
			URL:       scheme + "://flags/#chrome-wide-echo-cancellation",
			TargetVal: "Disabled",
			Explain:   "关闭浏览器全局回声消除，保留立体声双轨分离效果",
		},
	}
	var b strings.Builder
	fmt.Fprintf(&b, "%s 立体音实验项手动对照表：\n", displayName)
	for _, it := range items {
		fmt.Fprintf(&b, "- %s -> 设为 %s\n", it.URL, it.TargetVal)
	}
	return FlagsGuide{
		BrowserID:   browserID,
		BrowserName: displayName,
		Items:       items,
		CopyText:    b.String(),
	}
}

// InitMasterTemplate initializes a clean master template directory under templatesRoot/<browserID>/<slug>.
func InitMasterTemplate(templatesRoot, browserID, name string, majorVersion int, seedAudioFlags bool) (string, TemplateMeta, error) {
	if strings.TrimSpace(browserID) == "" {
		return "", TemplateMeta{}, errors.New("browser_id 不能为空")
	}
	if browserID == "." || browserID == ".." || strings.ContainsAny(browserID, `/\`) || strings.Contains(browserID, "..") {
		return "", TemplateMeta{}, errors.New("非法的 browser_id 路径标识")
	}
	slug := sanitizeSlug(browserID + "-master-" + time.Now().Format("20060102-150405"))
	tplDir, err := ResolveTemplateDir(templatesRoot, browserID, slug)
	if err != nil {
		return "", TemplateMeta{}, err
	}
	for suffix := 2; ; suffix++ {
		if _, err := os.Stat(tplDir); os.IsNotExist(err) {
			break
		}
		slug = sanitizeSlug(fmt.Sprintf("%s-master-%s-%d", browserID, time.Now().Format("20060102-150405"), suffix))
		tplDir, err = ResolveTemplateDir(templatesRoot, browserID, slug)
		if err != nil {
			return "", TemplateMeta{}, err
		}
	}
	userDataDir := filepath.Join(tplDir, "user-data")
	if err := os.MkdirAll(filepath.Join(userDataDir, "Default"), 0o755); err != nil {
		return "", TemplateMeta{}, err
	}
	if err := copyBuiltinEmbedToDir(userDataDir, browserID); err != nil {
		return "", TemplateMeta{}, err
	}

	lsPath := filepath.Join(userDataDir, "Local State")
	localStateObj := make(map[string]any)
	if raw, rerr := os.ReadFile(lsPath); rerr == nil && len(strings.TrimSpace(string(raw))) > 0 {
		if uerr := json.Unmarshal(raw, &localStateObj); uerr != nil {
			return "", TemplateMeta{}, uerr
		}
	}
	bm, _ := localStateObj["browser"].(map[string]any)
	if seedAudioFlags {
		if bm == nil {
			bm = make(map[string]any)
			localStateObj["browser"] = bm
		}
		bm["enabled_labs_experiments"] = AudioExperiments(majorVersion)
	} else if bm != nil {
		delete(bm, "enabled_labs_experiments")
		if len(bm) == 0 {
			delete(localStateObj, "browser")
		}
	}
	lsBytes, err := json.MarshalIndent(localStateObj, "", "  ")
	if err != nil {
		return "", TemplateMeta{}, err
	}
	if err := filesafety.WriteFileAtomic(lsPath, append(lsBytes, '\n'), 0o644); err != nil {
		return "", TemplateMeta{}, err
	}

	if name == "" {
		name = browserID + " 立体音母版"
	}
	meta := TemplateMeta{
		ID:               slug,
		Name:             name,
		BrowserID:        browserID,
		CreatedAt:        time.Now(),
		AudioFlagsSeeded: seedAudioFlags,
		Notes:            "由 StereoKit 初始化的立体音母版",
	}
	if err := SaveTemplateMeta(tplDir, meta); err != nil {
		return "", TemplateMeta{}, err
	}
	return tplDir, meta, nil
}

// SaveTemplateMeta writes template.meta.json atomically into tplDir.
func SaveTemplateMeta(tplDir string, meta TemplateMeta) error {
	data, err := json.MarshalIndent(meta, "", "  ")
	if err != nil {
		return err
	}
	return filesafety.WriteFileAtomic(filepath.Join(tplDir, "template.meta.json"), append(data, '\n'), 0o644)
}

// LoadTemplateMeta reads template.meta.json from tplDir.
func LoadTemplateMeta(tplDir string) (TemplateMeta, error) {
	var meta TemplateMeta
	data, err := os.ReadFile(filepath.Join(tplDir, "template.meta.json"))
	if err != nil {
		return meta, err
	}
	err = json.Unmarshal(data, &meta)
	return meta, err
}

// ListImportedTemplates scans %LOCALAPPDATA%\StereoKit\templates\<browser-id>\<slug>.
func ListImportedTemplates(templatesRoot string) map[string][]TemplateMeta {
	res := make(map[string][]TemplateMeta)
	browsers, err := os.ReadDir(templatesRoot)
	if err != nil {
		return res
	}
	for _, b := range browsers {
		if !b.IsDir() {
			continue
		}
		bDir := filepath.Join(templatesRoot, b.Name())
		slugs, err := os.ReadDir(bDir)
		if err != nil {
			continue
		}
		for _, sl := range slugs {
			if !sl.IsDir() {
				continue
			}
			tplDir := filepath.Join(bDir, sl.Name())
			meta, err := LoadTemplateMeta(tplDir)
			if err != nil {
				continue
			}
			if meta.BrowserID == "" {
				meta.BrowserID = b.Name()
			}
			if meta.ID == "" {
				meta.ID = sl.Name()
			}
			res[meta.BrowserID] = append(res[meta.BrowserID], meta)
		}
	}
	return res
}

// CheckTemplateInUse returns an error if Chromium lock files indicate the template user-data is currently open.
func CheckTemplateInUse(userDataDir string) error {
	for _, lockName := range []string{"SingletonLock", "SingletonSocket", "SingletonCookie", "lockfile"} {
		p := filepath.Join(userDataDir, lockName)
		if _, err := os.Stat(p); err == nil {
			// Probe exclusive open on lockfile if possible.
			if f, oerr := os.OpenFile(p, os.O_RDWR, 0); oerr != nil {
				return fmt.Errorf("母版目录正被浏览器占用（检测到锁文件 %s），请先关闭母版浏览器窗口后再操作", lockName)
			} else {
				_ = f.Close()
			}
			if lockName == "SingletonLock" || lockName == "SingletonSocket" {
				return fmt.Errorf("检测到母版运行态文件 %s，请先确认已关闭母版浏览器窗口", lockName)
			}
		}
	}
	return nil
}

// ResolveTemplateDir validates browserID and templateID and resolves the template
// directory strictly beneath templatesRoot.
func ResolveTemplateDir(templatesRoot, browserID, templateID string) (string, error) {
	if strings.TrimSpace(templatesRoot) == "" {
		return "", errors.New("templatesRoot 不能为空")
	}
	if strings.TrimSpace(browserID) == "" || strings.TrimSpace(templateID) == "" {
		return "", errors.New("browser_id 与 template_id 不能为空")
	}
	for _, seg := range []string{browserID, templateID} {
		if seg == "." || seg == ".." || strings.ContainsAny(seg, `/\`) || strings.Contains(seg, "..") {
			return "", errors.New("非法的模板路径标识")
		}
	}
	rootAbs, err := filepath.Abs(templatesRoot)
	if err != nil {
		return "", err
	}
	tplDir, err := filepath.Abs(filepath.Join(rootAbs, browserID, templateID))
	if err != nil {
		return "", err
	}
	rel, err := filepath.Rel(rootAbs, tplDir)
	if err != nil || rel == "." || strings.HasPrefix(rel, "..") {
		return "", errors.New("禁止访问模板根目录之外的路径")
	}
	return tplDir, nil
}

// DeleteTemplate removes a specific template directory safely after verifying it stays inside
// templatesRoot and is not currently open in a running browser.
func DeleteTemplate(templatesRoot, browserID, templateID string) error {
	tplDir, err := ResolveTemplateDir(templatesRoot, browserID, templateID)
	if err != nil {
		return err
	}
	if err := CheckTemplateInUse(filepath.Join(tplDir, "user-data")); err != nil {
		return err
	}
	return os.RemoveAll(tplDir)
}

// LaunchMasterWindow starts an isolated browser window pointing to userDataDir for template customization.
func LaunchMasterWindow(exePath, userDataDir string) error {
	if exePath == "" {
		return errors.New("未找到该浏览器的可执行文件")
	}
	cmd := exec.Command(
		exePath,
		"--user-data-dir="+userDataDir,
		"--no-first-run",
		"--no-default-browser-check",
		"--disable-features=WebRtcAllowInputVolumeAdjustment,ChromeWideEchoCancellation",
	)
	return cmd.Start()
}

// ErrBrowserRunning indicates Local State mutation was safely skipped because the browser is open.
var ErrBrowserRunning = errors.New("目标浏览器正在运行")

// LocalStateRegStatus reports how a generated sub-Profile is registered in Local State.
type LocalStateRegStatus string

const (
	LocalStateRegNone        LocalStateRegStatus = ""
	LocalStateRegWritten     LocalStateRegStatus = "written"
	LocalStateRegExisting    LocalStateRegStatus = "existing"
	LocalStateRegNeedsLaunch LocalStateRegStatus = "needs_launch"
	LocalStateRegFailed      LocalStateRegStatus = "failed"
)

// ProfileRegistration describes one sub-Profile entry to register in Local State.
type ProfileRegistration struct {
	DirName     string
	DisplayName string
}

// MergeAudioFlagsIntoLocalState implements SEC-08 optional Local State injection:
// 1) Refuses if the target browser executable is running (via runningCheck, never force-kills);
// 2) Creates a non-overwriting .bak backup alongside Local State;
// 3) Preserves all existing JSON fields and merges ONLY browser.enabled_labs_experiments;
// 4) Writes atomically.
func MergeAudioFlagsIntoLocalState(
	userDataDir string,
	exePath string,
	majorVersion int,
	runningCheck func(exePath string) (bool, error),
	now time.Time,
) (backupPath string, err error) {
	return mutateLocalStateWhenClosed(
		userDataDir,
		exePath,
		runningCheck,
		now,
		true,
		true,
		"请先完全关闭该浏览器全部窗口后再写入音频实验项（绝不强杀进程）",
		func(root map[string]any) bool {
			browserMap := ensureObjectMap(root, "browser")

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
			for _, add := range AudioExperiments(majorVersion) {
				if _, exists := seen[add]; !exists {
					existingFlags = append(existingFlags, add)
					seen[add] = struct{}{}
				}
			}
			browserMap["enabled_labs_experiments"] = existingFlags
			return true
		},
	)
}

// RegisterProfilesInLocalState safely registers newly generated sub-Profiles into Local State
// when the target browser is completely closed (no running process and no active lock files).
func RegisterProfilesInLocalState(
	userDataDir string,
	exePath string,
	profiles []ProfileRegistration,
	runningCheck func(exePath string) (bool, error),
	now time.Time,
) (map[string]LocalStateRegStatus, string, error) {
	if len(profiles) == 0 {
		return nil, "", nil
	}
	statuses := make(map[string]LocalStateRegStatus, len(profiles))
	bak, err := mutateLocalStateWhenClosed(
		userDataDir,
		exePath,
		runningCheck,
		now,
		true,
		true,
		"请先关闭该浏览器全部窗口，或改用拉起注册",
		func(root map[string]any) bool {
			prof := ensureObjectMap(root, "profile")
			infoCache := ensureObjectMap(prof, "info_cache")

			orderRaw, hasOrder := prof["profiles_order"].([]any)
			var inOrder map[string]bool
			if hasOrder {
				inOrder = make(map[string]bool, len(orderRaw))
				for _, v := range orderRaw {
					if s, ok := v.(string); ok {
						inOrder[s] = true
					}
				}
			}

			changed := false
			for _, p := range profiles {
				if strings.TrimSpace(p.DirName) == "" {
					continue
				}
				if _, exists := infoCache[p.DirName]; exists {
					statuses[p.DirName] = LocalStateRegExisting
				} else {
					name := strings.TrimSpace(p.DisplayName)
					if name == "" {
						name = p.DirName
					}
					infoCache[p.DirName] = map[string]any{
						"avatar_icon":                  "chrome://theme/IDR_PROFILE_AVATAR_26",
						"is_ephemeral":                 false,
						"is_omitted_from_profile_list": false,
						"is_using_default_avatar":      true,
						"is_using_default_name":        false,
						"name":                         name,
						"shortcut_name":                name,
					}
					statuses[p.DirName] = LocalStateRegWritten
					changed = true
				}
				if hasOrder && !inOrder[p.DirName] {
					orderRaw = append(orderRaw, p.DirName)
					inOrder[p.DirName] = true
					changed = true
				}
			}
			if hasOrder && changed {
				prof["profiles_order"] = orderRaw
			}
			return changed
		},
	)
	if err != nil {
		return nil, bak, err
	}
	return statuses, bak, nil
}

func ensureObjectMap(parent map[string]any, key string) map[string]any {
	m, ok := parent[key].(map[string]any)
	if !ok || m == nil {
		m = make(map[string]any)
		parent[key] = m
	}
	return m
}

func mutateLocalStateWhenClosed(
	userDataDir string,
	exePath string,
	runningCheck func(exePath string) (bool, error),
	now time.Time,
	requireCheck bool,
	checkLock bool,
	runningMsg string,
	mutate func(root map[string]any) bool,
) (backupPath string, err error) {
	if runningCheck == nil {
		if requireCheck {
			return "", errors.New("缺少浏览器运行状态检查函数，已安全中止写入 Local State")
		}
	} else {
		running, rerr := runningCheck(exePath)
		if rerr != nil {
			return "", fmt.Errorf("检测浏览器运行状态失败，已安全中止写入 Local State: %w", rerr)
		}
		if running {
			return "", fmt.Errorf("%w: %s", ErrBrowserRunning, runningMsg)
		}
	}

	if checkLock {
		if err := CheckTemplateInUse(userDataDir); err != nil {
			return "", fmt.Errorf("%w: %v", ErrBrowserRunning, err)
		}
	}

	if err := os.MkdirAll(userDataDir, 0o755); err != nil {
		return "", err
	}
	lsPath := filepath.Join(userDataDir, "Local State")
	root := make(map[string]any)

	fileExisted := false
	if raw, rerr := os.ReadFile(lsPath); rerr == nil {
		fileExisted = true
		if len(bytes.TrimSpace(raw)) > 0 {
			dec := json.NewDecoder(bytes.NewReader(raw))
			dec.UseNumber()
			if uerr := dec.Decode(&root); uerr != nil {
				return "", fmt.Errorf("解析现有 Local State 失败，已安全中止覆盖: %w", uerr)
			}
			if root == nil {
				root = make(map[string]any)
			}
		}
	} else if !os.IsNotExist(rerr) {
		return "", rerr
	}

	if !mutate(root) {
		return "", nil
	}

	if fileExisted {
		if now.IsZero() {
			now = time.Now()
		}
		backupPath, err = filesafety.BackupFileNonOverwriting(lsPath, "stereokit", now)
		if err != nil {
			return "", fmt.Errorf("备份 Local State 失败: %w", err)
		}
	}

	out, err := json.MarshalIndent(root, "", "  ")
	if err != nil {
		return backupPath, err
	}
	out = append(out, '\n')
	return backupPath, filesafety.WriteFileAtomic(lsPath, out, 0o644)
}

func copyBuiltinEmbedToDir(dstUserData, browserID string) error {
	if err := copyEmbedTree("embed", dstUserData, false); err != nil {
		return err
	}
	bid := strings.ToLower(strings.TrimSpace(browserID))
	if bid == "" {
		return nil
	}
	ovRoot := "embed_overrides/" + bid
	info, err := fs.Stat(builtinEmbedFS, ovRoot)
	if err != nil || !info.IsDir() {
		return nil
	}
	return copyEmbedTree(ovRoot, dstUserData, true)
}

func copyEmbedTree(embedRoot, dstUserData string, mergeJSON bool) error {
	return fs.WalkDir(builtinEmbedFS, embedRoot, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel := strings.TrimPrefix(path, embedRoot)
		rel = strings.TrimPrefix(rel, "/")
		if rel == "" {
			return os.MkdirAll(dstUserData, 0o755)
		}
		target := filepath.Join(dstUserData, filepath.FromSlash(rel))
		if d.IsDir() {
			return os.MkdirAll(target, 0o755)
		}
		data, err := builtinEmbedFS.ReadFile(path)
		if err != nil {
			return err
		}
		if mergeJSON {
			if existing, rerr := os.ReadFile(target); rerr == nil {
				var dstMap, srcMap map[string]any
				if json.Unmarshal(existing, &dstMap) == nil && json.Unmarshal(data, &srcMap) == nil {
					deepMergeJSON(dstMap, srcMap)
					merged, merr := json.MarshalIndent(dstMap, "", "  ")
					if merr != nil {
						return merr
					}
					return filesafety.WriteFileAtomic(target, append(merged, '\n'), 0o644)
				}
			}
		}
		return filesafety.WriteFileAtomic(target, data, 0o644)
	})
}

func deepMergeJSON(dst, src map[string]any) {
	for k, sv := range src {
		if sMap, ok := sv.(map[string]any); ok {
			if dMap, ok := dst[k].(map[string]any); ok {
				deepMergeJSON(dMap, sMap)
				continue
			}
		}
		dst[k] = sv
	}
}

func sanitizeSlug(s string) string {
	var b strings.Builder
	for _, r := range strings.ToLower(s) {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') || r == '-' || r == '_' {
			b.WriteRune(r)
		} else {
			b.WriteByte('-')
		}
	}
	res := strings.Trim(b.String(), "-")
	if res == "" {
		return "template"
	}
	return res
}
