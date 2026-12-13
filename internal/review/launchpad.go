// Package review implements the 6-item unified manual verification launchpad.
package review

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"
)

// ReviewItemID identifies one of the 6 manual review checklist rows.
type ReviewItemID string

const (
	ItemVMWindow       ReviewItemID = "vm_window"
	ItemSoundPlayback  ReviewItemID = "sound_playback"
	ItemSoundRecording ReviewItemID = "sound_recording"
	ItemAppsVolume     ReviewItemID = "apps_volume"
	ItemStartupApps    ReviewItemID = "startup_apps"
	ItemOutputDirs     ReviewItemID = "output_dirs"
)

// ReviewItemState holds checklist status and automatic detection text for one review item.
type ReviewItemState struct {
	ID              ReviewItemID
	Title           string
	Detail          string
	AutoStatusText  string
	AutoStatusLevel string // "ok" | "warn" | "neutral"
	Opened          bool
	Checked         bool
}

// LaunchSpec describes a native Windows launch command for testing and execution.
type LaunchSpec struct {
	Kind   string // "exec" | "shell" | "multi"
	Target string
	Args   []string
	Extra  []LaunchSpec
}

// DefaultReviewItems returns the canonical 6 ordered checklist items.
func DefaultReviewItems() [6]ReviewItemState {
	return [6]ReviewItemState{
		{
			ID:     ItemVMWindow,
			Title:  "VoiceMeeter Banana 主窗口",
			Detail: "核对 A1 监听、CABLE、Line 1 无红字报错，确认 Menu 已开启开机加载最新立体音配置（Strip 1 默认留空）。",
		},
		{
			ID:     ItemSoundPlayback,
			Title:  "系统声音 · 播放选项卡",
			Detail: "确认默认播放设备、A1 物理设备独占模式已关闭，及不可达虚拟通道已按需隐藏。",
		},
		{
			ID:     ItemSoundRecording,
			Title:  "系统声音 · 录制选项卡",
			Detail: "确认默认录制设备（Voicemeeter Out B1）及放音测试时右侧电平绿条跳动。",
		},
		{
			ID:     ItemAppsVolume,
			Title:  "应用音量与设备首选项",
			Detail: "核对已应用的 4 通道成对浏览器分配（VAIO/AUX/CABLE/Line 1）及直出物理 A1 的浏览器。",
		},
		{
			ID:     ItemStartupApps,
			Title:  "Windows 开机启动设置与启动文件夹",
			Detail: "确认仅 VoiceMeeter Banana 已启用且带 -h 隐藏启动，无本工具残留自启项。",
		},
		{
			ID:     ItemOutputDirs,
			Title:  "配置目录与浏览器 Profile 目录",
			Detail: "核对生成的立体音 XML 配置与各浏览器 User Data\\Profile-Stereo01 或独立输出目录。",
		},
	}
}

// LaunchContext supplies dynamic paths needed by review items 1 and 6.
type LaunchContext struct {
	BananaExe      string
	VMDocumentsDir string
	ProfileDir     string
	StartupDir     string
}

// BuildLaunchSpec returns the native Windows command spec for itemID without executing side effects.
func BuildLaunchSpec(itemID ReviewItemID, ctx LaunchContext) (LaunchSpec, error) {
	switch itemID {
	case ItemVMWindow:
		if ctx.BananaExe == "" {
			return LaunchSpec{}, errors.New("未检测到 VoiceMeeter Banana 主程序")
		}
		// Never pass -h here so the window comes forward for visual inspection.
		return LaunchSpec{Kind: "exec", Target: ctx.BananaExe}, nil
	case ItemSoundPlayback:
		return LaunchSpec{Kind: "exec", Target: "control.exe", Args: []string{"mmsys.cpl,,0"}}, nil
	case ItemSoundRecording:
		return LaunchSpec{Kind: "exec", Target: "control.exe", Args: []string{"mmsys.cpl,,1"}}, nil
	case ItemAppsVolume:
		return LaunchSpec{Kind: "shell", Target: "ms-settings:apps-volume"}, nil
	case ItemStartupApps:
		extra := []LaunchSpec{{Kind: "shell", Target: "ms-settings:startupapps"}}
		if ctx.StartupDir != "" {
			extra = append(extra, LaunchSpec{Kind: "exec", Target: "explorer.exe", Args: []string{ctx.StartupDir}})
		} else {
			extra = append(extra, LaunchSpec{Kind: "exec", Target: "explorer.exe", Args: []string{"shell:startup"}})
		}
		return LaunchSpec{Kind: "multi", Extra: extra}, nil
	case ItemOutputDirs:
		var extra []LaunchSpec
		if ctx.VMDocumentsDir != "" {
			extra = append(extra, LaunchSpec{Kind: "exec", Target: "explorer.exe", Args: []string{ctx.VMDocumentsDir}})
		}
		if ctx.ProfileDir != "" && ctx.ProfileDir != ctx.VMDocumentsDir {
			extra = append(extra, LaunchSpec{Kind: "exec", Target: "explorer.exe", Args: []string{ctx.ProfileDir}})
		}
		if len(extra) == 0 {
			return LaunchSpec{}, errors.New("尚未产生可打开的配置或 Profile 输出目录")
		}
		return LaunchSpec{Kind: "multi", Extra: extra}, nil
	default:
		return LaunchSpec{}, fmt.Errorf("未知复查项: %s", itemID)
	}
}

