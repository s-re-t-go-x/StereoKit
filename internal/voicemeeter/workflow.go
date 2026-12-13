package voicemeeter

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"os/exec"
	"path/filepath"
	"time"

	"golang.org/x/sys/windows/registry"
)

const vmRegistrySubkey = `VB-Audio\VoiceMeeter`

// RegistryWriter abstracts Banana startup/menu registry updates for SEC-06 unit testing.
type RegistryWriter interface {
	SetBananaStartupAndDefaults(xmlAbsPath string) error
}

// Win32RegistryWriter writes strictly Banana-only keys under HKCU\VB-Audio\VoiceMeeter (SEC-06).
type Win32RegistryWriter struct{}

// ReadBananaStartupFile reads HKCU\VB-Audio\VoiceMeeter to check whether Banana
// has an enabled Load-Settings-on-Startup XML file configured.
func ReadBananaStartupFile() string {
	k, err := registry.OpenKey(registry.CURRENT_USER, vmRegistrySubkey, registry.QUERY_VALUE)
	if err != nil {
		return ""
	}
	defer k.Close()

	use, _, err := k.GetIntegerValue("VMB_UseStartupFile")
	if err != nil || use != 1 {
		return ""
	}
	filePath, _, err := k.GetStringValue("VMB_StartupFile")
	if err != nil {
		return ""
	}
	return filePath
}

// SetBananaStartupAndDefaults sets VMB_StartupFile, VMB_UseStartupFile=1, and the 6 Banana menu defaults.
// It NEVER touches install/nbLaunch/done trial/license keys or any Potato keys.
func (Win32RegistryWriter) SetBananaStartupAndDefaults(xmlAbsPath string) error {
	if xmlAbsPath == "" {
		return errors.New("VMB_StartupFile path is empty")
	}
	k, _, err := registry.CreateKey(registry.CURRENT_USER, vmRegistrySubkey, registry.SET_VALUE)
	if err != nil {
		return fmt.Errorf("open HKCU\\%s: %w", vmRegistrySubkey, err)
	}
	defer k.Close()

	if err := k.SetStringValue("VMB_StartupFile", xmlAbsPath); err != nil {
		return err
	}
	if err := k.SetDWordValue("VMB_UseStartupFile", 1); err != nil {
		return err
	}

	dwordDefaults := map[string]uint32{
		"AutoRestart":      1,
		"AutoRestartAll":   1,
		"SysTray":          1,
		"DelayedStartS":    5,
		"SysTrayShowOnRun": 0,
		"HideMode":         1,
	}
	for name, val := range dwordDefaults {
		if err := k.SetDWordValue(name, val); err != nil {
			return err
		}
	}
	return nil
}

// WorkflowDeps wires RemoteClient, RegistryWriter, and process launchers for ApplyStereoConfig and ApplyExternalXML.
type WorkflowDeps struct {
	Remote       RemoteClient
	Registry     RegistryWriter
	LaunchBanana func(exePath string, hidden bool) error
	StopBanana   func() error
	WaitRunning  func(timeout time.Duration) bool
}

// DefaultLaunchBanana starts Banana executable without blocking.
func DefaultLaunchBanana(exePath string, hidden bool) error {
	if exePath == "" {
		return errors.New("未找到 VoiceMeeter Banana 可执行文件")
	}
	var args []string
	if hidden {
		args = append(args, "-h")
	}
	cmd := exec.Command(exePath, args...)
	cmd.Dir = filepath.Dir(exePath)
	return cmd.Start()
}

// ApplyStereoConfig generates a timestamped Banana XML in vmDocsDir, Syncs it to disk,
// mounts VMB_StartupFile + 6 menu defaults, launches Banana if needed, and runs Command.Load verify.
func ApplyStereoConfig(
	deps WorkflowDeps,
	ed EditionState,
	vmDocsDir string,
	spec StereoConfigSpec,
) (string, error) {
	if !ed.BananaInstalled {
		return "", errors.New("VoiceMeeter Banana 尚未安装")
	}
	writtenPath, _, err := WriteStereoXML(vmDocsDir, spec)
	if err != nil {
		return "", err
	}
	if deps.Registry != nil {
		if err := deps.Registry.SetBananaStartupAndDefaults(writtenPath); err != nil {
			return writtenPath, err
		}
	}
	if err := ensureBananaRunningForLoad(deps, ed); err != nil {
		return writtenPath, err
	}
	if err := loadAndVerifyWithRestartFallback(deps, ed, writtenPath, ExpectedRemoteParams(spec)); err != nil {
		return writtenPath, err
	}
	return writtenPath, nil
}

