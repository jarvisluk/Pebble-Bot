package config

import (
	"bot-hub/internal/project"
	"bufio"
	"bytes"
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"strings"
	"sync"
)

var persistFileMu sync.Mutex

func ContainsEnvRef(s string) bool { return containsEnvRefFast(s) }
func ExpandEnv(s string) string    { return expandEnv(s) }
func isEnvRefKeyByte(c byte) bool {
	return (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9') || c == '_'
}

func expandEnv(s string) string {
	idx := strings.Index(s, "${")
	if idx < 0 {
		return s
	}
	var b strings.Builder
	written := 0
	for idx >= 0 {
		keyStart := idx + 2
		j := keyStart
		for j < len(s) && isEnvRefKeyByte(s[j]) {
			j++
		}
		if j > keyStart && j < len(s) && s[j] == '}' {
			if written == 0 {
				b.Grow(len(s))
			}
			b.WriteString(s[written:idx])
			b.WriteString(os.Getenv(s[keyStart:j]))
			written = j + 1
			next := strings.Index(s[written:], "${")
			if next < 0 {
				break
			}
			idx = written + next
		} else {
			next := strings.Index(s[keyStart:], "${")
			if next < 0 {
				break
			}
			idx = keyStart + next
		}
	}
	if written == 0 {
		return s
	}
	b.WriteString(s[written:])
	return b.String()
}

func allEnvRefsSet(s string) bool {
	idx := strings.Index(s, "${")
	for idx >= 0 {
		keyStart := idx + 2
		j := keyStart
		for j < len(s) && isEnvRefKeyByte(s[j]) {
			j++
		}
		if j > keyStart && j < len(s) && s[j] == '}' {
			if _, ok := os.LookupEnv(s[keyStart:j]); !ok {
				return false
			}
			next := strings.Index(s[j+1:], "${")
			if next < 0 {
				return true
			}
			idx = j + 1 + next
		} else {
			next := strings.Index(s[keyStart:], "${")
			if next < 0 {
				return true
			}
			idx = keyStart + next
		}
	}
	return true
}
func loadDotEnv(projectRoot string) {
	p := filepath.Join(projectRoot, ".env")
	f, err := os.Open(p)
	if err != nil {
		return
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		k, v, ok := strings.Cut(line, "=")
		if !ok {
			continue
		}
		k, v = strings.TrimSpace(k), strings.TrimSpace(v)
		v = strings.Trim(v, `"'`)
		if _, exists := os.LookupEnv(k); !exists {
			_ = os.Setenv(k, v)
		}
	}
}
func ResolvePath(projectRoot, explicit string) (string, error) {
	if explicit != "" {
		if filepath.IsAbs(explicit) {
			return explicit, nil
		}
		return filepath.Join(projectRoot, explicit), nil
	}
	local := filepath.Join(projectRoot, "config", "bots.json")
	if _, err := os.Stat(local); err == nil {
		return local, nil
	}
	example := filepath.Join(projectRoot, "config", "bots.example.json")
	if _, err := os.Stat(example); err == nil {
		return example, nil
	}
	return "", fmt.Errorf("no config file found; create %s from config/bots.example.json", local)
}
const (
	StarterBotID          = "assistant"
	StarterBotName        = "Pebble"
	StarterBotDescription = "General assistant for Q&A, organizing info, and everyday tasks"
	StarterBotColor       = "#7aaa98"
)

func IsUnmodifiedStarterBot(b BotConfig) bool {
	if strings.TrimSpace(b.ID) != StarterBotID {
		return false
	}
	if strings.TrimSpace(b.Name) != StarterBotName || strings.TrimSpace(b.Description) != StarterBotDescription {
		return false
	}
	if strings.TrimSpace(b.Tag) != "" {
		return false
	}
	if c := strings.TrimSpace(b.Color); c != "" && !strings.EqualFold(c, StarterBotColor) {
		return false
	}
	if a := strings.TrimSpace(b.Avatar); a != "" && a != "blob" {
		return false
	}
	if len(b.Schedules) > 0 || len(b.AllowedProjects) > 0 || len(b.EnvRefs) > 0 || len(b.RequiresBins) > 0 {
		return false
	}
	if strings.TrimSpace(b.SetupCommand) != "" || strings.TrimSpace(b.ProjectTarget) != "" || b.PrivateSessions || b.WorkspaceSandbox {
		return false
	}
	return true
}

func EnsureStarterConfig(projectRoot, preferredHarness string) (string, bool, error) {
	path := filepath.Join(projectRoot, "config", "bots.json")
	if _, err := os.Stat(path); err == nil {
		return path, false, nil
	} else if !os.IsNotExist(err) {
		return "", false, err
	}
	hKind := cmp.Or(strings.TrimSpace(preferredHarness), "opencode")
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return "", false, err
	}
	starter := HubConfig{PrimaryBotID: StarterBotID, HTTP: HTTPConfig{Host: "127.0.0.1", Port: 3789}, Bots: []BotConfig{{ID: StarterBotID, Name: StarterBotName, Description: StarterBotDescription, Color: StarterBotColor, Workspace: "./workspaces/" + StarterBotID, Harness: hKind}}}
	raw, err := json.MarshalIndent(starter, "", "  ")
	if err != nil {
		return "", false, err
	}
	raw = append(raw, '\n')
	if err := os.WriteFile(path, raw, 0o600); err != nil {
		return "", false, err
	}
	return path, true, nil
}
func Load(projectRoot, explicitPath string) (*HubConfig, string, error) {
	loadDotEnv(projectRoot)
	cfgPath, err := ResolvePath(projectRoot, explicitPath)
	if err != nil {
		return nil, "", err
	}
	rawBytes, err := os.ReadFile(cfgPath)
	if err != nil {
		return nil, cfgPath, fmt.Errorf("read config %s: %w", cfgPath, err)
	}
	var cfg HubConfig
	if err := json.Unmarshal(rawBytes, &cfg); err != nil {
		return nil, cfgPath, fmt.Errorf("parse config %s: %w", cfgPath, err)
	}
	if warnings, veto := ValidateConfigSchemaAndUnknownFields(rawBytes, &cfg); len(warnings) > 0 || veto != "" {
		for _, w := range warnings {
			log.Printf("[config] WARNING (%s): %s", cfgPath, w)
		}
		if veto != "" {
			cfg.ConfigVetoReason = veto
			log.Printf("[config] ALERT (%s): local node vetoed from leader election (%s)", cfgPath, veto)
		}
	}
	cfg.ProjectRoot, cfg.ConfigPath = projectRoot, cfgPath
	dpm, err := NormalizePermissionMode(cfg.DefaultPermissionMode)
	if err != nil {
		return nil, cfgPath, err
	}
	cfg.DefaultPermissionMode = dpm
	cfg.DefaultModel = expandEnv(cfg.DefaultModel)
	for k, v := range cfg.DefaultModels {
		cfg.DefaultModels[k] = strings.TrimSpace(expandEnv(v))
	}
	cfg.DesktopHarness = strings.TrimSpace(cfg.DesktopHarness)
	cfg.DesktopModel = strings.TrimSpace(expandEnv(cfg.DesktopModel))
	cfg.SubagentHarness = strings.TrimSpace(cfg.SubagentHarness)
	cfg.SubagentModel = strings.TrimSpace(expandEnv(cfg.SubagentModel))
	if cfg.BackgroundModel != nil {
		if err := ValidateBackgroundModelConfig(cfg.BackgroundModel); err != nil {
			return nil, cfgPath, err
		}
		cfg.BackgroundModel.Provider = cfg.BackgroundModel.EffectiveProvider()
		cfg.BackgroundModel.Harness = strings.TrimSpace(cfg.BackgroundModel.Harness)
		cfg.BackgroundModel.Model = strings.TrimSpace(expandEnv(cfg.BackgroundModel.Model))
		cfg.BackgroundModel.BaseURL = strings.TrimSpace(expandEnv(cfg.BackgroundModel.BaseURL))
		cfg.BackgroundModel.APIKey = strings.TrimSpace(expandEnv(cfg.BackgroundModel.APIKey))
	}
	if cfg.VoicePolishModel != nil {
		if err := ValidateVoicePolishModelConfig(cfg.VoicePolishModel); err != nil {
			return nil, cfgPath, err
		}
		cfg.VoicePolishModel.Provider = cfg.VoicePolishModel.EffectiveProvider()
		cfg.VoicePolishModel.Harness = strings.TrimSpace(cfg.VoicePolishModel.Harness)
		cfg.VoicePolishModel.Model = strings.TrimSpace(expandEnv(cfg.VoicePolishModel.Model))
		cfg.VoicePolishModel.BaseURL = strings.TrimSpace(expandEnv(cfg.VoicePolishModel.BaseURL))
		cfg.VoicePolishModel.APIKey = strings.TrimSpace(expandEnv(cfg.VoicePolishModel.APIKey))
	}
	if cfg.VoiceASR != nil {
		if err := ValidateVoiceASRConfig(cfg.VoiceASR); err != nil {
			return nil, cfgPath, err
		}
		cfg.VoiceASR.Provider = cfg.VoiceASR.EffectiveProvider()
		cfg.VoiceASR.LocalModel = strings.ToLower(strings.TrimSpace(cfg.VoiceASR.LocalModel))
		cfg.VoiceASR.PreferredHost = strings.TrimSpace(cfg.VoiceASR.PreferredHost)
		cfg.VoiceASR.OwnerHostID = strings.TrimSpace(cfg.VoiceASR.OwnerHostID)
		cfg.VoiceASR.MirrorURL = strings.TrimSpace(expandEnv(cfg.VoiceASR.MirrorURL))
		cfg.VoiceASR.BaseURL = strings.TrimSpace(expandEnv(cfg.VoiceASR.BaseURL))
		cfg.VoiceASR.Model = strings.TrimSpace(expandEnv(cfg.VoiceASR.Model))
		cfg.VoiceASR.APIKey = strings.TrimSpace(expandEnv(cfg.VoiceASR.APIKey))
	}
	if cfg.VoicePrefs != nil {
		if err := ValidateVoicePrefsConfig(cfg.VoicePrefs); err != nil {
			return nil, cfgPath, err
		}
		cfg.VoicePrefs.Language = cfg.VoicePrefs.EffectiveLanguage()
		cfg.VoicePrefs.CustomVocabulary = NormalizeVoiceVocabulary(cfg.VoicePrefs.CustomVocabulary)
	}
	cfg.OpenCodeServerURL = expandEnv(cfg.OpenCodeServerURL)
	cfg.HTTP.WebhookSecret = expandEnv(cfg.HTTP.WebhookSecret)
	cfg.HTTP.APIToken = expandEnv(cfg.HTTP.APIToken)
	for i := range cfg.HTTP.DeviceTokens {
		dt := &cfg.HTTP.DeviceTokens[i]
		dt.ID = strings.TrimSpace(dt.ID)
		dt.NodeID = strings.TrimSpace(dt.NodeID)
		dt.PeerID = strings.TrimSpace(dt.PeerID)
		dt.Name = strings.TrimSpace(dt.Name)
		dt.DeviceName = strings.TrimSpace(dt.DeviceName)
		dt.Platform = strings.TrimSpace(dt.Platform)
		dt.Token = strings.TrimSpace(expandEnv(dt.Token))
		dt.TokenHash = strings.TrimSpace(dt.TokenHash)
		dt.CreatedAt = strings.TrimSpace(dt.CreatedAt)
	}
	if cfg.Node != nil {
		cfg.Node.ID = strings.TrimSpace(cfg.Node.ID)
		cfg.Node.Name = strings.TrimSpace(cfg.Node.Name)
		pt, err := NormalizePriorityTier(cfg.Node.PriorityTier)
		if err != nil {
			return nil, cfgPath, fmt.Errorf("node priorityTier: %w", err)
		}
		cfg.Node.PriorityTier = pt
		if err := ValidatePriorityWeight(cfg.Node.PriorityWeight); err != nil {
			return nil, cfgPath, fmt.Errorf("node priorityWeight: %w", err)
		}
		if cfg.Node.LocalASR != nil {
			if err := ValidateHostLocalASRConfig(cfg.Node.LocalASR); err != nil {
				return nil, cfgPath, err
			}
			cfg.Node.LocalASR.BaseURL = strings.TrimSpace(expandEnv(cfg.Node.LocalASR.BaseURL))
			cfg.Node.LocalASR.Model = strings.TrimSpace(expandEnv(cfg.Node.LocalASR.Model))
			cfg.Node.LocalASR.APIKey = strings.TrimSpace(expandEnv(cfg.Node.LocalASR.APIKey))
			cfg.Node.LocalASR.APIKeyVaultRef = strings.TrimSpace(cfg.Node.LocalASR.APIKeyVaultRef)
			cfg.Node.LocalASR.MirrorURL = strings.TrimSpace(expandEnv(cfg.Node.LocalASR.MirrorURL))
		}
		if cfg.Node.LocalEmbed != nil {
			if err := ValidateHostLocalEmbedConfig(cfg.Node.LocalEmbed); err != nil {
				return nil, cfgPath, err
			}
			cfg.Node.LocalEmbed.BaseURL = strings.TrimSpace(expandEnv(cfg.Node.LocalEmbed.BaseURL))
			cfg.Node.LocalEmbed.Model = strings.TrimSpace(expandEnv(cfg.Node.LocalEmbed.Model))
			cfg.Node.LocalEmbed.APIKey = strings.TrimSpace(expandEnv(cfg.Node.LocalEmbed.APIKey))
			cfg.Node.LocalEmbed.APIKeyVaultRef = strings.TrimSpace(cfg.Node.LocalEmbed.APIKeyVaultRef)
			cfg.Node.LocalEmbed.MirrorURL = strings.TrimSpace(expandEnv(cfg.Node.LocalEmbed.MirrorURL))
		}
		mpm, err := NormalizePermissionMode(cfg.Node.MaxPermissionMode)
		if err != nil {
			return nil, cfgPath, fmt.Errorf("node maxPermissionMode: %w", err)
		}
		cfg.Node.MaxPermissionMode = mpm
		for i := range cfg.Node.Workspaces {
			ws := &cfg.Node.Workspaces[i]
			ws.ID = strings.TrimSpace(ws.ID)
			ws.Name = strings.TrimSpace(ws.Name)
			ws.Path = strings.TrimSpace(expandEnv(ws.Path))
			ws.DefaultBranch = strings.TrimSpace(ws.DefaultBranch)
			ws.ProjectID = strings.TrimSpace(ws.ProjectID)
			ws.AutoFastForward = strings.ToLower(strings.TrimSpace(ws.AutoFastForward))
			ws.RootCommit = strings.TrimSpace(ws.RootCommit)
			ws.CanonicalOrigin = strings.TrimSpace(ws.CanonicalOrigin)
			if ws.UpstreamURL = strings.TrimSpace(expandEnv(ws.UpstreamURL)); ws.Path != "" && !filepath.IsAbs(ws.Path) && !strings.HasPrefix(ws.Path, "~/") && ws.Path != "~" {
				ws.Path = absFrom(projectRoot, ws.Path)
			}
			if err := ValidateNodeWorkspaceConfig(*ws); err != nil {
				return nil, cfgPath, fmt.Errorf("node workspace %q: %w", ws.ID, err)
			}
		}
	}
	if cfg.HTTP.Tailscale != nil {
		cfg.HTTP.Tailscale.Hostname = strings.TrimSpace(cfg.HTTP.Tailscale.Hostname)
		cfg.HTTP.Tailscale.ControlURL = strings.TrimSpace(expandEnv(cfg.HTTP.Tailscale.ControlURL))
		cfg.HTTP.Tailscale.AuthKey = strings.TrimSpace(expandEnv(cfg.HTTP.Tailscale.AuthKey))
	}
	if cfg.Mesh != nil {
		cfg.Mesh.ListenAddr = strings.TrimSpace(expandEnv(cfg.Mesh.ListenAddr))
		cfg.Mesh.RelayAddr = strings.TrimSpace(expandEnv(cfg.Mesh.RelayAddr))
		cfg.Mesh.RelayToken = strings.TrimSpace(expandEnv(cfg.Mesh.RelayToken))
	}
	if cfg.Sync != nil {
		cfg.Sync.PeerURL = strings.TrimRight(strings.TrimSpace(expandEnv(cfg.Sync.PeerURL)), "/")
		cfg.Sync.PeerToken = strings.TrimSpace(expandEnv(cfg.Sync.PeerToken))
		for i := range cfg.Sync.Peers {
			cfg.Sync.Peers[i].URL = strings.TrimRight(strings.TrimSpace(expandEnv(cfg.Sync.Peers[i].URL)), "/")
			cfg.Sync.Peers[i].Token = strings.TrimSpace(expandEnv(cfg.Sync.Peers[i].Token))
		}
		if cfg.Sync.Git != nil {
			cfg.Sync.Git.RepoURL = strings.TrimSpace(expandEnv(cfg.Sync.Git.RepoURL))
			cfg.Sync.Git.Branch = strings.TrimSpace(cfg.Sync.Git.Branch)
		}
	}
	cfg.Push.RelayURL = strings.TrimSpace(expandEnv(cfg.Push.RelayURL))
	if cfg.Push.APNs.KeyPath = strings.TrimSpace(expandEnv(cfg.Push.APNs.KeyPath)); cfg.Push.APNs.KeyPath != "" && !filepath.IsAbs(cfg.Push.APNs.KeyPath) {
		cfg.Push.APNs.KeyPath = absFrom(projectRoot, cfg.Push.APNs.KeyPath)
	}
	cfg.Push.APNs.KeyPEM = strings.TrimSpace(expandEnv(cfg.Push.APNs.KeyPEM))
	cfg.Push.APNs.KeyID = strings.TrimSpace(expandEnv(cfg.Push.APNs.KeyID))
	cfg.Push.APNs.TeamID = strings.TrimSpace(expandEnv(cfg.Push.APNs.TeamID))
	cfg.Push.APNs.BundleID = strings.TrimSpace(expandEnv(cfg.Push.APNs.BundleID))
	if cfg.Push.APNs.DefaultEnv = strings.ToLower(strings.TrimSpace(expandEnv(cfg.Push.APNs.DefaultEnv))); cfg.Memory != nil {
		if err := ValidateMemoryConfig(cfg.Memory); err != nil {
			return nil, cfgPath, err
		}
		if c, err := NormalizeMemoryCoexistence(cfg.Memory.Coexistence); err == nil {
			cfg.Memory.Coexistence = c
		}
		if cfg.Memory.Dream != nil {
			cfg.Memory.Dream.DailyAt = strings.TrimSpace(cfg.Memory.Dream.DailyAt)
			cfg.Memory.Dream.Model = strings.TrimSpace(expandEnv(cfg.Memory.Dream.Model))
		}
		if cfg.Memory.Embedding != nil {
			cfg.Memory.Embedding.MirrorURL = strings.TrimSpace(expandEnv(cfg.Memory.Embedding.MirrorURL))
			cfg.Memory.Embedding.BaseURL = strings.TrimSpace(expandEnv(cfg.Memory.Embedding.BaseURL))
			cfg.Memory.Embedding.APIKey = strings.TrimSpace(expandEnv(cfg.Memory.Embedding.APIKey))
			cfg.Memory.Embedding.Model = strings.TrimSpace(expandEnv(cfg.Memory.Embedding.Model))
		}
	}
	if err := ValidateSessionContextConfig(cfg.SessionContext); err != nil {
		return nil, cfgPath, err
	}
	if err := ValidateProjects(cfg.Projects); err != nil {
		return nil, cfgPath, fmt.Errorf("projects: %w", err)
	}
	for i := range cfg.Projects {
		p := &cfg.Projects[i]
		p.ID = strings.TrimSpace(p.ID)
		p.Name = strings.TrimSpace(p.Name)
		p.Description = strings.TrimSpace(p.Description)
		p.DefaultBranch = strings.TrimSpace(p.DefaultBranch)
		p.RootCommit = strings.TrimSpace(p.RootCommit)
		p.CanonicalOrigin = strings.TrimSpace(p.CanonicalOrigin)
		p.Relay.Mode = p.Relay.EffectiveMode()
		if p.Relay.URL = strings.TrimSpace(expandEnv(p.Relay.URL)); p.Relay.URL != "" {
			if err := project.ValidateRemoteURL(p.Relay.URL); err != nil {
				return nil, cfgPath, fmt.Errorf("project %q relay.url: %w", p.ID, err)
			}
		}
		p.Relay.RefNamespace = p.Relay.EffectiveRefNamespace()
		if p.Relay.CredEnvVar = strings.TrimSpace(p.Relay.CredEnvVar); p.Upstream != nil {
			if p.Upstream.URL = strings.TrimSpace(expandEnv(p.Upstream.URL)); p.Upstream.URL != "" {
				if err := project.ValidateRemoteURL(p.Upstream.URL); err != nil {
					return nil, cfgPath, fmt.Errorf("project %q upstream.url: %w", p.ID, err)
				}
			}
			p.Upstream.CredEnvVar = strings.TrimSpace(p.Upstream.CredEnvVar)
		}
		p.Sync.AutoFastForward = p.Sync.EffectiveAutoFastForward()
	}
	cfg.SharedDir = cmp.Or(cfg.SharedDir, "./workspaces/_shared")
	cfg.SharedDir = absFrom(projectRoot, cfg.SharedDir)
	cfg.StateFile = cmp.Or(cfg.StateFile, "./state/sessions.json")
	cfg.StateFile = absFrom(projectRoot, cfg.StateFile)
	cfg.MessagesDir = cmp.Or(cfg.MessagesDir, "./state/messages")
	if cfg.MessagesDir = absFrom(projectRoot, cfg.MessagesDir); cfg.HTTP.Host == "" {
		cfg.HTTP.Host = "127.0.0.1"
	}
	if cfg.HTTP.Port == 0 {
		cfg.HTTP.Port = 3789
	}
	seen := make(map[string]struct{}, len(cfg.Bots))
	for i := range cfg.Bots {
		b := &cfg.Bots[i]
		if err := ValidateBotID(b.ID); err != nil {
			return nil, cfgPath, err
		}
		if _, dup := seen[b.ID]; dup {
			return nil, cfgPath, fmt.Errorf("duplicate bot id %q", b.ID)
		}
		seen[b.ID] = struct{}{}
		tag, err := NormalizeBotTag(b.Tag)
		if err != nil {
			return nil, cfgPath, fmt.Errorf("bot %q: %w", b.ID, err)
		}
		b.Tag = tag
		avatar, err := NormalizeBotAvatar(b.Avatar)
		if err != nil {
			return nil, cfgPath, fmt.Errorf("bot %q: %w", b.ID, err)
		}
		b.Avatar = avatar
		color, err := NormalizeBotColor(b.Color)
		if err != nil {
			return nil, cfgPath, fmt.Errorf("bot %q: %w", b.ID, err)
		}
		b.Color = color
		dt, err := NormalizeDesktopTarget(b.DesktopTarget)
		if err != nil {
			return nil, cfgPath, fmt.Errorf("bot %q: %w", b.ID, err)
		}
		b.DesktopTarget = dt
		pt, err := NormalizeProjectTarget(b.ProjectTarget)
		if err != nil {
			return nil, cfgPath, fmt.Errorf("bot %q: %w", b.ID, err)
		}
		b.ProjectTarget = pt
		bm, err := NormalizeBrowserMode(b.BrowserMode)
		if err != nil {
			return nil, cfgPath, fmt.Errorf("bot %q: %w", b.ID, err)
		}
		b.BrowserMode = bm
		pm, err := NormalizePermissionMode(b.PermissionMode)
		if err != nil {
			return nil, cfgPath, fmt.Errorf("bot %q: %w", b.ID, err)
		}
		b.PermissionMode = pm
		if err := ValidateSessionContextConfig(b.SessionContext); err != nil {
			return nil, cfgPath, fmt.Errorf("bot %q: %w", b.ID, err)
		}
		for j := range b.Schedules {
			rpm, err := NormalizeRoutinePermissionMode(b.Schedules[j].PermissionMode)
			if err != nil {
				return nil, cfgPath, fmt.Errorf("bot %q schedule %q: %w", b.ID, b.Schedules[j].Name, err)
			}
			b.Schedules[j].PermissionMode = rpm
		}
	}
	if len(cfg.Bots) == 0 {
		return nil, cfgPath, errors.New("config has no bots")
	}
	if _, merr := MigrateGlobalPermissionMode(&cfg); merr != nil {
		log.Printf("[config] WARN: failed to persist global permission mode migration (%s): %v", cfgPath, merr)
	}
	for i := range cfg.Bots {
		b := &cfg.Bots[i]
		normalizeBot(b, &cfg, true)
		if err := EnsureWorkspace(b, &cfg, ""); err != nil {
			return nil, cfgPath, fmt.Errorf("init workspace for bot %q: %w", b.ID, err)
		}
	}
	cfg.PinnedBots = FilterPinnedBots(cfg.PinnedBots, cfg.Bots)
	cfg.PinnedBotsUpdatedAt = strings.TrimSpace(cfg.PinnedBotsUpdatedAt)
	cfg.DefaultPermissionModeUpdatedAt = strings.TrimSpace(cfg.DefaultPermissionModeUpdatedAt)
	cfg.DefaultRunningSendModeUpdatedAt = strings.TrimSpace(cfg.DefaultRunningSendModeUpdatedAt)
	cfg.DefaultTimezoneUpdatedAt = strings.TrimSpace(cfg.DefaultTimezoneUpdatedAt)
	cfg.CoordinatorCanApproveUpdatedAt = strings.TrimSpace(cfg.CoordinatorCanApproveUpdatedAt)
	return &cfg, cfgPath, nil
}
func absFrom(root, p string) string {
	if filepath.IsAbs(p) {
		return p
	}
	return filepath.Join(root, p)
}

