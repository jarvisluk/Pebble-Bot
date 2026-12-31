package channel

import (
	"bot-hub/internal/harness"
	"cmp"
	"context"
	"net/http"
	"net/url"
	"strings"
	"time"
)

type harnessQuotasResponse struct {
	PeerID         string                 `json:"peerId,omitempty"`
	PeerName       string                 `json:"peerName,omitempty"`
	FetchedAt      string                 `json:"fetchedAt"`
	Quotas         []harness.HarnessQuota `json:"quotas"`
	AccountAliases map[string]string      `json:"accountAliases,omitempty"`
}

func mergeQuotaAccountAliases(remote, local map[string]string) map[string]string {
	if len(remote) == 0 && len(local) == 0 {
		return nil
	}
	out := make(map[string]string, len(remote)+len(local))
	for k, v := range remote {
		ck, cv := strings.TrimSpace(k), strings.TrimSpace(v)
		if ck != "" && cv != "" {
			out[ck] = cv
		}
	}
	for k, v := range local {
		ck, cv := strings.TrimSpace(k), strings.TrimSpace(v)
		if ck != "" && cv != "" {
			out[ck] = cv
		}
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

func (s *HTTPServer) handleHarnessQuotas(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	fresh := q.Get("fresh") == "1" || strings.EqualFold(q.Get("fresh"), "true")
	harnessKind := strings.TrimSpace(q.Get("harness"))
	localAliases := s.hub.GetQuotaAlertsConfig().AccountAliases

	peerID, isRemote, ok := s.resolveRemotePeerID(w, r)
	if !ok {
		return
	}
	if isRemote {
		ctx, cancel := context.WithTimeout(r.Context(), 25*time.Second)
		defer cancel()
		vals := url.Values{}
		if fresh {
			vals.Set("fresh", "1")
		}
		if harnessKind != "" {
			vals.Set("harness", harnessKind)
		}
		ep := "/api/harnesses/quota"
		if enc := vals.Encode(); enc != "" {
			ep += "?" + enc
		}
		var resp harnessQuotasResponse
		if err := s.callPeerJSON(ctx, peerID, http.MethodGet, ep, nil, &resp); err != nil {
			writePeerProxyError(w, err)
			return
		}
		resp.PeerID = cmp.Or(strings.TrimSpace(resp.PeerID), peerID)
		resp.PeerName = cmp.Or(strings.TrimSpace(resp.PeerName), s.resolvePeerDisplayName(peerID), resp.PeerID)
		for i := range resp.Quotas {
			if strings.TrimSpace(resp.Quotas[i].PeerID) == "" {
				resp.Quotas[i].PeerID = resp.PeerID
			}
			if strings.TrimSpace(resp.Quotas[i].PeerName) == "" {
				resp.Quotas[i].PeerName = resp.PeerName
			}
		}
		resp.AccountAliases = mergeQuotaAccountAliases(resp.AccountAliases, localAliases)
		writeJSON(w, http.StatusOK, resp)
		return
	}

	ctx, cancel := context.WithTimeout(r.Context(), 20*time.Second)
	defer cancel()
	quotas := s.hub.HarnessQuotas(ctx, harnessKind, fresh)
	selfID := strings.TrimSpace(s.selfHostID())
	selfName := cmp.Or(s.localDeviceDisplayName(), selfID)
	for i := range quotas {
		if strings.TrimSpace(quotas[i].PeerID) == "" {
			quotas[i].PeerID = selfID
		}
		if strings.TrimSpace(quotas[i].PeerName) == "" {
			quotas[i].PeerName = selfName
		}
	}
	writeJSON(w, http.StatusOK, harnessQuotasResponse{
		PeerID:         selfID,
		PeerName:       selfName,
		FetchedAt:      time.Now().UTC().Format(time.RFC3339),
		Quotas:         quotas,
		AccountAliases: mergeQuotaAccountAliases(nil, localAliases),
	})
}
