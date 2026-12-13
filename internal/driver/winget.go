package driver

import (
	"context"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"

	"golang.org/x/sys/windows"

	"stereo-kit/internal/filesafety"
)

// WinGetExitNoUpgradeNeeded represents Windows App Installer exit code 0x8A15002B.
const WinGetExitNoUpgradeNeeded uint32 = 0x8A15002B

// WinGetExitNoInstalledPackage represents Windows App Installer exit code 0x8A150014
// (returned by `winget upgrade` when Banana was installed manually outside WinGet).
const WinGetExitNoInstalledPackage uint32 = 0x8A150014

// WinGetMode selects strict install vs explicitly-confirmed upgrade (SEC-07).
type WinGetMode uint8

const (
	WinGetInstallOnly WinGetMode = iota
	WinGetConfirmedUpgrade
)

// BuildWinGetArgs returns exact SEC-07 WinGet CLI args (never --force).
func BuildWinGetArgs(mode WinGetMode) []string {
	base := []string{
		"",
		"--id", Catalog[DriverBanana].WinGetPackageID,
		"--source", "winget",
		"-e",
		"--silent",
		"--accept-package-agreements",
		"--accept-source-agreements",
	}
	if mode == WinGetConfirmedUpgrade {
		base[0] = "upgrade"
		return append(base, "--include-unknown")
	}
	base[0] = "install"
	return append(base, "--no-upgrade")
}

// WinGetOutcome interprets exit code + post-run disk presence check (SEC-07).
type WinGetOutcome struct {
	Success         bool
	AlreadyLatest   bool
	RebootOrRelogin bool
	BananaExeFound  bool
	RawExitCode     uint32
	Message         string
}

// EvaluateWinGetResult interprets a WinGet run combined with a Banana executable presence re-check.
func EvaluateWinGetResult(exitCode uint32, runErr error, bananaExistsAfter bool) (WinGetOutcome, error) {
	out := WinGetOutcome{
		RawExitCode:    exitCode,
		BananaExeFound: bananaExistsAfter,
	}
	if exitCode == WinGetExitNoUpgradeNeeded {
		out.AlreadyLatest = true
		out.Success = bananaExistsAfter
		if !bananaExistsAfter {
			return out, fmt.Errorf("WinGet 返回 0x%08X 但未在磁盘检测到 VoiceMeeter Banana 主程序", exitCode)
		}
		out.Message = "VoiceMeeter Banana 已为最新版本"
		return out, nil
	}
	if exitCode == WinGetExitNoInstalledPackage {
		if bananaExistsAfter {
			return out, fmt.Errorf("本机 VoiceMeeter Banana 为官网安装包手动安装，未纳入 WinGet 托管，无法通过 WinGet 直接升级 (code=0x%08X)；请下载官网最新安装包后点击「选择本地安装包...」更新", exitCode)
		}
		return out, fmt.Errorf("WinGet 未找到匹配的 VoiceMeeter Banana 软件包 (code=0x%08X)，请改用官网「选择本地安装包...」", exitCode)
	}
	if exitCode != 0 || runErr != nil {
		return out, fmt.Errorf("WinGet 执行失败 (code=0x%08X): %v", exitCode, runErr)
	}
	if !bananaExistsAfter {
		return out, errors.New("WinGet 退出码为 0 但未检测到 Banana 主程序，请改用本地官方安装包")
	}
	out.Success = true
	out.RebootOrRelogin = true
	out.Message = "VoiceMeeter Banana 已安装/更新完成（如未出现虚拟声卡请重启电脑）"
	return out, nil
}

func resolveWinGetExe() (string, error) {
	localAppData, err := windows.KnownFolderPath(windows.FOLDERID_LocalAppData, 0)
	if err != nil || localAppData == "" {
		localAppData = os.Getenv("LOCALAPPDATA")
	}
	if localAppData != "" {
		knownPath := filepath.Join(localAppData, "Microsoft", "WindowsApps", "winget.exe")
		if info, err := os.Stat(knownPath); err == nil && !info.IsDir() {
			return knownPath, nil
		}
	}
	if p, err := exec.LookPath("winget.exe"); err == nil && p != "" {
		return p, nil
	}
	return "", errors.New("未找到 winget.exe，请点击「选择本地安装包...」使用官网安装程序")
}

