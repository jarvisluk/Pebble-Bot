package channel

import (
	"bot-hub/internal/config"
	"bot-hub/internal/desktop"
	"bot-hub/internal/hub"
	"github.com/jarvisluk/pebble-kit/mesh"
	"bot-hub/internal/node"
	"bot-hub/internal/project"
	"bot-hub/internal/state"
	"bot-hub/internal/tunnel"
	"bot-hub/internal/vault"
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"fmt"
	"net/http"
	"path"
	"strings"
)

type principalKind uint8

const (
	principalAdmin principalKind = iota
	principalDevice
	principalScoped
	principalExternalAgent
)

type authPrincipal struct {
	Kind                                    principalKind
	TokenID, NodeID                         string
	Scopes                                  []string
	BotID, TaskID, TaskKind, DeviceID, Role string
	CanApprove, CanManageBots, IsChief      bool
	AllowedProjects                         []string
}

func (p authPrincipal) canAccessProject(projectID string) bool {
	if p.Kind != principalScoped {
		return true
	}
	return config.AllowedProjectsPermit(p.AllowedProjects, projectID)
}

func isBotPrincipal(p authPrincipal) bool {
	return p.Kind == principalScoped || p.IsChief
}

const authPrincipalKey ctxKey = 2

var (
	adminPrincipalVal any = authPrincipal{Kind: principalAdmin}
	chiefPrincipalVal any = authPrincipal{Kind: principalAdmin, IsChief: true}
)

func withAuthPrincipal(ctx context.Context, p authPrincipal) context.Context {
	if p.Kind == principalAdmin && p.TokenID == "" && p.NodeID == "" && len(p.Scopes) == 0 && p.BotID == "" && p.TaskID == "" && p.TaskKind == "" && p.DeviceID == "" && p.Role == "" && !p.CanApprove && !p.CanManageBots && len(p.AllowedProjects) == 0 {
		if p.IsChief {
			return context.WithValue(ctx, authPrincipalKey, chiefPrincipalVal)
		}
		return context.WithValue(ctx, authPrincipalKey, adminPrincipalVal)
	}
	return context.WithValue(ctx, authPrincipalKey, p)
}
func authPrincipalFromRequest(r *http.Request) authPrincipal {
	if r == nil {
		return authPrincipal{Kind: principalAdmin}
	}
	if p, ok := r.Context().Value(authPrincipalKey).(authPrincipal); ok {
		return p
	}
	return authPrincipal{Kind: principalAdmin}
}
func constantTimeStringEqual(a, b string) bool {
	if len(a) != len(b) {
		return false
	}
	var diff byte
	for i := 0; i < len(a); i++ {
		diff |= a[i] ^ b[i]
	}
	return subtle.ConstantTimeByteEq(diff, 0) == 1
}

func extractBearerOrCookieToken(r *http.Request) string {
	var authHdr string
	if vals := r.Header["Authorization"]; len(vals) > 0 {
		authHdr = vals[0]
	}
	got := strings.TrimSpace(strings.TrimPrefix(authHdr, "Bearer "))
	if got == "" && len(r.Header["Cookie"]) > 0 {
		if c, err := r.Cookie(authCookie); err == nil {
			got = c.Value
		}
	}
	return got
}
type deviceTokenEntry struct {
	tokenID  string
	nodeID   string
	scopes   []string
	allowAll bool
	rawToken string
}

const (
	ErrCodeAuthRevoked       = "auth_revoked"
	ErrCodePeerTokenMismatch = "peer_token_mismatch"
	ErrCodeTunnelTransient   = "tunnel_transient"

	HeaderPebbleErrorCode  = "X-Pebble-Error-Code"
	HeaderPebblePeerID     = "X-Pebble-Peer-Id"
	HeaderPebbleTargetPeer = "X-Pebble-Target-Peer"
	HeaderIdempotencyKey   = "Idempotency-Key"
)

type authTokenIndex struct {
	apiToken      string
	hasAuth       bool
	byHash        map[[32]byte]deviceTokenEntry
	revokedByHash map[[32]byte]struct{}
	trustedPeers  map[mesh.PeerID]struct{}
}

func scopesAllowAll(scopes []string) bool {
	if len(scopes) == 0 {
		return true
	}
	for _, raw := range scopes {
		switch strings.ToLower(strings.TrimSpace(raw)) {
		case "*", "all", "api", "hub":
			return true
		}
	}
	return false
}

// rebuildAuthTokenIndexLocked constructs an immutable authTokenIndex from s.cfg
// and publishes it atomically. Caller must hold s.cfgMu.Lock() (or be in NewHTTPServer).
func (s *HTTPServer) rebuildAuthTokenIndexLocked() *authTokenIndex {
	byHash := make(map[[32]byte]deviceTokenEntry, len(s.cfg.DeviceTokens))
	revokedByHash := make(map[[32]byte]struct{})
	trustedPeers := make(map[mesh.PeerID]struct{}, len(s.cfg.DeviceTokens))
	for _, dt := range s.cfg.DeviceTokens {
		sum, ok := deviceTokenHashKey(dt)
		if dt.Revoked {
			if ok {
				revokedByHash[sum] = struct{}{}
			}
			continue
		}
		if rawPeer := strings.TrimSpace(dt.PeerID); rawPeer != "" {
			if pid, err := mesh.ParsePeerID(rawPeer); err == nil && !pid.IsZero() {
				trustedPeers[pid] = struct{}{}
			}
		}
		if !ok {
			continue
		}
		tokID := strings.TrimSpace(dt.ID)
		if tokID == "" {
			tokID = "dt_" + hex.EncodeToString(sum[:8])
		}
		scopesCopy := append([]string(nil), dt.Scopes...)
		byHash[sum] = deviceTokenEntry{
			tokenID:  tokID,
			nodeID:   strings.TrimSpace(dt.NodeID),
			scopes:   scopesCopy,
			allowAll: scopesAllowAll(scopesCopy),
			rawToken: dt.Token,
		}
	}
	idx := &authTokenIndex{
		apiToken:      s.cfg.APIToken,
		hasAuth:       s.cfg.APIToken != "" || len(s.cfg.DeviceTokens) > 0,
		byHash:        byHash,
		revokedByHash: revokedByHash,
		trustedPeers:  trustedPeers,
	}
	s.authIdx.Store(idx)
	return idx
}

func deviceTokenHashKey(dt config.DeviceTokenConfig) ([32]byte, bool) {
	var sum [32]byte
	if dt.Token != "" {
		return sha256.Sum256([]byte(dt.Token)), true
	}
	if hashSpec := strings.ToLower(strings.TrimPrefix(strings.TrimSpace(dt.TokenHash), "sha256:")); len(hashSpec) == 64 {
		if n, err := hex.Decode(sum[:], []byte(hashSpec)); err == nil && n == 32 {
			return sum, true
		}
	}
	return sum, false
}

