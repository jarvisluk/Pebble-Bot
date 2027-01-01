package project

import (
	"path"
	"slices"
	"strings"
)

var excludedBuildArtifactIgnorePatterns = []string{
	"build/",
	"*.dSYM/",
	"*.xcresult/",
	"*.debug.dylib",
	"*.dylib",
	"*.a",
	"*.o",
	"CompilationCache.noindex/",
	"bot-hub-desktop",
}

var excludedBuildArtifactDirSegments = map[string]struct{}{
	"build":                    {},
	"compilationcache.noindex": {},
}

var excludedBuildArtifactDirSuffixes = []string{
	".dsym",
	".xcresult",
}

var excludedBuildArtifactFileNames = map[string]struct{}{
	"bot-hub-desktop": {},
}

var excludedBuildArtifactFileSuffixes = []string{
	".debug.dylib",
	".dylib",
	".a",
	".o",
}

// BuildArtifactIgnorePatterns returns a copy of the mandatory gitignore patterns
// excluded from pebble baseline/checkpoint and worktree WIP snapshots.
func BuildArtifactIgnorePatterns() []string {
	return slices.Clone(excludedBuildArtifactIgnorePatterns)
}

// IsExcludedBuildArtifactPath reports whether rel refers to a build artifact
// that must never be snapshotted into refs/nodes/* mirrors or checkpoints.
func IsExcludedBuildArtifactPath(rel string) bool {
	p := strings.ReplaceAll(strings.TrimSpace(rel), "\\", "/")
	p = strings.TrimPrefix(p, "./")
	p = strings.TrimSuffix(p, "/")
	if p == "" {
		return false
	}
	p = strings.TrimPrefix(path.Clean("/"+p), "/")
	if p == "" || p == "." {
		return false
	}
	lower := strings.ToLower(p)
	parts := strings.Split(lower, "/")
	for _, seg := range parts {
		if _, ok := excludedBuildArtifactDirSegments[seg]; ok {
			return true
		}
		for _, suffix := range excludedBuildArtifactDirSuffixes {
			if strings.HasSuffix(seg, suffix) {
				return true
			}
		}
	}
	base := parts[len(parts)-1]
	if _, ok := excludedBuildArtifactFileNames[base]; ok {
		return true
	}
	for _, suffix := range excludedBuildArtifactFileSuffixes {
		if strings.HasSuffix(base, suffix) {
			return true
		}
	}
	return false
}
