package browser

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func BenchmarkR6ListSessions(b *testing.B) {
	stateDir := b.TempDir()
	dir := sessionStoreDir(stateDir)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		b.Fatal(err)
	}
	now := time.Now().UnixMilli()
	pid := os.Getpid()
	for i := 0; i < 15; i++ {
		st := SessionState{
			Session:   fmt.Sprintf("sess-%02d", i),
			PID:       pid,
			Owned:     false,
			UpdatedAt: now,
			Refs: map[string]RefEntry{
				"@e1": {Ref: "@e1", Role: "button", Name: "Submit", BackendDOMNodeID: 10},
				"@e2": {Ref: "@e2", Role: "textbox", Name: "Email", BackendDOMNodeID: 11},
			},
		}
		raw, _ := json.Marshal(st)
		if err := os.WriteFile(filepath.Join(dir, st.Session+".json"), raw, 0o600); err != nil {
			b.Fatal(err)
		}
	}
	b.ResetTimer()
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		sessions, err := ListSessions(stateDir)
		if err != nil || len(sessions) != 15 {
			b.Fatalf("ListSessions failed: len=%d err=%v", len(sessions), err)
		}
	}
}

func BenchmarkR6SessionFileActivityForPID(b *testing.B) {
	dir := b.TempDir()
	path := filepath.Join(dir, "default.json")
	refs := make(map[string]RefEntry, 300)
	for i := 0; i < 300; i++ {
		k := fmt.Sprintf("@e%d", i)
		refs[k] = RefEntry{Ref: k, Role: "link", Name: fmt.Sprintf("Navigation link item %d", i), BackendDOMNodeID: int64(i + 100)}
	}
	st := SessionState{
		Session:   "default",
		PID:       os.Getpid(),
		UpdatedAt: time.Now().UnixMilli(),
		Refs:      refs,
	}
	raw, _ := json.Marshal(st)
	if err := os.WriteFile(path, raw, 0o600); err != nil {
		b.Fatal(err)
	}
	pid := os.Getpid()
	b.ResetTimer()
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		ts, ok := sessionFileActivityForPID(path, pid)
		if !ok || ts.IsZero() {
			b.Fatal("expected valid activity")
		}
	}
}

func BenchmarkR6SessionFilePath(b *testing.B) {
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		p := sessionFilePath("/tmp/state", "bot-alpha-1")
		if p == "" {
			b.Fatal("empty path")
		}
	}
}

func TestR6SessionFilePathAndActivityCache(t *testing.T) {
	t.Parallel()
	if got, want := filepath.Base(sessionFilePath("/tmp/s", "bot alpha/1")), "bot_alpha_1.json"; got != want {
		t.Fatalf("got %q want %q", got, want)
	}
	if got, want := filepath.Base(sessionFilePath("/tmp/s", "bot-alpha_1.2")), "bot-alpha_1.2.json"; got != want {
		t.Fatalf("got %q want %q", got, want)
	}
	path := filepath.Join(t.TempDir(), "s.json")
	pid := os.Getpid()
	ts1 := time.Now().Add(-5 * time.Minute).UnixMilli()
	raw1, _ := json.Marshal(SessionState{Session: "s", PID: pid, UpdatedAt: ts1})
	if err := os.WriteFile(path, raw1, 0o600); err != nil {
		t.Fatal(err)
	}
	if _, ok := sessionFileActivityForPID(path, pid); !ok {
		t.Fatal("expected valid activity for current pid")
	}
	if _, ok := sessionFileActivityForPID(path, pid+99999); ok {
		t.Fatal("expected mismatch for different pid")
	}
	// Update file with different size so cache refreshes immediately.
	ts2 := time.Now().Add(time.Minute).UnixMilli()
	raw2, _ := json.Marshal(SessionState{Session: "s-updated", PID: pid, UpdatedAt: ts2})
	if err := os.WriteFile(path, raw2, 0o600); err != nil {
		t.Fatal(err)
	}
	gotTS, ok := sessionFileActivityForPID(path, pid)
	if !ok || gotTS.UnixMilli() < ts2 {
		t.Fatalf("expected refreshed activity >= %d, got %d ok=%v", ts2, gotTS.UnixMilli(), ok)
	}
}
