package config

import (
	"bot-hub/internal/project"
	"errors"
	"fmt"
	"net/url"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/robfig/cron/v3"
)

var cronParser = cron.NewParser(
	cron.SecondOptional |
		cron.Minute |
		cron.Hour |
		cron.Dom |
		cron.Month |
		cron.Dow |
		cron.Descriptor,
)

// ParseCron parses a 5-field standard cron expression, 6-field second-level cron expression, or @every/@daily descriptor.
func ParseCron(expr string) (cron.Schedule, error) {
	return cronParser.Parse(strings.TrimSpace(expr))
}

// ResolveLocation parses an optional IANA timezone name, falling back to time.Local when empty.
func ResolveLocation(tz string) (*time.Location, error) {
	tz = strings.TrimSpace(tz)
	if tz == "" {
		return time.Local, nil
	}
	loc, err := time.LoadLocation(tz)
	if err != nil {
		return nil, fmt.Errorf("invalid timezone %q: %w", tz, err)
	}
	return loc, nil
}

// ParseRunAt parses a one-shot runAt timestamp in RFC3339 or local-in-timezone
// ("YYYY-MM-DD HH:MM" / "YYYY-MM-DDTHH:MM", optionally with ":SS") format.
func ParseRunAt(raw string, loc *time.Location) (time.Time, error) {
	v := strings.TrimSpace(raw)
	if v == "" {
		return time.Time{}, errors.New("runAt is empty")
	}
	if loc == nil {
		loc = time.Local
	}
	if t, err := time.Parse(time.RFC3339Nano, v); err == nil {
		return t, nil
	}
	if t, err := time.Parse(time.RFC3339, v); err == nil {
		return t, nil
	}
	for _, layout := range []string{
		"2006-01-02 15:04",
		"2006-01-02T15:04",
		"2006-01-02 15:04:05",
		"2006-01-02T15:04:05",
	} {
		if t, err := time.ParseInLocation(layout, v, loc); err == nil {
			return t, nil
		}
	}
	return time.Time{}, fmt.Errorf("invalid runAt %q (expected RFC3339 or YYYY-MM-DD HH:MM)", raw)
}

// Validate checks that the routine has a valid ID/name, trigger, prompt, and delivery mode.
func (s ScheduleConfig) Validate() error {
	if strings.TrimSpace(s.Name) == "" {
		return errors.New("routine name is required")
	}
	if strings.TrimSpace(s.Prompt) == "" {
		return errors.New("routine prompt is required")
	}
	if id := strings.TrimSpace(s.ID); id != "" && !botIDRe.MatchString(id) {
		return fmt.Errorf("invalid routine id %q (use letters, digits, - or _)", id)
	}
	loc, err := ResolveLocation(s.Timezone)
	if err != nil {
		return err
	}
	if s.EveryMinutes < 0 {
		return errors.New("everyMinutes must be >= 0")
	}
	if s.WatchTimeoutSec < 0 || s.WatchTimeoutSec > MaxRoutineWatchTimeoutSec {
		return fmt.Errorf("watchTimeoutSec must be between %d and %d", MinRoutineWatchTimeoutSec, MaxRoutineWatchTimeoutSec)
	}
	daily := strings.TrimSpace(s.DailyAt)
	if daily != "" {
		if !isValidDailyAt(daily) {
			return fmt.Errorf("invalid dailyAt %q (expected HH:MM)", s.DailyAt)
		}
	}
	cronExpr := strings.TrimSpace(s.Cron)
	if cronExpr != "" {
		if _, err := ParseCron(cronExpr); err != nil {
			return fmt.Errorf("invalid cron %q: %w", s.Cron, err)
		}
	}
	runAt := strings.TrimSpace(s.RunAt)
	if runAt != "" {
		if _, err := ParseRunAt(runAt, loc); err != nil {
			return err
		}
	}
	if wurl := strings.TrimSpace(s.WebhookURL); wurl != "" && !ContainsEnvRef(wurl) {
		u, err := url.ParseRequestURI(wurl)
		if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
			return fmt.Errorf("invalid webhookUrl %q (expected http:// or https:// URL)", s.WebhookURL)
		}
	}
	if s.EveryMinutes == 0 && daily == "" && cronExpr == "" && runAt == "" && !s.WebhookTrigger {
		return errors.New("at least one trigger (everyMinutes, dailyAt, cron, runAt, or webhookTrigger) is required")
	}
	switch strings.ToLower(strings.TrimSpace(s.MainDelivery)) {
	case "", RoutineDeliveryReceipt, RoutineDeliveryNotify, RoutineDeliveryNone:
	default:
		return fmt.Errorf("invalid mainDelivery %q (expected receipt, notify, or none)", s.MainDelivery)
	}
	switch strings.ToLower(strings.TrimSpace(s.FailoverPolicy)) {
	case "", RoutineFailoverAuto, RoutineFailoverPrimaryOnly, RoutineFailoverManual:
	default:
		return fmt.Errorf("invalid failoverPolicy %q (expected auto, primary_only, or manual)", s.FailoverPolicy)
	}
	if _, err := NormalizeRoutinePermissionMode(s.PermissionMode); err != nil {
		return err
	}
	return nil
}