// RunWinGetBanana invokes winget.exe and verifies Banana binary presence afterward (SEC-07).
func RunWinGetBanana(ctx context.Context, mode WinGetMode, checkBananaExists func() bool) (WinGetOutcome, error) {
	if mode == WinGetInstallOnly && checkBananaExists != nil && checkBananaExists() {
		return WinGetOutcome{
			Success:        true,
			AlreadyLatest:  true,
			BananaExeFound: true,
			Message:        "检测到本机已安装 VoiceMeeter Banana（未自动覆盖升级）",
		}, nil
	}

	wingetPath, err := resolveWinGetExe()
	if err != nil {
		return WinGetOutcome{}, err
	}
	args := BuildWinGetArgs(mode)
	if ctx == nil {
		ctx = context.Background()
	}
	cmd := exec.CommandContext(ctx, wingetPath, args...)
	output, runErr := cmd.CombinedOutput()

	var exitCode uint32
	if cmd.ProcessState != nil {
		exitCode = uint32(cmd.ProcessState.ExitCode())
	}
	exists := checkBananaExists != nil && checkBananaExists()
	res, evalErr := EvaluateWinGetResult(exitCode, runErr, exists)
	if evalErr != nil && len(output) > 0 && exitCode != WinGetExitNoInstalledPackage {
		snippet := strings.TrimSpace(string(output))
		if len(snippet) > 300 {
			snippet = snippet[len(snippet)-300:]
		}
		return res, fmt.Errorf("%w (%s)", evalErr, snippet)
	}
	return res, evalErr
}

// WinGetManifest holds the parsed metadata from `winget show` for VoiceMeeter Banana.
type WinGetManifest struct {
	Version         string
	InstallerURL    string
	InstallerSHA256 string
}

// ParseWinGetShowOutput parses English or Chinese `winget show` output and enforces SEC-04 host pinning.
func ParseWinGetShowOutput(output string) (WinGetManifest, error) {
	var m WinGetManifest
	for _, rawLine := range strings.Split(output, "\n") {
		line := strings.TrimSpace(strings.TrimSuffix(rawLine, "\r"))
		k, v, ok := strings.Cut(line, ":")
		if !ok {
			continue
		}
		key := strings.ToLower(strings.TrimSpace(k))
		val := strings.TrimSpace(v)
		if val == "" {
			continue
		}
		switch key {
		case "version", "版本":
			if m.Version == "" {
				m.Version = val
			}
		case "installer url", "安装程序 url":
			if m.InstallerURL == "" {
				m.InstallerURL = val
			}
		case "installer sha256", "安装程序 sha256":
			if m.InstallerSHA256 == "" {
				m.InstallerSHA256 = strings.ToLower(val)
			}
		}
	}
	if m.Version == "" {
		return WinGetManifest{}, errors.New("WinGet 清单缺少版本号")
	}
	u, err := ValidateDownloadURL(m.InstallerURL)
	if err != nil {
		return WinGetManifest{}, fmt.Errorf("WinGet 清单下载地址未通过校验: %w", err)
	}
	if !strings.EqualFold(u.Hostname(), "download.vb-audio.com") {
		return WinGetManifest{}, fmt.Errorf("WinGet 清单下载地址主机不受信任: %s", u.Hostname())
	}
	if len(m.InstallerSHA256) != 64 {
		return WinGetManifest{}, fmt.Errorf("WinGet 清单 SHA-256 长度无效: %d", len(m.InstallerSHA256))
	}
	if _, err := hex.DecodeString(m.InstallerSHA256); err != nil {
		return WinGetManifest{}, fmt.Errorf("WinGet 清单 SHA-256 格式无效: %w", err)
	}
	return m, nil
}

// QueryWinGetBananaManifest queries official WinGet metadata for VB-Audio.Voicemeeter.Banana.
func QueryWinGetBananaManifest(ctx context.Context) (WinGetManifest, error) {
	wingetPath, err := resolveWinGetExe()
	if err != nil {
		return WinGetManifest{}, err
	}
	if ctx == nil {
		ctx = context.Background()
	}
	cmd := exec.CommandContext(
		ctx,
		wingetPath,
		"show",
		"--id", Catalog[DriverBanana].WinGetPackageID,
		"--source", "winget",
		"-e",
		"--accept-source-agreements",
	)
	out, err := cmd.CombinedOutput()
	if err != nil {
		return WinGetManifest{}, fmt.Errorf("查询 WinGet 清单失败: %w", err)
	}
	return ParseWinGetShowOutput(string(out))
}

// ReadPEFileVersion reads the numeric FileVersion (a.b.c.d) from a Windows PE binary via version.dll.
func ReadPEFileVersion(exePath string) (string, error) {
	return filesafety.ReadPEFileVersion(exePath)
}

// CompareDottedVersion compares two dotted/comma-separated numeric versions (e.g. "2.1.2.2").
func CompareDottedVersion(a, b string) int {
	pa := parseVersionParts(a)
	pb := parseVersionParts(b)
	n := max(len(pa), len(pb))
	for i := 0; i < n; i++ {
		var va, vb int
		if i < len(pa) {
			va = pa[i]
		}
		if i < len(pb) {
			vb = pb[i]
		}
		if va < vb {
			return -1
		}
		if va > vb {
			return 1
		}
	}
	return 0
}

func parseVersionParts(s string) []int {
	fields := strings.FieldsFunc(s, func(r rune) bool {
		return r == '.' || r == ','
	})
	out := make([]int, 0, len(fields))
	for _, f := range fields {
		v, err := strconv.Atoi(strings.TrimSpace(f))
		if err != nil || v < 0 {
			v = 0
		}
		out = append(out, v)
	}
	return out
}
