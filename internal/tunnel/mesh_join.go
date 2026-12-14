package tunnel

import (
	"bot-hub/internal/mesh"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"runtime"
	"strings"
	"time"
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
	MeshID        string              `json:"meshId"`
	RemoteHostID  string              `json:"remoteHostId"`
	InviterPeerID string              `json:"inviterPeerId"`
	InviterName   string              `json:"inviterName"`
	MeshLink      string              `json:"meshLink"`
	FallbackLinks []string            `json:"fallbackLinks,omitempty"`
	Token         string              `json:"token,omitempty"`
	Role          string              `json:"role"`
	Peers         []MeshBootstrapPeer `json:"peers,omitempty"`
}

type MeshJoinClientOptions struct {
	Identity     *mesh.Identity
	Name         string
	Role         string
	PriorityTier string
	ListenAddrs  []string
	ExplicitTok  string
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
	if strings.HasPrefix(lower, "mesh://") {
		dial, closeFn, err := ConnectMesh(ctx, clean, MeshTransportOptions{
			Identity:   id,
			StreamKind: mesh.StreamHTTP,
		})
		if err != nil {
			return nil, "", nil, err
		}
		tr := &http.Transport{
			DialContext: func(dctx context.Context, _, _ string) (net.Conn, error) { return dial(dctx) },
		}
		cleanup := func() {
			tr.CloseIdleConnections()
			if closeFn != nil {
				_ = closeFn()
			}
		}
		return &http.Client{Transport: tr, Timeout: 15 * time.Second}, "http://127.0.0.1:3789", cleanup, nil
	}
	if strings.HasPrefix(lower, "tailcat://") {
		dial, closeFn, err := Connect(ctx, clean)
		if err != nil {
			return nil, "", nil, err
		}
		tr := &http.Transport{
			DialContext: func(dctx context.Context, _, _ string) (net.Conn, error) { return dial(dctx) },
		}
		cleanup := func() {
			tr.CloseIdleConnections()
			if closeFn != nil {
				_ = closeFn()
			}
		}
		return &http.Client{Transport: tr, Timeout: 15 * time.Second}, "http://127.0.0.1:3789", cleanup, nil
	}
	return nil, "", nil, fmt.Errorf("unsupported join link scheme: %s", clean)
}

