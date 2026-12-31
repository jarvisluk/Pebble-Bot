package syncstress

import (
	"bot-hub/internal/config"
	"bot-hub/internal/syncer"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
)

// InvariantChecker accumulates hard invariant verification outcomes for a scenario.
type InvariantChecker struct {
	results []InvariantResult
}

// NewInvariantChecker creates an empty invariant collector.
func NewInvariantChecker() *InvariantChecker {
	return &InvariantChecker{}
}

// Check records a named invariant assertion.
func (ic *InvariantChecker) Check(name string, passed bool, format string, args ...any) {
	details := ""
	if format != "" {
		details = fmt.Sprintf(format, args...)
	}
	ic.results = append(ic.results, InvariantResult{
		Name:    name,
		Passed:  passed,
		Details: details,
	})
}

// AllPassed returns true iff every recorded invariant passed.
func (ic *InvariantChecker) AllPassed() bool {
	for _, r := range ic.results {
		if !r.Passed {
			return false
		}
	}
	return true
}

// Results returns a copy of all recorded invariant checks.
func (ic *InvariantChecker) Results() []InvariantResult {
	return append([]InvariantResult(nil), ic.results...)
}

// FirstFailure returns the first failing invariant description, if any.
func (ic *InvariantChecker) FirstFailure() string {
	for _, r := range ic.results {
		if !r.Passed {
			return fmt.Sprintf("invariant %q failed: %s", r.Name, r.Details)
		}
	}
	return ""
}

// CheckStrongHashEquality asserts that every node in hashes has the exact same canonical hash.
func (ic *InvariantChecker) CheckStrongHashEquality(name string, hashes map[string]string) {
	if len(hashes) < 2 {
		ic.Check(name, false, "expected at least 2 nodes, got %d", len(hashes))
		return
	}
	keys := make([]string, 0, len(hashes))
	for k := range hashes {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	refID := keys[0]
	refHash := hashes[refID]
	var mismatches []string
	for _, k := range keys[1:] {
		if hashes[k] != refHash {
			mismatches = append(mismatches, fmt.Sprintf("%s=%s (want %s=%s)", k, shortHash(hashes[k]), refID, shortHash(refHash)))
		}
	}
	if len(mismatches) == 0 {
		ic.Check(name, true, "all %d nodes converged to identical state hash %s", len(keys), shortHash(refHash))
		return
	}
	ic.Check(name, false, "state divergence: %s", strings.Join(mismatches, "; "))
}

// CheckBoundedConvergence asserts convergence occurred within maxRounds and that
// steady-state follow-up rounds produced zero payload transfers (no ping-pong loop).
func (ic *InvariantChecker) CheckBoundedConvergence(rounds, maxRounds, steadyRounds int, steadyTransfers int64) {
	ok := rounds > 0 && rounds <= maxRounds && steadyRounds >= 2 && steadyTransfers == 0
	ic.Check(
		"bounded_convergence_no_oscillation",
		ok,
		"converged in %d/%d rounds; %d steady-state rounds transferred %d items",
		rounds, maxRounds, steadyRounds, steadyTransfers,
	)
}

// CheckGoroutineLeak asserts the settled goroutine delta stayed within maxDelta.
func (ic *InvariantChecker) CheckGoroutineLeak(delta, maxDelta int) {
	ic.Check(
		"no_goroutine_leak",
		delta <= maxDelta,
		"goroutine delta=%d (max allowed=%d)",
		delta, maxDelta,
	)
}

func shortHash(h string) string {
	if len(h) > 12 {
		return h[:12]
	}
	return h
}

// WorkspaceTreeSnapshot captures canonical file state and executable flags for
// all syncable paths under a node's projectRoot.
type WorkspaceTreeSnapshot struct {
	CanonicalHash string
	Files         map[string]WorkspaceFileDigest
}

// WorkspaceFileDigest holds content digest and executable flag for one file.
type WorkspaceFileDigest struct {
	SHA256     string
	Size       int64
	Executable bool
}

// HashWorkspaceSyncTree computes a deterministic canonical SHA-256 across all
// syncable files (workspaces/** and state/media/**) including their content hash
// and POSIX executable bit (on Unix).
func HashWorkspaceSyncTree(projectRoot string) (WorkspaceTreeSnapshot, error) {
	files := make(map[string]WorkspaceFileDigest)
	scanRoots := []string{
		filepath.Join(projectRoot, "workspaces"),
		filepath.Join(projectRoot, filepath.FromSlash(config.DefaultMediaRelDir)),
	}
	for _, root := range scanRoots {
		if _, err := os.Stat(root); os.IsNotExist(err) {
			continue
		}
		err := filepath.WalkDir(root, func(p string, d fs.DirEntry, walkErr error) error {
			if walkErr != nil {
				return walkErr
			}
			if d.Type()&os.ModeSymlink != 0 {
				return nil
			}
			if d.IsDir() {
				return nil
			}
			rel, err := filepath.Rel(projectRoot, p)
			if err != nil {
				return err
			}
			rel = filepath.ToSlash(rel)
			if !syncer.ShouldSyncPath(rel) {
				return nil
			}
			info, err := d.Info()
			if err != nil {
				return err
			}
			data, err := os.ReadFile(p)
			if err != nil {
				return err
			}
			sum := sha256.Sum256(data)
			execBit := false
			if runtime.GOOS != "windows" {
				execBit = info.Mode()&0o111 != 0
			}
			files[rel] = WorkspaceFileDigest{
				SHA256:     hex.EncodeToString(sum[:]),
				Size:       info.Size(),
				Executable: execBit,
			}
			return nil
		})
		if err != nil {
			return WorkspaceTreeSnapshot{}, err
		}
	}
	keys := make([]string, 0, len(files))
	for k := range files {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	h := sha256.New()
	for _, k := range keys {
		f := files[k]
		fmt.Fprintf(h, "%s|%d|%t|%s\n", k, f.Size, f.Executable, f.SHA256)
	}
	return WorkspaceTreeSnapshot{
		CanonicalHash: hex.EncodeToString(h.Sum(nil)),
		Files:         files,
	}, nil
}

// HashDirectoryContents computes a deterministic SHA-256 over all regular files
// inside dir, excluding `.git` metadata.
func HashDirectoryContents(dir string) (string, map[string]WorkspaceFileDigest, error) {
	files := make(map[string]WorkspaceFileDigest)
	err := filepath.WalkDir(dir, func(p string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if d.IsDir() && d.Name() == ".git" {
			return filepath.SkipDir
		}
		if d.Type()&os.ModeSymlink != 0 || d.IsDir() {
			return nil
		}
		rel, err := filepath.Rel(dir, p)
		if err != nil {
			return err
		}
		rel = filepath.ToSlash(rel)
		if rel == ".git" {
			return nil
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		data, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		sum := sha256.Sum256(data)
		execBit := false
		if runtime.GOOS != "windows" {
			execBit = info.Mode()&0o111 != 0
		}
		files[rel] = WorkspaceFileDigest{
			SHA256:     hex.EncodeToString(sum[:]),
			Size:       info.Size(),
			Executable: execBit,
		}
		return nil
	})
	if err != nil {
		return "", nil, err
	}
	keys := make([]string, 0, len(files))
	for k := range files {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	h := sha256.New()
	for _, k := range keys {
		f := files[k]
		fmt.Fprintf(h, "%s|%d|%t|%s\n", k, f.Size, f.Executable, f.SHA256)
	}
	return hex.EncodeToString(h.Sum(nil)), files, nil
}
