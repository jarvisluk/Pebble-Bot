package project

import (
	"bytes"
	"compress/gzip"
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
)

func TestSmartHTTPv2PushFetchAndNamespaceIsolation(t *testing.T) {
	ctx := context.Background()
	mgr := NewMirrorManagerFromStateDir(t.TempDir())
	mirrorPath, err := mgr.EnsureMirror(ctx, "alpha")
	if err != nil {
		t.Fatal(err)
	}

	hookMarker := filepath.Join(t.TempDir(), "hook-ran")
	hooksDir := filepath.Join(mirrorPath, "hooks")
	_ = os.MkdirAll(hooksDir, 0o755)
	_ = os.WriteFile(filepath.Join(hooksDir, "pre-receive"), []byte("#!/bin/sh\ntouch "+hookMarker+"\nexit 1\n"), 0o755)
	_ = os.WriteFile(filepath.Join(hooksDir, "post-receive"), []byte("#!/bin/sh\ntouch "+hookMarker+"\n"), 0o755)

	type pushEvent struct {
		projectID string
		nodeID    string
		updates   []RefUpdate
	}
	var (
		mu     sync.Mutex
		events []pushEvent
	)

	handler := NewSmartHTTPHandler(SmartHTTPOptions{
		Mirrors:    mgr,
		PathPrefix: "/api/git/",
		Authorize: func(r *http.Request, projectID, service string) (SmartHTTPAuth, error) {
			tok := strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")
			switch tok {
			case "tok-node-a":
				return SmartHTTPAuth{AuthorizedNodeID: "node-a", RefNamespace: DefaultRefNamespace, AllowWrite: true}, nil
			case "tok-node-b":
				return SmartHTTPAuth{AuthorizedNodeID: "node-b", RefNamespace: DefaultRefNamespace, AllowWrite: true}, nil
			case "tok-readonly":
				return SmartHTTPAuth{AuthorizedNodeID: "node-a", RefNamespace: DefaultRefNamespace, AllowWrite: false}, nil
			case "tok-admin":
				return SmartHTTPAuth{AuthorizedNodeID: "", RefNamespace: DefaultRefNamespace, AllowWrite: true}, nil
			default:
				return SmartHTTPAuth{}, newError(ErrCodeWriteForbidden, "unauthorized token", ErrWriteForbidden)
			}
		},
		OnPush: func(projectID, nodeID string, updatedRefs []RefUpdate) {
			mu.Lock()
			events = append(events, pushEvent{projectID: projectID, nodeID: nodeID, updates: updatedRefs})
			mu.Unlock()
		},
	})

	srv := httptest.NewServer(handler)
	t.Cleanup(srv.Close)
	repoURL := srv.URL + "/api/git/alpha.git"

	repoA := initTestRepo(t, map[string]string{"main.go": "package main\n"})
	pushRes, err := PushNodeRefs(ctx, PushOptions{
		Dir:         repoA,
		NodeID:      "node-a",
		RemoteURL:   repoURL,
		BearerToken: "tok-node-a",
	})
	if err != nil {
		t.Fatalf("node-a push failed: %v", err)
	}
	if !pushRes.Pushed {
		t.Fatalf("expected Pushed=true, got %+v", pushRes)
	}

	if _, statErr := os.Stat(hookMarker); !os.IsNotExist(statErr) {
		t.Fatal("CRITICAL: mirror hook executed despite core.hooksPath=/dev/null")
	}

	mu.Lock()
	if len(events) != 1 || events[0].projectID != "alpha" || events[0].nodeID != "node-a" || len(events[0].updates) != 1 || events[0].updates[0].Ref != "refs/nodes/node-a/heads/main" {
		t.Fatalf("unexpected OnPush events: %+v", events)
	}
	mu.Unlock()

	cfgA, _ := os.ReadFile(filepath.Join(repoA, ".git", "config"))
	if strings.Contains(string(cfgA), "tok-node-a") {
		t.Fatalf("CRITICAL: bearer token leaked into local .git/config:\n%s", string(cfgA))
	}

	attackTargets := []string{
		"+refs/heads/main:refs/nodes/node-b/heads/main",
		"+refs/heads/main:refs/heads/main",
		"+refs/heads/main:refs/tags/v1",
		"+refs/heads/main:refs/upstream/heads/main",
		"+refs/heads/main:refs/UPSTREAM/heads/main",
	}
	for _, refspec := range attackTargets {
		authEnv, _ := prepareGitAuth(gitAuthConfig{BearerToken: "tok-node-a"})
		_, err := runGit(ctx, repoA, authEnv.extraEnv, authEnv.secrets, "push", DefaultRemoteName, refspec)
		authEnv.cleanup()
		if err == nil {
			t.Errorf("SECURITY FAILURE: node-a push to %q unexpectedly succeeded!", refspec)
		}
	}

	authAdmin, _ := prepareGitAuth(gitAuthConfig{BearerToken: "tok-admin"})
	_, adminUpErr := runGit(ctx, repoA, authAdmin.extraEnv, authAdmin.secrets, "push", DefaultRemoteName, "+refs/heads/main:refs/upstream/heads/main")
	authAdmin.cleanup()
	if adminUpErr == nil {
		t.Fatal("SECURITY FAILURE: admin push to refs/upstream/heads/main unexpectedly succeeded")
	}

	repoB := filepath.Join(t.TempDir(), "repoB")
	testRunGit(t, "", "clone", repoA, repoB)
	writeAndCommit(t, repoB, "b.txt", "b\n", "b commit")
	if _, err := PushNodeRefs(ctx, PushOptions{
		Dir:         repoB,
		NodeID:      "node-b",
		RemoteURL:   repoURL,
		BearerToken: "tok-node-b",
	}); err != nil {
		t.Fatalf("node-b push failed: %v", err)
	}

	authA, _ := prepareGitAuth(gitAuthConfig{BearerToken: "tok-node-a"})
	_, delErr := runGit(ctx, repoA, authA.extraEnv, authA.secrets, "push", DefaultRemoteName, ":refs/nodes/node-b/heads/main")
	authA.cleanup()
	if delErr == nil {
		t.Fatal("SECURITY FAILURE: node-a deleted node-b ref!")
	}
	if _, err := runGitReadOnly(ctx, mirrorPath, "show-ref", "--verify", "refs/nodes/node-b/heads/main"); err != nil {
		t.Fatal("node-b ref disappeared after rejected delete attempt")
	}

	if _, err := FetchNodeRefs(ctx, FetchOptions{
		Dir:         repoA,
		SelfNodeID:  "node-a",
		RemoteURL:   repoURL,
		BearerToken: "tok-readonly",
	}); err != nil {
		t.Fatalf("read-only fetch failed: %v", err)
	}
	if _, err := PushNodeRefs(ctx, PushOptions{
		Dir:         repoA,
		NodeID:      "node-a",
		RemoteURL:   repoURL,
		BearerToken: "tok-readonly",
	}); err == nil {
		t.Fatal("read-only token push must be rejected")
	}

	for _, badPath := range []string{
		"/api/git/alpha.git/config",
		"/api/git/alpha.git/HEAD",
		"/api/git/..%2Falpha.git/info/refs?service=git-upload-pack",
		"/api/git/alpha.git/info/refs?service=git-evil-pack",
	} {
		req, _ := http.NewRequest(http.MethodGet, srv.URL+badPath, nil)
		req.Header.Set("Authorization", "Bearer tok-admin")
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		_ = resp.Body.Close()
		if resp.StatusCode == http.StatusOK {
			t.Errorf("GET %s returned 200, expected rejection", badPath)
		}
	}
}

