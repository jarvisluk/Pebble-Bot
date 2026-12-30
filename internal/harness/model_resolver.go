package harness

import (
	"log"
	"strings"
)

// ModelFallbackPolicy controls how ResolveModel behaves when a requested model
// is not present in a non-empty Available catalog.
type ModelFallbackPolicy int

const (
	// ModelFallbackPassThrough returns the requested model unchanged when it is
	// not found in the available catalog.
	ModelFallbackPassThrough ModelFallbackPolicy = iota
	// ModelFallbackKeepCurrent signals KeepSessionDefault when CurrentModel is
	// non-empty and the requested model is absent from a non-empty catalog.
	ModelFallbackKeepCurrent
	// ModelFallbackSameFamilyOrKeepCurrent tries closest same-family thinking
	// tier variants (and bare base model) before falling back to keeping
	// CurrentModel.
	ModelFallbackSameFamilyOrKeepCurrent
)

// ResolveModelOptions configures ResolveModel for a specific harness's catalog,
// provider boundary rules, display-name lookup, thought/effort suffix splitting,
// and fallback policy.
type ResolveModelOptions struct {
	// Available is the harness's advertised local model catalog.
	Available []string
	// DisplayNames maps lowercase display name -> canonical model ID.
	DisplayNames map[string]string
	// ConfigModelValues lists advertised configOptions[model] values.
	ConfigModelValues []string
	// ConfigThoughtValues lists advertised configOptions[thought_level] values.
	ConfigThoughtValues []string
	// ThoughtSeparators lists separator characters used to split model and
	// thought/effort suffixes (e.g. "-:", "-", ":"). Empty disables splitting.
	ThoughtSeparators string
	// AllowedThoughtSuffixes restricts recognized thought/effort suffixes.
	// When ThoughtSeparators is non-empty and this is nil, acpThoughtSuffixes is used.
	AllowedThoughtSuffixes map[string]bool
	// AllowProviderStrip permits matching a provider-prefixed request
	// ("provider/model") against a bare model ID ("model") in Available or
	// ConfigModelValues. Cross-node federated prefix resolution strictly
	// enforces provider boundaries regardless of this flag.
	AllowProviderStrip bool
	// PreserveThoughtSeparator, when non-empty, re-attaches the split thought
	// suffix to the resolved base model using this separator (e.g. ":" for pi).
	PreserveThoughtSeparator string
	// CurrentModel is the session's active default model (used by KeepCurrent
	// and SameFamilyOrKeepCurrent fallback policies).
	CurrentModel string
	// Fallback controls behavior when Requested is absent from a non-empty Available catalog.
	Fallback ModelFallbackPolicy
	// SameID optionally provides harness-specific model ID equivalence
	// (for example, dsh's sameDshModelID).
	SameID func(avail, req string) bool
	// LogPrefix enables diagnostic logging when a fallback is applied.
	LogPrefix string
}

// ResolvedModel is the normalized result returned by ResolveModel.
type ResolvedModel struct {
	ModelID            string
	BaseModel          string
	ThoughtLevel       string
	ConfigModelValue   string
	ConfigThoughtValue string
	Matched            bool
	FallbackUsed       bool
	KeepSessionDefault bool
}

var acpThoughtSuffixes = map[string]bool{
	"off": true, "none": true, "auto": true, "minimal": true,
	"low": true, "medium": true, "high": true, "xhigh": true, "max": true,
}

func closestACPThoughtFallbacks(suffix string) []string {
	switch strings.ToLower(strings.TrimSpace(suffix)) {
	case "max", "xhigh":
		return []string{"high", "medium", "low", "minimal"}
	case "high":
		return []string{"medium", "xhigh", "low", "minimal"}
	case "medium":
		return []string{"high", "low", "xhigh", "minimal"}
	case "low", "minimal":
		return []string{"medium", "high", "xhigh"}
	default:
		return []string{"medium", "high", "low", "xhigh"}
	}
}

