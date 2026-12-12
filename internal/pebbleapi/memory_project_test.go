package pebbleapi

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestMemoryClientProjectAutoScoping(t *testing.T) {
	t.Parallel()

	var (
		lastMethod string
		lastQuery  string
		lastBody   map[string]any
	)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		lastMethod = r.Method
		lastQuery = r.URL.RawQuery
		lastBody = nil
		if r.Body != nil {
			_ = json.NewDecoder(r.Body).Decode(&lastBody)
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"ok":true}`))
	}))
	defer srv.Close()

	c := NewClient(Options{
		HubURL:    srv.URL,
		BotID:     "dev",
		ProjectID: "alpha",
	})
	ctx := context.Background()

	// Default SaveMemory inside a project worker auto-scopes to project=alpha.
	if _, err := c.SaveMemory(ctx, MemorySaveRequest{Text: "Alpha uses SQLite WAL"}); err != nil {
		t.Fatalf("SaveMemory default project: %v", err)
	}
	if lastMethod != http.MethodPost || lastBody["scope"] != "project" || lastBody["projectId"] != "alpha" {
		t.Fatalf("expected auto project scope, got body=%#v", lastBody)
	}
	if _, hasBot := lastBody["botId"]; hasBot {
		t.Fatalf("project-scoped save must not send botId, got body=%#v", lastBody)
	}

	// Explicit scope="bot" overrides project default.
	if _, err := c.SaveMemory(ctx, MemorySaveRequest{Scope: "bot", Text: "Bot note"}); err != nil {
		t.Fatalf("SaveMemory explicit bot: %v", err)
	}
	if lastBody["scope"] != "bot" || lastBody["botId"] != "dev" {
		t.Fatalf("expected explicit bot scope, got body=%#v", lastBody)
	}
	if _, hasProj := lastBody["projectId"]; hasProj {
		t.Fatalf("bot-scoped save must not send projectId, got body=%#v", lastBody)
	}

	// Default SearchMemory inside a project worker passes scope=all&projectId=alpha.
	if _, err := c.SearchMemory(ctx, MemorySearchRequest{Query: "WAL"}); err != nil {
		t.Fatalf("SearchMemory default: %v", err)
	}
	if lastQuery == "" || lastMethod != http.MethodGet {
		t.Fatalf("unexpected search request: method=%s query=%s", lastMethod, lastQuery)
	}
	if want := "projectId=alpha"; !containsSubstr(lastQuery, want) || !containsSubstr(lastQuery, "scope=all") {
		t.Fatalf("expected scope=all and %s in query %q", want, lastQuery)
	}

	// ReadMemory with scope="project" defaults projectId from PEBBLE_PROJECT_ID.
	if _, err := c.ReadMemory(ctx, MemoryReadRequest{Path: "MEMORY.md", Scope: "project"}); err != nil {
		t.Fatalf("ReadMemory project: %v", err)
	}
	if !containsSubstr(lastQuery, "scope=project") || !containsSubstr(lastQuery, "projectId=alpha") {
		t.Fatalf("expected project read query, got %q", lastQuery)
	}
}

func containsSubstr(s, sub string) bool {
	return len(s) >= len(sub) && (s == sub || indexOf(s, sub) >= 0)
}

func indexOf(s, sub string) int {
	for i := 0; i+len(sub) <= len(s); i++ {
		if s[i:i+len(sub)] == sub {
			return i
		}
	}
	return -1
}