func doJoinJSON(ctx context.Context, cli *http.Client, method, endpoint, bearerToken string, headers map[string]string, body any, out any) (int, []byte, error) {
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
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if bearerToken != "" {
		req.Header.Set("Authorization", "Bearer "+bearerToken)
	}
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
		if msg == "" {
			msg = fmt.Sprintf("http %d", resp.StatusCode)
		}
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
	role := strings.TrimSpace(opts.Role)
	if role == "" {
		role = "peer"
	}
	peerID := ""
	if opts.Identity != nil {
		peerID = opts.Identity.PeerID.String()
	}

	lower := strings.ToLower(trimmed)
	if strings.HasPrefix(lower, "pebble://join") || strings.HasPrefix(lower, "bothub://join") {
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
				lastErr = jerr
				if status == http.StatusUnauthorized || status == http.StatusForbidden || status == http.StatusBadRequest {
					return MeshBootstrapResult{}, jerr
				}
				continue
			}
			if resp.Bootstrap.MeshLink == "" {
				resp.Bootstrap.MeshLink = cand
			}
			return resp.Bootstrap, nil
		}
		if lastErr == nil {
			lastErr = errors.New("failed to reach invite peer")
		}
		return MeshBootstrapResult{}, lastErr
	}

	cleanLink, fragTok := ExtractTokenFromLink(trimmed)
	tok := strings.TrimSpace(opts.ExplicitTok)
	if tok == "" {
		tok = fragTok
	}
	dctx, cancel := context.WithTimeout(ctx, 12*time.Second)
	defer cancel()
	cli, base, cleanup, err := dialMeshHTTPClient(dctx, cleanLink, opts.Identity)
	if err != nil {
		return MeshBootstrapResult{}, err
	}
	defer cleanup()

	if tok != "" {
		payload := map[string]any{
			"peerId":       peerID,
			"name":         strings.TrimSpace(opts.Name),
			"os":           runtime.GOOS,
			"arch":         runtime.GOARCH,
			"role":         role,
			"priorityTier": strings.TrimSpace(opts.PriorityTier),
			"listenAddrs":  opts.ListenAddrs,
		}
		var joinResp struct {
			OK        bool                `json:"ok"`
			Bootstrap MeshBootstrapResult `json:"bootstrap"`
		}
		if _, _, jerr := doJoinJSON(dctx, cli, http.MethodPost, base+"/api/mesh/join", tok, nil, payload, &joinResp); jerr == nil && joinResp.OK {
			bs := joinResp.Bootstrap
			if strings.TrimSpace(bs.MeshLink) == "" {
				bs.MeshLink = strings.TrimSpace(cleanLink)
			}
			if strings.TrimSpace(bs.Token) == "" {
				bs.Token = tok
			}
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
		Link   string `json:"link"`
	}
	_, _, _ = doJoinJSON(dctx, cli, http.MethodGet, base+"/api/mesh/status", tok, nil, nil, &ms)
	linkOut := strings.TrimSpace(cleanLink)
	if strings.HasPrefix(strings.ToLower(ms.Link), "mesh://") && !strings.HasPrefix(strings.ToLower(linkOut), "mesh://") {
		return MeshBootstrapResult{
			MeshID:        mesh.MeshIDFromSeed(ms.PeerID),
			RemoteHostID:  strings.TrimSpace(meta.HostID),
			InviterPeerID: strings.TrimSpace(ms.PeerID),
			InviterName:   strings.TrimSpace(meta.HostID),
			MeshLink:      linkOut,
			FallbackLinks: []string{strings.TrimSpace(ms.Link)},
			Token:         tok,
			Role:          role,
		}, nil
	}
	return MeshBootstrapResult{
		MeshID:        mesh.MeshIDFromSeed(ms.PeerID),
		RemoteHostID:  strings.TrimSpace(meta.HostID),
		InviterPeerID: strings.TrimSpace(ms.PeerID),
		InviterName:   strings.TrimSpace(meta.HostID),
		MeshLink:      linkOut,
		Token:         tok,
		Role:          role,
	}, nil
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
	role := strings.TrimSpace(opts.Role)
	if role == "" {
		role = "peer"
	}
	dctx, cancel := context.WithTimeout(ctx, 12*time.Second)
	defer cancel()
	cli, base, cleanup, err := dialMeshHTTPClient(dctx, targetLink, opts.Identity)
	if err != nil {
		return LANJoinPending{}, err
	}
	defer cleanup()

	reqBody := map[string]any{
		"peerId":       opts.Identity.PeerID.String(),
		"name":         strings.TrimSpace(opts.Name),
		"os":           runtime.GOOS,
		"arch":         runtime.GOARCH,
		"role":         role,
		"priorityTier": strings.TrimSpace(opts.PriorityTier),
		"nonce":        nonce,
		"listenAddrs":  opts.ListenAddrs,
	}
	var out LANJoinPending
	if _, _, err := doJoinJSON(dctx, cli, http.MethodPost, base+"/api/mesh/join-requests", "", nil, reqBody, &out); err != nil {
		return LANJoinPending{}, err
	}
	out.Nonce = nonce
	out.TargetLink = strings.TrimSpace(targetLink)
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
	_, _, err = doJoinJSON(
		dctx,
		cli,
		http.MethodGet,
		base+"/api/mesh/join-requests/"+url.PathEscape(pending.ID),
		"",
		map[string]string{"X-Pebble-Join-Nonce": pending.Nonce},
		nil,
		&out,
	)
	return out, err
}
