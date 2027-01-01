package channel

import (
	"bot-hub/internal/config"
	"bot-hub/internal/hub"
	"bot-hub/internal/node"
	"bot-hub/internal/protocol"
	"bot-hub/internal/update"
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"runtime"
	"strings"
	"sync"
	"time"

	"github.com/jarvisluk/pebble-kit/pairing"
)

const (
	headerTargetHost          = "X-Pebble-Target-Host"
	defaultPeerProxyTimeout   = 25 * time.Second
	defaultPeerProxyBodyLimit = 8 << 20
	maxPeerProxyRespBytes     = 32 << 20
	peerProxyBodyBufMaxCap    = 256 << 10
)

var peerProxyBodyBufPool = sync.Pool{
	New: func() any { return bytes.NewBuffer(make([]byte, 0, 4096)) },
}

func putPeerProxyBodyBuf(pb *bytes.Buffer) {
	if pb != nil && pb.Cap() <= peerProxyBodyBufMaxCap {
		pb.Reset()
		peerProxyBodyBufPool.Put(pb)
	}
}

func readBoundedPeerBodyPooled(r io.Reader, contentLength, maxBytes int64) ([]byte, *bytes.Buffer, bool, error) {
	if contentLength > maxBytes {
		return nil, nil, true, nil
	}
	pb := peerProxyBodyBufPool.Get().(*bytes.Buffer)
	pb.Reset()
	if contentLength > 0 && contentLength <= peerProxyBodyBufMaxCap {
		pb.Grow(int(contentLength))
	} else if contentLength > peerProxyBodyBufMaxCap {
		// Too large for pool; allocate an exact-sized buffer once instead of doubling from 512B.
		putPeerProxyBodyBuf(pb)
		exact := bytes.NewBuffer(make([]byte, 0, int(contentLength)))
		_, err := exact.ReadFrom(io.LimitReader(r, maxBytes+1))
		if err != nil {
			return nil, nil, false, err
		}
		if int64(exact.Len()) > maxBytes {
			return nil, nil, true, nil
		}
		return exact.Bytes(), nil, false, nil
	}
	_, err := pb.ReadFrom(io.LimitReader(r, maxBytes+1))
	if err != nil {
		putPeerProxyBodyBuf(pb)
		return nil, nil, false, err
	}
	if int64(pb.Len()) > maxBytes {
		putPeerProxyBodyBuf(pb)
		return nil, nil, true, nil
	}
	return pb.Bytes(), pb, false, nil
}

func buildPeerProxyUpstreamURL(base, reqPath, rawQuery string, override url.Values) string {
	trimmedBase := base
	if strings.HasSuffix(trimmedBase, "/") {
		trimmedBase = strings.TrimRight(trimmedBase, "/")
	}
	if len(override) == 0 && !strings.Contains(rawQuery, "peerId") {
		if rawQuery == "" {
			return trimmedBase + reqPath
		}
		return trimmedBase + reqPath + "?" + rawQuery
	}
	q, _ := url.ParseQuery(rawQuery)
	if q == nil {
		q = make(url.Values, len(override))
	}
	q.Del("peerId")
	for k, vals := range override {
		q.Del(k)
		for _, v := range vals {
			q.Add(k, v)
		}
	}
	if enc := q.Encode(); enc != "" {
		return trimmedBase + reqPath + "?" + enc
	}
	return trimmedBase + reqPath
}

// PeerProxyOptions configures how tryProxyPeerRequest forwards a host-scoped
// management API request to a remote online peer host.
type PeerProxyOptions struct {
	Timeout         time.Duration
	StripLocalPath  bool
	ForwardOwnerPIN bool
	OverrideQuery   url.Values
	MaxBodyBytes    int64
}

var canonicalHeaderTargetHost = http.CanonicalHeaderKey(headerTargetHost)

func (s *HTTPServer) extractTargetPeerID(r *http.Request) string {
	if r == nil {
		return ""
	}
	if r.URL != nil && r.URL.RawQuery != "" {
		if q := strings.TrimSpace(queryParamFast(r.URL.RawQuery, "peerId")); q != "" {
			return q
		}
	}
	return strings.TrimSpace(firstHeaderValue(r.Header, canonicalHeaderTargetHost))
}

func canPrincipalProxyPeer(p authPrincipal) bool {
	switch p.Kind {
	case principalAdmin:
		return !p.IsChief
	case principalDevice:
		return !p.isRestrictedDeviceToken() && scopesAllowAll(p.Scopes)
	default:
		return false
	}
}