type rawTokenDoc struct {
	DesktopModel  string `json:"desktopModel"`
	SubagentModel string `json:"subagentModel"`
	HTTP         struct {
		APIToken  string `json:"apiToken"`
		Tailscale *struct {
			AuthKey string `json:"authKey"`
		} `json:"tailscale"`
	} `json:"http"`
	Memory *struct {
		Embedding *struct {
			APIKey string `json:"apiKey"`
		} `json:"embedding"`
	} `json:"memory"`
	BackgroundModel *struct {
		APIKey string `json:"apiKey"`
	} `json:"backgroundModel"`
	VoicePolishModel *struct {
		APIKey string `json:"apiKey"`
	} `json:"voicePolishModel"`
	VoiceASR *struct {
		APIKey string `json:"apiKey"`
	} `json:"voiceAsr"`
	Node *struct {
		LocalASR *struct {
			APIKey string `json:"apiKey"`
		} `json:"localAsr"`
		LocalEmbed *struct {
			APIKey string `json:"apiKey"`
		} `json:"localEmbed"`
	} `json:"node"`
}

type cachedRawTokenDoc struct {
	mtimeNano int64
	size      int64
	doc       rawTokenDoc
	valid     bool
}

var (
	rawTokenDocCacheMu sync.RWMutex
	rawTokenDocCache   = make(map[string]cachedRawTokenDoc, 8)
)

