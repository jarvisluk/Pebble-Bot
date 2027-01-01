package state

import (
	"bot-hub/internal/vault"
	"database/sql"
	"maps"
	"strings"
	"sync"
	"sync/atomic"
)

type rowScanner interface {
	Scan(dest ...any) error
}

type sqlExecutor interface {
	Exec(query string, args ...any) (sql.Result, error)
}

type sqlRowQuerier interface {
	QueryRow(query string, args ...any) *sql.Row
}

func scanAllRows[T any](rows *sql.Rows, scan func(rowScanner) (T, error), initCap int) ([]T, error) {
	defer rows.Close()
	out := make([]T, 0, initCap)
	for rows.Next() {
		item, err := scan(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, item)
	}
	return out, rows.Err()
}

type optVal[T any] struct {
	val T
	ok  bool
}

type versionedCacheEntry[V any] struct {
	ver uint64
	val V
}

// versionedCache is a lock-free-invalidated read-through cache.
// Any writer calls bump() after committing to SQLite; readers capture the
// generation before querying and only populate the cache if no write raced.
type versionedCache[K comparable, V any] struct {
	ver atomic.Uint64
	mu  sync.RWMutex
	m   map[K]versionedCacheEntry[V]
}

func (c *versionedCache[K, V]) bump() {
	c.ver.Add(1)
}

func (c *versionedCache[K, V]) get(key K) (V, uint64, bool) {
	ver := c.ver.Load() + 1
	c.mu.RLock()
	ent, ok := c.m[key]
	c.mu.RUnlock()
	if ok && ent.ver == ver {
		return ent.val, ver, true
	}
	var zero V
	return zero, ver, false
}

func (c *versionedCache[K, V]) put(key K, ver uint64, val V, maxEntries int) {
	if c.ver.Load()+1 != ver {
		return
	}
	c.mu.Lock()
	if c.ver.Load()+1 == ver {
		if c.m == nil || len(c.m) >= maxEntries {
			c.m = make(map[K]versionedCacheEntry[V], min(maxEntries, 16))
		}
		c.m[key] = versionedCacheEntry[V]{ver: ver, val: val}
	}
	c.mu.Unlock()
}

// swap atomically advances the generation and replaces the cached value only if
// no other writer bumped the generation since expectedVer was observed.
func (c *versionedCache[K, V]) swap(key K, expectedVer uint64, val V, maxEntries int) {
	c.mu.Lock()
	nextVer := c.ver.Add(1) + 1
	if nextVer == expectedVer+1 {
		if c.m == nil || len(c.m) >= maxEntries {
			c.m = make(map[K]versionedCacheEntry[V], min(maxEntries, 16))
		}
		c.m[key] = versionedCacheEntry[V]{ver: nextVer, val: val}
	}
	c.mu.Unlock()
}

type harnessBindingCacheKey struct {
	ownerKind string
	ownerID   string
	harness   string
}

type harnessBindingListKey struct {
	ownerKind string
	ownerID   string
}

type pushDevicesSnapshot struct {
	list []PushDevice
	byID map[string]PushDevice
}

type syncFilesSnapshot struct {
	list   []SyncFileRecord
	byPath map[string]SyncFileRecord
}

type portableMetaSnapshot struct {
	raw    string
	state  PortableMetaState
	exists bool
}

type cacheWindowProfilesSnapshot struct {
	list            []CacheWindowProfile
	byKey           map[string]CacheWindowProfile
	lowerByKey      map[string]int
	profileTTLByKey map[string]int
}

type vaultRecordsSnapshot struct {
	all    []vault.StoredRecord
	active []vault.StoredRecord
	byID   map[string]vault.StoredRecord
}

type pendingDelivCacheKey struct {
	targetKind string
	targetID   string
}

type routinePairKey struct {
	botID     string
	routineID string
}

type rippleListCacheKey struct {
	botID  string
	status string
	limit  int
}

func cloneRipples(in []Ripple) []Ripple {
	if len(in) == 0 {
		return nil
	}
	out := make([]Ripple, len(in))
	copy(out, in)
	return out
}

func cloneRipplePost(p *RipplePost) *RipplePost {
	if p == nil {
		return nil
	}
	cp := *p
	if len(p.Mentions) > 0 {
		cp.Mentions = append([]string(nil), p.Mentions...)
	}
	if len(p.Attachments) > 0 {
		m := make(map[string]any, len(p.Attachments))
		for k, v := range p.Attachments {
			m[k] = cloneAnyValue(v)
		}
		cp.Attachments = m
	}
	return &cp
}

func cloneAttachmentRecord(rec AttachmentRecord) AttachmentRecord {
	if len(rec.Meta.CSVColumns) > 0 {
		rec.Meta.CSVColumns = append([]string(nil), rec.Meta.CSVColumns...)
	}
	if len(rec.Meta.ArchiveEntries) > 0 {
		rec.Meta.ArchiveEntries = append([]string(nil), rec.Meta.ArchiveEntries...)
	}
	return rec
}

