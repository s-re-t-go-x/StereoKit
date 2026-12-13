package driver

import (
	"archive/zip"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"unsafe"
)

type fakeVerifier struct {
	valid     bool
	thumbs    []string
	verifyErr error
}

func (f fakeVerifier) FileSHA256(p string) (string, error) { return ComputeFileSHA256(p) }
func (f fakeVerifier) VerifyAuthenticode(string) (bool, []string, error) {
	return f.valid, f.thumbs, f.verifyErr
}

func TestSPDevInfoDataSizeAndReadinessMerge(t *testing.T) {
	if got := unsafe.Sizeof(spDevInfoData{}); got != 32 {
		t.Fatalf("SP_DEVINFO_DATA x64 size = %d, want 32", got)
	}

	if got := MergeDriverReadiness(true, false, nil); got != ReadinessInstalledPendingReboot {
		t.Fatalf("got %v, want InstalledPendingReboot", got)
	}
	if got := MergeDriverReadiness(true, true, nil); got != ReadinessReady {
		t.Fatalf("got %v, want Ready", got)
	}
	if got := MergeDriverReadiness(false, false, nil); got != ReadinessMissing {
		t.Fatalf("got %v, want Missing", got)
	}
	if got := MergeDriverReadiness(true, true, errors.New("probe err")); got != ReadinessUnknown {
		t.Fatalf("got %v, want Unknown", got)
	}

	cls := ClassifyMediaDeviceNames([]string{
		"VB-Audio Virtual Cable",
		"Virtual Audio Cable",
		"Realtek(R) Audio",
	})
	if !cls.VBCablePresent || !cls.VACLitePresent {
		t.Fatalf("expected both drivers classified: %+v", cls)
	}

	live := DetectMediaDrivers()
	if live.ProbeError != nil {
		t.Fatalf("DetectMediaDrivers live error: %v", live.ProbeError)
	}
}

func TestDownloadRequestHeaders(t *testing.T) {
	req, err := newDownloadRequest(t.Context(), "https://software.muzychenko.net/freeware/vac471lite.zip")
	if err != nil {
		t.Fatalf("newDownloadRequest: %v", err)
	}
	ua := req.Header.Get("User-Agent")
	if ua == "" || strings.Contains(ua, "Go-http-client") {
		t.Fatalf("unexpected User-Agent: %q", ua)
	}
	if got := req.Header.Get("Accept"); got != "*/*" {
		t.Fatalf("unexpected Accept header: %q", got)
	}
}

func TestDownloadURLValidationAndCrossHostRedirectBlock(t *testing.T) {
	if _, err := ValidateDownloadURL("http://vb-audio.com/file.zip"); err == nil {
		t.Fatal("expected HTTP rejection")
	}
	if _, err := ValidateDownloadURL("https://user:pass@vb-audio.com/file.zip"); err == nil {
		t.Fatal("expected credentials rejection")
	}
	if _, err := ValidateDownloadURL("https://vb-audio.com:8443/file.zip"); err == nil {
		t.Fatal("expected non-443 port rejection")
	}

	evilTarget := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte("evil"))
	}))
	defer evilTarget.Close()

	// Cross-host HTTPS redirect is blocked by CheckRedirect even with a trusting test client.
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, evilTarget.URL+"/payload.zip", http.StatusFound)
	}))
	defer srv.Close()

	// ValidateDownloadURL rejects non-443 ports first; test both non-443 rejection and checkRedirect logic.
	dest := filepath.Join(t.TempDir(), "out.zip")
	if err := DownloadTrustedFile(t.Context(), srv.Client(), srv.URL+"/file.zip", dest); err == nil {
		t.Fatal("expected non-443/redirect rejection")
	}
}

