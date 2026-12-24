package update

import (
	"debug/buildinfo"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
)

const InstallKindBinary, InstallKindMacOSApp, InstallKindWindowsApp, InstallKindAPK, ReasonDevBuild, ReasonNotWritable, ReasonUnsupportedPlatform = "binary", "macos_app", "windows_app", "apk", "dev_build", "not_writable", "unsupported_platform"

const desktopMainPath = "bot-hub/cmd/bot-hub-desktop"

type InstallTarget struct {
	Supported          bool
	Kind, Path, Reason string
}

func DetectInstallTarget(overridePath string) InstallTarget {
	return detectInstallTargetFor(overridePath, runtime.GOOS)
}
var (
	resolvedPathCacheMu sync.RWMutex
	resolvedPathCache   = map[string]string{}
)

func resolveCleanExePath(raw string) string {
	resolvedPathCacheMu.RLock()
	cached, ok := resolvedPathCache[raw]
	resolvedPathCacheMu.RUnlock()
	if ok {
		if _, err := os.Lstat(raw); err == nil {
			return cached
		}
	}
	exePath := raw
	if resolved, err := filepath.EvalSymlinks(exePath); err == nil && resolved != "" {
		exePath = resolved
	}
	if abs, err := filepath.Abs(exePath); err == nil && abs != "" {
		exePath = abs
	}
	exePath = filepath.Clean(exePath)
	resolvedPathCacheMu.Lock()
	if len(resolvedPathCache) > 64 {
		resolvedPathCache = map[string]string{}
	}
	resolvedPathCache[raw] = exePath
	resolvedPathCacheMu.Unlock()
	return exePath
}

func detectInstallTargetFor(overridePath, goos string) InstallTarget {
	if goos != "darwin" && goos != "linux" && goos != "windows" {
		return InstallTarget{Supported: false, Reason: ReasonUnsupportedPlatform}
	}
	explicit := strings.TrimSpace(overridePath)
	zzIf(explicit == "", func() { explicit = strings.TrimSpace(os.Getenv("PEBBLE_SELF_UPDATE_TARGET")) })
	exePath := explicit
	if exePath == "" {
		var err error
		if exePath, err = os.Executable(); err != nil || strings.TrimSpace(exePath) == "" {
			return InstallTarget{Supported: false, Reason: ReasonUnsupportedPlatform}
		}
	}
	exePath = resolveCleanExePath(exePath)
	if explicit == "" && isEphemeralGoBuildPath(exePath) {
		return InstallTarget{Supported: false, Path: exePath, Reason: ReasonDevBuild}
	}
	if goos == "darwin" {
		if appPath, ok := extractMacOSAppBundlePath(exePath); ok {
			if parentDir := filepath.Dir(appPath); !isDirWritable(parentDir) {
				return InstallTarget{Supported: false, Kind: InstallKindMacOSApp, Path: appPath, Reason: ReasonNotWritable}
			}
			return InstallTarget{Supported: true, Kind: InstallKindMacOSApp, Path: appPath}
		}
		if isDesktopMainBinary(exePath) {
			return InstallTarget{Supported: false, Path: exePath, Reason: ReasonUnsupportedPlatform}
		}
	}
	if goos == "windows" {
		if appDir, ok := extractWindowsAppBundlePath(exePath); ok {
			if parentDir := filepath.Dir(appDir); !isDirWritable(parentDir) {
				return InstallTarget{Supported: false, Kind: InstallKindWindowsApp, Path: appDir, Reason: ReasonNotWritable}
			}
			return InstallTarget{Supported: true, Kind: InstallKindWindowsApp, Path: appDir}
		}
		if isDesktopMainBinary(exePath) {
			return InstallTarget{Supported: false, Kind: InstallKindWindowsApp, Path: exePath, Reason: ReasonUnsupportedPlatform}
		}
	}
	if goos == "linux" && isDesktopMainBinary(exePath) {
		return InstallTarget{Supported: false, Path: exePath, Reason: ReasonUnsupportedPlatform}
	}
	if parentDir := filepath.Dir(exePath); !isDirWritable(parentDir) {
		return InstallTarget{Supported: false, Kind: InstallKindBinary, Path: exePath, Reason: ReasonNotWritable}
	}
	return InstallTarget{Supported: true, Kind: InstallKindBinary, Path: exePath}
}

type cachedBuildInfoPath struct {
	size      int64
	mtimeNano int64
	mainPath  string
}

var (
	buildInfoPathCacheMu sync.RWMutex
	buildInfoPathCache   = map[string]cachedBuildInfoPath{}
)