// tryProxyPeerRequest checks whether r targets a remote peer host via ?peerId=
// (or X-Pebble-Target-Host). When targeting self or empty, it returns false so
// the local handler executes normally. When targeting a remote peer, it enforces
// admin/full-device auth, loop prevention, upstream Set-Cookie stripping, and
// 401->502 mapping, writes the response, and returns true.
func (s *HTTPServer) tryProxyPeerRequest(w http.ResponseWriter, r *http.Request, opts PeerProxyOptions) bool {
	rawPeerID := s.extractTargetPeerID(r)
	if s.isSelfPeerTarget(rawPeerID) {
		return false
	}
	if !canPrincipalProxyPeer(authPrincipalFromRequest(r)) {
		writeJSON(w, http.StatusForbidden, map[string]any{
			"error": "remote host management requires admin privileges",
			"code":  "peer_proxy_forbidden",
		})
		return true
	}
	if isPeerForwardedRequest(r) {
		writeJSON(w, http.StatusBadRequest, map[string]any{
			"error": "peer forwarding loop prevented",
			"code":  "peer_forward_loop",
		})
		return true
	}
	cleanPeerID := normalizePeerTargetID(rawPeerID)
	peer, ok := s.findPeerHost(cleanPeerID)
	if !ok {
		writeJSON(w, http.StatusNotFound, map[string]any{
			"error": fmt.Sprintf("peer host %q not found or offline", cleanPeerID),
			"code":  "peer_not_found",
		})
		return true
	}

	maxBody := opts.MaxBodyBytes
	if maxBody <= 0 {
		maxBody = defaultPeerProxyBodyLimit
	}
	var reqBody []byte
	var reqPB *bytes.Buffer
	if r.Body != nil && r.Method != http.MethodGet && r.Method != http.MethodHead {
		var tooLarge bool
		var err error
		reqBody, reqPB, tooLarge, err = readBoundedPeerBodyPooled(r.Body, r.ContentLength, maxBody)
		if reqPB != nil {
			defer putPeerProxyBodyBuf(reqPB)
		}
		if err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": "failed to read request body"})
			return true
		}
		if tooLarge {
			writeJSON(w, http.StatusRequestEntityTooLarge, map[string]any{"error": "request body too large"})
			return true
		}
	}

	if opts.StripLocalPath && len(reqBody) > 0 {
		var probe struct {
			LocalPath string `json:"localPath"`
		}
		if json.Unmarshal(reqBody, &probe) == nil && strings.TrimSpace(probe.LocalPath) != "" {
			writeJSON(w, http.StatusForbidden, map[string]any{
				"error": "localPath self-update is not permitted when managing a remote host",
				"code":  update.ErrCodeLocalUpdateForbidden,
			})
			return true
		}
	}

	timeout := opts.Timeout
	if timeout <= 0 {
		timeout = defaultPeerProxyTimeout
	}
	ctx, cancel := context.WithTimeout(r.Context(), timeout)
	defer cancel()

	cli, base, tok, cleanup, err := s.dialPeerHTTP(ctx, peer, timeout)
	if err != nil {
		writePeerProxyError(w, err)
		return true
	}
	defer cleanup()

	var rawQuery string
	if r.URL != nil {
		rawQuery = r.URL.RawQuery
	}
	upstreamURL := buildPeerProxyUpstreamURL(base, r.URL.Path, rawQuery, opts.OverrideQuery)

	var bodyReader io.Reader
	if len(reqBody) > 0 {
		bodyReader = bytes.NewReader(reqBody)
	}
	upReq, err := http.NewRequestWithContext(ctx, r.Method, upstreamURL, bodyReader)
	if err != nil {
		writeJSON(w, http.StatusBadGateway, map[string]any{"error": err.Error(), "code": "peer_proxy_error"})
		return true
	}
	upReq.Header.Set(headerPeerForwarded, "1")
	setPeerProtocolHeaders(upReq.Header)
	if ct := strings.TrimSpace(r.Header.Get("Content-Type")); ct != "" {
		upReq.Header.Set("Content-Type", ct)
	}
	if acc := strings.TrimSpace(r.Header.Get("Accept")); acc != "" {
		upReq.Header.Set("Accept", acc)
	}
	if inm := strings.TrimSpace(r.Header.Get("If-None-Match")); inm != "" {
		upReq.Header.Set("If-None-Match", inm)
	}
	if idem := strings.TrimSpace(r.Header.Get(HeaderIdempotencyKey)); idem != "" {
		upReq.Header.Set(HeaderIdempotencyKey, idem)
	}
	if opts.ForwardOwnerPIN {
		if pin := pairing.OwnerPINFromRequest(r); pin != "" {
			upReq.Header.Set(pairing.HeaderOwnerPIN, pin)
		}
	}
	if tok != "" {
		upReq.Header.Set("Authorization", "Bearer "+tok)
	}

	resp, err := cli.Do(upReq)
	if err != nil {
		writePeerProxyError(w, err)
		return true
	}
	defer resp.Body.Close()

	respBody, respPB, _, rerr := readBoundedPeerBodyPooled(resp.Body, resp.ContentLength, maxPeerProxyRespBytes)
	if respPB != nil {
		defer putPeerProxyBodyBuf(respPB)
	}
	if rerr != nil {
		writeJSON(w, http.StatusBadGateway, map[string]any{"error": rerr.Error(), "code": "peer_read_failed"})
		return true
	}

	// Copy only safe response headers; NEVER forward Set-Cookie from upstream
	// (e.g. POST /api/tailcat or /api/tailscale must not overwrite the client's
	// current hub session cookie).
	for _, hdr := range []string{"Content-Type", "ETag", "Cache-Control", "Content-Disposition"} {
		if v := resp.Header.Get(hdr); v != "" {
			w.Header().Set(hdr, v)
		}
	}
	if w.Header().Get("Content-Type") == "" && len(respBody) > 0 {
		w.Header().Set("Content-Type", "application/json")
	}

	mappedStatus := mapUpstreamStatusForClient(resp.StatusCode)
	if resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusProxyAuthRequired {
		w.Header().Set("Content-Type", "application/json")
		writeJSON(w, mappedStatus, map[string]any{
			"error": "remote peer authentication failed",
			"code":  "peer_auth_failed",
		})
		return true
	}
	w.WriteHeader(mappedStatus)
	if len(respBody) > 0 {
		_, _ = w.Write(respBody)
	}
	return true
}

