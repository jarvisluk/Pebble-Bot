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
	idr := []byte{0x65, 0x88, 0x84, 0x21}
	deltaSlice1 := []byte{0x41, 0x9A, 0x22, 0x11}
	deltaSlice2 := []byte{0x41, 0x0A, 0x33, 0x44}
	deltaNext := []byte{0x41, 0x9B, 0x55, 0x66}

	var stream bytes.Buffer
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
	vps := []byte{0x40, 0x01, 0x0C, 0x01, 0xFF, 0xFF, 0x01, 0x60}
	sps := []byte{
		0x42, 0x01,
		0x01,
		0x01,
		0x60, 0x00, 0x00, 0x03, 0x00,
		0x90, 0x00, 0x00, 0x03, 0x00, 0x00, 0x03, 0x00,
		0x78,
	}
	pps := []byte{0x44, 0x01, 0xC1, 0x72, 0xB4, 0x62, 0x40}
	idr := []byte{0x26, 0x01, 0xAF, 0x09, 0x40}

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

	args := buildFFmpegH264ArgsForOS("linux", "libx264", nil, 1920, 1080, 1600, 900, cfg)
	joined := strings.Join(args, " ")
	if !strings.Contains(joined, "-f x11grab -framerate 30 -video_size 1920x1080 -i :42") {
		t.Fatalf("missing x11grab video_size or DISPLAY from env: %s", joined)
	}
	if !strings.Contains(joined, "-fflags nobuffer -flags low_delay") || !strings.Contains(joined, "-flush_packets 1") {
		t.Fatalf("missing low-latency ffmpeg flags: %s", joined)
	}
	if !strings.Contains(joined, "-g 90") {
		t.Fatalf("expected 3s GOP (-g 90) to avoid cellular IDR bursts: %s", joined)
	}
	if !strings.Contains(joined, "-crf 21") || !strings.Contains(joined, "-maxrate 3000k -bufsize 3000k") || strings.Contains(joined, "-b:v ") {
		t.Fatalf("expected constrained VBR (-crf + -maxrate, no -b:v) for libx264: %s", joined)
	}
	if !strings.Contains(joined, "-x264-params repeat-headers=1:aud=1:ref=1") {
		t.Fatalf("expected aud=1 and ref=1 in x264-params: %s", joined)
	}

	vaapiArgs := buildFFmpegH264ArgsForOS("linux", "h264_vaapi", []string{"DISPLAY=:99"}, 1920, 1080, 1600, 900, cfg)
	vaapiJoined := strings.Join(vaapiArgs, " ")
	if !strings.Contains(vaapiJoined, "-vaapi_device /dev/dri/renderD128") {
		t.Fatalf("missing -vaapi_device for h264_vaapi: %s", vaapiJoined)
	}
	if !strings.Contains(vaapiJoined, "-i :99") {
		t.Fatalf("expected extraEnv DISPLAY=:99 to override process DISPLAY: %s", vaapiJoined)
	}
	if !strings.Contains(vaapiJoined, "-c:v h264_vaapi") || !strings.Contains(vaapiJoined, "-refs 1") || strings.Contains(vaapiJoined, "libx264") {
		t.Fatalf("h264_vaapi args mismatch: %s", vaapiJoined)
	}
	if !strings.Contains(vaapiJoined, "-b:v 3000k") {
		t.Fatalf("expected hardware encoder h264_vaapi to retain -b:v: %s", vaapiJoined)
	}
	if !strings.Contains(vaapiJoined, "-vf scale=1600:900:flags=lanczos,format=nv12,hwupload") {
		t.Fatalf("expected combined VAAPI -vf filter: %s", vaapiJoined)
	}

	nvencArgs := buildFFmpegH264ArgsForOS("linux", "h264_nvenc", []string{"DISPLAY=:0"}, 1920, 1080, 1920, 1080, cfg)
	nvencJoined := strings.Join(nvencArgs, " ")
	if !strings.Contains(nvencJoined, "-c:v h264_nvenc") || !strings.Contains(nvencJoined, "-rc vbr -cq 22 -b:v 0 -spatial-aq 1 -aq-strength 8 -aud 1 -bf 0 -refs 1") || !strings.Contains(nvencJoined, "-g 90") || !strings.Contains(nvencJoined, "-maxrate 3000k -bufsize 3000k") {
		t.Fatalf("unexpected h264_nvenc args: %s", nvencJoined)
	}

	hevcNvencArgs := buildFFmpegH264ArgsForOS("linux", "hevc_nvenc", []string{"DISPLAY=:0"}, 1920, 1080, 1920, 1080, cfg)
	hevcNvencJoined := strings.Join(hevcNvencArgs, " ")
	if !strings.Contains(hevcNvencJoined, "-c:v hevc_nvenc") || !strings.Contains(hevcNvencJoined, "-spatial-aq 1") || !strings.Contains(hevcNvencJoined, "-f hevc pipe:1") {
		t.Fatalf("unexpected hevc_nvenc args: %s", hevcNvencJoined)
	}

	lowCfg := VideoPresetConfig{FPS: 15, MaxDim: 1080, BitrateKbps: 1200}
	lowNvenc := strings.Join(buildFFmpegH264ArgsForOS("linux", "h264_nvenc", []string{"DISPLAY=:0"}, 1920, 1080, 1080, 608, lowCfg), " ")
	if !strings.Contains(lowNvenc, "-cq 26") || !strings.Contains(lowNvenc, "-g 45") || !strings.Contains(lowNvenc, "-maxrate 1200k -bufsize 1200k") {
		t.Fatalf("unexpected low-bitrate nvenc args: %s", lowNvenc)
	}
	lowX264 := strings.Join(buildFFmpegH264ArgsForOS("linux", "libx264", []string{"DISPLAY=:0"}, 1920, 1080, 1080, 608, lowCfg), " ")
	if !strings.Contains(lowX264, "-crf 25") || !strings.Contains(lowX264, "-g 45") || !strings.Contains(lowX264, "-maxrate 1200k -bufsize 1200k") {
		t.Fatalf("unexpected low-bitrate libx264 args: %s", lowX264)
	}
}

