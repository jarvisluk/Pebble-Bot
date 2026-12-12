package pebbleapi

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"bot-hub/internal/config"
)

type Options struct {
	HubURL                string
	BotID                 string
	ConfigPath            string
	Token                 string
	Role                  string
	CoordinatorCanApprove *bool
	Hop                   *int
	TaskID                string
	TaskKind              string
	ProjectID             string
	DeviceID              string
	RippleID              string
	RippleAlias           string
}

func ResolveOptions(explicit Options, cwd string) Options {
	out := Options{
		HubURL:                strings.TrimRight(strings.TrimSpace(explicit.HubURL), "/"),
		BotID:                 strings.TrimSpace(explicit.BotID),
		ConfigPath:            strings.TrimSpace(explicit.ConfigPath),
		Token:                 strings.TrimSpace(explicit.Token),
		Role:                  strings.TrimSpace(explicit.Role),
		CoordinatorCanApprove: explicit.CoordinatorCanApprove,
		Hop:                   explicit.Hop,
		TaskID:                strings.TrimSpace(explicit.TaskID),
		TaskKind:              strings.TrimSpace(explicit.TaskKind),
		ProjectID:             strings.TrimSpace(explicit.ProjectID),
		DeviceID:              strings.TrimSpace(explicit.DeviceID),
		RippleID:              strings.TrimSpace(explicit.RippleID),
		RippleAlias:           strings.TrimSpace(explicit.RippleAlias),
	}

	if out.HubURL == "" {
		out.HubURL = strings.TrimRight(config.LookupEnv("PEBBLE_URL", "BOT_HUB_URL"), "/")
	}
	if out.BotID == "" {
		out.BotID = config.LookupEnv("PEBBLE_BOT_ID", "BOT_HUB_BOT_ID")
	}
	if out.ConfigPath == "" {
		out.ConfigPath = config.LookupEnv("PEBBLE_CONFIG", "BOT_HUB_CONFIG")
	}
	if out.Token == "" {
		out.Token = config.LookupEnv("PEBBLE_API_TOKEN", "BOT_HUB_API_TOKEN")
	}
	if out.Role == "" {
		out.Role = config.LookupEnv("PEBBLE_MCP_ROLE", "BOT_HUB_MCP_ROLE")
	}
	if out.CoordinatorCanApprove == nil {
		v := config.LookupEnv("PEBBLE_COORDINATOR_CAN_APPROVE", "") == "1"
		out.CoordinatorCanApprove = &v
	}
	if out.Hop == nil {
		h, _ := strconv.Atoi(config.LookupEnv("PEBBLE_HOP", "BOT_HUB_HOP"))
		out.Hop = &h
	}
	if out.TaskID == "" {
		out.TaskID = config.LookupEnv("PEBBLE_TASK_ID", "")
	}
	if out.TaskKind == "" {
		out.TaskKind = config.LookupEnv("PEBBLE_TASK_KIND", "")
	}
	if out.ProjectID == "" {
		out.ProjectID = config.LookupEnv("PEBBLE_PROJECT_ID", "")
	}
	if out.DeviceID == "" {
		out.DeviceID = config.LookupEnv("PEBBLE_DEVICE_ID", "")
	}
	if out.RippleID == "" {
		out.RippleID = config.LookupEnv("PEBBLE_RIPPLE_ID", "")
	}
	if out.RippleAlias == "" {
		out.RippleAlias = config.LookupEnv("PEBBLE_RIPPLE_ALIAS", "")
	}

	if (out.HubURL == "" || out.BotID == "" || out.ConfigPath == "" || out.Token == "") && strings.TrimSpace(cwd) != "" {
		ws := DiscoverWorkspaceContext(cwd)
		if strings.EqualFold(out.Role, RoleComputerUse) {
			ws.Token = ""
			ws.ConfigPath = ""
		} else if out.TaskID != "" {
			ws.Token = ""
		}
		mergeMissingConn(&out, ws)
	}

	if out.HubURL == "" {
		out.HubURL = "http://127.0.0.1:3789"
	}
	return out
}