type clusterHostPatchRequest struct {
	Name              *string   `json:"name,omitempty"`
	PriorityTier      *string   `json:"priorityTier,omitempty"`
	PriorityWeight    *int      `json:"priorityWeight,omitempty"`
	ScheduleMode      *string   `json:"scheduleMode,omitempty"`
	Permissions       *[]string `json:"permissions,omitempty"`
	MaxPermissionMode *string   `json:"maxPermissionMode,omitempty"`
	AllowPeerView     *bool     `json:"allowPeerView,omitempty"`
	AllowPeerControl  *bool     `json:"allowPeerControl,omitempty"`
	AllowPeerIntranet *bool     `json:"allowPeerIntranet,omitempty"`
}

func (s *HTTPServer) handlePatchClusterHost(w http.ResponseWriter, r *http.Request) {
	s.handlePatchHostOrNode(w, r, false)
}

func (s *HTTPServer) handlePatchHostOrNode(w http.ResponseWriter, r *http.Request, allowThinNodeFallback bool) {
	p := authPrincipalFromRequest(r)
	if !canPrincipalProxyPeer(p) {
		writeJSON(w, http.StatusForbidden, map[string]any{
			"error": "updating host settings requires admin privileges",
			"code":  "device_gate_admin_required",
		})
		return
	}
	if isBotPrincipal(p) {
		writeJSON(w, http.StatusForbidden, map[string]any{
			"error": "bot tokens cannot directly modify host settings; propose changes via send_card(kind=\"settings\", scope=\"host\", targetHost=...) so the user can review and confirm",
			"code":  "settings_card_required",
		})
		return
	}
	rawID := strings.TrimSpace(r.PathValue("id"))
	if rawID == "" {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "host id is required"})
		return
	}
	var req clusterHostPatchRequest
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 8192)).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid json body"})
		return
	}
	hasHostMutation := req.Name != nil || req.PriorityTier != nil || req.PriorityWeight != nil || req.Permissions != nil || req.MaxPermissionMode != nil || req.AllowPeerView != nil || req.AllowPeerControl != nil || req.AllowPeerIntranet != nil
	if !hasHostMutation && req.ScheduleMode == nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "at least one device setting is required"})
		return
	}
	if req.Name != nil && len(strings.TrimSpace(*req.Name)) > 64 {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "device name must be at most 64 characters"})
		return
	}
	if req.PriorityTier != nil {
		if _, err := protocol.NormalizePriorityTier(*req.PriorityTier); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
			return
		}
	}
	if req.PriorityWeight != nil {
		if err := protocol.ValidatePriorityWeight(*req.PriorityWeight); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
			return
		}
	}
	if req.Permissions != nil {
		if _, err := node.ValidatePermissionsList(*req.Permissions); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
			return
		}
	}
	if req.MaxPermissionMode != nil {
		if _, err := config.NormalizePermissionMode(*req.MaxPermissionMode); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
			return
		}
	}
	var normSchedMode string
	if req.ScheduleMode != nil {
		normSchedMode = strings.ToLower(strings.TrimSpace(*req.ScheduleMode))
		if normSchedMode != "auto" && normSchedMode != protocol.PeerPriorityOnDemand {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": "scheduleMode must be auto or on_demand"})
			return
		}
	}

	targetID := normalizePeerTargetID(rawID)
	isLocalTarget := s.isSelfPeerTarget(targetID)
	if isLocalTarget && allowThinNodeFallback {
		if _, existsInRemote := s.nodes().Get(targetID); existsInRemote {
			isLocalTarget = false
		}
	}

	if isLocalTarget {
		if s.hub == nil {
			writeJSON(w, http.StatusServiceUnavailable, map[string]any{"error": "hub unavailable"})
			return
		}
		if req.Name != nil {
			if err := s.hub.SetNodeName(*req.Name); err != nil {
				writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
				return
			}
		}
		if req.PriorityTier != nil || req.PriorityWeight != nil {
			if err := s.hub.SetNodePriority(req.PriorityTier, req.PriorityWeight); err != nil {
				writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
				return
			}
		}
		if req.Permissions != nil {
			if err := s.hub.SetNodePermissions(*req.Permissions); err != nil {
				writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
				return
			}
		}
		if req.MaxPermissionMode != nil {
			if err := s.hub.SetNodeMaxPermissionMode(*req.MaxPermissionMode); err != nil {
				writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
				return
			}
		}
		if req.AllowPeerView != nil || req.AllowPeerControl != nil {
			if _, err := s.hub.SetDesktopSharing(req.AllowPeerView, req.AllowPeerControl); err != nil {
				writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
				return
			}
			s.invalidatePeerDesktopStateCache("")
		}
		if req.AllowPeerIntranet != nil {
			snap, err := s.hub.SetIntranetAllowPeerAccess(req.AllowPeerIntranet)
			if err != nil {
				writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
				return
			}
			if !snap.AllowPeerAccess && s.intranetMesh != nil {
				s.intranetMesh.DisconnectAllPeers()
			}
			s.invalidateIntranetServicesCache()
		}
		ns := s.hub.NodeSettings()
		deskSnap := s.hub.DesktopSharingSnapshot()
		id := cmp.Or(strings.TrimSpace(ns.ID), strings.TrimSpace(s.selfHostID()))
		if normSchedMode != "" {
			if ns.PriorityTier == protocol.PeerPriorityClientOnly {
				writeJSON(w, http.StatusBadRequest, map[string]any{"error": "client_only device cannot change schedule mode"})
				return
			}
			known := s.currentMeshPeersSnapshot(r.Context())
			knownAuto := make([]string, 0, len(known))
			for _, p := range known {
				if p.ScheduleMode == "auto" {
					knownAuto = append(knownAuto, p.ID)
				}
			}
			sched, err := s.hub.SetPeerScheduleMode(id, normSchedMode, knownAuto)
			if err != nil {
				writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
				return
			}
			if len(sched.DeviceOrder) > 0 {
				_ = s.hub.ReorderClusterHosts(s.selfHostID(), sched.DeviceOrder)
			}
		}
		s.invalidateSettingsTopoCache()
		s.invalidateBootstrapSubCache("settings")
		s.wakeFleetHeartbeat()
		s.hub.BroadcastEvent("settings_changed", "", map[string]any{"section": "node"})
		s.hub.BroadcastEvent("cluster_status", "", map[string]any{"selfHostId": id})
		name := cmp.Or(strings.TrimSpace(ns.Name), s.localDeviceDisplayName(), id)
		resp := map[string]any{
			"id":                id,
			"name":              name,
			"isSelf":            true,
			"priorityTier":      ns.PriorityTier,
			"priorityWeight":    ns.PriorityWeight,
			"permissions":       ns.Permissions,
			"maxPermissionMode": ns.MaxPermissionMode,
			"allowPeerView":     deskSnap.AllowPeerView,
			"allowPeerControl":  deskSnap.AllowPeerControl,
			"allowPeerIntranet": s.peerIntranetAllowed(),
		}
		if normSchedMode != "" {
			resp["scheduleMode"] = normSchedMode
		}
		writeJSON(w, http.StatusOK, resp)
		return
	}

	// Remote peer host: forward host-local mutations (name, priorityTier, priorityWeight,
	// permissions, maxPermissionMode, desktop/intranet sharing) and apply cluster-level
	// scheduleMode locally via Mesh EventLog.
	if peer, ok := s.findPeerHost(targetID); ok {
		if isPeerForwardedRequest(r) {
			writeJSON(w, http.StatusBadRequest, map[string]any{
				"error": "peer forwarding loop prevented",
				"code":  "peer_forward_loop",
			})
			return
		}
		canonicalID := cmp.Or(strings.TrimSpace(peer.ID), targetID)
		result := map[string]any{
			"id":     canonicalID,
			"name":   s.resolvePeerDisplayName(canonicalID),
			"isSelf": false,
		}
		if hasHostMutation {
			forwardBody := clusterHostPatchRequest{
				Name:              req.Name,
				PriorityTier:      req.PriorityTier,
				PriorityWeight:    req.PriorityWeight,
				Permissions:       req.Permissions,
				MaxPermissionMode: req.MaxPermissionMode,
				AllowPeerView:     req.AllowPeerView,
				AllowPeerControl:  req.AllowPeerControl,
				AllowPeerIntranet: req.AllowPeerIntranet,
			}
			ctx, cancel := context.WithTimeout(r.Context(), defaultPeerProxyTimeout)
			defer cancel()
			var remoteResp map[string]any
			if err := s.callPeerJSON(ctx, canonicalID, http.MethodPatch, "/api/cluster/hosts/local", forwardBody, &remoteResp); err != nil {
				writePeerProxyError(w, err)
				return
			}
			for k, v := range remoteResp {
				result[k] = v
			}
			result["id"] = canonicalID
			result["isSelf"] = false
		}
		if normSchedMode != "" && s.hub != nil {
			known := s.currentMeshPeersSnapshot(r.Context())
			knownAuto := make([]string, 0, len(known))
			for _, p := range known {
				if strings.EqualFold(p.ID, canonicalID) && p.ScheduleMode == protocol.PeerPriorityClientOnly {
					writeJSON(w, http.StatusBadRequest, map[string]any{"error": "client_only device cannot change schedule mode"})
					return
				}
				if p.ScheduleMode == "auto" {
					knownAuto = append(knownAuto, p.ID)
				}
			}
			sched, err := s.hub.SetPeerScheduleMode(canonicalID, normSchedMode, knownAuto)
			if err != nil {
				writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
				return
			}
			if len(sched.DeviceOrder) > 0 {
				_ = s.hub.ReorderClusterHosts(s.selfHostID(), sched.DeviceOrder)
			}
			result["scheduleMode"] = normSchedMode
		}
		s.invalidateSettingsTopoCache()
		s.wakeFleetHeartbeat()
		if s.hub != nil {
			s.hub.BroadcastEvent("cluster_status", "", map[string]any{"peerId": canonicalID})
		}
		writeJSON(w, http.StatusOK, result)
		return
	}

	if allowThinNodeFallback && req.Name == nil && req.ScheduleMode == nil {
		if req.AllowPeerView != nil || req.AllowPeerControl != nil || req.AllowPeerIntranet != nil {
			writeJSON(w, http.StatusBadRequest, map[string]any{
				"error": "thin node does not support desktop or intranet peer sharing flags",
				"code":  "unsupported_remote_gate_update",
			})
			return
		}
		updated, err := s.nodes().UpdateNodeConfig(r.Context(), targetID, node.NodeConfigUpdatePayload{
			PriorityTier:      req.PriorityTier,
			PriorityWeight:    req.PriorityWeight,
			Permissions:       req.Permissions,
			MaxPermissionMode: req.MaxPermissionMode,
		})
		if err != nil {
			if errors.Is(err, node.ErrNodeNotFound) {
				writeJSON(w, http.StatusNotFound, map[string]any{"error": err.Error()})
				return
			}
			if errors.Is(err, node.ErrUnsupportedRemoteGateUpdate) {
				writeJSON(w, http.StatusBadRequest, map[string]any{
					"error": err.Error(),
					"code":  "unsupported_remote_gate_update",
				})
				return
			}
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
			return
		}
		s.invalidateSettingsTopoCache()
		if s.hub != nil {
			s.hub.BroadcastEvent("cluster_status", "", map[string]any{"nodeId": targetID})
		}
		writeJSON(w, http.StatusOK, updated)
		return
	}

	writeJSON(w, http.StatusNotFound, map[string]any{
		"error": fmt.Sprintf("peer host %q not found or offline", targetID),
		"code":  "peer_not_found",
	})
}

