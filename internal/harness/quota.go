package harness

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

// QuotaBucket represents a single rate-limit or usage window (e.g. 5-hour or weekly).
type QuotaBucket struct {
	ID               string   `json:"id"`
	Label            string   `json:"label"`
	Window           string   `json:"window,omitempty"`
	UsedPercent      *float64 `json:"usedPercent,omitempty"`
	RemainingPercent *float64 `json:"remainingPercent,omitempty"`
	ResetAt          string   `json:"resetAt,omitempty"`
	Disabled         bool     `json:"disabled,omitempty"`
	Note             string   `json:"note,omitempty"`
}

// QuotaGroup groups related quota buckets (e.g. Gemini Models vs Claude and GPT models).
type QuotaGroup struct {
	ID          string        `json:"id,omitempty"`
	Name        string        `json:"name"`
	Description string        `json:"description,omitempty"`
	Buckets     []QuotaBucket `json:"buckets"`
}

// QuotaCreditBalance represents monetary balance or extra-usage credits.
type QuotaCreditBalance struct {
	Currency     string   `json:"currency,omitempty"`
	Balance      *float64 `json:"balance,omitempty"`
	Used         *float64 `json:"used,omitempty"`
	Limit        *float64 `json:"limit,omitempty"`
	Unlimited    bool     `json:"unlimited,omitempty"`
	HasCredits   bool     `json:"hasCredits,omitempty"`
	DisplayValue string   `json:"displayValue,omitempty"`
}

// HarnessQuota is the normalized quota snapshot returned for a single harness.
type HarnessQuota struct {
	HarnessID  string              `json:"harnessId"`
	Label      string              `json:"label"`
	Installed  bool                `json:"installed"`
	AuthStatus string              `json:"authStatus,omitempty"`
	Status     string              `json:"status"`
	ErrorCode  string              `json:"errorCode,omitempty"`
	Error      string              `json:"error,omitempty"`
	Source     string              `json:"source,omitempty"`
	Plan       string              `json:"plan,omitempty"`
	Groups     []QuotaGroup        `json:"groups,omitempty"`
	Credits    *QuotaCreditBalance `json:"credits,omitempty"`
	FetchedAt  string              `json:"fetchedAt,omitempty"`
	Cached     bool                `json:"cached,omitempty"`
	PeerID     string              `json:"peerId,omitempty"`
	PeerName   string              `json:"peerName,omitempty"`
}

const (
	quotaCacheTTL     = 60 * time.Second
	quotaErrCacheTTL  = 15 * time.Second
	quotaProbeTimeout = 15 * time.Second
)

type quotaCacheEntry struct {
	quota   HarnessQuota
	fetched time.Time
	ttl     time.Duration
}

type quotaInflightCall struct {
	done  chan struct{}
	quota HarnessQuota
}

var (
	quotaCacheMu     sync.Mutex
	quotaCache       = make(map[string]quotaCacheEntry)
	quotaInflight    = make(map[string]*quotaInflightCall)
	quotaExecFunc    = defaultQuotaExec
	quotaHTTPClient  = &http.Client{Timeout: 10 * time.Second}
	quotaCodexRPCFn  = defaultQueryCodexRateLimits
	quotaClaudeTokFn = defaultReadClaudeOAuthToken
	claudeUsageURL   = "https://api.anthropic.com/api/oauth/usage"
	deepseekBalURL   = "https://api.deepseek.com/user/balance"
)

func InvalidateQuotaCache() {
	quotaCacheMu.Lock()
	clear(quotaCache)
	quotaCacheMu.Unlock()
}

func defaultQuotaExec(ctx context.Context, bin string, args ...string) (int, []byte, []byte, error) {
	cctx, cancel := context.WithTimeout(ctx, quotaProbeTimeout)
	defer cancel()
	cmd := exec.CommandContext(cctx, bin, args...)
	cmd.Env = augmentedEnv(nil)
	configureContextCommand(cmd)
	var stdout, stderr strings.Builder
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	err := cmd.Run()
	if err != nil {
		if cctx.Err() != nil {
			return 1, []byte(stdout.String()), []byte(stderr.String()), cctx.Err()
		}
		if ee, ok := err.(*exec.ExitError); ok {
			return ee.ExitCode(), []byte(stdout.String()), []byte(stderr.String()), err
		}
		return 1, []byte(stdout.String()), []byte(stderr.String()), err
	}
	return 0, []byte(stdout.String()), []byte(stderr.String()), nil
}

// QueryAllHarnessQuotas queries quotas across all registered harnesses in canonical order.
func QueryAllHarnessQuotas(ctx context.Context, reg *Registry, forceRefresh bool) []HarnessQuota {
	if reg == nil {
		reg = NewDefaultRegistry(nil)
	}
	all := reg.All()
	results := make([]HarnessQuota, len(all))
	var wg sync.WaitGroup
	for i, h := range all {
		wg.Add(1)
		go func(idx int, item Harness) {
			defer wg.Done()
			results[idx] = QueryHarnessQuota(ctx, item.Kind(), item.Label(), forceRefresh)
		}(i, h)
	}
	wg.Wait()
	return results
}

