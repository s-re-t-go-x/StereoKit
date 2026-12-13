package audio

import (
	"context"
	"errors"
	"fmt"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"

	"stereo-kit/internal/comthread"
)

const (
	clsctxAll          uint32 = 0x17
	deviceStateActive  uint32 = 0x1
	deviceStateDisable uint32 = 0x2
	stgmRead           uint32 = 0x0
	vtUI4              uint16 = 19
	vtLPWSTR           uint16 = 31
)

var (
	clsidMMDeviceEnumerator = windows.GUID{Data1: 0xbcde0395, Data2: 0xe52f, Data3: 0x467c, Data4: [8]byte{0x8e, 0x3d, 0xc4, 0x57, 0x92, 0x91, 0x69, 0x2e}}
	iidIMMDeviceEnumerator  = windows.GUID{Data1: 0xa95664d2, Data2: 0x9614, Data3: 0x4f35, Data4: [8]byte{0xa7, 0x46, 0xde, 0x8d, 0xb6, 0x36, 0x17, 0xe6}}

	clsidPolicyConfigClient = windows.GUID{Data1: 0x870af99c, Data2: 0x171d, Data3: 0x4f9e, Data4: [8]byte{0xaf, 0x0d, 0xe6, 0x3d, 0xf4, 0x0c, 0x2b, 0xc9}}
	iidIPolicyConfig        = windows.GUID{Data1: 0xf8679f50, Data2: 0x850a, Data3: 0x41cf, Data4: [8]byte{0x9c, 0x72, 0x43, 0x0f, 0x29, 0x02, 0x90, 0xc8}}

	pkeyDeviceFriendlyName = propertyKey{
		fmtid: windows.GUID{Data1: 0xa45c254e, Data2: 0xdf1c, Data3: 0x4efd, Data4: [8]byte{0x80, 0x20, 0x67, 0xd1, 0x46, 0xa8, 0x50, 0xe0}},
		pid:   14,
	}
	pkeyExclusiveAllow = propertyKey{
		fmtid: windows.GUID{Data1: 0xb3f8fa53, Data2: 0x0004, Data3: 0x438e, Data4: [8]byte{0x90, 0x03, 0x51, 0xa4, 0x6e, 0x13, 0x9b, 0xfc}},
		pid:   3,
	}
	pkeyExclusivePriority = propertyKey{
		fmtid: windows.GUID{Data1: 0xb3f8fa53, Data2: 0x0004, Data3: 0x438e, Data4: [8]byte{0x90, 0x03, 0x51, 0xa4, 0x6e, 0x13, 0x9b, 0xfc}},
		pid:   4,
	}

	ole32Audio           = windows.NewLazySystemDLL("ole32.dll")
	kernel32Audio        = windows.NewLazySystemDLL("kernel32.dll")
	procCoCreateInstance = ole32Audio.NewProc("CoCreateInstance")
	procCoTaskMemFree    = ole32Audio.NewProc("CoTaskMemFree")
	procPropVariantClear = ole32Audio.NewProc("PropVariantClear")
	procLstrlenW         = kernel32Audio.NewProc("lstrlenW")
	procRtlMoveMemory    = kernel32Audio.NewProc("RtlMoveMemory")
)

func utf16FromCAddr(addr uintptr) string {
	if addr == 0 {
		return ""
	}
	n, _, _ := procLstrlenW.Call(addr)
	if n == 0 || n > 4096 {
		return ""
	}
	buf := make([]uint16, n)
	_, _, _ = procRtlMoveMemory.Call(uintptr(unsafe.Pointer(&buf[0])), addr, n*2)
	return windows.UTF16ToString(buf)
}

type propertyKey struct {
	fmtid windows.GUID
	pid   uint32
}

// propVariant matches the exact 24-byte x64 Windows PROPVARIANT layout.
type propVariant struct {
	vt         uint16
	wReserved1 uint16
	wReserved2 uint16
	wReserved3 uint16
	val        uint64
	val2       uint64
}