func readExecutableMainPath(exePath string) string {
	info, err := os.Stat(exePath)
	if err != nil || !info.Mode().IsRegular() {
		return ""
	}
	sz, mt := info.Size(), info.ModTime().UnixNano()
	buildInfoPathCacheMu.RLock()
	cached, ok := buildInfoPathCache[exePath]
	buildInfoPathCacheMu.RUnlock()
	if ok && cached.size == sz && cached.mtimeNano == mt {
		return cached.mainPath
	}
	mainPath := ""
	if bi, berr := buildinfo.ReadFile(exePath); berr == nil && bi != nil {
		mainPath = bi.Path
	}
	buildInfoPathCacheMu.Lock()
	if len(buildInfoPathCache) > 64 {
		buildInfoPathCache = map[string]cachedBuildInfoPath{}
	}
	buildInfoPathCache[exePath] = cachedBuildInfoPath{size: sz, mtimeNano: mt, mainPath: mainPath}
	buildInfoPathCacheMu.Unlock()
	return mainPath
}

func isDesktopMainBinary(exePath string) bool {
	return readExecutableMainPath(exePath) == desktopMainPath
}

func isWindowsDesktopDir(dir string) bool {
	for _, rel := range []string{"Pebble.exe", "pebble.exe", "PebbleDesktop.exe", "pebble-desktop.exe", filepath.Join("bin", "Pebble.exe"), filepath.Join("bin", "pebble.exe")} {
		cand := filepath.Join(dir, rel)
		if info, err := os.Stat(cand); err == nil && !info.IsDir() && isDesktopMainBinary(cand) {
			return true
		}
	}
	return false
}

func extractWindowsAppBundlePath(exePath string) (string, bool) {
	cleaned := filepath.Clean(exePath)
	info, err := os.Stat(cleaned)
	if err == nil && info.IsDir() {
		if hasWindowsAppBundleMarker(cleaned) || isWindowsDesktopDir(cleaned) {
			return cleaned, true
		}
		return "", false
	}
	dir := filepath.Dir(cleaned)
	base := strings.ToLower(filepath.Base(cleaned))
	if isDesktopMainBinary(cleaned) {
		parent := filepath.Dir(dir)
		if strings.EqualFold(filepath.Base(dir), "bin") && hasWindowsAppBundleMarker(parent) {
			return parent, true
		}
		if dir != parent {
			return dir, true
		}
		return "", false
	}
	if base == "pebble.exe" || base == "bot-hub.exe" || base == "pebbledesktop.exe" {
		if hasWindowsAppBundleMarker(dir) {
			return dir, true
		}
		parent := filepath.Dir(dir)
		if strings.EqualFold(filepath.Base(dir), "bin") && hasWindowsAppBundleMarker(parent) {
			return parent, true
		}
	}
	return "", false
}

func hasWindowsAppBundleMarker(dir string) bool {
	for _, marker := range []string{"resources", "PebbleDesktop.exe", "pebble-desktop.exe", "WebView2Loader.dll"} {
		if _, err := os.Stat(filepath.Join(dir, marker)); err == nil {
			return true
		}
	}
	return false
}
func isEphemeralGoBuildPath(p string) bool {
	slash := filepath.ToSlash(p)
	return zzPick(strings.Contains(slash, "/go-build") || strings.HasSuffix(slash, ".test"), true, false)
}
func extractMacOSAppBundlePath(exePath string) (string, bool) {
	cleaned := filepath.Clean(exePath)
	if strings.HasSuffix(cleaned, ".app") {
		if info, err := os.Stat(cleaned); err == nil && info.IsDir() {
			return cleaned, true
		}
		return cleaned, true
	}
	slash := filepath.ToSlash(cleaned)
	for _, suffix := range []string{"/Contents/Resources/bin/pebble", "/Contents/Resources/bin/bot-hub"} {
		if strings.HasSuffix(slash, suffix) {
			if appSlash := strings.TrimSuffix(slash, suffix); strings.HasSuffix(appSlash, ".app") {
				return filepath.FromSlash(appSlash), true
			}
		}
	}
	return "", false
}
func isDirWritable(dir string) bool {
	if strings.TrimSpace(dir) == "" {
		return false
	}
	if ok, fast := isDirWritableFast(dir); fast {
		return ok
	}
	f, err := os.CreateTemp(dir, ".pebble-write-probe-*")
	if err != nil {
		return false
	}
	name := f.Name()
	_ = f.Close()
	_ = os.Remove(name)
	return true
}
func samePathOrFile(a, b string) bool {
	ca, cb := filepath.Clean(a), filepath.Clean(b)
	if ca == cb {
		return true
	}
	if ra, err := filepath.EvalSymlinks(ca); err == nil {
		ca = filepath.Clean(ra)
	}
	if rb, err := filepath.EvalSymlinks(cb); err == nil {
		cb = filepath.Clean(rb)
	}
	if ca == cb {
		return true
	}
	ia, errA := os.Stat(ca)
	if ib, errB := os.Stat(cb); errA == nil && errB == nil && os.SameFile(ia, ib) {
		return true
	}
	return false
}
