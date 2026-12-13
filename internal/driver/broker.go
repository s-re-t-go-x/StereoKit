package driver

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"golang.org/x/sys/windows"

	"stereo-kit/internal/filesafety"
)

// ProtectedDirSDDL grants full control ONLY to SYSTEM (SY) and Builtin Administrators (BA) with protected inheritance (SEC-04).
const ProtectedDirSDDL = "D:P(A;OICI;FA;;;SY)(A;OICI;FA;;;BA)"

const brokerInstallTimeout = 15 * time.Minute

// FindSetupExeInDir picks the first allowed official setup executable name in dir.
func FindSetupExeInDir(dir string, allowedNames []string) (string, error) {
	for _, name := range allowedNames {
		p := filepath.Join(dir, name)
		if info, err := os.Stat(p); err == nil && !info.IsDir() {
			return p, nil
		}
	}
	return "", fmt.Errorf("未在解压目录中找到受信任的安装程序 (%v)", allowedNames)
}

// PrepareLocalInstallPayload handles .zip extraction or direct .exe selection and verifies signature/SHA-256.
func PrepareLocalInstallPayload(
	v Verifier,
	entry DriverCatalogEntry,
	srcPath string,
	workTempDir string,
	expectedSourceSHA256 string,
) (exePath string, sha256Hex string, err error) {
	ext := strings.ToLower(filepath.Ext(srcPath))
	switch ext {
	case ".zip":
		if expectedSourceSHA256 != "" {
			got, err := v.FileSHA256(srcPath)
			if err != nil {
				return "", "", err
			}
			if !strings.EqualFold(got, expectedSourceSHA256) {
				return "", "", fmt.Errorf("压缩包 SHA-256 复核失败 (got=%s, want=%s)", got, expectedSourceSHA256)
			}
		}
		extractDir := filepath.Join(workTempDir, "extracted")
		if err := filesafety.ExtractZipSafe(srcPath, extractDir, filesafety.DefaultZipLimits); err != nil {
			return "", "", fmt.Errorf("安全解压失败: %w", err)
		}
		exe, err := FindSetupExeInDir(extractDir, entry.AllowedExeNames)
		if err != nil {
			return "", "", err
		}
		sha, err := VerifyExecutableSignature(v, exe, entry.ExpectedThumbprint, "")
		if err != nil {
			return "", "", err
		}
		return exe, sha, nil
	case ".exe":
		sha, err := VerifyExecutableSignature(v, srcPath, entry.ExpectedThumbprint, expectedSourceSHA256)
		if err != nil {
			return "", "", err
		}
		return srcPath, sha, nil
	default:
		return "", "", fmt.Errorf("不支持的安装包扩展名: %s", ext)
	}
}

// CreateProtectedStagingDir creates a unique directory under baseDir (e.g. %ProgramFiles%)
// locked down with ProtectedDirSDDL (Administrators + SYSTEM only) and verifies ownership (SEC-04).
func CreateProtectedStagingDir(baseDir string) (string, error) {
	var rnd [8]byte
	if _, err := rand.Read(rnd[:]); err != nil {
		return "", err
	}
	dir := filepath.Join(baseDir, "StereoKitSetup_"+hex.EncodeToString(rnd[:]))
	if err := os.Mkdir(dir, 0o700); err != nil {
		return "", err
	}
	adminSID, err := windows.CreateWellKnownSid(windows.WinBuiltinAdministratorsSid)
	if err != nil {
		_ = os.RemoveAll(dir)
		return "", fmt.Errorf("CreateWellKnownSid(Administrators): %w", err)
	}
	systemSID, err := windows.CreateWellKnownSid(windows.WinLocalSystemSid)
	if err != nil {
		_ = os.RemoveAll(dir)
		return "", fmt.Errorf("CreateWellKnownSid(SYSTEM): %w", err)
	}
	sd, err := windows.SecurityDescriptorFromString(ProtectedDirSDDL)
	if err != nil {
		_ = os.RemoveAll(dir)
		return "", fmt.Errorf("parse SDDL: %w", err)
	}
	dacl, _, err := sd.DACL()
	if err != nil {
		_ = os.RemoveAll(dir)
		return "", fmt.Errorf("extract DACL: %w", err)
	}
	if err := windows.SetNamedSecurityInfo(
		dir,
		windows.SE_FILE_OBJECT,
		windows.OWNER_SECURITY_INFORMATION|windows.DACL_SECURITY_INFORMATION|windows.PROTECTED_DACL_SECURITY_INFORMATION,
		adminSID,
		nil,
		dacl,
		nil,
	); err != nil {
		_ = os.RemoveAll(dir)
		return "", fmt.Errorf("SetNamedSecurityInfo(%s): %w", dir, err)
	}
	sdOut, err := windows.GetNamedSecurityInfo(dir, windows.SE_FILE_OBJECT, windows.OWNER_SECURITY_INFORMATION)
	if err != nil {
		_ = os.RemoveAll(dir)
		return "", fmt.Errorf("GetNamedSecurityInfo(%s): %w", dir, err)
	}
	owner, _, err := sdOut.Owner()
	if err != nil || owner == nil || (!owner.Equals(adminSID) && !owner.Equals(systemSID)) {
		_ = os.RemoveAll(dir)
		return "", fmt.Errorf("protected staging directory owner verification failed (%v)", err)
	}
	return dir, nil
}