func isValidDailyAt(v string) bool {
	if len(v) != 5 || v[2] != ':' {
		return false
	}
	hh, err1 := strconv.Atoi(v[:2])
	mm, err2 := strconv.Atoi(v[3:])
	return err1 == nil && err2 == nil && hh >= 0 && hh <= 23 && mm >= 0 && mm <= 59
}

func slugifyRoutineID(name string) string {
	lower := strings.ToLower(strings.TrimSpace(name))
	var b strings.Builder
	prevDash := false
	for _, r := range lower {
		isAlnum := (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') || r == '_'
		if isAlnum {
			b.WriteRune(r)
			prevDash = false
		} else if !prevDash && b.Len() > 0 {
			b.WriteByte('-')
			prevDash = true
		}
	}
	slug := strings.Trim(b.String(), "-")
	if slug == "" {
		return "routine"
	}
	return slug
}

var (
	envRefRe   = regexp.MustCompile(`\$\{([A-Z0-9_]+)\}`)
	botIDRe    = regexp.MustCompile(`^[a-zA-Z0-9_-]+$`)
	botColorRe = regexp.MustCompile(`^#[0-9a-fA-F]{6}$`)
	nodeIDRe   = regexp.MustCompile(`^[a-zA-Z0-9._-]+$`)
	deskSlotRe = regexp.MustCompile(`^[a-zA-Z0-9_-]{1,64}$`)
)

// ValidBotAvatars lists the supported built-in bot avatar shapes.
var ValidBotAvatars = []string{"blob", "pebble-1", "pebble-2", "pebble-3", "pebble-4", "pebble-5", "pebble-6", "pebble-7"}

var legacyBotAvatarAliases = map[string]string{
	"squircle": "pebble-1",
	"cat":      "pebble-2",
	"bear":     "pebble-3",
	"cloud":    "pebble-4",
	"ghost":    "pebble-5",
	"star":     "pebble-6",
	"sprout":   "pebble-7",
}

// NormalizeBotAvatar trims, lowercases, and validates a bot avatar shape.
// An empty string is allowed and represents the default "blob" avatar.
// Legacy static avatar names are transparently mapped to their Pebble C variants.
func NormalizeBotAvatar(v string) (string, error) {
	s := strings.ToLower(strings.TrimSpace(v))
	if s == "" || s == "blob" {
		return s, nil
	}
	if mapped, ok := legacyBotAvatarAliases[s]; ok {
		return mapped, nil
	}
	for _, valid := range ValidBotAvatars {
		if s == valid {
			return s, nil
		}
	}
	return "", fmt.Errorf("invalid bot avatar %q (expected one of %s)", v, strings.Join(ValidBotAvatars, ", "))
}

// NormalizeBotColor trims, lowercases, and validates a bot hex color (#rrggbb).
// An empty string is allowed and represents the automatic palette color.
func NormalizeBotColor(v string) (string, error) {
	s := strings.ToLower(strings.TrimSpace(v))
	if s == "" {
		return "", nil
	}
	if !botColorRe.MatchString(s) {
		return "", fmt.Errorf("invalid bot color %q (expected #rrggbb)", v)
	}
	return s, nil
}

func ValidateBotID(id string) error {
	if !botIDRe.MatchString(id) {
		return fmt.Errorf("invalid bot id %q (use letters, digits, - or _)", id)
	}
	if id == "_shared" {
		return fmt.Errorf("bot id %q is reserved", id)
	}
	return nil
}

// ValidateModelID rejects excessively long or control/whitespace-containing model IDs.
// Empty string is valid and represents inheriting the hub/harness default.
func ValidateModelID(model string) error {
	if model == "" {
		return nil
	}
	if len(model) > 256 {
		return fmt.Errorf("model ID too long (max 256 characters)")
	}
	for _, r := range model {
		if r <= 0x20 || r == 0x7f {
			return fmt.Errorf("invalid model ID %q (cannot contain whitespace or control characters)", model)
		}
	}
	return nil
}

// NormalizeDesktopTarget validates and canonicalizes a bot's desktopTarget binding.
// Accepted values:
//   - "" (follow global active target)
//   - "local" (local host primary screen)
//   - "virtual:<slot>" or "local:virtual:<slot>" (local Linux virtual screen slot)
//   - "<nodeId>" (remote node default screen)
//   - "<nodeId>:virtual:<slot>" (remote Linux node virtual screen slot)
func NormalizeDesktopTarget(v string) (string, error) {
	s := strings.TrimSpace(v)
	if s == "" {
		return "", nil
	}
	if strings.EqualFold(s, "local") {
		return "local", nil
	}
	lower := strings.ToLower(s)
	if strings.HasPrefix(lower, "local:virtual:") {
		slot := strings.TrimSpace(s[len("local:virtual:"):])
		if !deskSlotRe.MatchString(slot) {
			return "", fmt.Errorf("invalid virtual screen slot %q (use 1-64 letters, digits, - or _)", slot)
		}
		return "virtual:" + slot, nil
	}
	if strings.HasPrefix(lower, "virtual:") {
		slot := strings.TrimSpace(s[len("virtual:"):])
		if !deskSlotRe.MatchString(slot) {
			return "", fmt.Errorf("invalid virtual screen slot %q (use 1-64 letters, digits, - or _)", slot)
		}
		return "virtual:" + slot, nil
	}
	if idx := strings.Index(lower, ":virtual:"); idx >= 0 {
		nodeID := strings.TrimSpace(s[:idx])
		slot := strings.TrimSpace(s[idx+len(":virtual:"):])
		if nodeID == "" || strings.EqualFold(nodeID, "local") || !nodeIDRe.MatchString(nodeID) {
			return "", fmt.Errorf("invalid desktop node id %q", nodeID)
		}
		if !deskSlotRe.MatchString(slot) {
			return "", fmt.Errorf("invalid virtual screen slot %q (use 1-64 letters, digits, - or _)", slot)
		}
		return nodeID + ":virtual:" + slot, nil
	}
	if strings.Contains(s, ":") || !nodeIDRe.MatchString(s) {
		return "", fmt.Errorf("invalid desktopTarget %q", v)
	}
	return s, nil
}

// NormalizeBrowserMode validates and normalizes a bot's browser isolation mode.
// "" and "auto" normalize to ""; "isolated" and "attach" are preserved.
func NormalizeBrowserMode(v string) (string, error) {
	s := strings.ToLower(strings.TrimSpace(v))
	switch s {
	case "", "auto":
		return "", nil
	case "isolated", "attach":
		return s, nil
	default:
		return "", fmt.Errorf("invalid browserMode %q (expected auto, isolated, or attach)", v)
	}
}

// NormalizePermissionMode validates and normalizes a permission mode.
// Empty string is preserved (meaning inherit / default). Legacy "edit" is
// normalized to "ask" for backward compatibility.
func NormalizePermissionMode(v string) (string, error) {
	s := strings.ToLower(strings.TrimSpace(v))
	switch s {
	case "":
		return "", nil
	case PermissionModeAuto:
		return PermissionModeAuto, nil
	case PermissionModeAsk, "edit":
		return PermissionModeAsk, nil
	case PermissionModePlan:
		return PermissionModePlan, nil
	default:
		return "", fmt.Errorf("invalid permissionMode %q (expected auto, ask, or plan)", v)
	}
}

// NormalizeRoutinePermissionMode validates and normalizes a routine's unattended permission override.
func NormalizeRoutinePermissionMode(v string) (string, error) {
	s := strings.ToLower(strings.TrimSpace(v))
	switch s {
	case "", PermissionModeAuto, PermissionModePlan:
		return s, nil
	default:
		return "", fmt.Errorf("invalid routine permissionMode %q (expected empty, auto, or plan)", v)
	}
}

// NormalizeMemoryCoexistence validates and normalizes memory coexistence mode ("auto" or "isolated").
func NormalizeMemoryCoexistence(v string) (string, error) {
	s := strings.ToLower(strings.TrimSpace(v))
	switch s {
	case "", MemoryCoexistenceAuto:
		return MemoryCoexistenceAuto, nil
	case MemoryCoexistenceIsolated:
		return MemoryCoexistenceIsolated, nil
	default:
		return "", fmt.Errorf("invalid memory coexistence %q (expected auto or isolated)", v)
	}
}

// ValidateMemoryConfig checks MemoryConfig fields, dream schedule, and optional embedding endpoint.
func ValidateMemoryConfig(m *MemoryConfig) error {
	if m == nil {
		return nil
	}
	if _, err := NormalizeMemoryCoexistence(m.Coexistence); err != nil {
		return err
	}
	if m.SnapshotMaxChars < 0 {
		return errors.New("memory snapshotMaxChars must be >= 0")
	}
	if m.Dream != nil {
		if d := strings.TrimSpace(m.Dream.DailyAt); d != "" && !isValidDailyAt(d) {
			return fmt.Errorf("invalid memory dream dailyAt %q (expected HH:MM)", m.Dream.DailyAt)
		}
		if dm := strings.TrimSpace(m.Dream.Model); dm != "" && !ContainsEnvRef(dm) {
			if err := ValidateModelID(dm); err != nil {
				return fmt.Errorf("invalid memory dream model: %w", err)
			}
		}
		if m.Dream.MinNewMessages < 0 {
			return errors.New("memory dream minNewMessages must be >= 0")
		}
	}
	if m.Embedding != nil {
		if p := strings.ToLower(strings.TrimSpace(m.Embedding.Provider)); p != "" && p != MemoryEmbedProviderCustom && p != MemoryEmbedProviderLocal {
			return fmt.Errorf("invalid memory embedding provider %q (expected custom or local)", m.Embedding.Provider)
		}
		if lm := strings.ToLower(strings.TrimSpace(m.Embedding.LocalModel)); lm != "" {
			switch lm {
			case "embeddinggemma-300m", "qwen3-embedding-0.6b":
			default:
				return fmt.Errorf("invalid memory embedding localModel %q (expected embeddinggemma-300m or qwen3-embedding-0.6b)", m.Embedding.LocalModel)
			}
		}
		if m.Embedding.IdleTimeoutSec < 0 || m.Embedding.IdleTimeoutSec > MaxMemoryEmbedIdleSec {
			return fmt.Errorf("memory embedding idleTimeoutSec must be between 0 and %d", MaxMemoryEmbedIdleSec)
		}
		if mirror := strings.TrimSpace(m.Embedding.MirrorURL); mirror != "" && !ContainsEnvRef(mirror) {
			u, err := url.ParseRequestURI(mirror)
			if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
				return fmt.Errorf("invalid memory embedding mirrorUrl %q (expected http:// or https:// URL)", m.Embedding.MirrorURL)
			}
		}
		if base := strings.TrimSpace(m.Embedding.BaseURL); base != "" && !ContainsEnvRef(base) {
			u, err := url.ParseRequestURI(base)
			if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
				return fmt.Errorf("invalid memory embedding baseUrl %q (expected http:// or https:// URL)", m.Embedding.BaseURL)
			}
		}
		if em := strings.TrimSpace(m.Embedding.Model); em != "" && !ContainsEnvRef(em) {
			if err := ValidateModelID(em); err != nil {
				return fmt.Errorf("invalid memory embedding model: %w", err)
			}
		}
	}
	return nil
}

