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
	if got := NormalizeProtocol(0); got != 1 {
		t.Fatalf("NormalizeProtocol(0) = %d, want 1", got)
	}
	if got := NormalizeProtocol(-3); got != 1 {
		t.Fatalf("NormalizeProtocol(-3) = %d, want 1", got)
	}
	if got := NormalizeProtocol(2); got != 2 {
		t.Fatalf("NormalizeProtocol(2) = %d, want 2", got)
	}

	req := httptest.NewRequest(http.MethodGet, "/api/bots", nil)
	if meta := ParseClientMeta(req); meta.ProtocolVersion != 1 || meta.Declared {
		t.Fatalf("expected legacy default protocol 1 (declared=false), got %+v", meta)
	}

	req.Header.Set(HeaderProtocol, "2")
	req.Header.Set(HeaderClient, "apple")
	req.Header.Set(HeaderVersion, "1.0.0")
	meta := ParseClientMeta(req)
	if meta.ProtocolVersion != 2 || !meta.Declared || meta.Client != "apple" || meta.Version != "1.0.0" {
		t.Fatalf("unexpected parsed meta: %+v", meta)
	}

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
	if err := CheckClientProtocol(omitted); err != nil {
		t.Fatalf("omitted client proto should be allowed, got %v", err)
	}
	if err := CheckNodeProtocol(omitted, 0); err != nil {
		t.Fatalf("omitted node proto should be allowed, got %v", err)
	}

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
		if err == nil {
			t.Fatalf("expected CheckClientProtocol error for %s", r.URL.String())
		}
		payload := WriteErrorPayload(err)
		if payload["code"] != ErrCodeProtocolUpgradeRequired || payload["minProtocol"] != MinClientProtocol {
			t.Fatalf("unexpected client upgrade payload: %+v", payload)
		}
	}

	for _, rawURL := range []string{"/api/events?proto=2", "/api/events?proto=3"} {
		if err := CheckClientProtocol(ParseClientMeta(httptest.NewRequest(http.MethodGet, rawURL, nil))); err != nil {
			t.Fatalf("expected %s to be allowed, got %v", rawURL, err)
		}
	}

	if err := CheckNodeProtocol(ParseClientMeta(httptest.NewRequest(http.MethodGet, "/api/nodes/ws?proto=1", nil)), 0); err == nil {
		t.Fatal("expected CheckNodeProtocol rejection for ?proto=1")
	}
	if err := CheckNodeProtocol(omitted, 1); err == nil {
		t.Fatal("expected CheckNodeProtocol rejection for explicit body protocolVersion=1")
	} else {
		payload := WriteErrorPayload(err)
		if payload["code"] != ErrCodeProtocolUpgradeRequired || payload["minProtocol"] != MinNodeProtocol {
			t.Fatalf("unexpected node upgrade payload: %+v", payload)
		}
	}
	if err := CheckNodeProtocol(ParseClientMeta(httptest.NewRequest(http.MethodGet, "/api/nodes/ws?proto=2", nil)), 2); err != nil {
		t.Fatalf("expected node proto=2 to be allowed, got %v", err)
	}
}

