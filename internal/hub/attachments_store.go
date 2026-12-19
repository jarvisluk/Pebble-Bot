package hub

import (
	"bot-hub/internal/harness"
	"bot-hub/internal/state"
	"bytes"
	"cmp"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"mime"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"
)

const stagedAttachmentTTL, chunkedUploadTTL, defaultUploadChunkBytes, attachmentGCInterval, runAttachmentStaleTTL = 24 * time.Hour, 6 * time.Hour, 4 << 20, 30 * time.Minute, 72 * time.Hour

var ErrAttachmentNotFound, ErrAttachmentCommitted, ErrAttachmentTooLarge, ErrUploadNotFound, ErrUploadOffsetInvalid, ErrUploadHashMismatch = errors.New("attachment not found"), errors.New("attachment already committed"), errors.New("attachment exceeds size limit"), errors.New("chunked upload session not found"), errors.New("chunked upload offset mismatch"), errors.New("chunked upload sha256 mismatch")

type ChunkedUploadSession struct {
	ID                   string    `json:"uploadId"`
	BotID                string    `json:"botId"`
	Filename             string    `json:"filename"`
	ExpectedSize         int64     `json:"expectedSize,omitempty"`
	ExpectedSHA          string    `json:"sha256,omitempty"`
	ChunkSize            int64     `json:"chunkSize"`
	ReceivedBytes        int64     `json:"receivedBytes"`
	TempPath             string    `json:"-"`
	CreatedAt, UpdatedAt time.Time `json:"-"`
}
type AttachmentHashCheckResult struct {
	Hit        bool               `json:"hit"`
	Attachment *InboundAttachment `json:"attachment,omitempty"`
}