// ValidateSessionContextConfig checks SessionContextConfig bounds.
func ValidateSessionContextConfig(sc *SessionContextConfig) error {
	if sc == nil {
		return nil
	}
	if sc.RecentMessages != nil && (*sc.RecentMessages < 0 || *sc.RecentMessages > MaxSessionRecentMessages) {
		return fmt.Errorf("sessionContext recentMessages must be between 0 and %d", MaxSessionRecentMessages)
	}
	if sc.MinRotateTokens < 0 || sc.MinRotateTokens > MaxSessionMinRotateTokens {
		return fmt.Errorf("sessionContext minRotateTokens must be between 0 and %d", MaxSessionMinRotateTokens)
	}
	if sc.SeedMaxChars < 0 || sc.SeedMaxChars > MaxSessionSeedMaxChars {
		return fmt.Errorf("sessionContext seedMaxChars must be between 0 and %d", MaxSessionSeedMaxChars)
	}
	if sc.FallbackTTLSec < 0 || sc.FallbackTTLSec > MaxSessionFallbackTTLSec {
		return fmt.Errorf("sessionContext fallbackTtlSec must be between 0 and %d", MaxSessionFallbackTTLSec)
	}
	if sc.ContextWindowTokens < 0 || (sc.ContextWindowTokens > 0 && (sc.ContextWindowTokens < MinSessionContextWindowTokens || sc.ContextWindowTokens > MaxSessionContextWindowTokens)) {
		return fmt.Errorf("sessionContext contextWindowTokens must be 0 or between %d and %d", MinSessionContextWindowTokens, MaxSessionContextWindowTokens)
	}
	if sc.AutoCompactThresholdPct < 0 || (sc.AutoCompactThresholdPct > 0 && (sc.AutoCompactThresholdPct < MinSessionAutoCompactThreshold || sc.AutoCompactThresholdPct > MaxSessionAutoCompactThreshold)) {
		return fmt.Errorf("sessionContext autoCompactThresholdPct must be 0 or between %d and %d", MinSessionAutoCompactThreshold, MaxSessionAutoCompactThreshold)
	}
	for _, h := range sc.AutoCompactHarnesses {
		norm := strings.ToLower(strings.TrimSpace(h))
		if norm == "" {
			continue
		}
		if len(norm) > 64 {
			return fmt.Errorf("sessionContext autoCompactHarnesses entry %q is too long", h)
		}
		for _, r := range norm {
			if !((r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') || r == '-' || r == '_') {
				return fmt.Errorf("sessionContext autoCompactHarnesses entry %q contains invalid characters", h)
			}
		}
	}
	return nil
}

// ValidateProjectConfig checks a ProjectConfig while allowing `${VAR}` environment
// references in relay.url and upstream.url (never expanding env refs on API input).
func ValidateProjectConfig(p project.ProjectConfig) error {
	if err := project.ValidateProjectID(p.ID); err != nil {
		return err
	}
	if p.RootCommit != "" {
		if err := project.ValidateRootCommit(p.RootCommit); err != nil {
			return err
		}
	}
	if p.DefaultBranch != "" {
		branch := strings.TrimSpace(p.DefaultBranch)
		if strings.HasPrefix(branch, "-") || project.ValidateRefName("refs/heads/"+branch) != nil {
			return &project.Error{
				Code:    project.ErrCodeInvalidConfig,
				Message: fmt.Sprintf("invalid defaultBranch %q", p.DefaultBranch),
			}
		}
	}
	mode := strings.ToLower(strings.TrimSpace(p.Relay.Mode))
	switch mode {
	case "", project.RelayModeHubMirror:
	case project.RelayModeExternal:
		rawURL := strings.TrimSpace(p.Relay.URL)
		if rawURL == "" {
			return &project.Error{
				Code:    project.ErrCodeInvalidConfig,
				Message: "relay.url is required when relay.mode is external",
			}
		}
		if !ContainsEnvRef(rawURL) {
			if err := project.ValidateRemoteURL(rawURL); err != nil {
				return err
			}
		}
	default:
		return &project.Error{
			Code:    project.ErrCodeInvalidConfig,
			Message: fmt.Sprintf("invalid relay.mode %q (expected hub_mirror or external)", p.Relay.Mode),
		}
	}
	if rawURL := strings.TrimSpace(p.Relay.URL); rawURL != "" && mode != project.RelayModeExternal && !ContainsEnvRef(rawURL) {
		if err := project.ValidateRemoteURL(rawURL); err != nil {
			return err
		}
	}
	if _, err := project.NormalizeRefNamespace(p.Relay.RefNamespace); err != nil {
		return err
	}
	if err := project.ValidateCredEnvVar(p.Relay.CredEnvVar); err != nil {
		return err
	}
	if p.Upstream != nil {
		if rawURL := strings.TrimSpace(p.Upstream.URL); rawURL != "" && !ContainsEnvRef(rawURL) {
			if err := project.ValidateRemoteURL(rawURL); err != nil {
				return err
			}
		}
		if err := project.ValidateCredEnvVar(p.Upstream.CredEnvVar); err != nil {
			return err
		}
		if p.Upstream.IntervalSec < 0 {
			return &project.Error{
				Code:    project.ErrCodeInvalidConfig,
				Message: "upstream.intervalSec must be >= 0",
			}
		}
	}
	if p.Sync.IntervalSec < 0 {
		return &project.Error{
			Code:    project.ErrCodeInvalidConfig,
			Message: "sync.intervalSec must be >= 0",
		}
	}
	if err := project.ValidateAutoFastForward(p.Sync.AutoFastForward); err != nil {
		return err
	}
	return nil
}

// ValidateProjects checks all ProjectConfig entries and rejects duplicate IDs.
func ValidateProjects(projects []project.ProjectConfig) error {
	seen := make(map[string]struct{}, len(projects))
	for _, p := range projects {
		if err := ValidateProjectConfig(p); err != nil {
			return err
		}
		if _, dup := seen[p.ID]; dup {
			return &project.Error{
				Code:    project.ErrCodeInvalidConfig,
				Message: fmt.Sprintf("duplicate project id %q", p.ID),
			}
		}
		seen[p.ID] = struct{}{}
	}
	return nil
}

// ValidateNodeWorkspaceConfig validates optional project sync binding fields on a workspace.
func ValidateNodeWorkspaceConfig(ws NodeWorkspaceConfig) error {
	if pid := strings.TrimSpace(ws.ProjectID); pid != "" {
		if err := project.ValidateProjectID(pid); err != nil {
			return err
		}
	}
	if err := project.ValidateAutoFastForward(ws.AutoFastForward); err != nil {
		return err
	}
	if rc := strings.TrimSpace(ws.RootCommit); rc != "" {
		if err := project.ValidateRootCommit(rc); err != nil {
			return err
		}
	}
	if u := strings.TrimSpace(ws.UpstreamURL); u != "" && !ContainsEnvRef(u) {
		if err := project.ValidateRemoteURL(u); err != nil {
			return err
		}
	}
	return nil
}

// NormalizeBot fills defaults and validates normalized bot fields without
// expanding ${VAR} references from untrusted API-submitted input.
func NormalizeBot(b *BotConfig, cfg *HubConfig) {
	normalizeBot(b, cfg, false)
}

func normalizeBot(b *BotConfig, cfg *HubConfig, expand bool) {
	if b.Name == "" {
		b.Name = b.ID
	}
	if avatar, err := NormalizeBotAvatar(b.Avatar); err == nil {
		b.Avatar = avatar
	}
	if color, err := NormalizeBotColor(b.Color); err == nil {
		b.Color = color
	}
	if dt, err := NormalizeDesktopTarget(b.DesktopTarget); err == nil {
		b.DesktopTarget = dt
	}
	if bm, err := NormalizeBrowserMode(b.BrowserMode); err == nil {
		b.BrowserMode = bm
	}
	if pm, err := NormalizePermissionMode(b.PermissionMode); err == nil {
		b.PermissionMode = pm
	}
	if b.PermissionMode == "" && b.AutoApprove == nil && cfg != nil {
		if defPM := cfg.EffectiveDefaultPermissionMode(); defPM != PermissionModeAuto {
			b.PermissionMode = defPM
		}
	}
	if b.Harness == "" {
		b.Harness = cfg.EffectiveDefaultHarness()
	}
	if expand {
		b.Model = strings.TrimSpace(expandEnv(b.Model))
	} else {
		b.Model = strings.TrimSpace(b.Model)
	}
	b.ModelInherited = b.Model == ""
	if b.ModelInherited {
		b.Model = cfg.DefaultModelFor(b.Harness)
	}
	if b.TimeoutSec <= 0 {
		b.TimeoutSec = 300
	}
	if b.Workspace == "" {
		b.Workspace = filepath.Join("./workspaces", b.ID)
	}
	b.Workspace = absFrom(cfg.ProjectRoot, b.Workspace)

	if expand {
		for k, v := range b.Env {
			b.Env[k] = expandEnv(v)
		}
	}
	b.Schedules = normalizeSchedules(b.Schedules, expand)
}

// NormalizeSchedules normalizes IDs and delivery modes across a bot's schedules,
// preserving unique IDs without expanding ${VAR} references on API input.
func NormalizeSchedules(in []ScheduleConfig) []ScheduleConfig {
	return normalizeSchedules(in, false)
}

func normalizeSchedules(in []ScheduleConfig, expand bool) []ScheduleConfig {
	if len(in) == 0 {
		return nil
	}
	out := make([]ScheduleConfig, len(in))
	usedIDs := make(map[string]int, len(in))
	for j, sc := range in {
		sc.Name = strings.TrimSpace(sc.Name)
		sc.DailyAt = strings.TrimSpace(sc.DailyAt)
		sc.Cron = strings.TrimSpace(sc.Cron)
		sc.RunAt = strings.TrimSpace(sc.RunAt)
		sc.Timezone = strings.TrimSpace(sc.Timezone)
		sc.WatchCommand = strings.TrimSpace(sc.WatchCommand)
		if expand {
			sc.WebhookSecret = strings.TrimSpace(expandEnv(sc.WebhookSecret))
			sc.WebhookURL = strings.TrimSpace(expandEnv(sc.WebhookURL))
			sc.Model = strings.TrimSpace(expandEnv(sc.Model))
		} else {
			sc.WebhookSecret = strings.TrimSpace(sc.WebhookSecret)
			sc.WebhookURL = strings.TrimSpace(sc.WebhookURL)
			sc.Model = strings.TrimSpace(sc.Model)
		}
		sc.MainDelivery = sc.EffectiveMainDelivery()
		if rpm, err := NormalizeRoutinePermissionMode(sc.PermissionMode); err == nil {
			sc.PermissionMode = rpm
		}
		baseID := sc.EffectiveID()
		if n, exists := usedIDs[baseID]; exists {
			n++
			usedIDs[baseID] = n
			baseID = fmt.Sprintf("%s-%d", sc.EffectiveID(), n)
			for usedIDs[baseID] > 0 {
				n++
				baseID = fmt.Sprintf("%s-%d", sc.EffectiveID(), n)
			}
		}
		usedIDs[baseID] = 1
		sc.ID = baseID
		out[j] = sc
	}
	return out
}
