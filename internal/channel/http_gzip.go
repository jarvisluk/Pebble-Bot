package channel

import (
	"bufio"
	"compress/gzip"
	"errors"
	"io"
	"mime"
	"net"
	"net/http"
	"path"
	"strings"
	"sync"
)

const (
	gzipMinBytes             = 1024
	maxCompressedRequestSize = 64 << 20
)

var gzipReaderPool sync.Pool

type gzipRequestBody struct {
	gz     *gzip.Reader
	orig   io.ReadCloser
	closed bool
}

func (b *gzipRequestBody) Read(p []byte) (int, error) { return b.gz.Read(p) }
func (b *gzipRequestBody) Close() error {
	if b.closed {
		return nil
	}
	b.closed = true
	var err1 error
	if b.gz != nil {
		err1 = b.gz.Close()
		gzipReaderPool.Put(b.gz)
		b.gz = nil
	}
	err2 := b.orig.Close()
	if err1 != nil {
		return err1
	}
	return err2
}

func isAlreadyCompressedPath(relPath string) bool {
	switch strings.ToLower(path.Ext(strings.TrimSpace(relPath))) {
	case ".png", ".jpg", ".jpeg", ".webp", ".gif", ".avif", ".heic", ".heif",
		".zip", ".gz", ".tgz", ".zst", ".zstd", ".bz2", ".xz", ".7z", ".rar", ".br", ".lz4",
		".mp4", ".mov", ".webm", ".mkv", ".avi", ".flv", ".f4v", ".ts", ".m4v", ".m4s", ".mpeg", ".mpg", ".3gp", ".wmv",
		".mp3", ".m4a", ".ogg", ".opus", ".flac", ".aac", ".wma", ".amr",
		".pdf", ".woff", ".woff2",
		".pptx", ".docx", ".xlsx", ".odt", ".ods", ".odp", ".epub",
		".apk", ".dmg", ".iso", ".deb", ".rpm", ".jar", ".whl":
		return true
	}
	return false
}

var gzipWriterPool = sync.Pool{
	New: func() any {
		w, _ := gzip.NewWriterLevel(io.Discard, gzip.BestSpeed)
		return w
	},
}
var gzipResponseWriterPool = sync.Pool{New: func() any { return &gzipResponseWriter{} }}

const (
	canonicalHeaderAcceptEncoding = "Accept-Encoding"
	canonicalHeaderUpgrade        = "Upgrade"
	canonicalHeaderConnection     = "Connection"
)

func acceptsGzip(header string) bool {
	if header == "" {
		return false
	}
	switch header {
	case "gzip", "gzip, deflate", "gzip, deflate, br", "gzip, deflate, br, zstd", "br, gzip", "deflate, gzip":
		return true
	case "identity", "br", "deflate", "zstd", "deflate, br":
		return false
	}
	s := header
	for s != "" {
		var part string
		if idx := strings.IndexByte(s, ','); idx >= 0 {
			part, s = s[:idx], s[idx+1:]
		} else {
			part, s = s, ""
		}
		if part = strings.TrimSpace(part); part == "" {
			continue
		}
		enc, params, hasSemi := strings.Cut(part, ";")
		if enc = strings.TrimSpace(enc); !strings.EqualFold(enc, "gzip") {
			continue
		}
		if hasSemi {
			rejected := false
			for params != "" {
				var param string
				if idx := strings.IndexByte(params, ';'); idx >= 0 {
					param, params = params[:idx], params[idx+1:]
				} else {
					param, params = params, ""
				}
				if k, v, ok := strings.Cut(param, "="); ok && strings.EqualFold(strings.TrimSpace(k), "q") {
					if v = strings.TrimSpace(v); v == "0" || v == "0.0" || v == "0.00" || v == "0.000" {
						rejected = true
						break
					}
				}
			}
			if rejected {
				continue
			}
		}
		return true
	}
	return false
}
// containsASCIIFold reports whether s contains lowercase ASCII needle
// using case-insensitive ASCII matching without allocating.
func containsASCIIFold(s, needle string) bool {
	n := len(needle)
	if n == 0 {
		return true
	}
	if len(s) < n {
		return false
	}
	first := needle[0]
	for i := 0; i <= len(s)-n; i++ {
		c := s[i]
		if c >= 'A' && c <= 'Z' {
			c += 'a' - 'A'
		}
		if c != first {
			continue
		}
		match := true
		for j := 1; j < n; j++ {
			cj := s[i+j]
			if cj >= 'A' && cj <= 'Z' {
				cj += 'a' - 'A'
			}
			if cj != needle[j] {
				match = false
				break
			}
		}
		if match {
			return true
		}
	}
	return false
}

func firstHeaderValue(h http.Header, canonicalKey string) string {
	if vals := h[canonicalKey]; len(vals) > 0 {
		return vals[0]
	}
	return ""
}

