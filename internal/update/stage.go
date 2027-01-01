package update

import (
	"archive/zip"
	"bot-hub/internal/fetchutil"
	"cmp"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

const maxBinaryExtractBytes, maxAppZipEntries, maxAppZipUncompressed, binaryVerifyTimeout, codesignVerifyTimeout, codesignInspectTimeout = 256 << 20, 65536, 2 << 30, 15 * time.Second, 15 * time.Second, 10 * time.Second

var codesignBinaryPath = "/usr/bin/codesign"

type codesignPolicy struct {
	TargetApp, BundleID, TeamID, Requirement string
}
type codesignInfo struct {
	Identifier, TeamID     string
	Authorities            []string
	IsDeveloperID, IsAdHoc bool
}

func randomHexToken(nBytes int) string {
	b := make([]byte, nBytes)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}
func cleanupStagedArtifact(stageDir, stagedPath string) {
	if stageDir != "" {
		_ = os.RemoveAll(stageDir)
	} else if stagedPath != "" {
		_ = os.Remove(stagedPath)
	}
}
func minimalVerifyEnv() []string {
	tmpDir := os.TempDir()
	zzSet(strings.TrimSpace(tmpDir) == "", &tmpDir, "/tmp")
	return []string{"PATH=/usr/bin:/bin", "HOME=" + tmpDir, "TMPDIR=" + tmpDir}
}
func extractBinaryFromTarGz(archivePath, destDir string) (string, error) {
	stagedPath := filepath.Join(destDir, ".pebble-update-"+randomHexToken(6))
	if err := fetchutil.ExtractSingleFromTarGz(archivePath, stagedPath, fetchutil.ExtractOptions{MaxFileBytes: maxBinaryExtractBytes, RejectUnsafePaths: true, RequireNonEmpty: true, SyncFiles: true, Exclusive: true, Filter: func(_, base string) bool { return base == "pebble" }, FileMode: func(string, os.FileMode) os.FileMode { return 0o755 }}); err != nil {
		if errors.Is(err, fetchutil.ErrArchiveEntryNotFound) {
			return "", &CheckError{Code: ErrCodeVerifyFailed, Message: "pebble binary not found inside release archive"}
		}
		if errors.Is(err, fetchutil.ErrSizeExceeded) {
			return "", &CheckError{Code: ErrCodeVerifyFailed, Message: "extracted binary exceeds maximum size"}
		}
		var fileErr *fetchutil.FileOpError
		if errors.As(err, &fileErr) {
			if fileErr.Op == "create" {
				return "", &CheckError{Code: ErrCodeNotWritable, Message: fmt.Sprintf("cannot stage binary in %s: %v", destDir, fileErr.Err), Err: fileErr.Err}
			}
			return "", &CheckError{Code: ErrCodeApplyFailed, Message: fileErr.Error(), Err: fileErr.Err}
		}
		return "", &CheckError{Code: ErrCodeVerifyFailed, Message: err.Error(), Err: err}
	}
	return stagedPath, nil
}
func precheckMacOSAppZip(archivePath string) error {
	zr, err := zip.OpenReader(archivePath)
	if err != nil {
		return &CheckError{Code: ErrCodeVerifyFailed, Message: fmt.Sprintf("invalid release zip archive: %v", err), Err: err}
	}
	defer zr.Close()
	if len(zr.File) == 0 {
		return &CheckError{Code: ErrCodeVerifyFailed, Message: "release zip archive is empty"}
	}
	if len(zr.File) > maxAppZipEntries {
		return &CheckError{Code: ErrCodeVerifyFailed, Message: fmt.Sprintf("release zip archive exceeds maximum entry count (%d)", maxAppZipEntries)}
	}
	var totalUncompressed uint64
	for _, zf := range zr.File {
		cleaned, ok := fetchutil.CleanArchivePath(zf.Name)
		if !ok {
			return &CheckError{Code: ErrCodeVerifyFailed, Message: fmt.Sprintf("unsafe path %q in release zip archive", zf.Name)}
		}
		totalUncompressed += zf.UncompressedSize64
		if totalUncompressed > maxAppZipUncompressed {
			return &CheckError{Code: ErrCodeVerifyFailed, Message: "release zip archive exceeds maximum uncompressed size"}
		}
		if zf.Mode()&os.ModeSymlink != 0 {
			rc, err := zf.Open()
			if err != nil {
				return &CheckError{Code: ErrCodeVerifyFailed, Message: fmt.Sprintf("invalid symlink entry %q in release zip: %v", zf.Name, err), Err: err}
			}
			rawLink, readErr := io.ReadAll(io.LimitReader(rc, 4097))
			if _ = rc.Close(); readErr != nil || len(rawLink) > 4096 {
				return &CheckError{Code: ErrCodeVerifyFailed, Message: fmt.Sprintf("invalid symlink target for %q in release zip", zf.Name)}
			}
			target := strings.TrimSpace(string(rawLink))
			if target == "" || strings.HasPrefix(target, "/") || strings.ContainsRune(target, '\x00') {
				return &CheckError{Code: ErrCodeVerifyFailed, Message: fmt.Sprintf("unsafe absolute symlink %q -> %q in release zip", zf.Name, target)}
			}
			if resolved := path.Clean(path.Join(path.Dir(cleaned), strings.ReplaceAll(target, "\\", "/"))); resolved == ".." || strings.HasPrefix(resolved, "../") || strings.HasPrefix(resolved, "/") {
				return &CheckError{Code: ErrCodeVerifyFailed, Message: fmt.Sprintf("escaping symlink %q -> %q in release zip", zf.Name, target)}
			}
		}
	}
	return nil
}
func extractMacOSAppFromZip(ctx context.Context, archivePath, parentDir string) (stageDir, stagedApp string, err error) {
	stageDir = filepath.Join(parentDir, ".pebble-app-update-"+randomHexToken(6))
	if err := os.MkdirAll(stageDir, 0o755); err != nil {
		return "", "", &CheckError{Code: ErrCodeNotWritable, Message: fmt.Sprintf("cannot create staging dir in %s: %v", parentDir, err), Err: err}
	}
	cleanup := func() { _ = os.RemoveAll(stageDir) }
	handled, err := extractMacOSAppZipParallel(ctx, archivePath, stageDir)
	if err != nil {
		cleanup()
		return "", "", err
	}
	if !handled {
		cmd := exec.CommandContext(ctx, "/usr/bin/ditto", "-x", "-k", archivePath, stageDir)
		if out, err := cmd.CombinedOutput(); err != nil {
			cleanup()
			return "", "", &CheckError{Code: ErrCodeVerifyFailed, Message: fmt.Sprintf("ditto extract failed: %s", strings.TrimSpace(string(out))), Err: err}
		}
	}
	stagedApp = filepath.Join(stageDir, "Pebble.app")
	if info, statErr := os.Lstat(stagedApp); statErr != nil || !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
		entries, _ := os.ReadDir(stageDir)
		found := ""
		for _, e := range entries {
			if strings.HasSuffix(e.Name(), ".app") && e.Type().IsDir() && e.Type()&os.ModeSymlink == 0 {
				found = filepath.Join(stageDir, e.Name())
				break
			}
		}
		if found == "" {
			cleanup()
			return "", "", &CheckError{Code: ErrCodeVerifyFailed, Message: "Pebble.app bundle not found inside release zip"}
		}
		stagedApp = found
	}
	return stageDir, stagedApp, nil
}
func verifyPebbleBinary(ctx context.Context, binPath, expectedVersion string) (string, error) {
	if ver, handled, err := verifyPebbleBinaryFast(binPath, expectedVersion); handled {
		return ver, err
	}
	vctx, cancel := context.WithTimeout(ctx, binaryVerifyTimeout)
	defer cancel()
	var out []byte
	var err error
	for attempt := 0; attempt < 6; attempt++ {
		cmd := exec.CommandContext(vctx, binPath, "version", "--json")
		cmd.Stdin = nil
		cmd.Env = minimalVerifyEnv()
		if out, err = cmd.Output(); err == nil || !strings.Contains(strings.ToLower(err.Error()), "text file busy") || attempt == 5 {
			break
		}
		select {
		case <-vctx.Done():
			break
		case <-time.After(time.Duration(attempt+1) * 25 * time.Millisecond):
		}
		if vctx.Err() != nil {
			break
		}
	}
	if err != nil {
		return "", &CheckError{Code: ErrCodeVerifyFailed, Message: fmt.Sprintf("staged binary verification failed: %v", err), Err: err}
	}
	var doc struct {
		Version string `json:"version"`
		Commit  string `json:"commit"`
	}
	if err := json.Unmarshal(out, &doc); err != nil || strings.TrimSpace(doc.Version) == "" {
		return "", &CheckError{Code: ErrCodeVerifyFailed, Message: "staged binary returned invalid version output", Err: err}
	}
	ver := strings.TrimPrefix(strings.TrimPrefix(strings.TrimSpace(doc.Version), "v"), "V")
	if expected := strings.TrimSpace(expectedVersion); expected != "" {
		wantV, wantOK := ParseVersion(expected)
		if gotV, gotOK := ParseVersion(doc.Version); wantOK {
			if !gotOK || Compare(wantV, gotV) != 0 {
				return "", &CheckError{Code: ErrCodeVerifyFailed, Message: fmt.Sprintf("staged binary version %q does not match expected %q", doc.Version, expectedVersion)}
			}
		} else {
			if wantNorm := strings.TrimPrefix(strings.TrimPrefix(expected, "v"), "V"); !strings.EqualFold(ver, wantNorm) {
				return "", &CheckError{Code: ErrCodeVerifyFailed, Message: fmt.Sprintf("staged binary version %q does not match expected %q", doc.Version, expectedVersion)}
			}
		}
		return ver, nil
	}
	if commit := strings.TrimSpace(doc.Commit); commit != "" && !strings.EqualFold(commit, "unknown") {
		return ver + "+" + commit, nil
	}
	return ver, nil
}
func parseCodesignInfo(raw string) codesignInfo {
	var info codesignInfo
	for _, line := range strings.Split(raw, "\n") {
		line = strings.TrimSpace(line)
		switch {
		case strings.HasPrefix(line, "Identifier="):
			info.Identifier = strings.TrimSpace(strings.TrimPrefix(line, "Identifier="))
		case strings.HasPrefix(line, "TeamIdentifier="):
			if tid := strings.TrimSpace(strings.TrimPrefix(line, "TeamIdentifier=")); tid != "" && !strings.EqualFold(tid, "not set") {
				info.TeamID = tid
			}
		case strings.HasPrefix(line, "Authority="):
			if auth := strings.TrimSpace(strings.TrimPrefix(line, "Authority=")); auth != "" {
				if info.Authorities = append(info.Authorities, auth); strings.HasPrefix(auth, "Developer ID Application:") {
					info.IsDeveloperID = true
				}
			}
		case strings.HasPrefix(line, "Signature="):
			if sig := strings.TrimSpace(strings.TrimPrefix(line, "Signature=")); strings.EqualFold(sig, "adhoc") {
				info.IsAdHoc = true
			}
		}
	}
	zzSet(len(info.Authorities) == 0 && info.TeamID == "", &info.IsAdHoc, true)
	return info
}
func isSafeCodesignLiteral(s string) bool {
	if s == "" {
		return false
	}
	for i := 0; i < len(s); i++ {
		if c := s[i]; !((c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9') || c == '.' || c == '-' || c == '_') {
			return false
		}
	}
	return true
}
func buildCodesignRequirement(info codesignInfo) string {
	teamID, bundleID := strings.TrimSpace(info.TeamID), strings.TrimSpace(info.Identifier)
	if teamID == "" || !isSafeCodesignLiteral(teamID) {
		return ""
	}
	var parts []string
	if parts = append(parts, "anchor apple generic"); bundleID != "" && isSafeCodesignLiteral(bundleID) {
		parts = append(parts, fmt.Sprintf(`identifier "%s"`, bundleID))
	}
	if info.IsDeveloperID {
		parts = append(parts, "certificate 1[field.1.2.840.113635.100.6.2.6] /* exists */")
		parts = append(parts, "certificate leaf[field.1.2.840.113635.100.6.1.13] /* exists */")
	}
	parts = append(parts, fmt.Sprintf(`certificate leaf[subject.OU] = "%s"`, teamID))
	return strings.Join(parts, " and ")
}
func inspectMacOSAppCodesign(ctx context.Context, appPath string) (codesignInfo, error) {
	ictx, cancel := context.WithTimeout(ctx, codesignInspectTimeout)
	defer cancel()
	cmd := exec.CommandContext(ictx, codesignBinaryPath, "-dvv", appPath)
	cmd.Env = minimalVerifyEnv()
	out, err := cmd.CombinedOutput()
	if err != nil {
		return codesignInfo{}, err
	}
	return parseCodesignInfo(string(out)), nil
}
var (
	codesignInspectMu    sync.Mutex
	codesignInspectCache = map[string]struct {
		modTime int64
		info    codesignInfo
	}{}
)

func inspectMacOSAppCodesignCached(ctx context.Context, appPath string) (codesignInfo, error) {
	var modTime int64
	if st, err := os.Stat(appPath); err == nil {
		modTime = st.ModTime().UnixNano()
	}
	if modTime != 0 {
		codesignInspectMu.Lock()
		if entry, ok := codesignInspectCache[appPath]; ok && entry.modTime == modTime {
			codesignInspectMu.Unlock()
			return entry.info, nil
		}
		codesignInspectMu.Unlock()
	}
	info, err := inspectMacOSAppCodesign(ctx, appPath)
	if err == nil && modTime != 0 {
		codesignInspectMu.Lock()
		codesignInspectCache[appPath] = struct {
			modTime int64
			info    codesignInfo
		}{modTime: modTime, info: info}
		codesignInspectMu.Unlock()
	}
	return info, err
}

func resolveCodesignRequirement(ctx context.Context, policy codesignPolicy) (req string, wantBundleID string, err error) {
	if r := strings.TrimSpace(policy.Requirement); r != "" {
		return r, strings.TrimSpace(policy.BundleID), nil
	}
	info := codesignInfo{Identifier: strings.TrimSpace(policy.BundleID), TeamID: strings.TrimSpace(policy.TeamID)}
	if info.TeamID != "" {
		return buildCodesignRequirement(info), info.Identifier, nil
	}
	if target := strings.TrimSpace(policy.TargetApp); target != "" {
		if targetInfo, inspectErr := inspectMacOSAppCodesignCached(ctx, target); inspectErr == nil {
			if info.Identifier = cmp.Or(info.Identifier, targetInfo.Identifier); !targetInfo.IsAdHoc && targetInfo.TeamID != "" {
				targetInfo.Identifier = info.Identifier
				return buildCodesignRequirement(targetInfo), info.Identifier, nil
			}
		}
	}
	return "", info.Identifier, nil
}
func verifyMacOSAppCodesign(ctx context.Context, appPath string, policy codesignPolicy) error {
	if info, err := os.Stat(codesignBinaryPath); err != nil || info.IsDir() {
		return &CheckError{Code: ErrCodeVerifyFailed, Message: fmt.Sprintf("codesign verification binary missing at %s", codesignBinaryPath), Err: err}
	}
	req, wantBundleID, err := resolveCodesignRequirement(ctx, policy)
	if err != nil {
		return &CheckError{Code: ErrCodeVerifyFailed, Message: fmt.Sprintf("cannot determine app bundle codesign requirement: %v", err), Err: err}
	}
	args := []string{"--verify", "--deep", "--strict"}
	if req != "" {
		if !strings.HasPrefix(req, "=") {
			req = "=" + req
		}
		args = append(args, "-R", req)
	}
	args = append(args, appPath)
	vctx, cancel := context.WithTimeout(ctx, codesignVerifyTimeout)
	defer cancel()
	cmd := exec.CommandContext(vctx, codesignBinaryPath, args...)
	cmd.Env = minimalVerifyEnv()
	if out, err := cmd.CombinedOutput(); err != nil {
		return &CheckError{Code: ErrCodeVerifyFailed, Message: fmt.Sprintf("app bundle signature verification failed: %s", strings.TrimSpace(string(out))), Err: err}
	}
	if req == "" && wantBundleID != "" {
		if stagedInfo, ierr := inspectMacOSAppCodesign(ctx, appPath); ierr == nil && stagedInfo.Identifier != "" && stagedInfo.Identifier != wantBundleID {
			return &CheckError{Code: ErrCodeVerifyFailed, Message: fmt.Sprintf("staged app bundle identifier %q does not match expected %q", stagedInfo.Identifier, wantBundleID)}
		}
	}
	return nil
}
func stageLocalBinary(srcPath, targetPath string) (string, error) {
	info, err := os.Stat(srcPath)
	if err != nil {
		return "", &CheckError{Code: ErrCodeInvalidLocalArtifact, Message: fmt.Sprintf("local binary not found: %v", err), Err: err}
	}
	if !info.Mode().IsRegular() {
		return "", &CheckError{Code: ErrCodeInvalidLocalArtifact, Message: fmt.Sprintf("local artifact %s must be a regular binary file", srcPath)}
	}
	if info.Size() <= 0 || info.Size() > maxBinaryExtractBytes {
		return "", &CheckError{Code: ErrCodeInvalidLocalArtifact, Message: fmt.Sprintf("invalid local binary size %d", info.Size())}
	}
	if samePathOrFile(srcPath, targetPath) {
		return "", &CheckError{Code: ErrCodeInvalidLocalArtifact, Message: "local artifact path must differ from the running installation; build to a separate staging path first"}
	}
	destDir := filepath.Dir(targetPath)
	stagedPath := filepath.Join(destDir, ".pebble-update-"+randomHexToken(6))
	if cloneErr := cloneFileOrDir(srcPath, stagedPath); cloneErr == nil {
		if err := os.Chmod(stagedPath, 0o755); err != nil {
			_ = os.Remove(stagedPath)
			return "", &CheckError{Code: ErrCodeApplyFailed, Message: err.Error(), Err: err}
		}
		return stagedPath, nil
	}
	in, err := os.Open(srcPath)
	if err != nil {
		return "", &CheckError{Code: ErrCodeInvalidLocalArtifact, Message: fmt.Sprintf("cannot open local binary: %v", err), Err: err}
	}
	defer in.Close()
	if _, err := fetchutil.WriteFileLimited(stagedPath, in, maxBinaryExtractBytes, 0o755, true, false); err != nil {
		if errors.Is(err, fetchutil.ErrSizeExceeded) {
			return "", &CheckError{Code: ErrCodeInvalidLocalArtifact, Message: "local binary exceeds maximum size"}
		}
		var fileErr *fetchutil.FileOpError
		if errors.As(err, &fileErr) && fileErr.Op == "create" {
			return "", &CheckError{Code: ErrCodeNotWritable, Message: fmt.Sprintf("cannot stage binary in %s: %v", destDir, fileErr.Err), Err: fileErr.Err}
		}
		return "", &CheckError{Code: ErrCodeApplyFailed, Message: err.Error(), Err: err}
	}
	return stagedPath, nil
}
func copyDirRecursive(src, dst string) error {
	return filepath.Walk(src, func(p string, info os.FileInfo, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(src, p)
		if err != nil {
			return err
		}
		target := filepath.Join(dst, rel)
		linfo, lerr := os.Lstat(p)
		if lerr != nil {
			return lerr
		}
		if linfo.Mode()&os.ModeSymlink != 0 {
			linkDest, err := os.Readlink(p)
			if err != nil {
				return err
			}
			return os.Symlink(linkDest, target)
		}
		if linfo.IsDir() {
			return os.MkdirAll(target, linfo.Mode().Perm())
		}
		in, err := os.Open(p)
		if err != nil {
			return err
		}
		defer in.Close()
		out, err := os.OpenFile(target, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, linfo.Mode().Perm())
		if err != nil {
			return err
		}
		if _, err := io.Copy(out, in); err != nil {
			_ = out.Close()
			return err
		}
		return out.Close()
	})
}
func stageLocalMacOSApp(ctx context.Context, srcPath, targetApp string) (stageDir, stagedApp string, err error) {
	info, err := os.Stat(srcPath)
	if err != nil {
		return "", "", &CheckError{Code: ErrCodeInvalidLocalArtifact, Message: fmt.Sprintf("local app bundle not found: %v", err), Err: err}
	}
	if !info.IsDir() || !strings.HasSuffix(filepath.Clean(srcPath), ".app") {
		return "", "", &CheckError{Code: ErrCodeInvalidLocalArtifact, Message: fmt.Sprintf("local artifact %s must be a .app bundle directory", srcPath)}
	}
	if samePathOrFile(srcPath, targetApp) {
		return "", "", &CheckError{Code: ErrCodeInvalidLocalArtifact, Message: "local app bundle path must differ from the running Pebble.app; build to a separate staging path first"}
	}
	bundledBin := filepath.Join(srcPath, "Contents", "Resources", "bin", "pebble")
	if binfo, berr := os.Stat(bundledBin); berr != nil || binfo.IsDir() {
		return "", "", &CheckError{Code: ErrCodeInvalidLocalArtifact, Message: "local app bundle is missing Contents/Resources/bin/pebble"}
	}
	parentDir := filepath.Dir(targetApp)
	stageDir = filepath.Join(parentDir, ".pebble-app-update-"+randomHexToken(6))
	if err := os.MkdirAll(stageDir, 0o755); err != nil {
		return "", "", &CheckError{Code: ErrCodeNotWritable, Message: fmt.Sprintf("cannot create staging dir in %s: %v", parentDir, err), Err: err}
	}
	cleanup := func() { _ = os.RemoveAll(stageDir) }
	stagedApp = filepath.Join(stageDir, "Pebble.app")
	if cloneErr := cloneFileOrDir(srcPath, stagedApp); cloneErr != nil {
		if _, lookErr := os.Stat("/usr/bin/ditto"); lookErr == nil {
			cmd := exec.CommandContext(ctx, "/usr/bin/ditto", srcPath, stagedApp)
			if out, err := cmd.CombinedOutput(); err != nil {
				cleanup()
				return "", "", &CheckError{Code: ErrCodeApplyFailed, Message: fmt.Sprintf("ditto stage copy failed: %s", strings.TrimSpace(string(out))), Err: err}
			}
		} else {
			if err := copyDirRecursive(srcPath, stagedApp); err != nil {
				cleanup()
				return "", "", &CheckError{Code: ErrCodeApplyFailed, Message: fmt.Sprintf("stage copy failed: %v", err), Err: err}
			}
		}
	}
	return stageDir, stagedApp, nil
}
func verifyStagedMacOSApp(ctx context.Context, stagedApp, expectedVersion string, skipCodesign bool, policy codesignPolicy) (string, error) {
	bundledBin := filepath.Join(stagedApp, "Contents", "Resources", "bin", "pebble")
	if skipCodesign {
		return verifyPebbleBinary(ctx, bundledBin, expectedVersion)
	}
	var (
		wg          sync.WaitGroup
		codesignErr error
		ver         string
		binErr      error
	)
	wg.Add(2)
	go func() {
		defer wg.Done()
		codesignErr = verifyMacOSAppCodesign(ctx, stagedApp, policy)
	}()
	go func() {
		defer wg.Done()
		ver, binErr = verifyPebbleBinary(ctx, bundledBin, expectedVersion)
	}()
	wg.Wait()
	if codesignErr != nil {
		return "", codesignErr
	}
	return ver, binErr
}
func isZipFile(p string) bool {
	if strings.HasSuffix(strings.ToLower(p), ".zip") {
		return true
	}
	f, err := os.Open(p)
	if err != nil {
		return false
	}
	defer f.Close()
	var magic [4]byte
	if _, err := io.ReadFull(f, magic[:]); err != nil {
		return false
	}
	return magic[0] == 'P' && magic[1] == 'K' && (magic[2] == 3 || magic[2] == 5 || magic[2] == 7)
}

func extractBinaryFromZip(archivePath, destDir string) (string, error) {
	zr, err := zip.OpenReader(archivePath)
	if err != nil {
		return "", &CheckError{Code: ErrCodeVerifyFailed, Message: fmt.Sprintf("invalid release zip archive: %v", err), Err: err}
	}
	defer zr.Close()
	var chosen *zip.File
	for _, zf := range zr.File {
		if zf.FileInfo().IsDir() || zf.Mode()&os.ModeSymlink != 0 {
			continue
		}
		cleaned, ok := fetchutil.CleanArchivePath(zf.Name)
		if !ok {
			return "", &CheckError{Code: ErrCodeVerifyFailed, Message: fmt.Sprintf("unsafe path %q in release zip archive", zf.Name)}
		}
		base := strings.ToLower(path.Base(cleaned))
		if base == "pebble.exe" || base == "pebble" {
			chosen = zf
			if base == "pebble.exe" {
				break
			}
		}
	}
	if chosen == nil {
		return "", &CheckError{Code: ErrCodeVerifyFailed, Message: "pebble binary not found inside release zip archive"}
	}
	rc, err := chosen.Open()
	if err != nil {
		return "", &CheckError{Code: ErrCodeVerifyFailed, Message: fmt.Sprintf("open binary in zip failed: %v", err), Err: err}
	}
	defer rc.Close()
	stagedPath := filepath.Join(destDir, ".pebble-update-"+randomHexToken(6))
	if strings.EqualFold(path.Ext(chosen.Name), ".exe") {
		stagedPath += ".exe"
	}
	n, werr := fetchutil.WriteFileLimited(stagedPath, rc, maxBinaryExtractBytes, 0o755, true, false)
	if werr != nil {
		if errors.Is(werr, fetchutil.ErrSizeExceeded) {
			return "", &CheckError{Code: ErrCodeVerifyFailed, Message: "extracted binary exceeds maximum size"}
		}
		var fileErr *fetchutil.FileOpError
		if errors.As(werr, &fileErr) && fileErr.Op == "create" {
			return "", &CheckError{Code: ErrCodeNotWritable, Message: fmt.Sprintf("cannot stage binary in %s: %v", destDir, fileErr.Err), Err: fileErr.Err}
		}
		return "", &CheckError{Code: ErrCodeVerifyFailed, Message: werr.Error(), Err: werr}
	}
	if n <= 0 {
		_ = os.Remove(stagedPath)
		return "", &CheckError{Code: ErrCodeVerifyFailed, Message: "extracted binary is empty"}
	}
	return stagedPath, nil
}

func extractWindowsAppFromZip(ctx context.Context, archivePath, parentDir string) (stageDir, stagedApp string, err error) {
	if err := precheckMacOSAppZip(archivePath); err != nil {
		return "", "", err
	}
	zr, err := zip.OpenReader(archivePath)
	if err != nil {
		return "", "", &CheckError{Code: ErrCodeVerifyFailed, Message: fmt.Sprintf("invalid release zip archive: %v", err), Err: err}
	}
	defer zr.Close()
	stageDir = filepath.Join(parentDir, ".pebble-app-update-"+randomHexToken(6))
	if err := os.MkdirAll(stageDir, 0o755); err != nil {
		return "", "", &CheckError{Code: ErrCodeNotWritable, Message: fmt.Sprintf("cannot create staging dir in %s: %v", parentDir, err), Err: err}
	}
	cleanup := func() { _ = os.RemoveAll(stageDir) }
	for _, zf := range zr.File {
		if ctx.Err() != nil {
			cleanup()
			return "", "", ctx.Err()
		}
		cleaned, ok := fetchutil.CleanArchivePath(zf.Name)
		if !ok {
			cleanup()
			return "", "", &CheckError{Code: ErrCodeVerifyFailed, Message: fmt.Sprintf("unsafe path %q in release zip archive", zf.Name)}
		}
		dst := filepath.Join(stageDir, filepath.FromSlash(cleaned))
		if zf.FileInfo().IsDir() {
			if err := os.MkdirAll(dst, 0o755); err != nil {
				cleanup()
				return "", "", &CheckError{Code: ErrCodeApplyFailed, Message: err.Error(), Err: err}
			}
			continue
		}
		if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
			cleanup()
			return "", "", &CheckError{Code: ErrCodeApplyFailed, Message: err.Error(), Err: err}
		}
		rc, err := zf.Open()
		if err != nil {
			cleanup()
			return "", "", &CheckError{Code: ErrCodeVerifyFailed, Message: err.Error(), Err: err}
		}
		mode := zf.Mode().Perm()
		if mode == 0 {
			mode = 0o644
		}
		_, werr := fetchutil.WriteFileLimited(dst, rc, maxBinaryExtractBytes, mode, false, false)
		_ = rc.Close()
		if werr != nil {
			cleanup()
			return "", "", &CheckError{Code: ErrCodeVerifyFailed, Message: werr.Error(), Err: werr}
		}
	}
	entries, _ := os.ReadDir(stageDir)
	if len(entries) == 1 && entries[0].IsDir() {
		return stageDir, filepath.Join(stageDir, entries[0].Name()), nil
	}
	return stageDir, stageDir, nil
}

