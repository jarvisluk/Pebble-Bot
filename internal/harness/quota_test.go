package harness

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestQueryAgyQuotaParsingCacheAndCooldown(t *testing.T) {
	InvalidateQuotaCache()
	origLook := lookPathFunc
	origExec := quotaExecFunc
	origNow := quotaNowFunc
	defer func() {
		lookPathFunc = origLook
		quotaExecFunc = origExec
		quotaNowFunc = origNow
		InvalidateQuotaCache()
	}()

	now := time.Date(2026, 12, 17, 12, 0, 0, 0, time.UTC)
	quotaNowFunc = func() time.Time { return now }

	lookPathFunc = func(bin string) (string, error) {
		if bin == "agy" {
			return "/usr/local/bin/agy", nil
		}
		return "", os.ErrNotExist
	}

	var calls atomic.Int32
	quotaExecFunc = func(ctx context.Context, bin string, args ...string) (int, []byte, []byte, error) {
		calls.Add(1)
		payload := `{
			"status":"SUCCESS",
			"command":{
				"name":"usage",
				"data":{
					"groups":[
						{
							"name":"Gemini Models",
							"description":"Models within this group: Gemini 4 Neon",
							"buckets":[
								{"id":"gemini-weekly","name":"Weekly Limit Remaining","window":"weekly","remaining_fraction":0.02,"reset_time":"2026-12-18T16:15:41Z"},
								{"id":"gemini-5h","name":"Five Hour Limit Remaining","window":"5h","remaining_fraction":1,"reset_time":"2026-12-17T16:38:52Z"}
							]
						},
						{
							"name":"Claude and GPT models",
							"buckets":[
								{"id":"3p-5h","name":"Five Hour Limit Remaining","window":"5h","disabled":true,"remaining_fraction":1},
								{"id":"3p-omitted","name":"Omitted Fraction","window":"weekly"}
							]
						}
					]
				}
			}
		}`
		return 0, []byte(payload), nil, nil
	}

	q := QueryHarnessQuota(context.Background(), "agy", "Antigravity CLI", true)
	if q.Status != "ok" || q.Source != "agy_cli" {
		t.Fatalf("unexpected agy quota: %+v", q)
	}
	if len(q.Groups) != 2 || len(q.Groups[0].Buckets) != 2 || len(q.Groups[1].Buckets) != 2 {
		t.Fatalf("unexpected groups: %+v", q.Groups)
	}
	if q.Groups[0].Buckets[0].RemainingPercent == nil || *q.Groups[0].Buckets[0].RemainingPercent != 2.0 {
		t.Fatalf("expected 2%% remaining, got %+v", q.Groups[0].Buckets[0].RemainingPercent)
	}
	if !q.Groups[1].Buckets[0].Disabled || q.Groups[1].Buckets[0].RemainingPercent != nil {
		t.Fatalf("expected disabled bucket without remaining percent, got %+v", q.Groups[1].Buckets[0])
	}
	if q.Groups[1].Buckets[1].RemainingPercent != nil {
		t.Fatalf("expected omitted remaining_fraction to remain nil, got %+v", q.Groups[1].Buckets[1].RemainingPercent)
	}

	// Second call within TTL hits cache
	now = now.Add(10 * time.Second)
	q2 := QueryHarnessQuota(context.Background(), "agy", "Antigravity CLI", false)
	if !q2.Cached || calls.Load() != 1 {
		t.Fatalf("expected cached response on second call, cached=%v calls=%d", q2.Cached, calls.Load())
	}

	// Force refresh within 30s cooldown floor MUST still return cached result without hitting agy CLI
	q3 := QueryHarnessQuota(context.Background(), "agy", "Antigravity CLI", true)
	if !q3.Cached || calls.Load() != 1 {
		t.Fatalf("expected cooldown floor to block forceRefresh within 30s, cached=%v calls=%d", q3.Cached, calls.Load())
	}

	// After 31s, forceRefresh is allowed
	now = now.Add(25 * time.Second)
	q4 := QueryHarnessQuota(context.Background(), "agy", "Antigravity CLI", true)
	if q4.Cached || calls.Load() != 2 {
		t.Fatalf("expected forceRefresh after 30s cooldown to execute, cached=%v calls=%d", q4.Cached, calls.Load())
	}
}

func TestQueryAgy403CircuitBreakerAndAPIKey(t *testing.T) {
	InvalidateQuotaCache()
	origLook := lookPathFunc
	origExec := quotaExecFunc
	origNow := quotaNowFunc
	defer func() {
		lookPathFunc = origLook
		quotaExecFunc = origExec
		quotaNowFunc = origNow
		InvalidateQuotaCache()
	}()

	now := time.Date(2026, 12, 17, 12, 0, 0, 0, time.UTC)
	quotaNowFunc = func() time.Time { return now }

	lookPathFunc = func(bin string) (string, error) {
		if bin == "agy" {
			return "/usr/local/bin/agy", nil
		}
		return "", os.ErrNotExist
	}

	var calls atomic.Int32
	quotaExecFunc = func(ctx context.Context, bin string, args ...string) (int, []byte, []byte, error) {
		calls.Add(1)
		return 1, nil, []byte("HTTP 403: This service has been disabled in this account for violation of Terms of Service."), errors.New("exit status 1")
	}

	q := QueryHarnessQuota(context.Background(), "agy", "Antigravity CLI", true)
	if q.Status != "error" || q.ErrorCode != "account_restricted" {
		t.Fatalf("expected account_restricted error, got %+v", q)
	}

	// Even after 60s (> 30s cooldown) with forceRefresh=true, circuit breaker MUST prevent retries for 15m
	now = now.Add(60 * time.Second)
	q2 := QueryHarnessQuota(context.Background(), "agy", "Antigravity CLI", true)
	if !q2.Cached || calls.Load() != 1 {
		t.Fatalf("expected 403 circuit breaker to block retry, cached=%v calls=%d", q2.Cached, calls.Load())
	}

	// GEMINI_API_KEY exit code 2 should map cleanly to api_key
	InvalidateQuotaCache()
	t.Setenv("GEMINI_API_KEY", "AIza-test")
	quotaExecFunc = func(ctx context.Context, bin string, args ...string) (int, []byte, []byte, error) {
		return 2, nil, []byte("The agy usage command isn't available when you sign in with a Gemini API key."), errors.New("exit status 2")
	}
	qAPI := QueryHarnessQuota(context.Background(), "agy", "Antigravity CLI", true)
	if qAPI.Status != "api_key" || qAPI.ErrorCode != "api_key_metered" {
		t.Fatalf("expected api_key for GEMINI_API_KEY, got %+v", qAPI)
	}
}

