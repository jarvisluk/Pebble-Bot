package config

import (
	"bot-hub/internal/project"
	"bot-hub/internal/protocol"
	"cmp"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/robfig/cron/v3"
	"net/url"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unicode"
	"unicode/utf8"
)

var (
	cronParser     = cron.NewParser(cron.SecondOptional | cron.Minute | cron.Hour | cron.Dom | cron.Month | cron.Dow | cron.Descriptor)
	cronCache      sync.Map // map[string]cron.Schedule (bounded valid schedules)
	cronCacheCount atomic.Int32
	locationCache  sync.Map // map[string]*time.Location (only valid IANA timezones)
)

const maxCronCacheEntries = 256

func ParseCron(expr string) (cron.Schedule, error) {
	trimmed := strings.TrimSpace(expr)
	if v, ok := cronCache.Load(trimmed); ok {
		return v.(cron.Schedule), nil
	}
	sched, err := cronParser.Parse(trimmed)
	if err != nil {
		return nil, err
	}
	if cronCacheCount.Load() < maxCronCacheEntries {
		if _, loaded := cronCache.LoadOrStore(trimmed, sched); !loaded {
			cronCacheCount.Add(1)
		}
	}
	return sched, nil
}
func ResolveLocation(tz string) (*time.Location, error) {
	if tz = strings.TrimSpace(tz); tz == "" {
		return time.Local, nil
	}
	if tz == "UTC" {
		return time.UTC, nil
	}
	if v, ok := locationCache.Load(tz); ok {
		return v.(*time.Location), nil
	}
	loc, err := time.LoadLocation(tz)
	if err != nil {
		return nil, fmt.Errorf("invalid timezone %q: %w", tz, err)
	}
	locationCache.Store(tz, loc)
	return loc, nil
}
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
	for _, layout := range []string{"2006-01-02 15:04", "2006-01-02T15:04", "2006-01-02 15:04:05", "2006-01-02T15:04:05"} {
		if t, err := time.ParseInLocation(layout, v, loc); err == nil {
			return t, nil
		}
	}
	return time.Time{}, fmt.Errorf("invalid runAt %q (expected RFC3339 or YYYY-MM-DD HH:MM)", raw)
}
func jsonStructFieldNames(t reflect.Type) map[string]bool {
	out := make(map[string]bool, t.NumField())
	for i := 0; i < t.NumField(); i++ {
		tag := t.Field(i).Tag.Get("json")
		if tag == "" || tag == "-" {
			continue
		}
		name := strings.Split(tag, ",")[0]
		if name != "" && name != "-" {
			out[name] = true
		}
	}
	return out
}

var (
	knownHubConfigKeys      = jsonStructFieldNames(reflect.TypeOf(HubConfig{}))
	knownScheduleConfigKeys = jsonStructFieldNames(reflect.TypeOf(ScheduleConfig{}))
	legacyAllowedHubKeys    = map[string]bool{
		"$schema":  true,
		"comment":  true,
		"_comment": true,
	}
)

func ValidateConfigSchemaAndUnknownFields(rawBytes []byte, cfg *HubConfig) (warnings []string, vetoReason string) {
	if cfg != nil && cfg.SchemaVersion > CurrentConfigSchemaVersion {
		vetoReason = fmt.Sprintf("schema_version_too_new: bots.json schemaVersion %d > supported %d", cfg.SchemaVersion, CurrentConfigSchemaVersion)
	}
	if cfg != nil {
		if tz := strings.TrimSpace(cfg.DefaultTimezone); tz != "" {
			if _, err := NormalizeTimezone(tz); err != nil {
				warnings = append(warnings, fmt.Sprintf("invalid defaultTimezone %q: %v", tz, err))
			}
		}
	}
	var root map[string]json.RawMessage
	if err := json.Unmarshal(rawBytes, &root); err != nil {
		return nil, vetoReason
	}
	for k := range root {
		if !knownHubConfigKeys[k] && !legacyAllowedHubKeys[k] {
			warnings = append(warnings, fmt.Sprintf("unknown top-level config field %q", k))
		}
	}
	if rawBots, ok := root["bots"]; ok {
		var bots []map[string]json.RawMessage
		if json.Unmarshal(rawBots, &bots) == nil {
			for bi, bot := range bots {
				rawScheds, ok := bot["schedules"]
				if !ok {
					continue
				}
				var scheds []map[string]json.RawMessage
				if json.Unmarshal(rawScheds, &scheds) != nil {
					continue
				}
				for si, sc := range scheds {
					for k := range sc {
						if !knownScheduleConfigKeys[k] {
							msg := fmt.Sprintf("unknown_schedule_field: bots[%d].schedules[%d] contains unsupported field %q", bi, si, k)
							warnings = append(warnings, msg)
							if vetoReason == "" {
								vetoReason = msg
							}
						}
					}
				}
			}
		}
	}
	return warnings, vetoReason
}

