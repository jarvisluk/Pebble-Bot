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
	var lastMethod, lastQuery string
	var lastBody map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		lastMethod, lastQuery, lastBody = r.Method, r.URL.RawQuery, nil
		tbIf(r.Body != nil, func() { _ = json.NewDecoder(r.Body).Decode(&lastBody) })
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"ok":true}`))
	}))
	defer srv.Close()
	c, ctx := NewClient(Options{HubURL: srv.URL, BotID: "dev", ProjectID: "alpha"}), context.Background()
	tbMustf(t, tbDrop1(c.SaveMemory(ctx, MemorySaveRequest{Text: "Alpha uses SQLite WAL"})), "SaveMemory default project: %v")
	tbFailIf(t, lastMethod != http.MethodPost || lastBody["scope"] != "project" || lastBody["projectId"] != "alpha", "expected auto project scope, got body=%#v", lastBody)
	if _, hasBot := lastBody["botId"]; hasBot {
		t.Fatalf("project-scoped save must not send botId, got body=%#v", lastBody)
	}
	tbMustf(t, tbDrop1(c.SaveMemory(ctx, MemorySaveRequest{Scope: "bot", Text: "Bot note"})), "SaveMemory explicit bot: %v")
	tbFailIf(t, lastBody["scope"] != "bot" || lastBody["botId"] != "dev", "expected explicit bot scope, got body=%#v", lastBody)
	if _, hasProj := lastBody["projectId"]; hasProj {
		t.Fatalf("bot-scoped save must not send projectId, got body=%#v", lastBody)
	}
	tbMustf(t, tbDrop1(c.SearchMemory(ctx, MemorySearchRequest{Query: "WAL"})), "SearchMemory default: %v")
	tbFailIf(t, lastQuery == "" || lastMethod != http.MethodGet, "unexpected search request: method=%s query=%s", lastMethod, lastQuery)
	if want := "projectId=alpha"; !containsSubstr(lastQuery, want) || !containsSubstr(lastQuery, "scope=all") {
		t.Fatalf("expected scope=all and %s in query %q", want, lastQuery)
	}
	tbMustf(t, tbDrop1(c.ReadMemory(ctx, MemoryReadRequest{Path: "MEMORY.md", Scope: "project"})), "ReadMemory project: %v")
	tbFailIf(t, !containsSubstr(lastQuery, "scope=project") || !containsSubstr(lastQuery, "projectId=alpha"), "expected project read query, got %q", lastQuery)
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