func TestQueryCodexQuotaParsing(t *testing.T) {
	InvalidateQuotaCache()
	origLook := lookPathFunc
	origRPC := quotaCodexRPCFn
	origAuth := runAuthCheckFunc
	defer func() {
		lookPathFunc = origLook
		quotaCodexRPCFn = origRPC
		runAuthCheckFunc = origAuth
		InvalidateQuotaCache()
	}()
	t.Setenv("OPENAI_API_KEY", "")
	tmpHome := t.TempDir()
	t.Setenv("CODEX_HOME", tmpHome)
	_ = os.WriteFile(filepath.Join(tmpHome, "auth.json"), []byte(`{"tokens":{"access_token":"x"}}`), 0600)

	lookPathFunc = func(bin string) (string, error) {
		if bin == "codex" {
			return "/usr/local/bin/codex", nil
		}
		return "", os.ErrNotExist
	}
	bal := "$12.50"
	quotaCodexRPCFn = func(ctx context.Context, binPath string) (*codexRateLimitsResult, error) {
		return &codexRateLimitsResult{
			OrdinaryUsageAllowed: true,
			RateLimits: &codexRateLimitEntry{
				LimitID:   "codex",
				PlanType:  "pro",
				Primary:   &codexRateLimitWindow{UsedPercent: 25, WindowDurationMins: 300, ResetsAt: 1798309742},
				Secondary: &codexRateLimitWindow{UsedPercent: 40, WindowDurationMins: 10080, ResetsAt: 1798909742},
				Credits: &struct {
					HasCredits bool    `json:"hasCredits"`
					Unlimited  bool    `json:"unlimited"`
					Balance    *string `json:"balance"`
				}{HasCredits: true, Balance: &bal},
			},
		}, nil
	}

	q := QueryHarnessQuota(context.Background(), "codex", "Codex", true)
	if q.Status != "ok" || q.Plan != "pro" || q.Source != "codex_app_server" {
		t.Fatalf("unexpected codex quota: %+v", q)
	}
	if len(q.Groups) != 1 || len(q.Groups[0].Buckets) != 2 {
		t.Fatalf("unexpected codex groups: %+v", q.Groups)
	}
	if *q.Groups[0].Buckets[0].RemainingPercent != 75.0 || q.Groups[0].Buckets[0].Window != "5h" {
		t.Fatalf("unexpected primary bucket: %+v", q.Groups[0].Buckets[0])
	}
	if *q.Groups[0].Buckets[1].RemainingPercent != 60.0 || q.Groups[0].Buckets[1].Window != "weekly" {
		t.Fatalf("unexpected secondary bucket: %+v", q.Groups[0].Buckets[1])
	}
	if q.Credits == nil || q.Credits.Balance == nil || *q.Credits.Balance != 12.5 {
		t.Fatalf("unexpected credits: %+v", q.Credits)
	}
}

func TestQueryClaudePassiveStreamAndFallbacks(t *testing.T) {
	InvalidateQuotaCache()
	origLook := lookPathFunc
	origAuth := runAuthCheckFunc
	defer func() {
		lookPathFunc = origLook
		runAuthCheckFunc = origAuth
		InvalidateQuotaCache()
	}()

	lookPathFunc = func(bin string) (string, error) {
		if bin == "claude" {
			return "/usr/local/bin/claude", nil
		}
		return "", os.ErrNotExist
	}
	runAuthCheckFunc = func(ctx context.Context, bin string, args ...string) (int, string, error) {
		return 0, `{"loggedIn":true}`, nil
	}
	t.Setenv("ANTHROPIC_API_KEY", "")

	// Without passive stream observation, Claude never harvests OAuth tokens and reports unsupported cleanly.
	qIdle := QueryHarnessQuota(context.Background(), "claude", "Claude Code", true)
	if qIdle.Status != "unsupported" || qIdle.ErrorCode != "quota_unsupported" {
		t.Fatalf("expected unsupported without passive observation, got %+v", qIdle)
	}

	// Even when ANTHROPIC_API_KEY is set or auth is missing, Claude without passive observation reports unsupported cleanly.
	InvalidateQuotaCache()
	t.Setenv("ANTHROPIC_API_KEY", "sk-ant-test")
	qAPI := QueryHarnessQuota(context.Background(), "claude", "Claude Code", true)
	if qAPI.Status != "unsupported" || qAPI.ErrorCode != "quota_unsupported" {
		t.Fatalf("expected unsupported without passive observation, got %+v", qAPI)
	}

	// Passive rate_limit_event from official claude -p --output-format stream-json
	InvalidateQuotaCache()
	t.Setenv("ANTHROPIC_API_KEY", "")
	recordClaudeRateLimitEvent(json.RawMessage(`{
		"unifiedWindows": {
			"five_hour": {"utilization": 0.30, "resetsAt": "2026-12-17T22:00:00Z"},
			"seven_day": {"utilization": 0.155, "resetsAt": "2026-12-24T00:00:00Z"}
		}
	}`))
	qPassive := QueryHarnessQuota(context.Background(), "claude", "Claude Code", true)
	if qPassive.Status != "ok" || qPassive.Source != "claude_stream_passive" || len(qPassive.Groups) != 1 || len(qPassive.Groups[0].Buckets) != 2 {
		t.Fatalf("unexpected passive claude quota: %+v", qPassive)
	}
	if *qPassive.Groups[0].Buckets[0].RemainingPercent != 70.0 {
		t.Fatalf("expected 70%% remaining, got %+v", qPassive.Groups[0].Buckets[0].RemainingPercent)
	}
}