func readCachedRawTokenDocWithForce(configPath string, force bool) (rawTokenDoc, bool) {
	if configPath == "" {
		return rawTokenDoc{}, false
	}
	info, err := os.Stat(configPath)
	if err != nil {
		return rawTokenDoc{}, false
	}
	mtimeNano, size := info.ModTime().UnixNano(), info.Size()
	if !force {
		rawTokenDocCacheMu.RLock()
		ent, ok := rawTokenDocCache[configPath]
		rawTokenDocCacheMu.RUnlock()
		if ok && ent.mtimeNano == mtimeNano && ent.size == size {
			return ent.doc, ent.valid
		}
	}
	raw, err := os.ReadFile(configPath)
	if err != nil {
		return rawTokenDoc{}, false
	}
	var doc rawTokenDoc
	valid := json.Unmarshal(raw, &doc) == nil
	rawTokenDocCacheMu.Lock()
	if len(rawTokenDocCache) >= 32 {
		rawTokenDocCache = make(map[string]cachedRawTokenDoc, 8)
	}
	rawTokenDocCache[configPath] = cachedRawTokenDoc{mtimeNano: mtimeNano, size: size, doc: doc, valid: valid}
	rawTokenDocCacheMu.Unlock()
	return doc, valid
}

func readCachedRawTokenDoc(configPath string) (rawTokenDoc, bool) {
	return readCachedRawTokenDocWithForce(configPath, false)
}

