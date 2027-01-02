package hub

import (
	"bot-hub/internal/eventlog"
	"bot-hub/internal/harness"
	"github.com/jarvisluk/pebble-kit/mesh"
	"cmp"
	"context"
	"errors"
	"fmt"
	"io"
	"log"
	"os"
	"path/filepath"
	"strings"
)

func (h *Hub) runAttachmentsRootDir() string {
	if sd := h.stateDir(); sd != "" {
		return filepath.Join(sd, "run-attachments")
	}
	return filepath.Join(os.TempDir(), "pebble-run-attachments")
}
func (h *Hub) mediaThumbsDir() string {
	if sd := h.stateDir(); sd != "" {
		return filepath.Join(sd, "media-thumbs")
	}
	return filepath.Join(os.TempDir(), "pebble-media-thumbs")
}
func sanitizeScopeSegment(raw string) string {
	s := strings.TrimSpace(raw)
	if s == "" {
		return "default"
	}
	var b strings.Builder
	for _, r := range s {
		if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '-' || r == '_' {
			b.WriteRune(r)
		} else {
			b.WriteByte('_')
		}
	}
	out := strings.Trim(b.String(), "_")
	return cmp.Or(out, "default")
}
func linkOrCopyReadOnly(src, dst string) error {
	if src == "" || dst == "" {
		return errors.New("source and destination paths are required")
	}
	if st, err := os.Stat(dst); err == nil && !st.IsDir() {
		return nil
	}
	if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
		return err
	}
	if err := os.Link(src, dst); err == nil {
		_ = os.Chmod(dst, 0o444)
		return nil
	}
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	tmp, err := os.CreateTemp(filepath.Dir(dst), ".mat-*")
	if err != nil {
		return err
	}
	tmpPath, cleanup := tmp.Name(), true
	defer func() { zzIf(cleanup, func() { _ = os.Remove(tmpPath) }) }()
	if _, err := io.Copy(tmp, in); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Chmod(tmpPath, 0o444); err != nil {
		return err
	}
	if err := os.Rename(tmpPath, dst); err != nil {
		return err
	}
	cleanup = false
	return nil
}
func (h *Hub) ensureRunAttachmentsScopeDir(scope string) string {
	scopeDir := filepath.Join(h.runAttachmentsRootDir(), sanitizeScopeSegment(scope))
	if err := os.MkdirAll(scopeDir, 0o755); err != nil {
		return ""
	}
	return scopeDir
}
func (h *Hub) materializeAttachmentList(scope string, atts []harness.Attachment) ([]harness.Attachment, []string) {
	if len(atts) == 0 {
		return nil, nil
	}
	scopeDir := h.ensureRunAttachmentsScopeDir(scope)
	if scopeDir == "" {
		return append([]harness.Attachment(nil), atts...), nil
	}
	out, hasMaterialized := make([]harness.Attachment, len(atts)), false
	for i, a := range atts {
		cp := a
		if src := strings.TrimSpace(cp.Path); src != "" {
			if _, serr := os.Stat(src); serr == nil {
				safeName := sanitizeUploadFilename(cp.Name)
				dstName := safeName
				if strings.TrimSpace(cp.ID) != "" {
					dstName = sanitizeScopeSegment(cp.ID) + "-" + safeName
				}
				dstPath := filepath.Join(scopeDir, dstName)
				if isPathWithinDir(scopeDir, dstPath) && evalCleanPath(dstPath) != evalCleanPath(scopeDir) {
					if err := linkOrCopyReadOnly(src, dstPath); err == nil {
						cp.Path, cp.WorkspacePath, hasMaterialized = dstPath, "", true
					}
				}
			}
		}
		out[i] = cp
	}
	if !hasMaterialized {
		return out, nil
	}
	return out, []string{scopeDir}
}
func (h *Hub) MaterializeAttachmentsForBot(botID string, atts []harness.Attachment) ([]harness.Attachment, []string) {
	return h.materializeAttachmentList("bot-"+botID, atts)
}
func (h *Hub) MaterializeAttachmentsForTask(taskID string, atts []harness.Attachment) ([]harness.Attachment, []string) {
	return h.materializeAttachmentList("task-"+taskID, atts)
}

type MaterializedAttachmentResult struct {
	ID       string `json:"id"`
	Filename string `json:"filename"`
	Kind     string `json:"kind"`
	MimeType string `json:"mimeType"`
	Size     int64  `json:"size"`
	Width    int    `json:"width,omitempty"`
	Height   int    `json:"height,omitempty"`
	Summary  string `json:"summary,omitempty"`
	Path     string `json:"path"`
	ReadOnly bool   `json:"readOnly"`
}

