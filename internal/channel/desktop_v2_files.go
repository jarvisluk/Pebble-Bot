package channel

import (
	"bot-hub/internal/desktop"
	"bot-hub/internal/protocol"
	"errors"
	"fmt"
	"io"
	"mime"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"
)

const v2MaxFileTransferBytes int64 = 100 << 20 // 100 MiB

type v2TransferFileInfo struct {
	Name    string `json:"name"`
	Size    int64  `json:"size"`
	ModTime string `json:"modTime"`
}

func (s *HTTPServer) desktopTransferDir() (string, error) {
	if hooks := s.v2LocalHooks; hooks != nil && strings.TrimSpace(hooks.transferDir) != "" {
		return filepath.Clean(hooks.transferDir), nil
	}
	home, err := os.UserHomeDir()
	if err != nil || strings.TrimSpace(home) == "" {
		return "", errors.New("unable to resolve home directory")
	}
	return filepath.Join(home, "Desktop", "Pebble Transfers"), nil
}

func sanitizeDesktopTransferFilename(raw string) (string, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return "", errors.New("filename is required")
	}
	if strings.ContainsRune(trimmed, 0) {
		return "", errors.New("invalid filename")
	}
	if strings.ContainsAny(trimmed, "/\\") {
		return "", errors.New("filename must not contain path separators")
	}
	base := filepath.Base(trimmed)
	if base == "" || base == "." || base == ".." || base != trimmed {
		return "", errors.New("invalid filename")
	}
	return base, nil
}

func uniqueTransferDestPath(dir, filename string) (string, string, error) {
	ext := filepath.Ext(filename)
	stem := strings.TrimSuffix(filename, ext)
	if stem == "" {
		stem = filename
		ext = ""
	}
	for i := 0; i < 10000; i++ {
		candidate := filename
		if i > 0 {
			candidate = fmt.Sprintf("%s (%d)%s", stem, i, ext)
		}
		full := filepath.Join(dir, candidate)
		_, err := os.Lstat(full)
		if errors.Is(err, os.ErrNotExist) {
			return candidate, full, nil
		}
		if err != nil {
			return "", "", err
		}
	}
	return "", "", errors.New("too many colliding transfer filenames")
}

func resolveSafeTransferFile(baseDir, name string) (string, os.FileInfo, error) {
	safeName, err := sanitizeDesktopTransferFilename(name)
	if err != nil {
		return "", nil, err
	}
	resolvedBase, err := filepath.EvalSymlinks(baseDir)
	if err != nil {
		return "", nil, err
	}
	candidate := filepath.Join(resolvedBase, safeName)
	lfi, err := os.Lstat(candidate)
	if err != nil {
		return "", nil, err
	}
	if lfi.Mode()&os.ModeSymlink != 0 || lfi.IsDir() || !lfi.Mode().IsRegular() {
		return "", nil, errors.New("requested path is not a regular file")
	}
	resolvedTarget, err := filepath.EvalSymlinks(candidate)
	if err != nil {
		return "", nil, err
	}
	prefix := resolvedBase + string(filepath.Separator)
	if !strings.HasPrefix(resolvedTarget, prefix) {
		return "", nil, errors.New("path traversal blocked")
	}
	return resolvedTarget, lfi, nil
}