// QueryHarnessQuota returns the quota snapshot for a single harness with TTL caching and single-flight coalescing.
func QueryHarnessQuota(ctx context.Context, kind, label string, forceRefresh bool) HarnessQuota {
	kind = strings.TrimSpace(kind)
	if label == "" {
		label = kind
	}
	if !forceRefresh {
		quotaCacheMu.Lock()
		if ent, ok := quotaCache[kind]; ok && time.Since(ent.fetched) < ent.ttl {
			q := ent.quota
			q.Cached = true
			if q.Label == "" {
				q.Label = label
			}
			quotaCacheMu.Unlock()
			return q
		}
		if call, ok := quotaInflight[kind]; ok {
			quotaCacheMu.Unlock()
			select {
			case <-call.done:
				q := call.quota
				q.Cached = true
				return q
			case <-ctx.Done():
				return HarnessQuota{
					HarnessID: kind,
					Label:     label,
					Status:    "error",
					ErrorCode: "timeout",
					Error:     "Quota query timed out",
					FetchedAt: time.Now().UTC().Format(time.RFC3339),
				}
			}
		}
		call := &quotaInflightCall{done: make(chan struct{})}
		quotaInflight[kind] = call
		quotaCacheMu.Unlock()
		return finishQuotaInflight(ctx, kind, label, call)
	}

	quotaCacheMu.Lock()
	delete(quotaCache, kind)
	call := &quotaInflightCall{done: make(chan struct{})}
	quotaInflight[kind] = call
	quotaCacheMu.Unlock()
	return finishQuotaInflight(ctx, kind, label, call)
}

func finishQuotaInflight(ctx context.Context, kind, label string, call *quotaInflightCall) HarnessQuota {
	probeCtx, cancel := context.WithTimeout(ctx, quotaProbeTimeout)
	defer cancel()
	q := queryHarnessQuotaLive(probeCtx, kind, label)
	if q.FetchedAt == "" {
		q.FetchedAt = time.Now().UTC().Format(time.RFC3339)
	}
	ttl := quotaCacheTTL
	if q.Status == "error" {
		ttl = quotaErrCacheTTL
	}
	call.quota = q
	quotaCacheMu.Lock()
	if quotaInflight[kind] == call {
		delete(quotaInflight, kind)
	}
	quotaCache[kind] = quotaCacheEntry{quota: q, fetched: time.Now(), ttl: ttl}
	close(call.done)
	quotaCacheMu.Unlock()
	return q
}

func queryHarnessQuotaLive(ctx context.Context, kind, label string) HarnessQuota {
	installed, binPath := DetectHarness(kind)
	base := HarnessQuota{
		HarnessID: kind,
		Label:     label,
		Installed: installed,
		FetchedAt: time.Now().UTC().Format(time.RFC3339),
	}
	if !installed {
		base.Status = "not_installed"
		base.ErrorCode = "not_installed"
		base.AuthStatus = "unknown"
		return base
	}
	authStatus, _ := DetectHarnessAuthCached(ctx, kind)
	base.AuthStatus = authStatus

	switch kind {
	case "agy":
		return queryAgyQuota(ctx, binPath, base)
	case "codex":
		return queryCodexQuota(ctx, binPath, base)
	case "claude":
		return queryClaudeQuota(ctx, base)
	case "grok":
		return queryGrokQuota(ctx, binPath, base)
	case "dsh":
		return queryDshQuota(ctx, base)
	case "pi":
		return queryPiQuota(ctx, base)
	case "codebuddy":
		if strings.TrimSpace(os.Getenv("CODEBUDDY_API_KEY")) != "" {
			base.Status = "api_key"
			base.ErrorCode = "api_key_metered"
			return base
		}
		if authStatus == "needs_login" {
			base.Status = "needs_login"
			base.ErrorCode = "needs_login"
			return base
		}
		base.Status = "unsupported"
		base.ErrorCode = "quota_unsupported"
		return base
	case "qoder":
		if strings.TrimSpace(os.Getenv("QODER_API_KEY")) != "" {
			base.Status = "api_key"
			base.ErrorCode = "api_key_metered"
			return base
		}
		if authStatus == "needs_login" {
			base.Status = "needs_login"
			base.ErrorCode = "needs_login"
			return base
		}
		base.Status = "unsupported"
		base.ErrorCode = "quota_unsupported"
		return base
	case "opencode", "trae":
		base.Status = "unsupported"
		base.ErrorCode = "quota_unsupported"
		return base
	default:
		base.Status = "unsupported"
		base.ErrorCode = "quota_unsupported"
		return base
	}
}

func ptrFloat(v float64) *float64 {
	c := math.Round(v*10) / 10
	if c < 0 {
		c = 0
	}
	if c > 100 {
		c = 100
	}
	return &c
}

