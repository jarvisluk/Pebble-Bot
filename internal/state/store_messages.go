package state

import (
	"database/sql"
	"encoding/json"
	"errors"
	"strings"
	"sync/atomic"
	"time"
)

const messageSelectCols = `
  msg_uid, session_id, bot_id, turn, role, sender, recipient,
  text, media_json, stage_json, card_json, next_steps_json, tools_json, duration_ms, generation_duration_ms, cost_usd,
  input_tokens, output_tokens, cache_read_tokens, cache_write_tokens,
  context_tokens, first_step_context_tokens, cache_hit_rate, rotation_json, reply_to_json, forwarded_from_json, model_fallback_json, notice_json, client_msg_id, origin_host,
  steered, bot_read_at, cold_reason, task_id, interrupted_reason, created_at
`

func (s *Store) botMsgCounter(botID string, create bool) *atomic.Uint64 {
	if s == nil {
		return nil
	}
	s.msgVerMu.RLock()
	c := s.msgVers[botID]
	s.msgVerMu.RUnlock()
	if c != nil || !create {
		return c
	}
	s.msgVerMu.Lock()
	if s.msgVers == nil {
		s.msgVers = make(map[string]*atomic.Uint64)
	}
	if c = s.msgVers[botID]; c == nil {
		c = &atomic.Uint64{}
		s.msgVers[botID] = c
	}
	s.msgVerMu.Unlock()
	return c
}
func (s *Store) botMsgRewriteCounter(botID string, create bool) *atomic.Uint64 {
	if s == nil {
		return nil
	}
	s.msgVerMu.RLock()
	c := s.msgRewriteVers[botID]
	s.msgVerMu.RUnlock()
	if c != nil || !create {
		return c
	}
	s.msgVerMu.Lock()
	if s.msgRewriteVers == nil {
		s.msgRewriteVers = make(map[string]*atomic.Uint64)
	}
	if c = s.msgRewriteVers[botID]; c == nil {
		c = &atomic.Uint64{}
		s.msgRewriteVers[botID] = c
	}
	s.msgVerMu.Unlock()
	return c
}
func (s *Store) ensureBotMaxCreatedAt(botID string) {
	if s == nil {
		return
	}
	botID = strings.TrimSpace(botID)
	if botID == "" {
		return
	}
	s.msgVerMu.RLock()
	_, ok := s.msgMaxCreatedAt[botID]
	s.msgVerMu.RUnlock()
	if ok {
		return
	}
	var latest string
	if r := s.reader(); r != nil {
		_ = r.QueryRow(`SELECT created_at FROM messages WHERE bot_id = ? AND role != 'internal' ORDER BY created_at DESC, id DESC LIMIT 1`, botID).Scan(&latest)
	}
	s.msgVerMu.Lock()
	if s.msgMaxCreatedAt == nil {
		s.msgMaxCreatedAt = make(map[string]string)
	}
	if _, exists := s.msgMaxCreatedAt[botID]; !exists {
		s.msgMaxCreatedAt[botID] = latest
	}
	s.msgVerMu.Unlock()
}
func (s *Store) bumpBotMessageAppendVersion(botID string) {
	if s == nil {
		return
	}
	if botID = strings.TrimSpace(botID); botID == "" {
		s.msgGlobalVer.Add(1)
		return
	}
	s.botMsgCounter(botID, true).Add(1)
}
func (s *Store) bumpBotMessageAppendVersionWithTimestamp(botID, role, createdAt string) {
	if s == nil {
		return
	}
	if botID = strings.TrimSpace(botID); botID == "" {
		s.msgGlobalVer.Add(1)
		return
	}
	if role == "internal" {
		s.botMsgCounter(botID, true).Add(1)
		return
	}
	outOfOrder := false
	s.msgVerMu.Lock()
	if s.msgMaxCreatedAt == nil {
		s.msgMaxCreatedAt = make(map[string]string)
	}
	prev, hasPrev := s.msgMaxCreatedAt[botID]
	if hasPrev && prev != "" && createdAt != "" && createdAt < prev {
		outOfOrder = true
	} else if !hasPrev || createdAt > prev {
		s.msgMaxCreatedAt[botID] = createdAt
	}
	s.msgVerMu.Unlock()
	s.botMsgCounter(botID, true).Add(1)
	if outOfOrder {
		s.botMsgRewriteCounter(botID, true).Add(1)
	}
}
func (s *Store) bumpBotMessageVersion(botID string) {
	if s == nil {
		return
	}
	if botID = strings.TrimSpace(botID); botID == "" {
		s.msgVerMu.Lock()
		clear(s.msgMaxCreatedAt)
		s.msgVerMu.Unlock()
		s.msgGlobalVer.Add(1)
		s.msgGlobalRewriteVer.Add(1)
		return
	}
	s.msgVerMu.Lock()
	delete(s.msgMaxCreatedAt, botID)
	s.msgVerMu.Unlock()
	s.botMsgCounter(botID, true).Add(1)
	s.botMsgRewriteCounter(botID, true).Add(1)
}
func (s *Store) BotMessageVersion(botID string) (string, uint64) {
	epoch, ver, _ := s.BotMessageVersions(botID)
	return epoch, ver
}
func (s *Store) BotMessageVersions(botID string) (string, uint64, uint64) {
	if s == nil {
		return "", 0, 0
	}
	trimmed := strings.TrimSpace(botID)
	var perBot, perBotRewrite uint64
	if c := s.botMsgCounter(trimmed, false); c != nil {
		perBot = c.Load()
	}
	if rc := s.botMsgRewriteCounter(trimmed, false); rc != nil {
		perBotRewrite = rc.Load()
	}
	return s.msgVerEpoch, perBot + s.msgGlobalVer.Load(), perBotRewrite + s.msgGlobalRewriteVer.Load()
}
func (s *Store) HasAnyConversation() bool {
	if s == nil || s.reader() == nil {
		return false
	}
	var exists int
	err := s.reader().QueryRow(`
		SELECT EXISTS(SELECT 1 FROM messages WHERE role != 'internal' LIMIT 1)
		    OR EXISTS(SELECT 1 FROM sessions WHERE turn_count > 0 OR status != 'active' LIMIT 1)
	`).Scan(&exists)
	return err == nil && exists != 0
}
func reverseChatMessages(msgs []ChatMessage) {
	for i, j := 0, len(msgs)-1; i < j; i, j = i+1, j-1 {
		msgs[i], msgs[j] = msgs[j], msgs[i]
	}
}

type MessageTurnMeta struct {
	Tools                                                                                               []string
	DurationMs, GenerationDurationMs                                                                    int64
	CostUSD                                                                                             float64
	InputTokens, OutputTokens, CacheReadTokens, CacheWriteTokens, ContextTokens, FirstStepContextTokens int
	CacheHitRate                                                                                        *float64
	Stage                                                                                               *StageRef
	ModelFallback                                                                                       *ModelFallbackInfo
	ColdReason                                                                                          ColdReason
}

type preparedMessageInsert struct {
	msg               ChatMessage
	mediaJSON         string
	stageJSON         string
	cardJSON          string
	nextStepsJSON     string
	toolsJSON         string
	cacheHitRate      float64
	rotationJSON      string
	replyToJSON       string
	forwardedFromJSON string
	modelFallbackJSON string
	noticeJSON        string
	steeredInt        int
	botReadAt         string
	coldReason        string
	summary           string
}

func marshalPooledJSONErr(v any) (string, error) {
	p := stageJSONEncPool.Get().(*pooledStageJSONEncoder)
	p.buf.Reset()
	err := p.enc.Encode(v)
	var out string
	if err == nil {
		raw := p.buf.Bytes()
		if len(raw) > 0 && raw[len(raw)-1] == '\n' {
			raw = raw[:len(raw)-1]
		}
		out = string(raw)
	}
	if p.buf.Cap() <= 64<<10 {
		p.buf.Reset()
		stageJSONEncPool.Put(p)
	}
	return out, err
}

func marshalPooledJSON(v any, fallback string) string {
	s, err := marshalPooledJSONErr(v)
	if err != nil {
		return fallback
	}
	return s
}

