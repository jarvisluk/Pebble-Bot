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
	t.Parallel()
	ctx, mgr := context.Background(), NewMirrorManagerFromStateDir(t.TempDir())
	mirrorPath, err := mgr.EnsureMirror(ctx, "alpha")
	tbMust(t, err)
	hookMarker, hooksDir := filepath.Join(t.TempDir(), "hook-ran"), filepath.Join(mirrorPath, "hooks")
	_ = os.MkdirAll(hooksDir, 0o755)
	_ = os.WriteFile(filepath.Join(hooksDir, "pre-receive"), []byte("#!/bin/sh\ntouch "+hookMarker+"\nexit 1\n"), 0o755)
	_ = os.WriteFile(filepath.Join(hooksDir, "post-receive"), []byte("#!/bin/sh\ntouch "+hookMarker+"\n"), 0o755)
	type pushEvent struct {
		projectID, nodeID string
		updates           []RefUpdate
	}
	var mu sync.Mutex
	var events []pushEvent
	handler := NewSmartHTTPHandler(SmartHTTPOptions{
		Mirrors: mgr, PathPrefix: "/api/git/",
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
	repoURL, repoA := srv.URL+"/api/git/alpha.git", initTestRepo(t, map[string]string{"main.go": "package main\n"})
	pushRes, err := PushNodeRefs(ctx, PushOptions{Dir: repoA, NodeID: "node-a", RemoteURL: repoURL, BearerToken: "tok-node-a"})
	tbFailIf(t, err != nil, "node-a push failed: %v", err)
	tbFailIf(t, !pushRes.Pushed, "expected Pushed=true, got %+v", pushRes)
	if _, statErr := os.Stat(hookMarker); !os.IsNotExist(statErr) {
		t.Fatal("CRITICAL: mirror hook executed despite core.hooksPath=/dev/null")
	}
	mu.Lock()
	tbFailIf(t, len(events) != 1 || events[0].projectID != "alpha" || events[0].nodeID != "node-a" || len(events[0].updates) != 1 || events[0].updates[0].Ref != "refs/nodes/node-a/heads/main", "unexpected OnPush events: %+v", events)
	mu.Unlock()
	cfgA, _ := os.ReadFile(filepath.Join(repoA, ".git", "config"))
	tbFailIf(t, strings.Contains(string(cfgA), "tok-node-a"), "CRITICAL: bearer token leaked into local .git/config:\n%s", string(cfgA))
	attackTargets := []string{"+refs/heads/main:refs/nodes/node-b/heads/main", "+refs/heads/main:refs/heads/main", "+refs/heads/main:refs/tags/v1", "+refs/heads/main:refs/upstream/heads/main", "+refs/heads/main:refs/UPSTREAM/heads/main"}
	for _, refspec := range attackTargets {
		authEnv, _ := prepareGitAuth(gitAuthConfig{BearerToken: "tok-node-a"})
		_, err := runGit(ctx, repoA, authEnv.extraEnv, authEnv.secrets, "push", DefaultRemoteName, refspec)
		authEnv.cleanup()
		tbErrIf(t, err == nil, "SECURITY FAILURE: node-a push to %q unexpectedly succeeded!", refspec)
	}
	authAdmin, _ := prepareGitAuth(gitAuthConfig{BearerToken: "tok-admin"})
	_, adminUpErr := runGit(ctx, repoA, authAdmin.extraEnv, authAdmin.secrets, "push", DefaultRemoteName, "+refs/heads/main:refs/upstream/heads/main")
	authAdmin.cleanup()
	tbFailNowIf(t, adminUpErr == nil, "SECURITY FAILURE: admin push to refs/upstream/heads/main unexpectedly succeeded")
	repoB := filepath.Join(t.TempDir(), "repoB")
	testRunGit(t, "", "clone", repoA, repoB)
	writeAndCommit(t, repoB, "b.txt", "b\n", "b commit")
	tbMustf(t, tbDrop1(PushNodeRefs(ctx, PushOptions{Dir: repoB, NodeID: "node-b", RemoteURL: repoURL, BearerToken: "tok-node-b"})), "node-b push failed: %v")
	authA, _ := prepareGitAuth(gitAuthConfig{BearerToken: "tok-node-a"})
	_, delErr := runGit(ctx, repoA, authA.extraEnv, authA.secrets, "push", DefaultRemoteName, ":refs/nodes/node-b/heads/main")
	authA.cleanup()
	tbFailNowIf(t, delErr == nil, "SECURITY FAILURE: node-a deleted node-b ref!")
	if _, err := runGitReadOnly(ctx, mirrorPath, "show-ref", "--verify", "refs/nodes/node-b/heads/main"); err != nil {
		t.Fatal("node-b ref disappeared after rejected delete attempt")
	}
	tbMustf(t, tbDrop1(FetchNodeRefs(ctx, FetchOptions{Dir: repoA, SelfNodeID: "node-a", RemoteURL: repoURL, BearerToken: "tok-readonly"})), "read-only fetch failed: %v")
	tbFailNowIf(t, tbDrop1(PushNodeRefs(ctx, PushOptions{Dir: repoA, NodeID: "node-a", RemoteURL: repoURL, BearerToken: "tok-readonly"})) == nil, "read-only token push must be rejected")
	for _, badPath := range []string{"/api/git/alpha.git/config", "/api/git/alpha.git/HEAD", "/api/git/..%2Falpha.git/info/refs?service=git-upload-pack", "/api/git/alpha.git/info/refs?service=git-evil-pack"} {
		req, _ := http.NewRequest(http.MethodGet, srv.URL+badPath, nil)
		req.Header.Set("Authorization", "Bearer tok-admin")
		resp := tbVal(http.DefaultClient.Do(req))(t)
		_ = resp.Body.Close()
		tbErrIf(t, resp.StatusCode == http.StatusOK, "GET %s returned 200, expected rejection", badPath)
	}
}
func TestSmartHTTPOversizedBodyAndGzipBombGuard(t *testing.T) {
	t.Parallel()
	ctx, mgr := context.Background(), NewMirrorManagerFromStateDir(t.TempDir())
	tbMust(t, tbDrop1(mgr.EnsureMirror(ctx, "tiny")))
	h := NewSmartHTTPHandler(SmartHTTPOptions{Mirrors: mgr, PathPrefix: "/api/git/", MaxBodyBytes: 128})
	srv := httptest.NewServer(h)
	t.Cleanup(srv.Close)
	resp := tbVal(http.Post(srv.URL+"/api/git/tiny.git/git-receive-pack", "application/x-git-receive-pack-request", bytes.NewReader(bytes.Repeat([]byte("A"), 256))))(t)
	_ = resp.Body.Close()
	tbErrIf(t, resp.StatusCode != http.StatusRequestEntityTooLarge, "raw oversize status = %d, want 413", resp.StatusCode)
	var gzBuf bytes.Buffer
	gzw := gzip.NewWriter(&gzBuf)
	_, _ = gzw.Write(bytes.Repeat([]byte("0"), 4096))
	_ = gzw.Close()
	req, _ := http.NewRequest(http.MethodPost, srv.URL+"/api/git/tiny.git/git-receive-pack", bytes.NewReader(gzBuf.Bytes()))
	req.Header.Set("Content-Encoding", "gzip")
	req.Header.Set("Content-Type", "application/x-git-receive-pack-request")
	resp2 := tbVal(http.DefaultClient.Do(req))(t)
	_ = resp2.Body.Close()
	tbErrIf(t, resp2.StatusCode != http.StatusRequestEntityTooLarge, "gzip bomb status = %d, want 413", resp2.StatusCode)
}
func TestSmartHTTPProtocolV2Advertisement(t *testing.T) {
	t.Parallel()
	ctx, mgr := context.Background(), NewMirrorManagerFromStateDir(t.TempDir())
	tbMust(t, tbDrop1(mgr.EnsureMirror(ctx, "proto2")))
	h := NewSmartHTTPHandler(SmartHTTPOptions{Mirrors: mgr, PathPrefix: "/api/git/"})
	srv := httptest.NewServer(h)
	t.Cleanup(srv.Close)
	req, _ := http.NewRequest(http.MethodGet, srv.URL+"/api/git/proto2.git/info/refs?service=git-upload-pack", nil)
	req.Header.Set("Git-Protocol", "version=2")
	resp := tbVal(http.DefaultClient.Do(req))(t)
	defer resp.Body.Close()
	var body bytes.Buffer
	_, _ = body.ReadFrom(resp.Body)
	tbLazyF(t, resp.StatusCode != http.StatusOK, "status = %d, body = %s", func() []any { return []any{resp.StatusCode, body.String()} })
	tbLazyErrF(t, !strings.Contains(body.String(), "version 2"), "expected Git Smart HTTP v2 advertisement containing 'version 2', got:\n%q", func() []any { return []any{body.String()} })
}
func TestSmartHTTPAtomicMixedPushRejectionAndConcurrentPushes(t *testing.T) {
	t.Parallel()
	ctx, mgr := context.Background(), NewMirrorManagerFromStateDir(t.TempDir())
	mirrorPath := tbVal(mgr.EnsureMirror(ctx, "conc"))(t)
	h := NewSmartHTTPHandler(SmartHTTPOptions{
		Mirrors: mgr, PathPrefix: "/api/git/",
		Authorize: func(r *http.Request, projectID, service string) (SmartHTTPAuth, error) {
			nodeID := strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")
			return SmartHTTPAuth{AuthorizedNodeID: nodeID, RefNamespace: DefaultRefNamespace, AllowWrite: true}, nil
		},
	})
	srv := httptest.NewServer(h)
	t.Cleanup(srv.Close)
	relayURL, repoA, repoB := srv.URL+"/api/git/conc.git", initTestRepo(t, map[string]string{"f.txt": "base\n"}), filepath.Join(t.TempDir(), "repoB")
	testRunGit(t, "", "clone", repoA, repoB)
	tbMust(t, EnsureSyncRemote(ctx, repoA, DefaultRemoteName, relayURL))
	authA, _ := prepareGitAuth(gitAuthConfig{BearerToken: "node-a"})
	_, mixedErr := runGit(ctx, repoA, authA.extraEnv, authA.secrets, "push", DefaultRemoteName, "+refs/heads/main:refs/nodes/node-a/heads/main", "+refs/heads/main:refs/nodes/node-b/heads/main")
	authA.cleanup()
	tbFailNowIf(t, mixedErr == nil, "mixed allowed+forbidden push must be rejected")
	tbGotEq(t, testRunGit(t, mirrorPath, "for-each-ref", "--format=%(refname)"), "", "atomic rejection violated; mirror contains refs:\n%s")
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
		tbFailIf(t, e != nil, "concurrent op failed: %v", e)
	}
	if st := tbVal(mgr.InspectMirror(ctx, "conc"))(t); len(st.Nodes) != 2 {
		t.Fatalf("expected 2 nodes after concurrent pushes, got %d", len(st.Nodes))
	}
}
func TestSmartHTTPOnPushCallbackNoDeadlockAndStrictPktLine(t *testing.T) {
	t.Parallel()
	ctx, mgr := context.Background(), NewMirrorManagerFromStateDir(t.TempDir())
	tbMust(t, tbDrop1(mgr.EnsureMirror(ctx, "dl")))
	var callbackDone bool
	h := NewSmartHTTPHandler(SmartHTTPOptions{
		Mirrors: mgr, PathPrefix: "/api/git/",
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
	tbMustf(t, tbDrop1(PushNodeRefs(ctx, PushOptions{Dir: repo, NodeID: "node-a", RemoteURL: srv.URL + "/api/git/dl.git"})), "push with MirrorManager-calling OnPush failed: %v")
	tbFailNowIf(t, !callbackDone, "OnPush callback did not run")
	resp := tbVal(http.Post(srv.URL+"/api/git/dl.git/git-receive-pack", "application/x-git-receive-pack-request", nil))(t)
	_ = resp.Body.Close()
	tbErrIf(t, resp.StatusCode != http.StatusBadRequest, "empty receive-pack status = %d, want 400", resp.StatusCode)
	resp2 := tbVal(http.Post(srv.URL+"/api/git/dl.git/git-receive-pack", "application/x-git-receive-pack-request", strings.NewReader("+040"+strings.Repeat("a", 60))))(t)
	_ = resp2.Body.Close()
	tbErrIf(t, resp2.StatusCode != http.StatusBadRequest, "+040 pkt-line status = %d, want 400", resp2.StatusCode)
	req, _ := http.NewRequest(http.MethodPost, srv.URL+"/api/git/dl.git/git-upload-pack", bytes.NewReader(nil))
	req.ContentLength = maxUploadPackBodyBytes + 1
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	tbErrIf(t, rec.Code != http.StatusRequestEntityTooLarge, "oversized upload-pack status = %d, want 413", rec.Code)
}
