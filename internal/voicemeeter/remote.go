package voicemeeter

import (
	"errors"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"time"
	"unsafe"
)

// RemoteClient abstracts VoicemeeterRemote64.dll operations for testability.
type RemoteClient interface {
	Login() error
	Logout()
	IsParametersDirty() (bool, error)
	SetFloat(param string, val float32) error
	SetStringW(param, val string) error
	GetFloat(param string) (float32, error)
	ShowWindow() error
	Shutdown() error
	Restart() error
	LoadAndVerify(xmlPath string, expected map[string]float32, timeout time.Duration) error
}

// Remote64 implements RemoteClient using strictly 64-bit VoicemeeterRemote64.dll.
type Remote64 struct {
	mu       sync.Mutex
	dll      *syscall.LazyDLL
	dllPath  string
	loggedIn bool

	fnLogin      *syscall.LazyProc
	fnLogout     *syscall.LazyProc
	fnDirty      *syscall.LazyProc
	fnSetFloat   *syscall.LazyProc
	fnSetStringW *syscall.LazyProc
	fnSetParamsW *syscall.LazyProc
	fnGetFloat   *syscall.LazyProc
}

// FindRemote64DLL locates VoicemeeterRemote64.dll alongside Banana or in standard VB-Audio dirs.
func FindRemote64DLL(bananaExe string) string {
	var dirs []string
	if bananaExe != "" {
		dirs = append(dirs, filepath.Dir(bananaExe))
	}
	for _, env := range []string{"ProgramFiles(x86)", "ProgramFiles"} {
		if root := os.Getenv(env); root != "" {
			dirs = append(dirs, filepath.Join(root, "VB", "Voicemeeter"))
		}
	}
	for _, d := range dirs {
		p := filepath.Join(d, "VoicemeeterRemote64.dll")
		if info, err := os.Stat(p); err == nil && !info.IsDir() {
			return p
		}
	}
	return ""
}

// NewRemote64 creates a Remote64 wrapper (does not load DLL until Login).
func NewRemote64(bananaExe string) *Remote64 {
	return &Remote64{dllPath: FindRemote64DLL(bananaExe)}
}

func (r *Remote64) ensureLoaded(bananaExe string) error {
	if r.dll != nil {
		return nil
	}
	if r.dllPath == "" {
		r.dllPath = FindRemote64DLL(bananaExe)
	}
	if r.dllPath == "" {
		return errors.New("未找到 VoicemeeterRemote64.dll（请确认已安装 VoiceMeeter Banana）")
	}
	if !filepath.IsAbs(r.dllPath) {
		return fmt.Errorf("VoicemeeterRemote64.dll 路径必须为绝对路径: %s", r.dllPath)
	}
	dll := syscall.NewLazyDLL(r.dllPath)
	if err := dll.Load(); err != nil {
		return fmt.Errorf("加载 VoicemeeterRemote64.dll 失败: %w", err)
	}
	r.dll = dll
	r.fnLogin = dll.NewProc("VBVMR_Login")
	r.fnLogout = dll.NewProc("VBVMR_Logout")
	r.fnDirty = dll.NewProc("VBVMR_IsParametersDirty")
	r.fnSetFloat = dll.NewProc("VBVMR_SetParameterFloat")
	r.fnSetStringW = dll.NewProc("VBVMR_SetParameterStringW")
	r.fnSetParamsW = dll.NewProc("VBVMR_SetParametersW")
	r.fnGetFloat = dll.NewProc("VBVMR_GetParameterFloat")
	return nil
}

// Login performs single-session VBVMR_Login (reuses an active login).
func (r *Remote64) Login() error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.loggedIn {
		return nil
	}
	if err := r.ensureLoaded(""); err != nil {
		return err
	}
	ret, _, err := r.fnLogin.Call()
	code := int32(ret)
	// VBVMR_Login returns 0 (OK) or 1 (OK, Voicemeeter not running yet).
	if code != 0 && code != 1 {
		return fmt.Errorf("VBVMR_Login failed (%d): %v", code, err)
	}
	r.loggedIn = true
	return nil
}

// Logout signs out of VoicemeeterRemote64.dll if logged in.
func (r *Remote64) Logout() {
	r.mu.Lock()
	defer r.mu.Unlock()
	if !r.loggedIn || r.fnLogout == nil {
		return
	}
	_, _, _ = r.fnLogout.Call()
	r.loggedIn = false
}

func (r *Remote64) IsParametersDirty() (bool, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if !r.loggedIn {
		return false, errors.New("Remote64 not logged in")
	}
	ret, _, _ := r.fnDirty.Call()
	return int32(ret) == 1, nil
}

func (r *Remote64) SetFloat(param string, val float32) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if !r.loggedIn {
		return errors.New("Remote64 not logged in")
	}
	namePtr, err := syscall.BytePtrFromString(param)
	if err != nil {
		return err
	}
	bits := math.Float32bits(val)
	ret, _, _ := r.fnSetFloat.Call(uintptr(unsafe.Pointer(namePtr)), uintptr(bits))
	if int32(ret) != 0 {
		return fmt.Errorf("VBVMR_SetParameterFloat(%s) = %d", param, int32(ret))
	}
	return nil
}

