package channel

import (
	"net/http"
	"testing"
)

func BenchmarkR21_IsScopedProjectRoute(b *testing.B) {
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		if !isScopedProjectRoute(http.MethodGet, "/api/projects/pebble-core/status") {
			b.Fatal("expected allowed")
		}
		if !isScopedProjectRoute(http.MethodPost, "/api/projects/pebble-core/sync") {
			b.Fatal("expected allowed")
		}
		if isScopedProjectRoute(http.MethodDelete, "/api/projects/pebble-core") {
			b.Fatal("expected denied")
		}
	}
}

func BenchmarkR21_IsCoordinatorProjectRegisterRoute(b *testing.B) {
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		if !isCoordinatorProjectRegisterRoute(http.MethodPost, "/api/projects/pebble-core/attach") {
			b.Fatal("expected allowed")
		}
		if isCoordinatorProjectRegisterRoute(http.MethodGet, "/api/projects/pebble-core/attach") {
			b.Fatal("expected denied")
		}
	}
}

func BenchmarkR21_DetectRawWorkspaceMIME_Binary(b *testing.B) {
	paths := []string{"a/b/shot.png", "a/b/photo.jpg", "a/b/doc.pdf", "a/b/app.wasm", "a/b/bundle.js", "a/b/font.woff2"}
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		p := paths[i%len(paths)]
		if mt := detectRawWorkspaceMIME(p, nil); mt == "" {
			b.Fatalf("empty mime for %s", p)
		}
	}
}

func TestR21_RouteMatchersAndMIMEParity(t *testing.T) {
	cases := []struct {
		method, path string
		scopedOK     bool
		registerOK   bool
	}{
		{http.MethodGet, "/api/projects", true, false},
		{http.MethodPost, "/api/projects", false, true},
		{http.MethodGet, "/api/project-context", true, false},
		{http.MethodGet, "/api/projects/abc", true, false},
		{http.MethodPost, "/api/projects/abc", false, false},
		{http.MethodGet, "/api/projects/abc/status", true, false},
		{http.MethodGet, "/api/projects/abc/log", true, false},
		{http.MethodGet, "/api/projects/abc/diff", true, false},
		{http.MethodGet, "/api/projects/abc/context", true, false},
		{http.MethodPost, "/api/projects/abc/sync", true, false},
		{http.MethodPost, "/api/projects/abc/attach", false, true},
		{http.MethodGet, "/api/projects/abc/attach", false, false},
		{http.MethodGet, "/api/projects/abc/status/extra", false, false},
		{http.MethodPost, "/api/projects//attach", false, false},
		{http.MethodGet, "/api/projects/", true, false}, // cleanAPIPath trims trailing slash -> /api/projects
	}
	for _, tc := range cases {
		if got := isScopedProjectRoute(tc.method, tc.path); got != tc.scopedOK {
			t.Fatalf("isScopedProjectRoute(%s, %s) = %v, want %v", tc.method, tc.path, got, tc.scopedOK)
		}
		if got := isCoordinatorProjectRegisterRoute(tc.method, tc.path); got != tc.registerOK {
			t.Fatalf("isCoordinatorProjectRegisterRoute(%s, %s) = %v, want %v", tc.method, tc.path, got, tc.registerOK)
		}
	}
	mimeCases := map[string]string{
		"a.png":   "image/png",
		"a.jpg":   "image/jpeg",
		"a.jpeg":  "image/jpeg",
		"a.webp":  "image/webp",
		"a.gif":   "image/gif",
		"a.pdf":   "application/pdf",
		"a.wasm":  "application/wasm",
		"a.woff2": "font/woff2",
		"a.mp4":   "video/mp4",
		"a.zip":   "application/zip",
	}
	for p, want := range mimeCases {
		if got := detectRawWorkspaceMIME(p, nil); got != want {
			t.Fatalf("detectRawWorkspaceMIME(%q) = %q, want %q", p, got, want)
		}
	}
}