func shouldSkipGzipRequest(r *http.Request) bool {
	if r.Method == http.MethodHead || !acceptsGzip(firstHeaderValue(r.Header, canonicalHeaderAcceptEncoding)) || firstHeaderValue(r.Header, canonicalHeaderUpgrade) != "" {
		return true
	}
	if conn := firstHeaderValue(r.Header, canonicalHeaderConnection); conn != "" && containsASCIIFold(conn, "upgrade") {
		return true
	}
	p := r.URL.Path
	if p == "/api/sync/file" {
		return isAlreadyCompressedPath(queryParamFast(r.URL.RawQuery, "path"))
	}
	if r.Method == http.MethodGet && (p == "/api/sync/manifest" || p == "/api/sync/portable") {
		return true
	}
	switch {
	case p == "/api/events", p == "/api/update/self-bundle", p == "/api/update/release-artifact", p == "/api/tailcat/qr.png", p == "/api/tailscale/qr.png", p == "/api/nodes/ws", strings.HasPrefix(p, "/api/media/"), strings.HasPrefix(p, "/api/desktop/"), strings.HasPrefix(p, "/api/peer/desktop/"), strings.HasPrefix(p, "/api/nodes/desktop/"), strings.HasPrefix(p, "/api/git/"), strings.HasPrefix(p, "/dav/"), strings.HasSuffix(p, "/files/raw"), strings.HasSuffix(p, "/ws"):
		return true
	}
	return false
}
func isCompressibleContentType(ct string) bool {
	if ct == "" {
		return false
	}
	// Fast path for common exact headers without mime.ParseMediaType map allocation.
	switch ct {
	case "application/json", "application/json; charset=utf-8",
		"text/plain", "text/plain; charset=utf-8",
		"text/html", "text/html; charset=utf-8",
		"text/css", "text/css; charset=utf-8",
		"application/javascript", "application/javascript; charset=utf-8",
		"image/svg+xml":
		return true
	case "text/event-stream", "application/octet-stream", "image/jpeg", "image/png", "image/webp":
		return false
	}
	mediaType, _, _ := strings.Cut(ct, ";")
	mediaType = strings.TrimSpace(mediaType)
	if mediaType == "" {
		return false
	}
	// Avoid strings.ToLower allocation when already lowercase ASCII.
	needsLower := false
	for i := 0; i < len(mediaType); i++ {
		if mediaType[i] >= 'A' && mediaType[i] <= 'Z' {
			needsLower = true
			break
		}
	}
	if needsLower {
		var err error
		if mediaType, _, err = mime.ParseMediaType(ct); err != nil {
			mediaType, _, _ = strings.Cut(ct, ";")
			mediaType = strings.ToLower(strings.TrimSpace(mediaType))
		}
	}
	if mediaType == "text/event-stream" {
		return false
	}
	if strings.HasPrefix(mediaType, "text/") {
		return true
	}
	switch mediaType {
	case "application/json", "application/javascript", "application/x-javascript", "application/xml", "application/wasm", "image/svg+xml":
		return true
	}
	return strings.HasSuffix(mediaType, "+json") || strings.HasSuffix(mediaType, "+xml")
}
func statusAllowsBody(code int) bool {
	if code >= 100 && code < 200 {
		return false
	}
	return code != http.StatusNoContent && code != http.StatusNotModified
}
func addVaryAcceptEncoding(h http.Header) {
	existing := h[canonicalHeaderVary]
	if len(existing) == 0 {
		h[canonicalHeaderVary] = headerValAcceptEncoding
		return
	}
	for _, v := range existing {
		for part := range strings.SplitSeq(v, ",") {
			if strings.EqualFold(strings.TrimSpace(part), "Accept-Encoding") {
				return
			}
		}
	}
	h.Add(canonicalHeaderVary, "Accept-Encoding")
}

type gzipResponseWriter struct {
	http.ResponseWriter
	status                                           int
	wroteHeader, decided, compressing, forceCompress bool
	buf                                              []byte
	inlineBuf                                        [gzipMinBytes]byte
	gz                                               *gzip.Writer
}