func TestSmartHTTPOversizedBodyAndGzipBombGuard(t *testing.T) {
	ctx := context.Background()
	mgr := NewMirrorManagerFromStateDir(t.TempDir())
	if _, err := mgr.EnsureMirror(ctx, "tiny"); err != nil {
		t.Fatal(err)
	}

	h := NewSmartHTTPHandler(SmartHTTPOptions{
		Mirrors:      mgr,
		PathPrefix:   "/api/git/",
		MaxBodyBytes: 128,
	})
	srv := httptest.NewServer(h)
	t.Cleanup(srv.Close)

	resp, err := http.Post(srv.URL+"/api/git/tiny.git/git-receive-pack", "application/x-git-receive-pack-request", bytes.NewReader(bytes.Repeat([]byte("A"), 256)))
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusRequestEntityTooLarge {
		t.Errorf("raw oversize status = %d, want 413", resp.StatusCode)
	}

	var gzBuf bytes.Buffer
	gzw := gzip.NewWriter(&gzBuf)
	_, _ = gzw.Write(bytes.Repeat([]byte("0"), 4096))
	_ = gzw.Close()

	req, _ := http.NewRequest(http.MethodPost, srv.URL+"/api/git/tiny.git/git-receive-pack", bytes.NewReader(gzBuf.Bytes()))
	req.Header.Set("Content-Encoding", "gzip")
	req.Header.Set("Content-Type", "application/x-git-receive-pack-request")
	resp2, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	_ = resp2.Body.Close()
	if resp2.StatusCode != http.StatusRequestEntityTooLarge {
		t.Errorf("gzip bomb status = %d, want 413", resp2.StatusCode)
	}
}

