package harness

import (
	"bot-hub/internal/config"
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"os"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

func acpClientCapabilities() map[string]any {
	return map[string]any{
		"fs": map[string]any{
			"readTextFile":  true,
			"writeTextFile": true,
		},
		"elicitation": map[string]any{
			"form": map[string]any{},
		},
		"session": map[string]any{
			"configOptions": map[string]any{
				"boolean": true,
			},
		},
	}
}
func acpInitializeParams() map[string]any {
	return map[string]any{"protocolVersion": 2, "info": map[string]any{"name": config.MCPServerName, "title": "Pebble", "version": "1.0.0"}, "capabilities": acpClientCapabilities(), "clientCapabilities": acpClientCapabilities(), "clientInfo": map[string]any{"name": config.MCPServerName, "version": "1.0.0"}}
}
func acpInitializeParamsV1() map[string]any {
	return map[string]any{"protocolVersion": 1, "clientCapabilities": acpClientCapabilities(), "clientInfo": map[string]any{"name": config.MCPServerName, "version": "1.0.0"}}
}
var (
	acpProtocolVersionMismatchPatterns = [...]string{"protocolversion", "protocol version", "unsupported version", "unsupported protocol", "unknown field"}
	acpJSONTrueBytes                   = []byte("true")
	acpJSONFalseBytes                  = []byte("false")
)

func isACPProtocolVersionMismatchError(err error) bool {
	if err == nil {
		return false
	}
	var rpcErr *acpRPCError
	if !errors.As(err, &rpcErr) {
		return false
	}
	if rpcErr.code == -32022 || rpcErr.code == -32602 {
		return true
	}
	msg := strings.ToLower(strings.TrimSpace(rpcErr.message))
	for _, pat := range acpProtocolVersionMismatchPatterns {
		if strings.Contains(msg, pat) {
			return true
		}
	}
	return false
}

type acpAgentCapabilities struct {
	ProtocolVersion              int
	LoadSession                  bool
	PromptImage                  *bool
	PromptAudio, EmbeddedContext bool
	SessionResume                *bool
	SessionClose                 bool
	InitCurrentModel             string
	InitAvailableModels          []string
	InitAvailableCommands        []SlashCommand
}

func parseACPCapabilityFlag(raw json.RawMessage) (present bool, enabled bool) {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 {
		return false, false
	}
	if bytes.Equal(trimmed, acpJSONNullBytes) {
		return true, false
	}
	if bytes.Equal(trimmed, acpJSONTrueBytes) {
		return true, true
	}
	if bytes.Equal(trimmed, acpJSONFalseBytes) {
		return true, false
	}
	if trimmed[0] == '{' {
		return true, true
	}
	return true, false
}
func parseACPInitializeResult(raw json.RawMessage) acpAgentCapabilities {
	if len(raw) == 0 {
		return acpAgentCapabilities{ProtocolVersion: 1}
	}
	var res struct {
		ProtocolVersion   int `json:"protocolVersion"`
		AgentCapabilities *struct {
			LoadSession        bool `json:"loadSession"`
			PromptCapabilities *struct {
				Image           *bool `json:"image"`
				Audio           bool  `json:"audio"`
				EmbeddedContext bool  `json:"embeddedContext"`
			} `json:"promptCapabilities"`
			SessionCapabilities *struct {
				Resume json.RawMessage `json:"resume"`
				Close  json.RawMessage `json:"close"`
			} `json:"sessionCapabilities"`
		} `json:"agentCapabilities"`
		Capabilities *struct {
			Session *struct {
				Prompt *struct {
					Image           json.RawMessage `json:"image"`
					Audio           json.RawMessage `json:"audio"`
					EmbeddedContext json.RawMessage `json:"embeddedContext"`
				} `json:"prompt"`
				Resume json.RawMessage `json:"resume"`
				Close  json.RawMessage `json:"close"`
			} `json:"session"`
		} `json:"capabilities"`
		Meta *struct {
			ModelState *struct {
				CurrentModelID  string            `json:"currentModelId"`
				AvailableModels []json.RawMessage `json:"availableModels"`
			} `json:"modelState"`
			AvailableCommands []acpAvailableCommand `json:"availableCommands"`
		} `json:"_meta"`
	}
	if json.Unmarshal(raw, &res) != nil {
		return acpAgentCapabilities{ProtocolVersion: 1}
	}
	ver := res.ProtocolVersion
	if ver <= 0 {
		ver = 1
	}
	caps := acpAgentCapabilities{ProtocolVersion: ver}
	if ac := res.AgentCapabilities; ac != nil {
		if caps.LoadSession = ac.LoadSession; ac.PromptCapabilities != nil {
			caps.PromptImage, caps.PromptAudio, caps.EmbeddedContext = ac.PromptCapabilities.Image, ac.PromptCapabilities.Audio, ac.PromptCapabilities.EmbeddedContext
		}
		if ac.SessionCapabilities != nil {
			if present, enabled := parseACPCapabilityFlag(ac.SessionCapabilities.Resume); present {
				v := enabled
				caps.SessionResume = &v
			}
			if _, enabled := parseACPCapabilityFlag(ac.SessionCapabilities.Close); enabled {
				caps.SessionClose = true
			}
		}
	}
	if ver >= 2 {
		t := true
		caps.SessionResume, caps.SessionClose = &t, true
	}
	if res.Capabilities != nil && res.Capabilities.Session != nil {
		sc := res.Capabilities.Session
		if sc.Prompt != nil {
			if present, enabled := parseACPCapabilityFlag(sc.Prompt.Image); present {
				v := enabled
				caps.PromptImage = &v
			}
			if _, enabled := parseACPCapabilityFlag(sc.Prompt.Audio); enabled {
				caps.PromptAudio = true
			}
			if _, enabled := parseACPCapabilityFlag(sc.Prompt.EmbeddedContext); enabled {
				caps.EmbeddedContext = true
			}
		}
		if present, enabled := parseACPCapabilityFlag(sc.Resume); present {
			v := enabled
			caps.SessionResume = &v
		}
		if present, enabled := parseACPCapabilityFlag(sc.Close); present {
			caps.SessionClose = enabled
		}
	}
	if res.Meta != nil {
		if ms := res.Meta.ModelState; ms != nil {
			caps.InitCurrentModel = strings.TrimSpace(ms.CurrentModelID)
			seen := make(map[string]bool, len(ms.AvailableModels))
			addModel := func(id string) {
				id = strings.TrimSpace(id)
				if id == "" || seen[id] {
					return
				}
				seen[id] = true
				caps.InitAvailableModels = append(caps.InitAvailableModels, id)
			}
			for _, item := range ms.AvailableModels {
				var s string
				if json.Unmarshal(item, &s) == nil {
					addModel(s)
					continue
				}
				var m struct {
					ID      string `json:"id"`
					ModelID string `json:"modelId"`
				}
				if json.Unmarshal(item, &m) == nil {
					addModel(m.ModelID)
					addModel(m.ID)
				}
			}
		}
		if len(res.Meta.AvailableCommands) > 0 {
			caps.InitAvailableCommands = parseACPCommands(res.Meta.AvailableCommands)
		}
	}
	return caps
}

func acpMCPServers(opts RunOptions) []any {
	if opts.isTextOnly() || len(opts.MCPCommand) == 0 {
		return []any{}
	}
	mcpEnv := effectiveMCPEnv(opts)
	keys := make([]string, 0, len(mcpEnv))
	for k := range mcpEnv {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	env := make([]map[string]string, 0, len(keys))
	for _, k := range keys {
		env = append(env, map[string]string{"name": k, "value": mcpEnv[k]})
	}
	return []any{map[string]any{"name": config.MCPServerName, "command": opts.MCPCommand[0], "args": opts.MCPCommand[1:], "env": env}}
}
func acpMCPServersWithExtra(opts RunOptions, extra []any) []any {
	if opts.isTextOnly() {
		return []any{}
	}
	base := acpMCPServers(opts)
	if len(extra) == 0 {
		return base
	}
	byName := make(map[string]any, len(base)+len(extra))
	for _, item := range extra {
		m, ok := item.(map[string]any)
		if !ok {
			continue
		}
		name, _ := m["name"].(string)
		if name = strings.TrimSpace(name); name == "" {
			continue
		}
		byName[name] = m
	}
	for _, item := range base {
		m, ok := item.(map[string]any)
		if !ok {
			continue
		}
		name, _ := m["name"].(string)
		if name = strings.TrimSpace(name); name == "" {
			continue
		}
		byName[name] = m
	}
	if len(byName) == 0 {
		return []any{}
	}
	names := make([]string, 0, len(byName))
	for name := range byName {
		names = append(names, name)
	}
	sort.Strings(names)
	out := make([]any, 0, len(names))
	for _, name := range names {
		out = append(out, byName[name])
	}
	return out
}

func isACPBypassMode(modeID string) bool {
	switch strings.ToLower(strings.TrimSpace(modeID)) {
	case "bypasspermissions", "bypass", "yolo", "auto", "autopilot", "#autopilot":
		return true
	default:
		return false
	}
}
func pickACPMode(available map[string]bool, permMode string) string {
	if len(available) == 0 {
		return ""
	}
	var candidates []string
	switch permMode {
	case config.PermissionModeAuto:
		candidates = []string{"bypassPermissions", "bypass", "yolo", "auto", "autopilot", "#autopilot"}
	case config.PermissionModeAsk:
		candidates = []string{"default", "ask", "manual", "agent", "#agent"}
	case config.PermissionModePlan:
		candidates = []string{"plan", "#plan"}
	}
	for _, c := range candidates {
		if available[c] {
			return c
		}
	}
	return ""
}

type acpSessionInfo struct {
	SessionID                                  string
	Resumed                                    bool
	AvailableModes                             map[string]bool
	CurrentMode, CurrentModel                  string
	AdvertisesModels                           bool
	AvailableModels                            map[string]bool
	ModelConfigID, AgentConfigID, CurrentAgent string
}
type acpClient struct {
	*lineProc
	acpTurnState
	mux                                                                       *rpcMux
	notifMu                                                                   sync.Mutex
	activeQueue                                                               *rpcMuxEventQueue
	logPrefix                                                                 string
	workspace, sessionID                                                      string
	envFP                                                                     poolEnvFingerprint
	protocolVersion                                                           int
	agentCaps                                                                 acpAgentCapabilities
	availableModes                                                            map[string]bool
	appliedMode                                                               string
	bypassSession                                                             bool
	appliedModel, appliedThoughtLevel                                         string
	advertisesModels                                                          bool
	allowUnadvertisedModelSet                                                 bool
	availableModels                                                           map[string]bool
	availableModelNames                                                       map[string]string
	availableModelLabels                                                      map[string]string
	configModelValues, configThoughtValues                                    map[string]bool
	modelConfigID, agentConfigID, thoughtConfigID, appliedAgent, sessionTitle string
	optionDescriptors                                                         []ModelOptionDescriptor
	appliedOptions                                                            map[string]string
	onOptionDescriptors                                                       func([]ModelOptionDescriptor)
	onModelsUpdate                                                            func(map[string]bool, map[string]string)
	sessionOpenTimeout, controlRPCTimeout                                     time.Duration
	activeReqs                                                                atomic.Int32
	lastHandshakeMs, lastSessionOpenMs                                        int64
	extraMCPServers                                                           []any
}

func (c *acpClient) effectiveSessionOpenTimeout() time.Duration {
	if c != nil && c.sessionOpenTimeout > 0 {
		return c.sessionOpenTimeout
	}
	return acpSessionOpenTimeout
}
func (c *acpClient) effectiveControlRPCTimeout() time.Duration {
	if c != nil && c.controlRPCTimeout > 0 {
		return c.controlRPCTimeout
	}
	return acpControlRPCTimeout
}
func (c *acpClient) stderrDetail() string {
	if c == nil || c.lineProc == nil || c.lineProc.stderr == nil {
		return ""
	}
	return strings.TrimSpace(c.lineProc.stderr.String())
}

var acpNetworkErrorPatterns = [...]string{
	"token refresh failed due to network error",
	"network error",
	"i/o timeout",
	"dial tcp",
	"connection refused",
	"connection reset",
	"no such host",
	"network is unreachable",
	"tls handshake",
	"handshake timeout",
	"ssl_error_syscall",
	"proxyconnect",
	"unexpected eof",
	"context deadline exceeded",
	"client.timeout",
	"temporary failure in name resolution",
}

func hasACPNetworkErrorSignal(lower string) bool {
	for _, pat := range acpNetworkErrorPatterns {
		if strings.Contains(lower, pat) {
			return true
		}
	}
	if idx := strings.Index(lower, ": eof"); idx >= 0 {
		end := idx + len(": eof")
		if end == len(lower) || !isWordByte(lower[end]) {
			return true
		}
	}
	return false
}

func hasACPCatalogLoadFailureSignal(lower string) bool {
	if strings.Contains(lower, "failed to get model config") {
		return true
	}
	if containsAny(lower, "loadcodeassist", "fetchavailablemodels", "cache(availablemodels)", "cache(loadcodeassistresponse)") {
		if containsAny(lower, "error", "fail", "timeout", "timed out", "refused", "reset", "unavailable", "eof", "502", "503", "504") {
			return true
		}
	}
	return false
}

func extractACPLogClueByMatcher(match func(lower string) bool, sources ...string) string {
	for _, src := range sources {
		if strings.TrimSpace(src) == "" {
			continue
		}
		segments := strings.Split(strings.ReplaceAll(src, "\r\n", "\n"), "\n")
		for i := len(segments) - 1; i >= 0; i-- {
			parts := strings.Split(segments[i], " | ")
			for j := len(parts) - 1; j >= 0; j-- {
				line := strings.TrimSpace(parts[j])
				if line == "" {
					continue
				}
				if match(strings.ToLower(line)) {
					return redactACPLogText(strings.Join(strings.Fields(line), " "), 240)
				}
			}
		}
	}
	return ""
}

func extractACPNetworkErrorClue(sources ...string) string {
	return extractACPLogClueByMatcher(hasACPNetworkErrorSignal, sources...)
}

func extractACPCatalogErrorClue(sources ...string) string {
	if clue := extractACPNetworkErrorClue(sources...); clue != "" {
		return clue
	}
	return extractACPLogClueByMatcher(hasACPCatalogLoadFailureSignal, sources...)
}

func isACPUnknownModelError(err error) bool {
	if err == nil {
		return false
	}
	var rpcErr *acpRPCError
	if errors.As(err, &rpcErr) && rpcErr.code == -32602 {
		lower := strings.ToLower(strings.TrimSpace(rpcErr.message))
		if lower == "" || containsAny(lower, "model", "unknown", "invalid", "unavailable", "not found") {
			return true
		}
	}
	lower := strings.ToLower(err.Error())
	return containsAny(lower, "unknown model", "model not found", "model is unavailable", "invalid model")
}

func checkACPEmptyCatalogDegraded(prefix, botID, modelID string, catalogEmpty bool, stderr, extraLogTail string, redactSecrets []string) error {
	if !catalogEmpty {
		return nil
	}
	prefix = cmp.Or(strings.TrimSpace(prefix), "acp")
	cleanStderr := redactACPLogText(strings.Join(strings.Fields(RedactString(stderr, redactSecrets)), " "), 320)
	cleanTail := redactACPLogText(RedactString(extraLogTail, redactSecrets), 1200)
	clue := extractACPCatalogErrorClue(cleanStderr, cleanTail)
	if clue == "" {
		return nil
	}
	log.Printf("[%s] openSession returned empty model catalog with upstream error bot=%q model=%q clue=%q", prefix, botID, modelID, clue)
	return &acpTransientCatalogError{prefix: prefix, modelID: modelID, clue: clue}
}

func enrichACPSetModelError(prefix, botID, modelID string, err error, catalogEmpty, modelKnown bool, stderr, extraLogTail string, redactSecrets []string) error {
	if err == nil || errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) || errors.Is(err, ErrSessionResumeUnavailable) {
		return err
	}
	prefix = cmp.Or(strings.TrimSpace(prefix), "acp")
	cleanStderr := redactACPLogText(strings.Join(strings.Fields(RedactString(stderr, redactSecrets)), " "), 320)
	cleanTail := redactACPLogText(RedactString(extraLogTail, redactSecrets), 1200)
	if cleanStderr != "" || cleanTail != "" {
		switch {
		case cleanStderr != "" && cleanTail != "":
			log.Printf("[%s] setModel failed bot=%q model=%q emptyCatalog=%v err=%q stderr=%q logTail=%q", prefix, botID, modelID, catalogEmpty, RedactString(err.Error(), redactSecrets), cleanStderr, cleanTail)
		case cleanStderr != "":
			log.Printf("[%s] setModel failed bot=%q model=%q emptyCatalog=%v err=%q stderr=%q", prefix, botID, modelID, catalogEmpty, RedactString(err.Error(), redactSecrets), cleanStderr)
		default:
			log.Printf("[%s] setModel failed bot=%q model=%q emptyCatalog=%v err=%q logTail=%q", prefix, botID, modelID, catalogEmpty, RedactString(err.Error(), redactSecrets), cleanTail)
		}
	}
	if catalogEmpty {
		if clue := extractACPCatalogErrorClue(cleanStderr, cleanTail); clue != "" {
			return &acpTransientCatalogError{prefix: prefix, modelID: modelID, clue: clue, cause: err}
		}
		if modelKnown && isACPUnknownModelError(err) {
			return &acpTransientCatalogError{prefix: prefix, modelID: modelID, cause: err}
		}
	}
	if cleanStderr != "" && !strings.Contains(err.Error(), cleanStderr) {
		return fmt.Errorf("%w (stderr: %s)", err, cleanStderr)
	}
	return err
}

func enrichACPControlError(prefix, action, botID string, err error, stderr, extraLogTail string, redactSecrets []string) error {
	if err == nil || errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) || errors.Is(err, ErrSessionResumeUnavailable) {
		return err
	}
	prefix = cmp.Or(strings.TrimSpace(prefix), "acp")
	cleanStderr := redactACPLogText(strings.Join(strings.Fields(RedactString(stderr, redactSecrets)), " "), 320)
	cleanTail := redactACPLogText(RedactString(extraLogTail, redactSecrets), 1200)
	if cleanStderr != "" || cleanTail != "" {
		log.Printf("[%s] %s failed bot=%q err=%q stderr=%q logTail=%q", prefix, action, botID, RedactString(err.Error(), redactSecrets), cleanStderr, cleanTail)
	}
	if cleanStderr != "" && !strings.Contains(err.Error(), cleanStderr) {
		return fmt.Errorf("%w (stderr: %s)", err, cleanStderr)
	}
	return err
}