type hostLocalEmbedPrefsDTO struct {
	IdleTimeoutSec int    `json:"idleTimeoutSec"`
	MirrorURL      string `json:"mirrorUrl,omitempty"`
}

type hostLocalASRPrefsDTO struct {
	IdleTimeoutSec int    `json:"idleTimeoutSec"`
	MirrorURL      string `json:"mirrorUrl,omitempty"`
}

type hostSettingsResponse struct {
	HostID              string                           `json:"hostId"`
	Name                string                           `json:"name"`
	OS                  string                           `json:"os"`
	Arch                string                           `json:"arch"`
	Version             string                           `json:"version"`
	Commit              string                           `json:"commit,omitempty"`
	InstallKind         string                           `json:"installKind,omitempty"`
	IsSelf              bool                             `json:"isSelf"`
	CanResetDesktopMode bool                             `json:"canResetDesktopMode"`
	Node                hub.NodeSettingsSnapshot         `json:"node"`
	Desktop             hub.DesktopSharingSettings       `json:"desktop"`
	Intranet            settingsIntranetDTO              `json:"intranet"`
	LocalEmbedPrefs     hostLocalEmbedPrefsDTO           `json:"localEmbedPrefs"`
	LocalAsrPrefs       hostLocalASRPrefsDTO             `json:"localAsrPrefs"`
	LocalAsr            hub.RedactedHostLocalASRConfig   `json:"localAsr"`
	LocalEmbed          hub.RedactedHostLocalEmbedConfig `json:"localEmbed"`
}

