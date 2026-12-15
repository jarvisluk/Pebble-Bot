package syncer

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"

	"bot-hub/internal/config"
	"bot-hub/internal/state"
)

type SyncSummary struct {
	Direction         string   `json:"direction"`
	PeerURL           string   `json:"peerUrl,omitempty"`
	PortableBots      int      `json:"portableBots"`
	ConfigChanged     bool     `json:"configChanged"`
	FilesChecked      int      `json:"filesChecked"`
	FilesSynced       int      `json:"filesSynced"`
	MessagesSynced    int      `json:"messagesSynced"`
	SessionsSynced    int      `json:"sessionsSynced,omitempty"`
	RoutineRunsSynced int      `json:"routineRunsSynced"`
	Conflicts         []string `json:"conflicts,omitempty"`
	CompletedAt       string   `json:"completedAt"`
}

type PullOptions struct {
	SkipPortable bool
}

type SyncStatus struct {
	HostID           string       `json:"hostId"`
	Role             string       `json:"role"`
	PeerURL          string       `json:"peerUrl,omitempty"`
	GitEnabled       bool         `json:"gitEnabled"`
	WebDAVEnabled    bool         `json:"webdavEnabled"`
	WebDAVPrefix     string       `json:"webdavPrefix,omitempty"`
	WebDAVReadOnly   bool         `json:"webdavReadOnly"`
	LastSync         *SyncSummary `json:"lastSync,omitempty"`
	LastCheckpoint   string       `json:"lastCheckpoint,omitempty"`
	LastCheckpointOK bool         `json:"lastCheckpointOk,omitempty"`
	LastError        string       `json:"lastError,omitempty"`
}

type ApplyPortableFunc func(bundle config.PortableBundle) (changed bool, added []string, updated []string, cfgSnap *config.HubConfig, err error)

type ExportPortableFunc func(sourceHost string) config.PortableBundle

type Syncer struct {
	cfg    *config.HubConfig
	store  *state.Store
	hostID string

	opMu             sync.Mutex
	mu               sync.Mutex
	peerPushMu       map[string]*sync.Mutex
	applyPortableFn  ApplyPortableFunc
	exportPortableFn ExportPortableFunc
	lastSync         *SyncSummary
	lastCheckpoint   string
	lastCheckpointOK bool
	lastError        string
}

func New(cfg *config.HubConfig) *Syncer {
	return NewWithStore(cfg, nil)
}

func NewWithStore(cfg *config.HubConfig, store *state.Store) *Syncer {
	host, _ := os.Hostname()
	host = strings.TrimSpace(host)
	if host == "" {
		host = "pebble"
	}
	if store != nil {
		host = store.GetOrCreateHostID(host)
	}
	return &Syncer{
		cfg:    cfg,
		store:  store,
		hostID: host,
	}
}

func (s *Syncer) SetStore(store *state.Store) {
	s.mu.Lock()
	s.store = store
	if store != nil {
		s.hostID = store.GetOrCreateHostID(s.hostID)
	}
	s.mu.Unlock()
}

func (s *Syncer) SetApplyPortableFunc(fn ApplyPortableFunc) {
	s.mu.Lock()
	s.applyPortableFn = fn
	s.mu.Unlock()
}

func (s *Syncer) SetExportPortableFunc(fn ExportPortableFunc) {
	s.mu.Lock()
	s.exportPortableFn = fn
	s.mu.Unlock()
}

func (s *Syncer) applyPortable(bundle config.PortableBundle) (bool, []string, []string, *config.HubConfig, error) {
	s.mu.Lock()
	fn := s.applyPortableFn
	s.mu.Unlock()
	if fn != nil {
		return fn(bundle)
	}
	changed, added, updated, err := config.ApplyPortable(s.cfg, bundle)
	return changed, added, updated, s.cfg, err
}

func (s *Syncer) exportPortable(sourceHost string) config.PortableBundle {
	s.mu.Lock()
	fn := s.exportPortableFn
	s.mu.Unlock()
	if fn != nil {
		return fn(sourceHost)
	}
	return config.ExportPortable(s.cfg, sourceHost)
}

