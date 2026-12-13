package driver

import (
	"crypto/sha1"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"unsafe"

	"golang.org/x/sys/windows"
)

const (
	wssVerifySpecific       uint32 = 0x00000001
	wssGetSecondarySigCount uint32 = 0x00000002
)

var (
	wintrustDLL                   = windows.NewLazySystemDLL("wintrust.dll")
	procWTHelperProvDataFromState = wintrustDLL.NewProc("WTHelperProvDataFromStateData")
	procWTHelperGetProvSignerFrom = wintrustDLL.NewProc("WTHelperGetProvSignerFromChain")
	procWTHelperGetProvCertFrom   = wintrustDLL.NewProc("WTHelperGetProvCertFromChain")
	kernel32Verify                = windows.NewLazySystemDLL("kernel32.dll")
	procRtlMoveMemoryVerify       = kernel32Verify.NewProc("RtlMoveMemory")
)

// cryptProviderCertHeader matches the first 16 bytes of Win32 CRYPT_PROVIDER_CERT on amd64.
type cryptProviderCertHeader struct {
	cbStruct uint32
	_        uint32
	pCert    *windows.CertContext
}

// Verifier verifies file SHA-256 and Authenticode signatures (injectable for tests).
type Verifier interface {
	FileSHA256(path string) (string, error)
	VerifyAuthenticode(path string) (valid bool, thumbprints []string, err error)
}

// Win32Verifier verifies Authenticode signatures via WinVerifyTrustEx and extracts
// verified signer leaf thumbprints from WinVerifyTrustEx state data.
type Win32Verifier struct {
	AllowOfflineNoRevocation bool
}

// FileSHA256 computes the lowercase hex SHA-256 digest of path.
func (Win32Verifier) FileSHA256(path string) (string, error) {
	return ComputeFileSHA256(path)
}

// ComputeFileSHA256 computes the lowercase hex SHA-256 digest of a file.
func ComputeFileSHA256(path string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

// VerifyAuthenticode checks Windows trust chain and extracts verified signer leaf SHA-1 thumbprints
// from WinVerifyTrustEx state data (primary signature plus individually verified nested signatures).
func (v Win32Verifier) VerifyAuthenticode(path string) (bool, []string, error) {
	p16, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return false, nil, err
	}
	f, err := os.Open(path)
	if err != nil {
		return false, nil, err
	}
	defer f.Close()

	revFlags := uint32(windows.WTD_REVOKE_WHOLECHAIN)
	if v.AllowOfflineNoRevocation {
		revFlags = windows.WTD_REVOKE_NONE
	}
	thumbs, err := verifyTrustSignerLeaves(p16, windows.Handle(f.Fd()), revFlags, nil)
	if err != nil {
		runtime.KeepAlive(p16)
		runtime.KeepAlive(f)
		return false, nil, err
	}

	probeSettings := windows.WinTrustSignatureSettings{
		Size:  uint32(unsafe.Sizeof(windows.WinTrustSignatureSettings{})),
		Index: 0,
		Flags: wssVerifySpecific | wssGetSecondarySigCount,
	}
	_, _ = verifyTrustSignerLeaves(p16, windows.Handle(f.Fd()), revFlags, &probeSettings)
	secCount := probeSettings.SecondarySigs
	if secCount > 16 {
		secCount = 16
	}
	for i := uint32(1); i <= secCount; i++ {
		secSettings := windows.WinTrustSignatureSettings{
			Size:  uint32(unsafe.Sizeof(windows.WinTrustSignatureSettings{})),
			Index: i,
			Flags: wssVerifySpecific,
		}
		if secThumbs, secErr := verifyTrustSignerLeaves(p16, windows.Handle(f.Fd()), revFlags, &secSettings); secErr == nil {
			for _, th := range secThumbs {
				thumbs = appendUniqueUpper(thumbs, th)
			}
		}
	}

	runtime.KeepAlive(p16)
	runtime.KeepAlive(f)
	if len(thumbs) == 0 {
		return false, nil, errors.New("Authenticode 验证通过但未提取到签名者叶子证书")
	}
	return true, thumbs, nil
}

