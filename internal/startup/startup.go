// Package startup scans and manages Windows VoiceMeeter Banana autostart entries
// while protecting Potato entries and respecting Windows StartupApproved state (SEC-06).
package startup

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"

	"stereo-kit/internal/shortcut"
)

// Entry represents a discovered Windows Startup folder or Run registry entry.
type Entry struct {
	Source           string // HKCU_Startup | HKLM_Startup | HKCU_Run64 | HKCU_Run32 | HKLM_Run64 | HKLM_Run32
	Name             string
	RawCommand       string
	NormalizedExe    string // expanded env + 8.3 resolved + stripped \\?\
	Args             string
	HasHideFlag      bool
	ApprovedDisabled bool
	Edition          string // "banana" | "potato" | "other"
	SourcePath       string // full .lnk path when Source is Startup folder
}

// AutostartState summarizes VoiceMeeter Banana and Potato autostart status.
type AutostartState struct {
	Status        string // "enabled_hidden" | "enabled_visible" | "disabled_by_windows" | "hklm_visible" | "not_configured" | "probe_failed"
	BananaEntries []Entry
	PotatoEntries []Entry
	ProbeError    error
}

// StatusLabel returns the canonical human-readable Chinese label and badge level
// ("ok" | "warn" | "neutral") for an AutostartState.Status value.
func StatusLabel(status string) (text, level string) {
	switch status {
	case "enabled_hidden":
		return "Banana 隐藏自启 (-h)", "ok"
	case "enabled_visible":
		return "自启未加 -h", "warn"
	case "disabled_by_windows":
		return "已被 Windows 禁用", "warn"
	case "hklm_visible":
		return "全局自启（非 -h）", "warn"
	case "probe_failed":
		return "自启检测异常", "warn"
	case "not_configured", "":
		return "未配置自启", "neutral"
	default:
		return "未知状态", "neutral"
	}
}

// Backend abstracts registry/filesystem autostart operations for unit testing.
type Backend interface {
	StartupDirs() (hkcuDir, hklmDir string, err error)
	ReadDirLnks(dir string) ([]string, error)
	ReadRunValues(hkcu bool, wow6432 bool) (map[string]string, error)
	ReadApprovedDisabled(scope string) (map[string]bool, error) // "HKCU_Run" | "HKLM_Run" | "HKCU_Startup" | "HKLM_Startup" | "HKCU_Run32" | "HKLM_Run32"
	WriteHKCURun(name, cmd string) error
	ExpandEnv(s string) string
	LongPath(s string) string
}

// Manager scans and updates VoiceMeeter Banana autostart using Backend and shortcut interfaces.
type Manager struct {
	Backend Backend
	Links   shortcut.LinkReader
	Writer  shortcut.LinkWriter
}

// NewWin32Manager returns a Manager backed by real Windows Registry, Startup folders, and COM shortcuts.
func NewWin32Manager(reader shortcut.LinkReader, writer shortcut.LinkWriter) *Manager {
	return &Manager{
		Backend: win32Backend{},
		Links:   reader,
		Writer:  writer,
	}
}