func TestQueryGrokManagementAPIAndPiUnsupported(t *testing.T) {
	InvalidateQuotaCache()
	origLook := lookPathFunc
	origBase := xaiManagementBase
	origClient := quotaHTTPClient
	origExec := quotaExecFunc
	defer func() {
		lookPathFunc = origLook
		xaiManagementBase = origBase
		quotaHTTPClient = origClient
		quotaExecFunc = origExec
		InvalidateQuotaCache()
	}()

	lookPathFunc = func(bin string) (string, error) {
		if bin == "grok" || bin == "pi" {
			return "/usr/local/bin/" + bin, nil
		}
		return "", os.ErrNotExist
	}
	quotaExecFunc = func(ctx context.Context, bin string, args ...string) (int, []byte, []byte, error) {
		t.Fatalf("unexpected CLI exec for %s %v", bin, args)
		return 1, nil, nil, nil
	}

	// Pi must strictly return unsupported and never read auth.json or call Anthropic OAuth
	qPi := QueryHarnessQuota(context.Background(), "pi", "Pi", true)
	if qPi.Status != "unsupported" || qPi.ErrorCode != "quota_unsupported" {
		t.Fatalf("expected pi unsupported, got %+v", qPi)
	}

	// Grok official Management API when XAI_MANAGEMENT_KEY + XAI_TEAM_ID are configured
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/billing/teams/team-123/prepaid/balance" || r.Header.Get("Authorization") != "Bearer mgmt-key" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"total": map[string]any{"val": "2550"},
		})
	}))
	defer srv.Close()
	xaiManagementBase = srv.URL
	quotaHTTPClient = srv.Client()
	t.Setenv("XAI_MANAGEMENT_KEY", "mgmt-key")
	t.Setenv("XAI_TEAM_ID", "team-123")

	qGrok := QueryHarnessQuota(context.Background(), "grok", "Grok CLI", true)
	if qGrok.Status != "ok" || qGrok.Source != "xai_management_api" || qGrok.Credits == nil || *qGrok.Credits.Balance != 25.5 {
		t.Fatalf("unexpected grok management API quota: %+v", qGrok)
	}
}

func TestQueryDshBalanceAndSingleflightRace(t *testing.T) {
	InvalidateQuotaCache()
	origLook := lookPathFunc
	origURL := deepseekBalURL
	origClient := quotaHTTPClient
	defer func() {
		lookPathFunc = origLook
		deepseekBalURL = origURL
		quotaHTTPClient = origClient
		InvalidateQuotaCache()
	}()

	lookPathFunc = func(bin string) (string, error) {
		if bin == "dsh" {
			return "/usr/local/bin/dsh", nil
		}
		return "", os.ErrNotExist
	}
	var hits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		_ = json.NewEncoder(w).Encode(map[string]any{
			"is_available": true,
			"balance_infos": []map[string]any{
				{"currency": "CNY", "total_balance": "42.80"},
			},
		})
	}))
	defer srv.Close()
	deepseekBalURL = srv.URL
	quotaHTTPClient = srv.Client()
	t.Setenv("DEEPSEEK_API_KEY", "sk-ds-test")

	var wg sync.WaitGroup
	for range 6 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			q := QueryHarnessQuota(context.Background(), "dsh", "DeepSeek Harness", false)
			if q.Status != "ok" || q.Credits == nil || q.Credits.Currency != "CNY" || *q.Credits.Balance != 42.8 {
				t.Errorf("unexpected dsh quota: %+v", q)
			}
		}()
	}
	wg.Wait()
	if hits.Load() != 1 {
		t.Fatalf("expected singleflight to coalesce into 1 HTTP call, got %d", hits.Load())
	}
}

func TestQuotaDiskPersistenceAndStaleWhileRevalidate(t *testing.T) {
	InvalidateQuotaCache()
	origLook := lookPathFunc
	origExec := quotaExecFunc
	origNow := quotaNowFunc
	origDisk := quotaCacheDiskPathFunc
	defer func() {
		lookPathFunc = origLook
		quotaExecFunc = origExec
		quotaNowFunc = origNow
		quotaCacheDiskPathFunc = origDisk
		InvalidateQuotaCache()
	}()

	diskFile := t.TempDir() + "/quota-cache.json"
	quotaCacheDiskPathFunc = func() string { return diskFile }

	now := time.Date(2026, 12, 18, 0, 0, 0, 0, time.UTC)
	var nowMu sync.Mutex
	quotaNowFunc = func() time.Time {
		nowMu.Lock()
		defer nowMu.Unlock()
		return now
	}

	lookPathFunc = func(bin string) (string, error) {
		if bin == "agy" {
			return "/usr/local/bin/agy", nil
		}
		return "", os.ErrNotExist
	}
	var calls atomic.Int32
	bgDone := make(chan struct{}, 2)
	quotaExecFunc = func(ctx context.Context, bin string, args ...string) (int, []byte, []byte, error) {
		n := calls.Add(1)
		frac := 0.8
		if n >= 2 {
			frac = 0.5
			select {
			case bgDone <- struct{}{}:
			default:
			}
		}
		payload, _ := json.Marshal(map[string]any{
			"status": "SUCCESS",
			"command": map[string]any{
				"name": "usage",
				"data": map[string]any{
					"groups": []map[string]any{{
						"name": "Gemini",
						"buckets": []map[string]any{{
							"id": "g-5h", "name": "5-Hour", "window": "5h",
							"remaining_fraction": frac,
						}},
					}},
				},
			},
		})
		return 0, payload, nil, nil
	}

	// 1. Cold query fetches live and persists to disk.
	q1 := QueryHarnessQuota(context.Background(), "agy", "Antigravity CLI", false)
	if q1.Status != "ok" || q1.Cached || calls.Load() != 1 || *q1.Groups[0].Buckets[0].RemainingPercent != 80 {
		t.Fatalf("unexpected cold quota: %+v calls=%d", q1, calls.Load())
	}

	// 2. Simulate daemon restart (clear memory cache only) and advance past TTL:
	//    non-forced query should return stale disk snapshot immediately AND revalidate in background.
	InvalidateQuotaCache()
	nowMu.Lock()
	now = now.Add(quotaCacheTTL + 10*time.Second)
	nowMu.Unlock()

	q2 := QueryHarnessQuota(context.Background(), "agy", "Antigravity CLI", false)
	if q2.Status != "ok" || !q2.Cached || *q2.Groups[0].Buckets[0].RemainingPercent != 80 {
		t.Fatalf("expected immediate stale disk snapshot, got %+v", q2)
	}

	select {
	case <-bgDone:
	case <-time.After(2 * time.Second):
		t.Fatalf("expected background SWR refresh to run")
	}

	// Wait for both the in-memory cache swap and the subsequent async disk write
	// to finish before returning so t.TempDir() cleanup never races writeQuotaDiskFile.
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		q3 := QueryHarnessQuota(context.Background(), "agy", "Antigravity CLI", false)
		if q3.Status == "ok" && *q3.Groups[0].Buckets[0].RemainingPercent == 50 {
			if raw, err := os.ReadFile(diskFile); err == nil {
				var persisted quotaDiskFile
				if json.Unmarshal(raw, &persisted) == nil {
					if entry, ok := persisted.Entries["agy"]; ok &&
						len(entry.Quota.Groups) > 0 &&
						len(entry.Quota.Groups[0].Buckets) > 0 &&
						entry.Quota.Groups[0].Buckets[0].RemainingPercent != nil &&
						*entry.Quota.Groups[0].Buckets[0].RemainingPercent == 50 {
						return
					}
				}
			}
		}
		time.Sleep(10 * time.Millisecond) // archcheck:allow bounded polling for background SWR cache swap
	}
	t.Fatalf("expected refreshed 50%% quota in cache and disk file after background SWR")
}