func TestCapabilityNormalizationAndBuilders(t *testing.T) {
	t.Parallel()
	norm := NormalizeCapabilities([]string{" b ", "", "a", "b", "c"})
	if !slices.Equal(norm, []string{"a", "b", "c"}) {
		t.Fatalf("unexpected NormalizeCapabilities: %v", norm)
	}
	if !HasCapability(norm, "b") || HasCapability(norm, "d") || HasCapability(norm, "") {
		t.Fatalf("unexpected HasCapability results for %v", norm)
	}

	noVirt := ServerCapabilities(false)
	if HasCapability(noVirt, CapDesktopVirtualSlots) {
		t.Fatalf("did not expect virtual slots capability when disabled: %v", noVirt)
	}
	if !HasCapability(noVirt, CapBotDesktopBinding) || !HasCapability(noVirt, CapDesktopWSH264) {
		t.Fatalf("expected core server capabilities in %v", noVirt)
	}
	if HasCapability(noVirt, CapDesktopWSHEVC) != HostSupportsDesktopWSHEVC() {
		t.Fatalf("CapDesktopWSHEVC presence=%v, want HostSupportsDesktopWSHEVC()=%v",
			HasCapability(noVirt, CapDesktopWSHEVC), HostSupportsDesktopWSHEVC())
	}

	noHEVC := ServerCapabilitiesWithOptions(ServerCapabilitiesOptions{VirtualSupported: false, HEVCSupported: false})
	if HasCapability(noHEVC, CapDesktopWSHEVC) {
		t.Fatalf("did not expect %s when HEVCSupported=false: %v", CapDesktopWSHEVC, noHEVC)
	}
	if !HasCapability(noHEVC, CapDesktopWSH264) {
		t.Fatalf("expected %s to remain advertised when HEVCSupported=false", CapDesktopWSH264)
	}

	withHEVC := ServerCapabilitiesWithOptions(ServerCapabilitiesOptions{VirtualSupported: false, HEVCSupported: true})
	if !HasCapability(withHEVC, CapDesktopWSHEVC) {
		t.Fatalf("expected %s when HEVCSupported=true: %v", CapDesktopWSHEVC, withHEVC)
	}

	infoNoHEVC := BuildServerInfoWithOptions(ServerCapabilitiesOptions{VirtualSupported: true, HEVCSupported: false})
	if infoNoHEVC.MinClientProtocol != MinClientProtocol || infoNoHEVC.MinNodeProtocol != MinNodeProtocol {
		t.Fatalf("unexpected server info min protocols: %+v", infoNoHEVC)
	}
	if HasCapability(infoNoHEVC.Capabilities, CapDesktopWSHEVC) || !HasCapability(infoNoHEVC.Capabilities, CapDesktopVirtualSlots) {
		t.Fatalf("unexpected BuildServerInfoWithOptions capabilities: %v", infoNoHEVC.Capabilities)
	}

	withVirt := ServerCapabilities(true)
	if !HasCapability(withVirt, CapDesktopVirtualSlots) {
		t.Fatalf("expected virtual slots capability when enabled: %v", withVirt)
	}

	daemonCaps := DaemonCapabilities()
	for _, want := range []string{CapDaemonFailover, CapDaemonLocalNode, CapDaemonTailscale} {
		if !HasCapability(daemonCaps, want) {
			t.Fatalf("missing daemon capability %q in %v", want, daemonCaps)
		}
	}
}

func TestWriteErrorPayload(t *testing.T) {
	t.Parallel()
	wrapped := fmt.Errorf("outer: %w", &UpgradeError{
		Code:               ErrCodeNodeUpgradeRequired,
		Message:            "upgrade node",
		RequiredCapability: CapNodeVirtualSlots,
		MinProtocol:        CurrentProtocol,
	})
	payload := WriteErrorPayload(wrapped)
	if payload["error"] != "upgrade node" || payload["code"] != ErrCodeNodeUpgradeRequired ||
		payload["requiredCapability"] != CapNodeVirtualSlots || payload["minProtocol"] != CurrentProtocol {
		t.Fatalf("unexpected error payload: %+v", payload)
	}
}