func (h *Hub) MaterializeAttachmentByID(ctx context.Context, botID, attID string) (*MaterializedAttachmentResult, error) {
	if _, ok := h.GetBot(botID); !ok {
		return nil, ErrBotNotFound
	}
	if attID = strings.TrimSpace(attID); attID == "" || h.store == nil {
		return nil, ErrAttachmentNotFound
	}
	rec, found, err := h.store.GetAttachment(attID)
	if err != nil {
		return nil, err
	}
	if !found || rec.BotID != botID || rec.Status == "deleted" {
		return nil, ErrAttachmentNotFound
	}
	storagePath := filepath.Join(h.mediaDir, rec.StorageMediaID())
	if _, serr := os.Stat(storagePath); serr != nil {
		if rec.BlobHash != "" {
			if fetchedPath, ferr := h.materializeBlobToPath(ctx, rec.OriginPeer, rec.BlobHash, storagePath); ferr == nil {
				storagePath = fetchedPath
			} else {
				return nil, fmt.Errorf("attachment blob unavailable: %w", ferr)
			}
		} else {
			return nil, ErrAttachmentNotFound
		}
	}
	mat, _ := h.MaterializeAttachmentsForBot(botID, []harness.Attachment{{ID: rec.ID, Kind: rec.Kind, Name: rec.Filename, MimeType: rec.MimeType, Path: storagePath, Size: rec.Size, BlobHash: rec.BlobHash, Width: rec.Meta.Width, Height: rec.Meta.Height, Summary: rec.Meta.Summary}})
	if len(mat) == 0 || mat[0].Path == "" {
		return nil, ErrAttachmentNotFound
	}
	return &MaterializedAttachmentResult{ID: rec.ID, Filename: rec.Filename, Kind: rec.Kind, MimeType: rec.MimeType, Size: rec.Size, Width: rec.Meta.Width, Height: rec.Meta.Height, Summary: rec.Meta.Summary, Path: mat[0].Path, ReadOnly: true}, nil
}
func (h *Hub) EnsureAttachmentBlobs(ctx context.Context, atts []harness.Attachment) []harness.Attachment {
	if len(atts) == 0 {
		return nil
	}
	evLog, originPeer, out := h.EventLog(), h.localOriginPeerID(), make([]harness.Attachment, len(atts))
	for i, a := range atts {
		cp := a
		zzIf(cp.OriginPeerID == "" && originPeer != "", func() { cp.OriginPeerID = originPeer })
		if cp.BlobHash == "" && evLog != nil && strings.TrimSpace(cp.Path) != "" {
			f, err := os.Open(cp.Path)
			if err != nil {
				log.Printf("[attachments] open file for eventlog blob failed id=%s path=%s: %v", cp.ID, cp.Path, err)
			} else {
				ref, perr := evLog.PutBlob(ctx, cp.MimeType, f)
				_ = f.Close()
				if perr != nil {
					log.Printf("[attachments] put eventlog blob failed id=%s path=%s: %v", cp.ID, cp.Path, perr)
				} else {
					cp.BlobHash = ref.Hex()
					if h.store != nil && cp.ID != "" {
						if uerr := h.store.UpdateAttachmentBlobHash(cp.ID, cp.BlobHash, cp.OriginPeerID); uerr != nil {
							log.Printf("[attachments] update attachment blob hash failed id=%s: %v", cp.ID, uerr)
						}
					}
				}
			}
		}
		out[i] = cp
	}
	return out
}
func (h *Hub) materializeBlobToPath(ctx context.Context, originPeerStr, blobHashHex, dstPath string) (string, error) {
	evLog := h.EventLog()
	if evLog == nil {
		return "", errors.New("eventlog unavailable")
	}
	hash, err := eventlog.ParseBlobHash(blobHashHex)
	if err != nil {
		return "", err
	}
	has, err := evLog.HasBlob(ctx, hash)
	if err != nil {
		return "", err
	}
	if !has {
		ms := h.MeshSync()
		if ms == nil {
			return "", errors.New("mesh sync unavailable to fetch remote attachment blob")
		}
		fetched := false
		var lastErr error
		tried := make(map[mesh.PeerID]struct{}, 4)
		tryPeer := func(p mesh.PeerID) bool {
			if p.IsZero() {
				return false
			}
			if _, seen := tried[p]; seen {
				return false
			}
			tried[p] = struct{}{}
			if _, ferr := ms.FetchBlob(ctx, p, hash); ferr == nil {
				fetched = true
				return true
			} else {
				lastErr = ferr
				return false
			}
		}
		if peer, perr := mesh.ParsePeerID(originPeerStr); perr == nil && !peer.IsZero() {
			tryPeer(peer)
		}
		if !fetched {
			if mn := h.MeshNode(); mn != nil {
				for _, peer := range mn.ConnectedPeers() {
					if ctx.Err() != nil {
						return "", ctx.Err()
					}
					if tryPeer(peer) {
						break
					}
				}
			}
		}
		if !fetched {
			if lastErr != nil {
				return "", fmt.Errorf("fetch blob %s: %w", blobHashHex[:min(12, len(blobHashHex))], lastErr)
			}
			return "", errors.New("no reachable peer for remote attachment blob")
		}
	}
	if blobDisk := evLog.BlobPath(hash); blobDisk != "" {
		if err := linkOrCopyReadOnly(blobDisk, dstPath); err == nil {
			return dstPath, nil
		}
	}
	rc, _, err := evLog.GetBlob(ctx, hash)
	if err != nil {
		return "", err
	}
	defer rc.Close()
	if err := os.MkdirAll(filepath.Dir(dstPath), 0o755); err != nil {
		return "", err
	}
	tmp, err := os.CreateTemp(filepath.Dir(dstPath), ".blob-*")
	if err != nil {
		return "", err
	}
	tmpPath, cleanup := tmp.Name(), true
	defer func() { zzIf(cleanup, func() { _ = os.Remove(tmpPath) }) }()
	if _, err := io.Copy(tmp, rc); err != nil {
		_ = tmp.Close()
		return "", err
	}
	if err := tmp.Close(); err != nil {
		return "", err
	}
	if err := os.Chmod(tmpPath, 0o444); err != nil {
		return "", err
	}
	if err := os.Rename(tmpPath, dstPath); err != nil {
		return "", err
	}
	cleanup = false
	return dstPath, nil
}
func (h *Hub) MaterializeRemoteMeshAttachments(ctx context.Context, remotePeer mesh.PeerID, taskID string, atts []harness.Attachment) ([]harness.Attachment, []string, error) {
	if len(atts) == 0 {
		return nil, nil, nil
	}
	scopeDir := filepath.Join(h.runAttachmentsRootDir(), sanitizeScopeSegment("task-"+taskID))
	if err := os.MkdirAll(scopeDir, 0o755); err != nil {
		return nil, nil, fmt.Errorf("create remote attachment dir: %w", err)
	}
	out := make([]harness.Attachment, 0, len(atts))
	for _, a := range atts {
		cp := a
		cp.WorkspacePath = ""
		safeName := sanitizeUploadFilename(cp.Name)
		dstName := safeName
		if strings.TrimSpace(cp.ID) != "" {
			dstName = sanitizeScopeSegment(cp.ID) + "-" + safeName
		}
		dstPath := filepath.Join(scopeDir, dstName)
		if !isPathWithinDir(scopeDir, dstPath) || evalCleanPath(dstPath) == evalCleanPath(scopeDir) {
			return nil, nil, fmt.Errorf("attachment path %q escapes scope directory", dstName)
		}
		if cp.BlobHash != "" {
			peerStr := strings.TrimSpace(cp.OriginPeerID)
			zzIf(peerStr == "" && !remotePeer.IsZero(), func() { peerStr = remotePeer.String() })
			matPath, err := h.materializeBlobToPath(ctx, peerStr, cp.BlobHash, dstPath)
			if err != nil {
				return nil, nil, err
			}
			cp.Path = matPath
		} else {
			cp.Path = ""
		}
		out = append(out, cp)
	}
	return out, []string{scopeDir}, nil
}
func normalizeThumbBucket(raw int) int {
	switch {
	case raw <= 0:
		return 0
	case raw <= 160:
		return 160
	case raw <= 320:
		return 320
	case raw <= 480:
		return 480
	default:
		return 640
	}
}
func (h *Hub) ResolveMediaThumbnail(mediaID string, requestedSize int) (string, string, error) {
	filePath, mimeType, err := h.ResolveMediaFile(mediaID)
	if err != nil {
		return "", "", err
	}
	bucket := normalizeThumbBucket(requestedSize)
	if bucket == 0 {
		return filePath, mimeType, nil
	}
	rawBaseMIME, _, _ := strings.Cut(mimeType, ";")
	baseMIME := strings.TrimSpace(rawBaseMIME)
	if _, isImg := imageExtForMIME(strings.ToLower(baseMIME)); !isImg {
		return filePath, mimeType, nil
	}
	if strings.EqualFold(baseMIME, "image/webp") {
		return filePath, mimeType, nil
	}
	thumbDir := h.mediaThumbsDir()
	thumbPath := filepath.Join(thumbDir, fmt.Sprintf("%s_%d.jpg", strings.TrimSpace(mediaID), bucket))
	if st, serr := os.Stat(thumbPath); serr == nil && !st.IsDir() && st.Size() > 0 {
		return thumbPath, "image/jpeg", nil
	}
	data, outMIME, rerr := harness.RenderThumbnailJPEG(filePath, mimeType, bucket)
	if rerr != nil || len(data) == 0 {
		return filePath, mimeType, nil
	}
	if err := os.MkdirAll(thumbDir, 0o755); err == nil {
		if tmp, terr := os.CreateTemp(thumbDir, ".thumb-*"); terr == nil {
			tmpPath := tmp.Name()
			_, werr := tmp.Write(data)
			if cerr := tmp.Close(); werr == nil && cerr == nil {
				if _ = os.Chmod(tmpPath, 0o644); os.Rename(tmpPath, thumbPath) == nil {
					return thumbPath, outMIME, nil
				}
			}
			_ = os.Remove(tmpPath)
		}
	}
	return filePath, mimeType, nil
}
func (h *Hub) removeMediaThumbs(mediaID string) {
	thumbDir := h.mediaThumbsDir()
	for _, bucket := range []int{160, 320, 480, 640} {
		_ = os.Remove(filepath.Join(thumbDir, fmt.Sprintf("%s_%d.jpg", mediaID, bucket)))
	}
}
