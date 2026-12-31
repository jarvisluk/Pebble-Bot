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
		Artifact:   art,
	})
	if err != nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	_, _ = evLog.AppendLocal(ctx, meshPinnedArtifactsStreamID, meshPinnedArtifactsUpdatedKind, raw)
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
	h.publishMeshPinnedArtifact(saved)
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
		if _, changed, err := h.store.MergePinnedArtifact(art); err == nil && changed {
			changedBots[strings.TrimSpace(art.BotID)] = struct{}{}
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