func (h *Hub) uploadStagingDir() string {
	if sd := h.stateDir(); sd != "" {
		return filepath.Join(sd, "upload-staging")
	}
	return filepath.Join(h.mediaDir, ".staging")
}
func (h *Hub) localOriginPeerID() string {
	if mn := h.MeshNode(); mn != nil {
		return mn.PeerID().String()
	}
	return ""
}
func (h *Hub) localOriginHostID() string {
	h.lanesMu.RLock()
	cfg := h.cfg
	h.lanesMu.RUnlock()
	if cfg != nil && cfg.Node != nil {
		if id := strings.TrimSpace(cfg.Node.ID); id != "" {
			return id
		}
	}
	host, _ := os.Hostname()
	return strings.TrimSpace(host)
}
func generateMediaID(ext string) string {
	rb := make([]byte, 4)
	_, _ = rand.Read(rb)
	return fmt.Sprintf("med_%d_%s%s", time.Now().UTC().UnixMilli(), hex.EncodeToString(rb), ext)
}
func detectAttachmentKindAndMIME(filename string, head []byte) (kind, mimeType, ext string) {
	detected := http.DetectContentType(head)
	if imgExt, ok := imageExtForMIME(detected); ok {
		return "image", detected, imgExt
	}
	rawExt := strings.ToLower(filepath.Ext(filename))
	zzIf(isSafeFileExt(rawExt), func() { ext = rawExt })
	zzIf(ext != "", func() { mimeType = mime.TypeByExtension(ext) })
	mimeType = cmp.Or(mimeType, detected)
	mimeType = cmp.Or(mimeType, "application/octet-stream")
	return "file", mimeType, ext
}
func (h *Hub) SaveInboundAttachment(botID, filename string, raw []byte) (InboundAttachment, error) {
	return h.SaveInboundAttachmentStream(context.Background(), botID, filename, bytes.NewReader(raw))
}
func (h *Hub) SaveInboundAttachmentStream(ctx context.Context, botID, filename string, r io.Reader) (InboundAttachment, error) {
	if _, ok := h.GetBot(botID); !ok {
		return InboundAttachment{}, ErrBotNotFound
	}
	if r == nil {
		return InboundAttachment{}, fmt.Errorf("attachment is empty")
	}
	if err := os.MkdirAll(h.mediaDir, 0o755); err != nil {
		return InboundAttachment{}, fmt.Errorf("create media dir: %w", err)
	}
	stagingDir := h.uploadStagingDir()
	if err := os.MkdirAll(stagingDir, 0o755); err != nil {
		return InboundAttachment{}, fmt.Errorf("create staging dir: %w", err)
	}
	tmpFile, err := os.CreateTemp(stagingDir, "in-*")
	if err != nil {
		return InboundAttachment{}, fmt.Errorf("create temp upload: %w", err)
	}
	tmpPath, cleanupTmp := tmpFile.Name(), true
	defer func() {
		zzIf(tmpFile != nil, func() { _ = tmpFile.Close() })
		zzIf(cleanupTmp && tmpPath != "", func() { _ = os.Remove(tmpPath) })
	}()
	hasher := sha256.New()
	var headBuf bytes.Buffer
	buf := make([]byte, 32*1024)
	var total int64
	for {
		if ctx != nil && ctx.Err() != nil {
			return InboundAttachment{}, ctx.Err()
		}
		n, rerr := r.Read(buf)
		if n > 0 {
			total += int64(n)
			if total > maxOutboundFileBytes {
				return InboundAttachment{}, fmt.Errorf("%w: file exceeds %d bytes limit", ErrAttachmentTooLarge, maxOutboundFileBytes)
			}
			chunk := buf[:n]
			if headBuf.Len() < 512 {
				need := 512 - headBuf.Len()
				zzIf(len(chunk) < need, func() { need = len(chunk) })
				headBuf.Write(chunk[:need])
			}
			if _, werr := tmpFile.Write(chunk); werr != nil {
				return InboundAttachment{}, fmt.Errorf("write temp upload: %w", werr)
			}
			_, _ = hasher.Write(chunk)
		}
		if rerr == io.EOF {
			break
		}
		if rerr != nil {
			return InboundAttachment{}, fmt.Errorf("read upload stream: %w", rerr)
		}
	}
	if total == 0 {
		return InboundAttachment{}, fmt.Errorf("attachment is empty")
	}
	if err := tmpFile.Close(); err != nil {
		tmpFile = nil
		return InboundAttachment{}, fmt.Errorf("close temp upload: %w", err)
	}
	tmpFile = nil
	shaHex := hex.EncodeToString(hasher.Sum(nil))
	att, committed, err := h.finalizeInboundTempFile(ctx, botID, filename, tmpPath, headBuf.Bytes(), total, shaHex)
	if err != nil {
		return InboundAttachment{}, err
	}
	zzIf(committed, func() { cleanupTmp = false })
	return att, nil
}
func (h *Hub) finalizeInboundTempFile(ctx context.Context, botID, filename, tmpPath string, head []byte, size int64, shaHex string) (InboundAttachment, bool, error) {
	safeName := sanitizeUploadFilename(filename)
	kind, mimeType, ext := detectAttachmentKindAndMIME(safeName, head)
	if kind == "image" && size > maxOutboundImageBytes {
		return InboundAttachment{}, false, fmt.Errorf("%w: image exceeds %d bytes limit", ErrAttachmentTooLarge, maxOutboundImageBytes)
	}
	if size > maxOutboundFileBytes {
		return InboundAttachment{}, false, fmt.Errorf("%w: file exceeds %d bytes limit", ErrAttachmentTooLarge, maxOutboundFileBytes)
	}
	attID := generateMediaID(ext)
	storageMediaID, storagePath, movedTmp, dedupHit := attID, filepath.Join(h.mediaDir, attID), false, false
	if h.store != nil && shaHex != "" {
		if existing, ok, err := h.store.GetAttachmentBySHA256(shaHex); err == nil && ok {
			existingStorageID := existing.StorageMediaID()
			existingPath := filepath.Join(h.mediaDir, existingStorageID)
			if st, serr := os.Stat(existingPath); serr == nil && !st.IsDir() && st.Size() == size {
				storageMediaID, storagePath, dedupHit = existingStorageID, existingPath, true
			}
		}
	}
	if !dedupHit {
		if err := os.Chmod(tmpPath, 0o644); err != nil {
			return InboundAttachment{}, false, fmt.Errorf("chmod upload: %w", err)
		}
		if err := os.Rename(tmpPath, storagePath); err != nil {
			return InboundAttachment{}, false, fmt.Errorf("store media file: %w", err)
		}
		movedTmp = true
	}
	meta := inspectAttachmentFile(storagePath, safeName, mimeType, kind)
	zzIf(storageMediaID != attID, func() { meta.MediaFileID = storageMediaID })
	blobHash, now := h.putFileIntoEventLogBlob(ctx, storagePath, mimeType), time.Now().UTC()
	rec := state.AttachmentRecord{ID: attID, BotID: botID, BlobHash: blobHash, SHA256: shaHex, Filename: safeName, Kind: kind, MimeType: mimeType, Size: size, Status: state.AttachmentStatusStaged, OriginHost: h.localOriginHostID(), OriginPeer: h.localOriginPeerID(), Meta: meta, CreatedAt: now.Format(time.RFC3339Nano), UpdatedAt: now.Format(time.RFC3339Nano), ExpiresAt: now.Add(stagedAttachmentTTL).Format(time.RFC3339Nano)}
	zzIf(h.store != nil, func() { _ = h.store.UpsertAttachment(rec) })
	att := h.cacheAndBuildInboundAttachment(rec, storagePath, dedupHit)
	return att, movedTmp, nil
}
func (h *Hub) putFileIntoEventLogBlob(ctx context.Context, filePath, mimeType string) string {
	evLog := h.EventLog()
	if evLog == nil {
		return ""
	}
	zzIf(ctx == nil, func() { ctx = context.Background() })
	ref, err := evLog.PutBlobFromFile(ctx, mimeType, filePath)
	if err != nil {
		return ""
	}
	return ref.Hex()
}
func (h *Hub) cacheAndBuildInboundAttachment(rec state.AttachmentRecord, storagePath string, deduplicated bool) InboundAttachment {
	media, hAtt := rec.ToMessageMedia(), harness.Attachment{ID: rec.ID, Kind: rec.Kind, Name: rec.Filename, MimeType: rec.MimeType, Path: storagePath, Size: rec.Size, BlobHash: rec.BlobHash, OriginPeerID: rec.OriginPeer, Width: rec.Meta.Width, Height: rec.Meta.Height, Summary: rec.Meta.Summary}
	h.inboundAttsMu.Lock()
	zzIf(h.inboundAtts == nil, func() { h.inboundAtts = make(map[string]inboundAttEntry) })
	h.inboundAtts[rec.ID] = inboundAttEntry{media: media, att: hAtt}
	h.inboundAttsMu.Unlock()
	return InboundAttachment{Media: media, Meta: &rec.Meta, Deduplicated: deduplicated}
}
func (h *Hub) CheckInboundAttachmentByHash(ctx context.Context, botID, sha256Hex, filename string, size int64) (AttachmentHashCheckResult, error) {
	if _, ok := h.GetBot(botID); !ok {
		return AttachmentHashCheckResult{}, ErrBotNotFound
	}
	cleanSHA := strings.ToLower(strings.TrimSpace(sha256Hex))
	if len(cleanSHA) != 64 || h.store == nil {
		return AttachmentHashCheckResult{Hit: false}, nil
	}
	existing, ok, err := h.store.GetAttachmentBySHA256(cleanSHA)
	if err != nil || !ok {
		return AttachmentHashCheckResult{Hit: false}, nil
	}
	storageID := existing.StorageMediaID()
	storagePath := filepath.Join(h.mediaDir, storageID)
	info, serr := os.Stat(storagePath)
	if serr != nil || info.IsDir() || (size > 0 && info.Size() != size) {
		return AttachmentHashCheckResult{Hit: false}, nil
	}
	safeName := sanitizeUploadFilename(filename)
	zzIf(safeName == "file" && existing.Filename != "", func() { safeName = existing.Filename })
	ext := strings.ToLower(filepath.Ext(storageID))
	attID, meta := generateMediaID(ext), existing.Meta
	meta.MediaFileID = storageID
	blobHash := existing.BlobHash
	zzIf(blobHash == "", func() { blobHash = h.putFileIntoEventLogBlob(ctx, storagePath, existing.MimeType) })
	now := time.Now().UTC()
	rec := state.AttachmentRecord{ID: attID, BotID: botID, BlobHash: blobHash, SHA256: cleanSHA, Filename: safeName, Kind: existing.Kind, MimeType: existing.MimeType, Size: info.Size(), Status: state.AttachmentStatusStaged, OriginHost: h.localOriginHostID(), OriginPeer: h.localOriginPeerID(), Meta: meta, CreatedAt: now.Format(time.RFC3339Nano), UpdatedAt: now.Format(time.RFC3339Nano), ExpiresAt: now.Add(stagedAttachmentTTL).Format(time.RFC3339Nano)}
	if err := h.store.UpsertAttachment(rec); err != nil {
		return AttachmentHashCheckResult{}, err
	}
	att := h.cacheAndBuildInboundAttachment(rec, storagePath, true)
	return AttachmentHashCheckResult{Hit: true, Attachment: &att}, nil
}
func (h *Hub) resolveInboundAttachments(mediaIDs []string) ([]state.MessageMedia, []harness.Attachment) {
	if len(mediaIDs) == 0 {
		return nil, nil
	}
	var media []state.MessageMedia
	var atts []harness.Attachment
	for _, rawID := range mediaIDs {
		id := strings.TrimSpace(rawID)
		if id == "" {
			continue
		}
		h.inboundAttsMu.Lock()
		entry, ok := h.inboundAtts[id]
		h.inboundAttsMu.Unlock()
		if ok {
			media, atts = append(media, entry.media), append(atts, entry.att)
			continue
		}
		if h.store != nil {
			if rec, found, err := h.store.GetAttachment(id); err == nil && found && rec.Status != state.AttachmentStatusDeleted {
				storagePath := filepath.Join(h.mediaDir, rec.StorageMediaID())
				if st, serr := os.Stat(storagePath); serr == nil && !st.IsDir() {
					m, a := rec.ToMessageMedia(), harness.Attachment{ID: rec.ID, Kind: rec.Kind, Name: rec.Filename, MimeType: rec.MimeType, Path: storagePath, Size: rec.Size, BlobHash: rec.BlobHash, OriginPeerID: rec.OriginPeer, Width: rec.Meta.Width, Height: rec.Meta.Height, Summary: rec.Meta.Summary}
					media, atts = append(media, m), append(atts, a)
				}
			}
		}
	}
	return media, atts
}
func (h *Hub) commitInboundAttachments(mediaIDs []string, sessionID, messageUID string) {
	if len(mediaIDs) == 0 {
		return
	}
	zzIf(h.store != nil, func() { _ = h.store.CommitAttachments(mediaIDs, sessionID, messageUID) })
}
// AttachmentOriginHost returns the origin host recorded for an attachment, if any.
func (h *Hub) AttachmentOriginHost(botID, attID string) (string, bool) {
	if h == nil || h.store == nil {
		return "", false
	}
	attID = strings.TrimSpace(attID)
	if attID == "" {
		return "", false
	}
	rec, found, err := h.store.GetAttachment(attID)
	if err != nil || !found {
		return "", false
	}
	if botID != "" && rec.BotID != "" && rec.BotID != botID {
		return "", false
	}
	origin := strings.TrimSpace(rec.OriginHost)
	if origin == "" || (h.HostID() != "" && strings.EqualFold(origin, h.HostID())) {
		return "", false
	}
	return origin, true
}

