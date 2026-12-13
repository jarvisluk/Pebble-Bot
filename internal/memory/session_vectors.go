package memory

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"math"
	"sort"
	"strings"
	"time"
	"unicode/utf8"
)

const (
	sessionTurnEmbedMaxRunes    = 2000
	sessionTurnEmbedExcerptMax  = 320
	sessionTurnEmbedBatchSize   = 16
	sessionTurnEmbedScanCap     = 2000
	sessionTurnDefaultMinScore  = 0.32
	sessionTurnPreRecallMinSim  = 0.72
	sessionTurnMaxIndexPerFlush = 64
)

type SessionVectorSearchOpts struct {
	Query            string
	BotID            string
	ExcludedBotIDs   []string
	SessionID        string
	ExcludeSessionID string
	ExcludeMsgIDs    map[string]struct{}
	Before           string
	After            string
	Limit            int
	MinScore         float64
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
	if maxTurns <= 0 {
		maxTurns = sessionTurnMaxIndexPerFlush
	}

	botID = strings.TrimSpace(botID)
	sessionID = strings.TrimSpace(sessionID)
	where := []string{"m.text != ''", "m.role IN ('user', 'assistant', 'agent_reply', 'bot_in', 'bot_out')"}
	var args []any
	if botID != "" {
		where = append(where, "m.bot_id = ?")
		args = append(args, botID)
	}
	if sessionID != "" {
		where = append(where, "m.session_id = ?")
		args = append(args, sessionID)
	}
	rowLimit := maxTurns * 4
	if rowLimit < 32 {
		rowLimit = 32
	}
	args = append(args, rowLimit)

	rows, err := s.readerDB().QueryContext(ctx, `
		SELECT m.msg_uid, m.session_id, m.bot_id, m.turn, m.role, m.text, m.created_at
		FROM messages m
		WHERE `+strings.Join(where, " AND ")+`
		ORDER BY m.id DESC
		LIMIT ?
	`, args...)
	if err != nil {
		return 0, err
	}
	defer rows.Close()

	type rawMsg struct {
		msgUID    string
		sessionID string
		botID     string
		turn      int
		role      string
		text      string
		createdAt string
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
		key       string
		msgUID    string
		sessionID string
		botID     string
		turn      int
		parts     []string
		excerpt   string
		createdAt string
	}
	order := make([]string, 0, len(msgs))
	byKey := make(map[string]*turnDoc, len(msgs))
	for _, m := range msgs {
		key := m.sessionID + "#" + itoa(m.turn)
		if m.turn <= 0 {
			key = m.sessionID + ":" + m.msgUID
		}
		doc, ok := byKey[key]
		if !ok {
			doc = &turnDoc{
				key:       key,
				msgUID:    m.msgUID,
				sessionID: m.sessionID,
				botID:     m.botID,
				turn:      m.turn,
				createdAt: m.createdAt,
			}
			byKey[key] = doc
			order = append(order, key)
		}
		roleLabel := "Assistant"
		if m.role == "user" || m.role == "bot_in" {
			roleLabel = "User"
			if doc.excerpt == "" {
				doc.msgUID = m.msgUID
				doc.excerpt = trimRunesCompact(m.text, sessionTurnEmbedExcerptMax)
			}
		}
		doc.parts = append(doc.parts, "["+roleLabel+"] "+trimRunesCompact(m.text, 900))
		if m.createdAt > doc.createdAt {
			doc.createdAt = m.createdAt
		}
	}

	type pendingItem struct {
		msgUID    string
		sessionID string
		botID     string
		turn      int
		hash      string
		text      string
		excerpt   string
		createdAt string
	}
	var pending []pendingItem
	for i := len(order) - 1; i >= 0 && len(pending) < maxTurns; i-- {
		doc := byKey[order[i]]
		body := trimRunesCompact(strings.Join(doc.parts, "\n"), sessionTurnEmbedMaxRunes)
		if utf8.RuneCountInString(body) < 12 {
			continue
		}
		sum := sha256.Sum256([]byte(body))
		hashHex := hex.EncodeToString(sum[:16])

		var existingHash string
		err := s.readerDB().QueryRowContext(ctx, `
			SELECT content_hash FROM session_turn_embeddings
			WHERE msg_uid = ? AND model = ?
			LIMIT 1
		`, doc.msgUID, model).Scan(&existingHash)
		if err == nil && existingHash == hashHex {
			continue
		}

		excerpt := doc.excerpt
		if excerpt == "" {
			excerpt = trimRunesCompact(body, sessionTurnEmbedExcerptMax)
		}
		pending = append(pending, pendingItem{
			msgUID:    doc.msgUID,
			sessionID: doc.sessionID,
			botID:     doc.botID,
			turn:      doc.turn,
			hash:      hashHex,
			text:      body,
			excerpt:   excerpt,
			createdAt: doc.createdAt,
		})
	}
	if len(pending) == 0 {
		return 0, nil
	}

	indexed := 0
	nowStr := s.clock().UTC().Format(time.RFC3339Nano)
	for start := 0; start < len(pending); start += sessionTurnEmbedBatchSize {
		end := start + sessionTurnEmbedBatchSize
		if end > len(pending) {
			end = len(pending)
		}
		batch := pending[start:end]
		inputs := make([]string, len(batch))
		for i, item := range batch {
			inputs[i] = item.text
		}
		vecs, err := client.Embed(ctx, inputs)
		if err != nil {
			return indexed, err
		}
		tx, err := s.db.BeginTx(ctx, nil)
		if err != nil {
			return indexed, err
		}
		for i, item := range batch {
			if i >= len(vecs) || len(vecs[i]) == 0 {
				continue
			}
			rawVec := EncodeFloat32s(vecs[i])
			if _, err := tx.ExecContext(ctx, `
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
			`, item.msgUID, item.sessionID, item.botID, item.turn, model, item.hash,
				item.excerpt, len(vecs[i]), rawVec, item.createdAt, nowStr); err != nil {
				_ = tx.Rollback()
				return indexed, err
			}
			indexed++
		}
		if err := tx.Commit(); err != nil {
			return indexed, err
		}
	}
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
	if limit <= 0 {
		limit = 10
	}
	minScore := opts.MinScore
	if minScore <= 0 {
		minScore = sessionTurnDefaultMinScore
	}

	where := []string{"e.model = ?"}
	args := []any{model}
	if botID := strings.TrimSpace(opts.BotID); botID != "" && botID != "*" {
		where = append(where, "e.bot_id = ?")
		args = append(args, botID)
	}
	if len(opts.ExcludedBotIDs) > 0 {
		ph := make([]string, len(opts.ExcludedBotIDs))
		for i, id := range opts.ExcludedBotIDs {
			ph[i] = "?"
			args = append(args, id)
		}
		where = append(where, "e.bot_id NOT IN ("+strings.Join(ph, ",")+")")
	}
	if sid := strings.TrimSpace(opts.SessionID); sid != "" {
		where = append(where, "e.session_id = ?")
		args = append(args, sid)
	}
	if exSid := strings.TrimSpace(opts.ExcludeSessionID); exSid != "" {
		where = append(where, "e.session_id != ?")
		args = append(args, exSid)
	}
	if after := strings.TrimSpace(opts.After); after != "" {
		where = append(where, "e.created_at >= ?")
		args = append(args, after)
	}
	if before := strings.TrimSpace(opts.Before); before != "" {
		where = append(where, "e.created_at < ?")
		args = append(args, before)
	}
	args = append(args, sessionTurnEmbedScanCap)

	rows, err := s.readerDB().QueryContext(ctx, `
		SELECT e.msg_uid, e.session_id, e.bot_id, e.turn, e.excerpt, e.vector, e.created_at
		FROM session_turn_embeddings e
		WHERE `+strings.Join(where, " AND ")+`
		ORDER BY e.created_at DESC
		LIMIT ?
	`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var hits []SessionVectorHit
	for rows.Next() {
		var (
			hit    SessionVectorHit
			rawVec []byte
		)
		if rows.Scan(&hit.MessageID, &hit.SessionID, &hit.BotID, &hit.Turn, &hit.Excerpt, &rawVec, &hit.CreatedAt) != nil {
			continue
		}
		if len(opts.ExcludeMsgIDs) > 0 {
			if _, skip := opts.ExcludeMsgIDs[hit.MessageID]; skip {
				continue
			}
		}
		vec := DecodeFloat32s(rawVec)
		if len(vec) != len(qVec) {
			continue
		}
		sim := cosineSimilarityWithNorms(qVec, qNorm, vec, vecNorm(vec))
		if sim < minScore {
			continue
		}
		hit.Score = math.Round(sim*10000) / 10000
		hits = append(hits, hit)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	sort.Slice(hits, func(i, j int) bool {
		if hits[i].Score != hits[j].Score {
			return hits[i].Score > hits[j].Score
		}
		return hits[i].CreatedAt > hits[j].CreatedAt
	})
	if len(hits) > limit {
		hits = hits[:limit]
	}
	return hits, nil
}

func PreRecallMinScore() float64 {
	return sessionTurnPreRecallMinSim
}

func trimRunesCompact(s string, maxRunes int) string {
	s = strings.TrimSpace(s)
	if maxRunes <= 0 || utf8.RuneCountInString(s) <= maxRunes {
		return s
	}
	runes := []rune(s)
	return strings.TrimSpace(string(runes[:maxRunes])) + "..."
}

func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	neg := n < 0
	if neg {
		n = -n
	}
	var buf [20]byte
	i := len(buf)
	for n > 0 {
		i--
		buf[i] = byte('0' + n%10)
		n /= 10
	}
	if neg {
		i--
		buf[i] = '-'
	}
	return string(buf[i:])
}