func (s *Syncer) CheckpointPush(ctx context.Context) (CheckpointResult, error) {
	s.opMu.Lock()
	defer s.opMu.Unlock()
	s.mu.Lock()
	exportFn := s.exportPortableFn
	hostID := s.hostID
	s.mu.Unlock()
	return CheckpointPushWithExport(ctx, s.cfg, hostID, exportFn)
}

func (s *Syncer) CheckpointPull(ctx context.Context) (PullResult, error) {
	s.opMu.Lock()
	defer s.opMu.Unlock()
	s.mu.Lock()
	applyFn := s.applyPortableFn
	s.mu.Unlock()
	return CheckpointPullWithApply(ctx, s.cfg, applyFn)
}

func (s *Syncer) hostAndStore() (string, *state.Store) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.hostID, s.store
}

func (s *Syncer) HostID() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.hostID
}

func (s *Syncer) Status() SyncStatus {
	s.mu.Lock()
	defer s.mu.Unlock()
	st := SyncStatus{
		HostID:           s.hostID,
		Role:             s.cfg.Sync.EffectiveRole(),
		GitEnabled:       s.cfg.Sync.GitEnabled(),
		WebDAVEnabled:    s.cfg.Sync.WebDAVEnabled(),
		WebDAVReadOnly:   s.cfg.Sync.WebDAVReadOnly(),
		LastSync:         s.lastSync,
		LastCheckpoint:   s.lastCheckpoint,
		LastCheckpointOK: s.lastCheckpointOK,
		LastError:        s.lastError,
	}
	if s.cfg.Sync != nil {
		st.PeerURL = sanitizePublicPeerURL(s.cfg.Sync.PeerURL)
		if s.cfg.Sync.WebDAV != nil && s.cfg.Sync.WebDAV.Enabled {
			st.WebDAVPrefix = s.cfg.Sync.WebDAV.EffectivePrefix()
		}
	}
	return st
}

func (s *Syncer) RecordCheckpoint(ok bool, err error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.lastCheckpoint = time.Now().UTC().Format(time.RFC3339)
	s.lastCheckpointOK = ok
	if err != nil {
		s.lastError = err.Error()
	} else {
		s.lastError = ""
	}
}

func (s *Syncer) PullFromPeer(ctx context.Context, client *http.Client, peerBaseURL, peerToken string) (SyncSummary, error) {
	return s.PullFromPeerWithOptions(ctx, client, peerBaseURL, peerToken, PullOptions{})
}

