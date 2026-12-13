package voicemeeter

import (
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"

	"stereo-kit/internal/startup"
)

// ProcessMatch describes a running Windows process in the current user session.
type ProcessMatch struct {
	PID       uint32
	ParentPID uint32
	ExePath   string
}

var (
	kernel32VM                     = windows.NewLazySystemDLL("kernel32.dll")
	procQueryFullProcessImageNameW = kernel32VM.NewProc("QueryFullProcessImageNameW")
	procProcessIdToSessionId       = kernel32VM.NewProc("ProcessIdToSessionId")
)

const processQueryLimitedInfo = 0x1000

// FindSessionProcessesByNames finds running processes in the current Windows session
// whose executable base name matches any of names (zero tasklist.exe calls).
func FindSessionProcessesByNames(names ...string) ([]ProcessMatch, error) {
	want := make(map[string]struct{}, len(names))
	for _, n := range names {
		want[strings.ToLower(filepath.Base(n))] = struct{}{}
	}
	return findSessionProcesses(func(exeName, fullPath string) bool {
		_, ok := want[strings.ToLower(exeName)]
		return ok
	})
}

// FindSessionProcessesByNormalizedExe finds running processes in the current session
// matching a normalized full executable path (SEC-08 / SEC-05).
func FindSessionProcessesByNormalizedExe(normExePath string) ([]ProcessMatch, error) {
	target := startup.NormalizeExePath(normExePath)
	if target == "" {
		return nil, nil
	}
	return findSessionProcesses(func(_ string, fullPath string) bool {
		if fullPath == "" {
			return false
		}
		return startup.NormalizeExePath(fullPath) == target
	})
}

func findSessionProcesses(match func(exeName, fullPath string) bool) ([]ProcessMatch, error) {
	curSession, err := currentSessionID()
	if err != nil {
		return nil, err
	}

	snap, err := windows.CreateToolhelp32Snapshot(windows.TH32CS_SNAPPROCESS, 0)
	if err != nil {
		return nil, fmt.Errorf("CreateToolhelp32Snapshot: %w", err)
	}
	defer windows.CloseHandle(snap)

	var pe windows.ProcessEntry32
	pe.Size = uint32(unsafe.Sizeof(pe))
	if err := windows.Process32First(snap, &pe); err != nil {
		if errors.Is(err, syscall.ERROR_NO_MORE_FILES) {
			return nil, nil
		}
		return nil, fmt.Errorf("Process32First: %w", err)
	}

	var matches []ProcessMatch
	for {
		exeName := windows.UTF16ToString(pe.ExeFile[:])
		if pe.ProcessID != 0 {
			sid, ok := sessionIDForPID(pe.ProcessID)
			if ok && sid == curSession {
				fullPath, _ := queryProcessPathByPID(pe.ProcessID)
				if match(exeName, fullPath) {
					p := fullPath
					if p == "" {
						p = exeName
					}
					matches = append(matches, ProcessMatch{
						PID:       pe.ProcessID,
						ParentPID: pe.ParentProcessID,
						ExePath:   p,
					})
				}
			}
		}
		if err := windows.Process32Next(snap, &pe); err != nil {
			if errors.Is(err, syscall.ERROR_NO_MORE_FILES) {
				break
			}
			return nil, fmt.Errorf("Process32Next: %w", err)
		}
	}
	return matches, nil
}

// TerminateBananaOnly terminates ONLY VoiceMeeter Banana processes in the current session,
// verifying the full image path on the SAME open process handle before calling TerminateProcess (SEC-05).
func TerminateBananaOnly(expectedBananaExes []string) error {
	curSession, err := currentSessionID()
	if err != nil {
		return err
	}
	allowed := make(map[string]struct{}, len(expectedBananaExes))
	for _, p := range expectedBananaExes {
		if norm := startup.NormalizeExePath(p); norm != "" {
			allowed[norm] = struct{}{}
		}
	}

	procs, err := FindSessionProcessesByNames("voicemeeterpro.exe", "voicemeeterpro_x64.exe")
	if err != nil {
		return err
	}
	for _, proc := range procs {
		h, err := windows.OpenProcess(processQueryLimitedInfo|windows.PROCESS_TERMINATE, false, proc.PID)
		if err != nil {
			continue
		}
		// Verify session ID (by PID) and image path (on the opened handle) before terminating.
		sid, ok := sessionIDForPID(proc.PID)
		full, qerr := queryProcessPathByHandle(h)
		norm := startup.NormalizeExePath(full)
		base := strings.ToLower(filepath.Base(norm))
		isBanana := base == "voicemeeterpro.exe" || base == "voicemeeterpro_x64.exe"
		if ok && sid == curSession && qerr == nil && isBanana {
			if len(allowed) == 0 || hasNorm(allowed, norm) {
				_ = windows.TerminateProcess(h, 1)
			}
		}
		_ = windows.CloseHandle(h)
	}
	return nil
}

func hasNorm(m map[string]struct{}, key string) bool {
	_, ok := m[key]
	return ok
}

func currentSessionID() (uint32, error) {
	pid := windows.GetCurrentProcessId()
	sid, ok := sessionIDForPID(pid)
	if !ok {
		return 0, errors.New("ProcessIdToSessionId failed for current process")
	}
	return sid, nil
}

func sessionIDForPID(pid uint32) (uint32, bool) {
	var sid uint32
	r1, _, _ := procProcessIdToSessionId.Call(uintptr(pid), uintptr(unsafe.Pointer(&sid)))
	return sid, r1 != 0
}

func queryProcessPathByPID(pid uint32) (string, error) {
	h, err := windows.OpenProcess(processQueryLimitedInfo, false, pid)
	if err != nil {
		return "", err
	}
	defer windows.CloseHandle(h)
	return queryProcessPathByHandle(h)
}

func queryProcessPathByHandle(h windows.Handle) (string, error) {
	buf := make([]uint16, 1024)
	size := uint32(len(buf))
	r1, _, err := procQueryFullProcessImageNameW.Call(
		uintptr(h),
		0,
		uintptr(unsafe.Pointer(&buf[0])),
		uintptr(unsafe.Pointer(&size)),
	)
	if r1 == 0 {
		return "", err
	}
	return windows.UTF16ToString(buf[:size]), nil
}
