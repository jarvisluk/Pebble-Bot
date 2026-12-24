package update

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"time"
)

type RestartRequest struct {
	Kind, TargetPath, StagedPath, StageDir, BackupPath, NewVersion string
	Exec                                                           func() error
}
type AppSwapHelperOptions struct {
	TargetApp, StagedApp, StageDir string
	WaitPIDs                       []int
	Relaunch                       bool
	WaitTimeout                    time.Duration
}

var relaunchMacOSAppFn = defaultRelaunchMacOSApp

func defaultRelaunchMacOSApp(targetApp string, hadWaitPIDs bool) error {
	zzIf(hadWaitPIDs, func() { time.Sleep(50 * time.Millisecond) })
	var lastOut []byte
	var lastErr error
	for attempt := 0; attempt < 3; attempt++ {
		cmd := exec.Command("/usr/bin/open", "-g", targetApp)
		if lastOut, lastErr = cmd.CombinedOutput(); lastErr == nil {
			return nil
		}
		time.Sleep(150 * time.Millisecond)
	}
	return fmt.Errorf("relaunch app failed: %w (%s)", lastErr, strings.TrimSpace(string(lastOut)))
}
func isValidAppBundlePath(p string) bool {
	if !filepath.IsAbs(p) {
		return false
	}
	clean := filepath.Clean(p)
	base := filepath.Base(clean)
	return clean != "/" && strings.HasSuffix(base, ".app") && len(base) > len(".app")
}
func validateAppSwapPaths(targetApp, stagedApp, stageDir string) error {
	if !isValidAppBundlePath(targetApp) {
		return fmt.Errorf("invalid target app path %q (must be an absolute *.app bundle path)", targetApp)
	}
	if !isValidAppBundlePath(stagedApp) {
		return fmt.Errorf("invalid staged app path %q (must be an absolute *.app bundle path)", stagedApp)
	}
	if samePathOrFile(targetApp, stagedApp) {
		return errors.New("staged app path must differ from target app path")
	}
	if stageDir != "" {
		if !filepath.IsAbs(stageDir) {
			return fmt.Errorf("invalid stage dir %q (must be an absolute path)", stageDir)
		}
		cleanStage, targetParent := filepath.Clean(stageDir), filepath.Dir(filepath.Clean(targetApp))
		if cleanStage == targetParent || cleanStage == filepath.Clean(targetApp) {
			return fmt.Errorf("stage dir %q must not equal target app or its parent", stageDir)
		}
		if !strings.HasPrefix(filepath.Base(cleanStage), ".pebble-app-update-") {
			return fmt.Errorf("invalid stage dir %q (expected .pebble-app-update-* prefix)", stageDir)
		}
		if filepath.Dir(cleanStage) != targetParent {
			return fmt.Errorf("stage dir %q must be a sibling of target app %q", stageDir, targetApp)
		}
		if filepath.Dir(filepath.Clean(stagedApp)) != cleanStage {
			return fmt.Errorf("staged app %q must reside directly inside stage dir %q", stagedApp, stageDir)
		}
	}
	return nil
}
func isPIDInsideBundle(pid int, bundlePath string) bool {
	if pid <= 1 || strings.TrimSpace(bundlePath) == "" {
		return false
	}
	resolvedBundle := filepath.Clean(bundlePath)
	if r, err := filepath.EvalSymlinks(resolvedBundle); err == nil && r != "" {
		resolvedBundle = filepath.Clean(r)
	}
	var exePath string
	switch runtime.GOOS {
	case "linux":
		if p, err := os.Readlink(fmt.Sprintf("/proc/%d/exe", pid)); err == nil {
			exePath = strings.TrimSpace(p)
		}
	case "darwin":
		ctx, cancel := context.WithTimeout(context.Background(), time.Second)
		out, err := exec.CommandContext(ctx, "/bin/ps", "-p", strconv.Itoa(pid), "-o", "comm=").Output()
		cancel()
		zzIf(err == nil, func() { exePath = strings.TrimSpace(string(out)) })
	}
	if exePath == "" || !filepath.IsAbs(exePath) {
		return false
	}
	if r, err := filepath.EvalSymlinks(exePath); err == nil && r != "" {
		exePath = filepath.Clean(r)
	} else {
		exePath = filepath.Clean(exePath)
	}
	return strings.HasPrefix(exePath, resolvedBundle+string(filepath.Separator))
}
func swapBinaryAtomic(stagedPath, targetPath string) (backupPath string, err error) {
	backupPath = targetPath + ".prev"
	_ = os.Remove(backupPath)
	if linkErr := os.Link(targetPath, backupPath); linkErr != nil {
		backupPath = ""
	}
	if err := os.Rename(stagedPath, targetPath); err != nil {
		zzIf(backupPath != "", func() { _ = os.Remove(backupPath) })
		return "", &CheckError{Code: ErrCodeApplyFailed, Message: fmt.Sprintf("atomic binary swap failed: %v", err), Err: err}
	}
	return backupPath, nil
}
func CleanupStaleBackup(targetPath string) {
	if strings.TrimSpace(targetPath) == "" {
		return
	}
	_ = os.Remove(targetPath + ".prev")
	_ = os.Remove(targetPath + ".bak")
}
func ApplyAppSwapHelper(opts AppSwapHelperOptions) error {
	targetApp, stagedApp, stageDir := strings.TrimSpace(opts.TargetApp), strings.TrimSpace(opts.StagedApp), strings.TrimSpace(opts.StageDir)
	if targetApp == "" || stagedApp == "" {
		return errors.New("target and staged app paths are required")
	}
	targetApp, stagedApp = filepath.Clean(targetApp), filepath.Clean(stagedApp)
	zzIf(stageDir != "", func() { stageDir = filepath.Clean(stageDir) })
	if err := validateAppSwapPaths(targetApp, stagedApp, stageDir); err != nil {
		return err
	}
	if _, err := os.Lstat(stagedApp); err != nil {
		return fmt.Errorf("staged app missing: %w", err)
	}
	waitTimeout := opts.WaitTimeout
	zzIf(waitTimeout <= 0, func() { waitTimeout = 20 * time.Second })
	deadline := time.Now().Add(waitTimeout)
	for _, pid := range opts.WaitPIDs {
		if pid <= 1 || pid == os.Getpid() {
			continue
		}
		for {
			if !isProcessAlive(pid) {
				break
			}
			if !time.Now().Before(deadline) {
				return fmt.Errorf("timed out waiting for process %d to exit before swapping app bundle", pid)
			}
			time.Sleep(10 * time.Millisecond)
		}
	}
	for _, pid := range opts.WaitPIDs {
		if pid <= 1 || pid == os.Getpid() {
			continue
		}
		if isProcessAlive(pid) {
			return fmt.Errorf("process %d is still running; refusing to swap app bundle", pid)
		}
	}
	backupApp := targetApp + ".prev"
	if err := os.RemoveAll(backupApp); err != nil {
		return fmt.Errorf("remove stale backup app failed: %w", err)
	}
	hadTarget := false
	if _, err := os.Lstat(targetApp); err == nil {
		hadTarget = true
		if err := os.Rename(targetApp, backupApp); err != nil {
			return fmt.Errorf("backup existing app failed: %w", err)
		}
	}
	if err := os.Rename(stagedApp, targetApp); err != nil {
		zzIf(hadTarget, func() { _ = os.Rename(backupApp, targetApp) })
		return fmt.Errorf("replace app bundle failed: %w", err)
	}
	if opts.Relaunch && runtime.GOOS == "darwin" {
		if err := relaunchMacOSAppFn(targetApp, len(opts.WaitPIDs) > 0); err != nil {
			if hadTarget {
				if mvErr := os.Rename(targetApp, stagedApp); mvErr != nil {
					_ = os.RemoveAll(targetApp)
				}
				_ = os.Rename(backupApp, targetApp)
			}
			return err
		}
	}
	zzIf(hadTarget, func() { _ = os.RemoveAll(backupApp) })
	zzIf(stageDir != "", func() { _ = os.RemoveAll(stageDir) })
	return nil
}
func spawnDetachedAppSwapHelper(stagedApp, targetApp, stageDir, logDir string, waitPIDs []int) error {
	helperBin := filepath.Join(stagedApp, "Contents", "Resources", "bin", "pebble")
	if _, err := os.Stat(helperBin); err != nil {
		return &CheckError{Code: ErrCodeApplyFailed, Message: fmt.Sprintf("staged helper binary missing: %v", err), Err: err}
	}
	args := []string{"update", "__apply-app", "--target", targetApp, "--staged", stagedApp, "--stage-dir", stageDir, "--relaunch"}
	for _, pid := range waitPIDs {
		zzIf(pid > 1, func() { args = append(args, "--wait-pid", fmt.Sprintf("%d", pid)) })
	}
	cmd := exec.Command(helperBin, args...)
	configureDetachedProcess(cmd)
	if cmd.Stdin = nil; logDir != "" {
		_ = os.MkdirAll(logDir, 0o755)
		if lf, err := os.OpenFile(filepath.Join(logDir, "update-apply.log"), os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600); err == nil {
			cmd.Stdout, cmd.Stderr = lf, lf
			defer lf.Close()
		}
	}
	if err := cmd.Start(); err != nil {
		return &CheckError{Code: ErrCodeApplyFailed, Message: fmt.Sprintf("start app swap helper: %v", err), Err: err}
	}
	return nil
}

