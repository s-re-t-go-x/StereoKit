// Package driver implements SetupAPI virtual audio driver detection,
// SHA-256 + Authenticode verification, secure downloads, UAC protected-dir
// installer brokering, and WinGet VoiceMeeter Banana management.
package driver

// DriverID identifies one of the three audio components managed by StereoKit.
type DriverID string

const (
	DriverBanana  DriverID = "banana"
	DriverVBCable DriverID = "vbcable"
	DriverVACLite DriverID = "vac_lite"
)

// DriverReadiness represents merged driver + Core Audio endpoint readiness.
type DriverReadiness uint8

const (
	ReadinessUnknown DriverReadiness = iota
	ReadinessMissing
	ReadinessInstalledPendingReboot
	ReadinessReady
)

// String returns a concise Chinese status label for UI display.
func (r DriverReadiness) String() string {
	switch r {
	case ReadinessMissing:
		return "未安装"
	case ReadinessInstalledPendingReboot:
		return "已安装（需重启电脑生效）"
	case ReadinessReady:
		return "已就绪"
	default:
		return "无法检测"
	}
}

// DriverStatus holds per-driver detection results.
type DriverStatus struct {
	ID              DriverID
	DisplayName     string
	Readiness       DriverReadiness
	SetupAPIPresent bool
	EndpointPresent bool
	Version         string
	ProbeError      error
}

// LocalPackageCheck records SHA-256 and Authenticode verification results for local fallback installers.
type LocalPackageCheck struct {
	DriverID        DriverID
	FilePath        string
	ComputedSHA256  string
	CertValid       bool
	CertThumbprint  string
	ThumbprintMatch bool
}

// DriverCatalogEntry defines official download/verification metadata for a driver.
type DriverCatalogEntry struct {
	ID                   DriverID
	DisplayName          string
	OfficialPageURL      string
	DownloadURL          string
	ExpectedSHA256       string
	ExpectedThumbprint   string // uppercase SHA-1 hex without spaces
	AllowedExeNames      []string
	WinGetPackageID      string
	SupportsAutoDownload bool
}

const (
	ThumbprintVBAudio    = "A77952D93229D0EC36E2543081EEA7D125732B9C"
	ThumbprintMuzychenko = "618593B1A98D662C1FCF099FB7A4D51AE0F25D2C"
)

// Catalog lists authoritative metadata matching docs/02-technical-architecture.md §3.5.
var Catalog = map[DriverID]DriverCatalogEntry{
	DriverBanana: {
		ID:                 DriverBanana,
		DisplayName:        "VoiceMeeter Banana",
		OfficialPageURL:    "https://vb-audio.com/Voicemeeter/banana.htm",
		ExpectedThumbprint: ThumbprintVBAudio,
		AllowedExeNames:    []string{"VoicemeeterProSetup.exe", "VoicemeeterSetup.exe"},
		WinGetPackageID:    "VB-Audio.Voicemeeter.Banana",
	},
	DriverVBCable: {
		ID:                   DriverVBCable,
		DisplayName:          "VB-CABLE Virtual Audio Device",
		OfficialPageURL:      "https://vb-audio.com/Cable/",
		DownloadURL:          "https://download.vb-audio.com/Download_CABLE/VBCABLE_Driver_Pack45.zip",
		ExpectedSHA256:       "b950e39f01af1d04ea623c8f6d8eb9b6ea5c477c637295fabf20631c85116bfb",
		ExpectedThumbprint:   ThumbprintVBAudio,
		AllowedExeNames:      []string{"VBCABLE_Setup_x64.exe", "VBCABLE_Setup.exe"},
		SupportsAutoDownload: true,
	},
	DriverVACLite: {
		ID:                   DriverVACLite,
		DisplayName:          "VAC Lite 4.71",
		OfficialPageURL:      "https://software.muzychenko.net/eng/vac.htm",
		DownloadURL:          "https://software.muzychenko.net/freeware/vac471lite.zip",
		ExpectedSHA256:       "1ed42a7e763bf6237438fb62191ae88b2922f014b37658b29d7801d72c9d5357",
		ExpectedThumbprint:   ThumbprintMuzychenko,
		AllowedExeNames:      []string{"setup64.exe", "setup.exe", "setup64a.exe"},
		SupportsAutoDownload: true,
	},
}

// MergeDriverReadiness synthesizes DriverReadiness from SetupAPI/install presence and Core Audio endpoints.
func MergeDriverReadiness(installedOrSetupAPI, endpointPresent bool, probeErr error) DriverReadiness {
	if probeErr != nil {
		return ReadinessUnknown
	}
	if endpointPresent {
		return ReadinessReady
	}
	if installedOrSetupAPI {
		return ReadinessInstalledPendingReboot
	}
	return ReadinessMissing
}
