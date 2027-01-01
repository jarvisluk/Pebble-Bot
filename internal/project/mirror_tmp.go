package project

import (
	"context"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"time"

	"github.com/jarvisluk/pebble-kit/procutil"
)

const (
	mirrorTmpObjDirPrefix = "tmp_objdir-"
	maxMirrorTmpWalkItems = 4096
)

var mirrorTmpPackPrefixes = []string{
	"tmp_pack_",
	"tmp_idx_",
	"tmp_rev_",
	"tmp_mtimes_",
}

// MirrorTmpSnapshot captures existing temporary git pack files and quarantine
// object directories in a bare mirror before a git write operation starts.
type MirrorTmpSnapshot struct {
	packFiles map[string]struct{}
	objDirs   map[string]struct{}
}

// test hook for deterministic live-holder tests; nil in production.
var mirrorTmpLiveHolderCheck func(ctx context.Context, bareRepoPath string, candidates []string) map[string]bool

func isMirrorTmpPackFileName(name string) bool {
	for _, pfx := range mirrorTmpPackPrefixes {
		if strings.HasPrefix(name, pfx) {
			return true
		}
	}
	return false
}

func isMirrorTmpObjDirName(name string) bool {
	return strings.HasPrefix(name, mirrorTmpObjDirPrefix)
}

// SnapshotMirrorTmpArtifacts records the names of pre-existing temporary pack
// files (objects/pack/tmp_*) and quarantine object directories
// (objects/tmp_objdir-*) in bareRepoPath.
func SnapshotMirrorTmpArtifacts(bareRepoPath string) MirrorTmpSnapshot {
	cleanRepo := strings.TrimSpace(bareRepoPath)
	if cleanRepo == "" {
		return MirrorTmpSnapshot{}
	}
	var snap MirrorTmpSnapshot
	packDir := filepath.Join(cleanRepo, "objects", "pack")
	if entries, err := os.ReadDir(packDir); err == nil {
		for _, de := range entries {
			if isMirrorTmpPackFileName(de.Name()) {
				if snap.packFiles == nil {
					snap.packFiles = make(map[string]struct{})
				}
				snap.packFiles[de.Name()] = struct{}{}
			}
		}
	}
	objDir := filepath.Join(cleanRepo, "objects")
	if entries, err := os.ReadDir(objDir); err == nil {
		for _, de := range entries {
			if isMirrorTmpObjDirName(de.Name()) {
				if snap.objDirs == nil {
					snap.objDirs = make(map[string]struct{})
				}
				snap.objDirs[de.Name()] = struct{}{}
			}
		}
	}
	return snap
}

// CleanOrphanMirrorTmpArtifacts removes temporary pack files and quarantine
// object directories created after pre was captured (while skipping anything
// currently held open by a live process). Callers should hold the per-project
// mirror lock after the aborted git process group has exited.
func CleanOrphanMirrorTmpArtifacts(bareRepoPath string, pre MirrorTmpSnapshot) (int, int64) {
	return cleanMirrorTmpArtifactsAt(context.Background(), bareRepoPath, 0, time.Now(), pre.packFiles, pre.objDirs)
}

// InspectMirrorTmpArtifacts counts leftover temporary pack files
// (objects/pack/tmp_*) and quarantine directories (objects/tmp_objdir-*) along
// with their total regular-file bytes.
func InspectMirrorTmpArtifacts(bareRepoPath string) (int, int64) {
	cleanRepo := strings.TrimSpace(bareRepoPath)
	if cleanRepo == "" {
		return 0, 0
	}
	var (
		count int
		bytes int64
	)
	packDir := filepath.Join(cleanRepo, "objects", "pack")
	if entries, err := os.ReadDir(packDir); err == nil {
		for _, de := range entries {
			if de.IsDir() || !isMirrorTmpPackFileName(de.Name()) {
				continue
			}
			fullPath := filepath.Join(packDir, de.Name())
			if info, lerr := os.Lstat(fullPath); lerr == nil && info.Mode().IsRegular() {
				count++
				bytes += info.Size()
			}
		}
	}
	objDir := filepath.Join(cleanRepo, "objects")
	if entries, err := os.ReadDir(objDir); err == nil {
		for _, de := range entries {
			if !isMirrorTmpObjDirName(de.Name()) {
				continue
			}
			fullDir := filepath.Join(objDir, de.Name())
			info, lerr := os.Lstat(fullDir)
			if lerr != nil || !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
				continue
			}
			count++
			dirBytes, _ := measureTmpObjDir(fullDir, info.ModTime())
			bytes += dirBytes
		}
	}
	return count, bytes
}

