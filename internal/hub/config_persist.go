package hub

import (
	"bot-hub/internal/config"
	"fmt"
	"os"
	"sync"
	"time"
)

const defaultConfigPersistCoalesceDelay = 25 * time.Millisecond

type configPersistOp struct {
	key string
	fn  func(raw *config.HubConfig) error
}

// configPersistFlusher coalesces frequent in-memory settings mutations into
// batched, crash-safe atomic config.UpdateRaw (tmpfile + fsync + rename) writes
// without blocking the hot path or holding h.lanesMu during disk I/O.
type configPersistFlusher struct {
	mu            sync.Mutex
	execMu        sync.Mutex
	ops           []configPersistOp
	cfgPath       string
	projectRoot   string
	timer         *time.Timer
	coalesceDelay time.Duration
	batchDepth    int
	needsFsync    bool
	closed        bool
}

func newConfigPersistFlusher() *configPersistFlusher {
	return &configPersistFlusher{
		coalesceDelay: defaultConfigPersistCoalesceDelay,
	}
}

func (f *configPersistFlusher) enqueue(cfgPath, projectRoot, key string, fn func(raw *config.HubConfig) error) {
	if f == nil || cfgPath == "" || fn == nil {
		return
	}
	f.mu.Lock()
	if f.closed {
		f.mu.Unlock()
		f.execMu.Lock()
		_ = config.UpdateRaw(&config.HubConfig{ConfigPath: cfgPath, ProjectRoot: projectRoot}, fn)
		f.execMu.Unlock()
		return
	}
	f.cfgPath = cfgPath
	f.projectRoot = projectRoot
	if key != "" {
		// Remove any older pending op with the same key and append at the end
		// to preserve causal ordering relative to unkeyed ops while coalescing.
		for i := range f.ops {
			if f.ops[i].key == key {
				f.ops = append(f.ops[:i], f.ops[i+1:]...)
				break
			}
		}
	}
	f.ops = append(f.ops, configPersistOp{key: key, fn: fn})
	if f.batchDepth == 0 && f.timer == nil {
		delay := f.coalesceDelay
		if delay <= 0 {
			delay = defaultConfigPersistCoalesceDelay
		}
		f.timer = time.AfterFunc(delay, func() {
			_ = f.flush()
		})
	}
	f.mu.Unlock()
}

func (f *configPersistFlusher) flush() error {
	if f == nil {
		return nil
	}
	f.execMu.Lock()
	f.mu.Lock()
	if f.timer != nil {
		f.timer.Stop()
		f.timer = nil
	}
	if len(f.ops) == 0 {
		needSync := f.needsFsync
		f.needsFsync = false
		cfgPath := f.cfgPath
		f.mu.Unlock()
		f.execMu.Unlock()
		if needSync && cfgPath != "" {
			return config.SyncFile(cfgPath)
		}
		return nil
	}
	ops := f.ops
	f.ops = nil
	f.needsFsync = false
	cfgPath, projectRoot := f.cfgPath, f.projectRoot
	f.mu.Unlock()
	defer f.execMu.Unlock()

	if cfgPath == "" {
		return nil
	}
	return config.UpdateRaw(&config.HubConfig{ConfigPath: cfgPath, ProjectRoot: projectRoot}, func(raw *config.HubConfig) error {
		for _, op := range ops {
			if err := op.fn(raw); err != nil {
				return err
			}
		}
		return nil
	})
}

// flushNoSync drains pending config mutations via atomic tmpfile+rename without
// blocking on fsync (~30-50us), making changes immediately visible to on-disk
// readers while scheduling a background coalesced fsync for crash durability.
func (f *configPersistFlusher) flushNoSync() error {
	if f == nil {
		return nil
	}
	f.execMu.Lock()
	defer f.execMu.Unlock()
	f.mu.Lock()
	if len(f.ops) == 0 {
		f.mu.Unlock()
		return nil
	}
	ops := f.ops
	f.ops = nil
	cfgPath, projectRoot := f.cfgPath, f.projectRoot
	f.needsFsync = true
	if !f.closed && f.timer == nil {
		delay := f.coalesceDelay
		if delay <= 0 {
			delay = defaultConfigPersistCoalesceDelay
		}
		f.timer = time.AfterFunc(delay, func() {
			_ = f.flush()
		})
	}
	f.mu.Unlock()

	if cfgPath == "" {
		return nil
	}
	return config.UpdateRawNoSync(&config.HubConfig{ConfigPath: cfgPath, ProjectRoot: projectRoot}, func(raw *config.HubConfig) error {
		for _, op := range ops {
			if err := op.fn(raw); err != nil {
				return err
			}
		}
		return nil
	})
}