func DiscoverWorkspaceContext(cwd string) Options {
	var out Options
	cleanCWD := strings.TrimSpace(cwd)
	if cleanCWD == "" {
		return out
	}

	foundDirect := false
	if wc, ok := config.ReadWorkspaceContext(cleanCWD); ok {
		mergeMissingConn(&out, workspaceCtxToOptions(wc))
		foundDirect = true
	}

	if out.HubURL == "" || out.BotID == "" || out.ConfigPath == "" || out.Token == "" {
		if legacy, ok := readLegacyMCPConfigs(cleanCWD); ok {
			mergeMissingConn(&out, legacy)
			foundDirect = true
		}
	}

	if !foundDirect {
		homeDir, _ := os.UserHomeDir()
		if homeDir != "" {
			homeDir = filepath.Clean(homeDir)
		}
		dir := filepath.Clean(cleanCWD)
		for {
			parent := filepath.Dir(dir)
			if parent == dir {
				break
			}
			dir = parent
			if homeDir != "" && dir == homeDir {
				break
			}
			if wc, ok := config.ReadWorkspaceContext(dir); ok {
				mergeMissingConn(&out, workspaceCtxToOptions(wc))
				break
			}
		}
	}
	return out
}

func workspaceCtxToOptions(wc config.WorkspaceContext) Options {
	return Options{
		HubURL:     wc.HubURL,
		BotID:      wc.BotID,
		ConfigPath: wc.ConfigPath,
		Token:      wc.APIToken,
	}
}

func mergeMissingConn(dst *Options, src Options) {
	if dst.HubURL == "" && src.HubURL != "" {
		dst.HubURL = strings.TrimRight(strings.TrimSpace(src.HubURL), "/")
	}
	if dst.BotID == "" && src.BotID != "" {
		dst.BotID = strings.TrimSpace(src.BotID)
	}
	if dst.ConfigPath == "" && src.ConfigPath != "" {
		dst.ConfigPath = strings.TrimSpace(src.ConfigPath)
	}
	if dst.Token == "" && src.Token != "" {
		dst.Token = strings.TrimSpace(src.Token)
	}
}

func lookupTokenEnvMap(m map[string]string) string {
	if tok := strings.TrimSpace(m["PEBBLE_API_TOKEN"]); tok != "" {
		return tok
	}
	return strings.TrimSpace(m["BOT_HUB_API_TOKEN"])
}

func readLegacyMCPConfigs(cwd string) (Options, bool) {
	var out Options

	if raw, err := os.ReadFile(filepath.Join(cwd, "opencode.json")); err == nil {
		var doc struct {
			MCP struct {
				Servers map[string]struct {
					Command     []string          `json:"command"`
					Environment map[string]string `json:"environment"`
				} `json:"servers"`
			} `json:"mcp"`
		}
		if json.Unmarshal(raw, &doc) == nil {
			for _, key := range []string{config.MCPServerName, config.LegacyMCPServerName} {
				if srv, ok := doc.MCP.Servers[key]; ok {
					parseMCPArgs(srv.Command, &out)
					if out.Token == "" {
						out.Token = lookupTokenEnvMap(srv.Environment)
					}
					return out, true
				}
			}
		}
	}

	for _, rel := range []string{filepath.Join(".agents", "mcp_config.json"), filepath.Join(".pi", "mcp.json")} {
		raw, err := os.ReadFile(filepath.Join(cwd, rel))
		if err != nil {
			continue
		}
		var doc struct {
			MCPServers map[string]struct {
				Command string            `json:"command"`
				Args    []string          `json:"args"`
				Env     map[string]string `json:"env"`
			} `json:"mcpServers"`
		}
		if json.Unmarshal(raw, &doc) == nil {
			for _, key := range []string{config.MCPServerName, config.LegacyMCPServerName} {
				if srv, ok := doc.MCPServers[key]; ok {
					parseMCPArgs(append([]string{srv.Command}, srv.Args...), &out)
					if out.Token == "" {
						out.Token = lookupTokenEnvMap(srv.Env)
					}
					return out, true
				}
			}
		}
	}
	return out, false
}

func parseMCPArgs(argv []string, out *Options) {
	for i := 0; i < len(argv); i++ {
		arg := argv[i]
		take := func(flagName string) (string, bool) {
			if arg == flagName && i+1 < len(argv) {
				i++
				return argv[i], true
			}
			if strings.HasPrefix(arg, flagName+"=") {
				return strings.TrimPrefix(arg, flagName+"="), true
			}
			return "", false
		}
		if v, ok := take("--hub-url"); ok && out.HubURL == "" {
			out.HubURL = strings.TrimRight(strings.TrimSpace(v), "/")
		} else if v, ok := take("--bot-id"); ok && out.BotID == "" {
			out.BotID = strings.TrimSpace(v)
		} else if v, ok := take("--config"); ok && out.ConfigPath == "" {
			out.ConfigPath = strings.TrimSpace(v)
		}
	}
}
