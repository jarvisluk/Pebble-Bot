package memory

import (
	"context"
	"database/sql"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"time"
)

type trackedDir struct {
	absPath   string
	mtimeNano int64
}
type trackedFile struct {
	absPath         string
	mtimeNano, size int64
	isSymlink       bool
}
type diskSyncSnapshot struct {
	rootPath   string
	rootExists bool
	dirs       []trackedDir
	files      []trackedFile
	watcher    *diskWatcher
}

func (d *diskSyncSnapshot) close() {
	if d != nil && d.watcher != nil {
		d.watcher.close()
	}
}
func (d *diskSyncSnapshot) isClean() bool {
	if d == nil {
		return false
	}
	if !d.rootExists {
		_, err := os.Lstat(d.rootPath)
		return os.IsNotExist(err)
	}
	if d.watcher != nil {
		return d.watcher.isClean()
	}
	for _, dir := range d.dirs {
		if info, err := os.Lstat(dir.absPath); err != nil || !info.IsDir() || info.ModTime().UnixNano() != dir.mtimeNano {
			return false
		}
	}
	for _, f := range d.files {
		linfo, err := os.Lstat(f.absPath)
		if err != nil {
			return false
		}
		if f.isSymlink {
			if linfo.Mode()&os.ModeSymlink == 0 {
				return false
			}
			if info, err := os.Stat(f.absPath); err != nil || info.IsDir() || info.ModTime().UnixNano() != f.mtimeNano || info.Size() != f.size {
				return false
			}
			continue
		}
		if linfo.IsDir() || linfo.Mode()&os.ModeSymlink != 0 || linfo.ModTime().UnixNano() != f.mtimeNano || linfo.Size() != f.size {
			return false
		}
	}
	return true
}
func racyMtimeWindow() time.Duration {
	if runtime.GOOS == "darwin" {
		return 0
	}
	return 10 * time.Millisecond
}

type diskFileMeta struct {
	absPath, relPath, scope, botID, projectID, docType string
	mtime, size                                        int64
	mode                                               os.FileMode
}
const memoryDocMetaVersion = 1

type existingDocState struct {
	docID, scope, botID, projectID string
	mtime, size                    int64
	sha                            string
	metaV                          int
}
type docOwner struct {
	scope, botID, projectID string
}
type parsedDoc struct {
	docID, relPath, scope, botID, projectID, docType, kind, title, body, why               string
	tags                                                                                   []string
	status                                                                                 string
	pin, explicit                                                                          bool
	confidence                                                                             float64
	evidenceCount                                                                          int
	lastConfirmedAt                                                                        string
	validFrom, validUntil, supersededBy, sourceSession, sourceAuthor, createdAt, updatedAt string
	mtime, size                                                                            int64
	sha256                                                                                 string
	metaV                                                                                  int
	chunks                                                                                 []docChunk
}
type docChunk struct {
	chunkID            string
	chunkIndex         int
	heading            string
	startLine, endLine int
	text, sha256       string
}
type savedEmbedding struct {
	model               string
	dim                 int
	vec                 []byte
	updatedAt, chunkSHA string
}

func (s *Store) ensureSynced(ctx context.Context) error {
	if s == nil || s.db == nil {
		return nil
	}
	if snap := s.diskCache.Load(); snap != nil && snap.isClean() {
		return nil
	}
	s.mu.Lock()
	if snap := s.diskCache.Load(); snap != nil && snap.isClean() {
		s.mu.Unlock()
		return nil
	}
	stats, err := s.syncFromDiskLocked(ctx)
	s.mu.Unlock()
	if err == nil && stats.Indexed > 0 {
		s.triggerEmbedBackfill()
	}
	return err
}
func (s *Store) SyncFromDisk(ctx context.Context) (SyncStats, error) {
	if s == nil || s.db == nil {
		return SyncStats{}, nil
	}
	if err := ctx.Err(); err != nil {
		return SyncStats{}, err
	}
	s.syncFlightMu.Lock()
	if s.syncFlight != nil {
		// Another SyncFromDisk is already running. Attach to a single shared
		// trailing-edge flight so any file written before this call is
		// guaranteed to be scanned, while N concurrent callers collapse into
		// at most 2 scans instead of N serial full disk+SQLite scans.
		next := s.nextSyncFlight
		if next == nil {
			next = &diskSyncFlight{done: make(chan struct{})}
			s.nextSyncFlight = next
		}
		s.syncFlightMu.Unlock()
		select {
		case <-next.done:
			return next.stats, next.err
		case <-ctx.Done():
			return SyncStats{}, ctx.Err()
		}
	}
	cur := &diskSyncFlight{done: make(chan struct{})}
	s.syncFlight = cur
	s.syncFlightMu.Unlock()

	return s.runSyncFlight(ctx, cur)
}

