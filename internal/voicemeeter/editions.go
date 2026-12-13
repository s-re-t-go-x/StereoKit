// Package voicemeeter handles Banana/Potato edition detection, linear XML
// scanning/generation, process verification, and Remote64 DLL workflows.
package voicemeeter

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"golang.org/x/sys/windows/registry"

	"stereo-kit/internal/startup"
)

// EditionState reflects installed, running, autostart, and config traces of
// VoiceMeeter Banana and VoiceMeeter Potato (SEC-10).
type EditionState struct {
	BananaInstalled  bool
	BananaExe        string
	BananaRunning    bool
	BananaStartupXML string
	PotatoInstalled  bool
	PotatoRunning    bool
	PotatoAutostart  bool
	PotatoConfig     bool
	ProbeError       error
}

// PotatoSafeLock returns true when Potato is active, configured to autostart,
// or edition probing failed (Fail-Closed).
func (s EditionState) PotatoSafeLock() bool {
	return s.PotatoRunning || s.PotatoAutostart || s.ProbeError != nil
}

// PotatoDiskOnly returns true when Potato binaries exist on disk without active lock signals.
func (s EditionState) PotatoDiskOnly() bool {
	return s.PotatoInstalled && !s.PotatoSafeLock()
}

// EditionProbe abstracts filesystem, process, and registry checks for testing.
type EditionProbe struct {
	FileExists           func(string) bool
	GlobFiles            func(string) ([]string, error)
	FindRunning          func(names ...string) ([]ProcessMatch, error)
	FindUninstall        func() ([]string, error)
	ReadBananaStartupXML func() string
	VMDocumentsDir       string
	StartupSnapshot      startup.AutostartState
}

// DefaultEditionProbe creates an EditionProbe wired to the local Windows host.
func DefaultEditionProbe(vmDocsDir string, autostart startup.AutostartState) EditionProbe {
	return EditionProbe{
		FileExists: func(p string) bool {
			info, err := os.Stat(p)
			return err == nil && !info.IsDir()
		},
		GlobFiles: filepath.Glob,
		FindRunning: func(names ...string) ([]ProcessMatch, error) {
			return FindSessionProcessesByNames(names...)
		},
		FindUninstall:        scanVoicemeeterUninstallDirs,
		ReadBananaStartupXML: ReadBananaStartupFile,
		VMDocumentsDir:       vmDocsDir,
		StartupSnapshot:      autostart,
	}
}

// DetectEditions inspects Banana and Potato installation, active processes, autostart, and XML traces.
func DetectEditions(p EditionProbe) EditionState {
	var st EditionState
	var errs []error

	if p.StartupSnapshot.ProbeError != nil {
		errs = append(errs, p.StartupSnapshot.ProbeError)
	}
	for _, e := range p.StartupSnapshot.PotatoEntries {
		if !e.ApprovedDisabled {
			st.PotatoAutostart = true
			break
		}
	}

	candidateDirs := candidateVMDirs()
	if p.FindUninstall != nil {
		dirs, err := p.FindUninstall()
		if err != nil {
			errs = append(errs, err)
		} else {
			candidateDirs = append(candidateDirs, dirs...)
		}
	}

	exists := p.FileExists
	if exists == nil {
		exists = func(path string) bool {
			info, err := os.Stat(path)
			return err == nil && !info.IsDir()
		}
	}

	// Prefer x64 binary when both are present.
	bananaNames := []string{"voicemeeterpro_x64.exe", "voicemeeterpro.exe"}
	potatoNames := []string{"voicemeeter8x64.exe", "voicemeeter8.exe"}
	for _, dir := range candidateDirs {
		if dir == "" {
			continue
		}
		for _, name := range bananaNames {
			full := filepath.Join(dir, name)
			if exists(full) {
				st.BananaInstalled = true
				if st.BananaExe == "" {
					st.BananaExe = full
				}
			}
		}
		for _, name := range potatoNames {
			if exists(filepath.Join(dir, name)) {
				st.PotatoInstalled = true
			}
		}
	}

	if p.FindRunning != nil {
		procs, err := p.FindRunning(
			"voicemeeterpro.exe", "voicemeeterpro_x64.exe",
			"voicemeeter8.exe", "voicemeeter8x64.exe",
		)
		if err != nil {
			errs = append(errs, fmt.Errorf("process probe: %w", err))
		} else {
			for _, proc := range procs {
				base := strings.ToLower(filepath.Base(proc.ExePath))
				switch base {
				case "voicemeeterpro.exe", "voicemeeterpro_x64.exe":
					st.BananaRunning = true
					st.BananaInstalled = true
					if st.BananaExe == "" {
						st.BananaExe = proc.ExePath
					}
				case "voicemeeter8.exe", "voicemeeter8x64.exe":
					st.PotatoRunning = true
					st.PotatoInstalled = true
				}
			}
		}
	} else {
		errs = append(errs, errors.New("voicemeeter: process probe unavailable"))
	}

	if p.VMDocumentsDir != "" && p.GlobFiles != nil {
		matches, err := p.GlobFiles(filepath.Join(p.VMDocumentsDir, "Voicemeeter8_*.xml"))
		if err != nil {
			errs = append(errs, err)
		} else if len(matches) > 0 {
			st.PotatoConfig = true
		}
	}

	if p.ReadBananaStartupXML != nil {
		st.BananaStartupXML = p.ReadBananaStartupXML()
	}

	if len(errs) > 0 {
		st.ProbeError = errors.Join(errs...)
	}
	return st
}

func candidateVMDirs() []string {
	var dirs []string
	for _, env := range []string{"ProgramFiles(x86)", "ProgramFiles"} {
		if root := os.Getenv(env); root != "" {
			dirs = append(dirs, filepath.Join(root, "VB", "Voicemeeter"))
		}
	}
	return dirs
}

func scanVoicemeeterUninstallDirs() ([]string, error) {
	var dirs []string
	keys := []struct {
		root   registry.Key
		access uint32
	}{
		{registry.LOCAL_MACHINE, registry.READ | registry.WOW64_64KEY},
		{registry.LOCAL_MACHINE, registry.READ | registry.WOW64_32KEY},
		{registry.CURRENT_USER, registry.READ},
	}
	const uninstSub = `Software\Microsoft\Windows\CurrentVersion\Uninstall`
	for _, ks := range keys {
		k, err := registry.OpenKey(ks.root, uninstSub, ks.access)
		if err != nil {
			if errors.Is(err, registry.ErrNotExist) {
				continue
			}
			return nil, err
		}
		names, err := k.ReadSubKeyNames(-1)
		_ = k.Close()
		if err != nil {
			continue
		}
		for _, sub := range names {
			if !strings.Contains(strings.ToLower(sub), "voicemeeter") && !strings.Contains(strings.ToLower(sub), "vb:") {
				continue
			}
			sk, err := registry.OpenKey(ks.root, uninstSub+`\`+sub, ks.access)
			if err != nil {
				continue
			}
			for _, valName := range []string{"InstallLocation", "UninstallString", "DisplayIcon"} {
				v, _, err := sk.GetStringValue(valName)
				if err == nil && v != "" {
					exe, _ := startup.SplitCommandLine(v)
					if strings.HasSuffix(strings.ToLower(exe), ".exe") {
						dirs = append(dirs, filepath.Dir(exe))
					} else if strings.Contains(v, `\`) {
						dirs = append(dirs, strings.Trim(v, `"`))
					}
				}
			}
			_ = sk.Close()
		}
	}
	return dirs, nil
}
