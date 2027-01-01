package state

import (
	"fmt"
	"path/filepath"
	"testing"
	"time"
)

func TestRecordQuotaAlertDispatchAndDailyCount(t *testing.T) {
	t.Parallel()

	store, err := NewStore(filepath.Join(t.TempDir(), "sessions.json"))
	if err != nil {
		t.Fatalf("NewStore: %v", err)
	}
	defer store.Close()

	day1 := time.Date(2027, 1, 1, 0, 0, 0, 0, time.UTC)
	day2 := day1.Add(24 * time.Hour)

	// 1. Pre-upgrade legacy row in quota_alert_state (before any dispatch rows exist).
	if err := store.UpsertQuotaAlertState(QuotaAlertState{
		AccountKey: "acct:codex:id:1111",
		HarnessID:  "codex",
		BucketID:   "codex-primary-5h",
		WarnSentAt: formatFixedUTC(day1.Add(1 * time.Hour)),
		UpdatedAt:  formatFixedUTC(day1.Add(1 * time.Hour)),
	}); err != nil {
		t.Fatalf("UpsertQuotaAlertState legacy: %v", err)
	}
	if cnt, err := store.CountQuotaAlertsSentSince(day1.Format(time.RFC3339)); err != nil || cnt != 1 {
		t.Fatalf("expected legacy count=1 with RFC3339 midnight boundary, got cnt=%d err=%v", cnt, err)
	}

	// 2. Record 10 dispatches for the SAME bucket on day1 (with mixed explicit & empty dispatch keys).
	for i := 0; i < 10; i++ {
		sentAt := day1.Add(2*time.Hour + time.Duration(i*10)*time.Minute)
		key := fmt.Sprintf("acct:codex:id:1111:codex-primary-5h:c%d:reset", i)
		if i == 9 {
			key = "" // exercise empty-key unique fallback
		}
		rec := QuotaAlertDispatch{
			DispatchKey: key,
			AccountKey:  "acct:codex:id:1111",
			HarnessID:   "codex",
			BucketID:    "codex-primary-5h",
			Kind:        "quota_reset",
			SentAt:      sentAt.Format(time.RFC3339), // exercise RFC3339 -> FixedWidthUTC normalization
		}
		if err := store.RecordQuotaAlertDispatch(rec); err != nil {
			t.Fatalf("RecordQuotaAlertDispatch %d: %v", i, err)
		}
		if key != "" {
			// Idempotent replay for explicit key must not increment count.
			if err := store.RecordQuotaAlertDispatch(rec); err != nil {
				t.Fatalf("RecordQuotaAlertDispatch replay %d: %v", i, err)
			}
		}
	}

	// 1 legacy marker (< minDispatchAt) + 10 actual dispatches = 11.
	if cnt, err := store.CountQuotaAlertsSentSince(formatFixedUTC(day1)); err != nil || cnt != 11 {
		t.Fatalf("expected day1 count=11 (1 legacy + 10 dispatches), got cnt=%d err=%v", cnt, err)
	}
	// Passing plain RFC3339 midnight must yield the exact same count.
	if cnt, err := store.CountQuotaAlertsSentSince(day1.Format(time.RFC3339)); err != nil || cnt != 11 {
		t.Fatalf("expected day1 count=11 with RFC3339 since, got cnt=%d err=%v", cnt, err)
	}

	// 3. Updating quota_alert_state with newer timestamps (>= minDispatchAt) must NOT double-count.
	if err := store.UpsertQuotaAlertState(QuotaAlertState{
		AccountKey:  "acct:codex:id:1111",
		HarnessID:   "codex",
		BucketID:    "codex-primary-5h",
		WarnSentAt:  formatFixedUTC(day1.Add(1 * time.Hour)),
		ResetSentAt: formatFixedUTC(day1.Add(5 * time.Hour)),
		UpdatedAt:   formatFixedUTC(day1.Add(5 * time.Hour)),
	}); err != nil {
		t.Fatalf("UpsertQuotaAlertState post-dispatch: %v", err)
	}
	if cnt, err := store.CountQuotaAlertsSentSince(formatFixedUTC(day1)); err != nil || cnt != 11 {
		t.Fatalf("expected day1 count unchanged at 11, got cnt=%d err=%v", cnt, err)
	}

	// 4. Crossing into day2 resets count to 0; new dispatch on day2 counts as 1.
	if cnt, err := store.CountQuotaAlertsSentSince(formatFixedUTC(day2)); err != nil || cnt != 0 {
		t.Fatalf("expected day2 count=0 before dispatches, got cnt=%d err=%v", cnt, err)
	}
	if err := store.RecordQuotaAlertDispatch(QuotaAlertDispatch{
		DispatchKey: "acct:codex:id:1111:codex-primary-5h:day2:reset",
		AccountKey:  "acct:codex:id:1111",
		HarnessID:   "codex",
		BucketID:    "codex-primary-5h",
		Kind:        "quota_reset",
		SentAt:      formatFixedUTC(day2.Add(5 * time.Minute)),
	}); err != nil {
		t.Fatalf("RecordQuotaAlertDispatch day2: %v", err)
	}
	if cnt, err := store.CountQuotaAlertsSentSince(formatFixedUTC(day2)); err != nil || cnt != 1 {
		t.Fatalf("expected day2 count=1, got cnt=%d err=%v", cnt, err)
	}

	// 5. Dispatches older than 30 days are pruned when a newer dispatch arrives.
	day40 := day1.Add(40 * 24 * time.Hour)
	if err := store.RecordQuotaAlertDispatch(QuotaAlertDispatch{
		DispatchKey: "acct:codex:id:1111:codex-primary-5h:day40:reset",
		AccountKey:  "acct:codex:id:1111",
		HarnessID:   "codex",
		BucketID:    "codex-primary-5h",
		Kind:        "quota_reset",
		SentAt:      formatFixedUTC(day40.Add(time.Minute)),
	}); err != nil {
		t.Fatalf("RecordQuotaAlertDispatch day40: %v", err)
	}
	var remaining int
	if err := store.reader().QueryRow(`SELECT COUNT(*) FROM quota_alert_dispatches`).Scan(&remaining); err != nil {
		t.Fatalf("count remaining dispatches: %v", err)
	}
	if remaining != 1 {
		t.Fatalf("expected old dispatches (>30d) pruned leaving 1 row, got %d", remaining)
	}
}