// resolveSystemExe resolves standard Windows binaries (explorer.exe, control.exe, etc.)
// directly from Windows/System32 directories so launching works even when %PATH% is incomplete.
func resolveSystemExe(target string) string {
	if target == "" || filepath.IsAbs(target) {
		return target
	}
	winDir, err := windows.GetSystemWindowsDirectory()
	if err != nil || winDir == "" {
		winDir = os.Getenv("SystemRoot")
	}
	if winDir == "" {
		winDir = os.Getenv("WINDIR")
	}
	if winDir == "" {
		winDir = `C:\Windows`
	}
	sysDir, err := windows.GetSystemDirectory()
	if err != nil || sysDir == "" {
		sysDir = filepath.Join(winDir, "System32")
	}

	var candidates []string
	if strings.EqualFold(target, "explorer.exe") {
		candidates = []string{filepath.Join(winDir, "explorer.exe"), filepath.Join(sysDir, "explorer.exe")}
	} else {
		candidates = []string{filepath.Join(sysDir, target), filepath.Join(winDir, target)}
	}
	for _, p := range candidates {
		if info, statErr := os.Stat(p); statErr == nil && !info.IsDir() {
			return p
		}
	}
	return target
}

// ExecuteLaunchSpec invokes the target window/URI/folder cleanly without blocking.
func ExecuteLaunchSpec(spec LaunchSpec) error {
	switch spec.Kind {
	case "exec":
		return exec.Command(resolveSystemExe(spec.Target), spec.Args...).Start()
	case "shell":
		return shellOpenURI(spec.Target)
	case "multi":
		for _, sub := range spec.Extra {
			if err := ExecuteLaunchSpec(sub); err != nil {
				return err
			}
		}
		return nil
	default:
		return fmt.Errorf("未知启动类型: %s", spec.Kind)
	}
}

var (
	shell32Review     = windows.NewLazySystemDLL("shell32.dll")
	procShellExecuteW = shell32Review.NewProc("ShellExecuteW")
)

func shellOpenURI(uri string) error {
	verb, _ := syscall.UTF16PtrFromString("open")
	target, err := syscall.UTF16PtrFromString(uri)
	if err != nil {
		return err
	}
	ret, _, callErr := procShellExecuteW.Call(
		0,
		uintptr(unsafe.Pointer(verb)),
		uintptr(unsafe.Pointer(target)),
		0,
		0,
		1, // SW_SHOWNORMAL
	)
	if ret <= 32 {
		return fmt.Errorf("ShellExecuteW(%s) failed (%d): %v", uri, ret, callErr)
	}
	return nil
}

// OpenReviewItem builds and executes the launch spec for itemID.
func OpenReviewItem(itemID ReviewItemID, ctx LaunchContext) error {
	spec, err := BuildLaunchSpec(itemID, ctx)
	if err != nil {
		return err
	}
	return ExecuteLaunchSpec(spec)
}

// OpenFolder opens a local directory in Windows Explorer without blocking.
func OpenFolder(dir string) error {
	trimmed := strings.TrimSpace(dir)
	if trimmed == "" {
		return errors.New("目标目录路径为空")
	}
	if strings.HasPrefix(trimmed, "/") || strings.HasPrefix(trimmed, "-") {
		return fmt.Errorf("非法的目标目录路径: %s", dir)
	}
	clean := filepath.Clean(trimmed)
	if strings.HasPrefix(clean, "/") || strings.HasPrefix(clean, "-") {
		return fmt.Errorf("非法的目标目录路径: %s", dir)
	}
	info, err := os.Stat(clean)
	if err != nil {
		return fmt.Errorf("打开目录失败: %w", err)
	}
	if !info.IsDir() {
		return fmt.Errorf("目标路径不是目录: %s", clean)
	}
	return exec.Command(resolveSystemExe("explorer.exe"), clean).Start()
}

// OpenStartupFolder opens the current user's shell:startup folder in Windows Explorer.
func OpenStartupFolder() error {
	return exec.Command(resolveSystemExe("explorer.exe"), "shell:startup").Start()
}
