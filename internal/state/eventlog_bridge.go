package state

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"

	"bot-hub/internal/eventlog"
)

const (
	// EventKindMsgAppended is the canonical eventlog kind for persisted chat messages.
	EventKindMsgAppended = "msg.appended"

	// EventKindTaskEvent is the canonical eventlog kind for durable task lifecycle events.
	EventKindTaskEvent = "task.event"

	EventKindMediaBlob = "media.blob"

	eventLogDBFilename    = "eventlog.db"
	eventLogKeyFilename   = "eventlog-peer.key"
	taskEventMetaPrefix   = "eventlog_task_ev:"
	mediaBlobMetaPrefix   = "eventlog_media_blob:"
	maxEventLogMediaBytes = 50 << 20
)

var validEventLogMediaIDRe = regexp.MustCompile(`^med_[0-9]+_[a-f0-9]+(\.[a-z0-9]{1,12})?$`)

func IsSafeMediaBlobID(id string) bool {
	if id == "" || strings.TrimSpace(id) != id {
		return false
	}
	if strings.ContainsAny(id, `/\`) || strings.Contains(id, "..") {
		return false
	}
	if filepath.Base(id) != id {
		return false
	}
	return validEventLogMediaIDRe.MatchString(id)
}

func MediaStreamID(mediaID string) string {
	return "media:" + strings.TrimSpace(mediaID)
}

// MessageStreamID returns the canonical eventlog stream ID for a bot's message timeline.
func MessageStreamID(botID string) string {
	return "msg:" + strings.TrimSpace(botID)
}

// TaskStreamID returns the canonical eventlog stream ID for a task's event stream.
func TaskStreamID(taskID string) string {
	return "task:" + strings.TrimSpace(taskID)
}

// EventLogOption configures Store.OpenEventLog.
type EventLogOption func(*eventLogBridgeConfig)

type eventLogBridgeConfig struct {
	dbPath     string
	privKey    ed25519.PrivateKey
	originHost string
	logOpts    []eventlog.Option
}

// WithEventLogPrivateKey binds the event log to an existing Ed25519 peer identity.
func WithEventLogPrivateKey(priv ed25519.PrivateKey) EventLogOption {
	return func(c *eventLogBridgeConfig) {
		c.privKey = priv
	}
}

// WithEventLogOriginHost overrides the OriginHost recorded on locally emitted events.
func WithEventLogOriginHost(host string) EventLogOption {
	return func(c *eventLogBridgeConfig) {
		c.originHost = strings.TrimSpace(host)
	}
}

// WithEventLogDBPath overrides the SQLite file path for the attached event log.
func WithEventLogDBPath(path string) EventLogOption {
	return func(c *eventLogBridgeConfig) {
		c.dbPath = strings.TrimSpace(path)
	}
}

// WithEventLogOptions forwards low-level options to eventlog.Open.
func WithEventLogOptions(opts ...eventlog.Option) EventLogOption {
	return func(c *eventLogBridgeConfig) {
		c.logOpts = append(c.logOpts, opts...)
	}
}

// EventLogBridge attaches a signed local-first *eventlog.Log alongside *state.Store,
// bridging msg.appended and task.event records with OriginHost preservation.
type EventLogBridge struct {
	store      *Store
	log        *eventlog.Log
	originHost string
}

func NewEventLogBridge(store *Store, log *eventlog.Log, originHost string) *EventLogBridge {
	host := strings.TrimSpace(originHost)
	if host == "" && store != nil {
		host = store.GetOrCreateHostID("")
	}
	return &EventLogBridge{
		store:      store,
		log:        log,
		originHost: host,
	}
}

// OpenEventLog opens (or creates) an *eventlog.Log co-located in the Store's state
// directory (or in memory for ":memory:" stores) and returns an EventLogBridge.
func (s *Store) OpenEventLog(opts ...EventLogOption) (*EventLogBridge, error) {
	if s == nil || s.db == nil {
		return nil, errors.New("state store unavailable")
	}

	var cfg eventLogBridgeConfig
	for _, opt := range opts {
		if opt != nil {
			opt(&cfg)
		}
	}

	dbPath := cfg.dbPath
	var stateDir string
	if s.dbPath != "" && s.dbPath != ":memory:" {
		stateDir = filepath.Dir(s.dbPath)
		if dbPath == "" {
			dbPath = filepath.Join(stateDir, eventLogDBFilename)
		}
	} else if dbPath == "" {
		dbPath = ":memory:"
	}

	privKey := cfg.privKey
	if len(privKey) == 0 {
		var err error
		if stateDir != "" {
			privKey, err = loadOrCreateEventLogKey(filepath.Join(stateDir, eventLogKeyFilename))
		} else {
			_, privKey, err = ed25519.GenerateKey(rand.Reader)
		}
		if err != nil {
			return nil, fmt.Errorf("init eventlog identity key: %w", err)
		}
	}

	log, err := eventlog.Open(dbPath, privKey, cfg.logOpts...)
	if err != nil {
		return nil, fmt.Errorf("open eventlog: %w", err)
	}

	originHost := cfg.originHost
	if originHost == "" {
		originHost = s.GetOrCreateHostID("")
	}

	return &EventLogBridge{
		store:      s,
		log:        log,
		originHost: originHost,
	}, nil
}

func loadOrCreateEventLogKey(path string) (ed25519.PrivateKey, error) {
	if priv, err := loadExistingEventLogKey(path); err == nil {
		return priv, nil
	} else if !os.IsNotExist(err) {
		return nil, err
	}

	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return nil, err
	}
	_, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		return nil, err
	}
	seedHex := hex.EncodeToString(priv.Seed()) + "\n"

	tmpFile, err := os.CreateTemp(filepath.Dir(path), ".eventlog-key-*")
	if err != nil {
		return nil, err
	}
	tmpPath := tmpFile.Name()
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.Remove(tmpPath)
		}
	}()
	if err := tmpFile.Chmod(0o600); err != nil {
		_ = tmpFile.Close()
		return nil, err
	}
	if _, err := tmpFile.WriteString(seedHex); err != nil {
		_ = tmpFile.Close()
		return nil, err
	}
	if err := tmpFile.Sync(); err != nil {
		_ = tmpFile.Close()
		return nil, err
	}
	if err := tmpFile.Close(); err != nil {
		return nil, err
	}
	if err := os.Link(tmpPath, path); err != nil {
		if os.IsExist(err) {
			return loadExistingEventLogKey(path)
		}
		if rerr := os.Rename(tmpPath, path); rerr != nil {
			return nil, rerr
		}
		cleanup = false
		return priv, nil
	}
	return priv, nil
}

func loadExistingEventLogKey(path string) (ed25519.PrivateKey, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	seedHex := strings.TrimSpace(string(raw))
	seed, decErr := hex.DecodeString(seedHex)
	if decErr == nil && len(seed) == ed25519.SeedSize {
		return ed25519.NewKeyFromSeed(seed), nil
	}
	if len(raw) == ed25519.SeedSize {
		return ed25519.NewKeyFromSeed(raw), nil
	}
	return nil, fmt.Errorf("corrupt eventlog identity key at %s", path)
}

// Log returns the underlying signed causal event log.
func (b *EventLogBridge) Log() *eventlog.Log {
	if b == nil {
		return nil
	}
	return b.log
}

// Store returns the bridged SQLite state store.
func (b *EventLogBridge) Store() *Store {
	if b == nil {
		return nil
	}
	return b.store
}

// OriginHost returns the local host identifier attached to emitted events.
func (b *EventLogBridge) OriginHost() string {
	if b == nil {
		return ""
	}
	return b.originHost
}

// Close closes the attached *eventlog.Log without closing the underlying *state.Store.
func (b *EventLogBridge) Close() error {
	if b == nil || b.log == nil {
		return nil
	}
	return b.log.Close()
}

// RecordMessage appends a signed msg.appended event to the event log while
// preserving msg.OriginHost (defaulting to the bridge's local OriginHost).
func (b *EventLogBridge) RecordMessage(ctx context.Context, msg ChatMessage) (eventlog.Event, error) {
	if b == nil || b.log == nil {
		return eventlog.Event{}, errors.New("eventlog bridge unavailable")
	}
	if strings.TrimSpace(msg.ID) == "" {
		return eventlog.Event{}, errors.New("message id is required")
	}
	if strings.TrimSpace(msg.BotID) == "" {
		return eventlog.Event{}, errors.New("message botId is required")
	}
	if strings.TrimSpace(msg.OriginHost) == "" {
		msg.OriginHost = b.originHost
	}
	if strings.TrimSpace(msg.CreatedAt) == "" {
		msg.CreatedAt = formatFixedUTC(time.Now())
	} else {
		msg.CreatedAt = NormalizeTimestampUTC(msg.CreatedAt)
	}

	msgJSON, err := json.Marshal(msg)
	if err != nil {
		return eventlog.Event{}, fmt.Errorf("marshal chat message: %w", err)
	}
	payload, err := eventlog.EncodeEntityPayload(eventlog.EntityPayload{
		EntityID:   msg.ID,
		OriginHost: msg.OriginHost,
		Data:       msgJSON,
	})
	if err != nil {
		return eventlog.Event{}, fmt.Errorf("encode message event payload: %w", err)
	}
	return b.log.AppendLocal(ctx, MessageStreamID(msg.BotID), EventKindMsgAppended, payload)
}

// AppendAndRecordMessage persists msg to state.Store and records a signed
// msg.appended event in the co-located event log with OriginHost preserved.
func (b *EventLogBridge) AppendAndRecordMessage(ctx context.Context, msg ChatMessage) (ChatMessage, eventlog.Event, error) {
	if b == nil || b.store == nil || b.log == nil {
		return msg, eventlog.Event{}, errors.New("eventlog bridge unavailable")
	}
	if strings.TrimSpace(msg.OriginHost) == "" {
		msg.OriginHost = b.originHost
	}
	saved, err := b.store.AppendMessage(msg)
	if err != nil {
		return msg, eventlog.Event{}, err
	}
	ev, err := b.RecordMessage(ctx, saved)
	if err != nil {
		return saved, eventlog.Event{}, err
	}
	return saved, ev, nil
}

// ReplayMessagesResult summarizes replaying msg.appended events into state.Store.
type ReplayMessagesResult struct {
	EventsRead  int
	Imported    int
	Inserted    []ChatMessage
	Updated     []ChatMessage
	TouchedBots []string
	LastHLC     eventlog.HLC
}

// ReplayMessages reads msg.appended events in strict HLC order (for a single botID,
// or across all bots when botID is empty) and idempotently imports them into
// state.Store while preserving OriginHost.
func (b *EventLogBridge) ReplayMessages(ctx context.Context, botID string, afterHLC eventlog.HLC, limit int) (ReplayMessagesResult, error) {
	if b == nil || b.store == nil || b.log == nil {
		return ReplayMessagesResult{}, errors.New("eventlog bridge unavailable")
	}
	var (
		events []eventlog.Event
		err    error
	)
	if strings.TrimSpace(botID) != "" {
		events, err = b.log.QueryStream(ctx, MessageStreamID(botID), afterHLC, limit)
	} else {
		events, err = b.log.QueryAll(ctx, afterHLC, limit)
	}
	if err != nil {
		return ReplayMessagesResult{}, err
	}
	return b.ReplayMessageEvents(events)
}

func (b *EventLogBridge) ReplayMessageEvents(events []eventlog.Event) (ReplayMessagesResult, error) {
	if b == nil || b.store == nil {
		return ReplayMessagesResult{}, errors.New("eventlog bridge unavailable")
	}
	var (
		res  ReplayMessagesResult
		rows []SyncMessageRow
	)
	for _, ev := range events {
		if res.LastHLC.IsZero() || ev.HLC.Compare(res.LastHLC) > 0 {
			res.LastHLC = ev.HLC
		}
		if ev.Kind != EventKindMsgAppended {
			continue
		}
		res.EventsRead++

		ep, err := eventlog.DecodeEntityPayload(ev.Payload)
		if err != nil {
			return res, fmt.Errorf("decode msg.appended payload %s: %w", ev.IDHex(), err)
		}
		var msg ChatMessage
		if err := json.Unmarshal(ep.Data, &msg); err != nil {
			return res, fmt.Errorf("unmarshal chat message %s: %w", ev.IDHex(), err)
		}
		if strings.TrimSpace(msg.ID) == "" {
			msg.ID = ep.EntityID
		}
		originHost := strings.TrimSpace(msg.OriginHost)
		if originHost == "" {
			originHost = strings.TrimSpace(ep.OriginHost)
		}
		if originHost == "" {
			originHost = hex.EncodeToString(ev.AuthorPeer[:8])
		}
		msg.OriginHost = originHost

		rows = append(rows, chatMessageToSyncRow(msg))
	}

	if len(rows) > 0 {
		impRes, err := b.store.ImportMessagesDetailed(rows)
		if err != nil {
			return res, err
		}
		res.Imported = impRes.Affected
		res.Inserted = impRes.Inserted
		res.Updated = impRes.Updated
		res.TouchedBots = impRes.TouchedBots
	}
	return res, nil
}

func chatMessageToSyncRow(msg ChatMessage) SyncMessageRow {
	mediaJSON := "[]"
	if len(msg.Media) > 0 {
		if raw, err := json.Marshal(msg.Media); err == nil {
			mediaJSON = string(raw)
		}
	}
	stageJSON := ""
	if msg.Stage != nil {
		if raw, err := json.Marshal(msg.Stage); err == nil {
			stageJSON = string(raw)
		}
	}
	cardJSON := ""
	if msg.Card != nil {
		if raw, err := json.Marshal(msg.Card); err == nil {
			cardJSON = string(raw)
		}
	}
	toolsJSON := "[]"
	if len(msg.Tools) > 0 {
		if raw, err := json.Marshal(msg.Tools); err == nil {
			toolsJSON = string(raw)
		}
	}
	rotationJSON := ""
	if msg.Rotation != nil {
		if raw, err := json.Marshal(msg.Rotation); err == nil {
			rotationJSON = string(raw)
		}
	}
	replyToJSON := ""
	if msg.ReplyTo != nil && strings.TrimSpace(msg.ReplyTo.MessageID) != "" {
		if raw, err := json.Marshal(msg.ReplyTo); err == nil {
			replyToJSON = string(raw)
		}
	}
	cacheHitRate := -1.0
	if msg.CacheHitRate != nil {
		cacheHitRate = *msg.CacheHitRate
	}
	return SyncMessageRow{
		MsgUID:                 msg.ID,
		SessionID:              msg.SessionID,
		BotID:                  msg.BotID,
		Turn:                   msg.Turn,
		Role:                   msg.Role,
		Sender:                 msg.From,
		Recipient:              msg.To,
		Text:                   msg.Text,
		MediaJSON:              mediaJSON,
		StageJSON:              stageJSON,
		CardJSON:               cardJSON,
		ToolsJSON:              toolsJSON,
		DurationMs:             msg.DurationMs,
		CostUSD:                msg.CostUSD,
		InputTokens:            msg.InputTokens,
		OutputTokens:           msg.OutputTokens,
		CacheReadTokens:        msg.CacheReadTokens,
		CacheWriteTokens:       msg.CacheWriteTokens,
		ContextTokens:          msg.ContextTokens,
		FirstStepContextTokens: msg.FirstStepContextTokens,
		CacheHitRate:           cacheHitRate,
		RotationJSON:           rotationJSON,
		ReplyToJSON:            replyToJSON,
		ClientMsgID:            msg.ClientMsgID,
		OriginHost:             msg.OriginHost,
		CreatedAt:              NormalizeTimestampUTC(msg.CreatedAt),
	}
}

// TaskEventRecord is the portable payload stored inside task.event log entries.
type TaskEventRecord struct {
	TaskID     string `json:"taskId"`
	BotID      string `json:"botId"`
	EventType  string `json:"eventType"`
	Payload    any    `json:"payload,omitempty"`
	OriginHost string `json:"originHost,omitempty"`
	CreatedAt  string `json:"createdAt"`
}

// ReplayedTaskEvent exposes a replayed task.event together with its causal identity.
type ReplayedTaskEvent struct {
	EventID    [32]byte
	HLC        eventlog.HLC
	AuthorPeer [32]byte
	OriginHost string
	Record     TaskEventRecord
	Inserted   bool
}

// ReplayTaskEventsResult summarizes replaying task.event entries into state.Store.
type ReplayTaskEventsResult struct {
	EventsRead int
	Imported   int
	LastHLC    eventlog.HLC
	Events     []ReplayedTaskEvent
}

// RecordTaskEvent appends a signed task.event record to the event log while
// preserving originHost (defaulting to the bridge's local OriginHost).
func (b *EventLogBridge) RecordTaskEvent(ctx context.Context, ev BotTaskEvent, originHost string) (eventlog.Event, error) {
	if b == nil || b.log == nil {
		return eventlog.Event{}, errors.New("eventlog bridge unavailable")
	}
	taskID := strings.TrimSpace(ev.TaskID)
	eventType := strings.TrimSpace(ev.EventType)
	if taskID == "" || eventType == "" {
		return eventlog.Event{}, errors.New("taskId and eventType are required")
	}
	originHost = strings.TrimSpace(originHost)
	if originHost == "" {
		originHost = b.originHost
	}
	createdAt := NormalizeTimestampUTC(ev.CreatedAt)
	if createdAt == "" {
		createdAt = formatFixedUTC(time.Now())
	}

	rec := TaskEventRecord{
		TaskID:     taskID,
		BotID:      strings.TrimSpace(ev.BotID),
		EventType:  eventType,
		Payload:    ev.Payload,
		OriginHost: originHost,
		CreatedAt:  createdAt,
	}
	recJSON, err := json.Marshal(rec)
	if err != nil {
		return eventlog.Event{}, fmt.Errorf("marshal task event: %w", err)
	}
	payload, err := eventlog.EncodeEntityPayload(eventlog.EntityPayload{
		EntityID:   taskID,
		OriginHost: originHost,
		Data:       recJSON,
	})
	if err != nil {
		return eventlog.Event{}, fmt.Errorf("encode task event payload: %w", err)
	}
	return b.log.AppendLocal(ctx, TaskStreamID(taskID), EventKindTaskEvent, payload)
}

// AppendAndRecordTaskEvent persists a task event to state.Store, appends a
// corresponding signed task.event to the co-located event log, and marks the
// local dedup marker so subsequent ReplayTaskEvents calls never duplicate it.
func (b *EventLogBridge) AppendAndRecordTaskEvent(ctx context.Context, taskID, botID, eventType string, payload any) (BotTaskEvent, eventlog.Event, error) {
	if b == nil || b.store == nil || b.log == nil {
		return BotTaskEvent{}, eventlog.Event{}, errors.New("eventlog bridge unavailable")
	}
	saved, err := b.store.AppendBotTaskEvent(taskID, botID, eventType, payload)
	if err != nil {
		return BotTaskEvent{}, eventlog.Event{}, err
	}
	ev, err := b.RecordTaskEvent(ctx, saved, b.originHost)
	if err != nil {
		return saved, eventlog.Event{}, err
	}
	if _, err := b.store.db.ExecContext(ctx, `INSERT OR IGNORE INTO meta(key, value) VALUES (?, ?)`, taskEventMetaPrefix+ev.IDHex(), b.originHost); err != nil {
		return saved, ev, fmt.Errorf("record task event dedup marker: %w", err)
	}
	return saved, ev, nil
}

// ReplayTaskEvents reads task.event records in strict HLC order (for a single taskID,
// or across all tasks when taskID is empty) and idempotently imports each event
// into bot_task_events while preserving OriginHost.
func (b *EventLogBridge) ReplayTaskEvents(ctx context.Context, taskID string, afterHLC eventlog.HLC, limit int) (ReplayTaskEventsResult, error) {
	if b == nil || b.store == nil || b.log == nil {
		return ReplayTaskEventsResult{}, errors.New("eventlog bridge unavailable")
	}
	var (
		events []eventlog.Event
		err    error
	)
	if strings.TrimSpace(taskID) != "" {
		events, err = b.log.QueryStream(ctx, TaskStreamID(taskID), afterHLC, limit)
	} else {
		events, err = b.log.QueryAll(ctx, afterHLC, limit)
	}
	if err != nil {
		return ReplayTaskEventsResult{}, err
	}
	return b.ReplayTaskEventSlice(ctx, events)
}

func (b *EventLogBridge) ReplayTaskEventSlice(ctx context.Context, events []eventlog.Event) (ReplayTaskEventsResult, error) {
	if b == nil || b.store == nil {
		return ReplayTaskEventsResult{}, errors.New("eventlog bridge unavailable")
	}
	var res ReplayTaskEventsResult
	if len(events) == 0 {
		return res, nil
	}

	var taskEvs []eventlog.Event
	for _, ev := range events {
		if res.LastHLC.IsZero() || ev.HLC.Compare(res.LastHLC) > 0 {
			res.LastHLC = ev.HLC
		}
		if ev.Kind == EventKindTaskEvent {
			taskEvs = append(taskEvs, ev)
		}
	}
	if len(taskEvs) == 0 {
		return res, nil
	}

	tx, err := b.store.db.BeginTx(ctx, nil)
	if err != nil {
		return res, err
	}
	defer func() { _ = tx.Rollback() }()

	metaStmt, err := tx.PrepareContext(ctx, `INSERT OR IGNORE INTO meta(key, value) VALUES (?, ?)`)
	if err != nil {
		return res, err
	}
	defer metaStmt.Close()

	evStmt, err := tx.PrepareContext(ctx, `
		INSERT INTO bot_task_events(task_id, bot_id, event_type, payload_json, created_at)
		VALUES (?, ?, ?, ?, ?)
	`)
	if err != nil {
		return res, err
	}
	defer evStmt.Close()

	for _, ev := range taskEvs {
		res.EventsRead++

		ep, err := eventlog.DecodeEntityPayload(ev.Payload)
		if err != nil {
			return res, fmt.Errorf("decode task.event payload %s: %w", ev.IDHex(), err)
		}
		var rec TaskEventRecord
		if err := json.Unmarshal(ep.Data, &rec); err != nil {
			return res, fmt.Errorf("unmarshal task event %s: %w", ev.IDHex(), err)
		}
		if strings.TrimSpace(rec.TaskID) == "" {
			rec.TaskID = ep.EntityID
		}
		originHost := strings.TrimSpace(rec.OriginHost)
		if originHost == "" {
			originHost = strings.TrimSpace(ep.OriginHost)
		}
		if originHost == "" {
			originHost = hex.EncodeToString(ev.AuthorPeer[:8])
		}
		rec.OriginHost = originHost
		if strings.TrimSpace(rec.CreatedAt) == "" {
			rec.CreatedAt = formatFixedUTC(time.UnixMilli(ev.HLC.PhysicalMs))
		} else {
			rec.CreatedAt = NormalizeTimestampUTC(rec.CreatedAt)
		}

		dedupKey := taskEventMetaPrefix + ev.IDHex()
		mres, err := metaStmt.ExecContext(ctx, dedupKey, originHost)
		if err != nil {
			return res, err
		}
		inserted := false
		if n, _ := mres.RowsAffected(); n > 0 {
			payloadJSON := marshalTaskEventPayloadWithOrigin(rec.Payload, originHost)
			if _, err := evStmt.ExecContext(ctx, rec.TaskID, rec.BotID, rec.EventType, payloadJSON, rec.CreatedAt); err != nil {
				return res, err
			}
			res.Imported++
			inserted = true
		}

		res.Events = append(res.Events, ReplayedTaskEvent{
			EventID:    ev.ID,
			HLC:        ev.HLC,
			AuthorPeer: ev.AuthorPeer,
			OriginHost: originHost,
			Record:     rec,
			Inserted:   inserted,
		})
	}

	if err := tx.Commit(); err != nil {
		return res, err
	}
	return res, nil
}

func marshalTaskEventPayloadWithOrigin(payload any, originHost string) string {
	if payload == nil {
		if originHost == "" {
			return "{}"
		}
		if b, err := json.Marshal(map[string]any{"originHost": originHost}); err == nil {
			return string(b)
		}
		return "{}"
	}
	if m, ok := payload.(map[string]any); ok && originHost != "" {
		if _, has := m["originHost"]; !has {
			cp := make(map[string]any, len(m)+1)
			for k, v := range m {
				cp[k] = v
			}
			cp["originHost"] = originHost
			if b, err := json.Marshal(cp); err == nil {
				return string(b)
			}
		}
	}
	if b, err := json.Marshal(payload); err == nil {
		return string(b)
	}
	return "{}"
}

type MediaBlobRecord struct {
	MediaID    string `json:"mediaId"`
	BlobHash   string `json:"blobHash"`
	MimeType   string `json:"mimeType,omitempty"`
	Size       int64  `json:"size,omitempty"`
	OriginHost string `json:"originHost,omitempty"`
}

type ReplayMediaBlobsResult struct {
	EventsRead   int
	Materialized int
	Fetched      int
	Skipped      int
	Failed       int
	LastHLC      eventlog.HLC
}

func (b *EventLogBridge) RecordMediaBlob(ctx context.Context, mediaDir string, m MessageMedia) (eventlog.Event, bool, error) {
	if b == nil || b.store == nil || b.log == nil {
		return eventlog.Event{}, false, errors.New("eventlog bridge unavailable")
	}
	dir := strings.TrimSpace(mediaDir)
	if dir == "" {
		return eventlog.Event{}, false, errors.New("mediaDir is required")
	}
	if !IsSafeMediaBlobID(m.ID) {
		return eventlog.Event{}, false, fmt.Errorf("unsafe media id %q", m.ID)
	}

	target := filepath.Join(dir, m.ID)
	info, err := os.Lstat(target)
	if err != nil {
		if os.IsNotExist(err) {
			return eventlog.Event{}, false, nil
		}
		return eventlog.Event{}, false, err
	}
	if info.Mode()&os.ModeSymlink != 0 || info.IsDir() || !info.Mode().IsRegular() {
		return eventlog.Event{}, false, fmt.Errorf("unsafe media file %q", m.ID)
	}
	if info.Size() > maxEventLogMediaBytes {
		return eventlog.Event{}, false, nil
	}

	f, err := os.Open(target)
	if err != nil {
		if os.IsNotExist(err) {
			return eventlog.Event{}, false, nil
		}
		return eventlog.Event{}, false, err
	}
	ref, err := b.log.PutBlob(ctx, strings.TrimSpace(m.MimeType), f)
	_ = f.Close()
	if err != nil {
		return eventlog.Event{}, false, err
	}

	hashHex := ref.Hex()
	if strings.EqualFold(strings.TrimSpace(b.store.GetMeta(mediaBlobMetaPrefix+m.ID)), hashHex) {
		return eventlog.Event{}, false, nil
	}

	rec := MediaBlobRecord{
		MediaID:    m.ID,
		BlobHash:   hashHex,
		MimeType:   strings.TrimSpace(m.MimeType),
		Size:       ref.Size,
		OriginHost: b.originHost,
	}
	if rec.MimeType == "" {
		rec.MimeType = ref.Mime
	}
	recJSON, err := json.Marshal(rec)
	if err != nil {
		return eventlog.Event{}, false, fmt.Errorf("marshal media blob record: %w", err)
	}
	payload, err := eventlog.EncodeEntityPayload(eventlog.EntityPayload{
		EntityID:   m.ID,
		OriginHost: b.originHost,
		Data:       recJSON,
	})
	if err != nil {
		return eventlog.Event{}, false, fmt.Errorf("encode media blob payload: %w", err)
	}
	ev, err := b.log.AppendLocal(ctx, MediaStreamID(m.ID), EventKindMediaBlob, payload)
	if err != nil {
		return eventlog.Event{}, false, err
	}
	_ = b.store.SetMeta(mediaBlobMetaPrefix+m.ID, hashHex)
	return ev, true, nil
}

func (b *EventLogBridge) ReplayMediaBlobs(
	ctx context.Context,
	mediaDir string,
	afterHLC eventlog.HLC,
	limit int,
	fetchFn func(ctx context.Context, hash [32]byte) error,
) (ReplayMediaBlobsResult, error) {
	if b == nil || b.log == nil {
		return ReplayMediaBlobsResult{}, errors.New("eventlog bridge unavailable")
	}
	events, err := b.log.QueryAll(ctx, afterHLC, limit)
	if err != nil {
		return ReplayMediaBlobsResult{}, err
	}
	return b.ReplayMediaBlobEvents(ctx, mediaDir, events, fetchFn)
}

func (b *EventLogBridge) ReplayMediaBlobEvents(
	ctx context.Context,
	mediaDir string,
	events []eventlog.Event,
	fetchFn func(ctx context.Context, hash [32]byte) error,
) (ReplayMediaBlobsResult, error) {
	if b == nil || b.log == nil {
		return ReplayMediaBlobsResult{}, errors.New("eventlog bridge unavailable")
	}
	dir := strings.TrimSpace(mediaDir)
	if dir == "" {
		return ReplayMediaBlobsResult{}, errors.New("mediaDir is required")
	}
	if len(events) == 0 {
		return ReplayMediaBlobsResult{}, nil
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return ReplayMediaBlobsResult{}, err
	}

	type mediaJob struct {
		idx    int
		ev     eventlog.Event
		target string
		hash   [32]byte
	}
	type itemOutcome struct {
		hlc          eventlog.HLC
		skipped      bool
		materialized bool
		fetched      bool
		failed       bool
	}
	outcomes := make([]itemOutcome, len(events))
	var jobs []mediaJob
	var res ReplayMediaBlobsResult

	for i, ev := range events {
		outcomes[i].hlc = ev.HLC
		if ev.Kind != EventKindMediaBlob {
			continue
		}
		res.EventsRead++

		ep, err := eventlog.DecodeEntityPayload(ev.Payload)
		if err != nil {
			outcomes[i].skipped = true
			continue
		}
		var rec MediaBlobRecord
		if err := json.Unmarshal(ep.Data, &rec); err != nil {
			outcomes[i].skipped = true
			continue
		}
		if strings.TrimSpace(rec.MediaID) == "" {
			rec.MediaID = strings.TrimSpace(ep.EntityID)
		}
		if !IsSafeMediaBlobID(rec.MediaID) {
			outcomes[i].skipped = true
			continue
		}
		hash, err := eventlog.ParseBlobHash(rec.BlobHash)
		if err != nil {
			outcomes[i].skipped = true
			continue
		}
		target := filepath.Join(dir, rec.MediaID)
		if _, lerr := os.Lstat(target); lerr == nil {
			outcomes[i].skipped = true
			continue
		} else if !os.IsNotExist(lerr) {
			outcomes[i].failed = true
			continue
		}
		jobs = append(jobs, mediaJob{idx: i, ev: ev, target: target, hash: hash})
	}

	if len(jobs) > 0 {
		workers := 8
		if len(jobs) < workers {
			workers = len(jobs)
		}
		jobCh := make(chan mediaJob, len(jobs))
		for _, j := range jobs {
			jobCh <- j
		}
		close(jobCh)

		var wg sync.WaitGroup
		for w := 0; w < workers; w++ {
			wg.Add(1)
			go func() {
				defer wg.Done()
				for j := range jobCh {
					if ctx.Err() != nil {
						outcomes[j.idx].failed = true
						continue
					}
					rc, _, err := b.log.GetBlob(ctx, j.hash)
					fetched := false
					if errors.Is(err, eventlog.ErrBlobNotFound) && fetchFn != nil {
						if ferr := fetchFn(ctx, j.hash); ferr == nil {
							fetched = true
							rc, _, err = b.log.GetBlob(ctx, j.hash)
						} else {
							err = ferr
						}
					}
					if err != nil {
						outcomes[j.idx].failed = true
						continue
					}
					writeErr := writeMediaBlobAtomic(dir, j.target, rc)
					_ = rc.Close()
					if writeErr != nil {
						outcomes[j.idx].failed = true
						continue
					}
					outcomes[j.idx].fetched = fetched
					outcomes[j.idx].materialized = true
				}
			}()
		}
		wg.Wait()
		if ctx.Err() != nil {
			return res, ctx.Err()
		}
	}

	hadFailure := false
	for _, o := range outcomes {
		if o.skipped {
			res.Skipped++
		}
		if o.fetched {
			res.Fetched++
		}
		if o.materialized {
			res.Materialized++
		}
		if o.failed {
			res.Failed++
			hadFailure = true
			continue
		}
		if !hadFailure && (res.LastHLC.IsZero() || o.hlc.Compare(res.LastHLC) > 0) {
			res.LastHLC = o.hlc
		}
	}
	return res, nil
}

type ReplayAllResult struct {
	Messages ReplayMessagesResult
	Tasks    ReplayTaskEventsResult
	Media    ReplayMediaBlobsResult
}

func SortEventsByHLC(events []eventlog.Event) []eventlog.Event {
	if len(events) <= 1 {
		return events
	}
	sorted := make([]eventlog.Event, len(events))
	copy(sorted, events)
	sort.Slice(sorted, func(i, j int) bool {
		if cmp := sorted[i].HLC.Compare(sorted[j].HLC); cmp != 0 {
			return cmp < 0
		}
		return string(sorted[i].ID[:]) < string(sorted[j].ID[:])
	})
	return sorted
}

func writeMediaBlobAtomic(dir, target string, src io.Reader) error {
	tmpFile, err := os.CreateTemp(dir, ".media-*")
	if err != nil {
		return err
	}
	tmpPath := tmpFile.Name()
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.Remove(tmpPath)
		}
	}()
	if _, err := io.Copy(tmpFile, src); err != nil {
		_ = tmpFile.Close()
		return err
	}
	if err := tmpFile.Chmod(0o644); err != nil {
		_ = tmpFile.Close()
		return err
	}
	if err := tmpFile.Close(); err != nil {
		return err
	}
	if err := os.Rename(tmpPath, target); err != nil {
		return err
	}
	cleanup = false
	return nil
}