func makeDeviceTokenEntry(dt config.DeviceTokenConfig, sum [32]byte) deviceTokenEntry {
	tokID := strings.TrimSpace(dt.ID)
	if tokID == "" {
		tokID = "dt_" + hex.EncodeToString(sum[:8])
	}
	scopesCopy := append([]string(nil), dt.Scopes...)
	return deviceTokenEntry{
		tokenID:  tokID,
		nodeID:   strings.TrimSpace(dt.NodeID),
		scopes:   scopesCopy,
		allowAll: scopesAllowAll(scopesCopy),
		rawToken: dt.Token,
	}
}

// syncAuthDeviceTokensFromHub refreshes HTTPServer's in-memory DeviceTokens and
// lock-free auth index from Hub's merged config (used after portable peer sync
// adopts peer-minted hashed device tokens or revocation tombstones, or after
// local mint/revoke via Hub's single write source). Monotonic generation guards
// against out-of-order stale snapshots overwriting newer auth state.
func (s *HTTPServer) syncAuthDeviceTokensFromHub() {
	if s == nil || s.hub == nil {
		return
	}
	snap, gen := s.hub.DeviceTokensSnapshotWithGen()
	s.cfgMu.Lock()
	if gen > s.deviceTokensGen {
		s.deviceTokensGen = gen
		if !config.DeviceTokensEqual(s.cfg.DeviceTokens, snap) {
			s.cfg.DeviceTokens = snap
			s.dynamicTokens.Range(func(k, _ any) bool {
				s.dynamicTokens.Delete(k)
				return true
			})
			s.dynamicRevokedTokens.Range(func(k, _ any) bool {
				s.dynamicRevokedTokens.Delete(k)
				return true
			})
			s.dynamicTrustedPeers.Range(func(k, _ any) bool {
				s.dynamicTrustedPeers.Delete(k)
				return true
			})
			s.hasDynamicTokens.Store(false)
			s.rebuildAuthTokenIndexLocked()
		}
	}
	s.cfgMu.Unlock()
}

func (s *HTTPServer) loadAuthTokenIndex() *authTokenIndex {
	if idx := s.authIdx.Load(); idx != nil {
		return idx
	}
	s.cfgMu.Lock()
	defer s.cfgMu.Unlock()
	if idx := s.authIdx.Load(); idx != nil {
		return idx
	}
	return s.rebuildAuthTokenIndexLocked()
}

func sha256StringZeroAlloc(s string) [32]byte {
	if len(s) <= 128 {
		var buf [128]byte
		n := copy(buf[:], s)
		return sha256.Sum256(buf[:n])
	}
	return sha256.Sum256([]byte(s))
}

type authDenial struct {
	status    int
	code      string
	reason    string
	peerID    string
	retryable bool
}

func (s *HTTPServer) selfPeerID() string {
	if s != nil && s.hub != nil {
		if mn := s.hub.MeshNode(); mn != nil {
			if pid := mn.PeerID(); !pid.IsZero() {
				return pid.String()
			}
		}
	}
	return ""
}

func peerIDMatchesTarget(selfPeer, targetPeer string) bool {
	selfPeer = strings.ToLower(strings.TrimSpace(selfPeer))
	targetPeer = strings.ToLower(strings.TrimSpace(targetPeer))
	if selfPeer == "" || targetPeer == "" {
		return true
	}
	if selfPeer == targetPeer {
		return true
	}
	if len(targetPeer) >= 8 && strings.HasPrefix(selfPeer, targetPeer) {
		return true
	}
	if len(selfPeer) >= 8 && strings.HasPrefix(targetPeer, selfPeer) {
		return true
	}
	return false
}

func (s *HTTPServer) isRevokedDeviceTokenHash(idx *authTokenIndex, sum [32]byte) bool {
	if idx != nil {
		if _, ok := idx.revokedByHash[sum]; ok {
			return true
		}
	}
	if s.hasDynamicTokens.Load() {
		if _, ok := s.dynamicRevokedTokens.Load(sum); ok {
			return true
		}
	}
	return false
}

func writeForbidden(w http.ResponseWriter, code, reason string) {
	if code == "" {
		code = "forbidden"
	}
	if reason == "" {
		reason = "permission denied"
	}
	writeJSON(w, http.StatusForbidden, map[string]any{
		"error":   reason,
		"code":    code,
		"reason":  reason,
		"message": reason,
	})
}

func (s *HTTPServer) isTrustedDirectLoopbackRequest(r *http.Request) bool {
	if s == nil || r == nil || !isLoopbackHost(s.cfg.Host) {
		return false
	}
	if viaTailcat(r) || viaTailscale(r) || tunnel.ViaTunnel(r) || isPeerForwardedRequest(r) {
		return false
	}
	if !isLoopbackDirectRequest(r) || strings.TrimSpace(r.Header.Get("X-Real-IP")) != "" {
		return false
	}
	if !isLoopbackRequestHost(r.Host) {
		return false
	}
	if origins := r.Header["Origin"]; len(origins) > 0 && origins[0] != "" {
		if !originHostMatches(origins[0], r.Host) {
			return false
		}
	}
	if strings.EqualFold(strings.TrimSpace(r.Header.Get("Sec-Fetch-Site")), "cross-site") {
		return false
	}
	return true
}

func (s *HTTPServer) authenticateRequest(r *http.Request, tunneled bool) (authPrincipal, int, bool) {
	p, d, ok := s.authenticateRequestDetailed(r, tunneled)
	if !ok {
		return authPrincipal{}, d.status, false
	}
	return p, 0, true
}

