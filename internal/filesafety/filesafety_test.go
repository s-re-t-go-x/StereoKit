package filesafety

import (
	"archive/zip"
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestWriteFileAtomicAndUniqueAndBackup(t *testing.T) {
	dir := t.TempDir()
	target := filepath.Join(dir, "config.json")

	if err := WriteFileAtomic(target, []byte(`{"v":1}`), 0o644); err != nil {
		t.Fatalf("first WriteFileAtomic: %v", err)
	}
	if err := WriteFileAtomic(target, []byte(`{"v":2}`), 0o644); err != nil {
		t.Fatalf("replace WriteFileAtomic: %v", err)
	}
	got, err := os.ReadFile(target)
	if err != nil || string(got) != `{"v":2}` {
		t.Fatalf("got %q err=%v", got, err)
	}

	p1, err := WriteUniqueFileAtomic(dir, "立体音_20261209120000", ".xml", []byte("one"))
	if err != nil {
		t.Fatalf("first unique: %v", err)
	}
	p2, err := WriteUniqueFileAtomic(dir, "立体音_20261209120000", ".xml", []byte("two"))
	if err != nil {
		t.Fatalf("second unique: %v", err)
	}
	if p1 == p2 {
		t.Fatalf("unique paths collided: %s", p1)
	}
	if b1, _ := os.ReadFile(p1); string(b1) != "one" {
		t.Fatalf("p1 overwritten: %q", b1)
	}

	now := time.Date(2026, 12, 9, 12, 0, 0, 0, time.Local)
	bak1, err := BackupFileNonOverwriting(target, "stereokit", now)
	if err != nil {
		t.Fatalf("bak1: %v", err)
	}
	bak2, err := BackupFileNonOverwriting(target, "stereokit", now)
	if err != nil {
		t.Fatalf("bak2: %v", err)
	}
	if bak1 == bak2 || !strings.HasSuffix(bak1, ".bak") {
		t.Fatalf("unexpected backup names: %s, %s", bak1, bak2)
	}
}

func TestJSONStoreFailClosed(t *testing.T) {
	dir := t.TempDir()
	type sample struct {
		Count int `json:"count"`
	}
	store := &JSONStore[sample]{Path: filepath.Join(dir, "ledger.json")}

	v, err := store.Load()
	if err != nil || v.Count != 0 {
		t.Fatalf("missing load got %+v err=%v", v, err)
	}
	if err := store.Save(sample{Count: 7}); err != nil {
		t.Fatalf("save: %v", err)
	}
	v, err = store.Load()
	if err != nil || v.Count != 7 {
		t.Fatalf("reload got %+v err=%v", v, err)
	}

	if err := os.WriteFile(store.Path, []byte("{corrupt"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := store.Load(); err == nil {
		t.Fatal("expected error on corrupt JSON")
	}
}

func buildTestZip(t *testing.T, entries []struct {
	name string
	body []byte
	mode os.FileMode
}) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "test.zip")
	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	zw := zip.NewWriter(f)
	for _, e := range entries {
		hdr := &zip.FileHeader{Name: e.name, Method: zip.Deflate}
		if e.mode != 0 {
			hdr.SetMode(e.mode)
		}
		w, err := zw.CreateHeader(hdr)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := w.Write(e.body); err != nil {
			t.Fatal(err)
		}
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestExtractZipSafeSecurity(t *testing.T) {
	badCases := []struct {
		name  string
		entry string
		mode  os.FileMode
	}{
		{"zipslip", "../evil.txt", 0},
		{"abs", "/etc/passwd", 0},
		{"drive", "C:/evil.txt", 0},
		{"reserved", "sub/CON.txt", 0},
		{"reserved_space_stem", "sub/CON .txt", 0},
		{"reserved_conin", "CONIN$", 0},
		{"trailing_dot", "sub/bad.", 0},
		{"trailing_space", "sub/bad ", 0},
		{"symlink", "link", os.ModeSymlink | 0o777},
	}
	for _, tc := range badCases {
		t.Run(tc.name, func(t *testing.T) {
			zp := buildTestZip(t, []struct {
				name string
				body []byte
				mode os.FileMode
			}{{tc.entry, []byte("x"), tc.mode}})
			dest := filepath.Join(t.TempDir(), "out")
			if err := ExtractZipSafe(zp, dest, DefaultZipLimits); err == nil {
				t.Fatalf("expected failure for %s", tc.name)
			}
			if _, err := os.Stat(dest); !os.IsNotExist(err) {
				t.Fatalf("dest %s must not exist on rejected zip", dest)
			}
		})
	}

	t.Run("case_duplicate", func(t *testing.T) {
		zp := buildTestZip(t, []struct {
			name string
			body []byte
			mode os.FileMode
		}{
			{"Foo.txt", []byte("a"), 0},
			{"foo.txt", []byte("b"), 0},
		})
		if err := ExtractZipSafe(zp, filepath.Join(t.TempDir(), "out"), DefaultZipLimits); err == nil {
			t.Fatal("expected duplicate case-insensitive path error")
		}
	})

	t.Run("size_limit_actual_bytes", func(t *testing.T) {
		zp := buildTestZip(t, []struct {
			name string
			body []byte
			mode os.FileMode
		}{{"big.bin", bytes.Repeat([]byte("A"), 2048), 0}})
		lim := ZipLimits{MaxEntries: 10, MaxTotalBytes: 1024}
		if err := ExtractZipSafe(zp, filepath.Join(t.TempDir(), "out"), lim); err == nil {
			t.Fatal("expected size limit error")
		}
	})

	t.Run("valid_zip", func(t *testing.T) {
		zp := buildTestZip(t, []struct {
			name string
			body []byte
			mode os.FileMode
		}{{"dir/ok.json", []byte(`{"ok":true}`), 0}})
		dest := filepath.Join(t.TempDir(), "out")
		if err := ExtractZipSafe(zp, dest, DefaultZipLimits); err != nil {
			t.Fatalf("valid zip failed: %v", err)
		}
		got, err := os.ReadFile(filepath.Join(dest, "dir", "ok.json"))
		if err != nil || string(got) != `{"ok":true}` {
			t.Fatalf("unexpected extracted content: %q err=%v", got, err)
		}

		// Re-extracting to existing destDir must fail without removing existing files.
		if err := ExtractZipSafe(zp, dest, DefaultZipLimits); err == nil {
			t.Fatal("expected error when destDir already exists")
		}
		if got2, err := os.ReadFile(filepath.Join(dest, "dir", "ok.json")); err != nil || string(got2) != `{"ok":true}` {
			t.Fatalf("existing destDir contents should remain untouched: %q err=%v", got2, err)
		}
	})
}
