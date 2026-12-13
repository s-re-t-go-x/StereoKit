package browser

import (
	"archive/zip"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"stereo-kit/internal/filesafety"
)

// UnassignedTemplate represents an extracted ZIP lacking a valid browser_id for UI assignment.
type UnassignedTemplate struct {
	ZipName  string
	StageDir string
	Meta     TemplateMeta
}

// ImportBatchResult reports imported templates routed by browser_id plus any requiring assignment.
type ImportBatchResult struct {
	Imported        []TemplateMeta
	NeedsAssignment []UnassignedTemplate
	Errors          []string
}

// ExportSingleTemplateZip packages one template directory (template.meta.json + user-data/) into a ZIP.
func ExportSingleTemplateZip(tplDir, outZipPath string) error {
	if _, err := LoadTemplateMeta(tplDir); err != nil {
		return fmt.Errorf("模板缺少有效 template.meta.json: %w", err)
	}
	if err := CheckTemplateInUse(filepath.Join(tplDir, "user-data")); err != nil {
		return err
	}

	if err := os.MkdirAll(filepath.Dir(outZipPath), 0o755); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(outZipPath), "export-*.zip.tmp")
	if err != nil {
		return err
	}
	tmpPath := tmp.Name()
	cleanup := true
	defer func() {
		if cleanup {
			_ = tmp.Close()
			_ = os.Remove(tmpPath)
		}
	}()

	zw := zip.NewWriter(tmp)
	if err := writeDirToZip(zw, tplDir, ""); err != nil {
		_ = zw.Close()
		return err
	}
	if err := zw.Close(); err != nil {
		return err
	}
	if err := tmp.Sync(); err != nil {
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	_ = os.Remove(outZipPath)
	if err := os.Rename(tmpPath, outZipPath); err != nil {
		return err
	}
	cleanup = false
	return nil
}

