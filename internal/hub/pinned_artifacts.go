package hub

import (
	"bot-hub/internal/eventlog"
	"bot-hub/internal/state"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"os"
	"path"
	"path/filepath"
	"strings"
	"time"
)

const (
	meshPinnedArtifactsStreamID    = "mesh:bot_pinned_artifacts"
	meshPinnedArtifactsUpdatedKind = "bot.pinned_artifact.updated"
	pinnedMediaArtifactsSubdir     = "artifacts"
)

type meshPinnedArtifactEvent struct {
	OriginHost string               `json:"originHost,omitempty"`
	UpdatedAt  string               `json:"updatedAt,omitempty"`
	BlobHash   string               `json:"blobHash,omitempty"`
	Artifact   state.PinnedArtifact `json:"artifact"`
}

// PinnedArtifactsPayload is broadcast via SSE "bot_pinned_artifacts" whenever
// a bot's pinned artifacts list changes locally or via cross-device sync.
type PinnedArtifactsPayload struct {
	BotID     string                 `json:"botId"`
	Artifacts []state.PinnedArtifact `json:"artifacts"`
}

func hasMeshPinnedArtifactEvents(stats eventlog.ReconcileStats) bool {
	if stats.Received <= 0 {
		return false
	}
	if len(stats.ReceivedEvents) == 0 {
		return true
	}
	for i := range stats.ReceivedEvents {
		if stats.ReceivedEvents[i].StreamID == meshPinnedArtifactsStreamID {
			return true
		}
	}
	return false
}

func (h *Hub) publishMeshPinnedArtifact(art state.PinnedArtifact) {
	h.publishMeshPinnedArtifactWithBlob(art, "")
}

func (h *Hub) publishMeshPinnedArtifactWithBlob(art state.PinnedArtifact, blobHash string) {
	if h == nil || strings.TrimSpace(art.BotID) == "" || strings.TrimSpace(art.Path) == "" {
		return
	}
	evLog := h.EventLog()
	if evLog == nil {
		return
	}
	raw, err := json.Marshal(meshPinnedArtifactEvent{
		OriginHost: h.selfCanonicalScheduleID(),
		UpdatedAt:  time.Now().UTC().Format(state.FixedWidthUTCFormat),
		BlobHash:   strings.TrimSpace(blobHash),
		Artifact:   art,
	})
	if err != nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	_, _ = evLog.AppendLocal(ctx, meshPinnedArtifactsStreamID, meshPinnedArtifactsUpdatedKind, raw)
}

func (h *Hub) materializePinnedArtifactBlob(ctx context.Context, botID, relPath, blobHashHex, originHost string) bool {
	blobHashHex = strings.TrimSpace(blobHashHex)
	if h == nil || blobHashHex == "" {
		return false
	}
	absPath, cleanRel, _, err := h.ResolveWorkspacePath(botID, relPath)
	if err != nil || cleanRel == "" {
		return false
	}
	if info, serr := os.Stat(absPath); serr == nil && !info.IsDir() {
		return true
	}
	evLog := h.EventLog()
	if evLog == nil {
		return false
	}
	hash, err := eventlog.ParseBlobHash(blobHashHex)
	if err != nil {
		return false
	}
	if ctx == nil {
		ctx = context.Background()
	}
	rc, _, err := evLog.GetBlob(ctx, hash)
	if errors.Is(err, eventlog.ErrBlobNotFound) {
		if ms := h.MeshSync(); ms != nil {
			var originPeerStr string
			if host := strings.TrimSpace(originHost); host != "" {
				if pid, ok := h.ResolveDeviceMeshPeer(host); ok && !pid.IsZero() {
					originPeerStr = pid.String()
				}
			}
			if _, ferr := h.materializeBlobToPath(ctx, originPeerStr, blobHashHex, absPath); ferr == nil {
				_ = os.Chmod(absPath, 0o644)
				return true
			}
		}
		return false
	}
	if err != nil || rc == nil {
		return false
	}
	defer rc.Close()
	if err := os.MkdirAll(filepath.Dir(absPath), 0o755); err != nil {
		return false
	}
	tmp, err := os.CreateTemp(filepath.Dir(absPath), ".pin-*")
	if err != nil {
		return false
	}
	tmpPath := tmp.Name()
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.Remove(tmpPath)
		}
	}()
	if _, err := io.Copy(tmp, rc); err != nil {
		_ = tmp.Close()
		return false
	}
	if err := tmp.Chmod(0o644); err != nil {
		_ = tmp.Close()
		return false
	}
	if err := tmp.Close(); err != nil {
		return false
	}
	if err := os.Rename(tmpPath, absPath); err != nil {
		return false
	}
	cleanup = false
	return true
}

