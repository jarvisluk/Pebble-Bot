package protocol

import (
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"slices"
	"strconv"
	"strings"
)

const (
	CurrentProtocol   = 2
	MinClientProtocol = 2
	MinNodeProtocol   = 2
)

var AppVersion = "0.3.277"
var (
	MinPeerVersion   = "0.2.0"
	MinNodeVersion   = "0.2.0"
	MinClientVersion = "0.2.0"
)
var (
	BuildCommit          = ""
	BuildDate            = ""
	EmbeddedVersionStamp = ""
)

const (
	HeaderProtocol = "X-Pebble-Protocol"
	HeaderClient   = "X-Pebble-Client"
	HeaderVersion  = "X-Pebble-Version"
)
const (
	ErrCodeClientUpgradeRequired   = "client_upgrade_required"
	ErrCodeNodeUpgradeRequired     = "node_upgrade_required"
	ErrCodeProtocolUpgradeRequired = "protocol_upgrade_required"
	ErrCodeCapabilityUnsupported   = "capability_unsupported"
	ErrCodePeerVersionTooOld       = "peer_version_too_old"
	ErrCodeLocalVersionTooOld      = "local_version_too_old"
	ErrCodeNodeVersionTooOld       = "node_version_too_old"
	ErrCodeClientVersionTooOld     = "client_version_too_old"
	ErrCodeAttachmentExpired       = "attachment_expired"
	ErrCodeMessageTooLarge         = "message_too_large"
)
const (
	CapBotDesktopBinding     = "bot.desktop_binding"
	CapBotBrowserIsolation   = "bot.browser_isolation"
	CapDesktopVirtualSlots   = "desktop.virtual_slots"
	CapDesktopPermissions    = "desktop.permissions"
	CapDesktopWSH264         = "desktop.ws_h264"
	CapDesktopWSHEVC         = "desktop.ws_hevc"
	CapDesktopFramePolling   = "desktop.frame_polling"
	CapDesktopDirectoryV2    = "desktop.directory_v2"
	CapDesktopGridWS         = "desktop.grid_ws"
	CapDesktopControlV2      = "desktop.control_v2"
	CapDesktopRemoteWSVideo  = "desktop.remote_ws_video"
	CapDesktopV2             = "desktop.v2"
	CapDesktopV2HEVC         = "desktop.v2_hevc"
	CapDesktopV2RemoteVideo  = "desktop.v2_remote_video"
	CapClusterFleet          = "cluster.fleet"
	CapClusterAutoUpdate     = "cluster.auto_update"
	CapSyncV2                = "sync.v2"
	CapStageFiles            = "stage.files"
	CapStageTabs             = "stage.tabs"
	CapStageTerminal         = "stage.terminal"
	CapQuestions             = "questions"
	CapRoutines              = "routines"
	CapProjects              = "projects"
	CapVault                 = "vault"
	CapVaultBrowserImport    = "vault.browser_import"
	CapExecPlane             = "execplane"
	CapUpdateCheck           = "update.check"
	CapUpdateApply           = "update.apply"
	CapDebugLogs             = "debug.logs"
	CapChatClientMsgIDEcho   = "chat.client_msg_id_echo"
	CapChatLiveTurnAnchor    = "chat.live_turn_anchor"
	CapChatMessagePagination = "chat.message_pagination"
	CapChatReadSync          = "chat.read_sync"
	CapChatGlobalSearch      = "chat.global_search"
)
const (
	CapNodeExecEnv            = "node.exec_env"
	CapNodeBrowserProfile     = "node.browser_profile"
	CapNodeDesktopPermissions = "node.desktop_permissions"
	CapNodeDesktopPower       = "node.desktop_power"
	CapNodeDesktopV2Video     = "node.desktop_v2_video"
	CapNodeVirtualSlots       = "node.virtual_slots"
	CapNodeWS                 = "node.ws"
	CapNodeAgentExec          = "node.agent_exec"
	CapNodeWorkspaces         = "node.workspaces"
	CapNodeEmbedding          = "node.embedding"
	CapNodeProjectSync        = "node.project_sync"
	CapNodeWorktrees          = "node.worktrees"
	CapNodeExecPlane          = "node.execplane"
	CapNodeSelfUpdate         = "node.self_update"
	CapNodeRemoteEnv          = "node.remote_env"
	CapNodeRemoteSetup        = "node.remote_setup"
	CapNodeConfigUpdate       = "node.config_update"
	CapNodeMeshTurnReattach   = "node.mesh_turn_reattach"
)

