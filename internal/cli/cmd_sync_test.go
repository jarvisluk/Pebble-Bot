package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestSyncConflictsCLIListAndResolve(t *testing.T) {
	t.Parallel()
	var gotListQuery string
	var gotResolvePath string
	var gotResolveAction string

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/api/sync/conflicts":
			gotListQuery = r.URL.RawQuery
			_ = json.NewEncoder(w).Encode(map[string]any{
				"items": []map[string]any{
					{
						"conflictId":      "cf_001",
						"path":            "workspaces/ops/note.md",
						"winnerHost":      "host-b",
						"conflictHost":    "host-a",
						"remoteHost":      "host-b",
						"conflictPath":    "workspaces/ops/note.conflict-host-a.md",
						"status":          "unresolved",
						"createdAt":       "2027-01-02T10:00:00Z",
						"conflictMissing": false,
					},
					{
						"conflictId":      "cf_002",
						"path":            "workspaces/ops/gone.md",
						"winnerHost":      "host-a",
						"conflictHost":    "host-b",
						"conflictPath":    "workspaces/ops/gone.conflict-host-b.md",
						"status":          "unresolved",
						"createdAt":       "2027-01-02T10:05:00Z",
						"conflictMissing": true,
					},
				},
			})
		case r.Method == http.MethodPost && strings.HasPrefix(r.URL.Path, "/api/sync/conflicts/") && strings.HasSuffix(r.URL.Path, "/resolve"):
			gotResolvePath = r.URL.Path
			var body struct {
				Action string `json:"action"`
			}
			_ = json.NewDecoder(r.Body).Decode(&body)
			gotResolveAction = body.Action
			_ = json.NewEncoder(w).Encode(map[string]any{
				"ok": true,
				"conflict": map[string]any{
					"conflictId": "cf_001",
					"path":       "workspaces/ops/note.md",
					"status":     "resolved",
					"resolution": body.Action,
				},
			})
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	// 1. Human-readable table output.
	var out, errBuf bytes.Buffer
	code := runCommand(context.Background(), []string{"sync", "conflicts", "list", "--hub-url", srv.URL}, t.TempDir(), &out, &errBuf)
	if code != 0 {
		t.Fatalf("sync conflicts list exit=%d stderr=%s", code, errBuf.String())
	}
	table := out.String()
	for _, want := range []string{"ID", "cf_001", "workspaces/ops/note.md", "host-b", "host-a", "cf_002", "MISSING"} {
		if !strings.Contains(table, want) {
			t.Fatalf("expected %q in table output:\n%s", want, table)
		}
	}

	// 2. JSON output with --all --diff.
	out.Reset()
	errBuf.Reset()
	code = runCommand(context.Background(), []string{"sync", "conflicts", "list", "--all", "--diff", "--json", "--hub-url", srv.URL}, t.TempDir(), &out, &errBuf)
	if code != 0 {
		t.Fatalf("sync conflicts list --json exit=%d stderr=%s", code, errBuf.String())
	}
	if !strings.Contains(gotListQuery, "all=1") || !strings.Contains(gotListQuery, "diff=1") {
		t.Fatalf("unexpected list query: %q", gotListQuery)
	}
	if !strings.Contains(out.String(), `"conflictId": "cf_001"`) {
		t.Fatalf("unexpected json output:\n%s", out.String())
	}

	// 3. Resolve with positional <id> BEFORE --action flag.
	out.Reset()
	errBuf.Reset()
	code = runCommand(context.Background(), []string{"sync", "conflicts", "resolve", "cf_001", "--action", "keep_local", "--hub-url", srv.URL}, t.TempDir(), &out, &errBuf)
	if code != 0 {
		t.Fatalf("sync conflicts resolve exit=%d stderr=%s", code, errBuf.String())
	}
	if gotResolvePath != "/api/sync/conflicts/cf_001/resolve" || gotResolveAction != "keep_local" {
		t.Fatalf("resolve req path=%q action=%q", gotResolvePath, gotResolveAction)
	}
	if !strings.Contains(out.String(), "Resolved cf_001 (keep_local)") {
		t.Fatalf("unexpected resolve output: %q", out.String())
	}

	// 4. Resolve with --json and keep_conflict.
	out.Reset()
	errBuf.Reset()
	code = runCommand(context.Background(), []string{"sync", "conflicts", "resolve", "--action", "keep_conflict", "--json", "--hub-url", srv.URL, "cf_001"}, t.TempDir(), &out, &errBuf)
	if code != 0 {
		t.Fatalf("sync conflicts resolve --json exit=%d stderr=%s", code, errBuf.String())
	}
	if gotResolveAction != "keep_conflict" || !strings.Contains(out.String(), `"ok": true`) {
		t.Fatalf("unexpected resolve json output: action=%q out=%s", gotResolveAction, out.String())
	}

	// 5. Validation errors: missing action / invalid action / missing id.
	for _, bad := range [][]string{
		{"sync"},
		{"sync", "conflicts"},
		{"sync", "conflicts", "resolve", "cf_001"},
		{"sync", "conflicts", "resolve", "cf_001", "--action", "bogus"},
		{"sync", "conflicts", "resolve", "--action", "keep_both"},
	} {
		out.Reset()
		errBuf.Reset()
		if code := runCommand(context.Background(), bad, t.TempDir(), &out, &errBuf); code == 0 {
			t.Fatalf("expected non-zero exit for %v", bad)
		}
	}
}