func TestSmartHTTPProtocolV2Advertisement(t *testing.T) {
	ctx := context.Background()
	mgr := NewMirrorManagerFromStateDir(t.TempDir())
	if _, err := mgr.EnsureMirror(ctx, "proto2"); err != nil {
		t.Fatal(err)
	}

	h := NewSmartHTTPHandler(SmartHTTPOptions{Mirrors: mgr, PathPrefix: "/api/git/"})
	srv := httptest.NewServer(h)
	t.Cleanup(srv.Close)

	req, _ := http.NewRequest(http.MethodGet, srv.URL+"/api/git/proto2.git/info/refs?service=git-upload-pack", nil)
	req.Header.Set("Git-Protocol", "version=2")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	var body bytes.Buffer
	_, _ = body.ReadFrom(resp.Body)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status = %d, body = %s", resp.StatusCode, body.String())
	}
	if !strings.Contains(body.String(), "version 2") {
		t.Errorf("expected Git Smart HTTP v2 advertisement containing 'version 2', got:\n%q", body.String())
	}
}

func TestSmartHTTPAtomicMixedPushRejectionAndConcurrentPushes(t *testing.T) {
	ctx := context.Background()
	mgr := NewMirrorManagerFromStateDir(t.TempDir())
	mirrorPath, err := mgr.EnsureMirror(ctx, "conc")
	if err != nil {
		t.Fatal(err)
	}

	h := NewSmartHTTPHandler(SmartHTTPOptions{
		Mirrors:    mgr,
		PathPrefix: "/api/git/",
		Authorize: func(r *http.Request, projectID, service string) (SmartHTTPAuth, error) {
			nodeID := strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")
			return SmartHTTPAuth{AuthorizedNodeID: nodeID, RefNamespace: DefaultRefNamespace, AllowWrite: true}, nil
		},
	})
	srv := httptest.NewServer(h)
	t.Cleanup(srv.Close)
	relayURL := srv.URL + "/api/git/conc.git"

	repoA := initTestRepo(t, map[string]string{"f.txt": "base\n"})
	repoB := filepath.Join(t.TempDir(), "repoB")
	testRunGit(t, "", "clone", repoA, repoB)

	if err := EnsureSyncRemote(ctx, repoA, DefaultRemoteName, relayURL); err != nil {
		t.Fatal(err)
	}
	authA, _ := prepareGitAuth(gitAuthConfig{BearerToken: "node-a"})
	_, mixedErr := runGit(ctx, repoA, authA.extraEnv, authA.secrets, "push", DefaultRemoteName,
		"+refs/heads/main:refs/nodes/node-a/heads/main",
		"+refs/heads/main:refs/nodes/node-b/heads/main",
	)
	authA.cleanup()
	if mixedErr == nil {
		t.Fatal("mixed allowed+forbidden push must be rejected")
	}
	if refs := testRunGit(t, mirrorPath, "for-each-ref", "--format=%(refname)"); refs != "" {
		t.Fatalf("atomic rejection violated; mirror contains refs:\n%s", refs)
	}

	writeAndCommit(t, repoA, "a.txt", "a1\n", "a1")
	writeAndCommit(t, repoB, "b.txt", "b1\n", "b1")

	var wg sync.WaitGroup
	errCh := make(chan error, 3)

	wg.Add(3)
	go func() {
		defer wg.Done()
		_, e := PushNodeRefs(ctx, PushOptions{Dir: repoA, NodeID: "node-a", RemoteURL: relayURL, BearerToken: "node-a"})
		errCh <- e
	}()
	go func() {
		defer wg.Done()
		_, e := PushNodeRefs(ctx, PushOptions{Dir: repoB, NodeID: "node-b", RemoteURL: relayURL, BearerToken: "node-b"})
		errCh <- e
	}()
	go func() {
		defer wg.Done()
		_, e := mgr.InspectMirror(ctx, "conc")
		errCh <- e
	}()
	wg.Wait()
	close(errCh)
	for e := range errCh {
		if e != nil {
			t.Fatalf("concurrent op failed: %v", e)
		}
	}

	st, err := mgr.InspectMirror(ctx, "conc")
	if err != nil {
		t.Fatal(err)
	}
	if len(st.Nodes) != 2 {
		t.Fatalf("expected 2 nodes after concurrent pushes, got %d", len(st.Nodes))
	}
}

