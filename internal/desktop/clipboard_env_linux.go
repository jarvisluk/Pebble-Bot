//go:build linux

package desktop

import "os"

func ResolveClipboardEnv(extraEnv []string) []string {
	_, _, effEnv := resolveLinuxX11Env(extraEnv)
	return mergeEnv(os.Environ(), effEnv)
}
