package eventlog

import (
	"context"
	"crypto/ed25519"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/fxamacker/cbor/v2"
	"golang.org/x/crypto/blake2b"
	_ "modernc.org/sqlite"
)

const (
	eventSigDomain     = "pebble:eventlog:v1:"
	defaultMaxBlobSize = 512 << 20 // 512 MiB
)

var (
	// ErrInvalidPrivateKey indicates a nil or malformed Ed25519 private key.
	ErrInvalidPrivateKey = errors.New("invalid ed25519 private key")

	// ErrInvalidEvent indicates missing required event fields.
	ErrInvalidEvent = errors.New("invalid event fields")

	// ErrInvalidEventID indicates an event's ID does not match BLAKE2b-256 of its canonical CBOR body.
	ErrInvalidEventID = errors.New("event id mismatch")

	// ErrInvalidSignature indicates Ed25519 signature verification failed.
	ErrInvalidSignature = errors.New("invalid event signature")

	// ErrLogClosed indicates an operation was attempted on a closed event log.
	ErrLogClosed = errors.New("event log is closed")
)

var (
	cborEncMode cbor.EncMode
	cborDecMode cbor.DecMode
)

func init() {
	var err error
	cborEncMode, err = cbor.CoreDetEncOptions().EncMode()
	if err != nil {
		panic(fmt.Sprintf("init canonical cbor enc mode: %v", err))
	}
	cborDecMode, err = cbor.DecOptions{
		MaxNestedLevels:  32,
		MaxArrayElements: 100000,
		MaxMapPairs:      100000,
	}.DecMode()
	if err != nil {
		panic(fmt.Sprintf("init cbor dec mode: %v", err))
	}
}

// EventID is the 32-byte BLAKE2b-256 digest of an Event's canonical CBOR body.
type EventID = [32]byte

// Event is an immutable, content-addressed, Ed25519-signed causal log record.
type Event struct {
	ID         [32]byte `json:"id"`
	StreamID   string   `json:"streamId"`
	HLC        HLC      `json:"hlc"`
	AuthorPeer [32]byte `json:"authorPeer"`
	Kind       string   `json:"kind"`
	Payload    []byte   `json:"payload"`
	Sig        []byte   `json:"sig"`
}

// StreamCursor identifies an exact event position in (hlc_ms, hlc_seq, author_peer, event_id) order.
type StreamCursor struct {
	HLCMs      int64
	HLCSeq     uint32
	AuthorPeer [32]byte
	EventID    [32]byte
}

// IsZero reports whether the cursor is unset.
func (c StreamCursor) IsZero() bool {
	return c.HLCMs == 0 && c.HLCSeq == 0 && c.AuthorPeer == [32]byte{} && c.EventID == [32]byte{}
}

// Cursor returns the exact StreamCursor for this event.
func (e Event) Cursor() StreamCursor {
	return StreamCursor{
		HLCMs:      e.HLC.PhysicalMs,
		HLCSeq:     e.HLC.Logical,
		AuthorPeer: e.AuthorPeer,
		EventID:    e.ID,
	}
}

// IDHex returns the lowercase hex string of the event ID.
func (e Event) IDHex() string {
	return hex.EncodeToString(e.ID[:])
}

type canonicalEventBody struct {
	StreamID   string   `cbor:"1,keyasint"`
	HLCMs      int64    `cbor:"2,keyasint"`
	HLCSeq     uint32   `cbor:"3,keyasint"`
	AuthorPeer [32]byte `cbor:"4,keyasint"`
	Kind       string   `cbor:"5,keyasint"`
	Payload    []byte   `cbor:"6,keyasint"`
}

// CanonicalBytes encodes the unsigned event body using RFC 8949 Core Deterministic CBOR.
func (e Event) CanonicalBytes() ([]byte, error) {
	payload := e.Payload
	if payload == nil {
		payload = []byte{}
	}
	body := canonicalEventBody{
		StreamID:   e.StreamID,
		HLCMs:      e.HLC.PhysicalMs,
		HLCSeq:     e.HLC.Logical,
		AuthorPeer: e.AuthorPeer,
		Kind:       e.Kind,
		Payload:    payload,
	}
	return cborEncMode.Marshal(body)
}

// ComputeID computes the deterministic BLAKE2b-256 content hash of the event's
// canonical CBOR body.
func (e Event) ComputeID() ([32]byte, error) {
	raw, err := e.CanonicalBytes()
	if err != nil {
		return [32]byte{}, err
	}
	return blake2b.Sum256(raw), nil
}

func eventSigInput(id [32]byte) []byte {
	buf := make([]byte, len(eventSigDomain)+len(id))
	copy(buf, eventSigDomain)
	copy(buf[len(eventSigDomain):], id[:])
	return buf
}