func (s *Store) prepareMessageInsert(msg ChatMessage) preparedMessageInsert {
	if msg.ID == "" {
		msg.ID = s.newMessageUID()
	}
	msg.ClientMsgID = strings.TrimSpace(msg.ClientMsgID)
	if strings.TrimSpace(msg.CreatedAt) == "" {
		now := time.Now().UTC()
		if msg.Role != "internal" {
			if trimmedBotID := strings.TrimSpace(msg.BotID); trimmedBotID != "" {
				s.msgVerMu.RLock()
				prevMax := s.msgMaxCreatedAt[trimmedBotID]
				s.msgVerMu.RUnlock()
				if prevMax != "" {
					if prevT, err := time.Parse(FixedWidthUTCFormat, prevMax); err == nil && !now.After(prevT) {
						now = prevT.Add(time.Microsecond)
					}
				}
			}
		}
		msg.CreatedAt = formatFixedUTC(now)
	} else {
		msg.CreatedAt = NormalizeTimestampUTC(msg.CreatedAt)
	}
	var enc *pooledStageJSONEncoder
	encodeField := func(v any, fallback string) string {
		if enc == nil {
			enc = stageJSONEncPool.Get().(*pooledStageJSONEncoder)
		}
		enc.buf.Reset()
		if err := enc.enc.Encode(v); err != nil {
			return fallback
		}
		raw := enc.buf.Bytes()
		if len(raw) > 0 && raw[len(raw)-1] == '\n' {
			raw = raw[:len(raw)-1]
		}
		return string(raw)
	}
	mediaJSON := "[]"
	if len(msg.Media) > 0 {
		mediaJSON = encodeField(msg.Media, "[]")
	}
	stageJSON := ""
	if msg.Stage != nil && strings.TrimSpace(msg.Stage.Kind) != "" {
		stageJSON = encodeField(msg.Stage, "")
	}
	cardJSON := ""
	if msg.Card != nil && strings.TrimSpace(msg.Card.Title) != "" {
		cardJSON = encodeField(msg.Card, "")
	}
	nextStepsJSON := ""
	if msg.NextSteps != nil && len(msg.NextSteps.Options) > 0 {
		nextStepsJSON = encodeField(msg.NextSteps, "")
	}
	toolsJSON := encodeStringSliceJSONFast(msg.Tools)
	cacheHitRate := -1.0
	if msg.CacheHitRate != nil {
		cacheHitRate = *msg.CacheHitRate
	}
	rotationJSON := ""
	if msg.Rotation != nil {
		rotationJSON = encodeField(msg.Rotation, "")
	}
	replyToJSON := ""
	if msg.ReplyTo != nil && strings.TrimSpace(msg.ReplyTo.MessageID) != "" {
		replyToJSON = encodeField(msg.ReplyTo, "")
	}
	forwardedFromJSON := ""
	if msg.ForwardedFrom != nil && (strings.TrimSpace(msg.ForwardedFrom.BotID) != "" || strings.TrimSpace(msg.ForwardedFrom.MessageID) != "") {
		forwardedFromJSON = encodeField(msg.ForwardedFrom, "")
	}
	if enc != nil {
		if enc.buf.Cap() <= 64<<10 {
			enc.buf.Reset()
			stageJSONEncPool.Put(enc)
		}
	}
	modelFallbackJSON := encodeModelFallbackJSON(msg.ModelFallback)
	noticeJSON := encodeLocalizedNoticeJSON(msg.Notice)
	steeredInt, botReadAt := zzPick(msg.Steered, 1, 0), strings.TrimSpace(msg.BotReadAt)
	coldReason := strings.TrimSpace(string(msg.ColdReason))
	msg.ColdReason = ColdReason(coldReason)
	msg.TaskID = strings.TrimSpace(msg.TaskID)
	msg.InterruptedReason = strings.TrimSpace(msg.InterruptedReason)
	if msg.Interrupted && msg.InterruptedReason == "" {
		msg.InterruptedReason = "interrupted"
	}
	msg.Interrupted = msg.InterruptedReason != ""
	var summary string
	if msg.SessionID != "" && (msg.Role == "user" || (msg.Role == "bot_in" && msg.To == "")) {
		summary = CleanAutoTitle(msg.Text, 120)
	}
	return preparedMessageInsert{
		msg:               msg,
		mediaJSON:         mediaJSON,
		stageJSON:         stageJSON,
		cardJSON:          cardJSON,
		nextStepsJSON:     nextStepsJSON,
		toolsJSON:         toolsJSON,
		cacheHitRate:      cacheHitRate,
		rotationJSON:      rotationJSON,
		replyToJSON:       replyToJSON,
		forwardedFromJSON: forwardedFromJSON,
		modelFallbackJSON: modelFallbackJSON,
		noticeJSON:        noticeJSON,
		steeredInt:        steeredInt,
		botReadAt:         botReadAt,
		coldReason:        coldReason,
		summary:           summary,
	}
}

func (s *Store) GetMessageByClientMsgID(botID, clientMsgID string) (ChatMessage, bool, error) {
	return s.queryMessageByClientMsgID(botID, clientMsgID)
}

func (s *Store) HasPriorBotOutForTask(botID, taskID, beforeCreatedAt string) bool {
	if s == nil || s.reader() == nil {
		return false
	}
	botID = strings.TrimSpace(botID)
	taskID = strings.TrimSpace(taskID)
	if botID == "" || taskID == "" {
		return false
	}
	var exists int
	var err error
	if ts := NormalizeTimestampUTC(beforeCreatedAt); ts != "" {
		err = s.reader().QueryRow(`
			SELECT EXISTS(
				SELECT 1 FROM messages
				WHERE bot_id = ? AND role = 'bot_out' AND task_id = ? AND created_at <= ?
				LIMIT 1
			)
		`, botID, taskID, ts).Scan(&exists)
	} else {
		err = s.reader().QueryRow(`
			SELECT EXISTS(
				SELECT 1 FROM messages
				WHERE bot_id = ? AND role = 'bot_out' AND task_id = ?
				LIMIT 1
			)
		`, botID, taskID).Scan(&exists)
	}
	return err == nil && exists != 0
}

func (s *Store) queryMessageByClientMsgID(botID, clientMsgID string) (ChatMessage, bool, error) {
	if s == nil || s.reader() == nil {
		return ChatMessage{}, false, nil
	}
	botID = strings.TrimSpace(botID)
	clientMsgID = strings.TrimSpace(clientMsgID)
	if botID == "" || clientMsgID == "" {
		return ChatMessage{}, false, nil
	}
	row := s.reader().QueryRow(`SELECT `+messageSelectCols+` FROM messages WHERE bot_id = ? AND client_msg_id = ? LIMIT 1`, botID, clientMsgID)
	msg, err := scanMessageRow(row)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return ChatMessage{}, false, nil
		}
		return ChatMessage{}, false, err
	}
	return msg, true, nil
}

func (s *Store) queryMessageByClientMsgIDTx(tx *sql.Tx, botID, clientMsgID string) (ChatMessage, int64, bool, error) {
	botID = strings.TrimSpace(botID)
	clientMsgID = strings.TrimSpace(clientMsgID)
	if botID == "" || clientMsgID == "" {
		return ChatMessage{}, 0, false, nil
	}
	var (
		rowID                                                                  int64
		m                                                                      ChatMessage
		mediaJSON, stageJSON, cardJSON, nextStepsJSON                          string
		toolsJSON, rotationJSON, replyToJSON, forwardedJSON, modelFallbackJSON, noticeJSON string
		cacheHitRate                                                                       float64
		steeredInt                                                                         int
		coldReason                                                                         string
	)
	err := tx.QueryRow(
		`SELECT id, `+messageSelectCols+` FROM messages WHERE bot_id = ? AND client_msg_id = ? LIMIT 1`,
		botID, clientMsgID,
	).Scan(
		&rowID,
		&m.ID, &m.SessionID, &m.BotID, &m.Turn, &m.Role, &m.From, &m.To, &m.Text,
		&mediaJSON, &stageJSON, &cardJSON, &nextStepsJSON, &toolsJSON,
		&m.DurationMs, &m.GenerationDurationMs, &m.CostUSD,
		&m.InputTokens, &m.OutputTokens, &m.CacheReadTokens, &m.CacheWriteTokens,
		&m.ContextTokens, &m.FirstStepContextTokens, &cacheHitRate,
		&rotationJSON, &replyToJSON, &forwardedJSON, &modelFallbackJSON, &noticeJSON,
		&m.ClientMsgID, &m.OriginHost, &steeredInt, &m.BotReadAt, &coldReason, &m.TaskID, &m.InterruptedReason, &m.CreatedAt,
	)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return ChatMessage{}, 0, false, nil
		}
		return ChatMessage{}, 0, false, err
	}
	m.Steered = steeredInt != 0
	m.ColdReason = ColdReason(coldReason)
	m.InterruptedReason = strings.TrimSpace(m.InterruptedReason)
	m.Interrupted = m.InterruptedReason != ""
	m.Media = decodeMediaJSON(mediaJSON)
	m.Stage = decodeStageJSON(stageJSON)
	m.Card = decodeCardJSON(cardJSON)
	m.NextSteps = decodeNextStepsJSON(nextStepsJSON)
	if m.Tools = decodeToolsJSON(toolsJSON); cacheHitRate >= 0 {
		v := cacheHitRate
		m.CacheHitRate = &v
	}
	m.Rotation = decodeRotationJSON(rotationJSON)
	m.ReplyTo = decodeReplyToJSON(replyToJSON)
	m.ForwardedFrom = decodeForwardedFromJSON(forwardedJSON)
	m.ModelFallback = decodeModelFallbackJSON(modelFallbackJSON)
	m.Notice = decodeLocalizedNoticeJSON(noticeJSON)
	return m, rowID, true, nil
}

