package desktop

import (
	"bytes"
	"testing"
)

func TestKitAliasConstantsAndErrors(t *testing.T) {
	t.Parallel()
	if V2WireVersion == 0 || V2AudioWireVersion == 0 {
		t.Fatalf("wire versions must be non-zero: video=%d audio=%d", V2WireVersion, V2AudioWireVersion)
	}
	if V2FrameHeaderLen <= 0 || V2AudioHeaderLen <= 0 {
		t.Fatalf("header lengths must be positive: video=%d audio=%d", V2FrameHeaderLen, V2AudioHeaderLen)
	}
	if OwnerIdle == OwnerAI || OwnerAI == OwnerHuman {
		t.Fatalf("owner constants must be distinct")
	}
	if ErrAccessibilityDenied == nil || ErrScreenRecordingDenied == nil || ErrInputDisabled == nil || ErrMaxVirtualSlots == nil {
		t.Fatalf("expected non-nil sentinel errors")
	}
	if msg := FormatScreenError(ErrScreenLocked); msg == "" {
		t.Fatalf("FormatScreenError(ErrScreenLocked) returned empty string")
	}
}

func TestKitAliasTargetsCodecsAndPresets(t *testing.T) {
	t.Parallel()
	if got := NormalizeTarget("  LOCAL "); got != "local" {
		t.Fatalf("NormalizeTarget = %q, want local", got)
	}
	if got := CanonicalTarget("local", "host-1"); got == "" {
		t.Fatalf("CanonicalTarget returned empty string")
	}
	spec := ParseTarget("local")
	if spec.Kind != TargetKindLocal {
		t.Fatalf("ParseTarget(local).Kind = %v, want %v", spec.Kind, TargetKindLocal)
	}
	if !EquivalentTarget("local", "local", "host-1") {
		t.Fatalf("expected local target to be equivalent to itself")
	}

	if got := NormalizeVideoCodec("H264"); got != "h264" {
		t.Fatalf("NormalizeVideoCodec(H264) = %q, want h264", got)
	}
	if got := CodecWireName(CodecWireH264); got != "h264" {
		t.Fatalf("CodecWireName(CodecWireH264) = %q, want h264", got)
	}

	tc, ok := ParseTransportClass("lan")
	if !ok || tc != TransportLAN {
		t.Fatalf("ParseTransportClass(lan) = (%v, %v), want (%v, true)", tc, ok, TransportLAN)
	}
	if TransportRank(TransportLAN) <= TransportRank(TransportCellular) {
		t.Fatalf("expected LAN rank > cellular rank")
	}
	if MinTransportClass(TransportLAN, TransportWAN) != TransportWAN {
		t.Fatalf("MinTransportClass(LAN, WAN) != WAN")
	}

	floorKbps, initKbps, ceilKbps := PresetBitrateBounds("balanced")
	if floorKbps <= 0 || initKbps < floorKbps || ceilKbps < initKbps {
		t.Fatalf("invalid bitrate bounds for balanced: [%d, %d, %d]", floorKbps, initKbps, ceilKbps)
	}
	if PresetRank("high") <= PresetRank("low") {
		t.Fatalf("expected high rank > low rank")
	}
	if down, ok := StepDownPreset("high"); !ok || down == "" {
		t.Fatalf("StepDownPreset(high) = (%q, %v), want non-empty ok", down, ok)
	}
	if up, ok := StepUpPreset("low"); !ok || up == "" {
		t.Fatalf("StepUpPreset(low) = (%q, %v), want non-empty ok", up, ok)
	}
}

func TestKitAliasWireRoundTrip(t *testing.T) {
	t.Parallel()
	// Length-prefixed AVCC IDR NAL payload (4-byte length + 3-byte NAL).
	payload := []byte{0x00, 0x00, 0x00, 0x03, 0x65, 0x88, 0x84}
	pkt := VideoPacketV2{
		Kind:    PacketVideoFrame,
		MsgType: V2MsgVideoFrame,
		Codec:   CodecWireH264,
		Flags:   FlagIDR,
		Epoch:   3,
		Seq:     7,
		PTSUs:   123456,
		Width:   1280,
		Height:  720,
		Payload: payload,
	}
	wire, err := EncodeVideoPacketV2Wire(pkt, 3, H264Meta{Width: 1280, Height: 720})
	if err != nil {
		t.Fatalf("EncodeVideoPacketV2Wire: %v", err)
	}
	decoded, err := DecodeVideoPacketV2Wire(wire)
	if err != nil {
		t.Fatalf("DecodeVideoPacketV2Wire: %v", err)
	}
	if decoded.Seq != pkt.Seq || decoded.Epoch != pkt.Epoch || !bytes.Equal(decoded.Payload, pkt.Payload) {
		t.Fatalf("video wire round-trip mismatch: got=%+v want=%+v", decoded, pkt)
	}

	audioPayload := []byte{0x01, 0x02, 0x03, 0x04}
	awire := EncodeV2AudioFrame(V2AudioChannels, V2AudioSampleRate, 987654, audioPayload)
	adec, err := DecodeV2AudioFrame(awire)
	if err != nil {
		t.Fatalf("DecodeV2AudioFrame: %v", err)
	}
	if adec.PTSUs != 987654 || adec.SampleRate != V2AudioSampleRate || !bytes.Equal(adec.PCM16LE, audioPayload) {
		t.Fatalf("audio wire round-trip mismatch: got=%+v", adec)
	}
}