func (r *Remote64) SetStringW(param, val string) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if !r.loggedIn {
		return errors.New("Remote64 not logged in")
	}
	namePtr, err := syscall.BytePtrFromString(param)
	if err != nil {
		return err
	}
	valPtr, err := syscall.UTF16PtrFromString(val)
	if err != nil {
		return err
	}
	ret, _, _ := r.fnSetStringW.Call(uintptr(unsafe.Pointer(namePtr)), uintptr(unsafe.Pointer(valPtr)))
	if int32(ret) == 0 {
		return nil
	}
	if param == "Command.Load" && !strings.ContainsAny(val, "\"\r\n\x00") && r.fnSetParamsW != nil && r.fnSetParamsW.Find() == nil {
		scriptPtr, serr := syscall.UTF16PtrFromString(fmt.Sprintf("Command.Load=\"%s\";", val))
		if serr == nil {
			sret, _, _ := r.fnSetParamsW.Call(uintptr(unsafe.Pointer(scriptPtr)))
			if int32(sret) == 0 {
				return nil
			}
		}
	}
	return fmt.Errorf("VBVMR_SetParameterStringW(%s) = %d", param, int32(ret))
}

func (r *Remote64) GetFloat(param string) (float32, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if !r.loggedIn {
		return 0, errors.New("Remote64 not logged in")
	}
	namePtr, err := syscall.BytePtrFromString(param)
	if err != nil {
		return 0, err
	}
	var out float32
	ret, _, _ := r.fnGetFloat.Call(uintptr(unsafe.Pointer(namePtr)), uintptr(unsafe.Pointer(&out)))
	if int32(ret) != 0 {
		return 0, fmt.Errorf("VBVMR_GetParameterFloat(%s) = %d", param, int32(ret))
	}
	return out, nil
}

func (r *Remote64) ShowWindow() error {
	if err := r.Login(); err != nil {
		return err
	}
	return r.SetFloat("Command.Show", 1.0)
}

func (r *Remote64) Shutdown() error {
	if err := r.Login(); err != nil {
		return err
	}
	return r.SetFloat("Command.Shutdown", 1.0)
}

func (r *Remote64) Restart() error {
	if err := r.Login(); err != nil {
		return err
	}
	return r.SetFloat("Command.Restart", 1.0)
}

// LoadAndVerify sends Command.Load=<xmlPath> and polls up to timeout (default 12s)
// until all expected Strip/Bus float parameters read back within tolerance <= 0.02.
func (r *Remote64) LoadAndVerify(xmlPath string, expected map[string]float32, timeout time.Duration) error {
	return LoadAndVerifyWithClient(r, xmlPath, expected, timeout, 2500*time.Millisecond)
}

// LoadAndVerifyWithClient implements the Command.Load retry/readback verification loop on any RemoteClient.
func LoadAndVerifyWithClient(c RemoteClient, xmlPath string, expected map[string]float32, timeout, interval time.Duration) error {
	if c == nil {
		return errors.New("RemoteClient is nil")
	}
	if timeout <= 0 {
		timeout = 12 * time.Second
	}
	if interval <= 0 {
		interval = 2500 * time.Millisecond
	}
	if err := c.Login(); err != nil {
		return err
	}

	pollStep := min(200*time.Millisecond, interval)
	if interval >= 40*time.Millisecond {
		pollStep = min(200*time.Millisecond, interval/4)
	}
	if pollStep <= 0 {
		pollStep = 10 * time.Millisecond
	}
	initialSettle := min(150*time.Millisecond, pollStep)

	checkMatch := func() (bool, string) {
		_, _ = c.IsParametersDirty()
		for key, want := range expected {
			got, err := c.GetFloat(key)
			if err != nil {
				return false, err.Error()
			}
			if math.Abs(float64(got-want)) > 0.02 {
				return false, fmt.Sprintf("%s: got %.3f, want %.3f", key, got, want)
			}
		}
		return true, ""
	}

	deadline := time.Now().Add(timeout)
	var lastMismatch string
	for attempt := 0; ; attempt++ {
		attemptDeadline := time.Now().Add(interval)
		if attemptDeadline.After(deadline) {
			attemptDeadline = deadline
		}

		if err := c.SetStringW("Command.Load", xmlPath); err != nil {
			lastMismatch = err.Error()
		} else {
			time.Sleep(initialSettle)
			for {
				var matched bool
				matched, lastMismatch = checkMatch()
				if matched {
					return nil
				}
				now := time.Now()
				if !now.Before(attemptDeadline) {
					break
				}
				sleepDur := min(pollStep, attemptDeadline.Sub(now))
				if sleepDur > 0 {
					time.Sleep(sleepDur)
				}
			}
		}

		if !time.Now().Before(deadline) {
			return fmt.Errorf("VoiceMeeter 配置载入读回核验超时 (%s): %s", xmlPath, lastMismatch)
		}
		if rem := time.Until(attemptDeadline); rem > 0 && rem <= interval {
			time.Sleep(min(pollStep, rem))
		}
	}
}