func (w *gzipResponseWriter) Unwrap() http.ResponseWriter { return w.ResponseWriter }
func (w *gzipResponseWriter) WriteHeader(code int) {
	if w.wroteHeader {
		return
	}
	w.status, w.wroteHeader = code, true
	h := w.Header()
	if !statusAllowsBody(code) || firstHeaderValue(h, canonicalHeaderContentEncoding) != "" {
		w.decided = true
		w.ResponseWriter.WriteHeader(code)
		return
	}
	if ct := firstHeaderValue(h, canonicalHeaderContentType); !w.forceCompress && ct != "" && !isCompressibleContentType(ct) {
		w.decided = true
		w.ResponseWriter.WriteHeader(code)
	}
}
func (w *gzipResponseWriter) enableGzip() {
	w.decided, w.compressing = true, true
	h := w.Header()
	addVaryAcceptEncoding(h)
	h[canonicalHeaderContentEncoding] = headerValGzip
	delete(h, canonicalHeaderContentLength)
	if etag := strings.TrimSpace(firstHeaderValue(h, canonicalHeaderETag)); strings.HasPrefix(etag, `"`) {
		h[canonicalHeaderETag] = []string{"W/" + etag}
	}
	status := w.status
	if status == 0 {
		status = http.StatusOK
	}
	w.ResponseWriter.WriteHeader(status)
	gz := gzipWriterPool.Get().(*gzip.Writer)
	gz.Reset(w.ResponseWriter)
	w.gz = gz
}
func (w *gzipResponseWriter) switchToRaw() {
	if w.decided {
		return
	}
	w.decided, w.compressing = true, false
	if w.wroteHeader {
		w.ResponseWriter.WriteHeader(w.status)
	}
	if len(w.buf) > 0 {
		_, _ = w.ResponseWriter.Write(w.buf)
		w.buf = nil
	}
}
func (w *gzipResponseWriter) Write(p []byte) (int, error) {
	if !w.wroteHeader {
		w.status, w.wroteHeader = http.StatusOK, true
	}
	if w.decided {
		if w.compressing {
			return w.gz.Write(p)
		}
		return w.ResponseWriter.Write(p)
	}
	h := w.Header()
	if !statusAllowsBody(w.status) || firstHeaderValue(h, canonicalHeaderContentEncoding) != "" {
		w.switchToRaw()
		return w.ResponseWriter.Write(p)
	}
	ct := firstHeaderValue(h, canonicalHeaderContentType)
	if ct == "" {
		sample := p
		if len(w.buf) > 0 {
			sample = w.buf
		}
		ct = http.DetectContentType(sample)
		h[canonicalHeaderContentType] = []string{ct}
	}
	if !w.forceCompress && !isCompressibleContentType(ct) {
		w.switchToRaw()
		return w.ResponseWriter.Write(p)
	}
	if len(w.buf)+len(p) < gzipMinBytes {
		w.buf = append(w.buf, p...)
		return len(p), nil
	}
	w.enableGzip()
	if len(w.buf) > 0 {
		if _, err := w.gz.Write(w.buf); err != nil {
			w.buf = nil
			return 0, err
		}
		w.buf = nil
	}
	return w.gz.Write(p)
}
func (w *gzipResponseWriter) Flush() {
	if !w.decided {
		w.switchToRaw()
	}
	if w.compressing && w.gz != nil {
		_ = w.gz.Flush()
	}
	if f, ok := w.ResponseWriter.(http.Flusher); ok {
		f.Flush()
	}
}
func (w *gzipResponseWriter) Hijack() (net.Conn, *bufio.ReadWriter, error) {
	if h, ok := w.ResponseWriter.(http.Hijacker); ok {
		return h.Hijack()
	}
	return nil, nil, errors.New("hijacking not supported")
}
func (w *gzipResponseWriter) close() {
	if w.compressing && w.gz != nil {
		_ = w.gz.Close()
		w.gz.Reset(io.Discard)
		gzipWriterPool.Put(w.gz)
		w.gz = nil
	} else if !w.decided {
		if w.wroteHeader {
			w.ResponseWriter.WriteHeader(w.status)
		}
		if len(w.buf) > 0 {
			_, _ = w.ResponseWriter.Write(w.buf)
		}
	}
	w.ResponseWriter, w.buf, w.status, w.wroteHeader, w.decided, w.compressing, w.forceCompress = nil, nil, 0, false, false, false, false
}
func withGzip(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Body != nil {
			if ce := r.Header["Content-Encoding"]; len(ce) > 0 && strings.EqualFold(strings.TrimSpace(ce[0]), "gzip") {
				orig := r.Body
				lr := io.LimitReader(orig, maxCompressedRequestSize)
				var gz *gzip.Reader
				var err error
				if pooled := gzipReaderPool.Get(); pooled != nil {
					gz = pooled.(*gzip.Reader)
					err = gz.Reset(lr)
					if err != nil {
						gzipReaderPool.Put(gz)
					}
				} else {
					gz, err = gzip.NewReader(lr)
				}
				if err != nil {
					http.Error(w, `{"error":"invalid gzip request body"}`, http.StatusBadRequest)
					return
				}
				r.Body = &gzipRequestBody{gz: gz, orig: orig}
				r.Header.Del("Content-Encoding")
				r.ContentLength = -1
			}
		}
		if shouldSkipGzipRequest(r) {
			next.ServeHTTP(w, r)
			return
		}
		addVaryAcceptEncoding(w.Header())
		gw := gzipResponseWriterPool.Get().(*gzipResponseWriter)
		gw.ResponseWriter = w
		gw.buf = gw.inlineBuf[:0]
		gw.forceCompress = r.URL.Path == "/api/sync/file" && !isAlreadyCompressedPath(queryParamFast(r.URL.RawQuery, "path"))
		defer func() {
			gw.close()
			gzipResponseWriterPool.Put(gw)
		}()
		next.ServeHTTP(gw, r)
	})
}
