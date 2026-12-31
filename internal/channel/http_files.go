package channel

import (
	"bot-hub/internal/config"
	"bot-hub/internal/eventlog"
	"bot-hub/internal/hub"
	"bot-hub/internal/state"
	"bot-hub/internal/syncer"
	"bytes"
	"cmp"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"mime"
	"net/http"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/jarvisluk/pebble-kit/mesh"
)

const (
	mediaServeCacheMaxEntries    = 256
	mediaServeCacheMaxTotalBytes = 16 << 20
	mediaServeCacheMaxFileBytes  = 256 << 10
	onDemandMediaMaxBytes        = 50 << 20
	onDemandMediaFetchTimeout    = 8 * time.Second

	wsFileContentCacheMaxEntries    = 128
	wsFileContentCacheMaxTotalBytes = 8 << 20
)

type mediaServeCacheKey struct {
	mediaID   string
	thumbSize int
}

type mediaServeCacheEntry struct {
	filePath  string
	mimeType  string
	mtimeNano int64
	modTime   time.Time
	size      int64
	etag      string
	data      []byte // non-nil only when size <= mediaServeCacheMaxFileBytes
}

type mediaServeCache struct {
	mu         sync.RWMutex
	entries    map[mediaServeCacheKey]mediaServeCacheEntry
	totalBytes int64
}

func (c *mediaServeCache) get(key mediaServeCacheKey) (mediaServeCacheEntry, bool) {
	c.mu.RLock()
	e, ok := c.entries[key]
	c.mu.RUnlock()
	return e, ok
}

func (c *mediaServeCache) delete(key mediaServeCacheKey) {
	c.mu.Lock()
	if prev, ok := c.entries[key]; ok {
		c.totalBytes -= int64(len(prev.data))
		delete(c.entries, key)
	}
	c.mu.Unlock()
}

func (c *mediaServeCache) put(key mediaServeCacheKey, entry mediaServeCacheEntry) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.entries == nil {
		c.entries = make(map[mediaServeCacheKey]mediaServeCacheEntry, 16)
	}
	if prev, ok := c.entries[key]; ok {
		c.totalBytes -= int64(len(prev.data))
	}
	dataLen := int64(len(entry.data))
	if len(c.entries) >= mediaServeCacheMaxEntries || c.totalBytes+dataLen > mediaServeCacheMaxTotalBytes {
		clear(c.entries)
		c.totalBytes = 0
	}
	c.entries[key] = entry
	c.totalBytes += dataLen
}

type wsFileContentCacheKey struct {
	botID    string
	relPath  string
	maxBytes int
}

type wsFileContentCacheEntry struct {
	workspaceDir string
	absPath      string
	mtimeNano    int64
	size         int64
	etag         string
	jsonBytes    []byte
}

type wsFileContentCache struct {
	mu         sync.RWMutex
	entries    map[wsFileContentCacheKey]wsFileContentCacheEntry
	totalBytes int64
}

func (c *wsFileContentCache) get(key wsFileContentCacheKey) (wsFileContentCacheEntry, bool) {
	c.mu.RLock()
	e, ok := c.entries[key]
	c.mu.RUnlock()
	return e, ok
}

func (c *wsFileContentCache) delete(key wsFileContentCacheKey) {
	c.mu.Lock()
	if prev, ok := c.entries[key]; ok {
		c.totalBytes -= int64(len(prev.jsonBytes))
		delete(c.entries, key)
	}
	c.mu.Unlock()
}

func (c *wsFileContentCache) put(key wsFileContentCacheKey, entry wsFileContentCacheEntry) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.entries == nil {
		c.entries = make(map[wsFileContentCacheKey]wsFileContentCacheEntry, 16)
	}
	if prev, ok := c.entries[key]; ok {
		c.totalBytes -= int64(len(prev.jsonBytes))
	}
	dataLen := int64(len(entry.jsonBytes))
	if len(c.entries) >= wsFileContentCacheMaxEntries || c.totalBytes+dataLen > wsFileContentCacheMaxTotalBytes {
		clear(c.entries)
		c.totalBytes = 0
	}
	c.entries[key] = entry
	c.totalBytes += dataLen
}

func formatFileETag(size, mtimeNano int64) string {
	var buf [48]byte
	b := buf[:0]
	b = append(b, '"')
	b = strconv.AppendInt(b, size, 16)
	b = append(b, '-')
	b = strconv.AppendInt(b, mtimeNano, 16)
	b = append(b, '"')
	return string(b)
}

func ifNoneMatchMatches(headerVal, etag string) bool {
	if headerVal == "" || etag == "" {
		return false
	}
	if headerVal == etag || headerVal == "*" {
		return true
	}
	for part := range strings.SplitSeq(headerVal, ",") {
		p := strings.TrimSpace(part)
		p = strings.TrimPrefix(p, "W/")
		if p == etag || p == "*" {
			return true
		}
	}
	return false
}

