package channel

import (
	"bot-hub/internal/hub"
	"context"
	"encoding/json"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

func TestHTTPProjectMirrorDigestsETagAndInvalidation(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	hubA, _, srvA, repos := setupPeerMirrorStressEnv(t, 3)

	req1, err := http.NewRequestWithContext(ctx, http.MethodGet, srvA.URL+"/api/projects/mirrors/digests", nil)
	if err != nil {
		t.Fatalf("new req1: %v", err)
	}
	req1.Header.Set("Authorization", "Bearer peer-tok")
	resp1, err := http.DefaultClient.Do(req1)
	if err != nil {
		t.Fatalf("do req1: %v", err)
	}
	defer func() { _ = resp1.Body.Close() }()
	if resp1.StatusCode != http.StatusOK {
		t.Fatalf("expected 200 OK, got %d", resp1.StatusCode)
	}
	etag1 := resp1.Header.Get("ETag")
	if etag1 == "" {
		t.Fatalf("expected non-empty ETag header on /api/projects/mirrors/digests")
	}
	var body1 struct {
		Digests map[string]string `json:"digests"`
	}
	if err := json.NewDecoder(resp1.Body).Decode(&body1); err != nil {
		t.Fatalf("decode body1: %v", err)
	}
	if len(body1.Digests) != 3 {
		t.Fatalf("expected 3 digests, got %d", len(body1.Digests))
	}

	// Second request with If-None-Match returns 304 Not Modified.
	req2, err := http.NewRequestWithContext(ctx, http.MethodGet, srvA.URL+"/api/projects/mirrors/digests", nil)
	if err != nil {
		t.Fatalf("new req2: %v", err)
	}
	req2.Header.Set("Authorization", "Bearer peer-tok")
	req2.Header.Set("If-None-Match", etag1)
	resp2, err := http.DefaultClient.Do(req2)
	if err != nil {
		t.Fatalf("do req2: %v", err)
	}
	defer func() { _ = resp2.Body.Close() }()
	if resp2.StatusCode != http.StatusNotModified {
		t.Fatalf("expected 304 Not Modified, got %d", resp2.StatusCode)
	}

	// Mutate proj-01 and push: ETag must change and If-None-Match must return 200 OK with updated digest.
	if err := os.WriteFile(filepath.Join(repos[1], "etag-delta.txt"), []byte("updated\n"), 0o644); err != nil {
		t.Fatalf("write delta: %v", err)
	}
	for _, args := range [][]string{{"add", "."}, {"-c", "user.name=Stress", "-c", "user.email=stress@example.com", "commit", "-m", "chore: etag delta"}} {
		full := append([]string{"-c", "core.hooksPath=" + os.DevNull, "-C", repos[1]}, args...)
		cmd := exec.Command("git", full...)
		if out, cerr := cmd.CombinedOutput(); cerr != nil {
			t.Fatalf("git %v: %v\n%s", args, cerr, out)
		}
	}
	if _, err := hubA.SyncProject(ctx, "proj-01", hub.ProjectSyncRequest{Direction: "push"}); err != nil {
		t.Fatalf("SyncProject push: %v", err)
	}

	req3, err := http.NewRequestWithContext(ctx, http.MethodGet, srvA.URL+"/api/projects/mirrors/digests", nil)
	if err != nil {
		t.Fatalf("new req3: %v", err)
	}
	req3.Header.Set("Authorization", "Bearer peer-tok")
	req3.Header.Set("If-None-Match", etag1)
	resp3, err := http.DefaultClient.Do(req3)
	if err != nil {
		t.Fatalf("do req3: %v", err)
	}
	defer func() { _ = resp3.Body.Close() }()
	if resp3.StatusCode != http.StatusOK {
		t.Fatalf("expected 200 OK after mirror mutation, got %d", resp3.StatusCode)
	}
	etag3 := resp3.Header.Get("ETag")
	if etag3 == "" || etag3 == etag1 {
		t.Fatalf("expected updated ETag after mutation, got %q (was %q)", etag3, etag1)
	}
	var body3 struct {
		Digests map[string]string `json:"digests"`
	}
	if err := json.NewDecoder(resp3.Body).Decode(&body3); err != nil {
		t.Fatalf("decode body3: %v", err)
	}
	if body3.Digests["proj-01"] == body1.Digests["proj-01"] {
		t.Fatalf("expected proj-01 digest to update after push")
	}
}

func TestHTTPListProjectsMirrorSummaryVsInclude(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	_, _, srvA, _ := setupPeerMirrorStressEnv(t, 2)

	// Default list strips heavy mirror.nodes / mirror.comparisons / mirror.upstream refs.
	reqSlim, err := http.NewRequestWithContext(ctx, http.MethodGet, srvA.URL+"/api/projects", nil)
	if err != nil {
		t.Fatalf("new reqSlim: %v", err)
	}
	reqSlim.Header.Set("Authorization", "Bearer peer-tok")
	respSlim, err := http.DefaultClient.Do(reqSlim)
	if err != nil {
		t.Fatalf("do reqSlim: %v", err)
	}
	defer func() { _ = respSlim.Body.Close() }()
	if respSlim.StatusCode != http.StatusOK {
		t.Fatalf("expected 200 OK for slim list, got %d", respSlim.StatusCode)
	}
	var slimPayload struct {
		Projects []struct {
			ID     string `json:"id"`
			Mirror *struct {
				Exists        bool            `json:"exists"`
				DefaultBranch string          `json:"defaultBranch"`
				Nodes         json.RawMessage `json:"nodes"`
				Comparisons   json.RawMessage `json:"comparisons"`
			} `json:"mirror"`
		} `json:"projects"`
	}
	if err := json.NewDecoder(respSlim.Body).Decode(&slimPayload); err != nil {
		t.Fatalf("decode slimPayload: %v", err)
	}
	if len(slimPayload.Projects) != 2 {
		t.Fatalf("expected 2 projects, got %d", len(slimPayload.Projects))
	}
	for _, p := range slimPayload.Projects {
		if p.Mirror == nil || !p.Mirror.Exists {
			t.Fatalf("expected slim mirror summary for %s, got %+v", p.ID, p.Mirror)
		}
		if (len(p.Mirror.Nodes) != 0 && string(p.Mirror.Nodes) != "null") || (len(p.Mirror.Comparisons) != 0 && string(p.Mirror.Comparisons) != "null") {
			t.Fatalf("expected heavy mirror fields stripped on default list for %s, got nodes=%s comparisons=%s", p.ID, string(p.Mirror.Nodes), string(p.Mirror.Comparisons))
		}
	}

	// ?include=mirror keeps full mirror object.
	reqFull, err := http.NewRequestWithContext(ctx, http.MethodGet, srvA.URL+"/api/projects?include=mirror", nil)
	if err != nil {
		t.Fatalf("new reqFull: %v", err)
	}
	reqFull.Header.Set("Authorization", "Bearer peer-tok")
	respFull, err := http.DefaultClient.Do(reqFull)
	if err != nil {
		t.Fatalf("do reqFull: %v", err)
	}
	defer func() { _ = respFull.Body.Close() }()
	if respFull.StatusCode != http.StatusOK {
		t.Fatalf("expected 200 OK for full list, got %d", respFull.StatusCode)
	}
	var fullPayload struct {
		Projects []struct {
			ID     string `json:"id"`
			Mirror *struct {
				Exists bool            `json:"exists"`
				Nodes  json.RawMessage `json:"nodes"`
			} `json:"mirror"`
		} `json:"projects"`
	}
	if err := json.NewDecoder(respFull.Body).Decode(&fullPayload); err != nil {
		t.Fatalf("decode fullPayload: %v", err)
	}
	if len(fullPayload.Projects) != 2 {
		t.Fatalf("expected 2 projects in full list, got %d", len(fullPayload.Projects))
	}
}
