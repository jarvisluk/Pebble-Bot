package config

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"strings"
	"sync"
	"unicode"
	"unicode/utf8"
)

const (
	SkillIndexMaxEntryChars  = 160
	SkillInjectMaxTokens     = 2500
	CompactionPromptContract = `Distill this SKILL.md into JSON ONLY: {"name":"<skill>","summary":"<1-line description, no workflow steps>","triggers":["<EN/ZH trigger>"]}. Total formatted line "- name: summary | triggers: ..." MUST be <=160 chars.`
)

// SkillIndexEntry is an ultra-compact always-on skill pointer distilled offline
// from the full SKILL.md so agents read the full file strictly on demand.
type SkillIndexEntry struct {
	Name       string   `json:"name"`
	Summary    string   `json:"summary"`
	Triggers   []string `json:"triggers"`
	SHA256     string   `json:"sha256"`
	SourcePath string   `json:"sourcePath"`
}

func (e SkillIndexEntry) FormatLine() string {
	return fmt.Sprintf("- %s: %s | triggers: %s", e.Name, e.Summary, strings.Join(e.Triggers, ", "))
}

func (e SkillIndexEntry) CharCount() int {
	return utf8.RuneCountInString(e.FormatLine())
}

func contentSHA256(s string) string {
	sum := sha256.Sum256([]byte(s))
	return hex.EncodeToString(sum[:])[:16]
}

type compiledSkillTrigger struct {
	lower  string
	hasHan bool
}

type compiledSkillEntry struct {
	entry    SkillIndexEntry
	triggers []compiledSkillTrigger
}

var (
	distilledSkillOnce    sync.Once
	distilledSkillEntries []SkillIndexEntry
	distilledSkillCompiled []compiledSkillEntry
)

func initDistilledSkillIndex() {
	distilledSkillOnce.Do(func() {
		entries := []SkillIndexEntry{
			{
				Name:       PebbleSetupSkillName,
				Summary:    "Configure Pebble models, bots, routines, projects, nodes, desktop.",
				Triggers:   []string{"pebble", "settings", "model", "routine", "配置", "模型", "定时任务", "远程节点"}, // i18n:allow-cjk
				SHA256:     contentSHA256(PebbleSetupSkillText()),
				SourcePath: ".agents/skills/pebble-setup/SKILL.md",
			},
			{
				Name:       PebbleRippleSkillName,
				Summary:    "Sub-bot (1-2) & default Ripple (>=3 parallel) coordinator playbook.",
				Triggers:   []string{"ripple", "task spawn", "sub-bot", "worktree", "并行", "派发", "拆解"}, // i18n:allow-cjk
				SHA256:     contentSHA256(PebbleRippleSkillText()),
				SourcePath: ".agents/skills/pebble-ripple/SKILL.md",
			},
		}
		compiled := make([]compiledSkillEntry, len(entries))
		for i, e := range entries {
			trigs := make([]compiledSkillTrigger, len(e.Triggers))
			for j, t := range e.Triggers {
				low := strings.ToLower(strings.TrimSpace(t))
				hasHan := false
				for _, r := range low {
					if unicode.Is(unicode.Han, r) {
						hasHan = true
						break
					}
				}
				trigs[j] = compiledSkillTrigger{lower: low, hasHan: hasHan}
			}
			compiled[i] = compiledSkillEntry{entry: e, triggers: trigs}
		}
		distilledSkillEntries = entries
		distilledSkillCompiled = compiled
	})
}

func cloneSkillIndexEntry(e SkillIndexEntry) SkillIndexEntry {
	cp := e
	if len(e.Triggers) > 0 {
		trigs := make([]string, len(e.Triggers))
		copy(trigs, e.Triggers)
		cp.Triggers = trigs
	}
	return cp
}

// DistilledSkillIndex returns the compacted trigger+summary index for embedded skills.
// Full SKILL.md files remain untouched on disk for on-demand loading.
func DistilledSkillIndex() []SkillIndexEntry {
	initDistilledSkillIndex()
	out := make([]SkillIndexEntry, len(distilledSkillEntries))
	for i, e := range distilledSkillEntries {
		out[i] = cloneSkillIndexEntry(e)
	}
	return out
}

// ValidateSkillIndex enforces deterministic budget and schema rules on distilled skill entries.
func ValidateSkillIndex(entries []SkillIndexEntry) error {
	totalBytes := 0
	seen := make(map[string]bool, len(entries))
	for _, e := range entries {
		name := strings.TrimSpace(e.Name)
		if name == "" {
			return fmt.Errorf("skill index entry missing name")
		}
		if seen[name] {
			return fmt.Errorf("duplicate skill index entry %q", name)
		}
		seen[name] = true
		if strings.TrimSpace(e.Summary) == "" {
			return fmt.Errorf("skill %q missing 1-line summary", name)
		}
		if len(e.Triggers) == 0 {
			return fmt.Errorf("skill %q missing trigger conditions", name)
		}
		line := e.FormatLine()
		if chars := utf8.RuneCountInString(line); chars > SkillIndexMaxEntryChars {
			return fmt.Errorf("skill %q distilled entry too long: %d chars > %d limit (%q)", name, chars, SkillIndexMaxEntryChars, line)
		}
		totalBytes += len(line)
	}
	if estTokens := (totalBytes + 3) / 4; estTokens > SkillInjectMaxTokens {
		return fmt.Errorf("skill index exceeds %d estimated tokens (got %d)", SkillInjectMaxTokens, estTokens)
	}
	return nil
}

// SkillInjectEnabled reports whether deterministic Turn-1 skill pointer injection is enabled.
func SkillInjectEnabled() bool {
	v := strings.ToLower(strings.TrimSpace(LookupEnv("PEBBLE_SKILL_INJECT", "BOT_HUB_SKILL_INJECT")))
	return v == "1" || v == "true" || v == "yes" || v == "on"
}