const (
	NoticeVaultUnavailable              = "vault_unavailable"
	NoticeVaultEnvRefMissing            = "vault_env_ref_missing"
	NoticeRemoteEnvKeysBlocked          = "remote_env_keys_blocked"
	NoticeRemoteNodeEnvUnsupported      = "remote_node_env_unsupported"
	NoticeRemoteSetupSkippedPlanMode    = "remote_setup_skipped_plan_mode"
	NoticeRemoteSetupSkippedNoExecPerm  = "remote_setup_skipped_no_exec_perm"
	NoticeRemoteSetupSkippedUnsupported = "remote_setup_skipped_unsupported"
	NoticeRemoteSetupSkippedScratchDir  = "remote_setup_skipped_scratch_dir"
	NoticeRemoteSetupFailed             = "remote_setup_failed"
)
const (
	CapDaemonLocalNode = "daemon.local_node"
	CapDaemonFailover  = "daemon.failover"
	CapDaemonTailscale = "daemon.tailscale"
)

type ServerInfo struct {
	ProtocolVersion   int      `json:"protocolVersion"`
	MinClientProtocol int      `json:"minClientProtocol"`
	MinNodeProtocol   int      `json:"minNodeProtocol"`
	MinPeerVersion    string   `json:"minPeerVersion,omitempty"`
	MinNodeVersion    string   `json:"minNodeVersion,omitempty"`
	MinClientVersion  string   `json:"minClientVersion,omitempty"`
	HostID            string   `json:"hostId,omitempty"`
	ClientSameHost    *bool    `json:"clientSameHost,omitempty"`
	Draining          bool     `json:"draining,omitempty"`
	Version           string   `json:"version,omitempty"`
	Commit            string   `json:"commit,omitempty"`
	Capabilities      []string `json:"capabilities,omitempty"`
}
type ClientMeta struct {
	ProtocolVersion int    `json:"protocolVersion"`
	Declared        bool   `json:"declared,omitempty"`
	Client          string `json:"client,omitempty"`
	Version         string `json:"version,omitempty"`
}

