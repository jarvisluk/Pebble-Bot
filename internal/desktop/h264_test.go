package desktop

import (
	"bytes"
	"encoding/hex"
	"strings"
	"testing"
)

func TestAnnexBSplitter(t *testing.T) {
	t.Parallel()
	sps := []byte{0x67, 0x64, 0x00, 0x33, 0xAA}
	pps := []byte{0x68, 0xCE, 0x38, 0x80}
	// first_mb_in_slice == 0 (MSB 1 => 0x88)
	idr := []byte{0x65, 0x88, 0x84, 0x21}
	// multi-slice frame: slice 1 has first_mb_in_slice == 0 (0x9A), slice 2 has first_mb_in_slice > 0 (0x0A)
	deltaSlice1 := []byte{0x41, 0x9A, 0x22, 0x11}
	deltaSlice2 := []byte{0x41, 0x0A, 0x33, 0x44}
	// next frame starts with first_mb_in_slice == 0 (0x9B)
	deltaNext := []byte{0x41, 0x9B, 0x55, 0x66}

	var stream bytes.Buffer
	// 4-byte and 3-byte start codes mixed
	stream.Write([]byte{0x00, 0x00, 0x00, 0x01})
	stream.Write(sps)
	stream.Write([]byte{0x00, 0x00, 0x01})
	stream.Write(pps)
	stream.Write([]byte{0x00, 0x00, 0x00, 0x01})
	stream.Write(idr)
	stream.Write([]byte{0x00, 0x00, 0x01})
	stream.Write(deltaSlice1)
	stream.Write([]byte{0x00, 0x00, 0x01})
	stream.Write(deltaSlice2)
	stream.Write([]byte{0x00, 0x00, 0x00, 0x01})
	stream.Write(deltaNext)

	raw := stream.Bytes()
	var got []H264Chunk
	sp := &AnnexBSplitter{}
	// Feed in small arbitrary chunks (5 bytes at a time)
	for i := 0; i < len(raw); i += 5 {
		end := i + 5
		if end > len(raw) {
			end = len(raw)
		}
		if err := sp.Push(raw[i:end], func(c H264Chunk) error {
			got = append(got, c)
			return nil
		}); err != nil {
			t.Fatal(err)
		}
	}
	if err := sp.Flush(func(c H264Chunk) error {
		got = append(got, c)
		return nil
	}); err != nil {
		t.Fatal(err)
	}

	if len(got) != 3 {
		t.Fatalf("expected 3 chunks (key + multi-slice delta + next delta), got %d", len(got))
	}
	if !got[0].Key {
		t.Fatalf("expected first chunk to be keyframe")
	}
	if !bytes.Contains(got[0].Data, sps) || !bytes.Contains(got[0].Data, pps) || !bytes.Contains(got[0].Data, idr) {
		t.Fatalf("keyframe missing SPS/PPS/IDR: %x", got[0].Data)
	}
	if got[1].Key {
		t.Fatalf("expected second chunk to be delta frame")
	}
	if !bytes.Contains(got[1].Data, deltaSlice1) || !bytes.Contains(got[1].Data, deltaSlice2) {
		t.Fatalf("multi-slice delta chunk missing slices: %x", got[1].Data)
	}
	if got[2].Key || !bytes.Contains(got[2].Data, deltaNext) {
		t.Fatalf("third chunk mismatch: key=%v data=%x", got[2].Key, got[2].Data)
	}
}

