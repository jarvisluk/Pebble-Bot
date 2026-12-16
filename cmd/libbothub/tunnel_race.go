package main

import (
	"bot-hub/internal/mesh"
	"bot-hub/internal/tunnel"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"net"
	"strings"
	"sync"
	"time"
)

type tunnelRaceCandidate struct {
	Link  string `json:"link"`
	Token string `json:"token,omitempty"`
}

type tunnelRaceSpec struct {
	Candidates      []tunnelRaceCandidate `json:"candidates"`
	DirectTimeoutMs int                   `json:"directTimeoutMs,omitempty"`
	StaggerMs       int                   `json:"staggerMs,omitempty"`
	DirectOnly      bool                  `json:"directOnly,omitempty"`
}

type raceMeshPeer struct {
	peerID      mesh.PeerID
	directAddrs []string
	tailcatAddr string
	relay       string
	fullLink    string
	underlayURL string
	token       string
}

type raceOtherTarget struct {
	kind     string
	link     string
	tsTarget string
	token    string
}

type raceDialOutcome struct {
	dial           func(context.Context) (net.Conn, error)
	closeClient    func() error
	token          string
	matchedLink    string
	isTailscale    bool
	usesSharedMesh bool
	err            error
}

var meshRaceTransportFn = func() (*tunnel.MeshTransport, error) {
	return tunnel.NewMeshTransport(tunnel.MeshTransportOptions{Identity: sharedMeshIdentity(), StreamKind: mesh.StreamHTTP})
}

func parseTunnelRaceSpec(raw string) (tunnelRaceSpec, bool, error) {
	trimmed := strings.TrimSpace(raw)
	if !strings.HasPrefix(trimmed, "{") {
		return tunnelRaceSpec{}, false, nil
	}
	var spec tunnelRaceSpec
	if err := json.Unmarshal([]byte(trimmed), &spec); err != nil {
		return tunnelRaceSpec{}, true, err
	}
	return spec, true, nil
}

func prepareRaceTargets(spec tunnelRaceSpec, defaultToken string) ([]*raceMeshPeer, []raceOtherTarget) {
	meshByPeer := make(map[mesh.PeerID]*raceMeshPeer)
	var meshOrder []*raceMeshPeer
	var others []raceOtherTarget
	seenOther := make(map[string]struct{})

	addUniqueAddr := func(dst *[]string, addr string) {
		addr = strings.TrimSpace(addr)
		if addr == "" {
			return
		}
		for _, cur := range *dst {
			if cur == addr {
				return
			}
		}
		*dst = append(*dst, addr)
	}

	for _, cand := range spec.Candidates {
		cleanLink, fragTok := tunnel.ExtractTokenFromLink(cand.Link)
		cleanLink = strings.TrimRight(strings.TrimSpace(cleanLink), "/")
		if cleanLink == "" {
			continue
		}
		tok := cmp.Or(strings.TrimSpace(cand.Token), fragTok, strings.TrimSpace(defaultToken))
		lower := strings.ToLower(cleanLink)
		if strings.HasPrefix(lower, "mesh://") {
			cleanLink, _ = extractMeshDirectTimeout(cleanLink)
			parsed, err := tunnel.ParseMeshLinkFull(cleanLink)
			if err != nil || parsed.Peer == nil || parsed.Peer.IsZero() {
				continue
			}
			pid := *parsed.Peer
			mp, ok := meshByPeer[pid]
			if !ok {
				mp = &raceMeshPeer{peerID: pid, token: tok}
				meshByPeer[pid] = mp
				meshOrder = append(meshOrder, mp)
			} else if mp.token == "" && tok != "" {
				mp.token = tok
			}
			for _, a := range parsed.AllAddrs() {
				addUniqueAddr(&mp.directAddrs, a)
			}
			if mp.tailcatAddr == "" && strings.TrimSpace(parsed.TailcatAddr) != "" {
				mp.tailcatAddr = strings.TrimSpace(parsed.TailcatAddr)
			}
			if mp.relay == "" && strings.TrimSpace(parsed.Relay) != "" {
				mp.relay = strings.TrimSpace(parsed.Relay)
			}
			continue
		}
		if spec.DirectOnly {
			continue
		}
		if strings.HasPrefix(lower, "tailcat://") {
			if _, _, err := tunnel.ParseLink(cleanLink); err != nil {
				continue
			}
			if _, dup := seenOther[cleanLink]; dup {
				continue
			}
			seenOther[cleanLink] = struct{}{}
			others = append(others, raceOtherTarget{kind: "tailcat", link: cleanLink, token: tok})
		} else if strings.HasPrefix(lower, "tailscale://") {
			tsTarget, err := tunnel.ParseTailscaleLink(cleanLink)
			if err != nil {
				continue
			}
			if _, dup := seenOther[cleanLink]; dup {
				continue
			}
			seenOther[cleanLink] = struct{}{}
			others = append(others, raceOtherTarget{kind: "tailscale", link: cleanLink, tsTarget: tsTarget, token: tok})
		}
	}

	outMesh := make([]*raceMeshPeer, 0, len(meshOrder))
	for _, mp := range meshOrder {
		if len(mp.directAddrs) == 0 && (spec.DirectOnly || (mp.tailcatAddr == "" && mp.relay == "")) {
			continue
		}
		primary := ""
		var extras []string
		if len(mp.directAddrs) > 0 {
			primary = mp.directAddrs[0]
			if len(mp.directAddrs) > 1 {
				extras = mp.directAddrs[1:]
			}
		}
		mp.fullLink = tunnel.FormatMeshLinkWithOptions(mp.peerID, primary, mesh.PeerLinkOptions{
			Relay:       mp.relay,
			TailcatAddr: mp.tailcatAddr,
			ExtraAddrs:  extras,
		})
		if mp.tailcatAddr != "" || mp.relay != "" {
			mp.underlayURL = tunnel.FormatMeshLinkWithOptions(mp.peerID, "", mesh.PeerLinkOptions{
				Relay:       mp.relay,
				TailcatAddr: mp.tailcatAddr,
			})
		}
		outMesh = append(outMesh, mp)
	}
	return outMesh, others
}

