package browser

import (
	"archive/zip"
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"stereo-kit/internal/filesafety"
	"stereo-kit/internal/shortcut"
)

type fakeLinkReader struct {
	info shortcut.LinkInfo
}

func (f fakeLinkReader) ReadLink(string) (shortcut.LinkInfo, error) { return f.info, nil }

func TestCustomBrowserLnkResolutionAndCollisionFreeName(t *testing.T) {
	root := t.TempDir()
	appDir := filepath.Join(root, "CentBrowser", "Application")
	udDir := filepath.Join(root, "CentBrowser", "User Data")
	if err := os.MkdirAll(appDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(udDir, 0o755); err != nil {
		t.Fatal(err)
	}
	exe := filepath.Join(appDir, "chrome.exe")
	if err := os.WriteFile(exe, []byte("exe"), 0o644); err != nil {
		t.Fatal(err)
	}
	lnk := filepath.Join(root, "Cent Browser.lnk")
	_ = os.WriteFile(lnk, []byte("stub"), 0o644)

	// Without shortcut name, generic chrome.exe falls back to "CentBrowser" skipping "Application".
	draftExe, err := ResolveCustomSelection(exe, nil)
	if err != nil {
		t.Fatalf("ResolveCustomSelection exe: %v", err)
	}
	if draftExe.Name != "CentBrowser" || !draftExe.UserDataFound || draftExe.UserDataDir != udDir {
		t.Fatalf("unexpected draft from exe: %+v", draftExe)
	}

	// Via .lnk with LinkReader, extracts shortcut name & --user-data-dir.
	customUD := filepath.Join(root, "CustomUD")
	_ = os.MkdirAll(customUD, 0o755)
	draftLnk, err := ResolveCustomSelection(lnk, fakeLinkReader{info: shortcut.LinkInfo{
		TargetPath:     exe,
		UserDataDirArg: customUD,
	}})
	if err != nil {
		t.Fatalf("ResolveCustomSelection lnk: %v", err)
	}
	if draftLnk.Name != "Cent Browser" || draftLnk.UserDataDir != customUD || !draftLnk.AddedFromLnk {
		t.Fatalf("unexpected draft from lnk: %+v", draftLnk)
	}

	// Deduplication by normalized path.
	reg := &filesafety.JSONStore[BrowserRegistryFile]{Path: filepath.Join(root, "custom_browsers.json")}
	if _, err := AddCustomBrowser(reg, draftLnk); err != nil {
		t.Fatalf("AddCustomBrowser: %v", err)
	}
	if _, err := AddCustomBrowser(reg, draftExe); err == nil {
		t.Fatal("expected duplicate .exe path rejection")
	}
}

func TestBundleImportAutoRouteAndUserDataSubProfilePreservesLocalState(t *testing.T) {
	root := t.TempDir()
	tplRoot := filepath.Join(root, "templates")

	// Build Chrome & Edge templates and export as a bundle ZIP.
	cDir, _, err := InitMasterTemplate(filepath.Join(root, "staging"), "chrome", "Chrome Master", 150, true)
	if err != nil {
		t.Fatal(err)
	}
	eDir, _, err := InitMasterTemplate(filepath.Join(root, "staging"), "edge", "Edge Master", 150, true)
	if err != nil {
		t.Fatal(err)
	}
	bundleZip := filepath.Join(root, "bundle.zip")
	if err := ExportBundleZip(map[string]string{"chrome": cDir, "edge": eDir}, bundleZip); err != nil {
		t.Fatalf("ExportBundleZip: %v", err)
	}

	// Import bundle ZIP -> auto-routes by browser_id.
	imp := ImportTemplateZips([]string{bundleZip}, tplRoot)
	if len(imp.Errors) > 0 || len(imp.Imported) != 2 {
		t.Fatalf("ImportTemplateZips failed: %+v", imp)
	}

	// Reject zip-slip package.
	badZip := filepath.Join(root, "evil.zip")
	f, _ := os.Create(badZip)
	zw := zip.NewWriter(f)
	w, _ := zw.Create("../escape.txt")
	_, _ = w.Write([]byte("x"))
	_ = zw.Close()
	_ = f.Close()
	badRes := ImportTemplateZips([]string{badZip}, tplRoot)
	if len(badRes.Errors) == 0 {
		t.Fatal("expected zip-slip rejection")
	}

	// Prepare a Chrome User Data directory with pre-existing Local State.
	chromeUD := filepath.Join(root, "ChromeUserData")
	_ = os.MkdirAll(chromeUD, 0o755)
	origLocalState := []byte(`{"profile":{"info_cache":{"Default":{"name":"Daily"}}},"custom_key":42}`)
	lsPath := filepath.Join(chromeUD, "Local State")
	_ = os.WriteFile(lsPath, origLocalState, 0o644)

	var chromeTplID string
	for _, m := range imp.Imported {
		if m.BrowserID == "chrome" {
			chromeTplID = m.ID
		}
	}

	ctx := CloneContext{
		Browsers: map[string]BrowserEntry{
			"chrome": {
				ID:                   "chrome",
				DisplayName:          "Google Chrome",
				ShortLabel:           "Chrome",
				ExePath:              `C:\Chrome\chrome.exe`,
				MajorVersion:         150,
				EffectiveUserDataDir: chromeUD,
			},
		},
		TemplatesDir: tplRoot,
	}

	// Default mode MUST NOT modify Local State or generate any .lnk files.
	res, err := ExecuteCloneBatch(ctx, CloneBatchRequest{
		Mode: ModeUserData,
		Items: []BrowserCloneItem{
			{BrowserID: "chrome", Checked: true, Source: SourceImported, TemplateID: chromeTplID, Count: 1},
		},
		SkipExisting: true,
	})
	if err != nil || len(res) != 1 || res[0].Err != nil {
		t.Fatalf("ExecuteCloneBatch userdata: res=%+v err=%v", res, err)
	}
	if res[0].ProfileDirName != "Profile-Stereo01" || res[0].DisplayName != "立体音 01" {
		t.Fatalf("unexpected profile names: %+v", res[0])
	}
	gotLS, _ := os.ReadFile(lsPath)
	if !bytes.Equal(gotLS, origLocalState) {
		t.Fatalf("Local State modified unexpectedly! got=%s", gotLS)
	}
	// Assert no .lnk files anywhere under chromeUD.
	_ = filepath.WalkDir(chromeUD, func(p string, d os.DirEntry, err error) error {
		if strings.HasSuffix(strings.ToLower(p), ".lnk") {
			t.Fatalf("forbidden .lnk file created: %s", p)
		}
		return nil
	})

	// Second run skips existing Profile-Stereo01.
	res2, err := ExecuteCloneBatch(ctx, CloneBatchRequest{
		Mode:         ModeUserData,
		Items:        []BrowserCloneItem{{BrowserID: "chrome", Checked: true, Source: SourceBuiltin, Count: 1}},
		SkipExisting: true,
	})
	if err != nil || len(res2) != 1 || !res2[0].Skipped {
		t.Fatalf("expected SkipExisting on second run, got %+v err=%v", res2, err)
	}

	// Standalone mode cleans client_id and produces no .lnk files.
	standaloneRoot := filepath.Join(root, "StandaloneOut")
	resS, err := ExecuteCloneBatch(ctx, CloneBatchRequest{
		Mode:              ModeStandalone,
		StandaloneRootDir: standaloneRoot,
		CleanClientID:     true,
		SkipExisting:      true,
		Items:             []BrowserCloneItem{{BrowserID: "chrome", Checked: true, Source: SourceImported, TemplateID: chromeTplID, Count: 1}},
	})
	if err != nil || len(resS) != 1 || resS[0].Err != nil {
		t.Fatalf("standalone clone failed: res=%+v err=%v", resS, err)
	}
	if _, err := os.Stat(filepath.Join(resS[0].FullPath, "Local State")); err != nil {
		t.Fatalf("expected standalone Local State: %v", err)
	}
}

func TestOptionalLocalStateMergeAndTrim(t *testing.T) {
	root := t.TempDir()
	ud := filepath.Join(root, "UserData")
	_ = os.MkdirAll(filepath.Join(ud, "Default", "Cache"), 0o755)
	_ = os.WriteFile(filepath.Join(ud, "Default", "Cache", "big.bin"), bytes.Repeat([]byte("X"), 4096), 0o644)
	_ = os.WriteFile(filepath.Join(ud, "Default", "Cookies"), []byte("secret-cookie"), 0o644)
	_ = os.WriteFile(filepath.Join(ud, "Default", "Preferences"), []byte(`{"ok":true}`), 0o644)

	lsPath := filepath.Join(ud, "Local State")
	_ = os.WriteFile(lsPath, []byte(`{"existing_section":{"keep":123}}`), 0o644)

	// Refuses while browser is running.
	if _, err := MergeAudioFlagsIntoLocalState(ud, `C:\chrome.exe`, 150, func(string) (bool, error) {
		return true, nil
	}, time.Now()); err == nil {
		t.Fatal("expected refusal while browser is running")
	}

	// Succeeds when closed, creates .bak, preserves existing_section.
	bak, err := MergeAudioFlagsIntoLocalState(ud, `C:\chrome.exe`, 150, func(string) (bool, error) {
		return false, nil
	}, time.Date(2026, 12, 9, 18, 0, 0, 0, time.Local))
	if err != nil || !strings.HasSuffix(bak, ".bak") {
		t.Fatalf("MergeAudioFlagsIntoLocalState: bak=%s err=%v", bak, err)
	}
	var merged map[string]any
	raw, _ := os.ReadFile(lsPath)
	_ = json.Unmarshal(raw, &merged)
	if merged["existing_section"] == nil {
		t.Fatal("existing_section lost during merge")
	}

	// Trim removes Cache & Cookies while keeping Preferences.
	rep, err := TrimTemplateUserData(ud, TrimOptions{SanitizeIdentity: true})
	if err != nil {
		t.Fatalf("TrimTemplateUserData: %v", err)
	}
	if rep.SavedBytes <= 4096 {
		t.Fatalf("expected >4096 saved bytes, got %+v", rep)
	}
	if _, err := os.Stat(filepath.Join(ud, "Default", "Preferences")); err != nil {
		t.Fatal("Preferences must be preserved")
	}
	if _, err := os.Stat(filepath.Join(ud, "Default", "Cookies")); !os.IsNotExist(err) {
		t.Fatal("Cookies must be removed when SanitizeIdentity=true")
	}
}

func TestDeleteTemplateSafety(t *testing.T) {
	root := t.TempDir()
	tplDir, meta, err := InitMasterTemplate(root, "chrome", "SafeDeleteTpl", 150, true)
	if err != nil {
		t.Fatalf("InitMasterTemplate: %v", err)
	}

	// Reject traversal outside templatesRoot.
	if err := DeleteTemplate(root, "../evil", meta.ID); err == nil {
		t.Fatal("expected traversal rejection on browserID")
	}
	if err := DeleteTemplate(root, "chrome", "../../evil"); err == nil {
		t.Fatal("expected traversal rejection on templateID")
	}

	// Refuse deletion when Chromium runtime lock is present.
	lockPath := filepath.Join(tplDir, "user-data", "SingletonLock")
	if err := os.WriteFile(lockPath, []byte("locked"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := DeleteTemplate(root, "chrome", meta.ID); err == nil {
		t.Fatal("expected refusal when SingletonLock exists")
	}
	_ = os.Remove(lockPath)

	// Succeed once lock is cleared.
	if err := DeleteTemplate(root, "chrome", meta.ID); err != nil {
		t.Fatalf("DeleteTemplate: %v", err)
	}
	if _, err := os.Stat(tplDir); !os.IsNotExist(err) {
		t.Fatalf("expected deleted template dir, stat err=%v", err)
	}
}

func TestTrimTemplateUserDataWhitelist(t *testing.T) {
	mustWrite := func(p string, data []byte) {
		t.Helper()
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, data, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	mustExist := func(p string) {
		t.Helper()
		if _, err := os.Stat(p); err != nil {
			t.Fatalf("expected %s to exist, err=%v", p, err)
		}
	}
	mustNotExist := func(p string) {
		t.Helper()
		if _, err := os.Stat(p); !os.IsNotExist(err) {
			t.Fatalf("expected %s to be removed, stat err=%v", p, err)
		}
	}

	// Case 1: SanitizeIdentity=true, PreserveWidevine=false.
	ud1 := filepath.Join(t.TempDir(), "user-data")
	mustWrite(filepath.Join(ud1, "First Run"), []byte{})
	mustWrite(filepath.Join(ud1, "Local State"), []byte(`{"browser":{}}`))
	mustWrite(filepath.Join(ud1, "Last Version"), []byte("150.0.0.0"))
	mustWrite(filepath.Join(ud1, "chrome_shutdown_ms.txt"), []byte("12"))
	mustWrite(filepath.Join(ud1, "System Profile", "Preferences"), []byte("{}"))
	mustWrite(filepath.Join(ud1, "OriginTrials", "1.0", "manifest.json"), []byte("{}"))
	mustWrite(filepath.Join(ud1, "WidevineCdm", "manifest.json"), []byte("{}"))

	def1 := filepath.Join(ud1, "Default")
	mustWrite(filepath.Join(def1, "Preferences"), []byte(`{"ok":true}`))
	mustWrite(filepath.Join(def1, "Secure Preferences"), []byte(`{"mac":true}`))
	mustWrite(filepath.Join(def1, "Bookmarks"), []byte(`{"roots":{}}`))
	mustWrite(filepath.Join(def1, "Extensions", "ext1", "manifest.json"), []byte(`{"name":"ext1"}`))
	mustWrite(filepath.Join(def1, "Local Extension Settings", "ext1", "000001.ldb"), []byte("ldb"))
	mustWrite(filepath.Join(def1, "Local Extension Settings", "ext1", "LOCK"), []byte{})
	mustWrite(filepath.Join(def1, "Local Extension Settings", "ext1", "LOG"), []byte("log"))
	mustWrite(filepath.Join(def1, "Local Extension Settings", "ext1", "LOG.old"), []byte("old"))
	mustWrite(filepath.Join(def1, "Local Extension Settings", "ext1", "debug.log"), []byte("dlog"))
	mustWrite(filepath.Join(def1, "Local Extension Settings", "ext1", "a.tmp"), []byte("tmp"))
	mustWrite(filepath.Join(def1, "Local Extension Settings", "empty_ext", "LOCK"), []byte{})

	mustWrite(filepath.Join(def1, "IndexedDB", "chrome-extension_abc_0.indexeddb.leveldb", "000001.ldb"), []byte("extdb"))
	mustWrite(filepath.Join(def1, "IndexedDB", "https_example.com_0.indexeddb.leveldb", "000001.ldb"), []byte("sitedb"))

	mustWrite(filepath.Join(def1, "DIPS"), []byte{})
	mustWrite(filepath.Join(def1, "Affiliation Database"), []byte("aff"))
	mustWrite(filepath.Join(def1, "Network", "TransportSecurity"), []byte("hsts"))
	mustWrite(filepath.Join(def1, "Service Worker", "Database", "x"), []byte("sw"))
	if err := os.MkdirAll(filepath.Join(def1, "UnknownEmptyDir", "Nested"), 0o755); err != nil {
		t.Fatal(err)
	}

	if _, err := TrimTemplateUserData(ud1, TrimOptions{SanitizeIdentity: true}); err != nil {
		t.Fatalf("TrimTemplateUserData case 1: %v", err)
	}

	mustExist(filepath.Join(ud1, "First Run"))
	mustExist(filepath.Join(ud1, "Local State"))
	mustNotExist(filepath.Join(ud1, "System Profile"))
	mustNotExist(filepath.Join(ud1, "OriginTrials"))
	mustNotExist(filepath.Join(ud1, "Last Version"))
	mustNotExist(filepath.Join(ud1, "chrome_shutdown_ms.txt"))
	mustNotExist(filepath.Join(ud1, "WidevineCdm"))

	mustExist(filepath.Join(def1, "Preferences"))
	mustExist(filepath.Join(def1, "Secure Preferences"))
	mustExist(filepath.Join(def1, "Bookmarks"))
	mustExist(filepath.Join(def1, "Extensions", "ext1", "manifest.json"))
	mustExist(filepath.Join(def1, "Local Extension Settings", "ext1", "000001.ldb"))
	mustExist(filepath.Join(def1, "IndexedDB", "chrome-extension_abc_0.indexeddb.leveldb", "000001.ldb"))

	mustNotExist(filepath.Join(def1, "DIPS"))
	mustNotExist(filepath.Join(def1, "Affiliation Database"))
	mustNotExist(filepath.Join(def1, "Network"))
	mustNotExist(filepath.Join(def1, "Service Worker"))
	mustNotExist(filepath.Join(def1, "UnknownEmptyDir"))
	mustNotExist(filepath.Join(def1, "IndexedDB", "https_example.com_0.indexeddb.leveldb"))
	mustNotExist(filepath.Join(def1, "Local Extension Settings", "ext1", "LOCK"))
	mustNotExist(filepath.Join(def1, "Local Extension Settings", "ext1", "LOG"))
	mustNotExist(filepath.Join(def1, "Local Extension Settings", "ext1", "LOG.old"))
	mustNotExist(filepath.Join(def1, "Local Extension Settings", "ext1", "debug.log"))
	mustNotExist(filepath.Join(def1, "Local Extension Settings", "ext1", "a.tmp"))
	mustNotExist(filepath.Join(def1, "Local Extension Settings", "empty_ext"))

	// Case 2: SanitizeIdentity=false, PreserveWidevine=true.
	ud2 := filepath.Join(t.TempDir(), "user-data")
	mustWrite(filepath.Join(ud2, "WidevineCdm", "manifest.json"), []byte("{}"))
	def2 := filepath.Join(ud2, "Default")
	mustWrite(filepath.Join(def2, "Network", "Cookies"), []byte("cookie-db"))
	mustWrite(filepath.Join(def2, "Network", "TransportSecurity"), []byte("hsts"))
	mustWrite(filepath.Join(def2, "Login Data"), []byte("login"))
	mustWrite(filepath.Join(def2, "History"), []byte("hist"))
	mustWrite(filepath.Join(def2, "Local Storage", "leveldb", "000001.ldb"), []byte("ls"))
	mustWrite(filepath.Join(def2, "Local Storage", "leveldb", "LOCK"), []byte{})

	if _, err := TrimTemplateUserData(ud2, TrimOptions{SanitizeIdentity: false, PreserveWidevine: true}); err != nil {
		t.Fatalf("TrimTemplateUserData case 2: %v", err)
	}
	mustExist(filepath.Join(ud2, "WidevineCdm", "manifest.json"))
	mustExist(filepath.Join(def2, "Network", "Cookies"))
	mustNotExist(filepath.Join(def2, "Network", "TransportSecurity"))
	mustExist(filepath.Join(def2, "Login Data"))
	mustExist(filepath.Join(def2, "History"))
	mustExist(filepath.Join(def2, "Local Storage", "leveldb", "000001.ldb"))
	mustNotExist(filepath.Join(def2, "Local Storage", "leveldb", "LOCK"))
}

func TestCopyDirRecursiveConcurrentAndFilter(t *testing.T) {
	tmp := t.TempDir()
	src := filepath.Join(tmp, "src")
	dst := filepath.Join(tmp, "dst")

	emptySub := filepath.Join(src, "EmptySub", "NestedEmpty")
	if err := os.MkdirAll(emptySub, 0o755); err != nil {
		t.Fatal(err)
	}

	expected := make(map[string][]byte)
	for i := 0; i < 32; i++ {
		rel := filepath.Join("Extensions", fmt.Sprintf("ext-%02d", i/8), fmt.Sprintf("file-%02d.js", i))
		data := bytes.Repeat([]byte(fmt.Sprintf("payload-%02d;", i)), 32)
		full := filepath.Join(src, rel)
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, data, 0o644); err != nil {
			t.Fatal(err)
		}
		expected[rel] = data
	}

	// Skipped artifacts.
	for _, skipName := range []string{"desktop.lnk", "SingletonLock", "lockfile"} {
		if err := os.WriteFile(filepath.Join(src, skipName), []byte("skip"), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	if err := copyDirRecursive(src, dst); err != nil {
		t.Fatalf("copyDirRecursive: %v", err)
	}

	for rel, want := range expected {
		got, err := os.ReadFile(filepath.Join(dst, rel))
		if err != nil {
			t.Fatalf("read %s: %v", rel, err)
		}
		if !bytes.Equal(got, want) {
			t.Fatalf("content mismatch for %s", rel)
		}
	}
	if info, err := os.Stat(filepath.Join(dst, "EmptySub", "NestedEmpty")); err != nil || !info.IsDir() {
		t.Fatalf("expected empty subdir preserved, err=%v", err)
	}
	for _, skipName := range []string{"desktop.lnk", "SingletonLock", "lockfile"} {
		if _, err := os.Stat(filepath.Join(dst, skipName)); !os.IsNotExist(err) {
			t.Fatalf("expected %s skipped, stat err=%v", skipName, err)
		}
	}
}

func TestSecurityAndCloneAuditFixes(t *testing.T) {
	root := t.TempDir()
	tplRoot := filepath.Join(root, "templates")

	// 1. Corrupt template.meta.json in single and bundle ZIPs must fail closed.
	singleZip := filepath.Join(root, "corrupt-single.zip")
	{
		f, err := os.Create(singleZip)
		if err != nil {
			t.Fatal(err)
		}
		zw := zip.NewWriter(f)
		w1, _ := zw.Create("template.meta.json")
		_, _ = w1.Write([]byte("{corrupt-json"))
		w2, _ := zw.Create("user-data/First Run")
		_, _ = w2.Write([]byte{})
		_ = zw.Close()
		_ = f.Close()
	}
	resSingle := ImportTemplateZips([]string{singleZip}, tplRoot)
	if len(resSingle.Errors) == 0 || len(resSingle.Imported) != 0 {
		t.Fatalf("expected corrupt single ZIP rejection, got %+v", resSingle)
	}

	bundleZip := filepath.Join(root, "corrupt-bundle.zip")
	{
		f, err := os.Create(bundleZip)
		if err != nil {
			t.Fatal(err)
		}
		zw := zip.NewWriter(f)
		w1, _ := zw.Create("chrome/template.meta.json")
		_, _ = w1.Write([]byte("{corrupt-json"))
		w2, _ := zw.Create("chrome/user-data/First Run")
		_, _ = w2.Write([]byte{})
		_ = zw.Close()
		_ = f.Close()
	}
	resBundle := ImportTemplateZips([]string{bundleZip}, tplRoot)
	if len(resBundle.Errors) == 0 || len(resBundle.Imported) != 0 {
		t.Fatalf("expected corrupt bundle ZIP rejection, got %+v", resBundle)
	}

	// 2. CleanupUnassignedTemplates cleans up abandoned staging directory.
	stageParent := filepath.Join(root, "stage-parent")
	stageDir := filepath.Join(stageParent, "unpacked")
	if err := os.MkdirAll(stageDir, 0o755); err != nil {
		t.Fatal(err)
	}
	CleanupUnassignedTemplates([]UnassignedTemplate{{ZipName: "x.zip", StageDir: stageDir}})
	if _, err := os.Stat(stageParent); !os.IsNotExist(err) {
		t.Fatalf("expected stage parent cleaned up, err=%v", err)
	}

	// 3. Cloning an imported template while SingletonLock is present must be rejected (SEC-08).
	cDir, cMeta, err := InitMasterTemplate(tplRoot, "chrome", "Locked Master", 148, true)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(cDir, "user-data", "SingletonLock"), []byte("lock"), 0o644); err != nil {
		t.Fatal(err)
	}
	ctx := CloneContext{
		TemplatesDir: tplRoot,
		Browsers: map[string]BrowserEntry{
			"chrome": {
				ID:                   "chrome",
				DisplayName:          "Google Chrome",
				ShortLabel:           "Chrome",
				MajorVersion:         150,
				EffectiveUserDataDir: filepath.Join(root, "ChromeUD"),
				Installed:            true,
			},
		},
	}
	lockRes, err := ExecuteCloneBatch(ctx, CloneBatchRequest{
		Mode: ModeUserData,
		Items: []BrowserCloneItem{{
			BrowserID:  "chrome",
			Checked:    true,
			Source:     SourceImported,
			TemplateID: cMeta.ID,
			Count:      1,
		}},
	})
	if err != nil {
		t.Fatalf("ExecuteCloneBatch returned top-level err: %v", err)
	}
	if len(lockRes) != 1 || lockRes[0].Err == nil {
		t.Fatalf("expected clone blocked by SingletonLock, got %+v", lockRes)
	}

	// 4. Standalone built-in clone seeds temporary-unexpire-flags-m*@1 and cleans install_date.
	standaloneRoot := filepath.Join(root, "StandaloneOut")
	stRes, err := ExecuteCloneBatch(ctx, CloneBatchRequest{
		Mode:              ModeStandalone,
		StandaloneRootDir: standaloneRoot,
		CleanClientID:     true,
		Items: []BrowserCloneItem{{
			BrowserID: "chrome",
			Checked:   true,
			Source:    SourceBuiltin,
			Count:     1,
		}},
	})
	if err != nil || len(stRes) != 1 || stRes[0].Err != nil {
		t.Fatalf("standalone clone failed: err=%v res=%+v", err, stRes)
	}
	lsRaw, err := os.ReadFile(filepath.Join(stRes[0].FullPath, "Local State"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(lsRaw), "temporary-unexpire-flags-m150@1") {
		t.Fatalf("expected versioned unexpire flag in standalone Local State, got:\n%s", string(lsRaw))
	}

	dirtyLS := filepath.Join(root, "dirty-local-state.json")
	if err := os.WriteFile(dirtyLS, []byte(`{"install_date":"123","user_experience_metrics":{"client_id":"abc","install_date":"456"}}`), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := cleanLocalStateClientID(dirtyLS); err != nil {
		t.Fatalf("cleanLocalStateClientID: %v", err)
	}
	cleanedRaw, _ := os.ReadFile(dirtyLS)
	if strings.Contains(string(cleanedRaw), "install_date") || strings.Contains(string(cleanedRaw), "client_id") {
		t.Fatalf("expected install_date and client_id removed, got:\n%s", string(cleanedRaw))
	}
}

func TestTrimTemplateSanitizesMachineDataAndBuiltinComponents(t *testing.T) {
	mustWrite := func(p string, data []byte) {
		t.Helper()
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, data, 0o644); err != nil {
			t.Fatal(err)
		}
	}

	// Case 1: SanitizeIdentity=true with only built-in payment extension and empty LevelDB dir.
	ud := filepath.Join(t.TempDir(), "user-data")
	mustWrite(filepath.Join(ud, "First Run"), []byte{})
	localStateJSON := `{
  "browser": {
    "enabled_labs_experiments": ["enable-webrtc-allow-input-volume-adjustment@2"],
    "shortcut_migration_time": "13441363468439690"
  },
  "intl": {"app_locale": "zh-TW"},
  "optimization_guide": {
    "on_device": {"performance_class_gpu_id": "10de:0001"},
    "on_device_foundational_model_user_settings": false
  },
  "os_crypt": {"encrypted_key": "RFBBUEkBAAAA"},
  "profile": {
    "info_cache": {
      "Default": {
        "active_time": 12345.0,
        "gaia_id": "secret-gaia",
        "name": "立体音 01"
      }
    },
    "last_active_profiles": ["Default"]
  },
  "updateclientdata": {"apps": {"x": {}}},
  "user_experience_metrics": {"machine_id": 12345678, "low_entropy_source3": 4144},
  "variations_country": "jp"
}`
	mustWrite(filepath.Join(ud, "Local State"), []byte(localStateJSON))

	def := filepath.Join(ud, "Default")
	mustWrite(filepath.Join(def, "Extensions", "nmmhkkegccagdldgiimedpiccmgmieda", "1.0.0.6_0", "manifest.json"), []byte(`{"name":"payments"}`))
	mustWrite(filepath.Join(def, "Extension State", "CURRENT"), []byte("MANIFEST-000001\n"))
	mustWrite(filepath.Join(def, "Extension State", "MANIFEST-000001"), []byte("hdr"))
	mustWrite(filepath.Join(def, "Secure Preferences"), []byte(`{"protection":{"super_mac":"ABC"}}`))

	prefsJSON := `{
  "background_mode": {"enabled": false},
  "bookmark_bar": {
    "previous_render_on_ntp_time": "13441375964032752",
    "rendered_on_ntp_count": 1,
    "show_on_all_tabs": false,
    "visibility_state": 1
  },
  "browser": {
    "enable_spellchecking": false,
    "window_placement": {"left": 813, "right": 2078}
  },
  "enterprise": {"promotion_eligibility": 0},
  "enterprise_profile_guid": "00000000-0000-4000-8000-000000000001",
  "extensions": {"enterprise_promotion": {"expiration_time": "13441462722455012"}},
  "google": {"services": {"signin_scoped_device_id": "dev-id-123"}},
  "intl": {"accept_languages": "zh-TW,zh-CN,zh"},
  "language_model_counters": {"en": 1, "zh-TW": 3},
  "media": {
    "audio_input": {
      "user_preference_ranking": [
        "Voicemeeter Out B1 (VB-Audio Voicemeeter VAIO)",
        "default",
        "SteelSeries Sonar - Microphone (SteelSeries Sonar Virtual Audio Device)",
        "麦克风 (FIFINE K678 Microphone) (3142:0002)"
      ]
    },
    "device_id_salt": "SALT123"
  },
  "media_router": {"receiver_id_hash_token": "tok"},
  "optimization_guide": {"hintsfetcher": {}},
  "profile": {
    "content_settings": {
      "exceptions": {
        "client_hints": {"https://www.youtube.com:443,*": {"setting": {"client_hints": [0, 9]}}},
        "media_engagement": {"https://www.youtube.com:443,*": {"setting": {"visits": 1}}},
        "media_stream_mic": {"https://example.com:443,*": {"setting": 1}},
        "site_engagement": {"chrome://newtab/,*": {"setting": {}}}
      }
    },
    "creation_time": "13441363466113045",
    "name": "立体音 01"
  },
  "savefile": {"default_directory": "C:\\Users\\Example\\Downloads"},
  "sessions": {"event_log": [{"type": 0}]},
  "translate_accepted_count": {"und": 0},
  "translate_denied_count_for_language": {"und": 1},
  "translate_ignored_count_for_language": {"und": 1}
}`
	mustWrite(filepath.Join(def, "Preferences"), []byte(prefsJSON))

	if _, err := TrimTemplateUserData(ud, TrimOptions{SanitizeIdentity: true}); err != nil {
		t.Fatalf("TrimTemplateUserData sanitize: %v", err)
	}

	for _, gone := range []string{
		filepath.Join(def, "Extensions", "nmmhkkegccagdldgiimedpiccmgmieda"),
		filepath.Join(def, "Extensions"),
		filepath.Join(def, "Extension State"),
		filepath.Join(def, "Secure Preferences"),
	} {
		if _, err := os.Stat(gone); !os.IsNotExist(err) {
			t.Fatalf("expected %s to be removed, stat err=%v", gone, err)
		}
	}

	lsAfterBytes, err := os.ReadFile(filepath.Join(ud, "Local State"))
	if err != nil {
		t.Fatal(err)
	}
	lsAfter := string(lsAfterBytes)
	for _, banned := range []string{"os_crypt", "performance_class_gpu_id", "10de:0001", "user_experience_metrics", "variations_country", "updateclientdata", "shortcut_migration_time", "gaia_id", "last_active_profiles"} {
		if strings.Contains(lsAfter, banned) {
			t.Fatalf("Local State still contains %q:\n%s", banned, lsAfter)
		}
	}
	for _, kept := range []string{"enabled_labs_experiments", "立体音 01", "zh-TW", "on_device_foundational_model_user_settings"} {
		if !strings.Contains(lsAfter, kept) {
			t.Fatalf("Local State missing %q:\n%s", kept, lsAfter)
		}
	}

	prefsAfterBytes, err := os.ReadFile(filepath.Join(def, "Preferences"))
	if err != nil {
		t.Fatal(err)
	}
	prefsAfter := string(prefsAfterBytes)
	for _, banned := range []string{"savefile", "window_placement", "device_id_salt", "media_router", "signin_scoped_device_id", "enterprise_profile_guid", "enterprise_promotion", "promotion_eligibility", "optimization_guide", "sessions", "SteelSeries", "FIFINE", "site_engagement", "client_hints", "media_engagement", "language_model_counters", "translate_accepted_count", "translate_denied_count_for_language", "translate_ignored_count_for_language", "previous_render_on_ntp_time", "rendered_on_ntp_count", "creation_time"} {
		if strings.Contains(prefsAfter, banned) {
			t.Fatalf("Preferences still contains %q:\n%s", banned, prefsAfter)
		}
	}
	for _, kept := range []string{"Voicemeeter Out B1 (VB-Audio Voicemeeter VAIO)", `"default"`, "background_mode", "show_on_all_tabs", "visibility_state", "立体音 01", "media_stream_mic", "zh-TW,zh-CN,zh"} {
		if !strings.Contains(prefsAfter, kept) {
			t.Fatalf("Preferences missing %q:\n%s", kept, prefsAfter)
		}
	}

	// Empty/device-only optimization_guide without user toggle should be pruned completely.
	udPruneOG := filepath.Join(t.TempDir(), "user-data")
	mustWrite(filepath.Join(udPruneOG, "Local State"), []byte(`{"optimization_guide":{"on_device":{"vram_mb":"48914"}}}`))
	if _, err := TrimTemplateUserData(udPruneOG, TrimOptions{SanitizeIdentity: true}); err != nil {
		t.Fatalf("TrimTemplateUserData prune og: %v", err)
	}
	if b, _ := os.ReadFile(filepath.Join(udPruneOG, "Local State")); strings.Contains(string(b), "optimization_guide") {
		t.Fatalf("expected empty optimization_guide pruned, got: %s", string(b))
	}

	// Case 2: SanitizeIdentity=false must preserve os_crypt, savefile, and Secure Preferences.
	udKeep := filepath.Join(t.TempDir(), "user-data")
	mustWrite(filepath.Join(udKeep, "Local State"), []byte(`{"os_crypt":{"encrypted_key":"KEEPME"}}`))
	mustWrite(filepath.Join(udKeep, "Default", "Preferences"), []byte(`{"savefile":{"default_directory":"C:\\Users\\Example\\Downloads"}}`))
	mustWrite(filepath.Join(udKeep, "Default", "Secure Preferences"), []byte(`{"protection":{"super_mac":"KEEP"}}`))

	if _, err := TrimTemplateUserData(udKeep, TrimOptions{SanitizeIdentity: false}); err != nil {
		t.Fatalf("TrimTemplateUserData non-sanitize: %v", err)
	}
	if b, _ := os.ReadFile(filepath.Join(udKeep, "Local State")); !strings.Contains(string(b), "KEEPME") {
		t.Fatalf("expected os_crypt preserved when SanitizeIdentity=false, got: %s", string(b))
	}
	if b, _ := os.ReadFile(filepath.Join(udKeep, "Default", "Preferences")); !strings.Contains(string(b), "Downloads") {
		t.Fatalf("expected savefile preserved when SanitizeIdentity=false, got: %s", string(b))
	}
	if _, err := os.Stat(filepath.Join(udKeep, "Default", "Secure Preferences")); err != nil {
		t.Fatalf("expected Secure Preferences preserved when SanitizeIdentity=false, err=%v", err)
	}
}

func TestTrimTemplatePreservesExtensionWALAndRules(t *testing.T) {
	mustWrite := func(p string, data []byte) {
		t.Helper()
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, data, 0o644); err != nil {
			t.Fatal(err)
		}
	}

	// Case 1: With a real user extension installed, keep LevelDB WAL *.log, DNR rules, and install_signature; drop Temp and debug.log.
	ud := filepath.Join(t.TempDir(), "user-data")
	def := filepath.Join(ud, "Default")
	mustWrite(filepath.Join(def, "Extensions", "ext1", "1.0_0", "manifest.json"), []byte(`{"name":"ext1"}`))
	mustWrite(filepath.Join(def, "Extensions", "Temp", "partial", "manifest.json"), []byte(`{}`))
	mustWrite(filepath.Join(def, "Local Extension Settings", "ext1", "000003.log"), []byte("wal-data"))
	mustWrite(filepath.Join(def, "Local Extension Settings", "ext1", "debug.log"), []byte("debug"))
	mustWrite(filepath.Join(def, "Extension Rules", "CURRENT"), []byte("MANIFEST-000001\n"))
	mustWrite(filepath.Join(def, "Extension Rules", "MANIFEST-000001"), []byte("hdr"))
	mustWrite(filepath.Join(def, "Extension Rules", "000005.log"), []byte("rules-wal"))
	mustWrite(filepath.Join(def, "DNR Extension Rules", "rules.bin"), []byte("dnr"))
	secPrefsOriginal := []byte(`{"extensions":{"settings":{"admccjkmockfdflocgggjfgdacdodkdf":{"location":5,"path":"C:\\Program Files\\Google\\Chrome\\glic"},"biinkenmgbklndlhpdmgjeohmjkljfmp":{"location":4,"path":"C:\\Users\\Example\\Extensions\\sample-window-tiler"},"ddkjiahejlhfcafbddmgiahcphecmpfh":{"location":1,"path":"ddkjiahejlhfcafbddmgiahcphecmpfh\\1.0_0"}}},"protection":{"super_mac":"KEEP"}}`)
	mustWrite(filepath.Join(def, "Secure Preferences"), secPrefsOriginal)
	mustWrite(filepath.Join(def, "Preferences"), []byte(`{"extensions":{"install_signature":{"ids":["ext1"],"signature":"SIG"},"alerts":{"initialized":true}}}`))

	rep, err := TrimTemplateUserData(ud, TrimOptions{SanitizeIdentity: true})
	if err != nil {
		t.Fatalf("TrimTemplateUserData with ext: %v", err)
	}
	wantUnpacked := `biinkenmgbklndlhpdmgjeohmjkljfmp (C:\Users\Example\Extensions\sample-window-tiler)`
	if len(rep.UnpackedExtensions) != 1 || rep.UnpackedExtensions[0] != wantUnpacked {
		t.Fatalf("UnpackedExtensions = %v, want [%q]", rep.UnpackedExtensions, wantUnpacked)
	}
	if secNow, rerr := os.ReadFile(filepath.Join(def, "Secure Preferences")); rerr != nil || !bytes.Equal(secNow, secPrefsOriginal) {
		t.Fatalf("Secure Preferences must remain unmodified: err=%v got=%s", rerr, string(secNow))
	}

	for _, kept := range []string{
		filepath.Join(def, "Local Extension Settings", "ext1", "000003.log"),
		filepath.Join(def, "Extension Rules", "000005.log"),
		filepath.Join(def, "DNR Extension Rules", "rules.bin"),
		filepath.Join(def, "Secure Preferences"),
	} {
		if _, err := os.Stat(kept); err != nil {
			t.Fatalf("expected %s preserved, err=%v", kept, err)
		}
	}
	for _, gone := range []string{
		filepath.Join(def, "Local Extension Settings", "ext1", "debug.log"),
		filepath.Join(def, "Extensions", "Temp"),
	} {
		if _, err := os.Stat(gone); !os.IsNotExist(err) {
			t.Fatalf("expected %s removed, err=%v", gone, err)
		}
	}
	prefsRaw, _ := os.ReadFile(filepath.Join(def, "Preferences"))
	if !strings.Contains(string(prefsRaw), "install_signature") || strings.Contains(string(prefsRaw), "alerts") {
		t.Fatalf("unexpected Preferences content with extension: %s", string(prefsRaw))
	}

	// Case 2: With only built-in/Temp folders (no user extension), drop install_signature and Secure Preferences.
	udNoExt := filepath.Join(t.TempDir(), "user-data")
	defNoExt := filepath.Join(udNoExt, "Default")
	mustWrite(filepath.Join(defNoExt, "Extensions", "nmmhkkegccagdldgiimedpiccmgmieda", "1.0.0.6_0", "manifest.json"), []byte(`{}`))
	mustWrite(filepath.Join(defNoExt, "Extensions", "Temp", "partial", "manifest.json"), []byte(`{}`))
	mustWrite(filepath.Join(defNoExt, "Secure Preferences"), []byte(`{"protection":{"super_mac":"DROP"}}`))
	mustWrite(filepath.Join(defNoExt, "Preferences"), []byte(`{"extensions":{"install_signature":{"ids":["x"]}},"background_mode":{"enabled":false}}`))

	if _, err := TrimTemplateUserData(udNoExt, TrimOptions{SanitizeIdentity: true}); err != nil {
		t.Fatalf("TrimTemplateUserData no ext: %v", err)
	}
	if _, err := os.Stat(filepath.Join(defNoExt, "Secure Preferences")); !os.IsNotExist(err) {
		t.Fatalf("expected Secure Preferences removed when no user extension, err=%v", err)
	}
	prefsNoExt, _ := os.ReadFile(filepath.Join(defNoExt, "Preferences"))
	if strings.Contains(string(prefsNoExt), "install_signature") || !strings.Contains(string(prefsNoExt), "background_mode") {
		t.Fatalf("unexpected Preferences content without extension: %s", string(prefsNoExt))
	}
}

func TestParseCommandExePathAndDisplayIcon(t *testing.T) {
	root := t.TempDir()
	spacedDir := filepath.Join(root, "SRWare Iron (64-Bit)")
	if err := os.MkdirAll(spacedDir, 0o755); err != nil {
		t.Fatal(err)
	}
	spacedExe := filepath.Join(spacedDir, "chrome.exe")
	if err := os.WriteFile(spacedExe, []byte("exe"), 0o644); err != nil {
		t.Fatal(err)
	}
	lookup := func(k string) (string, bool) {
		if strings.EqualFold(k, "ProgramFiles") {
			return root, true
		}
		return "", false
	}

	if got := parseCommandExePath(`"%ProgramFiles%\SRWare Iron (64-Bit)\chrome.exe" -- "%1"`, lookup); got != spacedExe {
		t.Fatalf("quoted command parse mismatch: got %q want %q", got, spacedExe)
	}
	if got := parseCommandExePath(`%ProgramFiles%\SRWare Iron (64-Bit)\chrome.exe --no-first-run --app=foo.exe`, lookup); got != spacedExe {
		t.Fatalf("unquoted spaced command parse mismatch: got %q want %q", got, spacedExe)
	}
	if got := parseCommandExePath(`"C:\Unclosed\chrome.exe`, lookup); got != "" {
		t.Fatalf("expected empty for unclosed quote, got %q", got)
	}
	if got := parseDisplayIcon(`"%ProgramFiles%\SRWare Iron (64-Bit)\chrome.exe",0`, lookup); got != spacedExe {
		t.Fatalf("quoted DisplayIcon parse mismatch: got %q want %q", got, spacedExe)
	}
	if got := parseDisplayIcon(`C:\Custom App\iron.exe,-101`, lookup); got != `C:\Custom App\iron.exe` {
		t.Fatalf("unquoted DisplayIcon parse mismatch: got %q", got)
	}

	if isSingleSiteAppCommand(`"C:\Program Files\Google\Chrome\Application\chrome.exe" -- "%1"`) {
		t.Fatal("expected normal launch command not to be flagged as single-site app")
	}
	if isSingleSiteAppCommand(`"C:\Program Files\Google\Chrome\Application\chrome.exe" --my-app=1`) {
		t.Fatal("expected --my-app=1 not to be flagged as --app=")
	}
	if !isSingleSiteAppCommand(`"C:\Program Files\Google\Chrome\Application\chrome_proxy.exe" --app-id=abc`) {
		t.Fatal("expected --app-id=abc command to be flagged as single-site app")
	}
	if !isSingleSiteAppCommand(`"C:\Program Files\Microsoft\Edge\Application\msedge.exe" --app=https://example.com`) {
		t.Fatal("expected --app=https://example.com command to be flagged as single-site app")
	}
}

func TestIsChromiumBrowserExeLayouts(t *testing.T) {
	root := t.TempDir()
	mustWrite := func(p string) {
		t.Helper()
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	flatExe := filepath.Join(root, "FlatIron", "chrome.exe")
	mustWrite(flatExe)
	mustWrite(filepath.Join(root, "FlatIron", "icudtl.dat"))
	mustWrite(filepath.Join(root, "FlatIron", "resources.pak"))
	if !isChromiumBrowserExe(flatExe) {
		t.Fatal("expected flat Chromium layout to be accepted")
	}

	verExe := filepath.Join(root, "Whale", "Application", "whale.exe")
	mustWrite(verExe)
	mustWrite(filepath.Join(root, "Whale", "Application", "130.0.6723.91", "icudtl.dat"))
	mustWrite(filepath.Join(root, "Whale", "Application", "130.0.6723.91", "v8_context_snapshot.bin"))
	if !isChromiumBrowserExe(verExe) {
		t.Fatal("expected versioned subdir Chromium layout to be accepted")
	}

	ffExe := filepath.Join(root, "Firefox", "firefox.exe")
	mustWrite(ffExe)
	mustWrite(filepath.Join(root, "Firefox", "omni.ja"))
	mustWrite(filepath.Join(root, "Firefox", "xul.dll"))
	if isChromiumBrowserExe(ffExe) {
		t.Fatal("expected Gecko/Firefox layout to be rejected")
	}

	electronAsarExe := filepath.Join(root, "WebCatalog", "WebCatalog.exe")
	mustWrite(electronAsarExe)
	mustWrite(filepath.Join(root, "WebCatalog", "icudtl.dat"))
	mustWrite(filepath.Join(root, "WebCatalog", "resources.pak"))
	mustWrite(filepath.Join(root, "WebCatalog", "resources", "app.asar"))
	if isChromiumBrowserExe(electronAsarExe) {
		t.Fatal("expected Electron resources/app.asar layout to be rejected")
	}

	electronLicenseExe := filepath.Join(root, "ElectronLicOnly", "app.exe")
	mustWrite(electronLicenseExe)
	mustWrite(filepath.Join(root, "ElectronLicOnly", "icudtl.dat"))
	mustWrite(filepath.Join(root, "ElectronLicOnly", "resources.pak"))
	mustWrite(filepath.Join(root, "ElectronLicOnly", "LICENSE.electron.txt"))
	if isChromiumBrowserExe(electronLicenseExe) {
		t.Fatal("expected LICENSE.electron.txt layout to be rejected")
	}

	electronUnpackedExe := filepath.Join(root, "ElectronUnpacked", "app.exe")
	mustWrite(electronUnpackedExe)
	mustWrite(filepath.Join(root, "ElectronUnpacked", "icudtl.dat"))
	mustWrite(filepath.Join(root, "ElectronUnpacked", "resources.pak"))
	mustWrite(filepath.Join(root, "ElectronUnpacked", "resources", "app", "package.json"))
	if isChromiumBrowserExe(electronUnpackedExe) {
		t.Fatal("expected Electron resources/app/package.json layout to be rejected")
	}

	cefExe := filepath.Join(root, "CEFApp", "cefapp.exe")
	mustWrite(cefExe)
	mustWrite(filepath.Join(root, "CEFApp", "icudtl.dat"))
	mustWrite(filepath.Join(root, "CEFApp", "resources.pak"))
	mustWrite(filepath.Join(root, "CEFApp", "libcef.dll"))
	if isChromiumBrowserExe(cefExe) {
		t.Fatal("expected CEF libcef.dll layout to be rejected")
	}
}

func TestDiscoverBrowsersHybridScenarios(t *testing.T) {
	makeChromiumExe := func(t *testing.T, dir, exeName, ver string) string {
		t.Helper()
		exe := filepath.Join(dir, exeName)
		markerDir := dir
		if ver != "" {
			markerDir = filepath.Join(dir, ver)
		}
		if err := os.MkdirAll(markerDir, 0o755); err != nil {
			t.Fatal(err)
		}
		for _, f := range []string{exe, filepath.Join(markerDir, "icudtl.dat"), filepath.Join(markerDir, "resources.pak")} {
			if err := os.WriteFile(f, []byte("x"), 0o644); err != nil {
				t.Fatal(err)
			}
		}
		return exe
	}
	newTestEnv := func(t *testing.T) (string, string, string, discoveryEnv) {
		t.Helper()
		root := t.TempDir()
		progFiles := filepath.Join(root, "ProgramFiles")
		progFiles86 := filepath.Join(root, "ProgramFilesX86")
		localApp := filepath.Join(root, "LocalAppData")
		roamingApp := filepath.Join(root, "RoamingAppData")
		for _, d := range []string{progFiles, progFiles86, localApp, roamingApp} {
			if err := os.MkdirAll(d, 0o755); err != nil {
				t.Fatal(err)
			}
		}
		vars := map[string]string{
			"ProgramFiles":      progFiles,
			"ProgramFiles(x86)": progFiles86,
			"LOCALAPPDATA":      localApp,
			"APPDATA":           roamingApp,
		}
		env := discoveryEnv{
			localAppData: localApp,
			appData:      roamingApp,
			lookupEnv: func(k string) (string, bool) {
				v, ok := vars[k]
				return v, ok
			},
		}
		return root, progFiles, localApp, env
	}
	byID := func(entries []BrowserEntry) map[string]BrowserEntry {
		out := make(map[string]BrowserEntry, len(entries))
		for _, e := range entries {
			out[e.ID] = e
		}
		return out
	}

	t.Run("ChromeAndCustomIronDualBinaryAndWhale", func(t *testing.T) {
		root, _, localApp, env := newTestEnv(t)
		chromeExe := makeChromiumExe(t, filepath.Join(root, "CustomChrome", "Google", "Chrome", "Application"), "chrome.exe", "130.0.0.1")
		ironDir := filepath.Join(root, "D_Apps", "SRWare Iron")
		ironChromeExe := makeChromiumExe(t, ironDir, "chrome.exe", "")
		ironLauncherExe := filepath.Join(ironDir, "iron.exe")
		if err := os.WriteFile(ironLauncherExe, []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
		whaleExe := makeChromiumExe(t, filepath.Join(root, "CustomWhale", "Naver", "Naver Whale", "Application"), "whale.exe", "3.28.266.11")
		ffDir := filepath.Join(root, "Mozilla Firefox")
		_ = os.MkdirAll(ffDir, 0o755)
		ffExe := filepath.Join(ffDir, "firefox.exe")
		_ = os.WriteFile(ffExe, []byte("x"), 0o644)
		_ = os.WriteFile(filepath.Join(ffDir, "omni.ja"), []byte("x"), 0o644)

		webCatDir := filepath.Join(root, "WebCatalog")
		webCatExe := makeChromiumExe(t, webCatDir, "WebCatalog.exe", "")
		_ = os.MkdirAll(filepath.Join(webCatDir, "resources"), 0o755)
		_ = os.WriteFile(filepath.Join(webCatDir, "resources", "app.asar"), []byte("asar"), 0o644)

		env.lookupAppPaths = func(exe string) string {
			if exe == "chrome.exe" {
				return chromeExe
			}
			return ""
		}
		env.scanStartMenu = func() []regBrowserCandidate {
			return []regBrowserCandidate{
				{Name: "SRWare Iron", ExePath: ironLauncherExe},
				{Name: "SRWare Iron Chromium", ExePath: ironChromeExe},
				{Name: "Naver Whale", ExePath: whaleExe},
				{Name: "Mozilla Firefox", ExePath: ffExe},
				{Name: "WebCatalog", ExePath: webCatExe},
			}
		}

		entries, err := discoverBrowsers(nil, env)
		if err != nil {
			t.Fatalf("discoverBrowsers: %v", err)
		}
		m := byID(entries)

		if m["chrome"].ExePath != chromeExe || !m["chrome"].Installed {
			t.Fatalf("unexpected chrome entry: %+v", m["chrome"])
		}
		if m["iron"].ExePath != ironLauncherExe || !m["iron"].Installed {
			t.Fatalf("unexpected iron entry: %+v", m["iron"])
		}
		if want := filepath.Join(localApp, "Chromium", "User Data"); m["iron"].EffectiveUserDataDir != want {
			t.Fatalf("unexpected iron User Data: got %q want %q", m["iron"].EffectiveUserDataDir, want)
		}
		ironCount := 0
		for _, e := range entries {
			if strings.Contains(strings.ToLower(e.ExePath), "srware iron") {
				ironCount++
			}
		}
		if ironCount != 1 {
			t.Fatalf("expected dual-binary Iron to emit exactly 1 entry, got %d", ironCount)
		}
		if m["whale"].ExePath != whaleExe || !m["whale"].Installed {
			t.Fatalf("unexpected whale entry: %+v", m["whale"])
		}
		if want := filepath.Join(localApp, "Naver", "Naver Whale", "User Data"); m["whale"].EffectiveUserDataDir != want {
			t.Fatalf("unexpected whale User Data: got %q want %q", m["whale"].EffectiveUserDataDir, want)
		}
		guide := BuildManualFlagsGuide("whale", "")
		if !strings.Contains(guide.CopyText, "whale://flags/#") {
			t.Fatalf("expected whale://flags in manual guide, got %s", guide.CopyText)
		}
		if vivaldi, ok := m["vivaldi"]; !ok || vivaldi.Installed {
			t.Fatalf("expected uninstalled primary vivaldi present, got ok=%v entry=%+v", ok, vivaldi)
		}
		for _, omitted := range []string{"cent", "thorium", "opera", "opera-gx", "chromium"} {
			if _, ok := m[omitted]; ok {
				t.Fatalf("expected uninstalled non-primary spec %q to be omitted", omitted)
			}
		}
		for _, e := range entries {
			low := strings.ToLower(e.DisplayName)
			if strings.Contains(low, "firefox") || strings.Contains(low, "webcatalog") {
				t.Fatalf("expected non-browser entry to be filtered out, found %+v", e)
			}
		}
	})

	t.Run("Iron64BitCandidateAndUninstallFallbacks", func(t *testing.T) {
		root, progFiles, _, env := newTestEnv(t)
		iron64Exe := makeChromiumExe(t, filepath.Join(progFiles, "SRWare Iron (64-Bit)"), "iron.exe", "")
		entries, err := discoverBrowsers(nil, env)
		if err != nil {
			t.Fatalf("discoverBrowsers candidate: %v", err)
		}
		if byID(entries)["iron"].ExePath != iron64Exe {
			t.Fatalf("expected 64-bit Iron candidate %q, got %+v", iron64Exe, byID(entries)["iron"])
		}

		// Uninstall InstallLocation fallback + DisplayIcon unins000.exe fallback, ignoring VS Code Electron app.
		_ = os.Remove(iron64Exe)
		customIronDir := filepath.Join(root, "PortableDisk", "IronCustom")
		customIronExe := makeChromiumExe(t, customIronDir, "chrome.exe", "")
		uninsExe := filepath.Join(customIronDir, "unins000.exe")
		_ = os.WriteFile(uninsExe, []byte("unins"), 0o644)
		vscodeDir := filepath.Join(root, "VSCode")
		_ = makeChromiumExe(t, vscodeDir, "Code.exe", "")

		// Ensure scanUninstall skips Electron apps like VS Code.
		if matchKnownSpec("Microsoft Visual Studio Code", "") != nil {
			t.Fatal("expected VS Code not to match known browser specs")
		}

		env.scanUninstall = func() []uninstallRecord {
			return []uninstallRecord{
				{DisplayName: "Microsoft Visual Studio Code", InstallLocation: vscodeDir, DisplayIcon: filepath.Join(vscodeDir, "Code.exe")},
				{DisplayName: "SRWare Iron", InstallLocation: customIronDir},
			}
		}
		entries, err = discoverBrowsers(nil, env)
		if err != nil {
			t.Fatalf("discoverBrowsers uninstall InstallLocation: %v", err)
		}
		if byID(entries)["iron"].ExePath != customIronExe {
			t.Fatalf("expected Uninstall InstallLocation match %q, got %+v", customIronExe, byID(entries)["iron"])
		}

		env.scanUninstall = func() []uninstallRecord {
			return []uninstallRecord{
				{DisplayName: "SRWare Iron (64-Bit)", DisplayIcon: `"` + uninsExe + `",0`},
			}
		}
		entries, err = discoverBrowsers(nil, env)
		if err != nil {
			t.Fatalf("discoverBrowsers uninstall DisplayIcon: %v", err)
		}
		if byID(entries)["iron"].ExePath != customIronExe {
			t.Fatalf("expected Uninstall DisplayIcon fallback %q, got %+v", customIronExe, byID(entries)["iron"])
		}
	})

	t.Run("OperaGXPreviewChannelsUnknownAndCustomDedupe", func(t *testing.T) {
		root, _, localApp, env := newTestEnv(t)
		operaGXDir := filepath.Join(localApp, "Programs", "Opera GX")
		operaGXExe := makeChromiumExe(t, operaGXDir, "opera.exe", "114.0.5282.185")
		operaStableExe := makeChromiumExe(t, filepath.Join(root, "CustomOpera", "Opera"), "opera.exe", "114.0.5282.100")

		betaExe := makeChromiumExe(t, filepath.Join(root, "Channels", "Google", "Chrome Beta", "Application"), "chrome.exe", "131.0.0.0")
		betaUD := filepath.Join(localApp, "Google", "Chrome Beta", "User Data")
		_ = os.MkdirAll(betaUD, 0o755)

		superExe := makeChromiumExe(t, filepath.Join(root, "Custom", "Supermium"), "chrome.exe", "126.0.6478.249")
		superUD := filepath.Join(localApp, "Supermium", "User Data")
		_ = os.MkdirAll(superUD, 0o755)

		unknownExe := makeChromiumExe(t, filepath.Join(root, "Custom", "NoProfileBrowser"), "browser.exe", "120.0.0.1")
		manualExe := makeChromiumExe(t, filepath.Join(root, "Custom", "ManualChromium"), "chrome.exe", "125.0.0.1")

		// App Paths points to Opera Stable; must not hijack Opera GX (found via CandidatePaths/StartMenu).
		env.lookupAppPaths = func(exe string) string {
			if exe == "opera.exe" {
				return operaStableExe
			}
			return ""
		}
		env.scanStartMenu = func() []regBrowserCandidate {
			return []regBrowserCandidate{
				{Name: "Google Chrome Beta", ExePath: betaExe},
				{Name: "Supermium", ExePath: superExe},
				{Name: "NoProfileBrowser", ExePath: unknownExe},
				{Name: "ManualChromium", ExePath: manualExe},
			}
		}

		unknownID := "auto-" + func() string {
			b, err := discoverBrowsers(nil, discoveryEnv{
				localAppData: localApp,
				appData:      env.appData,
				lookupEnv:    env.lookupEnv,
				scanStartMenu: func() []regBrowserCandidate {
					return []regBrowserCandidate{{Name: "NoProfileBrowser", ExePath: unknownExe}}
				},
			})
			if err != nil {
				t.Fatal(err)
			}
			for _, e := range b {
				if e.ExePath == unknownExe {
					return strings.TrimPrefix(e.ID, "auto-")
				}
			}
			t.Fatal("failed to locate auto- id for unknown browser")
			return ""
		}()

		overrideUD := filepath.Join(root, "OverrideUD")
		regStore := &filesafety.JSONStore[BrowserRegistryFile]{Path: filepath.Join(root, "custom_browsers.json")}
		if err := regStore.Save(BrowserRegistryFile{
			SchemaVersion: 1,
			CustomBrowsers: []CustomBrowserRecord{
				{ID: "custom-manual1", Name: "My Manual", ExePath: manualExe, UserDataDir: filepath.Join(root, "ManualUD")},
			},
			UserDataOverrides: map[string]string{
				unknownID: overrideUD,
			},
		}); err != nil {
			t.Fatal(err)
		}

		entries, err := discoverBrowsers(regStore, env)
		if err != nil {
			t.Fatalf("discoverBrowsers: %v", err)
		}
		m := byID(entries)

		if m["opera-gx"].ExePath != operaGXExe || m["opera-gx"].EffectiveUserDataDir != filepath.Join(env.appData, "Opera Software", "Opera GX Stable") {
			t.Fatalf("unexpected opera-gx entry: %+v", m["opera-gx"])
		}
		if m["opera"].ExePath != operaStableExe || m["opera"].EffectiveUserDataDir != filepath.Join(env.appData, "Opera Software", "Opera Stable") {
			t.Fatalf("unexpected opera stable entry: %+v", m["opera"])
		}
		if m["chrome"].Installed {
			t.Fatalf("expected Chrome Beta not to populate stable chrome slot, got %+v", m["chrome"])
		}

		var foundBeta, foundSuper, foundUnknown bool
		manualCount := 0
		for _, e := range entries {
			switch e.ExePath {
			case betaExe:
				foundBeta = true
				if !strings.HasPrefix(e.ID, "auto-") || e.EffectiveUserDataDir != betaUD {
					t.Fatalf("unexpected Chrome Beta auto entry: %+v", e)
				}
			case superExe:
				foundSuper = true
				if !strings.HasPrefix(e.ID, "auto-") || e.EffectiveUserDataDir != superUD {
					t.Fatalf("unexpected Supermium auto entry: %+v", e)
				}
			case unknownExe:
				foundUnknown = true
				if e.ID != unknownID || e.DefaultUserDataDir != "" || e.EffectiveUserDataDir != overrideUD || !e.UserDataOverridden {
					t.Fatalf("unexpected unknown browser override behavior: %+v", e)
				}
			case manualExe:
				manualCount++
				if !e.IsCustom || e.ID != "custom-manual1" {
					t.Fatalf("expected custom_browsers.json entry preserved without auto duplicate, got %+v", e)
				}
			}
		}
		if !foundBeta || !foundSuper || !foundUnknown || manualCount != 1 {
			t.Fatalf("missing expected entries: beta=%v super=%v unknown=%v manualCount=%d", foundBeta, foundSuper, foundUnknown, manualCount)
		}

		// Without UserDataOverride, unknown browser without existing User Data returns empty EffectiveUserDataDir.
		entriesNoOv, err := discoverBrowsers(nil, discoveryEnv{
			localAppData: localApp,
			appData:      env.appData,
			lookupEnv:    env.lookupEnv,
			scanStartMenu: func() []regBrowserCandidate {
				return []regBrowserCandidate{{Name: "NoProfileBrowser", ExePath: unknownExe}}
			},
		})
		if err != nil {
			t.Fatal(err)
		}
		if byID(entriesNoOv)[unknownID].EffectiveUserDataDir != "" {
			t.Fatalf("expected empty EffectiveUserDataDir when none exists, got %q", byID(entriesNoOv)[unknownID].EffectiveUserDataDir)
		}
	})
}

func TestBuiltinEmbedDefaultsAndBookmarks(t *testing.T) {
	root := t.TempDir()
	ctx := CloneContext{
		TemplatesDir: filepath.Join(root, "templates"),
		Browsers: map[string]BrowserEntry{
			"chrome": {
				ID:           "chrome",
				DisplayName:  "Google Chrome",
				ShortLabel:   "Chrome",
				MajorVersion: 150,
				Installed:    true,
			},
		},
	}

	res, err := ExecuteCloneBatch(ctx, CloneBatchRequest{
		Mode:              ModeStandalone,
		StandaloneRootDir: filepath.Join(root, "StandaloneOut"),
		DirPrefix:         "Profile-Stereo",
		DisplayPrefix:     "立体音",
		StartIndex:        2,
		CleanClientID:     true,
		Items: []BrowserCloneItem{{
			BrowserID: "chrome",
			Checked:   true,
			Source:    SourceBuiltin,
			Count:     1,
		}},
	})
	if err != nil || len(res) != 1 || res[0].Err != nil {
		t.Fatalf("standalone builtin clone failed: err=%v res=%+v", err, res)
	}
	outUD := res[0].FullPath

	var ls map[string]any
	if raw, err := os.ReadFile(filepath.Join(outUD, "Local State")); err != nil {
		t.Fatal(err)
	} else if err := json.Unmarshal(raw, &ls); err != nil {
		t.Fatal(err)
	}
	if intl, _ := ls["intl"].(map[string]any); intl["app_locale"] != "zh-TW" {
		t.Fatalf("Local State intl.app_locale = %v, want zh-TW", intl["app_locale"])
	}
	if og, _ := ls["optimization_guide"].(map[string]any); og["on_device_foundational_model_user_settings"] != false {
		t.Fatalf("Local State on_device_foundational_model_user_settings = %v, want false", og["on_device_foundational_model_user_settings"])
	}
	if profLS, ok := ls["profile"].(map[string]any); ok {
		if _, hasCache := profLS["info_cache"]; hasCache {
			t.Fatalf("expected no info_cache in built-in Local State, got %v", profLS)
		}
	}
	lsBytes, _ := json.Marshal(ls)
	if !strings.Contains(string(lsBytes), "temporary-unexpire-flags-m150@1") {
		t.Fatalf("expected temporary-unexpire-flags-m150@1 in Local State, got %s", string(lsBytes))
	}

	var prefs map[string]any
	if raw, err := os.ReadFile(filepath.Join(outUD, "Default", "Preferences")); err != nil {
		t.Fatal(err)
	} else if err := json.Unmarshal(raw, &prefs); err != nil {
		t.Fatal(err)
	}
	if intl, _ := prefs["intl"].(map[string]any); intl["accept_languages"] != "zh-TW,zh-CN,zh" {
		t.Fatalf("Preferences intl.accept_languages = %v, want zh-TW,zh-CN,zh", intl["accept_languages"])
	}
	if bm, _ := prefs["background_mode"].(map[string]any); bm["enabled"] != false {
		t.Fatalf("Preferences background_mode.enabled = %v, want false", bm["enabled"])
	}
	prof, _ := prefs["profile"].(map[string]any)
	if prof["name"] != "立体音 02" {
		t.Fatalf("Preferences profile.name = %v, want 立体音 02", prof["name"])
	}
	if dcs, _ := prof["default_content_setting_values"].(map[string]any); dcs["popups"] != float64(1) {
		t.Fatalf("Preferences popups = %v, want 1", dcs["popups"])
	}
	if med, ok := prefs["media"].(map[string]any); ok {
		if _, hasAudioIn := med["audio_input"]; hasAudioIn {
			t.Fatalf("expected no hardcoded audio_input in built-in Preferences, got %v", med)
		}
	}

	bmRaw, err := os.ReadFile(filepath.Join(outUD, "Default", "Bookmarks"))
	if err != nil {
		t.Fatal(err)
	}
	var bmJSON map[string]any
	if err := json.Unmarshal(bmRaw, &bmJSON); err != nil {
		t.Fatalf("invalid Bookmarks JSON: %v", err)
	}
	for _, url := range []string{"https://www.facebook.com/", "https://www.youtube.com/"} {
		if !strings.Contains(string(bmRaw), url) {
			t.Fatalf("Bookmarks missing %q", url)
		}
	}

	// InitMasterTemplate(seedAudioFlags=true) inherits zh-TW, AI toggle, Bookmarks, and versioned flag.
	mTrue, _, err := InitMasterTemplate(filepath.Join(root, "masters"), "chrome", "MasterSeed", 150, true)
	if err != nil {
		t.Fatal(err)
	}
	mTrueLS, _ := os.ReadFile(filepath.Join(mTrue, "user-data", "Local State"))
	for _, want := range []string{`"app_locale": "zh-TW"`, `"on_device_foundational_model_user_settings": false`, "temporary-unexpire-flags-m150@1"} {
		if !strings.Contains(string(mTrueLS), want) {
			t.Fatalf("master(seed=true) Local State missing %q:\n%s", want, string(mTrueLS))
		}
	}
	if mTrueBM, err := os.ReadFile(filepath.Join(mTrue, "user-data", "Default", "Bookmarks")); err != nil || !strings.Contains(string(mTrueBM), "https://www.youtube.com/") {
		t.Fatalf("master(seed=true) missing Bookmarks: err=%v", err)
	}

	// InitMasterTemplate(seedAudioFlags=false) still inherits zh-TW and Bookmarks without enabled_labs_experiments.
	mFalse, _, err := InitMasterTemplate(filepath.Join(root, "masters"), "edge", "MasterNoSeed", 150, false)
	if err != nil {
		t.Fatal(err)
	}
	mFalseLS, _ := os.ReadFile(filepath.Join(mFalse, "user-data", "Local State"))
	if strings.Contains(string(mFalseLS), "enabled_labs_experiments") {
		t.Fatalf("master(seed=false) should omit enabled_labs_experiments:\n%s", string(mFalseLS))
	}
	if !strings.Contains(string(mFalseLS), `"app_locale": "zh-TW"`) || !strings.Contains(string(mFalseLS), `"on_device_foundational_model_user_settings": false`) {
		t.Fatalf("master(seed=false) missing zh-TW or AI toggle:\n%s", string(mFalseLS))
	}
	if mFalseBM, err := os.ReadFile(filepath.Join(mFalse, "user-data", "Default", "Bookmarks")); err != nil || !strings.Contains(string(mFalseBM), "https://www.facebook.com/") {
		t.Fatalf("master(seed=false) missing Bookmarks: err=%v", err)
	}
}

func TestBuiltinEmbedPerBrowserOverrides(t *testing.T) {
	root := t.TempDir()
	ctx := CloneContext{
		TemplatesDir: filepath.Join(root, "templates"),
		Browsers: map[string]BrowserEntry{
			"edge":  {ID: "edge", DisplayName: "Microsoft Edge", ShortLabel: "Edge", MajorVersion: 150, Installed: true},
			"brave": {ID: "brave", DisplayName: "Brave", ShortLabel: "Brave", MajorVersion: 150, Installed: true},
			"whale": {ID: "whale", DisplayName: "Naver Whale", ShortLabel: "Whale", MajorVersion: 150, Installed: true},
			"iron":  {ID: "iron", DisplayName: "SRWare Iron", ShortLabel: "Iron", MajorVersion: 150, Installed: true},
		},
	}

	res, err := ExecuteCloneBatch(ctx, CloneBatchRequest{
		Mode:              ModeStandalone,
		StandaloneRootDir: filepath.Join(root, "StandaloneOut"),
		CleanClientID:     true,
		Items: []BrowserCloneItem{
			{BrowserID: "edge", Checked: true, Source: SourceBuiltin, Count: 1},
			{BrowserID: "brave", Checked: true, Source: SourceBuiltin, Count: 1},
			{BrowserID: "whale", Checked: true, Source: SourceBuiltin, Count: 1},
			{BrowserID: "iron", Checked: true, Source: SourceBuiltin, Count: 1},
		},
	})
	if err != nil || len(res) != 4 {
		t.Fatalf("ExecuteCloneBatch failed: err=%v res=%+v", err, res)
	}
	byID := make(map[string]string, 4)
	for _, r := range res {
		if r.Err != nil {
			t.Fatalf("clone %s error: %v", r.BrowserID, r.Err)
		}
		byID[r.BrowserID] = r.FullPath
		if _, err := os.Stat(filepath.Join(r.FullPath, "embed_overrides")); !os.IsNotExist(err) {
			t.Fatalf("embed_overrides leaked into %s", r.FullPath)
		}
	}

	// Verify baseline retention + no skipped/dangerous keys across all 4 browsers.
	for _, bid := range []string{"edge", "brave", "whale", "iron"} {
		ud := byID[bid]
		lsBytes, _ := os.ReadFile(filepath.Join(ud, "Local State"))
		lsStr := string(lsBytes)
		for _, want := range []string{`"app_locale": "zh-TW"`, `"on_device_foundational_model_user_settings": false`, "temporary-unexpire-flags-m150@1"} {
			if !strings.Contains(lsStr, want) {
				t.Fatalf("%s Local State missing %q:\n%s", bid, want, lsStr)
			}
		}
		prefsBytes, _ := os.ReadFile(filepath.Join(ud, "Default", "Preferences"))
		prefsStr := string(prefsBytes)
		for _, want := range []string{`"accept_languages": "zh-TW,zh-CN,zh"`, `"enabled": false`, `"popups": 1`} {
			if !strings.Contains(prefsStr, want) {
				t.Fatalf("%s Preferences missing %q:\n%s", bid, want, prefsStr)
			}
		}
		for _, drop := range []string{"audio_input", "clear_data_on_exit", "fingerprintingV2", "remove_profile_on_app_terminating"} {
			if strings.Contains(prefsStr, drop) {
				t.Fatalf("%s Preferences should not contain %q:\n%s", bid, drop, prefsStr)
			}
		}
		if bm, err := os.ReadFile(filepath.Join(ud, "Default", "Bookmarks")); err != nil || !strings.Contains(string(bm), "https://www.youtube.com/") {
			t.Fatalf("%s missing Bookmarks: err=%v", bid, err)
		}
	}

	// Browser-specific deep-merged fields.
	edgeLS, _ := os.ReadFile(filepath.Join(byID["edge"], "Local State"))
	edgePrefs, _ := os.ReadFile(filepath.Join(byID["edge"], "Default", "Preferences"))
	if !strings.Contains(string(edgeLS), "edge_copilot_mode_enabled_state") || !strings.Contains(string(edgePrefs), `"notifications": 2`) || !strings.Contains(string(edgePrefs), "edge_shopping_assistant_enabled") {
		t.Fatalf("edge override fields missing; ls=%s\nprefs=%s", string(edgeLS), string(edgePrefs))
	}

	braveLS, _ := os.ReadFile(filepath.Join(byID["brave"], "Local State"))
	bravePrefs, _ := os.ReadFile(filepath.Join(byID["brave"], "Default", "Preferences"))
	if !strings.Contains(string(braveLS), `"tor_disabled": true`) || !strings.Contains(string(bravePrefs), `"ai_chat"`) || !strings.Contains(string(bravePrefs), `"show_tab_groups": false`) {
		t.Fatalf("brave override fields missing; ls=%s\nprefs=%s", string(braveLS), string(bravePrefs))
	}

	whaleLS, _ := os.ReadFile(filepath.Join(byID["whale"], "Local State"))
	whalePrefs, _ := os.ReadFile(filepath.Join(byID["whale"], "Default", "Preferences"))
	if !strings.Contains(string(whaleLS), `"aware_mode"`) || !strings.Contains(string(whalePrefs), "uninstalled_default_extensions") || !strings.Contains(string(whalePrefs), `"pin_on_ntp": true`) {
		t.Fatalf("whale override fields missing; ls=%s\nprefs=%s", string(whaleLS), string(whalePrefs))
	}

	// Iron must fall back cleanly to baseline with none of Edge/Brave/Whale specific keys.
	ironPrefs, _ := os.ReadFile(filepath.Join(byID["iron"], "Default", "Preferences"))
	for _, foreign := range []string{"edge_shopping_assistant_enabled", "brave_ads", "uninstalled_default_extensions"} {
		if strings.Contains(string(ironPrefs), foreign) {
			t.Fatalf("iron Preferences unexpectedly contains %q:\n%s", foreign, string(ironPrefs))
		}
	}
}

func TestTrimTemplateMultiBrowserComponentsAndTelemetry(t *testing.T) {
	mustWrite := func(p string, data []byte) {
		t.Helper()
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, data, 0o644); err != nil {
			t.Fatal(err)
		}
	}

	// Case 1: Component extensions (loc=5, loc=10) are dynamically detected & dropped alongside empty nested Extension Settings.
	udComp := filepath.Join(t.TempDir(), "user-data")
	defComp := filepath.Join(udComp, "Default")
	mustWrite(filepath.Join(defComp, "Extensions", "compextfiveaaaa", "1.0_0", "manifest.json"), []byte(`{"name":"comp5"}`))
	mustWrite(filepath.Join(defComp, "Extensions", "compexttenaaaaa", "1.0_0", "manifest.json"), []byte(`{"name":"comp10"}`))
	mustWrite(filepath.Join(defComp, "Local Extension Settings", "jdiccldimpdaibmpdkjnbmckianbfold", "MANIFEST-000001"), []byte("hdr"))
	mustWrite(filepath.Join(defComp, "Secure Preferences"), []byte(`{"extensions":{"settings":{"compextfiveaaaa":{"location":5},"compexttenaaaaa":{"location":10}}},"protection":{"super_mac":"DROP"}}`))
	mustWrite(filepath.Join(defComp, "Preferences"), []byte(`{
  "ai_settings":{"chat_callout_last_shown_time":"123","chat_panel_pinned":false},
  "edge":{"bookmarks":{"last_dup_info_record_time":"99"},"services":{"signin_scoped_device_id":"dev-edge"},"sleeping_tabs":{"enabled":false}},
  "edge_rewards":{"cache_data":"CAA=","show":false},
  "extensions":{"install_signature":{"ids":["x"]},"microsoft_install_signature":{"ids":["y"]}},
  "muid":{"values_seen":["MUID1"]},
  "profile":{"content_settings":{"exceptions":{"trackers_data":{"https://a.test:443,*":{"setting":{"count":1}}}}},"edge_profile_id":"pid-1","name":"立体音 01"}
}`))
	mustWrite(filepath.Join(udComp, "Local State"), []byte(`{
  "brave":{"brave_ads":{"ohttp":{}},"misc_metrics":{"fp_hashes":{"canvas":[1]}},"p3a":{"enabled":false,"randomness_meta":{"express":{}}},"stats":{"first_check_made":true,"reporting_enabled":false}},
  "p3a":{"activation_dates":{}},
  "profile":{"info_cache":{"Default":{"edge_muid":"EMUID1","name":"立体音 01"}},"last_used":"Default"},
  "telemetry_client":{"host_telclient_path":"abc","sample_id":1},
  "user_log":{"clientid":"whale-cid"},
  "whale":{"tweak":{"whale_free_hosts":["a.com"]}}
}`))

	if _, err := TrimTemplateUserData(udComp, TrimOptions{SanitizeIdentity: true}); err != nil {
		t.Fatalf("TrimTemplateUserData component/telemetry: %v", err)
	}
	for _, gone := range []string{
		filepath.Join(defComp, "Extensions"),
		filepath.Join(defComp, "Local Extension Settings", "jdiccldimpdaibmpdkjnbmckianbfold"),
		filepath.Join(defComp, "Local Extension Settings"),
		filepath.Join(defComp, "Secure Preferences"),
	} {
		if _, err := os.Stat(gone); !os.IsNotExist(err) {
			t.Fatalf("expected %s removed, err=%v", gone, err)
		}
	}

	lsRaw, _ := os.ReadFile(filepath.Join(udComp, "Local State"))
	lsStr := string(lsRaw)
	for _, banned := range []string{"fp_hashes", "misc_metrics", "randomness_meta", `"activation_dates"`, "telemetry_client", "user_log", "whale-cid", "edge_muid", "last_used", "whale_free_hosts", "first_check_made", "brave_ads"} {
		if strings.Contains(lsStr, banned) {
			t.Fatalf("Local State still contains %q:\n%s", banned, lsStr)
		}
	}
	for _, kept := range []string{`"enabled": false`, `"reporting_enabled": false`, `"name": "立体音 01"`} {
		if !strings.Contains(lsStr, kept) {
			t.Fatalf("Local State missing %q:\n%s", kept, lsStr)
		}
	}

	prefsRaw, _ := os.ReadFile(filepath.Join(defComp, "Preferences"))
	prefsStr := string(prefsRaw)
	for _, banned := range []string{"microsoft_install_signature", "install_signature", "MUID1", "signin_scoped_device_id", "edge_profile_id", "trackers_data", "last_dup_info_record_time", "cache_data", "chat_callout_last_shown_time"} {
		if strings.Contains(prefsStr, banned) {
			t.Fatalf("Preferences still contains %q:\n%s", banned, prefsStr)
		}
	}
	for _, kept := range []string{"sleeping_tabs", "edge_rewards", `"show": false`, "chat_panel_pinned"} {
		if !strings.Contains(prefsStr, kept) {
			t.Fatalf("Preferences missing %q:\n%s", kept, prefsStr)
		}
	}

	// Case 2: Non-empty user extension (loc=1) preserves its folder, Secure Preferences, and signatures.
	udUser := filepath.Join(t.TempDir(), "user-data")
	defUser := filepath.Join(udUser, "Default")
	mustWrite(filepath.Join(defUser, "Extensions", "userstoreextaaa", "1.0_0", "manifest.json"), []byte(`{"name":"user"}`))
	mustWrite(filepath.Join(defUser, "Extensions", "compextfiveaaaa", "1.0_0", "manifest.json"), []byte(`{"name":"comp5"}`))
	mustWrite(filepath.Join(defUser, "Secure Preferences"), []byte(`{"extensions":{"settings":{"compextfiveaaaa":{"location":5},"userstoreextaaa":{"location":1}}}}`))
	mustWrite(filepath.Join(defUser, "Preferences"), []byte(`{"extensions":{"install_signature":{"ids":["userstoreextaaa"]},"microsoft_install_signature":{"ids":["y"]}}}`))

	if _, err := TrimTemplateUserData(udUser, TrimOptions{SanitizeIdentity: true}); err != nil {
		t.Fatalf("TrimTemplateUserData mixed ext: %v", err)
	}
	if _, err := os.Stat(filepath.Join(defUser, "Extensions", "userstoreextaaa")); err != nil {
		t.Fatalf("expected loc=1 user extension kept, err=%v", err)
	}
	if _, err := os.Stat(filepath.Join(defUser, "Extensions", "compextfiveaaaa")); !os.IsNotExist(err) {
		t.Fatalf("expected loc=5 component extension removed, err=%v", err)
	}
	if _, err := os.Stat(filepath.Join(defUser, "Secure Preferences")); err != nil {
		t.Fatalf("expected Secure Preferences kept when loc=1 user ext exists, err=%v", err)
	}
	prefsUser, _ := os.ReadFile(filepath.Join(defUser, "Preferences"))
	if !strings.Contains(string(prefsUser), "microsoft_install_signature") || !strings.Contains(string(prefsUser), "install_signature") {
		t.Fatalf("expected install signatures kept when user ext exists: %s", string(prefsUser))
	}
}

func TestExecuteCloneBatchFallbackAudioInput(t *testing.T) {
	root := t.TempDir()
	tplRoot := filepath.Join(root, "templates")
	chromeUD := filepath.Join(root, "ChromeUD")
	edgeUD := filepath.Join(root, "EdgeUD")

	impDir, impMeta, err := InitMasterTemplate(tplRoot, "brave", "ExplicitMicTpl", 150, true)
	if err != nil {
		t.Fatal(err)
	}
	impPrefsPath := filepath.Join(impDir, "user-data", "Default", "Preferences")
	if err := os.WriteFile(impPrefsPath, []byte(`{"media":{"audio_input":{"user_preference_ranking":["Custom Mic"]}}}`), 0o644); err != nil {
		t.Fatal(err)
	}

	ctx := CloneContext{
		TemplatesDir: tplRoot,
		Browsers: map[string]BrowserEntry{
			"chrome": {ID: "chrome", DisplayName: "Google Chrome", ShortLabel: "Chrome", MajorVersion: 150, EffectiveUserDataDir: chromeUD, Installed: true},
			"edge":   {ID: "edge", DisplayName: "Microsoft Edge", ShortLabel: "Edge", MajorVersion: 150, EffectiveUserDataDir: edgeUD, Installed: true},
			"brave":  {ID: "brave", DisplayName: "Brave", ShortLabel: "Brave", MajorVersion: 150, EffectiveUserDataDir: filepath.Join(root, "BraveUD"), Installed: true},
		},
	}

	// 1. ModeUserData writes fallbackAudioInput when template has none, and preserves explicit ranking on imported template.
	resUD, err := ExecuteCloneBatch(ctx, CloneBatchRequest{
		Mode: ModeUserData,
		Items: []BrowserCloneItem{
			{BrowserID: "chrome", Checked: true, Source: SourceBuiltin, Count: 1, FallbackAudioInputRanking: []string{"2- Voicemeeter Out B1 (VB-Audio Voicemeeter VAIO)", "default"}},
			{BrowserID: "brave", Checked: true, Source: SourceImported, TemplateID: impMeta.ID, Count: 1, FallbackAudioInputRanking: []string{"CABLE Output", "default"}},
		},
	})
	if err != nil || len(resUD) != 2 || resUD[0].Err != nil || resUD[1].Err != nil {
		t.Fatalf("ModeUserData clone failed: err=%v res=%+v", err, resUD)
	}
	cPrefs, _ := os.ReadFile(filepath.Join(resUD[0].FullPath, "Preferences"))
	if !strings.Contains(string(cPrefs), "2- Voicemeeter Out B1 (VB-Audio Voicemeeter VAIO)") {
		t.Fatalf("expected fallback audio_input in ModeUserData Preferences, got:\n%s", string(cPrefs))
	}
	bPrefs, _ := os.ReadFile(filepath.Join(resUD[1].FullPath, "Preferences"))
	if !strings.Contains(string(bPrefs), `"Custom Mic"`) || strings.Contains(string(bPrefs), "CABLE Output") {
		t.Fatalf("expected explicit imported audio_input preserved, got:\n%s", string(bPrefs))
	}

	// 2. ModeStandalone also writes fallbackAudioInput into Default/Preferences.
	resSA, err := ExecuteCloneBatch(ctx, CloneBatchRequest{
		Mode:              ModeStandalone,
		StandaloneRootDir: filepath.Join(root, "StandaloneOut"),
		CleanClientID:     true,
		Items: []BrowserCloneItem{
			{BrowserID: "edge", Checked: true, Source: SourceBuiltin, Count: 1, FallbackAudioInputRanking: []string{"Voicemeeter Out B2 (VB-Audio Voicemeeter VAIO)", "default"}},
		},
	})
	if err != nil || len(resSA) != 1 || resSA[0].Err != nil {
		t.Fatalf("ModeStandalone clone failed: err=%v res=%+v", err, resSA)
	}
	ePrefs, _ := os.ReadFile(filepath.Join(resSA[0].FullPath, "Default", "Preferences"))
	if !strings.Contains(string(ePrefs), "Voicemeeter Out B2 (VB-Audio Voicemeeter VAIO)") {
		t.Fatalf("expected fallback audio_input in ModeStandalone Default/Preferences, got:\n%s", string(ePrefs))
	}
}

func TestRegisterProfilesInLocalState(t *testing.T) {
	root := t.TempDir()
	ud := filepath.Join(root, "ChromeUD")
	if err := os.MkdirAll(ud, 0o755); err != nil {
		t.Fatal(err)
	}
	lsPath := filepath.Join(ud, "Local State")
	origJSON := `{
  "custom_ts": 13441462722455012,
  "profile": {
    "info_cache": {
      "Default": {
        "name": "DailyWork",
        "is_using_default_name": false
      }
    },
    "profiles_order": ["Default"]
  }
}`
	if err := os.WriteFile(lsPath, []byte(origJSON), 0o644); err != nil {
		t.Fatal(err)
	}

	regs := []ProfileRegistration{
		{DirName: "Default", DisplayName: "ShouldNotOverwrite"},
		{DirName: "Profile-Stereo01", DisplayName: "立体音 01"},
		{DirName: "Profile-Stereo02", DisplayName: "立体音 02"},
	}

	// 1. Refuses when browser process is running and leaves Local State untouched.
	if _, _, err := RegisterProfilesInLocalState(ud, `C:\chrome.exe`, regs, func(string) (bool, error) {
		return true, nil
	}, time.Now()); !errors.Is(err, ErrBrowserRunning) {
		t.Fatalf("expected ErrBrowserRunning when runningCheck=true, got %v", err)
	}
	got1, _ := os.ReadFile(lsPath)
	if string(got1) != origJSON {
		t.Fatalf("Local State modified while running! got:\n%s", string(got1))
	}

	// 2. Refuses when SingletonLock exists even if runningCheck=false.
	lockPath := filepath.Join(ud, "SingletonLock")
	if err := os.WriteFile(lockPath, []byte("lock"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, _, err := RegisterProfilesInLocalState(ud, `C:\chrome.exe`, regs, func(string) (bool, error) {
		return false, nil
	}, time.Now()); !errors.Is(err, ErrBrowserRunning) {
		t.Fatalf("expected ErrBrowserRunning when SingletonLock present, got %v", err)
	}
	got2, _ := os.ReadFile(lsPath)
	if string(got2) != origJSON {
		t.Fatalf("Local State modified while SingletonLock present! got:\n%s", string(got2))
	}
	_ = os.Remove(lockPath)

	// 3. Succeeds when closed: creates .bak, preserves 17-digit int and Default, appends profiles_order.
	t0 := time.Date(2026, 12, 11, 11, 0, 0, 0, time.Local)
	statuses, bak, err := RegisterProfilesInLocalState(ud, `C:\chrome.exe`, regs, func(string) (bool, error) {
		return false, nil
	}, t0)
	if err != nil {
		t.Fatalf("RegisterProfilesInLocalState closed: %v", err)
	}
	if !strings.HasSuffix(bak, ".bak") {
		t.Fatalf("expected .bak path, got %q", bak)
	}
	if statuses["Default"] != LocalStateRegExisting ||
		statuses["Profile-Stereo01"] != LocalStateRegWritten ||
		statuses["Profile-Stereo02"] != LocalStateRegWritten {
		t.Fatalf("unexpected statuses: %+v", statuses)
	}
	rawAfter, err := os.ReadFile(lsPath)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(rawAfter), "13441462722455012") {
		t.Fatalf("17-digit integer lost precision:\n%s", string(rawAfter))
	}
	var parsed map[string]any
	if err := json.Unmarshal(rawAfter, &parsed); err != nil {
		t.Fatal(err)
	}
	prof := parsed["profile"].(map[string]any)
	ic := prof["info_cache"].(map[string]any)
	def := ic["Default"].(map[string]any)
	if def["name"] != "DailyWork" {
		t.Fatalf("Default entry overwritten: %+v", def)
	}
	p1 := ic["Profile-Stereo01"].(map[string]any)
	if p1["name"] != "立体音 01" || p1["shortcut_name"] != "立体音 01" ||
		p1["is_using_default_name"] != false || p1["is_ephemeral"] != false || p1["is_omitted_from_profile_list"] != false {
		t.Fatalf("unexpected Profile-Stereo01 entry: %+v", p1)
	}
	order := prof["profiles_order"].([]any)
	if len(order) != 3 || order[0] != "Default" || order[1] != "Profile-Stereo01" || order[2] != "Profile-Stereo02" {
		t.Fatalf("unexpected profiles_order: %+v", order)
	}

	// 4. Re-running with already-registered profiles returns LocalStateRegExisting and creates no extra .bak.
	statuses2, bak2, err := RegisterProfilesInLocalState(ud, `C:\chrome.exe`, regs, func(string) (bool, error) {
		return false, nil
	}, t0.Add(time.Minute))
	if err != nil {
		t.Fatalf("second RegisterProfilesInLocalState: %v", err)
	}
	if bak2 != "" {
		t.Fatalf("expected no extra backup when nothing changed, got %q", bak2)
	}
	for _, k := range []string{"Default", "Profile-Stereo01", "Profile-Stereo02"} {
		if statuses2[k] != LocalStateRegExisting {
			t.Fatalf("statuses2[%s] = %q, want %q", k, statuses2[k], LocalStateRegExisting)
		}
	}

	// 5. ExecuteCloneBatch caps Count: 25 to MaxCloneCountPerBrowser (3).
	capUD := filepath.Join(root, "CapUD")
	capRes, err := ExecuteCloneBatch(CloneContext{
		Browsers: map[string]BrowserEntry{
			"chrome": {ID: "chrome", DisplayName: "Google Chrome", ShortLabel: "Chrome", MajorVersion: 150, EffectiveUserDataDir: capUD, Installed: true},
		},
		TemplatesDir: filepath.Join(root, "tpls"),
	}, CloneBatchRequest{
		Mode:  ModeUserData,
		Items: []BrowserCloneItem{{BrowserID: "chrome", Checked: true, Source: SourceBuiltin, Count: 25}},
	})
	if err != nil {
		t.Fatalf("ExecuteCloneBatch cap test: %v", err)
	}
	if len(capRes) != MaxCloneCountPerBrowser {
		t.Fatalf("expected %d cloned profiles (capped from 25), got %d", MaxCloneCountPerBrowser, len(capRes))
	}
}

func TestCloneSafetyAndLockChecks(t *testing.T) {
	root := t.TempDir()
	ud := filepath.Join(root, "UserData")
	chromeExe := filepath.Join(root, "chrome.exe")
	_ = os.WriteFile(chromeExe, []byte("exe"), 0o644)

	ctx := CloneContext{
		Browsers: map[string]BrowserEntry{
			"chrome": {ID: "chrome", DisplayName: "Google Chrome", ShortLabel: "Chrome", MajorVersion: 150, EffectiveUserDataDir: ud, Installed: true},
		},
		TemplatesDir: filepath.Join(root, "tpls"),
	}

	// 1. Reject traversal, Windows reserved names, and Chromium reserved Profile names.
	for _, badPrefix := range []string{"../escape", `sub\dir`, "CON.", "Profile "} {
		res, err := ExecuteCloneBatch(ctx, CloneBatchRequest{
			Mode:      ModeUserData,
			DirPrefix: badPrefix,
			Items:     []BrowserCloneItem{{BrowserID: "chrome", Checked: true, Source: SourceBuiltin, Count: 1}},
		})
		if err != nil {
			t.Fatalf("ExecuteCloneBatch(%q) top-level err=%v", badPrefix, err)
		}
		if len(res) != 1 || res[0].Err == nil {
			t.Fatalf("expected rejection for DirPrefix %q, got %+v", badPrefix, res)
		}
	}

	// 2. ModeUserData NEVER overwrites existing directories even when SkipExisting=false.
	existingPrefs := filepath.Join(ud, "Profile-Stereo01", "Preferences")
	if err := os.MkdirAll(filepath.Dir(existingPrefs), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(existingPrefs, []byte("sentinel"), 0o644); err != nil {
		t.Fatal(err)
	}
	resNoSkip, err := ExecuteCloneBatch(ctx, CloneBatchRequest{
		Mode:         ModeUserData,
		SkipExisting: false,
		Items:        []BrowserCloneItem{{BrowserID: "chrome", Checked: true, Source: SourceBuiltin, Count: 1}},
	})
	if err != nil || len(resNoSkip) != 1 || resNoSkip[0].Err == nil || !strings.Contains(resNoSkip[0].Err.Error(), "禁止覆盖") {
		t.Fatalf("expected overwrite refusal, got err=%v res=%+v", err, resNoSkip)
	}
	if got, _ := os.ReadFile(existingPrefs); string(got) != "sentinel" {
		t.Fatalf("existing Preferences modified! got=%q", string(got))
	}

	// 3. MergeAudioFlagsIntoLocalState rejects nil runningCheck and SingletonLock lockfile.
	if _, err := MergeAudioFlagsIntoLocalState(ud, chromeExe, 150, nil, time.Now()); err == nil {
		t.Fatal("expected MergeAudioFlagsIntoLocalState to reject nil runningCheck")
	}
	_ = os.WriteFile(filepath.Join(ud, "SingletonLock"), []byte("1234"), 0o644)
	if _, err := MergeAudioFlagsIntoLocalState(ud, chromeExe, 150, func(string) (bool, error) {
		return false, nil
	}, time.Now()); !errors.Is(err, ErrBrowserRunning) {
		t.Fatalf("expected ErrBrowserRunning on SingletonLock, got %v", err)
	}
}

func TestBrowserTemplatePathTraversalAndReservedNames(t *testing.T) {
	root := t.TempDir()
	tplRoot := filepath.Join(root, "templates")

	// 1. Importing a ZIP whose template.meta.json contains traversal browser_id must sanitize BrowserID and stay under tplRoot.
	travZip := filepath.Join(root, "trav.zip")
	{
		f, err := os.Create(travZip)
		if err != nil {
			t.Fatal(err)
		}
		zw := zip.NewWriter(f)
		w1, _ := zw.Create("template.meta.json")
		_, _ = w1.Write([]byte(`{"id":"ok-tpl","name":"Trav","browser_id":"../../escape"}`))
		w2, _ := zw.Create("user-data/First Run")
		_, _ = w2.Write([]byte{})
		_ = zw.Close()
		_ = f.Close()
	}
	res := ImportTemplateZips([]string{travZip}, tplRoot)
	if len(res.Errors) != 0 || len(res.Imported) != 1 {
		t.Fatalf("unexpected import result: %+v", res)
	}
	if strings.Contains(res.Imported[0].BrowserID, "..") || strings.ContainsAny(res.Imported[0].BrowserID, `/\`) {
		t.Fatalf("expected sanitized BrowserID, got %q", res.Imported[0].BrowserID)
	}
	placedDir, rerr := ResolveTemplateDir(tplRoot, res.Imported[0].BrowserID, res.Imported[0].ID)
	if rerr != nil {
		t.Fatalf("ResolveTemplateDir failed for imported template: %v", rerr)
	}
	if _, serr := os.Stat(filepath.Join(placedDir, "template.meta.json")); serr != nil {
		t.Fatalf("expected imported template inside tplRoot, stat err=%v", serr)
	}

	// 2. ResolveTemplateDir and resolveTemplateUserData reject traversal.
	for _, tc := range [][2]string{{"../evil", "ok"}, {"chrome", "../../evil"}, {".", "ok"}, {"chrome", "."}} {
		if _, err := ResolveTemplateDir(tplRoot, tc[0], tc[1]); err == nil {
			t.Fatalf("expected ResolveTemplateDir rejection for (%q, %q)", tc[0], tc[1])
		}
		if _, _, err := resolveTemplateUserData(tplRoot, BrowserCloneItem{
			BrowserID:  tc[0],
			Source:     SourceImported,
			TemplateID: tc[1],
		}); err == nil {
			t.Fatalf("expected resolveTemplateUserData rejection for (%q, %q)", tc[0], tc[1])
		}
	}

	// 3. validateCloneDirName rejects "CON ." (with trailing-space stem) and "CONIN$".
	for _, badName := range []string{"CON .", "CON .01", "CONIN$", "CONOUT$"} {
		if _, err := validateCloneDirName(root, "Profile-Stereo", badName, ModeUserData); err == nil {
			t.Fatalf("expected validateCloneDirName to reject %q", badName)
		}
	}
}