func (s *Syncer) PullFromPeerWithOptions(ctx context.Context, client *http.Client, peerBaseURL, peerToken string, opts PullOptions) (SyncSummary, error) {
	s.opMu.Lock()
	defer s.opMu.Unlock()
	if s.cfg == nil {
		return SyncSummary{}, errors.New("syncer config is nil")
	}
	base, tok, cli := s.resolvePeer(client, peerBaseURL, peerToken)
	if base == "" {
		return SyncSummary{}, errors.New("peerUrl is required")
	}

	var (
		bundle  config.PortableBundle
		changed bool
		cfgSnap *config.HubConfig
	)
	if !opts.SkipPortable {
		if err := doJSONRequest(ctx, cli, http.MethodGet, base+"/api/sync/portable", tok, nil, &bundle); err != nil {
			s.recordErr(err)
			return SyncSummary{}, fmt.Errorf("fetch peer portable config: %w", err)
		}
		var err error
		changed, _, _, cfgSnap, err = s.applyPortable(bundle)
		if err != nil {
			s.recordErr(err)
			return SyncSummary{}, fmt.Errorf("apply portable config: %w", err)
		}
	}
	if cfgSnap == nil {
		cfgSnap = s.cfg
	}
	if err := RebuildWorkspaceGlue(cfgSnap); err != nil {
		s.recordErr(err)
		return SyncSummary{}, err
	}

	var remoteManifest Manifest
	if err := doJSONRequest(ctx, cli, http.MethodGet, base+"/api/sync/manifest?media=1", tok, nil, &remoteManifest); err != nil {
		s.recordErr(err)
		return SyncSummary{}, fmt.Errorf("fetch peer manifest: %w", err)
	}
	hostID, store := s.hostAndStore()
	localManifest, err := BuildManifestWithStore(s.cfg.ProjectRoot, hostID, store, true)
	if err != nil {
		s.recordErr(err)
		return SyncSummary{}, err
	}
	localMap := make(map[string]FileEntry, len(localManifest.Files))
	for _, f := range localManifest.Files {
		localMap[f.Path] = f
	}

	var synced int
	var conflicts []string
	for _, rf := range remoteManifest.Files {
		if rf.UpdatedBy == "" {
			rf.UpdatedBy = remoteManifest.HostID
		}
		if lf, ok := localMap[rf.Path]; ok {
			if len(rf.VC) > 0 && len(lf.VC) > 0 {
				ord := lf.VC.Compare(rf.VC)
				if ord == VCEqual || ord == VCAfter {
					continue
				}
			} else if !rf.Deleted && !lf.Deleted && lf.SHA256 == rf.SHA256 {
				continue
			}
		} else if rf.Deleted && store == nil {
			continue
		}

		applied, conflict, err := ApplyRemoteFileEntry(
			s.cfg.ProjectRoot,
			hostID,
			store,
			rf,
			func() ([]byte, error) {
				return fetchPeerFile(ctx, cli, base, tok, rf.Path)
			},
		)
		if err != nil {
			s.recordErr(err)
			return SyncSummary{}, fmt.Errorf("apply %s: %w", rf.Path, err)
		}
		if applied || conflict != "" {
			synced++
		}
		if conflict != "" {
			conflicts = append(conflicts, conflict)
		}
	}

	msgSynced, runSynced, sessSynced, err := s.pullDelta(ctx, cli, base, tok, remoteManifest.HostID)
	if err != nil {
		s.recordErr(err)
		return SyncSummary{}, fmt.Errorf("pull delta: %w", err)
	}

	summary := SyncSummary{
		Direction:         "pull",
		PeerURL:           sanitizePublicPeerURL(base),
		PortableBots:      len(bundle.Bots),
		ConfigChanged:     changed,
		FilesChecked:      len(remoteManifest.Files),
		FilesSynced:       synced,
		MessagesSynced:    msgSynced,
		SessionsSynced:    sessSynced,
		RoutineRunsSynced: runSynced,
		Conflicts:         conflicts,
		CompletedAt:       time.Now().UTC().Format(time.RFC3339),
	}
	s.recordSync(summary)
	return summary, nil
}

func (s *Syncer) peerPushLock(peerKey string) *sync.Mutex {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.peerPushMu == nil {
		s.peerPushMu = make(map[string]*sync.Mutex)
	}
	m := s.peerPushMu[peerKey]
	if m == nil {
		m = &sync.Mutex{}
		s.peerPushMu[peerKey] = m
	}
	return m
}

func (s *Syncer) PushPortableToPeer(ctx context.Context, client *http.Client, peerBaseURL, peerToken string) (bool, error) {
	if s == nil || s.cfg == nil {
		return false, errors.New("syncer config is nil")
	}
	base, tok, cli := s.resolvePeer(client, peerBaseURL, peerToken)
	if base == "" {
		return false, errors.New("peerUrl is required")
	}
	hostID, _ := s.hostAndStore()
	bundle := s.exportPortable(hostID)
	var applyResp struct {
		Changed bool `json:"changed"`
	}
	if err := doJSONRequest(ctx, cli, http.MethodPost, base+"/api/sync/portable", tok, bundle, &applyResp); err != nil {
		return false, fmt.Errorf("push portable config: %w", err)
	}
	return applyResp.Changed, nil
}

