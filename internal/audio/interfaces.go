// Package audio implements Core Audio enumeration, default device alignment with
// 3-role rollback, Banana endpoint visibility control, A1 exclusive-mode control,
// and 4-channel paired browser audio routing.
package audio

import (
	"errors"
	"fmt"
	"time"
)

// DataFlow mirrors Core Audio EDataFlow.
type DataFlow uint32

const (
	FlowRender  DataFlow = 0
	FlowCapture DataFlow = 1
)

// Role mirrors Core Audio ERole.
type Role uint32

const (
	RoleConsole        Role = 0
	RoleMultimedia     Role = 1
	RoleCommunications Role = 2
)

// EndpointCategory classifies an audio endpoint for strict whitelist/protection enforcement.
type EndpointCategory uint8

const (
	CategoryPhysical EndpointCategory = iota
	CategoryVBCable
	CategoryVACLine1
	CategoryVMBananaCore
	CategoryVMBananaUnreachable
	CategoryVMOther
)

// Endpoint represents a Windows Core Audio endpoint.
type Endpoint struct {
	ID           string
	FriendlyName string
	Flow         DataFlow
	Active       bool
	Category     EndpointCategory
}

// DefaultEndpoints holds current 3-role defaults and pre-captured physical fallbacks.
type DefaultEndpoints struct {
	Render                 [3]Endpoint
	Capture                [3]Endpoint
	PreCapturedPhysicalOut *Endpoint
	PreCapturedPhysicalIn  *Endpoint
	RenderAlignedToBanana  bool
	CaptureAlignedToBanana bool
	AlignedToBanana        bool
	ProbeError             error
}

// DisabledEndpointRecord records a hidden Banana unreachable endpoint for one-click restore.
type DisabledEndpointRecord struct {
	EndpointID   string    `json:"endpoint_id"`
	FriendlyName string    `json:"friendly_name"`
	Flow         DataFlow  `json:"flow"`
	DisabledAt   time.Time `json:"disabled_at"`
}

// DisabledEndpointsLedger persists hidden endpoints to disabled_endpoints.json.
type DisabledEndpointsLedger struct {
	SchemaVersion int                      `json:"schema_version"`
	Items         []DisabledEndpointRecord `json:"items"`
}

// ExclusiveModeState represents live exclusive mode flags for a physical playback device.
type ExclusiveModeState struct {
	EndpointID        string
	FriendlyName      string
	AllowExclusive    bool
	ExclusivePriority bool
	ProbeError        error
}

// ExclusiveModeRecord records pre-change exclusive mode state per EndpointID.
type ExclusiveModeRecord struct {
	EndpointID            string    `json:"endpoint_id"`
	FriendlyName          string    `json:"friendly_name"`
	OrigAllowExclusive    bool      `json:"orig_allow_exclusive"`
	OrigExclusivePriority bool      `json:"orig_exclusive_priority"`
	ModifiedAt            time.Time `json:"modified_at"`
}

// ExclusiveModeLedger persists per-device original exclusive mode states.
type ExclusiveModeLedger struct {
	SchemaVersion int                            `json:"schema_version"`
	Records       map[string]ExclusiveModeRecord `json:"records"`
}

// ChannelSlot identifies one of the 4 paired virtual slots or physical A1 isolation.
type ChannelSlot string

const (
	SlotVAIO       ChannelSlot = "vaio"
	SlotAUX        ChannelSlot = "aux"
	SlotCABLE      ChannelSlot = "cable"
	SlotLine1      ChannelSlot = "line1"
	SlotPhysicalA1 ChannelSlot = "physical_a1"
)

// BrowserCandidate decouples internal/audio from internal/browser per SOLID DIP/DAG.
type BrowserCandidate struct {
	ID          string
	DisplayName string
	ExePath     string
}

// AppAudioRule binds one browser executable to paired playback/recording endpoints.
type AppAudioRule struct {
	BrowserID   string      `json:"browser_id"`
	ExePath     string      `json:"exe_path"`
	Slot        ChannelSlot `json:"slot"`
	PlaybackID  string      `json:"playback_id"`
	RecordingID string      `json:"recording_id"`
}