func TestDesktopV2CapabilitiesAndRollbackSwitch(t *testing.T) {
	if CapDesktopV2 != "desktop.v2" ||
		CapDesktopV2HEVC != "desktop.v2_hevc" ||
		CapDesktopV2RemoteVideo != "desktop.v2_remote_video" ||
		CapNodeDesktopV2Video != "node.desktop_v2_video" {
		t.Fatalf("unexpected desktop v2 capability constants")
	}

	t.Setenv("PEBBLE_DESKTOP_V2", "")
	if !DesktopV2Enabled() {
		t.Fatal("expected DesktopV2Enabled()=true when PEBBLE_DESKTOP_V2 is empty")
	}
	noHEVC := ServerCapabilitiesWithOptions(ServerCapabilitiesOptions{VirtualSupported: false, HEVCSupported: false})
	if !HasCapability(noHEVC, CapDesktopV2) || !HasCapability(noHEVC, CapDesktopV2RemoteVideo) {
		t.Fatalf("expected v2 capabilities by default, got %v", noHEVC)
	}
	if HasCapability(noHEVC, CapDesktopV2HEVC) {
		t.Fatalf("did not expect %s when HEVCSupported=false: %v", CapDesktopV2HEVC, noHEVC)
	}

	withHEVC := ServerCapabilitiesWithOptions(ServerCapabilitiesOptions{VirtualSupported: true, HEVCSupported: true})
	for _, want := range []string{CapDesktopV2, CapDesktopV2HEVC, CapDesktopV2RemoteVideo, CapDesktopVirtualSlots} {
		if !HasCapability(withHEVC, want) {
			t.Fatalf("expected capability %q in %v", want, withHEVC)
		}
	}

	for _, offVal := range []string{"0", "false", "OFF", " 0 "} {
		t.Setenv("PEBBLE_DESKTOP_V2", offVal)
		if DesktopV2Enabled() {
			t.Fatalf("expected DesktopV2Enabled()=false for PEBBLE_DESKTOP_V2=%q", offVal)
		}
		rolledBack := ServerCapabilitiesWithOptions(ServerCapabilitiesOptions{VirtualSupported: true, HEVCSupported: true})
		for _, suppressed := range []string{CapDesktopV2, CapDesktopV2HEVC, CapDesktopV2RemoteVideo} {
			if HasCapability(rolledBack, suppressed) {
				t.Fatalf("expected %q to be suppressed when PEBBLE_DESKTOP_V2=%q, got %v", suppressed, offVal, rolledBack)
			}
		}
		for _, v1Keep := range []string{CapDesktopWSH264, CapDesktopWSHEVC, CapDesktopRemoteWSVideo} {
			if !HasCapability(rolledBack, v1Keep) {
				t.Fatalf("expected v1 capability %q to remain when PEBBLE_DESKTOP_V2=%q, got %v", v1Keep, offVal, rolledBack)
			}
		}
	}

	t.Setenv("PEBBLE_DESKTOP_V2", "1")
	if !DesktopV2Enabled() {
		t.Fatal("expected DesktopV2Enabled()=true when PEBBLE_DESKTOP_V2=1")
	}
	reEnabled := BuildServerInfoWithOptions(ServerCapabilitiesOptions{HEVCSupported: true})
	if !HasCapability(reEnabled.Capabilities, CapDesktopV2) || !HasCapability(reEnabled.Capabilities, CapDesktopV2HEVC) {
		t.Fatalf("expected v2 capabilities re-enabled, got %v", reEnabled.Capabilities)
	}

	rawEmpty, err := json.Marshal(reEnabled)
	if err != nil {
		t.Fatalf("marshal ServerInfo without HostID: %v", err)
	}
	var mEmpty map[string]any
	if err := json.Unmarshal(rawEmpty, &mEmpty); err != nil {
		t.Fatalf("unmarshal ServerInfo without HostID: %v", err)
	}
	if _, exists := mEmpty["hostId"]; exists {
		t.Fatalf("expected hostId to be omitted when empty, got %s", string(rawEmpty))
	}

	reEnabled.HostID = "macbook-pro"
	rawWithHost, err := json.Marshal(reEnabled)
	if err != nil {
		t.Fatalf("marshal ServerInfo with HostID: %v", err)
	}
	var decoded ServerInfo
	if err := json.Unmarshal(rawWithHost, &decoded); err != nil {
		t.Fatalf("unmarshal ServerInfo with HostID: %v", err)
	}
	if decoded.HostID != "macbook-pro" {
		t.Fatalf("decoded HostID = %q, want %q (json=%s)", decoded.HostID, "macbook-pro", string(rawWithHost))
	}
}

func TestPriorityTierNormalizationAndWeights(t *testing.T) {
	t.Parallel()

	cases := []struct {
		raw        string
		wantNorm   string
		wantEff    string
		wantWeight int
		wantErr    bool
	}{
		{raw: "", wantNorm: "", wantEff: PeerPriorityStandard, wantWeight: DefaultWeightStandard},
		{raw: " primary ", wantNorm: PeerPriorityPrimary, wantEff: PeerPriorityPrimary, wantWeight: DefaultWeightPrimary},
		{raw: "STANDARD", wantNorm: PeerPriorityStandard, wantEff: PeerPriorityStandard, wantWeight: DefaultWeightStandard},
		{raw: "on_demand", wantNorm: PeerPriorityOnDemand, wantEff: PeerPriorityOnDemand, wantWeight: DefaultWeightOnDemand},
		{raw: "Client_Only", wantNorm: PeerPriorityClientOnly, wantEff: PeerPriorityClientOnly, wantWeight: DefaultWeightClientOnly},
		{raw: "master", wantErr: true, wantEff: PeerPriorityStandard, wantWeight: DefaultWeightStandard},
	}
	for _, tc := range cases {
		norm, err := NormalizePriorityTier(tc.raw)
		if tc.wantErr {
			if err == nil {
				t.Fatalf("NormalizePriorityTier(%q) expected error, got %q", tc.raw, norm)
			}
		} else {
			if err != nil || norm != tc.wantNorm {
				t.Fatalf("NormalizePriorityTier(%q) = (%q, %v), want (%q, nil)", tc.raw, norm, err, tc.wantNorm)
			}
		}
		if eff := EffectivePriorityTier(tc.raw); eff != tc.wantEff {
			t.Fatalf("EffectivePriorityTier(%q) = %q, want %q", tc.raw, eff, tc.wantEff)
		}
		if w := DefaultPriorityWeight(tc.raw); w != tc.wantWeight {
			t.Fatalf("DefaultPriorityWeight(%q) = %d, want %d", tc.raw, w, tc.wantWeight)
		}
	}

	if got := EffectivePriorityWeight(PeerPriorityStandard, 85); got != 85 {
		t.Fatalf("EffectivePriorityWeight(standard, 85) = %d, want 85", got)
	}
	if got := EffectivePriorityWeight(PeerPriorityClientOnly, 500); got != 0 {
		t.Fatalf("EffectivePriorityWeight(client_only, 500) = %d, want 0", got)
	}
	if got := EffectivePriorityWeight(PeerPriorityPrimary, MaxPeerPriorityWeight+99); got != MaxPeerPriorityWeight {
		t.Fatalf("expected weight clamped to %d, got %d", MaxPeerPriorityWeight, got)
	}
	if err := ValidatePriorityWeight(0); err != nil {
		t.Fatalf("ValidatePriorityWeight(0) failed: %v", err)
	}
	if err := ValidatePriorityWeight(-1); err == nil {
		t.Fatal("expected negative priorityWeight to fail validation")
	}
	if err := ValidatePriorityWeight(MaxPeerPriorityWeight + 1); err == nil {
		t.Fatal("expected excessive priorityWeight to fail validation")
	}
	if !HasCapability(ServerCapabilities(false), CapExecPlane) {
		t.Fatalf("expected %s in ServerCapabilities", CapExecPlane)
	}
}