func (s *Store) runSyncFlight(ctx context.Context, cur *diskSyncFlight) (SyncStats, error) {
	s.mu.Lock()
	stats, err := s.syncFromDiskLocked(ctx)
	s.mu.Unlock()
	if err == nil && stats.Indexed > 0 {
		s.triggerEmbedBackfill()
	}
	cur.stats, cur.err = stats, err

	s.syncFlightMu.Lock()
	next := s.nextSyncFlight
	if next != nil {
		s.syncFlight = next
		s.nextSyncFlight = nil
	} else {
		s.syncFlight = nil
	}
	s.syncFlightMu.Unlock()

	close(cur.done)

	if next != nil {
		s.bgMu.Lock()
		if s.closed {
			s.bgMu.Unlock()
			next.err = context.Canceled
			s.syncFlightMu.Lock()
			if s.syncFlight == next {
				s.syncFlight = nil
			}
			s.syncFlightMu.Unlock()
			close(next.done)
			return stats, err
		}
		bgCtx := s.bgCtx
		if bgCtx == nil {
			bgCtx = context.Background()
		}
		s.bgWG.Add(1)
		s.bgMu.Unlock()
		go func() {
			defer s.bgWG.Done()
			_, _ = s.runSyncFlight(bgCtx, next)
		}()
	}
	return stats, err
}

func (s *Store) loadPreservedEmbeddingsBatch(ctx context.Context, docs []parsedDoc) map[embCacheKey]savedEmbedding {
	if len(docs) == 0 {
		return nil
	}
	preserved := make(map[embCacheKey]savedEmbedding)
	const maxBatch = 250
	for start := 0; start < len(docs); start += maxBatch {
		end := min(start+maxBatch, len(docs))
		batch := docs[start:end]
		var q strings.Builder
		q.Grow(160 + len(batch)*2)
		q.WriteString(`SELECT e.chunk_id, c.sha256, e.model, e.dim, e.vec, e.updated_at FROM memory_embeddings e JOIN memory_chunks c ON c.chunk_id = e.chunk_id WHERE c.doc_id IN (`)
		args := make([]any, len(batch))
		for i, doc := range batch {
			if i > 0 {
				q.WriteByte(',')
			}
			q.WriteByte('?')
			args[i] = doc.docID
		}
		q.WriteByte(')')
		rows, err := s.db.QueryContext(ctx, q.String(), args...)
		if err != nil {
			continue
		}
		for rows.Next() {
			var key embCacheKey
			var se savedEmbedding
			if rows.Scan(&key.chunkID, &key.sha256, &se.model, &se.dim, &se.vec, &se.updatedAt) == nil {
				se.chunkSHA = key.sha256
				preserved[key] = se
			}
		}
		_ = rows.Close()
	}
	return preserved
}