func measureTmpObjDir(dirPath string, dirModTime time.Time) (int64, time.Time) {
	var totalBytes int64
	latestMod := dirModTime
	visited := 0
	_ = filepath.WalkDir(dirPath, func(p string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return nil
		}
		visited++
		if visited > maxMirrorTmpWalkItems {
			return fs.SkipAll
		}
		info, lerr := os.Lstat(p)
		if lerr != nil {
			return nil
		}
		if info.ModTime().After(latestMod) {
			latestMod = info.ModTime()
		}
		if info.Mode()&os.ModeSymlink != 0 {
			if d.IsDir() {
				return fs.SkipDir
			}
			return nil
		}
		if info.Mode().IsRegular() {
			totalBytes += info.Size()
		}
		return nil
	})
	return totalBytes, latestMod
}

type mirrorTmpCandidate struct {
	fullPath string
	isDir    bool
	size     int64
}

func cleanMirrorTmpArtifactsAt(
	ctx context.Context,
	bareRepoPath string,
	maxAge time.Duration,
	now time.Time,
	skipPackFiles map[string]struct{},
	skipObjDirs map[string]struct{},
) (int, int64) {
	cleanRepo := strings.TrimSpace(bareRepoPath)
	if cleanRepo == "" {
		return 0, 0
	}
	var candidates []mirrorTmpCandidate

	packDir := filepath.Join(cleanRepo, "objects", "pack")
	if entries, err := os.ReadDir(packDir); err == nil {
		for _, de := range entries {
			name := de.Name()
			if !isMirrorTmpPackFileName(name) {
				continue
			}
			if skipPackFiles != nil {
				if _, keep := skipPackFiles[name]; keep {
					continue
				}
			}
			fullPath := filepath.Join(packDir, name)
			info, lerr := os.Lstat(fullPath)
			if lerr != nil || !info.Mode().IsRegular() {
				continue
			}
			if maxAge > 0 && now.Sub(info.ModTime()) < maxAge {
				continue
			}
			candidates = append(candidates, mirrorTmpCandidate{
				fullPath: fullPath,
				isDir:    false,
				size:     info.Size(),
			})
		}
	}

	objDir := filepath.Join(cleanRepo, "objects")
	if entries, err := os.ReadDir(objDir); err == nil {
		for _, de := range entries {
			name := de.Name()
			if !isMirrorTmpObjDirName(name) {
				continue
			}
			if skipObjDirs != nil {
				if _, keep := skipObjDirs[name]; keep {
					continue
				}
			}
			fullDir := filepath.Join(objDir, name)
			info, lerr := os.Lstat(fullDir)
			if lerr != nil || !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
				continue
			}
			dirBytes, latestMod := measureTmpObjDir(fullDir, info.ModTime())
			if maxAge > 0 && now.Sub(latestMod) < maxAge {
				continue
			}
			candidates = append(candidates, mirrorTmpCandidate{
				fullPath: fullDir,
				isDir:    true,
				size:     dirBytes,
			})
		}
	}

	if len(candidates) == 0 {
		return 0, 0
	}

	candPaths := make([]string, len(candidates))
	for i, c := range candidates {
		candPaths[i] = c.fullPath
	}
	held := detectLiveMirrorTmpHolders(ctx, cleanRepo, candPaths)

	var (
		removed   int
		reclaimed int64
	)
	for _, c := range candidates {
		if held[c.fullPath] {
			continue
		}
		if c.isDir {
			if rmErr := os.RemoveAll(c.fullPath); rmErr == nil {
				removed++
				reclaimed += c.size
			}
		} else {
			if rmErr := os.Remove(c.fullPath); rmErr == nil {
				removed++
				reclaimed += c.size
			}
		}
	}
	return removed, reclaimed
}