func (s ScheduleConfig) Validate() error {
	if strings.TrimSpace(s.Name) == "" {
		return errors.New("routine name is required")
	}
	if strings.TrimSpace(s.Prompt) == "" {
		return errors.New("routine prompt is required")
	}
	if id := strings.TrimSpace(s.ID); id != "" && !isBotIDValid(id) {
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
		if u, err := url.ParseRequestURI(wurl); err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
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
	if td := strings.TrimSpace(s.TargetDevice); td != "" {
		cleanTD := td
		lowerTD := strings.ToLower(cleanTD)
		if strings.HasPrefix(lowerTD, "host:") {
			cleanTD = strings.TrimSpace(cleanTD[len("host:"):])
		} else if strings.HasPrefix(lowerTD, "node:") {
			cleanTD = strings.TrimSpace(cleanTD[len("node:"):])
		}
		if cleanTD == "" || (!strings.EqualFold(cleanTD, "auto") && !strings.EqualFold(cleanTD, "local") && !isNodeIDValid(cleanTD)) {
			return fmt.Errorf("invalid targetDevice %q (use device id, local, or auto)", s.TargetDevice)
		}
	}
	if _, err := NormalizeEnvRefs(s.EnvRefs); err != nil {
		return err
	}
	if _, err := NormalizeBinList(s.RequiresBins); err != nil {
		return err
	}
	if _, err := NormalizeSetupCommand(s.SetupCommand); err != nil {
		return err
	}
	if _, err := NormalizeWorkloadKey(s.WorkloadKey); err != nil {
		return err
	}
	switch strings.ToLower(strings.TrimSpace(s.FailoverPolicy)) {
	case "", RoutineFailoverAuto, RoutineFailoverPrimaryOnly, RoutineFailoverManual:
	default:
		return fmt.Errorf("invalid failoverPolicy %q (expected auto, primary_only, or manual)", s.FailoverPolicy)
	}
	switch strings.ToLower(strings.TrimSpace(s.OnError)) {
	case "", RoutineOnErrorNotify, RoutineOnErrorTriage, RoutineOnErrorAutoHeal:
	default:
		return fmt.Errorf("invalid onError %q (expected notify, triage, or auto_heal)", s.OnError)
	}
	if _, err := NormalizeRoutinePermissionMode(s.PermissionMode); err != nil {
		return err
	}
	if model := strings.TrimSpace(s.Model); model != "" && !ContainsEnvRef(model) {
		if err := ValidateModelID(model); err != nil {
			return err
		}
	}
	return nil
}
func isValidDailyAt(v string) bool {
	if len(v) != 5 || v[2] != ':' {
		return false
	}
	h0, h1, m0, m1 := v[0], v[1], v[3], v[4]
	if h0 < '0' || h0 > '9' || h1 < '0' || h1 > '9' || m0 < '0' || m0 > '9' || m1 < '0' || m1 > '9' {
		return false
	}
	hh := int(h0-'0')*10 + int(h1-'0')
	mm := int(m0-'0')*10 + int(m1-'0')
	return hh <= 23 && mm <= 59
}
func slugifyRoutineID(name string) string {
	trimmed := strings.TrimSpace(name)
	if trimmed == "" {
		return "routine"
	}
	var b strings.Builder
	b.Grow(len(trimmed))
	prevDash := false
	for i := 0; i < len(trimmed); i++ {
		c := trimmed[i]
		if c < 0x80 {
			if c >= 'A' && c <= 'Z' {
				c += 'a' - 'A'
			}
			if (c >= 'a' && c <= 'z') || (c >= '0' && c <= '9') || c == '_' {
				b.WriteByte(c)
				prevDash = false
			} else if !prevDash && b.Len() > 0 {
				b.WriteByte('-')
				prevDash = true
			}
		} else {
			// Non-ASCII UTF-8 rune: decode width and treat as separator.
			_, width := utf8.DecodeRuneInString(trimmed[i:])
			if width > 1 {
				i += width - 1
			}
			if !prevDash && b.Len() > 0 {
				b.WriteByte('-')
				prevDash = true
			}
		}
	}
	slug := strings.TrimRight(b.String(), "-")
	return cmp.Or(slug, "routine")
}

var ValidBotAvatars = []string{"blob", "pebble-1", "pebble-2", "pebble-3", "pebble-4", "pebble-5", "pebble-6", "pebble-7"}
var legacyBotAvatarAliases = map[string]string{"squircle": "pebble-1", "cat": "pebble-2", "bear": "pebble-3", "cloud": "pebble-4", "ghost": "pebble-5", "star": "pebble-6", "sprout": "pebble-7"}

const generatedBotAvatarChars = "abcdefghijklmnopqrstuvwxyz0123456789"

func isASCIIAlphaNumDashUnderscore(s string) bool {
	if len(s) == 0 {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		if !((c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9') || c == '_' || c == '-') {
			return false
		}
	}
	return true
}

func isBotIDValid(s string) bool {
	return isASCIIAlphaNumDashUnderscore(s)
}

func isDeskSlotValid(s string) bool {
	return len(s) >= 1 && len(s) <= 64 && isASCIIAlphaNumDashUnderscore(s)
}

func ValidateVirtualSlot(slot string) error {
	s := strings.TrimSpace(slot)
	if !isDeskSlotValid(s) {
		return fmt.Errorf("invalid virtual screen slot %q (use 1-64 letters, digits, - or _)", s)
	}
	return nil
}

func isNodeIDValid(s string) bool {
	if len(s) == 0 {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		if !((c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9') || c == '.' || c == '_' || c == '-') {
			return false
		}
	}
	return true
}

func isBotColorValid(s string) bool {
	if len(s) != 7 || s[0] != '#' {
		return false
	}
	for i := 1; i < 7; i++ {
		c := s[i]
		if !((c >= '0' && c <= '9') || (c >= 'a' && c <= 'f') || (c >= 'A' && c <= 'F')) {
			return false
		}
	}
	return true
}

func isGeneratedBotAvatar(s string) bool {
	if len(s) < len("pebble:")+4 || len(s) > len("pebble:")+24 || !strings.HasPrefix(s, "pebble:") {
		return false
	}
	for i := len("pebble:"); i < len(s); i++ {
		c := s[i]
		if !((c >= 'a' && c <= 'z') || (c >= '0' && c <= '9')) {
			return false
		}
	}
	return true
}

func containsEnvRefFast(s string) bool {
	for idx := strings.Index(s, "${"); idx >= 0; {
		rest := s[idx+2:]
		end := strings.IndexByte(rest, '}')
		if end > 0 {
			valid := true
			for i := 0; i < end; i++ {
				c := rest[i]
				if !((c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9') || c == '_') {
					valid = false
					break
				}
			}
			if valid {
				return true
			}
		}
		next := strings.Index(rest, "${")
		if next < 0 {
			return false
		}
		s = rest
		idx = next
	}
	return false
}

func NormalizeBotAvatar(v string) (string, error) {
	s := strings.ToLower(strings.TrimSpace(v))
	if s == "" || s == "blob" {
		return s, nil
	}
	if mapped, ok := legacyBotAvatarAliases[s]; ok {
		return mapped, nil
	}
	if isGeneratedBotAvatar(s) {
		return s, nil
	}
	for _, valid := range ValidBotAvatars {
		if s == valid {
			return s, nil
		}
	}
	return "", fmt.Errorf("invalid bot avatar %q (expected blob, pebble:<4-24 lowercase letters or digits>, or one of %s)", v, strings.Join(ValidBotAvatars[1:], ", "))
}
func RandomBotAvatar() string {
	buf := make([]byte, 8)
	rand.Read(buf)
	for i, b := range buf {
		buf[i] = generatedBotAvatarChars[int(b)%len(generatedBotAvatarChars)]
	}
	return "pebble:" + string(buf)
}

const MaxBotTagRunes = 16

func NormalizeBotTag(v string) (string, error) {
	s := strings.TrimSpace(v)
	if s == "" {
		return "", nil
	}
	var b strings.Builder
	prevSpace := false
	for _, r := range s {
		if r == '\n' || r == '\r' || r == '\t' || unicode.IsControl(r) {
			return "", fmt.Errorf("bot tag must be a single short word without control characters")
		}
		if unicode.IsSpace(r) {
			if !prevSpace {
				b.WriteRune(' ')
				prevSpace = true
			}
			continue
		}
		prevSpace = false
		b.WriteRune(r)
	}
	clean := strings.TrimSpace(b.String())
	if utf8.RuneCountInString(clean) > MaxBotTagRunes {
		return "", fmt.Errorf("bot tag must be at most %d characters", MaxBotTagRunes)
	}
	return clean, nil
}
func NormalizeBotColor(v string) (string, error) {
	s := strings.ToLower(strings.TrimSpace(v))
	if s == "" {
		return "", nil
	}
	if !isBotColorValid(s) {
		return "", fmt.Errorf("invalid bot color %q (expected #rrggbb)", v)
	}
	return s, nil
}
func ValidateBotID(id string) error {
	if !isBotIDValid(id) {
		return fmt.Errorf("invalid bot id %q (use letters, digits, - or _)", id)
	}
	if id == "_shared" || strings.EqualFold(id, "trash") {
		return fmt.Errorf("bot id %q is reserved", id)
	}
	return nil
}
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
		if !isDeskSlotValid(slot) {
			return "", fmt.Errorf("invalid virtual screen slot %q (use 1-64 letters, digits, - or _)", slot)
		}
		return "virtual:" + slot, nil
	}
	if strings.HasPrefix(lower, "virtual:") {
		slot := strings.TrimSpace(s[len("virtual:"):])
		if !isDeskSlotValid(slot) {
			return "", fmt.Errorf("invalid virtual screen slot %q (use 1-64 letters, digits, - or _)", slot)
		}
		return "virtual:" + slot, nil
	}
	if strings.HasPrefix(lower, "host:") {
		rest := strings.TrimSpace(s[len("host:"):])
		if rest == "" {
			return "", fmt.Errorf("invalid desktopTarget %q", v)
		}
		lowerRest := strings.ToLower(rest)
		if idx := strings.Index(lowerRest, ":virtual:"); idx >= 0 {
			hostID, slot := strings.TrimSpace(rest[:idx]), strings.TrimSpace(rest[idx+len(":virtual:"):])
			if hostID == "" || strings.EqualFold(hostID, "local") || !isNodeIDValid(hostID) {
				return "", fmt.Errorf("invalid desktop host id %q", hostID)
			}
			if !isDeskSlotValid(slot) {
				return "", fmt.Errorf("invalid virtual screen slot %q (use 1-64 letters, digits, - or _)", slot)
			}
			return "host:" + hostID + ":virtual:" + slot, nil
		}
		if strings.Contains(rest, ":") || strings.EqualFold(rest, "local") || !isNodeIDValid(rest) {
			return "", fmt.Errorf("invalid desktopTarget %q", v)
		}
		return "host:" + rest, nil
	}
	if idx := strings.Index(lower, ":virtual:"); idx >= 0 {
		nodeID, slot := strings.TrimSpace(s[:idx]), strings.TrimSpace(s[idx+len(":virtual:"):])
		if nodeID == "" || strings.EqualFold(nodeID, "local") || !isNodeIDValid(nodeID) {
			return "", fmt.Errorf("invalid desktop node id %q", nodeID)
		}
		if !isDeskSlotValid(slot) {
			return "", fmt.Errorf("invalid virtual screen slot %q (use 1-64 letters, digits, - or _)", slot)
		}
		return nodeID + ":virtual:" + slot, nil
	}
	if strings.Contains(s, ":") || !isNodeIDValid(s) {
		return "", fmt.Errorf("invalid desktopTarget %q", v)
	}
	return s, nil
}
func ParseProjectTarget(v string) (projectID, nodeID string) {
	s := strings.TrimSpace(v)
	if s == "" {
		return "", ""
	}
	left, right, hasAt := strings.Cut(s, "@")
	if projectID = strings.TrimSpace(left); !hasAt {
		return projectID, ""
	}
	if nodeID = strings.TrimSpace(right); strings.EqualFold(nodeID, "local") {
		nodeID = "local"
	}
	return projectID, nodeID
}
func NormalizeProjectTarget(v string) (string, error) {
	s := strings.TrimSpace(v)
	if s == "" {
		return "", nil
	}
	if strings.Count(s, "@") > 1 {
		return "", fmt.Errorf("invalid projectTarget %q (expected <projectId> or <projectId>@<nodeId>)", v)
	}
	projID, nodeID, hasAt := strings.Cut(s, "@")
	projID = strings.TrimSpace(projID)
	if err := project.ValidateProjectID(projID); err != nil {
		return "", fmt.Errorf("invalid projectTarget %q: %w", v, err)
	}
	if !hasAt {
		return projID, nil
	}
	if nodeID = strings.TrimSpace(nodeID); nodeID == "" {
		return "", fmt.Errorf("invalid projectTarget %q: node id after @ is empty", v)
	}
	if strings.EqualFold(nodeID, "local") {
		return projID + "@local", nil
	}
	if err := project.ValidateNodeID(nodeID); err != nil {
		return "", fmt.Errorf("invalid projectTarget %q: %w", v, err)
	}
	return projID + "@" + nodeID, nil
}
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
func NormalizePriorityTier(v string) (string, error) {
	return protocol.NormalizePriorityTier(v)
}
func ValidatePriorityWeight(weight int) error {
	return protocol.ValidatePriorityWeight(weight)
}
func NormalizeRoutinePermissionMode(v string) (string, error) {
	s := strings.ToLower(strings.TrimSpace(v))
	switch s {
	case "", PermissionModeAuto, PermissionModePlan:
		return s, nil
	default:
		return "", fmt.Errorf("invalid routine permissionMode %q (expected empty, auto, or plan)", v)
	}
}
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
const ConfigAPIKeyVaultPrefix = "vault:"

// IsValidConfigVaultRef reports whether ref is a well-formed Vault item reference
// of the form "vault:<itemId>" suitable for cluster-synced config API keys.
func IsValidConfigVaultRef(ref string) bool {
	s := strings.TrimSpace(ref)
	if !strings.HasPrefix(s, ConfigAPIKeyVaultPrefix) {
		return false
	}
	id := strings.TrimSpace(strings.TrimPrefix(s, ConfigAPIKeyVaultPrefix))
	if len(id) == 0 || len(id) > 128 {
		return false
	}
	for i := 0; i < len(id); i++ {
		c := id[i]
		if !((c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9') || c == '_' || c == '-') {
			return false
		}
	}
	return true
}

func NormalizeAndValidateQuotaAlertsConfig(cfg *QuotaAlertsConfig) error {
	if cfg == nil {
		return errors.New("quota alerts config is required")
	}
	if cfg.WarnPercent < 1 || cfg.WarnPercent > 99 {
		return fmt.Errorf("warnPercent must be between 1 and 99 (got %d)", cfg.WarnPercent)
	}
	if cfg.CriticalPercent < 0 || cfg.CriticalPercent > 98 {
		return fmt.Errorf("criticalPercent must be between 0 and 98 (got %d)", cfg.CriticalPercent)
	}
	if cfg.CriticalPercent >= cfg.WarnPercent {
		return fmt.Errorf("criticalPercent (%d) must be less than warnPercent (%d)", cfg.CriticalPercent, cfg.WarnPercent)
	}
	if cfg.HysteresisPercent < 0 || cfg.HysteresisPercent > 20 {
		return fmt.Errorf("hysteresisPercent must be between 0 and 20 (got %d)", cfg.HysteresisPercent)
	}
	if cfg.BurnFastPercentPerHour < 0 || cfg.BurnFastPercentPerHour > 100 {
		return fmt.Errorf("burnFastPercentPerHour must be between 0 and 100 (got %d)", cfg.BurnFastPercentPerHour)
	}
	if cfg.DailyCap < 0 || cfg.DailyCap > 100 {
		return fmt.Errorf("dailyCap must be between 0 and 100 (got %d)", cfg.DailyCap)
	}
	switch cfg.ResetSoonMinutes {
	case 0, 15, 30, 60:
	default:
		return fmt.Errorf("resetSoonMinutes must be one of 0, 15, 30, 60 (got %d)", cfg.ResetSoonMinutes)
	}
	cfg.QuietHoursStart = strings.TrimSpace(cfg.QuietHoursStart)
	cfg.QuietHoursEnd = strings.TrimSpace(cfg.QuietHoursEnd)
	if cfg.QuietHoursStart == "" {
		cfg.QuietHoursStart = "23:00"
	}
	if cfg.QuietHoursEnd == "" {
		cfg.QuietHoursEnd = "08:00"
	}
	if !isValidDailyAt(cfg.QuietHoursStart) || !isValidDailyAt(cfg.QuietHoursEnd) {
		return errors.New("quietHoursStart and quietHoursEnd must use HH:MM format")
	}
	cleaned := make(map[string]string, len(cfg.AccountAliases))
	for k, v := range cfg.AccountAliases {
		ck := strings.TrimSpace(k)
		cv := strings.TrimSpace(v)
		if ck == "" || cv == "" {
			continue
		}
		if len(ck) > 128 || len([]rune(cv)) > 64 {
			return errors.New("accountAliases key/value exceeds maximum length")
		}
		cleaned[ck] = cv
	}
	cfg.AccountAliases = cleaned
	cfg.UpdatedAt = strings.TrimSpace(cfg.UpdatedAt)
	cfg.UpdatedBy = strings.TrimSpace(cfg.UpdatedBy)
	return nil
}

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
			if u, err := url.ParseRequestURI(mirror); err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
				return fmt.Errorf("invalid memory embedding mirrorUrl %q (expected http:// or https:// URL)", m.Embedding.MirrorURL)
			}
		}
		if base := strings.TrimSpace(m.Embedding.BaseURL); base != "" && !ContainsEnvRef(base) {
			if u, err := url.ParseRequestURI(base); err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
				return fmt.Errorf("invalid memory embedding baseUrl %q (expected http:// or https:// URL)", m.Embedding.BaseURL)
			}
		}
		if em := strings.TrimSpace(m.Embedding.Model); em != "" && !ContainsEnvRef(em) {
			if err := ValidateModelID(em); err != nil {
				return fmt.Errorf("invalid memory embedding model: %w", err)
			}
		}
		if ref := strings.TrimSpace(m.Embedding.APIKeyVaultRef); ref != "" && !IsValidConfigVaultRef(ref) {
			return fmt.Errorf("invalid memory embedding apiKeyVaultRef %q (expected vault:<itemId>)", m.Embedding.APIKeyVaultRef)
		}
	}
	return nil
}
func validateBackgroundModelConfigWithPrefix(b *BackgroundModelConfig, prefix string) error {
	if b == nil {
		return nil
	}
	if provider := strings.ToLower(strings.TrimSpace(b.Provider)); provider != "" && provider != BackgroundModelProviderHarness && provider != BackgroundModelProviderOpenAI {
		return fmt.Errorf("invalid %s provider %q (expected harness or openai)", prefix, b.Provider)
	}
	if base := strings.TrimSpace(b.BaseURL); base != "" && !ContainsEnvRef(base) {
		if u, err := url.ParseRequestURI(base); err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
			return fmt.Errorf("invalid %s baseUrl %q (expected http:// or https:// URL)", prefix, b.BaseURL)
		}
	}
	if m := strings.TrimSpace(b.Model); m != "" && !ContainsEnvRef(m) {
		if err := ValidateModelID(m); err != nil {
			return fmt.Errorf("invalid %s model: %w", prefix, err)
		}
	}
	if ref := strings.TrimSpace(b.APIKeyVaultRef); ref != "" && !IsValidConfigVaultRef(ref) {
		return fmt.Errorf("invalid %s apiKeyVaultRef %q (expected vault:<itemId>)", prefix, b.APIKeyVaultRef)
	}
	return nil
}
func ValidateBackgroundModelConfig(b *BackgroundModelConfig) error {
	return validateBackgroundModelConfigWithPrefix(b, "backgroundModel")
}
func ValidateVoicePolishModelConfig(b *BackgroundModelConfig) error {
	return validateBackgroundModelConfigWithPrefix(b, "voicePolishModel")
}
func ValidateHostLocalASRConfig(c *HostLocalASRConfig) error {
	if c == nil {
		return nil
	}
	if c.IdleTimeoutSec < 0 || c.IdleTimeoutSec > MaxVoiceASRIdleSec {
		return fmt.Errorf("node.localAsr idleTimeoutSec must be between 0 and %d", MaxVoiceASRIdleSec)
	}
	if mirror := strings.TrimSpace(c.MirrorURL); mirror != "" && !ContainsEnvRef(mirror) {
		if u, err := url.ParseRequestURI(mirror); err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
			return fmt.Errorf("invalid node.localAsr mirrorUrl %q (expected http:// or https:// URL)", c.MirrorURL)
		}
	}
	if base := strings.TrimSpace(c.BaseURL); base != "" && !ContainsEnvRef(base) {
		if u, err := url.ParseRequestURI(base); err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
			return fmt.Errorf("invalid node.localAsr baseUrl %q (expected http:// or https:// URL)", c.BaseURL)
		}
	}
	if m := strings.TrimSpace(c.Model); m != "" && !ContainsEnvRef(m) {
		if err := ValidateModelID(m); err != nil {
			return fmt.Errorf("invalid node.localAsr model: %w", err)
		}
	}
	if ref := strings.TrimSpace(c.APIKeyVaultRef); ref != "" && !IsValidConfigVaultRef(ref) {
		return fmt.Errorf("invalid node.localAsr apiKeyVaultRef %q (expected vault:<itemId>)", c.APIKeyVaultRef)
	}
	return nil
}