// ApplyExternalXML validates SEC-01/03 (including SHA-256 binding when VBAN is enabled),
// mounts VMB_StartupFile, and loads + verifies parameters into Banana.
func ApplyExternalXML(
	deps WorkflowDeps,
	ed EditionState,
	xmlPath string,
	confirmedVBANSHA256 string,
) (XMLPreview, error) {
	if !ed.BananaInstalled {
		return XMLPreview{}, errors.New("VoiceMeeter Banana 尚未安装")
	}
	absPath, err := filepath.Abs(xmlPath)
	if err != nil {
		return XMLPreview{}, err
	}
	prev, err := LoadAndParseXML(absPath)
	if err != nil {
		return XMLPreview{}, err
	}
	if len(prev.VBANRisks) > 0 && prev.SHA256 != confirmedVBANSHA256 {
		return prev, fmt.Errorf("VBAN 配置尚未确认或文件哈希在确认后发生变更 (actual=%s)", prev.SHA256)
	}

	// SEC-03: verify SHA-256 hasn't changed immediately before touching Banana/registry.
	raw, err := readXMLBounded(absPath)
	if err != nil {
		return prev, err
	}
	sum := sha256.Sum256(raw)
	if hex.EncodeToString(sum[:]) != prev.SHA256 {
		return prev, errors.New("XML 文件内容在应用前发生变化，已安全中止 (SEC-03)")
	}

	if deps.Registry != nil {
		if err := deps.Registry.SetBananaStartupAndDefaults(absPath); err != nil {
			return prev, err
		}
	}
	if err := ensureBananaRunningForLoad(deps, ed); err != nil {
		return prev, err
	}
	if err := loadAndVerifyWithRestartFallback(deps, ed, absPath, prev.MixerParams); err != nil {
		return prev, err
	}
	return prev, nil
}

// StopBananaGraceful sends Command.Shutdown=1.0 and only force-terminates Banana (never Potato)
// when allowForce is true and graceful shutdown timed out (SEC-05).
func StopBananaGraceful(deps WorkflowDeps, ed EditionState, allowForce bool) error {
	if !ed.BananaRunning {
		return nil
	}
	if deps.Remote != nil {
		_ = deps.Remote.Shutdown()
	}
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		procs, err := FindSessionProcessesByNames("voicemeeterpro.exe", "voicemeeterpro_x64.exe")
		if err == nil && len(procs) == 0 {
			return nil
		}
		time.Sleep(250 * time.Millisecond)
	}
	if !allowForce {
		return errors.New("VoiceMeeter Banana 未在 5 秒内退出")
	}
	return TerminateBananaOnly([]string{ed.BananaExe})
}

func loadAndVerifyWithRestartFallback(
	deps WorkflowDeps,
	ed EditionState,
	xmlPath string,
	expected map[string]float32,
) error {
	if deps.Remote == nil {
		return nil
	}
	if !ed.BananaRunning {
		return deps.Remote.LoadAndVerify(xmlPath, expected, 12*time.Second)
	}
	hotErr := deps.Remote.LoadAndVerify(xmlPath, expected, 5*time.Second)
	if hotErr == nil {
		return nil
	}
	if deps.StopBanana == nil || deps.LaunchBanana == nil {
		return hotErr
	}
	// If hot Command.Load fails while Banana is running, gracefully restart Banana
	// and re-apply VMB_StartupFile so Banana loads the new XML cleanly on startup.
	if err := deps.StopBanana(); err != nil {
		return fmt.Errorf("%w (尝试温和重启 Banana 失败: %v)", hotErr, err)
	}
	deps.Remote.Logout()
	if deps.Registry != nil {
		if err := deps.Registry.SetBananaStartupAndDefaults(xmlPath); err != nil {
			return err
		}
	}
	relaunchEd := EditionState{
		BananaInstalled: true,
		BananaExe:       ed.BananaExe,
		BananaRunning:   false,
	}
	if err := ensureBananaRunningForLoad(deps, relaunchEd); err != nil {
		return err
	}
	return deps.Remote.LoadAndVerify(xmlPath, expected, 12*time.Second)
}

func ensureBananaRunningForLoad(deps WorkflowDeps, ed EditionState) error {
	if ed.BananaRunning {
		return nil
	}
	if deps.LaunchBanana == nil {
		return nil
	}
	if err := deps.LaunchBanana(ed.BananaExe, true); err != nil {
		return fmt.Errorf("启动 VoiceMeeter Banana 失败: %w", err)
	}
	if deps.WaitRunning != nil && !deps.WaitRunning(8*time.Second) {
		return errors.New("等待 VoiceMeeter Banana 就绪超时")
	}
	return nil
}