func NormalizeProtocol(v int) int {
	if v <= 0 {
		return 1
	}
	return v
}
func queryParamValue(rawQuery, key string) string {
	for rawQuery != "" {
		var part string
		part, rawQuery, _ = strings.Cut(rawQuery, "&")
		if part == "" {
			continue
		}
		k, v, hasEq := strings.Cut(part, "=")
		if k != key {
			if strings.ContainsAny(k, "%+") {
				if uk, err := url.QueryUnescape(k); err == nil && uk == key {
					k = key
				} else {
					continue
				}
			} else {
				continue
			}
		}
		if !hasEq || v == "" {
			return ""
		}
		if strings.ContainsAny(v, "%+") {
			if uv, err := url.QueryUnescape(v); err == nil {
				return uv
			}
		}
		return v
	}
	return ""
}
func canonicalHeaderFirst(h http.Header, canonicalKey string) string {
	if vals := h[canonicalKey]; len(vals) > 0 {
		return vals[0]
	}
	return ""
}
func ParseClientMeta(r *http.Request) ClientMeta {
	meta := ClientMeta{ProtocolVersion: 1}
	if r == nil {
		return meta
	}
	rawProto := strings.TrimSpace(canonicalHeaderFirst(r.Header, HeaderProtocol))
	if rawProto == "" && r.URL != nil && r.URL.RawQuery != "" {
		rawProto = strings.TrimSpace(queryParamValue(r.URL.RawQuery, "proto"))
	}
	if rawProto != "" {
		if n, err := strconv.Atoi(rawProto); err == nil {
			meta.ProtocolVersion = NormalizeProtocol(n)
			meta.Declared = true
		}
	}
	meta.Client = strings.TrimSpace(canonicalHeaderFirst(r.Header, HeaderClient))
	meta.Version = strings.TrimSpace(canonicalHeaderFirst(r.Header, HeaderVersion))
	return meta
}
func CheckClientProtocol(meta ClientMeta) error {
	if !meta.Declared || meta.ProtocolVersion >= MinClientProtocol {
		return nil
	}
	return &UpgradeError{Code: ErrCodeProtocolUpgradeRequired, Message: fmt.Sprintf("client protocol version %d is unsupported; minimum supported protocol is %d", meta.ProtocolVersion, MinClientProtocol), MinProtocol: MinClientProtocol}
}
func CheckNodeProtocol(meta ClientMeta, bodyProto int) error {
	if meta.Declared && meta.ProtocolVersion < MinNodeProtocol {
		return &UpgradeError{Code: ErrCodeProtocolUpgradeRequired, Message: fmt.Sprintf("node protocol version %d is unsupported; minimum supported protocol is %d", meta.ProtocolVersion, MinNodeProtocol), MinProtocol: MinNodeProtocol}
	}
	if bodyProto > 0 && bodyProto < MinNodeProtocol {
		return &UpgradeError{Code: ErrCodeProtocolUpgradeRequired, Message: fmt.Sprintf("node protocol version %d is unsupported; minimum supported protocol is %d", bodyProto, MinNodeProtocol), MinProtocol: MinNodeProtocol}
	}
	return nil
}
func NormalizeCapabilities(in []string) []string {
	if len(in) == 0 {
		return nil
	}
	// Fast path: already trimmed, non-empty, strictly sorted and unique.
	alreadyClean := true
	prev := ""
	for i, raw := range in {
		if raw == "" || raw[0] <= ' ' || raw[len(raw)-1] <= ' ' {
			alreadyClean = false
			break
		}
		if i > 0 && raw <= prev {
			alreadyClean = false
			break
		}
		prev = raw
	}
	if alreadyClean {
		return slices.Clone(in)
	}
	out := make([]string, 0, len(in))
	for _, raw := range in {
		c := strings.TrimSpace(raw)
		if c == "" {
			continue
		}
		out = append(out, c)
	}
	if len(out) == 0 {
		return nil
	}
	slices.Sort(out)
	return slices.Compact(out)
}
func HasCapability(caps []string, capName string) bool {
	want := strings.TrimSpace(capName)
	if want == "" {
		return false
	}
	return slices.Contains(caps, want)
}
func HostSupportsDesktopWSHEVC() bool {
	return hostSupportsDesktopWSHEVC()
}
func DesktopV2Enabled() bool {
	v := strings.TrimSpace(os.Getenv("PEBBLE_DESKTOP_V2"))
	return v != "0" && !strings.EqualFold(v, "false") && !strings.EqualFold(v, "off")
}

type ServerCapabilitiesOptions struct {
	VirtualSupported bool
	HEVCSupported    bool
}

var (
	serverCapsTable  [8][]string
	daemonCapsCached = NormalizeCapabilities([]string{CapDaemonFailover, CapDaemonLocalNode, CapDaemonTailscale})
)

