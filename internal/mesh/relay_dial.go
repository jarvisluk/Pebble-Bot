package mesh

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"
)

const relayProbeTimeout = 1500 * time.Millisecond

func DialRelay(ctx context.Context, localPeer PeerID, rawSpec, authToken string) (RelayTransport, error) {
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
		return dialSingleRelay(ctx, localPeer, candidates[0], tok, false)
	}
	var errs []string
	for _, cand := range candidates {
		if ctx != nil && ctx.Err() != nil {
			errs = append(errs, ctx.Err().Error())
			break
		}
		rt, err := dialSingleRelay(ctx, localPeer, cand, tok, true)
		if err == nil {
			return rt, nil
		}
		errs = append(errs, fmt.Sprintf("%s: %v", cand, err))
	}
	return nil, fmt.Errorf("all mesh relays failed: %s", strings.Join(errs, "; "))
}
func dialSingleRelay(ctx context.Context, localPeer PeerID, spec, authToken string, probeUDP bool) (RelayTransport, error) {
	if isWSSRelayURL(spec) {
		return NewWSSRelayClient(ctx, localPeer, spec, WSSRelayClientOptions{AuthToken: authToken})
	}
	addr := strings.TrimSpace(spec)
	zzIf(strings.HasPrefix(strings.ToLower(addr), "udp://"), func() { addr = strings.TrimSpace(addr[len("udp://"):]) })
	uc, err := NewUDPRelayClientWithToken(localPeer, addr, authToken)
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