// SignEvent constructs and signs an Event using the author's Ed25519 private key.
func SignEvent(priv ed25519.PrivateKey, streamID string, hlc HLC, kind string, payload []byte) (Event, error) {
	if len(priv) != ed25519.PrivateKeySize {
		return Event{}, ErrInvalidPrivateKey
	}
	streamID = strings.TrimSpace(streamID)
	kind = strings.TrimSpace(kind)
	if streamID == "" || kind == "" {
		return Event{}, fmt.Errorf("%w: stream_id and kind must be non-empty", ErrInvalidEvent)
	}
	pub, ok := priv.Public().(ed25519.PublicKey)
	if !ok || len(pub) != ed25519.PublicKeySize {
		return Event{}, ErrInvalidPrivateKey
	}
	var author [32]byte
	copy(author[:], pub)
	hlc.Peer = author

	payloadCopy := make([]byte, len(payload))
	copy(payloadCopy, payload)

	ev := Event{
		StreamID:   streamID,
		HLC:        hlc,
		AuthorPeer: author,
		Kind:       kind,
		Payload:    payloadCopy,
	}
	id, err := ev.ComputeID()
	if err != nil {
		return Event{}, fmt.Errorf("compute event id: %w", err)
	}
	ev.ID = id
	ev.Sig = ed25519.Sign(priv, eventSigInput(id))
	return ev, nil
}

// VerifyEvent checks required fields, canonical BLAKE2b-256 event_id integrity,
// and Ed25519 signature validity against AuthorPeer.
func VerifyEvent(ev Event) error {
	if strings.TrimSpace(ev.StreamID) == "" || strings.TrimSpace(ev.Kind) == "" {
		return fmt.Errorf("%w: stream_id and kind must be non-empty", ErrInvalidEvent)
	}
	if ev.AuthorPeer == [32]byte{} {
		return fmt.Errorf("%w: zero author_peer", ErrInvalidEvent)
	}
	if ev.HLC.Peer != ev.AuthorPeer {
		return fmt.Errorf("%w: hlc peer does not match author_peer", ErrInvalidEvent)
	}
	expectedID, err := ev.ComputeID()
	if err != nil {
		return fmt.Errorf("%w: %v", ErrInvalidEventID, err)
	}
	if ev.ID != expectedID {
		return ErrInvalidEventID
	}
	if len(ev.Sig) != ed25519.SignatureSize {
		return ErrInvalidSignature
	}
	if !ed25519.Verify(ed25519.PublicKey(ev.AuthorPeer[:]), eventSigInput(ev.ID), ev.Sig) {
		return ErrInvalidSignature
	}
	return nil
}

// Appender is the write interface exposed for downstream packages such as
// internal/durable and internal/state.
type Appender interface {
	AppendLocal(ctx context.Context, streamID, kind string, payload []byte) (Event, error)
	Append(ctx context.Context, ev Event) (bool, error)
}

// Reader is the read and subscription interface exposed for downstream packages
// such as internal/durable and internal/state.
type Reader interface {
	GetEvent(ctx context.Context, id [32]byte) (Event, bool, error)
	QueryStream(ctx context.Context, streamID string, afterHLC HLC, limit int) ([]Event, error)
	QueryAll(ctx context.Context, afterHLC HLC, limit int) ([]Event, error)
	Subscribe(streamPrefix string, bufSize int) (<-chan Event, func())
}

var (
	_ Appender = (*Log)(nil)
	_ Reader   = (*Log)(nil)
)

const eventLogSchemaSQL = `
CREATE TABLE IF NOT EXISTS events (
  event_id    BLOB PRIMARY KEY,
  stream_id   TEXT NOT NULL,
  hlc_ms      INTEGER NOT NULL,
  hlc_seq     INTEGER NOT NULL,
  author_peer BLOB NOT NULL,
  kind        TEXT NOT NULL,
  payload     BLOB NOT NULL,
  sig         BLOB NOT NULL
) WITHOUT ROWID;
CREATE INDEX IF NOT EXISTS idx_events_hlc ON events(hlc_ms, hlc_seq, author_peer, event_id);
CREATE INDEX IF NOT EXISTS idx_events_stream_hlc ON events(stream_id, hlc_ms, hlc_seq, author_peer, event_id);

CREATE TABLE IF NOT EXISTS blobs (
  hash       BLOB PRIMARY KEY,
  mime       TEXT NOT NULL DEFAULT '',
  size       INTEGER NOT NULL,
  created_ms INTEGER NOT NULL
) WITHOUT ROWID;

CREATE TABLE IF NOT EXISTS lww_entities (
  entity_type TEXT NOT NULL,
  entity_id   TEXT NOT NULL,
  hlc_ms      INTEGER NOT NULL,
  hlc_seq     INTEGER NOT NULL,
  author_peer BLOB NOT NULL,
  event_id    BLOB NOT NULL,
  origin_host TEXT NOT NULL DEFAULT '',
  root_commit TEXT NOT NULL DEFAULT '',
  deleted     INTEGER NOT NULL DEFAULT 0,
  data        BLOB NOT NULL,
  PRIMARY KEY (entity_type, entity_id)
) WITHOUT ROWID;
CREATE INDEX IF NOT EXISTS idx_lww_entities_type_deleted ON lww_entities(entity_type, deleted, entity_id);

CREATE TABLE IF NOT EXISTS project_conflicts (
  conflict_id       TEXT PRIMARY KEY,
  project_id        TEXT NOT NULL,
  existing_root     TEXT NOT NULL,
  incoming_root     TEXT NOT NULL,
  existing_event_id BLOB NOT NULL,
  incoming_event_id BLOB NOT NULL,
  existing_author   BLOB NOT NULL,
  incoming_author   BLOB NOT NULL,
  existing_origin   TEXT NOT NULL DEFAULT '',
  incoming_origin   TEXT NOT NULL DEFAULT '',
  incoming_hlc_ms   INTEGER NOT NULL,
  incoming_hlc_seq  INTEGER NOT NULL,
  incoming_data     BLOB NOT NULL,
  resolved          INTEGER NOT NULL DEFAULT 0,
  created_ms        INTEGER NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_project_conflicts_project ON project_conflicts(project_id, resolved);
`

