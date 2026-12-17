package harness

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
)

func TestQueryAgyQuotaParsingAndCache(t *testing.T) {
	InvalidateQuotaCache()
	origLook := lookPathFunc
	origExec := quotaExecFunc
	defer func() {
		lookPathFunc = origLook
		quotaExecFunc = origExec
		InvalidateQuotaCache()
	}()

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
								{"id":"3p-5h","name":"Five Hour Limit Remaining","window":"5h","disabled":true,"remaining_fraction":1}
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
	if len(q.Groups) != 2 || len(q.Groups[0].Buckets) != 2 {
		t.Fatalf("unexpected groups: %+v", q.Groups)
	}
	if q.Groups[0].Buckets[0].RemainingPercent == nil || *q.Groups[0].Buckets[0].RemainingPercent != 2.0 {
		t.Fatalf("expected 2%% remaining, got %+v", q.Groups[0].Buckets[0].RemainingPercent)
	}
	if !q.Groups[1].Buckets[0].Disabled || q.Groups[1].Buckets[0].RemainingPercent != nil {
		t.Fatalf("expected disabled bucket without remaining percent, got %+v", q.Groups[1].Buckets[0])
	}

	// Second call should hit cache
	q2 := QueryHarnessQuota(context.Background(), "agy", "Antigravity CLI", false)
	if !q2.Cached {
		t.Fatalf("expected cached response on second call")
	}
	if calls.Load() != 1 {
		t.Fatalf("expected 1 exec call with cache, got %d", calls.Load())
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
				LimitID:  "codex",
				PlanType: "pro",
				Primary:  &codexRateLimitWindow{UsedPercent: 25, WindowDurationMins: 300, ResetsAt: 1798309742},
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

func TestQueryClaudeQuotaOAuthAndAPIKey(t *testing.T) {
	InvalidateQuotaCache()
	origLook := lookPathFunc
	origTok := quotaClaudeTokFn
	origURL := claudeUsageURL
	origClient := quotaHTTPClient
	defer func() {
		lookPathFunc = origLook
		quotaClaudeTokFn = origTok
		claudeUsageURL = origURL
		quotaHTTPClient = origClient
		InvalidateQuotaCache()
	}()

	lookPathFunc = func(bin string) (string, error) {
		if bin == "claude" {
			return "/usr/local/bin/claude", nil
		}
		return "", os.ErrNotExist
	}

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer test-oauth-tok" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"five_hour": map[string]any{"utilization": 30.0, "resets_at": "2026-12-17T22:00:00Z"},
			"seven_day": map[string]any{"utilization": 15.5, "resets_at": "2026-12-24T00:00:00Z"},
			"extra_usage": map[string]any{
				"is_enabled":    true,
				"monthly_limit": 5000.0,
				"used_credits":  1234.0,
			},
		})
	}))
	defer srv.Close()
	claudeUsageURL = srv.URL
	quotaHTTPClient = srv.Client()
	quotaClaudeTokFn = func(ctx context.Context) (string, string, bool) {
		return "test-oauth-tok", "max", true
	}

	q := QueryHarnessQuota(context.Background(), "claude", "Claude Code", true)
	if q.Status != "ok" || q.Plan != "max" || len(q.Groups) != 1 || len(q.Groups[0].Buckets) != 2 {
		t.Fatalf("unexpected claude oauth quota: %+v", q)
	}
	if *q.Groups[0].Buckets[0].RemainingPercent != 70.0 {
		t.Fatalf("expected 70%% remaining, got %+v", q.Groups[0].Buckets[0].RemainingPercent)
	}
	if q.Credits == nil || *q.Credits.Used != 12.34 || *q.Credits.Limit != 50.0 {
		t.Fatalf("unexpected extra_usage credits: %+v", q.Credits)
	}

	// API key fallback when no OAuth token
	quotaClaudeTokFn = func(ctx context.Context) (string, string, bool) { return "", "", false }
	t.Setenv("ANTHROPIC_API_KEY", "sk-ant-test")
	qAPI := QueryHarnessQuota(context.Background(), "claude", "Claude Code", true)
	if qAPI.Status != "api_key" || qAPI.ErrorCode != "api_key_metered" {
		t.Fatalf("expected api_key fallback, got %+v", qAPI)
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