func TestPresetStepping(t *testing.T) {
	t.Parallel()
	if next, ok := StepDownPreset("ultra"); !ok || next != "high" {
		t.Fatalf("StepDownPreset(ultra) = (%q, %v)", next, ok)
	}
	if next, ok := StepDownPreset("high"); !ok || next != "medium" {
		t.Fatalf("StepDownPreset(high) = (%q, %v)", next, ok)
	}
	if next, ok := StepDownPreset("medium"); !ok || next != "low" {
		t.Fatalf("StepDownPreset(medium) = (%q, %v)", next, ok)
	}
	if next, ok := StepDownPreset("low"); ok || next != "low" {
		t.Fatalf("StepDownPreset(low) = (%q, %v)", next, ok)
	}
	if next, ok := StepUpPreset("low"); !ok || next != "medium" {
		t.Fatalf("StepUpPreset(low) = (%q, %v)", next, ok)
	}
	if next, ok := StepUpPreset("medium"); !ok || next != "high" {
		t.Fatalf("StepUpPreset(medium) = (%q, %v)", next, ok)
	}
	if next, ok := StepUpPreset("high"); !ok || next != "ultra" {
		t.Fatalf("StepUpPreset(high) = (%q, %v)", next, ok)
	}
	if next, ok := StepUpPreset("ultra"); ok || next != "ultra" {
		t.Fatalf("StepUpPreset(ultra) = (%q, %v)", next, ok)
	}
	if next, ok := StepDownPreset("preview"); ok || next != "preview" {
		t.Fatalf("StepDownPreset(preview) = (%q, %v)", next, ok)
	}
	if next, ok := StepUpPreset("preview"); ok || next != "preview" {
		t.Fatalf("StepUpPreset(preview) = (%q, %v)", next, ok)
	}
}

func TestHighBitratePresetsAndCodec(t *testing.T) {
	t.Parallel()
	name, cfg := ResolveVideoPreset("ultra")
	if name != "ultra" || cfg.FPS != 60 || cfg.MaxDim != 3840 || cfg.BitrateKbps < 30000 {
		t.Fatalf("unexpected ultra preset: %s %+v", name, cfg)
	}
	pname, pcfg := ResolveVideoPreset("preview")
	if pname != "preview" || pcfg.FPS != 4 || pcfg.MaxDim != 640 || pcfg.BitrateKbps != 600 {
		t.Fatalf("unexpected preview preset: %s %+v", pname, pcfg)
	}
	if PresetRank("preview") >= PresetRank("low") || PresetRank("low") >= PresetRank("ultra") {
		t.Fatalf("unexpected preset ranking")
	}
	if NormalizeVideoCodec("hevc") != "hevc" || NormalizeVideoCodec("H.265") != "hevc" {
		t.Fatalf("expected hevc normalization")
	}
	if NormalizeVideoCodec("") != "h264" {
		t.Fatalf("expected default h264 normalization")
	}
}

func TestAnnexBToAVCCAndGoldenAVCCConfig(t *testing.T) {
	t.Parallel()
	// Exact SPS/PPS from docs/remote-desktop-v2.md §4.2 Golden Example.
	sps := []byte{0x67, 0x64, 0x00, 0x28, 0xAC}
	pps := []byte{0x68, 0xCE, 0x38, 0x80}
	idr := []byte{0x65, 0x88, 0x84, 0x21}

	var annexB bytes.Buffer
	annexB.Write([]byte{0x00, 0x00, 0x00, 0x01})
	annexB.Write(sps)
	annexB.Write([]byte{0x00, 0x00, 0x01})
	annexB.Write(pps)
	annexB.Write([]byte{0x00, 0x00, 0x00, 0x01})
	annexB.Write(idr)

	avcc, paramSets, hasIDR := AnnexBToAVCC(annexB.Bytes(), false)
	if !hasIDR {
		t.Fatal("expected hasIDR=true")
	}
	if len(paramSets) != 2 || !bytes.Equal(paramSets[0], sps) || !bytes.Equal(paramSets[1], pps) {
		t.Fatalf("unexpected paramSets: %x", paramSets)
	}
	wantAVCC := []byte{0x00, 0x00, 0x00, 0x04, 0x65, 0x88, 0x84, 0x21}
	if !bytes.Equal(avcc, wantAVCC) {
		t.Fatalf("AVCC = %x, want %x", avcc, wantAVCC)
	}

	avcC, codecStr, err := BuildAVCCConfig(sps, pps)
	if err != nil {
		t.Fatalf("BuildAVCCConfig: %v", err)
	}
	if codecStr != "avc1.640028" {
		t.Fatalf("codecStr = %q, want avc1.640028", codecStr)
	}
	wantAVCCBox, _ := hex.DecodeString("01640028ffe1000567640028ac01000468ce3880")
	if !bytes.Equal(avcC, wantAVCCBox) {
		t.Fatalf("avcC = %x, want %x", avcC, wantAVCCBox)
	}

	// Verify CodecConfigV2.EncodePayload matches the 50-byte Golden Payload in §4.2 byte-for-byte.
	cfg := CodecConfigV2{
		Codec:       "h264",
		CodecString: codecStr,
		Description: avcC,
		ParamSets:   paramSets,
	}
	payload := cfg.EncodePayload()
	wantPayloadHex := "0b617663312e363430303238" +
		"001401640028ffe1000567640028ac01000468ce3880" +
		"02" +
		"07000567640028ac" +
		"08000468ce3880"
	wantPayload, _ := hex.DecodeString(wantPayloadHex)
	if !bytes.Equal(payload, wantPayload) {
		t.Fatalf("CodecConfig payload mismatch:\n got: %x\nwant: %x", payload, wantPayload)
	}
}

