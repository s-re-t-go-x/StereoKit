package driver

import (
	"errors"
	"fmt"
	"strings"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"
)

const (
	digcfPresent      uint32 = 0x2
	spdrpDeviceDesc   uint32 = 0x00000000
	spdrpFriendlyName uint32 = 0x0000000C
)

var (
	guidDevClassMedia = windows.GUID{Data1: 0x4d36e96c, Data2: 0xe325, Data3: 0x11ce, Data4: [8]byte{0xbf, 0xc1, 0x08, 0x00, 0x2b, 0xe1, 0x03, 0x18}}

	setupapiDLL                          = windows.NewLazySystemDLL("setupapi.dll")
	procSetupDiGetClassDevsW             = setupapiDLL.NewProc("SetupDiGetClassDevsW")
	procSetupDiEnumDeviceInfo            = setupapiDLL.NewProc("SetupDiEnumDeviceInfo")
	procSetupDiGetDeviceRegistryProperty = setupapiDLL.NewProc("SetupDiGetDeviceRegistryPropertyW")
	procSetupDiDestroyDeviceInfoList     = setupapiDLL.NewProc("SetupDiDestroyDeviceInfoList")
)

type spDevInfoData struct {
	CbSize    uint32
	ClassGuid windows.GUID
	DevInst   uint32
	Reserved  uintptr
}

// MediaDetectResult holds driver presence detected via Windows SetupAPI (zero PowerShell).
type MediaDetectResult struct {
	VBCablePresent bool
	VACLitePresent bool
	DeviceNames    []string
	ProbeError     error
}

// DetectMediaDrivers enumerates GUID_DEVCLASS_MEDIA via setupapi.dll in milliseconds.
func DetectMediaDrivers() MediaDetectResult {
	names, err := enumerateMediaDeviceNames()
	if err != nil {
		return MediaDetectResult{ProbeError: err}
	}
	return ClassifyMediaDeviceNames(names)
}

// ClassifyMediaDeviceNames matches SetupAPI device strings against VB-CABLE and VAC Lite.
func ClassifyMediaDeviceNames(names []string) MediaDetectResult {
	res := MediaDetectResult{DeviceNames: names}
	for _, n := range names {
		low := strings.ToLower(n)
		if strings.Contains(low, "vb-audio virtual cable") {
			res.VBCablePresent = true
		}
		if strings.Contains(low, "virtual audio cable") && !strings.Contains(low, "vb-audio") {
			res.VACLitePresent = true
		}
	}
	return res
}

func enumerateMediaDeviceNames() ([]string, error) {
	hDevInfo, _, err := procSetupDiGetClassDevsW.Call(
		uintptr(unsafe.Pointer(&guidDevClassMedia)),
		0,
		0,
		uintptr(digcfPresent),
	)
	if hDevInfo == uintptr(windows.InvalidHandle) {
		return nil, fmt.Errorf("SetupDiGetClassDevsW: %w", err)
	}
	defer procSetupDiDestroyDeviceInfoList.Call(hDevInfo)

	var names []string
	var devData spDevInfoData
	devData.CbSize = uint32(unsafe.Sizeof(devData))

	for idx := uint32(0); ; idx++ {
		r1, _, e1 := procSetupDiEnumDeviceInfo.Call(hDevInfo, uintptr(idx), uintptr(unsafe.Pointer(&devData)))
		if r1 == 0 {
			if errors.Is(e1, syscall.Errno(259)) { // ERROR_NO_MORE_ITEMS
				break
			}
			return nil, fmt.Errorf("SetupDiEnumDeviceInfo(%d): %w", idx, e1)
		}
		if fn := readDevRegString(hDevInfo, &devData, spdrpFriendlyName); fn != "" {
			names = append(names, fn)
		}
		if desc := readDevRegString(hDevInfo, &devData, spdrpDeviceDesc); desc != "" {
			names = append(names, desc)
		}
	}
	return names, nil
}

func readDevRegString(hDevInfo uintptr, devData *spDevInfoData, prop uint32) string {
	buf := make([]uint16, 512)
	var regType, reqSize uint32
	r1, _, _ := procSetupDiGetDeviceRegistryProperty.Call(
		hDevInfo,
		uintptr(unsafe.Pointer(devData)),
		uintptr(prop),
		uintptr(unsafe.Pointer(&regType)),
		uintptr(unsafe.Pointer(&buf[0])),
		uintptr(len(buf)*2),
		uintptr(unsafe.Pointer(&reqSize)),
	)
	if r1 == 0 {
		return ""
	}
	return windows.UTF16ToString(buf)
}