func (h *Hub) DeleteStagedAttachment(botID, attID string) error {
	if _, ok := h.GetBot(botID); !ok {
		return ErrBotNotFound
	}
	if attID = strings.TrimSpace(attID); attID == "" {
		return ErrAttachmentNotFound
	}
	var storageID string
	if h.store != nil {
		rec, found, err := h.store.GetAttachment(attID)
		if err != nil {
			return err
		}
		if !found {
			h.inboundAttsMu.Lock()
			_, inMem := h.inboundAtts[attID]
			delete(h.inboundAtts, attID)
			h.inboundAttsMu.Unlock()
			if !inMem {
				return ErrAttachmentNotFound
			}
			return nil
		}
		if rec.BotID != "" && rec.BotID != botID {
			return ErrAttachmentNotFound
		}
		if rec.Status == state.AttachmentStatusCommitted {
			return ErrAttachmentCommitted
		}
		storageID = rec.StorageMediaID()
		if err := h.store.DeleteAttachment(attID); err != nil {
			return err
		}
	}
	h.inboundAttsMu.Lock()
	delete(h.inboundAtts, attID)
	h.inboundAttsMu.Unlock()
	zzIf(storageID != "", func() { h.removeUnreferencedMediaFile(storageID) })
	return nil
}
func (h *Hub) removeUnreferencedMediaFile(storageID string) {
	if storageID = strings.TrimSpace(storageID); storageID == "" || !isValidMediaID(storageID) {
		return
	}
	if h.store != nil {
		if refs, err := h.store.CountStorageMediaRefs(storageID); err == nil && refs > 0 {
			return
		}
	}
	_ = os.Remove(filepath.Join(h.mediaDir, storageID))
	h.removeMediaThumbs(storageID)
}
func (h *Hub) ListBotAttachments(botID, sessionID string, limit int) ([]state.AttachmentRecord, error) {
	if _, ok := h.GetBot(botID); !ok {
		return nil, ErrBotNotFound
	}
	if h.store == nil {
		return nil, nil
	}
	return h.store.ListBotAttachments(botID, sessionID, limit)
}
func (h *Hub) InitChunkedUpload(botID, filename string, expectedSize int64, expectedSHA string) (ChunkedUploadSession, error) {
	if _, ok := h.GetBot(botID); !ok {
		return ChunkedUploadSession{}, ErrBotNotFound
	}
	if expectedSize > maxOutboundFileBytes {
		return ChunkedUploadSession{}, fmt.Errorf("%w: file exceeds %d bytes limit", ErrAttachmentTooLarge, maxOutboundFileBytes)
	}
	stagingDir := h.uploadStagingDir()
	if err := os.MkdirAll(stagingDir, 0o755); err != nil {
		return ChunkedUploadSession{}, fmt.Errorf("create staging dir: %w", err)
	}
	rb := make([]byte, 8)
	_, _ = rand.Read(rb)
	uploadID := "upl_" + hex.EncodeToString(rb)
	tmpPath := filepath.Join(stagingDir, uploadID+".part")
	f, err := os.OpenFile(tmpPath, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o600)
	if err != nil {
		return ChunkedUploadSession{}, fmt.Errorf("create chunk file: %w", err)
	}
	_ = f.Close()
	now := time.Now().UTC()
	sess := ChunkedUploadSession{ID: uploadID, BotID: botID, Filename: sanitizeUploadFilename(filename), ExpectedSize: expectedSize, ExpectedSHA: strings.ToLower(strings.TrimSpace(expectedSHA)), ChunkSize: defaultUploadChunkBytes, ReceivedBytes: 0, TempPath: tmpPath, CreatedAt: now, UpdatedAt: now}
	h.chunkUploadsMu.Lock()
	zzIf(h.chunkUploads == nil, func() { h.chunkUploads = make(map[string]*ChunkedUploadSession) })
	h.chunkUploads[uploadID] = &sess
	h.chunkUploadsMu.Unlock()
	return sess, nil
}
func (h *Hub) AppendUploadChunk(botID, uploadID string, offset int64, r io.Reader) (ChunkedUploadSession, error) {
	h.chunkUploadsMu.Lock()
	sess, ok := h.chunkUploads[uploadID]
	if !ok || sess.BotID != botID {
		h.chunkUploadsMu.Unlock()
		return ChunkedUploadSession{}, ErrUploadNotFound
	}
	if offset != sess.ReceivedBytes {
		cur := *sess
		h.chunkUploadsMu.Unlock()
		return cur, fmt.Errorf("%w: got offset %d, expected %d", ErrUploadOffsetInvalid, offset, cur.ReceivedBytes)
	}
	tmpPath, maxRemain := sess.TempPath, int64(maxOutboundFileBytes)-sess.ReceivedBytes
	h.chunkUploadsMu.Unlock()
	if maxRemain <= 0 {
		return ChunkedUploadSession{}, ErrAttachmentTooLarge
	}
	f, err := os.OpenFile(tmpPath, os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		return ChunkedUploadSession{}, fmt.Errorf("open chunk file: %w", err)
	}
	n, err := io.Copy(f, io.LimitReader(r, maxRemain+1))
	closeErr := f.Close()
	if err != nil {
		return ChunkedUploadSession{}, fmt.Errorf("write chunk: %w", err)
	}
	if closeErr != nil {
		return ChunkedUploadSession{}, fmt.Errorf("close chunk: %w", closeErr)
	}
	if n > maxRemain {
		_ = os.Truncate(tmpPath, offset)
		return ChunkedUploadSession{}, ErrAttachmentTooLarge
	}
	h.chunkUploadsMu.Lock()
	if sess, ok = h.chunkUploads[uploadID]; !ok {
		h.chunkUploadsMu.Unlock()
		return ChunkedUploadSession{}, ErrUploadNotFound
	}
	sess.ReceivedBytes += n
	sess.UpdatedAt = time.Now().UTC()
	out := *sess
	h.chunkUploadsMu.Unlock()
	return out, nil
}
func (h *Hub) CompleteChunkedUpload(ctx context.Context, botID, uploadID string) (InboundAttachment, error) {
	h.chunkUploadsMu.Lock()
	sess, ok := h.chunkUploads[uploadID]
	if !ok || sess.BotID != botID {
		h.chunkUploadsMu.Unlock()
		return InboundAttachment{}, ErrUploadNotFound
	}
	snap := *sess
	delete(h.chunkUploads, uploadID)
	h.chunkUploadsMu.Unlock()
	cleanup := true
	defer func() { zzIf(cleanup, func() { _ = os.Remove(snap.TempPath) }) }()
	if snap.ReceivedBytes == 0 {
		return InboundAttachment{}, fmt.Errorf("attachment is empty")
	}
	if snap.ExpectedSize > 0 && snap.ReceivedBytes != snap.ExpectedSize {
		return InboundAttachment{}, fmt.Errorf("upload size mismatch: got %d, want %d", snap.ReceivedBytes, snap.ExpectedSize)
	}
	f, err := os.Open(snap.TempPath)
	if err != nil {
		return InboundAttachment{}, err
	}
	hasher := sha256.New()
	var head bytes.Buffer
	buf := make([]byte, 32*1024)
	for {
		n, rerr := f.Read(buf)
		if n > 0 {
			chunk := buf[:n]
			if head.Len() < 512 {
				need := min(512-head.Len(), len(chunk))
				head.Write(chunk[:need])
			}
			_, _ = hasher.Write(chunk)
		}
		if rerr == io.EOF {
			break
		}
		if rerr != nil {
			_ = f.Close()
			return InboundAttachment{}, rerr
		}
	}
	_ = f.Close()
	shaHex := hex.EncodeToString(hasher.Sum(nil))
	if snap.ExpectedSHA != "" && !strings.EqualFold(snap.ExpectedSHA, shaHex) {
		return InboundAttachment{}, ErrUploadHashMismatch
	}
	if err := os.MkdirAll(h.mediaDir, 0o755); err != nil {
		return InboundAttachment{}, err
	}
	att, moved, err := h.finalizeInboundTempFile(ctx, botID, snap.Filename, snap.TempPath, head.Bytes(), snap.ReceivedBytes, shaHex)
	if err != nil {
		return InboundAttachment{}, err
	}
	zzIf(moved, func() { cleanup = false })
	return att, nil
}
func (h *Hub) AbortChunkedUpload(botID, uploadID string) error {
	h.chunkUploadsMu.Lock()
	sess, ok := h.chunkUploads[uploadID]
	if !ok || sess.BotID != botID {
		h.chunkUploadsMu.Unlock()
		return ErrUploadNotFound
	}
	tmpPath := sess.TempPath
	delete(h.chunkUploads, uploadID)
	h.chunkUploadsMu.Unlock()
	_ = os.Remove(tmpPath)
	return nil
}
func (h *Hub) RunAttachmentGC(now time.Time) int {
	if h == nil {
		return 0
	}
	cleaned := 0
	if h.store != nil {
		if expired, err := h.store.ListExpiredStagedAttachments(now, 200); err == nil {
			for _, rec := range expired {
				_ = h.store.DeleteAttachment(rec.ID)
				h.inboundAttsMu.Lock()
				delete(h.inboundAtts, rec.ID)
				h.inboundAttsMu.Unlock()
				h.removeUnreferencedMediaFile(rec.StorageMediaID())
				cleaned++
			}
		}
	}
	h.chunkUploadsMu.Lock()
	var expiredUploads []string
	for id, sess := range h.chunkUploads {
		if now.Sub(sess.UpdatedAt) > chunkedUploadTTL {
			expiredUploads = append(expiredUploads, sess.TempPath)
			delete(h.chunkUploads, id)
		}
	}
	h.chunkUploadsMu.Unlock()
	for _, p := range expiredUploads {
		_ = os.Remove(p)
		cleaned++
	}
	if entries, err := os.ReadDir(h.uploadStagingDir()); err == nil {
		for _, ent := range entries {
			if info, ierr := ent.Info(); ierr == nil && now.Sub(info.ModTime()) > chunkedUploadTTL {
				_ = os.RemoveAll(filepath.Join(h.uploadStagingDir(), ent.Name()))
				cleaned++
			}
		}
	}
	if entries, err := os.ReadDir(h.runAttachmentsRootDir()); err == nil {
		for _, ent := range entries {
			if !strings.HasPrefix(ent.Name(), "task-") {
				continue
			}
			if info, ierr := ent.Info(); ierr == nil && now.Sub(info.ModTime()) > runAttachmentStaleTTL {
				_ = os.RemoveAll(filepath.Join(h.runAttachmentsRootDir(), ent.Name()))
				cleaned++
			}
		}
	}
	return cleaned
}
func (h *Hub) startAttachmentGCLoop() {
	if h == nil {
		return
	}
	go func() {
		h.RunAttachmentGC(time.Now().UTC())
		ticker := time.NewTicker(attachmentGCInterval)
		defer ticker.Stop()
		for {
			select {
			case <-h.bgCtx.Done():
				return
			case now := <-ticker.C:
				h.RunAttachmentGC(now.UTC())
				if evLog := h.EventLog(); evLog != nil {
					_, _ = evLog.RunMaintenance(h.bgCtx)
				}
			}
		}
	}()
}
