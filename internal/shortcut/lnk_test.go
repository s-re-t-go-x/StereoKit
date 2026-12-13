package shortcut

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"stereo-kit/internal/comthread"
)

func TestExtractUserDataDir(t *testing.T) {
	cases := []struct {
		args string
		want string
	}{
		{`--user-data-dir="C:\Portable\User Data" --no-first-run`, `C:\Portable\User Data`},
		{`--user-data-dir=D:\Data\Chrome --profile-directory=Default`, `D:\Data\Chrome`},
		{`--profile-directory=Profile-Stereo01`, ``},
		{`--USER-DATA-DIR "E:\My Profile"`, `E:\My Profile`},
	}
	for _, tc := range cases {
		if got := ExtractUserDataDir(tc.args); got != tc.want {
			t.Errorf("ExtractUserDataDir(%q) = %q, want %q", tc.args, got, tc.want)
		}
	}
}

func TestShellLinkRoundTrip(t *testing.T) {
	sta, err := comthread.NewSTA()
	if err != nil {
		t.Fatalf("NewSTA: %v", err)
	}
	defer sta.Close()

	dir := t.TempDir()
	target := filepath.Join(dir, "voicemeeterpro_x64.exe")
	if err := os.WriteFile(target, []byte("stub"), 0o644); err != nil {
		t.Fatal(err)
	}
	lnkPath := filepath.Join(dir, "VoiceMeeter Banana.lnk")

	sl := &Win32ShellLink{STA: sta}
	want := LinkInfo{
		TargetPath: target,
		Arguments:  `-h --user-data-dir="C:\Temp\Browser Data"`,
		WorkingDir: dir,
		ShowCmd:    SWShowMinNoActive,
	}
	if err := sl.WriteLink(lnkPath, want); err != nil {
		t.Fatalf("WriteLink: %v", err)
	}
	got, err := sl.ReadLink(lnkPath)
	if err != nil {
		t.Fatalf("ReadLink: %v", err)
	}
	gotInfo, err := os.Stat(got.TargetPath)
	if err != nil {
		t.Fatalf("Stat(got.TargetPath=%q): %v", got.TargetPath, err)
	}
	wantInfo, err := os.Stat(target)
	if err != nil {
		t.Fatalf("Stat(target=%q): %v", target, err)
	}
	if !os.SameFile(gotInfo, wantInfo) {
		t.Fatalf("TargetPath %q does not refer to %q", got.TargetPath, target)
	}
	gotEval, errGot := filepath.EvalSymlinks(got.TargetPath)
	wantEval, errWant := filepath.EvalSymlinks(target)
	if errGot != nil || errWant != nil || !strings.EqualFold(gotEval, wantEval) {
		t.Fatalf("EvalSymlinks mismatch: got (%q, %v), want (%q, %v)", gotEval, errGot, wantEval, errWant)
	}
	if got.Arguments != want.Arguments {
		t.Fatalf("Arguments = %q, want %q", got.Arguments, want.Arguments)
	}
	if got.ShowCmd != SWShowMinNoActive {
		t.Fatalf("ShowCmd = %d, want %d", got.ShowCmd, SWShowMinNoActive)
	}
	if got.UserDataDirArg != `C:\Temp\Browser Data` {
		t.Fatalf("UserDataDirArg = %q", got.UserDataDirArg)
	}
}
