package eventlog

import (
	"context"
	"crypto/ed25519"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"github.com/fxamacker/cbor/v2"
	"golang.org/x/crypto/blake2b"
	_ "modernc.org/sqlite"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

const (
	eventSigDomain     = "pebble:eventlog:v1:"
	defaultMaxBlobSize = 512 << 20
)

var (
	ErrInvalidPrivateKey = errors.New("invalid ed25519 private key")
	ErrInvalidEvent      = errors.New("invalid event fields")
	ErrInvalidEventID    = errors.New("event id mismatch")
	ErrInvalidSignature  = errors.New("invalid event signature")
	ErrLogClosed         = errors.New("event log is closed")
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

type EventID = [32]byte
type Event struct {
	ID         [32]byte `json:"id"`
	StreamID   string   `json:"streamId"`
	HLC        HLC      `json:"hlc"`
	AuthorPeer [32]byte `json:"authorPeer"`
	Kind       string   `json:"kind"`
	Payload    []byte   `json:"payload"`
	Sig        []byte   `json:"sig"`
}
type StreamCursor struct {
	HLCMs      int64
	HLCSeq     uint32
	AuthorPeer [32]byte
	EventID    [32]byte
}

func (c StreamCursor) IsZero() bool {
	return c.HLCMs == 0 && c.HLCSeq == 0 && c.AuthorPeer == [32]byte{} && c.EventID == [32]byte{}
}
func (e Event) Cursor() StreamCursor {
	return StreamCursor{HLCMs: e.HLC.PhysicalMs, HLCSeq: e.HLC.Logical, AuthorPeer: e.AuthorPeer, EventID: e.ID}
}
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

func appendCBORHead(dst []byte, major byte, n uint64) []byte {
	switch {
	case n < 24:
		return append(dst, major|byte(n))
	case n <= 0xff:
		return append(dst, major|24, byte(n))
	case n <= 0xffff:
		return append(dst, major|25, byte(n>>8), byte(n))
	case n <= 0xffffffff:
		return append(dst, major|26, byte(n>>24), byte(n>>16), byte(n>>8), byte(n))
	default:
		return append(dst, major|27,
			byte(n>>56), byte(n>>48), byte(n>>40), byte(n>>32),
			byte(n>>24), byte(n>>16), byte(n>>8), byte(n),
		)
	}
}

var canonicalBufPool = sync.Pool{
	New: func() any {
		b := make([]byte, 0, 512)
		return &b
	},
}

func (e Event) appendCanonicalBytes(buf []byte) []byte {
	payload := e.Payload
	// Fixed 6-entry integer-keyed canonical CBOR map matching canonicalEventBody.
	buf = append(buf, 0xa6) // map(6)
	// 1: StreamID (text string)
	buf = append(buf, 0x01)
	buf = appendCBORHead(buf, 3<<5, uint64(len(e.StreamID)))
	buf = append(buf, e.StreamID...)
	// 2: HLCMs (int64)
	buf = append(buf, 0x02)
	if e.HLC.PhysicalMs >= 0 {
		buf = appendCBORHead(buf, 0<<5, uint64(e.HLC.PhysicalMs))
	} else {
		buf = appendCBORHead(buf, 1<<5, uint64(-1-e.HLC.PhysicalMs))
	}
	// 3: HLCSeq (uint32)
	buf = append(buf, 0x03)
	buf = appendCBORHead(buf, 0<<5, uint64(e.HLC.Logical))
	// 4: AuthorPeer ([32]byte)
	buf = append(buf, 0x04, 0x58, 0x20)
	buf = append(buf, e.AuthorPeer[:]...)
	// 5: Kind (text string)
	buf = append(buf, 0x05)
	buf = appendCBORHead(buf, 3<<5, uint64(len(e.Kind)))
	buf = append(buf, e.Kind...)
	// 6: Payload ([]byte)
	buf = append(buf, 0x06)
	buf = appendCBORHead(buf, 2<<5, uint64(len(payload)))
	buf = append(buf, payload...)
	return buf
}

func (e Event) CanonicalBytes() ([]byte, error) {
	est := 64 + len(e.StreamID) + len(e.Kind) + len(e.Payload)
	buf := make([]byte, 0, est)
	return e.appendCanonicalBytes(buf), nil
}
func (e Event) ComputeID() ([32]byte, error) {
	bp := canonicalBufPool.Get().(*[]byte)
	buf := e.appendCanonicalBytes((*bp)[:0])
	sum := blake2b.Sum256(buf)
	if cap(buf) <= 64*1024 {
		*bp = buf[:0]
		canonicalBufPool.Put(bp)
	}
	return sum, nil
}
func eventSigInput(id [32]byte) [len(eventSigDomain) + 32]byte {
	var buf [len(eventSigDomain) + 32]byte
	copy(buf[:], eventSigDomain)
	copy(buf[len(eventSigDomain):], id[:])
	return buf
}
func SignEvent(priv ed25519.PrivateKey, streamID string, hlc HLC, kind string, payload []byte) (Event, error) {
	if len(priv) != ed25519.PrivateKeySize {
		return Event{}, ErrInvalidPrivateKey
	}
	pub, ok := priv.Public().(ed25519.PublicKey)
	if !ok || len(pub) != ed25519.PublicKeySize {
		return Event{}, ErrInvalidPrivateKey
	}
	var author [32]byte
	copy(author[:], pub)
	return signEventWithPeer(priv, author, streamID, hlc, kind, payload)
}
func signEventWithPeer(priv ed25519.PrivateKey, author [32]byte, streamID string, hlc HLC, kind string, payload []byte) (Event, error) {
	streamID = strings.TrimSpace(streamID)
	kind = strings.TrimSpace(kind)
	if streamID == "" || kind == "" {
		return Event{}, fmt.Errorf("%w: stream_id and kind must be non-empty", ErrInvalidEvent)
	}
	hlc.Peer = author
	payloadCopy := make([]byte, len(payload))
	copy(payloadCopy, payload)
	ev := Event{StreamID: streamID, HLC: hlc, AuthorPeer: author, Kind: kind, Payload: payloadCopy}
	id, err := ev.ComputeID()
	if err != nil {
		return Event{}, fmt.Errorf("compute event id: %w", err)
	}
	ev.ID = id
	sigIn := eventSigInput(id)
	ev.Sig = ed25519.Sign(priv, sigIn[:])
	return ev, nil
}
func validateEventStructureAndID(ev Event) error {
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
	return nil
}
func VerifyEvent(ev Event) error {
	if err := validateEventStructureAndID(ev); err != nil {
		return err
	}
	sigIn := eventSigInput(ev.ID)
	if !ed25519.Verify(ed25519.PublicKey(ev.AuthorPeer[:]), sigIn[:], ev.Sig) {
		return ErrInvalidSignature
	}
	return nil
}

type Appender interface {
	AppendLocal(ctx context.Context, streamID, kind string, payload []byte) (Event, error)
	Append(ctx context.Context, ev Event) (bool, error)
}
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
CREATE INDEX IF NOT EXISTS idx_events_durable_lease_stream ON events(stream_id, hlc_ms, hlc_seq, author_peer, event_id) WHERE kind = 'durable.lease';
CREATE INDEX IF NOT EXISTS idx_events_projected_hlc ON events(hlc_ms, hlc_seq, author_peer, event_id) WHERE kind LIKE 'bot.%' OR kind LIKE 'project.%' OR kind LIKE 'msg.%' OR kind LIKE 'task.%' OR kind LIKE 'compaction_block.%';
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
CREATE INDEX IF NOT EXISTS idx_project_conflicts_resolved ON project_conflicts(resolved, project_id, conflict_id);
CREATE TABLE IF NOT EXISTS reconcile_suppressed_ids (
  peer_id  BLOB NOT NULL,
  event_id BLOB NOT NULL,
  PRIMARY KEY (peer_id, event_id)
) WITHOUT ROWID;
`

type Option func(*openConfig)
type openConfig struct {
	blobDir     string
	maxDrift    time.Duration
	hasMaxDrift bool
	nowFunc     func() time.Time
	maxBlobSize int64
}

func WithBlobDir(dir string) Option {
	return func(c *openConfig) {
		c.blobDir = strings.TrimSpace(dir)
	}
}
func WithClockMaxDrift(d time.Duration) Option {
	return func(c *openConfig) {
		c.maxDrift = d
		c.hasMaxDrift = true
	}
}
func WithClockNowFunc(fn func() time.Time) Option {
	return func(c *openConfig) {
		c.nowFunc = fn
	}
}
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
type logReadStmts struct {
	getEvent                *sql.Stmt
	getEntity               *sql.Stmt
	listEntitiesAll         *sql.Stmt
	listEntitiesLive        *sql.Stmt
	queryStreamAll          *sql.Stmt
	queryStreamAllLim       *sql.Stmt
	queryStreamAfterHLC     *sql.Stmt
	queryStreamAfterHLCLim  *sql.Stmt
	queryStreamAfterPeer    *sql.Stmt
	queryStreamAfterPeerLim *sql.Stmt
	queryStreamAfterCur     *sql.Stmt
	queryStreamAfterCurLim  *sql.Stmt
	queryAll                *sql.Stmt
	queryAllLim             *sql.Stmt
	queryAllAfterHLC        *sql.Stmt
	queryAllAfterHLCLim     *sql.Stmt
	queryAllAfterPeer       *sql.Stmt
	queryAllAfterPeerLim    *sql.Stmt
	selectDurableLeaseByStr *sql.Stmt
	getEventsBatchFull      *sql.Stmt
}

const eventBatchChunkSize = 256

var eventBatchPlaceholders = func() string {
	s := strings.Repeat("?,", eventBatchChunkSize)
	return s[:len(s)-1]
}()

const (
	sqlSelectEventsBase = `SELECT event_id, stream_id, hlc_ms, hlc_seq, author_peer, kind, payload, sig FROM events`
	sqlOrderEventsHLC   = ` ORDER BY hlc_ms ASC, hlc_seq ASC, author_peer ASC, event_id ASC`
	sqlSelectEntityCols = `SELECT entity_type, entity_id, hlc_ms, hlc_seq, author_peer, event_id, origin_host, root_commit, deleted, data FROM lww_entities`

	sqlQueryStreamAll       = sqlSelectEventsBase + ` WHERE stream_id = ?` + sqlOrderEventsHLC
	sqlQueryStreamAfterHLC  = sqlSelectEventsBase + ` WHERE stream_id = ? AND (hlc_ms, hlc_seq) > (?, ?)` + sqlOrderEventsHLC
	sqlQueryStreamAfterPeer = sqlSelectEventsBase + ` WHERE stream_id = ? AND (hlc_ms, hlc_seq, author_peer) > (?, ?, ?)` + sqlOrderEventsHLC
	sqlQueryStreamAfterCur  = sqlSelectEventsBase + ` WHERE stream_id = ? AND (hlc_ms, hlc_seq, author_peer, event_id) > (?, ?, ?, ?)` + sqlOrderEventsHLC
	sqlQueryAllEvents       = sqlSelectEventsBase + sqlOrderEventsHLC
	sqlQueryAllAfterHLC     = sqlSelectEventsBase + ` WHERE (hlc_ms, hlc_seq) > (?, ?)` + sqlOrderEventsHLC
	sqlQueryAllAfterPeer    = sqlSelectEventsBase + ` WHERE (hlc_ms, hlc_seq, author_peer) > (?, ?, ?)` + sqlOrderEventsHLC
)

func (s *logReadStmts) init(rdb *sql.DB) {
	if rdb == nil {
		return
	}
	prep := func(q string) *sql.Stmt {
		st, _ := rdb.Prepare(q)
		return st
	}
	s.getEvent = prep(sqlSelectEventsBase + ` WHERE event_id = ?`)
	s.getEntity = prep(sqlSelectEntityCols + ` WHERE entity_type = ? AND entity_id = ?`)
	s.listEntitiesAll = prep(sqlSelectEntityCols + ` WHERE entity_type = ? ORDER BY entity_id ASC`)
	s.listEntitiesLive = prep(sqlSelectEntityCols + ` WHERE entity_type = ? AND deleted = 0 ORDER BY entity_id ASC`)
	s.queryStreamAll = prep(sqlQueryStreamAll)
	s.queryStreamAllLim = prep(sqlQueryStreamAll + ` LIMIT ?`)
	s.queryStreamAfterHLC = prep(sqlQueryStreamAfterHLC)
	s.queryStreamAfterHLCLim = prep(sqlQueryStreamAfterHLC + ` LIMIT ?`)
	s.queryStreamAfterPeer = prep(sqlQueryStreamAfterPeer)
	s.queryStreamAfterPeerLim = prep(sqlQueryStreamAfterPeer + ` LIMIT ?`)
	s.queryStreamAfterCur = prep(sqlQueryStreamAfterCur)
	s.queryStreamAfterCurLim = prep(sqlQueryStreamAfterCur + ` LIMIT ?`)
	s.queryAll = prep(sqlQueryAllEvents)
	s.queryAllLim = prep(sqlQueryAllEvents + ` LIMIT ?`)
	s.queryAllAfterHLC = prep(sqlQueryAllAfterHLC)
	s.queryAllAfterHLCLim = prep(sqlQueryAllAfterHLC + ` LIMIT ?`)
	s.queryAllAfterPeer = prep(sqlQueryAllAfterPeer)
	s.queryAllAfterPeerLim = prep(sqlQueryAllAfterPeer + ` LIMIT ?`)
	s.selectDurableLeaseByStr = prep(`SELECT event_id, hlc_ms, hlc_seq, author_peer, payload FROM events WHERE stream_id = ? AND kind = ?`)
	s.getEventsBatchFull = prep(sqlSelectEventsBase + ` WHERE event_id IN (` + eventBatchPlaceholders + `)`)
}

func (s *logReadStmts) close() {
	for _, st := range []*sql.Stmt{
		s.getEvent,
		s.getEntity, s.listEntitiesAll, s.listEntitiesLive,
		s.queryStreamAll, s.queryStreamAllLim,
		s.queryStreamAfterHLC, s.queryStreamAfterHLCLim,
		s.queryStreamAfterPeer, s.queryStreamAfterPeerLim,
		s.queryStreamAfterCur, s.queryStreamAfterCurLim,
		s.queryAll, s.queryAllLim,
		s.queryAllAfterHLC, s.queryAllAfterHLCLim,
		s.queryAllAfterPeer, s.queryAllAfterPeerLim,
		s.selectDurableLeaseByStr,
		s.getEventsBatchFull,
	} {
		if st != nil {
			_ = st.Close()
		}
	}
}

type Log struct {
	db             *sql.DB
	readDB         *sql.DB
	readStmts      logReadStmts
	dbPath         string
	blobDir        string
	privKey        ed25519.PrivateKey
	peerID         [32]byte
	clock          *Clock
	maxBlobSize    int64
	memBlobMu      sync.RWMutex
	memBlobs       map[[32]byte][]byte
	subMu          sync.RWMutex
	nextID         uint64
	subs           map[uint64]*subscriber
	compactMu      sync.Mutex
	closeMu        sync.Mutex
	closed         bool
	closedAtomic   atomic.Bool
	eventCount         atomic.Int64
	localAppendGen     atomic.Uint64
	remoteIngestGen    atomic.Uint64
	ed25519VerifyCount atomic.Int64
	idIdx              idIndex
	suppressedMu       sync.Mutex
	peerSuppressed     map[[32]byte]*peerSuppressedSet
	hasSuppressedPeers atomic.Bool
	entityCacheMu      sync.RWMutex
	entityCacheGen uint64
	entityByKey    map[entityKey]cachedEntityLookup
	entityListLive map[string][]EntityState
	entityListAll  map[string][]EntityState
	appendGC       *appendGroupCommitter

	maintMu       sync.RWMutex
	maintRuns     uint64
	maintErrors   uint64
	maintBusy     uint64
	lastMaint     MaintenanceReport
	diagHookMu    sync.RWMutex
	diagHook      StorageDiagHook
}

type cachedEntityLookup struct {
	state EntityState
	ok    bool
}

func (l *Log) invalidateEntityCache() {
	l.entityCacheMu.Lock()
	l.entityCacheGen++
	l.entityByKey = nil
	l.entityListLive = nil
	l.entityListAll = nil
	l.entityCacheMu.Unlock()
}

// LocalAppendGen returns a monotonically increasing generation counter that
// increments whenever new local events are committed via AppendLocal or
// AppendLocalBatch. Callers can snapshot this before and after an asynchronous
// peer sync to detect local writes that arrived mid-flight and schedule a
// trailing re-sync.
func (l *Log) LocalAppendGen() uint64 {
	if l == nil {
		return 0
	}
	return l.localAppendGen.Load()
}

// RemoteIngestGen returns a monotonically increasing generation counter that
// increments whenever new events are committed via appendBatchReturning
// (Reconcile or AppendBatch). Replay callers use this to guarantee that the
// ReceivedEvents fast path never skips events committed by a prior partial
// reconcile or a concurrent peer reconcile.
func (l *Log) RemoteIngestGen() uint64 {
	if l == nil {
		return 0
	}
	return l.remoteIngestGen.Load()
}

func buildSQLiteDSN(dbPath string) (string, error) {
	if dbPath == "" || dbPath == ":memory:" {
		return "file::memory:?_pragma=busy_timeout(5000)&_pragma=synchronous(NORMAL)&_pragma=foreign_keys(ON)&_pragma=cache_size(-8000)&_pragma=temp_store(MEMORY)", nil
	}
	absPath, err := filepath.Abs(dbPath)
	if err != nil {
		return "", err
	}
	slash := filepath.ToSlash(absPath)
	if !strings.HasPrefix(slash, "/") {
		slash = "/" + slash
	}
	u := url.URL{Scheme: "file", Path: slash, RawQuery: "_pragma=busy_timeout(5000)&_pragma=journal_mode(WAL)&_pragma=synchronous(NORMAL)&_pragma=foreign_keys(ON)&_pragma=cache_size(-8000)&_pragma=temp_store(MEMORY)&_pragma=mmap_size(67108864)&_pragma=wal_autocheckpoint(4000)"}
	return u.String(), nil
}
func buildSQLiteReadOnlyDSN(dbPath string) (string, error) {
	absPath, err := filepath.Abs(dbPath)
	if err != nil {
		return "", err
	}
	slash := filepath.ToSlash(absPath)
	if !strings.HasPrefix(slash, "/") {
		slash = "/" + slash
	}
	u := url.URL{Scheme: "file", Path: slash, RawQuery: "mode=ro&_pragma=query_only(ON)&_pragma=busy_timeout(5000)&_pragma=cache_size(-4000)&_pragma=temp_store(MEMORY)&_pragma=mmap_size(16777216)"}
	return u.String(), nil
}
func (l *Log) reader() *sql.DB {
	if l != nil && l.readDB != nil {
		return l.readDB
	}
	return l.db
}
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
	cfg := openConfig{maxBlobSize: defaultMaxBlobSize}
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
	var maxMs int64
	var maxSeq uint32
	if err := db.QueryRow(`SELECT hlc_ms, hlc_seq FROM events ORDER BY hlc_ms DESC, hlc_seq DESC LIMIT 1`).Scan(&maxMs, &maxSeq); err == nil {
		clk.Restore(HLC{PhysicalMs: maxMs, Logical: maxSeq, Peer: peerID})
	}
	var readDB *sql.DB
	if dbPath != ":memory:" {
		if roDSN, rerr := buildSQLiteReadOnlyDSN(dbPath); rerr == nil {
			if rdb, oerr := sql.Open("sqlite", roDSN); oerr == nil {
				rdb.SetMaxOpenConns(4)
				rdb.SetMaxIdleConns(4)
				rdb.SetConnMaxIdleTime(30 * time.Second)
				if rdb.Ping() == nil {
					readDB = rdb
				} else {
					_ = rdb.Close()
				}
			}
		}
	}
	keyCopy := make(ed25519.PrivateKey, len(privKey))
	copy(keyCopy, privKey)
	l := &Log{db: db, readDB: readDB, dbPath: dbPath, blobDir: cfg.blobDir, privKey: keyCopy, peerID: peerID, clock: clk, maxBlobSize: cfg.maxBlobSize, subs: make(map[uint64]*subscriber)}
	l.appendGC = newAppendGroupCommitter(l, defaultAppendGCMaxBatch)
	l.readStmts.init(l.reader())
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
func (l *Log) PeerID() [32]byte {
	return l.peerID
}
func (l *Log) Clock() *Clock {
	return l.clock
}
func (l *Log) DBPath() string {
	return l.dbPath
}
func (l *Log) BlobDir() string {
	return l.blobDir
}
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
	l.closedAtomic.Store(true)
	l.closeMu.Unlock()
	if l.appendGC != nil {
		l.appendGC.close()
	}
	l.subMu.Lock()
	for id, sub := range l.subs {
		close(sub.ch)
		delete(l.subs, id)
	}
	l.subMu.Unlock()
	l.invalidateEntityCache()
	l.readStmts.close()
	var closeErr error
	if l.readDB != nil {
		closeErr = l.readDB.Close()
	}
	if l.db != nil {
		if err := l.db.Close(); err != nil && closeErr == nil {
			closeErr = err
		}
	}
	return closeErr
}
func (l *Log) ensureOpen() error {
	if l == nil || l.closedAtomic.Load() {
		return ErrLogClosed
	}
	return nil
}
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
	l.subs[id] = &subscriber{id: id, prefix: streamPrefix, ch: ch}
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

type LocalEventInput struct {
	StreamID string
	Kind     string
	Payload  []byte
}

func (l *Log) AppendLocal(ctx context.Context, streamID, kind string, payload []byte) (Event, error) {
	if err := l.ensureOpen(); err != nil {
		return Event{}, err
	}
	hlc := l.clock.Now()
	ev, err := signEventWithPeer(l.privKey, l.peerID, streamID, hlc, kind, payload)
	if err != nil {
		return Event{}, err
	}
	if l.appendGC != nil {
		_, err = l.appendGC.submit(ctx, ev, false)
		if err != nil {
			return Event{}, err
		}
		return ev, nil
	}
	inserted, err := l.insertEventDirect(ctx, ev, false)
	if err != nil {
		return Event{}, err
	}
	if inserted {
		l.localAppendGen.Add(1)
		l.notifySubscribers(ev)
	}
	return ev, nil
}
func (l *Log) AppendLocalBatch(ctx context.Context, items []LocalEventInput) ([]Event, error) {
	if err := l.ensureOpen(); err != nil {
		return nil, err
	}
	if len(items) == 0 {
		return nil, nil
	}
	signed := make([]Event, len(items))
	for i, item := range items {
		hlc := l.clock.Now()
		ev, err := signEventWithPeer(l.privKey, l.peerID, item.StreamID, hlc, item.Kind, item.Payload)
		if err != nil {
			return nil, err
		}
		signed[i] = ev
	}
	tx, err := l.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, fmt.Errorf("begin local event batch tx: %w", err)
	}
	defer func() { _ = tx.Rollback() }()
	insStmt, err := tx.PrepareContext(ctx, `
		INSERT OR IGNORE INTO events(event_id, stream_id, hlc_ms, hlc_seq, author_peer, kind, payload, sig)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?)
	`)
	if err != nil {
		return nil, fmt.Errorf("prepare local event insert: %w", err)
	}
	defer insStmt.Close()
	bp := newBatchProjector(tx, false)
	defer bp.Close()
	newlyInserted := make([]Event, 0, len(signed))
	anyProjected := false
	for _, ev := range signed {
		payload := ev.Payload
		if payload == nil {
			payload = []byte{}
		}
		res, err := insStmt.ExecContext(ctx, ev.ID[:], ev.StreamID, ev.HLC.PhysicalMs, ev.HLC.Logical, ev.AuthorPeer[:], ev.Kind, payload, ev.Sig)
		if err != nil {
			return nil, fmt.Errorf("insert local event: %w", err)
		}
		affected, err := res.RowsAffected()
		if err != nil {
			return nil, fmt.Errorf("local event rows affected: %w", err)
		}
		if affected == 0 {
			continue
		}
		projected, err := bp.project(ctx, ev)
		if err != nil {
			return nil, fmt.Errorf("project local event %s: %w", ev.IDHex(), err)
		}
		if projected {
			anyProjected = true
		}
		newlyInserted = append(newlyInserted, ev)
	}
	if err := bp.flush(ctx); err != nil {
		return nil, fmt.Errorf("flush local event projections: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return nil, fmt.Errorf("commit local event batch tx: %w", err)
	}
	if len(newlyInserted) > 0 {
		if anyProjected {
			l.invalidateEntityCache()
		}
		l.eventCount.Add(int64(len(newlyInserted)))
		l.localAppendGen.Add(1)
		l.remoteIngestGen.Add(1)
		ids := make([][32]byte, len(newlyInserted))
		for i := range newlyInserted {
			ids[i] = newlyInserted[i].ID
		}
		l.idIdx.addBatch(ids)
		l.evictSuppressedIDsAllPeers(ids)
		for _, ev := range newlyInserted {
			l.notifySubscribers(ev)
		}
	}
	return signed, nil
}
func (l *Log) Append(ctx context.Context, ev Event) (bool, error) {
	if err := l.ensureOpen(); err != nil {
		return false, err
	}
	if err := VerifyEvent(ev); err != nil {
		return false, err
	}
	if l.appendGC != nil {
		return l.appendGC.submit(ctx, ev, true)
	}
	inserted, err := l.insertEventDirect(ctx, ev, true)
	if err != nil {
		return false, err
	}
	if inserted {
		l.localAppendGen.Add(1)
		l.notifySubscribers(ev)
	}
	return inserted, nil
}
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
	inserted, _, err := l.appendBatchReturningDetailed(ctx, events)
	return inserted, err
}
func (l *Log) appendBatchReturningDetailed(ctx context.Context, events []Event) ([]Event, [][32]byte, error) {
	if err := l.ensureOpen(); err != nil {
		return nil, nil, err
	}
	if len(events) == 0 {
		return nil, nil, nil
	}
	toVerify, preSuppressed, err := l.preFilterSupersededDurableLeases(ctx, events)
	if err != nil {
		return nil, nil, fmt.Errorf("pre-filter superseded durable leases: %w", err)
	}
	if len(toVerify) > 0 {
		l.ed25519VerifyCount.Add(int64(len(toVerify)))
		if err := verifyEventsParallel(toVerify); err != nil {
			return nil, nil, err
		}
	}
	if len(toVerify) == 0 {
		return nil, preSuppressed, nil
	}
	candidates, usedIdx := l.idIdx.filterNew(toVerify)
	if usedIdx && len(candidates) == 0 {
		return nil, preSuppressed, nil
	}
	if !usedIdx {
		candidates = toVerify
	}
	tx, err := l.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, nil, fmt.Errorf("begin event batch tx: %w", err)
	}
	defer func() { _ = tx.Rollback() }()
	insStmt, err := tx.PrepareContext(ctx, `
		INSERT OR IGNORE INTO events(event_id, stream_id, hlc_ms, hlc_seq, author_peer, kind, payload, sig)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?)
	`)
	if err != nil {
		return nil, nil, fmt.Errorf("prepare event insert: %w", err)
	}
	defer insStmt.Close()
	var newEvents []Event
	if usedIdx {
		newEvents = make([]Event, 0, len(candidates))
		for _, ev := range candidates {
			if err := l.clock.ValidateDrift(ev.HLC); err != nil {
				return nil, nil, err
			}
			newEvents = append(newEvents, ev)
		}
	} else {
		checkStmt, err := tx.PrepareContext(ctx, `SELECT 1 FROM events WHERE event_id = ? LIMIT 1`)
		if err != nil {
			return nil, nil, fmt.Errorf("prepare duplicate check: %w", err)
		}
		defer checkStmt.Close()
		for _, ev := range candidates {
			var exists int
			err := checkStmt.QueryRowContext(ctx, ev.ID[:]).Scan(&exists)
			if err == nil {
				continue
			}
			if !errors.Is(err, sql.ErrNoRows) {
				return nil, nil, fmt.Errorf("check duplicate event: %w", err)
			}
			if err := l.clock.ValidateDrift(ev.HLC); err != nil {
				return nil, nil, err
			}
			newEvents = append(newEvents, ev)
		}
	}
	var txSuppressed [][32]byte
	newEvents, txSuppressed, err = filterSupersededDurableLeasesTxDetailed(ctx, tx, newEvents)
	if err != nil {
		return nil, nil, fmt.Errorf("filter superseded durable leases: %w", err)
	}
	bp := newBatchProjector(tx, false)
	defer bp.Close()
	var newlyInserted []Event
	anyProjected := false
	for _, ev := range newEvents {
		if _, err := l.clock.Observe(ev.HLC); err != nil {
			return nil, nil, err
		}
		payload := ev.Payload
		if payload == nil {
			payload = []byte{}
		}
		res, err := insStmt.ExecContext(ctx, ev.ID[:], ev.StreamID, ev.HLC.PhysicalMs, ev.HLC.Logical, ev.AuthorPeer[:], ev.Kind, payload, ev.Sig)
		if err != nil {
			return nil, nil, fmt.Errorf("insert event: %w", err)
		}
		affected, err := res.RowsAffected()
		if err != nil {
			return nil, nil, fmt.Errorf("event rows affected: %w", err)
		}
		if affected == 0 {
			continue
		}
		projected, err := bp.project(ctx, ev)
		if err != nil {
			return nil, nil, fmt.Errorf("project event %s: %w", ev.IDHex(), err)
		}
		if projected {
			anyProjected = true
		}
		newlyInserted = append(newlyInserted, ev)
	}
	if err := bp.flush(ctx); err != nil {
		return nil, nil, fmt.Errorf("flush event projections: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return nil, nil, fmt.Errorf("commit event batch tx: %w", err)
	}
	if len(newlyInserted) > 0 {
		if anyProjected {
			l.invalidateEntityCache()
		}
		l.eventCount.Add(int64(len(newlyInserted)))
		l.localAppendGen.Add(1)
		l.remoteIngestGen.Add(1)
		ids := make([][32]byte, len(newlyInserted))
		for i := range newlyInserted {
			ids[i] = newlyInserted[i].ID
		}
		l.idIdx.addBatch(ids)
		l.evictSuppressedIDsAllPeers(ids)
	}
	for _, ev := range newlyInserted {
		l.notifySubscribers(ev)
	}
	suppressed := preSuppressed
	if len(txSuppressed) > 0 {
		suppressed = append(suppressed, txSuppressed...)
	}
	return newlyInserted, suppressed, nil
}
func (l *Log) insertEventDirect(ctx context.Context, ev Event, observeClock bool) (bool, error) {
	if exists, ready := l.idIdx.contains(ev.ID); ready && exists {
		return false, nil
	}
	tx, err := l.db.BeginTx(ctx, nil)
	if err != nil {
		return false, fmt.Errorf("begin event tx: %w", err)
	}
	defer func() { _ = tx.Rollback() }()
	if _, ready := l.idIdx.contains(ev.ID); !ready {
		var exists int
		err = tx.QueryRowContext(ctx, `SELECT 1 FROM events WHERE event_id = ? LIMIT 1`, ev.ID[:]).Scan(&exists)
		if err == nil {
			return false, nil
		}
		if !errors.Is(err, sql.ErrNoRows) {
			return false, fmt.Errorf("check duplicate event: %w", err)
		}
	}
	if observeClock {
		if err := l.clock.ValidateDrift(ev.HLC); err != nil {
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
	if observeClock {
		if _, err := l.clock.Observe(ev.HLC); err != nil {
			return false, err
		}
	}
	projected, err := projectEventTx(ctx, tx, ev)
	if err != nil {
		return false, fmt.Errorf("project event %s: %w", ev.IDHex(), err)
	}
	if err := tx.Commit(); err != nil {
		return false, fmt.Errorf("commit event tx: %w", err)
	}
	if projected {
		l.invalidateEntityCache()
	}
	l.eventCount.Add(1)
	l.idIdx.add(ev.ID)
	l.evictSuppressedIDsAllPeers([][32]byte{ev.ID})
	return true, nil
}
func scanEventRow(scanner interface{ Scan(...any) error }) (Event, error) {
	var (
		ev        Event
		idBytes   []byte
		peerBytes []byte
		hlcSeq    int64
	)
	if err := scanner.Scan(&idBytes, &ev.StreamID, &ev.HLC.PhysicalMs, &hlcSeq, &peerBytes, &ev.Kind, &ev.Payload, &ev.Sig); err != nil {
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

// scanEventRows scans from an active *sql.Rows cursor using caller-owned RawBytes
// buffers so event_id and author_peer do not allocate per row.
// Must NOT be used with *sql.Row (Row.Scan rejects sql.RawBytes).
func scanEventRows(rows *sql.Rows, idBytes, peerBytes *sql.RawBytes) (Event, error) {
	var (
		ev     Event
		hlcSeq int64
	)
	if err := rows.Scan(idBytes, &ev.StreamID, &ev.HLC.PhysicalMs, &hlcSeq, peerBytes, &ev.Kind, &ev.Payload, &ev.Sig); err != nil {
		return Event{}, err
	}
	if len(*idBytes) != 32 || len(*peerBytes) != 32 {
		return Event{}, fmt.Errorf("corrupt event key lengths: id=%d peer=%d", len(*idBytes), len(*peerBytes))
	}
	copy(ev.ID[:], *idBytes)
	copy(ev.AuthorPeer[:], *peerBytes)
	ev.HLC.Logical = uint32(hlcSeq)
	ev.HLC.Peer = ev.AuthorPeer
	return ev, nil
}
func (l *Log) GetEvent(ctx context.Context, id [32]byte) (Event, bool, error) {
	if err := l.ensureOpen(); err != nil {
		return Event{}, false, err
	}
	var row *sql.Row
	if l.readStmts.getEvent != nil {
		row = l.readStmts.getEvent.QueryRowContext(ctx, id[:])
	} else {
		row = l.reader().QueryRowContext(ctx, `
			SELECT event_id, stream_id, hlc_ms, hlc_seq, author_peer, kind, payload, sig
			FROM events
			WHERE event_id = ?
		`, id[:])
	}
	ev, err := scanEventRow(row)
	if errors.Is(err, sql.ErrNoRows) {
		return Event{}, false, nil
	}
	if err != nil {
		return Event{}, false, err
	}
	return ev, true, nil
}
func (l *Log) queryEvents(ctx context.Context, stmt, stmtLim *sql.Stmt, fallbackSQL string, limit int, args ...any) ([]Event, error) {
	var (
		rows *sql.Rows
		err  error
	)
	if limit > 0 {
		args = append(args, limit)
		if stmtLim != nil {
			rows, err = stmtLim.QueryContext(ctx, args...)
		} else {
			rows, err = l.reader().QueryContext(ctx, fallbackSQL+` LIMIT ?`, args...)
		}
	} else if stmt != nil {
		rows, err = stmt.QueryContext(ctx, args...)
	} else {
		rows, err = l.reader().QueryContext(ctx, fallbackSQL, args...)
	}
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	initCap := 16
	if limit > 0 && limit < 256 {
		initCap = limit
	} else if limit >= 256 {
		initCap = 256
	}
	out := make([]Event, 0, initCap)
	var idBytes, peerBytes sql.RawBytes
	for rows.Next() {
		ev, err := scanEventRows(rows, &idBytes, &peerBytes)
		if err != nil {
			return nil, err
		}
		out = append(out, ev)
	}
	return out, rows.Err()
}
func (l *Log) QueryStream(ctx context.Context, streamID string, afterHLC HLC, limit int) ([]Event, error) {
	if err := l.ensureOpen(); err != nil {
		return nil, err
	}
	if afterHLC.IsZero() {
		return l.queryEvents(ctx, l.readStmts.queryStreamAll, l.readStmts.queryStreamAllLim, sqlQueryStreamAll, limit, streamID)
	}
	if afterHLC.Peer == [32]byte{} {
		return l.queryEvents(ctx, l.readStmts.queryStreamAfterHLC, l.readStmts.queryStreamAfterHLCLim, sqlQueryStreamAfterHLC, limit, streamID, afterHLC.PhysicalMs, afterHLC.Logical)
	}
	return l.queryEvents(ctx, l.readStmts.queryStreamAfterPeer, l.readStmts.queryStreamAfterPeerLim, sqlQueryStreamAfterPeer, limit, streamID, afterHLC.PhysicalMs, afterHLC.Logical, afterHLC.Peer[:])
}
func (l *Log) QueryStreamAfterCursor(ctx context.Context, streamID string, after StreamCursor, limit int) ([]Event, error) {
	if err := l.ensureOpen(); err != nil {
		return nil, err
	}
	if after.IsZero() {
		return l.QueryStream(ctx, streamID, HLC{}, limit)
	}
	return l.queryEvents(ctx, l.readStmts.queryStreamAfterCur, l.readStmts.queryStreamAfterCurLim, sqlQueryStreamAfterCur, limit, streamID, after.HLCMs, after.HLCSeq, after.AuthorPeer[:], after.EventID[:])
}
func (l *Log) QueryAll(ctx context.Context, afterHLC HLC, limit int) ([]Event, error) {
	if err := l.ensureOpen(); err != nil {
		return nil, err
	}
	if afterHLC.IsZero() {
		return l.queryEvents(ctx, l.readStmts.queryAll, l.readStmts.queryAllLim, sqlQueryAllEvents, limit)
	}
	if afterHLC.Peer == [32]byte{} {
		return l.queryEvents(ctx, l.readStmts.queryAllAfterHLC, l.readStmts.queryAllAfterHLCLim, sqlQueryAllAfterHLC, limit, afterHLC.PhysicalMs, afterHLC.Logical)
	}
	return l.queryEvents(ctx, l.readStmts.queryAllAfterPeer, l.readStmts.queryAllAfterPeerLim, sqlQueryAllAfterPeer, limit, afterHLC.PhysicalMs, afterHLC.Logical, afterHLC.Peer[:])
}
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
	if len(ids) == 1 {
		ev, ok, err := l.GetEvent(ctx, ids[0])
		if err != nil {
			return nil, err
		}
		if !ok {
			return []Event{}, nil
		}
		return []Event{ev}, nil
	}
	loaded := make([]Event, 0, len(ids))
	idxByID := make(map[[32]byte]int, len(ids))
	argsCap := len(ids)
	if argsCap > eventBatchChunkSize {
		argsCap = eventBatchChunkSize
	}
	args := make([]any, argsCap)
	var idBytes, peerBytes sql.RawBytes
	for start := 0; start < len(ids); start += eventBatchChunkSize {
		end := start + eventBatchChunkSize
		if end > len(ids) {
			end = len(ids)
		}
		chunk := ids[start:end]
		chunkArgs := args[:len(chunk)]
		for i := range chunk {
			chunkArgs[i] = chunk[i][:]
		}
		var (
			rows *sql.Rows
			err  error
		)
		if len(chunk) == eventBatchChunkSize && l.readStmts.getEventsBatchFull != nil {
			rows, err = l.readStmts.getEventsBatchFull.QueryContext(ctx, chunkArgs...)
		} else {
			ph := eventBatchPlaceholders[:len(chunk)*2-1]
			rows, err = l.reader().QueryContext(ctx, sqlSelectEventsBase+` WHERE event_id IN (`+ph+`)`, chunkArgs...)
		}
		if err != nil {
			return nil, err
		}
		for rows.Next() {
			ev, serr := scanEventRows(rows, &idBytes, &peerBytes)
			if serr != nil {
				_ = rows.Close()
				return nil, serr
			}
			idxByID[ev.ID] = len(loaded)
			loaded = append(loaded, ev)
		}
		if rerr := rows.Err(); rerr != nil {
			_ = rows.Close()
			return nil, rerr
		}
		_ = rows.Close()
	}
	if len(loaded) == len(ids) {
		inOrder := true
		for i := range ids {
			if loaded[i].ID != ids[i] {
				inOrder = false
				break
			}
		}
		if inOrder {
			return loaded, nil
		}
	}
	out := make([]Event, 0, len(ids))
	for _, id := range ids {
		if idx, ok := idxByID[id]; ok {
			out = append(out, loaded[idx])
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
	initCap := 0
	if n := l.eventCount.Load(); n > 0 {
		initCap = int(n)
	}
	ids := make([][32]byte, 0, initCap)
	var b sql.RawBytes
	for rows.Next() {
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
func (l *Log) ListEventIDs(ctx context.Context) ([][32]byte, error) {
	if err := l.ensureOpen(); err != nil {
		return nil, err
	}
	if ids, ok := l.idIdx.listInRange(nil, nil); ok {
		return ids, nil
	}
	return l.loadAllEventIDsFromDB(ctx)
}
