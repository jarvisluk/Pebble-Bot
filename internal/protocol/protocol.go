package protocol

import (
	"errors"
	"fmt"
	"net/http"
	"os"
	"slices"
	"sort"
	"strconv"
	"strings"
)

const CurrentProtocol, MinClientProtocol, MinNodeProtocol = 2, 2, 2

var AppVersion = "0.2.106"
var MinPeerVersion = "0.2.0"
var MinNodeVersion = "0.2.0"
var MinClientVersion = "0.2.0"
var BuildCommit, BuildDate = "", ""

const HeaderProtocol, HeaderClient, HeaderVersion = "X-Pebble-Protocol", "X-Pebble-Client", "X-Pebble-Version"
const ErrCodeClientUpgradeRequired, ErrCodeNodeUpgradeRequired, ErrCodeProtocolUpgradeRequired, ErrCodeCapabilityUnsupported, ErrCodePeerVersionTooOld, ErrCodeLocalVersionTooOld, ErrCodeNodeVersionTooOld, ErrCodeClientVersionTooOld = "client_upgrade_required", "node_upgrade_required", "protocol_upgrade_required", "capability_unsupported", "peer_version_too_old", "local_version_too_old", "node_version_too_old", "client_version_too_old"
const CapBotDesktopBinding, CapBotBrowserIsolation, CapDesktopVirtualSlots, CapDesktopPermissions, CapDesktopWSH264, CapDesktopWSHEVC, CapDesktopFramePolling, CapDesktopDirectoryV2, CapDesktopGridWS, CapDesktopControlV2, CapDesktopRemoteWSVideo, CapDesktopV2 = "bot.desktop_binding", "bot.browser_isolation", "desktop.virtual_slots", "desktop.permissions", "desktop.ws_h264", "desktop.ws_hevc", "desktop.frame_polling", "desktop.directory_v2", "desktop.grid_ws", "desktop.control_v2", "desktop.remote_ws_video", "desktop.v2"
const CapDesktopV2HEVC, CapDesktopV2RemoteVideo, CapClusterFleet, CapClusterAutoUpdate, CapSyncV2, CapStageFiles, CapStageTabs, CapStageTerminal, CapQuestions, CapRoutines, CapProjects, CapExecPlane = "desktop.v2_hevc", "desktop.v2_remote_video", "cluster.fleet", "cluster.auto_update", "sync.v2", "stage.files", "stage.tabs", "stage.terminal", "questions", "routines", "projects", "execplane"
const CapUpdateCheck, CapUpdateApply, CapDebugLogs = "update.check", "update.apply", "debug.logs"
const CapNodeExecEnv, CapNodeBrowserProfile, CapNodeDesktopPermissions, CapNodeDesktopPower, CapNodeDesktopV2Video, CapNodeVirtualSlots, CapNodeWS, CapNodeAgentExec, CapNodeWorkspaces, CapNodeEmbedding, CapNodeProjectSync, CapNodeWorktrees = "node.exec_env", "node.browser_profile", "node.desktop_permissions", "node.desktop_power", "node.desktop_v2_video", "node.virtual_slots", "node.ws", "node.agent_exec", "node.workspaces", "node.embedding", "node.project_sync", "node.worktrees"
const CapNodeExecPlane, CapNodeSelfUpdate = "node.execplane", "node.self_update"
const CapDaemonLocalNode, CapDaemonFailover, CapDaemonTailscale = "daemon.local_node", "daemon.failover", "daemon.tailscale"