func readRawAPIToken(configPath string) string {
	doc, ok := readCachedRawTokenDoc(configPath)
	if !ok {
		return ""
	}
	return strings.TrimSpace(doc.HTTP.APIToken)
}
func RawAPITokenEnvRef(configPath string) string {
	if tok := readRawAPIToken(configPath); ContainsEnvRef(tok) {
		return tok
	}
	return ""
}
func RawTailscaleAuthKeyEnvRef(configPath string) string {
	doc, ok := readCachedRawTokenDoc(configPath)
	if !ok || doc.HTTP.Tailscale == nil {
		return ""
	}
	if ak := strings.TrimSpace(doc.HTTP.Tailscale.AuthKey); ContainsEnvRef(ak) {
		return ak
	}
	return ""
}
func RawMemoryEmbedAPIKeyEnvRef(configPath string) string {
	doc, ok := readCachedRawTokenDoc(configPath)
	if !ok || doc.Memory == nil || doc.Memory.Embedding == nil {
		return ""
	}
	if key := strings.TrimSpace(doc.Memory.Embedding.APIKey); ContainsEnvRef(key) {
		return key
	}
	return ""
}
func RawBackgroundModelAPIKeyEnvRef(configPath string) string {
	doc, ok := readCachedRawTokenDoc(configPath)
	if !ok || doc.BackgroundModel == nil {
		return ""
	}
	if key := strings.TrimSpace(doc.BackgroundModel.APIKey); ContainsEnvRef(key) {
		return key
	}
	return ""
}
func RawVoicePolishModelAPIKeyEnvRef(configPath string) string {
	doc, ok := readCachedRawTokenDoc(configPath)
	if !ok || doc.VoicePolishModel == nil {
		return ""
	}
	if key := strings.TrimSpace(doc.VoicePolishModel.APIKey); ContainsEnvRef(key) {
		return key
	}
	return ""
}
func RawVoiceASRAPIKeyEnvRef(configPath string) string {
	doc, ok := readCachedRawTokenDoc(configPath)
	if !ok || doc.VoiceASR == nil {
		return ""
	}
	if key := strings.TrimSpace(doc.VoiceASR.APIKey); ContainsEnvRef(key) {
		return key
	}
	return ""
}
func RawHostLocalASRAPIKeyEnvRef(configPath string) string {
	doc, ok := readCachedRawTokenDoc(configPath)
	if !ok || doc.Node == nil || doc.Node.LocalASR == nil {
		return ""
	}
	if key := strings.TrimSpace(doc.Node.LocalASR.APIKey); ContainsEnvRef(key) {
		return key
	}
	return ""
}
func RawHostLocalEmbedAPIKeyEnvRef(configPath string) string {
	doc, ok := readCachedRawTokenDoc(configPath)
	if !ok || doc.Node == nil || doc.Node.LocalEmbed == nil {
		return ""
	}
	if key := strings.TrimSpace(doc.Node.LocalEmbed.APIKey); ContainsEnvRef(key) {
		return key
	}
	return ""
}
func ReadAPITokenChecked(configPath string, force bool) (string, bool) {
	doc, ok := readCachedRawTokenDocWithForce(configPath, force)
	if !ok {
		return "", false
	}
	tok := strings.TrimSpace(doc.HTTP.APIToken)
	if tok == "" {
		return "", true
	}
	if ContainsEnvRef(tok) {
		if !allEnvRefsSet(tok) {
			loadDotEnv(filepath.Dir(filepath.Dir(configPath)))
		}
		return strings.TrimSpace(expandEnv(tok)), true
	}
	return tok, true
}
func ReadAPIToken(configPath string) string {
	tok, _ := ReadAPITokenChecked(configPath, false)
	return tok
}
func ReadAPITokenForce(configPath string) string {
	tok, _ := ReadAPITokenChecked(configPath, true)
	return tok
}
func SaveLocal(cfg *HubConfig) (string, error) {
	persistFileMu.Lock()
	defer persistFileMu.Unlock()
	target := cfg.ConfigPath
	zzSet(target == "" || strings.HasSuffix(target, "bots.example.json"), &target, filepath.Join(cfg.ProjectRoot, "config", "bots.json"))
	if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
		return "", err
	}
	if raw, err := os.ReadFile(cfg.ConfigPath); err == nil {
		var onDisk HubConfig
		if err := json.Unmarshal(raw, &onDisk); err == nil {
			rawByID := make(map[string]BotConfig, len(onDisk.Bots))
			for _, b := range onDisk.Bots {
				rawByID[b.ID] = b
			}
			onDisk.Bots = onDisk.Bots[:0]
			for _, b := range cfg.Bots {
				if rb, ok := rawByID[b.ID]; ok {
					onDisk.Bots = append(onDisk.Bots, rb)
					continue
				}
				if rel, err := filepath.Rel(cfg.ProjectRoot, b.Workspace); err == nil && !strings.HasPrefix(rel, "..") {
					b.Workspace = "./" + filepath.ToSlash(rel)
				}
				zzSet(b.HarnessInherited, &b.Harness, "")
				zzSet(b.ModelInherited, &b.Model, "")
				zzSet(b.PermissionModeInherited, &b.PermissionMode, "")
				zzSet(b.TimeoutInherited, &b.TimeoutSec, 0)
				onDisk.Bots = append(onDisk.Bots, b)
			}
			return writeConfigLockedWithPrev(cfg, target, onDisk, true, raw)
		}
	}
	toSave := *cfg
	toSave.Bots = make([]BotConfig, len(cfg.Bots))
	for i, b := range cfg.Bots {
		bc := b
		if rel, err := filepath.Rel(cfg.ProjectRoot, b.Workspace); err == nil && !strings.HasPrefix(rel, "..") {
			bc.Workspace = "./" + filepath.ToSlash(rel)
		}
		zzSet(bc.HarnessInherited, &bc.Harness, "")
		zzSet(bc.ModelInherited, &bc.Model, "")
		zzSet(bc.PermissionModeInherited, &bc.PermissionMode, "")
		zzSet(bc.TimeoutInherited, &bc.TimeoutSec, 0)
		toSave.Bots[i] = bc
	}
	if rel, err := filepath.Rel(cfg.ProjectRoot, cfg.SharedDir); err == nil && !strings.HasPrefix(rel, "..") {
		toSave.SharedDir = "./" + filepath.ToSlash(rel)
	}
	if rel, err := filepath.Rel(cfg.ProjectRoot, cfg.StateFile); err == nil && !strings.HasPrefix(rel, "..") {
		toSave.StateFile = "./" + filepath.ToSlash(rel)
	}
	if rel, err := filepath.Rel(cfg.ProjectRoot, cfg.MessagesDir); err == nil && !strings.HasPrefix(rel, "..") {
		toSave.MessagesDir = "./" + filepath.ToSlash(rel)
	}
	return writeConfigLocked(cfg, target, toSave)
}
func UpdateRaw(cfg *HubConfig, fn func(raw *HubConfig) error) error {
	return updateRawWithSync(cfg, fn, true)
}