func (s *HTTPServer) proxyPeerDesktopV2FileRequest(w http.ResponseWriter, r *http.Request, spec desktop.TargetSpec, endpointPath string, timeout time.Duration, includeBody bool) {
	peer, ok := s.findPeerHost(spec.HostID)
	if !ok {
		writeJSON(w, http.StatusBadGateway, map[string]any{"error": fmt.Sprintf("peer host %q not configured", spec.HostID), "code": ErrCodeTargetOffline})
		return
	}
	cli, base, tok, cleanup, err := s.dialPeerHTTP(r.Context(), peer, timeout)
	if err != nil {
		writeJSON(w, http.StatusBadGateway, map[string]any{"error": err.Error(), "code": ErrCodeTargetOffline})
		return
	}
	defer cleanup()

	q := url.Values{}
	if spec.VirtualSlot != "" {
		q.Set("slot", spec.VirtualSlot)
	}
	if name := r.URL.Query().Get("name"); name != "" {
		q.Set("name", name)
	}
	upstreamURL := base + endpointPath
	if encoded := q.Encode(); encoded != "" {
		upstreamURL += "?" + encoded
	}

	var body io.Reader
	if includeBody {
		r.Body = http.MaxBytesReader(w, r.Body, v2MaxFileTransferBytes+1<<20)
		body = r.Body
	}
	req, err := http.NewRequestWithContext(r.Context(), r.Method, upstreamURL, body)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": "failed to construct peer file request"})
		return
	}
	req.Header.Set(protocol.HeaderProtocol, strconv.Itoa(protocol.CurrentProtocol))
	if tok != "" {
		req.Header.Set("Authorization", "Bearer "+tok)
	}
	if includeBody {
		if ct := strings.TrimSpace(r.Header.Get("Content-Type")); ct != "" {
			req.Header.Set("Content-Type", ct)
		}
		if fn := r.Header.Get("X-Filename"); fn != "" {
			req.Header.Set("X-Filename", fn)
		}
		if r.ContentLength > 0 {
			req.ContentLength = r.ContentLength
		}
	} else {
		for _, hdr := range []string{"Range", "If-Modified-Since", "If-None-Match"} {
			if val := r.Header.Get(hdr); val != "" {
				req.Header.Set(hdr, val)
			}
		}
	}

	resp, err := cli.Do(req)
	if err != nil {
		var maxErr *http.MaxBytesError
		if errors.As(err, &maxErr) {
			writeJSON(w, http.StatusRequestEntityTooLarge, map[string]any{"error": "file exceeds 100 MiB limit", "code": "file_too_large"})
			return
		}
		writeJSON(w, http.StatusBadGateway, map[string]any{"error": err.Error(), "code": ErrCodeTargetOffline})
		return
	}
	defer resp.Body.Close()

	for _, hdr := range []string{
		"Content-Type",
		"Content-Disposition",
		"Content-Length",
		"Content-Range",
		"Accept-Ranges",
		"Last-Modified",
		"ETag",
		"X-Content-Type-Options",
	} {
		if val := resp.Header.Get(hdr); val != "" {
			w.Header().Set(hdr, val)
		}
	}
	if w.Header().Get("X-Content-Type-Options") == "" {
		w.Header().Set("X-Content-Type-Options", "nosniff")
	}
	w.WriteHeader(resp.StatusCode)
	_, _ = io.Copy(w, resp.Body)
}

func (s *HTTPServer) handleDesktopV2FilesUpload(w http.ResponseWriter, r *http.Request) {
	if !s.enforceClientProtocol(w, r) {
		return
	}
	if !protocol.DesktopV2Enabled() {
		writeV2DisabledResponse(w)
		return
	}
	target := s.resolveDesktopTarget(r, "")
	spec, selfHostID := desktop.ParseTarget(target), s.selfHostID()
	if spec.IsPeerHost(selfHostID) {
		s.proxyPeerDesktopV2FileRequest(w, r, spec, "/api/peer/desktop/v2/files/upload", 10*time.Minute, true)
		return
	}
	if !spec.IsLocalFor(selfHostID) {
		writeJSON(w, http.StatusNotImplemented, map[string]any{"error": "remote file transfer is only supported for local and peer host targets", "code": protocol.ErrCodeCapabilityUnsupported})
		return
	}
	s.serveLocalDesktopV2FilesUpload(w, r, spec.VirtualSlot)
}

func (s *HTTPServer) handlePeerDesktopV2FilesUpload(w http.ResponseWriter, r *http.Request) {
	if !s.enforceClientProtocol(w, r) {
		return
	}
	if !protocol.DesktopV2Enabled() {
		writeV2DisabledResponse(w)
		return
	}
	if !s.peerDesktopControlAllowed() {
		writeJSON(w, http.StatusForbidden, map[string]any{"error": V2ErrorMessage(ErrCodePeerControlDisabled), "code": ErrCodePeerControlDisabled})
		return
	}
	slot := strings.TrimSpace(r.URL.Query().Get("slot"))
	if slot == "" {
		if rawTarget := strings.TrimSpace(r.URL.Query().Get("target")); rawTarget != "" {
			slot = desktop.ParseTarget(rawTarget).VirtualSlot
		}
	}
	s.serveLocalDesktopV2FilesUpload(w, r, slot)
}

