package startup

import (
	"errors"
	"strings"
	"testing"

	"stereo-kit/internal/shortcut"
)

type fakeBackend struct {
	hkcuDir    string
	hklmDir    string
	lnks       map[string][]string
	runs       map[string]map[string]string
	approved   map[string]map[string]bool
	writtenRun map[string]string
	probeErr   error
}

func (f *fakeBackend) StartupDirs() (string, string, error) {
	if f.probeErr != nil {
		return "", "", f.probeErr
	}
	return f.hkcuDir, f.hklmDir, nil
}
func (f *fakeBackend) ReadDirLnks(dir string) ([]string, error) { return f.lnks[dir], nil }
func (f *fakeBackend) ReadRunValues(hkcu, wow32 bool) (map[string]string, error) {
	key := "HKLM_64"
	if hkcu && wow32 {
		key = "HKCU_32"
	} else if hkcu {
		key = "HKCU_64"
	} else if wow32 {
		key = "HKLM_32"
	}
	return f.runs[key], nil
}
func (f *fakeBackend) ReadApprovedDisabled(scope string) (map[string]bool, error) {
	if m := f.approved[scope]; m != nil {
		return m, nil
	}
	return map[string]bool{}, nil
}
func (f *fakeBackend) WriteHKCURun(name, cmd string) error {
	if f.writtenRun == nil {
		f.writtenRun = map[string]string{}
	}
	f.writtenRun[name] = cmd
	return nil
}
func (f *fakeBackend) ExpandEnv(s string) string {
	return strings.ReplaceAll(s, "%ProgramFiles(x86)%", `C:\Program Files (x86)`)
}
func (f *fakeBackend) LongPath(s string) string {
	return strings.ReplaceAll(s, `PROGRA~2`, `Program Files (x86)`)
}

type fakeLinks struct {
	items map[string]shortcut.LinkInfo
}

func (f *fakeLinks) ReadLink(p string) (shortcut.LinkInfo, error) {
	v, ok := f.items[p]
	if !ok {
		return shortcut.LinkInfo{}, errors.New("not found")
	}
	return v, nil
}
func (f *fakeLinks) WriteLink(p string, info shortcut.LinkInfo) error {
	f.items[p] = info
	return nil
}

func TestNormalizePath83AndExtendedPrefix(t *testing.T) {
	fb := &fakeBackend{}
	raw := `\\?\C:\PROGRA~2\VB\Voicemeeter\voicemeeterpro_x64.exe`
	got := NormalizeExePathWith(raw, fb.ExpandEnv, fb.LongPath)
	want := `c:\program files (x86)\vb\voicemeeter\voicemeeterpro_x64.exe`
	if got != want {
		t.Fatalf("got %q, want %q", got, want)
	}
}