// FindPinnedArtifactBlobHash returns the latest eventlog CAS blob hash and
// origin host recorded for a bot's pinned artifact, if any.
func (h *Hub) FindPinnedArtifactBlobHash(ctx context.Context, botID, relPath string) (blobHash string, originHost string) {
	if h == nil {
		return "", ""
	}
	evLog := h.EventLog()
	if evLog == nil {
		return "", ""
	}
	botID = strings.TrimSpace(botID)
	cleanRel, err := cleanWorkspaceRelPath(relPath)
	if err != nil || botID == "" || cleanRel == "" {
		return "", ""
	}
	if ctx == nil {
		ctx = context.Background()
	}
	evs, err := evLog.QueryStream(ctx, meshPinnedArtifactsStreamID, eventlog.HLC{}, 0)
	if err != nil || len(evs) == 0 {
		return "", ""
	}
	for i := len(evs) - 1; i >= 0; i-- {
		if evs[i].Kind != meshPinnedArtifactsUpdatedKind {
			continue
		}
		var rec meshPinnedArtifactEvent
		if json.Unmarshal(evs[i].Payload, &rec) != nil {
			continue
		}
		if strings.TrimSpace(rec.Artifact.BotID) != botID || strings.TrimSpace(rec.Artifact.Path) != cleanRel {
			continue
		}
		if rec.Artifact.Deleted {
			return "", ""
		}
		if bh := strings.TrimSpace(rec.BlobHash); bh != "" {
			return bh, strings.TrimSpace(rec.OriginHost)
		}
		return "", strings.TrimSpace(rec.OriginHost)
	}
	return "", ""
}

func (h *Hub) enrichPinnedArtifacts(botID string, items []state.PinnedArtifact) []state.PinnedArtifact {
	out := make([]state.PinnedArtifact, len(items))
	for i, it := range items {
		if it.Title == "" {
			it.Title = path.Base(it.Path)
		}
		absPath, _, _, err := h.ResolveWorkspacePath(botID, it.Path)
		if err != nil {
			it.Missing = true
			out[i] = it
			continue
		}
		info, serr := os.Stat(absPath)
		if serr != nil || info.IsDir() {
			it.Missing = true
			out[i] = it
			continue
		}
		it.FileSize = info.Size()
		it.FileModTime = info.ModTime().UTC().Format(time.RFC3339)
		if it.MimeType == "" {
			it.MimeType = detectWorkspaceMIME(absPath, nil)
		}
		out[i] = it
	}
	return out
}

// BroadcastPinnedArtifacts emits the latest authoritative bot_pinned_artifacts SSE payload.
func (h *Hub) BroadcastPinnedArtifacts(botID string) {
	if h == nil || h.store == nil {
		return
	}
	botID = strings.TrimSpace(botID)
	if botID == "" || !h.hasBot(botID) {
		return
	}
	items, err := h.ListPinnedArtifacts(botID)
	if err != nil {
		return
	}
	h.BroadcastLocalSSE("bot_pinned_artifacts", botID, PinnedArtifactsPayload{
		BotID:     botID,
		Artifacts: items,
	})
}

// ListPinnedArtifacts returns active pinned artifacts for botID enriched with live file metadata.
func (h *Hub) ListPinnedArtifacts(botID string) ([]state.PinnedArtifact, error) {
	if h == nil {
		return nil, ErrHubClosed
	}
	botID = strings.TrimSpace(botID)
	if !h.hasBot(botID) {
		return nil, fmt.Errorf("%w: %s", ErrBotNotFound, botID)
	}
	if h.store == nil {
		return []state.PinnedArtifact{}, nil
	}
	items, err := h.store.ListPinnedArtifacts(botID)
	if err != nil {
		return nil, err
	}
	return h.enrichPinnedArtifacts(botID, items), nil
}

