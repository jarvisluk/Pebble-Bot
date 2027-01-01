package memory

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"math"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"
)

const sessionTurnEmbedMaxRunes, sessionTurnEmbedExcerptMax, sessionTurnEmbedBatchSize, sessionTurnEmbedScanCap, sessionVecCacheMaxEntries, sessionTurnDefaultMinScore, sessionTurnPreRecallMinSim, sessionTurnMaxIndexPerFlush = 2000, 320, 16, 2000, 8192, 0.32, 0.72, 64

type cachedSessionVec struct {
	messageID, sessionID, botID string
	turn                        int
	excerpt, createdAt          string
	vec                         []float32
	norm                        float64
}
type sessionVecCacheSnapshot struct {
	model    string
	entries  []cachedSessionVec
	complete bool
}

func (s *Store) invalidateSessionVecCache() {
	if s == nil {
		return
	}
	s.vecCacheMu.Lock()
	s.sessionVecGen++
	s.sessionVecCache = nil
	s.vecCacheMu.Unlock()
}
type sessionVecCacheFlight struct {
	done  chan struct{}
	model string
	gen   uint64
	snap  *sessionVecCacheSnapshot
	err   error
}

func (s *Store) getOrLoadSessionVecCache(ctx context.Context, model string) (*sessionVecCacheSnapshot, error) {
	if model = strings.TrimSpace(model); s == nil || s.readerDB() == nil || model == "" {
		return nil, nil
	}
	s.vecCacheMu.RLock()
	if s.sessionVecCache != nil && s.sessionVecCache.model == model {
		snap := s.sessionVecCache
		s.vecCacheMu.RUnlock()
		return snap, nil
	}
	gen := s.sessionVecGen
	s.vecCacheMu.RUnlock()

	s.sessionVecFlightMu.Lock()
	s.vecCacheMu.RLock()
	if s.sessionVecCache != nil && s.sessionVecCache.model == model {
		snap := s.sessionVecCache
		s.vecCacheMu.RUnlock()
		s.sessionVecFlightMu.Unlock()
		return snap, nil
	}
	gen = s.sessionVecGen
	s.vecCacheMu.RUnlock()
	if f := s.sessionVecFlight; f != nil && f.gen == gen && f.model == model {
		s.sessionVecFlightMu.Unlock()
		select {
		case <-f.done:
		case <-ctx.Done():
			return nil, ctx.Err()
		}
		if f.err != nil {
			return nil, f.err
		}
		return f.snap, nil
	}
	f := &sessionVecCacheFlight{done: make(chan struct{}), model: model, gen: gen}
	s.sessionVecFlight = f
	s.sessionVecFlightMu.Unlock()

	defer func() {
		s.sessionVecFlightMu.Lock()
		if s.sessionVecFlight == f {
			s.sessionVecFlight = nil
		}
		s.sessionVecFlightMu.Unlock()
		close(f.done)
	}()

	snap, err := s.loadSessionVecCacheFromDB(ctx, model)
	f.snap, f.err = snap, err
	if err != nil {
		return nil, err
	}
	s.vecCacheMu.Lock()
	zzIf(s.sessionVecGen == gen, func() { s.sessionVecCache = snap })
	s.vecCacheMu.Unlock()
	return snap, nil
}
func (s *Store) loadSessionVecCacheFromDB(ctx context.Context, model string) (*sessionVecCacheSnapshot, error) {
	rdb := s.readerDB()
	if rdb == nil {
		return nil, nil
	}
	rows, err := rdb.QueryContext(
		ctx,
		`
		SELECT e.msg_uid, e.session_id, e.bot_id, e.turn, e.excerpt, e.vector, e.created_at
		FROM session_turn_embeddings e
		WHERE e.model = ?
		ORDER BY e.created_at DESC
		LIMIT ?
	`,
		model, sessionVecCacheMaxEntries+1,
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	entries := make([]cachedSessionVec, 0, 64)
	var slab float32Slab
	var rawVec sql.RawBytes
	complete := true
	for rows.Next() {
		if len(entries) >= sessionVecCacheMaxEntries {
			complete = false
			break
		}
		var item cachedSessionVec
		if rows.Scan(&item.messageID, &item.sessionID, &item.botID, &item.turn, &item.excerpt, &rawVec, &item.createdAt) != nil {
			continue
		}
		vec := slab.decode(rawVec)
		if len(vec) == 0 {
			continue
		}
		item.vec = vec
		item.norm = vecNorm(vec)
		entries = append(entries, item)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return &sessionVecCacheSnapshot{model: model, entries: entries, complete: complete}, nil
}
func (s *Store) lookupSessionTurnHashes(ctx context.Context, model string, msgUIDs []string) (map[string]string, error) {
	if len(msgUIDs) == 0 || s == nil || s.readerDB() == nil {
		return nil, nil
	}
	out := make(map[string]string, len(msgUIDs))
	const chunkSize = 400
	for start := 0; start < len(msgUIDs); start += chunkSize {
		end := start + chunkSize
		zzIf(end > len(msgUIDs), func() { end = len(msgUIDs) })
		chunk := msgUIDs[start:end]
		var ph strings.Builder
		ph.Grow(len(chunk) * 2)
		args := make([]any, 0, len(chunk)+1)
		args = append(args, model)
		for i, uid := range chunk {
			if i > 0 {
				ph.WriteByte(',')
			}
			ph.WriteByte('?')
			args = append(args, uid)
		}
		rows, err := s.readerDB().QueryContext(ctx, `
			SELECT msg_uid, content_hash
			FROM session_turn_embeddings
			WHERE model = ? AND msg_uid IN (`+ph.String()+`)
		`, args...)
		if err != nil {
			return nil, err
		}
		for rows.Next() {
			var uid, hash string
			zzIf(rows.Scan(&uid, &hash) == nil, func() { out[uid] = hash })
		}
		rErr := rows.Err()
		if _ = rows.Close(); rErr != nil {
			return nil, rErr
		}
	}
	return out, nil
}

type SessionVectorSearchOpts struct {
	Query, BotID                string
	ExcludedBotIDs              []string
	SessionID, ExcludeSessionID string
	ExcludeMsgIDs               map[string]struct{}
	Before, After               string
	Limit                       int
	MinScore                    float64
}
type SessionVectorHit struct {
	MessageID string  `json:"messageId"`
	SessionID string  `json:"sessionId"`
	BotID     string  `json:"botId"`
	Turn      int     `json:"turn"`
	Excerpt   string  `json:"excerpt"`
	Score     float64 `json:"score"`
	CreatedAt string  `json:"createdAt"`
}

func (s *Store) EmbeddingReady() bool {
	if s == nil {
		return false
	}
	_, client := s.runtimeConfig()
	return client != nil && client.Ready()
}
func (s *Store) IndexSessionTurns(ctx context.Context, botID, sessionID string, maxTurns int) (int, error) {
	if s == nil || s.db == nil {
		return 0, nil
	}
	_, client := s.runtimeConfig()
	if client == nil || !client.Ready() {
		return 0, nil
	}
	model := strings.TrimSpace(client.Model())
	if model == "" {
		return 0, nil
	}
	zzIf(maxTurns <= 0, func() { maxTurns = sessionTurnMaxIndexPerFlush })
	botID, sessionID = strings.TrimSpace(botID), strings.TrimSpace(sessionID)
	where := []string{
		"m.text != ''",
		"m.role IN ('user', 'assistant', 'agent_reply', 'bot_in', 'bot_out')",
		"NOT (m.role = 'agent_reply' AND m.session_id != '' AND m.turn > 0 AND EXISTS (SELECT 1 FROM messages m2 WHERE m2.bot_id = m.bot_id AND m2.session_id = m.session_id AND m2.turn = m.turn AND m2.role = 'assistant' AND TRIM(m2.text) != ''))",
	}
	var args []any
	zzIf(botID != "", func() { where, args = append(where, "m.bot_id = ?"), append(args, botID) })
	zzIf(sessionID != "", func() { where, args = append(where, "m.session_id = ?"), append(args, sessionID) })
	rowLimit := maxTurns * 4
	rowLimit = max(rowLimit, 32)
	args = append(args, rowLimit)
	rows, err := s.readerDB().QueryContext(
		ctx,
		`
		SELECT m.msg_uid, m.session_id, m.bot_id, m.turn, m.role, m.text, m.created_at
		FROM messages m
		WHERE `+strings.Join(where, " AND ")+`
		ORDER BY m.id DESC
		LIMIT ?
	`,
		args...,
	)
	if err != nil {
		return 0, err
	}
	defer rows.Close()
	type rawMsg struct {
		msgUID, sessionID, botID string
		turn                     int
		role, text, createdAt    string
	}
	var msgs []rawMsg
	for rows.Next() {
		var m rawMsg
		if rows.Scan(&m.msgUID, &m.sessionID, &m.botID, &m.turn, &m.role, &m.text, &m.createdAt) != nil {
			continue
		}
		msgs = append(msgs, m)
	}
	if err := rows.Err(); err != nil || len(msgs) == 0 {
		return 0, err
	}
	for i, j := 0, len(msgs)-1; i < j; i, j = i+1, j-1 {
		msgs[i], msgs[j] = msgs[j], msgs[i]
	}
	type turnDoc struct {
		key, msgUID, sessionID, botID string
		turn                          int
		parts                         []string
		excerpt, createdAt            string
	}
	order, byKey := make([]string, 0, len(msgs)), make(map[string]*turnDoc, len(msgs))
	for _, m := range msgs {
		key := m.sessionID + "#" + strconv.Itoa(m.turn)
		zzIf(m.turn <= 0, func() { key = m.sessionID + ":" + m.msgUID })
		doc, ok := byKey[key]
		if !ok {
			doc = &turnDoc{key: key, msgUID: m.msgUID, sessionID: m.sessionID, botID: m.botID, turn: m.turn, createdAt: m.createdAt}
			byKey[key], order = doc, append(order, key)
		}
		roleLabel := "Assistant"
		if m.role == "user" || m.role == "bot_in" {
			if roleLabel = "User"; doc.excerpt == "" {
				doc.msgUID = m.msgUID
				doc.excerpt = trimRunesCompact(m.text, sessionTurnEmbedExcerptMax)
			}
		}
		doc.parts = append(doc.parts, "["+roleLabel+"] "+trimRunesCompact(m.text, 900))
		zzIf(m.createdAt > doc.createdAt, func() { doc.createdAt = m.createdAt })
	}
	type pendingItem struct {
		msgUID, sessionID, botID       string
		turn                           int
		hash, text, excerpt, createdAt string
	}
	candidates, candidateUIDs := make([]pendingItem, 0, len(order)), make([]string, 0, len(order))
	for i := len(order) - 1; i >= 0; i-- {
		doc := byKey[order[i]]
		body := trimRunesCompact(strings.Join(doc.parts, "\n"), sessionTurnEmbedMaxRunes)
		if utf8.RuneCountInString(body) < 12 {
			continue
		}
		sum := sha256.Sum256([]byte(body))
		hashHex, excerpt := hex.EncodeToString(sum[:16]), doc.excerpt
		zzIf(excerpt == "", func() { excerpt = trimRunesCompact(body, sessionTurnEmbedExcerptMax) })
		candidates, candidateUIDs = append(candidates, pendingItem{msgUID: doc.msgUID, sessionID: doc.sessionID, botID: doc.botID, turn: doc.turn, hash: hashHex, text: body, excerpt: excerpt, createdAt: doc.createdAt}), append(candidateUIDs, doc.msgUID)
	}
	if len(candidates) == 0 {
		return 0, nil
	}
	existingHashes, err := s.lookupSessionTurnHashes(ctx, model, candidateUIDs)
	if err != nil {
		return 0, err
	}
	pending := make([]pendingItem, 0, min(len(candidates), maxTurns))
	for _, cand := range candidates {
		if existingHashes[cand.msgUID] == cand.hash {
			continue
		}
		if pending = append(pending, cand); len(pending) >= maxTurns {
			break
		}
	}
	if len(pending) == 0 {
		return 0, nil
	}
	indexed, nowStr := 0, s.clock().UTC().Format(time.RFC3339Nano)
	// Reuse precomputed session turn embeddings from online Mesh peers before
	// computing locally or hitting a paid embedding API.
	if cache := s.meshVectorCacheRef(); cache != nil {
		keys := make([]SessionVectorLookupKey, len(pending))
		for i, item := range pending {
			keys[i] = SessionVectorLookupKey{MsgUID: item.msgUID, ContentHash: item.hash}
		}
		if hits, lErr := cache.LookupSessionVectors(ctx, model, keys); lErr == nil && len(hits) > 0 {
			var hitItems []pendingItem
			var hitVecs [][]float32
			missItems := make([]pendingItem, 0, len(pending))
			for _, item := range pending {
				if vec := hits[item.msgUID]; len(vec) > 0 {
					hitItems = append(hitItems, item)
					hitVecs = append(hitVecs, vec)
				} else {
					missItems = append(missItems, item)
				}
			}
			if len(hitItems) > 0 {
				if tx, txErr := s.db.BeginTx(ctx, nil); txErr == nil {
					if insStmt, pErr := tx.PrepareContext(ctx, `
						INSERT INTO session_turn_embeddings(
							msg_uid, session_id, bot_id, turn, model, content_hash,
							excerpt, dims, vector, created_at, updated_at
						) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
						ON CONFLICT(msg_uid, model) DO UPDATE SET
							session_id   = excluded.session_id,
							bot_id       = excluded.bot_id,
							turn         = excluded.turn,
							content_hash = excluded.content_hash,
							excerpt      = excluded.excerpt,
							dims         = excluded.dims,
							vector       = excluded.vector,
							created_at   = excluded.created_at,
							updated_at   = excluded.updated_at
					`); pErr == nil {
						reusedBatch := 0
						var encBuf []byte
						for i, item := range hitItems {
							encBuf = encodeFloat32sInto(hitVecs[i], encBuf)
							if _, eErr := insStmt.ExecContext(ctx, item.msgUID, item.sessionID, item.botID, item.turn, model, item.hash, item.excerpt, len(hitVecs[i]), encBuf, item.createdAt, nowStr); eErr == nil {
								reusedBatch++
							}
						}
						_ = insStmt.Close()
						if tx.Commit() == nil && reusedBatch > 0 {
							indexed += reusedBatch
							s.sharedVectorsReused.Add(int64(reusedBatch))
							pending = missItems
						}
					} else {
						_ = tx.Rollback()
					}
				}
			}
		}
	}
	if len(pending) == 0 {
		zzIf(indexed > 0, func() { s.invalidateSessionVecCache() })
		return indexed, nil
	}
	for start := 0; start < len(pending); start += sessionTurnEmbedBatchSize {
		end := start + sessionTurnEmbedBatchSize
		zzIf(end > len(pending), func() { end = len(pending) })
		batch := pending[start:end]
		inputs := make([]string, len(batch))
		for i, item := range batch {
			inputs[i] = item.text
		}
		vecs, err := client.Embed(ctx, inputs)
		if err != nil {
			zzIf(indexed > 0, func() { s.invalidateSessionVecCache() })
			return indexed, err
		}
		tx, err := s.db.BeginTx(ctx, nil)
		if err != nil {
			zzIf(indexed > 0, func() { s.invalidateSessionVecCache() })
			return indexed, err
		}
		insStmt, err := tx.PrepareContext(ctx, `
			INSERT INTO session_turn_embeddings(
				msg_uid, session_id, bot_id, turn, model, content_hash,
				excerpt, dims, vector, created_at, updated_at
			) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
			ON CONFLICT(msg_uid, model) DO UPDATE SET
				session_id   = excluded.session_id,
				bot_id       = excluded.bot_id,
				turn         = excluded.turn,
				content_hash = excluded.content_hash,
				excerpt      = excluded.excerpt,
				dims         = excluded.dims,
				vector       = excluded.vector,
				created_at   = excluded.created_at,
				updated_at   = excluded.updated_at
		`)
		if err != nil {
			_ = tx.Rollback()
			zzIf(indexed > 0, func() { s.invalidateSessionVecCache() })
			return indexed, err
		}
		batchWritten := 0
		var encBuf []byte
		for i, item := range batch {
			if i >= len(vecs) || len(vecs[i]) == 0 {
				continue
			}
			encBuf = encodeFloat32sInto(vecs[i], encBuf)
			if _, err := insStmt.ExecContext(
				ctx,
				item.msgUID, item.sessionID, item.botID, item.turn, model, item.hash, item.excerpt, len(vecs[i]), encBuf, item.createdAt, nowStr,
			); err != nil {
				_ = insStmt.Close()
				_ = tx.Rollback()
				zzIf(indexed > 0, func() { s.invalidateSessionVecCache() })
				return indexed, err
			}
			batchWritten++
		}
		_ = insStmt.Close()
		if err := tx.Commit(); err != nil {
			zzIf(indexed > 0, func() { s.invalidateSessionVecCache() })
			return indexed, err
		}
		indexed += batchWritten
	}
	zzIf(indexed > 0, func() { s.invalidateSessionVecCache() })
	return indexed, nil
}
func (s *Store) SearchHistoryVector(ctx context.Context, opts SessionVectorSearchOpts) ([]SessionVectorHit, error) {
	if s == nil || s.readerDB() == nil {
		return nil, nil
	}
	query := strings.TrimSpace(opts.Query)
	if query == "" {
		return nil, nil
	}
	_, client := s.runtimeConfig()
	if client == nil || !client.Ready() {
		return nil, nil
	}
	model := strings.TrimSpace(client.Model())
	if model == "" {
		return nil, nil
	}
	qVec, err := client.EmbedQuery(ctx, query)
	if err != nil || len(qVec) == 0 {
		return nil, err
	}
	qNorm := vecNorm(qVec)
	if qNorm == 0 {
		return nil, nil
	}
	limit := opts.Limit
	zzIf(limit <= 0, func() { limit = 10 })
	minScore := opts.MinScore
	zzIf(minScore <= 0, func() { minScore = sessionTurnDefaultMinScore })
	if snap, snapErr := s.getOrLoadSessionVecCache(ctx, model); snapErr == nil && snap != nil {
		if hits, ok := scanSessionVecCache(snap, qVec, qNorm, opts, limit, minScore); ok {
			return hits, nil
		}
	}
	return s.searchHistoryVectorSQL(ctx, model, qVec, qNorm, opts, limit, minScore)
}
func scanSessionVecCache(snap *sessionVecCacheSnapshot, qVec []float32, qNorm float64, opts SessionVectorSearchOpts, limit int, minScore float64) ([]SessionVectorHit, bool) {
	botID := strings.TrimSpace(opts.BotID)
	zzIf(botID == "*", func() { botID = "" })
	sid, exSid, after, before := strings.TrimSpace(opts.SessionID), strings.TrimSpace(opts.ExcludeSessionID), strings.TrimSpace(opts.After), strings.TrimSpace(opts.Before)
	hasSQLFilters := botID != "" || len(opts.ExcludedBotIDs) > 0 || sid != "" || exSid != "" || after != "" || before != ""
	excludedBots := toStringSet(opts.ExcludedBotIDs, false)
	var hits []SessionVectorHit
	if limit > 0 {
		hits = make([]SessionVectorHit, 0, min(limit, 64))
	}
	matched := 0
	for i := range snap.entries {
		e := &snap.entries[i]
		if botID != "" && e.botID != botID {
			continue
		}
		if len(excludedBots) > 0 {
			if _, skip := excludedBots[e.botID]; skip {
				continue
			}
		}
		if sid != "" && e.sessionID != sid {
			continue
		}
		if exSid != "" && e.sessionID == exSid {
			continue
		}
		if after != "" && e.createdAt < after {
			if snap.complete {
				break
			}
			continue
		}
		if before != "" && e.createdAt >= before {
			continue
		}
		matched++
		if len(opts.ExcludeMsgIDs) > 0 {
			if _, skip := opts.ExcludeMsgIDs[e.messageID]; skip {
				if matched >= sessionTurnEmbedScanCap {
					break
				}
				continue
			}
		}
		if len(e.vec) == len(qVec) && e.norm > 0 {
			if sim := cosineSimilarityWithNorms(qVec, qNorm, e.vec, e.norm); sim >= minScore {
				score := math.Round(sim*10000) / 10000
				if limit > 0 {
					if len(hits) == limit && !sessionHitBetter(score, e.createdAt, hits[limit-1]) {
						if matched >= sessionTurnEmbedScanCap {
							break
						}
						continue
					}
					hits = insertTopKSessionHit(hits, limit, SessionVectorHit{MessageID: e.messageID, SessionID: e.sessionID, BotID: e.botID, Turn: e.turn, Excerpt: e.excerpt, Score: score, CreatedAt: e.createdAt})
				} else {
					hits = append(hits, SessionVectorHit{MessageID: e.messageID, SessionID: e.sessionID, BotID: e.botID, Turn: e.turn, Excerpt: e.excerpt, Score: score, CreatedAt: e.createdAt})
				}
			}
		}
		if matched >= sessionTurnEmbedScanCap {
			break
		}
	}
	if !snap.complete && hasSQLFilters && matched < sessionTurnEmbedScanCap {
		return nil, false
	}
	if limit > 0 {
		return hits, true
	}
	return sortAndCapSessionHits(hits, limit), true
}

func sessionHitBetter(score float64, createdAt string, other SessionVectorHit) bool {
	if score != other.Score {
		return score > other.Score
	}
	return createdAt > other.CreatedAt
}

func insertTopKSessionHit(hits []SessionVectorHit, limit int, cand SessionVectorHit) []SessionVectorHit {
	// hits is kept sorted descending by (Score, CreatedAt) with len(hits) <= limit.
	pos := len(hits)
	for pos > 0 && sessionHitBetter(cand.Score, cand.CreatedAt, hits[pos-1]) {
		pos--
	}
	if len(hits) < limit {
		hits = append(hits, SessionVectorHit{})
	} else if pos >= limit {
		return hits
	}
	if pos < len(hits)-1 {
		copy(hits[pos+1:], hits[pos:len(hits)-1])
	}
	hits[pos] = cand
	return hits
}
func (s *Store) searchHistoryVectorSQL(ctx context.Context, model string, qVec []float32, qNorm float64, opts SessionVectorSearchOpts, limit int, minScore float64) ([]SessionVectorHit, error) {
	where, args := []string{"e.model = ?"}, []any{model}
	if botID := strings.TrimSpace(opts.BotID); botID != "" && botID != "*" {
		where, args = append(where, "e.bot_id = ?"), append(args, botID)
	}
	if len(opts.ExcludedBotIDs) > 0 {
		ph := make([]string, len(opts.ExcludedBotIDs))
		for i, id := range opts.ExcludedBotIDs {
			ph[i], args = "?", append(args, id)
		}
		where = append(where, "e.bot_id NOT IN ("+strings.Join(ph, ",")+")")
	}
	if sid := strings.TrimSpace(opts.SessionID); sid != "" {
		where, args = append(where, "e.session_id = ?"), append(args, sid)
	}
	if exSid := strings.TrimSpace(opts.ExcludeSessionID); exSid != "" {
		where, args = append(where, "e.session_id != ?"), append(args, exSid)
	}
	if after := strings.TrimSpace(opts.After); after != "" {
		where, args = append(where, "e.created_at >= ?"), append(args, after)
	}
	if before := strings.TrimSpace(opts.Before); before != "" {
		where, args = append(where, "e.created_at < ?"), append(args, before)
	}
	args = append(args, sessionTurnEmbedScanCap)
	rows, err := s.readerDB().QueryContext(
		ctx,
		`
		SELECT e.msg_uid, e.session_id, e.bot_id, e.turn, e.excerpt, e.vector, e.created_at
		FROM session_turn_embeddings e
		WHERE `+strings.Join(where, " AND ")+`
		ORDER BY e.created_at DESC
		LIMIT ?
	`,
		args...,
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var hits []SessionVectorHit
	if limit > 0 {
		hits = make([]SessionVectorHit, 0, min(limit, 64))
	}
	var rawVec sql.RawBytes
	for rows.Next() {
		var hit SessionVectorHit
		if rows.Scan(&hit.MessageID, &hit.SessionID, &hit.BotID, &hit.Turn, &hit.Excerpt, &rawVec, &hit.CreatedAt) != nil {
			continue
		}
		if len(opts.ExcludeMsgIDs) > 0 {
			if _, skip := opts.ExcludeMsgIDs[hit.MessageID]; skip {
				continue
			}
		}
		sim, ok := cosineSimilarityBytes(qVec, qNorm, rawVec)
		if !ok || sim < minScore {
			continue
		}
		hit.Score = math.Round(sim*10000) / 10000
		if limit > 0 {
			if len(hits) == limit && !sessionHitBetter(hit.Score, hit.CreatedAt, hits[limit-1]) {
				continue
			}
			hits = insertTopKSessionHit(hits, limit, hit)
		} else {
			hits = append(hits, hit)
		}
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if limit > 0 {
		return hits, nil
	}
	return sortAndCapSessionHits(hits, limit), nil
}
func sortAndCapSessionHits(hits []SessionVectorHit, limit int) []SessionVectorHit {
	sort.Slice(hits, func(i, j int) bool {
		if hits[i].Score != hits[j].Score {
			return hits[i].Score > hits[j].Score
		}
		return hits[i].CreatedAt > hits[j].CreatedAt
	})
	if len(hits) > limit {
		hits = hits[:limit]
	}
	return hits
}
func PreRecallMinScore() float64 { return sessionTurnPreRecallMinSim }
func trimRunesCompact(s string, maxRunes int) string {
	s = strings.TrimSpace(s)
	if maxRunes <= 0 || len(s) <= maxRunes {
		return s
	}
	count := 0
	for i := 0; i < len(s); {
		if count == maxRunes {
			return strings.TrimSpace(s[:i]) + "..."
		}
		if s[i] < utf8.RuneSelf {
			i++
		} else {
			_, sz := utf8.DecodeRuneInString(s[i:])
			i += sz
		}
		count++
	}
	return s
}
