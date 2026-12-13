// Package filesafety provides Windows path resolution, atomic file writes,
// typed JSON ledgers, non-overwriting backups, and hardened ZIP extraction.
package filesafety

import (
	"fmt"
	"os"
	"path/filepath"

	"golang.org/x/sys/windows"
)

// Paths holds all canonical directories and ledger file locations for StereoKit.
type Paths struct {
	AppDataDir            string // %LOCALAPPDATA%\StereoKit
	TemplatesDir          string // %LOCALAPPDATA%\StereoKit\templates
	DisabledEndpointsFile string // disabled_endpoints.json
	ExclusiveModeFile     string // exclusive_mode_state.json
	AppAudioRoutingFile   string // app_audio_routing.json
	CustomBrowsersFile    string // custom_browsers.json
	VMDocumentsDir        string // <Documents>\Voicemeeter
}

// ResolvePaths resolves %LOCALAPPDATA%\StereoKit and KnownFolder Documents\Voicemeeter.
func ResolvePaths() (Paths, error) {
	localAppData, err := windows.KnownFolderPath(windows.FOLDERID_LocalAppData, 0)
	if err != nil || localAppData == "" {
		localAppData = os.Getenv("LOCALAPPDATA")
	}
	if localAppData == "" {
		return Paths{}, fmt.Errorf("resolve LOCALAPPDATA: %w", err)
	}

	docsDir, err := windows.KnownFolderPath(windows.FOLDERID_Documents, 0)
	if err != nil || docsDir == "" {
		if home, herr := os.UserHomeDir(); herr == nil && home != "" {
			docsDir = filepath.Join(home, "Documents")
		}
	}
	if docsDir == "" {
		return Paths{}, fmt.Errorf("resolve Documents folder: %w", err)
	}

	return NewPaths(filepath.Join(localAppData, "StereoKit"), filepath.Join(docsDir, "Voicemeeter")), nil
}

// NewPaths constructs Paths from explicit root directories (useful for tests).
func NewPaths(appDataDir, vmDocumentsDir string) Paths {
	return Paths{
		AppDataDir:            appDataDir,
		TemplatesDir:          filepath.Join(appDataDir, "templates"),
		DisabledEndpointsFile: filepath.Join(appDataDir, "disabled_endpoints.json"),
		ExclusiveModeFile:     filepath.Join(appDataDir, "exclusive_mode_state.json"),
		AppAudioRoutingFile:   filepath.Join(appDataDir, "app_audio_routing.json"),
		CustomBrowsersFile:    filepath.Join(appDataDir, "custom_browsers.json"),
		VMDocumentsDir:        vmDocumentsDir,
	}
}