func cloneSyncConflicts(in []SyncConflict) []SyncConflict {
	if len(in) == 0 {
		return nil
	}
	out := make([]SyncConflict, len(in))
	copy(out, in)
	return out
}

func cloneTrashedBots(in []TrashedBotRecord) []TrashedBotRecord {
	out := make([]TrashedBotRecord, len(in))
	copy(out, in)
	return out
}

func cloneRoutineAckMap(in map[string]RoutineErrorAck) map[string]RoutineErrorAck {
	if len(in) == 0 {
		return make(map[string]RoutineErrorAck)
	}
	return maps.Clone(in)
}

func cloneVaultRecord(r vault.StoredRecord) vault.StoredRecord {
	if len(r.Hosts) > 0 {
		r.Hosts = append([]string(nil), r.Hosts...)
	}
	if len(r.EnvKeys) > 0 {
		r.EnvKeys = append([]string(nil), r.EnvKeys...)
	}
	if len(r.Tags) > 0 {
		r.Tags = append([]string(nil), r.Tags...)
	}
	if len(r.AllowedBots) > 0 {
		r.AllowedBots = append([]string(nil), r.AllowedBots...)
	}
	if len(r.PasskeyTransports) > 0 {
		r.PasskeyTransports = append([]string(nil), r.PasskeyTransports...)
	}
	return r
}

func cloneVaultRecords(in []vault.StoredRecord) []vault.StoredRecord {
	if len(in) == 0 {
		return nil
	}
	out := make([]vault.StoredRecord, len(in))
	for i := range in {
		out[i] = cloneVaultRecord(in[i])
	}
	return out
}

func clonePortableMetaState(st PortableMetaState) PortableMetaState {
	out := PortableMetaState{
		PrimaryBotID:           st.PrimaryBotID,
		PrimaryBotUpdatedAt:    st.PrimaryBotUpdatedAt,
		Bots:                   make(map[string]PortableBotMeta, len(st.Bots)),
		Projects:               make(map[string]PortableProjectMeta, len(st.Projects)),
		SettingsFieldUpdatedAt: maps.Clone(st.SettingsFieldUpdatedAt),
		SettingsFieldDigests:   maps.Clone(st.SettingsFieldDigests),
	}
	for k, v := range st.Bots {
		if v.Schedules != nil {
			v.Schedules = maps.Clone(v.Schedules)
		}
		if v.FieldUpdatedAt != nil {
			v.FieldUpdatedAt = maps.Clone(v.FieldUpdatedAt)
		}
		if v.FieldDigests != nil {
			v.FieldDigests = maps.Clone(v.FieldDigests)
		}
		out.Bots[k] = v
	}
	for k, v := range st.Projects {
		out.Projects[k] = v
	}
	return out
}

func clonePushDevice(d PushDevice) PushDevice {
	if d.ActivityTokens != nil {
		d.ActivityTokens = maps.Clone(d.ActivityTokens)
	} else {
		d.ActivityTokens = make(map[string]string)
	}
	return d
}

func clonePushDevices(in []PushDevice) []PushDevice {
	if len(in) == 0 {
		return nil
	}
	out := make([]PushDevice, len(in))
	for i, d := range in {
		out[i] = clonePushDevice(d)
	}
	return out
}

func cloneAnyValue(v any) any {
	switch x := v.(type) {
	case map[string]any:
		cp := make(map[string]any, len(x))
		for k, val := range x {
			cp[k] = cloneAnyValue(val)
		}
		return cp
	case []any:
		cp := make([]any, len(x))
		for i, val := range x {
			cp[i] = cloneAnyValue(val)
		}
		return cp
	default:
		return v
	}
}

func cloneStageRef(ref *StageRef) *StageRef {
	if ref == nil {
		return nil
	}
	cp := *ref
	if ref.Closable != nil {
		b := *ref.Closable
		cp.Closable = &b
	}
	if len(ref.Payload) > 0 {
		p := make(map[string]any, len(ref.Payload))
		for k, v := range ref.Payload {
			p[k] = cloneAnyValue(v)
		}
		cp.Payload = p
	}
	return &cp
}

func routineErrCacheKey(botID string, routineIDs, watchRoutineIDs []string) string {
	var b strings.Builder
	b.Grow(len(botID) + 2 + len(routineIDs)*12 + len(watchRoutineIDs)*12)
	b.WriteString(botID)
	b.WriteByte(0)
	for i, id := range routineIDs {
		if i > 0 {
			b.WriteByte(1)
		}
		b.WriteString(id)
	}
	b.WriteByte(0)
	for i, id := range watchRoutineIDs {
		if i > 0 {
			b.WriteByte(1)
		}
		b.WriteString(id)
	}
	return b.String()
}