// Scan inspects all Startup folders, 32/64-bit Run keys, and StartupApproved states.
func (m *Manager) Scan() AutostartState {
	if m == nil || m.Backend == nil {
		return AutostartState{Status: "probe_failed", ProbeError: errors.New("startup: backend is nil")}
	}
	var st AutostartState

	hkcuStartup, hklmStartup, err := m.Backend.StartupDirs()
	if err != nil {
		return AutostartState{Status: "probe_failed", ProbeError: err}
	}

	approved := make(map[string]map[string]bool)
	for _, scope := range []string{"HKCU_Startup", "HKLM_Startup", "HKCU_Run", "HKCU_Run32", "HKLM_Run", "HKLM_Run32"} {
		disabledMap, err := m.Backend.ReadApprovedDisabled(scope)
		if err != nil {
			return AutostartState{Status: "probe_failed", ProbeError: fmt.Errorf("read StartupApproved %s: %w", scope, err)}
		}
		approved[scope] = disabledMap
	}

	scanFolder := func(source, approvedScope, dir string) error {
		if dir == "" {
			return nil
		}
		lnks, err := m.Backend.ReadDirLnks(dir)
		if err != nil {
			return err
		}
		for _, lnk := range lnks {
			if m.Links == nil {
				return errors.New("startup: LinkReader is nil")
			}
			info, err := m.Links.ReadLink(lnk)
			if err != nil {
				continue
			}
			norm := NormalizeExePathWith(info.TargetPath, m.Backend.ExpandEnv, m.Backend.LongPath)
			ed := classifyEdition(norm)
			if ed == "other" {
				continue
			}
			base := strings.ToLower(filepath.Base(lnk))
			disabled := approved[approvedScope][base]
			entry := Entry{
				Source:           source,
				Name:             filepath.Base(lnk),
				RawCommand:       info.TargetPath + " " + info.Arguments,
				NormalizedExe:    norm,
				Args:             info.Arguments,
				HasHideFlag:      hasHideFlag(info.Arguments),
				ApprovedDisabled: disabled,
				Edition:          ed,
				SourcePath:       lnk,
			}
			appendEntry(&st, entry)
		}
		return nil
	}

	if err := scanFolder("HKCU_Startup", "HKCU_Startup", hkcuStartup); err != nil {
		return AutostartState{Status: "probe_failed", ProbeError: err}
	}
	if err := scanFolder("HKLM_Startup", "HKLM_Startup", hklmStartup); err != nil {
		return AutostartState{Status: "probe_failed", ProbeError: err}
	}

	runSpecs := []struct {
		source string
		scope  string
		hkcu   bool
		wow32  bool
	}{
		{"HKCU_Run64", "HKCU_Run", true, false},
		{"HKCU_Run32", "HKCU_Run32", true, true},
		{"HKLM_Run64", "HKLM_Run", false, false},
		{"HKLM_Run32", "HKLM_Run32", false, true},
	}
	for _, rs := range runSpecs {
		vals, err := m.Backend.ReadRunValues(rs.hkcu, rs.wow32)
		if err != nil {
			return AutostartState{Status: "probe_failed", ProbeError: err}
		}
		for name, cmd := range vals {
			exeRaw, args := SplitCommandLine(cmd)
			norm := NormalizeExePathWith(exeRaw, m.Backend.ExpandEnv, m.Backend.LongPath)
			ed := classifyEdition(norm)
			if ed == "other" {
				continue
			}
			disabled := approved[rs.scope][strings.ToLower(name)]
			entry := Entry{
				Source:           rs.source,
				Name:             name,
				RawCommand:       cmd,
				NormalizedExe:    norm,
				Args:             args,
				HasHideFlag:      hasHideFlag(args),
				ApprovedDisabled: disabled,
				Edition:          ed,
			}
			appendEntry(&st, entry)
		}
	}

	st.Status = summarizeBananaStatus(st.BananaEntries)
	return st
}

func appendEntry(st *AutostartState, e Entry) {
	switch e.Edition {
	case "banana":
		st.BananaEntries = append(st.BananaEntries, e)
	case "potato":
		st.PotatoEntries = append(st.PotatoEntries, e)
	}
}

func summarizeBananaStatus(entries []Entry) string {
	if len(entries) == 0 {
		return "not_configured"
	}
	var anyEnabledHidden, anyEnabledVisibleHKCU, anyEnabledVisibleHKLM, anyDisabled bool
	for _, e := range entries {
		if e.ApprovedDisabled {
			anyDisabled = true
			continue
		}
		if e.HasHideFlag {
			anyEnabledHidden = true
		} else if strings.HasPrefix(e.Source, "HKLM_") {
			anyEnabledVisibleHKLM = true
		} else {
			anyEnabledVisibleHKCU = true
		}
	}
	switch {
	case anyEnabledHidden && !anyEnabledVisibleHKCU && !anyEnabledVisibleHKLM:
		return "enabled_hidden"
	case anyEnabledVisibleHKCU:
		return "enabled_visible"
	case anyEnabledVisibleHKLM:
		return "hklm_visible"
	case anyDisabled:
		return "disabled_by_windows"
	default:
		return "not_configured"
	}
}