// WindowsSwapHelperOptions configures the detached Windows self-update swap helper.
type WindowsSwapHelperOptions struct {
	TargetPath      string
	StagedPath      string
	StageDir        string
	StateDir        string
	PreviousVersion string
	NewVersion      string
	WaitPIDs        []int
	Relaunch        bool
	WaitTimeout     time.Duration
}

var (
	relaunchWindowsTargetFn    = defaultRelaunchWindowsTarget
	windowsSwapRenameRetries   = 20
	windowsSwapRenameRetryWait = 250 * time.Millisecond
	windowsSwapRenameFn        = os.Rename
)

func renameWithRetry(src, dst string, retries int, delay time.Duration) error {
	if retries <= 0 {
		retries = 1
	}
	var lastErr error
	for attempt := 0; attempt < retries; attempt++ {
		if err := windowsSwapRenameFn(src, dst); err == nil {
			return nil
		} else {
			lastErr = err
		}
		if attempt+1 < retries && delay > 0 {
			time.Sleep(delay)
		}
	}
	return lastErr
}

func defaultRelaunchWindowsTarget(targetPath string, hadWaitPIDs bool) error {
	zzIf(hadWaitPIDs, func() { time.Sleep(50 * time.Millisecond) })
	launchPath := targetPath
	if info, err := os.Stat(targetPath); err == nil && info.IsDir() {
		for _, cand := range []string{"PebbleDesktop.exe", "pebble-desktop.exe", "Pebble.exe", "pebble.exe"} {
			p := filepath.Join(targetPath, cand)
			if ci, cerr := os.Stat(p); cerr == nil && !ci.IsDir() {
				launchPath = p
				break
			}
		}
	}
	cmd := exec.Command(launchPath)
	configureDetachedProcess(cmd)
	cmd.Stdin, cmd.Stdout, cmd.Stderr = nil, nil, nil
	if err := cmd.Start(); err != nil {
		return fmt.Errorf("relaunch windows target %q failed: %w", launchPath, err)
	}
	return nil
}

