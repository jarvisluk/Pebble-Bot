package syncer

import (
	"encoding/xml"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"strings"
	"testing"
)

func legacyMarshalPropfind(t *testing.T, absTarget, cleanRel, mountPrefix, depth string) string {
	t.Helper()
	fi, err := os.Lstat(absTarget)
	if err != nil {
		t.Fatalf("lstat %s: %v", absTarget, err)
	}
	type davProp struct {
		DisplayName   string    `xml:"D:displayname,omitempty"`
		ContentLength int64     `xml:"D:getcontentlength,omitempty"`
		LastModified  string    `xml:"D:getlastmodified,omitempty"`
		IsCollection  *struct{} `xml:"D:resourcetype>D:collection,omitempty"`
		ResourceType  string    `xml:"-"`
	}
	type davPropStat struct {
		Prop   davProp `xml:"D:prop"`
		Status string  `xml:"D:status"`
	}
	type davResponse struct {
		Href     string      `xml:"D:href"`
		PropStat davPropStat `xml:"D:propstat"`
	}
	type davMultistatus struct {
		XMLName   xml.Name      `xml:"D:multistatus"`
		XmlnsD    string        `xml:"xmlns:D,attr"`
		Responses []davResponse `xml:"D:response"`
	}
	escapeLegacy := func(p string) string {
		parts := strings.Split(p, "/")
		for i, seg := range parts {
			parts[i] = url.PathEscape(seg)
		}
		res := strings.Join(parts, "/")
		if !strings.HasPrefix(res, "/") {
			res = "/" + res
		}
		return res
	}
	buildResp := func(href string, info os.FileInfo) davResponse {
		p := davProp{DisplayName: info.Name(), LastModified: info.ModTime().UTC().Format(http.TimeFormat)}
		if info.IsDir() {
			p.IsCollection = &struct{}{}
			if !strings.HasSuffix(href, "/") {
				href += "/"
			}
		} else {
			p.ContentLength = info.Size()
		}
		return davResponse{Href: href, PropStat: davPropStat{Prop: p, Status: "HTTP/1.1 200 OK"}}
	}
	joinHref := func(rel string) string {
		full := path.Join(mountPrefix, rel)
		if mountPrefix != "" && (rel == "" || rel == "/") {
			full = mountPrefix + "/"
		}
		return escapeLegacy(full)
	}
	baseHref := joinHref(cleanRel)
	if baseHref == "" {
		baseHref = "/"
	}
	resps := []davResponse{buildResp(baseHref, fi)}
	if fi.IsDir() && depth != "0" {
		entries, _ := os.ReadDir(absTarget)
		for _, entry := range entries {
			if entry.Type()&os.ModeSymlink != 0 {
				continue
			}
			if childRel := strings.TrimPrefix(path.Join(cleanRel, entry.Name()), "/"); !isWebDAVAllowedRel(childRel) {
				continue
			}
			info, err := entry.Info()
			if err != nil {
				continue
			}
			childHref := joinHref(path.Join(cleanRel, entry.Name()))
			resps = append(resps, buildResp(childHref, info))
		}
	}
	ms := davMultistatus{XmlnsD: "DAV:", Responses: resps}
	raw, err := xml.MarshalIndent(ms, "", "  ")
	if err != nil {
		t.Fatalf("xml.MarshalIndent: %v", err)
	}
	return xml.Header + string(raw)
}