// Option configures a Log opened via Open.
type Option func(*openConfig)

type openConfig struct {
	blobDir     string
	maxDrift    time.Duration
	hasMaxDrift bool
	nowFunc     func() time.Time
	maxBlobSize int64
}

// WithBlobDir sets the root directory used by the content-addressed blob store.
func WithBlobDir(dir string) Option {
	return func(c *openConfig) {
		c.blobDir = strings.TrimSpace(dir)
	}
}

// WithClockMaxDrift sets the maximum future clock skew accepted from remote peers.
func WithClockMaxDrift(d time.Duration) Option {
	return func(c *openConfig) {
		c.maxDrift = d
		c.hasMaxDrift = true
	}
}

// WithClockNowFunc injects a deterministic wall clock for the log's HLC.
func WithClockNowFunc(fn func() time.Time) Option {
	return func(c *openConfig) {
		c.nowFunc = fn
	}
}

// WithMaxBlobSize overrides the maximum single blob size accepted by PutBlob and FetchBlobStream.
func WithMaxBlobSize(maxBytes int64) Option {
	return func(c *openConfig) {
		if maxBytes > 0 {
			c.maxBlobSize = maxBytes
		}
	}
}

type subscriber struct {
	id     uint64
	prefix string
	ch     chan Event
}

// Log is a local-first, signed, append-only SQLite causal event log with
// content-addressed blob storage, deterministic LWW projection, and Negentropy
// range-based set reconciliation.
type Log struct {
	db      *sql.DB
	dbPath  string
	blobDir string
	privKey ed25519.PrivateKey
	peerID  [32]byte
	clock   *Clock

	maxBlobSize int64

	// In-memory blob fallback used only when dbPath == ":memory:" and no BlobDir was configured.
	memBlobMu sync.RWMutex
	memBlobs  map[[32]byte][]byte

	subMu  sync.RWMutex
	nextID uint64
	subs   map[uint64]*subscriber

	closeMu    sync.Mutex
	closed     bool
	eventCount atomic.Int64
	idIdx      idIndex
}

func buildSQLiteDSN(dbPath string) (string, error) {
	if dbPath == "" || dbPath == ":memory:" {
		return "file::memory:?_pragma=busy_timeout(5000)&_pragma=synchronous(NORMAL)&_pragma=foreign_keys(ON)&_pragma=cache_size(-32000)&_pragma=temp_store(MEMORY)", nil
	}
	absPath, err := filepath.Abs(dbPath)
	if err != nil {
		return "", err
	}
	slash := filepath.ToSlash(absPath)
	if !strings.HasPrefix(slash, "/") {
		slash = "/" + slash
	}
	u := url.URL{
		Scheme:   "file",
		Path:     slash,
		RawQuery: "_pragma=busy_timeout(5000)&_pragma=journal_mode(WAL)&_pragma=synchronous(NORMAL)&_pragma=foreign_keys(ON)&_pragma=cache_size(-32000)&_pragma=temp_store(MEMORY)&_pragma=mmap_size(268435456)&_pragma=wal_autocheckpoint(4000)",
	}
	return u.String(), nil
}