func (s *Store) appendPreparedMessageTx(tx *sql.Tx, p preparedMessageInsert) (ChatMessage, int64, bool, error) {
	msg := p.msg
	if msg.ClientMsgID != "" {
		if existing, rowID, ok, err := s.queryMessageByClientMsgIDTx(tx, msg.BotID, msg.ClientMsgID); err != nil {
			return msg, 0, false, err
		} else if ok {
			return existing, rowID, false, nil
		}
	}
	var res sql.Result
	var err error
	if st := s.getCachedLazyStmt(lazyStmtInsertMessage); st != nil {
		ins := tx.Stmt(st)
		res, err = ins.Exec(msg.ID, msg.SessionID, msg.BotID, msg.Turn, msg.Role, msg.From, msg.To, msg.Text, p.mediaJSON, p.stageJSON, p.cardJSON, p.nextStepsJSON, p.toolsJSON, msg.DurationMs, msg.GenerationDurationMs, msg.CostUSD, msg.InputTokens, msg.OutputTokens, msg.CacheReadTokens, msg.CacheWriteTokens, msg.ContextTokens, msg.FirstStepContextTokens, p.cacheHitRate, p.rotationJSON, p.replyToJSON, p.forwardedFromJSON, p.modelFallbackJSON, p.noticeJSON, msg.ClientMsgID, msg.OriginHost, p.steeredInt, p.botReadAt, p.coldReason, msg.TaskID, msg.InterruptedReason, msg.CreatedAt)
		_ = ins.Close()
	} else {
		res, err = tx.Exec(`
		INSERT INTO messages(msg_uid, session_id, bot_id, turn, role, sender, recipient, text, media_json, stage_json, card_json, next_steps_json, tools_json, duration_ms, generation_duration_ms, cost_usd, input_tokens, output_tokens, cache_read_tokens, cache_write_tokens, context_tokens, first_step_context_tokens, cache_hit_rate, rotation_json, reply_to_json, forwarded_from_json, model_fallback_json, notice_json, client_msg_id, origin_host, steered, bot_read_at, cold_reason, task_id, interrupted_reason, created_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
	`, msg.ID, msg.SessionID, msg.BotID, msg.Turn, msg.Role, msg.From, msg.To, msg.Text, p.mediaJSON, p.stageJSON, p.cardJSON, p.nextStepsJSON, p.toolsJSON, msg.DurationMs, msg.GenerationDurationMs, msg.CostUSD, msg.InputTokens, msg.OutputTokens, msg.CacheReadTokens, msg.CacheWriteTokens, msg.ContextTokens, msg.FirstStepContextTokens, p.cacheHitRate, p.rotationJSON, p.replyToJSON, p.forwardedFromJSON, p.modelFallbackJSON, p.noticeJSON, msg.ClientMsgID, msg.OriginHost, p.steeredInt, p.botReadAt, p.coldReason, msg.TaskID, msg.InterruptedReason, msg.CreatedAt)
	}
	if err != nil {
		return msg, 0, false, err
	}
	rowID, _ := res.LastInsertId()
	if p.summary != "" {
		if st := s.getCachedLazyStmt(lazyStmtTouchSession); st != nil {
			touch := tx.Stmt(st)
			_, _ = touch.Exec(p.summary, msg.CreatedAt, msg.CreatedAt, msg.SessionID)
			_ = touch.Close()
		} else {
			_, _ = tx.Exec(
				`
			UPDATE sessions
			SET title = CASE WHEN title = '' THEN ? ELSE title END,
			    last_active_at = CASE WHEN last_active_at = '' OR ? > last_active_at THEN ? ELSE last_active_at END
			WHERE id = ?
		`, p.summary, msg.CreatedAt, msg.CreatedAt, msg.SessionID)
		}
	}
	return msg, rowID, true, nil
}

func (s *Store) appendMessageTx(tx *sql.Tx, msg ChatMessage) (ChatMessage, int64, error) {
	saved, rowID, _, err := s.appendPreparedMessageTx(tx, s.prepareMessageInsert(msg))
	return saved, rowID, err
}

func (s *Store) AppendMessage(msg ChatMessage) (retMsg ChatMessage, retErr error) {
	t0 := time.Now()
	defer func() {
		s.observeSQLiteOp("append_message", true, t0, retErr)
	}()
	if msg.Role != "internal" {
		s.ensureBotMaxCreatedAt(msg.BotID)
	}
	p := s.prepareMessageInsert(msg)
	msg = p.msg
	if msg.ClientMsgID != "" {
		if existing, ok, err := s.queryMessageByClientMsgID(msg.BotID, msg.ClientMsgID); err == nil && ok {
			return existing, nil
		}
	}
	var rowID int64
	var insertStmt *sql.Stmt
	if p.summary == "" {
		insertStmt = s.getLazyStmt(lazyStmtInsertMessage)
	}
	if insertStmt != nil {
		res, err := insertStmt.Exec(msg.ID, msg.SessionID, msg.BotID, msg.Turn, msg.Role, msg.From, msg.To, msg.Text, p.mediaJSON, p.stageJSON, p.cardJSON, p.nextStepsJSON, p.toolsJSON, msg.DurationMs, msg.GenerationDurationMs, msg.CostUSD, msg.InputTokens, msg.OutputTokens, msg.CacheReadTokens, msg.CacheWriteTokens, msg.ContextTokens, msg.FirstStepContextTokens, p.cacheHitRate, p.rotationJSON, p.replyToJSON, p.forwardedFromJSON, p.modelFallbackJSON, p.noticeJSON, msg.ClientMsgID, msg.OriginHost, p.steeredInt, p.botReadAt, p.coldReason, msg.TaskID, msg.InterruptedReason, msg.CreatedAt)
		if err != nil {
			if msg.ClientMsgID != "" {
				if existing, ok, qerr := s.queryMessageByClientMsgID(msg.BotID, msg.ClientMsgID); qerr == nil && ok {
					return existing, nil
				}
			}
			return msg, err
		}
		rowID, _ = res.LastInsertId()
	} else {
		tx, err := s.db.Begin()
		if err != nil {
			return msg, err
		}
		defer func() { _ = tx.Rollback() }()
		var inserted bool
		var errTx error
		msg, rowID, inserted, errTx = s.appendPreparedMessageTx(tx, p)
		if errTx != nil {
			if msg.ClientMsgID != "" {
				if existing, ok, qerr := s.queryMessageByClientMsgID(msg.BotID, msg.ClientMsgID); qerr == nil && ok {
					return existing, nil
				}
			}
			return msg, errTx
		}
		if err := tx.Commit(); err != nil {
			return msg, err
		}
		if !inserted {
			return msg, nil
		}
	}
	s.appendToHistoryIndex(rowID, msg)
	s.recordStageCardCache(msg)
	s.recordInteractiveMsgCache(msg)
	s.bumpBotMessageAppendVersionWithTimestamp(msg.BotID, msg.Role, msg.CreatedAt)
	if p.summary != "" {
		s.activeSessionCache.bump()
	}
	return msg, nil
}
func (s *Store) ReassignMessageSession(msgID, sessionID string, turn int) error {
	if msgID == "" || sessionID == "" {
		return nil
	}
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	var botID, text, createdAt string
	if err = tx.QueryRow(`UPDATE messages SET session_id = ?, turn = ? WHERE msg_uid = ? RETURNING bot_id, text, created_at`, sessionID, turn, msgID).Scan(&botID, &text, &createdAt); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil
		}
		return err
	}
	if summary := CleanAutoTitle(text, 120); summary != "" {
		_, _ = tx.Exec(
			`
			UPDATE sessions
			SET title = CASE WHEN title = '' THEN ? ELSE title END,
			    last_active_at = CASE WHEN last_active_at = '' OR ? > last_active_at THEN ? ELSE last_active_at END
			WHERE id = ?
		`, summary, createdAt, createdAt, sessionID)
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	s.updateHistoryIndexSession(msgID, sessionID, turn)
	s.bumpBotMessageVersion(botID)
	s.activeSessionCache.bump()
	return nil
}
func (s *Store) UpdateMessageMeta(msgID string, tools []string, durationMs int64, costUSD float64, inTok, outTok int, cacheToks ...int) (ChatMessage, bool, error) {
	if msgID == "" {
		return ChatMessage{}, false, nil
	}
	toolsJSON := encodeStringSliceJSONFast(tools)
	var row *sql.Row
	if len(cacheToks) > 0 {
		cacheRead, cacheWrite := cacheToks[0], 0
		if len(cacheToks) > 1 {
			cacheWrite = cacheToks[1]
		}
		if st := s.getLazyStmt(lazyStmtUpdateMessageMetaWithCacheReturning); st != nil {
			row = st.QueryRow(toolsJSON, durationMs, costUSD, inTok, outTok, cacheRead, cacheWrite, msgID)
		} else {
			row = s.db.QueryRow(
				`
			UPDATE messages
			SET tools_json = ?, duration_ms = ?, cost_usd = ?, input_tokens = ?, output_tokens = ?,
			    cache_read_tokens = ?, cache_write_tokens = ?
			WHERE msg_uid = ?
			RETURNING `+messageSelectCols,
				toolsJSON, durationMs, costUSD, inTok, outTok, cacheRead, cacheWrite, msgID,
			)
		}
	} else if st := s.getLazyStmt(lazyStmtUpdateMessageMetaReturning); st != nil {
		row = st.QueryRow(toolsJSON, durationMs, costUSD, inTok, outTok, msgID)
	} else {
		row = s.db.QueryRow(
			`
			UPDATE messages
			SET tools_json = ?, duration_ms = ?, cost_usd = ?, input_tokens = ?, output_tokens = ?
			WHERE msg_uid = ?
			RETURNING `+messageSelectCols,
			toolsJSON, durationMs, costUSD, inTok, outTok, msgID,
		)
	}
	msg, err := scanMessageRow(row)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return ChatMessage{}, false, nil
		}
		return ChatMessage{}, false, err
	}
	s.updateHistoryIndexTools(msg.ID, msg.Tools)
	s.bumpBotMessageVersion(msg.BotID)
	return msg, true, nil
}
const updateMessageTurnMetaReturningSQL = `
		UPDATE messages
		SET tools_json = ?, duration_ms = ?, generation_duration_ms = ?, cost_usd = ?, input_tokens = ?, output_tokens = ?,
		    cache_read_tokens = ?, cache_write_tokens = ?, context_tokens = ?, first_step_context_tokens = ?, cache_hit_rate = ?,
		    stage_json = CASE WHEN ? != '' AND stage_json = '' THEN ? ELSE stage_json END,
		    model_fallback_json = CASE WHEN ? != '' AND model_fallback_json = '' THEN ? ELSE model_fallback_json END,
		    cold_reason = CASE WHEN ? != '' THEN ? ELSE cold_reason END
		WHERE msg_uid = ?
		RETURNING ` + messageSelectCols

func prepareMessageTurnMetaArgs(msgID string, meta MessageTurnMeta) []any {
	toolsJSON := encodeStringSliceJSONFast(meta.Tools)
	cacheHitRate := -1.0
	if meta.CacheHitRate != nil {
		cacheHitRate = *meta.CacheHitRate
	}
	stageJSON := ""
	if meta.Stage != nil && strings.TrimSpace(meta.Stage.Kind) != "" {
		stageJSON = marshalPooledJSON(meta.Stage, "")
	}
	modelFallbackJSON := encodeModelFallbackJSON(meta.ModelFallback)
	coldReason := strings.TrimSpace(string(meta.ColdReason))
	return []any{
		toolsJSON, meta.DurationMs, meta.GenerationDurationMs, meta.CostUSD, meta.InputTokens, meta.OutputTokens,
		meta.CacheReadTokens, meta.CacheWriteTokens, meta.ContextTokens, meta.FirstStepContextTokens, cacheHitRate,
		stageJSON, stageJSON, modelFallbackJSON, modelFallbackJSON, coldReason, coldReason, msgID,
	}
}