func detectRawWorkspaceMIME(filePath string, head []byte) string {
	ext := strings.ToLower(filepath.Ext(filePath))
	switch ext {
	case ".md", ".markdown", ".mdx":
		return "text/markdown; charset=utf-8"
	case ".svg":
		return "image/svg+xml"
	case ".json":
		return "application/json"
	case ".html", ".htm":
		return "text/html; charset=utf-8"
	case ".css":
		return "text/css; charset=utf-8"
	case ".pdf":
		return "application/pdf"
	case ".xlsx":
		return "application/vnd.openxmlformats-officedocument.spreadsheetml.sheet"
	case ".png":
		return "image/png"
	case ".jpg", ".jpeg":
		return "image/jpeg"
	case ".gif":
		return "image/gif"
	case ".webp":
		return "image/webp"
	case ".bmp":
		return "image/bmp"
	case ".ico":
		return "image/x-icon"
	case ".avif":
		return "image/avif"
	case ".mp3":
		return "audio/mpeg"
	case ".wav":
		return "audio/wav"
	case ".m4a":
		return "audio/mp4"
	case ".ogg":
		return "audio/ogg"
	case ".flac":
		return "audio/flac"
	case ".aac":
		return "audio/aac"
	case ".opus":
		return "audio/opus"
	case ".mp4":
		return "video/mp4"
	case ".webm":
		return "video/webm"
	case ".mov":
		return "video/quicktime"
	case ".m4v":
		return "video/x-m4v"
	case ".ts", ".tsx", ".jsx", ".go", ".py", ".rs", ".swift", ".kt", ".java", ".sh", ".zsh", ".yaml", ".yml", ".toml", ".sql", ".xml", ".txt", ".log", ".csv":
		return "text/plain; charset=utf-8"
	}
	if mt := mime.TypeByExtension(ext); mt != "" {
		return mt
	}
	if len(head) > 0 {
		return http.DetectContentType(head)
	}
	return "application/octet-stream"
}