func TestSmartHTTPOnPushCallbackNoDeadlockAndStrictPktLine(t *testing.T) {
	ctx := context.Background()
	mgr := NewMirrorManagerFromStateDir(t.TempDir())
	if _, err := mgr.EnsureMirror(ctx, "dl"); err != nil {
		t.Fatal(err)
	}

	var callbackDone bool
	h := NewSmartHTTPHandler(SmartHTTPOptions{
		Mirrors:    mgr,
		PathPrefix: "/api/git/",
		OnPush: func(projectID, nodeID string, updatedRefs []RefUpdate) {
			if _, err := mgr.EnsureMirror(ctx, projectID); err != nil {
				t.Errorf("EnsureMirror inside OnPush failed: %v", err)
			}
			if _, err := mgr.InspectMirror(ctx, projectID); err != nil {
				t.Errorf("InspectMirror inside OnPush failed: %v", err)
			}
			callbackDone = true
		},
	})
	srv := httptest.NewServer(h)
	t.Cleanup(srv.Close)

	repo := initTestRepo(t, map[string]string{"a.txt": "1\n"})
	if _, err := PushNodeRefs(ctx, PushOptions{
		Dir:       repo,
		NodeID:    "node-a",
		RemoteURL: srv.URL + "/api/git/dl.git",
	}); err != nil {
		t.Fatalf("push with MirrorManager-calling OnPush failed: %v", err)
	}
	if !callbackDone {
		t.Fatal("OnPush callback did not run")
	}

	resp, err := http.Post(srv.URL+"/api/git/dl.git/git-receive-pack", "application/x-git-receive-pack-request", nil)
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusBadRequest {
		t.Errorf("empty receive-pack status = %d, want 400", resp.StatusCode)
	}

	resp2, err := http.Post(srv.URL+"/api/git/dl.git/git-receive-pack", "application/x-git-receive-pack-request", strings.NewReader("+040"+strings.Repeat("a", 60)))
	if err != nil {
		t.Fatal(err)
	}
	_ = resp2.Body.Close()
	if resp2.StatusCode != http.StatusBadRequest {
		t.Errorf("+040 pkt-line status = %d, want 400", resp2.StatusCode)
	}

	req, _ := http.NewRequest(http.MethodPost, srv.URL+"/api/git/dl.git/git-upload-pack", bytes.NewReader(nil))
	req.ContentLength = maxUploadPackBodyBytes + 1
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusRequestEntityTooLarge {
		t.Errorf("oversized upload-pack status = %d, want 413", rec.Code)
	}
}
