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
	"log"
	"mime"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

const stagedAttachmentTTL, chunkedUploadTTL, completedUploadRetainTTL, defaultUploadChunkBytes, attachmentGCInterval, runAttachmentStaleTTL = 24 * time.Hour, 6 * time.Hour, 10 * time.Minute, 1 << 20, 30 * time.Minute, 72 * time.Hour

var (
	ErrAttachmentNotFound  = errors.New("attachment not found")
	ErrAttachmentExpired   = errors.New("attachment expired or not found")
	ErrAttachmentCommitted = errors.New("attachment already committed")
	ErrAttachmentTooLarge  = errors.New("attachment exceeds size limit")
	ErrUploadNotFound      = errors.New("chunked upload session not found")
	ErrUploadOffsetInvalid = errors.New("chunked upload offset mismatch")
	ErrUploadHashMismatch  = errors.New("chunked upload sha256 mismatch")
	ErrUploadInterrupted   = errors.New("upload stream interrupted before completion")
	ErrUploadTimeout           = errors.New("upload timed out")
	ErrUploadEmpty             = errors.New("attachment is empty")
	ErrAttachmentStorageFailed = errors.New("attachment storage failed")
)

type AttachmentExpiredError struct {
	MissingIDs []string
}

func (e *AttachmentExpiredError) Error() string {
	if e == nil || len(e.MissingIDs) == 0 {
		return ErrAttachmentExpired.Error()
	}
	return fmt.Sprintf("attachment expired or not found: %s", strings.Join(e.MissingIDs, ", "))
}

func (e *AttachmentExpiredError) Unwrap() error {
	return ErrAttachmentExpired
}

func isAttachmentRecordExpired(rec state.AttachmentRecord, now time.Time) bool {
	if rec.Status == state.AttachmentStatusDeleted {
		return true
	}
	if rec.Status != state.AttachmentStatusStaged {
		return false
	}
	raw := strings.TrimSpace(rec.ExpiresAt)
	if raw == "" {
		return false
	}
	if exp, err := time.Parse(time.RFC3339Nano, raw); err == nil {
		return now.After(exp)
	}
	if exp, err := time.Parse(time.RFC3339, raw); err == nil {
		return now.After(exp)
	}
	return false
}

func classifyUploadReadErr(err error) error {
	if err == nil {
		return nil
	}
	var maxBytesErr *http.MaxBytesError
	if errors.As(err, &maxBytesErr) || errors.Is(err, ErrAttachmentTooLarge) {
		return fmt.Errorf("%w: %v", ErrAttachmentTooLarge, err)
	}
	if errors.Is(err, ErrUploadTimeout) || errors.Is(err, context.DeadlineExceeded) || errors.Is(err, os.ErrDeadlineExceeded) {
		return fmt.Errorf("%w: %v", ErrUploadTimeout, err)
	}
	var netErr net.Error
	if errors.As(err, &netErr) && netErr.Timeout() {
		return fmt.Errorf("%w: %v", ErrUploadTimeout, err)
	}
	lower := strings.ToLower(err.Error())
	if strings.Contains(lower, "timeout") || strings.Contains(lower, "deadline exceeded") || strings.Contains(lower, "no recent network activity") {
		return fmt.Errorf("%w: %v", ErrUploadTimeout, err)
	}
	if errors.Is(err, ErrUploadInterrupted) || errors.Is(err, io.ErrUnexpectedEOF) || errors.Is(err, context.Canceled) || errors.Is(err, net.ErrClosed) || errors.Is(err, http.ErrBodyReadAfterClose) {
		return fmt.Errorf("%w: %v", ErrUploadInterrupted, err)
	}
	if strings.Contains(lower, "unexpected eof") || strings.Contains(lower, "connection reset") || strings.Contains(lower, "broken pipe") || strings.Contains(lower, "stream reset") || strings.Contains(lower, "stream canceled") || strings.Contains(lower, "stream closed") || strings.Contains(lower, "canceled by remote") || strings.Contains(lower, "use of closed network connection") {
		return fmt.Errorf("%w: %v", ErrUploadInterrupted, err)
	}
	return err
}