func (s *Syncer) PushDeltaToPeer(ctx context.Context, client *http.Client, peerBaseURL, peerToken, peerHost string, extraMsgUIDs []string) (int, error) {
	if s == nil || s.cfg == nil {
		return 0, errors.New("syncer config is nil")
	}
	base, tok, cli := s.resolvePeer(client, peerBaseURL, peerToken)
	if base == "" {
		return 0, errors.New("peerUrl is required")
	}
	peerKey := sanitizeHostTag(peerHost)
	if peerKey == "" {
		peerKey = sanitizeHostTag(base)
	}
	plock := s.peerPushLock(peerKey)
	plock.Lock()
	defer plock.Unlock()

	msgSynced, _, _, err := s.pushDelta(ctx, cli, base, tok, peerHost)
	if err != nil {
		return msgSynced, err
	}
	if len(extraMsgUIDs) > 0 {
		_, store := s.hostAndStore()
		if store != nil {
			extraRows, eErr := store.ExportMessagesByUIDs(extraMsgUIDs, peerHost)
			if eErr == nil && len(extraRows) > 0 {
				sessions := mergeReferencedSessions(store, nil, extraRows)
				delta := state.SyncDelta{
					Messages: extraRows,
					Sessions: sessions,
				}
				var resp struct {
					MessagesInserted int `json:"messagesInserted"`
				}
				if pErr := doJSONRequest(ctx, cli, http.MethodPost, base+"/api/sync/delta", tok, delta, &resp); pErr != nil {
					return msgSynced, pErr
				}
				msgSynced += resp.MessagesInserted
			}
		}
	}
	return msgSynced, nil
}

func (s *Syncer) PushToPeer(ctx context.Context, client *http.Client, peerBaseURL, peerToken string) (SyncSummary, error) {
	s.opMu.Lock()
	defer s.opMu.Unlock()
	if s.cfg == nil {
		return SyncSummary{}, errors.New("syncer config is nil")
	}
	base, tok, cli := s.resolvePeer(client, peerBaseURL, peerToken)
	if base == "" {
		return SyncSummary{}, errors.New("peerUrl is required")
	}

	hostID, store := s.hostAndStore()
	bundle := s.exportPortable(hostID)
	var applyResp struct {
		Changed bool `json:"changed"`
	}
	if err := doJSONRequest(ctx, cli, http.MethodPost, base+"/api/sync/portable", tok, bundle, &applyResp); err != nil {
		s.recordErr(err)
		return SyncSummary{}, fmt.Errorf("push portable config: %w", err)
	}

	localManifest, err := BuildManifestWithStore(s.cfg.ProjectRoot, hostID, store, true)
	if err != nil {
		s.recordErr(err)
		return SyncSummary{}, err
	}
	var remoteManifest Manifest
	if err := doJSONRequest(ctx, cli, http.MethodGet, base+"/api/sync/manifest?media=1", tok, nil, &remoteManifest); err != nil {
		s.recordErr(err)
		return SyncSummary{}, fmt.Errorf("fetch peer manifest: %w", err)
	}
	remoteMap := make(map[string]FileEntry, len(remoteManifest.Files))
	for _, f := range remoteManifest.Files {
		remoteMap[f.Path] = f
	}

	var synced int
	var conflicts []string
	for _, lf := range localManifest.Files {
		if rf, ok := remoteMap[lf.Path]; ok {
			if len(lf.VC) > 0 && len(rf.VC) > 0 {
				ord := rf.VC.Compare(lf.VC)
				if ord == VCEqual || ord == VCAfter {
					continue
				}
			} else if !lf.Deleted && !rf.Deleted && rf.SHA256 == lf.SHA256 {
				continue
			}
		} else if lf.Deleted && store == nil {
			continue
		}

		var data []byte
		if !lf.Deleted {
			var rErr error
			data, _, rErr = ReadSyncedFile(s.cfg.ProjectRoot, lf.Path)
			if rErr != nil {
				continue
			}
		}
		conflict, err := pushPeerFile(ctx, cli, base, tok, hostID, lf, data)
		if err != nil {
			s.recordErr(err)
			return SyncSummary{}, fmt.Errorf("push %s: %w", lf.Path, err)
		}
		synced++
		if conflict != "" {
			conflicts = append(conflicts, conflict)
		}
	}

	peerKey := sanitizeHostTag(remoteManifest.HostID)
	if peerKey == "" {
		peerKey = sanitizeHostTag(base)
	}
	plock := s.peerPushLock(peerKey)
	plock.Lock()
	msgSynced, runSynced, sessSynced, err := s.pushDelta(ctx, cli, base, tok, remoteManifest.HostID)
	plock.Unlock()
	if err != nil {
		s.recordErr(err)
		return SyncSummary{}, fmt.Errorf("push delta: %w", err)
	}

	summary := SyncSummary{
		Direction:         "push",
		PeerURL:           sanitizePublicPeerURL(base),
		PortableBots:      len(bundle.Bots),
		ConfigChanged:     applyResp.Changed,
		FilesChecked:      len(localManifest.Files),
		FilesSynced:       synced,
		MessagesSynced:    msgSynced,
		SessionsSynced:    sessSynced,
		RoutineRunsSynced: runSynced,
		Conflicts:         conflicts,
		CompletedAt:       time.Now().UTC().Format(time.RFC3339),
	}
	s.recordSync(summary)
	return summary, nil
}