func updateMessageTurnMetaTx(tx *sql.Tx, msgID string, meta MessageTurnMeta) (ChatMessage, bool, error) {
	if msgID == "" {
		return ChatMessage{}, false, nil
	}
	row := tx.QueryRow(updateMessageTurnMetaReturningSQL, prepareMessageTurnMetaArgs(msgID, meta)...)
	msg, err := scanMessageRow(row)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return ChatMessage{}, false, nil
		}
		return ChatMessage{}, false, err
	}
	return msg, true, nil
}

func (s *Store) UpdateMessageTurnMeta(msgID string, meta MessageTurnMeta) (ChatMessage, bool, error) {
	if msgID == "" || s == nil || s.db == nil {
		return ChatMessage{}, false, nil
	}
	args := prepareMessageTurnMetaArgs(msgID, meta)
	var row *sql.Row
	if st := s.getLazyStmt(lazyStmtUpdateMessageTurnMetaReturning); st != nil {
		row = st.QueryRow(args...)
	} else {
		row = s.db.QueryRow(updateMessageTurnMetaReturningSQL, args...)
	}
	msg, err := scanMessageRow(row)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return ChatMessage{}, false, nil
		}
		return ChatMessage{}, false, err
	}
	s.updateHistoryIndexTools(msg.ID, msg.Tools)
	s.bumpBotMessageVersion(msg.BotID)
	return msg, true, nil
}
func (s *Store) UpdateMessageRotation(msgUID string, rec ContextRotationRecord) (ChatMessage, bool, error) {
	if msgUID == "" {
		return ChatMessage{}, false, nil
	}
	rotJSON, err := marshalPooledJSONErr(&rec)
	if err != nil {
		return ChatMessage{}, false, err
	}
	var row *sql.Row
	if st := s.getLazyStmt(lazyStmtUpdateMessageRotation); st != nil {
		row = st.QueryRow(rotJSON, msgUID)
	} else {
		row = s.db.QueryRow(`UPDATE messages SET rotation_json = ? WHERE msg_uid = ? RETURNING `+messageSelectCols, rotJSON, msgUID)
	}
	msg, err := scanMessageRow(row)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return ChatMessage{}, false, nil
		}
		return ChatMessage{}, false, err
	}
	s.bumpBotMessageVersion(msg.BotID)
	return msg, true, nil
}

const maxInteractiveMsgCacheEntries = 2048

func cloneInteractiveChatMessage(msg ChatMessage) ChatMessage {
	if msg.Card != nil {
		cp := *msg.Card
		if len(msg.Card.Fields) > 0 {
			cp.Fields = append([]ChatCardField(nil), msg.Card.Fields...)
		}
		if len(msg.Card.Settings) > 0 {
			cp.Settings = append([]ChatCardSetting(nil), msg.Card.Settings...)
		}
		if len(msg.Card.Options) > 0 {
			cp.Options = append([]ChatCardOption(nil), msg.Card.Options...)
		}
		if len(msg.Card.Items) > 0 {
			cp.Items = make([]ChatCardItem, len(msg.Card.Items))
			copy(cp.Items, msg.Card.Items)
			for i := range cp.Items {
				if len(cp.Items[i].Actions) > 0 {
					cp.Items[i].Actions = append([]ChatCardAction(nil), cp.Items[i].Actions...)
				}
			}
		}
		if len(msg.Card.Actions) > 0 {
			cp.Actions = append([]ChatCardAction(nil), msg.Card.Actions...)
		}
		msg.Card = &cp
	}
	if msg.NextSteps != nil {
		cp := *msg.NextSteps
		if len(msg.NextSteps.Options) > 0 {
			cp.Options = append([]NextStepOption(nil), msg.NextSteps.Options...)
		}
		msg.NextSteps = &cp
	}
	return msg
}

func (s *Store) recordInteractiveMsgCache(msg ChatMessage) {
	if s == nil || msg.ID == "" || (msg.Card == nil && msg.NextSteps == nil) {
		return
	}
	cp := cloneInteractiveChatMessage(msg)
	s.interactiveMsgMu.Lock()
	if s.interactiveMsgCache == nil {
		s.interactiveMsgCache = make(map[string]ChatMessage, 64)
	} else if len(s.interactiveMsgCache) >= maxInteractiveMsgCacheEntries {
		clear(s.interactiveMsgCache)
	}
	s.interactiveMsgCache[msg.ID] = cp
	s.interactiveMsgMu.Unlock()
}

func (s *Store) clearInteractiveMsgCache(botID string) {
	if s == nil {
		return
	}
	botID = strings.TrimSpace(botID)
	s.interactiveMsgMu.Lock()
	defer s.interactiveMsgMu.Unlock()
	if s.interactiveMsgCache == nil {
		return
	}
	if botID == "" {
		clear(s.interactiveMsgCache)
		return
	}
	for id, m := range s.interactiveMsgCache {
		if m.BotID == botID {
			delete(s.interactiveMsgCache, id)
		}
	}
}

func (s *Store) queryMessageByUID(msgUID string) (ChatMessage, bool, error) {
	var row *sql.Row
	if st := s.getLazyStmt(lazyStmtGetMessageByUID); st != nil {
		row = st.QueryRow(msgUID)
	} else {
		row = s.reader().QueryRow(`SELECT `+messageSelectCols+` FROM messages WHERE msg_uid = ? LIMIT 1`, msgUID)
	}
	msg, err := scanMessageRow(row)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return ChatMessage{}, false, nil
		}
		return ChatMessage{}, false, err
	}
	return msg, true, nil
}

func (s *Store) GetMessageByUID(msgUID string) (ChatMessage, bool, error) {
	msgUID = strings.TrimSpace(msgUID)
	if s == nil || s.reader() == nil || msgUID == "" {
		return ChatMessage{}, false, nil
	}
	s.interactiveMsgMu.RLock()
	cached, ok := s.interactiveMsgCache[msgUID]
	s.interactiveMsgMu.RUnlock()
	if ok {
		return cloneInteractiveChatMessage(cached), true, nil
	}
	msg, ok, err := s.queryMessageByUID(msgUID)
	if err != nil || !ok {
		return ChatMessage{}, ok, err
	}
	if msg.Card != nil || msg.NextSteps != nil {
		s.recordInteractiveMsgCache(msg)
	}
	return msg, true, nil
}

func (s *Store) GetMessagesByUIDs(botID string, msgUIDs []string) ([]ChatMessage, error) {
	botID = strings.TrimSpace(botID)
	if s == nil || s.reader() == nil || botID == "" || len(msgUIDs) == 0 {
		return nil, nil
	}
	clean := make([]string, 0, len(msgUIDs))
	seen := make(map[string]struct{}, len(msgUIDs))
	for _, raw := range msgUIDs {
		uid := strings.TrimSpace(raw)
		if uid == "" {
			continue
		}
		if _, dup := seen[uid]; dup {
			continue
		}
		seen[uid] = struct{}{}
		clean = append(clean, uid)
	}
	if len(clean) == 0 {
		return nil, nil
	}
	placeholders := strings.Repeat("?,", len(clean))
	placeholders = placeholders[:len(placeholders)-1]
	args := make([]any, 0, len(clean)+1)
	args = append(args, botID)
	for _, uid := range clean {
		args = append(args, uid)
	}
	query := `SELECT ` + messageSelectCols + ` FROM messages WHERE bot_id = ? AND msg_uid IN (` + placeholders + `) ORDER BY created_at ASC, id ASC`
	rows, err := s.reader().Query(query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]ChatMessage, 0, len(clean))
	for rows.Next() {
		msg, serr := scanMessageRow(rows)
		if serr != nil {
			return nil, serr
		}
		out = append(out, msg)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return out, nil
}
func (s *Store) UpdateMessageCard(msgUID string, card ChatCard) (ChatMessage, bool, error) {
	if s == nil || s.db == nil || strings.TrimSpace(msgUID) == "" {
		return ChatMessage{}, false, nil
	}
	cardJSON, err := marshalPooledJSONErr(&card)
	if err != nil {
		return ChatMessage{}, false, err
	}
	s.interactiveMsgMu.RLock()
	cached, hit := s.interactiveMsgCache[msgUID]
	s.interactiveMsgMu.RUnlock()
	if hit {
		var res sql.Result
		if st := s.getLazyStmt(lazyStmtUpdateMessageCard); st != nil {
			res, err = st.Exec(cardJSON, msgUID)
		} else {
			res, err = s.db.Exec(`UPDATE messages SET card_json = ? WHERE msg_uid = ?`, cardJSON, msgUID)
		}
		if err != nil {
			return ChatMessage{}, false, err
		}
		affected, err := res.RowsAffected()
		if err != nil {
			return ChatMessage{}, false, err
		}
		if affected == 0 {
			return ChatMessage{}, false, nil
		}
		msg := cloneInteractiveChatMessage(cached)
		cardCopy := card
		msg.Card = &cardCopy
		s.recordInteractiveMsgCache(msg)
		s.bumpBotMessageVersion(msg.BotID)
		return msg, true, nil
	}
	var row *sql.Row
	if st := s.getLazyStmt(lazyStmtUpdateMessageCardReturning); st != nil {
		row = st.QueryRow(cardJSON, msgUID)
	} else {
		row = s.db.QueryRow(`UPDATE messages SET card_json = ? WHERE msg_uid = ? RETURNING `+messageSelectCols, cardJSON, msgUID)
	}
	msg, err := scanMessageRow(row)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return ChatMessage{}, false, nil
		}
		return ChatMessage{}, false, err
	}
	s.recordInteractiveMsgCache(msg)
	s.bumpBotMessageVersion(msg.BotID)
	return msg, true, nil
}

