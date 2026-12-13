package filesafety

import (
	"archive/zip"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
)

// ZipLimits defines safety caps enforced by SEC-04 and SEC-08.
type ZipLimits struct {
	MaxEntries    int
	MaxTotalBytes int64
}

// DefaultZipLimits provides the SEC-04 / SEC-08 limits (4096 entries, 256 MiB).
var DefaultZipLimits = ZipLimits{
	MaxEntries:    4096,
	MaxTotalBytes: 256 << 20,
}

var winReservedNames = map[string]struct{}{
	"CON": {}, "PRN": {}, "AUX": {}, "NUL": {},
	"CONIN$": {}, "CONOUT$": {},
	"COM1": {}, "COM2": {}, "COM3": {}, "COM4": {}, "COM5": {},
	"COM6": {}, "COM7": {}, "COM8": {}, "COM9": {},
	"LPT1": {}, "LPT2": {}, "LPT3": {}, "LPT4": {}, "LPT5": {},
	"LPT6": {}, "LPT7": {}, "LPT8": {}, "LPT9": {},
}

// ValidateZipReader pre-scans all ZIP entries before any file is written.
func ValidateZipReader(r *zip.Reader, lim ZipLimits) error {
	if lim.MaxEntries <= 0 {
		lim.MaxEntries = DefaultZipLimits.MaxEntries
	}
	if lim.MaxTotalBytes <= 0 {
		lim.MaxTotalBytes = DefaultZipLimits.MaxTotalBytes
	}
	if len(r.File) > lim.MaxEntries {
		return fmt.Errorf("zip entry count %d exceeds limit %d", len(r.File), lim.MaxEntries)
	}

	var totalBytes uint64
	seen := make(map[string]struct{}, len(r.File))

	for _, f := range r.File {
		mode := f.Mode()
		if mode&os.ModeSymlink != 0 || mode&(os.ModeDevice|os.ModeNamedPipe|os.ModeSocket|os.ModeCharDevice) != 0 {
			return fmt.Errorf("zip entry %q uses forbidden special/symlink mode %v", f.Name, mode)
		}
		if !f.FileInfo().IsDir() && f.Method != zip.Store && f.Method != zip.Deflate {
			return fmt.Errorf("zip entry %q uses unsupported compression method %d", f.Name, f.Method)
		}

		cleanRel, err := validateZipEntryPath(f.Name, f.FileInfo().IsDir())
		if err != nil {
			return err
		}
		lower := strings.ToLower(cleanRel)
		if _, dup := seen[lower]; dup {
			return fmt.Errorf("zip contains case-insensitive duplicate path %q", f.Name)
		}
		seen[lower] = struct{}{}

		if !f.FileInfo().IsDir() {
			if f.UncompressedSize64 > uint64(lim.MaxTotalBytes) || totalBytes+f.UncompressedSize64 > uint64(lim.MaxTotalBytes) {
				return fmt.Errorf("zip uncompressed size exceeds limit %d bytes", lim.MaxTotalBytes)
			}
			totalBytes += f.UncompressedSize64
		}
	}
	return nil
}

func validateZipEntryPath(raw string, isDir bool) (string, error) {
	if raw == "" {
		return "", errors.New("zip entry has empty path")
	}
	if strings.ContainsRune(raw, '\\') {
		return "", fmt.Errorf("zip entry %q contains backslash", raw)
	}
	if strings.HasPrefix(raw, "/") {
		return "", fmt.Errorf("zip entry %q is absolute", raw)
	}
	trimmed := raw
	if isDir {
		trimmed = strings.TrimSuffix(trimmed, "/")
		if trimmed == "" {
			return "", fmt.Errorf("zip entry %q has empty directory name", raw)
		}
	} else if strings.HasSuffix(raw, "/") {
		return "", fmt.Errorf("zip file entry %q ends with slash", raw)
	}

	segs := strings.Split(trimmed, "/")
	for _, seg := range segs {
		if err := validatePathSegment(seg, raw); err != nil {
			return "", err
		}
	}
	return strings.Join(segs, "/"), nil
}