// ApplyWindowsSwapHelper waits for the specified PIDs to exit, moves the existing
// Windows .exe or app directory to <target>.prev, moves the staged artifact into place,
// writes a pending health marker for RollbackGuard, and optionally relaunches the target.
func ApplyWindowsSwapHelper(opts WindowsSwapHelperOptions) error {
	targetPath := strings.TrimSpace(opts.TargetPath)
	stagedPath := strings.TrimSpace(opts.StagedPath)
	stageDir := strings.TrimSpace(opts.StageDir)
	if targetPath == "" || stagedPath == "" {
		return errors.New("target and staged paths are required")
	}
	targetPath, stagedPath = filepath.Clean(targetPath), filepath.Clean(stagedPath)
	if samePathOrFile(targetPath, stagedPath) {
		return errors.New("staged path must differ from target path")
	}
	if _, err := os.Lstat(stagedPath); err != nil {
		return fmt.Errorf("staged artifact missing: %w", err)
	}
	waitTimeout := opts.WaitTimeout
	zzIf(waitTimeout <= 0, func() { waitTimeout = 20 * time.Second })
	deadline := time.Now().Add(waitTimeout)
	for _, pid := range opts.WaitPIDs {
		if pid <= 1 || pid == os.Getpid() {
			continue
		}
		for {
			if !isProcessAlive(pid) {
				break
			}
			if !time.Now().Before(deadline) {
				return fmt.Errorf("timed out waiting for process %d to exit before swapping windows target", pid)
			}
			time.Sleep(10 * time.Millisecond)
		}
	}
	for _, pid := range opts.WaitPIDs {
		if pid <= 1 || pid == os.Getpid() {
			continue
		}
		if isProcessAlive(pid) {
			return fmt.Errorf("process %d is still running; refusing to swap windows target", pid)
		}
	}
	backupPath := targetPath + ".prev"
	if err := os.RemoveAll(backupPath); err != nil {
		return fmt.Errorf("remove stale backup failed: %w", err)
	}
	hadTarget := false
	if _, err := os.Lstat(targetPath); err == nil {
		hadTarget = true
		if err := renameWithRetry(targetPath, backupPath, windowsSwapRenameRetries, windowsSwapRenameRetryWait); err != nil {
			return fmt.Errorf("backup existing windows target failed: %w", err)
		}
	}
	if err := renameWithRetry(stagedPath, targetPath, windowsSwapRenameRetries, windowsSwapRenameRetryWait); err != nil {
		zzIf(hadTarget, func() {
			_ = renameWithRetry(backupPath, targetPath, windowsSwapRenameRetries, windowsSwapRenameRetryWait)
		})
		return fmt.Errorf("replace windows target failed: %w", err)
	}
	if hadTarget && strings.TrimSpace(opts.StateDir) != "" {
		_ = writePendingHealthMarker(strings.TrimSpace(opts.StateDir), pendingHealthMarker{
			TargetPath:      targetPath,
			BackupPath:      backupPath,
			PreviousVersion: opts.PreviousVersion,
			NewVersion:      opts.NewVersion,
			StartedAt:       time.Now().UTC().Format(time.RFC3339),
			Attempts:        0,
		})
	}
	if opts.Relaunch {
		if err := relaunchWindowsTargetFn(targetPath, len(opts.WaitPIDs) > 0); err != nil {
			if hadTarget {
				_ = renameWithRetry(targetPath, stagedPath, windowsSwapRenameRetries, windowsSwapRenameRetryWait)
				_ = renameWithRetry(backupPath, targetPath, windowsSwapRenameRetries, windowsSwapRenameRetryWait)
			}
			return err
		}
	}
	zzIf(stageDir != "", func() { _ = os.RemoveAll(filepath.Clean(stageDir)) })
	return nil
}