// UpdateMessageCardWithBase persists card_json using the already-loaded base
// message, avoiding a redundant 30-column SELECT and JSON re-unmarshal.
func (s *Store) UpdateMessageCardWithBase(base ChatMessage, card ChatCard) (ChatMessage, bool, error) {
	msgUID := strings.TrimSpace(base.ID)
	if s == nil || s.db == nil || msgUID == "" {
		return ChatMessage{}, false, nil
	}
	cardJSON, err := marshalPooledJSONErr(&card)
	if err != nil {
		return ChatMessage{}, false, err
	}
	var res sql.Result
	if st := s.getLazyStmt(lazyStmtUpdateMessageCard); st != nil {
		res, err = st.Exec(cardJSON, msgUID)
	} else {
		res, err = s.db.Exec(`UPDATE messages SET card_json = ? WHERE msg_uid = ?`, cardJSON, msgUID)
	}
	if err != nil {
		return ChatMessage{}, false, err
	}
	affected, err := res.RowsAffected()
	if err != nil {
		return ChatMessage{}, false, err
	}
	if affected == 0 {
		return ChatMessage{}, false, nil
	}
	cardCopy := card
	base.Card = &cardCopy
	s.recordInteractiveMsgCache(base)
	s.bumpBotMessageVersion(base.BotID)
	return base, true, nil
}

func (s *Store) UpdateMessageNextSteps(msgUID string, card *NextStepCard) (ChatMessage, error) {
	if s == nil || s.db == nil || strings.TrimSpace(msgUID) == "" {
		return ChatMessage{}, sql.ErrNoRows
	}
	nextStepsJSON := ""
	if card != nil {
		var err error
		nextStepsJSON, err = marshalPooledJSONErr(card)
		if err != nil {
			return ChatMessage{}, err
		}
	}
	s.interactiveMsgMu.RLock()
	cached, hit := s.interactiveMsgCache[msgUID]
	s.interactiveMsgMu.RUnlock()
	if hit {
		var (
			res sql.Result
			err error
		)
		if st := s.getLazyStmt(lazyStmtUpdateMessageNextSteps); st != nil {
			res, err = st.Exec(nextStepsJSON, msgUID)
		} else {
			res, err = s.db.Exec(`UPDATE messages SET next_steps_json = ? WHERE msg_uid = ?`, nextStepsJSON, msgUID)
		}
		if err != nil {
			return ChatMessage{}, err
		}
		affected, err := res.RowsAffected()
		if err != nil {
			return ChatMessage{}, err
		}
		if affected == 0 {
			return ChatMessage{}, sql.ErrNoRows
		}
		msg := cloneInteractiveChatMessage(cached)
		if card != nil {
			cp := *card
			msg.NextSteps = &cp
		} else {
			msg.NextSteps = nil
		}
		s.recordInteractiveMsgCache(msg)
		s.bumpBotMessageVersion(msg.BotID)
		return msg, nil
	}
	var row *sql.Row
	if st := s.getLazyStmt(lazyStmtUpdateMessageNextStepsReturning); st != nil {
		row = st.QueryRow(nextStepsJSON, msgUID)
	} else {
		row = s.db.QueryRow(`UPDATE messages SET next_steps_json = ? WHERE msg_uid = ? RETURNING `+messageSelectCols, nextStepsJSON, msgUID)
	}
	msg, err := scanMessageRow(row)
	if err != nil {
		return ChatMessage{}, err
	}
	s.recordInteractiveMsgCache(msg)
	s.bumpBotMessageVersion(msg.BotID)
	return msg, nil
}

// UpdateMessageNextStepsWithBase persists next_steps_json using the already-loaded
// base message, avoiding a redundant 30-column SELECT and JSON re-unmarshal.
func (s *Store) UpdateMessageNextStepsWithBase(base ChatMessage, card *NextStepCard) (ChatMessage, error) {
	msgUID := strings.TrimSpace(base.ID)
	if s == nil || s.db == nil || msgUID == "" {
		return ChatMessage{}, sql.ErrNoRows
	}
	nextStepsJSON := ""
	if card != nil {
		var err error
		nextStepsJSON, err = marshalPooledJSONErr(card)
		if err != nil {
			return ChatMessage{}, err
		}
	}
	var (
		res sql.Result
		err error
	)
	if st := s.getLazyStmt(lazyStmtUpdateMessageNextSteps); st != nil {
		res, err = st.Exec(nextStepsJSON, msgUID)
	} else {
		res, err = s.db.Exec(`UPDATE messages SET next_steps_json = ? WHERE msg_uid = ?`, nextStepsJSON, msgUID)
	}
	if err != nil {
		return ChatMessage{}, err
	}
	affected, err := res.RowsAffected()
	if err != nil {
		return ChatMessage{}, err
	}
	if affected == 0 {
		return ChatMessage{}, sql.ErrNoRows
	}
	if card != nil {
		cp := *card
		base.NextSteps = &cp
	} else {
		base.NextSteps = nil
	}
	s.recordInteractiveMsgCache(base)
	s.bumpBotMessageVersion(base.BotID)
	return base, nil
}

const maxStageCardCacheEntries = 4096

func cloneStageChatMessage(msg ChatMessage) ChatMessage {
	if msg.Stage != nil {
		st := *msg.Stage
		msg.Stage = &st
	}
	return msg
}

func (s *Store) recordStageCardCache(msg ChatMessage) {
	if s == nil || msg.Role != "stage" || msg.Stage == nil {
		return
	}
	botID := strings.TrimSpace(msg.BotID)
	taskID := strings.TrimSpace(msg.Stage.TaskID)
	if botID == "" || taskID == "" {
		return
	}
	key := stageCardCacheKey{botID: botID, taskID: taskID}
	cp := cloneStageChatMessage(msg)
	s.stageCardMu.Lock()
	if s.stageCardCache == nil {
		s.stageCardCache = make(map[stageCardCacheKey]stageCardCacheEntry, 32)
	} else if len(s.stageCardCache) >= maxStageCardCacheEntries {
		clear(s.stageCardCache)
	}
	s.stageCardCache[key] = stageCardCacheEntry{msg: cp}
	s.stageCardMu.Unlock()
}

func (s *Store) clearStageCardCache(botID string) {
	if s == nil {
		return
	}
	botID = strings.TrimSpace(botID)
	s.stageCardMu.Lock()
	defer s.stageCardMu.Unlock()
	if s.stageCardCache == nil {
		return
	}
	if botID == "" {
		clear(s.stageCardCache)
		return
	}
	for k := range s.stageCardCache {
		if k.botID == botID {
			delete(s.stageCardCache, k)
		}
	}
}