func init() {
	base := []string{CapBotBrowserIsolation, CapBotDesktopBinding, CapChatClientMsgIDEcho, CapChatGlobalSearch, CapChatLiveTurnAnchor, CapChatMessagePagination, CapChatReadSync, CapClusterAutoUpdate, CapClusterFleet, CapDesktopControlV2, CapDesktopDirectoryV2, CapDesktopFramePolling, CapDesktopGridWS, CapDesktopPermissions, CapDesktopRemoteWSVideo, CapDesktopWSH264, CapExecPlane, CapProjects, CapVault, CapVaultBrowserImport, CapQuestions, CapRoutines, CapStageFiles, CapStageTabs, CapStageTerminal, CapSyncV2, CapUpdateApply, CapUpdateCheck, CapDebugLogs}
	for mask := 0; mask < 8; mask++ {
		caps := make([]string, len(base), len(base)+5)
		copy(caps, base)
		virtual := mask&1 != 0
		hevc := mask&2 != 0
		dv2 := mask&4 != 0
		if virtual {
			caps = append(caps, CapDesktopVirtualSlots)
		}
		if hevc {
			caps = append(caps, CapDesktopWSHEVC)
		}
		if dv2 {
			caps = append(caps, CapDesktopV2, CapDesktopV2RemoteVideo)
			if hevc {
				caps = append(caps, CapDesktopV2HEVC)
			}
		}
		serverCapsTable[mask] = NormalizeCapabilities(caps)
	}
}

func ServerCapabilitiesWithOptions(opts ServerCapabilitiesOptions) []string {
	mask := 0
	if opts.VirtualSupported {
		mask |= 1
	}
	if opts.HEVCSupported {
		mask |= 2
	}
	if DesktopV2Enabled() {
		mask |= 4
	}
	return slices.Clone(serverCapsTable[mask])
}
func ServerCapabilities(virtualSupported bool) []string {
	return ServerCapabilitiesWithOptions(ServerCapabilitiesOptions{VirtualSupported: virtualSupported, HEVCSupported: HostSupportsDesktopWSHEVC()})
}
func DaemonCapabilities() []string {
	return slices.Clone(daemonCapsCached)
}
func BuildServerInfoWithOptions(opts ServerCapabilitiesOptions) ServerInfo {
	return ServerInfo{ProtocolVersion: CurrentProtocol, MinClientProtocol: MinClientProtocol, MinNodeProtocol: MinNodeProtocol, MinPeerVersion: MinPeerVersion, MinNodeVersion: MinNodeVersion, MinClientVersion: MinClientVersion, Version: AppVersion, Commit: BuildCommit, Capabilities: ServerCapabilitiesWithOptions(opts)}
}
func BuildServerInfo(virtualSupported bool) ServerInfo {
	return BuildServerInfoWithOptions(ServerCapabilitiesOptions{VirtualSupported: virtualSupported, HEVCSupported: HostSupportsDesktopWSHEVC()})
}

type UpgradeError struct {
	Code               string
	Message            string
	RequiredCapability string
	MinProtocol        int
	MinVersion         string
	CurrentVersion     string
	ServerVersion      string
}

func (e *UpgradeError) Error() string {
	if e == nil {
		return ""
	}
	return e.Message
}
func WriteErrorPayload(err error) map[string]any {
	if err == nil {
		return map[string]any{"error": ""}
	}
	var ue *UpgradeError
	if errors.As(err, &ue) && ue != nil {
		out := map[string]any{"error": ue.Message}
		if ue.Code != "" {
			out["code"] = ue.Code
		}
		if ue.RequiredCapability != "" {
			out["requiredCapability"] = ue.RequiredCapability
		}
		if ue.MinProtocol > 0 {
			out["minProtocol"] = ue.MinProtocol
		}
		if ue.MinVersion != "" {
			out["minVersion"] = ue.MinVersion
		}
		if ue.CurrentVersion != "" {
			out["currentVersion"] = ue.CurrentVersion
		}
		if ue.ServerVersion != "" {
			out["serverVersion"] = ue.ServerVersion
		}
		return out
	}
	return map[string]any{"error": err.Error()}
}
