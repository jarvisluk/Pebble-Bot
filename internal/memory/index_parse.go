package memory

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"path/filepath"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

type embCacheKey struct {
	chunkID, sha256 string
}

const docSelectCols = `doc_id, path, scope, bot_id, project_id, doc_type, kind, title, body, why, tags_json, status, pin, confidence, valid_from, valid_until, superseded_by, source_session, source_author, created_at, updated_at`

func parseDiskDoc(meta diskFileMeta, raw, sum string) parsedDoc {
	mtimeISO := time.Unix(0, meta.mtime).UTC().Format(time.RFC3339)
	doc, bodyOffset := parsedDoc{relPath: meta.relPath, scope: meta.scope, botID: meta.botID, projectID: meta.projectID, docType: meta.docType, status: StatusActive, confidence: DefaultConfidence, createdAt: mtimeISO, updatedAt: mtimeISO, mtime: meta.mtime, size: meta.size, sha256: sum}, 1
	switch meta.docType {
	case DocTypeItem:
		if fm, body, hasFM := ParseMarkdownItem(raw); hasFM {
			bodyOffset = frontmatterBodyStartLine(raw)
			if candID := strings.TrimSpace(fm.ID); candID != "" && !isReservedMemoryDocID(candID) {
				doc.docID = candID
			}
			doc.kind = NormalizeKind(fm.Kind)
			doc.title = DeriveTitle(fm.Title, body)
			doc.body, doc.why = body, strings.TrimSpace(fm.Why)
			doc.tags = NormalizeTags(fm.Tags)
			doc.status = NormalizeStatus(fm.Status)
			doc.pin = fm.Pin
			zzIf(fm.Confidence > 0, func() { doc.confidence = fm.Confidence })
			doc.validFrom, doc.validUntil, doc.supersededBy, doc.sourceSession = strings.TrimSpace(fm.ValidFrom), strings.TrimSpace(fm.ValidUntil), strings.TrimSpace(fm.SupersededBy), strings.TrimSpace(fm.SourceSession)
			doc.sourceAuthor = NormalizeAuthor(fm.SourceAuthor)
			zzIf(fm.CreatedAt != "", func() { doc.createdAt = fm.CreatedAt })
			zzIf(fm.UpdatedAt != "", func() { doc.updatedAt = fm.UpdatedAt })
		} else {
			doc.kind, doc.body = KindFact, strings.TrimSpace(raw)
			doc.title = DeriveTitle(strings.TrimSuffix(filepath.Base(meta.relPath), ".md"), doc.body)
			doc.sourceAuthor = AuthorUser
		}
		zzIf(doc.docID == "", func() { doc.docID = "file_" + sha256Hex([]byte(meta.relPath))[:12] })
	case DocTypeIndex:
		doc.docID = indexDocID(meta.scope, meta.botID, meta.projectID)
		doc.kind, doc.title, doc.body, doc.sourceAuthor = OriginIndex, "MEMORY.md", strings.TrimSpace(raw), AuthorUser
	case DocTypeDaily:
		date := strings.TrimSuffix(filepath.Base(meta.relPath), ".md")
		doc.docID = dailyDocID(meta.scope, meta.botID, meta.projectID, date)
		doc.kind, doc.title, doc.body, doc.sourceAuthor = KindEpisode, "Daily log "+date, strings.TrimSpace(raw), AuthorAgent
	case DocTypeDream:
		date := strings.TrimSuffix(filepath.Base(meta.relPath), ".md")
		doc.docID = dreamDocID(meta.scope, meta.botID, meta.projectID, date)
		doc.kind, doc.title, doc.body, doc.sourceAuthor = KindEpisode, "Dream diary "+date, strings.TrimSpace(raw), AuthorDream
	}
	doc.chunks = chunkMarkdownWithTitle(doc.docID, doc.title, doc.body, bodyOffset)
	return doc
}
func (s *Store) upsertParsedDocLocked(ctx context.Context, doc parsedDoc) error {
	preserved := map[embCacheKey]savedEmbedding{}
	if rows, err := s.db.QueryContext(
		ctx,
		`
		SELECT e.chunk_id, c.sha256, e.model, e.dim, e.vec, e.updated_at
		FROM memory_embeddings e
		JOIN memory_chunks c ON c.chunk_id = e.chunk_id
		WHERE c.doc_id = ?
	`,
		doc.docID,
	); err == nil {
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
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	if err := upsertParsedDocTx(ctx, tx, doc, preserved, true); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	s.invalidateVecCache()
	return nil
}
func isReservedMemoryDocID(id string) bool {
	return strings.HasPrefix(id, "index:") || strings.HasPrefix(id, "daily:") || strings.HasPrefix(id, "dream:")
}

type memoryDocWriter struct {
	tx         *sql.Tx
	checkOwner *sql.Stmt
	checkPath  *sql.Stmt
	touchDoc   *sql.Stmt
	upsertDoc  *sql.Stmt
	delUni     *sql.Stmt
	delTri     *sql.Stmt
	delChunks  *sql.Stmt
	insChunk   *sql.Stmt
	insUni     *sql.Stmt
	insTri     *sql.Stmt
	insEmb     *sql.Stmt
}

func newMemoryDocWriter(tx *sql.Tx) *memoryDocWriter {
	return &memoryDocWriter{tx: tx}
}

func (w *memoryDocWriter) close() {
	for _, st := range []*sql.Stmt{
		w.checkOwner, w.checkPath, w.touchDoc, w.upsertDoc,
		w.delUni, w.delTri, w.delChunks,
		w.insChunk, w.insUni, w.insTri, w.insEmb,
	} {
		if st != nil {
			_ = st.Close()
		}
	}
}

func (w *memoryDocWriter) prep(ctx context.Context, dst **sql.Stmt, query string) (*sql.Stmt, error) {
	if *dst != nil {
		return *dst, nil
	}
	st, err := w.tx.PrepareContext(ctx, query)
	if err != nil {
		return nil, err
	}
	*dst = st
	return st, nil
}

func (w *memoryDocWriter) touch(ctx context.Context, docID string, mtime, size int64) error {
	st, err := w.prep(ctx, &w.touchDoc, `UPDATE memory_docs SET mtime_unix = ?, size = ? WHERE doc_id = ?`)
	if err != nil {
		return err
	}
	_, err = st.ExecContext(ctx, mtime, size, docID)
	return err
}

func (w *memoryDocWriter) upsert(ctx context.Context, doc parsedDoc, preserved map[embCacheKey]savedEmbedding, replaceExisting bool) error {
	if replaceExisting {
		chkOwner, err := w.prep(ctx, &w.checkOwner, `SELECT path, scope, bot_id, project_id FROM memory_docs WHERE doc_id = ? LIMIT 1`)
		if err != nil {
			return err
		}
		var existPath, existScope, existBotID, existProjectID string
		if qErr := chkOwner.QueryRowContext(ctx, doc.docID).Scan(&existPath, &existScope, &existBotID, &existProjectID); qErr == nil {
			if existScope != doc.scope || existBotID != doc.botID || existProjectID != doc.projectID {
				return fmt.Errorf("%w: %q owned by %s/%s/%s (%s), rejected from %s/%s/%s (%s)", ErrDocIDCollision, doc.docID, existScope, existBotID, existProjectID, existPath, doc.scope, doc.botID, doc.projectID, doc.relPath)
			}
		}
		chkPath, err := w.prep(ctx, &w.checkPath, `SELECT doc_id FROM memory_docs WHERE path = ? AND doc_id != ?`)
		if err != nil {
			return err
		}
		var oldDocID string
		if chkPath.QueryRowContext(ctx, doc.relPath, doc.docID).Scan(&oldDocID) == nil && oldDocID != "" {
			if err := deleteDocTx(ctx, w.tx, oldDocID); err != nil {
				return err
			}
		}
	}
	tagsJSON := "[]"
	if len(doc.tags) > 0 {
		if raw, err := json.Marshal(doc.tags); err == nil {
			tagsJSON = string(raw)
		}
	}
	pinInt := zzPick(doc.pin, 1, 0)
	upStmt, err := w.prep(ctx, &w.upsertDoc, `
		INSERT INTO memory_docs(
			doc_id, path, scope, bot_id, project_id, doc_type, kind, title, body, why, tags_json,
			status, pin, confidence, valid_from, valid_until, superseded_by,
			source_session, source_author, created_at, updated_at, mtime_unix, size, sha256
		) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT(doc_id) DO UPDATE SET
			path = excluded.path, scope = excluded.scope, bot_id = excluded.bot_id,
			project_id = excluded.project_id,
			doc_type = excluded.doc_type, kind = excluded.kind, title = excluded.title,
			body = excluded.body, why = excluded.why, tags_json = excluded.tags_json,
			status = excluded.status, pin = excluded.pin, confidence = excluded.confidence,
			valid_from = excluded.valid_from, valid_until = excluded.valid_until,
			superseded_by = excluded.superseded_by, source_session = excluded.source_session,
			source_author = excluded.source_author, created_at = excluded.created_at,
			updated_at = excluded.updated_at, mtime_unix = excluded.mtime_unix,
			size = excluded.size, sha256 = excluded.sha256
	`)
	if err != nil {
		return err
	}
	if _, err := upStmt.ExecContext(
		ctx,
		doc.docID, doc.relPath, doc.scope, doc.botID, doc.projectID, doc.docType, doc.kind, doc.title, doc.body, doc.why, tagsJSON, doc.status, pinInt, doc.confidence, doc.validFrom, doc.validUntil, doc.supersededBy, doc.sourceSession, doc.sourceAuthor, doc.createdAt, doc.updatedAt, doc.mtime, doc.size, doc.sha256,
	); err != nil {
		return err
	}
	if replaceExisting {
		delUni, err := w.prep(ctx, &w.delUni, `DELETE FROM memory_fts_uni WHERE doc_id = ?`)
		if err != nil {
			return err
		}
		if _, err := delUni.ExecContext(ctx, doc.docID); err != nil {
			return err
		}
		delTri, err := w.prep(ctx, &w.delTri, `DELETE FROM memory_fts_tri WHERE doc_id = ?`)
		if err != nil {
			return err
		}
		if _, err := delTri.ExecContext(ctx, doc.docID); err != nil {
			return err
		}
		delChunks, err := w.prep(ctx, &w.delChunks, `DELETE FROM memory_chunks WHERE doc_id = ?`)
		if err != nil {
			return err
		}
		if _, err := delChunks.ExecContext(ctx, doc.docID); err != nil {
			return err
		}
	}
	if len(doc.chunks) == 0 {
		return nil
	}
	insChunk, err := w.prep(ctx, &w.insChunk, `
		INSERT INTO memory_chunks(chunk_id, doc_id, chunk_index, heading, start_line, end_line, text, sha256)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?)
	`)
	if err != nil {
		return err
	}
	insUni, err := w.prep(ctx, &w.insUni, `INSERT INTO memory_fts_uni(chunk_id, doc_id, title, tags, text) VALUES (?, ?, ?, ?, ?)`)
	if err != nil {
		return err
	}
	insTri, err := w.prep(ctx, &w.insTri, `INSERT INTO memory_fts_tri(chunk_id, doc_id, title, tags, text) VALUES (?, ?, ?, ?, ?)`)
	if err != nil {
		return err
	}
	tagsText := strings.Join(doc.tags, " ")
	for _, ch := range doc.chunks {
		if _, err := insChunk.ExecContext(ctx, ch.chunkID, doc.docID, ch.chunkIndex, ch.heading, ch.startLine, ch.endLine, ch.text, ch.sha256); err != nil {
			return err
		}
		ftsText := ch.text
		zzIf(ch.heading != "" && !strings.Contains(ftsText, ch.heading), func() { ftsText = ch.heading + "\n" + ftsText })
		zzIf(doc.why != "" && ch.chunkIndex == 0, func() { ftsText += "\n" + doc.why })
		if _, err := insUni.ExecContext(ctx, ch.chunkID, doc.docID, doc.title, tagsText, ftsText); err != nil {
			return err
		}
		if _, err := insTri.ExecContext(ctx, ch.chunkID, doc.docID, doc.title, tagsText, ftsText); err != nil {
			return err
		}
		if prevEmb, ok := preserved[embCacheKey{chunkID: ch.chunkID, sha256: ch.sha256}]; ok {
			insEmb, err := w.prep(ctx, &w.insEmb, `
				INSERT OR REPLACE INTO memory_embeddings(chunk_id, model, dim, vec, updated_at)
				VALUES (?, ?, ?, ?, ?)
			`)
			if err != nil {
				return err
			}
			if _, err := insEmb.ExecContext(ctx, ch.chunkID, prevEmb.model, prevEmb.dim, prevEmb.vec, prevEmb.updatedAt); err != nil {
				return err
			}
		}
	}
	return nil
}

func upsertParsedDocTx(ctx context.Context, tx *sql.Tx, doc parsedDoc, preserved map[embCacheKey]savedEmbedding, replaceExisting bool) error {
	var existPath, existScope, existBotID, existProjectID string
	if qErr := tx.QueryRowContext(ctx, `SELECT path, scope, bot_id, project_id FROM memory_docs WHERE doc_id = ? LIMIT 1`, doc.docID).Scan(&existPath, &existScope, &existBotID, &existProjectID); qErr == nil {
		if existScope != doc.scope || existBotID != doc.botID || existProjectID != doc.projectID {
			return fmt.Errorf("%w: %q owned by %s/%s/%s (%s), rejected from %s/%s/%s (%s)", ErrDocIDCollision, doc.docID, existScope, existBotID, existProjectID, existPath, doc.scope, doc.botID, doc.projectID, doc.relPath)
		}
	}
	if replaceExisting {
		var oldDocID string
		if tx.QueryRowContext(ctx, `SELECT doc_id FROM memory_docs WHERE path = ? AND doc_id != ?`, doc.relPath, doc.docID).Scan(&oldDocID) == nil && oldDocID != "" {
			if err := deleteDocTx(ctx, tx, oldDocID); err != nil {
				return err
			}
		}
	}
	tagsJSON := "[]"
	if len(doc.tags) > 0 {
		if raw, err := json.Marshal(doc.tags); err == nil {
			tagsJSON = string(raw)
		}
	}
	pinInt := zzPick(doc.pin, 1, 0)
	if _, err := tx.ExecContext(
		ctx,
		`
		INSERT INTO memory_docs(
			doc_id, path, scope, bot_id, project_id, doc_type, kind, title, body, why, tags_json,
			status, pin, confidence, valid_from, valid_until, superseded_by,
			source_session, source_author, created_at, updated_at, mtime_unix, size, sha256
		) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT(doc_id) DO UPDATE SET
			path = excluded.path, scope = excluded.scope, bot_id = excluded.bot_id,
			project_id = excluded.project_id,
			doc_type = excluded.doc_type, kind = excluded.kind, title = excluded.title,
			body = excluded.body, why = excluded.why, tags_json = excluded.tags_json,
			status = excluded.status, pin = excluded.pin, confidence = excluded.confidence,
			valid_from = excluded.valid_from, valid_until = excluded.valid_until,
			superseded_by = excluded.superseded_by, source_session = excluded.source_session,
			source_author = excluded.source_author, created_at = excluded.created_at,
			updated_at = excluded.updated_at, mtime_unix = excluded.mtime_unix,
			size = excluded.size, sha256 = excluded.sha256
	`,
		doc.docID, doc.relPath, doc.scope, doc.botID, doc.projectID, doc.docType, doc.kind, doc.title, doc.body, doc.why, tagsJSON, doc.status, pinInt, doc.confidence, doc.validFrom, doc.validUntil, doc.supersededBy, doc.sourceSession, doc.sourceAuthor, doc.createdAt, doc.updatedAt, doc.mtime, doc.size, doc.sha256,
	); err != nil {
		return err
	}
	if replaceExisting {
		for _, delSQL := range []string{`DELETE FROM memory_fts_uni WHERE doc_id = ?`, `DELETE FROM memory_fts_tri WHERE doc_id = ?`, `DELETE FROM memory_chunks WHERE doc_id = ?`} {
			if _, err := tx.ExecContext(ctx, delSQL, doc.docID); err != nil {
				return err
			}
		}
	}
	tagsText := strings.Join(doc.tags, " ")
	for _, ch := range doc.chunks {
		if _, err := tx.ExecContext(ctx, `
			INSERT INTO memory_chunks(chunk_id, doc_id, chunk_index, heading, start_line, end_line, text, sha256)
			VALUES (?, ?, ?, ?, ?, ?, ?, ?)
		`, ch.chunkID, doc.docID, ch.chunkIndex, ch.heading, ch.startLine, ch.endLine, ch.text, ch.sha256); err != nil {
			return err
		}
		ftsText := ch.text
		zzIf(ch.heading != "" && !strings.Contains(ftsText, ch.heading), func() { ftsText = ch.heading + "\n" + ftsText })
		zzIf(doc.why != "" && ch.chunkIndex == 0, func() { ftsText += "\n" + doc.why })
		if _, err := tx.ExecContext(ctx, `INSERT INTO memory_fts_uni(chunk_id, doc_id, title, tags, text) VALUES (?, ?, ?, ?, ?)`, ch.chunkID, doc.docID, doc.title, tagsText, ftsText); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO memory_fts_tri(chunk_id, doc_id, title, tags, text) VALUES (?, ?, ?, ?, ?)`, ch.chunkID, doc.docID, doc.title, tagsText, ftsText); err != nil {
			return err
		}
		if prevEmb, ok := preserved[embCacheKey{chunkID: ch.chunkID, sha256: ch.sha256}]; ok {
			if _, err := tx.ExecContext(ctx, `
				INSERT OR REPLACE INTO memory_embeddings(chunk_id, model, dim, vec, updated_at)
				VALUES (?, ?, ?, ?, ?)
			`, ch.chunkID, prevEmb.model, prevEmb.dim, prevEmb.vec, prevEmb.updatedAt); err != nil {
				return err
			}
		}
	}
	return nil
}
func (s *Store) deleteDocFromIndexLocked(ctx context.Context, docID string) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	if err := deleteDocTx(ctx, tx, docID); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	s.invalidateVecCache()
	s.swapDiskCache(nil)
	return nil
}
func deleteDocTx(ctx context.Context, tx *sql.Tx, docID string) error {
	for _, stmt := range []string{`DELETE FROM memory_fts_uni WHERE doc_id = ?`, `DELETE FROM memory_fts_tri WHERE doc_id = ?`, `DELETE FROM memory_chunks WHERE doc_id = ?`, `DELETE FROM memory_docs WHERE doc_id = ?`} {
		if _, err := tx.ExecContext(ctx, stmt, docID); err != nil {
			return err
		}
	}
	return nil
}
func frontmatterBodyStartLine(raw string) int {
	pos := 0
	if strings.HasPrefix(raw, "---\n") {
		pos = 4
	} else if strings.HasPrefix(raw, "---\r\n") {
		pos = 5
	} else {
		return 1
	}
	lineNo := 2
	for pos < len(raw) {
		nl := strings.IndexByte(raw[pos:], '\n')
		if nl < 0 {
			return 1
		}
		line := raw[pos : pos+nl]
		if len(line) > 0 && line[len(line)-1] == '\r' {
			line = line[:len(line)-1]
		}
		if lineNo > 2 && line == "---" {
			return lineNo + 1
		}
		pos += nl + 1
		lineNo++
	}
	return 1
}
func splitLongLine(line string, maxRunes int) []string {
	runes := []rune(line)
	if len(runes) <= maxRunes || maxRunes <= 0 {
		return []string{line}
	}
	var out []string
	minSplit := maxRunes - maxRunes/5
	minSplit = max(minSplit, 1)
	for len(runes) > maxRunes {
		cut := maxRunes
		for i := maxRunes; i >= minSplit; i-- {
			if unicode.IsSpace(runes[i-1]) {
				cut = i
				break
			}
		}
		if part := strings.TrimSpace(string(runes[:cut])); part != "" {
			out = append(out, part)
		}
		runes = runes[cut:]
		for len(runes) > 0 && unicode.IsSpace(runes[0]) {
			runes = runes[1:]
		}
	}
	if rest := strings.TrimSpace(string(runes)); rest != "" {
		out = append(out, rest)
	}
	return out
}
func chunkMarkdown(docID, body string, startLineOffset int) []docChunk {
	return chunkMarkdownWithTitle(docID, "", body, startLineOffset)
}
func chunkMarkdownWithTitle(docID, title, body string, startLineOffset int) []docChunk {
	const maxChunkRunes = 800
	if startLineOffset <= 0 {
		startLineOffset = 1
	}
	trimmed := strings.TrimSpace(body)
	if trimmed == "" {
		return []docChunk{{chunkID: docID + "#0", chunkIndex: 0, startLine: startLineOffset, endLine: startLineOffset, text: "", sha256: sha256Hex([]byte(title))}}
	}
	var chunks []docChunk
	buf := make([]string, 0, 16)
	hasher := sha256.New()
	var sumBuf [sha256.Size]byte
	hashChunk := func(heading, text string) string {
		hasher.Reset()
		_, _ = io.WriteString(hasher, title)
		_, _ = io.WriteString(hasher, "\n")
		_, _ = io.WriteString(hasher, heading)
		_, _ = io.WriteString(hasher, "\n")
		_, _ = io.WriteString(hasher, text)
		return hex.EncodeToString(hasher.Sum(sumBuf[:0]))
	}
	curHeading, curStart, curRunes := "", startLineOffset, 0
	flush := func(endLine int) {
		text := strings.TrimSpace(strings.Join(buf, "\n"))
		if text == "" {
			buf, curRunes = buf[:0], 0
			return
		}
		idx := len(chunks)
		chunks = append(chunks, docChunk{
			chunkID:    docID + "#" + strconv.Itoa(idx),
			chunkIndex: idx,
			heading:    curHeading,
			startLine:  curStart,
			endLine:    endLine,
			text:       text,
			sha256:     hashChunk(curHeading, text),
		})
		buf, curRunes = buf[:0], 0
	}
	rem := body
	lineIdx := 0
	for {
		var line string
		nl := strings.IndexByte(rem, '\n')
		if nl >= 0 {
			line = rem[:nl]
			rem = rem[nl+1:]
		} else {
			line = rem
		}
		if len(line) > 0 && line[len(line)-1] == '\r' {
			line = line[:len(line)-1]
		}
		lineNo := startLineOffset + lineIdx
		lineIdx++
		trimmedLine := strings.TrimSpace(line)
		lineRunes := utf8.RuneCountInString(line)
		if isHeading := strings.HasPrefix(trimmedLine, "#") && len(trimmedLine) > 1 && (trimmedLine[1] == ' ' || trimmedLine[1] == '#'); isHeading {
			if len(buf) > 0 {
				flush(lineNo - 1)
			}
			if curHeading = truncateEmbedInput(strings.TrimSpace(strings.TrimLeft(trimmedLine, "# ")), 200); lineRunes > maxChunkRunes {
				for _, part := range splitLongLine(line, maxChunkRunes) {
					curStart, buf = lineNo, append(buf, part)
					flush(lineNo)
				}
				if nl < 0 {
					break
				}
				continue
			}
			curStart, buf = lineNo, append(buf, line)
			curRunes += lineRunes
			if nl < 0 {
				break
			}
			continue
		}
		if lineRunes > maxChunkRunes {
			if len(buf) > 0 {
				flush(lineNo - 1)
			}
			for _, part := range splitLongLine(line, maxChunkRunes) {
				curStart, buf = lineNo, append(buf, part)
				flush(lineNo)
			}
			curStart = lineNo + 1
			if nl < 0 {
				break
			}
			continue
		}
		if len(buf) > 0 && curRunes+lineRunes+1 > maxChunkRunes && trimmedLine == "" {
			flush(lineNo - 1)
			curStart = lineNo + 1
			if nl < 0 {
				break
			}
			continue
		}
		if len(buf) > 0 && curRunes+lineRunes+1 > maxChunkRunes+200 {
			flush(lineNo - 1)
			curStart = lineNo
		}
		if len(buf) == 0 {
			curStart = lineNo
		}
		buf = append(buf, line)
		curRunes += lineRunes + 1
		if nl < 0 {
			break
		}
	}
	if len(buf) > 0 {
		flush(startLineOffset + lineIdx - 1)
	}
	if len(chunks) == 0 {
		chunks = append(chunks, docChunk{
			chunkID:    docID + "#0",
			chunkIndex: 0,
			startLine:  startLineOffset,
			endLine:    startLineOffset + lineIdx - 1,
			text:       trimmed,
			sha256:     hashChunk("", trimmed),
		})
	}
	return chunks
}
func indexDocID(scope, botID, projectID string) string {
	switch scope {
	case ScopeGlobal:
		return "index:global"
	case ScopeProject:
		return "index:project:" + projectID
	default:
		return "index:bot:" + botID
	}
}
func dailyDocID(scope, botID, projectID, date string) string {
	switch scope {
	case ScopeGlobal:
		return "daily:global:" + date
	case ScopeProject:
		return "daily:project:" + projectID + ":" + date
	default:
		return "daily:bot:" + botID + ":" + date
	}
}
func dreamDocID(scope, botID, projectID, date string) string {
	switch scope {
	case ScopeGlobal:
		return "dream:global:" + date
	case ScopeProject:
		return "dream:project:" + projectID + ":" + date
	default:
		return "dream:bot:" + botID + ":" + date
	}
}
func sha256Hex(b []byte) string {
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}
func decodeTagsJSON(raw string) []string {
	if raw == "" || raw == "[]" || raw == "null" {
		return nil
	}
	if len(raw) >= 2 && raw[0] == '[' && raw[len(raw)-1] == ']' && strings.IndexByte(raw, '\\') < 0 {
		if out, ok := decodeSimpleStringArray(raw); ok {
			return out
		}
	}
	var out []string
	if json.Unmarshal([]byte(raw), &out) != nil {
		return nil
	}
	return out
}

func decodeSimpleStringArray(raw string) ([]string, bool) {
	n := len(raw) - 1
	i := 1
	for i < n && (raw[i] == ' ' || raw[i] == '\t' || raw[i] == '\n' || raw[i] == '\r') {
		i++
	}
	if i == n {
		return []string{}, true
	}
	// Pre-count commas to allocate exact/near-exact capacity once.
	est := 1
	for k := i; k < n; k++ {
		if raw[k] == ',' {
			est++
		}
	}
	out := make([]string, 0, est)
	for {
		for i < n && (raw[i] == ' ' || raw[i] == '\t' || raw[i] == '\n' || raw[i] == '\r') {
			i++
		}
		if i >= n || raw[i] != '"' {
			return nil, false
		}
		i++
		start := i
		for i < n && raw[i] != '"' {
			if raw[i] < 0x20 {
				return nil, false
			}
			i++
		}
		if i >= n {
			return nil, false
		}
		out = append(out, raw[start:i])
		i++ // closing quote
		for i < n && (raw[i] == ' ' || raw[i] == '\t' || raw[i] == '\n' || raw[i] == '\r') {
			i++
		}
		if i == n {
			return out, true
		}
		if raw[i] != ',' {
			return nil, false
		}
		i++
	}
}
func docTypeToOrigin(docType string) string {
	switch docType {
	case DocTypeDaily:
		return OriginDaily
	case DocTypeDream:
		return OriginDream
	case DocTypeIndex:
		return OriginIndex
	default:
		return OriginMemory
	}
}
func itemFromDocRow(scanner interface{ Scan(...any) error }) (Item, string, error) {
	var it Item
	var docType, tagsJSON string
	var pinInt int
	if err := scanner.Scan(&it.ID, &it.Path, &it.Scope, &it.BotID, &it.ProjectID, &docType, &it.Kind, &it.Title, &it.Text, &it.Why, &tagsJSON, &it.Status, &pinInt, &it.Confidence, &it.ValidFrom, &it.ValidUntil, &it.SupersededBy, &it.SourceSession, &it.SourceAuthor, &it.CreatedAt, &it.UpdatedAt); err != nil {
		return Item{}, "", err
	}
	it.Pin = pinInt != 0
	it.Tags = decodeTagsJSON(tagsJSON)
	it.Origin = docTypeToOrigin(docType)
	return it, docType, nil
}
func fmtDocCountQuery(db *sql.DB, ctx context.Context, table string) int {
	var n int
	_ = db.QueryRowContext(ctx, fmt.Sprintf(`SELECT COUNT(*) FROM %s`, table)).Scan(&n)
	return n
}