type comVtbl struct {
	vtbl *[32]uintptr
}

func (c *comVtbl) release() {
	if c != nil {
		_, _, _ = syscall.SyscallN(c.vtbl[2], uintptr(unsafe.Pointer(c)))
	}
}

// Win32CoreAudio implements DeviceEnumerator and PolicyController via an MTA COM worker.
type Win32CoreAudio struct {
	MTA *comthread.Worker
}

func hrErr(op string, hr uintptr) error {
	if int32(hr) >= 0 {
		return nil
	}
	return &HResultError{Op: op, Code: uint32(hr)}
}

// FormatHRESULT formats a Core Audio error cleanly for technical logs.
func FormatHRESULT(err error) string {
	if err == nil {
		return ""
	}
	var hr *HResultError
	if errors.As(err, &hr) {
		return fmt.Sprintf("%s (HRESULT=0x%08X)", hr.Op, hr.Code)
	}
	return err.Error()
}

// ListEndpoints enumerates Render or Capture endpoints via IMMDeviceEnumerator.
func (w *Win32CoreAudio) ListEndpoints(flow DataFlow, includeDisabled bool) ([]Endpoint, error) {
	if w == nil || w.MTA == nil {
		return nil, errors.New("audio: MTA worker is nil")
	}
	var result []Endpoint
	err := w.MTA.Do(context.Background(), func() error {
		enum, err := coCreate(&clsidMMDeviceEnumerator, &iidIMMDeviceEnumerator)
		if err != nil {
			return err
		}
		defer enum.release()

		mask := deviceStateActive
		if includeDisabled {
			mask |= deviceStateDisable
		}
		var coll *comVtbl
		hr, _, _ := syscall.SyscallN(enum.vtbl[3], uintptr(unsafe.Pointer(enum)), uintptr(flow), uintptr(mask), uintptr(unsafe.Pointer(&coll)))
		if err := hrErr("IMMDeviceEnumerator::EnumAudioEndpoints", hr); err != nil {
			return err
		}
		defer coll.release()

		var count uint32
		hr, _, _ = syscall.SyscallN(coll.vtbl[3], uintptr(unsafe.Pointer(coll)), uintptr(unsafe.Pointer(&count)))
		if err := hrErr("IMMDeviceCollection::GetCount", hr); err != nil {
			return err
		}

		result = make([]Endpoint, 0, count)
		for i := uint32(0); i < count; i++ {
			var dev *comVtbl
			hr, _, _ = syscall.SyscallN(coll.vtbl[4], uintptr(unsafe.Pointer(coll)), uintptr(i), uintptr(unsafe.Pointer(&dev)))
			if int32(hr) < 0 || dev == nil {
				continue
			}
			ep, rerr := readDeviceInfo(dev, flow)
			dev.release()
			if rerr == nil {
				result = append(result, ep)
			}
		}
		return nil
	})
	return result, err
}

// GetDefaultEndpoint queries the current default audio endpoint for flow and role.
func (w *Win32CoreAudio) GetDefaultEndpoint(flow DataFlow, role Role) (Endpoint, error) {
	if w == nil || w.MTA == nil {
		return Endpoint{}, errors.New("audio: MTA worker is nil")
	}
	var out Endpoint
	err := w.MTA.Do(context.Background(), func() error {
		enum, err := coCreate(&clsidMMDeviceEnumerator, &iidIMMDeviceEnumerator)
		if err != nil {
			return err
		}
		defer enum.release()

		var dev *comVtbl
		hr, _, _ := syscall.SyscallN(enum.vtbl[4], uintptr(unsafe.Pointer(enum)), uintptr(flow), uintptr(role), uintptr(unsafe.Pointer(&dev)))
		if err := hrErr("IMMDeviceEnumerator::GetDefaultAudioEndpoint", hr); err != nil {
			return err
		}
		defer dev.release()

		out, err = readDeviceInfo(dev, flow)
		return err
	})
	return out, err
}