// UpdateRawNoSync performs an atomic tmpfile + rename config update without
// calling fsync on the hot path (~30-50us on APFS). Callers must pair it with
// an asynchronous or shutdown SyncFile call for crash durability.
func UpdateRawNoSync(cfg *HubConfig, fn func(raw *HubConfig) error) error {
	return updateRawWithSync(cfg, fn, false)
}

// SyncFile fsyncs an existing config file to durable storage without holding
// persistFileMu during the blocking kernel fsync, so concurrent atomic
// tmpfile+rename writers are never stalled by disk flushes.
func SyncFile(path string) error {
	if strings.TrimSpace(path) == "" {
		return nil
	}
	f, err := os.OpenFile(path, os.O_RDONLY, 0)
	if err != nil {
		return err
	}
	syncErr := f.Sync()
	closeErr := f.Close()
	if syncErr != nil {
		return syncErr
	}
	return closeErr
}

func updateRawWithSync(cfg *HubConfig, fn func(raw *HubConfig) error, doSync bool) error {
	persistFileMu.Lock()
	defer persistFileMu.Unlock()
	raw, err := os.ReadFile(cfg.ConfigPath)
	if err != nil {
		return err
	}
	var onDisk HubConfig
	if err := json.Unmarshal(raw, &onDisk); err != nil {
		return err
	}
	if err := fn(&onDisk); err != nil {
		return err
	}
	target := cfg.ConfigPath
	if strings.HasSuffix(target, "bots.example.json") {
		target = filepath.Join(cfg.ProjectRoot, "config", "bots.json")
	}
	_, err = writeConfigLockedWithPrev(cfg, target, onDisk, doSync, raw)
	return err
}