func validatePathSegment(seg, full string) error {
	if seg == "" || seg == "." || seg == ".." {
		return fmt.Errorf("zip entry %q contains invalid path segment %q", full, seg)
	}
	if strings.HasSuffix(seg, " ") || strings.HasSuffix(seg, ".") {
		return fmt.Errorf("zip entry %q segment %q ends with space or dot", full, seg)
	}
	for _, r := range seg {
		if r < 0x20 || r == 0x7f || strings.ContainsRune(`<>:"/\|?*`, r) {
			return fmt.Errorf("zip entry %q contains invalid Windows character", full)
		}
	}
	base := seg
	if dot := strings.IndexByte(base, '.'); dot >= 0 {
		base = base[:dot]
	}
	base = strings.TrimRight(base, " ")
	if _, reserved := winReservedNames[strings.ToUpper(base)]; reserved {
		return fmt.Errorf("zip entry %q uses Windows reserved device name %q", full, seg)
	}
	return nil
}

// ExtractZipSafe validates zipPath completely before creating destDir and extracting files.
// destDir must not already exist (non-overwriting SEC-04/SEC-08 invariant).
func ExtractZipSafe(zipPath, destDir string, lim ZipLimits) error {
	if lim.MaxEntries <= 0 {
		lim.MaxEntries = DefaultZipLimits.MaxEntries
	}
	if lim.MaxTotalBytes <= 0 {
		lim.MaxTotalBytes = DefaultZipLimits.MaxTotalBytes
	}

	if _, err := os.Lstat(destDir); err == nil {
		return fmt.Errorf("destination %s already exists", destDir)
	} else if !os.IsNotExist(err) {
		return fmt.Errorf("stat destination %s: %w", destDir, err)
	}

	rc, err := zip.OpenReader(zipPath)
	if err != nil {
		return fmt.Errorf("open zip %s: %w", zipPath, err)
	}
	defer rc.Close()

	if err := ValidateZipReader(&rc.Reader, lim); err != nil {
		return err
	}

	if err := os.MkdirAll(filepath.Dir(destDir), 0o755); err != nil {
		return fmt.Errorf("create extract parent dir %s: %w", destDir, err)
	}
	if err := os.Mkdir(destDir, 0o755); err != nil {
		return fmt.Errorf("create extract dir %s: %w", destDir, err)
	}
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.RemoveAll(destDir)
		}
	}()

	var remaining int64 = lim.MaxTotalBytes
	absRoot, err := filepath.Abs(destDir)
	if err != nil {
		return err
	}

	for _, f := range rc.File {
		rel, err := validateZipEntryPath(f.Name, f.FileInfo().IsDir())
		if err != nil {
			return err
		}
		target := filepath.Join(absRoot, filepath.FromSlash(rel))
		if target != absRoot && !strings.HasPrefix(target, absRoot+string(filepath.Separator)) {
			return fmt.Errorf("zip slip detected for %q", f.Name)
		}

		if f.FileInfo().IsDir() {
			if err := os.MkdirAll(target, 0o755); err != nil {
				return err
			}
			continue
		}

		if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
			return err
		}

		in, err := f.Open()
		if err != nil {
			return fmt.Errorf("open zip entry %q: %w", f.Name, err)
		}
		out, err := os.OpenFile(target, os.O_CREATE|os.O_WRONLY|os.O_EXCL, 0o644)
		if err != nil {
			_ = in.Close()
			return fmt.Errorf("create %s: %w", target, err)
		}

		// Limit actual decompressed bytes to remaining budget + 1 to detect spoofed zip headers.
		n, copyErr := io.Copy(out, io.LimitReader(in, remaining+1))
		closeOutErr := out.Close()
		_ = in.Close()
		if copyErr != nil {
			return fmt.Errorf("extract %q: %w", f.Name, copyErr)
		}
		if closeOutErr != nil {
			return fmt.Errorf("close %s: %w", target, closeOutErr)
		}
		if n > remaining {
			return fmt.Errorf("zip actual decompressed bytes exceed limit %d", lim.MaxTotalBytes)
		}
		remaining -= n
	}

	cleanup = false
	return nil
}
