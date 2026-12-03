// Package protocol defines the single source of truth for protocol version
// levels, capability identifiers, header names, and upgrade errors shared across
// the Hub HTTP API, remote device nodes, desktop host daemon, and clients.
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

const (
	// CurrentProtocol is the active integer protocol generation.
	// Peers or clients omitting protocolVersion default to 1 (legacy).
	CurrentProtocol = 2

	// MinClientProtocol is the minimum explicitly declared client protocol accepted by the hub.
	// Clients omitting protocol metadata remain accepted for backwards compatibility.
	MinClientProtocol = 2

	// MinNodeProtocol is the minimum explicitly declared remote node protocol accepted by the hub.
	// Legacy nodes omitting protocol metadata remain accepted for backwards compatibility.
	MinNodeProtocol = 2
)

// AppVersion can be overridden at build time via:
// -ldflags "-X bot-hub/internal/protocol.AppVersion=..."
var AppVersion = "0.1.0"

// BuildCommit and BuildDate can be overridden at build time via -ldflags.
var (
	BuildCommit = ""
	BuildDate   = ""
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
)

// Server capabilities advertised in GET /api/bots ("server") and GET /api/meta.
const (
	CapBotDesktopBinding    = "bot.desktop_binding"
	CapBotBrowserIsolation  = "bot.browser_isolation"
	CapDesktopVirtualSlots  = "desktop.virtual_slots"
	CapDesktopPermissions   = "desktop.permissions"
	CapDesktopWSH264        = "desktop.ws_h264"
	CapDesktopWSHEVC        = "desktop.ws_hevc"
	CapDesktopFramePolling  = "desktop.frame_polling"
	CapDesktopDirectoryV2   = "desktop.directory_v2"
	CapDesktopGridWS        = "desktop.grid_ws"
	CapDesktopControlV2     = "desktop.control_v2"
	CapDesktopRemoteWSVideo = "desktop.remote_ws_video"
	CapDesktopV2            = "desktop.v2"
	CapDesktopV2HEVC        = "desktop.v2_hevc"
	CapDesktopV2RemoteVideo = "desktop.v2_remote_video"
	CapClusterFleet         = "cluster.fleet"
	CapSyncV2               = "sync.v2"
	CapStageFiles           = "stage.files"
	CapStageTabs            = "stage.tabs"
	CapQuestions            = "questions"
	CapRoutines             = "routines"
	CapProjects             = "projects"
	CapUpdateCheck          = "update.check"
	CapUpdateApply          = "update.apply"
)

// Remote node capabilities advertised in POST /api/nodes/poll and WS hello.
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
	CapNodeProjectSync        = "node.project_sync"
)

// Local desktop host-daemon capabilities advertised in the stdout handshake.
const (
	CapDaemonLocalNode = "daemon.local_node"
	CapDaemonFailover  = "daemon.failover"
	CapDaemonTailscale = "daemon.tailscale"
)

// ServerInfo describes the hub's protocol generation and enabled capabilities.
type ServerInfo struct {
	ProtocolVersion   int      `json:"protocolVersion"`
	MinClientProtocol int      `json:"minClientProtocol"`
	MinNodeProtocol   int      `json:"minNodeProtocol"`
	HostID            string   `json:"hostId,omitempty"`
	Version           string   `json:"version,omitempty"`
	Capabilities      []string `json:"capabilities,omitempty"`
}

// ClientMeta captures optional client identification headers sent on API requests.
type ClientMeta struct {
	ProtocolVersion int    `json:"protocolVersion"`
	Declared        bool   `json:"declared,omitempty"`
	Client          string `json:"client,omitempty"`
	Version         string `json:"version,omitempty"`
}

// NormalizeProtocol maps missing or non-positive protocol versions to 1 (legacy).
func NormalizeProtocol(v int) int {
	if v <= 0 {
		return 1
	}
	return v
}