func (s *Store) syncFromDiskLocked(ctx context.Context) (SyncStats, error) {
	var stats SyncStats
	files, snap, err := s.discoverMemoryFilesWithDirs()
	if err != nil {
		return stats, err
	}
	stats.Scanned = len(files)
	existing, err := s.loadExistingDocStates(ctx)
	if err != nil {
		return stats, err
	}
	presentPaths := make(map[string]bool, len(files))
	for _, f := range files {
		presentPaths[f.relPath] = true
	}
	claimedOwners := make(map[string]docOwner, len(existing))
	for relPath, prev := range existing {
		if presentPaths[relPath] {
			claimedOwners[prev.docID] = docOwner{scope: prev.scope, botID: prev.botID, projectID: prev.projectID}
		}
	}
	type mtimeTouch struct {
		docID string
		mtime int64
		size  int64
	}
	var (
		toTouch  []mtimeTouch
		toUpsert []parsedDoc
		toDelete []string
	)
	seen, seenDocIDs := make(map[string]bool, len(files)), make(map[string]bool, len(files))
	for _, f := range files {
		if err := ctx.Err(); err != nil {
			return stats, err
		}
		seen[f.relPath] = true
		prev, hasPrev := existing[f.relPath]
		if hasPrev && prev.metaV >= memoryDocMetaVersion && prev.mtime == f.mtime && prev.size == f.size && prev.scope == f.scope && prev.botID == f.botID && prev.projectID == f.projectID {
			seenDocIDs[prev.docID] = true
			stats.Unchanged++
			continue
		}
		rawBytes, readErr := os.ReadFile(f.absPath)
		if readErr != nil {
			if os.IsNotExist(readErr) {
				snap = nil
				delete(seen, f.relPath)
				continue
			}
			return stats, readErr
		}
		sum := sha256Hex(rawBytes)
		if hasPrev && prev.metaV >= memoryDocMetaVersion && prev.sha == sum && prev.scope == f.scope && prev.botID == f.botID && prev.projectID == f.projectID {
			toTouch = append(toTouch, mtimeTouch{docID: prev.docID, mtime: f.mtime, size: f.size})
			seenDocIDs[prev.docID] = true
			stats.Unchanged++
			continue
		}
		doc := parseDiskDoc(f, string(rawBytes), sum)
		owner := docOwner{scope: doc.scope, botID: doc.botID, projectID: doc.projectID}
		if existingOwner, ok := claimedOwners[doc.docID]; ok && existingOwner != owner {
			delete(seen, f.relPath)
			continue
		}
		if seenDocIDs[doc.docID] {
			continue
		}
		claimedOwners[doc.docID], seenDocIDs[doc.docID] = owner, true
		toUpsert = append(toUpsert, doc)
	}
	for relPath, prev := range existing {
		if seen[relPath] || seenDocIDs[prev.docID] {
			continue
		}
		toDelete = append(toDelete, prev.docID)
	}
	if len(toTouch) > 0 || len(toUpsert) > 0 || len(toDelete) > 0 {
		existingDocIDs := make(map[string]struct{}, len(existing))
		for _, prev := range existing {
			existingDocIDs[prev.docID] = struct{}{}
		}
		preserved := s.loadPreservedEmbeddingsBatch(ctx, toUpsert)
		tx, txErr := s.db.BeginTx(ctx, nil)
		if txErr != nil {
			return stats, txErr
		}
		defer func() { _ = tx.Rollback() }()
		w := newMemoryDocWriter(tx)
		defer w.close()
		for _, tc := range toTouch {
			if err := w.touch(ctx, tc.docID, tc.mtime, tc.size); err != nil {
				return stats, err
			}
		}
		for _, doc := range toUpsert {
			_, pathExists := existing[doc.relPath]
			_, idExists := existingDocIDs[doc.docID]
			replaceDoc := pathExists || idExists
			if err := w.upsert(ctx, doc, preserved, replaceDoc); err != nil {
				if errors.Is(err, ErrDocIDCollision) {
					continue
				}
				return stats, err
			}
			existingDocIDs[doc.docID] = struct{}{}
			stats.Indexed++
			stats.Chunks += len(doc.chunks)
		}
		for _, docID := range toDelete {
			if err := deleteDocTx(ctx, tx, docID); err != nil {
				return stats, err
			}
			stats.Deleted++
		}
		if err := tx.Commit(); err != nil {
			return stats, err
		}
		if stats.Indexed > 0 || stats.Deleted > 0 {
			s.invalidateVecCache()
		}
	}
	s.swapDiskCache(snap)
	return stats, nil
}
func (s *Store) Reindex(ctx context.Context) (SyncStats, error) {
	if s == nil || s.db == nil {
		return SyncStats{}, nil
	}
	s.mu.Lock()
	stats, err := s.reindexAtomicLocked(ctx)
	s.mu.Unlock()
	if err != nil {
		return SyncStats{}, err
	}
	if cfg, embedClient := s.runtimeConfig(); embedClient != nil && cfg.Semantic.Enabled {
		_, _ = s.SyncEmbeddings(ctx)
	}
	return stats, nil
}
func (s *Store) reindexAtomicLocked(ctx context.Context) (SyncStats, error) {
	var stats SyncStats
	if err := ctx.Err(); err != nil {
		return stats, err
	}
	files, snap, err := s.discoverMemoryFilesWithDirs()
	if err != nil {
		return stats, err
	}
	stats.Scanned = len(files)
	existing, existingErr := s.loadExistingDocStates(ctx)
	if existingErr != nil {
		existing = nil
	}
	presentPaths := make(map[string]bool, len(files))
	for _, f := range files {
		presentPaths[f.relPath] = true
	}
	prevOwnerByDocID := make(map[string]docOwner, len(existing))
	for relPath, prev := range existing {
		if presentPaths[relPath] {
			prevOwnerByDocID[prev.docID] = docOwner{scope: prev.scope, botID: prev.botID, projectID: prev.projectID}
		}
	}
	type reindexCandidate struct {
		docID, relPath, scope, botID, projectID string
		mtime                                   int64
		reused                                  bool
		parsed                                  parsedDoc
	}
	candidates := make([]reindexCandidate, 0, len(files))
	for _, f := range files {
		if err := ctx.Err(); err != nil {
			return SyncStats{}, err
		}
		if prev, hasPrev := existing[f.relPath]; hasPrev &&
			prev.metaV >= memoryDocMetaVersion &&
			prev.sha != "" &&
			prev.mtime == f.mtime &&
			prev.size == f.size &&
			prev.scope == f.scope &&
			prev.botID == f.botID &&
			prev.projectID == f.projectID &&
			f.mode.Perm()&0o444 != 0 {
			candidates = append(candidates, reindexCandidate{
				docID:     prev.docID,
				relPath:   f.relPath,
				scope:     f.scope,
				botID:     f.botID,
				projectID: f.projectID,
				mtime:     f.mtime,
				reused:    true,
			})
			continue
		}
		rawBytes, readErr := os.ReadFile(f.absPath)
		if readErr != nil {
			if os.IsNotExist(readErr) {
				continue
			}
			return SyncStats{}, readErr
		}
		doc := parseDiskDoc(f, string(rawBytes), sha256Hex(rawBytes))
		candidates = append(candidates, reindexCandidate{
			docID:     doc.docID,
			relPath:   doc.relPath,
			scope:     doc.scope,
			botID:     doc.botID,
			projectID: doc.projectID,
			mtime:     doc.mtime,
			parsed:    doc,
		})
	}
	sort.SliceStable(candidates, func(i, j int) bool {
		a, b := candidates[i], candidates[j]
		if (a.scope == ScopeGlobal) != (b.scope == ScopeGlobal) {
			return a.scope == ScopeGlobal
		}
		aPrev, aHas := prevOwnerByDocID[a.docID]
		bPrev, bHas := prevOwnerByDocID[b.docID]
		aOwned := aHas && aPrev == (docOwner{scope: a.scope, botID: a.botID, projectID: a.projectID})
		if bOwned := bHas && bPrev == (docOwner{scope: b.scope, botID: b.botID, projectID: b.projectID}); aOwned != bOwned {
			return aOwned
		}
		if a.mtime != b.mtime {
			return a.mtime < b.mtime
		}
		return a.relPath < b.relPath
	})
	seenDocIDs := make(map[string]struct{}, len(candidates))
	reusedIDs := make(map[string]struct{}, len(candidates))
	var toUpsert []parsedDoc
	for _, cand := range candidates {
		if _, dup := seenDocIDs[cand.docID]; dup {
			continue
		}
		seenDocIDs[cand.docID] = struct{}{}
		stats.Indexed++
		if cand.reused {
			reusedIDs[cand.docID] = struct{}{}
			stats.Unchanged++
			continue
		}
		toUpsert = append(toUpsert, cand.parsed)
		stats.Chunks += len(cand.parsed.chunks)
	}
	var toDelete []string
	for _, prev := range existing {
		if _, keep := reusedIDs[prev.docID]; !keep {
			toDelete = append(toDelete, prev.docID)
		}
	}
	if len(toUpsert) == 0 && len(toDelete) == 0 {
		if len(reusedIDs) > 0 {
			var chunkCount int
			if err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM memory_chunks`).Scan(&chunkCount); err == nil {
				stats.Chunks = chunkCount
			}
		}
		s.invalidateVecCache()
		s.swapDiskCache(snap)
		return stats, nil
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return SyncStats{}, err
	}
	defer func() { _ = tx.Rollback() }()
	var preserved map[embCacheKey]savedEmbedding
	if len(toUpsert) > 0 {
		preserved = make(map[embCacheKey]savedEmbedding)
		rows, qErr := tx.QueryContext(
			ctx,
			`
			SELECT e.chunk_id, c.sha256, e.model, e.dim, e.vec, e.updated_at
			FROM memory_embeddings e
			JOIN memory_chunks c ON c.chunk_id = e.chunk_id
		`,
		)
		if qErr != nil {
			return SyncStats{}, qErr
		}
		for rows.Next() {
			var key embCacheKey
			var se savedEmbedding
			if scanErr := rows.Scan(&key.chunkID, &key.sha256, &se.model, &se.dim, &se.vec, &se.updatedAt); scanErr != nil {
				_ = rows.Close()
				return SyncStats{}, scanErr
			}
			se.chunkSHA = key.sha256
			preserved[key] = se
		}
		_ = rows.Close()
		if err := rows.Err(); err != nil {
			return SyncStats{}, err
		}
	}
	if len(reusedIDs) == 0 {
		for _, stmt := range []string{`DELETE FROM memory_fts_uni`, `DELETE FROM memory_fts_tri`, `DELETE FROM memory_embeddings`, `DELETE FROM memory_chunks`, `DELETE FROM memory_docs`} {
			if _, err := tx.ExecContext(ctx, stmt); err != nil {
				return SyncStats{}, err
			}
		}
	} else {
		for _, docID := range toDelete {
			if err := ctx.Err(); err != nil {
				return SyncStats{}, err
			}
			if err := deleteDocTx(ctx, tx, docID); err != nil {
				return SyncStats{}, err
			}
		}
	}
	if len(toUpsert) > 0 {
		w := newMemoryDocWriter(tx)
		defer w.close()
		for _, doc := range toUpsert {
			if err := ctx.Err(); err != nil {
				return SyncStats{}, err
			}
			if err := w.upsert(ctx, doc, preserved, false); err != nil {
				return SyncStats{}, err
			}
		}
	}
	if len(reusedIDs) > 0 {
		var totalChunks int
		if err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM memory_chunks`).Scan(&totalChunks); err == nil {
			stats.Chunks = totalChunks
		}
	}
	if err := ctx.Err(); err != nil {
		return SyncStats{}, err
	}
	if err := tx.Commit(); err != nil {
		return SyncStats{}, err
	}
	s.invalidateVecCache()
	s.swapDiskCache(snap)
	return stats, nil
}
func (s *Store) syncSingleFileLocked(ctx context.Context, absPath string) error {
	if s.db == nil {
		return nil
	}
	s.swapDiskCache(nil)
	info, err := os.Stat(absPath)
	if err != nil {
		if os.IsNotExist(err) {
			rel, ok := s.workspaceRelPath(absPath)
			if !ok {
				return nil
			}
			var docID string
			if s.db.QueryRowContext(ctx, `SELECT doc_id FROM memory_docs WHERE path = ?`, rel).Scan(&docID) == nil {
				return s.deleteDocFromIndexLocked(ctx, docID)
			}
			return nil
		}
		return err
	}
	meta, ok := s.classifyMemoryFile(absPath, info)
	if !ok {
		return nil
	}
	rawBytes, err := os.ReadFile(absPath)
	if err != nil {
		return err
	}
	doc := parseDiskDoc(meta, string(rawBytes), sha256Hex(rawBytes))
	return s.upsertParsedDocLocked(ctx, doc)
}
func isConflictFileName(name string) bool {
	return indexFoldASCII(name, ".conflict-") >= 0
}
func hasMarkdownSuffix(name string) bool {
	const suffix = ".md"
	if len(name) < len(suffix) {
		return false
	}
	b0, b1, b2 := name[len(name)-3], name[len(name)-2], name[len(name)-1]
	if b1 >= 'A' && b1 <= 'Z' {
		b1 += 'a' - 'A'
	}
	if b2 >= 'A' && b2 <= 'Z' {
		b2 += 'a' - 'A'
	}
	return b0 == '.' && b1 == 'm' && b2 == 'd'
}
func isSymlinkWithinDir(jailDir, absPath string) bool {
	resolved, err := filepath.EvalSymlinks(absPath)
	if err != nil {
		return false
	}
	if resolved = filepath.Clean(resolved); strings.EqualFold(filepath.Base(resolved), "AGENTS.md") {
		return false
	}
	return isWithinDir(jailDir, resolved) && resolved != filepath.Clean(jailDir)
}
func (s *Store) discoverMemoryFilesWithDirs() ([]diskFileMeta, *diskSyncSnapshot, error) {
	if strings.TrimSpace(s.workspacesDir) == "" {
		return nil, nil, nil
	}
	beforeWalk, racyWin, racy := time.Now().UnixNano(), int64(racyMtimeWindow()), false
	checkRacy := func(mtimeNano int64) {
		if racyWin > 0 && mtimeNano >= beforeWalk-racyWin && mtimeNano <= beforeWalk+int64(time.Second) {
			racy = true
		}
	}
	rootInfo, rootStatErr := os.Lstat(s.workspacesDir)
	if rootStatErr != nil {
		if os.IsNotExist(rootStatErr) {
			return nil, &diskSyncSnapshot{rootPath: s.workspacesDir, rootExists: false}, nil
		}
		return nil, nil, rootStatErr
	}
	if !rootInfo.IsDir() {
		return nil, nil, nil
	}
	checkRacy(rootInfo.ModTime().UnixNano())
	entries, err := os.ReadDir(s.workspacesDir)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, &diskSyncSnapshot{rootPath: s.workspacesDir, rootExists: false}, nil
		}
		return nil, nil, err
	}
	rootResolved, rErr := filepath.EvalSymlinks(s.workspacesDir)
	if rErr != nil {
		rootResolved = s.workspacesDir
	}
	rootResolved = filepath.Clean(rootResolved)
	dirs := make([]trackedDir, 0, len(entries)*4+1)
	dirs = append(dirs, trackedDir{absPath: s.workspacesDir, mtimeNano: rootInfo.ModTime().UnixNano()})
	var out []diskFileMeta
	var trackedFiles []trackedFile
	scanMemDir := func(ownerRelSlash, memDir, expectedMemDir, scope, botID, projectID string, parentIsLink bool) {
		memLInfo, lMemErr := os.Lstat(memDir)
		if lMemErr != nil || !memLInfo.IsDir() {
			return
		}
		memIsLink := parentIsLink || memLInfo.Mode()&os.ModeSymlink != 0
		if memIsLink {
			if memRes, mErr := filepath.EvalSymlinks(memDir); mErr != nil || filepath.Clean(memRes) != expectedMemDir {
				return
			}
		}
		memMtime := memLInfo.ModTime().UnixNano()
		checkRacy(memMtime)
		dirs = append(dirs, trackedDir{absPath: memDir, mtimeNano: memMtime})
		idxPath := filepath.Join(memDir, "MEMORY.md")
		if linfo, lerr := os.Lstat(idxPath); lerr == nil {
			isLink, okIdx := linfo.Mode()&os.ModeSymlink != 0, !linfo.IsDir()
			if isLink {
				okIdx = isSymlinkWithinDir(expectedMemDir, idxPath)
			}
			if okIdx {
				info := linfo
				var sErr error
				if isLink {
					info, sErr = os.Stat(idxPath)
				}
				if sErr == nil && !info.IsDir() {
					mtime, size := info.ModTime().UnixNano(), info.Size()
					checkRacy(mtime)
					out, trackedFiles = append(out, diskFileMeta{absPath: idxPath, relPath: ownerRelSlash + "/memory/MEMORY.md", scope: scope, botID: botID, projectID: projectID, docType: DocTypeIndex, mtime: mtime, size: size, mode: info.Mode()}), append(trackedFiles, trackedFile{absPath: idxPath, mtimeNano: mtime, size: size, isSymlink: isLink})
				}
			}
		}
		for _, spec := range []struct{ sub, docType string }{{"items", DocTypeItem}, {"daily", DocTypeDaily}, {"dreams", DocTypeDream}} {
			subDir := filepath.Join(memDir, spec.sub)
			subLInfo, subLErr := os.Lstat(subDir)
			if subLErr != nil || !subLInfo.IsDir() {
				continue
			}
			subEntries, err := os.ReadDir(subDir)
			if err != nil {
				continue
			}
			if memIsLink || subLInfo.Mode()&os.ModeSymlink != 0 {
				if subRes, sErr := filepath.EvalSymlinks(subDir); sErr != nil || !isWithinDir(expectedMemDir, filepath.Clean(subRes)) {
					continue
				}
			}
			subMtime := subLInfo.ModTime().UnixNano()
			checkRacy(subMtime)
			dirs = append(dirs, trackedDir{absPath: subDir, mtimeNano: subMtime})
			for _, subEnt := range subEntries {
				entName := subEnt.Name()
				if subEnt.IsDir() || strings.HasPrefix(entName, ".") || isConflictFileName(entName) || !hasMarkdownSuffix(entName) {
					continue
				}
				fullPath := filepath.Join(subDir, entName)
				if subEnt.Type()&os.ModeSymlink != 0 {
					if !isSymlinkWithinDir(expectedMemDir, fullPath) {
						continue
					}
					info, err := os.Stat(fullPath)
					if err != nil || info.IsDir() {
						continue
					}
					mtime, size := info.ModTime().UnixNano(), info.Size()
					checkRacy(mtime)
					out, trackedFiles = append(out, diskFileMeta{absPath: fullPath, relPath: ownerRelSlash + "/memory/" + spec.sub + "/" + entName, scope: scope, botID: botID, projectID: projectID, docType: spec.docType, mtime: mtime, size: size, mode: info.Mode()}), append(trackedFiles, trackedFile{absPath: fullPath, mtimeNano: mtime, size: size, isSymlink: true})
					continue
				}
				info, err := subEnt.Info()
				if err != nil {
					continue
				}
				mtime, size := info.ModTime().UnixNano(), info.Size()
				checkRacy(mtime)
				out, trackedFiles = append(out, diskFileMeta{absPath: fullPath, relPath: ownerRelSlash + "/memory/" + spec.sub + "/" + entName, scope: scope, botID: botID, projectID: projectID, docType: spec.docType, mtime: mtime, size: size, mode: info.Mode()}), append(trackedFiles, trackedFile{absPath: fullPath, mtimeNano: mtime, size: size})
			}
		}
	}
	for _, ent := range entries {
		if !ent.IsDir() || strings.HasPrefix(ent.Name(), ".") {
			continue
		}
		name := ent.Name()
		wsPath := filepath.Join(s.workspacesDir, name)
		wsIsLink := ent.Type()&os.ModeSymlink != 0
		if wsInfo, wsErr := ent.Info(); wsErr == nil && wsInfo.IsDir() {
			wsMtime := wsInfo.ModTime().UnixNano()
			checkRacy(wsMtime)
			dirs = append(dirs, trackedDir{absPath: wsPath, mtimeNano: wsMtime})
		}
		scope, botID := ScopeBot, name
		if name == "_shared" {
			scope, botID = ScopeGlobal, ""
		}
		scanMemDir(name, filepath.Join(wsPath, "memory"), filepath.Join(rootResolved, name, "memory"), scope, botID, "", wsIsLink)
		if name == "_shared" {
			projectsRoot, expectedProjectsRoot := filepath.Join(wsPath, "projects"), filepath.Join(rootResolved, "_shared", "projects")
			if pRootInfo, pErr := os.Lstat(projectsRoot); pErr == nil && pRootInfo.IsDir() {
				pRootIsLink := wsIsLink || pRootInfo.Mode()&os.ModeSymlink != 0
				pRootOK := true
				if pRootIsLink {
					pRes, rErr := filepath.EvalSymlinks(projectsRoot)
					pRootOK = rErr == nil && filepath.Clean(pRes) == expectedProjectsRoot
				}
				if pRootOK {
					pRootMtime := pRootInfo.ModTime().UnixNano()
					checkRacy(pRootMtime)
					dirs = append(dirs, trackedDir{absPath: projectsRoot, mtimeNano: pRootMtime})
					if projEntries, rdErr := os.ReadDir(projectsRoot); rdErr == nil {
						for _, pEnt := range projEntries {
							if !pEnt.IsDir() || strings.HasPrefix(pEnt.Name(), ".") || validateProjectID(pEnt.Name()) != nil {
								continue
							}
							pid := pEnt.Name()
							pDir := filepath.Join(projectsRoot, pid)
							pIsLink := pRootIsLink || pEnt.Type()&os.ModeSymlink != 0
							if pInfo, piErr := pEnt.Info(); piErr == nil && pInfo.IsDir() {
								pm := pInfo.ModTime().UnixNano()
								checkRacy(pm)
								dirs = append(dirs, trackedDir{absPath: pDir, mtimeNano: pm})
							}
							scanMemDir("_shared/projects/"+pid, filepath.Join(pDir, "memory"), filepath.Join(expectedProjectsRoot, pid, "memory"), ScopeProject, "", pid, pIsLink)
						}
					}
				}
			}
		}
	}
	sort.Slice(out, func(i, j int) bool {
		if (out[i].scope == ScopeGlobal) != (out[j].scope == ScopeGlobal) {
			return out[i].scope == ScopeGlobal
		}
		return out[i].relPath < out[j].relPath
	})
	var snap *diskSyncSnapshot
	if !racy {
		snap = &diskSyncSnapshot{rootPath: s.workspacesDir, rootExists: true, dirs: dirs, files: trackedFiles, watcher: newDiskWatcher(dirs, trackedFiles)}
	}
	return out, snap, nil
}
func (s *Store) workspaceRelPath(absPath string) (string, bool) {
	root, abs := filepath.Clean(s.workspacesDir), filepath.Clean(absPath)
	if rel, ok := relWithinRoot(root, abs); ok {
		return rel, true
	}
	resolvedRoot, err := filepath.EvalSymlinks(root)
	if err != nil {
		return "", false
	}
	resolvedRoot = filepath.Clean(resolvedRoot)
	if rel, ok := relWithinRoot(resolvedRoot, abs); ok {
		return rel, true
	}
	if resolvedAbs, aErr := filepath.EvalSymlinks(abs); aErr == nil {
		if rel, ok := relWithinRoot(root, filepath.Clean(resolvedAbs)); ok {
			return rel, true
		}
	}
	return "", false
}
func relWithinRoot(root, abs string) (string, bool) {
	rel, err := filepath.Rel(root, abs)
	if err != nil {
		return "", false
	}
	if rel = filepath.ToSlash(rel); rel == ".." || strings.HasPrefix(rel, "../") || filepath.IsAbs(rel) {
		return "", false
	}
	return rel, true
}
func (s *Store) classifyMemoryFile(absPath string, info os.FileInfo) (diskFileMeta, bool) {
	rel, ok := s.workspaceRelPath(absPath)
	if !ok {
		return diskFileMeta{}, false
	}
	parts := strings.Split(rel, "/")
	if base := parts[len(parts)-1]; strings.HasPrefix(base, ".") || isConflictFileName(base) {
		return diskFileMeta{}, false
	}
	var scope, botID, projectID string
	var tail []string
	if len(parts) >= 5 && parts[0] == "_shared" && parts[1] == "projects" && parts[3] == "memory" && validateProjectID(parts[2]) == nil {
		scope, projectID, tail = ScopeProject, parts[2], parts[4:]
	} else if len(parts) >= 3 && parts[1] == "memory" {
		if parts[0] == "_shared" {
			scope = ScopeGlobal
		} else {
			scope, botID = ScopeBot, parts[0]
		}
		tail = parts[2:]
	} else {
		return diskFileMeta{}, false
	}
	docType := ""
	switch {
	case len(tail) == 1 && tail[0] == "MEMORY.md":
		docType = DocTypeIndex
	case len(tail) == 2 && tail[0] == "items" && hasMarkdownSuffix(tail[1]):
		docType = DocTypeItem
	case len(tail) == 2 && tail[0] == "daily" && hasMarkdownSuffix(tail[1]):
		docType = DocTypeDaily
	case len(tail) == 2 && tail[0] == "dreams" && hasMarkdownSuffix(tail[1]):
		docType = DocTypeDream
	default:
		return diskFileMeta{}, false
	}
	return diskFileMeta{absPath: absPath, relPath: rel, scope: scope, botID: botID, projectID: projectID, docType: docType, mtime: info.ModTime().UnixNano(), size: info.Size(), mode: info.Mode()}, true
}
func (s *Store) loadExistingDocStates(ctx context.Context) (map[string]existingDocState, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT doc_id, path, scope, bot_id, project_id, mtime_unix, size, sha256, meta_v FROM memory_docs`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make(map[string]existingDocState)
	for rows.Next() {
		var path string
		var st existingDocState
		if err := rows.Scan(&st.docID, &path, &st.scope, &st.botID, &st.projectID, &st.mtime, &st.size, &st.sha, &st.metaV); err != nil {
			return nil, err
		}
		out[path] = st
	}
	return out, rows.Err()
}
func buildRecordAccessSQL(n int) string {
	var b strings.Builder
	b.Grow(165 + n*10)
	b.WriteString(`INSERT INTO memory_stats(doc_id, access_count, last_accessed_at) VALUES `)
	for i := range n {
		if i > 0 {
			b.WriteByte(',')
		}
		b.WriteString(`(?,?,?)`)
	}
	b.WriteString(` ON CONFLICT(doc_id) DO UPDATE SET access_count = memory_stats.access_count + excluded.access_count, last_accessed_at = excluded.last_accessed_at`)
	return b.String()
}

type accessBatchItem struct {
	docIDs  []string
	now     string
	done    chan struct{}
	handoff chan struct{}
}

func (s *Store) recordAccessStmt(n int) (*sql.Stmt, error) {
	if n <= 0 || n >= len(s.recordAccessStmts) {
		return nil, nil
	}
	s.recordAccessMu.Lock()
	defer s.recordAccessMu.Unlock()
	if st := s.recordAccessStmts[n]; st != nil {
		return st, nil
	}
	st, err := s.db.Prepare(buildRecordAccessSQL(n))
	if err != nil {
		return nil, err
	}
	s.recordAccessStmts[n] = st
	return st, nil
}

func (s *Store) recordAccess(ctx context.Context, docIDs []string) {
	if s == nil || s.db == nil || len(docIDs) == 0 {
		return
	}
	if ctx != nil && ctx.Err() != nil {
		return
	}
	var stackIDs [32]string
	unique := stackIDs[:0]
	if len(docIDs) > len(stackIDs) {
		unique = make([]string, 0, len(docIDs))
	}
	for _, raw := range docIDs {
		id := strings.TrimSpace(raw)
		if id == "" {
			continue
		}
		dup := false
		for _, prev := range unique {
			if prev == id {
				dup = true
				break
			}
		}
		if !dup {
			unique = append(unique, id)
		}
	}
	if len(unique) == 0 {
		return
	}
	now := s.now().UTC().Format(time.RFC3339)
	it := &accessBatchItem{
		docIDs: unique,
		now:    now,
		done:   make(chan struct{}),
	}

	s.accessBatchMu.Lock()
	if !s.accessBatchFlushing {
		s.accessBatchFlushing = true
		s.accessBatchMu.Unlock()
		s.runAccessBatchLeader(ctx, []*accessBatchItem{it})
		return
	}
	// Copy stack-backed slice before publishing to pending queue.
	if len(unique) <= len(stackIDs) {
		cp := make([]string, len(unique))
		copy(cp, unique)
		it.docIDs = cp
	}
	it.handoff = make(chan struct{}, 1)
	s.accessBatchPending = append(s.accessBatchPending, it)
	s.accessBatchMu.Unlock()

	select {
	case <-it.done:
		return
	case <-it.handoff:
		batch := s.takeNextAccessBatch(it)
		if len(batch) > 0 {
			s.runAccessBatchLeader(context.Background(), batch)
		} else {
			s.releaseOrHandoffAccessBatch()
		}
		<-it.done
	}
}

func (s *Store) takeNextAccessBatch(fallback *accessBatchItem) []*accessBatchItem {
	s.accessBatchMu.Lock()
	defer s.accessBatchMu.Unlock()
	if len(s.accessBatchPending) == 0 {
		return nil
	}
	found := false
	for _, p := range s.accessBatchPending {
		if p == fallback {
			found = true
			break
		}
	}
	if !found {
		return nil
	}
	const maxBatch = 64
	n := len(s.accessBatchPending)
	if n > maxBatch {
		n = maxBatch
	}
	batch := make([]*accessBatchItem, n)
	copy(batch, s.accessBatchPending[:n])
	rem := copy(s.accessBatchPending, s.accessBatchPending[n:])
	clear(s.accessBatchPending[rem:])
	s.accessBatchPending = s.accessBatchPending[:rem]
	return batch
}

func (s *Store) releaseOrHandoffAccessBatch() {
	s.accessBatchMu.Lock()
	if len(s.accessBatchPending) > 0 {
		next := s.accessBatchPending[0]
		select {
		case next.handoff <- struct{}{}:
		default:
		}
		s.accessBatchMu.Unlock()
		return
	}
	s.accessBatchFlushing = false
	s.accessBatchMu.Unlock()
}

func (s *Store) runAccessBatchLeader(ctx context.Context, batch []*accessBatchItem) {
	if ctx == nil {
		ctx = context.Background()
	}
	s.commitAccessBatch(ctx, batch)
	for _, it := range batch {
		close(it.done)
	}
	s.releaseOrHandoffAccessBatch()
}

func (s *Store) commitAccessBatch(ctx context.Context, batch []*accessBatchItem) {
	if len(batch) == 0 {
		return
	}
	if len(batch) == 1 {
		unique := batch[0].docIDs
		now := batch[0].now
		bumpCache := func() {
			s.vecCacheMu.RLock()
			snap := s.searchCache
			s.vecCacheMu.RUnlock()
			if snap != nil {
				snap.bumpAccessCounts(unique)
			}
		}
		if n := len(unique); n < len(s.recordAccessStmts) {
			var stackArgs [96]any
			args := stackArgs[:0]
			if n*3 > len(stackArgs) {
				args = make([]any, 0, n*3)
			}
			for _, id := range unique {
				args = append(args, id, 1, now)
			}
			if st, err := s.recordAccessStmt(n); err == nil && st != nil {
				if _, err := st.ExecContext(ctx, args...); err == nil {
					bumpCache()
					return
				}
			}
		}
		s.execAccessDeltaRows(ctx, unique, nil, now, bumpCache)
		return
	}

	// Coalesce multiple overlapping recordAccess calls into a single SQLite write.
	counts := make(map[string]int, len(batch[0].docIDs)*2)
	order := make([]string, 0, len(batch[0].docIDs)*2)
	now := batch[len(batch)-1].now
	for _, it := range batch {
		if it.now > now {
			now = it.now
		}
		for _, id := range it.docIDs {
			if counts[id] == 0 {
				order = append(order, id)
			}
			counts[id]++
		}
	}
	if len(order) == 0 {
		return
	}
	bumpCache := func() {
		s.vecCacheMu.RLock()
		snap := s.searchCache
		s.vecCacheMu.RUnlock()
		if snap != nil {
			snap.bumpAccessCountDeltas(counts)
		}
	}
	if n := len(order); n < len(s.recordAccessStmts) {
		var stackArgs [96]any
		args := stackArgs[:0]
		if n*3 > len(stackArgs) {
			args = make([]any, 0, n*3)
		}
		for _, id := range order {
			args = append(args, id, counts[id], now)
		}
		if st, err := s.recordAccessStmt(n); err == nil && st != nil {
			if _, err := st.ExecContext(ctx, args...); err == nil {
				bumpCache()
				return
			}
		}
	}
	s.execAccessDeltaRows(ctx, order, counts, now, bumpCache)
}

func (s *Store) execAccessDeltaRows(ctx context.Context, ids []string, counts map[string]int, now string, onSuccess func()) {
	execBatch := func(execer interface {
		ExecContext(context.Context, string, ...any) (sql.Result, error)
	}, batch []string) error {
		args := make([]any, 0, len(batch)*3)
		for _, id := range batch {
			delta := 1
			if counts != nil {
				delta = counts[id]
			}
			args = append(args, id, delta, now)
		}
		_, err := execer.ExecContext(ctx, buildRecordAccessSQL(len(batch)), args...)
		return err
	}
	const maxBatch = 200
	if len(ids) <= maxBatch {
		if execBatch(s.db, ids) == nil {
			onSuccess()
		}
		return
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return
	}
	defer func() { _ = tx.Rollback() }()
	for start := 0; start < len(ids); start += maxBatch {
		end := min(start+maxBatch, len(ids))
		if err := execBatch(tx, ids[start:end]); err != nil {
			return
		}
	}
	if tx.Commit() == nil {
		onSuccess()
	}
}