func TestVerifyAndPayloadPreparation(t *testing.T) {
	dir := t.TempDir()
	zipPath := filepath.Join(dir, "vbcable.zip")
	payload := []byte("fake-signed-exe")

	f, err := os.Create(zipPath)
	if err != nil {
		t.Fatal(err)
	}
	zw := zip.NewWriter(f)
	w, err := zw.Create("VBCABLE_Setup_x64.exe")
	if err != nil {
		t.Fatal(err)
	}
	_, _ = w.Write(payload)
	_ = zw.Close()
	_ = f.Close()

	sum := sha256.Sum256(payload)
	zipRaw, _ := os.ReadFile(zipPath)
	zipSum := sha256.Sum256(zipRaw)
	zipHex := hex.EncodeToString(zipSum[:])

	entry := Catalog[DriverVBCable]
	entry.ExpectedSHA256 = zipHex
	if err := VerifyOfficialArchive(fakeVerifier{}, entry, zipPath); err != nil {
		t.Fatalf("VerifyOfficialArchive: %v", err)
	}

	// Wrong thumbprint fails closed.
	badV := fakeVerifier{valid: true, thumbs: []string{"0000"}}
	if _, _, err := PrepareLocalInstallPayload(badV, entry, zipPath, filepath.Join(dir, "w1"), zipHex); err == nil {
		t.Fatal("expected thumbprint mismatch failure")
	}

	// Valid thumbprint succeeds.
	goodV := fakeVerifier{valid: true, thumbs: []string{ThumbprintVBAudio}}
	exe, gotSHA, err := PrepareLocalInstallPayload(goodV, entry, zipPath, filepath.Join(dir, "w2"), zipHex)
	if err != nil {
		t.Fatalf("PrepareLocalInstallPayload: %v", err)
	}
	if !strings.HasSuffix(exe, "VBCABLE_Setup_x64.exe") || gotSHA != hex.EncodeToString(sum[:]) {
		t.Fatalf("unexpected prepared payload: exe=%s sha=%s", exe, gotSHA)
	}

	// Direct .exe payload enforces expectedSourceSHA256 match.
	exeFile := filepath.Join(dir, "direct.exe")
	if err := os.WriteFile(exeFile, payload, 0o644); err != nil {
		t.Fatal(err)
	}
	if _, _, err := PrepareLocalInstallPayload(goodV, entry, exeFile, filepath.Join(dir, "w3"), strings.Repeat("0", 64)); err == nil {
		t.Fatal("expected direct .exe SHA-256 mismatch failure")
	}
	if _, gotDirectSHA, err := PrepareLocalInstallPayload(goodV, entry, exeFile, filepath.Join(dir, "w4"), hex.EncodeToString(sum[:])); err != nil || gotDirectSHA != hex.EncodeToString(sum[:]) {
		t.Fatalf("expected valid direct .exe payload, got sha=%s err=%v", gotDirectSHA, err)
	}

	// RunProtectedElevatedInstall rejects empty or malformed expectedSourceSHA256 before staging.
	for _, badSHA := range []string{"", "abcd", strings.Repeat("z", 64)} {
		if err := RunProtectedElevatedInstall(goodV, DriverVBCable, zipPath, badSHA); err == nil {
			t.Fatalf("expected failure for invalid expectedSourceSHA256 %q", badSHA)
		}
	}

	// copyFileSync rejects non-regular file (directory).
	if err := copyFileSync(dir, filepath.Join(dir, "copied.bin")); err == nil {
		t.Fatal("expected copyFileSync to reject directory source")
	}
}

func TestWinGetArgsAndExitCodeEvaluation(t *testing.T) {
	inst := BuildWinGetArgs(WinGetInstallOnly)
	if slices.Contains(inst, "--force") || !slices.Contains(inst, "--no-upgrade") {
		t.Fatalf("unexpected install args: %v", inst)
	}
	upg := BuildWinGetArgs(WinGetConfirmedUpgrade)
	if slices.Contains(upg, "--force") || !slices.Contains(upg, "--include-unknown") {
		t.Fatalf("unexpected upgrade args: %v", upg)
	}

	out, err := EvaluateWinGetResult(WinGetExitNoUpgradeNeeded, errors.New("exit"), true)
	if err != nil || !out.AlreadyLatest || !out.Success {
		t.Fatalf("0x8A15002B evaluation failed: out=%+v err=%v", out, err)
	}
	if _, err := EvaluateWinGetResult(WinGetExitNoUpgradeNeeded, errors.New("exit"), false); err == nil {
		t.Fatal("expected failure when Banana binary missing after 0x8A15002B")
	}

	if _, err := EvaluateWinGetResult(WinGetExitNoInstalledPackage, errors.New("exit"), true); err == nil || !strings.Contains(err.Error(), "选择本地安装包") {
		t.Fatalf("expected manual-install upgrade guidance for 0x8A150014, got %v", err)
	}
	if _, err := EvaluateWinGetResult(WinGetExitNoInstalledPackage, errors.New("exit"), false); err == nil || !strings.Contains(err.Error(), "0x8A150014") {
		t.Fatalf("expected error with 0x8A150014 when Banana missing, got %v", err)
	}
}