func stageAndVerifyReleaseArchive(ctx context.Context, archivePath string, target InstallTarget, targetVer string, skipCodesign bool, policy codesignPolicy) (stageDir, stagedPath string, err error) {
	switch target.Kind {
	case InstallKindBinary:
		if isZipFile(archivePath) {
			if stagedPath, err = extractBinaryFromZip(archivePath, filepath.Dir(target.Path)); err != nil {
				return "", "", err
			}
		} else {
			if stagedPath, err = extractBinaryFromTarGz(archivePath, filepath.Dir(target.Path)); err != nil {
				return "", "", err
			}
		}
		if _, err := verifyPebbleBinary(ctx, stagedPath, targetVer); err != nil {
			cleanupStagedArtifact("", stagedPath)
			return "", "", err
		}
		return "", stagedPath, nil
	case InstallKindMacOSApp:
		if stageDir, stagedPath, err = extractMacOSAppFromZip(ctx, archivePath, filepath.Dir(target.Path)); err != nil {
			cleanupStagedArtifact(stageDir, stagedPath)
			return "", "", err
		}
		policy.TargetApp = target.Path
		if _, err := verifyStagedMacOSApp(ctx, stagedPath, targetVer, skipCodesign, policy); err != nil {
			cleanupStagedArtifact(stageDir, stagedPath)
			return "", "", err
		}
		return stageDir, stagedPath, nil
	case InstallKindWindowsApp:
		if stageDir, stagedPath, err = extractWindowsAppFromZip(ctx, archivePath, filepath.Dir(target.Path)); err != nil {
			cleanupStagedArtifact(stageDir, stagedPath)
			return "", "", err
		}
		binPath := findWindowsAppBinary(stagedPath)
		if binPath == "" {
			cleanupStagedArtifact(stageDir, stagedPath)
			return "", "", &CheckError{Code: ErrCodeVerifyFailed, Message: "pebble binary not found inside Windows app release archive"}
		}
		if _, err := verifyPebbleBinary(ctx, binPath, targetVer); err != nil {
			cleanupStagedArtifact(stageDir, stagedPath)
			return "", "", err
		}
		return stageDir, stagedPath, nil
	default:
		return "", "", &CheckError{Code: ErrCodeSelfUpdateUnsupported, Message: "unsupported install target kind"}
	}
}