func ptrRawFloat(v float64) *float64 {
	c := math.Round(v*100) / 100
	return &c
}

func isAuthErrorText(s string) bool {
	low := strings.ToLower(s)
	return strings.Contains(low, "not logged in") ||
		strings.Contains(low, "unauthenticated") ||
		strings.Contains(low, "unauthorized") ||
		strings.Contains(low, "sign in") ||
		strings.Contains(low, "login required") ||
		strings.Contains(low, "authentication required")
}

// --- Antigravity CLI (agy) ---

type agyUsageResponse struct {
	Status  string `json:"status"`
	Error   string `json:"error"`
	Command struct {
		Name string `json:"name"`
		Data struct {
			Description string `json:"description"`
			Groups      []struct {
				Name        string `json:"name"`
				Description string `json:"description"`
				Buckets     []struct {
					ID                string   `json:"id"`
					Name              string   `json:"name"`
					Description       string   `json:"description"`
					Window            string   `json:"window"`
					RemainingFraction *float64 `json:"remaining_fraction"`
					ResetTime         string   `json:"reset_time"`
					Disabled          bool     `json:"disabled"`
				} `json:"buckets"`
			} `json:"groups"`
		} `json:"data"`
	} `json:"command"`
}

func queryAgyQuota(ctx context.Context, binPath string, base HarnessQuota) HarnessQuota {
	base.Source = "agy_cli"
	code, stdout, stderr, err := quotaExecFunc(ctx, binPath, "usage", "--json")
	combined := strings.TrimSpace(string(stdout) + "\n" + string(stderr))
	if err != nil {
		if errors.Is(err, context.DeadlineExceeded) {
			base.Status = "error"
			base.ErrorCode = "timeout"
			base.Error = "agy usage timed out"
			return base
		}
		if isAuthErrorText(combined) {
			base.Status = "needs_login"
			base.ErrorCode = "needs_login"
			base.AuthStatus = "needs_login"
			return base
		}
		if code != 0 && len(stdout) == 0 {
			base.Status = "error"
			base.ErrorCode = "fetch_failed"
			base.Error = quotaErrorSummary(combined, 180)
			return base
		}
	}
	rawJSON := extractJSONObject(stdout)
	if len(rawJSON) == 0 {
		if isAuthErrorText(combined) {
			base.Status = "needs_login"
			base.ErrorCode = "needs_login"
			base.AuthStatus = "needs_login"
			return base
		}
		base.Status = "error"
		base.ErrorCode = "fetch_failed"
		base.Error = "Invalid response from agy usage"
		return base
	}
	var parsed agyUsageResponse
	if uerr := json.Unmarshal(rawJSON, &parsed); uerr != nil {
		base.Status = "error"
		base.ErrorCode = "fetch_failed"
		base.Error = "Failed to parse agy usage JSON"
		return base
	}
	if strings.EqualFold(parsed.Status, "ERROR") || parsed.Error != "" {
		if isAuthErrorText(parsed.Error) {
			base.Status = "needs_login"
			base.ErrorCode = "needs_login"
			base.AuthStatus = "needs_login"
			return base
		}
		base.Status = "error"
		base.ErrorCode = "fetch_failed"
		base.Error = quotaErrorSummary(parsed.Error, 180)
		return base
	}
	groups := make([]QuotaGroup, 0, len(parsed.Command.Data.Groups))
	for _, g := range parsed.Command.Data.Groups {
		qg := QuotaGroup{
			Name:        strings.TrimSpace(g.Name),
			Description: strings.TrimSpace(g.Description),
			Buckets:     make([]QuotaBucket, 0, len(g.Buckets)),
		}
		for _, b := range g.Buckets {
			qb := QuotaBucket{
				ID:       strings.TrimSpace(b.ID),
				Label:    strings.TrimSpace(b.Name),
				Window:   strings.TrimSpace(b.Window),
				ResetAt:  strings.TrimSpace(b.ResetTime),
				Disabled: b.Disabled,
				Note:     strings.TrimSpace(b.Description),
			}
			if b.RemainingFraction != nil && !b.Disabled {
				rem := *b.RemainingFraction * 100.0
				qb.RemainingPercent = ptrFloat(rem)
				qb.UsedPercent = ptrFloat(100.0 - rem)
			}
			qg.Buckets = append(qg.Buckets, qb)
		}
		if len(qg.Buckets) > 0 {
			groups = append(groups, qg)
		}
	}
	base.Status = "ok"
	base.AuthStatus = "ready"
	base.Groups = groups
	return base
}

// --- OpenAI Codex CLI (codex app-server account/rateLimits/read) ---

type codexRateLimitWindow struct {
	UsedPercent        float64 `json:"usedPercent"`
	WindowDurationMins int     `json:"windowDurationMins"`
	ResetsAt           int64   `json:"resetsAt"`
}