func (s *Store) UpdateTaskStageCard(botID, taskID, subtitle string) (ChatMessage, bool, error) {
	botID, taskID, subtitle = strings.TrimSpace(botID), strings.TrimSpace(taskID), strings.TrimSpace(subtitle)
	if s == nil || s.db == nil || botID == "" || taskID == "" || subtitle == "" {
		return ChatMessage{}, false, nil
	}
	key := stageCardCacheKey{botID: botID, taskID: taskID}
	s.stageCardMu.RLock()
	entry, cached := s.stageCardCache[key]
	s.stageCardMu.RUnlock()
	if cached {
		if entry.missing {
			return ChatMessage{}, false, nil
		}
		if entry.msg.Stage != nil && strings.TrimSpace(entry.msg.Stage.Subtitle) == subtitle {
			return ChatMessage{}, false, nil
		}
		if entry.msg.ID != "" && entry.msg.Stage != nil && strings.TrimSpace(entry.msg.Stage.TaskID) == taskID {
			ref := *entry.msg.Stage
			ref.Subtitle = subtitle
			stageJSON, err := marshalPooledJSONErr(&ref)
			if err != nil {
				return ChatMessage{}, false, err
			}
			var res sql.Result
			if st := s.getLazyStmt(lazyStmtUpdateMessageStage); st != nil {
				res, err = st.Exec(stageJSON, entry.msg.ID)
			} else {
				res, err = s.db.Exec(`UPDATE messages SET stage_json = ? WHERE msg_uid = ?`, stageJSON, entry.msg.ID)
			}
			if err != nil {
				return ChatMessage{}, false, err
			}
			if affected, aerr := res.RowsAffected(); aerr != nil || affected == 0 {
				s.stageCardMu.Lock()
				delete(s.stageCardCache, key)
				s.stageCardMu.Unlock()
				return ChatMessage{}, false, aerr
			}
			updated := cloneStageChatMessage(entry.msg)
			updated.Stage = &ref
			s.stageCardMu.Lock()
			if s.stageCardCache != nil {
				s.stageCardCache[key] = stageCardCacheEntry{msg: cloneStageChatMessage(updated)}
			}
			s.stageCardMu.Unlock()
			s.bumpBotMessageVersion(updated.BotID)
			return updated, true, nil
		}
	}

	likePattern := `%"taskId":"` + taskID + `"%`
	var msgUID, stageJSON string
	var row *sql.Row
	if st := s.getLazyStmt(lazyStmtFindTaskStageCard); st != nil {
		row = st.QueryRow(botID, likePattern)
	} else {
		row = s.reader().QueryRow(`SELECT msg_uid, stage_json FROM messages WHERE bot_id = ? AND role = 'stage' AND stage_json LIKE ? ORDER BY created_at DESC, id DESC LIMIT 1`, botID, likePattern)
	}
	err := row.Scan(&msgUID, &stageJSON)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			s.stageCardMu.Lock()
			if s.stageCardCache == nil {
				s.stageCardCache = make(map[stageCardCacheKey]stageCardCacheEntry, 32)
			} else if len(s.stageCardCache) >= maxStageCardCacheEntries {
				clear(s.stageCardCache)
			}
			s.stageCardCache[key] = stageCardCacheEntry{missing: true}
			s.stageCardMu.Unlock()
			return ChatMessage{}, false, nil
		}
		return ChatMessage{}, false, err
	}
	var ref StageRef
	if err := json.Unmarshal([]byte(stageJSON), &ref); err != nil {
		return ChatMessage{}, false, nil
	}
	if strings.TrimSpace(ref.TaskID) != taskID {
		return ChatMessage{}, false, nil
	}
	if strings.TrimSpace(ref.Subtitle) == subtitle {
		if msg, ok, gerr := s.GetMessageByUID(msgUID); gerr == nil && ok {
			s.recordStageCardCache(msg)
		}
		return ChatMessage{}, false, nil
	}
	ref.Subtitle = subtitle
	stageJSON, err = marshalPooledJSONErr(&ref)
	if err != nil {
		return ChatMessage{}, false, err
	}
	var updRow *sql.Row
	if st := s.getLazyStmt(lazyStmtUpdateMessageStageReturning); st != nil {
		updRow = st.QueryRow(stageJSON, msgUID)
	} else {
		updRow = s.db.QueryRow(`UPDATE messages SET stage_json = ? WHERE msg_uid = ? RETURNING `+messageSelectCols, stageJSON, msgUID)
	}
	msg, err := scanMessageRow(updRow)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return ChatMessage{}, false, nil
		}
		return ChatMessage{}, false, err
	}
	s.recordStageCardCache(msg)
	s.bumpBotMessageVersion(msg.BotID)
	return msg, true, nil
}
func (s *Store) MarkMessagesBotRead(msgUIDs []string, readAt string) ([]ChatMessage, error) {
	if s == nil || s.db == nil || len(msgUIDs) == 0 {
		return nil, nil
	}
	if readAt = strings.TrimSpace(readAt); readAt == "" {
		readAt = formatFixedUTC(time.Now())
	} else {
		readAt = NormalizeTimestampUTC(readAt)
	}
	ids, seen := make([]string, 0, len(msgUIDs)), make(map[string]struct{}, len(msgUIDs))
	for _, raw := range msgUIDs {
		id := strings.TrimSpace(raw)
		if id == "" {
			continue
		}
		if _, dup := seen[id]; dup {
			continue
		}
		seen[id], ids = struct{}{}, append(ids, id)
	}
	if len(ids) == 0 {
		return nil, nil
	}
	if len(ids) == 1 {
		id := ids[0]
		var row *sql.Row
		if st := s.getLazyStmt(lazyStmtMarkMessageBotRead); st != nil {
			row = st.QueryRow(readAt, id)
		} else {
			row = s.db.QueryRow(`UPDATE messages SET bot_read_at = ? WHERE msg_uid = ? AND bot_read_at = '' RETURNING `+messageSelectCols, readAt, id)
		}
		m, err := scanMessageRow(row)
		if err != nil {
			if errors.Is(err, sql.ErrNoRows) {
				return []ChatMessage{}, nil
			}
			return nil, err
		}
		s.bumpBotMessageVersion(m.BotID)
		return []ChatMessage{m}, nil
	}
	placeholders, args := make([]string, len(ids)), make([]any, 0, len(ids)+1)
	args = append(args, readAt)
	for i, id := range ids {
		placeholders[i] = "?"
		args = append(args, id)
	}
	inClause := strings.Join(placeholders, ",")
	selRows, err := s.db.Query(`UPDATE messages SET bot_read_at = ? WHERE bot_read_at = '' AND msg_uid IN (`+inClause+`) RETURNING `+messageSelectCols, args...)
	if err != nil {
		return nil, err
	}
	var byUID map[string]ChatMessage
	var single ChatMessage
	count := 0
	for selRows.Next() {
		m, scanErr := scanMessageRow(selRows)
		if scanErr != nil {
			_ = selRows.Close()
			return nil, scanErr
		}
		count++
		if count == 1 {
			single = m
		} else {
			if byUID == nil {
				byUID = make(map[string]ChatMessage, len(ids))
				byUID[single.ID] = single
			}
			byUID[m.ID] = m
		}
	}
	if err := selRows.Err(); err != nil {
		_ = selRows.Close()
		return nil, err
	}
	_ = selRows.Close()
	if count == 0 {
		return []ChatMessage{}, nil
	}
	if count == 1 {
		s.bumpBotMessageVersion(single.BotID)
		return []ChatMessage{single}, nil
	}
	updated, bumpedBots := make([]ChatMessage, 0, len(byUID)), make(map[string]struct{}, 4)
	for _, id := range ids {
		if m, ok := byUID[id]; ok {
			updated = append(updated, m)
			if _, bumped := bumpedBots[m.BotID]; !bumped {
				bumpedBots[m.BotID] = struct{}{}
				s.bumpBotMessageVersion(m.BotID)
			}
		}
	}
	return updated, nil
}
func (s *Store) ListRecentBotCards(botID string, limit int) ([]ChatMessage, error) {
	botID = strings.TrimSpace(botID)
	if s == nil || s.db == nil || botID == "" || limit <= 0 {
		return []ChatMessage{}, nil
	}
	if limit > 100 {
		limit = 100
	}
	rows, err := s.reader().Query(
		`SELECT `+messageSelectCols+` FROM messages WHERE bot_id = ? AND role = 'card' ORDER BY created_at DESC, id DESC LIMIT ?`,
		botID, limit,
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]ChatMessage, 0, min(limit, 16))
	for rows.Next() {
		m, scanErr := scanMessageRow(rows)
		if scanErr != nil {
			return nil, scanErr
		}
		if m.Card != nil {
			out = append(out, m)
		}
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return out, nil
}
func (s *Store) ListRecentPendingCards(limit int) ([]ChatMessage, error) {
	if s == nil || s.db == nil || limit <= 0 {
		return []ChatMessage{}, nil
	}
	if limit > 300 {
		limit = 300
	}
	rows, err := s.reader().Query(
		`SELECT `+messageSelectCols+` FROM messages WHERE role = 'card' AND card_json LIKE '%"status":"pending"%' ORDER BY created_at DESC, id DESC LIMIT ?`,
		limit,
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]ChatMessage, 0, min(limit, 32))
	for rows.Next() {
		m, scanErr := scanMessageRow(rows)
		if scanErr != nil {
			return nil, scanErr
		}
		if m.Card != nil && m.Card.Status == ChatCardStatusPending {
			out = append(out, m)
		}
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return out, nil
}
func (s *Store) RecentContextMessages(botID string, limit int) ([]ChatMessage, error) {
	return s.RecentContextMessagesBefore(botID, limit, "")
}
func (s *Store) RecentContextMessagesBefore(botID string, limit int, beforeMsgUID string) ([]ChatMessage, error) {
	if limit <= 0 {
		return []ChatMessage{}, nil
	}
	var beforeRowID int64
	var beforeCreatedAt string
	if beforeMsgUID != "" {
		if st := s.getLazyStmt(lazyStmtGetMsgRowIDAndCreatedAt); st != nil {
			_ = st.QueryRow(beforeMsgUID).Scan(&beforeRowID, &beforeCreatedAt)
		} else {
			_ = s.reader().QueryRow(`SELECT id, created_at FROM messages WHERE msg_uid = ? LIMIT 1`, beforeMsgUID).Scan(&beforeRowID, &beforeCreatedAt)
		}
	}
	var rows *sql.Rows
	var err error
	if beforeRowID > 0 {
		if st := s.getLazyStmt(lazyStmtRecentContextMessagesBefore); st != nil {
			rows, err = st.Query(botID, beforeCreatedAt, beforeRowID, limit)
		} else {
			rows, err = s.reader().Query(
				`
			SELECT `+messageSelectCols+`
			FROM messages
			WHERE bot_id = ?
			  AND role != 'internal'
			  AND role IN ('user', 'assistant', 'agent_reply', 'bot_in', 'bot_out')
			  AND sender NOT LIKE 'routine:%'
			  AND TRIM(text) != ''
			  AND NOT (
			    messages.role = 'agent_reply'
			    AND messages.session_id != ''
			    AND messages.turn > 0
			    AND EXISTS (
			      SELECT 1 FROM messages m2
			      WHERE m2.bot_id = messages.bot_id
			        AND m2.session_id = messages.session_id
			        AND m2.turn = messages.turn
			        AND m2.role = 'assistant'
			        AND TRIM(m2.text) != ''
			    )
			  )` + asyncCrossBotOwnedFilterSQL + `
			  AND (created_at, id) < (?, ?)
			ORDER BY created_at DESC, id DESC
			LIMIT ?
		`,
				botID, beforeCreatedAt, beforeRowID, limit,
			)
		}
	} else {
		if st := s.getLazyStmt(lazyStmtRecentContextMessages); st != nil {
			rows, err = st.Query(botID, limit)
		} else {
			rows, err = s.reader().Query(
				`
			SELECT `+messageSelectCols+`
			FROM messages
			WHERE bot_id = ?
			  AND role != 'internal'
			  AND role IN ('user', 'assistant', 'agent_reply', 'bot_in', 'bot_out')
			  AND sender NOT LIKE 'routine:%'
			  AND TRIM(text) != ''
			  AND NOT (
			    messages.role = 'agent_reply'
			    AND messages.session_id != ''
			    AND messages.turn > 0
			    AND EXISTS (
			      SELECT 1 FROM messages m2
			      WHERE m2.bot_id = messages.bot_id
			        AND m2.session_id = messages.session_id
			        AND m2.turn = messages.turn
			        AND m2.role = 'assistant'
			        AND TRIM(m2.text) != ''
			    )
			  )` + asyncCrossBotOwnedFilterSQL + `
			ORDER BY created_at DESC, id DESC
			LIMIT ?
		`,
				botID, limit,
			)
		}
	}
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]ChatMessage, 0, min(limit, 256))
	for rows.Next() {
		m, err := scanMessageRow(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, m)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	reverseChatMessages(out)
	return out, nil
}

