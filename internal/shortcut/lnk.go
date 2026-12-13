// Package shortcut reads and writes Windows .lnk files via IShellLinkW on a
// dedicated STA COM thread, separating LinkReader and LinkWriter per ISP.
package shortcut

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"

	"stereo-kit/internal/comthread"
)

// LinkInfo holds resolved metadata for a Windows .lnk shortcut.
type LinkInfo struct {
	TargetPath     string
	Arguments      string
	WorkingDir     string
	ShowCmd        int32
	UserDataDirArg string
}

// LinkReader provides read-only .lnk inspection (safe for browser discovery).
type LinkReader interface {
	ReadLink(lnkPath string) (LinkInfo, error)
}

// LinkWriter writes .lnk shortcuts (restricted to VoiceMeeter Banana autostart).
type LinkWriter interface {
	WriteLink(lnkPath string, info LinkInfo) error
}

// SWShowMinNoActive matches Win32 SW_SHOWMINNOACTIVE (7).
const SWShowMinNoActive int32 = 7

var (
	clsidShellLink  = windows.GUID{Data1: 0x00021401, Data2: 0x0000, Data3: 0x0000, Data4: [8]byte{0xc0, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x46}}
	iidIShellLinkW  = windows.GUID{Data1: 0x000214f9, Data2: 0x0000, Data3: 0x0000, Data4: [8]byte{0xc0, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x46}}
	iidIPersistFile = windows.GUID{Data1: 0x0000010b, Data2: 0x0000, Data3: 0x0000, Data4: [8]byte{0xc0, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x46}}

	ole32DLL             = windows.NewLazySystemDLL("ole32.dll")
	procCoCreateInstance = ole32DLL.NewProc("CoCreateInstance")
)

const (
	clsctxInprocServer = 0x1
	stgmRead           = 0x00000000
	slgpRawPath        = 0x4
)

type comObj struct {
	vtbl *[32]uintptr
}

func (o *comObj) release() {
	if o != nil {
		_, _, _ = syscall.SyscallN(o.vtbl[2], uintptr(unsafe.Pointer(o)))
	}
}

func (o *comObj) queryInterface(iid *windows.GUID) (*comObj, error) {
	var out *comObj
	hr, _, _ := syscall.SyscallN(o.vtbl[0], uintptr(unsafe.Pointer(o)), uintptr(unsafe.Pointer(iid)), uintptr(unsafe.Pointer(&out)))
	if int32(hr) < 0 {
		return nil, fmt.Errorf("QueryInterface: 0x%08x", uint32(hr))
	}
	return out, nil
}

// Win32ShellLink implements both LinkReader and LinkWriter over STA COM.
type Win32ShellLink struct {
	STA *comthread.Worker
}

// ReadLink parses a .lnk file using IShellLinkW + IPersistFile on the STA worker.
func (w *Win32ShellLink) ReadLink(lnkPath string) (LinkInfo, error) {
	if w == nil || w.STA == nil {
		return LinkInfo{}, errors.New("shortcut: STA worker is nil")
	}
	var info LinkInfo
	err := w.STA.Do(context.Background(), func() error {
		sl, pf, err := createShellLink()
		if err != nil {
			return err
		}
		defer pf.release()
		defer sl.release()

		p16, err := syscall.UTF16PtrFromString(lnkPath)
		if err != nil {
			return err
		}
		hr, _, _ := syscall.SyscallN(pf.vtbl[5], uintptr(unsafe.Pointer(pf)), uintptr(unsafe.Pointer(p16)), uintptr(stgmRead))
		if int32(hr) < 0 {
			return fmt.Errorf("IPersistFile::Load(%s): 0x%08x", lnkPath, uint32(hr))
		}

		buf := make([]uint16, 1024)
		// Try standard GetPath first, then SLGP_RAWPATH if target wasn't resolved.
		hr, _, _ = syscall.SyscallN(sl.vtbl[3], uintptr(unsafe.Pointer(sl)), uintptr(unsafe.Pointer(&buf[0])), uintptr(len(buf)), 0, 0)
		target := ""
		if int32(hr) >= 0 {
			target = syscall.UTF16ToString(buf)
		}
		if target == "" {
			buf[0] = 0
			hr, _, _ = syscall.SyscallN(sl.vtbl[3], uintptr(unsafe.Pointer(sl)), uintptr(unsafe.Pointer(&buf[0])), uintptr(len(buf)), 0, uintptr(slgpRawPath))
			if int32(hr) >= 0 {
				target = syscall.UTF16ToString(buf)
			}
		}

		argsBuf := make([]uint16, 2048)
		hr, _, _ = syscall.SyscallN(sl.vtbl[10], uintptr(unsafe.Pointer(sl)), uintptr(unsafe.Pointer(&argsBuf[0])), uintptr(len(argsBuf)))
		args := ""
		if int32(hr) >= 0 {
			args = syscall.UTF16ToString(argsBuf)
		}

		dirBuf := make([]uint16, 1024)
		hr, _, _ = syscall.SyscallN(sl.vtbl[8], uintptr(unsafe.Pointer(sl)), uintptr(unsafe.Pointer(&dirBuf[0])), uintptr(len(dirBuf)))
		workDir := ""
		if int32(hr) >= 0 {
			workDir = syscall.UTF16ToString(dirBuf)
		}

		var showCmd int32
		hr, _, _ = syscall.SyscallN(sl.vtbl[14], uintptr(unsafe.Pointer(sl)), uintptr(unsafe.Pointer(&showCmd)))
		if int32(hr) < 0 {
			showCmd = 1
		}

		info = LinkInfo{
			TargetPath:     target,
			Arguments:      args,
			WorkingDir:     workDir,
			ShowCmd:        showCmd,
			UserDataDirArg: ExtractUserDataDir(args),
		}
		return nil
	})
	return info, err
}

