package tunnel

import (
	"bot-hub/internal/protocol"
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"runtime"
	"strconv"
	"strings"
	"time"

	"github.com/jarvisluk/pebble-kit/compat"
	"github.com/jarvisluk/pebble-kit/mesh"
)

type MeshBootstrapPeer struct {
	HostID       string `json:"hostId,omitempty"`
	PeerID       string `json:"peerId,omitempty"`
	Name         string `json:"name"`
	PriorityTier string `json:"priorityTier,omitempty"`
	Link         string `json:"link,omitempty"`
	Online       bool   `json:"online"`
}
type MeshBootstrapResult struct {
	MeshID            string              `json:"meshId"`
	RemoteHostID      string              `json:"remoteHostId"`
	InviterPeerID     string              `json:"inviterPeerId"`
	InviterName       string              `json:"inviterName"`
	MeshLink          string              `json:"meshLink"`
	FallbackLinks     []string            `json:"fallbackLinks,omitempty"`
	Token             string              `json:"token,omitempty"`
	Role              string              `json:"role"`
	PebbleLinked      bool                `json:"pebbleLinked,omitempty"`
	PeerCount         int                 `json:"peerCount,omitempty"`
	ServerVersion     string              `json:"serverVersion,omitempty"`
	ServerApp         string              `json:"serverApp,omitempty"`
	ProtocolVersion   int                 `json:"protocolVersion,omitempty"`
	MinClientProtocol int                 `json:"minClientProtocol,omitempty"`
	Compat            *compat.Report      `json:"compat,omitempty"`
	Peers             []MeshBootstrapPeer `json:"peers,omitempty"`
	DialedLink        string              `json:"-"`
}
type MeshJoinClientOptions struct {
	Identity                 *mesh.Identity
	Name, Role, PriorityTier string
	ListenAddrs              []string
	ExplicitTok              string
	SourceMeshID             string
}
type MeshVerifyClientOptions struct {
	Identity        *mesh.Identity
	ExpectedMeshID  string
	ExpectedPeerID  string
	ExtraCandidates []string
}
type LANJoinPending struct {
	ID            string `json:"id"`
	Status        string `json:"status"`
	SASCode       string `json:"sasCode"`
	ExpiresAt     string `json:"expiresAt"`
	InviterPeerID string `json:"inviterPeerId"`
	InviterName   string `json:"inviterName"`
	MeshID        string `json:"meshId"`
	Nonce         string `json:"nonce"`
	TargetLink    string `json:"targetLink"`
}
type LANJoinPollResult struct {
	ID        string               `json:"id"`
	Status    string               `json:"status"`
	SASCode   string               `json:"sasCode"`
	ExpiresAt string               `json:"expiresAt"`
	Bootstrap *MeshBootstrapResult `json:"bootstrap,omitempty"`
}

