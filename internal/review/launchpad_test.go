package review

import (
	"os"
	"path/filepath"
	"testing"
)

func TestBuildLaunchSpecs(t *testing.T) {
	items := DefaultReviewItems()
	if len(items) != 6 {
		t.Fatalf("expected 6 review items, got %d", len(items))
	}

	ctx := LaunchContext{
		BananaExe:      `C:\Program Files (x86)\VB\Voicemeeter\voicemeeterpro_x64.exe`,
		VMDocumentsDir: `C:\Users\Test\Documents\Voicemeeter`,
		ProfileDir:     `C:\Users\Test\AppData\Local\Google\Chrome\User Data`,
	}

	vm, err := BuildLaunchSpec(ItemVMWindow, ctx)
	if err != nil || vm.Target != ctx.BananaExe || len(vm.Args) != 0 {
		t.Fatalf("unexpected vm launch spec (must not pass -h): %+v err=%v", vm, err)
	}

	pb, err := BuildLaunchSpec(ItemSoundPlayback, ctx)
	if err != nil || pb.Target != "control.exe" || pb.Args[0] != "mmsys.cpl,,0" {
		t.Fatalf("unexpected playback spec: %+v err=%v", pb, err)
	}

	rec, err := BuildLaunchSpec(ItemSoundRecording, ctx)
	if err != nil || rec.Args[0] != "mmsys.cpl,,1" {
		t.Fatalf("unexpected recording spec: %+v err=%v", rec, err)
	}

	apps, err := BuildLaunchSpec(ItemAppsVolume, ctx)
	if err != nil || apps.Kind != "shell" || apps.Target != "ms-settings:apps-volume" {
		t.Fatalf("unexpected apps spec: %+v err=%v", apps, err)
	}

	st, err := BuildLaunchSpec(ItemStartupApps, ctx)
	if err != nil || len(st.Extra) != 2 {
		t.Fatalf("unexpected startup spec: %+v err=%v", st, err)
	}

	dirs, err := BuildLaunchSpec(ItemOutputDirs, ctx)
	if err != nil || len(dirs.Extra) != 2 {
		t.Fatalf("unexpected dirs spec: %+v err=%v", dirs, err)
	}
}

func TestResolveSystemExeWithoutPATH(t *testing.T) {
	t.Setenv("PATH", "")
	for _, exe := range []string{"explorer.exe", "control.exe"} {
		resolved := resolveSystemExe(exe)
		if !filepath.IsAbs(resolved) {
			t.Fatalf("expected absolute path for %s when PATH is empty, got %q", exe, resolved)
		}
		if info, err := os.Stat(resolved); err != nil || info.IsDir() {
			t.Fatalf("expected %q to exist on disk: err=%v", resolved, err)
		}
	}
}

func TestOpenFolderValidation(t *testing.T) {
	file := filepath.Join(t.TempDir(), "not-a-dir.txt")
	if err := os.WriteFile(file, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	for _, bad := range []string{"", "   ", "/e,calc", "-flag", file, filepath.Join(t.TempDir(), "missing")} {
		if err := OpenFolder(bad); err == nil {
			t.Fatalf("expected OpenFolder(%q) to fail", bad)
		}
	}
}
