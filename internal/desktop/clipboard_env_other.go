//go:build !linux

package desktop

import (
	"os"
	"runtime"
	"strings"
)

func ResolveClipboardEnv(extraEnv []string) []string {
	env := mergeEnv(os.Environ(), extraEnv)
	if runtime.GOOS == "darwin" {
		hasUTF8Lang, hasUTF8LC := false, false
		for _, kv := range env {
			zzIf(strings.HasPrefix(kv, "LANG=") && strings.Contains(strings.ToUpper(kv), "UTF-8"), func() { hasUTF8Lang = true })
			zzIf(strings.HasPrefix(kv, "LC_CTYPE=") && strings.Contains(strings.ToUpper(kv), "UTF-8"), func() { hasUTF8LC = true })
		}
		zzIf(!hasUTF8Lang, func() { env = append(env, "LANG=en_US.UTF-8") })
		zzIf(!hasUTF8LC, func() { env = append(env, "LC_CTYPE=UTF-8") })
	}
	return env
}