type codexRateLimitEntry struct {
	LimitID   string                `json:"limitId"`
	LimitName *string               `json:"limitName"`
	Primary   *codexRateLimitWindow `json:"primary"`
	Secondary *codexRateLimitWindow `json:"secondary"`
	Credits   *struct {
		HasCredits bool    `json:"hasCredits"`
		Unlimited  bool    `json:"unlimited"`
		Balance    *string `json:"balance"`
	} `json:"credits"`
	PlanType string `json:"planType"`
}

type codexRateLimitsResult struct {
	OrdinaryUsageAllowed bool                           `json:"ordinaryUsageAllowed"`
	RateLimits           *codexRateLimitEntry           `json:"rateLimits"`
	RateLimitsByLimitID  map[string]codexRateLimitEntry `json:"rateLimitsByLimitId"`
}

func defaultQueryCodexRateLimits(ctx context.Context, binPath string) (*codexRateLimitsResult, error) {
	cctx, cancel := context.WithTimeout(ctx, quotaProbeTimeout)
	defer cancel()
	cmd := exec.CommandContext(cctx, binPath, "app-server")
	cmd.Env = augmentedEnv(nil)
	configureContextCommand(cmd)
	stdin, err := cmd.StdinPipe()
	if err != nil {
		return nil, err
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return nil, err
	}
	var stderr strings.Builder
	cmd.Stderr = &stderr
	if err := cmd.Start(); err != nil {
		return nil, err
	}
	defer func() {
		_ = stdin.Close()
		if cmd.Process != nil {
			_ = cmd.Process.Kill()
		}
		_ = cmd.Wait()
	}()

	reqs := []map[string]any{
		{"jsonrpc": "2.0", "id": 1, "method": "initialize", "params": map[string]any{"clientInfo": map[string]any{"name": "pebble", "version": "1.0"}}},
		{"jsonrpc": "2.0", "method": "initialized", "params": map[string]any{}},
		{"jsonrpc": "2.0", "id": 2, "method": "account/rateLimits/read", "params": map[string]any{}},
	}
	for _, r := range reqs {
		b, _ := json.Marshal(r)
		if _, werr := stdin.Write(append(b, '\n')); werr != nil {
			return nil, werr
		}
	}

	type rpcResp struct {
		ID     json.RawMessage `json:"id"`
		Result json.RawMessage `json:"result"`
		Error  *struct {
			Code    int    `json:"code"`
			Message string `json:"message"`
		} `json:"error"`
	}
	scanner := bufio.NewScanner(stdout)
	scanner.Buffer(make([]byte, 0, 64*1024), 2*1024*1024)
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" || !strings.HasPrefix(line, "{") {
			continue
		}
		var msg rpcResp
		if json.Unmarshal([]byte(line), &msg) != nil {
			continue
		}
		idStr := strings.TrimSpace(string(msg.ID))
		if idStr != "2" {
			continue
		}
		if msg.Error != nil {
			return nil, fmt.Errorf("%s", msg.Error.Message)
		}
		var res codexRateLimitsResult
		if err := json.Unmarshal(msg.Result, &res); err != nil {
			return nil, err
		}
		return &res, nil
	}
	if cctx.Err() != nil {
		return nil, cctx.Err()
	}
	if msg := strings.TrimSpace(stderr.String()); msg != "" {
		return nil, errors.New(msg)
	}
	return nil, errors.New("codex app-server closed without rateLimits response")
}

func formatCodexWindow(mins int) (windowKey, label string) {
	switch {
	case mins <= 0:
		return "window", "Usage Limit"
	case mins == 300:
		return "5h", "5-Hour Limit"
	case mins == 10080:
		return "weekly", "Weekly Limit"
	case mins >= 40320 && mins <= 44640:
		return "monthly", "Monthly Limit"
	case mins%1440 == 0:
		days := mins / 1440
		return fmt.Sprintf("%dd", days), fmt.Sprintf("%d-Day Limit", days)
	case mins%60 == 0:
		hours := mins / 60
		return fmt.Sprintf("%dh", hours), fmt.Sprintf("%d-Hour Limit", hours)
	default:
		return fmt.Sprintf("%dm", mins), fmt.Sprintf("%d-Min Limit", mins)
	}
}

func codexWindowToBucket(idPrefix string, w *codexRateLimitWindow) QuotaBucket {
	winKey, label := formatCodexWindow(w.WindowDurationMins)
	used := w.UsedPercent
	rem := 100.0 - used
	resetAt := ""
	if w.ResetsAt > 0 {
		resetAt = time.Unix(w.ResetsAt, 0).UTC().Format(time.RFC3339)
	}
	return QuotaBucket{
		ID:               idPrefix + "-" + winKey,
		Label:            label,
		Window:           winKey,
		UsedPercent:      ptrFloat(used),
		RemainingPercent: ptrFloat(rem),
		ResetAt:          resetAt,
	}
}