func dialMeshHTTPClient(ctx context.Context, rawLink string, id *mesh.Identity) (*http.Client, string, func(), error) {
	clean, _ := ExtractTokenFromLink(rawLink)
	clean = strings.TrimSpace(clean)
	lower := strings.ToLower(clean)
	if strings.HasPrefix(lower, "http://") || strings.HasPrefix(lower, "https://") {
		u, err := url.Parse(clean)
		if err != nil || u.Host == "" {
			return nil, "", nil, fmt.Errorf("invalid http url: %s", clean)
		}
		tr := &http.Transport{}
		return &http.Client{Transport: tr, Timeout: 15 * time.Second}, u.Scheme + "://" + u.Host, func() { tr.CloseIdleConnections() }, nil
	}
	if mesh.IsMeshURL(clean) {
		dial, closeFn, err := ConnectMesh(ctx, clean, MeshTransportOptions{Identity: id, StreamKind: mesh.StreamHTTP})
		if err != nil {
			return nil, "", nil, err
		}
		tr := &http.Transport{DialContext: func(dctx context.Context, _, _ string) (net.Conn, error) { return dial(dctx) }}
		cleanup := func() {
			tr.CloseIdleConnections()
			zzIf(closeFn != nil, func() { _ = closeFn() })
		}
		return &http.Client{Transport: tr, Timeout: 15 * time.Second}, "http://127.0.0.1:3789", cleanup, nil
	}
	if strings.HasPrefix(lower, "tailcat://") {
		dial, closeFn, err := Connect(ctx, clean)
		if err != nil {
			return nil, "", nil, err
		}
		tr := &http.Transport{DialContext: func(dctx context.Context, _, _ string) (net.Conn, error) { return dial(dctx) }}
		cleanup := func() {
			tr.CloseIdleConnections()
			zzIf(closeFn != nil, func() { _ = closeFn() })
		}
		return &http.Client{Transport: tr, Timeout: 15 * time.Second}, "http://127.0.0.1:3789", cleanup, nil
	}
	return nil, "", nil, fmt.Errorf("unsupported join link scheme: %s", clean)
}
func doJoinJSON(ctx context.Context, cli *http.Client, method, endpoint, bearerToken string, headers map[string]string, body, out any) (int, []byte, error) {
	var r io.Reader
	if body != nil {
		raw, err := json.Marshal(body)
		if err != nil {
			return 0, nil, err
		}
		r = bytes.NewReader(raw)
	}
	req, err := http.NewRequestWithContext(ctx, method, endpoint, r)
	if err != nil {
		return 0, nil, err
	}
	zzIf(body != nil, func() { req.Header.Set("Content-Type", "application/json") })
	zzIf(bearerToken != "", func() { req.Header.Set("Authorization", "Bearer "+bearerToken) })
	req.Header.Set(compat.HeaderApp, compat.AppPebble)
	req.Header.Set(compat.HeaderProtocol, strconv.Itoa(protocol.CurrentProtocol))
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	resp, err := cli.Do(req)
	if err != nil {
		return 0, nil, err
	}
	defer resp.Body.Close()
	rawResp, err := io.ReadAll(io.LimitReader(resp.Body, 2<<20))
	if err != nil {
		return resp.StatusCode, nil, err
	}
	if resp.StatusCode >= 400 {
		var errBody struct {
			Error string `json:"error"`
			Code  string `json:"code"`
		}
		_ = json.Unmarshal(rawResp, &errBody)
		msg := strings.TrimSpace(errBody.Error)
		zzIf(msg == "", func() { msg = fmt.Sprintf("http %d", resp.StatusCode) })
		return resp.StatusCode, rawResp, errors.New(msg)
	}
	if out != nil && len(rawResp) > 0 {
		if err := json.Unmarshal(rawResp, out); err != nil {
			return resp.StatusCode, rawResp, err
		}
	}
	return resp.StatusCode, rawResp, nil
}
func JoinMeshByInvite(ctx context.Context, rawLink string, opts MeshJoinClientOptions) (MeshBootstrapResult, error) {
	trimmed := strings.TrimSpace(rawLink)
	if trimmed == "" {
		return MeshBootstrapResult{}, errors.New("invite link is required")
	}
	role, peerID := cmp.Or(strings.TrimSpace(opts.Role), "peer"), ""
	zzIf(opts.Identity != nil, func() { peerID = opts.Identity.PeerID.String() })
	if lower := strings.ToLower(trimmed); strings.HasPrefix(lower, "pebble://join") || strings.HasPrefix(lower, "bothub://join") {
		inv, err := mesh.ParseInviteURI(trimmed)
		if err != nil {
			return MeshBootstrapResult{}, err
		}
		candidates := inv.CandidateMeshLinks()
		if len(candidates) == 0 {
			return MeshBootstrapResult{}, errors.New("invite contains no reachable peer addresses")
		}
		payload := map[string]any{
			"enrollToken":  inv.EnrollToken,
			"peerId":       peerID,
			"name":         strings.TrimSpace(opts.Name),
			"os":           runtime.GOOS,
			"arch":         runtime.GOARCH,
			"role":         role,
			"priorityTier": strings.TrimSpace(opts.PriorityTier),
			"listenAddrs":  opts.ListenAddrs,
			"pebbleLinked": true,
		}
		if mid := strings.TrimSpace(inv.MeshID); mid != "" {
			payload["targetMeshId"] = mid
		}
		if srcMid := strings.TrimSpace(opts.SourceMeshID); srcMid != "" {
			payload["sourceMeshId"] = srcMid
		}
		var lastErr error
		for _, cand := range candidates {
			dctx, cancel := context.WithTimeout(ctx, 12*time.Second)
			cli, base, cleanup, derr := dialMeshHTTPClient(dctx, cand, opts.Identity)
			if derr != nil {
				cancel()
				lastErr = derr
				continue
			}
			var resp struct {
				OK        bool                `json:"ok"`
				Bootstrap MeshBootstrapResult `json:"bootstrap"`
			}
			status, _, jerr := doJoinJSON(dctx, cli, http.MethodPost, base+"/api/mesh/join", "", nil, payload, &resp)
			cleanup()
			cancel()
			if jerr != nil {
				if lastErr = jerr; status == http.StatusUnauthorized || status == http.StatusForbidden || status == http.StatusBadRequest || status == http.StatusConflict {
					return MeshBootstrapResult{}, jerr
				}
				continue
			}
			zzIf(resp.Bootstrap.MeshLink == "", func() { resp.Bootstrap.MeshLink = cand })
			resp.Bootstrap.DialedLink = cand
			return resp.Bootstrap, nil
		}
		zzIf(lastErr == nil, func() { lastErr = errors.New("failed to reach invite peer") })
		return MeshBootstrapResult{}, lastErr
	}
	cleanLink, fragTok := ExtractTokenFromLink(trimmed)
	tok := cmp.Or(strings.TrimSpace(opts.ExplicitTok), fragTok)
	dctx, cancel := context.WithTimeout(ctx, 12*time.Second)
	defer cancel()
	cli, base, cleanup, err := dialMeshHTTPClient(dctx, cleanLink, opts.Identity)
	if err != nil {
		return MeshBootstrapResult{}, err
	}
	defer cleanup()
	if tok != "" {
		payload := map[string]any{"peerId": peerID, "name": strings.TrimSpace(opts.Name), "os": runtime.GOOS, "arch": runtime.GOARCH, "role": role, "priorityTier": strings.TrimSpace(opts.PriorityTier), "listenAddrs": opts.ListenAddrs}
		var joinResp struct {
			OK        bool                `json:"ok"`
			Bootstrap MeshBootstrapResult `json:"bootstrap"`
		}
		if _, _, jerr := doJoinJSON(dctx, cli, http.MethodPost, base+"/api/mesh/join", tok, nil, payload, &joinResp); jerr == nil && joinResp.OK {
			bs := joinResp.Bootstrap
			zzIf(strings.TrimSpace(bs.MeshLink) == "", func() { bs.MeshLink = strings.TrimSpace(cleanLink) })
			zzIf(strings.TrimSpace(bs.Token) == "", func() { bs.Token = tok })
			return bs, nil
		}
	}
	var meta struct {
		HostID string `json:"hostId"`
	}
	if _, _, merr := doJoinJSON(dctx, cli, http.MethodGet, base+"/api/meta", tok, nil, nil, &meta); merr != nil {
		return MeshBootstrapResult{}, merr
	}
	var ms struct {
		PeerID string `json:"peerId"`
		MeshID string `json:"meshId"`
		Link   string `json:"link"`
	}
	_, _, _ = doJoinJSON(dctx, cli, http.MethodGet, base+"/api/mesh/status", tok, nil, nil, &ms)
	linkOut := mesh.CanonicalizeMeshURL(strings.TrimSpace(cleanLink))
	resolvedMeshID := cmp.Or(strings.TrimSpace(ms.MeshID), mesh.MeshIDFromSeed(ms.PeerID))
	if mesh.IsMeshURL(ms.Link) && !mesh.IsMeshURL(linkOut) {
		return MeshBootstrapResult{MeshID: resolvedMeshID, RemoteHostID: strings.TrimSpace(meta.HostID), InviterPeerID: strings.TrimSpace(ms.PeerID), InviterName: strings.TrimSpace(meta.HostID), MeshLink: linkOut, FallbackLinks: []string{mesh.CanonicalizeMeshURL(strings.TrimSpace(ms.Link))}, Token: tok, Role: role}, nil
	}
	return MeshBootstrapResult{MeshID: resolvedMeshID, RemoteHostID: strings.TrimSpace(meta.HostID), InviterPeerID: strings.TrimSpace(ms.PeerID), InviterName: strings.TrimSpace(meta.HostID), MeshLink: linkOut, Token: tok, Role: role}, nil
}
func RequestLANJoin(ctx context.Context, targetLink string, opts MeshJoinClientOptions) (LANJoinPending, error) {
	if opts.Identity == nil {
		id, err := mesh.GenerateIdentity()
		if err != nil {
			return LANJoinPending{}, err
		}
		opts.Identity = id
	}
	nonce, err := mesh.RandomHexToken(16)
	if err != nil {
		return LANJoinPending{}, err
	}
	role := cmp.Or(strings.TrimSpace(opts.Role), "peer")
	dctx, cancel := context.WithTimeout(ctx, 12*time.Second)
	defer cancel()
	cli, base, cleanup, err := dialMeshHTTPClient(dctx, targetLink, opts.Identity)
	if err != nil {
		return LANJoinPending{}, err
	}
	defer cleanup()
	reqBody := map[string]any{"peerId": opts.Identity.PeerID.String(), "name": strings.TrimSpace(opts.Name), "os": runtime.GOOS, "arch": runtime.GOARCH, "role": role, "priorityTier": strings.TrimSpace(opts.PriorityTier), "nonce": nonce, "listenAddrs": opts.ListenAddrs}
	var out LANJoinPending
	if _, _, err := doJoinJSON(dctx, cli, http.MethodPost, base+"/api/mesh/join-requests", "", nil, reqBody, &out); err != nil {
		return LANJoinPending{}, err
	}
	out.Nonce, out.TargetLink = nonce, strings.TrimSpace(targetLink)
	return out, nil
}
func PollLANJoin(ctx context.Context, pending LANJoinPending, id *mesh.Identity) (LANJoinPollResult, error) {
	dctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	cli, base, cleanup, err := dialMeshHTTPClient(dctx, pending.TargetLink, id)
	if err != nil {
		return LANJoinPollResult{}, err
	}
	defer cleanup()
	var out LANJoinPollResult
	_, _, err = doJoinJSON(dctx, cli, http.MethodGet, base+"/api/mesh/join-requests/"+url.PathEscape(pending.ID), "", map[string]string{"X-Pebble-Join-Nonce": pending.Nonce}, nil, &out)
	return out, err
}