func verifyTrustSignerLeaves(
	filePtr *uint16,
	fileHandle windows.Handle,
	revFlags uint32,
	sigSettings *windows.WinTrustSignatureSettings,
) ([]string, error) {
	fileInfo := &windows.WinTrustFileInfo{
		Size:     uint32(unsafe.Sizeof(windows.WinTrustFileInfo{})),
		FilePath: filePtr,
		File:     fileHandle,
	}
	data := &windows.WinTrustData{
		Size:                            uint32(unsafe.Sizeof(windows.WinTrustData{})),
		UIChoice:                        windows.WTD_UI_NONE,
		RevocationChecks:                revFlags,
		UnionChoice:                     windows.WTD_CHOICE_FILE,
		FileOrCatalogOrBlobOrSgnrOrCert: unsafe.Pointer(fileInfo),
		StateAction:                     windows.WTD_STATEACTION_VERIFY,
		SignatureSettings:               sigSettings,
	}
	defer func() {
		if data.StateData != 0 {
			data.StateAction = windows.WTD_STATEACTION_CLOSE
			_ = windows.WinVerifyTrustEx(windows.InvalidHWND, &windows.WINTRUST_ACTION_GENERIC_VERIFY_V2, data)
		}
		runtime.KeepAlive(fileInfo)
		runtime.KeepAlive(sigSettings)
	}()

	if err := windows.WinVerifyTrustEx(windows.InvalidHWND, &windows.WINTRUST_ACTION_GENERIC_VERIFY_V2, data); err != nil {
		return nil, err
	}
	provData, _, _ := procWTHelperProvDataFromState.Call(uintptr(data.StateData))
	if provData == 0 {
		return nil, nil
	}

	var thumbs []string
	for idx := uintptr(0); idx < 64; idx++ {
		sgnr, _, _ := procWTHelperGetProvSignerFrom.Call(provData, idx, 0, 0)
		if sgnr == 0 {
			break
		}
		provCertPtr, _, _ := procWTHelperGetProvCertFrom.Call(sgnr, 0)
		if provCertPtr == 0 {
			continue
		}
		var hdr cryptProviderCertHeader
		_, _, _ = procRtlMoveMemoryVerify.Call(uintptr(unsafe.Pointer(&hdr)), provCertPtr, unsafe.Sizeof(hdr))
		if hdr.cbStruct >= 16 && hdr.pCert != nil && hdr.pCert.EncodedCert != nil && hdr.pCert.Length > 0 {
			der := unsafe.Slice(hdr.pCert.EncodedCert, hdr.pCert.Length)
			sum := sha1.Sum(der)
			thumbs = appendUniqueUpper(thumbs, strings.ToUpper(hex.EncodeToString(sum[:])))
		}
	}
	return thumbs, nil
}

func appendUniqueUpper(dst []string, v string) []string {
	if v == "" || containsFold(dst, v) {
		return dst
	}
	return append(dst, v)
}

// VerifyOfficialArchive checks fixed SHA-256 for official VB-CABLE / VAC Lite downloads (SEC-04).
func VerifyOfficialArchive(v Verifier, entry DriverCatalogEntry, archivePath string) error {
	if v == nil {
		return errors.New("driver: verifier is nil")
	}
	if entry.ExpectedSHA256 == "" {
		return fmt.Errorf("%s 未定义固定校验哈希", entry.DisplayName)
	}
	got, err := v.FileSHA256(archivePath)
	if err != nil {
		return fmt.Errorf("计算压缩包 SHA-256 失败: %w", err)
	}
	if !strings.EqualFold(got, entry.ExpectedSHA256) {
		return fmt.Errorf("%s 压缩包 SHA-256 不匹配 (got=%s, want=%s)", entry.DisplayName, got, entry.ExpectedSHA256)
	}
	return nil
}

// VerifyExecutableSignature enforces valid Authenticode + matching vendor thumbprint (and optional fixed SHA-256).
func VerifyExecutableSignature(v Verifier, exePath, expectedThumbprint, expectedSHA256 string) (string, error) {
	if v == nil {
		return "", errors.New("driver: verifier is nil")
	}
	sha, err := v.FileSHA256(exePath)
	if err != nil {
		return "", fmt.Errorf("读取安装程序哈希失败: %w", err)
	}
	if expectedSHA256 != "" && !strings.EqualFold(sha, expectedSHA256) {
		return sha, fmt.Errorf("安装程序 SHA-256 不匹配 (got=%s, want=%s)", sha, expectedSHA256)
	}
	valid, thumbs, err := v.VerifyAuthenticode(exePath)
	if err != nil || !valid {
		return sha, fmt.Errorf("Authenticode 签名验证未通过 (%s): %v", filepath.Base(exePath), err)
	}
	if expectedThumbprint != "" && !containsFold(thumbs, expectedThumbprint) {
		return sha, fmt.Errorf("签名证书指纹不匹配官方发布者 (want=%s, got=%v)", expectedThumbprint, thumbs)
	}
	return sha, nil
}

// CheckLocalPackage inspects a user-provided local installer (.exe or extracted payload)
// returning Authenticode status + computed SHA-256 for user confirmation (SEC-04 fallback).
func CheckLocalPackage(v Verifier, driverID DriverID, filePath string) (LocalPackageCheck, error) {
	entry, ok := Catalog[driverID]
	if !ok {
		return LocalPackageCheck{}, fmt.Errorf("未知驱动标识: %s", driverID)
	}
	if v == nil {
		return LocalPackageCheck{}, errors.New("driver: verifier is nil")
	}
	sha, err := v.FileSHA256(filePath)
	if err != nil {
		return LocalPackageCheck{}, err
	}
	chk := LocalPackageCheck{
		DriverID:       driverID,
		FilePath:       filePath,
		ComputedSHA256: sha,
	}
	if strings.EqualFold(filepath.Ext(filePath), ".exe") {
		valid, thumbs, verr := v.VerifyAuthenticode(filePath)
		chk.CertValid = valid && verr == nil
		if len(thumbs) > 0 {
			chk.CertThumbprint = thumbs[0]
		}
		for _, th := range thumbs {
			if strings.EqualFold(th, entry.ExpectedThumbprint) {
				chk.CertThumbprint = th
				chk.ThumbprintMatch = true
				break
			}
		}
		if !chk.CertValid || !chk.ThumbprintMatch {
			return chk, fmt.Errorf("本地安装包未通过官方证书指纹校验 (valid=%v, match=%v): %v", chk.CertValid, chk.ThumbprintMatch, verr)
		}
	}
	return chk, nil
}

func containsFold(items []string, want string) bool {
	for _, it := range items {
		if strings.EqualFold(it, want) {
			return true
		}
	}
	return false
}