func enrichACPOpenSessionError(prefix, botID string, err error, stderr, extraLogTail string, redactSecrets []string) error {
	if err == nil || errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) || errors.Is(err, ErrSessionResumeUnavailable) {
		return err
	}
	prefix = cmp.Or(strings.TrimSpace(prefix), "acp")
	cleanStderr := redactACPLogText(strings.Join(strings.Fields(RedactString(stderr, redactSecrets)), " "), 320)
	cleanTail := redactACPLogText(RedactString(extraLogTail, redactSecrets), 1200)
	if cleanStderr != "" || cleanTail != "" {
		switch {
		case cleanStderr != "" && cleanTail != "":
			log.Printf("[%s] openSession failed bot=%q err=%q stderr=%q logTail=%q", prefix, botID, RedactString(err.Error(), redactSecrets), cleanStderr, cleanTail)
		case cleanStderr != "":
			log.Printf("[%s] openSession failed bot=%q err=%q stderr=%q", prefix, botID, RedactString(err.Error(), redactSecrets), cleanStderr)
		default:
			log.Printf("[%s] openSession failed bot=%q err=%q logTail=%q", prefix, botID, RedactString(err.Error(), redactSecrets), cleanTail)
		}
	}
	if ClassifyError(err, "").Kind == ErrorKindAuthRequired {
		if clue := extractACPNetworkErrorClue(cleanStderr, cleanTail); clue != "" {
			return &acpNetworkAuthError{prefix: prefix, clue: clue, cause: err}
		}
	}
	if cleanStderr != "" && !strings.Contains(err.Error(), cleanStderr) {
		return fmt.Errorf("%w (stderr: %s)", err, cleanStderr)
	}
	return err
}
func newACPClient(lp *lineProc, workspace, logPrefix string, onInitLine func([]byte) error) *acpClient {
	logPrefix = cmp.Or(logPrefix, "acp")
	c := &acpClient{
		lineProc:       lp,
		logPrefix:      logPrefix,
		workspace:      workspace,
		availableModes: make(map[string]bool),
	}
	c.mux = newRPCMux(
		lp,
		logPrefix,
		func(msg rpcMessage) { c.handleServerRequest(msg) },
		func(msg rpcMessage) { c.dispatchNotification(msg) },
		func(error) { c.cancelAllPerms() },
	)
	if onInitLine != nil {
		c.mux.SetInitProbe(onInitLine)
	}
	return c
}

