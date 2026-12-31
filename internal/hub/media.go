package hub

import (
	"bot-hub/internal/harness"
	"bot-hub/internal/state"
	"cmp"
	"crypto/rand"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"mime"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"
)

type InboundAttachment struct {
	Media         state.MessageMedia        `json:"media"`
	WorkspacePath string                    `json:"workspacePath,omitempty"`
	Meta          *state.AttachmentMetadata `json:"meta,omitempty"`
	Deduplicated  bool                      `json:"deduplicated,omitempty"`
}
type inboundAttEntry struct {
	media state.MessageMedia
	att   harness.Attachment
}
type OutboundImage struct {
	Path       string `json:"path,omitempty"`
	Alt        string `json:"alt,omitempty"`
	DataBase64 string `json:"dataBase64,omitempty"`
	Filename   string `json:"filename,omitempty"`
}
type OutboundFile struct {
	Path       string `json:"path,omitempty"`
	Name       string `json:"name,omitempty"`
	DataBase64 string `json:"dataBase64,omitempty"`
	Filename   string `json:"filename,omitempty"`
}
type OutboundAttachment struct {
	Path       string `json:"path,omitempty"`
	Name       string `json:"name,omitempty"`
	Alt        string `json:"alt,omitempty"`
	DataBase64 string `json:"dataBase64,omitempty"`
	Filename   string `json:"filename,omitempty"`
}

const maxOutboundImageBytes, maxOutboundFileBytes = 20 << 20, 50 << 20

// isSafeFileExt matches `^\.[a-z0-9]{1,12}$`.
func isSafeFileExt(ext string) bool {
	if len(ext) < 2 || len(ext) > 13 || ext[0] != '.' {
		return false
	}
	for i := 1; i < len(ext); i++ {
		c := ext[i]
		if !((c >= 'a' && c <= 'z') || (c >= '0' && c <= '9')) {
			return false
		}
	}
	return true
}

// isValidMediaID matches `^med_[0-9]+_[a-f0-9]+(\.[a-z0-9]{1,12})?$`.
func isValidMediaID(id string) bool {
	if len(id) < 7 || !strings.HasPrefix(id, "med_") {
		return false
	}
	i := 4
	dStart := i
	for i < len(id) && id[i] >= '0' && id[i] <= '9' {
		i++
	}
	if i == dStart || i >= len(id) || id[i] != '_' {
		return false
	}
	i++
	hStart := i
	for i < len(id) {
		c := id[i]
		if (c >= '0' && c <= '9') || (c >= 'a' && c <= 'f') {
			i++
			continue
		}
		break
	}
	if i == hStart {
		return false
	}
	if i == len(id) {
		return true
	}
	return isSafeFileExt(id[i:])
}