func splitProviderModel(raw string) (provider, model string) {
	s := strings.TrimSpace(raw)
	if s == "" {
		return "", ""
	}
	if p, m, ok := strings.Cut(s, "/"); ok && strings.TrimSpace(p) != "" && strings.TrimSpace(m) != "" {
		return strings.TrimSpace(p), strings.TrimSpace(m)
	}
	return "", s
}

func splitModelThoughtSuffix(raw, separators string, allowed map[string]bool) (string, string) {
	s := strings.TrimSpace(raw)
	if s == "" || separators == "" || len(allowed) == 0 {
		return s, ""
	}
	sepIdx := -1
	for i := 0; i < len(separators); i++ {
		if idx := strings.LastIndexByte(s, separators[i]); idx > sepIdx {
			sepIdx = idx
		}
	}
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

func splitModelEffortSuffix(raw string, allowed map[string]bool) (string, string) {
	return splitModelThoughtSuffix(raw, "-:", allowed)
}

// resolveLocalModelID reconciles cross-node federated model prefixes (for example
// "magpie/acer/auto/deepseek-v4.1-flash" on a proxy node vs
// "magpie/auto/deepseek-v4.1-flash" on the host node) against a harness's local
// available model catalog without ever crossing providers or guessing across
// ambiguous candidates.
func resolveLocalModelID(requested string, available []string) string {
	req := strings.TrimSpace(requested)
	if req == "" || len(available) == 0 {
		return req
	}
	for _, m := range available {
		if m == req {
			return req
		}
	}
	for _, m := range available {
		if strings.EqualFold(m, req) {
			return m
		}
	}
	prov, rest := splitProviderModel(req)
	if prov == "" || rest == "" {
		return req
	}
	// Remote-prefixed -> local: strip one leading host/namespace segment after provider/.
	if slash := strings.IndexByte(rest, '/'); slash > 0 && slash+1 < len(rest) {
		candidate := prov + "/" + rest[slash+1:]
		for _, m := range available {
			if strings.EqualFold(m, candidate) {
				return m
			}
		}
	}
	// Local -> remote-prefixed: insert one leading segment after provider/ only when unique.
	provPrefix := strings.ToLower(prov) + "/"
	tailSuffix := "/" + strings.ToLower(rest)
	var uniqueMatch string
	matches := 0
	for _, m := range available {
		lm := strings.ToLower(m)
		if !strings.HasPrefix(lm, provPrefix) || !strings.HasSuffix(lm, tailSuffix) {
			continue
		}
		mid := lm[len(provPrefix) : len(lm)-len(tailSuffix)]
		if mid != "" && !strings.Contains(mid, "/") {
			uniqueMatch = m
			matches++
			if matches > 1 {
				return req
			}
		}
	}
	if matches == 1 {
		return uniqueMatch
	}
	return req
}

func matchModelInSlice(catalog []string, candidate string) (string, bool) {
	if candidate = strings.TrimSpace(candidate); candidate == "" || len(catalog) == 0 {
		return "", false
	}
	for _, m := range catalog {
		if m == candidate {
			return m, true
		}
	}
	for _, m := range catalog {
		if strings.EqualFold(m, candidate) {
			return m, true
		}
	}
	return "", false
}

func matchAvailableACPModel(available map[string]bool, candidate string) (string, bool) {
	if candidate = strings.TrimSpace(candidate); candidate == "" || len(available) == 0 {
		return "", false
	}
	if available[candidate] {
		return candidate, true
	}
	for k := range available {
		if strings.EqualFold(k, candidate) {
			return k, true
		}
	}
	return "", false
}

func sameACPModelID(applied, requested string) bool {
	applied, requested = strings.TrimSpace(applied), strings.TrimSpace(requested)
	if applied == "" || requested == "" {
		return false
	}
	if strings.EqualFold(applied, requested) {
		return true
	}
	_, appliedBare := splitProviderModel(applied)
	_, reqBare := splitProviderModel(requested)
	return appliedBare != "" && reqBare != "" && strings.EqualFold(appliedBare, reqBare)
}

func attachResolvedConfigSplit(res *ResolvedModel, opts ResolveModelOptions, allowed map[string]bool) {
	if res == nil || res.ModelID == "" || len(opts.ConfigModelValues) == 0 {
		return
	}
	if canonical, ok := matchModelInSlice(opts.ConfigModelValues, res.ModelID); ok {
		res.ConfigModelValue = canonical
		return
	}
	if opts.ThoughtSeparators == "" {
		return
	}
	base, thought := splitModelThoughtSuffix(res.ModelID, opts.ThoughtSeparators, allowed)
	if base == "" || thought == "" {
		return
	}
	canonBase, okBase := matchModelInSlice(opts.ConfigModelValues, base)
	if !okBase {
		return
	}
	res.ConfigModelValue = canonBase
	if len(opts.ConfigThoughtValues) > 0 {
		if canonThought, okThought := matchModelInSlice(opts.ConfigThoughtValues, thought); okThought {
			res.ConfigThoughtValue = canonThought
		}
	} else {
		res.ConfigThoughtValue = thought
	}
}

// ResolveModel is the single source of truth for normalizing a requested model
// ID across harnesses: exact/case-insensitive match, cross-node federated
// prefix resolution (strict provider boundary), optional provider-strip,
// display-name lookup, thought/effort suffix splitting, configOptions split,
// and 3-tier fallback policy.
func ResolveModel(requested string, opts ResolveModelOptions) ResolvedModel {
	req := strings.TrimSpace(requested)
	if req == "" {
		return ResolvedModel{}
	}
	allowed := opts.AllowedThoughtSuffixes
	if opts.ThoughtSeparators != "" && len(allowed) == 0 {
		allowed = acpThoughtSuffixes
	}
	baseModel, thoughtLevel := splitModelThoughtSuffix(req, opts.ThoughtSeparators, allowed)

	// When PreserveThoughtSeparator is set (e.g. pi "provider/model:high"),
	// resolve the base model against Available and re-attach the thought suffix.
	if opts.PreserveThoughtSeparator != "" && thoughtLevel != "" {
		subOpts := opts
		subOpts.PreserveThoughtSeparator = ""
		subOpts.ThoughtSeparators = ""
		sub := ResolveModel(baseModel, subOpts)
		if sub.KeepSessionDefault {
			return sub
		}
		resolvedBase := sub.ModelID
		if resolvedBase == "" {
			resolvedBase = baseModel
		}
		return ResolvedModel{
			ModelID:            resolvedBase + opts.PreserveThoughtSeparator + thoughtLevel,
			BaseModel:          resolvedBase,
			ThoughtLevel:       thoughtLevel,
			ConfigModelValue:   sub.ConfigModelValue,
			ConfigThoughtValue: sub.ConfigThoughtValue,
			Matched:            sub.Matched,
			FallbackUsed:       sub.FallbackUsed,
		}
	}

	finalize := func(res ResolvedModel) ResolvedModel {
		if res.BaseModel == "" && res.ModelID != "" {
			b, t := splitModelThoughtSuffix(res.ModelID, opts.ThoughtSeparators, allowed)
			res.BaseModel = b
			if res.ThoughtLevel == "" {
				res.ThoughtLevel = t
			}
		}
		attachResolvedConfigSplit(&res, opts, allowed)
		return res
	}

	if len(opts.Available) == 0 {
		return finalize(ResolvedModel{
			ModelID:      req,
			BaseModel:    baseModel,
			ThoughtLevel: thoughtLevel,
		})
	}

	// 1. Exact or case-insensitive match against advertised catalog.
	if m, ok := matchModelInSlice(opts.Available, req); ok {
		return finalize(ResolvedModel{ModelID: m, Matched: true})
	}

	// 2. Cross-node federated prefix resolution (strict provider boundary).
	if resolved := resolveLocalModelID(req, opts.Available); resolved != "" {
		if m, ok := matchModelInSlice(opts.Available, resolved); ok {
			return finalize(ResolvedModel{ModelID: m, Matched: true})
		}
	}

	// 3. Harness-specific equivalence (e.g. dsh sameDshModelID).
	if opts.SameID != nil {
		for _, m := range opts.Available {
			if opts.SameID(m, req) {
				return finalize(ResolvedModel{ModelID: m, Matched: true})
			}
		}
	}

	// 4. Optional provider-stripped bare model ID (e.g. google/gemini-4-neon-high -> gemini-4-neon-high).
	_, bare := splitProviderModel(req)
	if opts.AllowProviderStrip && bare != "" && bare != req {
		if m, ok := matchModelInSlice(opts.Available, bare); ok {
			return finalize(ResolvedModel{ModelID: m, Matched: true})
		}
	}

	// 5. Display-name match (e.g. "Gemini Neon (High)" -> "gemini-4-neon-high").
	if len(opts.DisplayNames) > 0 {
		if m, ok := opts.DisplayNames[strings.ToLower(req)]; ok && m != "" {
			return finalize(ResolvedModel{ModelID: m, Matched: true})
		}
		for k, v := range opts.DisplayNames {
			if v != "" && strings.EqualFold(k, req) {
				return finalize(ResolvedModel{ModelID: v, Matched: true})
			}
		}
	}

	// 6. Split <base><sep><thought> against configOptions[model] + configOptions[thought_level].
	candidates := []string{req}
	if opts.AllowProviderStrip && bare != "" && bare != req {
		candidates = append(candidates, bare)
	}
	if opts.ThoughtSeparators != "" && len(opts.ConfigModelValues) > 0 && len(opts.ConfigThoughtValues) > 0 {
		for _, cand := range candidates {
			b, th := splitModelThoughtSuffix(cand, opts.ThoughtSeparators, allowed)
			if b == "" || th == "" {
				continue
			}
			if canonBase, okBase := matchModelInSlice(opts.ConfigModelValues, b); okBase {
				if canonThought, okThought := matchModelInSlice(opts.ConfigThoughtValues, th); okThought {
					composite := canonBase + "-" + canonThought
					if m, ok := matchModelInSlice(opts.Available, composite); ok {
						composite = m
					}
					return ResolvedModel{
						ModelID:            composite,
						BaseModel:          canonBase,
						ThoughtLevel:       canonThought,
						ConfigModelValue:   canonBase,
						ConfigThoughtValue: canonThought,
						Matched:            true,
					}
				}
			}
		}
	}

	// 7. Same-family thinking-tier fallback (when policy allows).
	if opts.Fallback == ModelFallbackSameFamilyOrKeepCurrent && opts.ThoughtSeparators != "" {
		for _, cand := range candidates {
			b, suffix := splitModelThoughtSuffix(cand, opts.ThoughtSeparators, allowed)
			if b == "" {
				continue
			}
			for _, alt := range closestACPThoughtFallbacks(suffix) {
				if m, ok := matchModelInSlice(opts.Available, b+"-"+alt); ok {
					if opts.LogPrefix != "" {
						log.Printf("[%s] requested model %q not in advertised availableModels; using same-family variant %q", opts.LogPrefix, req, m)
					}
					return finalize(ResolvedModel{ModelID: m, Matched: true, FallbackUsed: true})
				}
			}
			if suffix != "" {
				if m, ok := matchModelInSlice(opts.Available, b); ok {
					if opts.LogPrefix != "" {
						log.Printf("[%s] requested model %q not in advertised availableModels; using base model %q", opts.LogPrefix, req, m)
					}
					return finalize(ResolvedModel{ModelID: m, Matched: true, FallbackUsed: true})
				}
			}
		}
	}

	// 8. Keep session default if policy allows and CurrentModel is non-empty.
	if opts.Fallback == ModelFallbackKeepCurrent || opts.Fallback == ModelFallbackSameFamilyOrKeepCurrent {
		if cur := strings.TrimSpace(opts.CurrentModel); cur != "" {
			if opts.LogPrefix != "" {
				log.Printf("[%s] requested model %q is not in advertised availableModels (%d models); keeping session default %q", opts.LogPrefix, req, len(opts.Available), cur)
			}
			return ResolvedModel{KeepSessionDefault: true, FallbackUsed: true}
		}
	}

	// 9. Pass-through.
	return finalize(ResolvedModel{
		ModelID:      req,
		BaseModel:    baseModel,
		ThoughtLevel: thoughtLevel,
	})
}

// ValidateModelInCatalog checks whether requested matches an entry in available
// (or displayNames) using the same harness-specific normalization rules as
// ResolveModel (case-insensitive, cross-node federated prefix, display name,
// effort/thinking suffix split, and provider-strip where supported).
func ValidateModelInCatalog(kind, requested string, available []string, displayNames map[string]string) bool {
	req := strings.TrimSpace(requested)
	if req == "" || len(available) == 0 {
		return true
	}
	var revNames map[string]string
	if len(displayNames) > 0 {
		revNames = make(map[string]string, len(displayNames))
		for id, label := range displayNames {
			if label = strings.TrimSpace(label); label != "" {
				revNames[strings.ToLower(label)] = id
			}
		}
	}
	switch strings.ToLower(strings.TrimSpace(kind)) {
	case "claude":
		if ResolveModel(req, ResolveModelOptions{
			Available:          available,
			DisplayNames:       revNames,
			AllowProviderStrip: true,
			Fallback:           ModelFallbackPassThrough,
		}).Matched {
			return true
		}
		if base, effort := splitModelThoughtSuffix(req, "-:", claudeAllowedEffort); effort != "" && base != "" {
			return ResolveModel(base, ResolveModelOptions{
				Available:          available,
				DisplayNames:       revNames,
				AllowProviderStrip: true,
				Fallback:           ModelFallbackPassThrough,
			}).Matched
		}
		return false
	case "codex":
		norm := normalizeCodexModel(req)
		if ResolveModel(norm, ResolveModelOptions{
			Available:          available,
			DisplayNames:       revNames,
			AllowProviderStrip: true,
			Fallback:           ModelFallbackPassThrough,
		}).Matched {
			return true
		}
		if base, effort := splitModelThoughtSuffix(norm, "-:", codexAllowedEffort); effort != "" && base != "" {
			return ResolveModel(base, ResolveModelOptions{
				Available:          available,
				DisplayNames:       revNames,
				AllowProviderStrip: true,
				Fallback:           ModelFallbackPassThrough,
			}).Matched
		}
		return false
	case "pi":
		return ResolveModel(req, ResolveModelOptions{
			Available:                available,
			DisplayNames:             revNames,
			ThoughtSeparators:        ":",
			AllowedThoughtSuffixes:   piThinkingLevelSet,
			PreserveThoughtSeparator: ":",
			Fallback:                 ModelFallbackPassThrough,
		}).Matched
	case "dsh":
		return ResolveModel(req, ResolveModelOptions{
			Available:    available,
			DisplayNames: revNames,
			SameID:       sameDshModelID,
			Fallback:     ModelFallbackPassThrough,
		}).Matched
	case "opencode":
		return ResolveModel(req, ResolveModelOptions{
			Available:    available,
			DisplayNames: revNames,
			Fallback:     ModelFallbackPassThrough,
		}).Matched
	default:
		// agy and generic/custom ACP harnesses
		return ResolveModel(req, ResolveModelOptions{
			Available:          available,
			DisplayNames:       revNames,
			AllowProviderStrip: true,
			ThoughtSeparators:  "-:",
			Fallback:           ModelFallbackPassThrough,
		}).Matched
	}
}