func TestBuildHVCCConfigAndHEVCAnnexBToAVCC(t *testing.T) {
	t.Parallel()
	// Synthetic HEVC VPS (type 32 -> 0x40, 0x01), SPS (type 33 -> 0x42, 0x01), PPS (type 34 -> 0x44, 0x01).
	// SPS RBSP:
	//   byte 0: vps_id=0 (4b), max_sub_layers_minus1=0 (3b), temporal_id_nesting=1 (1b) -> 0x01
	//   byte 1: profile_space=0 (2b), tier_flag=0 (1b), profile_idc=1 (5b) -> 0x01
	//   bytes 2..5: profile_compatibility_flags = 0x60000000 (Main + Main10 -> reversed = 0x6)
	//   bytes 6..11: constraint_indicator_flags = 90 00 00 00 00 00 (includes 00 00 03 emulation prevention test!)
	//   byte 12: general_level_idc = 120 (0x78 -> L120)
	vps := []byte{0x40, 0x01, 0x0C, 0x01, 0xFF, 0xFF, 0x01, 0x60}
	sps := []byte{
		0x42, 0x01, // HEVC NAL header (type 33)
		0x01,                   // vps=0, maxSubLayersMinus1=0, temporalNesting=1
		0x01,                   // space=0, tier=0, profile=1 (Main)
		0x60, 0x00, 0x00, 0x03, 0x00, // 0x60 0x00 0x00 [EPB 0x03] 0x00 -> 0x60000000
		0x90, 0x00, 0x00, 0x03, 0x00, 0x00, 0x03, 0x00, // 90 00 00 00 00 00 with EPBs
		0x78, // general_level_idc = 120
	}
	pps := []byte{0x44, 0x01, 0xC1, 0x72, 0xB4, 0x62, 0x40}
	idr := []byte{0x26, 0x01, 0xAF, 0x09, 0x40} // IDR_W_RADL (type 19 -> (19<<1)=0x26)

	var annexB bytes.Buffer
	for _, nal := range [][]byte{vps, sps, pps, idr} {
		annexB.Write([]byte{0x00, 0x00, 0x00, 0x01})
		annexB.Write(nal)
	}
	hvccAU, paramSets, hasIDR := AnnexBToAVCC(annexB.Bytes(), true)
	if !hasIDR || len(paramSets) != 3 {
		t.Fatalf("HEVC AnnexBToAVCC: hasIDR=%v paramSets=%d", hasIDR, len(paramSets))
	}
	if len(hvccAU) != 4+len(idr) {
		t.Fatalf("unexpected HVCC AU len=%d, want %d", len(hvccAU), 4+len(idr))
	}

	hvcC, codecStr, err := BuildHVCCConfig(vps, sps, pps)
	if err != nil {
		t.Fatalf("BuildHVCCConfig: %v", err)
	}
	if codecStr != "hvc1.1.6.L120.90" {
		t.Fatalf("HEVC codecStr = %q, want hvc1.1.6.L120.90", codecStr)
	}
	parsedCodec, err := ParseCodecStringFromHVCC(hvcC)
	if err != nil || parsedCodec != codecStr {
		t.Fatalf("ParseCodecStringFromHVCC = (%q, %v), want %q", parsedCodec, err, codecStr)
	}
	if hvcC[0] != 0x01 || hvcC[22] != 3 {
		t.Fatalf("unexpected hvcC header: version=%d numArrays=%d", hvcC[0], hvcC[22])
	}
}