func TestAccountRestrictedAgyEligibilityBeforeAuthError(t *testing.T) {
	InvalidateQuotaCache()
	origLook := lookPathFunc
	origExec := quotaExecFunc
	defer func() {
		lookPathFunc = origLook
		quotaExecFunc = origExec
		InvalidateQuotaCache()
	}()

	for _, msg := range []string{
		"Run /logout to sign in with another account.",
		"PERMISSION_DENIED: account cannot use this service",
		"Account eligibility check failed",
	} {
		if !isAccountRestrictedText(msg) {
			t.Fatalf("expected isAccountRestrictedText(%q) == true", msg)
		}
	}

	lookPathFunc = func(bin string) (string, error) {
		if bin == "agy" {
			return "/usr/local/bin/agy", nil
		}
		return "", os.ErrNotExist
	}
	quotaExecFunc = func(ctx context.Context, bin string, args ...string) (int, []byte, []byte, error) {
		return 1, nil, []byte("PERMISSION_DENIED: account eligibility error. Run /logout to sign in with another account."), errors.New("exit status 1")
	}

	q := QueryHarnessQuota(context.Background(), "agy", "Antigravity CLI", true)
	if q.Status != "error" || q.ErrorCode != "account_restricted" {
		t.Fatalf("expected account_restricted (not needs_login) for agy eligibility refusal, got %+v", q)
	}
}

func TestQuotaHistoryPersistenceRolloverAndAccount(t *testing.T) {
	InvalidateQuotaCache()
	origLook := lookPathFunc
	origRPC := quotaCodexRPCFn
	origNow := quotaNowFunc
	origHistPath := quotaHistoryDiskPathFunc
	defer func() {
		lookPathFunc = origLook
		quotaCodexRPCFn = origRPC
		quotaNowFunc = origNow
		quotaHistoryDiskPathFunc = origHistPath
		InvalidateQuotaCache()
	}()

	histFile := filepath.Join(t.TempDir(), "quota-history.json")
	quotaHistoryDiskPathFunc = func() string { return histFile }

	tmpHome := t.TempDir()
	t.Setenv("OPENAI_API_KEY", "")
	t.Setenv("CODEX_HOME", tmpHome)
	_ = os.WriteFile(filepath.Join(tmpHome, "auth.json"), []byte(`{"tokens":{"access_token":"x"}}`), 0600)

	lookPathFunc = func(bin string) (string, error) {
		if bin == "codex" {
			return "/usr/local/bin/codex", nil
		}
		return "", os.ErrNotExist
	}

	now := time.Date(2026, 12, 18, 10, 0, 0, 0, time.UTC)
	quotaNowFunc = func() time.Time { return now }

	reset1 := time.Date(2026, 12, 18, 15, 0, 0, 0, time.UTC).Unix()
	used := 20.0
	quotaCodexRPCFn = func(ctx context.Context, binPath string) (*codexRateLimitsResult, error) {
		return &codexRateLimitsResult{
			Account: "jarvis@example.com",
			RateLimits: &codexRateLimitEntry{
				LimitID:  "codex",
				PlanType: "pro",
				Primary:  &codexRateLimitWindow{UsedPercent: used, WindowDurationMins: 300, ResetsAt: reset1},
			},
		}, nil
	}

	q1 := QueryHarnessQuota(context.Background(), "codex", "Codex", true)
	if q1.Account != "jarvis@example.com" {
		t.Fatalf("expected account jarvis@example.com, got %q", q1.Account)
	}
	b1 := q1.Groups[0].Buckets[0]
	if b1.WindowMinutes != 300 {
		t.Fatalf("expected windowMinutes=300, got %d", b1.WindowMinutes)
	}
	if len(b1.History) != 1 || b1.History[0].RemainingPercent != 80 {
		t.Fatalf("expected 1 history point at 80%%, got %+v", b1.History)
	}

	// Advance time + drop remaining -> appends second point and persists to disk.
	now = now.Add(45 * time.Minute)
	used = 45.0
	q2 := QueryHarnessQuota(context.Background(), "codex", "Codex", true)
	b2 := q2.Groups[0].Buckets[0]
	if len(b2.History) != 2 || b2.History[1].RemainingPercent != 55 {
		t.Fatalf("expected 2 history points (80 -> 55), got %+v", b2.History)
	}

	// Cycle rollover (resetAt shifts by 5h) -> resets history cleanly.
	now = now.Add(5 * time.Hour)
	reset1 = time.Date(2026, 12, 18, 20, 0, 0, 0, time.UTC).Unix()
	used = 5.0
	q3 := QueryHarnessQuota(context.Background(), "codex", "Codex", true)
	b3 := q3.Groups[0].Buckets[0]
	if len(b3.History) != 1 || b3.History[0].RemainingPercent != 95 {
		t.Fatalf("expected rolled-over history with 1 point at 95%%, got %+v", b3.History)
	}
}