func containsBoundaryTerm(hayLower, termLower string) bool {
	if termLower == "" {
		return false
	}
	// CJK triggers match directly as substrings (no whitespace boundaries in Chinese).
	for _, r := range termLower {
		if unicode.Is(unicode.Han, r) {
			return strings.Contains(hayLower, termLower)
		}
	}
	// ASCII triggers require word boundaries on both sides to prevent false positives.
	start := 0
	for {
		idx := strings.Index(hayLower[start:], termLower)
		if idx < 0 {
			return false
		}
		pos := start + idx
		end := pos + len(termLower)
		leftOK := pos == 0 || !isWordChar(rune(hayLower[pos-1]))
		rightOK := end >= len(hayLower) || !isWordChar(rune(hayLower[end]))
		if leftOK && rightOK {
			return true
		}
		start = pos + 1
	}
}

func isWordChar(r rune) bool {
	return unicode.IsLetter(r) || unicode.IsDigit(r) || r == '_'
}

func containsCompiledBoundaryTerm(hayLower string, trig compiledSkillTrigger) bool {
	if trig.lower == "" {
		return false
	}
	if trig.hasHan {
		return strings.Contains(hayLower, trig.lower)
	}
	start := 0
	for {
		idx := strings.Index(hayLower[start:], trig.lower)
		if idx < 0 {
			return false
		}
		pos := start + idx
		end := pos + len(trig.lower)
		leftOK := pos == 0 || !isWordChar(rune(hayLower[pos-1]))
		rightOK := end >= len(hayLower) || !isWordChar(rune(hayLower[end]))
		if leftOK && rightOK {
			return true
		}
		start = pos + 1
	}
}

func asciiLower(s string) (string, bool) {
	hasUpper := false
	for i := 0; i < len(s); i++ {
		c := s[i]
		if c >= 'A' && c <= 'Z' {
			hasUpper = true
		} else if c >= 0x80 {
			return strings.ToLower(s), true
		}
	}
	if !hasUpper {
		return s, false
	}
	return strings.ToLower(s), true
}

// MatchSkillsForTurn1 runs zero-cost deterministic matching on Turn-1 prompt, task role, and paths.
// It never invokes a small model at runtime and never mutates warm-session system prompts.
func MatchSkillsForTurn1(prompt, role string, paths []string) []SkillIndexEntry {
	initDistilledSkillIndex()
	promptLower, _ := asciiLower(prompt)
	roleLower, _ := asciiLower(strings.TrimSpace(role))
	var pathLowers []string
	var matched []SkillIndexEntry
	for _, c := range distilledSkillCompiled {
		hit := false
		for _, trig := range c.triggers {
			if containsCompiledBoundaryTerm(promptLower, trig) || (roleLower != "" && containsCompiledBoundaryTerm(roleLower, trig)) {
				hit = true
				break
			}
			if len(paths) > 0 {
				if pathLowers == nil {
					pathLowers = make([]string, len(paths))
					for i, p := range paths {
						pathLowers[i], _ = asciiLower(p)
					}
				}
				for _, pl := range pathLowers {
					if containsCompiledBoundaryTerm(pl, trig) {
						hit = true
						break
					}
				}
				if hit {
					break
				}
			}
		}
		// Task role shortcut for coordinator/orchestrator turns.
		if !hit && c.entry.Name == PebbleRippleSkillName && roleLower == "coordinator" {
			hit = true
		}
		if hit {
			matched = append(matched, cloneSkillIndexEntry(c.entry))
		}
	}
	return matched
}

// SessionSkillDedup enforces session-scoped (skillName, sha256) deduplication
// and a single-injection token budget cap (<= SkillInjectMaxTokens).
type SessionSkillDedup struct {
	mu     sync.Mutex
	loaded map[string]string // skillName -> sha256
}

func NewSessionSkillDedup() *SessionSkillDedup {
	return &SessionSkillDedup{loaded: make(map[string]string)}
}

// Filter returns only entries not yet injected with the same SHA256, staying within budgetTokens.
func (d *SessionSkillDedup) Filter(candidates []SkillIndexEntry, budgetTokens int) ([]SkillIndexEntry, string) {
	if len(candidates) == 0 {
		return nil, ""
	}
	if budgetTokens <= 0 || budgetTokens > SkillInjectMaxTokens {
		budgetTokens = SkillInjectMaxTokens
	}
	d.mu.Lock()
	defer d.mu.Unlock()

	var accepted []SkillIndexEntry
	var buf strings.Builder
	buf.WriteString("[Relevant Skills — read SKILL.md on demand]\n")
	for _, e := range candidates {
		if prev, ok := d.loaded[e.Name]; ok && prev == e.SHA256 {
			continue
		}
		line := e.FormatLine() + "\n"
		if estTokens := (buf.Len() + len(line) + 3) / 4; estTokens > budgetTokens {
			break
		}
		buf.WriteString(line)
		d.loaded[e.Name] = e.SHA256
		accepted = append(accepted, e)
	}
	if len(accepted) == 0 {
		return nil, ""
	}
	return accepted, strings.TrimSpace(buf.String())
}

// LoadedNames returns the names of skills already recorded in this session dedup tracker.
func (d *SessionSkillDedup) LoadedNames() []string {
	d.mu.Lock()
	defer d.mu.Unlock()
	names := make([]string, 0, len(d.loaded))
	for k := range d.loaded {
		names = append(names, k)
	}
	return names
}

// EstTokens returns a fast deterministic byte-based token estimate (~4 bytes/token).
func EstTokens(bytes int) int {
	if bytes <= 0 {
		return 0
	}
	return (bytes + 3) / 4
}