type hostLocalEmbedPrefsPatch struct {
	IdleTimeoutSec *int    `json:"idleTimeoutSec,omitempty"`
	MirrorURL      *string `json:"mirrorUrl,omitempty"`
}

type hostSettingsPatch struct {
	Node            *settingsNodePatch             `json:"node,omitempty"`
	Desktop         *settingsDesktopPatch          `json:"desktop,omitempty"`
	Intranet        *settingsIntranetPatch         `json:"intranet,omitempty"`
	LocalEmbedPrefs *hostLocalEmbedPrefsPatch      `json:"localEmbedPrefs,omitempty"`
	LocalAsrPrefs   *hostLocalEmbedPrefsPatch      `json:"localAsrPrefs,omitempty"`
	LocalAsr        *hub.HostLocalASRConfigPatch   `json:"localAsr,omitempty"`
	LocalEmbed      *hub.HostLocalEmbedConfigPatch `json:"localEmbed,omitempty"`
}

func (s *HTTPServer) buildHostSettingsResponse(r *http.Request) hostSettingsResponse {
	forwarded := isPeerForwardedRequest(r)
	nodeSnap := s.hub.NodeSettings()
	hostAsr := s.hub.HostLocalASRConfig()
	hostEmbed := s.hub.HostLocalEmbedConfig()
	updSt := s.updateManager().Status()
	hostID := cmp.Or(strings.TrimSpace(nodeSnap.ID), strings.TrimSpace(s.selfHostID()))
	name := cmp.Or(strings.TrimSpace(nodeSnap.Name), strings.TrimSpace(s.localDeviceDisplayName()), hostID)
	return hostSettingsResponse{
		HostID:              hostID,
		Name:                name,
		OS:                  runtime.GOOS,
		Arch:                runtime.GOARCH,
		Version:             protocol.AppVersion,
		Commit:              protocol.BuildCommit,
		InstallKind:         strings.TrimSpace(updSt.InstallKind),
		IsSelf:              !forwarded,
		CanResetDesktopMode: DesktopResetFunc != nil && !forwarded,
		Node:                nodeSnap,
		Desktop:             s.hub.DesktopSharingSnapshot(),
		Intranet:            settingsIntranetDTO{AllowPeerAccess: s.peerIntranetAllowed()},
		LocalEmbedPrefs: hostLocalEmbedPrefsDTO{
			IdleTimeoutSec: hostEmbed.IdleTimeoutSec,
			MirrorURL:      hostEmbed.MirrorURL,
		},
		LocalAsrPrefs: hostLocalASRPrefsDTO{
			IdleTimeoutSec: hostAsr.IdleTimeoutSec,
			MirrorURL:      hostAsr.MirrorURL,
		},
		LocalAsr:   hostAsr,
		LocalEmbed: hostEmbed,
	}
}