func writeConfigLocked(cfg *HubConfig, target string, toSave HubConfig) (string, error) {
	return writeConfigLockedWithPrev(cfg, target, toSave, true, nil)
}

func writeConfigLockedWithSync(cfg *HubConfig, target string, toSave HubConfig, doSync bool) (string, error) {
	return writeConfigLockedWithPrev(cfg, target, toSave, doSync, nil)
}

func writeConfigLockedWithPrev(cfg *HubConfig, target string, toSave HubConfig, doSync bool, prevRaw []byte) (string, error) {
	raw, err := json.MarshalIndent(toSave, "", "  ")
	if err != nil {
		return "", err
	}
	raw = append(raw, '\n')
	// Skip temp file creation, write, fsync, and rename when on-disk bytes are identical.
	if len(prevRaw) > 0 && target == cfg.ConfigPath && bytes.Equal(prevRaw, raw) {
		return target, nil
	}
	dir := filepath.Dir(target)
	if target != cfg.ConfigPath {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return "", err
		}
	}
	tmpFile, err := os.CreateTemp(dir, ".bots-*.tmp")
	if err != nil {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return "", err
		}
		tmpFile, err = os.CreateTemp(dir, ".bots-*.tmp")
		if err != nil {
			return "", err
		}
	}
	tmp := tmpFile.Name()
	cleanup := func() {
		_ = tmpFile.Close()
		_ = os.Remove(tmp)
	}
	if _, err := tmpFile.Write(raw); err != nil {
		cleanup()
		return "", err
	}
	if doSync {
		if err := tmpFile.Sync(); err != nil {
			cleanup()
			return "", err
		}
	}
	if err := tmpFile.Close(); err != nil {
		_ = os.Remove(tmp)
		return "", err
	}
	if err := os.Rename(tmp, target); err != nil {
		_ = os.Remove(tmp)
		return "", err
	}
	if cfg.ConfigPath != target {
		cfg.ConfigPath = target
	}
	return target, nil
}