// Open opens or creates a SQLite-backed EventLog at dbPath (or ":memory:")
// bound to the local peer's Ed25519 private key.
func Open(dbPath string, privKey ed25519.PrivateKey, opts ...Option) (*Log, error) {
	if len(privKey) != ed25519.PrivateKeySize {
		return nil, ErrInvalidPrivateKey
	}
	pub, ok := privKey.Public().(ed25519.PublicKey)
	if !ok || len(pub) != ed25519.PublicKeySize {
		return nil, ErrInvalidPrivateKey
	}
	var peerID [32]byte
	copy(peerID[:], pub)

	cfg := openConfig{
		maxBlobSize: defaultMaxBlobSize,
	}
	for _, opt := range opts {
		if opt != nil {
			opt(&cfg)
		}
	}

	if dbPath == "" {
		dbPath = ":memory:"
	}
	if dbPath != ":memory:" {
		if err := os.MkdirAll(filepath.Dir(dbPath), 0o755); err != nil {
			return nil, fmt.Errorf("create eventlog dir: %w", err)
		}
		if cfg.blobDir == "" {
			cfg.blobDir = filepath.Join(filepath.Dir(dbPath), "blobs")
		}
	}
	if cfg.blobDir != "" {
		if err := os.MkdirAll(cfg.blobDir, 0o755); err != nil {
			return nil, fmt.Errorf("create blob dir: %w", err)
		}
	}

	dsn, err := buildSQLiteDSN(dbPath)
	if err != nil {
		return nil, fmt.Errorf("build sqlite dsn: %w", err)
	}
	db, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, fmt.Errorf("open sqlite eventlog: %w", err)
	}
	db.SetMaxOpenConns(1)

	if err := db.Ping(); err != nil {
		_ = db.Close()
		return nil, fmt.Errorf("ping sqlite eventlog: %w", err)
	}
	if _, err := db.Exec(eventLogSchemaSQL); err != nil {
		_ = db.Close()
		return nil, fmt.Errorf("init eventlog schema: %w", err)
	}

	var clockOpts []ClockOption
	if cfg.hasMaxDrift {
		clockOpts = append(clockOpts, WithMaxDrift(cfg.maxDrift))
	}
	if cfg.nowFunc != nil {
		clockOpts = append(clockOpts, WithNowFunc(cfg.nowFunc))
	}
	clk := NewClock(peerID, clockOpts...)

	// Restore HLC watermark from highest persisted event so restarts stay monotonic.
	var maxMs int64
	var maxSeq uint32
	if err := db.QueryRow(`SELECT hlc_ms, hlc_seq FROM events ORDER BY hlc_ms DESC, hlc_seq DESC LIMIT 1`).Scan(&maxMs, &maxSeq); err == nil {
		clk.Restore(HLC{PhysicalMs: maxMs, Logical: maxSeq, Peer: peerID})
	}

	keyCopy := make(ed25519.PrivateKey, len(privKey))
	copy(keyCopy, privKey)

	l := &Log{
		db:          db,
		dbPath:      dbPath,
		blobDir:     cfg.blobDir,
		privKey:     keyCopy,
		peerID:      peerID,
		clock:       clk,
		maxBlobSize: cfg.maxBlobSize,
		subs:        make(map[uint64]*subscriber),
	}
	if cfg.blobDir == "" {
		l.memBlobs = make(map[[32]byte][]byte)
	}
	if existingIDs, qerr := l.loadAllEventIDsFromDB(context.Background()); qerr == nil {
		l.eventCount.Store(int64(len(existingIDs)))
		l.idIdx.load(existingIDs)
	} else {
		var initialCount int64
		if err := db.QueryRow(`SELECT COUNT(*) FROM events`).Scan(&initialCount); err == nil {
			l.eventCount.Store(initialCount)
		}
	}
	return l, nil
}

// PeerID returns the 32-byte Ed25519 public key of the local peer.
func (l *Log) PeerID() [32]byte {
	return l.peerID
}

// Clock returns the log's Hybrid Logical Clock.
func (l *Log) Clock() *Clock {
	return l.clock
}

// DBPath returns the SQLite database path (or ":memory:").
func (l *Log) DBPath() string {
	return l.dbPath
}

// BlobDir returns the directory used for content-addressed blob storage.
func (l *Log) BlobDir() string {
	return l.blobDir
}

// Close closes the underlying SQLite database and terminates active subscriptions.
func (l *Log) Close() error {
	if l == nil {
		return nil
	}
	l.closeMu.Lock()
	if l.closed {
		l.closeMu.Unlock()
		return nil
	}
	l.closed = true
	l.closeMu.Unlock()

	l.subMu.Lock()
	for id, sub := range l.subs {
		close(sub.ch)
		delete(l.subs, id)
	}
	l.subMu.Unlock()

	if l.db != nil {
		return l.db.Close()
	}
	return nil
}

func (l *Log) ensureOpen() error {
	if l == nil {
		return ErrLogClosed
	}
	l.closeMu.Lock()
	closed := l.closed
	l.closeMu.Unlock()
	if closed {
		return ErrLogClosed
	}
	return nil
}