func (s *Syncer) pullDelta(ctx context.Context, cli *http.Client, base, tok, peerHost string) (int, int, int, error) {
	hostID, store := s.hostAndStore()
	if store == nil {
		return 0, 0, 0, nil
	}
	peerKey := sanitizeHostTag(peerHost)
	if peerKey == "" {
		peerKey = sanitizeHostTag(base)
	}
	msgKey := "sync_cursor:pull_msg:" + peerKey
	runKey := "sync_cursor:pull_run:" + peerKey
	ackKey := "sync_cursor:pull_ack:" + peerKey
	sessKey := "sync_cursor:pull_session:" + peerKey

	var afterMsgID int64
	if raw := store.GetMeta(msgKey); raw != "" {
		if n, err := strconv.ParseInt(raw, 10, 64); err == nil && n > 0 {
			afterMsgID = n
		}
	}
	afterRunAt := store.GetMeta(runKey)
	afterAckAt := store.GetMeta(ackKey)
	afterSessionAt := store.GetMeta(sessKey)

	totalMsgs, totalRuns, totalSessions := 0, 0, 0
	batchLimit := 500
	for round := 0; round < 200; round++ {
		q := url.Values{}
		q.Set("afterMsgId", strconv.FormatInt(afterMsgID, 10))
		q.Set("limit", strconv.Itoa(batchLimit))
		if afterRunAt != "" {
			q.Set("afterRunAt", afterRunAt)
		}
		if afterAckAt != "" {
			q.Set("afterAckAt", afterAckAt)
		}
		q.Set("afterSessionAt", afterSessionAt)
		if strings.TrimSpace(hostID) != "" {
			q.Set("excludeOrigin", hostID)
		}
		var delta state.SyncDelta
		if err := doJSONRequest(ctx, cli, http.MethodGet, base+"/api/sync/delta?"+q.Encode(), tok, nil, &delta); err != nil {
			if errors.Is(err, errJSONResponseTooLarge) && batchLimit > 1 {
				batchLimit = max(1, batchLimit/2)
				continue
			}
			return totalMsgs, totalRuns, totalSessions, err
		}
		if len(delta.Sessions) > 0 {
			ins, err := store.ImportSessions(delta.Sessions)
			if err != nil {
				return totalMsgs, totalRuns, totalSessions, err
			}
			totalSessions += ins
		}
		if len(delta.Messages) > 0 {
			ins, err := store.ImportMessages(delta.Messages)
			if err != nil {
				return totalMsgs, totalRuns, totalSessions, err
			}
			totalMsgs += ins
		}
		if delta.NextSessionCursor != "" && state.CompareSessionSyncCursor(delta.NextSessionCursor, afterSessionAt) > 0 {
			afterSessionAt = delta.NextSessionCursor
			_ = store.SetMeta(sessKey, afterSessionAt)
		}
		if delta.NextMsgCursor > afterMsgID {
			afterMsgID = delta.NextMsgCursor
			_ = store.SetMeta(msgKey, strconv.FormatInt(afterMsgID, 10))
		}
		if len(delta.RoutineRuns) > 0 {
			ins, err := store.ImportRoutineRuns(delta.RoutineRuns)
			if err != nil {
				return totalMsgs, totalRuns, totalSessions, err
			}
			totalRuns += ins
		}
		if delta.NextRunCursor != "" && state.CompareRoutineRunCursor(delta.NextRunCursor, afterRunAt) > 0 {
			afterRunAt = delta.NextRunCursor
			_ = store.SetMeta(runKey, afterRunAt)
		}
		if len(delta.RoutineErrorAcks) > 0 {
			if _, err := store.ImportRoutineErrorAcks(delta.RoutineErrorAcks); err != nil {
				return totalMsgs, totalRuns, totalSessions, err
			}
		}
		if delta.NextAckCursor != "" && delta.NextAckCursor > afterAckAt {
			afterAckAt = delta.NextAckCursor
			_ = store.SetMeta(ackKey, afterAckAt)
		}
		if len(delta.Messages) == 0 && len(delta.RoutineRuns) == 0 && len(delta.RoutineErrorAcks) == 0 && len(delta.Sessions) == 0 {
			break
		}
		if len(delta.Messages) < batchLimit && len(delta.RoutineRuns) < batchLimit && len(delta.RoutineErrorAcks) < batchLimit && len(delta.Sessions) < batchLimit {
			break
		}
	}
	return totalMsgs, totalRuns, totalSessions, nil
}

