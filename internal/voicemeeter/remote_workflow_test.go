package voicemeeter

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

type fakeRemote struct {
	params    map[string]float32
	loads     []string
	failUntil int
	loadCount int
	shutdowns int
}

func (f *fakeRemote) Login() error                     { return nil }
func (f *fakeRemote) Logout()                          {}
func (f *fakeRemote) IsParametersDirty() (bool, error) { return false, nil }
func (f *fakeRemote) SetFloat(p string, v float32) error {
	if p == "Command.Shutdown" {
		f.shutdowns++
	}
	if f.params == nil {
		f.params = map[string]float32{}
	}
	f.params[p] = v
	return nil
}
func (f *fakeRemote) SetStringW(p, v string) error {
	if p == "Command.Load" {
		f.loads = append(f.loads, v)
		f.loadCount++
	}
	return nil
}
func (f *fakeRemote) GetFloat(p string) (float32, error) {
	if f.loadCount < f.failUntil {
		return 99, nil
	}
	return f.params[p], nil
}
func (f *fakeRemote) ShowWindow() error { return nil }
func (f *fakeRemote) Shutdown() error   { f.shutdowns++; return nil }
func (f *fakeRemote) Restart() error    { return nil }
func (f *fakeRemote) LoadAndVerify(xmlPath string, expected map[string]float32, timeout time.Duration) error {
	return LoadAndVerifyWithClient(f, xmlPath, expected, timeout, 10*time.Millisecond)
}

type fakeRegWriter struct {
	lastPath string
}

func (f *fakeRegWriter) SetBananaStartupAndDefaults(xmlAbsPath string) error {
	f.lastPath = xmlAbsPath
	return nil
}

func TestLoadAndVerifyRetriesAndWorkflow(t *testing.T) {
	spec := DefaultStereoConfigSpec(
		PhysicalOutputSelection{EndpointID: "a1", FriendlyName: "Headphones", MMEName: "Headphones"},
		`C:\Docs\Voicemeeter`,
		time.Date(2026, 12, 9, 17, 0, 0, 0, time.Local),
	)
	expected := ExpectedRemoteParams(spec)

	fr := &fakeRemote{
		params:    expected,
		failUntil: 2, // first attempt mismatches, second succeeds
	}
	reg := &fakeRegWriter{}
	ed := EditionState{BananaInstalled: true, BananaRunning: true, BananaExe: `C:\Program Files (x86)\VB\Voicemeeter\voicemeeterpro_x64.exe`}

	docsDir := t.TempDir()
	written, err := ApplyStereoConfig(WorkflowDeps{Remote: fr, Registry: reg}, ed, docsDir, spec)
	if err != nil {
		t.Fatalf("ApplyStereoConfig: %v", err)
	}
	if reg.lastPath != written || len(fr.loads) != 2 {
		t.Fatalf("unexpected reg=%q loads=%v", reg.lastPath, fr.loads)
	}
}

func TestApplyExternalXMLVBANHashBinding(t *testing.T) {
	xmlPath := filepath.Join(t.TempDir(), "ext.xml")
	content := []byte(`<VBAudioVoicemeeterSettings>
  <VoiceMeeterParameters><Strip index='1' mute='1' gain='0.00' /></VoiceMeeterParameters>
  <VBAN status='1' ip='192.168.1.10' port='6980' />
</VBAudioVoicemeeterSettings>`)
	if err := os.WriteFile(xmlPath, content, 0o644); err != nil {
		t.Fatal(err)
	}

	ed := EditionState{BananaInstalled: true, BananaRunning: true}
	fr := &fakeRemote{params: map[string]float32{"Strip[0].Mute": 1, "Strip[0].Gain": 0}}
	reg := &fakeRegWriter{}

	// Unconfirmed / mismatched SHA must fail (SEC-03).
	if _, err := ApplyExternalXML(WorkflowDeps{Remote: fr, Registry: reg}, ed, xmlPath, "wrong-sha"); err == nil {
		t.Fatal("expected SEC-03 error on unconfirmed VBAN hash")
	}

	prev, err := LoadAndParseXML(xmlPath)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := ApplyExternalXML(WorkflowDeps{Remote: fr, Registry: reg}, ed, xmlPath, prev.SHA256); err != nil {
		t.Fatalf("confirmed ApplyExternalXML failed: %v", err)
	}
}