type ChunkedUploadSession struct {
	ID                   string             `json:"uploadId"`
	BotID                string             `json:"botId"`
	Filename             string             `json:"filename"`
	ExpectedSize         int64              `json:"expectedSize,omitempty"`
	ExpectedSHA          string             `json:"sha256,omitempty"`
	ChunkSize            int64              `json:"chunkSize"`
	ReceivedBytes        int64              `json:"receivedBytes"`
	TempPath             string             `json:"-"`
	CreatedAt, UpdatedAt time.Time          `json:"-"`
	mu                   *sync.Mutex        `json:"-"`
	completed            *InboundAttachment `json:"-"`
	completedAt          time.Time          `json:"-"`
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
	zzIf(ext != "", func() { mimeType = explicitTextMIMEForExt(ext) })
	zzIf(mimeType == "" && ext != "", func() { mimeType = mime.TypeByExtension(ext) })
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
		return InboundAttachment{}, ErrUploadEmpty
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
			return InboundAttachment{}, classifyUploadReadErr(ctx.Err())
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
			return InboundAttachment{}, classifyUploadReadErr(fmt.Errorf("read upload stream: %w", rerr))
		}
	}
	if total == 0 {
		return InboundAttachment{}, ErrUploadEmpty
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
	cleanupMovedFile := func() {
		if movedTmp && !dedupHit {
			if rerr := os.Remove(storagePath); rerr != nil && !errors.Is(rerr, os.ErrNotExist) {
				log.Printf("[attachments] cleanup orphaned media file %s failed: %v", storagePath, rerr)
			}
			h.removeMediaThumbs(storageMediaID)
		}
	}
	blobHash, blobErr := h.putFileIntoEventLogBlob(ctx, storagePath, mimeType)
	if blobErr != nil {
		cleanupMovedFile()
		log.Printf("[attachments] store eventlog blob failed bot=%s att=%s: %v", botID, attID, blobErr)
		h.LogDiag("error", "storage", fmt.Sprintf("attachment blob store failed (%s): %v", attID, blobErr), map[string]string{
			"botId": botID,
			"attId": attID,
			"err":   blobErr.Error(),
		})
		return InboundAttachment{}, movedTmp, fmt.Errorf("%w: store attachment blob: %v", ErrAttachmentStorageFailed, blobErr)
	}
	now := time.Now().UTC()
	rec := state.AttachmentRecord{ID: attID, BotID: botID, BlobHash: blobHash, SHA256: shaHex, Filename: safeName, Kind: kind, MimeType: mimeType, Size: size, Status: state.AttachmentStatusStaged, OriginHost: h.localOriginHostID(), OriginPeer: h.localOriginPeerID(), Meta: meta, CreatedAt: now.Format(time.RFC3339Nano), UpdatedAt: now.Format(time.RFC3339Nano), ExpiresAt: now.Add(stagedAttachmentTTL).Format(time.RFC3339Nano)}
	if h.store != nil {
		if err := h.store.UpsertAttachment(rec); err != nil {
			cleanupMovedFile()
			log.Printf("[attachments] persist attachment metadata failed bot=%s att=%s: %v", botID, attID, err)
			h.LogDiag("error", "storage", fmt.Sprintf("attachment metadata persist failed (%s): %v", attID, err), map[string]string{
				"botId": botID,
				"attId": attID,
				"err":   err.Error(),
			})
			return InboundAttachment{}, movedTmp, fmt.Errorf("%w: persist attachment metadata: %v", ErrAttachmentStorageFailed, err)
		}
	}
	att := h.cacheAndBuildInboundAttachment(rec, storagePath, dedupHit)
	return att, movedTmp, nil
}
func (h *Hub) putFileIntoEventLogBlob(ctx context.Context, filePath, mimeType string) (string, error) {
	evLog := h.EventLog()
	if evLog == nil {
		return "", nil
	}
	zzIf(ctx == nil, func() { ctx = context.Background() })
	ref, err := evLog.PutBlobFromFile(ctx, mimeType, filePath)
	if err != nil {
		return "", err
	}
	return ref.Hex(), nil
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
	if blobHash == "" {
		var blobErr error
		blobHash, blobErr = h.putFileIntoEventLogBlob(ctx, storagePath, existing.MimeType)
		if blobErr != nil {
			log.Printf("[attachments] store deduplicated attachment blob failed bot=%s att=%s: %v", botID, attID, blobErr)
			return AttachmentHashCheckResult{}, fmt.Errorf("%w: store attachment blob: %v", ErrAttachmentStorageFailed, blobErr)
		}
	}
	now := time.Now().UTC()
	rec := state.AttachmentRecord{ID: attID, BotID: botID, BlobHash: blobHash, SHA256: cleanSHA, Filename: safeName, Kind: existing.Kind, MimeType: existing.MimeType, Size: info.Size(), Status: state.AttachmentStatusStaged, OriginHost: h.localOriginHostID(), OriginPeer: h.localOriginPeerID(), Meta: meta, CreatedAt: now.Format(time.RFC3339Nano), UpdatedAt: now.Format(time.RFC3339Nano), ExpiresAt: now.Add(stagedAttachmentTTL).Format(time.RFC3339Nano)}
	if err := h.store.UpsertAttachment(rec); err != nil {
		log.Printf("[attachments] persist deduplicated attachment metadata failed bot=%s att=%s: %v", botID, attID, err)
		return AttachmentHashCheckResult{}, fmt.Errorf("%w: persist attachment metadata: %v", ErrAttachmentStorageFailed, err)
	}
	att := h.cacheAndBuildInboundAttachment(rec, storagePath, true)
	return AttachmentHashCheckResult{Hit: true, Attachment: &att}, nil
}
func (h *Hub) resolveInboundAttachments(mediaIDs []string) ([]state.MessageMedia, []harness.Attachment, error) {
	if len(mediaIDs) == 0 {
		return nil, nil, nil
	}
	now := h.now().UTC()
	var (
		media      []state.MessageMedia
		atts       []harness.Attachment
		missingIDs []string
	)
	for _, rawID := range mediaIDs {
		id := strings.TrimSpace(rawID)
		if id == "" {
			continue
		}
		h.inboundAttsMu.Lock()
		entry, ok := h.inboundAtts[id]
		h.inboundAttsMu.Unlock()
		if ok {
			if h.store != nil {
				if rec, found, err := h.store.GetAttachment(id); err == nil && found {
					storagePath := filepath.Join(h.mediaDir, rec.StorageMediaID())
					st, serr := os.Stat(storagePath)
					if isAttachmentRecordExpired(rec, now) || serr != nil || st.IsDir() {
						h.inboundAttsMu.Lock()
						delete(h.inboundAtts, id)
						h.inboundAttsMu.Unlock()
						missingIDs = append(missingIDs, id)
						continue
					}
				}
			}
			media, atts = append(media, entry.media), append(atts, entry.att)
			continue
		}
		resolved := false
		if h.store != nil {
			if rec, found, err := h.store.GetAttachment(id); err == nil && found && !isAttachmentRecordExpired(rec, now) {
				storagePath := filepath.Join(h.mediaDir, rec.StorageMediaID())
				if st, serr := os.Stat(storagePath); serr == nil && !st.IsDir() {
					m, a := rec.ToMessageMedia(), harness.Attachment{ID: rec.ID, Kind: rec.Kind, Name: rec.Filename, MimeType: rec.MimeType, Path: storagePath, Size: rec.Size, BlobHash: rec.BlobHash, OriginPeerID: rec.OriginPeer, Width: rec.Meta.Width, Height: rec.Meta.Height, Summary: rec.Meta.Summary}
					media, atts = append(media, m), append(atts, a)
					resolved = true
				}
			}
		}
		if !resolved {
			missingIDs = append(missingIDs, id)
		}
	}
	if len(missingIDs) > 0 {
		return nil, nil, &AttachmentExpiredError{MissingIDs: missingIDs}
	}
	return media, atts, nil
}
func (h *Hub) commitInboundAttachments(mediaIDs []string, sessionID, messageUID string) {
	if len(mediaIDs) == 0 || h.store == nil {
		return
	}
	if err := h.store.CommitAttachments(mediaIDs, sessionID, messageUID); err != nil {
		log.Printf("[attachments] commit attachments failed session=%s msg=%s count=%d: %v", sessionID, messageUID, len(mediaIDs), err)
		h.LogDiag("warn", "storage", fmt.Sprintf("commit attachments failed (count=%d): %v", len(mediaIDs), err), map[string]string{
			"sessionId": sessionID,
			"msgUid":    messageUID,
			"err":       err.Error(),
		})
	}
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
		refs, err := h.store.CountStorageMediaRefs(storageID)
		if err != nil {
			log.Printf("[attachments] count media refs failed (%s); preserving file: %v", storageID, err)
			return
		}
		if refs > 0 {
			return
		}
	}
	mediaPath := filepath.Join(h.mediaDir, storageID)
	if err := os.Remove(mediaPath); err != nil && !errors.Is(err, os.ErrNotExist) {
		log.Printf("[attachments] remove media file %s failed: %v", mediaPath, err)
	}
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
	sess := ChunkedUploadSession{ID: uploadID, BotID: botID, Filename: sanitizeUploadFilename(filename), ExpectedSize: expectedSize, ExpectedSHA: strings.ToLower(strings.TrimSpace(expectedSHA)), ChunkSize: defaultUploadChunkBytes, ReceivedBytes: 0, TempPath: tmpPath, CreatedAt: now, UpdatedAt: now, mu: &sync.Mutex{}}
	h.chunkUploadsMu.Lock()
	zzIf(h.chunkUploads == nil, func() { h.chunkUploads = make(map[string]*ChunkedUploadSession) })
	h.chunkUploads[uploadID] = &sess
	h.chunkUploadsMu.Unlock()
	return sess, nil
}
func (h *Hub) lookupChunkUploadSession(botID, uploadID string) (*ChunkedUploadSession, *sync.Mutex, bool) {
	h.chunkUploadsMu.Lock()
	defer h.chunkUploadsMu.Unlock()
	sess, ok := h.chunkUploads[uploadID]
	if !ok || sess == nil || sess.BotID != botID {
		return nil, nil, false
	}
	if sess.mu == nil {
		sess.mu = &sync.Mutex{}
	}
	return sess, sess.mu, true
}
func (h *Hub) AppendUploadChunk(botID, uploadID string, offset int64, r io.Reader) (ChunkedUploadSession, error) {
	return h.AppendUploadChunkWithLength(botID, uploadID, offset, -1, r)
}
func (h *Hub) AppendUploadChunkWithLength(botID, uploadID string, offset, expectedLen int64, r io.Reader) (ChunkedUploadSession, error) {
	sess, sessMu, ok := h.lookupChunkUploadSession(botID, uploadID)
	if !ok {
		return ChunkedUploadSession{}, ErrUploadNotFound
	}
	sessMu.Lock()
	defer sessMu.Unlock()

	h.chunkUploadsMu.Lock()
	curSess, stillOK := h.chunkUploads[uploadID]
	if !stillOK || curSess != sess || curSess.BotID != botID {
		h.chunkUploadsMu.Unlock()
		return ChunkedUploadSession{}, ErrUploadNotFound
	}
	if curSess.completed != nil {
		cur := *curSess
		h.chunkUploadsMu.Unlock()
		return cur, ErrAttachmentCommitted
	}
	if offset != curSess.ReceivedBytes {
		cur := *curSess
		h.chunkUploadsMu.Unlock()
		return cur, fmt.Errorf("%w: got offset %d, expected %d", ErrUploadOffsetInvalid, offset, cur.ReceivedBytes)
	}
	tmpPath, maxRemain := curSess.TempPath, int64(maxOutboundFileBytes)-curSess.ReceivedBytes
	cur := *curSess
	h.chunkUploadsMu.Unlock()

	if maxRemain <= 0 {
		return cur, ErrAttachmentTooLarge
	}
	f, err := os.OpenFile(tmpPath, os.O_WRONLY, 0o600)
	if err != nil {
		return cur, fmt.Errorf("open chunk file: %w", err)
	}
	if err := f.Truncate(offset); err != nil {
		_ = f.Close()
		return cur, fmt.Errorf("truncate chunk file: %w", err)
	}
	if _, err := f.Seek(offset, io.SeekStart); err != nil {
		_ = f.Close()
		return cur, fmt.Errorf("seek chunk file: %w", err)
	}
	n, copyErr := io.Copy(f, io.LimitReader(r, maxRemain+1))
	closeErr := f.Close()
	if copyErr != nil {
		_ = os.Truncate(tmpPath, offset)
		return cur, classifyUploadReadErr(fmt.Errorf("write chunk: %w", copyErr))
	}
	if closeErr != nil {
		_ = os.Truncate(tmpPath, offset)
		return cur, fmt.Errorf("close chunk: %w", closeErr)
	}
	if n > maxRemain {
		_ = os.Truncate(tmpPath, offset)
		return cur, ErrAttachmentTooLarge
	}
	if expectedLen >= 0 && n != expectedLen {
		_ = os.Truncate(tmpPath, offset)
		return cur, fmt.Errorf("%w: chunk truncated (received %d of %d bytes)", ErrUploadInterrupted, n, expectedLen)
	}
	h.chunkUploadsMu.Lock()
	if curSess, stillOK = h.chunkUploads[uploadID]; !stillOK || curSess != sess {
		h.chunkUploadsMu.Unlock()
		return ChunkedUploadSession{}, ErrUploadNotFound
	}
	curSess.ReceivedBytes += n
	curSess.UpdatedAt = time.Now().UTC()
	out := *curSess
	h.chunkUploadsMu.Unlock()
	return out, nil
}
func (h *Hub) CompleteChunkedUpload(ctx context.Context, botID, uploadID string) (InboundAttachment, error) {
	sess, sessMu, ok := h.lookupChunkUploadSession(botID, uploadID)
	if !ok {
		return InboundAttachment{}, ErrUploadNotFound
	}
	sessMu.Lock()
	defer sessMu.Unlock()

	h.chunkUploadsMu.Lock()
	curSess, stillOK := h.chunkUploads[uploadID]
	if !stillOK || curSess != sess || curSess.BotID != botID {
		h.chunkUploadsMu.Unlock()
		return InboundAttachment{}, ErrUploadNotFound
	}
	if curSess.completed != nil {
		done := *curSess.completed
		h.chunkUploadsMu.Unlock()
		return done, nil
	}
	snap := *curSess
	h.chunkUploadsMu.Unlock()

	if snap.ReceivedBytes == 0 {
		return InboundAttachment{}, ErrUploadEmpty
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
		h.chunkUploadsMu.Lock()
		if curSess, stillOK := h.chunkUploads[uploadID]; stillOK && curSess == sess {
			delete(h.chunkUploads, uploadID)
		}
		h.chunkUploadsMu.Unlock()
		_ = os.Remove(snap.TempPath)
		return InboundAttachment{}, ErrUploadHashMismatch
	}
	if err := os.MkdirAll(h.mediaDir, 0o755); err != nil {
		return InboundAttachment{}, err
	}
	att, moved, err := h.finalizeInboundTempFile(ctx, botID, snap.Filename, snap.TempPath, head.Bytes(), snap.ReceivedBytes, shaHex)
	if err != nil {
		return InboundAttachment{}, err
	}
	if !moved && snap.TempPath != "" {
		_ = os.Remove(snap.TempPath)
	}
	now := time.Now().UTC()
	h.chunkUploadsMu.Lock()
	if curSess, stillOK := h.chunkUploads[uploadID]; stillOK && curSess == sess {
		attCopy := att
		curSess.completed = &attCopy
		curSess.completedAt = now
		curSess.UpdatedAt = now
		curSess.TempPath = ""
	}
	h.chunkUploadsMu.Unlock()
	return att, nil
}
func (h *Hub) AbortChunkedUpload(botID, uploadID string) error {
	sess, sessMu, ok := h.lookupChunkUploadSession(botID, uploadID)
	if !ok {
		return ErrUploadNotFound
	}
	sessMu.Lock()
	defer sessMu.Unlock()
	h.chunkUploadsMu.Lock()
	curSess, stillOK := h.chunkUploads[uploadID]
	if !stillOK || curSess != sess || curSess.BotID != botID {
		h.chunkUploadsMu.Unlock()
		return ErrUploadNotFound
	}
	tmpPath := curSess.TempPath
	delete(h.chunkUploads, uploadID)
	h.chunkUploadsMu.Unlock()
	if tmpPath != "" {
		_ = os.Remove(tmpPath)
	}
	return nil
}
func (h *Hub) RunAttachmentGC(now time.Time) int {
	if h == nil {
		return 0
	}
	cleaned := 0
	if h.store != nil {
		expired, err := h.store.ListExpiredStagedAttachments(now, 200)
		if err != nil {
			log.Printf("[attachments-gc] list expired staged attachments failed: %v", err)
			h.LogDiag("warn", "storage", fmt.Sprintf("attachment GC list expired failed: %v", err), map[string]string{
				"err": err.Error(),
			})
		} else {
			for _, rec := range expired {
				if err := h.store.DeleteAttachment(rec.ID); err != nil {
					log.Printf("[attachments-gc] delete expired attachment %s failed: %v", rec.ID, err)
					continue
				}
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
		ttl := chunkedUploadTTL
		if sess.completed != nil {
			ttl = completedUploadRetainTTL
		}
		if now.Sub(sess.UpdatedAt) > ttl {
			if sess.TempPath != "" {
				expiredUploads = append(expiredUploads, sess.TempPath)
			}
			delete(h.chunkUploads, id)
		}
	}
	h.chunkUploadsMu.Unlock()
	for _, p := range expiredUploads {
		if err := os.Remove(p); err != nil && !errors.Is(err, os.ErrNotExist) {
			log.Printf("[attachments-gc] remove expired upload %s failed: %v", p, err)
			continue
		}
		cleaned++
	}
	stagingDir := h.uploadStagingDir()
	if entries, err := os.ReadDir(stagingDir); err != nil {
		if !errors.Is(err, os.ErrNotExist) {
			log.Printf("[attachments-gc] read staging dir %s failed: %v", stagingDir, err)
		}
	} else {
		for _, ent := range entries {
			info, ierr := ent.Info()
			if ierr != nil {
				if !errors.Is(ierr, os.ErrNotExist) {
					log.Printf("[attachments-gc] stat staging entry %s failed: %v", ent.Name(), ierr)
				}
				continue
			}
			if now.Sub(info.ModTime()) > chunkedUploadTTL {
				target := filepath.Join(stagingDir, ent.Name())
				if rerr := os.RemoveAll(target); rerr != nil {
					log.Printf("[attachments-gc] remove stale staging entry %s failed: %v", target, rerr)
					continue
				}
				cleaned++
			}
		}
	}
	runAttsDir := h.runAttachmentsRootDir()
	if entries, err := os.ReadDir(runAttsDir); err != nil {
		if !errors.Is(err, os.ErrNotExist) {
			log.Printf("[attachments-gc] read run-attachments dir %s failed: %v", runAttsDir, err)
		}
	} else {
		for _, ent := range entries {
			if !strings.HasPrefix(ent.Name(), "task-") {
				continue
			}
			info, ierr := ent.Info()
			if ierr != nil {
				if !errors.Is(ierr, os.ErrNotExist) {
					log.Printf("[attachments-gc] stat run-attachment entry %s failed: %v", ent.Name(), ierr)
				}
				continue
			}
			if now.Sub(info.ModTime()) > runAttachmentStaleTTL {
				target := filepath.Join(runAttsDir, ent.Name())
				if rerr := os.RemoveAll(target); rerr != nil {
					log.Printf("[attachments-gc] remove stale run-attachment entry %s failed: %v", target, rerr)
					continue
				}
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
	h.GoBackground(func() {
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
					if _, err := evLog.RunMaintenance(h.bgCtx); err != nil && !errors.Is(err, context.Canceled) {
						log.Printf("[attachments-gc] eventlog maintenance failed: %v", err)
						h.LogDiag("warn", "storage", fmt.Sprintf("eventlog maintenance failed: %v", err), map[string]string{
							"err": err.Error(),
						})
					}
				}
			}
		}
	})
}