func TestBuildFFmpegLinuxArgsX11GrabAndVAAPI(t *testing.T) {
	t.Setenv("DISPLAY", ":42")
	cfg := VideoPresetConfig{FPS: 30, MaxDim: 1600, BitrateKbps: 3000}

	// 1. Native DISPLAY honored from os.Getenv("DISPLAY") + -video_size passed + low-latency constrained VBR for libx264.
	args := buildFFmpegH264ArgsForOS("linux", "libx264", nil, 1920, 1080, 1600, 900, cfg)
	joined := strings.Join(args, " ")
	if !strings.Contains(joined, "-f x11grab -framerate 30 -video_size 1920x1080 -i :42") {
		t.Fatalf("missing x11grab video_size or DISPLAY from env: %s", joined)
	}
	if !strings.Contains(joined, "-fflags nobuffer -flags low_delay") || !strings.Contains(joined, "-flush_packets 1") {
		t.Fatalf("missing low-latency ffmpeg flags: %s", joined)
	}
	if !strings.Contains(joined, "-g 30") {
		t.Fatalf("expected 1s GOP (-g 30) for faster recovery: %s", joined)
	}
	if !strings.Contains(joined, "-crf 23") || !strings.Contains(joined, "-maxrate 3000k -bufsize 3000k") || strings.Contains(joined, "-b:v ") {
		t.Fatalf("expected constrained VBR (-crf + -maxrate, no -b:v) for libx264: %s", joined)
	}
	if !strings.Contains(joined, "-x264-params repeat-headers=1:aud=1") {
		t.Fatalf("expected aud=1 in x264-params: %s", joined)
	}

	// 2. Explicit extraEnv DISPLAY overrides process DISPLAY, and h264_vaapi uses VAAPI encoder (not libx264).
	vaapiArgs := buildFFmpegH264ArgsForOS("linux", "h264_vaapi", []string{"DISPLAY=:99"}, 1920, 1080, 1600, 900, cfg)
	vaapiJoined := strings.Join(vaapiArgs, " ")
	if !strings.Contains(vaapiJoined, "-vaapi_device /dev/dri/renderD128") {
		t.Fatalf("missing -vaapi_device for h264_vaapi: %s", vaapiJoined)
	}
	if !strings.Contains(vaapiJoined, "-i :99") {
		t.Fatalf("expected extraEnv DISPLAY=:99 to override process DISPLAY: %s", vaapiJoined)
	}
	if !strings.Contains(vaapiJoined, "-c:v h264_vaapi") || strings.Contains(vaapiJoined, "libx264") {
		t.Fatalf("h264_vaapi fell through to libx264: %s", vaapiJoined)
	}
	if !strings.Contains(vaapiJoined, "-b:v 3000k") {
		t.Fatalf("expected hardware encoder h264_vaapi to retain -b:v: %s", vaapiJoined)
	}
	if !strings.Contains(vaapiJoined, "-vf scale=1600:900:flags=fast_bilinear,format=nv12,hwupload") {
		t.Fatalf("expected combined VAAPI -vf filter: %s", vaapiJoined)
	}

	// 3. h264_nvenc uses constrained VBR (-rc vbr -cq 24 -b:v 0 -maxrate -aud 1) for low-latency static-friendly encoding.
	nvencArgs := buildFFmpegH264ArgsForOS("linux", "h264_nvenc", []string{"DISPLAY=:0"}, 1920, 1080, 1920, 1080, cfg)
	nvencJoined := strings.Join(nvencArgs, " ")
	if !strings.Contains(nvencJoined, "-c:v h264_nvenc") || !strings.Contains(nvencJoined, "-rc vbr -cq 24 -b:v 0 -aud 1") || !strings.Contains(nvencJoined, "-maxrate 3000k -bufsize 3000k") {
		t.Fatalf("unexpected h264_nvenc args: %s", nvencJoined)
	}
}