func findWindowsAppBinary(appDir string) string {
	for _, rel := range []string{"Pebble.exe", "pebble.exe", filepath.Join("bin", "Pebble.exe"), filepath.Join("bin", "pebble.exe"), "pebble"} {
		cand := filepath.Join(appDir, rel)
		if info, err := os.Stat(cand); err == nil && !info.IsDir() {
			return cand
		}
	}
	return ""
}
func stageLocalWindowsApp(ctx context.Context, srcPath, targetApp string) (stageDir, stagedApp string, err error) {
	info, err := os.Stat(srcPath)
	if err != nil {
		return "", "", &CheckError{Code: ErrCodeInvalidLocalArtifact, Message: fmt.Sprintf("local Windows app artifact not found: %v", err), Err: err}
	}
	if samePathOrFile(srcPath, targetApp) {
		return "", "", &CheckError{Code: ErrCodeInvalidLocalArtifact, Message: "local Windows app artifact path must differ from the running installation; build to a separate staging path first"}
	}
	parentDir := filepath.Dir(targetApp)
	if info.IsDir() {
		if findWindowsAppBinary(srcPath) == "" {
			return "", "", &CheckError{Code: ErrCodeInvalidLocalArtifact, Message: "local Windows app directory is missing Pebble.exe"}
		}
		stageDir = filepath.Join(parentDir, ".pebble-app-update-"+randomHexToken(6))
		if err := os.MkdirAll(stageDir, 0o755); err != nil {
			return "", "", &CheckError{Code: ErrCodeNotWritable, Message: fmt.Sprintf("cannot create staging dir in %s: %v", parentDir, err), Err: err}
		}
		cleanup := func() { _ = os.RemoveAll(stageDir) }
		appName := filepath.Base(filepath.Clean(targetApp))
		if appName == "" || appName == "." || appName == string(filepath.Separator) {
			appName = "Pebble"
		}
		stagedApp = filepath.Join(stageDir, appName)
		if cloneErr := cloneFileOrDir(srcPath, stagedApp); cloneErr != nil {
			if err := copyDirRecursive(srcPath, stagedApp); err != nil {
				cleanup()
				return "", "", &CheckError{Code: ErrCodeApplyFailed, Message: fmt.Sprintf("stage copy failed: %v", err), Err: err}
			}
		}
		return stageDir, stagedApp, nil
	}
	if info.Mode().IsRegular() && isZipFile(srcPath) {
		if stageDir, stagedApp, err = extractWindowsAppFromZip(ctx, srcPath, parentDir); err != nil {
			cleanupStagedArtifact(stageDir, stagedApp)
			return "", "", err
		}
		if findWindowsAppBinary(stagedApp) == "" {
			cleanupStagedArtifact(stageDir, stagedApp)
			return "", "", &CheckError{Code: ErrCodeInvalidLocalArtifact, Message: "local Windows app archive is missing Pebble.exe"}
		}
		return stageDir, stagedApp, nil
	}
	return "", "", &CheckError{Code: ErrCodeInvalidLocalArtifact, Message: fmt.Sprintf("local artifact %s must be a Windows app directory or .zip archive", srcPath)}
}
func stageAndVerifyLocalArtifact(ctx context.Context, localPath string, target InstallTarget, skipCodesign bool, policy codesignPolicy) (stageDir, stagedPath, targetVer string, err error) {
	cleaned := strings.TrimSpace(localPath)
	if cleaned == "" || !filepath.IsAbs(cleaned) {
		return "", "", "", &CheckError{Code: ErrCodeInvalidLocalArtifact, Message: "local artifact path must be an absolute path"}
	}
	cleaned = filepath.Clean(cleaned)
	switch target.Kind {
	case InstallKindBinary:
		if stagedPath, err = stageLocalBinary(cleaned, target.Path); err != nil {
			return "", "", "", err
		}
		if targetVer, err = verifyPebbleBinary(ctx, stagedPath, ""); err != nil {
			_ = os.Remove(stagedPath)
			return "", "", "", err
		}
		return "", stagedPath, targetVer, nil
	case InstallKindMacOSApp:
		if stageDir, stagedPath, err = stageLocalMacOSApp(ctx, cleaned, target.Path); err != nil {
			return "", "", "", err
		}
		policy.TargetApp = target.Path
		if targetVer, err = verifyStagedMacOSApp(ctx, stagedPath, "", skipCodesign, policy); err != nil {
			cleanupStagedArtifact(stageDir, stagedPath)
			return "", "", "", err
		}
		return stageDir, stagedPath, targetVer, nil
	case InstallKindWindowsApp:
		if stageDir, stagedPath, err = stageLocalWindowsApp(ctx, cleaned, target.Path); err != nil {
			return "", "", "", err
		}
		binPath := findWindowsAppBinary(stagedPath)
		if binPath == "" {
			cleanupStagedArtifact(stageDir, stagedPath)
			return "", "", "", &CheckError{Code: ErrCodeInvalidLocalArtifact, Message: "staged Windows app is missing Pebble.exe"}
		}
		if targetVer, err = verifyPebbleBinary(ctx, binPath, ""); err != nil {
			cleanupStagedArtifact(stageDir, stagedPath)
			return "", "", "", err
		}
		return stageDir, stagedPath, targetVer, nil
	default:
		return "", "", "", &CheckError{Code: ErrCodeSelfUpdateUnsupported, Message: "unsupported install target kind"}
	}
}