func TestStartupScanAndGuards(t *testing.T) {
	bananaExe := `C:\Program Files (x86)\VB\Voicemeeter\voicemeeterpro_x64.exe`
	potatoExe := `C:\Program Files (x86)\VB\Voicemeeter\voicemeeter8x64.exe`

	t.Run("disabled_by_windows_blocks_bypass", func(t *testing.T) {
		fb := &fakeBackend{
			runs: map[string]map[string]string{
				"HKCU_64": {"VoiceMeeter": `"` + bananaExe + `"`},
				"HKLM_64": {"Potato": `"` + potatoExe + `"`},
			},
			approved: map[string]map[string]bool{
				"HKCU_Run": {"voicemeeter": true},
			},
		}
		mgr := &Manager{Backend: fb, Links: &fakeLinks{}, Writer: &fakeLinks{}}
		st := mgr.Scan()
		if st.Status != "disabled_by_windows" {
			t.Fatalf("status=%q, want disabled_by_windows", st.Status)
		}
		if len(st.PotatoEntries) != 1 {
			t.Fatalf("expected 1 potato entry, got %d", len(st.PotatoEntries))
		}
		if err := mgr.EnsureBananaHiddenAutostart(bananaExe); err == nil {
			t.Fatal("expected error refusing to bypass Windows StartupApproved disable")
		}
		if len(fb.writtenRun) != 0 {
			t.Fatal("must not write duplicate Run key")
		}
	})

	t.Run("hklm_visible_does_not_escalate", func(t *testing.T) {
		fb := &fakeBackend{
			runs: map[string]map[string]string{
				"HKLM_32": {"VoiceMeeter": `"` + bananaExe + `"`},
			},
		}
		mgr := &Manager{Backend: fb, Links: &fakeLinks{}, Writer: &fakeLinks{}}
		st := mgr.Scan()
		if st.Status != "hklm_visible" {
			t.Fatalf("status=%q, want hklm_visible", st.Status)
		}
		if err := mgr.EnsureBananaHiddenAutostart(bananaExe); err == nil {
			t.Fatal("expected error for hklm_visible")
		}
	})

	t.Run("idempotent_hide_flag_on_hkcu_lnk", func(t *testing.T) {
		lnkPath := `C:\Users\Test\AppData\Roaming\Microsoft\Windows\Start Menu\Programs\Startup\VoiceMeeter.lnk`
		fl := &fakeLinks{items: map[string]shortcut.LinkInfo{
			lnkPath: {TargetPath: `\\?\C:\PROGRA~2\VB\Voicemeeter\voicemeeterpro_x64.exe`, Arguments: ""},
		}}
		fb := &fakeBackend{
			hkcuDir: `C:\Users\Test\AppData\Roaming\Microsoft\Windows\Start Menu\Programs\Startup`,
			lnks:    map[string][]string{`C:\Users\Test\AppData\Roaming\Microsoft\Windows\Start Menu\Programs\Startup`: {lnkPath}},
		}
		mgr := &Manager{Backend: fb, Links: fl, Writer: fl}
		if err := mgr.EnsureBananaHiddenAutostart(bananaExe); err != nil {
			t.Fatalf("EnsureBananaHiddenAutostart: %v", err)
		}
		if !hasHideFlag(fl.items[lnkPath].Arguments) || fl.items[lnkPath].ShowCmd != shortcut.SWShowMinNoActive {
			t.Fatalf("expected -h and ShowCmd=7, got %+v", fl.items[lnkPath])
		}
		st := mgr.Scan()
		if st.Status != "enabled_hidden" {
			t.Fatalf("status=%q, want enabled_hidden", st.Status)
		}
		// Second call is idempotent.
		if err := mgr.EnsureBananaHiddenAutostart(bananaExe); err != nil {
			t.Fatalf("second EnsureBananaHiddenAutostart: %v", err)
		}
	})

	t.Run("probe_error_fail_closed", func(t *testing.T) {
		fb := &fakeBackend{probeErr: errors.New("registry denied")}
		mgr := &Manager{Backend: fb}
		st := mgr.Scan()
		if st.Status != "probe_failed" || st.ProbeError == nil {
			t.Fatalf("expected probe_failed, got %+v", st)
		}
		if err := mgr.EnsureBananaHiddenAutostart(bananaExe); err == nil {
			t.Fatal("expected fail-closed error")
		}
	})
}

func TestStatusLabelChineseMapping(t *testing.T) {
	cases := []struct {
		status  string
		wantSub string
		wantLvl string
	}{
		{"enabled_hidden", "隐藏自启", "ok"},
		{"enabled_visible", "未加 -h", "warn"},
		{"disabled_by_windows", "禁用", "warn"},
		{"hklm_visible", "全局自启", "warn"},
		{"probe_failed", "检测异常", "warn"},
		{"not_configured", "未配置自启", "neutral"},
	}
	for _, tc := range cases {
		lbl, lvl := StatusLabel(tc.status)
		if !strings.Contains(lbl, tc.wantSub) || lvl != tc.wantLvl {
			t.Fatalf("StatusLabel(%q) = (%q, %q), want (%q, %q)", tc.status, lbl, lvl, tc.wantSub, tc.wantLvl)
		}
	}
}