// PinArtifact pins (or refreshes in-place) a real workspace file in botID's Workspace panel.
func (h *Hub) PinArtifact(botID, relPath, title, pinnedBy string) (state.PinnedArtifact, error) {
	if h == nil {
		return state.PinnedArtifact{}, ErrHubClosed
	}
	botID = strings.TrimSpace(botID)
	if !h.hasBot(botID) {
		return state.PinnedArtifact{}, fmt.Errorf("%w: %s", ErrBotNotFound, botID)
	}
	absPath, cleanRel, _, err := h.ResolveWorkspacePath(botID, relPath)
	if err != nil {
		return state.PinnedArtifact{}, err
	}
	if cleanRel == "" {
		return state.PinnedArtifact{}, ErrWorkspaceIsDir
	}
	info, err := os.Stat(absPath)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return state.PinnedArtifact{}, ErrWorkspaceNotFound
		}
		return state.PinnedArtifact{}, err
	}
	if info.IsDir() {
		return state.PinnedArtifact{}, ErrWorkspaceIsDir
	}
	mimeType := detectWorkspaceMIME(absPath, nil)
	cleanTitle := strings.TrimSpace(title)
	if cleanTitle == "" {
		cleanTitle = path.Base(cleanRel)
	}
	if h.store == nil {
		return state.PinnedArtifact{
			BotID:       botID,
			Path:        cleanRel,
			Title:       cleanTitle,
			MimeType:    mimeType,
			PinnedBy:    pinnedBy,
			UpdatedAt:   time.Now().UTC().Format(state.FixedWidthUTCFormat),
			FileModTime: info.ModTime().UTC().Format(time.RFC3339),
			FileSize:    info.Size(),
		}, nil
	}
	originHost := h.selfCanonicalScheduleID()
	saved, err := h.store.UpsertPinnedArtifact(botID, cleanRel, cleanTitle, mimeType, pinnedBy, originHost)
	if err != nil {
		return state.PinnedArtifact{}, err
	}
	saved.FileSize = info.Size()
	saved.FileModTime = info.ModTime().UTC().Format(time.RFC3339)
	var blobHash string
	if info.Size() <= maxOutboundFileBytes {
		bctx, bcancel := context.WithTimeout(context.Background(), 3*time.Second)
		var blobErr error
		blobHash, blobErr = h.putFileIntoEventLogBlob(bctx, absPath, mimeType)
		bcancel()
		if blobErr != nil {
			log.Printf("[pinned-artifacts] store eventlog blob failed bot=%s path=%s: %v", botID, cleanRel, blobErr)
		}
	}
	h.publishMeshPinnedArtifactWithBlob(saved, blobHash)
	h.notifyLocalSyncChange("pinned_artifacts", botID)
	h.BroadcastPinnedArtifacts(botID)
	return saved, nil
}

func fileSHA256Hex(p string) (string, error) {
	f, err := os.Open(p)
	if err != nil {
		return "", err
	}
	defer f.Close()
	hasher := sha256.New()
	if _, err := io.Copy(hasher, f); err != nil {
		return "", err
	}
	return hex.EncodeToString(hasher.Sum(nil)), nil
}