// MigrateGlobalPermissionMode performs the idempotent one-time migration that
// converts existing bots whose raw permissionMode is empty or matches the
// current global defaultPermissionMode (and have no legacy autoApprove) into
// inherited bots (permissionMode: "", PermissionModeInherited: true).
func MigrateGlobalPermissionMode(cfg *HubConfig) (bool, error) {
	if cfg == nil || cfg.GlobalPermissionModeMigrated {
		return false, nil
	}
	defPM := cfg.EffectiveDefaultPermissionMode()
	for i := range cfg.Bots {
		b := &cfg.Bots[i]
		if b.AutoApprove != nil {
			continue
		}
		normPM, err := NormalizePermissionMode(b.PermissionMode)
		if err != nil {
			continue
		}
		if normPM == "" || normPM == defPM {
			b.PermissionMode = ""
			b.PermissionModeInherited = true
		}
	}
	cfg.GlobalPermissionModeMigrated = true
	if cfgPath := strings.TrimSpace(cfg.ConfigPath); cfgPath != "" && !strings.HasSuffix(cfgPath, "bots.example.json") {
		if err := UpdateRaw(cfg, func(raw *HubConfig) error {
			if raw.GlobalPermissionModeMigrated {
				return nil
			}
			rawDefPM := raw.EffectiveDefaultPermissionMode()
			for i := range raw.Bots {
				rb := &raw.Bots[i]
				if rb.AutoApprove != nil {
					continue
				}
				normPM, err := NormalizePermissionMode(rb.PermissionMode)
				if err != nil {
					continue
				}
				if normPM == "" || normPM == rawDefPM {
					rb.PermissionMode = ""
				}
			}
			raw.GlobalPermissionModeMigrated = true
			return nil
		}); err != nil {
			return true, err
		}
	}
	return true, nil
}

