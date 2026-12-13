package voicemeeter

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
	"unicode/utf16"

	"stereo-kit/internal/startup"
)

func TestEditionStatePotatoSafeLock(t *testing.T) {
	if (EditionState{PotatoRunning: true}).PotatoSafeLock() != true {
		t.Fatal("PotatoRunning must trigger PotatoSafeLock")
	}
	if (EditionState{PotatoAutostart: true}).PotatoSafeLock() != true {
		t.Fatal("PotatoAutostart must trigger PotatoSafeLock")
	}
	if (EditionState{ProbeError: os.ErrPermission}).PotatoSafeLock() != true {
		t.Fatal("ProbeError must Fail-Closed trigger PotatoSafeLock")
	}
	diskOnly := EditionState{PotatoInstalled: true}
	if diskOnly.PotatoSafeLock() || !diskOnly.PotatoDiskOnly() {
		t.Fatalf("unexpected PotatoDiskOnly state: %+v", diskOnly)
	}

	probe := EditionProbe{
		FileExists: func(p string) bool { return strings.HasSuffix(strings.ToLower(p), "voicemeeterpro_x64.exe") },
		GlobFiles:  func(string) ([]string, error) { return []string{`C:\Docs\Voicemeeter\Voicemeeter8_1.xml`}, nil },
		FindRunning: func(...string) ([]ProcessMatch, error) {
			return []ProcessMatch{{PID: 100, ExePath: `C:\Program Files (x86)\VB\Voicemeeter\voicemeeterpro_x64.exe`}}, nil
		},
		VMDocumentsDir:  `C:\Docs\Voicemeeter`,
		StartupSnapshot: startup.AutostartState{PotatoEntries: []startup.Entry{{Edition: "potato", ApprovedDisabled: false}}},
	}
	st := DetectEditions(probe)
	if !st.BananaInstalled || !st.BananaRunning || !st.PotatoAutostart || !st.PotatoConfig || !st.PotatoSafeLock() {
		t.Fatalf("unexpected DetectEditions result: %+v", st)
	}
}

func TestTruncateMMENameAndBuilderRoundTrip(t *testing.T) {
	cable := "CABLE Output (VB-Audio Virtual Cable)"
	trunc := TruncateMMEName(cable)
	if len(utf16.Encode([]rune(trunc))) != 31 {
		t.Fatalf("expected 31 UTF-16 code units, got %d (%q)", len(utf16.Encode([]rune(trunc))), trunc)
	}
	if trunc != "CABLE Output (VB-Audio Virtual " {
		t.Fatalf("unexpected MME truncation: %q", trunc)
	}

	a1 := PhysicalOutputSelection{
		EndpointID:   "{0.0.0.00000000}.{11111111-1111-1111-1111-111111111111}",
		FriendlyName: "Speakers (High Definition Audio Device Long Name)",
		MMEName:      TruncateMMEName("Speakers (High Definition Audio Device Long Name)"),
		Source:       "pre_captured",
	}
	now := time.Date(2026, 12, 9, 16, 10, 33, 0, time.Local)
	spec := DefaultStereoConfigSpec(a1, `C:\Users\Test\Documents\Voicemeeter`, now)
	if !spec.Strips[0].Mute || spec.Strips[0].A1 || spec.Strips[0].DeviceName != "" {
		t.Fatalf("Strip 1 must be empty & muted: %+v", spec.Strips[0])
	}

	dir := t.TempDir()
	path, xmlData, err := WriteStereoXML(dir, spec)
	if err != nil {
		t.Fatalf("WriteStereoXML: %v", err)
	}
	if filepath.Base(path) != "立体音_20261209161033.xml" {
		t.Fatalf("unexpected xml filename: %s", path)
	}
	prev, err := ParseXMLBytes(path, xmlData)
	if err != nil {
		t.Fatalf("ParseXMLBytes: %v", err)
	}
	if prev.OutputA1 != a1.MMEName || prev.OutputType != "MME" {
		t.Fatalf("unexpected OutputA1 parsed: %q (%s)", prev.OutputA1, prev.OutputType)
	}
	if prev.RecordDir != `C:\Users\Test\Documents\Voicemeeter` {
		t.Fatalf("unexpected RecordDir: %q", prev.RecordDir)
	}
	if prev.Strips[0].DeviceName != "" || !prev.Strips[0].Mute {
		t.Fatalf("unexpected Strip 1: %+v", prev.Strips[0])
	}
	if prev.Strips[1].PanX != -0.5 || !prev.Strips[1].A1 || prev.Strips[1].B1 || prev.Strips[1].DriverType != "MME" {
		t.Fatalf("unexpected Strip 2: %+v", prev.Strips[1])
	}
	if prev.Strips[2].PanX != 0.5 || !prev.Strips[2].A1 || prev.Strips[2].B2 || prev.Strips[2].DriverType != "MME" {
		t.Fatalf("unexpected Strip 3: %+v", prev.Strips[2])
	}
	if prev.Strips[3].PanX != -0.5 || prev.Strips[3].PanY != 0.5 || !prev.Strips[3].A1 || !prev.Strips[3].B1 {
		t.Fatalf("unexpected Strip 4: %+v", prev.Strips[3])
	}
	if prev.Strips[4].PanX != 0.5 || prev.Strips[4].PanY != 0.5 || !prev.Strips[4].A1 || !prev.Strips[4].B2 {
		t.Fatalf("unexpected Strip 5: %+v", prev.Strips[4])
	}
	if prev.BusGainDB[0] != 0 {
		t.Fatalf("expected Bus 1 gain 0.00, got %v", prev.BusGainDB[0])
	}
}