func (f *configPersistFlusher) closeAndFlush() error {
	if f == nil {
		return nil
	}
	f.mu.Lock()
	f.closed = true
	if f.timer != nil {
		f.timer.Stop()
		f.timer = nil
	}
	f.mu.Unlock()
	return f.flush()
}

// updateRawSync drains any pending async config mutations and applies fn
// atomically in a single config.UpdateRaw transaction so direct disk writers
// never overwrite newer in-memory settings with stale disk snapshots.
func (f *configPersistFlusher) updateRawSync(cfg *config.HubConfig, fn func(raw *config.HubConfig) error) error {
	if cfg == nil || cfg.ConfigPath == "" {
		return nil
	}
	if f == nil {
		return config.UpdateRaw(cfg, fn)
	}
	f.execMu.Lock()
	defer f.execMu.Unlock()
	f.mu.Lock()
	if f.timer != nil {
		f.timer.Stop()
		f.timer = nil
	}
	ops := f.ops
	f.ops = nil
	f.mu.Unlock()

	return config.UpdateRaw(cfg, func(raw *config.HubConfig) error {
		for _, op := range ops {
			if err := op.fn(raw); err != nil {
				return err
			}
		}
		if fn != nil {
			return fn(raw)
		}
		return nil
	})
}

// updateRawNoSync drains any pending async config mutations and applies fn
// atomically via tmpfile + rename without blocking on fsync (~30-50us on APFS),
// making changes immediately visible to on-disk readers while scheduling a
// coalesced background fsync (and guaranteed shutdown flush) for crash durability.
func (f *configPersistFlusher) updateRawNoSync(cfg *config.HubConfig, fn func(raw *config.HubConfig) error) error {
	if cfg == nil || cfg.ConfigPath == "" {
		return nil
	}
	if f == nil {
		return config.UpdateRaw(cfg, fn)
	}
	f.execMu.Lock()
	defer f.execMu.Unlock()
	f.mu.Lock()
	ops := f.ops
	f.ops = nil
	closed := f.closed
	if !closed {
		f.cfgPath = cfg.ConfigPath
		f.projectRoot = cfg.ProjectRoot
		f.needsFsync = true
		if f.timer == nil {
			delay := f.coalesceDelay
			if delay <= 0 {
				delay = defaultConfigPersistCoalesceDelay
			}
			f.timer = time.AfterFunc(delay, func() {
				_ = f.flush()
			})
		}
	} else if f.timer != nil {
		f.timer.Stop()
		f.timer = nil
	}
	f.mu.Unlock()

	applyAll := func(raw *config.HubConfig) error {
		for _, op := range ops {
			if err := op.fn(raw); err != nil {
				return err
			}
		}
		if fn != nil {
			return fn(raw)
		}
		return nil
	}
	if closed {
		return config.UpdateRaw(cfg, applyAll)
	}
	return config.UpdateRawNoSync(cfg, applyAll)
}

func (f *configPersistFlusher) beginBatch() {
	if f == nil {
		return
	}
	f.mu.Lock()
	f.batchDepth++
	if f.timer != nil {
		f.timer.Stop()
		f.timer = nil
	}
	f.mu.Unlock()
}

func (f *configPersistFlusher) endBatch() error {
	if f == nil {
		return nil
	}
	f.mu.Lock()
	if f.batchDepth > 0 {
		f.batchDepth--
	}
	batchDone := f.batchDepth == 0
	shouldFlush := batchDone && len(f.ops) > 0
	f.mu.Unlock()
	if shouldFlush {
		return f.flushNoSync()
	}
	if batchDone {
		// Wait for any flush started before beginBatch so on-disk readers
		// immediately observe all batched mutations after endBatch returns.
		f.execMu.Lock()
		f.execMu.Unlock()
	}
	return nil
}

// updateRawFast persists a config mutation via atomic tmpfile+rename without
// blocking on fsync. When called inside a beginBatch/endBatch scope (such as
// multi-setting card apply), mutations are coalesced into a single disk write
// at endBatch.
func (f *configPersistFlusher) updateRawFast(cfg *config.HubConfig, fn func(raw *config.HubConfig) error) error {
	if cfg == nil || cfg.ConfigPath == "" {
		return nil
	}
	if f == nil {
		return config.UpdateRawNoSync(cfg, fn)
	}
	f.mu.Lock()
	if f.batchDepth > 0 && !f.closed {
		f.cfgPath = cfg.ConfigPath
		f.projectRoot = cfg.ProjectRoot
		if fn != nil {
			f.ops = append(f.ops, configPersistOp{fn: fn})
		}
		f.mu.Unlock()
		return nil
	}
	f.mu.Unlock()
	return f.updateRawNoSync(cfg, fn)
}