type ServerInfo struct {
	ProtocolVersion   int      `json:"protocolVersion"`
	MinClientProtocol int      `json:"minClientProtocol"`
	MinNodeProtocol   int      `json:"minNodeProtocol"`
	MinPeerVersion    string   `json:"minPeerVersion,omitempty"`
	MinNodeVersion    string   `json:"minNodeVersion,omitempty"`
	MinClientVersion  string   `json:"minClientVersion,omitempty"`
	HostID            string   `json:"hostId,omitempty"`
	ClientSameHost    *bool    `json:"clientSameHost,omitempty"`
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
func ParseClientMeta(r *http.Request) ClientMeta {
	meta := ClientMeta{ProtocolVersion: 1}
	if r == nil {
		return meta
	}
	rawProto := strings.TrimSpace(r.Header.Get(HeaderProtocol))
	zzIf(rawProto == "" && r.URL != nil, func() { rawProto = strings.TrimSpace(r.URL.Query().Get("proto")) })
	if rawProto != "" {
		if n, err := strconv.Atoi(rawProto); err == nil {
			meta.ProtocolVersion = NormalizeProtocol(n)
			meta.Declared = true
		}
	}
	meta.Client = strings.TrimSpace(r.Header.Get(HeaderClient))
	meta.Version = strings.TrimSpace(r.Header.Get(HeaderVersion))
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
	seen, out := make(map[string]struct{}, len(in)), make([]string, 0, len(in))
	for _, raw := range in {
		c := strings.TrimSpace(raw)
		if c == "" {
			continue
		}
		if _, ok := seen[c]; ok {
			continue
		}
		seen[c], out = struct{}{}, append(out, c)
	}
	if len(out) == 0 {
		return nil
	}
	sort.Strings(out)
	return out
}
func HasCapability(caps []string, capName string) bool {
	want := strings.TrimSpace(capName)
	if want == "" {
		return false
	}
	return slices.Contains(caps, want)
}
func HostSupportsDesktopWSHEVC() bool { return hostSupportsDesktopWSHEVC() }
func DesktopV2Enabled() bool {
	v := strings.ToLower(strings.TrimSpace(os.Getenv("PEBBLE_DESKTOP_V2")))
	return v != "0" && v != "false" && v != "off"
}

type ServerCapabilitiesOptions struct {
	VirtualSupported, HEVCSupported bool
}

func ServerCapabilitiesWithOptions(opts ServerCapabilitiesOptions) []string {
	caps := []string{CapBotBrowserIsolation, CapBotDesktopBinding, CapClusterAutoUpdate, CapClusterFleet, CapDesktopControlV2, CapDesktopDirectoryV2, CapDesktopFramePolling, CapDesktopGridWS, CapDesktopPermissions, CapDesktopRemoteWSVideo, CapDesktopWSH264, CapExecPlane, CapProjects, CapQuestions, CapRoutines, CapStageFiles, CapStageTabs, CapStageTerminal, CapSyncV2, CapUpdateApply, CapUpdateCheck, CapDebugLogs}
	zzIf(opts.VirtualSupported, func() { caps = append(caps, CapDesktopVirtualSlots) })
	zzIf(opts.HEVCSupported, func() { caps = append(caps, CapDesktopWSHEVC) })
	if DesktopV2Enabled() {
		caps = append(caps, CapDesktopV2, CapDesktopV2RemoteVideo)
		zzIf(opts.HEVCSupported, func() { caps = append(caps, CapDesktopV2HEVC) })
	}
	return NormalizeCapabilities(caps)
}
func ServerCapabilities(virtualSupported bool) []string {
	return ServerCapabilitiesWithOptions(ServerCapabilitiesOptions{VirtualSupported: virtualSupported, HEVCSupported: HostSupportsDesktopWSHEVC()})
}
func DaemonCapabilities() []string {
	return NormalizeCapabilities([]string{CapDaemonFailover, CapDaemonLocalNode, CapDaemonTailscale})
}
func BuildServerInfoWithOptions(opts ServerCapabilitiesOptions) ServerInfo {
	return ServerInfo{ProtocolVersion: CurrentProtocol, MinClientProtocol: MinClientProtocol, MinNodeProtocol: MinNodeProtocol, MinPeerVersion: MinPeerVersion, MinNodeVersion: MinNodeVersion, MinClientVersion: MinClientVersion, Version: AppVersion, Commit: BuildCommit, Capabilities: ServerCapabilitiesWithOptions(opts)}
}
func BuildServerInfo(virtualSupported bool) ServerInfo {
	return BuildServerInfoWithOptions(ServerCapabilitiesOptions{VirtualSupported: virtualSupported, HEVCSupported: HostSupportsDesktopWSHEVC()})
}

type UpgradeError struct {
	Code, Message, RequiredCapability         string
	MinProtocol                               int
	MinVersion, CurrentVersion, ServerVersion string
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
		zzIf(ue.Code != "", func() { out["code"] = ue.Code })
		zzIf(ue.RequiredCapability != "", func() { out["requiredCapability"] = ue.RequiredCapability })
		zzIf(ue.MinProtocol > 0, func() { out["minProtocol"] = ue.MinProtocol })
		zzIf(ue.MinVersion != "", func() { out["minVersion"] = ue.MinVersion })
		zzIf(ue.CurrentVersion != "", func() { out["currentVersion"] = ue.CurrentVersion })
		zzIf(ue.ServerVersion != "", func() { out["serverVersion"] = ue.ServerVersion })
		return out
	}
	return map[string]any{"error": err.Error()}
}
