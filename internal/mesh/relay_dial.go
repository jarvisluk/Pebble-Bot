package mesh

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"
)

const (
	relayProbeTimeout  = 1500 * time.Millisecond
	relayRaceStagger   = 5 * time.Millisecond
	relayPriorityGrace = 5 * time.Millisecond
)

func DialRelay(ctx context.Context, localPeer PeerID, rawSpec, authToken string) (RelayTransport, error) {
	return dialRelayWithOptionalIdentity(ctx, localPeer, nil, rawSpec, authToken)
}
func DialRelayWithIdentity(ctx context.Context, id *Identity, rawSpec, authToken string) (RelayTransport, error) {
	if id == nil || id.PeerID.IsZero() {
		return nil, ErrInvalidPeerID
	}
	return dialRelayWithOptionalIdentity(ctx, id.PeerID, id, rawSpec, authToken)
}
func dialRelayWithOptionalIdentity(ctx context.Context, localPeer PeerID, id *Identity, rawSpec, authToken string) (RelayTransport, error) {
	if localPeer.IsZero() {
		return nil, ErrInvalidPeerID
	}
	parts := strings.Split(rawSpec, ",")
	candidates := make([]string, 0, len(parts))
	for _, part := range parts {
		trimmed := strings.TrimSpace(part)
		zzIf(trimmed != "", func() { candidates = append(candidates, trimmed) })
	}
	if len(candidates) == 0 {
		return nil, errors.New("empty mesh relay spec")
	}
	tok := strings.TrimSpace(authToken)
	if len(candidates) == 1 {
		return dialSingleRelay(ctx, localPeer, id, candidates[0], tok, false)
	}
	return dialRelayRace(ctx, localPeer, id, candidates, tok)
}

type relayDialResult struct {
	idx  int
	cand string
	rt   RelayTransport
	err  error
}