func startTunnelRaceInternal(spec tunnelRaceSpec, explicitToken string) (string, string, string, error) {
	meshPeers, others := prepareRaceTargets(spec, explicitToken)
	if len(meshPeers) == 0 && len(others) == 0 {
		return "", "", "", errors.New("no valid tunnel race candidates")
	}
	if !spec.DirectOnly {
		for _, mp := range meshPeers {
			if url, reusedTok, matched, ok := tryReusePreJoinMeshTunnel(mp.peerID.String(), mp.token); ok {
				return url, reusedTok, cmp.Or(matched, mp.fullLink), nil
			}
		}
	}

	directTimeout := 1500 * time.Millisecond
	if spec.DirectTimeoutMs > 0 {
		ms := spec.DirectTimeoutMs
		if ms < 300 {
			ms = 300
		}
		if ms > 15000 {
			ms = 15000
		}
		directTimeout = time.Duration(ms) * time.Millisecond
	}
	stagger := 500 * time.Millisecond
	if spec.StaggerMs > 0 {
		ms := spec.StaggerMs
		if ms < 100 {
			ms = 100
		}
		if ms > 5000 {
			ms = 5000
		}
		stagger = time.Duration(ms) * time.Millisecond
	}

	ctx, cancel := context.WithCancel(context.Background())
	tunnelMu.Lock()
	tunnelGen++
	myGen, prevConnect := tunnelGen, connecting
	connecting, connectingIsTS = cancel, false
	tunnelMu.Unlock()
	zzIf(prevConnect != nil, func() { prevConnect() })
	tunnelOpMu.Lock()
	tunnelMu.Lock()
	stillCurrent := tunnelGen == myGen
	tunnelMu.Unlock()
	zzIf(stillCurrent, func() { stopTunnelInternalLocked() })
	tunnelOpMu.Unlock()
	if !stillCurrent || ctx.Err() != nil {
		cancel()
		return "", "", "", context.Canceled
	}

	outcome := dialTunnelRace(ctx, meshPeers, others, directTimeout, stagger, spec.DirectOnly)

	tunnelMu.Lock()
	zzIf(tunnelGen == myGen, func() { connecting, connectingIsTS = nil, false })
	stale := tunnelGen != myGen
	tunnelMu.Unlock()
	if outcome.err != nil {
		cancel()
		zzIf(outcome.closeClient != nil, func() { _ = outcome.closeClient() })
		return "", "", "", outcome.err
	}
	if stale || ctx.Err() != nil {
		cancel()
		zzIf(outcome.closeClient != nil, func() { _ = outcome.closeClient() })
		return "", "", "", context.Canceled
	}
	tunnelOpMu.Lock()
	defer tunnelOpMu.Unlock()
	var matchedPeerID string
	if pid, _, perr := tunnel.ParseMeshLink(outcome.matchedLink); perr == nil && pid != nil && !pid.IsZero() {
		matchedPeerID = pid.String()
	}
	localURL, tok, err := startTunnelServerForGenLocked(myGen, ctx, cancel, outcome.dial, outcome.closeClient, outcome.token, outcome.isTailscale, matchedPeerID, outcome.matchedLink)
	if err != nil {
		return "", "", "", err
	}
	return localURL, tok, outcome.matchedLink, nil
}