func (c *acpClient) dispatchNotification(msg rpcMessage) {
	c.notifMu.Lock()
	q := c.activeQueue
	c.notifMu.Unlock()
	if q != nil {
		m := msg
		q.push(rpcMuxEvent{Msg: &m})
	}
}
func (c *acpClient) applyModeUpdate(modeID string) {
	if modeID = strings.TrimSpace(modeID); modeID == "" {
		return
	}
	if c.appliedMode = modeID; isACPBypassMode(modeID) {
		c.bypassSession = true
	}
}

func resolveACPConfigModel(currentModel, modelVal, thoughtVal string, available map[string]bool) string {
	currentModel, modelVal, thoughtVal = strings.TrimSpace(currentModel), strings.TrimSpace(modelVal), strings.TrimSpace(thoughtVal)
	if modelVal != "" {
		if thoughtVal != "" {
			if m, ok := matchAvailableACPModel(available, modelVal+"-"+thoughtVal); ok {
				return m
			}
			if currentModel != "" && strings.HasPrefix(strings.ToLower(currentModel), strings.ToLower(modelVal)+"-") {
				return modelVal + "-" + thoughtVal
			}
		}
		if thoughtVal == "" && currentModel != "" && strings.HasPrefix(strings.ToLower(currentModel), strings.ToLower(modelVal)+"-") {
			if m, ok := matchAvailableACPModel(available, currentModel); ok {
				return m
			}
			if len(available) == 0 {
				return currentModel
			}
		}
		return modelVal
	}
	if thoughtVal != "" && currentModel != "" {
		if m, ok := matchAvailableACPModel(available, currentModel+"-"+thoughtVal); ok {
			return m
		}
		if idx := strings.LastIndex(currentModel, "-"); idx > 0 {
			if m, ok := matchAvailableACPModel(available, currentModel[:idx]+"-"+thoughtVal); ok {
				return m
			}
		}
	}
	return currentModel
}

