package project

import (
	"bytes"
	"io"
	"os"
	"path"
	"slices"
	"strings"
)

const (
	// DefaultMaxCheckpointBinaryBytes is the fallback size cap for non-source
	// binary files in task checkpoints when callers do not supply a stricter limit.
	DefaultMaxCheckpointBinaryBytes int64 = 2 << 20
	binarySniffBytes                      = 8 << 10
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

// BuildArtifactExcludePathspecs returns git exclude pathspecs corresponding to
// BuildArtifactIgnorePatterns for use with git add/diff in checkpoint snapshots.
func BuildArtifactExcludePathspecs() []string {
	return []string{
		":(exclude)build", ":(exclude,glob)**/build", ":(exclude,glob)**/build/**",
		":(exclude)CompilationCache.noindex", ":(exclude,glob)**/CompilationCache.noindex", ":(exclude,glob)**/CompilationCache.noindex/**",
		":(exclude,glob)*.dSYM", ":(exclude,glob)**/*.dSYM", ":(exclude,glob)**/*.dSYM/**",
		":(exclude,glob)*.xcresult", ":(exclude,glob)**/*.xcresult", ":(exclude,glob)**/*.xcresult/**",
		":(exclude,glob)*.debug.dylib", ":(exclude,glob)**/*.debug.dylib",
		":(exclude,glob)*.dylib", ":(exclude,glob)**/*.dylib",
		":(exclude,glob)*.a", ":(exclude,glob)**/*.a",
		":(exclude,glob)*.o", ":(exclude,glob)**/*.o",
		":(exclude)bot-hub-desktop", ":(exclude,glob)**/bot-hub-desktop",
	}
}

func isBinaryFile(fullPath string) bool {
	f, err := os.Open(fullPath)
	if err != nil {
		return false
	}
	defer f.Close()
	var buf [binarySniffBytes]byte
	n, err := f.Read(buf[:])
	if n == 0 || (err != nil && err != io.EOF) {
		return false
	}
	return bytes.IndexByte(buf[:n], 0) >= 0
}

// ShouldSkipCheckpointFile reports whether a candidate file should be excluded
// from a task checkpoint or WIP snapshot because it is a build artifact or an
// oversized binary file exceeding maxBytes.
func ShouldSkipCheckpointFile(rel, fullPath string, maxBytes int64) (bool, string) {
	if IsExcludedBuildArtifactPath(rel) {
		return true, "build_artifact"
	}
	if maxBytes > 0 && strings.TrimSpace(fullPath) != "" {
		if info, err := os.Lstat(fullPath); err == nil && info.Mode().IsRegular() && info.Size() > maxBytes {
			if isBinaryFile(fullPath) {
				return true, "oversized_binary"
			}
		}
	}
	return false, ""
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