func queryCodexQuota(ctx context.Context, binPath string, base HarnessQuota) HarnessQuota {
	base.Source = "codex_app_server"
	hasAuthFile := false
	if cfgDir := codexConfigDir(); cfgDir != "" && nonEmptyFile(filepath.Join(cfgDir, "auth.json")) {
		hasAuthFile = true
	}
	if strings.TrimSpace(os.Getenv("OPENAI_API_KEY")) != "" && !hasAuthFile {
		base.Status = "api_key"
		base.ErrorCode = "api_key_metered"
		return base
	}
	if base.AuthStatus == "needs_login" && !hasAuthFile {
		base.Status = "needs_login"
		base.ErrorCode = "needs_login"
		return base
	}
	res, err := quotaCodexRPCFn(ctx, binPath)
	if err != nil {
		if errors.Is(err, context.DeadlineExceeded) {
			base.Status = "error"
			base.ErrorCode = "timeout"
			base.Error = "Codex quota query timed out"
			return base
		}
		if isAuthErrorText(err.Error()) {
			base.Status = "needs_login"
			base.ErrorCode = "needs_login"
			base.AuthStatus = "needs_login"
			return base
		}
		base.Status = "error"
		base.ErrorCode = "fetch_failed"
		base.Error = quotaErrorSummary(err.Error(), 180)
		return base
	}
	if res == nil || (res.RateLimits == nil && len(res.RateLimitsByLimitID) == 0) {
		base.Status = "error"
		base.ErrorCode = "fetch_failed"
		base.Error = "Empty rateLimits response from Codex"
		return base
	}

	entries := make([]codexRateLimitEntry, 0, len(res.RateLimitsByLimitID)+1)
	seen := make(map[string]bool)
	if res.RateLimits != nil {
		id := strings.TrimSpace(res.RateLimits.LimitID)
		if id == "" {
			id = "codex"
		}
		seen[id] = true
		entries = append(entries, *res.RateLimits)
	}
	if len(res.RateLimitsByLimitID) > 0 {
		keys := make([]string, 0, len(res.RateLimitsByLimitID))
		for k := range res.RateLimitsByLimitID {
			if !seen[k] {
				keys = append(keys, k)
			}
		}
		sort.Strings(keys)
		for _, k := range keys {
			entries = append(entries, res.RateLimitsByLimitID[k])
		}
	}

	groups := make([]QuotaGroup, 0, len(entries))
	for _, ent := range entries {
		if base.Plan == "" && strings.TrimSpace(ent.PlanType) != "" {
			base.Plan = strings.TrimSpace(ent.PlanType)
		}
		if base.Credits == nil && ent.Credits != nil && (ent.Credits.HasCredits || ent.Credits.Unlimited || (ent.Credits.Balance != nil && strings.TrimSpace(*ent.Credits.Balance) != "")) {
			cb := &QuotaCreditBalance{
				HasCredits: ent.Credits.HasCredits,
				Unlimited:  ent.Credits.Unlimited,
			}
			if ent.Credits.Balance != nil {
				rawBal := strings.TrimSpace(*ent.Credits.Balance)
				cb.DisplayValue = rawBal
				if f, perr := strconv.ParseFloat(strings.TrimPrefix(rawBal, "$"), 64); perr == nil {
					cb.Balance = ptrRawFloat(f)
					cb.Currency = "USD"
				}
			}
			base.Credits = cb
		}
		name := "Codex"
		if ent.LimitName != nil && strings.TrimSpace(*ent.LimitName) != "" {
			name = strings.TrimSpace(*ent.LimitName)
		} else if id := strings.TrimSpace(ent.LimitID); id != "" && id != "codex" {
			name = id
		}
		buckets := make([]QuotaBucket, 0, 2)
		if ent.Primary != nil {
			buckets = append(buckets, codexWindowToBucket(ent.LimitID+"-primary", ent.Primary))
		}
		if ent.Secondary != nil {
			buckets = append(buckets, codexWindowToBucket(ent.LimitID+"-secondary", ent.Secondary))
		}
		if len(buckets) > 0 {
			groups = append(groups, QuotaGroup{
				ID:      ent.LimitID,
				Name:    name,
				Buckets: buckets,
			})
		}
	}
	base.Status = "ok"
	base.AuthStatus = "ready"
	base.Groups = groups
	return base
}

// --- Anthropic Claude Code (OAuth usage API) ---

type claudeOAuthCreds struct {
	ClaudeAiOauth struct {
		AccessToken      string `json:"accessToken"`
		SubscriptionType string `json:"subscriptionType"`
		RateLimitTier    string `json:"rateLimitTier"`
	} `json:"claudeAiOauth"`
}