type restartMockRemote struct {
	restarted bool
	loggedOut bool
	loads     int
	params    map[string]float32
}

func (r *restartMockRemote) Login() error                     { return nil }
func (r *restartMockRemote) Logout()                          { r.loggedOut = true }
func (r *restartMockRemote) IsParametersDirty() (bool, error) { return false, nil }
func (r *restartMockRemote) SetFloat(string, float32) error   { return nil }
func (r *restartMockRemote) SetStringW(p, v string) error     { return nil }
func (r *restartMockRemote) GetFloat(p string) (float32, error) {
	if !r.restarted {
		return 99, nil
	}
	return r.params[p], nil
}
func (r *restartMockRemote) ShowWindow() error { return nil }
func (r *restartMockRemote) Shutdown() error   { return nil }
func (r *restartMockRemote) Restart() error    { return nil }
func (r *restartMockRemote) LoadAndVerify(xmlPath string, expected map[string]float32, timeout time.Duration) error {
	r.loads++
	if !r.restarted {
		return os.ErrDeadlineExceeded
	}
	return LoadAndVerifyWithClient(r, xmlPath, expected, timeout, 10*time.Millisecond)
}

type countingRegWriter struct {
	count    int
	lastPath string
}

func (w *countingRegWriter) SetBananaStartupAndDefaults(xmlAbsPath string) error {
	w.count++
	w.lastPath = xmlAbsPath
	return nil
}

func TestApplyStereoConfigRestartFallbackWhenHotLoadFails(t *testing.T) {
	spec := DefaultStereoConfigSpec(
		PhysicalOutputSelection{EndpointID: "a1", FriendlyName: "Headphones", MMEName: "Headphones"},
		`C:\Docs\Voicemeeter`,
		time.Date(2026, 12, 10, 14, 0, 0, 0, time.Local),
	)
	expected := ExpectedRemoteParams(spec)

	rm := &restartMockRemote{params: expected}
	reg := &countingRegWriter{}
	stopped := false
	launched := false
	ed := EditionState{
		BananaInstalled: true,
		BananaRunning:   true,
		BananaExe:       `C:\Program Files (x86)\VB\Voicemeeter\voicemeeterpro_x64.exe`,
	}

	deps := WorkflowDeps{
		Remote:   rm,
		Registry: reg,
		StopBanana: func() error {
			stopped = true
			return nil
		},
		LaunchBanana: func(exe string, hidden bool) error {
			if !stopped {
				t.Fatal("expected StopBanana before LaunchBanana")
			}
			launched = true
			rm.restarted = true
			return nil
		},
		WaitRunning: func(time.Duration) bool { return launched },
	}

	written, err := ApplyStereoConfig(deps, ed, t.TempDir(), spec)
	if err != nil {
		t.Fatalf("ApplyStereoConfig with restart fallback failed: %v", err)
	}
	if !stopped || !launched || !rm.loggedOut {
		t.Fatalf("expected stop+logout+relaunch, got stopped=%v launched=%v loggedOut=%v", stopped, launched, rm.loggedOut)
	}
	if reg.count != 2 || reg.lastPath != written {
		t.Fatalf("expected registry written twice (before and after stop), got count=%d lastPath=%q", reg.count, reg.lastPath)
	}
	if rm.loads != 2 {
		t.Fatalf("expected 2 LoadAndVerify calls (hot fail + post-restart pass), got %d", rm.loads)
	}
}