type msgListCacheKey struct {
	botID string
	limit int
}
type msgListCacheEntry struct {
	ver           uint64
	msgs          []ChatMessage
	hasMoreBefore bool
}

func cloneChatMessage(m ChatMessage) ChatMessage {
	if len(m.Media) > 0 {
		m.Media = append([]MessageMedia(nil), m.Media...)
	}
	if len(m.Tools) > 0 {
		m.Tools = append([]string(nil), m.Tools...)
	}
	if m.Stage != nil {
		cp := *m.Stage
		m.Stage = &cp
	}
	if m.Card != nil {
		cp := *m.Card
		if len(cp.Items) > 0 {
			cp.Items = make([]ChatCardItem, len(m.Card.Items))
			copy(cp.Items, m.Card.Items)
			for i := range cp.Items {
				if len(cp.Items[i].Actions) > 0 {
					cp.Items[i].Actions = append([]ChatCardAction(nil), cp.Items[i].Actions...)
				}
			}
		}
		if len(cp.Actions) > 0 {
			cp.Actions = append([]ChatCardAction(nil), cp.Actions...)
		}
		m.Card = &cp
	}
	if m.NextSteps != nil {
		cp := *m.NextSteps
		if len(cp.Options) > 0 {
			cp.Options = append([]NextStepOption(nil), cp.Options...)
		}
		m.NextSteps = &cp
	}
	if m.CacheHitRate != nil {
		v := *m.CacheHitRate
		m.CacheHitRate = &v
	}
	if m.Rotation != nil {
		cp := *m.Rotation
		m.Rotation = &cp
	}
	return m
}
func cloneChatMessages(in []ChatMessage) []ChatMessage {
	out := make([]ChatMessage, len(in))
	for i, m := range in {
		out[i] = cloneChatMessage(m)
	}
	return out
}

type lastPreviewCacheEntry struct {
	ver uint64
	msg ChatMessage
	ok  bool
}

func (s *Store) GetLastPreviewMessage(botID string) (ChatMessage, bool, error) {
	if s == nil || s.reader() == nil {
		return ChatMessage{}, false, nil
	}
	trimmed := strings.TrimSpace(botID)
	if trimmed == "" {
		return ChatMessage{}, false, nil
	}
	_, ver := s.BotMessageVersion(trimmed)
	s.msgCacheMu.RLock()
	if ent, ok := s.lastPreviewCache[trimmed]; ok && ent.ver == ver {
		s.msgCacheMu.RUnlock()
		if !ent.ok {
			return ChatMessage{}, false, nil
		}
		return cloneChatMessage(ent.msg), true, nil
	}
	s.msgCacheMu.RUnlock()
	row := s.reader().QueryRow(
		`
		SELECT `+messageSelectCols+`
		FROM messages
		WHERE bot_id = ?
		  AND role != 'internal'
		  AND role NOT IN ('context_rotation', 'system', 'agent_reply')
		ORDER BY created_at DESC, id DESC
		LIMIT 1
	`,
		trimmed,
	)
	m, err := scanMessageRow(row)
	if errors.Is(err, sql.ErrNoRows) {
		s.msgCacheMu.Lock()
		if s.lastPreviewCache == nil {
			s.lastPreviewCache = make(map[string]lastPreviewCacheEntry, 16)
		}
		s.lastPreviewCache[trimmed] = lastPreviewCacheEntry{ver: ver, ok: false}
		s.msgCacheMu.Unlock()
		return ChatMessage{}, false, nil
	}
	if err != nil {
		return ChatMessage{}, false, err
	}
	s.msgCacheMu.Lock()
	if s.lastPreviewCache == nil {
		s.lastPreviewCache = make(map[string]lastPreviewCacheEntry, 16)
	}
	s.lastPreviewCache[trimmed] = lastPreviewCacheEntry{ver: ver, msg: cloneChatMessage(m), ok: true}
	s.msgCacheMu.Unlock()
	return m, true, nil
}
const (
	defaultMessagePageLimit = 50
	maxMessagePageLimit     = 200
	defaultAroundWindowHalf = 30
)

type MessagePageOptions struct {
	Limit     int
	BeforeID  string
	AfterID   string
	Direction string // "", "before", "after"
	AroundID  string
	Before    int
	After     int
}

type MessagePageResult struct {
	Messages      []ChatMessage `json:"messages"`
	HasMoreBefore bool          `json:"hasMoreBefore"`
	HasMoreAfter  bool          `json:"hasMoreAfter"`
	OldestID      string        `json:"oldestId,omitempty"`
	NewestID      string        `json:"newestId,omitempty"`
	AnchorFound   *bool         `json:"anchorFound,omitempty"`
}

func (s *Store) listLatestMessagesWithMore(botID string, limit int) ([]ChatMessage, bool, error) {
	if limit <= 0 {
		limit = 200
	}
	_, rawVer := s.BotMessageVersion(botID)
	ver := rawVer + 1
	key := msgListCacheKey{botID: botID, limit: limit}
	s.msgCacheMu.RLock()
	ent, ok := s.msgListCache[key]
	s.msgCacheMu.RUnlock()
	if ok && ent.ver == ver {
		return cloneChatMessages(ent.msgs), ent.hasMoreBefore, nil
	}
	rows, err := s.reader().Query(
		`
		SELECT `+messageSelectCols+`
		FROM messages
		WHERE bot_id = ? AND role != 'internal'
		ORDER BY created_at DESC, id DESC
		LIMIT ?
	`,
		botID, limit+1,
	)
	if err != nil {
		return nil, false, err
	}
	defer rows.Close()
	out := make([]ChatMessage, 0, min(limit, 256))
	hasMoreBefore := false
	for rows.Next() {
		m, err := scanMessageRow(rows)
		if err != nil {
			return nil, false, err
		}
		if len(out) == limit {
			hasMoreBefore = true
			break
		}
		out = append(out, m)
	}
	if err := rows.Err(); err != nil {
		return nil, false, err
	}
	reverseChatMessages(out)
	out = reorderRotationDividers(out)
	if _, verAfter := s.BotMessageVersion(botID); verAfter+1 == ver {
		cached := cloneChatMessages(out)
		s.msgCacheMu.Lock()
		if _, verLock := s.BotMessageVersion(botID); verLock+1 == ver {
			if s.msgListCache == nil || len(s.msgListCache) >= 64 {
				s.msgListCache = make(map[msgListCacheKey]msgListCacheEntry, 16)
			}
			s.msgListCache[key] = msgListCacheEntry{ver: ver, msgs: cached, hasMoreBefore: hasMoreBefore}
		}
		s.msgCacheMu.Unlock()
	}
	return out, hasMoreBefore, nil
}

func (s *Store) ListMessages(botID string, limit int) (retMsgs []ChatMessage, retErr error) {
	t0 := time.Now()
	defer func() {
		s.observeSQLiteOp("list_messages", false, t0, retErr)
	}()
	msgs, _, err := s.listLatestMessagesWithMore(botID, limit)
	return msgs, err
}

func (s *Store) lookupVisibleMessageAnchor(botID, msgUID string) (int64, string, bool, error) {
	var rowID int64
	var createdAt string
	err := s.reader().QueryRow(`
		SELECT id, created_at
		FROM messages
		WHERE bot_id = ? AND msg_uid = ? AND role != 'internal'
		LIMIT 1
	`, botID, msgUID).Scan(&rowID, &createdAt)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, "", false, nil
	}
	if err != nil {
		return 0, "", false, err
	}
	return rowID, createdAt, true, nil
}

func (s *Store) lookupVisibleMessageAnchorFull(botID, msgUID string) (int64, ChatMessage, bool, error) {
	row := s.reader().QueryRow(`
		SELECT id, `+messageSelectCols+`
		FROM messages
		WHERE bot_id = ? AND msg_uid = ? AND role != 'internal'
		LIMIT 1
	`, botID, msgUID)
	var rowID int64
	var m ChatMessage
	var mediaJSON, stageJSON, cardJSON, nextStepsJSON, toolsJSON string
	var cacheHitRate float64
	var rotationJSON, replyToJSON, forwardedFromJSON, modelFallbackJSON, noticeJSON string
	var steeredInt int
	var coldReason string
	err := row.Scan(&rowID, &m.ID, &m.SessionID, &m.BotID, &m.Turn, &m.Role, &m.From, &m.To, &m.Text, &mediaJSON, &stageJSON, &cardJSON, &nextStepsJSON, &toolsJSON, &m.DurationMs, &m.GenerationDurationMs, &m.CostUSD, &m.InputTokens, &m.OutputTokens, &m.CacheReadTokens, &m.CacheWriteTokens, &m.ContextTokens, &m.FirstStepContextTokens, &cacheHitRate, &rotationJSON, &replyToJSON, &forwardedFromJSON, &modelFallbackJSON, &noticeJSON, &m.ClientMsgID, &m.OriginHost, &steeredInt, &m.BotReadAt, &coldReason, &m.TaskID, &m.InterruptedReason, &m.CreatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, ChatMessage{}, false, nil
	}
	if err != nil {
		return 0, ChatMessage{}, false, err
	}
	m.Steered = steeredInt != 0
	m.ColdReason = ColdReason(coldReason)
	m.InterruptedReason = strings.TrimSpace(m.InterruptedReason)
	m.Interrupted = m.InterruptedReason != ""
	m.Media = decodeMediaJSON(mediaJSON)
	m.Stage = decodeStageJSON(stageJSON)
	m.Card = decodeCardJSON(cardJSON)
	m.NextSteps = decodeNextStepsJSON(nextStepsJSON)
	if m.Tools = decodeToolsJSON(toolsJSON); cacheHitRate >= 0 {
		v := cacheHitRate
		m.CacheHitRate = &v
	}
	m.Rotation = decodeRotationJSON(rotationJSON)
	m.ReplyTo = decodeReplyToJSON(replyToJSON)
	m.ForwardedFrom = decodeForwardedFromJSON(forwardedFromJSON)
	m.ModelFallback = decodeModelFallbackJSON(modelFallbackJSON)
	m.Notice = decodeLocalizedNoticeJSON(noticeJSON)
	return rowID, m, true, nil
}