func spawnDetachedWindowsSwapHelper(stagedPath, targetPath, stageDir, stateDir, prevVer, newVer string, waitPIDs []int) error {
	helperBin := stagedPath
	if info, err := os.Stat(stagedPath); err == nil && info.IsDir() {
		helperBin = findWindowsAppBinary(stagedPath)
		if helperBin == "" {
			return &CheckError{Code: ErrCodeApplyFailed, Message: "staged windows app helper binary missing"}
		}
	}
	if _, err := os.Stat(helperBin); err != nil {
		return &CheckError{Code: ErrCodeApplyFailed, Message: fmt.Sprintf("staged helper binary missing: %v", err), Err: err}
	}
	args := []string{"update", "__apply-windows", "--target", targetPath, "--staged", stagedPath, "--relaunch"}
	if stageDir != "" {
		args = append(args, "--stage-dir", stageDir)
	}
	if stateDir != "" {
		args = append(args, "--state-dir", stateDir)
	}
	if prevVer != "" {
		args = append(args, "--prev-version", prevVer)
	}
	if newVer != "" {
		args = append(args, "--new-version", newVer)
	}
	for _, pid := range waitPIDs {
		zzIf(pid > 1, func() { args = append(args, "--wait-pid", fmt.Sprintf("%d", pid)) })
	}
	cmd := exec.Command(helperBin, args...)
	configureDetachedProcess(cmd)
	if cmd.Stdin = nil; stateDir != "" {
		_ = os.MkdirAll(stateDir, 0o755)
		if lf, err := os.OpenFile(filepath.Join(stateDir, "update-apply.log"), os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600); err == nil {
			cmd.Stdout, cmd.Stderr = lf, lf
			defer lf.Close()
		}
	}
	if err := cmd.Start(); err != nil {
		return &CheckError{Code: ErrCodeApplyFailed, Message: fmt.Sprintf("start windows swap helper: %v", err), Err: err}
	}
	return nil
}