func dialTunnelRace(ctx context.Context, meshPeers []*raceMeshPeer, others []raceOtherTarget, directTimeout, stagger time.Duration, directOnly bool) raceDialOutcome {
	raceCtx, raceCancel := context.WithCancel(ctx)
	defer raceCancel()

	var sharedTr *tunnel.MeshTransport
	var sharedCloseOnce sync.Once
	closeShared := func() {
		if sharedTr != nil {
			sharedCloseOnce.Do(func() { _ = sharedTr.Close() })
		}
	}

	var directPeers []*raceMeshPeer
	var underlayPeers []*raceMeshPeer
	for _, mp := range meshPeers {
		if len(mp.directAddrs) > 0 {
			directPeers = append(directPeers, mp)
		}
		if !directOnly && mp.underlayURL != "" {
			underlayPeers = append(underlayPeers, mp)
		}
	}

	if len(directPeers) > 0 {
		tr, err := meshRaceTransportFn()
		if err == nil {
			sharedTr = tr
			for _, mp := range directPeers {
				sharedTr.Node().AddPeerHint(mp.peerID, mp.directAddrs...)
			}
		} else if len(underlayPeers) == 0 && len(others) == 0 {
			return raceDialOutcome{err: err}
		} else {
			directPeers = nil
		}
	}

	totalWorkers := len(directPeers) + len(underlayPeers) + len(others)
	if totalWorkers == 0 {
		closeShared()
		return raceDialOutcome{err: errors.New("no dialable tunnel candidates")}
	}

	resCh := make(chan raceDialOutcome, totalWorkers)
	directDone := make(chan struct{})

	if len(directPeers) > 0 {
		var directWG sync.WaitGroup
		directWG.Add(len(directPeers))
		go func() {
			directWG.Wait()
			close(directDone)
		}()
		for _, mp := range directPeers {
			peer := mp
			go func() {
				defer directWG.Done()
				dctx, dcancel := context.WithTimeout(raceCtx, directTimeout)
				defer dcancel()
				if _, err := sharedTr.Node().DialPeerDirect(dctx, peer.peerID); err != nil {
					resCh <- raceDialOutcome{err: err}
					return
				}
				resCh <- raceDialOutcome{
					dial:           sharedTr.DialFunc(peer.fullLink),
					closeClient:    sharedTr.Close,
					token:          peer.token,
					matchedLink:    peer.fullLink,
					usesSharedMesh: true,
				}
			}()
		}
	} else {
		close(directDone)
	}

	if !directOnly && (len(underlayPeers) > 0 || len(others) > 0) {
		go func() {
			if len(directPeers) > 0 {
				timer := time.NewTimer(stagger)
				select {
				case <-directDone:
					timer.Stop()
				case <-timer.C:
				case <-raceCtx.Done():
					timer.Stop()
					for range len(underlayPeers) + len(others) {
						resCh <- raceDialOutcome{err: raceCtx.Err()}
					}
					return
				}
			}
			for _, mp := range underlayPeers {
				peer := mp
				go func() {
					dial, closeFn, err := meshConnectFn(raceCtx, peer.underlayURL)
					if err != nil {
						resCh <- raceDialOutcome{err: err}
						return
					}
					resCh <- raceDialOutcome{
						dial:        dial,
						closeClient: closeFn,
						token:       peer.token,
						matchedLink: peer.fullLink,
					}
				}()
			}
			for _, ot := range others {
				target := ot
				go func() {
					if target.kind == "tailscale" {
						wctx, wcancel := context.WithTimeout(raceCtx, 15*time.Second)
						_, err := dialTailscaleCheck(wctx)
						wcancel()
						if err != nil {
							resCh <- raceDialOutcome{err: err}
							return
						}
						tsTarget := target.tsTarget
						resCh <- raceDialOutcome{
							dial:        func(dctx context.Context) (net.Conn, error) { return dialTailscale(dctx, tsTarget) },
							closeClient: func() error { return nil },
							token:       target.token,
							matchedLink: target.link,
							isTailscale: true,
						}
						return
					}
					dial, closeFn, err := tunnelConnectFn(raceCtx, target.link)
					if err != nil {
						resCh <- raceDialOutcome{err: err}
						return
					}
					resCh <- raceDialOutcome{
						dial:        dial,
						closeClient: closeFn,
						token:       target.token,
						matchedLink: target.link,
					}
				}()
			}
		}()
	}

	var winner *raceDialOutcome
	var lastErr error
	received := 0
	for received < totalWorkers {
		var out raceDialOutcome
		select {
		case out = <-resCh:
		case <-ctx.Done():
			raceCancel()
			if winner == nil {
				go func(rem int) {
					closeShared()
					for range rem {
						loser := <-resCh
						if loser.err == nil && loser.closeClient != nil && !loser.usesSharedMesh {
							_ = loser.closeClient()
						}
					}
				}(totalWorkers - received)
				return raceDialOutcome{err: ctx.Err()}
			}
			return *winner
		}
		received++
		if out.err == nil && out.dial != nil && winner == nil {
			w := out
			winner = &w
			raceCancel()
			go func(rem int, winnerUsesShared bool) {
				if !winnerUsesShared {
					closeShared()
				}
				for range rem {
					loser := <-resCh
					if loser.err == nil && loser.closeClient != nil && !loser.usesSharedMesh {
						_ = loser.closeClient()
					}
				}
			}(totalWorkers-received, winner.usesSharedMesh)
			return *winner
		}
		if out.err == nil && out.closeClient != nil && !out.usesSharedMesh {
			_ = out.closeClient()
		}
		if out.err != nil {
			lastErr = out.err
		}
	}
	closeShared()
	if lastErr == nil {
		lastErr = errors.New("all tunnel race candidates failed")
	}
	return raceDialOutcome{err: lastErr}
}