// validateConfigFileWritable performs a fast ~2us stat check on cfgPath to
// fail fast when the config path is missing or replaced with a directory.
func validateConfigFileWritable(cfgPath string) error {
	if cfgPath == "" {
		return nil
	}
	fi, err := os.Stat(cfgPath)
	if err != nil {
		return fmt.Errorf("stat config: %w", err)
	}
	if fi.IsDir() {
		return fmt.Errorf("config path %q is a directory", cfgPath)
	}
	return nil
}

// FlushConfigPersist synchronously flushes any pending asynchronous config
// writes to disk (with atomic tmpfile + fsync + rename).
func (h *Hub) FlushConfigPersist() error {
	if h == nil || h.cfgPersist == nil {
		return nil
	}
	return h.cfgPersist.flush()
}

// FlushConfigPersistNoSync atomically writes pending config mutations to disk
// via tmpfile+rename without blocking on fsync (which completes asynchronously
// or on Hub.Close).
func (h *Hub) FlushConfigPersistNoSync() error {
	if h == nil || h.cfgPersist == nil {
		return nil
	}
	return h.cfgPersist.flushNoSync()
}

// BeginSettingsBatch defers per-field portable sync notifications until the
// matching EndSettingsBatch call so multi-field PUT /api/settings requests
// coalesce into a single peer sync notification.
func (h *Hub) BeginSettingsBatch() {
	if h == nil {
		return
	}
	h.settingsBatchMu.Lock()
	h.settingsBatchDepth++
	h.settingsBatchMu.Unlock()
}

// EndSettingsBatch ends a settings batch and emits a single settings-only
// sync notification if any settings were modified during the batch.
func (h *Hub) EndSettingsBatch() {
	if h == nil {
		return
	}
	shouldNotify := false
	h.settingsBatchMu.Lock()
	if h.settingsBatchDepth > 0 {
		h.settingsBatchDepth--
	}
	if h.settingsBatchDepth == 0 && h.settingsBatchDirty {
		h.settingsBatchDirty = false
		shouldNotify = true
	}
	h.settingsBatchMu.Unlock()
	if shouldNotify {
		h.notifyLocalSyncChange("portable", "settings")
	}
}

func (h *Hub) notifyLocalSettingsSync() {
	if h == nil {
		return
	}
	h.settingsBatchMu.Lock()
	if h.settingsBatchDepth > 0 {
		h.settingsBatchDirty = true
		h.settingsBatchMu.Unlock()
		return
	}
	h.settingsBatchMu.Unlock()
	h.notifyLocalSyncChange("portable", "settings")
}

func (h *Hub) markPortableEntitiesDirty() {
	if h == nil {
		return
	}
	h.portableEntitiesDirty.Store(true)
	h.InvalidateAppliedPortableHashes()
}

// InvalidateAppliedPortableHashes clears the receiver-side portable payload
// hash cache whenever local config state changes.
func (h *Hub) InvalidateAppliedPortableHashes() {
	if h == nil {
		return
	}
	h.appliedPortableHashMu.Lock()
	clear(h.appliedPortableHashes)
	h.appliedPortableHashMu.Unlock()
}

// IsUnchangedPortablePayloadHash reports whether an identical raw portable
// payload hash has already been applied since the last local config mutation.
func (h *Hub) IsUnchangedPortablePayloadHash(sum uint64) bool {
	if h == nil || sum == 0 {
		return false
	}
	h.appliedPortableHashMu.RLock()
	_, ok := h.appliedPortableHashes[sum]
	h.appliedPortableHashMu.RUnlock()
	return ok
}

// RecordAppliedPortablePayloadHash records a raw portable payload hash as
// already applied on this Hub.
func (h *Hub) RecordAppliedPortablePayloadHash(sum uint64) {
	if h == nil || sum == 0 {
		return
	}
	h.appliedPortableHashMu.Lock()
	if h.appliedPortableHashes == nil {
		h.appliedPortableHashes = make(map[uint64]struct{}, 16)
	} else if len(h.appliedPortableHashes) >= 64 {
		clear(h.appliedPortableHashes)
	}
	h.appliedPortableHashes[sum] = struct{}{}
	h.appliedPortableHashMu.Unlock()
}

func (h *Hub) hasActiveSubscribers() bool {
	if h == nil {
		return false
	}
	if h.sseSubCount.Load() > 0 {
		return true
	}
	h.subsMu.Lock()
	n := len(h.subList)
	h.subsMu.Unlock()
	return n > 0
}
