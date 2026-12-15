package protocol

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"testing"
)

func TestNormalizeProtocolAndParseClientMeta(t *testing.T) {
	t.Parallel()
	tbGotEq(t, NormalizeProtocol(0), 1, "NormalizeProtocol(0) = %d, want 1")
	tbGotEq(t, NormalizeProtocol(-3), 1, "NormalizeProtocol(-3) = %d, want 1")
	tbGotEq(t, NormalizeProtocol(2), 2, "NormalizeProtocol(2) = %d, want 2")
	req := httptest.NewRequest(http.MethodGet, "/api/bots", nil)
	if meta := ParseClientMeta(req); meta.ProtocolVersion != 1 || meta.Declared {
		t.Fatalf("expected legacy default protocol 1 (declared=false), got %+v", meta)
	}
	req.Header.Set(HeaderProtocol, "2")
	req.Header.Set(HeaderClient, "apple")
	req.Header.Set(HeaderVersion, "1.0.0")
	meta := ParseClientMeta(req)
	tbFailIf(t, meta.ProtocolVersion != 2 || !meta.Declared || meta.Client != "apple" || meta.Version != "1.0.0", "unexpected parsed meta: %+v", meta)
	qReq := httptest.NewRequest(http.MethodGet, "/api/desktop/stream/ws?proto=2", nil)
	if qMeta := ParseClientMeta(qReq); qMeta.ProtocolVersion != 2 || !qMeta.Declared {
		t.Fatalf("expected query proto=2 (declared=true), got %+v", qMeta)
	}
	badReq := httptest.NewRequest(http.MethodGet, "/api/bots", nil)
	badReq.Header.Set(HeaderProtocol, "not-a-number")
	if bMeta := ParseClientMeta(badReq); bMeta.ProtocolVersion != 1 || bMeta.Declared {
		t.Fatalf("expected invalid header fallback to 1 (declared=false), got %+v", bMeta)
	}
}
func TestCheckClientAndNodeProtocol(t *testing.T) {
	t.Parallel()
	omitted := ParseClientMeta(httptest.NewRequest(http.MethodGet, "/api/bots", nil))
	tbMustf(t, CheckClientProtocol(omitted), "omitted client proto should be allowed, got %v")
	tbMustf(t, CheckNodeProtocol(omitted, 0), "omitted node proto should be allowed, got %v")
	for _, r := range []*http.Request{
		httptest.NewRequest(http.MethodGet, "/api/events?proto=1", nil),
		func() *http.Request {
			req := httptest.NewRequest(http.MethodGet, "/api/bots", nil)
			req.Header.Set(HeaderProtocol, "1")
			return req
		}(),
		httptest.NewRequest(http.MethodGet, "/api/bots?proto=0", nil),
	} {
		err := CheckClientProtocol(ParseClientMeta(r))
		tbLazyF(t, err == nil, "expected CheckClientProtocol error for %s", func() []any { return []any{r.URL.String()} })
		payload := WriteErrorPayload(err)
		tbFailIf(t, payload["code"] != ErrCodeProtocolUpgradeRequired || payload["minProtocol"] != MinClientProtocol, "unexpected client upgrade payload: %+v", payload)
	}
	for _, rawURL := range []string{"/api/events?proto=2", "/api/events?proto=3"} {
		tbMustf(t, CheckClientProtocol(ParseClientMeta(httptest.NewRequest(http.MethodGet, rawURL, nil))), "expected %s to be allowed, got %v", rawURL)
	}
	tbFailNowIf(t, CheckNodeProtocol(ParseClientMeta(httptest.NewRequest(http.MethodGet, "/api/nodes/ws?proto=1", nil)), 0) == nil, "expected CheckNodeProtocol rejection for ?proto=1")
	if err := CheckNodeProtocol(omitted, 1); err == nil {
		t.Fatal("expected CheckNodeProtocol rejection for explicit body protocolVersion=1")
	} else {
		payload := WriteErrorPayload(err)
		tbFailIf(t, payload["code"] != ErrCodeProtocolUpgradeRequired || payload["minProtocol"] != MinNodeProtocol, "unexpected node upgrade payload: %+v", payload)
	}
	tbMustf(t, CheckNodeProtocol(ParseClientMeta(httptest.NewRequest(http.MethodGet, "/api/nodes/ws?proto=2", nil)), 2), "expected node proto=2 to be allowed, got %v")
}
func TestCapabilityNormalizationAndBuilders(t *testing.T) {
	t.Parallel()
	norm := NormalizeCapabilities([]string{" b ", "", "a", "b", "c"})
	tbFailIf(t, !slices.Equal(norm, []string{"a", "b", "c"}), "unexpected NormalizeCapabilities: %v", norm)
	tbFailIf(t, !HasCapability(norm, "b") || HasCapability(norm, "d") || HasCapability(norm, ""), "unexpected HasCapability results for %v", norm)
	noVirt := ServerCapabilities(false)
	tbFailIf(t, HasCapability(noVirt, CapDesktopVirtualSlots), "did not expect virtual slots capability when disabled: %v", noVirt)
	tbFailIf(t, !HasCapability(noVirt, CapBotDesktopBinding) || !HasCapability(noVirt, CapDesktopWSH264), "expected core server capabilities in %v", noVirt)
	tbLazyF(t, HasCapability(noVirt, CapDesktopWSHEVC) != HostSupportsDesktopWSHEVC(), "CapDesktopWSHEVC presence=%v, want HostSupportsDesktopWSHEVC()=%v", func() []any { return []any{HasCapability(noVirt, CapDesktopWSHEVC), HostSupportsDesktopWSHEVC()} })
	noHEVC := ServerCapabilitiesWithOptions(ServerCapabilitiesOptions{VirtualSupported: false, HEVCSupported: false})
	tbFailIf(t, HasCapability(noHEVC, CapDesktopWSHEVC), "did not expect %s when HEVCSupported=false: %v", CapDesktopWSHEVC, noHEVC)
	tbFailIf(t, !HasCapability(noHEVC, CapDesktopWSH264), "expected %s to remain advertised when HEVCSupported=false", CapDesktopWSH264)
	withHEVC := ServerCapabilitiesWithOptions(ServerCapabilitiesOptions{VirtualSupported: false, HEVCSupported: true})
	tbFailIf(t, !HasCapability(withHEVC, CapDesktopWSHEVC), "expected %s when HEVCSupported=true: %v", CapDesktopWSHEVC, withHEVC)
	infoNoHEVC := BuildServerInfoWithOptions(ServerCapabilitiesOptions{VirtualSupported: true, HEVCSupported: false})
	tbFailIf(t, infoNoHEVC.MinClientProtocol != MinClientProtocol || infoNoHEVC.MinNodeProtocol != MinNodeProtocol, "unexpected server info min protocols: %+v", infoNoHEVC)
	tbLazyF(t, HasCapability(infoNoHEVC.Capabilities, CapDesktopWSHEVC) || !HasCapability(infoNoHEVC.Capabilities, CapDesktopVirtualSlots), "unexpected BuildServerInfoWithOptions capabilities: %v", func() []any { return []any{infoNoHEVC.Capabilities} })
	withVirt := ServerCapabilities(true)
	tbFailIf(t, !HasCapability(withVirt, CapDesktopVirtualSlots), "expected virtual slots capability when enabled: %v", withVirt)
	daemonCaps := DaemonCapabilities()
	for _, want := range []string{CapDaemonFailover, CapDaemonLocalNode, CapDaemonTailscale} {
		tbFailIf(t, !HasCapability(daemonCaps, want), "missing daemon capability %q in %v", want, daemonCaps)
	}
}
func TestWriteErrorPayload(t *testing.T) {
	t.Parallel()
	wrapped := fmt.Errorf("outer: %w", &UpgradeError{Code: ErrCodeNodeUpgradeRequired, Message: "upgrade node", RequiredCapability: CapNodeVirtualSlots, MinProtocol: CurrentProtocol})
	payload := WriteErrorPayload(wrapped)
	tbFailIf(t, payload["error"] != "upgrade node" || payload["code"] != ErrCodeNodeUpgradeRequired || payload["requiredCapability"] != CapNodeVirtualSlots || payload["minProtocol"] != CurrentProtocol, "unexpected error payload: %+v", payload)
}
func TestDesktopV2CapabilitiesAndRollbackSwitch(t *testing.T) {
	tbFailIf(t, CapDesktopV2 != "desktop.v2" || CapDesktopV2HEVC != "desktop.v2_hevc" || CapDesktopV2RemoteVideo != "desktop.v2_remote_video" || CapNodeDesktopV2Video != "node.desktop_v2_video", "unexpected desktop v2 capability constants")
	t.Setenv("PEBBLE_DESKTOP_V2", "")
	tbFailNowIf(t, !DesktopV2Enabled(), "expected DesktopV2Enabled()=true when PEBBLE_DESKTOP_V2 is empty")
	noHEVC := ServerCapabilitiesWithOptions(ServerCapabilitiesOptions{VirtualSupported: false, HEVCSupported: false})
	tbFailIf(t, !HasCapability(noHEVC, CapDesktopV2) || !HasCapability(noHEVC, CapDesktopV2RemoteVideo), "expected v2 capabilities by default, got %v", noHEVC)
	tbFailIf(t, HasCapability(noHEVC, CapDesktopV2HEVC), "did not expect %s when HEVCSupported=false: %v", CapDesktopV2HEVC, noHEVC)
	withHEVC := ServerCapabilitiesWithOptions(ServerCapabilitiesOptions{VirtualSupported: true, HEVCSupported: true})
	for _, want := range []string{CapDesktopV2, CapDesktopV2HEVC, CapDesktopV2RemoteVideo, CapDesktopVirtualSlots} {
		tbFailIf(t, !HasCapability(withHEVC, want), "expected capability %q in %v", want, withHEVC)
	}
	for _, offVal := range []string{"0", "false", "OFF", " 0 "} {
		t.Setenv("PEBBLE_DESKTOP_V2", offVal)
		tbFailIf(t, DesktopV2Enabled(), "expected DesktopV2Enabled()=false for PEBBLE_DESKTOP_V2=%q", offVal)
		rolledBack := ServerCapabilitiesWithOptions(ServerCapabilitiesOptions{VirtualSupported: true, HEVCSupported: true})
		for _, suppressed := range []string{CapDesktopV2, CapDesktopV2HEVC, CapDesktopV2RemoteVideo} {
			tbFailIf(t, HasCapability(rolledBack, suppressed), "expected %q to be suppressed when PEBBLE_DESKTOP_V2=%q, got %v", suppressed, offVal, rolledBack)
		}
		for _, v1Keep := range []string{CapDesktopWSH264, CapDesktopWSHEVC, CapDesktopRemoteWSVideo} {
			tbFailIf(t, !HasCapability(rolledBack, v1Keep), "expected v1 capability %q to remain when PEBBLE_DESKTOP_V2=%q, got %v", v1Keep, offVal, rolledBack)
		}
	}
	t.Setenv("PEBBLE_DESKTOP_V2", "1")
	tbFailNowIf(t, !DesktopV2Enabled(), "expected DesktopV2Enabled()=true when PEBBLE_DESKTOP_V2=1")
	reEnabled := BuildServerInfoWithOptions(ServerCapabilitiesOptions{HEVCSupported: true})
	tbLazyF(t, !HasCapability(reEnabled.Capabilities, CapDesktopV2) || !HasCapability(reEnabled.Capabilities, CapDesktopV2HEVC), "expected v2 capabilities re-enabled, got %v", func() []any { return []any{reEnabled.Capabilities} })
	rawEmpty := tbVal(json.Marshal(reEnabled))(t, "marshal ServerInfo without HostID: %v")
	var mEmpty map[string]any
	tbMustf(t, json.Unmarshal(rawEmpty, &mEmpty), "unmarshal ServerInfo without HostID: %v")
	if _, exists := mEmpty["hostId"]; exists {
		t.Fatalf("expected hostId to be omitted when empty, got %s", string(rawEmpty))
	}
	reEnabled.HostID = "macbook-pro"
	rawWithHost := tbVal(json.Marshal(reEnabled))(t, "marshal ServerInfo with HostID: %v")
	var decoded ServerInfo
	tbMustf(t, json.Unmarshal(rawWithHost, &decoded), "unmarshal ServerInfo with HostID: %v")
	tbFailIf(t, decoded.HostID != "macbook-pro", "decoded HostID = %q, want %q (json=%s)", decoded.HostID, "macbook-pro", string(rawWithHost))
}
func TestPriorityTierNormalizationAndWeights(t *testing.T) {
	t.Parallel()
	cases := []struct {
		raw, wantNorm, wantEff string
		wantWeight             int
		wantErr                bool
	}{{raw: "", wantNorm: "", wantEff: PeerPriorityStandard, wantWeight: DefaultWeightStandard}, {raw: " primary ", wantNorm: PeerPriorityPrimary, wantEff: PeerPriorityPrimary, wantWeight: DefaultWeightPrimary}, {raw: "STANDARD", wantNorm: PeerPriorityStandard, wantEff: PeerPriorityStandard, wantWeight: DefaultWeightStandard}, {raw: "on_demand", wantNorm: PeerPriorityOnDemand, wantEff: PeerPriorityOnDemand, wantWeight: DefaultWeightOnDemand}, {raw: "Client_Only", wantNorm: PeerPriorityClientOnly, wantEff: PeerPriorityClientOnly, wantWeight: DefaultWeightClientOnly}, {raw: "master", wantErr: true, wantEff: PeerPriorityStandard, wantWeight: DefaultWeightStandard}}
	for _, tc := range cases {
		norm, err := NormalizePriorityTier(tc.raw)
		if tc.wantErr {
			tbLazyF(t, err == nil, "NormalizePriorityTier(%q) expected error, got %q", func() []any { return []any{tc.raw, norm} })
		} else {
			tbLazyF(t, err != nil || norm != tc.wantNorm, "NormalizePriorityTier(%q) = (%q, %v), want (%q, nil)", func() []any { return []any{tc.raw, norm, err, tc.wantNorm} })
		}
		if eff := EffectivePriorityTier(tc.raw); eff != tc.wantEff {
			t.Fatalf("EffectivePriorityTier(%q) = %q, want %q", tc.raw, eff, tc.wantEff)
		}
		if w := DefaultPriorityWeight(tc.raw); w != tc.wantWeight {
			t.Fatalf("DefaultPriorityWeight(%q) = %d, want %d", tc.raw, w, tc.wantWeight)
		}
	}
	tbGotEq(t, EffectivePriorityWeight(PeerPriorityStandard, 85), 85, "EffectivePriorityWeight(standard, 85) = %d, want 85")
	tbGotEq(t, EffectivePriorityWeight(PeerPriorityClientOnly, 500), 0, "EffectivePriorityWeight(client_only, 500) = %d, want 0")
	if got := EffectivePriorityWeight(PeerPriorityPrimary, MaxPeerPriorityWeight+99); got != MaxPeerPriorityWeight {
		t.Fatalf("expected weight clamped to %d, got %d", MaxPeerPriorityWeight, got)
	}
	tbMustf(t, ValidatePriorityWeight(0), "ValidatePriorityWeight(0) failed: %v")
	tbFailNowIf(t, ValidatePriorityWeight(-1) == nil, "expected negative priorityWeight to fail validation")
	tbFailNowIf(t, ValidatePriorityWeight(MaxPeerPriorityWeight+1) == nil, "expected excessive priorityWeight to fail validation")
	tbFailIf(t, !HasCapability(ServerCapabilities(false), CapExecPlane), "expected %s in ServerCapabilities", CapExecPlane)
}
func TestVersionCompatEvaluation(t *testing.T) {
	t.Parallel()
	tbFailNowIf(t, !IsVersionNewer("0.2.0", "0.1.0") || IsVersionNewer("0.1.0", "0.2.0") || IsVersionNewer("0.2.0", "0.2.0"), "unexpected IsVersionNewer results")
	tbFailNowIf(t, !IsVersionNewer("0.2.0", "0.2.0-rc.1") || !IsVersionNewer("0.2.0-rc.2", "0.2.0-rc.1"), "unexpected prerelease IsVersionNewer results")
	res := EvaluatePeerCompat("0.1.0", "0.1.0", "0.3.0", "0.2.0")
	tbFailIf(t, res.Status != CompatIncompatible || res.Reason != ErrCodePeerVersionTooOld || res.RequiredVersion != "0.2.0", "unexpected peer-too-old compat: %+v", res)
	res = EvaluatePeerCompat("0.4.0", "0.3.0", "0.2.0", "0.1.0")
	tbFailIf(t, res.Status != CompatIncompatible || res.Reason != ErrCodeLocalVersionTooOld || res.RequiredVersion != "0.3.0", "unexpected local-too-old compat: %+v", res)
	res = EvaluatePeerCompat("0.2.0", "0.1.0", "0.3.0", "0.2.0")
	tbFailIf(t, res.Status != CompatOutdated || res.RequiredVersion != "0.3.0", "unexpected outdated compat: %+v", res)
	res = EvaluatePeerCompat("0.3.0", "0.2.0", "0.3.0", "0.2.0")
	tbFailIf(t, res.Status != CompatCompatible, "unexpected equal compat: %+v", res)
	nres := EvaluateNodeCompat("0.1.0", "0.3.0", "0.2.0")
	tbFailIf(t, nres.Status != CompatIncompatible || nres.Reason != ErrCodeNodeVersionTooOld || nres.RequiredVersion != "0.2.0", "unexpected node-too-old compat: %+v", nres)
	nres = EvaluateNodeCompat("0.2.0", "0.3.0", "0.2.0")
	tbFailIf(t, nres.Status != CompatOutdated || nres.RequiredVersion != "0.3.0", "unexpected node-outdated compat: %+v", nres)
	if err := CheckPeerVersion("0.1.0", "0.2.0"); err == nil {
		t.Fatal("expected CheckPeerVersion error")
	} else {
		p := WriteErrorPayload(err)
		tbFailIf(t, p["code"] != ErrCodePeerVersionTooOld || p["minVersion"] != "0.2.0" || p["currentVersion"] != "0.1.0", "unexpected peer version error payload: %+v", p)
	}
}