// PinMediaArtifact materializes a chat media attachment as a real file inside
// the bot's workspace (under artifacts/) and pins it in-place. Reuses an
// existing file with identical SHA256 to avoid duplicate files on re-pin.
func (h *Hub) PinMediaArtifact(botID, mediaID, filename, title, pinnedBy string) (state.PinnedArtifact, error) {
	if h == nil {
		return state.PinnedArtifact{}, ErrHubClosed
	}
	botID = strings.TrimSpace(botID)
	ws, ok := h.botWorkspaceDir(botID)
	if !ok {
		return state.PinnedArtifact{}, fmt.Errorf("%w: %s", ErrBotNotFound, botID)
	}
	srcPath, _, err := h.ResolveMediaFile(mediaID)
	if err != nil {
		return state.PinnedArtifact{}, err
	}
	srcHash, err := fileSHA256Hex(srcPath)
	if err != nil {
		return state.PinnedArtifact{}, err
	}
	safeName := sanitizeUploadFilename(filename)
	if safeName == "file" {
		safeName = sanitizeUploadFilename(filepath.Base(srcPath))
	}
	if isSensitiveWorkspaceSegment(safeName) {
		safeName = "artifact-" + safeName
	}
	artDir := filepath.Join(ws, pinnedMediaArtifactsSubdir)
	if err := os.MkdirAll(artDir, 0o755); err != nil {
		return state.PinnedArtifact{}, fmt.Errorf("create artifacts dir: %w", err)
	}
	ext := filepath.Ext(safeName)
	stem := strings.TrimSuffix(safeName, ext)
	if stem == "" {
		stem = "artifact"
	}
	chosenName := safeName
	dstPath := filepath.Join(artDir, chosenName)
	reuseExisting := false
	for i := 0; i < 100; i++ {
		if i > 0 {
			chosenName = fmt.Sprintf("%s-%d%s", stem, i, ext)
			dstPath = filepath.Join(artDir, chosenName)
		}
		info, serr := os.Stat(dstPath)
		if errors.Is(serr, os.ErrNotExist) {
			break
		}
		if serr == nil && !info.IsDir() {
			if existingHash, herr := fileSHA256Hex(dstPath); herr == nil && existingHash == srcHash {
				reuseExisting = true
				break
			}
		}
	}
	if !reuseExisting {
		raw, rerr := os.ReadFile(srcPath)
		if rerr != nil {
			return state.PinnedArtifact{}, rerr
		}
		if werr := os.WriteFile(dstPath, raw, 0o644); werr != nil {
			return state.PinnedArtifact{}, werr
		}
	}
	relPath := pinnedMediaArtifactsSubdir + "/" + chosenName
	if strings.TrimSpace(title) == "" {
		title = safeName
	}
	return h.PinArtifact(botID, relPath, title, pinnedBy)
}

// UnpinArtifact tombstones a pinned artifact for botID and syncs the removal across devices.
func (h *Hub) UnpinArtifact(botID, relPath string) error {
	if h == nil {
		return ErrHubClosed
	}
	botID = strings.TrimSpace(botID)
	if !h.hasBot(botID) {
		return fmt.Errorf("%w: %s", ErrBotNotFound, botID)
	}
	cleanRel, err := cleanWorkspaceRelPath(relPath)
	if err != nil {
		return err
	}
	if cleanRel == "" {
		return ErrWorkspaceNotFound
	}
	if h.store == nil {
		return nil
	}
	originHost := h.selfCanonicalScheduleID()
	tombstone, changed, err := h.store.DeletePinnedArtifact(botID, cleanRel, originHost)
	if err != nil {
		return err
	}
	if changed {
		h.publishMeshPinnedArtifact(tombstone)
		h.notifyLocalSyncChange("pinned_artifacts", botID)
		h.BroadcastPinnedArtifacts(botID)
	}
	return nil
}

// SyncMeshPinnedArtifacts replays replicated pinned artifact events from peers.
func (h *Hub) SyncMeshPinnedArtifacts(ctx context.Context) {
	h.SyncMeshPinnedArtifactsFromStats(ctx, eventlog.ReconcileStats{})
}

