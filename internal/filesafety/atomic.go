package filesafety

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"syscall"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

var (
	kernel32DLL      = windows.NewLazySystemDLL("kernel32.dll")
	procReplaceFileW = kernel32DLL.NewProc("ReplaceFileW")
)

const replaceFileIgnoreMergeErrors uint32 = 0x2

// WriteFileAtomic writes data to a unique temp file in the target directory,
// Syncs it to disk, closes it, and atomically replaces or renames into place (SEC-02).
func WriteFileAtomic(targetPath string, data []byte, perm os.FileMode) error {
	if targetPath == "" {
		return errors.New("filesafety: empty target path")
	}
	dir := filepath.Dir(targetPath)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return fmt.Errorf("mkdir %s: %w", dir, err)
	}

	base := filepath.Base(targetPath)
	tmp, err := os.CreateTemp(dir, base+".tmp-*")
	if err != nil {
		return fmt.Errorf("create temp for %s: %w", targetPath, err)
	}
	tmpPath := tmp.Name()
	cleanup := true
	defer func() {
		if cleanup {
			_ = tmp.Close()
			_ = os.Remove(tmpPath)
		}
	}()

	if _, err := tmp.Write(data); err != nil {
		return fmt.Errorf("write temp %s: %w", tmpPath, err)
	}
	if err := tmp.Sync(); err != nil {
		return fmt.Errorf("sync temp %s: %w", tmpPath, err)
	}
	if err := tmp.Close(); err != nil {
		return fmt.Errorf("close temp %s: %w", tmpPath, err)
	}
	_ = os.Chmod(tmpPath, perm)

	_, statErr := os.Stat(targetPath)
	if statErr == nil {
		if err := replaceFileAtomic(targetPath, tmpPath); err != nil {
			// Fallback to os.Rename only if ReplaceFileW reports file-not-found race.
			if !errors.Is(err, syscall.ERROR_FILE_NOT_FOUND) {
				return fmt.Errorf("replace %s: %w", targetPath, err)
			}
			if rerr := os.Rename(tmpPath, targetPath); rerr != nil {
				return fmt.Errorf("rename %s: %w", targetPath, rerr)
			}
		}
	} else if os.IsNotExist(statErr) {
		if err := os.Rename(tmpPath, targetPath); err != nil {
			return fmt.Errorf("rename %s: %w", targetPath, err)
		}
	} else {
		return fmt.Errorf("stat %s: %w", targetPath, statErr)
	}

	cleanup = false
	return nil
}

func replaceFileAtomic(dst, src string) error {
	dstPtr, err := syscall.UTF16PtrFromString(dst)
	if err != nil {
		return err
	}
	srcPtr, err := syscall.UTF16PtrFromString(src)
	if err != nil {
		return err
	}
	r1, _, e1 := procReplaceFileW.Call(
		uintptr(unsafe.Pointer(dstPtr)),
		uintptr(unsafe.Pointer(srcPtr)),
		0,
		uintptr(replaceFileIgnoreMergeErrors),
		0,
		0,
	)
	if r1 == 0 {
		if e1 != nil && e1 != syscall.Errno(0) {
			return e1
		}
		return errors.New("ReplaceFileW failed")
	}
	return nil
}

// WriteUniqueFileAtomic writes <dir>/<stem><ext> without overwriting an existing file.
// On collision (e.g. same-second timestamp), it appends _1, _2, ... up to 999.
func WriteUniqueFileAtomic(dir, stem, ext string, data []byte) (string, error) {
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", fmt.Errorf("mkdir %s: %w", dir, err)
	}
	for i := 0; i < 1000; i++ {
		name := stem + ext
		if i > 0 {
			name = fmt.Sprintf("%s_%d%s", stem, i, ext)
		}
		candidate := filepath.Join(dir, name)
		if _, err := os.Stat(candidate); err == nil {
			continue
		} else if !os.IsNotExist(err) {
			return "", fmt.Errorf("stat %s: %w", candidate, err)
		}
		if err := WriteFileAtomic(candidate, data, 0o644); err != nil {
			return "", err
		}
		return candidate, nil
	}
	return "", fmt.Errorf("no unique filename available for %s%s in %s", stem, ext, dir)
}

// BackupFileNonOverwriting creates a non-overwriting backup alongside srcPath:
// <srcPath>.<tag>-YYYYMMDDHHMMSS.bak (with _N suffix on same-second collision).
func BackupFileNonOverwriting(srcPath, tag string, now time.Time) (string, error) {
	data, err := os.ReadFile(srcPath)
	if err != nil {
		return "", fmt.Errorf("read %s for backup: %w", srcPath, err)
	}
	dir := filepath.Dir(srcPath)
	stem := fmt.Sprintf("%s.%s-%s", filepath.Base(srcPath), tag, now.Format("20060102150405"))
	return WriteUniqueFileAtomic(dir, stem, ".bak", data)
}