func (s *HTTPServer) validMediaTicket(mediaID, ticket string) bool {
	if mediaID == "" || ticket == "" || strings.Contains(mediaID, "/") {
		return false
	}
	now := time.Now()
	s.mediaTicketsMu.RLock()
	entry, ok := s.mediaTickets[ticket]
	s.mediaTicketsMu.RUnlock()
	if !ok || now.After(entry.expiresAt) || entry.mediaID != mediaID {
		return false
	}
	return true
}
func (s *HTTPServer) ensureMediaFileOnDemand(ctx context.Context, mediaID string, allowPeerHTTP bool) bool {
	if s == nil || s.hub == nil {
		return false
	}
	id := strings.TrimSpace(mediaID)
	if !state.IsSafeMediaBlobID(id) {
		return false
	}
	mediaDir := strings.TrimSpace(s.hub.MediaDir())
	if mediaDir == "" {
		return false
	}
	if _, _, err := s.hub.ResolveMediaFile(id); err == nil {
		return true
	}
	if ctx == nil {
		ctx = context.Background()
	}
	ok, _, _ := s.mediaEnsureSF.Do(ctx, id, func() (bool, error) {
		if _, _, err := s.hub.ResolveMediaFile(id); err == nil {
			return true, nil
		}
		target := filepath.Join(mediaDir, id)
		fetchCtx, cancel := context.WithTimeout(ctx, onDemandMediaFetchTimeout)
		defer cancel()

		// Step 1: Check local eventlog stream for media:<id> and materialize from local CAS or fetch via MeshSync.
		if evLog := s.hub.EventLog(); evLog != nil {
			if evs, qerr := evLog.QueryStream(fetchCtx, state.MediaStreamID(id), eventlog.HLC{}, 0); qerr == nil && len(evs) > 0 {
				for i := len(evs) - 1; i >= 0; i-- {
					ev := evs[i]
					if ev.Kind != state.EventKindMediaBlob {
						continue
					}
					ep, derr := eventlog.DecodeEntityPayload(ev.Payload)
					if derr != nil {
						continue
					}
					var rec state.MediaBlobRecord
					if uerr := json.Unmarshal(ep.Data, &rec); uerr != nil {
						continue
					}
					hash, herr := eventlog.ParseBlobHash(rec.BlobHash)
					if herr != nil {
						continue
					}
					rc, _, gerr := evLog.GetBlob(fetchCtx, hash)
					if errors.Is(gerr, eventlog.ErrBlobNotFound) {
						var preferredPeer mesh.PeerID
						if host := strings.TrimSpace(rec.OriginHost); host != "" {
							if pid, resolved := s.hub.ResolveDeviceMeshPeer(host); resolved && !pid.IsZero() {
								preferredPeer = pid
							}
						}
						if ferr := s.fetchBlobFromMeshPeers(fetchCtx, preferredPeer, hash); ferr == nil {
							rc, _, gerr = evLog.GetBlob(fetchCtx, hash)
						}
					}
					if gerr == nil && rc != nil {
						werr := state.WriteMediaBlobAtomic(mediaDir, target, rc)
						_ = rc.Close()
						if werr == nil {
							return true, nil
						}
					}
					break
				}
			}
		}

		// Step 1b: Check local attachment records & synced messages for a content-addressed
		// BlobHash (e.g. deduplicated attachments) and materialize from local CAS or Mesh peers
		// even when the original uploading host is offline.
		if evLog := s.hub.EventLog(); evLog != nil && s.hub.Store() != nil {
			if blobHashHex, originHost := s.hub.Store().FindMediaBlobHash(id); blobHashHex != "" {
				if hash, herr := eventlog.ParseBlobHash(blobHashHex); herr == nil {
					rc, _, gerr := evLog.GetBlob(fetchCtx, hash)
					if errors.Is(gerr, eventlog.ErrBlobNotFound) {
						var preferredPeer mesh.PeerID
						if host := strings.TrimSpace(originHost); host != "" {
							if pid, resolved := s.hub.ResolveDeviceMeshPeer(host); resolved && !pid.IsZero() {
								preferredPeer = pid
							}
						}
						if ferr := s.fetchBlobFromMeshPeers(fetchCtx, preferredPeer, hash); ferr == nil {
							rc, _, gerr = evLog.GetBlob(fetchCtx, hash)
						}
					}
					if gerr == nil && rc != nil {
						werr := state.WriteMediaBlobAtomic(mediaDir, target, rc)
						_ = rc.Close()
						if werr == nil {
							return true, nil
						}
					}
				}
			}
		}

		// Step 2: Peer HTTP fallback (with ?localOnly=1 to prevent proxy loops) when
		// the message arrived ahead of eventlog media.blob reconciliation.
		if !allowPeerHTTP {
			return false, nil
		}
		for _, peer := range s.configuredPeerHosts() {
			if fetchCtx.Err() != nil {
				break
			}
			cli, base, tok, cleanup, derr := s.dialPeerHTTP(fetchCtx, peer, onDemandMediaFetchTimeout)
			if derr != nil {
				continue
			}
			reqURL := strings.TrimRight(base, "/") + "/api/media/" + url.PathEscape(id) + "?localOnly=1"
			req, rerr := http.NewRequestWithContext(fetchCtx, http.MethodGet, reqURL, nil)
			if rerr != nil {
				cleanup()
				continue
			}
			if tok != "" {
				req.Header.Set("Authorization", "Bearer "+tok)
			}
			resp, serr := cli.Do(req)
			if serr != nil {
				cleanup()
				continue
			}
			if resp.StatusCode == http.StatusOK {
				limited := io.LimitReader(resp.Body, onDemandMediaMaxBytes+1)
				data, readErr := io.ReadAll(limited)
				_ = resp.Body.Close()
				cleanup()
				if readErr == nil && len(data) > 0 && int64(len(data)) <= onDemandMediaMaxBytes {
					if werr := state.WriteMediaBlobAtomic(mediaDir, target, bytes.NewReader(data)); werr == nil {
						return true, nil
					}
				}
				continue
			}
			_ = resp.Body.Close()
			cleanup()
		}
		return false, nil
	})
	return ok
}
func (s *HTTPServer) handleMediaTicket(w http.ResponseWriter, r *http.Request) {
	mediaID := r.PathValue("id")
	if _, _, err := s.hub.ResolveMediaFile(mediaID); err != nil {
		if errors.Is(err, os.ErrNotExist) && s.ensureMediaFileOnDemand(r.Context(), mediaID, true) {
			_, _, err = s.hub.ResolveMediaFile(mediaID)
		}
		if err != nil {
			status := http.StatusNotFound
			zzSet(strings.Contains(err.Error(), "invalid"), &status, http.StatusBadRequest)
			writeJSON(w, status, map[string]any{"error": err.Error()})
			return
		}
	}
	rb := make([]byte, 16)
	if _, err := rand.Read(rb); err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": "failed to issue ticket"})
		return
	}
	ticket, now := hex.EncodeToString(rb), time.Now()
	s.mediaTicketsMu.Lock()
	if s.mediaTickets == nil {
		s.mediaTickets = make(map[string]mediaTicket)
	}
	for k, v := range s.mediaTickets {
		if now.After(v.expiresAt) {
			delete(s.mediaTickets, k)
		}
	}
	s.mediaTickets[ticket] = mediaTicket{mediaID: mediaID, expiresAt: now.Add(60 * time.Second)}
	s.mediaTicketsMu.Unlock()
	writeJSON(w, http.StatusOK, map[string]any{"ticket": ticket, "expiresIn": 60})
}
func isSafeInlineImageMIME(mimeType string) bool {
	head, _, _ := strings.Cut(mimeType, ";")
	base := strings.ToLower(strings.TrimSpace(head))
	switch base {
	case "image/png", "image/jpeg", "image/gif", "image/webp", "image/bmp", "image/x-icon", "image/avif":
		return true
	default:
		return false
	}
}
func isSafeInlinePreviewMIME(mimeType string) bool {
	if isSafeInlineImageMIME(mimeType) {
		return true
	}
	head, _, _ := strings.Cut(mimeType, ";")
	base := strings.ToLower(strings.TrimSpace(head))
	return base == "application/pdf" || strings.HasPrefix(base, "audio/") || strings.HasPrefix(base, "video/")
}
func sanitizeASCIIName(name string) string {
	var b strings.Builder
	for _, r := range name {
		if r >= 0x20 && r <= 0x7e && r != '"' && r != '\\' && r != ';' {
			b.WriteRune(r)
		} else if r > 0x7e {
			b.WriteByte('_')
		}
	}
	out := strings.TrimSpace(b.String())
	return cmp.Or(out, "download")
}
func (s *HTTPServer) handleMedia(w http.ResponseWriter, r *http.Request) {
	mediaID := r.PathValue("id")
	rawQ := r.URL.RawQuery
	download := queryParamFast(rawQ, "download") == "1"
	thumbSize := 0
	isThumb := false
	if rawThumb := strings.TrimSpace(queryParamFast(rawQ, "thumb")); rawThumb != "" && !download {
		if n, perr := strconv.Atoi(rawThumb); perr == nil && n > 0 {
			thumbSize = n
			isThumb = true
		}
	}

	cacheKey := mediaServeCacheKey{mediaID: mediaID, thumbSize: thumbSize}
	var entry mediaServeCacheEntry
	cacheHit := false
	if cached, ok := s.mediaServeCache.get(cacheKey); ok {
		if info, serr := os.Stat(cached.filePath); serr == nil && !info.IsDir() && info.ModTime().UnixNano() == cached.mtimeNano && info.Size() == cached.size {
			entry = cached
			cacheHit = true
		} else {
			s.mediaServeCache.delete(cacheKey)
		}
	}

	if !cacheHit {
		var filePath, mimeType string
		var err error
		if isThumb {
			filePath, mimeType, err = s.hub.ResolveMediaThumbnail(mediaID, thumbSize)
		} else {
			filePath, mimeType, err = s.hub.ResolveMediaFile(mediaID)
		}
		if errors.Is(err, os.ErrNotExist) && s.ensureMediaFileOnDemand(r.Context(), mediaID, queryParamFast(rawQ, "localOnly") != "1") {
			if isThumb {
				filePath, mimeType, err = s.hub.ResolveMediaThumbnail(mediaID, thumbSize)
			} else {
				filePath, mimeType, err = s.hub.ResolveMediaFile(mediaID)
			}
		}
		if err != nil {
			status := http.StatusNotFound
			zzSet(strings.Contains(err.Error(), "invalid"), &status, http.StatusBadRequest)
			writeJSON(w, status, map[string]any{"error": err.Error()})
			return
		}
		entry = mediaServeCacheEntry{filePath: filePath, mimeType: mimeType}
		if info, serr := os.Stat(filePath); serr == nil && !info.IsDir() {
			entry.mtimeNano = info.ModTime().UnixNano()
			entry.modTime = info.ModTime()
			entry.size = info.Size()
			entry.etag = formatFileETag(entry.size, entry.mtimeNano)
			if entry.size <= mediaServeCacheMaxFileBytes {
				if data, rerr := os.ReadFile(filePath); rerr == nil && int64(len(data)) == entry.size {
					entry.data = data
				}
			}
			s.mediaServeCache.put(cacheKey, entry)
		}
	}

	w.Header().Set("Content-Type", entry.mimeType)
	if isThumb {
		w.Header().Set("Cache-Control", "private, max-age=604800")
	} else {
		w.Header().Set("Cache-Control", "private, max-age=86400")
	}
	w.Header().Set("X-Content-Type-Options", "nosniff")
	if entry.etag != "" {
		w.Header().Set("ETag", entry.etag)
	}
	dlName := mediaID
	if download || !isSafeInlineImageMIME(entry.mimeType) {
		if qName := strings.TrimSpace(queryParamFast(rawQ, "name")); qName != "" {
			dlName = path.Base(qName)
		}
		asciiName := sanitizeASCIIName(dlName)
		w.Header().Set("Content-Disposition", fmt.Sprintf(`attachment; filename="%s"; filename*=UTF-8''%s`, asciiName, url.PathEscape(dlName)))
		w.Header().Set("Content-Security-Policy", "sandbox")
	}
	if entry.etag != "" && ifNoneMatchMatches(r.Header.Get("If-None-Match"), entry.etag) {
		w.WriteHeader(http.StatusNotModified)
		return
	}
	if entry.data != nil {
		http.ServeContent(w, r, dlName, entry.modTime, bytes.NewReader(entry.data))
		return
	}
	http.ServeFile(w, r, entry.filePath)
}
func (s *HTTPServer) validWorkspaceFileRawRequest(r *http.Request) bool {
	if r.Method != http.MethodGet {
		return false
	}
	const prefix = "/api/bots/"
	const suffix = "/files/raw"
	if !strings.HasPrefix(r.URL.Path, prefix) || !strings.HasSuffix(r.URL.Path, suffix) {
		return false
	}
	botID := strings.TrimSuffix(strings.TrimPrefix(r.URL.Path, prefix), suffix)
	if botID == "" || strings.Contains(botID, "/") {
		return false
	}
	rawQ := r.URL.RawQuery
	ticket, relPath := queryParamFast(rawQ, "ticket"), queryParamFast(rawQ, "path")
	if ticket == "" || relPath == "" {
		return false
	}
	now := time.Now()
	s.fileTicketsMu.RLock()
	entry, ok := s.fileTickets[ticket]
	s.fileTicketsMu.RUnlock()
	if !ok || now.After(entry.expiresAt) {
		return false
	}
	return entry.botID == botID && entry.relPath == relPath
}
func writeWorkspaceFileErr(w http.ResponseWriter, err error) {
	status := http.StatusInternalServerError
	switch {
	case errors.Is(err, hub.ErrBotNotFound), errors.Is(err, hub.ErrWorkspaceNotFound):
		status = http.StatusNotFound
	case errors.Is(err, hub.ErrWorkspacePathBlocked):
		status = http.StatusForbidden
	case errors.Is(err, hub.ErrWorkspaceIsDir), errors.Is(err, hub.ErrInvalidStageKind):
		status = http.StatusBadRequest
	}
	writeJSON(w, status, map[string]any{"error": err.Error()})
}
func (s *HTTPServer) handleBotFilesList(w http.ResponseWriter, r *http.Request) {
	botID := r.PathValue("id")
	if p := authPrincipalFromRequest(r); p.Kind == principalScoped && s.hub.IsPrivateFor(botID, p.BotID) {
		writeJSON(w, http.StatusForbidden, map[string]any{"error": "bot workspace files are private"})
		return
	}
	rawQ := r.URL.RawQuery
	rawShowHidden := queryParamFast(rawQ, "showHidden")
	relPath, showHidden := queryParamFast(rawQ, "path"), rawShowHidden == "1" || strings.EqualFold(rawShowHidden, "true")
	res, err := s.hub.ListWorkspaceFiles(botID, relPath, showHidden)
	if err != nil {
		writeWorkspaceFileErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, res)
}
func (s *HTTPServer) ensureWorkspaceFileOnDemand(ctx context.Context, botID, relPath string, allowPeerHTTP bool) bool {
	if s == nil || s.hub == nil {
		return false
	}
	absPath, cleanRel, _, err := s.hub.ResolveWorkspaceTargetPath(botID, relPath)
	if err != nil || cleanRel == "" {
		return false
	}
	if info, serr := os.Stat(absPath); serr == nil && !info.IsDir() {
		return true
	}
	if ctx == nil {
		ctx = context.Background()
	}
	sfKey := strings.TrimSpace(botID) + "\x00" + cleanRel
	ok, _, _ := s.wsFileEnsureSF.Do(ctx, sfKey, func() (bool, error) {
		if info, serr := os.Stat(absPath); serr == nil && !info.IsDir() {
			return true, nil
		}
		fetchCtx, cancel := context.WithTimeout(ctx, onDemandMediaFetchTimeout)
		defer cancel()

		var preferredHost string
		// Step 1: Try EventLog CAS if this workspace file was pinned with a BlobHash.
		if blobHashHex, originHost := s.hub.FindPinnedArtifactBlobHash(fetchCtx, botID, cleanRel); blobHashHex != "" || originHost != "" {
			preferredHost = originHost
			if blobHashHex != "" {
				if evLog := s.hub.EventLog(); evLog != nil {
					if hash, herr := eventlog.ParseBlobHash(blobHashHex); herr == nil {
						rc, _, gerr := evLog.GetBlob(fetchCtx, hash)
						if errors.Is(gerr, eventlog.ErrBlobNotFound) {
							var preferredPeer mesh.PeerID
							if originHost != "" {
								if pid, resolved := s.hub.ResolveDeviceMeshPeer(originHost); resolved && !pid.IsZero() {
									preferredPeer = pid
								}
							}
							if ferr := s.fetchBlobFromMeshPeers(fetchCtx, preferredPeer, hash); ferr == nil {
								rc, _, gerr = evLog.GetBlob(fetchCtx, hash)
							}
						}
						if gerr == nil && rc != nil {
							werr := writeWorkspaceFileAtomic(absPath, rc)
							_ = rc.Close()
							if werr == nil {
								s.syncService().InvalidateManifestCache()
								return true, nil
							}
						}
					}
				}
			}
		}

		if !allowPeerHTTP {
			return false, nil
		}

		peers := s.configuredPeerHosts()
		if len(peers) == 0 {
			return false, nil
		}
		if preferredHost == "" && s.hub.Store() != nil {
			if items, lerr := s.hub.Store().ListPinnedArtifacts(botID); lerr == nil {
				for _, it := range items {
					if it.Path == cleanRel && strings.TrimSpace(it.OriginHost) != "" {
						preferredHost = strings.TrimSpace(it.OriginHost)
						break
					}
				}
			}
		}
		orderedPeers := make([]config.SyncPeerConfig, 0, len(peers))
		if preferredHost != "" {
			for _, p := range peers {
				if strings.EqualFold(strings.TrimSpace(p.ID), preferredHost) {
					orderedPeers = append(orderedPeers, p)
				}
			}
		}
		for _, p := range peers {
			if preferredHost != "" && strings.EqualFold(strings.TrimSpace(p.ID), preferredHost) {
				continue
			}
			orderedPeers = append(orderedPeers, p)
		}

		for _, peer := range orderedPeers {
			if fetchCtx.Err() != nil {
				break
			}
			cli, base, tok, cleanup, derr := s.dialPeerHTTP(fetchCtx, peer, onDemandMediaFetchTimeout)
			if derr != nil {
				continue
			}
			reqURL := strings.TrimRight(base, "/") + "/api/bots/" + url.PathEscape(botID) + "/files/raw?path=" + url.QueryEscape(cleanRel) + "&localOnly=1"
			req, rerr := http.NewRequestWithContext(fetchCtx, http.MethodGet, reqURL, nil)
			if rerr != nil {
				cleanup()
				continue
			}
			if tok != "" {
				req.Header.Set("Authorization", "Bearer "+tok)
			}
			resp, serr := cli.Do(req)
			if serr != nil {
				cleanup()
				continue
			}
			if resp.StatusCode == http.StatusOK {
				limited := io.LimitReader(resp.Body, syncer.MaxSyncFileSize+1)
				data, readErr := io.ReadAll(limited)
				_ = resp.Body.Close()
				cleanup()
				if readErr == nil && int64(len(data)) <= syncer.MaxSyncFileSize {
					if werr := writeWorkspaceFileAtomic(absPath, bytes.NewReader(data)); werr == nil {
						s.syncService().InvalidateManifestCache()
						return true, nil
					}
				}
				continue
			}
			_ = resp.Body.Close()
			cleanup()
		}
		return false, nil
	})
	return ok
}