func (s *HTTPServer) authenticateRequestDetailed(r *http.Request, tunneled bool) (authPrincipal, authDenial, bool) {
	got := extractBearerOrCookieToken(r)
	idx := s.loadAuthTokenIndex()
	hasAuth := idx.hasAuth
	if got != "" {
		if idx.apiToken != "" && constantTimeStringEqual(got, idx.apiToken) {
			return authPrincipal{Kind: principalAdmin}, authDenial{}, true
		}
		if strings.HasPrefix(got, hub.ScopedTokenPrefix) {
			if s.hub != nil {
				if claims, ok := s.hub.LookupScopedToken(got); ok {
					if claims.IsChief {
						return authPrincipal{
							Kind:          principalAdmin,
							BotID:         claims.BotID,
							IsChief:       true,
							CanApprove:    claims.CanApprove,
							CanManageBots: true,
						}, authDenial{}, true
					}
					p := authPrincipal{Kind: principalScoped, BotID: claims.BotID, TaskID: claims.TaskID, TaskKind: claims.TaskKind, DeviceID: claims.DeviceID, Role: claims.Role, CanApprove: claims.CanApprove, CanManageBots: claims.CanManageBots, AllowedProjects: config.CloneAllowedProjects(claims.AllowedProjects)}
					if !scopedTokenAllowsRequestForHost(p, r.Method, r.URL.Path, s.selfHostID()) {
						if targetBotID, ok := isBotCreateRippleRoute(r.Method, cleanAPIPath(r.URL.Path)); !ok || !s.isCrossBotRippleStarter(p, targetBotID) {
							return authPrincipal{}, authDenial{
								status: http.StatusForbidden,
								code:   "scoped_forbidden",
								reason: scopedTokenDenialReasonForHost(p, r.Method, r.URL.Path, s.selfHostID()),
							}, false
						}
					}
					return p, authDenial{}, true
				}
			}
			return authPrincipal{}, authDenial{
				status: http.StatusUnauthorized,
				code:   "invalid_scoped_token",
				reason: "invalid, expired, or revoked bot-scoped token (pbl_s_...)",
			}, false
		}
		if strings.HasPrefix(got, vault.ExternalAgentTokenPrefix) {
			if s.hub != nil {
				if svc, vErr := s.hub.EnsureVault(); vErr == nil && svc.VerifyExternalAgentToken(got) {
					if !externalAgentTokenAllowsRequest(r.Method, r.URL.Path) {
						return authPrincipal{}, authDenial{
							status: http.StatusForbidden,
							code:   "external_agent_forbidden",
							reason: fmt.Sprintf("external agent token is restricted to vault checkout, OTP, passkey assertion, secret revocation, and health endpoints (denied %s %s)", r.Method, cleanAPIPath(r.URL.Path)),
						}, false
					}
					return authPrincipal{Kind: principalExternalAgent, Role: "external_agent"}, authDenial{}, true
				}
			}
			return authPrincipal{}, authDenial{
				status: http.StatusUnauthorized,
				code:   "invalid_external_agent_token",
				reason: "invalid or disabled external agent token",
			}, false
		}
		if len(idx.byHash) > 0 || s.hasDynamicTokens.Load() {
			sum := sha256StringZeroAlloc(got)
			entry, ok := idx.byHash[sum]
			if !ok && s.hasDynamicTokens.Load() {
				if v, loaded := s.dynamicTokens.Load(sum); loaded {
					entry, ok = v.(deviceTokenEntry)
				}
			}
			if ok {
				if entry.rawToken != "" && !constantTimeStringEqual(got, entry.rawToken) {
					return authPrincipal{}, authDenial{
						status:    http.StatusUnauthorized,
						code:      ErrCodeAuthRevoked,
						reason:    "invalid or revoked authentication token",
						peerID:    s.selfPeerID(),
						retryable: false,
					}, false
				}
				if !entry.allowAll && !deviceTokenAllowsRequest(entry.scopes, r.Method, r.URL.Path) {
					return authPrincipal{}, authDenial{
						status:    http.StatusUnauthorized,
						code:      "device_scope_denied",
						reason:    fmt.Sprintf("device token scopes [%s] do not allow %s %s", strings.Join(entry.scopes, ", "), r.Method, cleanAPIPath(r.URL.Path)),
						peerID:    s.selfPeerID(),
						retryable: false,
					}, false
				}
				return authPrincipal{Kind: principalDevice, TokenID: entry.tokenID, NodeID: entry.nodeID, Scopes: entry.scopes}, authDenial{}, true
			}
		}
		if hasAuth || tunneled {
			selfPeer := s.selfPeerID()
			sum := sha256StringZeroAlloc(got)
			if s.isRevokedDeviceTokenHash(idx, sum) {
				return authPrincipal{}, authDenial{
					status:    http.StatusUnauthorized,
					code:      ErrCodeAuthRevoked,
					reason:    "authentication token has been revoked",
					peerID:    selfPeer,
					retryable: false,
				}, false
			}
			if targetPeer := strings.TrimSpace(r.Header.Get(HeaderPebbleTargetPeer)); targetPeer != "" && selfPeer != "" && !peerIDMatchesTarget(selfPeer, targetPeer) {
				return authPrincipal{}, authDenial{
					status:    http.StatusUnauthorized,
					code:      ErrCodePeerTokenMismatch,
					reason:    "authentication token does not belong to this peer",
					peerID:    selfPeer,
					retryable: true,
				}, false
			}
			return authPrincipal{}, authDenial{
				status:    http.StatusUnauthorized,
				code:      ErrCodeAuthRevoked,
				reason:    "invalid or revoked authentication token",
				peerID:    selfPeer,
				retryable: false,
			}, false
		}
		return authPrincipal{Kind: principalAdmin}, authDenial{}, true
	}
	if hasAuth || tunneled {
		// When no local admin http.apiToken is configured and auth is only active
		// because paired/cluster-synced DeviceTokens exist, direct same-origin
		// loopback requests to a loopback-bound Hub remain authorized as local
		// admin so Mesh device-token sync never deadlocks the local desktop/CLI.
		// Tunneled, remote, proxied, non-loopback-Host, and cross-site requests
		// remain strictly fail-closed with 401.
		if !tunneled && idx.apiToken == "" && s.isTrustedDirectLoopbackRequest(r) {
			return authPrincipal{Kind: principalAdmin}, authDenial{}, true
		}
		return authPrincipal{}, authDenial{
			status:    http.StatusUnauthorized,
			code:      ErrCodeAuthRevoked,
			reason:    "missing authentication token; pass Authorization: Bearer <token> or sign in",
			peerID:    s.selfPeerID(),
			retryable: false,
		}, false
	}
	return authPrincipal{Kind: principalAdmin}, authDenial{}, true
}
func (s *HTTPServer) authorized(r *http.Request) bool {
	_, _, ok := s.authenticateRequest(r, true)
	return ok
}
func (s *HTTPServer) nodeAuthForRequest(r *http.Request) node.NodeAuth {
	p := authPrincipalFromRequest(r)
	if p.Kind != principalDevice || p.TokenID == "" {
		return node.NodeAuth{}
	}
	s.cfgMu.RLock()
	forbidden := make(map[string]bool, len(s.cfg.DeviceTokens)*2)
	for _, dt := range s.cfg.DeviceTokens {
		id := strings.TrimSpace(dt.ID)
		if id != "" && id != p.TokenID {
			forbidden[id] = true
		}
		if nid := strings.TrimSpace(dt.NodeID); nid != "" && id != p.TokenID && nid != p.NodeID {
			forbidden[nid] = true
		}
	}
	s.cfgMu.RUnlock()
	return node.NodeAuth{TokenID: p.TokenID, AllowedNodeID: p.NodeID, ForbiddenNodeIDs: forbidden}
}
func (p authPrincipal) isRestrictedDeviceToken() bool {
	if p.Kind != principalDevice || len(p.Scopes) == 0 {
		return false
	}
	for _, raw := range p.Scopes {
		switch strings.ToLower(strings.TrimSpace(raw)) {
		case "*", "all", "api", "hub":
			return false
		}
	}
	return true
}
func (s *HTTPServer) isBotPrivateForPrincipal(botID string, p authPrincipal) bool {
	if s.hub == nil || strings.TrimSpace(botID) == "" {
		return false
	}
	switch p.Kind {
	case principalScoped:
		return s.hub.IsPrivateFor(botID, p.BotID)
	case principalDevice:
		if !p.isRestrictedDeviceToken() {
			return false
		}
		b, ok := s.hub.GetBot(botID)
		return ok && b.PrivateSessions
	default:
		return false
	}
}
func ensureCoordinatorScoped(w http.ResponseWriter, r *http.Request, action string) bool {
	if p := authPrincipalFromRequest(r); p.Kind == principalScoped && p.TaskID != "" {
		writeForbidden(w, "coordinator_only", action+" is restricted to the coordinator session; sub-task tokens cannot perform this action")
		return false
	}
	return true
}
func isBotCreateRippleRoute(method, cp string) (string, bool) {
	if method != http.MethodPost {
		return "", false
	}
	if botID, rest, ok := splitBotRoute(cp); ok && len(rest) == 1 && rest[0] == "ripples" {
		return botID, true
	}
	return "", false
}
func (s *HTTPServer) isCrossBotRippleStarter(p authPrincipal, targetBotID string) bool {
	if p.Kind != principalScoped || p.TaskID == "" || s == nil || s.hub == nil {
		return false
	}
	role := strings.ToLower(strings.TrimSpace(p.Role))
	if role == "computer_use" || role == "watch_probe" {
		return false
	}
	if p.BotID == "" || targetBotID == "" || targetBotID != p.BotID {
		return false
	}
	return s.hub.TaskCanStartRipple(p.TaskID, p.BotID)
}
func (s *HTTPServer) effectiveCallerBotID(r *http.Request, supplied string) string {
	p := authPrincipalFromRequest(r)
	if p.Kind == principalScoped && p.BotID != "" {
		return p.BotID
	}
	if s := strings.TrimSpace(supplied); s != "" {
		return s
	}
	if p.IsChief && p.BotID != "" {
		return p.BotID
	}
	return ""
}
func cleanAPIPath(reqPath string) string {
	n := len(reqPath)
	if n == 0 {
		return "/"
	}
	if reqPath[0] == '/' {
		if n == 1 {
			return "/"
		}
		if reqPath[n-1] != '/' {
			clean := true
			for i := 0; i < n-1; i++ {
				if reqPath[i] == '/' && (reqPath[i+1] == '/' || reqPath[i+1] == '.') {
					clean = false
					break
				}
			}
			if clean {
				return reqPath
			}
		}
	}
	cleaned := path.Clean(reqPath)
	zzSet(!strings.HasPrefix(cleaned, "/"), &cleaned, "/"+cleaned)
	return cleaned
}
func isSingleSegment(s string) bool {
	return s != "" && !strings.Contains(s, "/") && s != "." && s != ".."
}
func isNodeAgentRoute(method, reqPath string) bool {
	p := cleanAPIPath(reqPath)
	switch p {
	case "/api/nodes/ws", "/api/nodes/desktop/v2/video/ws":
		return method == http.MethodGet
	case "/api/nodes/poll", "/api/nodes/result", "/api/nodes/heartbeat":
		return method == http.MethodPost
	default:
		return false
	}
}
func isGitSmartHTTPRoute(method, reqPath string) bool {
	projectID, subPath, ok := project.ParseSmartHTTPRoute("/api/git/", cleanAPIPath(reqPath))
	if !ok || project.ValidateProjectID(projectID) != nil {
		return false
	}
	switch subPath {
	case "info/refs":
		return method == http.MethodGet
	case "git-upload-pack", "git-receive-pack":
		return method == http.MethodPost
	default:
		return false
	}
}
func splitTwoSegments(s string) (first, second string, count int) {
	if s == "" {
		return "", "", 0
	}
	idx := strings.IndexByte(s, '/')
	if idx < 0 {
		return s, "", 1
	}
	first = s[:idx]
	rest := s[idx+1:]
	if strings.IndexByte(rest, '/') >= 0 {
		return "", "", 3
	}
	return first, rest, 2
}