// RoutingPlan holds UI-editable 4-channel assignments and physical A1 isolation selections.
type RoutingPlan struct {
	Slots            map[ChannelSlot]string
	IsolatedPhysical []string
	Applied          bool
	Dirty            bool
}

// AppRoutingLedger persists applied per-browser audio rules to app_audio_routing.json.
type AppRoutingLedger struct {
	SchemaVersion int            `json:"schema_version"`
	AppliedAt     time.Time      `json:"applied_at"`
	Incomplete    bool           `json:"incomplete,omitempty"`
	Rules         []AppAudioRule `json:"rules"`
}

// ExclusiveChange describes an exclusive-mode update passed via CLI to SEC-11 elevated helper.
type ExclusiveChange struct {
	EndpointID        string `json:"endpoint_id"`
	AllowExclusive    bool   `json:"allow_exclusive"`
	ExclusivePriority bool   `json:"exclusive_priority"`
}

// AudioPolicyBatch carries SEC-11 elevated audio actions solely via CLI arguments.
type AudioPolicyBatch struct {
	DisableEndpointIDs []string          `json:"disable_ids,omitempty"`
	RestoreEndpointIDs []string          `json:"restore_ids,omitempty"`
	ExclusiveChanges   []ExclusiveChange `json:"exclusive_changes,omitempty"`
}

// DeviceEnumerator is the narrow read-only Core Audio interface (ISP).
type DeviceEnumerator interface {
	ListEndpoints(flow DataFlow, includeDisabled bool) ([]Endpoint, error)
	GetDefaultEndpoint(flow DataFlow, role Role) (Endpoint, error)
}

// PolicyController is the narrow Core Audio policy mutation interface (ISP).
type PolicyController interface {
	SetDefaultEndpoint(endpointID string, role Role) error
	SetEndpointVisibility(endpointID string, visible bool) error
	GetExclusiveMode(endpointID string) (allow, priority bool, err error)
	SetExclusiveMode(endpointID string, allow, priority bool) error
}

// AppAudioRouter is the narrow WinRT per-app audio routing interface (ISP).
type AppAudioRouter interface {
	GetAppAudioEndpoints(exePath string) (playbackID, recordID string, err error)
	ApplyRoutingPlan(rules []AppAudioRule) error
	ResetRoutingPlan(rules []AppAudioRule) error
}

// HResultError wraps a Windows HRESULT for structured logging and E_ACCESSDENIED detection.
type HResultError struct {
	Op   string
	Code uint32
}

func (e *HResultError) Error() string {
	return fmt.Sprintf("%s failed with HRESULT 0x%08x", e.Op, e.Code)
}

// ErrAccessDenied signals HRESULT 0x80070005 (E_ACCESSDENIED) for on-demand UAC escalation.
var ErrAccessDenied = &HResultError{Op: "PolicyConfig", Code: 0x80070005}

// IsAccessDenied reports whether err represents HRESULT 0x80070005 (E_ACCESSDENIED).
func IsAccessDenied(err error) bool {
	if errors.Is(err, ErrAccessDenied) {
		return true
	}
	var hr *HResultError
	return errors.As(err, &hr) && hr.Code == 0x80070005
}

// ErrAppRoutingUnsupported indicates no known WinRT IAudioPolicyConfigFactory IID matched.
var ErrAppRoutingUnsupported = errors.New("当前 Windows 版本不兼容应用独立音频接口 IAudioPolicyConfigFactory")

// PartialResetError reports per-app audio routing rules that could not be cleared
// so callers keep them in app_audio_routing.json for retry (Fail-Closed).
type PartialResetError struct {
	Remaining []AppAudioRule
	Err       error
}

func (e *PartialResetError) Error() string { return e.Err.Error() }
func (e *PartialResetError) Unwrap() error { return e.Err }