// VerifyJoinedMeshPeer performs a reverse authenticated QUIC Mesh probe against the target
// peer's /api/mesh/status endpoint using the newly minted device token and local Mesh identity.
// It verifies that:
//  1. The target is reachable over QUIC Mesh and accepts the minted Bearer token (200 OK).
//  2. The target's Mesh runtime is enabled and its meshId matches the expected trusted meshId.
//  3. The target's peerId matches expectedPeerID (when provided).
//  4. When local Identity is provided, the target reports our PeerID in connectedPeers and
//     (when supported by the remote server) callerPeerRegistered=true.
func VerifyJoinedMeshPeer(ctx context.Context, bs MeshBootstrapResult, opts MeshVerifyClientOptions) error {
	tok := strings.TrimSpace(bs.Token)
	if tok == "" {
		return errors.New("joined bootstrap token is empty")
	}
	expectedMeshID := strings.TrimSpace(cmp.Or(opts.ExpectedMeshID, bs.MeshID))
	if !mesh.IsTrustedMeshID(expectedMeshID) {
		return fmt.Errorf("expected meshId %q is untrusted", expectedMeshID)
	}
	expectedPeerID := strings.TrimSpace(cmp.Or(opts.ExpectedPeerID, bs.InviterPeerID))
	localPeerID := ""
	if opts.Identity != nil && !opts.Identity.PeerID.IsZero() {
		localPeerID = opts.Identity.PeerID.String()
	}

	rawCandidates := make([]string, 0, 2+len(bs.FallbackLinks)+len(opts.ExtraCandidates))
	if bs.DialedLink != "" {
		rawCandidates = append(rawCandidates, bs.DialedLink)
	}
	if bs.MeshLink != "" {
		rawCandidates = append(rawCandidates, bs.MeshLink)
	}
	rawCandidates = append(rawCandidates, bs.FallbackLinks...)
	rawCandidates = append(rawCandidates, opts.ExtraCandidates...)

	seen := make(map[string]struct{}, len(rawCandidates))
	candidates := make([]string, 0, len(rawCandidates))
	for _, raw := range rawCandidates {
		clean, _ := ExtractTokenFromLink(raw)
		clean = strings.TrimSpace(clean)
		if clean == "" || !mesh.IsMeshURL(clean) {
			continue
		}
		if _, dup := seen[clean]; dup {
			continue
		}
		seen[clean] = struct{}{}
		candidates = append(candidates, clean)
	}
	if len(candidates) == 0 {
		return errors.New("no QUIC mesh link available for reverse verification")
	}

	var lastErr error
	for _, cand := range candidates {
		dctx, cancel := context.WithTimeout(ctx, 10*time.Second)
		cli, base, cleanup, derr := dialMeshHTTPClient(dctx, cand, opts.Identity)
		if derr != nil {
			cancel()
			lastErr = derr
			continue
		}
		var st struct {
			Enabled              bool     `json:"enabled"`
			MeshID               string   `json:"meshId"`
			PeerID               string   `json:"peerId"`
			ConnectedPeers       []string `json:"connectedPeers"`
			CallerPeerRegistered *bool    `json:"callerPeerRegistered"`
		}
		status, _, herr := doJoinJSON(dctx, cli, http.MethodGet, base+"/api/mesh/status", tok, nil, nil, &st)
		cleanup()
		cancel()
		if herr != nil {
			lastErr = herr
			if status == http.StatusUnauthorized || status == http.StatusForbidden {
				return fmt.Errorf("reverse mesh auth failed (http %d): %w", status, herr)
			}
			continue
		}
		if !st.Enabled {
			return errors.New("remote mesh runtime is disabled")
		}
		gotMeshID := strings.TrimSpace(st.MeshID)
		if !mesh.IsTrustedMeshID(gotMeshID) || !strings.EqualFold(gotMeshID, expectedMeshID) {
			return fmt.Errorf("remote meshId mismatch: got %q, expected %q", gotMeshID, expectedMeshID)
		}
		if expectedPeerID != "" && strings.TrimSpace(st.PeerID) != "" && !strings.EqualFold(strings.TrimSpace(st.PeerID), expectedPeerID) {
			return fmt.Errorf("remote peerId mismatch: got %q, expected %q", st.PeerID, expectedPeerID)
		}
		if localPeerID != "" {
			if st.CallerPeerRegistered != nil && !*st.CallerPeerRegistered {
				return fmt.Errorf("remote mesh has not registered local peer %s", localPeerID)
			}
			foundPeer := false
			for _, cp := range st.ConnectedPeers {
				if strings.EqualFold(strings.TrimSpace(cp), localPeerID) {
					foundPeer = true
					break
				}
			}
			if !foundPeer {
				return fmt.Errorf("remote mesh status connectedPeers does not include local peer %s", localPeerID)
			}
		}
		return nil
	}
	if lastErr == nil {
		lastErr = errors.New("reverse QUIC verification failed")
	}
	return lastErr
}