func fillPageEdges(res *MessagePageResult) {
	if res.Messages == nil {
		res.Messages = []ChatMessage{}
	}
	if n := len(res.Messages); n > 0 {
		res.OldestID = res.Messages[0].ID
		res.NewestID = res.Messages[n-1].ID
	}
}

func (s *Store) ListMessagesPage(botID string, opts MessagePageOptions) (retRes MessagePageResult, retErr error) {
	t0 := time.Now()
	defer func() {
		s.observeSQLiteOp("list_messages_page", false, t0, retErr)
	}()
	if s == nil || s.reader() == nil {
		return MessagePageResult{Messages: []ChatMessage{}}, nil
	}
	aroundID := strings.TrimSpace(opts.AroundID)
	beforeID := strings.TrimSpace(opts.BeforeID)
	afterID := strings.TrimSpace(opts.AfterID)
	direction := strings.ToLower(strings.TrimSpace(opts.Direction))

	// Mode 4: Around anchor context window.
	if aroundID != "" {
		before := opts.Before
		if before <= 0 {
			before = defaultAroundWindowHalf
		}
		after := opts.After
		if after <= 0 {
			after = defaultAroundWindowHalf
		}
		if before > maxMessagePageLimit-1 {
			before = maxMessagePageLimit - 1
		}
		if before+after > maxMessagePageLimit-1 {
			after = max(0, maxMessagePageLimit-1-before)
		}
		anchorID, anchorMsg, found, err := s.lookupVisibleMessageAnchorFull(botID, aroundID)
		if err != nil {
			return MessagePageResult{}, err
		}
		if !found {
			f := false
			return MessagePageResult{Messages: []ChatMessage{}, AnchorFound: &f}, nil
		}
		older := make([]ChatMessage, 0, min(before, 128))
		hasMoreBefore := false
		if before > 0 {
			rows, err := s.reader().Query(`
				SELECT `+messageSelectCols+`
				FROM messages
				WHERE bot_id = ? AND role != 'internal'
				  AND (created_at, id) < (?, ?)
				ORDER BY created_at DESC, id DESC
				LIMIT ?
			`, botID, anchorMsg.CreatedAt, anchorID, before+1)
			if err != nil {
				return MessagePageResult{}, err
			}
			for rows.Next() {
				m, err := scanMessageRow(rows)
				if err != nil {
					_ = rows.Close()
					return MessagePageResult{}, err
				}
				if len(older) == before {
					hasMoreBefore = true
					break
				}
				older = append(older, m)
			}
			if err := rows.Err(); err != nil {
				_ = rows.Close()
				return MessagePageResult{}, err
			}
			_ = rows.Close()
			reverseChatMessages(older)
		}
		newer := make([]ChatMessage, 0, min(after, 128))
		hasMoreAfter := false
		if after > 0 {
			rows, err := s.reader().Query(`
				SELECT `+messageSelectCols+`
				FROM messages
				WHERE bot_id = ? AND role != 'internal'
				  AND (created_at, id) > (?, ?)
				ORDER BY created_at ASC, id ASC
				LIMIT ?
			`, botID, anchorMsg.CreatedAt, anchorID, after+1)
			if err != nil {
				return MessagePageResult{}, err
			}
			for rows.Next() {
				m, err := scanMessageRow(rows)
				if err != nil {
					_ = rows.Close()
					return MessagePageResult{}, err
				}
				if len(newer) == after {
					hasMoreAfter = true
					break
				}
				newer = append(newer, m)
			}
			if err := rows.Err(); err != nil {
				_ = rows.Close()
				return MessagePageResult{}, err
			}
			_ = rows.Close()
		}
		combined := make([]ChatMessage, 0, len(older)+1+len(newer))
		combined = append(combined, older...)
		combined = append(combined, anchorMsg)
		combined = append(combined, newer...)
		combined = reorderRotationDividers(combined)
		t := true
		res := MessagePageResult{
			Messages:      combined,
			HasMoreBefore: hasMoreBefore,
			HasMoreAfter:  hasMoreAfter,
			AnchorFound:   &t,
		}
		fillPageEdges(&res)
		return res, nil
	}

	// Mode 2: Load older messages before cursor.
	if beforeID != "" {
		limit := opts.Limit
		if limit <= 0 {
			limit = defaultMessagePageLimit
		}
		limit = min(limit, maxMessagePageLimit)
		anchorID, anchorTS, found, err := s.lookupVisibleMessageAnchor(botID, beforeID)
		if err != nil {
			return MessagePageResult{}, err
		}
		if !found {
			f := false
			return MessagePageResult{Messages: []ChatMessage{}, AnchorFound: &f}, nil
		}
		rows, err := s.reader().Query(`
			SELECT `+messageSelectCols+`
			FROM messages
			WHERE bot_id = ? AND role != 'internal'
			  AND (created_at, id) < (?, ?)
			ORDER BY created_at DESC, id DESC
			LIMIT ?
		`, botID, anchorTS, anchorID, limit+1)
		if err != nil {
			return MessagePageResult{}, err
		}
		defer rows.Close()
		out := make([]ChatMessage, 0, min(limit, 256))
		hasMoreBefore := false
		for rows.Next() {
			m, err := scanMessageRow(rows)
			if err != nil {
				return MessagePageResult{}, err
			}
			if len(out) == limit {
				hasMoreBefore = true
				break
			}
			out = append(out, m)
		}
		if err := rows.Err(); err != nil {
			return MessagePageResult{}, err
		}
		reverseChatMessages(out)
		out = reorderRotationDividers(out)
		t := true
		res := MessagePageResult{
			Messages:      out,
			HasMoreBefore: hasMoreBefore,
			HasMoreAfter:  true,
			AnchorFound:   &t,
		}
		fillPageEdges(&res)
		return res, nil
	}

	// Mode 3: Load newer messages after cursor.
	if afterID != "" && direction == "after" {
		limit := opts.Limit
		if limit <= 0 {
			limit = defaultMessagePageLimit
		}
		limit = min(limit, maxMessagePageLimit)
		anchorID, anchorTS, found, err := s.lookupVisibleMessageAnchor(botID, afterID)
		if err != nil {
			return MessagePageResult{}, err
		}
		if !found {
			f := false
			return MessagePageResult{Messages: []ChatMessage{}, AnchorFound: &f}, nil
		}
		rows, err := s.reader().Query(`
			SELECT `+messageSelectCols+`
			FROM messages
			WHERE bot_id = ? AND role != 'internal'
			  AND (created_at, id) > (?, ?)
			ORDER BY created_at ASC, id ASC
			LIMIT ?
		`, botID, anchorTS, anchorID, limit+1)
		if err != nil {
			return MessagePageResult{}, err
		}
		defer rows.Close()
		out := make([]ChatMessage, 0, min(limit, 256))
		hasMoreAfter := false
		for rows.Next() {
			m, err := scanMessageRow(rows)
			if err != nil {
				return MessagePageResult{}, err
			}
			if len(out) == limit {
				hasMoreAfter = true
				break
			}
			out = append(out, m)
		}
		if err := rows.Err(); err != nil {
			return MessagePageResult{}, err
		}
		out = reorderRotationDividers(out)
		t := true
		res := MessagePageResult{
			Messages:      out,
			HasMoreBefore: true,
			HasMoreAfter:  hasMoreAfter,
			AnchorFound:   &t,
		}
		fillPageEdges(&res)
		return res, nil
	}

	// Mode 1: Default latest window.
	limit := opts.Limit
	if limit <= 0 {
		limit = 200
	}
	msgs, hasMoreBefore, err := s.listLatestMessagesWithMore(botID, limit)
	if err != nil {
		return MessagePageResult{}, err
	}
	res := MessagePageResult{
		Messages:      msgs,
		HasMoreBefore: hasMoreBefore,
		HasMoreAfter:  false,
	}
	fillPageEdges(&res)
	return res, nil
}
func reorderRotationDividers(msgs []ChatMessage) []ChatMessage {
	for i := 0; i < len(msgs); i++ {
		m := msgs[i]
		if m.Role != "context_rotation" || m.SessionID == "" || m.Turn != 0 {
			continue
		}
		target := i
		for j := 0; j < i; j++ {
			if msgs[j].SessionID == m.SessionID && msgs[j].Role != "context_rotation" {
				target = j
				break
			}
		}
		if target < i {
			copy(msgs[target+1:i+1], msgs[target:i])
			msgs[target] = m
		}
	}
	return msgs
}
func (s *Store) ListCollabMessages(botID, peerID string, limit int) ([]ChatMessage, error) {
	if limit <= 0 {
		limit = 200
	}
	peerTag := "bot:" + peerID
	rows, err := s.reader().Query(
		`
		SELECT `+messageSelectCols+`
		FROM messages
		WHERE id IN (
			SELECT id FROM (
				SELECT id FROM messages
				WHERE bot_id = ? AND role IN ('bot_out', 'bot_in') AND sender = ?
				ORDER BY created_at DESC, id DESC
				LIMIT ?
			)
			UNION
			SELECT id FROM (
				SELECT id FROM messages
				WHERE bot_id = ? AND role IN ('bot_out', 'bot_in') AND recipient = ?
				ORDER BY created_at DESC, id DESC
				LIMIT ?
			)
		)
		ORDER BY created_at DESC, id DESC
		LIMIT ?
	`,
		botID, peerTag, limit, botID, peerTag, limit, limit,
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]ChatMessage, 0, min(limit, 256))
	for rows.Next() {
		m, err := scanMessageRow(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, m)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	reverseChatMessages(out)
	return out, nil
}