func defaultReadClaudeOAuthToken(ctx context.Context) (token, plan string, ok bool) {
	if cfgDir := claudeConfigDir(); cfgDir != "" {
		if data, err := os.ReadFile(filepath.Join(cfgDir, ".credentials.json")); err == nil && len(data) > 0 {
			var creds claudeOAuthCreds
			if json.Unmarshal(data, &creds) == nil && strings.TrimSpace(creds.ClaudeAiOauth.AccessToken) != "" {
				return strings.TrimSpace(creds.ClaudeAiOauth.AccessToken), strings.TrimSpace(creds.ClaudeAiOauth.SubscriptionType), true
			}
		}
	}
	if runtime.GOOS == "darwin" {
		cctx, cancel := context.WithTimeout(ctx, 2*time.Second)
		defer cancel()
		cmd := exec.CommandContext(cctx, "security", "find-generic-password", "-s", "Claude Code-credentials", "-w")
		out, err := cmd.Output()
		if err == nil && len(out) > 0 {
			var creds claudeOAuthCreds
			if json.Unmarshal(out, &creds) == nil && strings.TrimSpace(creds.ClaudeAiOauth.AccessToken) != "" {
				return strings.TrimSpace(creds.ClaudeAiOauth.AccessToken), strings.TrimSpace(creds.ClaudeAiOauth.SubscriptionType), true
			}
		}
	}
	return "", "", false
}

type claudeUsageWindow struct {
	Utilization *float64 `json:"utilization"`
	ResetsAt    string   `json:"resets_at"`
}

type claudeOAuthUsageResp struct {
	FiveHour           *claudeUsageWindow `json:"five_hour"`
	SevenDay           *claudeUsageWindow `json:"seven_day"`
	SevenDaySonnet     *claudeUsageWindow `json:"seven_day_sonnet"`
	SevenDayOpus       *claudeUsageWindow `json:"seven_day_opus"`
	SevenDayOAuthApps  *claudeUsageWindow `json:"seven_day_oauth_apps"`
	ExtraUsage         *struct {
		IsEnabled    bool     `json:"is_enabled"`
		MonthlyLimit *float64 `json:"monthly_limit"`
		UsedCredits  *float64 `json:"used_credits"`
		Utilization  *float64 `json:"utilization"`
	} `json:"extra_usage"`
}

func fetchAnthropicOAuthQuota(ctx context.Context, token, plan string, base HarnessQuota) HarnessQuota {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, claudeUsageURL, nil)
	if err != nil {
		base.Status = "error"
		base.ErrorCode = "fetch_failed"
		base.Error = err.Error()
		return base
	}
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("anthropic-beta", "oauth-2025-04-20")
	req.Header.Set("Accept", "application/json")
	req.Header.Set("User-Agent", "claude-code/1.0")

	resp, err := quotaHTTPClient.Do(req)
	if err != nil {
		if errors.Is(err, context.DeadlineExceeded) {
			base.Status = "error"
			base.ErrorCode = "timeout"
			base.Error = "Claude usage request timed out"
			return base
		}
		base.Status = "error"
		base.ErrorCode = "fetch_failed"
		base.Error = quotaErrorSummary(err.Error(), 180)
		return base
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden {
		base.Status = "needs_login"
		base.ErrorCode = "needs_login"
		base.AuthStatus = "needs_login"
		return base
	}
	if resp.StatusCode >= 400 {
		base.Status = "error"
		base.ErrorCode = "fetch_failed"
		base.Error = fmt.Sprintf("Anthropic usage API returned HTTP %d", resp.StatusCode)
		return base
	}
	var parsed claudeOAuthUsageResp
	if err := json.Unmarshal(body, &parsed); err != nil {
		base.Status = "error"
		base.ErrorCode = "fetch_failed"
		base.Error = "Failed to parse Anthropic usage response"
		return base
	}

	addWindow := func(buckets *[]QuotaBucket, id, label, win string, w *claudeUsageWindow) {
		if w == nil || w.Utilization == nil {
			return
		}
		used := *w.Utilization
		rem := 100.0 - used
		*buckets = append(*buckets, QuotaBucket{
			ID:               id,
			Label:            label,
			Window:           win,
			UsedPercent:      ptrFloat(used),
			RemainingPercent: ptrFloat(rem),
			ResetAt:          strings.TrimSpace(w.ResetsAt),
		})
	}

	var buckets []QuotaBucket
	addWindow(&buckets, "five_hour", "5-Hour Limit", "5h", parsed.FiveHour)
	addWindow(&buckets, "seven_day", "Weekly Limit", "weekly", parsed.SevenDay)
	addWindow(&buckets, "seven_day_sonnet", "Weekly Sonnet", "weekly", parsed.SevenDaySonnet)
	addWindow(&buckets, "seven_day_opus", "Weekly Opus", "weekly", parsed.SevenDayOpus)
	addWindow(&buckets, "seven_day_oauth_apps", "Weekly OAuth Apps", "weekly", parsed.SevenDayOAuthApps)

	if len(buckets) > 0 {
		base.Groups = []QuotaGroup{{
			ID:      "claude",
			Name:    "Claude",
			Buckets: buckets,
		}}
	}
	if parsed.ExtraUsage != nil && parsed.ExtraUsage.IsEnabled {
		cb := &QuotaCreditBalance{
			Currency:   "USD",
			HasCredits: true,
		}
		if parsed.ExtraUsage.UsedCredits != nil {
			cb.Used = ptrRawFloat(*parsed.ExtraUsage.UsedCredits / 100.0)
		}
		if parsed.ExtraUsage.MonthlyLimit != nil {
			cb.Limit = ptrRawFloat(*parsed.ExtraUsage.MonthlyLimit / 100.0)
		}
		base.Credits = cb
	}
	if plan != "" {
		base.Plan = plan
	}
	base.Status = "ok"
	base.AuthStatus = "ready"
	return base
}

