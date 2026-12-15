package harness

import (
	"sort"
	"strings"
)

const (
	ModelOptionKindSelect  = "select"
	ModelOptionKindBoolean = "boolean"

	ModelOptionIDEffort       = "effort"
	ModelOptionIDFastMode     = "fastMode"
	ModelOptionIDThoughtLevel = "thought_level"
)

type OptionChoice struct {
	Value string `json:"value"`
	Label string `json:"label,omitempty"`
}

type ModelOptionDescriptor struct {
	ID           string         `json:"id"`
	Kind         string         `json:"kind"`
	Label        string         `json:"label,omitempty"`
	DefaultValue string         `json:"defaultValue,omitempty"`
	Options      []OptionChoice `json:"options,omitempty"`
	Models       []string       `json:"models,omitempty"`
}

type ModelOptionsCapable interface {
	ModelOptionDescriptors() []ModelOptionDescriptor
}

func ModelOptionDescriptorsOf(h Harness) []ModelOptionDescriptor {
	if h == nil {
		return nil
	}
	mc, ok := h.(ModelOptionsCapable)
	if !ok {
		return nil
	}
	raw := mc.ModelOptionDescriptors()
	if len(raw) == 0 {
		return nil
	}
	out := make([]ModelOptionDescriptor, len(raw))
	for i, d := range raw {
		cp := d
		if len(d.Options) > 0 {
			cp.Options = append([]OptionChoice(nil), d.Options...)
		}
		if len(d.Models) > 0 {
			cp.Models = append([]string(nil), d.Models...)
		}
		out[i] = cp
	}
	return out
}

func IsThinkingOptionID(id string) bool {
	switch strings.ToLower(strings.TrimSpace(id)) {
	case "effort", "reasoningeffort", "reasoning_effort", "thought_level", "thinking", "thinking_level", "variant":
		return true
	default:
		return false
	}
}

var thinkingLevelRank = map[string]int{
	"off":        0,
	"none":       0,
	"auto":       1,
	"minimal":    2,
	"low":        3,
	"medium":     4,
	"high":       5,
	"xhigh":      6,
	"extra_high": 6,
	"extra":      6,
	"max":        7,
}

func SortThinkingChoices(choices []OptionChoice) []OptionChoice {
	if len(choices) <= 1 {
		return choices
	}
	out := append([]OptionChoice(nil), choices...)
	sort.SliceStable(out, func(i, j int) bool {
		ri, oki := thinkingLevelRank[strings.ToLower(strings.TrimSpace(out[i].Value))]
		rj, okj := thinkingLevelRank[strings.ToLower(strings.TrimSpace(out[j].Value))]
		if oki && okj && ri != rj {
			return ri < rj
		}
		if oki != okj {
			return oki
		}
		return false
	})
	return out
}

func modelOptionValue(opts map[string]string, keys ...string) string {
	if len(opts) == 0 {
		return ""
	}
	for _, want := range keys {
		if v := strings.TrimSpace(opts[want]); v != "" {
			return v
		}
	}
	for _, want := range keys {
		w := strings.ToLower(strings.TrimSpace(want))
		for k, v := range opts {
			if strings.ToLower(strings.TrimSpace(k)) == w {
				if tv := strings.TrimSpace(v); tv != "" {
					return tv
				}
			}
		}
	}
	return ""
}

func modelOptionBool(opts map[string]string, keys ...string) bool {
	switch strings.ToLower(modelOptionValue(opts, keys...)) {
	case "true", "1", "on", "yes", "fast":
		return true
	default:
		return false
	}
}

func splitModelEffortSuffix(raw string, allowed map[string]bool) (string, string) {
	s := strings.TrimSpace(raw)
	if s == "" {
		return "", ""
	}
	sepIdx := max(strings.LastIndexByte(s, '-'), strings.LastIndexByte(s, ':'))
	if sepIdx <= 0 || sepIdx >= len(s)-1 {
		return s, ""
	}
	base := strings.TrimSpace(s[:sepIdx])
	if base == "" || strings.HasSuffix(base, "/") {
		return s, ""
	}
	suffix := strings.ToLower(strings.TrimSpace(s[sepIdx+1:]))
	if !allowed[suffix] {
		return s, ""
	}
	return base, suffix
}