func mergeReferencedSessions(store *state.Store, exported []state.SyncSessionRow, msgs []state.SyncMessageRow) []state.SyncSessionRow {
	if store == nil || len(msgs) == 0 {
		return exported
	}
	have := make(map[string]bool, len(exported))
	for _, s := range exported {
		have[s.ID] = true
	}
	var missing []string
	for _, m := range msgs {
		sid := strings.TrimSpace(m.SessionID)
		if sid != "" && !have[sid] {
			have[sid] = true
			missing = append(missing, sid)
		}
	}
	if len(missing) == 0 {
		return exported
	}
	extra, err := store.ExportSessionsByIDs(missing)
	if err != nil || len(extra) == 0 {
		return exported
	}
	return append(exported, extra...)
}

func (s *Syncer) pushDelta(ctx context.Context, cli *http.Client, base, tok, peerHost string) (int, int, int, error) {
	_, store := s.hostAndStore()
	if store == nil {
		return 0, 0, 0, nil
	}
	peerKey := sanitizeHostTag(peerHost)
	if peerKey == "" {
		peerKey = sanitizeHostTag(base)
	}
	msgKey := "sync_cursor:push_msg:" + peerKey
	runKey := "sync_cursor:push_run:" + peerKey
	ackKey := "sync_cursor:push_ack:" + peerKey
	sessKey := "sync_cursor:push_session:" + peerKey

	var afterMsgID int64
	if raw := store.GetMeta(msgKey); raw != "" {
		if n, err := strconv.ParseInt(raw, 10, 64); err == nil && n > 0 {
			afterMsgID = n
		}
	}
	afterRunAt := store.GetMeta(runKey)
	afterAckAt := store.GetMeta(ackKey)
	afterSessionAt := store.GetMeta(sessKey)

	totalMsgs, totalRuns, totalSessions := 0, 0, 0
	for round := 0; round < 50; round++ {
		msgs, nextMsg, err := store.ExportMessagesSinceExcludingOrigin(afterMsgID, 500, peerHost)
		if err != nil {
			return totalMsgs, totalRuns, totalSessions, err
		}
		runs, nextRun, err := store.ExportRoutineRunsSince(afterRunAt, 500)
		if err != nil {
			return totalMsgs, totalRuns, totalSessions, err
		}
		acks, nextAck, err := store.ExportRoutineErrorAcksSince(afterAckAt, 500)
		if err != nil {
			return totalMsgs, totalRuns, totalSessions, err
		}
		exportedSessions, nextSess, err := store.ExportSessionsSince(afterSessionAt, 500)
		if err != nil {
			return totalMsgs, totalRuns, totalSessions, err
		}
		sessions := mergeReferencedSessions(store, exportedSessions, msgs)
		if len(msgs) == 0 && len(runs) == 0 && len(acks) == 0 && len(sessions) == 0 {
			if nextMsg > afterMsgID {
				afterMsgID = nextMsg
				_ = store.SetMeta(msgKey, strconv.FormatInt(afterMsgID, 10))
			}
			break
		}
		delta := state.SyncDelta{
			Messages:          msgs,
			NextMsgCursor:     nextMsg,
			RoutineRuns:       runs,
			NextRunCursor:     nextRun,
			RoutineErrorAcks:  acks,
			NextAckCursor:     nextAck,
			Sessions:          sessions,
			NextSessionCursor: nextSess,
		}
		var resp struct {
			MessagesInserted    int `json:"messagesInserted"`
			RoutineRunsInserted int `json:"routineRunsInserted"`
			SessionsSynced      int `json:"sessionsSynced"`
		}
		if err := doJSONRequest(ctx, cli, http.MethodPost, base+"/api/sync/delta", tok, delta, &resp); err != nil {
			return totalMsgs, totalRuns, totalSessions, err
		}
		totalMsgs += resp.MessagesInserted
		totalRuns += resp.RoutineRunsInserted
		totalSessions += resp.SessionsSynced
		if nextMsg > afterMsgID {
			afterMsgID = nextMsg
			_ = store.SetMeta(msgKey, strconv.FormatInt(afterMsgID, 10))
		}
		if nextRun != "" && state.CompareRoutineRunCursor(nextRun, afterRunAt) > 0 {
			afterRunAt = nextRun
			_ = store.SetMeta(runKey, afterRunAt)
		}
		if nextAck != "" && nextAck > afterAckAt {
			afterAckAt = nextAck
			_ = store.SetMeta(ackKey, afterAckAt)
		}
		if nextSess != "" && state.CompareSessionSyncCursor(nextSess, afterSessionAt) > 0 {
			afterSessionAt = nextSess
			_ = store.SetMeta(sessKey, afterSessionAt)
		}
		if len(msgs) < 500 && len(runs) < 500 && len(acks) < 500 && len(exportedSessions) < 500 {
			break
		}
	}
	return totalMsgs, totalRuns, totalSessions, nil
}