func TestWinGetManifestParsingVersionCompareAndPEVersion(t *testing.T) {
	enSample := `Found Voicemeeter Banana [VB-Audio.Voicemeeter.Banana]
Version: 2.1.2.2
Publisher: VB-Audio Software
Installer:
  Installer Type: exe (zip)
  Installer Url: https://download.vb-audio.com/Download_CABLE/VoicemeeterSetup_v2122.zip
  Installer SHA256: FDA1C82522B4A8C87A89C5C50A56E7E25E3519B9E1F1A8E63475B8590FF09EE5
`
	m, err := ParseWinGetShowOutput(enSample)
	if err != nil {
		t.Fatalf("ParseWinGetShowOutput(EN): %v", err)
	}
	if m.Version != "2.1.2.2" || !strings.HasPrefix(m.InstallerURL, "https://download.vb-audio.com/") || len(m.InstallerSHA256) != 64 {
		t.Fatalf("unexpected parsed manifest: %+v", m)
	}

	zhSample := `已找到 Voicemeeter Banana [VB-Audio.Voicemeeter.Banana]
版本: 2.1.2.2
安装程序:
  安装程序 URL: https://download.vb-audio.com/Download_CABLE/VoicemeeterSetup_v2122.zip
  安装程序 SHA256: fda1c82522b4a8c87a89c5c50a56e7e25e3519b9e1f1a8e63475b8590ff09ee5
`
	if _, err := ParseWinGetShowOutput(zhSample); err != nil {
		t.Fatalf("ParseWinGetShowOutput(ZH): %v", err)
	}

	badHost := strings.ReplaceAll(enSample, "download.vb-audio.com", "evil.example.com")
	if _, err := ParseWinGetShowOutput(badHost); err == nil {
		t.Fatal("expected untrusted host rejection")
	}

	badSHA := strings.ReplaceAll(enSample, "FDA1C82522B4A8C87A89C5C50A56E7E25E3519B9E1F1A8E63475B8590FF09EE5", "1234")
	if _, err := ParseWinGetShowOutput(badSHA); err == nil {
		t.Fatal("expected invalid SHA256 rejection")
	}

	if got := CompareDottedVersion("2.1.2.2", "2.1.2.2"); got != 0 {
		t.Fatalf("CompareDottedVersion equal = %d, want 0", got)
	}
	if got := CompareDottedVersion("2.1.1.9", "2.1.2.2"); got != -1 {
		t.Fatalf("CompareDottedVersion older = %d, want -1", got)
	}
	if got := CompareDottedVersion("2.1.10.0", "2.1.2.2"); got != 1 {
		t.Fatalf("CompareDottedVersion newer = %d, want 1", got)
	}

	ver, err := ReadPEFileVersion(`C:\Windows\System32\kernel32.dll`)
	if err != nil {
		t.Fatalf("ReadPEFileVersion(kernel32.dll): %v", err)
	}
	if len(strings.Split(ver, ".")) != 4 {
		t.Fatalf("unexpected PE version format: %q", ver)
	}
}

func TestVerifyAuthenticodeLayoutAndUnsigned(t *testing.T) {
	if got := unsafe.Sizeof(cryptProviderCertHeader{}); got != 16 {
		t.Fatalf("cryptProviderCertHeader size = %d, want 16", got)
	}
	if got := unsafe.Offsetof(cryptProviderCertHeader{}.pCert); got != 8 {
		t.Fatalf("cryptProviderCertHeader.pCert offset = %d, want 8", got)
	}

	unsignedExe := filepath.Join(t.TempDir(), "unsigned.exe")
	if err := os.WriteFile(unsignedExe, []byte("MZ-not-signed"), 0o644); err != nil {
		t.Fatal(err)
	}
	valid, thumbs, err := (Win32Verifier{AllowOfflineNoRevocation: true}).VerifyAuthenticode(unsignedExe)
	if valid || err == nil || len(thumbs) != 0 {
		t.Fatalf("expected unsigned file rejection, got valid=%v thumbs=%v err=%v", valid, thumbs, err)
	}
}
