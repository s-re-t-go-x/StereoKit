package driver

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"
)

const (
	maxDownloadBytes int64 = 128 << 20 // 128 MiB (SEC-04)
	downloadTimeout        = 120 * time.Second
)

// ValidateDownloadURL enforces HTTPS, default port 443, and no embedded credentials (SEC-04).
func ValidateDownloadURL(raw string) (*url.URL, error) {
	u, err := url.Parse(raw)
	if err != nil {
		return nil, fmt.Errorf("解析下载地址失败: %w", err)
	}
	if !strings.EqualFold(u.Scheme, "https") {
		return nil, fmt.Errorf("安全策略仅允许 HTTPS 下载: %s", raw)
	}
	if u.User != nil {
		return nil, errors.New("安全策略禁止下载 URL 包含内嵌凭据")
	}
	if u.Hostname() == "" {
		return nil, errors.New("下载地址缺少主机名")
	}
	if port := u.Port(); port != "" && port != "443" {
		return nil, fmt.Errorf("安全策略仅允许默认 443 端口: %s", port)
	}
	return u, nil
}

func newDownloadRequest(ctx context.Context, rawURL string) (*http.Request, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", "StereoKit/1.0.0 (Windows NT 10.0; Win64; x64)")
	req.Header.Set("Accept", "*/*")
	return req, nil
}

// DownloadTrustedFile downloads rawURL to destPath enforcing SEC-04:
// HTTPS-only, same-host redirects, <= 128 MiB, 120s timeout, temp write -> length verify -> rename.
func DownloadTrustedFile(ctx context.Context, client *http.Client, rawURL, destPath string) error {
	baseURL, err := ValidateDownloadURL(rawURL)
	if err != nil {
		return err
	}
	trustedHost := strings.ToLower(baseURL.Hostname())

	if ctx == nil {
		ctx = context.Background()
	}
	ctx, cancel := context.WithTimeout(ctx, downloadTimeout)
	defer cancel()

	if client == nil {
		client = &http.Client{Timeout: downloadTimeout}
	}
	// Clone client with strict CheckRedirect to avoid mutating caller's client.
	c := *client
	c.CheckRedirect = func(req *http.Request, via []*http.Request) error {
		if len(via) >= 5 {
			return errors.New("重定向次数过多")
		}
		if _, err := ValidateDownloadURL(req.URL.String()); err != nil {
			return err
		}
		if !strings.EqualFold(req.URL.Hostname(), trustedHost) {
			return fmt.Errorf("禁止跨主机重定向至 %s (仅限 %s)", req.URL.Hostname(), trustedHost)
		}
		return nil
	}

	req, err := newDownloadRequest(ctx, baseURL.String())
	if err != nil {
		return err
	}
	resp, err := c.Do(req)
	if err != nil {
		return fmt.Errorf("下载失败: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("下载返回异常状态码 HTTP %d", resp.StatusCode)
	}
	if resp.ContentLength > maxDownloadBytes {
		return fmt.Errorf("文件声明体积 (%d 字节) 超过 128 MiB 安全上限", resp.ContentLength)
	}

	dir := filepath.Dir(destPath)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, filepath.Base(destPath)+".dl-*")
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

	n, err := io.Copy(tmp, io.LimitReader(resp.Body, maxDownloadBytes+1))
	if err != nil {
		return fmt.Errorf("写入下载缓存失败: %w", err)
	}
	if n > maxDownloadBytes {
		return fmt.Errorf("下载内容超过 128 MiB 安全上限")
	}
	if resp.ContentLength >= 0 && n != resp.ContentLength {
		return fmt.Errorf("下载长度不完整: got %d, want %d", n, resp.ContentLength)
	}
	if err := tmp.Sync(); err != nil {
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	_ = os.Remove(destPath)
	if err := os.Rename(tmpPath, destPath); err != nil {
		return err
	}
	cleanup = false
	return nil
}
