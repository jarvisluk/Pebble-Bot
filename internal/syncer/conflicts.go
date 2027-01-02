package syncer

import (
	"bot-hub/internal/state"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"log"
	"os"
	"strings"
	"sync"
	"time"
	"unicode/utf8"
)

var conflictResolveMu sync.Mutex

type ConflictDetail struct {
	state.SyncConflict
	LocalPreview    string `json:"localPreview,omitempty"`
	ConflictPreview string `json:"conflictPreview,omitempty"`
	LocalSize       int64  `json:"localSize,omitempty"`
	ConflictSize    int64  `json:"conflictSize,omitempty"`
	LocalMTime      string `json:"localMtime,omitempty"`
	ConflictMTime   string `json:"conflictMtime,omitempty"`
	LocalMissing    bool   `json:"localMissing,omitempty"`
	ConflictMissing bool   `json:"conflictMissing,omitempty"`
}

const maxConflictPreviewBytes = 4096

func ReadConflictDetail(projectRoot string, c state.SyncConflict, includePreview bool) ConflictDetail {
	d := ConflictDetail{SyncConflict: c}
	readOne := func(rel string) (preview string, size int64, mtime string, missing bool) {
		if strings.TrimSpace(rel) == "" {
			return "", 0, "", true
		}
		abs, err := safeJoin(projectRoot, rel)
		if err != nil {
			return "", 0, "", true
		}
		fi, err := os.Lstat(abs)
		if err != nil || fi.Mode()&os.ModeSymlink != 0 || !fi.Mode().IsRegular() {
			return "", 0, "", true
		}
		size = fi.Size()
		if mtime = fi.ModTime().UTC().Format(time.RFC3339); !includePreview {
			return "", size, mtime, false
		}
		f, err := os.Open(abs)
		if err != nil {
			return "", size, mtime, false
		}
		var previewBuf [maxConflictPreviewBytes]byte
		n, err := io.ReadFull(f, previewBuf[:])
		if _ = f.Close(); err != nil && !errors.Is(err, io.EOF) && !errors.Is(err, io.ErrUnexpectedEOF) {
			return "", size, mtime, false
		}
		raw := previewBuf[:n]
		if size > int64(len(raw)) {
			for trim := 1; trim <= 3 && trim <= len(raw); trim++ {
				if tail := raw[len(raw)-trim:]; utf8.RuneStart(tail[0]) {
					zzIf(!utf8.FullRune(tail), func() { raw = raw[:len(raw)-trim] })
					break
				}
			}
		}
		zzIf(utf8.Valid(raw), func() { preview = string(raw) })
		return preview, size, mtime, false
	}
	d.LocalPreview, d.LocalSize, d.LocalMTime, d.LocalMissing = readOne(c.Path)
	d.ConflictPreview, d.ConflictSize, d.ConflictMTime, d.ConflictMissing = readOne(c.ConflictPath)
	return d
}
func ResolveConflict(projectRoot, hostID string, store *state.Store, conflictID, action string) (state.SyncConflict, error) {
	if store == nil {
		return state.SyncConflict{}, errors.New("state store unavailable")
	}
	act := strings.ToLower(strings.TrimSpace(action))
	switch act {
	case "keep_local", "keep_winner":
		act = "keep_local"
	case "keep_conflict", "keep_both":
	default:
		return state.SyncConflict{}, fmt.Errorf("invalid conflict resolution action %q (want keep_local, keep_conflict, or keep_both)", action)
	}

	conflictResolveMu.Lock()
	defer conflictResolveMu.Unlock()

	c, ok, err := store.GetSyncConflict(conflictID)
	if err != nil {
		return state.SyncConflict{}, err
	}
	if !ok {
		return state.SyncConflict{}, fmt.Errorf("sync conflict %q not found", conflictID)
	}
	// Never touch disk (or delete a shared conflict_path that may now belong to a
	// newer superseding conflict) once a conflict row is already resolved.
	if c.Status == "resolved" {
		if c.Resolution == act {
			return c, nil
		}
		return c, fmt.Errorf("%w: conflict %q already resolved as %q", state.ErrSyncConflictAlreadyResolved, conflictID, c.Resolution)
	}

	switch act {
	case "keep_local":
		if strings.TrimSpace(c.ConflictPath) != "" {
			if abs, jerr := safeJoin(projectRoot, c.ConflictPath); jerr == nil {
				_ = os.Remove(abs)
			}
		}
	case "keep_conflict":
		mainAbs, err := safeJoin(projectRoot, c.Path)
		if err != nil {
			return state.SyncConflict{}, err
		}
		conflictAbs, err := safeJoin(projectRoot, c.ConflictPath)
		if err != nil {
			return state.SyncConflict{}, err
		}
		data, err := os.ReadFile(conflictAbs)
		if err != nil {
			if errors.Is(err, os.ErrNotExist) {
				return state.SyncConflict{}, fmt.Errorf("conflict copy missing on disk (%s): %w", c.ConflictPath, err)
			}
			return state.SyncConflict{}, fmt.Errorf("read conflict copy: %w", err)
		}
		now := time.Now().UTC()
		if err := atomicWriteFile(mainAbs, data, 0o644, now); err != nil {
			return state.SyncConflict{}, err
		}
		_ = os.Remove(conflictAbs)
		sum := sha256.Sum256(data)
		sha := encodeSHA256Hex(sum)
		var vc VectorClock
		if rec, exists, _ := store.GetSyncFile(c.Path); exists {
			vc = ParseVectorClock(rec.VCJSON)
		}
		zzIf(vc == nil, func() { vc = make(VectorClock) })
		vc = vc.Increment(hostID)
		_ = store.UpsertSyncFile(state.SyncFileRecord{Path: c.Path, SHA256: sha, Size: int64(len(data)), MTimeUnix: now.Unix(), Deleted: false, VCJSON: vc.MarshalJSONString(), UpdatedBy: hostID, UpdatedAt: now.Format(time.RFC3339)})
	case "keep_both":
	}
	return store.ResolveSyncConflictBy(conflictID, act, hostID)
}

