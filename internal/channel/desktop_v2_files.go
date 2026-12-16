package channel

import (
	"bot-hub/internal/desktop"
	"bot-hub/internal/protocol"
	"errors"
	"fmt"
	"io"
	"mime"
	"net/http"
	"os"
	"path/filepath"
	"sort"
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
	if !spec.IsLocalFor(selfHostID) {
		writeJSON(w, http.StatusNotImplemented, map[string]any{"error": "remote file transfer is only supported for local host targets", "code": protocol.ErrCodeCapabilityUnsupported})
		return
	}
	eng, err := s.localDeskPool().ForSlot(spec.VirtualSlot)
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
	if !spec.IsLocalFor(selfHostID) {
		writeJSON(w, http.StatusNotImplemented, map[string]any{"error": "remote file transfer is only supported for local host targets", "code": protocol.ErrCodeCapabilityUnsupported})
		return
	}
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
	if !spec.IsLocalFor(selfHostID) {
		writeJSON(w, http.StatusNotImplemented, map[string]any{"error": "remote file transfer is only supported for local host targets", "code": protocol.ErrCodeCapabilityUnsupported})
		return
	}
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