// EnsureBananaHiddenAutostart idempotently configures VoiceMeeter Banana to start with -h.
// Respects SEC-06: fails closed on probe error, never bypasses StartupApproved disable,
// never escalates to modify HKLM, never touches Potato entries or StereoKit itself.
func (m *Manager) EnsureBananaHiddenAutostart(bananaExePath string) error {
	if m == nil || m.Backend == nil {
		return errors.New("startup: manager not initialized")
	}
	if bananaExePath == "" {
		return errors.New("未找到 VoiceMeeter Banana 可执行文件，无法配置开机自启")
	}
	normTarget := NormalizeExePathWith(bananaExePath, m.Backend.ExpandEnv, m.Backend.LongPath)
	if classifyEdition(normTarget) != "banana" {
		return fmt.Errorf("拒绝为非 Banana 程序配置自启: %s", bananaExePath)
	}

	st := m.Scan()
	if st.ProbeError != nil {
		return fmt.Errorf("无法检测当前开机自启状态，已中止修改: %w", st.ProbeError)
	}

	switch st.Status {
	case "enabled_hidden":
		return nil
	case "disabled_by_windows":
		return errors.New("VoiceMeeter Banana 自启项已被 Windows 任务管理器禁用，请先在系统“启动应用”中启用（本工具不会重复创建自启项绕过禁用）")
	case "hklm_visible":
		return errors.New("当前自启项位于系统级 HKLM，请自行以管理员身份调整或删除后重试（本工具不主动提权修改 HKLM）")
	case "enabled_visible":
		for _, e := range st.BananaEntries {
			if e.ApprovedDisabled || e.HasHideFlag || strings.HasPrefix(e.Source, "HKLM_") {
				continue
			}
			if e.Source == "HKCU_Startup" && e.SourcePath != "" {
				if m.Writer == nil || m.Links == nil {
					return errors.New("startup: LinkWriter is nil")
				}
				info, err := m.Links.ReadLink(e.SourcePath)
				if err != nil {
					return fmt.Errorf("读取自启快捷方式失败: %w", err)
				}
				info.Arguments = appendHideFlag(info.Arguments)
				info.ShowCmd = shortcut.SWShowMinNoActive
				if err := m.Writer.WriteLink(e.SourcePath, info); err != nil {
					return fmt.Errorf("更新 Banana 启动快捷方式失败: %w", err)
				}
				return nil
			}
			if strings.HasPrefix(e.Source, "HKCU_Run") {
				newArgs := appendHideFlag(e.Args)
				cmd := fmt.Sprintf(`"%s" %s`, strings.Trim(bananaExePath, `"`), newArgs)
				return m.Backend.WriteHKCURun(e.Name, strings.TrimSpace(cmd))
			}
		}
		return nil
	case "not_configured":
		hkcuDir, _, err := m.Backend.StartupDirs()
		if err != nil {
			return err
		}
		if hkcuDir == "" || m.Writer == nil {
			// Fallback to HKCU Run if Startup folder/writer unavailable
			return m.Backend.WriteHKCURun("VoiceMeeterBanana", fmt.Sprintf(`"%s" -h`, strings.Trim(bananaExePath, `"`)))
		}
		if err := os.MkdirAll(hkcuDir, 0o755); err != nil {
			return err
		}
		lnkPath := filepath.Join(hkcuDir, "VoiceMeeter Banana.lnk")
		return m.Writer.WriteLink(lnkPath, shortcut.LinkInfo{
			TargetPath: strings.Trim(bananaExePath, `"`),
			Arguments:  "-h",
			WorkingDir: filepath.Dir(strings.Trim(bananaExePath, `"`)),
			ShowCmd:    shortcut.SWShowMinNoActive,
		})
	default:
		return fmt.Errorf("未知的自启状态: %s", st.Status)
	}
}

func appendHideFlag(args string) string {
	if hasHideFlag(args) {
		return strings.TrimSpace(args)
	}
	trimmed := strings.TrimSpace(args)
	if trimmed == "" {
		return "-h"
	}
	return trimmed + " -h"
}

func hasHideFlag(args string) bool {
	for _, f := range strings.Fields(args) {
		lf := strings.ToLower(strings.TrimSpace(f))
		if lf == "-h" || lf == "/h" {
			return true
		}
	}
	return false
}