// ParseClientMeta extracts client protocol metadata from request headers or query params.
func ParseClientMeta(r *http.Request) ClientMeta {
	meta := ClientMeta{ProtocolVersion: 1}
	if r == nil {
		return meta
	}
	rawProto := strings.TrimSpace(r.Header.Get(HeaderProtocol))
	if rawProto == "" && r.URL != nil {
		rawProto = strings.TrimSpace(r.URL.Query().Get("proto"))
	}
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

// CheckClientProtocol rejects requests that explicitly declare a protocol version
// below MinClientProtocol while remaining backwards-compatible when protocol metadata is omitted.
func CheckClientProtocol(meta ClientMeta) error {
	if !meta.Declared || meta.ProtocolVersion >= MinClientProtocol {
		return nil
	}
	return &UpgradeError{
		Code:        ErrCodeProtocolUpgradeRequired,
		Message:     fmt.Sprintf("client protocol version %d is unsupported; minimum supported protocol is %d", meta.ProtocolVersion, MinClientProtocol),
		MinProtocol: MinClientProtocol,
	}
}

// CheckNodeProtocol rejects remote nodes that explicitly declare a protocol version
// (via request header/query or a positive body protocolVersion) below MinNodeProtocol
// while remaining backwards-compatible when protocol metadata is omitted.
func CheckNodeProtocol(meta ClientMeta, bodyProto int) error {
	if meta.Declared && meta.ProtocolVersion < MinNodeProtocol {
		return &UpgradeError{
			Code:        ErrCodeProtocolUpgradeRequired,
			Message:     fmt.Sprintf("node protocol version %d is unsupported; minimum supported protocol is %d", meta.ProtocolVersion, MinNodeProtocol),
			MinProtocol: MinNodeProtocol,
		}
	}
	if bodyProto > 0 && bodyProto < MinNodeProtocol {
		return &UpgradeError{
			Code:        ErrCodeProtocolUpgradeRequired,
			Message:     fmt.Sprintf("node protocol version %d is unsupported; minimum supported protocol is %d", bodyProto, MinNodeProtocol),
			MinProtocol: MinNodeProtocol,
		}
	}
	return nil
}

// NormalizeCapabilities trims, deduplicates, and sorts capability strings deterministically.
func NormalizeCapabilities(in []string) []string {
	if len(in) == 0 {
		return nil
	}
	seen := make(map[string]struct{}, len(in))
	out := make([]string, 0, len(in))
	for _, raw := range in {
		c := strings.TrimSpace(raw)
		if c == "" {
			continue
		}
		if _, ok := seen[c]; ok {
			continue
		}
		seen[c] = struct{}{}
		out = append(out, c)
	}
	if len(out) == 0 {
		return nil
	}
	sort.Strings(out)
	return out
}

// HasCapability reports whether cap is present in caps.
func HasCapability(caps []string, capName string) bool {
	want := strings.TrimSpace(capName)
	if want == "" {
		return false
	}
	return slices.Contains(caps, want)
}

// HostSupportsDesktopWSHEVC reports whether this host binary supports native
// desktop WebSocket HEVC streaming (macOS with cgo / ScreenCaptureKit).
func HostSupportsDesktopWSHEVC() bool {
	return defaultDesktopWSHEVCSupported
}

// DesktopV2Enabled reports whether Split-Channel Binary WS v2 capabilities are
// advertised. Setting PEBBLE_DESKTOP_V2=0 (or "false"/"off") disables v2
// advertisement immediately for rollback to v1.
func DesktopV2Enabled() bool {
	v := strings.ToLower(strings.TrimSpace(os.Getenv("PEBBLE_DESKTOP_V2")))
	return v != "0" && v != "false" && v != "off"
}

// ServerCapabilitiesOptions controls dynamic host-dependent server capabilities.
type ServerCapabilitiesOptions struct {
	VirtualSupported bool
	HEVCSupported    bool
}

// ServerCapabilitiesWithOptions builds the deterministic list of capabilities
// advertised by the hub for the given host capability flags.
func ServerCapabilitiesWithOptions(opts ServerCapabilitiesOptions) []string {
	caps := []string{
		CapBotBrowserIsolation,
		CapBotDesktopBinding,
		CapClusterFleet,
		CapDesktopControlV2,
		CapDesktopDirectoryV2,
		CapDesktopFramePolling,
		CapDesktopGridWS,
		CapDesktopPermissions,
		CapDesktopRemoteWSVideo,
		CapDesktopWSH264,
		CapProjects,
		CapQuestions,
		CapRoutines,
		CapStageFiles,
		CapStageTabs,
		CapSyncV2,
		CapUpdateApply,
		CapUpdateCheck,
	}
	if opts.VirtualSupported {
		caps = append(caps, CapDesktopVirtualSlots)
	}
	if opts.HEVCSupported {
		caps = append(caps, CapDesktopWSHEVC)
	}
	if DesktopV2Enabled() {
		caps = append(caps, CapDesktopV2, CapDesktopV2RemoteVideo)
		if opts.HEVCSupported {
			caps = append(caps, CapDesktopV2HEVC)
		}
	}
	return NormalizeCapabilities(caps)
}

// ServerCapabilities builds the deterministic list of capabilities advertised by the hub
// using the current host's native HEVC support detection.
func ServerCapabilities(virtualSupported bool) []string {
	return ServerCapabilitiesWithOptions(ServerCapabilitiesOptions{
		VirtualSupported: virtualSupported,
		HEVCSupported:    HostSupportsDesktopWSHEVC(),
	})
}

// DaemonCapabilities builds the deterministic list of host-daemon capabilities.
func DaemonCapabilities() []string {
	return NormalizeCapabilities([]string{
		CapDaemonFailover,
		CapDaemonLocalNode,
		CapDaemonTailscale,
	})
}

// BuildServerInfoWithOptions creates a ServerInfo snapshot using explicit capability flags.
func BuildServerInfoWithOptions(opts ServerCapabilitiesOptions) ServerInfo {
	return ServerInfo{
		ProtocolVersion:   CurrentProtocol,
		MinClientProtocol: MinClientProtocol,
		MinNodeProtocol:   MinNodeProtocol,
		Version:           AppVersion,
		Capabilities:      ServerCapabilitiesWithOptions(opts),
	}
}

// BuildServerInfo creates a ServerInfo snapshot for API responses.
func BuildServerInfo(virtualSupported bool) ServerInfo {
	return BuildServerInfoWithOptions(ServerCapabilitiesOptions{
		VirtualSupported: virtualSupported,
		HEVCSupported:    HostSupportsDesktopWSHEVC(),
	})
}

// UpgradeError carries structured capability/protocol mismatch context alongside a readable message.
type UpgradeError struct {
	Code               string
	Message            string
	RequiredCapability string
	MinProtocol        int
}

func (e *UpgradeError) Error() string {
	if e == nil {
		return ""
	}
	return e.Message
}

// WriteErrorPayload formats an error into the standard JSON response map,
// preserving "error" for legacy clients while exposing structured compatibility fields.
func WriteErrorPayload(err error) map[string]any {
	if err == nil {
		return map[string]any{"error": ""}
	}
	var ue *UpgradeError
	if errors.As(err, &ue) && ue != nil {
		out := map[string]any{
			"error": ue.Message,
		}
		if ue.Code != "" {
			out["code"] = ue.Code
		}
		if ue.RequiredCapability != "" {
			out["requiredCapability"] = ue.RequiredCapability
		}
		if ue.MinProtocol > 0 {
			out["minProtocol"] = ue.MinProtocol
		}
		return out
	}
	return map[string]any{"error": err.Error()}
}