func sanitizePublicPeerURL(raw string) string {
	clean := strings.TrimSpace(raw)
	if clean == "" {
		return ""
	}
	if u, err := url.Parse(clean); err == nil && u.Scheme != "" {
		u.User = nil
		u.Fragment = ""
		u.RawFragment = ""
		if u.RawQuery != "" {
			q := u.Query()
			removed := false
			for k := range q {
				switch strings.ToLower(strings.TrimSpace(k)) {
				case "token", "access_token", "api_token", "apitoken", "secret":
					q.Del(k)
					removed = true
				}
			}
			if removed {
				u.RawQuery = q.Encode()
			}
		}
		clean = u.String()
	} else if idx := strings.IndexByte(clean, '#'); idx >= 0 {
		clean = clean[:idx]
	}
	return strings.TrimRight(strings.TrimSpace(clean), "/")
}

func normalizeOriginHost(scheme, host string) string {
	u := &url.URL{Scheme: strings.ToLower(scheme), Host: host}
	hostname := strings.ToLower(u.Hostname())
	port := u.Port()
	if (u.Scheme == "http" && port == "80") || (u.Scheme == "https" && port == "443") {
		port = ""
	}
	if port == "" {
		return hostname
	}
	if strings.Contains(hostname, ":") {
		return "[" + hostname + "]:" + port
	}
	return hostname + ":" + port
}

func samePeerOrigin(rawA, rawB string) bool {
	a := strings.TrimRight(strings.TrimSpace(rawA), "/")
	b := strings.TrimRight(strings.TrimSpace(rawB), "/")
	if a == "" || b == "" {
		return false
	}
	ua, errA := url.Parse(a)
	ub, errB := url.Parse(b)
	if errA != nil || errB != nil || ua.Scheme == "" || ub.Scheme == "" || ua.Host == "" || ub.Host == "" {
		return false
	}
	return strings.EqualFold(ua.Scheme, ub.Scheme) &&
		normalizeOriginHost(ua.Scheme, ua.Host) == normalizeOriginHost(ub.Scheme, ub.Host)
}