func (s *HTTPServer) serveLocalDesktopV2FilesUpload(w http.ResponseWriter, r *http.Request, slot string) {
	eng, err := s.localDeskPool().ForSlot(slot)
	if err == nil && eng != nil && !eng.StreamInputEnabled() {
		writeJSON(w, http.StatusForbidden, map[string]any{"error": V2ErrorMessage(ErrCodeInputDisabled), "code": ErrCodeInputDisabled})
		return
	}
	dir, err := s.desktopTransferDir()
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": err.Error()})
		return
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": "failed to create transfer directory"})
		return
	}

	r.Body = http.MaxBytesReader(w, r.Body, v2MaxFileTransferBytes+1<<20)
	var src io.Reader
	var rawFilename string

	ct := strings.TrimSpace(r.Header.Get("Content-Type"))
	mediaType, _, _ := mime.ParseMediaType(ct)
	if mediaType == "multipart/form-data" {
		mr, merr := r.MultipartReader()
		if merr != nil {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid multipart upload"})
			return
		}
		for {
			part, perr := mr.NextPart()
			if errors.Is(perr, io.EOF) {
				break
			}
			if perr != nil {
				writeJSON(w, http.StatusBadRequest, map[string]any{"error": "failed to read multipart upload"})
				return
			}
			if part.FormName() == "file" {
				rawFilename = part.FileName()
				if rawFilename == "" {
					rawFilename = r.Header.Get("X-Filename")
				}
				src = part
				defer part.Close()
				break
			}
			_ = part.Close()
		}
		if src == nil {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": "missing file field in multipart upload"})
			return
		}
	} else {
		rawFilename = r.Header.Get("X-Filename")
		src = r.Body
	}

	safeName, err := sanitizeDesktopTransferFilename(rawFilename)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error(), "code": "invalid_filename"})
		return
	}

	finalName, destPath, err := uniqueTransferDestPath(dir, safeName)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": err.Error()})
		return
	}

	tmp, err := os.CreateTemp(dir, ".pebble-upload-*")
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": "failed to create temporary upload file"})
		return
	}
	tmpPath := tmp.Name()
	cleanupTmp := true
	defer func() {
		if cleanupTmp {
			_ = os.Remove(tmpPath)
		}
	}()

	written, copyErr := io.Copy(tmp, io.LimitReader(src, v2MaxFileTransferBytes+1))
	closeErr := tmp.Close()
	if copyErr != nil {
		var maxErr *http.MaxBytesError
		if errors.As(copyErr, &maxErr) {
			writeJSON(w, http.StatusRequestEntityTooLarge, map[string]any{"error": "file exceeds 100 MiB limit", "code": "file_too_large"})
			return
		}
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "failed to read upload stream"})
		return
	}
	if written > v2MaxFileTransferBytes {
		writeJSON(w, http.StatusRequestEntityTooLarge, map[string]any{"error": "file exceeds 100 MiB limit", "code": "file_too_large"})
		return
	}
	if closeErr != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": "failed to finalize upload file"})
		return
	}
	if err := os.Rename(tmpPath, destPath); err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": "failed to save uploaded file"})
		return
	}
	cleanupTmp = false
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":   true,
		"name": finalName,
		"path": destPath,
		"size": written,
	})
}

func (s *HTTPServer) handleDesktopV2FilesList(w http.ResponseWriter, r *http.Request) {
	if !s.enforceClientProtocol(w, r) {
		return
	}
	if !protocol.DesktopV2Enabled() {
		writeV2DisabledResponse(w)
		return
	}
	target := s.resolveDesktopTarget(r, "")
	spec, selfHostID := desktop.ParseTarget(target), s.selfHostID()
	if spec.IsPeerHost(selfHostID) {
		s.proxyPeerDesktopV2FileRequest(w, r, spec, "/api/peer/desktop/v2/files/list", 15*time.Second, false)
		return
	}
	if !spec.IsLocalFor(selfHostID) {
		writeJSON(w, http.StatusNotImplemented, map[string]any{"error": "remote file transfer is only supported for local and peer host targets", "code": protocol.ErrCodeCapabilityUnsupported})
		return
	}
	s.serveLocalDesktopV2FilesList(w, r)
}