func detectLiveMirrorTmpHolders(ctx context.Context, bareRepoPath string, candidates []string) map[string]bool {
	if len(candidates) == 0 {
		return nil
	}
	if mirrorTmpLiveHolderCheck != nil {
		return mirrorTmpLiveHolderCheck(ctx, bareRepoPath, candidates)
	}
	if ctx == nil {
		ctx = context.Background()
	}
	if runtime.GOOS == "linux" {
		if held, ok := detectLiveMirrorTmpHoldersLinux(bareRepoPath, candidates); ok {
			return held
		}
	}
	if runtime.GOOS == "windows" {
		// Windows rejects Remove/RemoveAll on open files directly; no external probe needed.
		return nil
	}
	return detectLiveMirrorTmpHoldersLsof(ctx, candidates)
}

func detectLiveMirrorTmpHoldersLinux(bareRepoPath string, candidates []string) (map[string]bool, bool) {
	procEntries, err := os.ReadDir("/proc")
	if err != nil {
		return nil, false
	}
	normObjects := evalCleanPath(filepath.Join(bareRepoPath, "objects"))
	if normObjects == "" {
		normObjects = filepath.Clean(filepath.Join(bareRepoPath, "objects"))
	}
	normObjectsPrefix := normObjects + string(os.PathSeparator)

	type normCand struct {
		orig string
		norm string
		pfx  string
	}
	normCands := make([]normCand, len(candidates))
	for i, c := range candidates {
		n := evalCleanPath(c)
		if n == "" {
			n = filepath.Clean(c)
		}
		normCands[i] = normCand{orig: c, norm: n, pfx: n + string(os.PathSeparator)}
	}

	held := make(map[string]bool)
	for _, de := range procEntries {
		if !de.IsDir() {
			continue
		}
		if pid, perr := strconv.Atoi(de.Name()); perr != nil || pid <= 0 {
			continue
		}
		fdDir := filepath.Join("/proc", de.Name(), "fd")
		fds, ferr := os.ReadDir(fdDir)
		if ferr != nil {
			continue
		}
		for _, fd := range fds {
			link, rerr := os.Readlink(filepath.Join(fdDir, fd.Name()))
			if rerr != nil {
				continue
			}
			linkClean := filepath.Clean(strings.TrimSuffix(link, " (deleted)"))
			if linkClean != normObjects && !strings.HasPrefix(linkClean, normObjectsPrefix) {
				continue
			}
			for _, nc := range normCands {
				if held[nc.orig] {
					continue
				}
				if linkClean == nc.norm || strings.HasPrefix(linkClean, nc.pfx) {
					held[nc.orig] = true
				}
			}
			if len(held) == len(normCands) {
				return held, true
			}
		}
	}
	return held, true
}

func detectLiveMirrorTmpHoldersLsof(ctx context.Context, candidates []string) map[string]bool {
	held := make(map[string]bool)
	lsofPath, err := exec.LookPath("lsof")
	if err != nil {
		// Fail closed if we cannot verify open holders on non-Linux Unix.
		for _, c := range candidates {
			held[c] = true
		}
		return held
	}
	for _, c := range candidates {
		info, serr := os.Lstat(c)
		if serr != nil {
			continue
		}
		target := evalCleanPath(c)
		if target == "" {
			target = filepath.Clean(c)
		}
		cctx, cancel := context.WithTimeout(ctx, 2*time.Second)
		var args []string
		if info.IsDir() {
			args = []string{"-t", "+D", target}
		} else {
			args = []string{"-t", "--", target}
		}
		cmd := exec.CommandContext(cctx, lsofPath, args...)
		procutil.HideWindowNoConsole(cmd)
		out, runErr := cmd.Output()
		cancel()
		if runErr != nil {
			var exitErr *exec.ExitError
			if errorsAsExitError(runErr, &exitErr) && exitErr.ExitCode() == 1 && len(strings.TrimSpace(string(out))) == 0 {
				continue
			}
			// Fail closed on timeout or unexpected lsof error.
			held[c] = true
			continue
		}
		if len(strings.TrimSpace(string(out))) > 0 {
			held[c] = true
		}
	}
	return held
}