type LocalArtifactInfo struct {
	Path        string `json:"path"`
	TargetPath  string `json:"targetPath"`
	InstallKind string `json:"installKind"`
	Version     string `json:"version"`
	SHA256      string `json:"sha256"`
	Size        int64  `json:"size,omitempty"`
}

type StagedLocalArtifact struct {
	StageDir     string `json:"stageDir"`
	StagedPath   string `json:"stagedPath"`
	OriginalPath string `json:"originalPath"`
	TargetPath   string `json:"targetPath"`
	InstallKind  string `json:"installKind"`
	Version      string `json:"version"`
	SHA256       string `json:"sha256"`
	Size         int64  `json:"size,omitempty"`
}

const pendingApprovalStagesSubdir = "pending-update-approvals"

func (m *Manager) pendingApprovalBaseDir() string {
	if m != nil && strings.TrimSpace(m.statePath) != "" {
		return filepath.Join(filepath.Dir(m.statePath), pendingApprovalStagesSubdir)
	}
	return filepath.Join(os.TempDir(), "pebble-"+pendingApprovalStagesSubdir)
}

func (m *Manager) CleanupStalePendingArtifacts() {
	if m == nil || strings.TrimSpace(m.statePath) == "" {
		return
	}
	_ = os.RemoveAll(m.pendingApprovalBaseDir())
}