func TestQuotaHistoryResetToEmptyResetAtAndUpwardJumpSanitization(t *testing.T) {
	InvalidateQuotaCache()
	origLook := lookPathFunc
	origExec := quotaExecFunc
	origNow := quotaNowFunc
	origHistPath := quotaHistoryDiskPathFunc
	origCachePath := quotaCacheDiskPathFunc
	defer func() {
		lookPathFunc = origLook
		quotaExecFunc = origExec
		quotaNowFunc = origNow
		quotaHistoryDiskPathFunc = origHistPath
		quotaCacheDiskPathFunc = origCachePath
		InvalidateQuotaCache()
	}()

	tmpDir := t.TempDir()
	histFile := filepath.Join(tmpDir, "quota-history.json")
	cacheFile := filepath.Join(tmpDir, "quota-cache.json")
	quotaHistoryDiskPathFunc = func() string { return histFile }
	quotaCacheDiskPathFunc = func() string { return cacheFile }

	lookPathFunc = func(bin string) (string, error) {
		if bin == "agy" {
			return "/usr/local/bin/agy", nil
		}
		return "", os.ErrNotExist
	}

	// Reproduce exact real-world bug:
	// 1) Cycle 1 depleted to 0% with reset_time = 2026-12-19T01:00:20Z.
	// 2) After reset_time passed, agy reports remaining_fraction = 1 (100%) and omits reset_time.
	// Pre-populate dirty on-disk history & cache containing the 0% -> 100% V-dip to verify auto-healing too.
	dirtyHist := `{
		"version": 1,
		"series": {
			"agy|Claude and GPT models|3p-weekly": {
				"resetAt": "2026-12-19T01:00:20Z",
				"windowMinutes": 10080,
				"points": [
					{"ts": "2026-12-18T13:05:12Z", "remainingPercent": 0},
					{"ts": "2026-12-18T16:19:31Z", "remainingPercent": 0},
					{"ts": "2026-12-19T04:20:53Z", "remainingPercent": 100}
				]
			}
		}
	}`
	if err := os.WriteFile(histFile, []byte(dirtyHist), 0o600); err != nil {
		t.Fatal(err)
	}

	now := time.Date(2026, 12, 21, 7, 39, 24, 0, time.UTC)
	quotaNowFunc = func() time.Time { return now }

	resetTime := ""
	frac := 1.0
	quotaExecFunc = func(ctx context.Context, bin string, args ...string) (int, []byte, []byte, error) {
		bucket := map[string]any{
			"id":                 "3p-weekly",
			"name":               "Weekly Limit Remaining",
			"window":             "weekly",
			"remaining_fraction": frac,
		}
		if resetTime != "" {
			bucket["reset_time"] = resetTime
		}
		payload, _ := json.Marshal(map[string]any{
			"status": "SUCCESS",
			"command": map[string]any{
				"name": "usage",
				"data": map[string]any{
					"groups": []map[string]any{{
						"name":    "Claude and GPT models",
						"buckets": []map[string]any{bucket},
					}},
				},
			},
		})
		return 0, payload, nil, nil
	}

	q := QueryHarnessQuota(context.Background(), "agy", "Antigravity CLI", true)
	if q.Status != "ok" || len(q.Groups) != 1 || len(q.Groups[0].Buckets) != 1 {
		t.Fatalf("unexpected agy quota: %+v", q)
	}
	b := q.Groups[0].Buckets[0]
	for _, pt := range b.History {
		if pt.RemainingPercent < 99.9 {
			t.Fatalf("expected all pre-reset 0%% points to be pruned after reset to 100%%, got history=%+v", b.History)
		}
	}
	if len(b.History) != 2 || b.History[0].Timestamp != "2026-12-19T04:20:53Z" || b.History[1].Timestamp != "2026-12-21T07:39:24Z" {
		t.Fatalf("expected post-reset 100%% points only, got %+v", b.History)
	}

	// Verify expired series.ResetAt was cleared on disk.
	rawDisk, err := os.ReadFile(histFile)
	if err != nil {
		t.Fatal(err)
	}
	var parsedDisk quotaHistoryDiskFile
	if err := json.Unmarshal(rawDisk, &parsedDisk); err != nil {
		t.Fatal(err)
	}
	if gotReset := parsedDisk.Series["agy|Claude and GPT models|3p-weekly"].ResetAt; gotReset != "" {
		t.Fatalf("expected expired series.ResetAt to clear to empty string, got %q", gotReset)
	}

	// Now start a new 7-day rolling cycle 1 hour later (usage drops to 92%, new reset_time = now + 7d).
	// Points recorded BEFORE the new cycleStart (including earlier idle 100% points and any point 2m before cycleStart)
	// MUST be strictly excluded (no -5m pre-cycle leak).
	now = now.Add(1 * time.Hour)
	frac = 0.92
	resetTime = now.Add(7 * 24 * time.Hour).UTC().Format(time.RFC3339)
	qActive := QueryHarnessQuota(context.Background(), "agy", "Antigravity CLI", true)
	bActive := qActive.Groups[0].Buckets[0]
	if len(bActive.History) != 1 || bActive.History[0].RemainingPercent != 92 || bActive.History[0].Timestamp != now.UTC().Format(time.RFC3339) {
		t.Fatalf("expected strict cycleStart filter to keep only current-cycle 92%% point, got %+v", bActive.History)
	}
}