func ValidateHostLocalEmbedConfig(c *HostLocalEmbedConfig) error {
	if c == nil {
		return nil
	}
	if c.IdleTimeoutSec < 0 || c.IdleTimeoutSec > MaxMemoryEmbedIdleSec {
		return fmt.Errorf("node.localEmbed idleTimeoutSec must be between 0 and %d", MaxMemoryEmbedIdleSec)
	}
	if mirror := strings.TrimSpace(c.MirrorURL); mirror != "" && !ContainsEnvRef(mirror) {
		if u, err := url.ParseRequestURI(mirror); err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
			return fmt.Errorf("invalid node.localEmbed mirrorUrl %q (expected http:// or https:// URL)", c.MirrorURL)
		}
	}
	if base := strings.TrimSpace(c.BaseURL); base != "" && !ContainsEnvRef(base) {
		if u, err := url.ParseRequestURI(base); err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
			return fmt.Errorf("invalid node.localEmbed baseUrl %q (expected http:// or https:// URL)", c.BaseURL)
		}
	}
	if m := strings.TrimSpace(c.Model); m != "" && !ContainsEnvRef(m) {
		if err := ValidateModelID(m); err != nil {
			return fmt.Errorf("invalid node.localEmbed model: %w", err)
		}
	}
	if ref := strings.TrimSpace(c.APIKeyVaultRef); ref != "" && !IsValidConfigVaultRef(ref) {
		return fmt.Errorf("invalid node.localEmbed apiKeyVaultRef %q (expected vault:<itemId>)", c.APIKeyVaultRef)
	}
	return nil
}