func writeWorkspaceFileAtomic(absPath string, src io.Reader) error {
	dir := filepath.Dir(absPath)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, ".ws-fetch-*")
	if err != nil {
		return err
	}
	tmpPath := tmp.Name()
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.Remove(tmpPath)
		}
	}()
	if _, err := io.Copy(tmp, src); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Chmod(0o644); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Rename(tmpPath, absPath); err != nil {
		return err
	}
	cleanup = false
	return nil
}

func (s *HTTPServer) handleBotFileContent(w http.ResponseWriter, r *http.Request) {
	botID := r.PathValue("id")
	if p := authPrincipalFromRequest(r); p.Kind == principalScoped && s.hub.IsPrivateFor(botID, p.BotID) {
		writeJSON(w, http.StatusForbidden, map[string]any{"error": "bot workspace files are private"})
		return
	}
	rawQ := r.URL.RawQuery
	relPath, maxBytes := queryParamFast(rawQ, "path"), 0
	if rawMax := queryParamFast(rawQ, "maxBytes"); rawMax != "" {
		if n, err := strconv.Atoi(rawMax); err == nil && n > 0 {
			maxBytes = n
		}
	}

	cacheKey := wsFileContentCacheKey{botID: botID, relPath: relPath, maxBytes: maxBytes}
	var currentWS string
	botExists := false
	if bot, ok := s.hub.GetBot(botID); ok {
		currentWS = bot.Workspace
		botExists = true
	}
	if botExists {
		if cached, ok := s.wsFileContentCache.get(cacheKey); ok {
			if cached.workspaceDir == currentWS {
				if info, serr := os.Lstat(cached.absPath); serr == nil && info.Mode().IsRegular() && info.ModTime().UnixNano() == cached.mtimeNano && info.Size() == cached.size {
					w.Header().Set("ETag", cached.etag)
					if ifNoneMatchMatches(r.Header.Get("If-None-Match"), cached.etag) {
						w.WriteHeader(http.StatusNotModified)
						return
					}
					w.Header().Set("Content-Type", "application/json; charset=utf-8")
					w.WriteHeader(http.StatusOK)
					_, _ = w.Write(cached.jsonBytes)
					return
				}
			}
			s.wsFileContentCache.delete(cacheKey)
		}
	}

	res, err := s.hub.ReadWorkspaceFile(botID, relPath, maxBytes)
	if errors.Is(err, hub.ErrWorkspaceNotFound) && queryParamFast(rawQ, "localOnly") != "1" {
		if s.ensureWorkspaceFileOnDemand(r.Context(), botID, relPath, true) {
			res, err = s.hub.ReadWorkspaceFile(botID, relPath, maxBytes)
		}
	}
	if err != nil {
		writeWorkspaceFileErr(w, err)
		return
	}
	jsonBytes, merr := json.Marshal(res)
	if merr != nil {
		writeJSON(w, http.StatusOK, res)
		return
	}
	jsonBytes = append(jsonBytes, '\n')

	if botExists {
		if absPath, _, _, rerr := s.hub.ResolveWorkspacePath(botID, relPath); rerr == nil {
			if info, serr := os.Lstat(absPath); serr == nil && info.Mode().IsRegular() {
				etag := formatFileETag(info.Size(), info.ModTime().UnixNano())
				s.wsFileContentCache.put(cacheKey, wsFileContentCacheEntry{
					workspaceDir: currentWS,
					absPath:      absPath,
					mtimeNano:    info.ModTime().UnixNano(),
					size:         info.Size(),
					etag:         etag,
					jsonBytes:    jsonBytes,
				})
				w.Header().Set("ETag", etag)
				if ifNoneMatchMatches(r.Header.Get("If-None-Match"), etag) {
					w.WriteHeader(http.StatusNotModified)
					return
				}
			}
		}
	}
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(jsonBytes)
}
func (s *HTTPServer) handleBotFileTicket(w http.ResponseWriter, r *http.Request) {
	botID := r.PathValue("id")
	if p := authPrincipalFromRequest(r); p.Kind == principalScoped && s.hub.IsPrivateFor(botID, p.BotID) {
		writeJSON(w, http.StatusForbidden, map[string]any{"error": "bot workspace files are private"})
		return
	}
	var req struct {
		Path string `json:"path"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096)).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid json body"})
		return
	}
	absPath, cleanRel, _, err := s.hub.ResolveWorkspacePath(botID, req.Path)
	if errors.Is(err, hub.ErrWorkspaceNotFound) && queryParamFast(r.URL.RawQuery, "localOnly") != "1" {
		if s.ensureWorkspaceFileOnDemand(r.Context(), botID, req.Path, true) {
			absPath, cleanRel, _, err = s.hub.ResolveWorkspacePath(botID, req.Path)
		}
	}
	if err != nil {
		writeWorkspaceFileErr(w, err)
		return
	}
	if cleanRel == "" {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "path is a directory"})
		return
	}
	info, err := os.Stat(absPath)
	if errors.Is(err, os.ErrNotExist) && queryParamFast(r.URL.RawQuery, "localOnly") != "1" {
		if s.ensureWorkspaceFileOnDemand(r.Context(), botID, cleanRel, true) {
			info, err = os.Stat(absPath)
		}
	}
	if err != nil {
		writeWorkspaceFileErr(w, hub.ErrWorkspaceNotFound)
		return
	}
	if info.IsDir() {
		writeWorkspaceFileErr(w, hub.ErrWorkspaceIsDir)
		return
	}
	rb := make([]byte, 16)
	if _, err := rand.Read(rb); err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": "failed to issue ticket"})
		return
	}
	ticket, now := hex.EncodeToString(rb), time.Now()
	s.fileTicketsMu.Lock()
	if s.fileTickets == nil {
		s.fileTickets = make(map[string]fileTicket)
	}
	for k, v := range s.fileTickets {
		if now.After(v.expiresAt) {
			delete(s.fileTickets, k)
		}
	}
	s.fileTickets[ticket] = fileTicket{botID: botID, relPath: cleanRel, expiresAt: now.Add(60 * time.Second)}
	s.fileTicketsMu.Unlock()
	writeJSON(w, http.StatusOK, map[string]any{"ticket": ticket, "path": cleanRel, "expiresIn": 60})
}
func (s *HTTPServer) handleBotFileRaw(w http.ResponseWriter, r *http.Request) {
	botID := r.PathValue("id")
	if p := authPrincipalFromRequest(r); p.Kind == principalScoped && s.hub.IsPrivateFor(botID, p.BotID) {
		writeJSON(w, http.StatusForbidden, map[string]any{"error": "bot workspace files are private"})
		return
	}
	rawQ := r.URL.RawQuery
	relPath := queryParamFast(rawQ, "path")
	absPath, cleanRel, _, err := s.hub.ResolveWorkspacePath(botID, relPath)
	if errors.Is(err, hub.ErrWorkspaceNotFound) && queryParamFast(rawQ, "localOnly") != "1" {
		if s.ensureWorkspaceFileOnDemand(r.Context(), botID, relPath, true) {
			absPath, cleanRel, _, err = s.hub.ResolveWorkspacePath(botID, relPath)
		}
	}
	if err != nil {
		writeWorkspaceFileErr(w, err)
		return
	}
	if cleanRel == "" {
		writeWorkspaceFileErr(w, hub.ErrWorkspaceIsDir)
		return
	}
	f, err := os.Open(absPath)
	if errors.Is(err, os.ErrNotExist) && queryParamFast(rawQ, "localOnly") != "1" {
		if s.ensureWorkspaceFileOnDemand(r.Context(), botID, cleanRel, true) {
			f, err = os.Open(absPath)
		}
	}
	if err != nil {
		writeWorkspaceFileErr(w, hub.ErrWorkspaceNotFound)
		return
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		writeWorkspaceFileErr(w, hub.ErrWorkspaceNotFound)
		return
	}
	if info.IsDir() {
		writeWorkspaceFileErr(w, hub.ErrWorkspaceIsDir)
		return
	}
	mimeType := detectRawWorkspaceMIME(absPath, nil)
	if mimeType == "application/octet-stream" && info.Size() > 0 {
		var head [512]byte
		if n, _ := f.Read(head[:]); n > 0 {
			mimeType = detectRawWorkspaceMIME(absPath, head[:n])
			_, _ = f.Seek(0, io.SeekStart)
		}
	}
	etag := formatFileETag(info.Size(), info.ModTime().UnixNano())
	w.Header().Set("Content-Type", mimeType)
	w.Header().Set("Cache-Control", "private, no-cache")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("ETag", etag)
	dlName := path.Base(cleanRel)
	asciiName := sanitizeASCIIName(dlName)
	download := queryParamFast(rawQ, "download") == "1"
	if !download && isSafeInlinePreviewMIME(mimeType) {
		w.Header().Set("Content-Disposition", fmt.Sprintf(`inline; filename="%s"; filename*=UTF-8''%s`, asciiName, url.PathEscape(dlName)))
		if !isSafeInlineImageMIME(mimeType) {
			w.Header().Set("Content-Security-Policy", "sandbox")
		}
	} else {
		w.Header().Set("Content-Disposition", fmt.Sprintf(`attachment; filename="%s"; filename*=UTF-8''%s`, asciiName, url.PathEscape(dlName)))
		w.Header().Set("Content-Security-Policy", "sandbox")
	}
	if ifNoneMatchMatches(r.Header.Get("If-None-Match"), etag) {
		w.WriteHeader(http.StatusNotModified)
		return
	}
	http.ServeContent(w, r, dlName, info.ModTime(), f)
}
func (s *HTTPServer) handleMediaPreview(w http.ResponseWriter, r *http.Request) {
	mediaID := r.PathValue("id")
	rawQ := r.URL.RawQuery
	displayName := strings.TrimSpace(queryParamFast(rawQ, "name"))
	full := queryParamFast(rawQ, "full") == "1" || strings.EqualFold(queryParamFast(rawQ, "full"), "true")
	if _, _, err := s.hub.ResolveMediaFile(mediaID); err != nil {
		if errors.Is(err, os.ErrNotExist) && s.ensureMediaFileOnDemand(r.Context(), mediaID, queryParamFast(rawQ, "localOnly") != "1") {
			_, _, err = s.hub.ResolveMediaFile(mediaID)
		}
		if err != nil {
			status := http.StatusNotFound
			zzSet(strings.Contains(err.Error(), "invalid"), &status, http.StatusBadRequest)
			writeJSON(w, status, map[string]any{"error": err.Error()})
			return
		}
	}
	res, err := s.hub.ReadMediaPreview(mediaID, displayName, full)
	if err != nil {
		status := http.StatusBadRequest
		if errors.Is(err, os.ErrNotExist) {
			status = http.StatusNotFound
		}
		writeJSON(w, status, map[string]any{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, res)
}
func (s *HTTPServer) handleListPinnedArtifacts(w http.ResponseWriter, r *http.Request) {
	botID := r.PathValue("id")
	if p := authPrincipalFromRequest(r); p.Kind == principalScoped && p.BotID != "" && p.BotID != botID {
		writeJSON(w, http.StatusForbidden, map[string]any{"error": "scoped bot token cannot list pinned artifacts for another bot"})
		return
	}
	items, err := s.hub.ListPinnedArtifacts(botID)
	if err != nil {
		writeWorkspaceFileErr(w, err)
		return
	}
	if queryParamFast(r.URL.RawQuery, "localOnly") != "1" {
		fetchedAny := false
		fetchedCount := 0
		for _, it := range items {
			if !it.Missing || fetchedCount >= 5 {
				continue
			}
			fetchedCount++
			if s.ensureWorkspaceFileOnDemand(r.Context(), botID, it.Path, true) {
				fetchedAny = true
			}
		}
		if fetchedAny {
			if refreshed, rerr := s.hub.ListPinnedArtifacts(botID); rerr == nil {
				items = refreshed
			}
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{"botId": botID, "artifacts": items})
}
func (s *HTTPServer) handlePinArtifact(w http.ResponseWriter, r *http.Request) {
	botID := r.PathValue("id")
	if p := authPrincipalFromRequest(r); p.Kind == principalScoped && p.BotID != "" && p.BotID != botID {
		writeJSON(w, http.StatusForbidden, map[string]any{"error": "scoped bot token cannot pin artifacts for another bot"})
		return
	}
	var req struct {
		Path     string `json:"path"`
		MediaID  string `json:"mediaId"`
		Filename string `json:"filename"`
		Title    string `json:"title"`
		PinnedBy string `json:"pinnedBy"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 16*1024)).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid json body"})
		return
	}
	pinnedBy := strings.TrimSpace(req.PinnedBy)
	if pinnedBy == "" {
		if p := authPrincipalFromRequest(r); p.Kind == principalScoped {
			pinnedBy = "bot"
		} else {
			pinnedBy = "user"
		}
	}
	if strings.TrimSpace(req.Path) != "" {
		art, err := s.hub.PinArtifact(botID, req.Path, req.Title, pinnedBy)
		if err != nil {
			writeWorkspaceFileErr(w, err)
			return
		}
		writeJSON(w, http.StatusOK, art)
		return
	}
	if mid := strings.TrimSpace(req.MediaID); mid != "" {
		if _, _, err := s.hub.ResolveMediaFile(mid); errors.Is(err, os.ErrNotExist) {
			s.ensureMediaFileOnDemand(r.Context(), mid, true)
		}
		art, err := s.hub.PinMediaArtifact(botID, mid, req.Filename, req.Title, pinnedBy)
		if err != nil {
			status := http.StatusInternalServerError
			switch {
			case errors.Is(err, hub.ErrBotNotFound), errors.Is(err, os.ErrNotExist):
				status = http.StatusNotFound
			case errors.Is(err, hub.ErrWorkspacePathBlocked):
				status = http.StatusForbidden
			case strings.Contains(err.Error(), "invalid"):
				status = http.StatusBadRequest
			}
			writeJSON(w, status, map[string]any{"error": err.Error()})
			return
		}
		writeJSON(w, http.StatusOK, art)
		return
	}
	writeJSON(w, http.StatusBadRequest, map[string]any{"error": "path or mediaId is required"})
}
func (s *HTTPServer) handleUnpinArtifact(w http.ResponseWriter, r *http.Request) {
	botID := r.PathValue("id")
	if p := authPrincipalFromRequest(r); p.Kind == principalScoped && p.BotID != "" && p.BotID != botID {
		writeJSON(w, http.StatusForbidden, map[string]any{"error": "scoped bot token cannot unpin artifacts for another bot"})
		return
	}
	relPath := strings.TrimSpace(queryParamFast(r.URL.RawQuery, "path"))
	if relPath == "" && r.Body != nil {
		var req struct {
			Path string `json:"path"`
		}
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 8*1024)).Decode(&req); err == nil {
			relPath = strings.TrimSpace(req.Path)
		}
	}
	if relPath == "" {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "path is required"})
		return
	}
	if err := s.hub.UnpinArtifact(botID, relPath); err != nil {
		writeWorkspaceFileErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "botId": botID, "path": relPath})
}
func (s *HTTPServer) handleBotStageOpen(w http.ResponseWriter, r *http.Request) {
	botID := r.PathValue("id")
	if p := authPrincipalFromRequest(r); p.Kind == principalScoped && p.BotID != "" && p.BotID != botID {
		writeJSON(w, http.StatusForbidden, map[string]any{"error": "scoped bot token cannot open stage for another bot"})
		return
	}
	var req hub.StageOpenPayload
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 32*1024)).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid json body"})
		return
	}
	out, err := s.hub.OpenBotStage(botID, req)
	if errors.Is(err, hub.ErrWorkspaceNotFound) && strings.TrimSpace(req.Path) != "" {
		if s.ensureWorkspaceFileOnDemand(r.Context(), botID, req.Path, true) {
			out, err = s.hub.OpenBotStage(botID, req)
		}
	}
	if err != nil {
		writeWorkspaceFileErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, out)
}
func (s *HTTPServer) handleUploadAttachment(w http.ResponseWriter, r *http.Request) {
	botID := r.PathValue("id")
	r.Body = http.MaxBytesReader(w, r.Body, 52<<20)
	mr, err := r.MultipartReader()
	if err != nil {
		status, code, msg := classifyAttachmentHTTPStatus(err)
		if status == http.StatusBadRequest {
			code, msg = "upload_invalid_multipart", "invalid multipart upload"
		}
		log.Printf("[attach-upload] multipart init failed bot=%s contentLen=%d transport=%s status=%d code=%s err=%v", botID, r.ContentLength, requestTransportLabel(r), status, code, err)
		writeJSON(w, status, map[string]any{"error": msg, "code": code})
		return
	}
	for {
		part, perr := mr.NextPart()
		if errors.Is(perr, io.EOF) {
			break
		}
		if perr != nil {
			status, code, msg := classifyAttachmentHTTPStatus(perr)
			if status == http.StatusBadRequest {
				code, msg = "upload_invalid_multipart", "invalid multipart upload"
			}
			log.Printf("[attach-upload] multipart next-part failed bot=%s contentLen=%d transport=%s status=%d code=%s err=%v", botID, r.ContentLength, requestTransportLabel(r), status, code, perr)
			writeJSON(w, status, map[string]any{"error": msg, "code": code})
			return
		}
		if part.FormName() != "file" {
			_ = part.Close()
			continue
		}
		filename := part.FileName()
		att, serr := s.hub.SaveInboundAttachmentStream(r.Context(), botID, filename, part)
		if _ = part.Close(); serr != nil {
			status, code, _ := classifyAttachmentHTTPStatus(serr)
			log.Printf("[attach-upload] save stream failed bot=%s filename=%q contentLen=%d transport=%s status=%d code=%s err=%v", botID, filename, r.ContentLength, requestTransportLabel(r), status, code, serr)
			writeAttachmentErr(w, serr)
			return
		}
		writeJSON(w, http.StatusOK, att)
		return
	}
	writeJSON(w, http.StatusBadRequest, map[string]any{"error": "file field is required", "code": "upload_missing_file"})
}
