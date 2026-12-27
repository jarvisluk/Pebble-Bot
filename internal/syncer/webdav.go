package syncer

import (
	"bytes"
	"cmp"
	"encoding/xml"
	"errors"
	"net/http"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

func NewWebDAVHandler(workspacesDir string, readOnly bool) http.Handler {
	return NewWebDAVHandlerWithPrefix(workspacesDir, "", readOnly)
}
func NewWebDAVHandlerWithPrefix(workspacesDir, mountPrefix string, readOnly bool) http.Handler {
	absRoot, _ := filepath.Abs(workspacesDir)
	prefix := normalizeWebDAVMountPrefix(mountPrefix)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if absRoot == "" {
			http.Error(w, "webdav root unavailable", http.StatusServiceUnavailable)
			return
		}
		if r.Method == http.MethodOptions {
			w.Header().Set("DAV", "1")
			w.Header().Set("MS-Author-Via", "DAV")
			if readOnly {
				w.Header().Set("Allow", "OPTIONS, PROPFIND, GET, HEAD")
			} else {
				w.Header().Set("Allow", "OPTIONS, PROPFIND, GET, HEAD, PUT, MKCOL, DELETE")
			}
			w.WriteHeader(http.StatusNoContent)
			return
		}
		cleanRel := path.Clean("/" + strings.TrimPrefix(r.URL.Path, "/"))
		relTrim := strings.TrimPrefix(cleanRel, "/")
		if relTrim != "" && !isWebDAVAllowedRel(relTrim) {
			http.Error(w, "forbidden path", http.StatusForbidden)
			return
		}
		absTarget, err := rejectSymlinkComponents(absRoot, relTrim)
		if err != nil {
			http.Error(w, "forbidden path", http.StatusForbidden)
			return
		}
		switch r.Method {
		case http.MethodGet, http.MethodHead:
			fi, err := os.Lstat(absTarget)
			if err != nil {
				http.NotFound(w, r)
				return
			}
			if fi.Mode()&os.ModeSymlink != 0 {
				http.Error(w, "forbidden path", http.StatusForbidden)
				return
			}
			if fi.IsDir() {
				http.Error(w, "directory listing requires PROPFIND", http.StatusMethodNotAllowed)
				return
			}
			http.ServeFile(w, r, absTarget)
		case "PROPFIND":
			servePropfind(w, r, absRoot, absTarget, cleanRel, prefix)
		case http.MethodPut:
			if readOnly {
				http.Error(w, "webdav is read-only", http.StatusForbidden)
				return
			}
			if relTrim == "" {
				http.Error(w, "cannot overwrite root", http.StatusBadRequest)
				return
			}
			data, tooLarge, err := readBoundedBody(r.Body, r.ContentLength, MaxSyncFileSize)
			if err != nil {
				http.Error(w, err.Error(), http.StatusBadRequest)
				return
			}
			if tooLarge {
				http.Error(w, "payload too large", http.StatusRequestEntityTooLarge)
				return
			}
			if absTarget, err = rejectSymlinkComponents(absRoot, relTrim); err != nil {
				http.Error(w, "forbidden path", http.StatusForbidden)
				return
			}
			if err := os.MkdirAll(filepath.Dir(absTarget), 0o755); err != nil {
				http.Error(w, err.Error(), http.StatusInternalServerError)
				return
			}
			if absTarget, err = rejectSymlinkComponents(absRoot, relTrim); err != nil {
				http.Error(w, "forbidden path", http.StatusForbidden)
				return
			}
			fi, existed := os.Lstat(absTarget)
			if existed == nil {
				if fi.Mode()&os.ModeSymlink != 0 {
					http.Error(w, "forbidden path", http.StatusForbidden)
					return
				}
				if fi.IsDir() {
					http.Error(w, "cannot overwrite directory", http.StatusConflict)
					return
				}
			}
			if err := atomicWriteFile(absTarget, data, 0o644, time.Time{}); err != nil {
				http.Error(w, err.Error(), http.StatusInternalServerError)
				return
			}
			if os.IsNotExist(existed) {
				w.WriteHeader(http.StatusCreated)
			} else {
				w.WriteHeader(http.StatusNoContent)
			}
		case "MKCOL":
			if readOnly {
				http.Error(w, "webdav is read-only", http.StatusForbidden)
				return
			}
			if absTarget, err = rejectSymlinkComponents(absRoot, relTrim); err != nil {
				http.Error(w, "forbidden path", http.StatusForbidden)
				return
			}
			if err := os.MkdirAll(absTarget, 0o755); err != nil {
				http.Error(w, err.Error(), http.StatusInternalServerError)
				return
			}
			w.WriteHeader(http.StatusCreated)
		case http.MethodDelete:
			if readOnly {
				http.Error(w, "webdav is read-only", http.StatusForbidden)
				return
			}
			if relTrim == "" {
				http.Error(w, "cannot delete root", http.StatusForbidden)
				return
			}
			if err := deleteWebDAVPath(absRoot, relTrim); err != nil {
				if errors.Is(err, errForbiddenPath) {
					http.Error(w, "forbidden path", http.StatusForbidden)
					return
				}
				http.Error(w, err.Error(), http.StatusInternalServerError)
				return
			}
			w.WriteHeader(http.StatusNoContent)
		default:
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		}
	})
}
func normalizeWebDAVMountPrefix(mountPrefix string) string {
	p := strings.TrimSpace(mountPrefix)
	if p == "" || p == "/" {
		return ""
	}
	if p = path.Clean("/" + strings.TrimPrefix(p, "/")); p == "/" {
		return ""
	}
	return strings.TrimRight(p, "/")
}
func deleteWebDAVPath(absRoot, relTrim string) error {
	if relTrim == "" || !isWebDAVAllowedRel(relTrim) {
		return errForbiddenPath
	}
	absTarget, err := rejectSymlinkComponents(absRoot, relTrim)
	if err != nil {
		return err
	}
	fi, err := os.Lstat(absTarget)
	if err != nil {
		if os.IsNotExist(err) {
			return nil
		}
		return err
	}
	if fi.Mode()&os.ModeSymlink != 0 {
		return errForbiddenPath
	}
	if !fi.IsDir() {
		if err := os.Remove(absTarget); err != nil && !os.IsNotExist(err) {
			return err
		}
		return nil
	}
	entries, err := os.ReadDir(absTarget)
	if err != nil {
		if os.IsNotExist(err) {
			return nil
		}
		return err
	}
	preservedExcluded := false
	for _, entry := range entries {
		if entry.Type()&os.ModeSymlink != 0 {
			preservedExcluded = true
			continue
		}
		childRel := path.Join(relTrim, entry.Name())
		if !isWebDAVAllowedRel(childRel) {
			preservedExcluded = true
			continue
		}
		if err := deleteWebDAVPath(absRoot, childRel); err != nil {
			return err
		}
	}
	zzIf(!preservedExcluded, func() { _ = os.Remove(absTarget) })
	return nil
}
func isWebDAVAllowedRel(rel string) bool {
	if rel == "" {
		return true
	}
	return ShouldSyncPath("workspaces/" + rel)
}
func appendXMLEscapedString(buf *bytes.Buffer, s string) error {
	for i := 0; i < len(s); i++ {
		c := s[i]
		if c < 0x20 || c >= 0x80 || c == '<' || c == '>' || c == '&' || c == '"' || c == '\'' {
			return xml.EscapeText(buf, []byte(s))
		}
	}
	buf.WriteString(s)
	return nil
}