func explicitTextMIMEForExt(ext string) string {
	switch strings.ToLower(strings.TrimSpace(ext)) {
	case ".md", ".markdown", ".mdx":
		return "text/markdown; charset=utf-8"
	case ".txt", ".log":
		return "text/plain; charset=utf-8"
	default:
		return ""
	}
}
func imageExtForMIME(mimeType string) (string, bool) {
	switch mimeType {
	case "image/png":
		return ".png", true
	case "image/jpeg":
		return ".jpg", true
	case "image/gif":
		return ".gif", true
	case "image/webp":
		return ".webp", true
	default:
		return "", false
	}
}
func (h *Hub) MediaDir() string { return h.mediaDir }
func (h *Hub) SaveOutboundImage(botWorkspace string, img OutboundImage) (state.MessageMedia, error) {
	return h.SaveOutboundAttachment(botWorkspace, OutboundAttachment{Path: img.Path, Alt: img.Alt, DataBase64: img.DataBase64, Filename: img.Filename}, true)
}
func (h *Hub) SaveOutboundFile(botWorkspace string, f OutboundFile) (state.MessageMedia, error) {
	return h.SaveOutboundAttachment(botWorkspace, OutboundAttachment{Path: f.Path, Name: f.Name, DataBase64: f.DataBase64, Filename: f.Filename}, false)
}
func resolveOutboundAttachmentPath(botWorkspace, rawPath string) (string, error) {
	ws := strings.TrimSpace(botWorkspace)
	if ws == "" {
		return "", ErrWorkspacePathBlocked
	}
	p := strings.TrimSpace(rawPath)
	if p == "" || strings.ContainsRune(p, 0) {
		return "", ErrWorkspacePathBlocked
	}
	if !filepath.IsAbs(p) {
		absPath, cleanRel, _, err := resolveWorkspacePathForDir(ws, filepath.ToSlash(p))
		if err != nil {
			return "", err
		}
		if cleanRel == "" {
			return "", ErrWorkspaceIsDir
		}
		return absPath, nil
	}
	wsReal := evalSymlinksOrClean(ws)
	var sharedReal string
	if s, sErr := filepath.EvalSymlinks(filepath.Join(ws, "_shared")); sErr == nil {
		sharedReal = s
	}
	if lexRel, rerr := filepath.Rel(filepath.Clean(ws), filepath.Clean(p)); rerr == nil && lexRel != "." && !strings.HasPrefix(lexRel, "..") {
		if isSensitiveWorkspaceRelPath(filepath.ToSlash(lexRel)) {
			return "", ErrWorkspacePathBlocked
		}
	}
	resolved, err := filepath.EvalSymlinks(p)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return "", ErrWorkspaceNotFound
		}
		return "", ErrWorkspacePathBlocked
	}
	if isWithinRoot(wsReal, resolved) {
		if resolved == wsReal {
			return "", ErrWorkspaceIsDir
		}
		if isResolvedPathSensitive(wsReal, resolved) {
			return "", ErrWorkspacePathBlocked
		}
		return resolved, nil
	}
	if sharedReal != "" && isWithinRoot(sharedReal, resolved) {
		if resolved == sharedReal {
			return "", ErrWorkspaceIsDir
		}
		if isResolvedPathSensitive(sharedReal, resolved) {
			return "", ErrWorkspacePathBlocked
		}
		return resolved, nil
	}
	return "", ErrWorkspacePathBlocked
}
func (h *Hub) SaveOutboundAttachment(botWorkspace string, att OutboundAttachment, requireImage bool) (state.MessageMedia, error) {
	maxBytes, kindLabel := int64(maxOutboundFileBytes), "file"
	zzIf(requireImage, func() { maxBytes, kindLabel = maxOutboundImageBytes, "image" })
	var raw []byte
	var name string
	var workspaceRelPath string
	if strings.TrimSpace(att.DataBase64) != "" {
		b64 := strings.TrimSpace(att.DataBase64)
		if idx := strings.Index(b64, ";base64,"); idx >= 0 {
			b64 = b64[idx+len(";base64,"):]
		}
		decoded, err := base64.StdEncoding.DecodeString(b64)
		if err != nil {
			return state.MessageMedia{}, fmt.Errorf("invalid base64 %s: %w", kindLabel, err)
		}
		if int64(len(decoded)) > maxBytes {
			return state.MessageMedia{}, fmt.Errorf("%s exceeds max size (%d bytes)", kindLabel, maxBytes)
		}
		raw, name = decoded, filepath.Base(strings.TrimSpace(att.Filename))
	} else {
		p := strings.TrimSpace(att.Path)
		if p == "" {
			return state.MessageMedia{}, fmt.Errorf("%s path or dataBase64 is required", kindLabel)
		}
		resolved, err := resolveOutboundAttachmentPath(botWorkspace, p)
		if err != nil {
			return state.MessageMedia{}, fmt.Errorf("resolve %s %s: %w", kindLabel, p, err)
		}
		info, err := os.Stat(resolved)
		if err != nil {
			return state.MessageMedia{}, fmt.Errorf("stat %s %s: %w", kindLabel, p, err)
		}
		if info.IsDir() {
			return state.MessageMedia{}, fmt.Errorf("%s path %s is a directory", kindLabel, p)
		}
		if info.Size() > maxBytes {
			return state.MessageMedia{}, fmt.Errorf("%s %s exceeds max size (%d bytes)", kindLabel, p, maxBytes)
		}
		b, err := os.ReadFile(resolved)
		if err != nil {
			return state.MessageMedia{}, fmt.Errorf("read %s %s: %w", kindLabel, p, err)
		}
		raw, name = b, filepath.Base(resolved)
		if ws := strings.TrimSpace(botWorkspace); ws != "" {
			wsReal := evalSymlinksOrClean(ws)
			if isWithinRoot(wsReal, resolved) {
				if rel, rerr := filepath.Rel(wsReal, resolved); rerr == nil && rel != "." {
					if cleanRel, cerr := cleanWorkspaceRelPath(filepath.ToSlash(rel)); cerr == nil && cleanRel != "" {
						workspaceRelPath = cleanRel
					}
				}
			}
		}
	}
	if len(raw) == 0 {
		return state.MessageMedia{}, fmt.Errorf("%s is empty", kindLabel)
	}
	if customName := strings.TrimSpace(att.Name); customName != "" {
		name = filepath.Base(customName)
	}
	var mimeType, ext string
	if requireImage {
		mimeType = http.DetectContentType(raw)
		var ok bool
		if ext, ok = imageExtForMIME(mimeType); !ok {
			return state.MessageMedia{}, fmt.Errorf("unsupported image type %q", mimeType)
		}
		zzIf(name == "" || name == "." || name == string(filepath.Separator), func() { name = "image" + ext })
	} else {
		rawExt := strings.ToLower(filepath.Ext(name))
		zzIf(isSafeFileExt(rawExt), func() { ext = rawExt })
		zzIf(ext == ".xlsx", func() { mimeType = xlsxMIMEType })
		zzIf(mimeType == "" && ext != "", func() { mimeType = explicitTextMIMEForExt(ext) })
		zzIf(mimeType == "" && ext != "", func() { mimeType = mime.TypeByExtension(ext) })
		zzIf(mimeType == "", func() { mimeType = http.DetectContentType(raw) })
		mimeType = cmp.Or(mimeType, "application/octet-stream")
		zzIf(name == "" || name == "." || name == string(filepath.Separator), func() { name = "file" + ext })
	}
	if err := os.MkdirAll(h.mediaDir, 0o755); err != nil {
		return state.MessageMedia{}, fmt.Errorf("create media dir: %w", err)
	}
	rb := make([]byte, 4)
	_, _ = rand.Read(rb)
	id := fmt.Sprintf("med_%d_%s%s", time.Now().UTC().UnixMilli(), hex.EncodeToString(rb), ext)
	dst := filepath.Join(h.mediaDir, id)
	if err := os.WriteFile(dst, raw, 0o644); err != nil {
		return state.MessageMedia{}, fmt.Errorf("write media file: %w", err)
	}
	return state.MessageMedia{ID: id, Kind: kindLabel, URL: "/api/media/" + id, MimeType: mimeType, Name: name, Alt: strings.TrimSpace(att.Alt), Size: int64(len(raw)), WorkspacePath: workspaceRelPath}, nil
}
func (h *Hub) ResolveMediaFile(mediaID string) (string, string, error) {
	id := strings.TrimSpace(mediaID)
	if !isValidMediaID(id) {
		return "", "", fmt.Errorf("invalid media id")
	}
	p := filepath.Join(h.mediaDir, id)
	info, err := os.Stat(p)
	if err != nil || info.IsDir() {
		if h.store != nil {
			if rec, ok, gerr := h.store.GetAttachment(id); gerr == nil && ok {
				if altID := rec.StorageMediaID(); altID != "" && altID != id && isValidMediaID(altID) {
					altPath := filepath.Join(h.mediaDir, altID)
					if altInfo, aerr := os.Stat(altPath); aerr == nil && !altInfo.IsDir() {
						p, info, err = altPath, altInfo, nil
					}
				}
			}
		}
	}
	if err != nil || info.IsDir() {
		return "", "", os.ErrNotExist
	}
	ext, mimeType := strings.ToLower(filepath.Ext(id)), ""
	zzIf(ext == ".xlsx", func() { mimeType = xlsxMIMEType })
	zzIf(mimeType == "" && ext != "", func() { mimeType = explicitTextMIMEForExt(ext) })
	zzIf(mimeType == "" && ext != "", func() { mimeType = mime.TypeByExtension(ext) })
	if mimeType == "" {
		if f, err := os.Open(p); err == nil {
			var buf [512]byte
			n, _ := f.Read(buf[:])
			_ = f.Close()
			zzIf(n > 0, func() { mimeType = http.DetectContentType(buf[:n]) })
		}
	}
	mimeType = cmp.Or(mimeType, "application/octet-stream")
	return p, mimeType, nil
}
func sanitizeUploadFilename(name string) string {
	base := filepath.Base(strings.TrimSpace(name))
	if base == "" || base == "." || base == ".." || base == string(filepath.Separator) {
		return "file"
	}
	var b strings.Builder
	for _, r := range base {
		switch {
		case r == '/' || r == '\\' || r < 0x20:
			b.WriteByte('_')
		default:
			b.WriteRune(r)
		}
	}
	out := strings.TrimSpace(b.String())
	return zzPick(out == "" || out == "." || out == "..", "file", out)
}