func CleanupPendingLocalArtifact(stageDir string) {
	if dir := strings.TrimSpace(stageDir); dir != "" {
		_ = os.RemoveAll(dir)
	}
}

func (m *Manager) StagePendingLocalArtifact(ctx context.Context, localPath string) (StagedLocalArtifact, error) {
	target := DetectInstallTarget(m.installTargetPath)
	if !target.Supported {
		code, msg := ErrCodeSelfUpdateUnsupported, fmt.Sprintf("in-place self-update is not supported for this installation (%s)", target.Reason)
		if target.Reason == ReasonNotWritable {
			code, msg = ErrCodeNotWritable, fmt.Sprintf("installation path %s is not writable", target.Path)
		}
		return StagedLocalArtifact{}, &CheckError{Code: code, Message: msg}
	}
	cleaned := strings.TrimSpace(localPath)
	if cleaned == "" || !filepath.IsAbs(cleaned) {
		return StagedLocalArtifact{}, &CheckError{Code: ErrCodeInvalidLocalArtifact, Message: "local artifact path must be an absolute path"}
	}
	cleaned = filepath.Clean(cleaned)
	info, err := os.Stat(cleaned)
	if err != nil {
		return StagedLocalArtifact{}, &CheckError{Code: ErrCodeInvalidLocalArtifact, Message: fmt.Sprintf("local update artifact not found: %v", err), Err: err}
	}
	if samePathOrFile(cleaned, target.Path) {
		return StagedLocalArtifact{}, &CheckError{Code: ErrCodeInvalidLocalArtifact, Message: "local update artifact path must differ from the running installation; build to a separate staging path first"}
	}
	baseDir := m.pendingApprovalBaseDir()
	if err := os.MkdirAll(baseDir, 0o700); err != nil {
		return StagedLocalArtifact{}, &CheckError{Code: ErrCodeApplyFailed, Message: fmt.Sprintf("cannot create pending update staging dir: %v", err), Err: err}
	}
	stageDir := filepath.Join(baseDir, "stage-"+randomHexToken(8))
	if err := os.MkdirAll(stageDir, 0o700); err != nil {
		return StagedLocalArtifact{}, &CheckError{Code: ErrCodeApplyFailed, Message: fmt.Sprintf("cannot create pending update staging dir: %v", err), Err: err}
	}
	cleanup := func() { _ = os.RemoveAll(stageDir) }

	m.mu.Lock()
	skipCodesign, policy := m.skipCodesignVerify, m.codesignPolicy
	m.mu.Unlock()

	res := StagedLocalArtifact{
		StageDir:     stageDir,
		OriginalPath: cleaned,
		TargetPath:   target.Path,
		InstallKind:  target.Kind,
	}
	switch target.Kind {
	case InstallKindBinary:
		if info.IsDir() || !info.Mode().IsRegular() {
			cleanup()
			return StagedLocalArtifact{}, &CheckError{Code: ErrCodeInvalidLocalArtifact, Message: fmt.Sprintf("local binary %s must be a regular file", cleaned)}
		}
		if info.Size() <= 0 || info.Size() > maxBinaryExtractBytes {
			cleanup()
			return StagedLocalArtifact{}, &CheckError{Code: ErrCodeInvalidLocalArtifact, Message: fmt.Sprintf("invalid local binary size %d", info.Size())}
		}
		stagedPath := filepath.Join(stageDir, "pebble")
		if cloneErr := cloneFileOrDir(cleaned, stagedPath); cloneErr == nil {
			if err := os.Chmod(stagedPath, 0o755); err != nil {
				cleanup()
				return StagedLocalArtifact{}, &CheckError{Code: ErrCodeApplyFailed, Message: err.Error(), Err: err}
			}
		} else {
			in, oerr := os.Open(cleaned)
			if oerr != nil {
				cleanup()
				return StagedLocalArtifact{}, &CheckError{Code: ErrCodeInvalidLocalArtifact, Message: fmt.Sprintf("cannot open local binary: %v", oerr), Err: oerr}
			}
			_, werr := fetchutil.WriteFileLimited(stagedPath, in, maxBinaryExtractBytes, 0o755, true, false)
			_ = in.Close()
			if werr != nil {
				cleanup()
				if errors.Is(werr, fetchutil.ErrSizeExceeded) {
					return StagedLocalArtifact{}, &CheckError{Code: ErrCodeInvalidLocalArtifact, Message: "local binary exceeds maximum size"}
				}
				return StagedLocalArtifact{}, &CheckError{Code: ErrCodeApplyFailed, Message: werr.Error(), Err: werr}
			}
		}
		sha, err := hashFileSHA256(stagedPath)
		if err != nil {
			cleanup()
			return StagedLocalArtifact{}, &CheckError{Code: ErrCodeInvalidLocalArtifact, Message: fmt.Sprintf("hash staged binary: %v", err), Err: err}
		}
		ver, err := verifyPebbleBinary(ctx, stagedPath, "")
		if err != nil {
			cleanup()
			return StagedLocalArtifact{}, err
		}
		res.StagedPath, res.Version, res.SHA256, res.Size = stagedPath, ver, sha, info.Size()
		return res, nil
	case InstallKindMacOSApp:
		if !info.IsDir() || !strings.HasSuffix(cleaned, ".app") {
			cleanup()
			return StagedLocalArtifact{}, &CheckError{Code: ErrCodeInvalidLocalArtifact, Message: fmt.Sprintf("local artifact %s must be a .app bundle directory", cleaned)}
		}
		if binfo, berr := os.Stat(filepath.Join(cleaned, "Contents", "Resources", "bin", "pebble")); berr != nil || binfo.IsDir() {
			cleanup()
			return StagedLocalArtifact{}, &CheckError{Code: ErrCodeInvalidLocalArtifact, Message: "local app bundle is missing Contents/Resources/bin/pebble"}
		}
		stagedApp := filepath.Join(stageDir, "Pebble.app")
		if cloneErr := cloneFileOrDir(cleaned, stagedApp); cloneErr != nil {
			if _, lookErr := os.Stat("/usr/bin/ditto"); lookErr == nil {
				cmd := exec.CommandContext(ctx, "/usr/bin/ditto", cleaned, stagedApp)
				if out, err := cmd.CombinedOutput(); err != nil {
					cleanup()
					return StagedLocalArtifact{}, &CheckError{Code: ErrCodeApplyFailed, Message: fmt.Sprintf("ditto stage copy failed: %s", strings.TrimSpace(string(out))), Err: err}
				}
			} else if err := copyDirRecursive(cleaned, stagedApp); err != nil {
				cleanup()
				return StagedLocalArtifact{}, &CheckError{Code: ErrCodeApplyFailed, Message: fmt.Sprintf("stage copy failed: %v", err), Err: err}
			}
		}
		stagedBin := filepath.Join(stagedApp, "Contents", "Resources", "bin", "pebble")
		binfo, berr := os.Stat(stagedBin)
		if berr != nil || binfo.IsDir() {
			cleanup()
			return StagedLocalArtifact{}, &CheckError{Code: ErrCodeInvalidLocalArtifact, Message: "staged app bundle is missing Contents/Resources/bin/pebble"}
		}
		sha, err := hashFileSHA256(stagedBin)
		if err != nil {
			cleanup()
			return StagedLocalArtifact{}, &CheckError{Code: ErrCodeInvalidLocalArtifact, Message: fmt.Sprintf("hash staged bundled binary: %v", err), Err: err}
		}
		policy.TargetApp = target.Path
		ver, err := verifyStagedMacOSApp(ctx, stagedApp, "", skipCodesign, policy)
		if err != nil {
			cleanup()
			return StagedLocalArtifact{}, err
		}
		res.StagedPath, res.Version, res.SHA256, res.Size = stagedApp, ver, sha, binfo.Size()
		return res, nil
	case InstallKindWindowsApp:
		var stagedApp string
		if info.IsDir() {
			if findWindowsAppBinary(cleaned) == "" {
				cleanup()
				return StagedLocalArtifact{}, &CheckError{Code: ErrCodeInvalidLocalArtifact, Message: "local Windows app directory is missing Pebble.exe"}
			}
			appName := filepath.Base(filepath.Clean(target.Path))
			if appName == "" || appName == "." || appName == string(filepath.Separator) {
				appName = "Pebble"
			}
			stagedApp = filepath.Join(stageDir, appName)
			if cloneErr := cloneFileOrDir(cleaned, stagedApp); cloneErr != nil {
				if err := copyDirRecursive(cleaned, stagedApp); err != nil {
					cleanup()
					return StagedLocalArtifact{}, &CheckError{Code: ErrCodeApplyFailed, Message: fmt.Sprintf("stage copy failed: %v", err), Err: err}
				}
			}
		} else if info.Mode().IsRegular() && isZipFile(cleaned) {
			extractedDir, extractedApp, err := extractWindowsAppFromZip(ctx, cleaned, stageDir)
			if err != nil {
				cleanup()
				return StagedLocalArtifact{}, err
			}
			_ = extractedDir
			stagedApp = extractedApp
		} else {
			cleanup()
			return StagedLocalArtifact{}, &CheckError{Code: ErrCodeInvalidLocalArtifact, Message: fmt.Sprintf("local artifact %s must be a Windows app directory or .zip archive", cleaned)}
		}
		binPath := findWindowsAppBinary(stagedApp)
		if binPath == "" {
			cleanup()
			return StagedLocalArtifact{}, &CheckError{Code: ErrCodeInvalidLocalArtifact, Message: "staged Windows app is missing Pebble.exe"}
		}
		binfo, berr := os.Stat(binPath)
		if berr != nil || binfo.IsDir() {
			cleanup()
			return StagedLocalArtifact{}, &CheckError{Code: ErrCodeInvalidLocalArtifact, Message: fmt.Sprintf("stat staged Windows app binary: %v", berr), Err: berr}
		}
		sha, err := hashFileSHA256(binPath)
		if err != nil {
			cleanup()
			return StagedLocalArtifact{}, &CheckError{Code: ErrCodeInvalidLocalArtifact, Message: fmt.Sprintf("hash staged Windows app binary: %v", err), Err: err}
		}
		ver, err := verifyPebbleBinary(ctx, binPath, "")
		if err != nil {
			cleanup()
			return StagedLocalArtifact{}, err
		}
		res.StagedPath, res.Version, res.SHA256, res.Size = stagedApp, ver, sha, binfo.Size()
		return res, nil
	default:
		cleanup()
		return StagedLocalArtifact{}, &CheckError{Code: ErrCodeSelfUpdateUnsupported, Message: "unsupported install target kind"}
	}
}