type acpModelResolution struct {
	modelID            string
	configModelValue   string
	configThoughtValue string
	keepSessionDefault bool
}

func mapKeysSlice(m map[string]bool) []string {
	if len(m) == 0 {
		return nil
	}
	out := make([]string, 0, len(m))
	for k, ok := range m {
		if ok {
			out = append(out, k)
		}
	}
	sort.Strings(out)
	return out
}

// resolveRequestedModel normalizes a requested model ID against the live model
// catalog and configOptions advertised by the ACP server using the shared
// ResolveModel single source of truth.
func (c *acpClient) resolveRequestedModel(requested string) acpModelResolution {
	req := strings.TrimSpace(requested)
	if c == nil || req == "" {
		return acpModelResolution{modelID: req}
	}
	resolved := ResolveModel(req, ResolveModelOptions{
		Available:              mapKeysSlice(c.availableModels),
		DisplayNames:           c.availableModelNames,
		ConfigModelValues:      mapKeysSlice(c.configModelValues),
		ConfigThoughtValues:    mapKeysSlice(c.configThoughtValues),
		ThoughtSeparators:      "-:",
		AllowedThoughtSuffixes: acpThoughtSuffixes,
		AllowProviderStrip:     true,
		CurrentModel:           c.appliedModel,
		Fallback:               ModelFallbackSameFamilyOrKeepCurrent,
		LogPrefix:              c.logPrefix,
	})
	return acpModelResolution{
		modelID:            resolved.ModelID,
		configModelValue:   resolved.ConfigModelValue,
		configThoughtValue: resolved.ConfigThoughtValue,
		keepSessionDefault: resolved.KeepSessionDefault,
	}
}

// setModel switches the session's active model via session/set_model with
// fallback to session/set_config_option, unified across generic ACP harnesses
// and agy ACP.
func (c *acpClient) setModel(ctx context.Context, modelID string) error {
	if modelID = strings.TrimSpace(modelID); modelID == "" || strings.EqualFold(modelID, "default") {
		return nil
	}
	if !c.allowUnadvertisedModelSet && !c.advertisesModels && c.modelConfigID == "" {
		return nil
	}
	res := c.resolveRequestedModel(modelID)
	if res.keepSessionDefault {
		return nil
	}
	modelID = res.modelID
	if sameACPModelID(c.appliedModel, modelID) {
		return nil
	}
	timeout := c.effectiveControlRPCTimeout()
	if c.advertisesModels || c.allowUnadvertisedModelSet {
		mCtx, mCancel := context.WithTimeout(ctx, timeout)
		_, mErr := c.call(mCtx, "session/set_model", map[string]any{"sessionId": c.sessionID, "modelId": modelID}, nil)
		mCancel()
		if mErr == nil {
			c.appliedModel = modelID
			return nil
		}
		if errors.Is(mErr, context.DeadlineExceeded) && ctx.Err() == nil {
			return formatACPTimeoutError(c.logPrefix, "session/set_model", timeout, c.stderrDetail(), mErr)
		}
		if ctx.Err() != nil || !c.alive() {
			return mErr
		}
		if c.allowUnadvertisedModelSet || c.modelConfigID != "" || isACPMethodUnsupported(mErr) {
			cfgID := cmp.Or(c.modelConfigID, "model")
			cErr := c.applyModelConfigOption(ctx, timeout, cfgID, res)
			if cErr == nil {
				return nil
			}
			if ctx.Err() != nil || !c.alive() {
				return cErr
			}
			mUnsupported := isACPMethodUnsupported(mErr)
			if cUnsupported := isACPMethodUnsupported(cErr); !cUnsupported {
				if c.allowUnadvertisedModelSet {
					return cErr
				}
				return fmt.Errorf("switch model to %q failed: %w", modelID, cErr)
			}
			if !mUnsupported {
				if c.allowUnadvertisedModelSet {
					return mErr
				}
				return fmt.Errorf("switch model to %q failed: %w", modelID, mErr)
			}
			if !c.allowUnadvertisedModelSet {
				log.Printf("[%s] model switch RPC unsupported for %q (set_model=%v, set_config_option=%v); keeping server default", c.logPrefix, modelID, mErr, cErr)
			}
			return nil
		}
		if !isACPMethodUnsupported(mErr) {
			return fmt.Errorf("switch model to %q failed: %w", modelID, mErr)
		}
		log.Printf("[%s] session/set_model unsupported for %q (%v); keeping server default", c.logPrefix, modelID, mErr)
		return nil
	}
	cErr := c.applyModelConfigOption(ctx, timeout, c.modelConfigID, res)
	if cErr == nil {
		return nil
	}
	if ctx.Err() != nil || !c.alive() {
		return cErr
	}
	if !isACPMethodUnsupported(cErr) {
		return fmt.Errorf("switch model to %q failed: %w", modelID, cErr)
	}
	log.Printf("[%s] session/set_config_option(%s=%q) unsupported (%v); keeping server default", c.logPrefix, c.modelConfigID, modelID, cErr)
	return nil
}