func appendWebDAVResponseXML(buf *bytes.Buffer, href string, info os.FileInfo) error {
	buf.WriteString("  <D:response>\n    <D:href>")
	if err := appendXMLEscapedString(buf, href); err != nil {
		return err
	}
	buf.WriteString("</D:href>\n    <D:propstat>\n      <D:prop>\n")
	if name := info.Name(); name != "" {
		buf.WriteString("        <D:displayname>")
		if err := appendXMLEscapedString(buf, name); err != nil {
			return err
		}
		buf.WriteString("</D:displayname>\n")
	}
	isDir := info.IsDir()
	if !isDir {
		if sz := info.Size(); sz != 0 {
			buf.WriteString("        <D:getcontentlength>")
			var numBuf [24]byte
			buf.Write(strconv.AppendInt(numBuf[:0], sz, 10))
			buf.WriteString("</D:getcontentlength>\n")
		}
	}
	var timeBuf [len(http.TimeFormat)]byte
	buf.WriteString("        <D:getlastmodified>")
	buf.Write(info.ModTime().UTC().AppendFormat(timeBuf[:0], http.TimeFormat))
	buf.WriteString("</D:getlastmodified>\n")
	if isDir {
		buf.WriteString("        <D:resourcetype>\n          <D:collection></D:collection>\n        </D:resourcetype>\n")
	}
	buf.WriteString("      </D:prop>\n      <D:status>HTTP/1.1 200 OK</D:status>\n    </D:propstat>\n  </D:response>\n")
	return nil
}