func isScopedProjectRoute(method, reqPath string) bool {
	p := cleanAPIPath(reqPath)
	if p == "/api/projects" || p == "/api/project-context" {
		return method == http.MethodGet
	}
	if !strings.HasPrefix(p, "/api/projects/") {
		return false
	}
	seg0, seg1, n := splitTwoSegments(p[len("/api/projects/"):])
	if n == 1 && isSingleSegment(seg0) {
		return method == http.MethodGet
	}
	if n == 2 && isSingleSegment(seg0) {
		switch seg1 {
		case "status", "log", "diff", "context":
			return method == http.MethodGet
		case "sync":
			return method == http.MethodPost
		}
	}
	return false
}
func isCoordinatorProjectRegisterRoute(method, reqPath string) bool {
	p := cleanAPIPath(reqPath)
	if p == "/api/projects" {
		return method == http.MethodPost
	}
	if !strings.HasPrefix(p, "/api/projects/") {
		return false
	}
	if seg0, seg1, n := splitTwoSegments(p[len("/api/projects/"):]); n == 2 && isSingleSegment(seg0) && seg1 == "attach" {
		return method == http.MethodPost
	}
	return false
}
func nodeCallTargetFromPath(method, reqPath string) (string, bool) {
	if method != http.MethodPost {
		return "", false
	}
	p := cleanAPIPath(reqPath)
	const prefix = "/api/nodes/"
	const suffix = "/call"
	if !strings.HasPrefix(p, prefix) || !strings.HasSuffix(p, suffix) {
		return "", false
	}
	nodeID := strings.TrimSuffix(strings.TrimPrefix(p, prefix), suffix)
	if !isSingleSegment(nodeID) {
		return "", false
	}
	return nodeID, true
}
func isNodeCallRoute(method, reqPath string) bool {
	_, ok := nodeCallTargetFromPath(method, reqPath)
	return ok
}
func allowedComputerUseNodeAndSlot(deviceID, selfHostID string) (string, string) {
	raw := strings.TrimSpace(deviceID)
	if raw == "" {
		return "", ""
	}
	spec := desktop.ParseTarget(raw)
	if spec.IsLocalFor(selfHostID) {
		return "", ""
	}
	var targetID string
	switch spec.Kind {
	case desktop.TargetKindNode:
		targetID = strings.TrimSpace(spec.NodeID)
	case desktop.TargetKindHost:
		targetID = strings.TrimSpace(spec.HostID)
	default:
		return "", ""
	}
	if targetID == "" || targetID == "_default" {
		return "", ""
	}
	if selfHost := strings.TrimSpace(selfHostID); selfHost != "" && strings.EqualFold(targetID, selfHost) {
		return "", ""
	}
	return targetID, strings.TrimSpace(spec.VirtualSlot)
}
func matchComputerUseNodeTarget(deviceID, targetNode, selfHostID string) (allowedNode, allowedSlot string, matched bool) {
	allowedNode, allowedSlot = allowedComputerUseNodeAndSlot(deviceID, selfHostID)
	if allowedNode == "" {
		return "", "", false
	}
	rawTarget := strings.TrimSpace(targetNode)
	if rawTarget == "" || rawTarget == "_default" {
		return allowedNode, allowedSlot, true
	}
	reqNode, reqSlot := allowedComputerUseNodeAndSlot(rawTarget, selfHostID)
	if reqNode == "" || reqNode != allowedNode {
		return allowedNode, allowedSlot, false
	}
	if reqSlot != "" && reqSlot != allowedSlot {
		return allowedNode, allowedSlot, false
	}
	return allowedNode, allowedSlot, true
}
func (s *HTTPServer) enforceComputerUseDeviceNodeID(p authPrincipal, rawNodeID string) (string, bool) {
	allowedNode, allowedSlot := allowedComputerUseNodeAndSlot(p.DeviceID, s.selfHostID())
	reqNodeRaw := strings.TrimSpace(rawNodeID)
	if reqNodeRaw == "" || reqNodeRaw == "_default" {
		return allowedNode, true
	}
	reqNode, reqSlot := allowedComputerUseNodeAndSlot(reqNodeRaw, s.selfHostID())
	if reqNode != allowedNode || (reqSlot != "" && reqSlot != allowedSlot) {
		return "", false
	}
	return reqNode, true
}
func splitBotRoute(reqPath string) (botID string, rest []string, ok bool) {
	p := cleanAPIPath(reqPath)
	const prefix = "/api/bots/"
	if !strings.HasPrefix(p, prefix) {
		return "", nil, false
	}
	parts := strings.Split(strings.TrimPrefix(p, prefix), "/")
	if len(parts) == 0 || !isSingleSegment(parts[0]) {
		return "", nil, false
	}
	return parts[0], parts[1:], true
}
func isMCPRoute(method, reqPath string) bool {
	p := cleanAPIPath(reqPath)
	if p == "/api/bots" || p == "/api/devices" || p == "/api/intranet/services" {
		return method == http.MethodGet
	}
	if p == "/api/mcp/tool-event" {
		return method == http.MethodPost
	}
	if botID, rest, ok := splitBotRoute(p); ok {
		if strings.EqualFold(botID, "trash") {
			return false
		}
		switch len(rest) {
		case 0:
			return method == http.MethodGet
		case 1:
			switch rest[0] {
			case "messages", "commands", "mentions", "files", "attachments", "sessions", "history", "routines", "routine-runs", "preflight", "context-status", "compaction-blocks", "context-receipts":
				return method == http.MethodGet
			case "tasks", "ripples", "pinned-artifacts":
				return method == http.MethodGet || method == http.MethodPost
			case "outbound", "message", "stage", "cards", "vault-proposals", "rotate", "checkpoint", "secrets", "bootstrap":
				return method == http.MethodPost
			default:
				return false
			}
		case 2:
			switch rest[0] {
			case "collab":
				return method == http.MethodGet && isSingleSegment(rest[1])
			case "sessions":
				return method == http.MethodGet && isSingleSegment(rest[1])
			case "pinned-artifacts":
				return rest[1] == "unpin" && method == http.MethodPost
			case "files":
				switch rest[1] {
				case "content", "raw":
					return method == http.MethodGet
				case "ticket":
					return method == http.MethodPost
				default:
					return false
				}
			default:
				return false
			}
		case 3:
			if rest[0] == "attachments" && isSingleSegment(rest[1]) && rest[2] == "materialize" {
				return method == http.MethodPost
			}
			if rest[0] == "routines" && isSingleSegment(rest[1]) && rest[2] == "preflight" {
				return method == http.MethodGet
			}
			if rest[0] == "compaction-blocks" && isSingleSegment(rest[1]) && rest[2] == "expand" {
				return method == http.MethodPost
			}
			return false
		default:
			return false
		}
	}
	if strings.HasPrefix(p, "/api/tasks/") {
		parts := strings.Split(strings.TrimPrefix(p, "/api/tasks/"), "/")
		if len(parts) == 1 && isSingleSegment(parts[0]) {
			return method == http.MethodGet
		}
		if len(parts) == 2 && isSingleSegment(parts[0]) {
			switch parts[1] {
			case "events", "diff", "context-receipt":
				return method == http.MethodGet
			case "send", "cancel", "keep-waiting":
				return method == http.MethodPost
			default:
				return false
			}
		}
		return false
	}
	if p == "/api/ripples" || p == "/api/routines" || p == "/api/workloads" {
		return method == http.MethodGet
	}
	if p == "/api/workloads/claim" || p == "/api/workloads/heartbeat" || p == "/api/workloads/release" {
		return method == http.MethodPost
	}
	if strings.HasPrefix(p, "/api/ripples/") {
		parts := strings.Split(strings.TrimPrefix(p, "/api/ripples/"), "/")
		if len(parts) == 1 && isSingleSegment(parts[0]) {
			return method == http.MethodGet || method == http.MethodPatch
		}
		if len(parts) == 2 && isSingleSegment(parts[0]) {
			switch parts[1] {
			case "posts":
				return method == http.MethodGet || method == http.MethodPost
			case "members":
				return method == http.MethodPost
			default:
				return false
			}
		}
		if len(parts) == 4 && isSingleSegment(parts[0]) && parts[1] == "members" && isSingleSegment(parts[2]) {
			switch parts[3] {
			case "model", "land", "retire":
				return method == http.MethodPost
			case "diff":
				return method == http.MethodGet
			default:
				return false
			}
		}
		return false
	}
	if p == "/api/sessions" || p == "/api/history" || p == "/api/search/messages" {
		return method == http.MethodGet
	}
	if p == "/api/wakeups" {
		return method == http.MethodGet || method == http.MethodPost
	}
	if strings.HasPrefix(p, "/api/wakeups/") {
		parts := strings.Split(strings.TrimPrefix(p, "/api/wakeups/"), "/")
		if len(parts) == 1 && isSingleSegment(parts[0]) {
			return method == http.MethodDelete
		}
		if len(parts) == 2 && isSingleSegment(parts[0]) && parts[1] == "fire" {
			return method == http.MethodPost
		}
		return false
	}
	if strings.HasPrefix(p, "/api/sessions/") {
		seg := strings.TrimPrefix(p, "/api/sessions/")
		return method == http.MethodGet && isSingleSegment(seg)
	}
	if p == "/api/memory" {
		return method == http.MethodGet || method == http.MethodPost
	}
	if p == "/api/memory/index" {
		return method == http.MethodGet || method == http.MethodPut
	}
	if p == "/api/memory/status" {
		return method == http.MethodGet
	}
	if strings.HasPrefix(p, "/api/memory/") {
		seg := strings.TrimPrefix(p, "/api/memory/")
		if !isSingleSegment(seg) {
			return false
		}
		switch seg {
		case "local-embed", "dream", "reindex", "import":
			return false
		}
		return method == http.MethodGet || method == http.MethodPatch || method == http.MethodDelete
	}
	if strings.HasPrefix(p, "/api/media/") {
		parts := strings.Split(strings.TrimPrefix(p, "/api/media/"), "/")
		if len(parts) == 1 && isSingleSegment(parts[0]) {
			return method == http.MethodGet
		}
		if len(parts) == 2 && isSingleSegment(parts[0]) && parts[1] == "ticket" {
			return method == http.MethodPost
		}
		return false
	}
	if strings.HasPrefix(p, "/api/secrets/") {
		seg := strings.TrimPrefix(p, "/api/secrets/")
		return method == http.MethodDelete && isSingleSegment(seg)
	}
	if p == "/api/vault/items" && method == http.MethodGet {
		return true
	}
	return (p == "/api/vault/checkout" || p == "/api/vault/passkey/assert" || p == "/api/vault/otp") && method == http.MethodPost
}
func externalAgentTokenAllowsRequest(method, reqPath string) bool {
	cp := cleanAPIPath(reqPath)
	switch cp {
	case "/api/vault/items", "/api/health":
		return method == http.MethodGet
	case "/api/vault/checkout", "/api/vault/passkey/assert", "/api/vault/otp":
		return method == http.MethodPost
	}
	if strings.HasPrefix(cp, "/api/secrets/") && method == http.MethodDelete {
		seg := strings.TrimPrefix(cp, "/api/secrets/")
		return isSingleSegment(seg)
	}
	return false
}
func isNodeBundleRoute(method, reqPath string) bool {
	if method != http.MethodGet {
		return false
	}
	cp := cleanAPIPath(reqPath)
	return cp == "/api/update/self-bundle" || cp == "/api/update/release-artifact"
}
func deviceTokenAllowsRequest(scopes []string, method, reqPath string) bool {
	if len(scopes) == 0 {
		return true
	}
	for _, raw := range scopes {
		sc := strings.ToLower(strings.TrimSpace(raw))
		switch sc {
		case "*", "all", "api", "hub":
			return true
		case "node", "nodes", "node:ws":
			if isNodeAgentRoute(method, reqPath) || isGitSmartHTTPRoute(method, reqPath) || isNodeBundleRoute(method, reqPath) {
				return true
			}
		case "node:agent", "agent":
			if isNodeAgentRoute(method, reqPath) || isGitSmartHTTPRoute(method, reqPath) || isNodeBundleRoute(method, reqPath) || isMCPRoute(method, reqPath) {
				return true
			}
		case "mcp":
			if isMCPRoute(method, reqPath) {
				return true
			}
		}
	}
	return false
}
func isCoordinatorOnlyScopedRoute(method, cp string) bool {
	if _, rest, ok := splitBotRoute(cp); ok && len(rest) == 1 && (rest[0] == "ripples" || rest[0] == "bootstrap") && method == http.MethodPost {
		return true
	}
	if strings.HasPrefix(cp, "/api/ripples/") {
		parts := strings.Split(strings.TrimPrefix(cp, "/api/ripples/"), "/")
		if len(parts) == 1 && isSingleSegment(parts[0]) && method == http.MethodPatch {
			return true
		}
		if len(parts) == 2 && isSingleSegment(parts[0]) && parts[1] == "members" && method == http.MethodPost {
			return true
		}
		if len(parts) == 4 && isSingleSegment(parts[0]) && parts[1] == "members" && isSingleSegment(parts[2]) && method == http.MethodPost {
			switch parts[3] {
			case "model", "land", "retire":
				return true
			}
		}
	}
	if strings.HasPrefix(cp, "/api/tasks/") {
		parts := strings.Split(strings.TrimPrefix(cp, "/api/tasks/"), "/")
		if len(parts) == 1 && isSingleSegment(parts[0]) && method == http.MethodPatch {
			return true
		}
		if len(parts) == 2 && isSingleSegment(parts[0]) && method == http.MethodPost {
			switch parts[1] {
			case "land", "rollback", "cancel", "keep-waiting":
				return true
			}
		}
	}
	if cp == "/api/desktop/takeover/revoke" && method == http.MethodPost {
		return true
	}
	return cp == "/api/worktrees" || cp == "/api/worktrees/prune" || strings.HasPrefix(cp, "/api/worktrees/")
}
func isPrimaryBotManageRoute(method, cp string) bool {
	if cp == "/api/bots" && method == http.MethodPost {
		return true
	}
	if cp == "/api/bots/trash" && method == http.MethodGet {
		return true
	}
	if strings.HasPrefix(cp, "/api/bots/trash/") {
		if parts := strings.Split(strings.TrimPrefix(cp, "/api/bots/trash/"), "/"); len(parts) == 2 && isSingleSegment(parts[0]) && parts[1] == "restore" && method == http.MethodPost {
			return true
		}
		return false
	}
	if botID, rest, ok := splitBotRoute(cp); ok && !strings.EqualFold(botID, "trash") {
		if len(rest) == 0 && (method == http.MethodPatch || method == http.MethodDelete) {
			return true
		}
		if len(rest) == 1 && rest[0] == "validate" && method == http.MethodPost {
			return true
		}
	}
	return false
}
func isCoordinatorBotManageRoute(method, cp string) bool {
	if cp == "/api/bots/trash" && method == http.MethodGet {
		return true
	}
	if strings.HasPrefix(cp, "/api/bots/trash/") {
		if parts := strings.Split(strings.TrimPrefix(cp, "/api/bots/trash/"), "/"); len(parts) == 2 && isSingleSegment(parts[0]) && parts[1] == "restore" && method == http.MethodPost {
			return true
		}
		return false
	}
	botID, rest, ok := splitBotRoute(cp)
	if !ok || strings.EqualFold(botID, "trash") {
		return false
	}
	if len(rest) == 0 && (method == http.MethodPatch || method == http.MethodDelete) {
		return true
	}
	return len(rest) == 1 && rest[0] == "validate" && method == http.MethodPost
}
func (s *HTTPServer) requireCrossBotApproval(w http.ResponseWriter, r *http.Request, p authPrincipal, targetBotID, action, title, summary string, rawInput map[string]any, allowAlways bool) bool {
	targetID := strings.TrimSpace(targetBotID)
	if p.Kind != principalScoped || p.BotID == "" || targetID == "" || p.BotID == targetID {
		return true
	}
	if err := s.hub.RequestCrossBotApproval(r.Context(), hub.CrossBotApprovalRequest{
		CallerBotID: p.BotID,
		TaskID:      p.TaskID,
		DeviceID:    p.DeviceID,
		TargetBotID: targetID,
		Action:      action,
		Title:       title,
		Summary:     summary,
		RawInput:    rawInput,
		AllowAlways: allowAlways,
	}); err != nil {
		writeForbidden(w, "cross_bot_approval_denied", err.Error())
		return false
	}
	return true
}
func (s *HTTPServer) requireSettingsApproval(w http.ResponseWriter, r *http.Request, p authPrincipal, summary string, fields []string) bool {
	if p.Kind != principalScoped || p.IsChief || p.BotID == "" {
		return true
	}
	if err := s.hub.RequestCrossBotApproval(r.Context(), hub.CrossBotApprovalRequest{
		CallerBotID: p.BotID,
		TaskID:      p.TaskID,
		DeviceID:    p.DeviceID,
		TargetBotID: "global_settings",
		Action:      "update_settings",
		Title:       "Update global Pebble settings",
		Summary:     summary,
		RawInput:    map[string]any{"fields": fields},
		AllowAlways: true,
	}); err != nil {
		writeForbidden(w, "settings_approval_denied", err.Error())
		return false
	}
	return true
}
func isRoutineEnabledTogglePrincipal(p authPrincipal, botID string) bool {
	if p.TaskID == "" || p.BotID == "" || p.BotID != botID {
		return false
	}
	role := strings.ToLower(strings.TrimSpace(p.Role))
	if role == "computer_use" || role == "watch_probe" {
		return false
	}
	return strings.EqualFold(strings.TrimSpace(p.TaskKind), state.TaskKindRoutine)
}
func isBotRoutineMutationRoute(method, cp string) (string, bool) {
	botID, rest, ok := splitBotRoute(cp)
	if !ok || len(rest) < 1 || rest[0] != "routines" {
		return "", false
	}
	if len(rest) == 1 && method == http.MethodPost {
		return botID, true
	}
	if len(rest) == 2 && isSingleSegment(rest[1]) && (method == http.MethodPatch || method == http.MethodDelete) {
		return botID, true
	}
	if len(rest) == 3 && isSingleSegment(rest[1]) && rest[2] == "run" && method == http.MethodPost {
		return botID, true
	}
	return "", false
}
func isBotPinnedArtifactsRoute(method, cp string) (string, bool) {
	botID, rest, ok := splitBotRoute(cp)
	if !ok || strings.EqualFold(botID, "trash") {
		return "", false
	}
	if len(rest) == 1 && rest[0] == "pinned-artifacts" {
		return botID, method == http.MethodGet || method == http.MethodPost
	}
	if len(rest) == 2 && rest[0] == "pinned-artifacts" && rest[1] == "unpin" {
		return botID, method == http.MethodPost
	}
	return "", false
}
func isBotCompactionOrRotateRoute(method, cp string) (string, bool) {
	botID, rest, ok := splitBotRoute(cp)
	if !ok || strings.EqualFold(botID, "trash") {
		return "", false
	}
	switch len(rest) {
	case 1:
		switch rest[0] {
		case "checkpoint", "rotate":
			return botID, method == http.MethodPost
		case "context-status", "compaction-blocks", "context-receipts":
			return botID, method == http.MethodGet
		}
	case 3:
		if rest[0] == "compaction-blocks" && isSingleSegment(rest[1]) && rest[2] == "expand" {
			return botID, method == http.MethodPost
		}
	}
	return "", false
}
func isGlobalSettingsRoute(method, cp string) bool {
	if cp == "/api/settings" && (method == http.MethodGet || method == http.MethodPut || method == http.MethodPatch) {
		return true
	}
	if (cp == "/api/host/settings" || cp == "/api/update") && method == http.MethodGet {
		return true
	}
	return (cp == "/api/config/snapshots" || strings.HasPrefix(cp, "/api/config/snapshots/")) && (method == http.MethodGet || method == http.MethodPost)
}
func scopedTokenDenialReason(p authPrincipal, method, reqPath string) string {
	return scopedTokenDenialReasonForHost(p, method, reqPath, "")
}
func scopedTokenDenialReasonForHost(p authPrincipal, method, reqPath, selfHostID string) string {
	cp := cleanAPIPath(reqPath)
	role := strings.ToLower(strings.TrimSpace(p.Role))
	if role == "computer_use" {
		if targetNode, ok := nodeCallTargetFromPath(method, cp); ok {
			allowedNode, _ := allowedComputerUseNodeAndSlot(p.DeviceID, selfHostID)
			if allowedNode == "" {
				return fmt.Sprintf("computer_use token has no valid remote device binding for %s %s", method, cp)
			}
			return fmt.Sprintf("computer_use token is bound to device %q and cannot invoke node %q", allowedNode, targetNode)
		}
		return fmt.Sprintf("computer_use role token is restricted to node exec/file on its bound device, takeover requests, secrets, and cards (denied %s %s)", method, cp)
	}
	if role == "watch_probe" {
		return fmt.Sprintf("watch_probe role token is read-only and cannot access %s %s", method, cp)
	}
	if p.TaskID != "" && isGlobalSettingsRoute(method, cp) {
		return fmt.Sprintf("sub-task token (taskId=%s) cannot read or modify global settings (/api/settings); ask the coordinator bot or user", p.TaskID)
	}
	if p.TaskID != "" && isCoordinatorOnlyScopedRoute(method, cp) {
		return fmt.Sprintf("sub-task token (taskId=%s) cannot access coordinator-only route %s %s; delegate to the coordinator bot", p.TaskID, method, cp)
	}
	if p.TaskID != "" && isPrimaryBotManageRoute(method, cp) {
		return fmt.Sprintf("sub-task token (taskId=%s) cannot manage bots on %s %s; delegate to the coordinator bot or Chief", p.TaskID, method, cp)
	}
	if targetBotID, ok := isBotPinnedArtifactsRoute(method, cp); ok {
		if p.BotID != "" && targetBotID != p.BotID {
			return fmt.Sprintf("bot-scoped token (botId=%s) cannot access pinned artifacts for bot %q; requires Chief (Primary Bot) or admin/owner privileges", p.BotID, targetBotID)
		}
	}
	if targetBotID, ok := isBotCompactionOrRotateRoute(method, cp); ok {
		if p.TaskID != "" {
			return fmt.Sprintf("sub-task token (taskId=%s) cannot run compaction or rotation on bot %q; delegate to the coordinator bot", p.TaskID, targetBotID)
		}
		if p.BotID != "" && targetBotID != p.BotID {
			return fmt.Sprintf("bot token for %q cannot run compaction or rotation on bot %q", p.BotID, targetBotID)
		}
	}
	if _, ok := isBotRoutineMutationRoute(method, cp); ok && p.TaskID != "" {
		return fmt.Sprintf("sub-task token (taskId=%s) cannot mutate routines on %s %s; delegate to the coordinator bot", p.TaskID, method, cp)
	}
	if p.TaskID != "" && cp == "/api/update/apply" {
		return fmt.Sprintf("sub-task token (taskId=%s) cannot trigger host updates (/api/update/apply); delegate to the coordinator bot or user", p.TaskID)
	}
	if strings.HasPrefix(cp, "/api/approvals/") && method == http.MethodPost {
		if parts := strings.Split(strings.TrimPrefix(cp, "/api/approvals/"), "/"); len(parts) == 2 && isSingleSegment(parts[0]) && parts[1] == "reply" {
			return "replying to approvals requires a Chief/coordinator token with approval permissions or an admin/owner token"
		}
	}
	if p.BotID != "" {
		return fmt.Sprintf("bot-scoped token (botId=%s) is not permitted to access %s %s; requires Chief (Primary Bot) or admin/owner privileges", p.BotID, method, cp)
	}
	return fmt.Sprintf("scoped token is not permitted to access %s %s; requires Chief (Primary Bot) or admin/owner privileges", method, cp)
}
func scopedTokenAllowsRequest(p authPrincipal, method, reqPath string) bool {
	return scopedTokenAllowsRequestForHost(p, method, reqPath, "")
}
func scopedTokenAllowsRequestForHost(p authPrincipal, method, reqPath, selfHostID string) bool {
	cp := cleanAPIPath(reqPath)
	if p.IsChief && p.TaskID == "" && !strings.EqualFold(strings.TrimSpace(p.Role), "computer_use") && !strings.EqualFold(strings.TrimSpace(p.Role), "watch_probe") {
		return true
	}
	if strings.EqualFold(strings.TrimSpace(p.Role), "computer_use") {
		if cp == "/api/desktop/takeover/request" && method == http.MethodPost {
			return true
		}
		if cp == "/api/vault/items" && method == http.MethodGet {
			return true
		}
		if (cp == "/api/vault/checkout" || cp == "/api/vault/passkey/assert" || cp == "/api/vault/otp") && method == http.MethodPost {
			return true
		}
		if (cp == "/api/desktop/window/borrow" || cp == "/api/desktop/window/return") && method == http.MethodPost {
			return true
		}
		if cp == "/api/desktop/window/borrowed" && method == http.MethodGet {
			return true
		}
		if botID, rest, ok := splitBotRoute(cp); ok && len(rest) == 1 && (rest[0] == "secrets" || rest[0] == "cards" || rest[0] == "vault-proposals") && method == http.MethodPost {
			return p.BotID == "" || botID == p.BotID
		}
		if strings.HasPrefix(cp, "/api/secrets/") && method == http.MethodDelete {
			seg := strings.TrimPrefix(cp, "/api/secrets/")
			return isSingleSegment(seg)
		}
		targetNode, ok := nodeCallTargetFromPath(method, cp)
		if !ok {
			return false
		}
		_, _, matched := matchComputerUseNodeTarget(p.DeviceID, targetNode, selfHostID)
		return matched
	}
	isWatchProbe := strings.EqualFold(strings.TrimSpace(p.Role), "watch_probe")
	if (p.TaskID != "" || isWatchProbe) && isCoordinatorOnlyScopedRoute(method, cp) {
		return false
	}
	if targetBotID, ok := isBotPinnedArtifactsRoute(method, cp); ok {
		if p.BotID == "" || targetBotID != p.BotID {
			return false
		}
		return !isWatchProbe || method == http.MethodGet
	}
	if targetBotID, ok := isBotCompactionOrRotateRoute(method, cp); ok {
		return p.BotID != "" && targetBotID == p.BotID && p.TaskID == "" && !isWatchProbe
	}
	if isMCPRoute(method, cp) || isScopedProjectRoute(method, cp) {
		return true
	}
	if p.TaskID == "" && !isWatchProbe {
		if p.BotID != "" && isGlobalSettingsRoute(method, cp) {
			return true
		}
		if p.CanManageBots && isPrimaryBotManageRoute(method, cp) {
			return true
		}
		if p.BotID != "" && isCoordinatorBotManageRoute(method, cp) {
			return true
		}
		if isCoordinatorProjectRegisterRoute(method, cp) {
			return true
		}
		if strings.HasPrefix(cp, "/api/bots/") && (method == http.MethodGet || method == http.MethodPost) {
			if parts := strings.Split(strings.TrimPrefix(cp, "/api/bots/"), "/"); len(parts) == 2 && isSingleSegment(parts[0]) && parts[1] == "project-focus" && parts[0] == p.BotID {
				return true
			}
		}
		if cp == "/api/worktrees" && method == http.MethodGet {
			return true
		}
		if cp == "/api/worktrees/prune" && method == http.MethodPost {
			return true
		}
		if strings.HasPrefix(cp, "/api/worktrees/") && len(strings.TrimPrefix(cp, "/api/worktrees/")) > 0 && method == http.MethodDelete {
			return true
		}
	}
	if botID, ok := isBotRoutineMutationRoute(method, cp); ok {
		if p.BotID == "" || isWatchProbe {
			return false
		}
		if p.TaskID == "" {
			return true
		}
		return isRoutineEnabledTogglePrincipal(p, botID) && method == http.MethodPatch
	}
	if strings.HasPrefix(cp, "/api/tasks/") {
		parts := strings.Split(strings.TrimPrefix(cp, "/api/tasks/"), "/")
		if len(parts) == 1 && isSingleSegment(parts[0]) && method == http.MethodPatch {
			return true
		}
		if len(parts) == 2 && isSingleSegment(parts[0]) && method == http.MethodPost && (parts[1] == "rollback" || parts[1] == "land" || parts[1] == "keep-waiting") {
			return true
		}
	}
	if cp == "/api/approvals" && method == http.MethodGet {
		return true
	}
	if method == http.MethodGet {
		if strings.HasPrefix(cp, "/api/bots/") {
			if parts := strings.Split(strings.TrimPrefix(cp, "/api/bots/"), "/"); len(parts) == 2 && isSingleSegment(parts[0]) && parts[1] == "terminals" {
				return true
			}
		}
		if strings.HasPrefix(cp, "/api/terminals/") {
			if parts := strings.Split(strings.TrimPrefix(cp, "/api/terminals/"), "/"); len(parts) == 2 && isSingleSegment(parts[0]) && parts[1] == "output" {
				return true
			}
		}
	}
	if strings.HasPrefix(cp, "/api/approvals/") && method == http.MethodPost {
		if parts := strings.Split(strings.TrimPrefix(cp, "/api/approvals/"), "/"); len(parts) == 2 && isSingleSegment(parts[0]) && parts[1] == "reply" {
			return p.CanApprove && p.TaskID == ""
		}
	}
	if (cp == "/api/nodes" || cp == "/api/devices") && method == http.MethodGet {
		return true
	}
	if isNodeCallRoute(method, cp) {
		return !isWatchProbe
	}
	switch cp {
	case "/api/desktop/viewer", "/api/desktop/targets", "/api/desktop/state", "/api/desktop/windows", "/api/desktop/window/borrowed", "/api/terminals/targets", "/api/questions", "/api/secrets", "/api/models", "/api/harnesses/quota", "/api/cache-windows", "/api/context-stats", "/api/meta", "/api/health", "/api/info", "/api/mesh/peers", "/api/mesh/status", "/api/mesh/upgrade-status":
		return method == http.MethodGet
	case "/api/desktop/takeovers":
		return method == http.MethodGet && p.TaskID == "" && !isWatchProbe
	case "/api/desktop/task", "/api/desktop/takeover/request", "/api/desktop/window/borrow", "/api/desktop/window/return":
		return method == http.MethodPost
	case "/api/desktop/takeover/revoke":
		return method == http.MethodPost && p.TaskID == "" && !isWatchProbe
	case "/api/update/apply":
		return method == http.MethodPost && p.TaskID == "" && !isWatchProbe && p.BotID != ""
	}
	return false
}