func (c *acpClient) applyModelConfigOption(ctx context.Context, timeout time.Duration, cfgID string, res acpModelResolution) error {
	val := res.configModelValue
	if val == "" {
		val = res.modelID
	}
	cCtx, cCancel := context.WithTimeout(ctx, timeout)
	raw, err := c.call(cCtx, "session/set_config_option", map[string]any{"sessionId": c.sessionID, "configId": cfgID, "value": val}, nil)
	cCancel()
	if err != nil {
		if errors.Is(err, context.DeadlineExceeded) && ctx.Err() == nil {
			return formatACPTimeoutError(c.logPrefix, "session/set_config_option", timeout, c.stderrDetail(), err)
		}
		return err
	}
	var cfgRes struct {
		ConfigOptions []acpConfigOptionEntry `json:"configOptions"`
	}
	if len(raw) > 0 && json.Unmarshal(raw, &cfgRes) == nil && len(cfgRes.ConfigOptions) > 0 {
		c.applyConfigOptions(cfgRes.ConfigOptions)
	}
	if res.configThoughtValue != "" && c.thoughtConfigID != "" && !strings.EqualFold(strings.TrimSpace(c.appliedThoughtLevel), res.configThoughtValue) {
		tCtx, tCancel := context.WithTimeout(ctx, timeout)
		tRaw, tErr := c.call(tCtx, "session/set_config_option", map[string]any{"sessionId": c.sessionID, "configId": c.thoughtConfigID, "value": res.configThoughtValue}, nil)
		tCancel()
		if tErr != nil {
			if ctx.Err() != nil || !c.alive() {
				return tErr
			}
			if !isACPMethodUnsupported(tErr) {
				log.Printf("[%s] session/set_config_option(%s=%q) after model switch failed (%v); keeping server thought level", c.logPrefix, c.thoughtConfigID, res.configThoughtValue, tErr)
			}
		} else {
			c.appliedThoughtLevel = res.configThoughtValue
			var tCfgRes struct {
				ConfigOptions []acpConfigOptionEntry `json:"configOptions"`
			}
			if len(tRaw) > 0 && json.Unmarshal(tRaw, &tCfgRes) == nil && len(tCfgRes.ConfigOptions) > 0 {
				c.applyConfigOptions(tCfgRes.ConfigOptions)
			}
		}
	}
	if res.modelID != "" {
		c.appliedModel = res.modelID
	}
	return nil
}

