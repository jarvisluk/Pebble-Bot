package project

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestInfoRefsCacheSkipsPebleStagingDir(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	mgr := NewMirrorManager(dir)
	mp, err := mgr.EnsureMirror(context.Background(), "alpha")
	if err != nil {
		t.Fatalf("EnsureMirror: %v", err)
	}
	stageDir := filepath.Join(mp, "refs", "pebble-staging", "s1", "heads")
	if err := os.MkdirAll(stageDir, 0o755); err != nil {
		t.Fatalf("mkdir staging: %v", err)
	}
	dummySHA := strings.Repeat("a", 40) + "\n"
	if err := os.WriteFile(filepath.Join(stageDir, "main"), []byte(dummySHA), 0o644); err != nil {
		t.Fatalf("write staging ref: %v", err)
	}

	tracker := captureBareRefsStatTracker(mp)
	if tracker == nil || !tracker.trackable {
		t.Fatalf("expected tracker to stay trackable when refs/pebble-staging exists, got %+v", tracker)
	}
	// Mutating inside refs/pebble-staging must NOT invalidate the info/refs cache tracker.
	if err := os.WriteFile(filepath.Join(stageDir, "other"), []byte(dummySHA), 0o644); err != nil {
		t.Fatalf("write extra staging ref: %v", err)
	}
	if !tracker.isValid() {
		t.Fatalf("expected tracker to remain valid after writes inside refs/pebble-staging")
	}
}

func TestSmartHTTPInfoRefsHidesStagingRefs(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	mgr := NewMirrorManager(dir)
	mp, err := mgr.EnsureMirror(context.Background(), "alpha")
	if err != nil {
		t.Fatalf("EnsureMirror: %v", err)
	}
	// Seed a real commit in refs/heads/main and mirror it into refs/pebble-staging/s1/heads/leaked.
	initCmd := func(args ...string) string {
		t.Helper()
		out, err := runGit(context.Background(), mp, nil, nil, args...)
		if err != nil {
			t.Fatalf("git %v failed: %v (%s)", args, err, out)
		}
		return strings.TrimSpace(out)
	}
	treeSHA := initCmd("hash-object", "-t", "tree", "/dev/null")
	commitSHA := initCmd("-c", "user.name=t", "-c", "user.email=t@t", "commit-tree", treeSHA, "-m", "init")
	initCmd("update-ref", "refs/heads/main", commitSHA)
	initCmd("update-ref", "refs/pebble-staging/s1/heads/leaked", commitSHA)

	h := NewSmartHTTPHandler(SmartHTTPOptions{Mirrors: mgr, PathPrefix: "/api/git/"})
	req := httptest.NewRequest(http.MethodGet, "/api/git/alpha.git/info/refs?service=git-upload-pack", nil)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		body, _ := io.ReadAll(rec.Body)
		t.Fatalf("info/refs status=%d body=%s", rec.Code, string(body))
	}
	body := rec.Body.String()
	if !strings.Contains(body, "refs/heads/main") {
		t.Fatalf("expected refs/heads/main in info/refs, got %q", body)
	}
	if strings.Contains(body, "refs/pebble-staging") {
		t.Fatalf("expected refs/pebble-staging to be hidden from info/refs, got %q", body)
	}
}