func classifyEdition(normExe string) string {
	base := strings.ToLower(filepath.Base(normExe))
	switch base {
	case "voicemeeterpro.exe", "voicemeeterpro_x64.exe":
		return "banana"
	case "voicemeeter8.exe", "voicemeeter8x64.exe":
		return "potato"
	default:
		return "other"
	}
}

// SplitCommandLine splits a Windows Run registry command into executable path and arguments.
func SplitCommandLine(cmd string) (exe string, args string) {
	s := strings.TrimSpace(cmd)
	if s == "" {
		return "", ""
	}
	if s[0] == '"' {
		if end := strings.IndexByte(s[1:], '"'); end >= 0 {
			return s[1 : 1+end], strings.TrimSpace(s[2+end:])
		}
		return strings.Trim(s, `"`), ""
	}
	lower := strings.ToLower(s)
	if idx := strings.Index(lower, ".exe"); idx >= 0 {
		end := idx + 4
		if end == len(s) || s[end] == ' ' || s[end] == '\t' {
			return s[:end], strings.TrimSpace(s[end:])
		}
	}
	if sp := strings.IndexAny(s, " \t"); sp >= 0 {
		return s[:sp], strings.TrimSpace(s[sp+1:])
	}
	return s, ""
}

// NormalizeExePath normalizes a Windows executable path (env expansion, 8.3 short path, \\?\).
func NormalizeExePath(raw string) string {
	return NormalizeExePathWith(raw, expandEnvWin32, longPathWin32)
}

