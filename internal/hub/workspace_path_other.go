//go:build !(darwin || freebsd || netbsd || openbsd)

package hub

import "path/filepath"

func resolveCachedRootReal(rootPath string) (string, bool) {
	real, err := filepath.EvalSymlinks(rootPath)
	if err != nil {
		return "", false
	}
	return real, true
}

func resolveRelFast(rootReal, relSlash string) (string, bool, error) {
	return "", false, nil
}