func TestWebDAVPropfind_XMLParity(t *testing.T) {
	root := t.TempDir()
	botDir := filepath.Join(root, "bot1")
	if err := os.MkdirAll(filepath.Join(botDir, "sub dir"), 0o755); err != nil {
		t.Fatal(err)
	}
	files := map[string]string{
		"empty.txt":          "",
		"notes.md":           "hello world",
		"a&b<c>\"d'.txt":     "special",
		"测试 文档.md":           "unicode",
		"sub dir/nested.txt": "inside",
	}
	for rel, content := range files {
		if err := os.WriteFile(filepath.Join(botDir, rel), []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	cases := []struct {
		name   string
		prefix string
		target string
		depth  string
	}{
		{"dir_depth1_root", "", "/bot1", "1"},
		{"dir_depth1_prefix", "/webdav", "/webdav/bot1", "1"},
		{"dir_depth0", "", "/bot1", "0"},
		{"file_empty", "", "/bot1/empty.txt", "0"},
		{"file_special", "", "/bot1/a&b<c>\"d'.txt", "0"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			h := NewWebDAVHandlerWithPrefix(root, tc.prefix, true)
			if tc.prefix != "" {
				h = http.StripPrefix(tc.prefix, h)
			}
			req := httptest.NewRequest("PROPFIND", tc.target, nil)
			if tc.depth != "" {
				req.Header.Set("Depth", tc.depth)
			}
			rec := httptest.NewRecorder()
			h.ServeHTTP(rec, req)
			if rec.Code != http.StatusMultiStatus {
				t.Fatalf("status = %d, want 207; body = %s", rec.Code, rec.Body.String())
			}
			cleanRel := path.Clean("/" + strings.TrimPrefix(strings.TrimPrefix(tc.target, tc.prefix), "/"))
			absTarget := filepath.Join(root, filepath.FromSlash(strings.TrimPrefix(cleanRel, "/")))
			want := legacyMarshalPropfind(t, absTarget, cleanRel, tc.prefix, tc.depth)
			if got := rec.Body.String(); got != want {
				t.Fatalf("PROPFIND XML mismatch:\n--- GOT ---\n%s\n--- WANT ---\n%s", got, want)
			}
		})
	}
}

func TestEscapeWebDAVPath_Parity(t *testing.T) {
	legacy := func(p string) string {
		parts := strings.Split(p, "/")
		for i, seg := range parts {
			parts[i] = url.PathEscape(seg)
		}
		res := strings.Join(parts, "/")
		if !strings.HasPrefix(res, "/") {
			res = "/" + res
		}
		return res
	}
	inputs := []string{
		"",
		"/",
		"/webdav/bot-1/notes_v2.md",
		"workspaces/a/b.txt",
		"/bot1/hello world.txt",
		"/bot1/测试/a&b.md",
		"/a-b_c.d~e/123",
		"/bot1/100%/file",
	}
	for _, in := range inputs {
		if got, want := escapeWebDAVPath(in), legacy(in); got != want {
			t.Errorf("escapeWebDAVPath(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestSanitizeHostTag_Parity(t *testing.T) {
	legacy := func(host string) string {
		h := strings.TrimSpace(strings.ToLower(host))
		if h == "" {
			return "peer"
		}
		var b strings.Builder
		for _, r := range h {
			if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') || r == '-' || r == '_' {
				b.WriteRune(r)
			} else {
				b.WriteByte('-')
			}
		}
		s := strings.Trim(b.String(), "-")
		if s == "" {
			return "peer"
		}
		return s
	}
	inputs := []string{
		"",
		"   ",
		"mac-mini-01",
		"MacBook_Pro-2",
		"---",
		"-leading",
		"trailing-",
		"http://192.168.1.5:3789",
		"节点-A",
		"  clean_host  ",
	}
	for _, in := range inputs {
		if got, want := sanitizeHostTag(in), legacy(in); got != want {
			t.Errorf("sanitizeHostTag(%q) = %q, want %q", in, got, want)
		}
	}
}

func BenchmarkR27E_WebDAVPropfind_50Entries(b *testing.B) {
	root := b.TempDir()
	botDir := filepath.Join(root, "bot1")
	if err := os.MkdirAll(botDir, 0o755); err != nil {
		b.Fatal(err)
	}
	payload := make([]byte, 1024)
	for i := 0; i < 50; i++ {
		if err := os.WriteFile(filepath.Join(botDir, fmt.Sprintf("file-%02d.md", i)), payload, 0o644); err != nil {
			b.Fatal(err)
		}
	}
	h := NewWebDAVHandler(root, true)
	req := httptest.NewRequest("PROPFIND", "/bot1/", nil)
	req.Header.Set("Depth", "1")
	b.Run("Legacy", func(b *testing.B) {
		b.ReportAllocs()
		b.ResetTimer()
		for b.Loop() {
			rec := httptest.NewRecorder()
			out := legacyMarshalPropfind(&testing.T{}, botDir, "/bot1", "", "1")
			rec.Header().Set("Content-Type", "application/xml; charset=utf-8")
			rec.WriteHeader(http.StatusMultiStatus)
			_, _ = rec.WriteString(out)
		}
	})
	b.Run("Optimized", func(b *testing.B) {
		b.ReportAllocs()
		b.ResetTimer()
		for b.Loop() {
			rec := httptest.NewRecorder()
			h.ServeHTTP(rec, req)
			if rec.Code != http.StatusMultiStatus {
				b.Fatalf("status=%d", rec.Code)
			}
		}
	})
}

func BenchmarkR27E_EscapeWebDAVPath(b *testing.B) {
	const p = "/webdav/workspaces/bot-alpha/projects/docs/readme_v2.md"
	legacy := func(p string) string {
		parts := strings.Split(p, "/")
		for i, seg := range parts {
			parts[i] = url.PathEscape(seg)
		}
		res := strings.Join(parts, "/")
		if !strings.HasPrefix(res, "/") {
			res = "/" + res
		}
		return res
	}
	b.Run("Legacy", func(b *testing.B) {
		b.ReportAllocs()
		for b.Loop() {
			_ = legacy(p)
		}
	})
	b.Run("Optimized", func(b *testing.B) {
		b.ReportAllocs()
		for b.Loop() {
			_ = escapeWebDAVPath(p)
		}
	})
}

func BenchmarkR27E_SanitizeHostTag(b *testing.B) {
	const h = "junrongs-mac-mini-01"
	legacy := func(host string) string {
		s := strings.TrimSpace(strings.ToLower(host))
		if s == "" {
			return "peer"
		}
		var sb strings.Builder
		for _, r := range s {
			if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') || r == '-' || r == '_' {
				sb.WriteRune(r)
			} else {
				sb.WriteByte('-')
			}
		}
		out := strings.Trim(sb.String(), "-")
		if out == "" {
			return "peer"
		}
		return out
	}
	b.Run("Legacy", func(b *testing.B) {
		b.ReportAllocs()
		for b.Loop() {
			_ = legacy(h)
		}
	})
	b.Run("Optimized", func(b *testing.B) {
		b.ReportAllocs()
		for b.Loop() {
			_ = sanitizeHostTag(h)
		}
	})
}