func (s *HTTPServer) handlePeerDesktopV2FilesList(w http.ResponseWriter, r *http.Request) {
	if !s.enforceClientProtocol(w, r) {
		return
	}
	if !protocol.DesktopV2Enabled() {
		writeV2DisabledResponse(w)
		return
	}
	if !s.peerDesktopViewAllowed() {
		writeJSON(w, http.StatusForbidden, map[string]any{"error": V2ErrorMessage(ErrCodePeerViewDisabled), "code": ErrCodePeerViewDisabled})
		return
	}
	s.serveLocalDesktopV2FilesList(w, r)
}

func (s *HTTPServer) serveLocalDesktopV2FilesList(w http.ResponseWriter, _ *http.Request) {
	dir, err := s.desktopTransferDir()
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": err.Error()})
		return
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			writeJSON(w, http.StatusOK, map[string]any{"ok": true, "dir": dir, "files": []v2TransferFileInfo{}})
			return
		}
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": "failed to read transfer directory"})
		return
	}
	files := make([]v2TransferFileInfo, 0, len(entries))
	for _, ent := range entries {
		name := ent.Name()
		if strings.HasPrefix(name, ".pebble-upload-") {
			continue
		}
		if ent.IsDir() || ent.Type()&os.ModeSymlink != 0 {
			continue
		}
		info, ierr := ent.Info()
		if ierr != nil || !info.Mode().IsRegular() {
			continue
		}
		files = append(files, v2TransferFileInfo{
			Name:    name,
			Size:    info.Size(),
			ModTime: info.ModTime().UTC().Format(time.RFC3339),
		})
	}
	sort.Slice(files, func(i, j int) bool { return files[i].ModTime > files[j].ModTime })
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "dir": dir, "files": files})
}

func (s *HTTPServer) handleDesktopV2FilesDownload(w http.ResponseWriter, r *http.Request) {
	if !s.enforceClientProtocol(w, r) {
		return
	}
	if !protocol.DesktopV2Enabled() {
		writeV2DisabledResponse(w)
		return
	}
	target := s.resolveDesktopTarget(r, "")
	spec, selfHostID := desktop.ParseTarget(target), s.selfHostID()
	if spec.IsPeerHost(selfHostID) {
		s.proxyPeerDesktopV2FileRequest(w, r, spec, "/api/peer/desktop/v2/files/download", 10*time.Minute, false)
		return
	}
	if !spec.IsLocalFor(selfHostID) {
		writeJSON(w, http.StatusNotImplemented, map[string]any{"error": "remote file transfer is only supported for local and peer host targets", "code": protocol.ErrCodeCapabilityUnsupported})
		return
	}
	s.serveLocalDesktopV2FilesDownload(w, r)
}

func (s *HTTPServer) handlePeerDesktopV2FilesDownload(w http.ResponseWriter, r *http.Request) {
	if !s.enforceClientProtocol(w, r) {
		return
	}
	if !protocol.DesktopV2Enabled() {
		writeV2DisabledResponse(w)
		return
	}
	if !s.peerDesktopViewAllowed() {
		writeJSON(w, http.StatusForbidden, map[string]any{"error": V2ErrorMessage(ErrCodePeerViewDisabled), "code": ErrCodePeerViewDisabled})
		return
	}
	s.serveLocalDesktopV2FilesDownload(w, r)
}

func (s *HTTPServer) serveLocalDesktopV2FilesDownload(w http.ResponseWriter, r *http.Request) {
	dir, err := s.desktopTransferDir()
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": err.Error()})
		return
	}
	rawName := r.URL.Query().Get("name")
	resolvedPath, fi, err := resolveSafeTransferFile(dir, rawName)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			writeJSON(w, http.StatusNotFound, map[string]any{"error": "file not found", "code": "file_not_found"})
			return
		}
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error(), "code": "invalid_filename"})
		return
	}
	f, err := os.Open(resolvedPath)
	if err != nil {
		writeJSON(w, http.StatusNotFound, map[string]any{"error": "file not found", "code": "file_not_found"})
		return
	}
	defer f.Close()
	w.Header().Set("Content-Disposition", mime.FormatMediaType("attachment", map[string]string{"filename": filepath.Base(resolvedPath)}))
	w.Header().Set("X-Content-Type-Options", "nosniff")
	http.ServeContent(w, r, filepath.Base(resolvedPath), fi.ModTime(), f)
}