func TestAnnexBSplitterHEVC(t *testing.T) {
	t.Parallel()
	vps := []byte{0x40, 0x01, 0x0C, 0x01, 0xFF, 0xFF}
	sps := []byte{0x42, 0x01, 0x01, 0x01, 0x60, 0x00}
	pps := []byte{0x44, 0x01, 0xC1, 0x72}
	idr := []byte{0x26, 0x01, 0xAF, 0x09, 0x40}
	trail1 := []byte{0x02, 0x01, 0x80, 0x11, 0x22}
	trail2 := []byte{0x02, 0x01, 0x00, 0x33, 0x44}
	trailNext := []byte{0x02, 0x01, 0x90, 0x55, 0x66}

	var stream bytes.Buffer
	for _, nal := range [][]byte{vps, sps, pps, idr, trail1, trail2, trailNext} {
		stream.Write([]byte{0x00, 0x00, 0x00, 0x01})
		stream.Write(nal)
	}

	var got []H264Chunk
	sp := &AnnexBSplitter{isHEVC: true}
	raw := stream.Bytes()
	for i := 0; i < len(raw); i += 4 {
		end := i + 4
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
		t.Fatalf("expected 3 HEVC chunks, got %d", len(got))
	}
	if !got[0].Key || len(got[0].ParamSets) != 3 {
		t.Fatalf("expected first HEVC chunk keyframe with 3 param sets, got key=%v ps=%d", got[0].Key, len(got[0].ParamSets))
	}
	if got[1].Key || !bytes.Contains(got[1].Data, trail1) || !bytes.Contains(got[1].Data, trail2) {
		t.Fatalf("expected multi-slice HEVC delta chunk")
	}
	if got[2].Key || !bytes.Contains(got[2].Data, trailNext) {
		t.Fatalf("expected third HEVC delta chunk")
	}
}