// NormalizeExePathWith allows injecting env/short-path resolvers in unit tests.
func NormalizeExePathWith(raw string, expandFn func(string) string, longFn func(string) string) string {
	s := strings.TrimSpace(raw)
	s = strings.Trim(s, `"`)
	if s == "" {
		return ""
	}
	if expandFn != nil {
		s = expandFn(s)
	}
	s = strings.Trim(strings.TrimSpace(s), `"`)
	if strings.HasPrefix(strings.ToUpper(s), `\\?\UNC\`) {
		s = `\\` + s[8:]
	} else if strings.HasPrefix(s, `\\?\`) {
		s = s[4:]
	}
	if longFn != nil {
		if lp := longFn(s); lp != "" {
			s = lp
		}
	}
	s = filepath.Clean(s)
	return strings.ToLower(s)
}

var (
	kernel32Startup              = windows.NewLazySystemDLL("kernel32.dll")
	procExpandEnvironmentStrings = kernel32Startup.NewProc("ExpandEnvironmentStringsW")
	procGetLongPathNameW         = kernel32Startup.NewProc("GetLongPathNameW")
)

func expandEnvWin32(s string) string {
	if !strings.ContainsRune(s, '%') {
		return s
	}
	in, err := syscall.UTF16PtrFromString(s)
	if err != nil {
		return s
	}
	buf := make([]uint16, 1024)
	n, _, _ := procExpandEnvironmentStrings.Call(uintptr(unsafe.Pointer(in)), uintptr(unsafe.Pointer(&buf[0])), uintptr(len(buf)))
	if n == 0 || int(n) > len(buf) {
		return s
	}
	return syscall.UTF16ToString(buf)
}

func longPathWin32(s string) string {
	if !strings.ContainsRune(s, '~') {
		return s
	}
	in, err := syscall.UTF16PtrFromString(s)
	if err != nil {
		return s
	}
	buf := make([]uint16, 1024)
	n, _, _ := procGetLongPathNameW.Call(uintptr(unsafe.Pointer(in)), uintptr(unsafe.Pointer(&buf[0])), uintptr(len(buf)))
	if n == 0 || int(n) > len(buf) {
		return s
	}
	return syscall.UTF16ToString(buf)
}

type win32Backend struct{}

func (win32Backend) ExpandEnv(s string) string { return expandEnvWin32(s) }
func (win32Backend) LongPath(s string) string  { return longPathWin32(s) }

func (win32Backend) StartupDirs() (string, string, error) {
	appData := os.Getenv("APPDATA")
	progData := os.Getenv("ProgramData")
	var hkcu, hklm string
	if appData != "" {
		hkcu = filepath.Join(appData, `Microsoft\Windows\Start Menu\Programs\Startup`)
	}
	if progData != "" {
		hklm = filepath.Join(progData, `Microsoft\Windows\Start Menu\Programs\Startup`)
	}
	return hkcu, hklm, nil
}

func (win32Backend) ReadDirLnks(dir string) ([]string, error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
		return nil, err
	}
	var out []string
	for _, e := range entries {
		if !e.IsDir() && strings.EqualFold(filepath.Ext(e.Name()), ".lnk") {
			out = append(out, filepath.Join(dir, e.Name()))
		}
	}
	return out, nil
}

func (win32Backend) ReadRunValues(hkcu bool, wow6432 bool) (map[string]string, error) {
	root := registry.LOCAL_MACHINE
	if hkcu {
		root = registry.CURRENT_USER
	}
	sub := `Software\Microsoft\Windows\CurrentVersion\Run`
	var access uint32 = registry.QUERY_VALUE
	if wow6432 {
		access |= registry.WOW64_32KEY
	} else {
		access |= registry.WOW64_64KEY
	}
	k, err := registry.OpenKey(root, sub, access)
	if err != nil {
		if errors.Is(err, registry.ErrNotExist) {
			return map[string]string{}, nil
		}
		return nil, err
	}
	defer k.Close()

	names, err := k.ReadValueNames(0)
	if err != nil {
		return nil, err
	}
	res := make(map[string]string, len(names))
	for _, name := range names {
		val, _, err := k.GetStringValue(name)
		if err == nil {
			res[name] = val
		}
	}
	return res, nil
}

func (win32Backend) ReadApprovedDisabled(scope string) (map[string]bool, error) {
	var root registry.Key
	var sub string
	var access uint32 = registry.QUERY_VALUE
	switch scope {
	case "HKCU_Startup":
		root = registry.CURRENT_USER
		sub = `Software\Microsoft\Windows\CurrentVersion\Explorer\StartupApproved\StartupFolder`
	case "HKLM_Startup":
		root = registry.LOCAL_MACHINE
		sub = `Software\Microsoft\Windows\CurrentVersion\Explorer\StartupApproved\StartupFolder`
	case "HKCU_Run":
		root = registry.CURRENT_USER
		sub = `Software\Microsoft\Windows\CurrentVersion\Explorer\StartupApproved\Run`
		access |= registry.WOW64_64KEY
	case "HKCU_Run32":
		root = registry.CURRENT_USER
		sub = `Software\Microsoft\Windows\CurrentVersion\Explorer\StartupApproved\Run32`
		access |= registry.WOW64_32KEY
	case "HKLM_Run":
		root = registry.LOCAL_MACHINE
		sub = `Software\Microsoft\Windows\CurrentVersion\Explorer\StartupApproved\Run`
		access |= registry.WOW64_64KEY
	case "HKLM_Run32":
		root = registry.LOCAL_MACHINE
		sub = `Software\Microsoft\Windows\CurrentVersion\Explorer\StartupApproved\Run32`
		access |= registry.WOW64_32KEY
	default:
		return map[string]bool{}, nil
	}

	k, err := registry.OpenKey(root, sub, access)
	if err != nil {
		if errors.Is(err, registry.ErrNotExist) {
			return map[string]bool{}, nil
		}
		return nil, err
	}
	defer k.Close()

	names, err := k.ReadValueNames(0)
	if err != nil {
		return nil, err
	}
	res := make(map[string]bool, len(names))
	for _, name := range names {
		raw, _, err := k.GetBinaryValue(name)
		if err == nil && len(raw) > 0 {
			// Windows StartupApproved: 0x02 or 0x06 indicates enabled; other values (e.g. 0x03/0x07) indicate disabled.
			if raw[0] != 0x02 && raw[0] != 0x06 {
				res[strings.ToLower(name)] = true
			}
		}
	}
	return res, nil
}

func (win32Backend) WriteHKCURun(name, cmd string) error {
	k, _, err := registry.CreateKey(registry.CURRENT_USER, `Software\Microsoft\Windows\CurrentVersion\Run`, registry.SET_VALUE|registry.WOW64_64KEY)
	if err != nil {
		return err
	}
	defer k.Close()
	return k.SetStringValue(name, cmd)
}