func queryClaudeQuota(ctx context.Context, base HarnessQuota) HarnessQuota {
	base.Source = "claude_oauth"
	if token, plan, ok := quotaClaudeTokFn(ctx); ok && token != "" {
		return fetchAnthropicOAuthQuota(ctx, token, plan, base)
	}
	if strings.TrimSpace(os.Getenv("ANTHROPIC_API_KEY")) != "" {
		base.Status = "api_key"
		base.ErrorCode = "api_key_metered"
		return base
	}
	base.Status = "needs_login"
	base.ErrorCode = "needs_login"
	base.AuthStatus = "needs_login"
	return base
}

// --- xAI Grok CLI (grok usage --json) ---

func queryGrokQuota(ctx context.Context, binPath string, base HarnessQuota) HarnessQuota {
	base.Source = "grok_cli"
	if strings.TrimSpace(os.Getenv("XAI_API_KEY")) != "" && base.AuthStatus == "ready" {
		// Check if user only has API key (no ~/.grok/auth.json)
		home, _ := os.UserHomeDir()
		if home == "" || !nonEmptyFile(filepath.Join(home, ".grok", "auth.json")) {
			base.Status = "api_key"
			base.ErrorCode = "api_key_metered"
			return base
		}
	}
	code, stdout, stderr, err := quotaExecFunc(ctx, binPath, "usage", "--json")
	combined := strings.TrimSpace(string(stdout) + "\n" + string(stderr))
	if err != nil || code != 0 {
		low := strings.ToLower(combined)
		if strings.Contains(low, "run /usage inside grok") || strings.Contains(low, "can't show your plan's usage here yet") {
			base.Status = "unsupported"
			base.ErrorCode = "quota_unsupported"
			base.Error = quotaErrorSummary(combined, 180)
			return base
		}
		if isAuthErrorText(combined) || base.AuthStatus == "needs_login" {
			base.Status = "needs_login"
			base.ErrorCode = "needs_login"
			base.AuthStatus = "needs_login"
			return base
		}
		if errors.Is(err, context.DeadlineExceeded) {
			base.Status = "error"
			base.ErrorCode = "timeout"
			base.Error = "grok usage timed out"
			return base
		}
		base.Status = "error"
		base.ErrorCode = "fetch_failed"
		base.Error = quotaErrorSummary(combined, 180)
		return base
	}
	rawJSON := extractJSONObject(stdout)
	if len(rawJSON) == 0 {
		base.Status = "unsupported"
		base.ErrorCode = "quota_unsupported"
		return base
	}
	var raw map[string]any
	if json.Unmarshal(rawJSON, &raw) != nil {
		base.Status = "error"
		base.ErrorCode = "fetch_failed"
		base.Error = "Failed to parse grok usage JSON"
		return base
	}
	if plan, ok := raw["plan"].(string); ok && strings.TrimSpace(plan) != "" {
		base.Plan = strings.TrimSpace(plan)
	}
	var buckets []QuotaBucket
	if pct, ok := toFloat(raw["usedPercent"]); ok {
		buckets = append(buckets, QuotaBucket{
			ID:               "grok-plan",
			Label:            "Plan Usage",
			UsedPercent:      ptrFloat(pct),
			RemainingPercent: ptrFloat(100.0 - pct),
			ResetAt:          stringField(raw, "resetAt", "resetsAt", "reset_time"),
		})
	} else if rem, ok := toFloat(raw["remainingPercent"]); ok {
		buckets = append(buckets, QuotaBucket{
			ID:               "grok-plan",
			Label:            "Plan Usage",
			UsedPercent:      ptrFloat(100.0 - rem),
			RemainingPercent: ptrFloat(rem),
			ResetAt:          stringField(raw, "resetAt", "resetsAt", "reset_time"),
		})
	}
	if len(buckets) > 0 {
		base.Groups = []QuotaGroup{{ID: "grok", Name: "Grok", Buckets: buckets}}
		base.Status = "ok"
		base.AuthStatus = "ready"
		return base
	}
	base.Status = "unsupported"
	base.ErrorCode = "quota_unsupported"
	return base
}

// --- DeepSeek Harness (dsh -> DeepSeek /user/balance API) ---