// ExportBundleZip packages multiple browsers' templates into one multi-browser bundle ZIP.
func ExportBundleZip(templatesByBrowser map[string]string, outZipPath string) error {
	if len(templatesByBrowser) == 0 {
		return errors.New("没有可导出的浏览器母版")
	}
	if err := os.MkdirAll(filepath.Dir(outZipPath), 0o755); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(outZipPath), "bundle-*.zip.tmp")
	if err != nil {
		return err
	}
	tmpPath := tmp.Name()
	cleanup := true
	defer func() {
		if cleanup {
			_ = tmp.Close()
			_ = os.Remove(tmpPath)
		}
	}()

	zw := zip.NewWriter(tmp)
	seenPrefix := make(map[string]struct{}, len(templatesByBrowser))
	for browserID, tplDir := range templatesByBrowser {
		if strings.TrimSpace(browserID) == "" || browserID == "." || browserID == ".." ||
			strings.ContainsAny(browserID, `/\`) || strings.Contains(browserID, "..") {
			_ = zw.Close()
			return fmt.Errorf("非法的浏览器目录前缀: %q", browserID)
		}
		prefix := sanitizeSlug(browserID)
		if _, dup := seenPrefix[prefix]; dup {
			_ = zw.Close()
			return fmt.Errorf("重复的浏览器导出目录前缀: %q", prefix)
		}
		seenPrefix[prefix] = struct{}{}
		if err := CheckTemplateInUse(filepath.Join(tplDir, "user-data")); err != nil {
			_ = zw.Close()
			return err
		}
		if err := writeDirToZip(zw, tplDir, prefix); err != nil {
			_ = zw.Close()
			return err
		}
	}
	if err := zw.Close(); err != nil {
		return err
	}
	if err := tmp.Sync(); err != nil {
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	_ = os.Remove(outZipPath)
	if err := os.Rename(tmpPath, outZipPath); err != nil {
		return err
	}
	cleanup = false
	return nil
}

// ImportTemplateZips safely validates and extracts single-browser or multi-browser bundle ZIPs
// using filesafety.ExtractZipSafe (SEC-08 / SEC-04) and routes them by template.meta.json -> browser_id.
func ImportTemplateZips(zipPaths []string, templatesRoot string) ImportBatchResult {
	var res ImportBatchResult
	for _, zp := range zipPaths {
		stageRoot, err := os.MkdirTemp("", "stereokit-zip-*")
		if err != nil {
			res.Errors = append(res.Errors, fmt.Sprintf("%s: %v", filepath.Base(zp), err))
			continue
		}
		extractDir := filepath.Join(stageRoot, "unpacked")
		if err := filesafety.ExtractZipSafe(zp, extractDir, filesafety.DefaultZipLimits); err != nil {
			_ = os.RemoveAll(stageRoot)
			res.Errors = append(res.Errors, fmt.Sprintf("%s: %v", filepath.Base(zp), err))
			continue
		}

		// Case 1: Single-browser package (template.meta.json + user-data/ at root).
		if _, err := os.Stat(filepath.Join(extractDir, "user-data")); err == nil {
			meta, merr := LoadTemplateMeta(extractDir)
			if merr != nil {
				if !errors.Is(merr, os.ErrNotExist) {
					_ = os.RemoveAll(stageRoot)
					res.Errors = append(res.Errors, fmt.Sprintf("%s: template.meta.json 无效: %v", filepath.Base(zp), merr))
					continue
				}
				meta = TemplateMeta{
					ID:        sanitizeSlug(strings.TrimSuffix(filepath.Base(zp), filepath.Ext(zp))),
					Name:      strings.TrimSuffix(filepath.Base(zp), filepath.Ext(zp)),
					CreatedAt: time.Now(),
				}
			}
			if meta.BrowserID == "" {
				res.NeedsAssignment = append(res.NeedsAssignment, UnassignedTemplate{
					ZipName:  filepath.Base(zp),
					StageDir: extractDir,
					Meta:     meta,
				})
				continue
			}
			placed, perr := placeImportedTemplate(extractDir, templatesRoot, meta)
			_ = os.RemoveAll(stageRoot)
			if perr != nil {
				res.Errors = append(res.Errors, fmt.Sprintf("%s: %v", filepath.Base(zp), perr))
			} else {
				res.Imported = append(res.Imported, placed)
			}
			continue
		}

		// Case 2: Multi-browser bundle (<browser>/template.meta.json + <browser>/user-data/).
		entries, err := os.ReadDir(extractDir)
		if err != nil {
			_ = os.RemoveAll(stageRoot)
			res.Errors = append(res.Errors, fmt.Sprintf("%s: %v", filepath.Base(zp), err))
			continue
		}
		foundAny := false
		for _, e := range entries {
			if !e.IsDir() {
				continue
			}
			sub := filepath.Join(extractDir, e.Name())
			if _, serr := os.Stat(filepath.Join(sub, "user-data")); serr != nil {
				continue
			}
			foundAny = true
			meta, merr := LoadTemplateMeta(sub)
			if merr != nil {
				if !errors.Is(merr, os.ErrNotExist) {
					res.Errors = append(res.Errors, fmt.Sprintf("%s/%s: template.meta.json 无效: %v", filepath.Base(zp), e.Name(), merr))
					continue
				}
				meta = TemplateMeta{
					ID:        sanitizeSlug(e.Name() + "-" + time.Now().Format("150405")),
					Name:      e.Name() + " 导入模板",
					BrowserID: strings.ToLower(e.Name()),
					CreatedAt: time.Now(),
				}
			}
			if meta.BrowserID == "" {
				meta.BrowserID = strings.ToLower(e.Name())
			}
			placed, perr := placeImportedTemplate(sub, templatesRoot, meta)
			if perr != nil {
				res.Errors = append(res.Errors, fmt.Sprintf("%s/%s: %v", filepath.Base(zp), e.Name(), perr))
			} else {
				res.Imported = append(res.Imported, placed)
			}
		}
		_ = os.RemoveAll(stageRoot)
		if !foundAny {
			res.Errors = append(res.Errors, fmt.Sprintf("%s: 未发现有效的 user-data 模板目录", filepath.Base(zp)))
		}
	}
	return res
}

// AssignUnassignedTemplate finalizes an unassigned staged template to browserID.
func AssignUnassignedTemplate(u UnassignedTemplate, browserID, templatesRoot string) (TemplateMeta, error) {
	if browserID == "" {
		return TemplateMeta{}, errors.New("请指定所属浏览器")
	}
	defer os.RemoveAll(filepath.Dir(u.StageDir))
	meta := u.Meta
	meta.BrowserID = browserID
	return placeImportedTemplate(u.StageDir, templatesRoot, meta)
}

// CleanupUnassignedTemplates deletes staging temp directories left by abandoned unassigned imports.
func CleanupUnassignedTemplates(items []UnassignedTemplate) {
	for _, u := range items {
		if strings.TrimSpace(u.StageDir) != "" {
			_ = os.RemoveAll(filepath.Dir(u.StageDir))
		}
	}
}

func placeImportedTemplate(srcTplDir, templatesRoot string, meta TemplateMeta) (TemplateMeta, error) {
	meta.BrowserID = sanitizeSlug(meta.BrowserID)
	if meta.ID == "" {
		meta.ID = sanitizeSlug(meta.BrowserID + "-" + time.Now().Format("20060102-150405"))
	}
	baseSlug := sanitizeSlug(meta.ID)
	slug := baseSlug
	var dest string
	foundFree := false
	for i := 0; i < 100; i++ {
		if i > 0 {
			slug = fmt.Sprintf("%s-%d", baseSlug, i)
		}
		cand := filepath.Join(templatesRoot, meta.BrowserID, slug)
		if _, err := os.Stat(cand); os.IsNotExist(err) {
			dest = cand
			foundFree = true
			break
		}
	}
	if !foundFree {
		return meta, fmt.Errorf("模板 ID %q 冲突过多，无法分配唯一目录", baseSlug)
	}
	meta.ID = slug
	if err := copyDirRecursive(srcTplDir, dest); err != nil {
		return meta, err
	}
	if err := SaveTemplateMeta(dest, meta); err != nil {
		return meta, err
	}
	return meta, nil
}

func writeDirToZip(zw *zip.Writer, srcDir, zipPrefix string) error {
	return filepath.WalkDir(srcDir, func(path string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			return nil
		}
		if d.Type()&os.ModeSymlink != 0 || !d.Type().IsRegular() {
			return nil
		}
		rel, err := filepath.Rel(srcDir, path)
		if err != nil {
			return err
		}
		relSlash := filepath.ToSlash(rel)
		if zipPrefix != "" {
			relSlash = filepath.ToSlash(zipPrefix) + "/" + relSlash
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		hdr, err := zip.FileInfoHeader(info)
		if err != nil {
			return err
		}
		hdr.Name = relSlash
		hdr.Method = zip.Deflate
		w, err := zw.CreateHeader(hdr)
		if err != nil {
			return err
		}
		f, err := os.Open(path)
		if err != nil {
			return err
		}
		_, copyErr := io.Copy(w, f)
		_ = f.Close()
		return copyErr
	})
}