func TestExpiredResetAtBypassesStaleSWRAndCachedSnapshotSanitizesDirtyHistory(t *testing.T) {
	InvalidateQuotaCache()
	origLook := lookPathFunc
	origExec := quotaExecFunc
	origNow := quotaNowFunc
	origCachePath := quotaCacheDiskPathFunc
	defer func() {
		lookPathFunc = origLook
		quotaExecFunc = origExec
		quotaNowFunc = origNow
		quotaCacheDiskPathFunc = origCachePath
		InvalidateQuotaCache()
	}()

	cacheFile := filepath.Join(t.TempDir(), "quota-cache.json")
	quotaCacheDiskPathFunc = func() string { return cacheFile }

	lookPathFunc = func(bin string) (string, error) {
		if bin == "agy" {
			return "/usr/local/bin/agy", nil
		}
		return "", os.ErrNotExist
	}

	now := time.Date(2026, 12, 21, 8, 0, 0, 0, time.UTC)
	quotaNowFunc = func() time.Time { return now }

	// Seed a 2-day-old disk cache entry with an already-expired resetAt (2026-12-19T06:00:00Z).
	remOld := 12.0
	remDirty := 100.0
	staleDisk := quotaDiskFile{
		Version: 1,
		Entries: map[string]quotaDiskEntry{
			"agy": {
				FetchedUnix: now.Add(-48 * time.Hour).Unix(),
				TTLSeconds:  180,
				Quota: HarnessQuota{
					HarnessID: "agy",
					Label:     "Antigravity CLI",
					Installed: true,
					Status:    "ok",
					Source:    "agy_cli",
					FetchedAt: now.Add(-48 * time.Hour).UTC().Format(time.RFC3339),
					Groups: []QuotaGroup{{
						Name: "Gemini Models",
						Buckets: []QuotaBucket{
							{
								ID:               "gemini-5h",
								Label:            "Five Hour Limit Remaining",
								Window:           "5h",
								RemainingPercent: &remOld,
								ResetAt:          "2026-12-19T06:00:00Z",
							},
							{
								ID:               "3p-weekly",
								Label:            "Weekly Limit Remaining",
								Window:           "weekly",
								RemainingPercent: &remDirty,
								History: []QuotaHistoryPoint{
									{Timestamp: "2026-12-18T13:00:00Z", RemainingPercent: 0},
									{Timestamp: "2026-12-19T04:00:00Z", RemainingPercent: 100},
								},
							},
						},
					}},
				},
			},
		},
	}
	raw, _ := json.Marshal(staleDisk)
	if err := os.WriteFile(cacheFile, raw, 0o600); err != nil {
		t.Fatal(err)
	}

	var calls atomic.Int32
	quotaExecFunc = func(ctx context.Context, bin string, args ...string) (int, []byte, []byte, error) {
		calls.Add(1)
		payload := `{
			"status":"SUCCESS",
			"command":{"name":"usage","data":{"groups":[{"name":"Gemini Models","buckets":[
				{"id":"gemini-5h","name":"Five Hour Limit Remaining","window":"5h","remaining_fraction":1,"reset_time":"2026-12-21T13:00:00Z"}
			]}]}}
		}`
		return 0, []byte(payload), nil, nil
	}

	// Non-forced load MUST refresh synchronously because cached resetAt expired 2 days ago.
	q := QueryHarnessQuota(context.Background(), "agy", "Antigravity CLI", false)
	if calls.Load() != 1 || q.Cached {
		t.Fatalf("expected expired resetAt snapshot to refresh synchronously on load, cached=%v calls=%d", q.Cached, calls.Load())
	}
	if q.Groups[0].Buckets[0].ResetAt != "2026-12-21T13:00:00Z" || *q.Groups[0].Buckets[0].RemainingPercent != 100 {
		t.Fatalf("expected refreshed bucket, got %+v", q.Groups[0].Buckets[0])
	}

	// Also verify sanitizeQuotaSnapshotForRead strips 0% -> 100% dips from any in-TTL cached snapshot.
	sanitized := sanitizeQuotaSnapshotForRead(staleDisk.Entries["agy"].Quota, now)
	hist := sanitized.Groups[0].Buckets[1].History
	if len(hist) != 1 || hist[0].RemainingPercent != 100 {
		t.Fatalf("expected sanitizeQuotaSnapshotForRead to drop pre-reset 0%% point, got %+v", hist)
	}
}