type deepseekBalanceResp struct {
	IsAvailable  bool `json:"is_available"`
	BalanceInfos []struct {
		Currency        string `json:"currency"`
		TotalBalance    string `json:"total_balance"`
		GrantedBalance  string `json:"granted_balance"`
		ToppedUpBalance string `json:"topped_up_balance"`
	} `json:"balance_infos"`
}

func queryDshQuota(ctx context.Context, base HarnessQuota) HarnessQuota {
	apiKey := strings.TrimSpace(os.Getenv("DEEPSEEK_API_KEY"))
	if apiKey == "" {
		base.Status = "unsupported"
		base.ErrorCode = "quota_unsupported"
		return base
	}
	base.Source = "deepseek_api"
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, deepseekBalURL, nil)
	if err != nil {
		base.Status = "error"
		base.ErrorCode = "fetch_failed"
		base.Error = err.Error()
		return base
	}
	req.Header.Set("Authorization", "Bearer "+apiKey)
	req.Header.Set("Accept", "application/json")
	resp, err := quotaHTTPClient.Do(req)
	if err != nil {
		if errors.Is(err, context.DeadlineExceeded) {
			base.Status = "error"
			base.ErrorCode = "timeout"
			base.Error = "DeepSeek balance request timed out"
			return base
		}
		base.Status = "error"
		base.ErrorCode = "fetch_failed"
		base.Error = quotaErrorSummary(err.Error(), 180)
		return base
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden {
		base.Status = "needs_login"
		base.ErrorCode = "needs_login"
		base.AuthStatus = "needs_login"
		return base
	}
	if resp.StatusCode >= 400 {
		base.Status = "error"
		base.ErrorCode = "fetch_failed"
		base.Error = fmt.Sprintf("DeepSeek balance API returned HTTP %d", resp.StatusCode)
		return base
	}
	var parsed deepseekBalanceResp
	if err := json.Unmarshal(body, &parsed); err != nil {
		base.Status = "error"
		base.ErrorCode = "fetch_failed"
		base.Error = "Failed to parse DeepSeek balance response"
		return base
	}
	if len(parsed.BalanceInfos) > 0 {
		info := parsed.BalanceInfos[0]
		cb := &QuotaCreditBalance{
			Currency:     strings.TrimSpace(info.Currency),
			HasCredits:   parsed.IsAvailable,
			DisplayValue: strings.TrimSpace(info.TotalBalance),
		}
		if f, perr := strconv.ParseFloat(strings.TrimSpace(info.TotalBalance), 64); perr == nil {
			cb.Balance = ptrRawFloat(f)
		}
		base.Credits = cb
	}
	base.Status = "ok"
	base.AuthStatus = "ready"
	return base
}

// --- Pi Coding Agent (pi) ---

func queryPiQuota(ctx context.Context, base HarnessQuota) HarnessQuota {
	agentDir := strings.TrimSpace(os.Getenv("PI_CODING_AGENT_DIR"))
	if agentDir == "" {
		if home, err := os.UserHomeDir(); err == nil && home != "" {
			agentDir = filepath.Join(home, ".pi", "agent")
		}
	}
	if agentDir != "" {
		if data, err := os.ReadFile(filepath.Join(agentDir, "auth.json")); err == nil && len(data) > 0 {
			var authMap map[string]map[string]any
			if json.Unmarshal(data, &authMap) == nil {
				if anth, ok := authMap["anthropic"]; ok {
					if tok := stringField(anth, "access", "accessToken", "access_token"); tok != "" && stringField(anth, "type") == "oauth" {
						base.Source = "claude_oauth"
						return fetchAnthropicOAuthQuota(ctx, tok, "", base)
					}
				}
				if len(authMap) > 0 {
					base.Status = "api_key"
					base.ErrorCode = "api_key_metered"
					return base
				}
			}
		}
	}
	base.Status = "unsupported"
	base.ErrorCode = "quota_unsupported"
	return base
}

func extractJSONObject(raw []byte) []byte {
	s := strings.TrimSpace(string(raw))
	start := strings.IndexByte(s, '{')
	end := strings.LastIndexByte(s, '}')
	if start < 0 || end <= start {
		return nil
	}
	return []byte(s[start : end+1])
}

func toFloat(v any) (float64, bool) {
	switch n := v.(type) {
	case float64:
		return n, true
	case int:
		return float64(n), true
	case json.Number:
		f, err := n.Float64()
		return f, err == nil
	default:
		return 0, false
	}
}

func stringField(m map[string]any, keys ...string) string {
	for _, k := range keys {
		if v, ok := m[k].(string); ok && strings.TrimSpace(v) != "" {
			return strings.TrimSpace(v)
		}
	}
	return ""
}

func quotaErrorSummary(s string, max int) string {
	s = strings.TrimSpace(s)
	if idx := strings.IndexAny(s, "\r\n"); idx >= 0 {
		s = strings.TrimSpace(s[:idx])
	}
	runes := []rune(s)
	if max > 0 && len(runes) > max {
		return string(runes[:max]) + "..."
	}
	return s
}