func VerifyStagedLocalArtifact(art StagedLocalArtifact) error {
	if strings.TrimSpace(art.StagedPath) == "" || strings.TrimSpace(art.SHA256) == "" {
		return nil
	}
	var hashTarget string
	switch art.InstallKind {
	case InstallKindBinary:
		hashTarget = art.StagedPath
	case InstallKindMacOSApp:
		hashTarget = filepath.Join(art.StagedPath, "Contents", "Resources", "bin", "pebble")
	case InstallKindWindowsApp:
		hashTarget = findWindowsAppBinary(art.StagedPath)
	default:
		hashTarget = art.StagedPath
	}
	if strings.TrimSpace(hashTarget) == "" {
		return &CheckError{Code: ErrCodeChecksumMismatch, Message: "staged update artifact is missing; please request approval again"}
	}
	actualSHA, err := hashFileSHA256(hashTarget)
	if err != nil {
		return &CheckError{Code: ErrCodeChecksumMismatch, Message: fmt.Sprintf("staged update artifact unreadable while awaiting approval: %v", err), Err: err}
	}
	if !strings.EqualFold(actualSHA, strings.TrimSpace(art.SHA256)) {
		return &CheckError{Code: ErrCodeChecksumMismatch, Message: "staged update artifact changed while awaiting approval; please request approval again"}
	}
	return nil
}