func (c *acpClient) applyConfigOptions(opts []acpConfigOptionEntry) {
	var modelVal, thoughtVal string
	for _, opt := range opts {
		id, cat, val := strings.TrimSpace(opt.ID), strings.ToLower(strings.TrimSpace(opt.Category)), opt.CurrentValueString()
		if id == "model" || cat == "model" {
			if c.modelConfigID == "" && id != "" {
				c.modelConfigID = id
			}
			if val != "" {
				modelVal = val
			}
			recordModelOpt := func(v, name string) {
				v = strings.TrimSpace(v)
				if v == "" {
					return
				}
				if c.availableModels == nil {
					c.availableModels = make(map[string]bool)
				}
				c.availableModels[v] = true
				if c.configModelValues == nil {
					c.configModelValues = make(map[string]bool)
				}
				c.configModelValues[v] = true
				if label := strings.TrimSpace(name); label != "" {
					if c.availableModelLabels == nil {
						c.availableModelLabels = make(map[string]string)
					}
					if _, exists := c.availableModelLabels[v]; !exists && label != v {
						c.availableModelLabels[v] = label
					}
					n := strings.ToLower(label)
					if c.availableModelNames == nil {
						c.availableModelNames = make(map[string]string)
					}
					if _, exists := c.availableModelNames[n]; !exists {
						c.availableModelNames[n] = v
					}
				}
			}
			for _, o := range opt.Options {
				recordModelOpt(o.Value, o.Name)
				for _, sub := range o.Options {
					recordModelOpt(sub.Value, sub.Name)
				}
			}
		}
		if id == "thought_level" || cat == "thought_level" {
			if c.thoughtConfigID == "" && id != "" {
				c.thoughtConfigID = id
			}
			if val != "" {
				thoughtVal = val
			}
			recordThoughtOpt := func(v string) {
				if v = strings.TrimSpace(v); v != "" {
					if c.configThoughtValues == nil {
						c.configThoughtValues = make(map[string]bool)
					}
					c.configThoughtValues[v] = true
				}
			}
			for _, o := range opt.Options {
				recordThoughtOpt(o.Value)
				for _, sub := range o.Options {
					recordThoughtOpt(sub.Value)
				}
			}
		}
		if id == "mode" || cat == "mode" {
			if val != "" {
				c.applyModeUpdate(val)
			}
		}
		if id == "agent" || cat == "agent" {
			if c.agentConfigID == "" && id != "" {
				c.agentConfigID = id
			}
			if val != "" {
				c.appliedAgent = val
			}
		}
		if id != "" && val != "" {
			if c.appliedOptions == nil {
				c.appliedOptions = make(map[string]string)
			}
			c.appliedOptions[id] = val
		}
	}
	if descs, tID := extractACPOptionDescriptors(opts); len(descs) > 0 {
		c.optionDescriptors = descs
		if tID != "" {
			c.thoughtConfigID = tID
		}
		if c.onOptionDescriptors != nil {
			c.onOptionDescriptors(descs)
		}
	}
	if c.onModelsUpdate != nil && len(c.availableModels) > 0 {
		c.onModelsUpdate(c.availableModels, c.availableModelLabels)
	}
	if thoughtVal != "" {
		c.appliedThoughtLevel = thoughtVal
	}
	if modelVal != "" || thoughtVal != "" {
		effectiveThought := thoughtVal
		if effectiveThought == "" && modelVal != "" && !strings.HasPrefix(strings.ToLower(strings.TrimSpace(c.appliedModel)), strings.ToLower(modelVal)+"-") {
			effectiveThought = c.appliedThoughtLevel
		}
		if resolved := resolveACPConfigModel(c.appliedModel, modelVal, effectiveThought, c.availableModels); resolved != "" {
			c.appliedModel = resolved
		}
	}
}
func (c *acpClient) applySessionInfo(title string) {
	if title = strings.TrimSpace(title); title != "" {
		c.sessionTitle = title
	}
}
func (c *acpClient) call(ctx context.Context, method string, params any, onMsg func(rpcMessage)) (json.RawMessage, error) {
	var (
		raw json.RawMessage
		err error
	)
	if onMsg == nil {
		raw, err = c.mux.Call(ctx, method, params)
	} else {
		raw, err = c.callWithNotifications(ctx, method, params, onMsg)
	}
	if err != nil {
		if ctx.Err() != nil {
			c.cancelAllPerms()
			if method == "session/prompt" && c.sessionID != "" && c.alive() {
				_ = sendACPCancel(c.lineProc, c.sessionID)
			}
		}
		return nil, err
	}
	return raw, nil
}
func (c *acpClient) callWithNotifications(ctx context.Context, method string, params any, onMsg func(rpcMessage)) (json.RawMessage, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	q := newRPCMuxEventQueue()
	c.notifMu.Lock()
	prev := c.activeQueue
	c.activeQueue = q
	c.notifMu.Unlock()
	defer func() {
		c.notifMu.Lock()
		if c.activeQueue == q {
			c.activeQueue = prev
		}
		c.notifMu.Unlock()
	}()
	id, ch, err := c.mux.AllocRequest(method)
	if err != nil {
		return nil, err
	}
	if err := sendRPCRequest(c.mux.proc, id, method, params); err != nil {
		c.mux.CancelRequest(id)
		return nil, err
	}
	drain := func() {
		for _, ev := range q.drain() {
			if ev.Msg != nil {
				onMsg(*ev.Msg)
			}
		}
	}
	for {
		select {
		case res := <-ch:
			drain()
			return res.Result, res.Err
		case <-q.notify:
			drain()
		case <-ctx.Done():
			c.mux.CancelRequest(id)
			return nil, ctx.Err()
		}
	}
}
func (c *acpClient) handleServerRequest(msg rpcMessage) {
	dispatchACPServerRequest(c.lineProc, msg, func(string) (acpServerReqTarget, bool) {
		return acpServerReqTarget{
			State:      &c.acpTurnState,
			Workspace:  c.workspace,
			ActiveReqs: &c.activeReqs,
			OnReqChange: func() {
				c.notifMu.Lock()
				q := c.activeQueue
				c.notifMu.Unlock()
				if q != nil {
					q.signal()
				}
			},
		}, true
	})
}
func (c *acpClient) initialize(ctx context.Context) error {
	initStart := time.Now()
	timeout := c.effectiveSessionOpenTimeout()
	initCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	defer c.mux.SetInitProbe(nil)
	raw, err := c.call(initCtx, "initialize", acpInitializeParams(), nil)
	if err != nil && isACPProtocolVersionMismatchError(err) && ctx.Err() == nil {
		raw, err = c.call(initCtx, "initialize", acpInitializeParamsV1(), nil)
	}
	c.lastHandshakeMs = time.Since(initStart).Milliseconds()
	if err != nil && errors.Is(err, context.DeadlineExceeded) && ctx.Err() == nil {
		return formatACPTimeoutError(c.logPrefix, "initialize", timeout, c.stderrDetail(), err)
	}
	if err != nil {
		return err
	}
	c.agentCaps = parseACPInitializeResult(raw)
	if c.protocolVersion = c.agentCaps.ProtocolVersion; c.protocolVersion <= 0 {
		c.protocolVersion = 1
	}
	return nil
}
func (c *acpClient) openSession(ctx context.Context, workspace string, opts RunOptions, tryResume bool, fallbackPrefix string, onMsg func(rpcMessage)) (acpSessionInfo, error) {
	openStart := time.Now()
	timeout, cwd := c.effectiveSessionOpenTimeout(), workspace
	if cwd == "" {
		cwd, _ = os.Getwd()
	}
	mcpServers := acpMCPServersWithExtra(opts, c.extraMCPServers)
	wrapOnMsg := func(msg rpcMessage) {
		if params, ok := parseACPSessionUpdate(msg); ok {
			switch params.Update.SessionUpdate {
			case "current_mode_update":
				c.applyModeUpdate(params.Update.CurrentModeID)
			case "config_option_update":
				c.applyConfigOptions(params.Update.ConfigOptions)
			case "session_info_update":
				c.applySessionInfo(params.Update.Title)
			}
		}
		if onMsg != nil {
			onMsg(msg)
		}
	}
	var (
		res     json.RawMessage
		err     error
		sid     string
		resumed bool
	)
	if tryResume && !opts.Ephemeral && opts.SessionID != "" {
		skipResume := c.agentCaps.SessionResume != nil && !*c.agentCaps.SessionResume
		if skipResume && !c.agentCaps.LoadSession {
			return acpSessionInfo{}, WrapSessionResumeUnavailable(c.logPrefix, opts.SessionID, "method_unsupported", nil)
		}
		if !skipResume {
			resumeCtx, resumeCancel := context.WithTimeout(ctx, timeout)
			res, err = c.call(resumeCtx, "session/resume", map[string]any{"sessionId": opts.SessionID, "cwd": cwd, "mcpServers": mcpServers}, wrapOnMsg)
			resumeCancel()
			if err != nil {
				if errors.Is(err, context.DeadlineExceeded) && ctx.Err() == nil {
					err = formatACPTimeoutError(c.logPrefix, "session/resume", timeout, c.stderrDetail(), err)
				}
				if isACPMethodUnsupported(err) && c.agentCaps.LoadSession {
					res = nil
				} else if fallback, retErr := classifyACPResumeErrorFor(c.logPrefix, opts.SessionID, err); !fallback {
					return acpSessionInfo{}, retErr
				} else {
					res = nil
				}
			} else {
				sid, resumed = opts.SessionID, true
			}
		}
		if res == nil && c.agentCaps.LoadSession {
			loadCtx, loadCancel := context.WithTimeout(ctx, timeout)
			res, err = c.call(loadCtx, "session/load", map[string]any{"sessionId": opts.SessionID, "cwd": cwd, "mcpServers": mcpServers}, wrapOnMsg)
			loadCancel()
			if err != nil {
				if errors.Is(err, context.DeadlineExceeded) && ctx.Err() == nil {
					err = formatACPTimeoutError(c.logPrefix, "session/load", timeout, c.stderrDetail(), err)
				}
				if fallback, retErr := classifyACPResumeErrorFor(c.logPrefix, opts.SessionID, err); !fallback {
					return acpSessionInfo{}, retErr
				}
				res = nil
			} else {
				sid, resumed = opts.SessionID, true
			}
		} else if res == nil {
			return acpSessionInfo{}, WrapSessionResumeUnavailable(c.logPrefix, opts.SessionID, "method_unsupported", err)
		}
	}
	if res == nil {
		newCtx, newCancel := context.WithTimeout(ctx, timeout)
		res, err = c.call(newCtx, "session/new", map[string]any{"cwd": cwd, "mcpServers": mcpServers}, wrapOnMsg)
		newCancel()
		if err != nil {
			if errors.Is(err, context.DeadlineExceeded) && ctx.Err() == nil {
				return acpSessionInfo{}, formatACPTimeoutError(c.logPrefix, "session/new", timeout, c.stderrDetail(), err)
			}
			return acpSessionInfo{}, err
		}
	}
	var out struct {
		SessionID string `json:"sessionId"`
		Modes     *struct {
			CurrentModeID  string `json:"currentModeId"`
			AvailableModes []struct {
				ID string `json:"id"`
			} `json:"availableModes"`
		} `json:"modes"`
		Models *struct {
			CurrentModelID  string `json:"currentModelId"`
			AvailableModels []struct {
				ID      string `json:"id"`
				ModelID string `json:"modelId"`
				Name    string `json:"name"`
			} `json:"availableModels"`
		} `json:"models"`
		ConfigOptions []acpConfigOptionEntry `json:"configOptions"`
	}
	if _ = json.Unmarshal(res, &out); out.SessionID != "" {
		sid = out.SessionID
	}
	if sid == "" {
		sid = fmt.Sprintf("%s-%d", fallbackPrefix, time.Now().UnixNano())
	}
	modes := make(map[string]bool)
	var currentMode string
	if out.Modes != nil {
		currentMode = strings.TrimSpace(out.Modes.CurrentModeID)
		for _, m := range out.Modes.AvailableModes {
			if m.ID != "" {
				modes[m.ID] = true
			}
		}
	}
	var currentModel string
	var availModels map[string]bool
	var availModelNames map[string]string
	var availModelLabels map[string]string
	var cfgModelVals, cfgThoughtVals map[string]bool
	advertisesModels := false
	if out.Models != nil {
		advertisesModels, currentModel = true, strings.TrimSpace(out.Models.CurrentModelID)
		if len(out.Models.AvailableModels) > 0 {
			availModels = make(map[string]bool, len(out.Models.AvailableModels))
			for _, m := range out.Models.AvailableModels {
				canonical := strings.TrimSpace(m.ModelID)
				if canonical == "" {
					canonical = strings.TrimSpace(m.ID)
				}
				if id := strings.TrimSpace(m.ModelID); id != "" {
					availModels[id] = true
				}
				if id := strings.TrimSpace(m.ID); id != "" {
					availModels[id] = true
				}
				if label := strings.TrimSpace(m.Name); label != "" && canonical != "" {
					if label != canonical {
						if availModelLabels == nil {
							availModelLabels = make(map[string]string)
						}
						availModelLabels[canonical] = label
					}
					n := strings.ToLower(label)
					if availModelNames == nil {
						availModelNames = make(map[string]string)
					}
					availModelNames[n] = canonical
				}
			}
		}
	} else if c.agentCaps.InitCurrentModel != "" || len(c.agentCaps.InitAvailableModels) > 0 {
		advertisesModels, currentModel = true, c.agentCaps.InitCurrentModel
		if len(c.agentCaps.InitAvailableModels) > 0 {
			availModels = make(map[string]bool, len(c.agentCaps.InitAvailableModels))
			for _, id := range c.agentCaps.InitAvailableModels {
				if id = strings.TrimSpace(id); id != "" {
					availModels[id] = true
				}
			}
		}
	}
	var modelConfigID, agentConfigID, currentAgent, configModelVal, currentThoughtLevel string
	for _, opt := range out.ConfigOptions {
		id, cat, val := strings.TrimSpace(opt.ID), strings.ToLower(strings.TrimSpace(opt.Category)), opt.CurrentValueString()
		if id == "model" || cat == "model" {
			if modelConfigID == "" && id != "" {
				modelConfigID = id
			}
			if val != "" {
				configModelVal = val
			}
			recordModelOpt := func(v, name string) {
				v = strings.TrimSpace(v)
				if v == "" {
					return
				}
				if availModels == nil {
					availModels = make(map[string]bool)
				}
				availModels[v] = true
				if cfgModelVals == nil {
					cfgModelVals = make(map[string]bool)
				}
				cfgModelVals[v] = true
				if label := strings.TrimSpace(name); label != "" {
					if label != v {
						if availModelLabels == nil {
							availModelLabels = make(map[string]string)
						}
						if _, exists := availModelLabels[v]; !exists {
							availModelLabels[v] = label
						}
					}
					n := strings.ToLower(label)
					if availModelNames == nil {
						availModelNames = make(map[string]string)
					}
					if _, exists := availModelNames[n]; !exists {
						availModelNames[n] = v
					}
				}
			}
			for _, o := range opt.Options {
				recordModelOpt(o.Value, o.Name)
				for _, sub := range o.Options {
					recordModelOpt(sub.Value, sub.Name)
				}
			}
		}
		if id == "thought_level" || cat == "thought_level" {
			if val != "" {
				currentThoughtLevel = val
			}
			recordThoughtOpt := func(v string) {
				if v = strings.TrimSpace(v); v != "" {
					if cfgThoughtVals == nil {
						cfgThoughtVals = make(map[string]bool)
					}
					cfgThoughtVals[v] = true
				}
			}
			for _, o := range opt.Options {
				recordThoughtOpt(o.Value)
				for _, sub := range o.Options {
					recordThoughtOpt(sub.Value)
				}
			}
		}
		if (id == "mode" || cat == "mode") && currentMode == "" && val != "" {
			currentMode = val
		}
		if id == "agent" || cat == "agent" {
			if agentConfigID == "" && id != "" {
				agentConfigID = id
			}
			if currentAgent == "" && val != "" {
				currentAgent = val
			}
		}
	}
	if currentModel == "" && configModelVal != "" {
		currentModel = resolveACPConfigModel("", configModelVal, currentThoughtLevel, availModels)
	}
	c.sessionID, c.availableModes = sid, modes
	if currentMode != "" {
		if c.appliedMode = currentMode; isACPBypassMode(currentMode) {
			c.bypassSession = true
		}
	}
	if currentModel != "" {
		c.appliedModel = currentModel
	}
	if currentThoughtLevel != "" {
		c.appliedThoughtLevel = currentThoughtLevel
	}
	if c.advertisesModels = advertisesModels; len(availModels) > 0 {
		c.availableModels = availModels
	}
	if len(availModelNames) > 0 {
		c.availableModelNames = availModelNames
	}
	if len(availModelLabels) > 0 {
		c.availableModelLabels = availModelLabels
	}
	if c.onModelsUpdate != nil && len(c.availableModels) > 0 {
		c.onModelsUpdate(c.availableModels, c.availableModelLabels)
	}
	if len(cfgModelVals) > 0 {
		c.configModelValues = cfgModelVals
	}
	if len(cfgThoughtVals) > 0 {
		c.configThoughtValues = cfgThoughtVals
	}
	if modelConfigID != "" {
		c.modelConfigID = modelConfigID
	}
	if agentConfigID != "" {
		c.agentConfigID = agentConfigID
	}
	if currentAgent != "" {
		c.appliedAgent = currentAgent
	}
	for _, opt := range out.ConfigOptions {
		if id, val := strings.TrimSpace(opt.ID), opt.CurrentValueString(); id != "" && val != "" {
			if c.appliedOptions == nil {
				c.appliedOptions = make(map[string]string)
			}
			c.appliedOptions[id] = val
		}
	}
	if descs, tID := extractACPOptionDescriptors(out.ConfigOptions); len(descs) > 0 {
		c.optionDescriptors = descs
		if tID != "" {
			c.thoughtConfigID = tID
		}
		if c.onOptionDescriptors != nil {
			c.onOptionDescriptors(descs)
		}
	}
	c.lastSessionOpenMs = time.Since(openStart).Milliseconds()
	return acpSessionInfo{SessionID: sid, Resumed: resumed, AvailableModes: modes, CurrentMode: c.appliedMode, CurrentModel: c.appliedModel, AdvertisesModels: advertisesModels, AvailableModels: c.availableModels, ModelConfigID: c.modelConfigID, AgentConfigID: c.agentConfigID, CurrentAgent: c.appliedAgent}, nil
}
func (c *acpClient) closeSession(ctx context.Context) error {
	if c == nil || c.sessionID == "" || !c.alive() || (c.protocolVersion < 2 && !c.agentCaps.SessionClose) {
		return nil
	}
	if ctx == nil {
		ctx = context.Background()
	}
	closeCtx, cancel := context.WithTimeout(ctx, acpCloseRPCTimeout)
	defer cancel()
	_, err := c.call(closeCtx, "session/close", map[string]any{"sessionId": c.sessionID}, nil)
	return err
}
func (c *acpClient) setMode(ctx context.Context, modeID string) error {
	if modeID == "" || c.appliedMode == modeID {
		return nil
	}
	timeout := c.effectiveControlRPCTimeout()
	mCtx, mCancel := context.WithTimeout(ctx, timeout)
	defer mCancel()
	if _, err := c.call(mCtx, "session/set_mode", map[string]any{"sessionId": c.sessionID, "modeId": modeID}, nil); err != nil {
		if errors.Is(err, context.DeadlineExceeded) && ctx.Err() == nil {
			return formatACPTimeoutError(c.logPrefix, "session/set_mode", timeout, c.stderrDetail(), err)
		}
		return err
	}
	if c.appliedMode = modeID; isACPBypassMode(modeID) {
		c.bypassSession = true
	}
	return nil
}
func parseACPBoolConfigValue(val string) (bool, bool) {
	switch strings.ToLower(strings.TrimSpace(val)) {
	case "true", "1", "on", "yes":
		return true, true
	case "false", "0", "off", "no":
		return false, true
	default:
		return false, false
	}
}
func (c *acpClient) isBooleanConfigOption(configID string) bool {
	for _, d := range c.optionDescriptors {
		if d.ID == configID && d.Kind == ModelOptionKindBoolean {
			return true
		}
	}
	return false
}
func (c *acpClient) setConfigOption(ctx context.Context, configID, value string) error {
	configID, value = strings.TrimSpace(configID), strings.TrimSpace(value)
	if configID == "" || value == "" {
		return nil
	}
	params := map[string]any{"sessionId": c.sessionID, "configId": configID, "value": value}
	appliedVal := value
	if c.isBooleanConfigOption(configID) {
		if b, ok := parseACPBoolConfigValue(value); ok {
			params["type"] = "boolean"
			params["value"] = b
			if b {
				appliedVal = "true"
			} else {
				appliedVal = "false"
			}
		}
	}
	timeout := c.effectiveControlRPCTimeout()
	cCtx, cCancel := context.WithTimeout(ctx, timeout)
	defer cCancel()
	if _, err := c.call(cCtx, "session/set_config_option", params, nil); err != nil {
		if errors.Is(err, context.DeadlineExceeded) && ctx.Err() == nil {
			return formatACPTimeoutError(c.logPrefix, "session/set_config_option", timeout, c.stderrDetail(), err)
		}
		return err
	}
	if c.appliedOptions == nil {
		c.appliedOptions = make(map[string]string)
	}
	c.appliedOptions[configID] = appliedVal
	return nil
}
func extractACPOptionDescriptors(opts []acpConfigOptionEntry) ([]ModelOptionDescriptor, string) {
	if len(opts) == 0 {
		return nil, ""
	}
	var out []ModelOptionDescriptor
	thoughtID := ""
	for _, opt := range opts {
		id := strings.TrimSpace(opt.ID)
		cat := strings.ToLower(strings.TrimSpace(opt.Category))
		idLow := strings.ToLower(id)
		if id == "" || idLow == "model" || cat == "model" || idLow == "mode" || cat == "mode" || idLow == "agent" || cat == "agent" {
			continue
		}
		isThinking := IsThinkingOptionID(id) || IsThinkingOptionID(cat)
		if isThinking && thoughtID == "" {
			thoughtID = id
		}
		if strings.EqualFold(strings.TrimSpace(opt.Type), "boolean") {
			label := strings.TrimSpace(opt.Name)
			if label == "" && isThinking {
				label = "Thinking level"
			}
			out = append(out, ModelOptionDescriptor{
				ID:           id,
				Kind:         ModelOptionKindBoolean,
				Label:        label,
				DefaultValue: opt.CurrentValueString(),
			})
			continue
		}
		seen := make(map[string]bool)
		var choices []OptionChoice
		addChoice := func(val, label string) {
			val = strings.TrimSpace(val)
			if val == "" || seen[val] {
				return
			}
			seen[val] = true
			choices = append(choices, OptionChoice{Value: val, Label: strings.TrimSpace(label)})
		}
		for _, o := range opt.Options {
			addChoice(o.Value, o.Name)
			for _, sub := range o.Options {
				addChoice(sub.Value, sub.Name)
			}
		}
		if len(choices) == 0 {
			continue
		}
		if isThinking {
			choices = SortThinkingChoices(choices)
		}
		label := strings.TrimSpace(opt.Name)
		if label == "" && isThinking {
			label = "Thinking level"
		}
		out = append(out, ModelOptionDescriptor{
			ID:      id,
			Kind:    ModelOptionKindSelect,
			Label:   label,
			Options: choices,
		})
	}
	return out, thoughtID
}
func (c *acpClient) setModelOptionsBestEffort(ctx context.Context, opts map[string]string) error {
	if len(opts) == 0 {
		return nil
	}
	advertised := make(map[string]bool, len(c.optionDescriptors))
	for _, d := range c.optionDescriptors {
		advertised[d.ID] = true
	}
	keys := make([]string, 0, len(opts))
	for k := range opts {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		v := opts[k]
		key, val := strings.TrimSpace(k), strings.TrimSpace(v)
		if key == "" || val == "" {
			continue
		}
		targetID := ""
		if advertised[key] {
			targetID = key
		} else if IsThinkingOptionID(key) && c.thoughtConfigID != "" {
			targetID = c.thoughtConfigID
		}
		if targetID == "" {
			continue
		}
		compareVal := val
		if c.isBooleanConfigOption(targetID) {
			if b, ok := parseACPBoolConfigValue(val); ok {
				if b {
					compareVal = "true"
				} else {
					compareVal = "false"
				}
			} else if strings.EqualFold(val, "off") || strings.EqualFold(val, "none") {
				val = "false"
				compareVal = "false"
			} else {
				continue
			}
		}
		if strings.EqualFold(c.appliedOptions[targetID], compareVal) {
			continue
		}
		if err := c.setConfigOption(ctx, targetID, val); err != nil {
			if ctx.Err() != nil || !c.alive() {
				return err
			}
			if !isACPMethodUnsupported(err) {
				return fmt.Errorf("set option %s=%q: %w", targetID, val, err)
			}
			log.Printf("[%s] session/set_config_option(%s=%q) unsupported (%v); continuing", c.logPrefix, targetID, val, err)
		}
	}
	return nil
}

