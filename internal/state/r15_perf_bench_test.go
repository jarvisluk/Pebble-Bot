package state

import (
	"path/filepath"
	"regexp"
	"testing"
)

func TestR15_ExtractLegacyResetSessionID_Parity(t *testing.T) {
	t.Parallel()
	re := regexp.MustCompile(`(?:旧 Session:|previous:)\s*([^\s）)]+)`) // i18n:allow-cjk
	cases := []string{
		"",
		"Session reset (previous: ses_abc123)",
		"Session 已重置（旧 Session: ses_zh_9876）", // i18n:allow-cjk
		"Session reset previous:   ses_padded_42  extra",
		"Session reset (previous: )",
		"No match here at all",
		"previous: first_one and 旧 Session: second_one", // i18n:allow-cjk
		"旧 Session: first_cjk and previous: second_en", // i18n:allow-cjk
	}
	for _, tc := range cases {
		want := ""
		if m := re.FindStringSubmatch(tc); len(m) == 2 {
			want = m[1]
		}
		if got := extractLegacyResetSessionID(tc); got != want {
			t.Errorf("extractLegacyResetSessionID(%q) = %q, want %q", tc, got, want)
		}
	}
}

func BenchmarkR15_ExtractLegacyResetSessionID_Baseline(b *testing.B) {
	re := regexp.MustCompile(`(?:旧 Session:|previous:)\s*([^\s）)]+)`) // i18n:allow-cjk
	inputs := []string{
		"Session reset (previous: ses_abc123456789)",
		"Session 已重置（旧 Session: ses_zh_987654321）", // i18n:allow-cjk
		"Normal system notice without session id",
	}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		s := inputs[i%len(inputs)]
		if m := re.FindStringSubmatch(s); len(m) == 2 && m[1] == "" {
			b.Fatal("empty")
		}
	}
}

func BenchmarkR15_ExtractLegacyResetSessionID_Optimized(b *testing.B) {
	inputs := []string{
		"Session reset (previous: ses_abc123456789)",
		"Session 已重置（旧 Session: ses_zh_987654321）", // i18n:allow-cjk
		"Normal system notice without session id",
	}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		s := inputs[i%len(inputs)]
		_ = extractLegacyResetSessionID(s)
	}
}

func seedR15StateStore(tb testing.TB) (*Store, string) {
	tb.Helper()
	st, err := NewStore(filepath.Join(tb.TempDir(), "hub.db"))
	if err != nil {
		tb.Fatalf("NewStore: %v", err)
	}
	tb.Cleanup(func() { _ = st.Close() })
	rec, err := st.EnsureActiveSession("bot-r15", "codex", "gpt-5")
	if err != nil {
		tb.Fatalf("EnsureActiveSession: %v", err)
	}
	if err := st.UpsertHarnessBinding(HarnessBinding{
		OwnerKind:        HarnessBindingOwnerSession,
		OwnerID:          rec.ID,
		Harness:          "codex",
		RuntimeSessionID: "rt_r15_001",
		LastModel:        "gpt-5",
	}); err != nil {
		tb.Fatalf("UpsertHarnessBinding: %v", err)
	}
	return st, rec.ID
}

func BenchmarkR15_GetSessionByID_Baseline(b *testing.B) {
	st, sid := seedR15StateStore(b)
	saved := st.stmtGetSessionByID
	st.stmtGetSessionByID = nil
	defer func() { st.stmtGetSessionByID = saved }()

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if _, ok := st.GetSessionByID(sid); !ok {
			b.Fatal("session not found")
		}
	}
}

func BenchmarkR15_GetSessionByID_Optimized(b *testing.B) {
	st, sid := seedR15StateStore(b)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if _, ok := st.GetSessionByID(sid); !ok {
			b.Fatal("session not found")
		}
	}
}

func BenchmarkR15_UpsertHarnessBinding_Baseline(b *testing.B) {
	st, sid := seedR15StateStore(b)
	saved := st.stmtUpsertHarnessBinding
	st.stmtUpsertHarnessBinding = nil
	defer func() { st.stmtUpsertHarnessBinding = saved }()

	hb := HarnessBinding{
		OwnerKind:        HarnessBindingOwnerSession,
		OwnerID:          sid,
		Harness:          "codex",
		RuntimeSessionID: "rt_r15_001",
		LastModel:        "gpt-5",
	}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		hb.LastSyncedSeq = int64(i)
		if err := st.UpsertHarnessBinding(hb); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkR15_UpsertHarnessBinding_Optimized(b *testing.B) {
	st, sid := seedR15StateStore(b)
	hb := HarnessBinding{
		OwnerKind:        HarnessBindingOwnerSession,
		OwnerID:          sid,
		Harness:          "codex",
		RuntimeSessionID: "rt_r15_001",
		LastModel:        "gpt-5",
	}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		hb.LastSyncedSeq = int64(i)
		if err := st.UpsertHarnessBinding(hb); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkR15_UpsertCacheWindowProfile_Baseline(b *testing.B) {
	st, _ := seedR15StateStore(b)
	saved := st.stmtUpsertCacheWindowProfile
	st.stmtUpsertCacheWindowProfile = nil
	defer func() { st.stmtUpsertCacheWindowProfile = saved }()

	p := CacheWindowProfile{
		ProfileKey:      "codex|openai|gpt-5",
		Harness:         "codex",
		Provider:        "openai",
		Model:           "gpt-5",
		Status:          "estimated",
		EstimatedTTLSec: 300,
		Confidence:      0.9,
	}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		p.SampleCount = i + 1
		if err := st.UpsertCacheWindowProfile(p); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkR15_UpsertCacheWindowProfile_Optimized(b *testing.B) {
	st, _ := seedR15StateStore(b)
	p := CacheWindowProfile{
		ProfileKey:      "codex|openai|gpt-5",
		Harness:         "codex",
		Provider:        "openai",
		Model:           "gpt-5",
		Status:          "estimated",
		EstimatedTTLSec: 300,
		Confidence:      0.9,
	}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		p.SampleCount = i + 1
		if err := st.UpsertCacheWindowProfile(p); err != nil {
			b.Fatal(err)
		}
	}
}