func canPrincipalReadPeerSettings(p authPrincipal) bool {
	if canPrincipalProxyPeer(p) {
		return true
	}
	if isBotPrincipal(p) && p.TaskID == "" {
		role := strings.ToLower(strings.TrimSpace(p.Role))
		return role != "computer_use" && role != "watch_probe"
	}
	return false
}

func (s *HTTPServer) handleGetHostSettings(w http.ResponseWriter, r *http.Request) {
	if rawPeerID := s.extractTargetPeerID(r); !s.isSelfPeerTarget(rawPeerID) && canPrincipalReadPeerSettings(authPrincipalFromRequest(r)) {
		if isPeerForwardedRequest(r) {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": "peer forwarding loop prevented", "code": "peer_forward_loop"})
			return
		}
		cleanPeerID := normalizePeerTargetID(rawPeerID)
		var resp hostSettingsResponse
		if err := s.callPeerJSON(r.Context(), cleanPeerID, http.MethodGet, "/api/host/settings", nil, &resp); err != nil {
			writePeerProxyError(w, err)
			return
		}
		writeJSON(w, http.StatusOK, resp)
		return
	}
	if s.tryProxyPeerRequest(w, r, PeerProxyOptions{}) {
		return
	}
	if s.hub == nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]any{"error": "hub unavailable"})
		return
	}
	writeJSON(w, http.StatusOK, s.buildHostSettingsResponse(r))
}