// SetDefaultEndpoint assigns endpointID as default for the given role via IPolicyConfig.
func (w *Win32CoreAudio) SetDefaultEndpoint(endpointID string, role Role) error {
	if w == nil || w.MTA == nil {
		return errors.New("audio: MTA worker is nil")
	}
	return w.MTA.Do(context.Background(), func() error {
		pc, err := coCreate(&clsidPolicyConfigClient, &iidIPolicyConfig)
		if err != nil {
			return err
		}
		defer pc.release()

		idPtr, err := syscall.UTF16PtrFromString(endpointID)
		if err != nil {
			return err
		}
		hr, _, _ := syscall.SyscallN(pc.vtbl[13], uintptr(unsafe.Pointer(pc)), uintptr(unsafe.Pointer(idPtr)), uintptr(role))
		return hrErr("IPolicyConfig::SetDefaultEndpoint", hr)
	})
}

// SetEndpointVisibility enables or disables an endpoint via IPolicyConfig::SetEndpointVisibility [14].
func (w *Win32CoreAudio) SetEndpointVisibility(endpointID string, visible bool) error {
	if w == nil || w.MTA == nil {
		return errors.New("audio: MTA worker is nil")
	}
	return w.MTA.Do(context.Background(), func() error {
		pc, err := coCreate(&clsidPolicyConfigClient, &iidIPolicyConfig)
		if err != nil {
			return err
		}
		defer pc.release()

		idPtr, err := syscall.UTF16PtrFromString(endpointID)
		if err != nil {
			return err
		}
		var vis uintptr
		if visible {
			vis = 1
		}
		hr, _, _ := syscall.SyscallN(pc.vtbl[14], uintptr(unsafe.Pointer(pc)), uintptr(unsafe.Pointer(idPtr)), vis)
		return hrErr("IPolicyConfig::SetEndpointVisibility", hr)
	})
}

// GetExclusiveMode reads allow-exclusive (pid=3) and exclusive-priority (pid=4) via IPolicyConfig::GetPropertyValue [11].
func (w *Win32CoreAudio) GetExclusiveMode(endpointID string) (bool, bool, error) {
	if w == nil || w.MTA == nil {
		return false, false, errors.New("audio: MTA worker is nil")
	}
	var allow, priority bool
	err := w.MTA.Do(context.Background(), func() error {
		pc, err := coCreate(&clsidPolicyConfigClient, &iidIPolicyConfig)
		if err != nil {
			return err
		}
		defer pc.release()

		idPtr, err := syscall.UTF16PtrFromString(endpointID)
		if err != nil {
			return err
		}
		a, err := getPolicyBool(pc, idPtr, &pkeyExclusiveAllow, true)
		if err != nil {
			return err
		}
		p, err := getPolicyBool(pc, idPtr, &pkeyExclusivePriority, true)
		if err != nil {
			return err
		}
		allow = a
		priority = p
		return nil
	})
	return allow, priority, err
}

// SetExclusiveMode sets pid=3 and pid=4 via IPolicyConfig::SetPropertyValue [12] (with bFxStore=0).
func (w *Win32CoreAudio) SetExclusiveMode(endpointID string, allow, priority bool) error {
	if w == nil || w.MTA == nil {
		return errors.New("audio: MTA worker is nil")
	}
	return w.MTA.Do(context.Background(), func() error {
		pc, err := coCreate(&clsidPolicyConfigClient, &iidIPolicyConfig)
		if err != nil {
			return err
		}
		defer pc.release()

		idPtr, err := syscall.UTF16PtrFromString(endpointID)
		if err != nil {
			return err
		}
		if err := setPolicyBool(pc, idPtr, &pkeyExclusiveAllow, allow); err != nil {
			return err
		}
		return setPolicyBool(pc, idPtr, &pkeyExclusivePriority, priority)
	})
}