func ValidateVoiceASRConfig(v *VoiceASRConfig) error {
	if v == nil {
		return nil
	}
	if p := strings.ToLower(strings.TrimSpace(v.Provider)); p != "" && p != VoiceASRProviderLocal && p != VoiceASRProviderCustom {
		return fmt.Errorf("invalid voiceAsr provider %q (expected local or custom)", v.Provider)
	}
	if lm := strings.ToLower(strings.TrimSpace(v.LocalModel)); lm != "" {
		switch lm {
		case "whisper-large-v3-turbo-q5", "whisper-medium-q5", "whisper-small-q5":
		default:
			return fmt.Errorf("invalid voiceAsr localModel %q (expected whisper-large-v3-turbo-q5, whisper-medium-q5, or whisper-small-q5)", v.LocalModel)
		}
	}
	if v.IdleTimeoutSec < 0 || v.IdleTimeoutSec > MaxVoiceASRIdleSec {
		return fmt.Errorf("voiceAsr idleTimeoutSec must be between 0 and %d", MaxVoiceASRIdleSec)
	}
	if mirror := strings.TrimSpace(v.MirrorURL); mirror != "" && !ContainsEnvRef(mirror) {
		if u, err := url.ParseRequestURI(mirror); err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
			return fmt.Errorf("invalid voiceAsr mirrorUrl %q (expected http:// or https:// URL)", v.MirrorURL)
		}
	}
	if base := strings.TrimSpace(v.BaseURL); base != "" && !ContainsEnvRef(base) {
		if u, err := url.ParseRequestURI(base); err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
			return fmt.Errorf("invalid voiceAsr baseUrl %q (expected http:// or https:// URL)", v.BaseURL)
		}
	}
	if m := strings.TrimSpace(v.Model); m != "" && !ContainsEnvRef(m) {
		if err := ValidateModelID(m); err != nil {
			return fmt.Errorf("invalid voiceAsr model: %w", err)
		}
	}
	if ref := strings.TrimSpace(v.APIKeyVaultRef); ref != "" && !IsValidConfigVaultRef(ref) {
		return fmt.Errorf("invalid voiceAsr apiKeyVaultRef %q (expected vault:<itemId>)", v.APIKeyVaultRef)
	}
	return nil
}
func ValidateVoicePrefsConfig(v *VoicePrefsConfig) error {
	if v == nil {
		return nil
	}
	if lang := strings.ToLower(strings.TrimSpace(v.Language)); lang != "" && lang != "auto" && lang != "zh" && lang != "en" {
		return fmt.Errorf("invalid voicePrefs language %q (expected auto, zh, or en)", v.Language)
	}
	if len(v.CustomVocabulary) > MaxVoiceVocabularyLen {
		return fmt.Errorf("voicePrefs customVocabulary exceeds %d entries", MaxVoiceVocabularyLen)
	}
	return nil
}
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
	for h, ttl := range sc.HarnessDefaultTTLSec {
		norm := strings.ToLower(strings.TrimSpace(h))
		if norm == "" || len(norm) > 64 {
			return fmt.Errorf("sessionContext harnessDefaultTtlSec key %q is invalid", h)
		}
		for _, r := range norm {
			if !((r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') || r == '-' || r == '_') {
				return fmt.Errorf("sessionContext harnessDefaultTtlSec key %q contains invalid characters", h)
			}
		}
		if ttl < 0 || (ttl > 0 && (ttl < 30 || ttl > MaxSessionFallbackTTLSec)) {
			return fmt.Errorf("sessionContext harnessDefaultTtlSec[%q] must be 0 or between 30 and %d", h, MaxSessionFallbackTTLSec)
		}
	}
	for h := range sc.HarnessAutoRotate {
		norm := strings.ToLower(strings.TrimSpace(h))
		if norm == "" || len(norm) > 64 {
			return fmt.Errorf("sessionContext harnessAutoRotate key %q is invalid", h)
		}
		for _, r := range norm {
			if !((r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') || r == '-' || r == '_') {
				return fmt.Errorf("sessionContext harnessAutoRotate key %q contains invalid characters", h)
			}
		}
	}
	if sc.ContextWindowTokens < 0 || (sc.ContextWindowTokens > 0 && (sc.ContextWindowTokens < MinSessionContextWindowTokens || sc.ContextWindowTokens > MaxSessionContextWindowTokens)) {
		return fmt.Errorf("sessionContext contextWindowTokens must be 0 or between %d and %d", MinSessionContextWindowTokens, MaxSessionContextWindowTokens)
	}
	if sc.AutoCompactThresholdPct < 0 || (sc.AutoCompactThresholdPct > 0 && (sc.AutoCompactThresholdPct < MinSessionAutoCompactThreshold || sc.AutoCompactThresholdPct > MaxSessionAutoCompactThreshold)) {
		return fmt.Errorf("sessionContext autoCompactThresholdPct must be 0 or between %d and %d", MinSessionAutoCompactThreshold, MaxSessionAutoCompactThreshold)
	}
	return nil
}
func validateModelOptionEntry(k, v string) error {
	nk, nv := strings.TrimSpace(k), strings.TrimSpace(v)
	if nk == "" || len(nk) > 64 {
		return fmt.Errorf("modelOptions key %q is invalid", k)
	}
	for i := 0; i < len(nk); i++ {
		c := nk[i]
		if !((c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9') || c == '-' || c == '_' || c == '.') {
			return fmt.Errorf("modelOptions key %q contains invalid characters", k)
		}
	}
	if len(nv) > 64 {
		return fmt.Errorf("modelOptions[%q] value is too long", k)
	}
	for _, r := range nv {
		if r < 0x20 || r == 0x7f {
			return fmt.Errorf("modelOptions[%q] value contains control characters", k)
		}
	}
	return nil
}
func ValidateModelOptions(opts map[string]string) error {
	for k, v := range opts {
		if err := validateModelOptionEntry(k, v); err != nil {
			return err
		}
	}
	return nil
}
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
		if branch := strings.TrimSpace(p.DefaultBranch); strings.HasPrefix(branch, "-") || project.ValidateRefName("refs/heads/"+branch) != nil {
			return &project.Error{Code: project.ErrCodeInvalidConfig, Message: fmt.Sprintf("invalid defaultBranch %q", p.DefaultBranch)}
		}
	}
	mode := strings.ToLower(strings.TrimSpace(p.Relay.Mode))
	switch mode {
	case "", project.RelayModeHubMirror:
	case project.RelayModeExternal:
		rawURL := strings.TrimSpace(p.Relay.URL)
		if rawURL == "" {
			return &project.Error{Code: project.ErrCodeInvalidConfig, Message: "relay.url is required when relay.mode is external"}
		}
		if !ContainsEnvRef(rawURL) {
			if err := project.ValidateRemoteURL(rawURL); err != nil {
				return err
			}
		}
	default:
		return &project.Error{Code: project.ErrCodeInvalidConfig, Message: fmt.Sprintf("invalid relay.mode %q (expected hub_mirror or external)", p.Relay.Mode)}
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
			return &project.Error{Code: project.ErrCodeInvalidConfig, Message: "upstream.intervalSec must be >= 0"}
		}
	}
	if p.Sync.IntervalSec < 0 {
		return &project.Error{Code: project.ErrCodeInvalidConfig, Message: "sync.intervalSec must be >= 0"}
	}
	if err := project.ValidateAutoFastForward(p.Sync.AutoFastForward); err != nil {
		return err
	}
	return nil
}
func ValidateProjects(projects []project.ProjectConfig) error {
	seen := make(map[string]struct{}, len(projects))
	for _, p := range projects {
		if err := ValidateProjectConfig(p); err != nil {
			return err
		}
		if _, dup := seen[p.ID]; dup {
			return &project.Error{Code: project.ErrCodeInvalidConfig, Message: fmt.Sprintf("duplicate project id %q", p.ID)}
		}
		seen[p.ID] = struct{}{}
	}
	return nil
}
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
func NormalizeBot(b *BotConfig, cfg *HubConfig) {
	normalizeBot(b, cfg, false)
}
func NormalizeAndExpandBot(b *BotConfig, cfg *HubConfig) {
	normalizeBot(b, cfg, true)
}
func normalizeBot(b *BotConfig, cfg *HubConfig, expand bool) {
	if normRefs, err := NormalizeEnvRefs(b.EnvRefs); err == nil {
		b.EnvRefs = normRefs
	}
	if normBins, err := NormalizeBinList(b.RequiresBins); err == nil {
		b.RequiresBins = normBins
	}
	if normSetup, err := NormalizeSetupCommand(b.SetupCommand); err == nil {
		b.SetupCommand = normSetup
	}
	b.Name = cmp.Or(b.Name, b.ID)
	if tag, err := NormalizeBotTag(b.Tag); err == nil {
		b.Tag = tag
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
	if pt, err := NormalizeProjectTarget(b.ProjectTarget); err == nil {
		b.ProjectTarget = pt
	}
	if bm, err := NormalizeBrowserMode(b.BrowserMode); err == nil {
		b.BrowserMode = bm
	}
	if pm, err := NormalizePermissionMode(b.PermissionMode); err == nil {
		b.PermissionMode = pm
	}
	if b.PermissionMode == "" && b.AutoApprove == nil {
		b.PermissionModeInherited = true
		b.PermissionMode = cfg.EffectiveDefaultPermissionMode()
	} else {
		b.PermissionModeInherited = false
	}
	b.Harness = strings.TrimSpace(b.Harness)
	if b.HarnessInherited = b.Harness == ""; b.HarnessInherited {
		b.Harness = cfg.EffectiveDefaultHarness()
	}
	if expand {
		b.Model = strings.TrimSpace(expandEnv(b.Model))
	} else {
		b.Model = strings.TrimSpace(b.Model)
	}
	if b.ModelInherited = b.Model == ""; b.ModelInherited {
		b.Model = cfg.DefaultModelFor(b.Harness)
	}
	if b.TimeoutInherited = b.TimeoutSec <= 0; b.TimeoutInherited {
		b.TimeoutSec = DefaultBotTimeoutSec
	}
	if b.Workspace == "" {
		b.Workspace = filepath.Join("./workspaces", b.ID)
	}
	if b.Workspace = absFrom(cfg.ProjectRoot, b.Workspace); expand {
		for k, v := range b.Env {
			b.Env[k] = expandEnv(v)
		}
	}
	b.Schedules = normalizeSchedules(b.Schedules, expand)
}
func NormalizeSchedules(in []ScheduleConfig) []ScheduleConfig {
	return normalizeSchedules(in, false)
}
func normalizeSchedules(in []ScheduleConfig, expand bool) []ScheduleConfig {
	if len(in) == 0 {
		return nil
	}
	out, usedIDs := make([]ScheduleConfig, len(in)), make(map[string]int, len(in))
	for j, sc := range in {
		sc.Name, sc.DailyAt, sc.Cron, sc.RunAt, sc.Timezone, sc.WatchCommand, sc.Harness = strings.TrimSpace(sc.Name), strings.TrimSpace(sc.DailyAt), strings.TrimSpace(sc.Cron), strings.TrimSpace(sc.RunAt), strings.TrimSpace(sc.Timezone), strings.TrimSpace(sc.WatchCommand), strings.TrimSpace(sc.Harness)
		if expand {
			sc.WebhookSecret = strings.TrimSpace(expandEnv(sc.WebhookSecret))
			sc.WebhookURL = strings.TrimSpace(expandEnv(sc.WebhookURL))
			sc.Model = strings.TrimSpace(expandEnv(sc.Model))
		} else {
			sc.WebhookSecret, sc.WebhookURL, sc.Model = strings.TrimSpace(sc.WebhookSecret), strings.TrimSpace(sc.WebhookURL), strings.TrimSpace(sc.Model)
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