func (s *HTTPServer) handlePatchHostSettings(w http.ResponseWriter, r *http.Request) {
	p := authPrincipalFromRequest(r)
	if isBotPrincipal(p) {
		writeJSON(w, http.StatusForbidden, map[string]any{
			"error": "bot tokens cannot directly modify host settings; propose changes via send_card(kind=\"settings\", scope=\"host\", targetHost=...) so the user can review and confirm",
			"code":  "settings_card_required",
		})
		return
	}
	if !canPrincipalProxyPeer(p) {
		writeJSON(w, http.StatusForbidden, map[string]any{
			"error": "updating host settings requires admin privileges",
			"code":  "device_gate_admin_required",
		})
		return
	}
	if s.tryProxyPeerRequest(w, r, PeerProxyOptions{}) {
		return
	}
	if s.hub == nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]any{"error": "hub unavailable"})
		return
	}
	var body hostSettingsPatch
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<18)).Decode(&body); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid json body"})
		return
	}
	if body.Node != nil {
		if body.Node.Name != nil && len(strings.TrimSpace(*body.Node.Name)) > 64 {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": "device name must be at most 64 characters"})
			return
		}
		if body.Node.PriorityTier != nil {
			if _, err := protocol.NormalizePriorityTier(*body.Node.PriorityTier); err != nil {
				writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
				return
			}
		}
		if body.Node.PriorityWeight != nil {
			if err := protocol.ValidatePriorityWeight(*body.Node.PriorityWeight); err != nil {
				writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
				return
			}
		}
		if body.Node.Permissions != nil {
			if _, err := node.ValidatePermissionsList(*body.Node.Permissions); err != nil {
				writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
				return
			}
		}
		if body.Node.MaxPermissionMode != nil {
			if _, err := config.NormalizePermissionMode(*body.Node.MaxPermissionMode); err != nil {
				writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
				return
			}
		}
	}

	var hostEmbedPatch *hub.HostLocalEmbedConfigPatch
	if body.LocalEmbed != nil {
		cp := *body.LocalEmbed
		hostEmbedPatch = &cp
	}
	if body.LocalEmbedPrefs != nil && (body.LocalEmbedPrefs.IdleTimeoutSec != nil || body.LocalEmbedPrefs.MirrorURL != nil) {
		if hostEmbedPatch == nil {
			hostEmbedPatch = &hub.HostLocalEmbedConfigPatch{}
		}
		if hostEmbedPatch.IdleTimeoutSec == nil {
			hostEmbedPatch.IdleTimeoutSec = body.LocalEmbedPrefs.IdleTimeoutSec
		}
		if hostEmbedPatch.MirrorURL == nil {
			hostEmbedPatch.MirrorURL = body.LocalEmbedPrefs.MirrorURL
		}
	}
	if hostEmbedPatch != nil {
		if hostEmbedPatch.MirrorURL != nil {
			if err := validateLocalEmbedMirrorURL(*hostEmbedPatch.MirrorURL); err != nil {
				writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
				return
			}
		}
		if err := s.hub.ValidateHostLocalEmbedPatch(*hostEmbedPatch); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
			return
		}
	}

	var hostAsrPatch *hub.HostLocalASRConfigPatch
	if body.LocalAsr != nil {
		cp := *body.LocalAsr
		hostAsrPatch = &cp
	}
	if body.LocalAsrPrefs != nil && (body.LocalAsrPrefs.IdleTimeoutSec != nil || body.LocalAsrPrefs.MirrorURL != nil) {
		if hostAsrPatch == nil {
			hostAsrPatch = &hub.HostLocalASRConfigPatch{}
		}
		if hostAsrPatch.IdleTimeoutSec == nil {
			hostAsrPatch.IdleTimeoutSec = body.LocalAsrPrefs.IdleTimeoutSec
		}
		if hostAsrPatch.MirrorURL == nil {
			hostAsrPatch.MirrorURL = body.LocalAsrPrefs.MirrorURL
		}
	}
	if hostAsrPatch != nil {
		if hostAsrPatch.MirrorURL != nil {
			if err := validateLocalEmbedMirrorURL(*hostAsrPatch.MirrorURL); err != nil {
				writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
				return
			}
		}
		if err := s.hub.ValidateHostLocalASRPatch(*hostAsrPatch); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
			return
		}
	}

	if body.Node != nil {
		if body.Node.Name != nil {
			if err := s.hub.SetNodeName(*body.Node.Name); err != nil {
				writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
				return
			}
		}
		if body.Node.PriorityTier != nil || body.Node.PriorityWeight != nil {
			if err := s.hub.SetNodePriority(body.Node.PriorityTier, body.Node.PriorityWeight); err != nil {
				writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
				return
			}
		}
		if body.Node.Permissions != nil {
			if err := s.hub.SetNodePermissions(*body.Node.Permissions); err != nil {
				writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
				return
			}
		}
		if body.Node.MaxPermissionMode != nil {
			if err := s.hub.SetNodeMaxPermissionMode(*body.Node.MaxPermissionMode); err != nil {
				writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
				return
			}
		}
	}
	if body.Desktop != nil {
		if _, err := s.hub.SetDesktopSharing(body.Desktop.AllowPeerView, body.Desktop.AllowPeerControl); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
			return
		}
	}
	if body.Intranet != nil {
		snap, err := s.hub.SetIntranetAllowPeerAccess(body.Intranet.AllowPeerAccess)
		if err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
			return
		}
		if !snap.AllowPeerAccess && s.intranetMesh != nil {
			s.intranetMesh.DisconnectAllPeers()
		}
	}
	if hostEmbedPatch != nil {
		if err := s.hub.SetHostLocalEmbedConfig(*hostEmbedPatch); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
			return
		}
	}
	if hostAsrPatch != nil {
		if err := s.hub.SetHostLocalASRConfig(*hostAsrPatch); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
			return
		}
	}
	if body.Node != nil || body.Intranet != nil || hostAsrPatch != nil || hostEmbedPatch != nil {
		s.invalidateSettingsTopoCache()
	}
	if body.Desktop != nil {
		s.invalidatePeerDesktopStateCache("")
	}
	if body.Intranet != nil {
		s.invalidateIntranetServicesCache()
	}
	s.invalidateBootstrapSubCache("settings")
	_ = s.hub.FlushConfigPersistNoSync()
	s.wakeFleetHeartbeat()
	if body.Node != nil || hostAsrPatch != nil || hostEmbedPatch != nil {
		s.hub.BroadcastEvent("settings_changed", "", map[string]any{"section": "node"})
		s.hub.BroadcastEvent("cluster_status", "", map[string]any{"selfHostId": s.selfHostID()})
	}
	writeJSON(w, http.StatusOK, s.buildHostSettingsResponse(r))
}
