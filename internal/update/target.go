package update

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
)

const (
	InstallKindBinary   = "binary"
	InstallKindMacOSApp = "macos_app"

	ReasonDevBuild            = "dev_build"
	ReasonNotWritable         = "not_writable"
	ReasonUnsupportedPlatform = "unsupported_platform"
)

type InstallTarget struct {
	Supported bool
	Kind      string
	Path      string
	Reason    string
}

func DetectInstallTarget(overridePath string) InstallTarget {
	return detectInstallTargetFor(overridePath, runtime.GOOS)
}

func detectInstallTargetFor(overridePath, goos string) InstallTarget {
	if goos != "darwin" && goos != "linux" {
		return InstallTarget{Supported: false, Reason: ReasonUnsupportedPlatform}
	}

	explicit := strings.TrimSpace(overridePath)
	if explicit == "" {
		explicit = strings.TrimSpace(os.Getenv("PEBBLE_SELF_UPDATE_TARGET"))
	}

	exePath := explicit
	if exePath == "" {
		var err error
		exePath, err = os.Executable()
		if err != nil || strings.TrimSpace(exePath) == "" {
			return InstallTarget{Supported: false, Reason: ReasonUnsupportedPlatform}
		}
	}
	if resolved, err := filepath.EvalSymlinks(exePath); err == nil && resolved != "" {
		exePath = resolved
	}
	if abs, err := filepath.Abs(exePath); err == nil && abs != "" {
		exePath = abs
	}
	exePath = filepath.Clean(exePath)

	if explicit == "" && isEphemeralGoBuildPath(exePath) {
		return InstallTarget{Supported: false, Path: exePath, Reason: ReasonDevBuild}
	}

	if goos == "darwin" {
		if appPath, ok := extractMacOSAppBundlePath(exePath); ok {
			parentDir := filepath.Dir(appPath)
			if !isDirWritable(parentDir) {
				return InstallTarget{
					Supported: false,
					Kind:      InstallKindMacOSApp,
					Path:      appPath,
					Reason:    ReasonNotWritable,
				}
			}
			return InstallTarget{
				Supported: true,
				Kind:      InstallKindMacOSApp,
				Path:      appPath,
			}
		}
	}

	parentDir := filepath.Dir(exePath)
	if !isDirWritable(parentDir) {
		return InstallTarget{
			Supported: false,
			Kind:      InstallKindBinary,
			Path:      exePath,
			Reason:    ReasonNotWritable,
		}
	}
	return InstallTarget{
		Supported: true,
		Kind:      InstallKindBinary,
		Path:      exePath,
	}
}

func isEphemeralGoBuildPath(p string) bool {
	slash := filepath.ToSlash(p)
	if strings.Contains(slash, "/go-build") {
		return true
	}
	if strings.HasSuffix(slash, ".test") {
		return true
	}
	return false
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
			appSlash := strings.TrimSuffix(slash, suffix)
			if strings.HasSuffix(appSlash, ".app") {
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
	ca := filepath.Clean(a)
	cb := filepath.Clean(b)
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
	ib, errB := os.Stat(cb)
	if errA == nil && errB == nil && os.SameFile(ia, ib) {
		return true
	}
	return false
}