func getPolicyBool(pc *comVtbl, idPtr *uint16, key *propertyKey, def bool) (bool, error) {
	var pv propVariant
	// bFxStore = 0 reads device property store directly without TrustedInstaller ACL tampering.
	hr, _, _ := syscall.SyscallN(pc.vtbl[11], uintptr(unsafe.Pointer(pc)), uintptr(unsafe.Pointer(idPtr)), 0, uintptr(unsafe.Pointer(key)), uintptr(unsafe.Pointer(&pv)))
	if int32(hr) < 0 {
		if uint32(hr) == 0x80070490 { // E_NOTFOUND -> default enabled in Windows
			return def, nil
		}
		return false, hrErr("IPolicyConfig::GetPropertyValue", hr)
	}
	defer procPropVariantClear.Call(uintptr(unsafe.Pointer(&pv)))
	if pv.vt == 0 { // VT_EMPTY -> Windows default is enabled
		return def, nil
	}
	return uint32(pv.val) != 0, nil
}

func setPolicyBool(pc *comVtbl, idPtr *uint16, key *propertyKey, on bool) error {
	var v uint64
	if on {
		v = 1
	}
	pv := propVariant{vt: vtUI4, val: v}
	hr, _, _ := syscall.SyscallN(pc.vtbl[12], uintptr(unsafe.Pointer(pc)), uintptr(unsafe.Pointer(idPtr)), 0, uintptr(unsafe.Pointer(key)), uintptr(unsafe.Pointer(&pv)))
	return hrErr("IPolicyConfig::SetPropertyValue", hr)
}

func coCreate(clsid, iid *windows.GUID) (*comVtbl, error) {
	var obj *comVtbl
	hr, _, _ := procCoCreateInstance.Call(
		uintptr(unsafe.Pointer(clsid)),
		0,
		uintptr(clsctxAll),
		uintptr(unsafe.Pointer(iid)),
		uintptr(unsafe.Pointer(&obj)),
	)
	if err := hrErr("CoCreateInstance", hr); err != nil {
		return nil, err
	}
	if obj == nil {
		return nil, errors.New("CoCreateInstance returned nil")
	}
	return obj, nil
}

func readDeviceInfo(dev *comVtbl, flow DataFlow) (Endpoint, error) {
	var idPtr *uint16
	hr, _, _ := syscall.SyscallN(dev.vtbl[5], uintptr(unsafe.Pointer(dev)), uintptr(unsafe.Pointer(&idPtr)))
	if err := hrErr("IMMDevice::GetId", hr); err != nil {
		return Endpoint{}, err
	}
	id := windows.UTF16PtrToString(idPtr)
	_, _, _ = procCoTaskMemFree.Call(uintptr(unsafe.Pointer(idPtr)))

	var state uint32
	hr, _, _ = syscall.SyscallN(dev.vtbl[6], uintptr(unsafe.Pointer(dev)), uintptr(unsafe.Pointer(&state)))
	active := int32(hr) >= 0 && (state&deviceStateActive) != 0

	var name string
	var store *comVtbl
	hr, _, _ = syscall.SyscallN(dev.vtbl[4], uintptr(unsafe.Pointer(dev)), uintptr(stgmRead), uintptr(unsafe.Pointer(&store)))
	if int32(hr) >= 0 && store != nil {
		var pv propVariant
		hr, _, _ = syscall.SyscallN(store.vtbl[5], uintptr(unsafe.Pointer(store)), uintptr(unsafe.Pointer(&pkeyDeviceFriendlyName)), uintptr(unsafe.Pointer(&pv)))
		if int32(hr) >= 0 {
			if pv.vt == vtLPWSTR && pv.val != 0 {
				name = utf16FromCAddr(uintptr(pv.val))
			}
			_, _, _ = procPropVariantClear.Call(uintptr(unsafe.Pointer(&pv)))
		}
		store.release()
	}

	return Endpoint{
		ID:           id,
		FriendlyName: name,
		Flow:         flow,
		Active:       active,
		Category:     ClassifyEndpoint(name, flow),
	}, nil
}