// CleanupResolvedConflictCopies safely removes local .conflict-* files for
// resolutions synced from peers. It preserves files when resolution == "keep_both"
// and never removes a conflict_path still referenced by another unresolved conflict.
func CleanupResolvedConflictCopies(projectRoot string, store *state.Store, resolved []state.SyncConflict) int {
	if strings.TrimSpace(projectRoot) == "" || len(resolved) == 0 {
		return 0
	}
	conflictResolveMu.Lock()
	defer conflictResolveMu.Unlock()
	removed := 0
	for _, c := range resolved {
		if strings.EqualFold(strings.TrimSpace(c.Resolution), "keep_both") {
			continue
		}
		conflictRel := strings.TrimSpace(c.ConflictPath)
		if conflictRel == "" {
			continue
		}
		if store != nil {
			if stillUsed, err := store.HasUnresolvedConflictForCopyPath(conflictRel); err != nil || stillUsed {
				continue
			}
		}
		abs, err := safeJoin(projectRoot, conflictRel)
		if err != nil {
			continue
		}
		fi, statErr := os.Lstat(abs)
		if statErr != nil || fi.Mode()&os.ModeSymlink != 0 || !fi.Mode().IsRegular() {
			continue
		}
		if err := os.Remove(abs); err == nil {
			removed++
		}
	}
	return removed
}

// ReconcileManagedWorkspaceArtifacts self-heals legacy sync state for Pebble
// auto-materialized workspace files (built-in skills, reference docs, and
// harness rule mirrors) that are now excluded from cross-node sync:
//  1. Auto-resolves any unresolved sync_conflicts for managed paths as
//     keep_local (removing the .conflict-* sibling copy and allowing the
//     resolution tombstone to propagate cleanly to peers via SyncDelta).
//  2. Removes any leftover .conflict-* copies on disk from previously resolved
//     or superseded managed-path conflicts.
//  3. Prunes stale sync_files rows for managed paths so tracked DB state stays
//     clean without emitting delete tombstones to legacy peers.
func ReconcileManagedWorkspaceArtifacts(projectRoot, hostID string, store *state.Store) (resolved []state.SyncConflict, prunedSyncFiles int) {
	if store == nil {
		return nil, 0
	}
	root := strings.TrimSpace(projectRoot)
	if unresolved, err := store.ListSyncConflicts(false); err == nil && len(unresolved) > 0 {
		for _, c := range unresolved {
			if !IsPebbleManagedWorkspacePath(c.Path) {
				continue
			}
			if res, rErr := ResolveConflict(root, hostID, store, c.ConflictID, "keep_local"); rErr == nil {
				resolved = append(resolved, res)
			}
		}
	}
	if root != "" {
		if allConflicts, err := store.ListSyncConflicts(true); err == nil && len(allConflicts) > 0 {
			var managedResolved []state.SyncConflict
			for _, c := range allConflicts {
				if c.Status == "resolved" && IsPebbleManagedWorkspacePath(c.Path) && strings.TrimSpace(c.ConflictPath) != "" {
					// Always delete leftover conflict copies for managed paths, even if
					// previously marked superseded/missing_copy.
					c.Resolution = "keep_local"
					managedResolved = append(managedResolved, c)
				}
			}
			if len(managedResolved) > 0 {
				CleanupResolvedConflictCopies(root, store, managedResolved)
			}
		}
	}
	if tracked, err := store.ListSyncFiles(); err == nil && len(tracked) > 0 {
		var stale []string
		for _, rec := range tracked {
			if IsPebbleManagedWorkspacePath(rec.Path) {
				stale = append(stale, rec.Path)
			}
		}
		if len(stale) > 0 {
			if n, dErr := store.DeleteSyncFiles(stale); dErr == nil {
				prunedSyncFiles = n
			}
		}
	}
	if len(resolved) > 0 || prunedSyncFiles > 0 {
		log.Printf("[sync] auto-resolved %d managed workspace conflict(s) and pruned %d stale sync_files record(s)", len(resolved), prunedSyncFiles)
	}
	return resolved, prunedSyncFiles
}
