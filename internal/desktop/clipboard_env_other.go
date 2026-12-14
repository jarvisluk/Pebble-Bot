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
		hasUTF8Lang := false
		hasUTF8LC := false
		for _, kv := range env {
			if strings.HasPrefix(kv, "LANG=") && strings.Contains(strings.ToUpper(kv), "UTF-8") {
				hasUTF8Lang = true
			}
			if strings.HasPrefix(kv, "LC_CTYPE=") && strings.Contains(strings.ToUpper(kv), "UTF-8") {
				hasUTF8LC = true
			}
		}
		if !hasUTF8Lang {
			env = append(env, "LANG=en_US.UTF-8")
		}
		if !hasUTF8LC {
			env = append(env, "LC_CTYPE=UTF-8")
		}
	}
	return env
}