// RunProtectedElevatedInstall runs inside the elevated SEC-11 process:
// creates an ACL-protected staging dir under %ProgramFiles%, copies payload,
// re-verifies SHA-256 + Authenticode, launches the visible installer (15m cap), and cleans up.
func RunProtectedElevatedInstall(
	v Verifier,
	driverID DriverID,
	sourceFile string,
	expectedSourceSHA256 string,
) error {
	entry, ok := Catalog[driverID]
	if !ok {
		return fmt.Errorf("未知驱动: %s", driverID)
	}
	if v == nil {
		return errors.New("driver: verifier is nil")
	}
	expectedSourceSHA256 = strings.TrimSpace(expectedSourceSHA256)
	if len(expectedSourceSHA256) != 64 {
		return fmt.Errorf("缺少或无效的预期 SHA-256 摘要 (len=%d)", len(expectedSourceSHA256))
	}
	if _, err := hex.DecodeString(expectedSourceSHA256); err != nil {
		return fmt.Errorf("预期 SHA-256 格式无效: %w", err)
	}
	ext := strings.ToLower(filepath.Ext(sourceFile))
	if ext != ".zip" && ext != ".exe" {
		return fmt.Errorf("不支持的安装包扩展名: %s", ext)
	}

	// Verify source file before staging.
	gotSrcSHA, err := v.FileSHA256(sourceFile)
	if err != nil {
		return err
	}
	if !strings.EqualFold(gotSrcSHA, expectedSourceSHA256) {
		return fmt.Errorf("安装源文件 SHA-256 不匹配 (got=%s, want=%s)", gotSrcSHA, expectedSourceSHA256)
	}

	progFiles, err := windows.KnownFolderPath(windows.FOLDERID_ProgramFiles, 0)
	if err != nil || strings.TrimSpace(progFiles) == "" {
		return fmt.Errorf("解析 ProgramFiles 目录失败: %w", err)
	}
	stagingDir, err := CreateProtectedStagingDir(progFiles)
	if err != nil {
		return err
	}
	timedOut := false
	defer func() {
		if !timedOut {
			_ = os.RemoveAll(stagingDir)
		}
	}()

	stagedInput := filepath.Join(stagingDir, "payload"+ext)
	if err := copyFileSync(sourceFile, stagedInput); err != nil {
		return err
	}

	exePath, _, err := PrepareLocalInstallPayload(v, entry, stagedInput, stagingDir, expectedSourceSHA256)
	if err != nil {
		return err
	}

	cmd := exec.Command(exePath)
	cmd.Dir = filepath.Dir(exePath)
	if err := cmd.Start(); err != nil {
		return fmt.Errorf("启动安装向导失败: %w", err)
	}
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()

	select {
	case err := <-done:
		if err != nil {
			return fmt.Errorf("官方安装向导返回错误: %w", err)
		}
		return nil
	case <-time.After(brokerInstallTimeout):
		timedOut = true
		return errors.New("等待安装程序退出超时（15 分钟），已保留现场缓存目录")
	}
}

func copyFileSync(src, dst string) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()

	info, err := in.Stat()
	if err != nil {
		return err
	}
	if !info.Mode().IsRegular() {
		return fmt.Errorf("源文件不是常规文件: %s", src)
	}
	if info.Size() > maxDownloadBytes {
		return fmt.Errorf("源文件体积 (%d 字节) 超过 128 MiB 安全上限", info.Size())
	}

	out, err := os.OpenFile(dst, os.O_CREATE|os.O_WRONLY|os.O_EXCL, 0o600)
	if err != nil {
		return err
	}
	cleanup := true
	defer func() {
		if cleanup {
			_ = out.Close()
			_ = os.Remove(dst)
		}
	}()

	n, err := io.Copy(out, io.LimitReader(in, maxDownloadBytes+1))
	if err != nil {
		return err
	}
	if n > maxDownloadBytes {
		return fmt.Errorf("复制内容超过 128 MiB 安全上限")
	}
	if err := out.Sync(); err != nil {
		return err
	}
	if err := out.Close(); err != nil {
		return err
	}
	cleanup = false
	return nil
}