// WriteLink writes a .lnk shortcut file; callers must restrict usage to VoiceMeeter autostart.
func (w *Win32ShellLink) WriteLink(lnkPath string, info LinkInfo) error {
	if w == nil || w.STA == nil {
		return errors.New("shortcut: STA worker is nil")
	}
	return w.STA.Do(context.Background(), func() error {
		sl, pf, err := createShellLink()
		if err != nil {
			return err
		}
		defer pf.release()
		defer sl.release()

		targetPtr, err := syscall.UTF16PtrFromString(info.TargetPath)
		if err != nil {
			return err
		}
		hr, _, _ := syscall.SyscallN(sl.vtbl[20], uintptr(unsafe.Pointer(sl)), uintptr(unsafe.Pointer(targetPtr)))
		if int32(hr) < 0 {
			return fmt.Errorf("IShellLinkW::SetPath: 0x%08x", uint32(hr))
		}

		argsPtr, err := syscall.UTF16PtrFromString(info.Arguments)
		if err != nil {
			return err
		}
		hr, _, _ = syscall.SyscallN(sl.vtbl[11], uintptr(unsafe.Pointer(sl)), uintptr(unsafe.Pointer(argsPtr)))
		if int32(hr) < 0 {
			return fmt.Errorf("IShellLinkW::SetArguments: 0x%08x", uint32(hr))
		}

		workDir := info.WorkingDir
		if workDir == "" && info.TargetPath != "" {
			workDir = filepath.Dir(info.TargetPath)
		}
		if workDir != "" {
			dirPtr, err := syscall.UTF16PtrFromString(workDir)
			if err != nil {
				return err
			}
			hr, _, _ = syscall.SyscallN(sl.vtbl[9], uintptr(unsafe.Pointer(sl)), uintptr(unsafe.Pointer(dirPtr)))
			if int32(hr) < 0 {
				return fmt.Errorf("IShellLinkW::SetWorkingDirectory: 0x%08x", uint32(hr))
			}
		}

		if info.ShowCmd != 0 {
			hr, _, _ = syscall.SyscallN(sl.vtbl[15], uintptr(unsafe.Pointer(sl)), uintptr(info.ShowCmd))
			if int32(hr) < 0 {
				return fmt.Errorf("IShellLinkW::SetShowCmd: 0x%08x", uint32(hr))
			}
		}

		lnkPtr, err := syscall.UTF16PtrFromString(lnkPath)
		if err != nil {
			return err
		}
		hr, _, _ = syscall.SyscallN(pf.vtbl[6], uintptr(unsafe.Pointer(pf)), uintptr(unsafe.Pointer(lnkPtr)), 1)
		if int32(hr) < 0 {
			return fmt.Errorf("IPersistFile::Save(%s): 0x%08x", lnkPath, uint32(hr))
		}
		return nil
	})
}

func createShellLink() (*comObj, *comObj, error) {
	var sl *comObj
	hr, _, _ := procCoCreateInstance.Call(
		uintptr(unsafe.Pointer(&clsidShellLink)),
		0,
		uintptr(clsctxInprocServer),
		uintptr(unsafe.Pointer(&iidIShellLinkW)),
		uintptr(unsafe.Pointer(&sl)),
	)
	if int32(hr) < 0 || sl == nil {
		return nil, nil, fmt.Errorf("CoCreateInstance(CLSID_ShellLink): 0x%08x", uint32(hr))
	}
	pf, err := sl.queryInterface(&iidIPersistFile)
	if err != nil {
		sl.release()
		return nil, nil, err
	}
	return sl, pf, nil
}

// ExtractUserDataDir extracts the value of --user-data-dir from a Chromium command line.
func ExtractUserDataDir(args string) string {
	const flag = "--user-data-dir"
	lower := strings.ToLower(args)
	idx := strings.Index(lower, flag)
	if idx < 0 {
		return ""
	}
	rest := strings.TrimSpace(args[idx+len(flag):])
	if strings.HasPrefix(rest, "=") {
		rest = strings.TrimSpace(rest[1:])
	}
	if rest == "" {
		return ""
	}
	if rest[0] == '"' {
		end := strings.IndexByte(rest[1:], '"')
		if end >= 0 {
			return rest[1 : 1+end]
		}
		return strings.Trim(rest, `"`)
	}
	if sp := strings.IndexAny(rest, " \t"); sp >= 0 {
		return rest[:sp]
	}
	return rest
}