func (m *Manager) InspectLocalArtifact(ctx context.Context, localPath string) (LocalArtifactInfo, error) {
	target := DetectInstallTarget(m.installTargetPath)
	if !target.Supported {
		code, msg := ErrCodeSelfUpdateUnsupported, fmt.Sprintf("in-place self-update is not supported for this installation (%s)", target.Reason)
		if target.Reason == ReasonNotWritable {
			code, msg = ErrCodeNotWritable, fmt.Sprintf("installation path %s is not writable", target.Path)
		}
		return LocalArtifactInfo{}, &CheckError{Code: code, Message: msg}
	}
	cleaned := strings.TrimSpace(localPath)
	if cleaned == "" || !filepath.IsAbs(cleaned) {
		return LocalArtifactInfo{}, &CheckError{Code: ErrCodeInvalidLocalArtifact, Message: "local artifact path must be an absolute path"}
	}
	cleaned = filepath.Clean(cleaned)
	info, err := os.Stat(cleaned)
	if err != nil {
		return LocalArtifactInfo{}, &CheckError{Code: ErrCodeInvalidLocalArtifact, Message: fmt.Sprintf("local update artifact not found: %v", err), Err: err}
	}
	if samePathOrFile(cleaned, target.Path) {
		return LocalArtifactInfo{}, &CheckError{Code: ErrCodeInvalidLocalArtifact, Message: "local update artifact path must differ from the running installation; build to a separate staging path first"}
	}
	res := LocalArtifactInfo{
		Path:        cleaned,
		TargetPath:  target.Path,
		InstallKind: target.Kind,
	}
	switch target.Kind {
	case InstallKindBinary:
		if info.IsDir() || !info.Mode().IsRegular() {
			return LocalArtifactInfo{}, &CheckError{Code: ErrCodeInvalidLocalArtifact, Message: fmt.Sprintf("local binary %s must be a regular file", cleaned)}
		}
		if info.Size() <= 0 {
			return LocalArtifactInfo{}, &CheckError{Code: ErrCodeInvalidLocalArtifact, Message: "local binary is empty"}
		}
		sha, err := hashFileSHA256(cleaned)
		if err != nil {
			return LocalArtifactInfo{}, &CheckError{Code: ErrCodeInvalidLocalArtifact, Message: fmt.Sprintf("hash local binary: %v", err), Err: err}
		}
		ver, err := verifyPebbleBinary(ctx, cleaned, "")
		if err != nil {
			return LocalArtifactInfo{}, err
		}
		res.Version, res.SHA256, res.Size = ver, sha, info.Size()
		return res, nil
	case InstallKindMacOSApp:
		if !info.IsDir() || !strings.HasSuffix(cleaned, ".app") {
			return LocalArtifactInfo{}, &CheckError{Code: ErrCodeInvalidLocalArtifact, Message: fmt.Sprintf("local artifact %s must be a .app bundle directory", cleaned)}
		}
		bundledBin := filepath.Join(cleaned, "Contents", "Resources", "bin", "pebble")
		binfo, berr := os.Stat(bundledBin)
		if berr != nil || binfo.IsDir() {
			return LocalArtifactInfo{}, &CheckError{Code: ErrCodeInvalidLocalArtifact, Message: "local app bundle is missing Contents/Resources/bin/pebble"}
		}
		sha, err := hashFileSHA256(bundledBin)
		if err != nil {
			return LocalArtifactInfo{}, &CheckError{Code: ErrCodeInvalidLocalArtifact, Message: fmt.Sprintf("hash bundled binary: %v", err), Err: err}
		}
		ver, err := verifyPebbleBinary(ctx, bundledBin, "")
		if err != nil {
			return LocalArtifactInfo{}, err
		}
		res.Version, res.SHA256, res.Size = ver, sha, binfo.Size()
		return res, nil
	case InstallKindWindowsApp:
		if info.IsDir() {
			binPath := findWindowsAppBinary(cleaned)
			if binPath == "" {
				return LocalArtifactInfo{}, &CheckError{Code: ErrCodeInvalidLocalArtifact, Message: "local Windows app directory is missing Pebble.exe"}
			}
			binfo, berr := os.Stat(binPath)
			if berr != nil || binfo.IsDir() {
				return LocalArtifactInfo{}, &CheckError{Code: ErrCodeInvalidLocalArtifact, Message: fmt.Sprintf("stat local Windows app binary: %v", berr), Err: berr}
			}
			sha, err := hashFileSHA256(binPath)
			if err != nil {
				return LocalArtifactInfo{}, &CheckError{Code: ErrCodeInvalidLocalArtifact, Message: fmt.Sprintf("hash local Windows app binary: %v", err), Err: err}
			}
			ver, err := verifyPebbleBinary(ctx, binPath, "")
			if err != nil {
				return LocalArtifactInfo{}, err
			}
			res.Version, res.SHA256, res.Size = ver, sha, binfo.Size()
			return res, nil
		}
		if info.Mode().IsRegular() && isZipFile(cleaned) {
			sha, err := hashFileSHA256(cleaned)
			if err != nil {
				return LocalArtifactInfo{}, &CheckError{Code: ErrCodeInvalidLocalArtifact, Message: fmt.Sprintf("hash local Windows app archive: %v", err), Err: err}
			}
			res.SHA256, res.Size = sha, info.Size()
			return res, nil
		}
		return LocalArtifactInfo{}, &CheckError{Code: ErrCodeInvalidLocalArtifact, Message: fmt.Sprintf("local artifact %s must be a Windows app directory or .zip archive", cleaned)}
	default:
		return LocalArtifactInfo{}, &CheckError{Code: ErrCodeSelfUpdateUnsupported, Message: "unsupported install target kind"}
	}
}
