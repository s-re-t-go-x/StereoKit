package filesafety

import (
	"errors"
	"fmt"
	"runtime"
	"strings"
	"unsafe"

	"golang.org/x/sys/windows"
)

var (
	versionDLL                  = windows.NewLazySystemDLL("version.dll")
	kernel32Version             = windows.NewLazySystemDLL("kernel32.dll")
	procGetFileVersionInfoSizeW = versionDLL.NewProc("GetFileVersionInfoSizeW")
	procGetFileVersionInfoW     = versionDLL.NewProc("GetFileVersionInfoW")
	procVerQueryValueW          = versionDLL.NewProc("VerQueryValueW")
	procRtlMoveMemoryVer        = kernel32Version.NewProc("RtlMoveMemory")
)

type vsFixedFileInfo struct {
	Signature        uint32
	StrucVersion     uint32
	FileVersionMS    uint32
	FileVersionLS    uint32
	ProductVersionMS uint32
	ProductVersionLS uint32
}

// ReadPEFileVersion reads the numeric FileVersion (a.b.c.d) from a Windows PE binary via version.dll.
func ReadPEFileVersion(exePath string) (string, error) {
	if strings.TrimSpace(exePath) == "" {
		return "", errors.New("可执行文件路径为空")
	}
	pathPtr, err := windows.UTF16PtrFromString(exePath)
	if err != nil {
		return "", err
	}
	var handle uint32
	size, _, callErr := procGetFileVersionInfoSizeW.Call(uintptr(unsafe.Pointer(pathPtr)), uintptr(unsafe.Pointer(&handle)))
	if size == 0 {
		return "", fmt.Errorf("GetFileVersionInfoSizeW(%s): %v", exePath, callErr)
	}
	buf := make([]byte, size)
	ok, _, callErr := procGetFileVersionInfoW.Call(uintptr(unsafe.Pointer(pathPtr)), 0, size, uintptr(unsafe.Pointer(&buf[0])))
	if ok == 0 {
		return "", fmt.Errorf("GetFileVersionInfoW(%s): %v", exePath, callErr)
	}
	rootPtr, _ := windows.UTF16PtrFromString(`\`)
	var valPtr uintptr
	var valLen uint32
	ok, _, callErr = procVerQueryValueW.Call(
		uintptr(unsafe.Pointer(&buf[0])),
		uintptr(unsafe.Pointer(rootPtr)),
		uintptr(unsafe.Pointer(&valPtr)),
		uintptr(unsafe.Pointer(&valLen)),
	)
	if ok == 0 || valPtr == 0 || valLen < 52 {
		return "", fmt.Errorf("VerQueryValueW(%s): %v", exePath, callErr)
	}
	var info vsFixedFileInfo
	_, _, _ = procRtlMoveMemoryVer.Call(uintptr(unsafe.Pointer(&info)), valPtr, unsafe.Sizeof(info))
	runtime.KeepAlive(buf)
	if info.Signature != 0xFEEF04BD {
		return "", fmt.Errorf("无效的 VS_FIXEDFILEINFO 签名: 0x%08X", info.Signature)
	}
	return fmt.Sprintf("%d.%d.%d.%d",
		info.FileVersionMS>>16, info.FileVersionMS&0xFFFF,
		info.FileVersionLS>>16, info.FileVersionLS&0xFFFF,
	), nil
}
