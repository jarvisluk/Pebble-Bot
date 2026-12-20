package state

import (
	"encoding/json"
	"path/filepath"
	"testing"
)

func TestR18EncodeStringSliceJSONFastParity(t *testing.T) {
	t.Parallel()
	cases := [][]string{
		nil,
		{},
		{"bash"},
		{"bash", "read_file", "edit_file", "mcp__pebble__task_read"},
		{`quote"here`, `back\slash`, `<html>&`, "日本語ツール"},
	}
	for _, tc := range cases {
		got := encodeStringSliceJSONFast(tc)
		var want string
		if len(tc) == 0 {
			want = "[]"
		} else {
			b, err := json.Marshal(tc)
			if err != nil {
				t.Fatal(err)
			}
			want = string(b)
		}
		if got != want {
			t.Fatalf("encodeStringSliceJSONFast(%v) = %q, want %q", tc, got, want)
		}
	}
}

func TestR18PreparedInFlightAndRippleCRUD(t *testing.T) {
	t.Parallel()
	st, err := NewStore(filepath.Join(t.TempDir(), "state.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()

	run := InFlightRun{
		RunID:     "run-r18-1",
		OwnerKind: "bot",
		OwnerID:   "bot-1",
		BotID:     "bot-1",
		SessionID: "sess-1",
		Tools:     []string{"bash", "read_file"},
	}
	if err := st.UpsertInFlightRun(run); err != nil {
		t.Fatalf("UpsertInFlightRun: %v", err)
	}
	if err := st.UpdateInFlightRunProgress(run.RunID, 5, "rt-1", "hello", []string{"bash", "edit_file"}); err != nil {
		t.Fatalf("UpdateInFlightRunProgress: %v", err)
	}
	cnt, err := st.IncrementInFlightRunRecovery(run.RunID)
	if err != nil || cnt != 1 {
		t.Fatalf("IncrementInFlightRunRecovery = (%d, %v), want (1, nil)", cnt, err)
	}
	if err := st.DeleteInFlightRun(run.RunID); err != nil {
		t.Fatalf("DeleteInFlightRun: %v", err)
	}

	rpl, err := st.CreateRipple(Ripple{BotID: "bot-1", Title: "R18", Goal: "Perf"})
	if err != nil || rpl.ID == "" {
		t.Fatalf("CreateRipple = (%+v, %v)", rpl, err)
	}
	if _, err := st.MarkDeliveriesDead("bot", "bot-1"); err != nil {
		t.Fatalf("MarkDeliveriesDead: %v", err)
	}
}

func BenchmarkR18_EncodeToolsJSON_Before(b *testing.B) {
	tools := []string{"bash", "read_file", "edit_file", "batch_search", "run_checks"}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		raw, _ := json.Marshal(tools)
		_ = string(raw)
	}
}

func BenchmarkR18_EncodeToolsJSON_After(b *testing.B) {
	tools := []string{"bash", "read_file", "edit_file", "batch_search", "run_checks"}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		_ = encodeStringSliceJSONFast(tools)
	}
}

func BenchmarkR18_InFlightRunLifecycle_Before(b *testing.B) {
	st, err := NewStore(filepath.Join(b.TempDir(), "state.db"))
	if err != nil {
		b.Fatal(err)
	}
	defer st.Close()
	// Force unprepared fallback path to measure baseline SQL parsing overhead.
	st.stmtUpsertInFlightRun = nil
	st.stmtDeleteInFlightRun = nil
	run := InFlightRun{
		RunID:     "run-bench",
		OwnerKind: "bot",
		OwnerID:   "bot-1",
		BotID:     "bot-1",
		SessionID: "sess-1",
		Tools:     []string{"bash", "read_file"},
	}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if err := st.UpsertInFlightRun(run); err != nil {
			b.Fatal(err)
		}
		if err := st.DeleteInFlightRun(run.RunID); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkR18_InFlightRunLifecycle_After(b *testing.B) {
	st, err := NewStore(filepath.Join(b.TempDir(), "state.db"))
	if err != nil {
		b.Fatal(err)
	}
	defer st.Close()
	run := InFlightRun{
		RunID:     "run-bench",
		OwnerKind: "bot",
		OwnerID:   "bot-1",
		BotID:     "bot-1",
		SessionID: "sess-1",
		Tools:     []string{"bash", "read_file"},
	}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if err := st.UpsertInFlightRun(run); err != nil {
			b.Fatal(err)
		}
		if err := st.DeleteInFlightRun(run.RunID); err != nil {
			b.Fatal(err)
		}
	}
}