func servePropfind(w http.ResponseWriter, r *http.Request, absRoot, absTarget, cleanRel, mountPrefix string) {
	fi, err := os.Lstat(absTarget)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	if fi.Mode()&os.ModeSymlink != 0 {
		http.Error(w, "forbidden path", http.StatusForbidden)
		return
	}
	depth := cmp.Or(strings.TrimSpace(r.Header.Get("Depth")), "1")
	joinHref := func(rel string) string {
		full := path.Join(mountPrefix, rel)
		zzIf(mountPrefix != "" && (rel == "" || rel == "/"), func() { full = mountPrefix + "/" })
		return escapeWebDAVPath(full)
	}
	baseHref := cmp.Or(joinHref(cleanRel), "/")
	if fi.IsDir() && !strings.HasSuffix(baseHref, "/") {
		baseHref += "/"
	}
	buf := syncerBodyBufPool.Get().(*bytes.Buffer)
	buf.Reset()
	defer func() {
		if buf.Cap() <= 256<<10 {
			buf.Reset()
			syncerBodyBufPool.Put(buf)
		}
	}()
	buf.WriteString(xml.Header)
	buf.WriteString(`<D:multistatus xmlns:D="DAV:">`)
	buf.WriteByte('\n')
	if err := appendWebDAVResponseXML(buf, baseHref, fi); err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	if fi.IsDir() && depth != "0" {
		entries, _ := os.ReadDir(absTarget)
		for _, entry := range entries {
			if entry.Type()&os.ModeSymlink != 0 {
				continue
			}
			childPath := path.Join(cleanRel, entry.Name())
			if childRel := strings.TrimPrefix(childPath, "/"); !isWebDAVAllowedRel(childRel) {
				continue
			}
			info, err := entry.Info()
			if err != nil {
				continue
			}
			childHref := joinHref(childPath)
			if info.IsDir() && !strings.HasSuffix(childHref, "/") {
				childHref += "/"
			}
			if err := appendWebDAVResponseXML(buf, childHref, info); err != nil {
				http.Error(w, err.Error(), http.StatusInternalServerError)
				return
			}
		}
	}
	buf.WriteString("</D:multistatus>")
	w.Header().Set("Content-Type", "application/xml; charset=utf-8")
	w.WriteHeader(http.StatusMultiStatus)
	_, _ = w.Write(buf.Bytes())
}

func isUnreservedWebDAVPathByte(c byte) bool {
	return (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9') ||
		c == '/' || c == '-' || c == '.' || c == '_' || c == '~'
}

func escapeWebDAVPath(p string) string {
	needsEscape := false
	for i := 0; i < len(p); i++ {
		if !isUnreservedWebDAVPathByte(p[i]) {
			needsEscape = true
			break
		}
	}
	if !needsEscape {
		if strings.HasPrefix(p, "/") {
			return p
		}
		return "/" + p
	}
	parts := strings.Split(p, "/")
	for i, seg := range parts {
		parts[i] = url.PathEscape(seg)
	}
	res := strings.Join(parts, "/")
	zzIf(!strings.HasPrefix(res, "/"), func() { res = "/" + res })
	return res
}
