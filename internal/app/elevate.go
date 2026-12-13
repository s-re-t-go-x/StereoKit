package app

import (
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"strings"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"

	"stereo-kit/internal/audio"
	"stereo-kit/internal/driver"
)

// ElevatedAudioFlag is the CLI flag passed to the SEC-11 elevated audio batch handler.
const ElevatedAudioFlag = "--elevated-audio-batch"

// ElevatedDriverFlag is the CLI flag passed to the SEC-11 elevated driver installer.
const ElevatedDriverFlag = "--elevated-driver-install"

// Distinct SEC-11 elevated child exit codes used to report root cause without temp files.
const (
	ElevatedExitInvalidArgs      uint32 = 2
	ElevatedExitPotatoBlocked    uint32 = 3
	ElevatedExitWhitelistBlocked uint32 = 4
	ElevatedExitAudioFailed      uint32 = 5
	ElevatedExitDriverFailed     uint32 = 6
)

// DescribeElevatedExitCode maps an elevated child exit code to a user-readable diagnostic message.
func DescribeElevatedExitCode(code uint32) string {
	switch code {
	case ElevatedExitInvalidArgs:
		return "管理员子进程参数无效或解析失败 (exitCode=2)"
	case ElevatedExitPotatoBlocked:
		return "管理员子进程独立复核拦截：检测到 VoiceMeeter Potato 正在运行，已拒绝隐藏虚拟端点 (exitCode=3)"
	case ElevatedExitWhitelistBlocked:
		return "管理员子进程白名单校验拦截：目标音频端点不在允许范围内 (exitCode=4)"
	case ElevatedExitAudioFailed:
		return "管理员子进程执行 Core Audio 策略接口失败 (exitCode=5)"
	case ElevatedExitDriverFailed:
		return "管理员子进程校验或执行驱动安装失败 (exitCode=6)"
	default:
		return fmt.Sprintf("管理员子进程执行失败 (exitCode=%d)", code)
	}
}

// EncodeAudioPolicyBatch encodes a batch exclusively for CLI argument transfer (never disk files).
func EncodeAudioPolicyBatch(b audio.AudioPolicyBatch) (string, error) {
	raw, err := json.Marshal(b)
	if err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(raw), nil
}

// DecodeAudioPolicyBatch decodes a CLI-supplied audio batch payload.
func DecodeAudioPolicyBatch(encoded string) (audio.AudioPolicyBatch, error) {
	var b audio.AudioPolicyBatch
	if len(encoded) > 64*1024 {
		return b, errors.New("audio batch payload exceeds 64 KiB limit")
	}
	raw, err := base64.RawURLEncoding.DecodeString(encoded)
	if err != nil {
		return b, err
	}
	if err := json.Unmarshal(raw, &b); err != nil {
		return b, err
	}
	return b, nil
}

// RunElevatedAudioBatchSelf launches the current EXE via ShellExecuteExW("runas")
// passing the batch strictly via CLI arguments (SEC-11).
func RunElevatedAudioBatchSelf(batch audio.AudioPolicyBatch) error {
	payload, err := EncodeAudioPolicyBatch(batch)
	if err != nil {
		return err
	}
	exePath, err := os.Executable()
	if err != nil {
		return err
	}
	args := ElevatedAudioFlag + " " + payload
	return runElevatedSelf(exePath, args)
}

// RunElevatedDriverInstallSelf launches the current EXE via ShellExecuteExW("runas")
// passing driverID, verified source file path, and expected SHA-256 via CLI arguments (SEC-11 / SEC-04).
func RunElevatedDriverInstallSelf(driverID driver.DriverID, sourcePath, expectedSHA string) error {
	if strings.TrimSpace(string(driverID)) == "" || strings.TrimSpace(sourcePath) == "" || strings.TrimSpace(expectedSHA) == "" {
		return errors.New("elevated driver install requires non-empty driverID, sourcePath, and expectedSHA")
	}
	exePath, err := os.Executable()
	if err != nil {
		return err
	}
	args := strings.Join([]string{
		ElevatedDriverFlag,
		windows.EscapeArg(string(driverID)),
		windows.EscapeArg(sourcePath),
		windows.EscapeArg(expectedSHA),
	}, " ")
	return runElevatedSelf(exePath, args)
}

var (
	shell32App          = windows.NewLazySystemDLL("shell32.dll")
	procShellExecuteExW = shell32App.NewProc("ShellExecuteExW")
)

const (
	seeMaskNoCloseProcess uint32 = 0x00000040
	swHide                int32  = 0
)

type shellExecuteInfoW struct {
	CbSize       uint32
	FMask        uint32
	Hwnd         uintptr
	LpVerb       *uint16
	LpFile       *uint16
	LpParameters *uint16
	LpDirectory  *uint16
	NShow        int32
	HInstApp     uintptr
	LpIDList     uintptr
	LpClass      *uint16
	HkeyClass    uintptr
	DwHotKey     uint32
	HIcon        uintptr
	HProcess     windows.Handle
}

func runElevatedSelf(exePath, args string) error {
	verb, _ := syscall.UTF16PtrFromString("runas")
	file, err := syscall.UTF16PtrFromString(exePath)
	if err != nil {
		return err
	}
	params, err := syscall.UTF16PtrFromString(args)
	if err != nil {
		return err
	}
	sei := shellExecuteInfoW{
		CbSize:       uint32(unsafe.Sizeof(shellExecuteInfoW{})),
		FMask:        seeMaskNoCloseProcess,
		LpVerb:       verb,
		LpFile:       file,
		LpParameters: params,
		NShow:        swHide,
	}
	r1, _, e1 := procShellExecuteExW.Call(uintptr(unsafe.Pointer(&sei)))
	if r1 == 0 {
		if errors.Is(e1, syscall.Errno(1223)) { // ERROR_CANCELLED
			return errors.New("用户取消了管理员 UAC 授权")
		}
		return fmt.Errorf("ShellExecuteExW(runas) 失败: %w", e1)
	}
	if sei.HProcess == 0 {
		return errors.New("提权子进程未返回进程句柄")
	}
	defer windows.CloseHandle(sei.HProcess)

	if _, err := windows.WaitForSingleObject(sei.HProcess, windows.INFINITE); err != nil {
		return err
	}
	var exitCode uint32
	if err := windows.GetExitCodeProcess(sei.HProcess, &exitCode); err != nil {
		return err
	}
	if exitCode != 0 {
		return errors.New(DescribeElevatedExitCode(exitCode))
	}
	return nil
}