// dialRelayRace implements Happy-Eyeballs staggered parallel probing across relay candidates.
// Candidate 0 (typically UDP) starts immediately; lower-priority fallbacks (typically WSS/TCP-443)
// launch after a brief stagger (or immediately on earlier failure) and win after a tiny priority
// grace window if higher-priority UDP is blackholed by an enterprise firewall.
func dialRelayRace(ctx context.Context, localPeer PeerID, id *Identity, candidates []string, authToken string) (RelayTransport, error) {
	base := ctx
	if base == nil {
		base = context.Background()
	}
	if err := base.Err(); err != nil {
		return nil, err
	}

	raceCtx, raceCancel := context.WithCancel(base)
	n := len(candidates)
	resCh := make(chan relayDialResult, n)
	failedCh := make([]chan struct{}, n)
	for i := range failedCh {
		failedCh[i] = make(chan struct{})
	}

	for i, cand := range candidates {
		go func(idx int, spec string) {
			if idx > 0 {
				delay := relayRaceStagger * time.Duration(idx)
				timer := time.NewTimer(delay)
				select {
				case <-raceCtx.Done():
					timer.Stop()
					resCh <- relayDialResult{idx: idx, cand: spec, err: raceCtx.Err()}
					return
				case <-failedCh[idx-1]:
					timer.Stop()
				case <-timer.C:
				}
			}
			rt, err := dialSingleRelay(raceCtx, localPeer, id, spec, authToken, true)
			if err != nil {
				close(failedCh[idx])
			}
			resCh <- relayDialResult{idx: idx, cand: spec, rt: rt, err: err}
		}(i, cand)
	}

	var (
		bestIdx     = -1
		bestRT      RelayTransport
		completed   = 0
		failed      = make([]bool, n)
		errs        = make([]string, n)
		graceTimer  *time.Timer
		graceCh     <-chan time.Time
	)

	higherAllFailed := func(idx int) bool {
		for j := 0; j < idx; j++ {
			if !failed[j] {
				return false
			}
		}
		return true
	}

	finishWith := func(winner RelayTransport) RelayTransport {
		if graceTimer != nil {
			graceTimer.Stop()
		}
		raceCancel()
		// If a UDP relay won and a WSS candidate was also configured, attach it as
		// a warm-standby fallback so DPI UDP throttling can steer to WSS instantly.
		if uc, ok := winner.(*UDPRelayClient); ok && uc != nil {
			for _, cand := range candidates {
				if isWSSRelayURL(cand) {
					uc.AttachWSSFallback(cand, authToken, id)
					break
				}
			}
		}
		// Drain remaining in-flight goroutines in background so any late winners are closed cleanly.
		remaining := n - completed
		if remaining > 0 {
			go func() {
				for k := 0; k < remaining; k++ {
					r := <-resCh
					if r.err == nil && r.rt != nil {
						_ = r.rt.Close()
					}
				}
			}()
		}
		return winner
	}

	for completed < n {
		select {
		case r := <-resCh:
			completed++
			if r.err == nil && r.rt != nil {
				if bestIdx == -1 || r.idx < bestIdx {
					if bestRT != nil {
						_ = bestRT.Close()
					}
					bestIdx = r.idx
					bestRT = r.rt
				} else {
					_ = r.rt.Close()
				}
				if higherAllFailed(bestIdx) {
					return finishWith(bestRT), nil
				}
				if graceTimer == nil {
					graceTimer = time.NewTimer(relayPriorityGrace)
					graceCh = graceTimer.C
				}
			} else {
				failed[r.idx] = true
				errs[r.idx] = fmt.Sprintf("%s: %v", r.cand, r.err)
				if bestRT != nil && higherAllFailed(bestIdx) {
					return finishWith(bestRT), nil
				}
			}
		case <-graceCh:
			if bestRT != nil {
				return finishWith(bestRT), nil
			}
		case <-base.Done():
			if bestRT != nil {
				return finishWith(bestRT), nil
			}
			raceCancel()
			remaining := n - completed
			if remaining > 0 {
				go func() {
					for k := 0; k < remaining; k++ {
						r := <-resCh
						if r.rt != nil {
							_ = r.rt.Close()
						}
					}
				}()
			}
			return nil, fmt.Errorf("all mesh relays failed: %w", base.Err())
		}
	}

	if bestRT != nil {
		return finishWith(bestRT), nil
	}
	raceCancel()
	nonEmpty := make([]string, 0, len(errs))
	for _, e := range errs {
		if e != "" {
			nonEmpty = append(nonEmpty, e)
		}
	}
	return nil, fmt.Errorf("all mesh relays failed: %s", strings.Join(nonEmpty, "; "))
}

func dialSingleRelay(ctx context.Context, localPeer PeerID, id *Identity, spec, authToken string, probeUDP bool) (RelayTransport, error) {
	if isWSSRelayURL(spec) {
		wc, err := NewWSSRelayClient(ctx, localPeer, spec, WSSRelayClientOptions{AuthToken: authToken, Identity: id, Stripes: 2})
		if err != nil {
			return nil, err
		}
		return wc, nil
	}
	addr := strings.TrimSpace(spec)
	zzIf(strings.HasPrefix(strings.ToLower(addr), "udp://"), func() { addr = strings.TrimSpace(addr[len("udp://"):]) })
	var (
		uc  *UDPRelayClient
		err error
	)
	if id != nil {
		uc, err = NewUDPRelayClientWithIdentity(id, addr, authToken)
	} else {
		uc, err = NewUDPRelayClientWithToken(localPeer, addr, authToken)
	}
	if err != nil {
		return nil, err
	}
	if probeUDP {
		base := ctx
		zzIf(base == nil, func() { base = context.Background() })
		pctx, cancel := context.WithTimeout(base, relayProbeTimeout)
		perr := uc.WaitRegistered(pctx)
		cancel()
		if perr != nil {
			_ = uc.Close()
			return nil, fmt.Errorf("udp relay probe %s: %w", addr, perr)
		}
	}
	return uc, nil
}