func TestXMLSecurityLinearTimeAndVBANAndRealFixture(t *testing.T) {
	// Test real Banana Save Settings XML fixture (D6) parses accurately and ignores VoiceMeeterBUSEQ.
	fixture, err := LoadAndParseXML(filepath.Join("testdata", "banana_sample_real.xml"))
	if err != nil {
		t.Fatalf("LoadAndParseXML real fixture: %v", err)
	}
	if fixture.Strips[0].DeviceName != "" || !fixture.Strips[0].Mute {
		t.Fatalf("Strip 1 expected empty & muted, got %+v", fixture.Strips[0])
	}
	if fixture.Strips[1].DriverType != "KS" || fixture.Strips[1].PanX != -0.5 || !fixture.Strips[1].A1 {
		t.Fatalf("Strip 2 mismatch: %+v", fixture.Strips[1])
	}
	if fixture.Strips[2].PanX != 0.5 || !fixture.Strips[2].A1 {
		t.Fatalf("Strip 3 mismatch: %+v", fixture.Strips[2])
	}
	if !fixture.Strips[3].A1 || !fixture.Strips[3].B1 || !fixture.Strips[4].A1 || !fixture.Strips[4].B2 {
		t.Fatalf("Strip 4/5 routing mismatch: s4=%+v s5=%+v", fixture.Strips[3], fixture.Strips[4])
	}
	if fixture.OutputA1 != "SteelSeries Sonar - Gaming (Ste" || fixture.OutputType != "MME" {
		t.Fatalf("OutputA1 mismatch: %q (%s)", fixture.OutputA1, fixture.OutputType)
	}
	if fixture.BusGainDB[0] != -22.46 {
		t.Fatalf("Bus[0] gain expected -22.46 (must not be overwritten by VoiceMeeterBUSEQ 0.00), got %v", fixture.BusGainDB[0])
	}
	if fixture.RecordDir != `C:\Users\Example\Documents\Voicemeeter` {
		t.Fatalf("RecordDir mismatch: %q", fixture.RecordDir)
	}
	if len(fixture.VBANRisks) != 0 {
		t.Fatalf("expected 0 VBAN risks when status='0', got %+v", fixture.VBANRisks)
	}

	// Test VBAN risk extraction & control char sanitization (including VBANFrameOut).
	vbanXML := `<VBAudioVoicemeeterSettings>
  <VoiceMeeterParameters><Strip index='1' mute='1' /></VoiceMeeterParameters>
  <VBANStreamOut status='1' ip='192.168.1.50` + "\x07\n" + `' port='6980' />
  <VBANFrameOut status='1' ip='10.0.0.5' port='6990' />
</VBAudioVoicemeeterSettings>`
	prev, err := ParseXMLBytes("vban.xml", []byte(vbanXML))
	if err != nil {
		t.Fatalf("ParseXMLBytes vban: %v", err)
	}
	if len(prev.VBANRisks) != 2 || prev.VBANRisks[0].SanitizedHost != "192.168.1.50" || prev.SHA256 == "" {
		t.Fatalf("unexpected VBAN risks: %+v sha=%q", prev.VBANRisks, prev.SHA256)
	}

	// Duplicate status='0' after status='1' must NOT suppress VBAN risk detection.
	dupVbanXML := `<VBAudioVoicemeeterSettings>
  <VoiceMeeterParameters><Strip index='1' mute='1' /></VoiceMeeterParameters>
  <VBANStreamOut status='1' status='0' ip='10.0.0.1' port='6980' />
</VBAudioVoicemeeterSettings>`
	dupPrev, err := ParseXMLBytes("dup-vban.xml", []byte(dupVbanXML))
	if err != nil {
		t.Fatalf("ParseXMLBytes dup-vban: %v", err)
	}
	if len(dupPrev.VBANRisks) != 1 || dupPrev.VBANRisks[0].RawStatus != "1" || dupPrev.VBANRisks[0].SanitizedHost != "10.0.0.1" {
		t.Fatalf("expected duplicate status bypass to be detected, got %+v", dupPrev.VBANRisks)
	}

	// Test >8 MiB rejection.
	if _, err := ParseXMLBytes("huge.xml", make([]byte, MaxXMLBytes+1)); err == nil {
		t.Fatal("expected error for > 8 MiB XML")
	}

	// Test 1 MiB malformed long attribute completes in linear time (< 200ms).
	malformed := `<VBAudioVoicemeeterSettings><VoiceMeeterParameters><Strip index='1' mute='1' junk='` +
		strings.Repeat("a", 1024*1024) + `' /></VoiceMeeterParameters></VBAudioVoicemeeterSettings>`
	start := time.Now()
	if _, err := ParseXMLBytes("malformed.xml", []byte(malformed)); err != nil {
		t.Fatalf("malformed linear parse failed: %v", err)
	}
	if elapsed := time.Since(start); elapsed > 200*time.Millisecond {
		t.Fatalf("1 MiB XML scan took too long: %v", elapsed)
	}
}

func TestReadXMLBoundedRejectsOversize(t *testing.T) {
	bigPath := filepath.Join(t.TempDir(), "oversize.xml")
	f, err := os.Create(bigPath)
	if err != nil {
		t.Fatal(err)
	}
	if err := f.Truncate(MaxXMLBytes + 1); err != nil {
		f.Close()
		t.Fatal(err)
	}
	_ = f.Close()

	if _, err := readXMLBounded(bigPath); err == nil || !strings.Contains(err.Error(), "XML 文件过大") {
		t.Fatalf("expected oversize error from readXMLBounded, got %v", err)
	}
	if _, err := LoadAndParseXML(bigPath); err == nil || !strings.Contains(err.Error(), "XML 文件过大") {
		t.Fatalf("expected oversize error from LoadAndParseXML, got %v", err)
	}
}