func (s *Syncer) resolvePeer(client *http.Client, peerBaseURL, peerToken string) (string, string, *http.Client) {
	rawBase := strings.TrimRight(strings.TrimSpace(peerBaseURL), "/")
	base := rawBase
	tok := strings.TrimSpace(peerToken)
	if s.cfg != nil && s.cfg.Sync != nil {
		cfgPeerURL := strings.TrimRight(strings.TrimSpace(s.cfg.Sync.PeerURL), "/")
		if base == "" {
			base = cfgPeerURL
		}
		if tok == "" && (rawBase == "" || samePeerOrigin(rawBase, cfgPeerURL)) {
			tok = s.cfg.Sync.PeerToken
		}
	}
	cli := client
	if cli == nil {
		cli = &http.Client{Timeout: 30 * time.Second}
	}
	return base, tok, cli
}

func (s *Syncer) recordSync(summary SyncSummary) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.lastSync = &summary
	s.lastError = ""
}

func (s *Syncer) recordErr(err error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err != nil {
		s.lastError = err.Error()
	}
}

const maxJSONResponseBytes = 32 * 1024 * 1024

var errJSONResponseTooLarge = errors.New("json response exceeds max size")

func doJSONRequest(ctx context.Context, cli *http.Client, method, targetURL, token string, body any, out any) error {
	var bodyReader io.Reader
	if body != nil {
		raw, err := json.Marshal(body)
		if err != nil {
			return err
		}
		bodyReader = bytes.NewReader(raw)
	}
	req, err := http.NewRequestWithContext(ctx, method, targetURL, bodyReader)
	if err != nil {
		return err
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	resp, err := cli.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, maxJSONResponseBytes+1))
	if err != nil {
		return err
	}
	if len(raw) > maxJSONResponseBytes {
		return fmt.Errorf("%w (%d bytes)", errJSONResponseTooLarge, maxJSONResponseBytes)
	}
	if resp.StatusCode >= 400 {
		return fmt.Errorf("http %d: %s", resp.StatusCode, strings.TrimSpace(string(raw)))
	}
	if out != nil && len(raw) > 0 {
		return json.Unmarshal(raw, out)
	}
	return nil
}

func fetchPeerFile(ctx context.Context, cli *http.Client, base, token, relPath string) ([]byte, error) {
	u := base + "/api/sync/file?path=" + url.QueryEscape(relPath)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return nil, err
	}
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	resp, err := cli.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 400 {
		errBody, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
		return nil, fmt.Errorf("http %d: %s", resp.StatusCode, strings.TrimSpace(string(errBody)))
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, MaxSyncFileSize+1))
	if err != nil {
		return nil, err
	}
	if len(data) > MaxSyncFileSize {
		return nil, fmt.Errorf("file %q exceeds max sync size (%d bytes)", relPath, MaxSyncFileSize)
	}
	return data, nil
}

func pushPeerFile(ctx context.Context, cli *http.Client, base, token, hostID string, entry FileEntry, data []byte) (string, error) {
	q := url.Values{}
	q.Set("path", entry.Path)
	q.Set("host", hostID)
	q.Set("mtime", strconv.FormatInt(entry.ModTimeUnix, 10))
	if entry.Deleted {
		q.Set("deleted", "1")
	}
	if entry.SHA256 != "" {
		q.Set("sha256", entry.SHA256)
	}
	if len(entry.VC) > 0 {
		q.Set("vc", entry.VC.MarshalJSONString())
	}
	u := base + "/api/sync/file?" + q.Encode()

	req, err := http.NewRequestWithContext(ctx, http.MethodPut, u, bytes.NewReader(data))
	if err != nil {
		return "", err
	}
	req.Header.Set("Content-Type", "application/octet-stream")
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	resp, err := cli.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<16))
	if resp.StatusCode >= 400 {
		return "", fmt.Errorf("http %d: %s", resp.StatusCode, strings.TrimSpace(string(raw)))
	}
	var out struct {
		ConflictPath string `json:"conflictPath"`
	}
	_ = json.Unmarshal(raw, &out)
	return out.ConflictPath, nil
}
