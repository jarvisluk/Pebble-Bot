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

// RestartRequest carries the post-drain restart handoff invoked after HTTP/Hub shutdown.
type RestartRequest struct {
	Kind       string
	TargetPath string
	StagedPath string
	StageDir   string
	BackupPath string
	NewVersion string
	Exec       func() error
}

// AppSwapHelperOptions configures ApplyAppSwapHelper (used by `pebble update __apply-app`).
type AppSwapHelperOptions struct {
	TargetApp   string
	StagedApp   string
	StageDir    string
	WaitPIDs    []int
	Relaunch    bool
	WaitTimeout time.Duration
}

// relaunchMacOSAppFn can be overridden in unit tests to verify rollback on relaunch failure.
var relaunchMacOSAppFn = defaultRelaunchMacOSApp

func defaultRelaunchMacOSApp(targetApp string, hadWaitPIDs bool) error {
	// Brief settle after old PIDs exit so macOS LaunchServices clears the exiting app instance.
	if hadWaitPIDs {
		time.Sleep(350 * time.Millisecond)
	}
	var lastOut []byte
	var lastErr error
	for attempt := 0; attempt < 3; attempt++ {
		cmd := exec.Command("/usr/bin/open", "-g", targetApp)
		lastOut, lastErr = cmd.CombinedOutput()
		if lastErr == nil {
			return nil
		}
		time.Sleep(500 * time.Millisecond)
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
		cleanStage := filepath.Clean(stageDir)
		targetParent := filepath.Dir(filepath.Clean(targetApp))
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

// isPIDInsideBundle reports whether pid's executable path resides inside bundlePath.
// Used to avoid waiting on an unrelated parent shell (e.g. zsh) when pebble was launched from a terminal.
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
		if err == nil {
			exePath = strings.TrimSpace(string(out))
		}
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
	// Preserve a hardlink backup of the current binary on the same filesystem for exec rollback.
	if linkErr := os.Link(targetPath, backupPath); linkErr != nil {
		backupPath = ""
	}
	if err := os.Rename(stagedPath, targetPath); err != nil {
		if backupPath != "" {
			_ = os.Remove(backupPath)
		}
		return "", &CheckError{
			Code:    ErrCodeApplyFailed,
			Message: fmt.Sprintf("atomic binary swap failed: %v", err),
			Err:     err,
		}
	}
	return backupPath, nil
}

// CleanupStaleBackup removes a leftover `<exe>.prev` backup after a successful restart.
func CleanupStaleBackup(targetPath string) {
	if strings.TrimSpace(targetPath) == "" {
		return
	}
	_ = os.Remove(targetPath + ".prev")
}

// ApplyAppSwapHelper waits for waitPIDs to exit, atomically swaps stagedApp into targetApp,
// optionally relaunches targetApp via `open -g` (rolling back to backup on relaunch failure),
// and cleans up backup & staging directories only after relaunch succeeds.
func ApplyAppSwapHelper(opts AppSwapHelperOptions) error {
	targetApp := strings.TrimSpace(opts.TargetApp)
	stagedApp := strings.TrimSpace(opts.StagedApp)
	stageDir := strings.TrimSpace(opts.StageDir)
	if targetApp == "" || stagedApp == "" {
		return errors.New("target and staged app paths are required")
	}
	targetApp = filepath.Clean(targetApp)
	stagedApp = filepath.Clean(stagedApp)
	if stageDir != "" {
		stageDir = filepath.Clean(stageDir)
	}
	if err := validateAppSwapPaths(targetApp, stagedApp, stageDir); err != nil {
		return err
	}
	if _, err := os.Lstat(stagedApp); err != nil {
		return fmt.Errorf("staged app missing: %w", err)
	}

	waitTimeout := opts.WaitTimeout
	if waitTimeout <= 0 {
		waitTimeout = 20 * time.Second
	}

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
			time.Sleep(100 * time.Millisecond)
		}
	}
	// Re-verify all wait PIDs have exited before mutating targetApp.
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
		if hadTarget {
			_ = os.Rename(backupApp, targetApp)
		}
		return fmt.Errorf("replace app bundle failed: %w", err)
	}

	// Keep backupApp intact until relaunch succeeds so we can roll back if the new bundle fails to launch.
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

	if hadTarget {
		_ = os.RemoveAll(backupApp)
	}
	if stageDir != "" {
		_ = os.RemoveAll(stageDir)
	}
	return nil
}

func spawnDetachedAppSwapHelper(stagedApp, targetApp, stageDir, logDir string, waitPIDs []int) error {
	helperBin := filepath.Join(stagedApp, "Contents", "Resources", "bin", "pebble")
	if _, err := os.Stat(helperBin); err != nil {
		return &CheckError{Code: ErrCodeApplyFailed, Message: fmt.Sprintf("staged helper binary missing: %v", err), Err: err}
	}
	args := []string{
		"update", "__apply-app",
		"--target", targetApp,
		"--staged", stagedApp,
		"--stage-dir", stageDir,
		"--relaunch",
	}
	for _, pid := range waitPIDs {
		if pid > 1 {
			args = append(args, "--wait-pid", fmt.Sprintf("%d", pid))
		}
	}

	cmd := exec.Command(helperBin, args...)
	configureDetachedProcess(cmd)
	cmd.Stdin = nil
	if logDir != "" {
		_ = os.MkdirAll(logDir, 0o755)
		if lf, err := os.OpenFile(filepath.Join(logDir, "update-apply.log"), os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600); err == nil {
			cmd.Stdout = lf
			cmd.Stderr = lf
			defer lf.Close()
		}
	}
	if err := cmd.Start(); err != nil {
		return &CheckError{Code: ErrCodeApplyFailed, Message: fmt.Sprintf("start app swap helper: %v", err), Err: err}
	}
	return nil
}