func TestVersionCompatEvaluation(t *testing.T) {
	t.Parallel()

	if !IsVersionNewer("0.2.0", "0.1.0") || IsVersionNewer("0.1.0", "0.2.0") || IsVersionNewer("0.2.0", "0.2.0") {
		t.Fatal("unexpected IsVersionNewer results")
	}
	if !IsVersionNewer("0.2.0", "0.2.0-rc.1") || !IsVersionNewer("0.2.0-rc.2", "0.2.0-rc.1") {
		t.Fatal("unexpected prerelease IsVersionNewer results")
	}

	// Peer too old
	res := EvaluatePeerCompat("0.1.0", "0.1.0", "0.3.0", "0.2.0")
	if res.Status != CompatIncompatible || res.Reason != ErrCodePeerVersionTooOld || res.RequiredVersion != "0.2.0" {
		t.Fatalf("unexpected peer-too-old compat: %+v", res)
	}
	// Local too old
	res = EvaluatePeerCompat("0.4.0", "0.3.0", "0.2.0", "0.1.0")
	if res.Status != CompatIncompatible || res.Reason != ErrCodeLocalVersionTooOld || res.RequiredVersion != "0.3.0" {
		t.Fatalf("unexpected local-too-old compat: %+v", res)
	}
	// Compatible but peer behind local
	res = EvaluatePeerCompat("0.2.0", "0.1.0", "0.3.0", "0.2.0")
	if res.Status != CompatOutdated || res.RequiredVersion != "0.3.0" {
		t.Fatalf("unexpected outdated compat: %+v", res)
	}
	// Compatible equal or peer newer within floor
	res = EvaluatePeerCompat("0.3.0", "0.2.0", "0.3.0", "0.2.0")
	if res.Status != CompatCompatible {
		t.Fatalf("unexpected equal compat: %+v", res)
	}

	// Node compat
	nres := EvaluateNodeCompat("0.1.0", "0.3.0", "0.2.0")
	if nres.Status != CompatIncompatible || nres.Reason != ErrCodeNodeVersionTooOld || nres.RequiredVersion != "0.2.0" {
		t.Fatalf("unexpected node-too-old compat: %+v", nres)
	}
	nres = EvaluateNodeCompat("0.2.0", "0.3.0", "0.2.0")
	if nres.Status != CompatOutdated || nres.RequiredVersion != "0.3.0" {
		t.Fatalf("unexpected node-outdated compat: %+v", nres)
	}
	if err := CheckPeerVersion("0.1.0", "0.2.0"); err == nil {
		t.Fatal("expected CheckPeerVersion error")
	} else {
		p := WriteErrorPayload(err)
		if p["code"] != ErrCodePeerVersionTooOld || p["minVersion"] != "0.2.0" || p["currentVersion"] != "0.1.0" {
			t.Fatalf("unexpected peer version error payload: %+v", p)
		}
	}
}