func TestAgyLoginStatusAccountExtractionAndCrossHostDedup(t *testing.T) {
	// Pure parser cases (including real `agy login --status` output, JSON, logged-out, and API key rejection).
	cases := []struct {
		raw  string
		want string
	}{
		{"Signed in as aoiinore@gmail.com (Google OAuth).\n", "aoiinore@gmail.com"},
		{"Signed in as Alice.Smith@Company.IO (Google Workspace).", "alice.smith@company.io"},
		{"Logged in as <dev@example.com>", "dev@example.com"},
		{`{"signedIn":true,"email":"JsonUser@Example.COM"}`, "jsonuser@example.com"},
		{`{"signedIn":false,"email":"stale@example.com"}`, ""},
		{"Not signed in. Run `agy login` to authenticate.", ""},
		{"Using API key AIzaSySecretKey123", ""},
		{"sk-secret@example.com", ""},
	}
	for _, tc := range cases {
		if got := parseAgyLoginStatusAccount(tc.raw); got != tc.want {
			t.Fatalf("parseAgyLoginStatusAccount(%q) = %q, want %q", tc.raw, got, tc.want)
		}
	}

	InvalidateQuotaCache()
	origLook := lookPathFunc
	origExec := quotaExecFunc
	origAgyLogin := quotaAgyLoginStatusFn
	origNow := quotaNowFunc
	defer func() {
		lookPathFunc = origLook
		quotaExecFunc = origExec
		quotaAgyLoginStatusFn = origAgyLogin
		quotaNowFunc = origNow
		InvalidateQuotaCache()
	}()

	now := time.Date(2027, 1, 2, 1, 30, 0, 0, time.UTC)
	quotaNowFunc = func() time.Time { return now }
	lookPathFunc = func(bin string) (string, error) {
		if bin == "agy" {
			return "/usr/local/bin/agy", nil
		}
		return "", os.ErrNotExist
	}
	quotaExecFunc = func(ctx context.Context, bin string, args ...string) (int, []byte, []byte, error) {
		// Real `agy usage --json` omits account/email fields.
		payload := `{
			"status":"SUCCESS",
			"command":{"name":"usage","data":{"groups":[{"name":"Gemini Models","buckets":[
				{"id":"gemini-weekly","name":"Weekly Limit Remaining","window":"weekly","remaining_fraction":0.96,"reset_time":"2027-01-08T16:15:41Z"}
			]}]}}
		}`
		return 0, []byte(payload), nil, nil
	}
	quotaAgyLoginStatusFn = func(ctx context.Context, binPath string) string {
		return parseAgyLoginStatusAccount("Signed in as aoiinore@gmail.com (Google OAuth).")
	}

	qHostA := QueryHarnessQuota(context.Background(), "agy", "Antigravity CLI", true)
	if qHostA.Status != "ok" || qHostA.Account != "aoiinore@gmail.com" {
		t.Fatalf("expected agy account extracted from login --status, got %+v", qHostA)
	}
	qHostA.PeerID = "junrongs-mac-mini"
	qHostA.PeerName = "Junrongs-Mac-mini"
	qHostA.FetchedAt = now.Format(time.RFC3339)

	// Simulate second host signed into the SAME account and third host signed into a DIFFERENT account.
	qHostB := cloneHarnessQuota(qHostA)
	qHostB.PeerID = "luks-macbook-pro"
	qHostB.PeerName = "Luks-MacBook-Pro.local"
	qHostB.FetchedAt = now.Add(2 * time.Minute).Format(time.RFC3339)
	*qHostB.Groups[0].Buckets[0].RemainingPercent = 94.0

	qHostOther := cloneHarnessQuota(qHostA)
	qHostOther.PeerID = "work-linux"
	qHostOther.PeerName = "Work Linux"
	qHostOther.Account = "work@company.com"

	qHostNoAcct := cloneHarnessQuota(qHostA)
	qHostNoAcct.PeerID = "legacy-node"
	qHostNoAcct.PeerName = "Legacy Node"
	qHostNoAcct.Account = ""

	merged := MergeClusterQuotas([]HarnessQuota{qHostA, qHostB, qHostOther, qHostNoAcct}, nil, nil, now.Add(3*time.Minute))
	if len(merged.Accounts) != 3 {
		t.Fatalf("expected 3 accounts (1 merged aoiinore@gmail.com, 1 work@company.com, 1 unattributed fallback), got %d: %+v", len(merged.Accounts), merged.Accounts)
	}
	var shared *MergedQuotaAccount
	for i := range merged.Accounts {
		if merged.Accounts[i].DisplayLabel == "aoiinore@gmail.com" {
			shared = &merged.Accounts[i]
			break
		}
	}
	if shared == nil || shared.SharedHostCount != 2 || len(shared.SourceNames) != 2 {
		t.Fatalf("expected merged card for aoiinore@gmail.com across 2 hosts, got %+v", shared)
	}
	if *shared.Quota.Groups[0].Buckets[0].RemainingPercent != 94.0 {
		t.Fatalf("expected fresher snapshot (94%%) to win, got %.1f", *shared.Quota.Groups[0].Buckets[0].RemainingPercent)
	}

	// Single-host agy error (e.g. rate_limited) should also attach the signed-in account.
	InvalidateQuotaCache()
	quotaExecFunc = func(ctx context.Context, bin string, args ...string) (int, []byte, []byte, error) {
		return 1, nil, []byte("HTTP 429 rate limit exceeded"), errors.New("exit status 1")
	}
	qErr := QueryHarnessQuota(context.Background(), "agy", "Antigravity CLI", true)
	if qErr.Status != "error" || qErr.ErrorCode != "rate_limited" || qErr.Account != "aoiinore@gmail.com" {
		t.Fatalf("expected agy error snapshot to retain account for partial issue attachment, got %+v", qErr)
	}
}

func TestCodexAppServerOutOfOrderAccountAndAuthFileExtraction(t *testing.T) {
	// id=3 (rateLimits) arrives BEFORE id=2 (account/read): must wait for id=2 and retain email.
	outOfOrder := strings.Join([]string{
		`{"id":1,"result":{"userAgent":"codex"}}`,
		`{"id":3,"result":{"ordinaryUsageAllowed":true,"rateLimits":{"limitId":"codex","planType":"pro","primary":{"usedPercent":20,"windowDurationMins":300,"resetsAt":1798309742}}}}`,
		`{"id":2,"result":{"account":{"email":"CodexUser@Example.com","type":"chatgpt"}}}`,
	}, "\n") + "\n"
	res, err := parseCodexAppServerStream(strings.NewReader(outOfOrder))
	if err != nil || res == nil {
		t.Fatalf("parseCodexAppServerStream out-of-order failed: res=%+v err=%v", res, err)
	}
	if res.Account != "CodexUser@Example.com" {
		t.Fatalf("expected account preserved on out-of-order RPC, got %q", res.Account)
	}

	// id=2 returns JSON-RPC error, id=3 succeeds: must not hang or fail.
	errAcct := strings.Join([]string{
		`{"id":2,"error":{"code":-32601,"message":"method not found"}}`,
		`{"id":3,"result":{"ordinaryUsageAllowed":true,"rateLimits":{"limitId":"codex","primary":{"usedPercent":10,"windowDurationMins":300,"resetsAt":1798309742}}}}`,
	}, "\n") + "\n"
	res2, err2 := parseCodexAppServerStream(strings.NewReader(errAcct))
	if err2 != nil || res2 == nil || res2.Account != "" {
		t.Fatalf("expected graceful fallback when account/read errors, got res=%+v err=%v", res2, err2)
	}

	// Nested OpenAI profile email in JWT id_token with padding.
	tmpHome := t.TempDir()
	t.Setenv("CODEX_HOME", tmpHome)
	payloadJSON := `{"https://api.openai.com/profile":{"email":"nested@openai.example"}}`
	jwtPayload := base64.URLEncoding.EncodeToString([]byte(payloadJSON)) // includes '=' padding
	authDoc := `{"tokens":{"id_token":"eyJhbGciOiJSUzI1NiJ9.` + jwtPayload + `.sig"}}`
	if err := os.WriteFile(filepath.Join(tmpHome, "auth.json"), []byte(authDoc), 0o600); err != nil {
		t.Fatal(err)
	}
	if got := detectCodexAccountFromAuthFile(); got != "nested@openai.example" {
		t.Fatalf("detectCodexAccountFromAuthFile() = %q, want nested@openai.example", got)
	}
}

