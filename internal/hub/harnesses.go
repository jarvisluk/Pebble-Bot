package hub

import (
	"bot-hub/internal/config"
	"bot-hub/internal/harness"
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

var (
	detectHarnessFuncPtr     atomic.Pointer[func(string) (bool, string)]
	detectHarnessAuthFuncPtr atomic.Pointer[func(context.Context, string) (string, string)]
)

func init() {
	detect := harness.DetectHarnessCached
	detectHarnessFuncPtr.Store(&detect)
	detectAuth := harness.DetectHarnessAuthCached
	detectHarnessAuthFuncPtr.Store(&detectAuth)
}

func currentDetectHarnessFunc() func(string) (bool, string) {
	if p := detectHarnessFuncPtr.Load(); p != nil && *p != nil {
		return *p
	}
	return harness.DetectHarnessCached
}

func currentDetectHarnessAuthFunc() func(context.Context, string) (string, string) {
	if p := detectHarnessAuthFuncPtr.Load(); p != nil && *p != nil {
		return *p
	}
	return harness.DetectHarnessAuthCached
}

type HarnessPeerRef struct {
	ID     string `json:"id"`
	Name   string `json:"name"`
	IsSelf bool   `json:"isSelf,omitempty"`
	Online bool   `json:"online"`
}
type HarnessInfo struct {
	ID                     string                          `json:"id"`
	Label                  string                          `json:"label"`
	DefaultModel           string                          `json:"defaultModel"`
	Installed              bool                            `json:"installed"`
	BinaryPath             string                          `json:"binaryPath,omitempty"`
	AuthStatus             string                          `json:"authStatus,omitempty"`
	AuthDetail             string                          `json:"authDetail,omitempty"`
	RequiresLogin          bool                            `json:"requiresLogin,omitempty"`
	CanAutoInstall         bool                            `json:"canAutoInstall,omitempty"`
	Category               string                          `json:"category,omitempty"`
	Summary                string                          `json:"summary,omitempty"`
	Custom                 bool                            `json:"custom,omitempty"`
	Permissions            harness.PermissionCapabilities  `json:"permissions"`
	PermissionCapabilities *harness.PermissionCapabilities `json:"permissionCapabilities,omitempty"`
	ModelOptions           []harness.ModelOptionDescriptor `json:"modelOptions,omitempty"`
	SupportsCompact        bool                            `json:"supportsCompact"`
	SupportsSteer          bool                            `json:"supportsSteer"`
	Install                harness.HarnessInstallInfo      `json:"install"`
	MeshReadyPeers         []HarnessPeerRef                `json:"meshReadyPeers,omitempty"`
	MeshInstalledPeers     []HarnessPeerRef                `json:"meshInstalledPeers,omitempty"`
}

func (h *Hub) reloadHarness(kind string) {
	r, err := h.registry.Get(kind)
	if err != nil {
		return
	}
	rl, ok := r.(harness.Reloader)
	if !ok {
		return
	}
	if h.isHarnessBusy(kind) {
		h.reloadMu.Lock()
		h.pendingReload[kind] = true
		h.reloadMu.Unlock()
		return
	}
	h.reloadMu.Lock()
	delete(h.pendingReload, kind)
	h.reloadMu.Unlock()
	rl.Reload()
	if rc := h.RunnerClient(); rc != nil {
		rctx, rcancel := context.WithTimeout(context.Background(), 3*time.Second)
		_ = rc.ReloadHarness(rctx, kind)
		rcancel()
	}
}
func (h *Hub) flushPendingReload(kind string) {
	h.reloadMu.Lock()
	need := h.pendingReload[kind]
	h.reloadMu.Unlock()
	zzIf(need, func() { h.reloadHarness(kind) })
}
func (h *Hub) isHarnessBusy(kind string) bool {
	h.activeEphemeralMu.Lock()
	ephBusy := h.activeEphemeral[kind] > 0
	h.activeEphemeralMu.Unlock()
	if ephBusy {
		return true
	}
	h.lanesMu.RLock()
	defer h.lanesMu.RUnlock()
	for _, lane := range h.lanes {
		if lane.bot.Harness == kind && lane.busy.Load() {
			return true
		}
	}
	return false
}
func (h *Hub) HarnessKinds() []string {
	var kinds []string
	for _, r := range h.registry.All() {
		kinds = append(kinds, r.Kind())
	}
	return kinds
}
func (h *Hub) Harnesses(ctx context.Context) []HarnessInfo {
	runners := h.registry.All()
	defaultModels := make([]string, len(runners))
	customByID := make(map[string]config.CustomHarnessConfig)
	h.lanesMu.RLock()
	for i, r := range runners {
		defaultModels[i] = h.cfg.DefaultModelFor(r.Kind())
	}
	for _, ch := range h.cfg.CustomHarnesses {
		customByID[ch.ID] = ch
	}
	h.lanesMu.RUnlock()
	out := make([]HarnessInfo, len(runners))
	var wg sync.WaitGroup
	for i, r := range runners {
		kind := r.Kind()
		bd, hasDetector := r.(harness.BinaryDetector)
		isCustom := hasDetector && bd.IsCustom()
		caps := harness.CapabilitiesOf(r)
		capsCopy := caps
		if isCustom {
			cc := customByID[kind]
			meta := harness.HarnessInstallInfo{
				Binary:   cc.Command,
				Category: "custom",
				Summary:  cc.Summary,
			}
			out[i] = HarnessInfo{
				ID:                     kind,
				Label:                  r.Label(),
				DefaultModel:           defaultModels[i],
				AuthStatus:             "unknown",
				Category:               "custom",
				Summary:                cc.Summary,
				Custom:                 true,
				Permissions:            caps,
				PermissionCapabilities: &capsCopy,
				ModelOptions:           harness.ModelOptionDescriptorsOf(r),
				SupportsCompact:        harness.SupportsCompact(r),
				SupportsSteer:          harness.SupportsSteer(r),
				Install:                meta,
			}
			wg.Add(1)
			go func(idx int, det harness.BinaryDetector) {
				defer wg.Done()
				installed, binPath := det.DetectBinary()
				out[idx].Installed, out[idx].BinaryPath = installed, binPath
				if installed {
					out[idx].AuthStatus = "ready"
				}
			}(i, bd)
			continue
		}
		meta := harness.HarnessInstallMeta(kind)
		out[i] = HarnessInfo{ID: kind, Label: r.Label(), DefaultModel: defaultModels[i], AuthStatus: "unknown", RequiresLogin: meta.RequiresLogin, CanAutoInstall: meta.CanAutoInstall, Category: meta.Category, Summary: meta.Summary, Permissions: caps, PermissionCapabilities: &capsCopy, ModelOptions: harness.ModelOptionDescriptorsOf(r), SupportsCompact: harness.SupportsCompact(r), SupportsSteer: harness.SupportsSteer(r), Install: meta}
		wg.Add(1)
		go func(idx int, k string, requiresLogin bool) {
			defer wg.Done()
			installed, binPath := currentDetectHarnessFunc()(k)
			out[idx].Installed, out[idx].BinaryPath = installed, binPath
			if !installed {
				return
			}
			zzIf(!requiresLogin, func() { out[idx].AuthStatus = "ready" })
			out[idx].AuthStatus, out[idx].AuthDetail = currentDetectHarnessAuthFunc()(ctx, k)
		}(i, kind, meta.RequiresLogin)
	}
	wg.Wait()
	return out
}
func (h *Hub) Models(ctx context.Context, kind string) ([]string, error) {
	r, err := h.registry.Get(kind)
	if err != nil {
		return nil, err
	}
	return r.Models(ctx)
}
func (h *Hub) ModelDisplayNames(ctx context.Context, kind string) map[string]string {
	r, err := h.registry.Get(kind)
	if err != nil {
		return nil
	}
	nl, ok := r.(harness.ModelNameLister)
	if !ok {
		return nil
	}
	return nl.ModelDisplayNames(ctx)
}
func (h *Hub) WarmModelsCache(ctx context.Context) {
	var wg sync.WaitGroup
	for _, r := range h.registry.All() {
		wg.Add(1)
		go func(runner harness.Harness) {
			defer wg.Done()
			kind := runner.Kind()
			var installed bool
			if bd, ok := runner.(harness.BinaryDetector); ok && bd.IsCustom() {
				installed, _ = bd.DetectBinary()
			} else {
				installed, _ = currentDetectHarnessFunc()(kind)
			}
			if !installed {
				return
			}
			_, _ = h.Models(ctx, kind)
		}(r)
	}
	wg.Wait()
}
func (h *Hub) ValidateHarnessKey(kind string) error {
	if kind = strings.TrimSpace(kind); kind == "" {
		return errors.New("harness ID is required")
	}
	_, err := h.registry.Get(kind)
	return err
}
func (h *Hub) HarnessSupportsCompact(kind string) bool {
	if kind = strings.ToLower(strings.TrimSpace(kind)); kind == "" {
		return false
	}
	r, err := h.registry.Get(kind)
	if err != nil {
		return false
	}
	return harness.SupportsCompact(r)
}
func (h *Hub) ValidateHarnessInstalled(kind string) error {
	kind = strings.TrimSpace(kind)
	r, err := h.registry.Get(kind)
	if err != nil {
		return err
	}
	if bd, ok := r.(harness.BinaryDetector); ok && bd.IsCustom() {
		if installed, _ := bd.DetectBinary(); !installed {
			return fmt.Errorf("harness %q is not installed", kind)
		}
		return nil
	}
	if installed, _ := currentDetectHarnessFunc()(kind); !installed {
		return fmt.Errorf("harness %q is not installed", kind)
	}
	return nil
}
func SetHarnessDetectorForTest(fn func(string) (bool, string)) func() {
	prev := currentDetectHarnessFunc()
	if fn == nil {
		fn = harness.DetectHarnessCached
	}
	detectHarnessFuncPtr.Store(&fn)
	return func() { detectHarnessFuncPtr.Store(&prev) }
}
func SetHarnessAuthDetectorForTest(fn func(context.Context, string) (string, string)) func() {
	prev := currentDetectHarnessAuthFunc()
	if fn == nil {
		fn = harness.DetectHarnessAuthCached
	}
	detectHarnessAuthFuncPtr.Store(&fn)
	return func() { detectHarnessAuthFuncPtr.Store(&prev) }
}
func (h *Hub) ValidateHarnessReady(ctx context.Context, kind string) error {
	kind = strings.TrimSpace(kind)
	if err := h.ValidateHarnessInstalled(kind); err != nil {
		return err
	}
	if r, err := h.registry.Get(kind); err == nil {
		if bd, ok := r.(harness.BinaryDetector); ok && bd.IsCustom() {
			return nil
		}
	}
	if status, detail := currentDetectHarnessAuthFunc()(ctx, kind); status == "needs_login" {
		if detail != "" {
			return fmt.Errorf("harness %q requires login (%s)", kind, detail)
		}
		return fmt.Errorf("harness %q requires login", kind)
	}
	return nil
}
func (h *Hub) ValidateRoutineHarnessReady(ctx context.Context, kind string) error {
	kind = strings.TrimSpace(kind)
	r, err := h.registry.Get(kind)
	if err != nil {
		return err
	}
	if bd, ok := r.(harness.BinaryDetector); ok && bd.IsCustom() {
		if installed, _ := bd.DetectBinary(); !installed {
			return fmt.Errorf("harness %q is not installed", kind)
		}
		return nil
	}
	if !isBuiltinHarnessRunner(r) {
		return nil
	}
	return h.ValidateHarnessReady(ctx, kind)
}
func (h *Hub) ValidateModelForHarness(ctx context.Context, kind, model string) error {
	model = strings.TrimSpace(model)
	if err := config.ValidateModelID(model); err != nil {
		return err
	}
	if model == "" {
		return nil
	}
	kind = strings.TrimSpace(kind)
	zzIf(kind == "", func() { kind = h.DefaultHarness() })
	r, err := h.registry.Get(kind)
	if err != nil {
		return err
	}
	models, err := h.Models(ctx, kind)
	if err != nil {
		return err
	}
	if len(models) > 0 {
		if harness.ValidateModelInCatalogWithOptions(kind, model, models, harness.ValidateModelOptions{
			DisplayNames:        h.ModelDisplayNames(ctx, kind),
			ConfigThoughtValues: harness.ThoughtOptionValuesFromDescriptors(harness.ModelOptionDescriptorsOf(r)),
		}) {
			return nil
		}
		limit := 15
		zzIf(len(models) < limit, func() { limit = len(models) })
		sample := strings.Join(models[:limit], ", ")
		zzIf(len(models) > limit, func() { sample += fmt.Sprintf(" ... (total %d)", len(models)) })
		return fmt.Errorf("model %q is not in %s's available model list [%s]; run `pebble settings models --harness %s` or pass --force for a custom model ID", model, kind, sample, kind)
	}
	return nil
}

const routineModelPreflightTimeout = 10 * time.Second

// CheckRoutineModelAvailable checks whether model is syntactically valid and
// present in harness kind's live advertised model catalog before spawning a
// routine task. When model is empty, or when the harness does not advertise a
// non-empty live catalog (or catalog lookup transiently fails), it returns
// (true, "") so runtime-phase model fallback remains authoritative.
func (h *Hub) CheckRoutineModelAvailable(ctx context.Context, kind, model string) (bool, string) {
	model = strings.TrimSpace(model)
	if err := config.ValidateModelID(model); err != nil {
		return false, err.Error()
	}
	if model == "" {
		return true, ""
	}
	kind = strings.TrimSpace(kind)
	if kind == "" {
		kind = h.DefaultHarness()
	}
	r, err := h.registry.Get(kind)
	if err != nil {
		return false, err.Error()
	}
	probeCtx := ctx
	if probeCtx == nil {
		probeCtx = context.Background()
	}
	probeCtx, cancel := context.WithTimeout(probeCtx, routineModelPreflightTimeout)
	defer cancel()
	var models []string
	if lp, ok := r.(harness.LiveModelCatalogProvider); ok {
		var live bool
		models, live, err = lp.LiveModels(probeCtx)
		if err != nil || !live || len(models) == 0 {
			return true, ""
		}
	} else {
		models, err = h.Models(probeCtx, kind)
		if err != nil || len(models) == 0 {
			return true, ""
		}
	}
	if harness.ValidateModelInCatalogWithOptions(kind, model, models, harness.ValidateModelOptions{
		DisplayNames:        h.ModelDisplayNames(probeCtx, kind),
		ConfigThoughtValues: harness.ThoughtOptionValuesFromDescriptors(harness.ModelOptionDescriptorsOf(r)),
	}) {
		return true, ""
	}
	return false, fmt.Sprintf("model %q is not in %s's available model list", model, kind)
}
func (h *Hub) ValidateGlobalDefaultModel(ctx context.Context, defaultHarness, defaultModel string) error {
	defaultModel = strings.TrimSpace(defaultModel)
	if err := config.ValidateModelID(defaultModel); err != nil {
		return err
	}
	if defaultModel == "" {
		return nil
	}
	defaultHarness = strings.TrimSpace(defaultHarness)
	zzIf(defaultHarness == "", func() { defaultHarness = h.DefaultHarness() })
	effective := (&config.HubConfig{DefaultHarness: defaultHarness, DefaultModel: defaultModel}).DefaultModelFor(defaultHarness)
	if effective == "" {
		return fmt.Errorf("defaultModel %q does not apply to defaultHarness %q; set a compatible model or use --harness-model", defaultModel, defaultHarness)
	}
	return h.ValidateModelForHarness(ctx, defaultHarness, effective)
}
func (h *Hub) PreviewDefaultModelsImpact(nextDefaultModel string, nextPerHarness map[string]string) []string {
	return h.PreviewDefaultModelsImpactForHarness(h.DefaultHarness(), nextDefaultModel, nextPerHarness)
}
func (h *Hub) PreviewDefaultModelsImpactForHarness(nextDefaultHarness, nextDefaultModel string, nextPerHarness map[string]string) []string {
	effHarness := strings.TrimSpace(nextDefaultHarness)
	if effHarness == "" {
		effHarness = h.DefaultHarness()
	}
	tmpCfg := &config.HubConfig{DefaultHarness: effHarness, DefaultModel: strings.TrimSpace(nextDefaultModel), DefaultModels: nextPerHarness}
	h.lanesMu.RLock()
	defer h.lanesMu.RUnlock()
	affected := make([]string, 0)
	for _, id := range h.order {
		lane := h.lanes[id]
		if lane == nil {
			continue
		}
		targetHarness := lane.bot.Harness
		if lane.bot.HarnessInherited {
			targetHarness = effHarness
		}
		harnessChanged := targetHarness != lane.bot.Harness
		modelChanged := false
		if lane.bot.ModelInherited {
			next := tmpCfg.DefaultModelFor(targetHarness)
			modelChanged = next != lane.bot.Model
		}
		zzIf(harnessChanged || modelChanged, func() { affected = append(affected, lane.bot.ID) })
	}
	return affected
}
