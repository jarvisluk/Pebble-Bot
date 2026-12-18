package channel

import (
	"bot-hub/internal/desktop"
	"bot-hub/internal/protocol"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	desktopv2 "github.com/jarvisluk/pebble-kit/desktop/v2"
)

const v2MaxFileTransferBytes int64 = 100 << 20 // 100 MiB

type v2TransferFileInfo = desktopv2.TransferFileInfo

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

func (s *HTTPServer) localFilesV2Handler(eng *desktop.Engine) (*desktopv2.Handler, error) {
	dir, err := s.desktopTransferDir()
	if err != nil {
		return nil, err
	}
	return desktopv2.NewHandler(desktopv2.Options{
		Engine:               eng,
		TransferDir:          dir,
		MaxFileTransferBytes: v2MaxFileTransferBytes,
	}), nil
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

	if isUpstreamAuthStatus(resp.StatusCode) {
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4<<10))
		writePeerUnauthorizedJSON(w, fmt.Sprintf("peer %q rejected file request (http %d)", spec.HostID, resp.StatusCode))
		return
	}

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
	w.WriteHeader(mapUpstreamStatusForClient(resp.StatusCode))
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
	h, err := s.localFilesV2Handler(eng)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": err.Error()})
		return
	}
	h.ServeFileUpload(w, r)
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

func (s *HTTPServer) serveLocalDesktopV2FilesList(w http.ResponseWriter, r *http.Request) {
	h, err := s.localFilesV2Handler(nil)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": err.Error()})
		return
	}
	h.ServeFileList(w, r)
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
	h, err := s.localFilesV2Handler(nil)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": err.Error()})
		return
	}
	h.ServeFileDownload(w, r)
}