// MigrateGlobalModelHarness performs the idempotent one-time migration that
// converts legacy bots whose raw harness matches the current global default
// harness (and whose model is empty or matches that harness's global default
// model) into inherited bots (harness: "", HarnessInherited: true), and
// converts bots whose raw model matches their effective harness's global
// default model into model-inherited bots (model: "", ModelInherited: true).
// Bots with an explicit custom model differing from defM keep their explicit
// harness so future global harness switches cannot break them.
func MigrateGlobalModelHarness(cfg *HubConfig, effDefaultHarness string) (bool, error) {
	if cfg == nil || cfg.GlobalModelHarnessMigrated {
		return false, nil
	}
	defH := strings.TrimSpace(effDefaultHarness)
	if defH == "" {
		defH = cfg.EffectiveDefaultHarness()
	}
	tmpCfg := *cfg
	tmpCfg.DefaultHarness = defH
	defM := strings.TrimSpace(tmpCfg.DefaultModelFor(defH))
	for i := range cfg.Bots {
		b := &cfg.Bots[i]
		rawH := strings.TrimSpace(b.Harness)
		rawM := strings.TrimSpace(b.Model)
		if b.HarnessInherited || rawH == "" {
			b.Harness = ""
			b.HarnessInherited = true
		} else if strings.EqualFold(rawH, defH) && (b.ModelInherited || rawM == "" || strings.EqualFold(rawM, defM)) {
			b.Harness = ""
			b.HarnessInherited = true
		}
		effBotH := rawH
		if b.HarnessInherited || effBotH == "" {
			effBotH = defH
		}
		defBotM := strings.TrimSpace(tmpCfg.DefaultModelFor(effBotH))
		if b.ModelInherited || rawM == "" {
			b.Model = ""
			b.ModelInherited = true
		} else if defBotM != "" && strings.EqualFold(rawM, defBotM) {
			b.Model = ""
			b.ModelInherited = true
		}
	}
	cfg.GlobalModelHarnessMigrated = true
	if cfgPath := strings.TrimSpace(cfg.ConfigPath); cfgPath != "" && !strings.HasSuffix(cfgPath, "bots.example.json") {
		if err := UpdateRaw(cfg, func(raw *HubConfig) error {
			if raw.GlobalModelHarnessMigrated {
				return nil
			}
			rawDefH := strings.TrimSpace(effDefaultHarness)
			if rawDefH == "" {
				rawDefH = raw.EffectiveDefaultHarness()
			}
			rawTmp := *raw
			rawTmp.DefaultHarness = rawDefH
			rawDefM := strings.TrimSpace(rawTmp.DefaultModelFor(rawDefH))
			for i := range raw.Bots {
				rb := &raw.Bots[i]
				rawH := strings.TrimSpace(rb.Harness)
				rawM := strings.TrimSpace(rb.Model)
				inheritedH := rawH == ""
				if !inheritedH && strings.EqualFold(rawH, rawDefH) && (rawM == "" || strings.EqualFold(rawM, rawDefM)) {
					rb.Harness = ""
					inheritedH = true
				}
				effBotH := rawH
				if inheritedH || effBotH == "" {
					effBotH = rawDefH
				}
				rawDefBotM := strings.TrimSpace(rawTmp.DefaultModelFor(effBotH))
				if rawM != "" && rawDefBotM != "" && strings.EqualFold(rawM, rawDefBotM) {
					rb.Model = ""
				}
			}
			raw.GlobalModelHarnessMigrated = true
			return nil
		}); err != nil {
			return true, err
		}
	}
	return true, nil
}