// SyncMeshPinnedArtifactsFromStats replays replicated pinned artifact events using
// stats.ReceivedEvents when available and complete, falling back to QueryStream.
func (h *Hub) SyncMeshPinnedArtifactsFromStats(ctx context.Context, stats eventlog.ReconcileStats) {
	if h == nil || h.store == nil {
		return
	}
	evLog := h.EventLog()
	if evLog == nil {
		return
	}
	zzIf(ctx == nil, func() { ctx = context.Background() })
	h.meshPinnedArtifactsSyncMu.Lock()
	defer h.meshPinnedArtifactsSyncMu.Unlock()
	if h.meshPinnedArtifactsSyncLog != nil && h.meshPinnedArtifactsSyncLog != evLog {
		h.meshPinnedArtifactsSyncCursor = eventlog.HLC{}
		h.meshPinnedArtifactsSyncInit = false
	}
	h.meshPinnedArtifactsSyncLog = evLog
	warm := h.meshPinnedArtifactsSyncInit || !h.meshPinnedArtifactsSyncCursor.IsZero()
	isColdReplay := !warm
	var events []eventlog.Event
	if warm && len(stats.ReceivedEvents) > 0 && !stats.Partial {
		events = extractStreamEventsSorted(stats.ReceivedEvents, meshPinnedArtifactsStreamID)
	} else {
		qCtx, cancel := context.WithTimeout(ctx, 2*time.Second)
		defer cancel()
		queryCursor := meshStreamQueryCursor(h.meshPinnedArtifactsSyncCursor, warm, stats)
		var err error
		events, err = evLog.QueryStream(qCtx, meshPinnedArtifactsStreamID, queryCursor, 0)
		if err != nil {
			return
		}
		h.meshPinnedArtifactsSyncInit = true
	}
	if len(events) == 0 {
		return
	}
	selfHost := h.selfCanonicalScheduleID()
	maxHLC := h.meshPinnedArtifactsSyncCursor
	changedBots := make(map[string]struct{})
	for _, ev := range events {
		if ev.HLC.Compare(maxHLC) > 0 {
			maxHLC = ev.HLC
		}
		if ev.Kind != meshPinnedArtifactsUpdatedKind {
			continue
		}
		var rec meshPinnedArtifactEvent
		if json.Unmarshal(ev.Payload, &rec) != nil {
			continue
		}
		if !isColdReplay && strings.EqualFold(strings.TrimSpace(rec.OriginHost), selfHost) {
			continue
		}
		art := rec.Artifact
		if strings.TrimSpace(art.BotID) == "" || strings.TrimSpace(art.Path) == "" {
			continue
		}
		if _, changed, err := h.store.MergePinnedArtifact(art); err == nil {
			if !art.Deleted && strings.TrimSpace(rec.BlobHash) != "" {
				mCtx, mCancel := context.WithTimeout(ctx, 5*time.Second)
				if h.materializePinnedArtifactBlob(mCtx, art.BotID, art.Path, rec.BlobHash, rec.OriginHost) {
					changed = true
				}
				mCancel()
			}
			if changed {
				changedBots[strings.TrimSpace(art.BotID)] = struct{}{}
			}
		}
	}
	if !maxHLC.IsZero() && maxHLC.Compare(h.meshPinnedArtifactsSyncCursor) > 0 {
		h.meshPinnedArtifactsSyncCursor = maxHLC
	}
	for botID := range changedBots {
		h.BroadcastPinnedArtifacts(botID)
	}
}

// ReadMediaPreview returns a WorkspaceFileContent preview for a chat media file
// (specifically supporting .xlsx spreadsheet previews directly from /api/media/{id}).
func (h *Hub) ReadMediaPreview(mediaID, displayName string, full bool) (*WorkspaceFileContent, error) {
	if h == nil {
		return nil, ErrHubClosed
	}
	filePath, mimeType, err := h.ResolveMediaFile(mediaID)
	if err != nil {
		return nil, err
	}
	info, err := os.Stat(filePath)
	if err != nil {
		return nil, err
	}
	if info.IsDir() {
		return nil, ErrWorkspaceIsDir
	}
	name := strings.TrimSpace(displayName)
	if name == "" {
		name = path.Base(mediaID)
	}
	res := &WorkspaceFileContent{
		Path:     name,
		Name:     name,
		Size:     info.Size(),
		ModTime:  info.ModTime().UTC().Format(time.RFC3339),
		MimeType: mimeType,
	}
	if isXlsxFile(name, mimeType) || isXlsxFile(filePath, mimeType) {
		res.MimeType = xlsxMIMEType
		if info.Size() <= maxXlsxFileBytes {
			maxRows := defaultXlsxMaxRows
			if full {
				maxRows = fullXlsxMaxRows
			}
			wb, xerr := ParseXlsxFile(filePath, maxRows, maxXlsxCols)
			if xerr != nil {
				return nil, xerr
			}
			encoded, merr := json.Marshal(wb)
			if merr != nil {
				return nil, merr
			}
			res.Kind = "xlsx"
			res.Content = string(encoded)
			res.Truncated = wb.Truncated
			return res, nil
		}
		res.Kind = "binary"
		return res, nil
	}
	return nil, errors.New("unsupported media preview type")
}