// Subscribe registers a subscriber channel receiving newly appended events whose
// StreamID begins with streamPrefix (empty prefix receives all streams).
// Slow subscribers drop events rather than blocking writers.
func (l *Log) Subscribe(streamPrefix string, bufSize int) (<-chan Event, func()) {
	if bufSize <= 0 {
		bufSize = 64
	}
	ch := make(chan Event, bufSize)

	l.closeMu.Lock()
	if l.closed {
		l.closeMu.Unlock()
		close(ch)
		return ch, func() {}
	}
	l.subMu.Lock()
	l.nextID++
	id := l.nextID
	l.subs[id] = &subscriber{
		id:     id,
		prefix: streamPrefix,
		ch:     ch,
	}
	l.subMu.Unlock()
	l.closeMu.Unlock()

	var once sync.Once
	unsub := func() {
		once.Do(func() {
			l.subMu.Lock()
			if sub, ok := l.subs[id]; ok {
				delete(l.subs, id)
				close(sub.ch)
			}
			l.subMu.Unlock()
		})
	}
	return ch, unsub
}

func (l *Log) notifySubscribers(ev Event) {
	l.subMu.RLock()
	defer l.subMu.RUnlock()
	for _, sub := range l.subs {
		if sub.prefix != "" && !strings.HasPrefix(ev.StreamID, sub.prefix) {
			continue
		}
		select {
		case sub.ch <- ev:
		default:
		}
	}
}

// AppendLocal ticks the local HLC, signs a new event with the local peer's
// Ed25519 private key, persists it, projects materialized state, and notifies subscribers.
func (l *Log) AppendLocal(ctx context.Context, streamID, kind string, payload []byte) (Event, error) {
	if err := l.ensureOpen(); err != nil {
		return Event{}, err
	}
	hlc := l.clock.Now()
	ev, err := SignEvent(l.privKey, streamID, hlc, kind, payload)
	if err != nil {
		return Event{}, err
	}
	inserted, err := l.insertEvent(ctx, ev, false)
	if err != nil {
		return Event{}, err
	}
	if inserted {
		l.notifySubscribers(ev)
	}
	return ev, nil
}

// Append verifies an incoming signed event, checks HLC drift for new events,
// idempotently ignores duplicate event_ids (echo-proof), runs deterministic
// projection, and notifies subscribers only when newly inserted.
func (l *Log) Append(ctx context.Context, ev Event) (bool, error) {
	if err := l.ensureOpen(); err != nil {
		return false, err
	}
	if err := VerifyEvent(ev); err != nil {
		return false, err
	}
	inserted, err := l.insertEvent(ctx, ev, true)
	if err != nil {
		return false, err
	}
	if inserted {
		l.notifySubscribers(ev)
	}
	return inserted, nil
}

// AppendBatch verifies every event's signature before mutating state, then
// ingests all new events atomically in a single SQLite transaction, runs
// deterministic projection, and notifies subscribers for newly inserted events.
func (l *Log) AppendBatch(ctx context.Context, events []Event) (int, error) {
	inserted, err := l.appendBatchReturning(ctx, events)
	if err != nil {
		return 0, err
	}
	return len(inserted), nil
}

func verifyEventsParallel(events []Event) error {
	if len(events) < 8 {
		for i := range events {
			if err := VerifyEvent(events[i]); err != nil {
				return fmt.Errorf("verify event %x: %w", events[i].ID[:4], err)
			}
		}
		return nil
	}
	workers := runtime.GOMAXPROCS(0)
	if workers < 2 {
		workers = 2
	}
	if workers > len(events) {
		workers = len(events)
	}
	var (
		nextIdx  atomic.Int64
		firstErr atomic.Pointer[error]
		wg       sync.WaitGroup
	)
	for w := 0; w < workers; w++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for {
				if firstErr.Load() != nil {
					return
				}
				idx := int(nextIdx.Add(1) - 1)
				if idx >= len(events) {
					return
				}
				if err := VerifyEvent(events[idx]); err != nil {
					wrapped := fmt.Errorf("verify event %x: %w", events[idx].ID[:4], err)
					firstErr.CompareAndSwap(nil, &wrapped)
					return
				}
			}
		}()
	}
	wg.Wait()
	if errPtr := firstErr.Load(); errPtr != nil {
		return *errPtr
	}
	return nil
}