func (c *acpClient) runPrompt(ctx context.Context, promptBlocks []map[string]any, acc *acpTurnAccumulator) (acpPromptResult, error) {
	return c.runPromptWithSteer(ctx, promptBlocks, acc, nil, MediaCapabilities{})
}

func (c *acpClient) runPromptWithSteer(ctx context.Context, promptBlocks []map[string]any, acc *acpTurnAccumulator, steerCh <-chan SteerRequest, caps MediaCapabilities) (acpPromptResult, error) {
	q := newRPCMuxEventQueue()
	c.notifMu.Lock()
	c.activeQueue = q
	c.notifMu.Unlock()
	if acc != nil {
		c.mux.SetFastDelta(func(kind string, isThought bool, messageID, text string) bool {
			q.push(rpcMuxEvent{Fast: &rpcMuxFastDelta{
				Kind:      kind,
				IsThought: isThought,
				MessageID: messageID,
				Text:      text,
			}})
			return true
		})
	}
	defer func() {
		c.mux.SetFastDelta(nil)
		c.notifMu.Lock()
		if c.activeQueue == q {
			c.activeQueue = nil
		}
		c.notifMu.Unlock()
	}()
	return runACPPromptLoop(ctx, acpPromptLoopConfig{
		Mux:          c.mux,
		SessionID:    c.sessionID,
		LogPrefix:    c.logPrefix,
		IsV2:         c.protocolVersion >= 2,
		AgentCaps:    c.agentCaps,
		Caps:         caps,
		PromptBlocks: promptBlocks,
		Acc:          acc,
		TurnState:    &c.acpTurnState,
		ActiveReqs:   &c.activeReqs,
		SteerCh:      steerCh,
		Updates:      q,
		CancelWait:   acpCancelAckTimeout,
	})
}