func TestClaudeAuthStatusAccountExtractionAndAutoDedup(t *testing.T) {
	if email, plan := parseClaudeAuthStatusAccount(`{"loggedIn":true,"email":"Claude@Example.COM","subscriptionType":"max"}`); email != "claude@example.com" || plan != "max" {
		t.Fatalf("unexpected parsed claude auth status: email=%q plan=%q", email, plan)
	}
	if email, _ := parseClaudeAuthStatusAccount(`{"loggedIn":false,"email":"stale@example.com"}`); email != "" {
		t.Fatalf("expected empty email when loggedIn=false, got %q", email)
	}
	if email, _ := parseClaudeAuthStatusAccount(`{"loggedIn":true,"email":"sk-ant-secret"}`); email != "" {
		t.Fatalf("expected secret token rejected, got %q", email)
	}

	InvalidateQuotaCache()
	origLook := lookPathFunc
	origAuth := runAuthCheckFunc
	defer func() {
		lookPathFunc = origLook
		runAuthCheckFunc = origAuth
		InvalidateQuotaCache()
	}()
	lookPathFunc = func(bin string) (string, error) {
		if bin == "claude" {
			return "/usr/local/bin/claude", nil
		}
		return "", os.ErrNotExist
	}
	runAuthCheckFunc = func(ctx context.Context, bin string, args ...string) (int, string, error) {
		return 0, `{"loggedIn":true,"email":"shared-claude@example.com","subscriptionType":"max"}`, nil
	}
	t.Setenv("ANTHROPIC_API_KEY", "")

	recordClaudeRateLimitEvent(json.RawMessage(`{
		"unifiedWindows": {
			"five_hour": {"utilization": 0.25, "resetsAt": "2027-01-02T22:00:00Z"}
		}
	}`))
	q := QueryHarnessQuota(context.Background(), "claude", "Claude Code", true)
	if q.Status != "ok" || q.Account != "shared-claude@example.com" || q.Plan != "max" {
		t.Fatalf("expected claude quota populated with email and plan from claude auth status, got %+v", q)
	}

	// Verify two hosts with same claude email auto-merge without manual aliases.
	qA := cloneHarnessQuota(q)
	qA.PeerID = "mac-mini"
	qA.PeerName = "Mac mini"
	qB := cloneHarnessQuota(q)
	qB.PeerID = "mbp"
	qB.PeerName = "MacBook Pro"
	merged := MergeClusterQuotas([]HarnessQuota{qA, qB}, nil, nil, time.Date(2027, 1, 2, 18, 0, 0, 0, time.UTC))
	if len(merged.Accounts) != 1 || merged.Accounts[0].SharedHostCount != 2 || merged.Accounts[0].DisplayLabel != "shared-claude@example.com" {
		t.Fatalf("expected claude email to auto-merge across 2 hosts, got %+v", merged.Accounts)
	}
}

func TestLegacyV1DiskCacheMissingAgyAccountTriggersSWR(t *testing.T) {
	InvalidateQuotaCache()
	origLook := lookPathFunc
	origExec := quotaExecFunc
	origAgyLogin := quotaAgyLoginStatusFn
	origNow := quotaNowFunc
	origCachePath := quotaCacheDiskPathFunc
	defer func() {
		lookPathFunc = origLook
		quotaExecFunc = origExec
		quotaAgyLoginStatusFn = origAgyLogin
		quotaNowFunc = origNow
		quotaCacheDiskPathFunc = origCachePath
		InvalidateQuotaCache()
	}()

	cacheFile := filepath.Join(t.TempDir(), "quota-cache.json")
	quotaCacheDiskPathFunc = func() string { return cacheFile }
	now := time.Date(2027, 1, 2, 10, 0, 0, 0, time.UTC)
	quotaNowFunc = func() time.Time { return now }
	lookPathFunc = func(bin string) (string, error) {
		if bin == "agy" {
			return "/usr/local/bin/agy", nil
		}
		return "", os.ErrNotExist
	}

	rem := 90.0
	v1Disk := quotaDiskFile{
		Version: 1,
		Entries: map[string]quotaDiskEntry{
			"agy": {
				FetchedUnix: now.Add(-60 * time.Second).Unix(),
				TTLSeconds:  180,
				Quota: HarnessQuota{
					HarnessID: "agy",
					Label:     "Antigravity CLI",
					Installed: true,
					Status:    "ok",
					Source:    "agy_cli",
					Account:   "",
					FetchedAt: now.Add(-60 * time.Second).UTC().Format(time.RFC3339),
					Groups: []QuotaGroup{{
						Name:    "Gemini Models",
						Buckets: []QuotaBucket{{ID: "gemini-5h", Label: "5-Hour", Window: "5h", RemainingPercent: &rem}},
					}},
				},
			},
		},
	}
	raw, _ := json.Marshal(v1Disk)
	if err := os.WriteFile(cacheFile, raw, 0o600); err != nil {
		t.Fatal(err)
	}

	bgDone := make(chan struct{}, 1)
	quotaExecFunc = func(ctx context.Context, bin string, args ...string) (int, []byte, []byte, error) {
		select {
		case bgDone <- struct{}{}:
		default:
		}
		payload := `{"status":"SUCCESS","command":{"name":"usage","data":{"groups":[{"name":"Gemini Models","buckets":[{"id":"gemini-5h","name":"5-Hour","window":"5h","remaining_fraction":0.88}]}]}}}`
		return 0, []byte(payload), nil, nil
	}
	quotaAgyLoginStatusFn = func(ctx context.Context, binPath string) string {
		return "upgraded@example.com"
	}

	// Non-forced call serves stale v1 snapshot immediately and triggers background refresh to backfill account.
	q1 := QueryHarnessQuota(context.Background(), "agy", "Antigravity CLI", false)
	if !q1.Cached {
		t.Fatalf("expected immediate stale cached response, got %+v", q1)
	}
	select {
	case <-bgDone:
	case <-time.After(2 * time.Second):
		t.Fatalf("expected background SWR refresh for v1 disk entry missing account")
	}
	// Wait for both the in-memory cache swap and the subsequent async disk write
	// to finish before returning so t.TempDir() cleanup never races writeQuotaDiskFile.
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		q2 := QueryHarnessQuota(context.Background(), "agy", "Antigravity CLI", false)
		if q2.Account == "upgraded@example.com" {
			if raw, err := os.ReadFile(cacheFile); err == nil {
				var persisted quotaDiskFile
				if json.Unmarshal(raw, &persisted) == nil && persisted.Version == 2 {
					if entry, ok := persisted.Entries["agy"]; ok && entry.Quota.Account == "upgraded@example.com" {
						return
					}
				}
			}
		}
		time.Sleep(10 * time.Millisecond) // archcheck:allow bounded polling for background SWR cache swap
	}
	t.Fatalf("expected upgraded@example.com backfilled in cache and disk file after background SWR")
}