func (l *Log) appendBatchReturning(ctx context.Context, events []Event) ([]Event, error) {
	if err := l.ensureOpen(); err != nil {
		return nil, err
	}
	if len(events) == 0 {
		return nil, nil
	}
	if err := verifyEventsParallel(events); err != nil {
		return nil, err
	}

	candidates, usedIdx := l.idIdx.filterNew(events)
	if usedIdx && len(candidates) == 0 {
		return nil, nil
	}
	if !usedIdx {
		candidates = events
	}

	tx, err := l.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, fmt.Errorf("begin event batch tx: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	insStmt, err := tx.PrepareContext(ctx, `
		INSERT OR IGNORE INTO events(event_id, stream_id, hlc_ms, hlc_seq, author_peer, kind, payload, sig)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?)
	`)
	if err != nil {
		return nil, fmt.Errorf("prepare event insert: %w", err)
	}
	defer insStmt.Close()

	var newEvents []Event
	if usedIdx {
		newEvents = make([]Event, 0, len(candidates))
		for _, ev := range candidates {
			if err := l.clock.ValidateDrift(ev.HLC); err != nil {
				return nil, err
			}
			newEvents = append(newEvents, ev)
		}
	} else {
		checkStmt, err := tx.PrepareContext(ctx, `SELECT 1 FROM events WHERE event_id = ? LIMIT 1`)
		if err != nil {
			return nil, fmt.Errorf("prepare duplicate check: %w", err)
		}
		defer checkStmt.Close()
		for _, ev := range candidates {
			var exists int
			err := checkStmt.QueryRowContext(ctx, ev.ID[:]).Scan(&exists)
			if err == nil {
				continue
			}
			if !errors.Is(err, sql.ErrNoRows) {
				return nil, fmt.Errorf("check duplicate event: %w", err)
			}
			if err := l.clock.ValidateDrift(ev.HLC); err != nil {
				return nil, err
			}
			newEvents = append(newEvents, ev)
		}
	}

	var newlyInserted []Event
	for _, ev := range newEvents {
		if _, err := l.clock.Observe(ev.HLC); err != nil {
			return nil, err
		}

		payload := ev.Payload
		if payload == nil {
			payload = []byte{}
		}
		res, err := insStmt.ExecContext(ctx,
			ev.ID[:], ev.StreamID, ev.HLC.PhysicalMs, ev.HLC.Logical,
			ev.AuthorPeer[:], ev.Kind, payload, ev.Sig,
		)
		if err != nil {
			return nil, fmt.Errorf("insert event: %w", err)
		}
		affected, err := res.RowsAffected()
		if err != nil {
			return nil, fmt.Errorf("event rows affected: %w", err)
		}
		if affected == 0 {
			continue
		}
		if err := projectEventTx(ctx, tx, ev); err != nil {
			return nil, fmt.Errorf("project event %s: %w", ev.IDHex(), err)
		}
		newlyInserted = append(newlyInserted, ev)
	}

	if err := tx.Commit(); err != nil {
		return nil, fmt.Errorf("commit event batch tx: %w", err)
	}
	if len(newlyInserted) > 0 {
		l.eventCount.Add(int64(len(newlyInserted)))
		ids := make([][32]byte, len(newlyInserted))
		for i := range newlyInserted {
			ids[i] = newlyInserted[i].ID
		}
		l.idIdx.addBatch(ids)
	}
	for _, ev := range newlyInserted {
		l.notifySubscribers(ev)
	}
	return newlyInserted, nil
}

func (l *Log) insertEvent(ctx context.Context, ev Event, observeClock bool) (bool, error) {
	tx, err := l.db.BeginTx(ctx, nil)
	if err != nil {
		return false, fmt.Errorf("begin event tx: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	// Fast idempotent duplicate check before touching HLC clock state.
	var exists int
	err = tx.QueryRowContext(ctx, `SELECT 1 FROM events WHERE event_id = ? LIMIT 1`, ev.ID[:]).Scan(&exists)
	if err == nil {
		return false, nil
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return false, fmt.Errorf("check duplicate event: %w", err)
	}

	if observeClock {
		if _, err := l.clock.Observe(ev.HLC); err != nil {
			return false, err
		}
	}

	payload := ev.Payload
	if payload == nil {
		payload = []byte{}
	}
	res, err := tx.ExecContext(ctx, `
		INSERT OR IGNORE INTO events(event_id, stream_id, hlc_ms, hlc_seq, author_peer, kind, payload, sig)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?)
	`, ev.ID[:], ev.StreamID, ev.HLC.PhysicalMs, ev.HLC.Logical, ev.AuthorPeer[:], ev.Kind, payload, ev.Sig)
	if err != nil {
		return false, fmt.Errorf("insert event: %w", err)
	}
	affected, err := res.RowsAffected()
	if err != nil {
		return false, fmt.Errorf("event rows affected: %w", err)
	}
	if affected == 0 {
		return false, nil
	}

	if err := projectEventTx(ctx, tx, ev); err != nil {
		return false, fmt.Errorf("project event %s: %w", ev.IDHex(), err)
	}

	if err := tx.Commit(); err != nil {
		return false, fmt.Errorf("commit event tx: %w", err)
	}
	l.eventCount.Add(1)
	l.idIdx.add(ev.ID)
	return true, nil
}

func scanEventRow(scanner interface{ Scan(...any) error }) (Event, error) {
	var (
		ev        Event
		idBytes   []byte
		peerBytes []byte
		hlcSeq    int64
	)
	if err := scanner.Scan(
		&idBytes,
		&ev.StreamID,
		&ev.HLC.PhysicalMs,
		&hlcSeq,
		&peerBytes,
		&ev.Kind,
		&ev.Payload,
		&ev.Sig,
	); err != nil {
		return Event{}, err
	}
	if len(idBytes) != 32 || len(peerBytes) != 32 {
		return Event{}, fmt.Errorf("corrupt event key lengths: id=%d peer=%d", len(idBytes), len(peerBytes))
	}
	copy(ev.ID[:], idBytes)
	copy(ev.AuthorPeer[:], peerBytes)
	ev.HLC.Logical = uint32(hlcSeq)
	ev.HLC.Peer = ev.AuthorPeer
	return ev, nil
}

// GetEvent retrieves a single signed event by its 32-byte BLAKE2b-256 event_id.
func (l *Log) GetEvent(ctx context.Context, id [32]byte) (Event, bool, error) {
	if err := l.ensureOpen(); err != nil {
		return Event{}, false, err
	}
	row := l.db.QueryRowContext(ctx, `
		SELECT event_id, stream_id, hlc_ms, hlc_seq, author_peer, kind, payload, sig
		FROM events
		WHERE event_id = ?
	`, id[:])
	ev, err := scanEventRow(row)
	if errors.Is(err, sql.ErrNoRows) {
		return Event{}, false, nil
	}
	if err != nil {
		return Event{}, false, err
	}
	return ev, true, nil
}

// QueryStream returns events for streamID strictly ordered by total HLC order
// (hlc_ms, hlc_seq, author_peer, event_id).
// When afterHLC is non-zero, only events strictly after afterHLC are returned.
// A non-positive limit returns all matching events.
func (l *Log) QueryStream(ctx context.Context, streamID string, afterHLC HLC, limit int) ([]Event, error) {
	if err := l.ensureOpen(); err != nil {
		return nil, err
	}
	var (
		query string
		args  []any
	)
	if afterHLC.IsZero() {
		query = `
			SELECT event_id, stream_id, hlc_ms, hlc_seq, author_peer, kind, payload, sig
			FROM events
			WHERE stream_id = ?
			ORDER BY hlc_ms ASC, hlc_seq ASC, author_peer ASC, event_id ASC
		`
		args = append(args, streamID)
	} else if afterHLC.Peer == [32]byte{} {
		query = `
			SELECT event_id, stream_id, hlc_ms, hlc_seq, author_peer, kind, payload, sig
			FROM events
			WHERE stream_id = ?
			  AND (hlc_ms > ? OR (hlc_ms = ? AND hlc_seq > ?))
			ORDER BY hlc_ms ASC, hlc_seq ASC, author_peer ASC, event_id ASC
		`
		args = append(args, streamID, afterHLC.PhysicalMs, afterHLC.PhysicalMs, afterHLC.Logical)
	} else {
		query = `
			SELECT event_id, stream_id, hlc_ms, hlc_seq, author_peer, kind, payload, sig
			FROM events
			WHERE stream_id = ?
			  AND (hlc_ms > ? OR (hlc_ms = ? AND hlc_seq > ?) OR (hlc_ms = ? AND hlc_seq = ? AND author_peer > ?))
			ORDER BY hlc_ms ASC, hlc_seq ASC, author_peer ASC, event_id ASC
		`
		args = append(args, streamID, afterHLC.PhysicalMs, afterHLC.PhysicalMs, afterHLC.Logical, afterHLC.PhysicalMs, afterHLC.Logical, afterHLC.Peer[:])
	}
	if limit > 0 {
		query += ` LIMIT ?`
		args = append(args, limit)
	}

	rows, err := l.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := []Event{}
	for rows.Next() {
		ev, err := scanEventRow(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, ev)
	}
	return out, rows.Err()
}

// QueryStreamAfterCursor performs exact keyset pagination over streamID in
// (hlc_ms, hlc_seq, author_peer, event_id) order without ever missing events on ties.
func (l *Log) QueryStreamAfterCursor(ctx context.Context, streamID string, after StreamCursor, limit int) ([]Event, error) {
	if err := l.ensureOpen(); err != nil {
		return nil, err
	}
	if after.IsZero() {
		return l.QueryStream(ctx, streamID, HLC{}, limit)
	}
	query := `
		SELECT event_id, stream_id, hlc_ms, hlc_seq, author_peer, kind, payload, sig
		FROM events
		WHERE stream_id = ?
		  AND (
		    hlc_ms > ?
		    OR (hlc_ms = ? AND hlc_seq > ?)
		    OR (hlc_ms = ? AND hlc_seq = ? AND author_peer > ?)
		    OR (hlc_ms = ? AND hlc_seq = ? AND author_peer = ? AND event_id > ?)
		  )
		ORDER BY hlc_ms ASC, hlc_seq ASC, author_peer ASC, event_id ASC
	`
	args := []any{
		streamID,
		after.HLCMs,
		after.HLCMs, after.HLCSeq,
		after.HLCMs, after.HLCSeq, after.AuthorPeer[:],
		after.HLCMs, after.HLCSeq, after.AuthorPeer[:], after.EventID[:],
	}
	if limit > 0 {
		query += ` LIMIT ?`
		args = append(args, limit)
	}

	rows, err := l.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := []Event{}
	for rows.Next() {
		ev, err := scanEventRow(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, ev)
	}
	return out, rows.Err()
}

// QueryAll returns events across all streams strictly ordered by total HLC order
// (hlc_ms, hlc_seq, author_peer, event_id).
func (l *Log) QueryAll(ctx context.Context, afterHLC HLC, limit int) ([]Event, error) {
	if err := l.ensureOpen(); err != nil {
		return nil, err
	}
	var (
		query string
		args  []any
	)
	if afterHLC.IsZero() {
		query = `
			SELECT event_id, stream_id, hlc_ms, hlc_seq, author_peer, kind, payload, sig
			FROM events
			ORDER BY hlc_ms ASC, hlc_seq ASC, author_peer ASC, event_id ASC
		`
	} else if afterHLC.Peer == [32]byte{} {
		query = `
			SELECT event_id, stream_id, hlc_ms, hlc_seq, author_peer, kind, payload, sig
			FROM events
			WHERE hlc_ms > ? OR (hlc_ms = ? AND hlc_seq > ?)
			ORDER BY hlc_ms ASC, hlc_seq ASC, author_peer ASC, event_id ASC
		`
		args = append(args, afterHLC.PhysicalMs, afterHLC.PhysicalMs, afterHLC.Logical)
	} else {
		query = `
			SELECT event_id, stream_id, hlc_ms, hlc_seq, author_peer, kind, payload, sig
			FROM events
			WHERE hlc_ms > ? OR (hlc_ms = ? AND hlc_seq > ?) OR (hlc_ms = ? AND hlc_seq = ? AND author_peer > ?)
			ORDER BY hlc_ms ASC, hlc_seq ASC, author_peer ASC, event_id ASC
		`
		args = append(args, afterHLC.PhysicalMs, afterHLC.PhysicalMs, afterHLC.Logical, afterHLC.PhysicalMs, afterHLC.Logical, afterHLC.Peer[:])
	}
	if limit > 0 {
		query += ` LIMIT ?`
		args = append(args, limit)
	}

	rows, err := l.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := []Event{}
	for rows.Next() {
		ev, err := scanEventRow(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, ev)
	}
	return out, rows.Err()
}

// CountEvents returns the total number of stored events.
func (l *Log) CountEvents(_ context.Context) (int64, error) {
	if err := l.ensureOpen(); err != nil {
		return 0, err
	}
	return l.eventCount.Load(), nil
}

func (l *Log) GetEventsBatch(ctx context.Context, ids [][32]byte) ([]Event, error) {
	if err := l.ensureOpen(); err != nil {
		return nil, err
	}
	if len(ids) == 0 {
		return nil, nil
	}
	const chunkSize = 256
	byID := make(map[[32]byte]Event, len(ids))
	for start := 0; start < len(ids); start += chunkSize {
		end := start + chunkSize
		if end > len(ids) {
			end = len(ids)
		}
		chunk := ids[start:end]
		ph := strings.Repeat("?,", len(chunk))
		ph = ph[:len(ph)-1]
		args := make([]any, len(chunk))
		for i := range chunk {
			args[i] = chunk[i][:]
		}
		rows, err := l.db.QueryContext(ctx, `
			SELECT event_id, stream_id, hlc_ms, hlc_seq, author_peer, kind, payload, sig
			FROM events
			WHERE event_id IN (`+ph+`)
		`, args...)
		if err != nil {
			return nil, err
		}
		for rows.Next() {
			ev, serr := scanEventRow(rows)
			if serr != nil {
				_ = rows.Close()
				return nil, serr
			}
			byID[ev.ID] = ev
		}
		if rerr := rows.Err(); rerr != nil {
			_ = rows.Close()
			return nil, rerr
		}
		_ = rows.Close()
	}
	out := make([]Event, 0, len(byID))
	for _, id := range ids {
		if ev, ok := byID[id]; ok {
			out = append(out, ev)
		}
	}
	return out, nil
}

func (l *Log) loadAllEventIDsFromDB(ctx context.Context) ([][32]byte, error) {
	rows, err := l.db.QueryContext(ctx, `SELECT event_id FROM events ORDER BY event_id ASC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var ids [][32]byte
	for rows.Next() {
		var b []byte
		if err := rows.Scan(&b); err != nil {
			return nil, err
		}
		if len(b) != 32 {
			return nil, fmt.Errorf("corrupt event_id length: %d", len(b))
		}
		var id [32]byte
		copy(id[:], b)
		ids = append(ids, id)
	}
	return ids, rows.Err()
}

// ListEventIDs returns all stored event IDs in ascending byte order.
func (l *Log) ListEventIDs(ctx context.Context) ([][32]byte, error) {
	if err := l.ensureOpen(); err != nil {
		return nil, err
	}
	if ids, ok := l.idIdx.listInRange(nil, nil); ok {
		return ids, nil
	}
	return l.loadAllEventIDsFromDB(ctx)
}
