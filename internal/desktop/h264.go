package desktop

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"math/bits"
	"os"
	"os/exec"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

const (
	// DefaultFirstFrameWatchdog is the default server-side deadline waiting for the first encoded frame.
	DefaultFirstFrameWatchdog = 3 * time.Second
	// DefaultCaptureInitTimeout is the default capture initialization deadline.
	DefaultCaptureInitTimeout = 5 * time.Second
)

// VideoPresetConfig defines target FPS, max dimension, and bitrate for a stream tier.
type VideoPresetConfig struct {
	FPS         int
	MaxDim      int
	BitrateKbps int
}

var videoPresets = map[string]VideoPresetConfig{
	"ultra":   {FPS: 60, MaxDim: 3840, BitrateKbps: 35000},
	"high":    {FPS: 60, MaxDim: 2560, BitrateKbps: 16000},
	"medium":  {FPS: 30, MaxDim: 1600, BitrateKbps: 6000},
	"low":     {FPS: 15, MaxDim: 1080, BitrateKbps: 2000},
	"preview": {FPS: 4, MaxDim: 640, BitrateKbps: 600},
}

// StreamControl allows live bitrate adaptation and on-demand IDR keyframe insertion.
type StreamControl interface {
	SetBitrate(kbps int)
	ForceKeyframe()
}

type ffmpegStreamControl struct {
	bitrateKbps      atomic.Int32
	keyframeRequests atomic.Int32
	onForceKeyframe  func()
}

func newFFmpegStreamControl(initialKbps int, onForceKeyframe func()) *ffmpegStreamControl {
	c := &ffmpegStreamControl{onForceKeyframe: onForceKeyframe}
	c.bitrateKbps.Store(int32(initialKbps))
	return c
}

func (c *ffmpegStreamControl) SetBitrate(kbps int) {
	if c == nil || kbps <= 0 {
		return
	}
	c.bitrateKbps.Store(int32(kbps))
}

func (c *ffmpegStreamControl) ForceKeyframe() {
	if c == nil {
		return
	}
	c.keyframeRequests.Add(1)
	if c.onForceKeyframe != nil {
		c.onForceKeyframe()
	}
}

// WaitFirstFrame waits until firstFrame closes, ctx terminates, or timeout elapses.
// On timeout while ctx is still alive, it returns ErrCaptureStalled.
func WaitFirstFrame(ctx context.Context, timeout time.Duration, firstFrame <-chan struct{}) error {
	if timeout <= 0 {
		select {
		case <-firstFrame:
			return nil
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	timer := time.NewTimer(timeout)
	defer timer.Stop()
	select {
	case <-firstFrame:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return ErrCaptureStalled
	}
}

// ResolveVideoPreset normalizes a preset name ("ultra", "high", "medium", "low", "preview") and returns its config.
func ResolveVideoPreset(name string) (string, VideoPresetConfig) {
	key := strings.ToLower(strings.TrimSpace(name))
	if cfg, ok := videoPresets[key]; ok {
		return key, cfg
	}
	return "high", videoPresets["high"]
}

// PresetRank returns an ordering rank for presets so WS adaptive stepping can enforce a ceiling.
func PresetRank(name string) int {
	switch strings.ToLower(strings.TrimSpace(name)) {
	case "preview":
		return 0
	case "low":
		return 1
	case "medium":
		return 2
	case "high":
		return 3
	case "ultra":
		return 4
	default:
		return 3
	}
}

// StepDownPreset returns the next lower quality tier if available.
func StepDownPreset(cur string) (string, bool) {
	switch strings.ToLower(strings.TrimSpace(cur)) {
	case "preview":
		return "preview", false
	case "ultra":
		return "high", true
	case "high", "":
		return "medium", true
	case "medium":
		return "low", true
	default:
		return "low", false
	}
}

// StepUpPreset returns the next higher quality tier if available.
func StepUpPreset(cur string) (string, bool) {
	switch strings.ToLower(strings.TrimSpace(cur)) {
	case "preview":
		return "preview", false
	case "low":
		return "medium", true
	case "medium":
		return "high", true
	case "high":
		return "ultra", true
	default:
		return "ultra", false
	}
}

// H264Chunk represents a single encoded access unit (keyframe or delta slice).
// Data holds the Annex-B representation (with parameter sets prepended on keyframes) for v1/WebRTC,
// while AVCCData/ParamSets/CodecDesc carry the v2 length-prefixed access unit and configuration metadata.
type H264Chunk struct {
	Data          []byte
	Key           bool
	AVCCData      []byte
	ParamSets     [][]byte
	CodecDesc     []byte
	PTSUs         uint64
	IdleHeartbeat bool
}

// H264Meta describes stream geometry and encoding parameters sent before video frames.
type H264Meta struct {
	Width         int     `json:"imageWidth"`
	Height        int     `json:"imageHeight"`
	LogicalX      float64 `json:"logicalX"`
	LogicalY      float64 `json:"logicalY"`
	LogicalWidth  float64 `json:"logicalWidth"`
	LogicalHeight float64 `json:"logicalHeight"`
	FPS           int     `json:"fps"`
	BitrateKbps   int     `json:"bitrateKbps"`
	Preset        string  `json:"preset"`
	Codec         string  `json:"codec"`
	Backend       string  `json:"backend"`
}

// AnnexBSplitter parses a raw H.264 Annex-B byte stream into access-unit chunks,
// prepending cached SPS/PPS to IDR keyframes and also emitting 4-byte length-prefixed AVCC data.
type AnnexBSplitter struct {
	buf        []byte
	sps        []byte
	pps        []byte
	auBuf      []byte
	auAVCCBuf  []byte
	auIsKey    bool
	auHasSlice bool
}

// Push appends raw Annex-B bytes and invokes emit for each completed access unit.
func (s *AnnexBSplitter) Push(p []byte, emit func(H264Chunk) error) error {
	if len(p) == 0 {
		return nil
	}
	s.buf = append(s.buf, p...)
	offset := 0
	for {
		sc1, sc1Len := findStartCode(s.buf, offset)
		if sc1 < 0 {
			// Preserve up to 4 trailing bytes in case a start code spans chunks.
			if len(s.buf)-offset > 4 {
				offset = len(s.buf) - 4
			}
			break
		}
		sc2, _ := findStartCode(s.buf, sc1+sc1Len)
		if sc2 < 0 {
			offset = sc1
			break
		}
		nal := s.buf[sc1+sc1Len : sc2]
		if err := s.handleNAL(nal, emit); err != nil {
			s.compactBuf(sc2)
			return err
		}
		offset = sc2
	}
	s.compactBuf(offset)
	return nil
}

func (s *AnnexBSplitter) compactBuf(offset int) {
	if offset <= 0 {
		return
	}
	rem := len(s.buf) - offset
	if rem > 0 {
		copy(s.buf, s.buf[offset:])
	}
	s.buf = s.buf[:rem]
}

// Flush emits any trailing NAL / access unit buffered at EOF.
func (s *AnnexBSplitter) Flush(emit func(H264Chunk) error) error {
	if sc1, sc1Len := findStartCode(s.buf, 0); sc1 >= 0 && sc1+sc1Len < len(s.buf) {
		nal := s.buf[sc1+sc1Len:]
		if err := s.handleNAL(nal, emit); err != nil {
			return err
		}
		s.buf = s.buf[:0]
	}
	return s.flushAU(emit)
}

func isFirstSliceOfFrame(nal []byte) bool {
	// In H.264 slice_header(), first_mb_in_slice is unsigned Exp-Golomb coded.
	// first_mb_in_slice == 0 encodes as a leading '1' bit (MSB 0x80) in byte 1.
	return len(nal) <= 1 || (nal[1]&0x80) != 0
}

func (s *AnnexBSplitter) handleNAL(nal []byte, emit func(H264Chunk) error) error {
	if len(nal) == 0 {
		return nil
	}
	nalType := nal[0] & 0x1F
	switch nalType {
	case 7: // SPS
		if s.auHasSlice {
			if err := s.flushAU(emit); err != nil {
				return err
			}
		}
		s.sps = append([]byte(nil), nal...)
	case 8: // PPS
		if s.auHasSlice {
			if err := s.flushAU(emit); err != nil {
				return err
			}
		}
		s.pps = append([]byte(nil), nal...)
	case 9: // AUD: boundary between access units
		if s.auHasSlice {
			return s.flushAU(emit)
		}
	case 5: // IDR slice
		if s.auHasSlice && isFirstSliceOfFrame(nal) {
			if err := s.flushAU(emit); err != nil {
				return err
			}
		}
		if !s.auHasSlice {
			if len(s.sps) > 0 {
				s.appendAnnexBNAL(s.sps)
			}
			if len(s.pps) > 0 {
				s.appendAnnexBNAL(s.pps)
			}
			s.auIsKey = true
		}
		s.appendAnnexBNAL(nal)
		s.appendAVCCNAL(nal)
		s.auHasSlice = true
	case 1: // Non-IDR slice
		if s.auHasSlice && isFirstSliceOfFrame(nal) {
			if err := s.flushAU(emit); err != nil {
				return err
			}
		}
		if !s.auHasSlice {
			s.auIsKey = false
		}
		s.appendAnnexBNAL(nal)
		s.appendAVCCNAL(nal)
		s.auHasSlice = true
	default:
		// SEI or other supplemental NALs attached to current AU if any.
		if s.auHasSlice {
			s.appendAnnexBNAL(nal)
			s.appendAVCCNAL(nal)
		}
	}
	return nil
}

func (s *AnnexBSplitter) appendAnnexBNAL(nal []byte) {
	s.auBuf = append(s.auBuf, 0x00, 0x00, 0x00, 0x01)
	s.auBuf = append(s.auBuf, nal...)
}

func (s *AnnexBSplitter) appendAVCCNAL(nal []byte) {
	var hdr [4]byte
	binary.BigEndian.PutUint32(hdr[:], uint32(len(nal)))
	s.auAVCCBuf = append(s.auAVCCBuf, hdr[:]...)
	s.auAVCCBuf = append(s.auAVCCBuf, nal...)
}

func (s *AnnexBSplitter) flushAU(emit func(H264Chunk) error) error {
	if !s.auHasSlice || len(s.auBuf) == 0 {
		s.auBuf = s.auBuf[:0]
		s.auAVCCBuf = s.auAVCCBuf[:0]
		s.auIsKey = false
		s.auHasSlice = false
		return nil
	}
	out := make([]byte, len(s.auBuf))
	copy(out, s.auBuf)
	var avccOut []byte
	if len(s.auAVCCBuf) > 0 {
		avccOut = make([]byte, len(s.auAVCCBuf))
		copy(avccOut, s.auAVCCBuf)
	}
	key := s.auIsKey
	var paramSets [][]byte
	if key {
		if len(s.sps) > 0 {
			paramSets = append(paramSets, append([]byte(nil), s.sps...))
		}
		if len(s.pps) > 0 {
			paramSets = append(paramSets, append([]byte(nil), s.pps...))
		}
	}
	s.auBuf = s.auBuf[:0]
	s.auAVCCBuf = s.auAVCCBuf[:0]
	s.auIsKey = false
	s.auHasSlice = false
	return emit(H264Chunk{
		Data:      out,
		Key:       key,
		AVCCData:  avccOut,
		ParamSets: paramSets,
		PTSUs:     uint64(time.Now().UnixMicro()),
	})
}

func findStartCode(b []byte, from int) (idx int, length int) {
	for i := from; i+2 < len(b); i++ {
		if b[i] == 0 && b[i+1] == 0 {
			if b[i+2] == 1 {
				return i, 3
			}
			if i+3 < len(b) && b[i+2] == 0 && b[i+3] == 1 {
				return i, 4
			}
		}
	}
	return -1, 0
}

// AnnexBToAVCC converts an Annex-B H.264 or HEVC access unit into 4-byte big-endian
// length-prefixed AVCC/HVCC NALUs (slice/SEI NALUs only), extracting parameter sets
// (H.264: SPS/PPS; HEVC: VPS/SPS/PPS) and reporting whether an IDR/IRAP slice is present.
func AnnexBToAVCC(annexB []byte, isHEVC bool) (avcc []byte, paramSets [][]byte, hasIDR bool) {
	if len(annexB) == 0 {
		return nil, nil, false
	}
	offset := 0
	for {
		sc1, sc1Len := findStartCode(annexB, offset)
		if sc1 < 0 {
			break
		}
		start := sc1 + sc1Len
		sc2, _ := findStartCode(annexB, start)
		end := len(annexB)
		if sc2 >= 0 {
			end = sc2
		}
		nal := annexB[start:end]
		if len(nal) > 0 {
			if isHEVC {
				if len(nal) >= 2 {
					nalType := (nal[0] >> 1) & 0x3F
					switch {
					case nalType == 32 || nalType == 33 || nalType == 34:
						paramSets = append(paramSets, append([]byte(nil), nal...))
					case nalType == 35: // AUD
					default:
						if nalType >= 16 && nalType <= 21 {
							hasIDR = true
						}
						var hdr [4]byte
						binary.BigEndian.PutUint32(hdr[:], uint32(len(nal)))
						avcc = append(avcc, hdr[:]...)
						avcc = append(avcc, nal...)
					}
				}
			} else {
				nalType := nal[0] & 0x1F
				switch nalType {
				case 7, 8:
					paramSets = append(paramSets, append([]byte(nil), nal...))
				case 9: // AUD
				default:
					if nalType == 5 {
						hasIDR = true
					}
					var hdr [4]byte
					binary.BigEndian.PutUint32(hdr[:], uint32(len(nal)))
					avcc = append(avcc, hdr[:]...)
					avcc = append(avcc, nal...)
				}
			}
		}
		if sc2 < 0 {
			break
		}
		offset = sc2
	}
	return avcc, paramSets, hasIDR
}

// avccToAnnexB converts 4-byte BE length-prefixed AVCC/HVCC access unit bytes into Annex-B,
// prepending paramSets (each with a 4-byte start code) when provided.
func avccToAnnexB(avcc []byte, paramSets [][]byte) []byte {
	capHint := len(avcc)
	for _, ps := range paramSets {
		capHint += 4 + len(ps)
	}
	out := make([]byte, 0, capHint)
	for _, ps := range paramSets {
		if len(ps) == 0 {
			continue
		}
		out = append(out, 0x00, 0x00, 0x00, 0x01)
		out = append(out, ps...)
	}
	off := 0
	for off+4 <= len(avcc) {
		n := int(binary.BigEndian.Uint32(avcc[off : off+4]))
		off += 4
		if n <= 0 || off+n > len(avcc) {
			break
		}
		out = append(out, 0x00, 0x00, 0x00, 0x01)
		out = append(out, avcc[off:off+n]...)
		off += n
	}
	return out
}

func stripLeadingStartCode(nal []byte) []byte {
	if len(nal) >= 4 && nal[0] == 0 && nal[1] == 0 && nal[2] == 0 && nal[3] == 1 {
		return nal[4:]
	}
	if len(nal) >= 3 && nal[0] == 0 && nal[1] == 0 && nal[2] == 1 {
		return nal[3:]
	}
	return nal
}

// BuildAVCCConfig builds an ISO/IEC 14496-15 §5.3.3.1 AVCDecoderConfigurationRecord (avcC box)
// and RFC 6381 codec string (e.g., "avc1.640028") from raw H.264 SPS and PPS NALUs.
func BuildAVCCConfig(sps, pps []byte) ([]byte, string, error) {
	sps = stripLeadingStartCode(sps)
	pps = stripLeadingStartCode(pps)
	if len(sps) < 4 {
		return nil, "", errors.New("h264 SPS too short")
	}
	if len(pps) == 0 {
		return nil, "", errors.New("h264 PPS is empty")
	}
	if len(sps) > 0xFFFF || len(pps) > 0xFFFF {
		return nil, "", errors.New("h264 parameter set exceeds uint16 length")
	}

	profileIDC := sps[1]
	profileCompat := sps[2]
	levelIDC := sps[3]
	codecStr := fmt.Sprintf("avc1.%02X%02X%02X", profileIDC, profileCompat, levelIDC)

	avcC := make([]byte, 0, 11+len(sps)+len(pps))
	avcC = append(avcC,
		0x01,          // configurationVersion
		profileIDC,    // AVCProfileIndication
		profileCompat, // profile_compatibility
		levelIDC,      // AVCLevelIndication
		0xFF,          // 6 reserved '1' bits + lengthSizeMinusOne (3 => 4-byte NAL length)
		0xE1,          // 3 reserved '1' bits + numOfSequenceParameterSets (1)
		byte(len(sps)>>8), byte(len(sps)),
	)
	avcC = append(avcC, sps...)
	avcC = append(avcC,
		0x01, // numOfPictureParameterSets (1)
		byte(len(pps)>>8), byte(len(pps)),
	)
	avcC = append(avcC, pps...)
	return avcC, codecStr, nil
}

// ParseCodecStringFromAVCC derives an RFC 6381 "avc1.PPCCLL" codec string from an ISO BMFF avcC record.
func ParseCodecStringFromAVCC(avcC []byte) (string, error) {
	if len(avcC) < 4 || avcC[0] != 0x01 {
		return "", errors.New("invalid avcC configuration record")
	}
	return fmt.Sprintf("avc1.%02X%02X%02X", avcC[1], avcC[2], avcC[3]), nil
}

// ParseCodecStringFromHVCC derives an RFC 6381 "hvc1.*" codec string from an ISO BMFF hvcC record.
func ParseCodecStringFromHVCC(hvcC []byte) (string, error) {
	if len(hvcC) < 13 || hvcC[0] != 0x01 {
		return "", errors.New("invalid hvcC configuration record")
	}
	profileSpace := (hvcC[1] >> 6) & 0x03
	tierFlag := (hvcC[1] >> 5) & 0x01
	profileIDC := hvcC[1] & 0x1F
	compatFlags := binary.BigEndian.Uint32(hvcC[2:6])
	var constraints [6]byte
	copy(constraints[:], hvcC[6:12])
	levelIDC := hvcC[12]
	return formatHEVCCodecString(profileSpace, tierFlag, profileIDC, compatFlags, constraints, levelIDC), nil
}

func formatHEVCCodecString(profileSpace, tierFlag, profileIDC uint8, compatFlags uint32, constraints [6]byte, levelIDC uint8) string {
	var spaceStr string
	switch profileSpace {
	case 1:
		spaceStr = "A"
	case 2:
		spaceStr = "B"
	case 3:
		spaceStr = "C"
	}
	tierChar := "L"
	if tierFlag != 0 {
		tierChar = "H"
	}
	revCompat := bits.Reverse32(compatFlags)

	var b strings.Builder
	fmt.Fprintf(&b, "hvc1.%s%d.%X.%s%d", spaceStr, profileIDC, revCompat, tierChar, levelIDC)

	lastNonZero := -1
	for i := len(constraints) - 1; i >= 0; i-- {
		if constraints[i] != 0 {
			lastNonZero = i
			break
		}
	}
	if lastNonZero < 0 {
		b.WriteString(".00")
	} else {
		for i := 0; i <= lastNonZero; i++ {
			fmt.Fprintf(&b, ".%X", constraints[i])
		}
	}
	return b.String()
}

func removeEmulationPrevention(data []byte) []byte {
	out := make([]byte, 0, len(data))
	zeros := 0
	for _, v := range data {
		if zeros == 2 && v == 0x03 {
			zeros = 0
			continue
		}
		out = append(out, v)
		if v == 0x00 {
			if zeros < 2 {
				zeros++
			}
		} else {
			zeros = 0
		}
	}
	return out
}

type bitReader struct {
	data   []byte
	bitPos int
}

func (r *bitReader) remaining() int {
	return len(r.data)*8 - r.bitPos
}

func (r *bitReader) readBits(n int) (uint32, bool) {
	if n < 0 || n > 32 || r.remaining() < n {
		return 0, false
	}
	var out uint32
	for i := 0; i < n; i++ {
		byteIdx := r.bitPos >> 3
		bitIdx := 7 - (r.bitPos & 7)
		out = (out << 1) | uint32((r.data[byteIdx]>>bitIdx)&1)
		r.bitPos++
	}
	return out, true
}

func (r *bitReader) readUE() (uint32, bool) {
	zeros := 0
	for {
		b, ok := r.readBits(1)
		if !ok {
			return 0, false
		}
		if b == 1 {
			break
		}
		zeros++
		if zeros > 31 {
			return 0, false
		}
	}
	if zeros == 0 {
		return 0, true
	}
	suffix, ok := r.readBits(zeros)
	if !ok {
		return 0, false
	}
	return (uint32(1) << zeros) - 1 + suffix, true
}

// BuildHVCCConfig builds an ISO/IEC 14496-15 §8.3.3.1 HEVCDecoderConfigurationRecord (hvcC box)
// and RFC 6381 codec string (e.g., "hvc1.1.6.L120.90") from raw HEVC VPS, SPS, and PPS NALUs.
func BuildHVCCConfig(vps, sps, pps []byte) ([]byte, string, error) {
	vps = stripLeadingStartCode(vps)
	sps = stripLeadingStartCode(sps)
	pps = stripLeadingStartCode(pps)
	if len(sps) < 15 {
		return nil, "", errors.New("hevc SPS too short")
	}
	if len(pps) == 0 {
		return nil, "", errors.New("hevc PPS is empty")
	}
	if len(vps) > 0xFFFF || len(sps) > 0xFFFF || len(pps) > 0xFFFF {
		return nil, "", errors.New("hevc parameter set exceeds uint16 length")
	}

	rbsp := removeEmulationPrevention(sps[2:])
	br := &bitReader{data: rbsp}
	if _, ok := br.readBits(4); !ok { // sps_video_parameter_set_id
		return nil, "", errors.New("hevc SPS truncated")
	}
	maxSubLayersMinus1, ok := br.readBits(3)
	if !ok {
		return nil, "", errors.New("hevc SPS truncated")
	}
	temporalIDNesting, ok := br.readBits(1)
	if !ok {
		return nil, "", errors.New("hevc SPS truncated")
	}

	// profile_tier_level(1, maxSubLayersMinus1)
	profileSpace, ok := br.readBits(2)
	if !ok {
		return nil, "", errors.New("hevc SPS missing profile_tier_level")
	}
	tierFlag, ok := br.readBits(1)
	if !ok {
		return nil, "", errors.New("hevc SPS missing tier_flag")
	}
	profileIDC, ok := br.readBits(5)
	if !ok {
		return nil, "", errors.New("hevc SPS missing profile_idc")
	}
	compatFlags, ok := br.readBits(32)
	if !ok {
		return nil, "", errors.New("hevc SPS missing profile_compatibility_flags")
	}
	var constraints [6]byte
	for i := 0; i < 6; i++ {
		v, ok := br.readBits(8)
		if !ok {
			return nil, "", errors.New("hevc SPS missing constraint_indicator_flags")
		}
		constraints[i] = byte(v)
	}
	levelIDC, ok := br.readBits(8)
	if !ok {
		return nil, "", errors.New("hevc SPS missing level_idc")
	}

	// Optional sub-layer profile/level flags and chroma/bit-depth metadata.
	chromaFormat := uint8(1) // default 4:2:0
	bitDepthLumaMinus8 := uint8(0)
	bitDepthChromaMinus8 := uint8(0)
	if parseRest := func() bool {
		if maxSubLayersMinus1 > 0 {
			subProfilePresent := make([]bool, maxSubLayersMinus1)
			subLevelPresent := make([]bool, maxSubLayersMinus1)
			for i := uint32(0); i < maxSubLayersMinus1; i++ {
				p, ok := br.readBits(1)
				if !ok {
					return false
				}
				l, ok := br.readBits(1)
				if !ok {
					return false
				}
				subProfilePresent[i] = p != 0
				subLevelPresent[i] = l != 0
			}
			for i := maxSubLayersMinus1; i < 8; i++ {
				if _, ok := br.readBits(2); !ok {
					return false
				}
			}
			for i := uint32(0); i < maxSubLayersMinus1; i++ {
				if subProfilePresent[i] {
					for skip := 0; skip < 11; skip++ {
						if _, ok := br.readBits(8); !ok {
							return false
						}
					}
				}
				if subLevelPresent[i] {
					if _, ok := br.readBits(8); !ok {
						return false
					}
				}
			}
		}
		if _, ok := br.readUE(); !ok { // sps_seq_parameter_set_id
			return false
		}
		cf, ok := br.readUE()
		if !ok {
			return false
		}
		chromaFormat = uint8(cf & 0x03)
		if cf == 3 {
			if _, ok := br.readBits(1); !ok { // separate_colour_plane_flag
				return false
			}
		}
		if _, ok := br.readUE(); !ok { // pic_width_in_luma_samples
			return false
		}
		if _, ok := br.readUE(); !ok { // pic_height_in_luma_samples
			return false
		}
		confWin, ok := br.readBits(1)
		if !ok {
			return false
		}
		if confWin != 0 {
			for i := 0; i < 4; i++ {
				if _, ok := br.readUE(); !ok {
					return false
				}
			}
		}
		bdLuma, ok := br.readUE()
		if !ok {
			return false
		}
		bdChroma, ok := br.readUE()
		if !ok {
			return false
		}
		bitDepthLumaMinus8 = uint8(bdLuma & 0x07)
		bitDepthChromaMinus8 = uint8(bdChroma & 0x07)
		return true
	}; !parseRest() {
		// Fall back to standard 4:2:0 8-bit defaults when SPS omits trailing fields.
		chromaFormat = 1
		bitDepthLumaMinus8 = 0
		bitDepthChromaMinus8 = 0
	}

	type nalArray struct {
		nalType uint8
		data    []byte
	}
	var arrays []nalArray
	if len(vps) > 0 {
		arrays = append(arrays, nalArray{nalType: 32, data: vps})
	}
	arrays = append(arrays,
		nalArray{nalType: 33, data: sps},
		nalArray{nalType: 34, data: pps},
	)

	totalLen := 23
	for _, a := range arrays {
		totalLen += 5 + len(a.data)
	}
	hvcC := make([]byte, 0, totalLen)
	hvcC = append(hvcC,
		0x01, // configurationVersion
		byte((profileSpace<<6)|(tierFlag<<5)|(profileIDC&0x1F)),
		byte(compatFlags>>24), byte(compatFlags>>16), byte(compatFlags>>8), byte(compatFlags),
		constraints[0], constraints[1], constraints[2], constraints[3], constraints[4], constraints[5],
		byte(levelIDC),
		0xF0, 0x00, // min_spatial_segmentation_idc = 0
		0xFC,                           // parallelismType = 0
		0xFC|(chromaFormat&0x03),       // chromaFormat
		0xF8|(bitDepthLumaMinus8&0x07), // bitDepthLumaMinus8
		0xF8|(bitDepthChromaMinus8&0x07),
		0x00, 0x00, // avgFrameRate = 0
		byte(((maxSubLayersMinus1+1)&0x07)<<3)|byte((temporalIDNesting&0x01)<<2)|0x03, // numTemporalLayers, temporalIdNested, lengthSizeMinusOne=3
		byte(len(arrays)),
	)
	for _, a := range arrays {
		hvcC = append(hvcC,
			0x80|(a.nalType&0x3F), // array_completeness=1 | nal_unit_type
			0x00, 0x01,            // numNalus = 1
			byte(len(a.data)>>8), byte(len(a.data)),
		)
		hvcC = append(hvcC, a.data...)
	}

	codecStr := formatHEVCCodecString(uint8(profileSpace), uint8(tierFlag), uint8(profileIDC), compatFlags, constraints, uint8(levelIDC))
	return hvcC, codecStr, nil
}

// StartH264Stream captures the local desktop as an Annex-B H.264 stream until ctx is cancelled.
func (e *Engine) StartH264Stream(
	ctx context.Context,
	preset string,
	onMeta func(H264Meta) error,
	onChunk func(H264Chunk) error,
) error {
	return e.StartVideoStream(ctx, preset, "h264", onMeta, nil, onChunk)
}

// NormalizeVideoCodec normalizes a requested codec name ("hevc" or "h264").
func NormalizeVideoCodec(codec string) string {
	switch strings.ToLower(strings.TrimSpace(codec)) {
	case "hevc", "h265", "h.265":
		return "hevc"
	default:
		return "h264"
	}
}

// StartVideoStream captures the local desktop as an Annex-B (and AVCC/HVCC) H.264 or HEVC stream,
// preferring native ScreenCaptureKit + VideoToolbox on macOS and falling back to ffmpeg.
// onMeta is emitted strictly AFTER capture initialization succeeds (never before bh_sck_start or ffmpeg start).
func (e *Engine) StartVideoStream(
	ctx context.Context,
	preset string,
	codec string,
	onMeta func(H264Meta) error,
	onReady func(StreamControl),
	onChunk func(H264Chunk) error,
) error {
	if err := e.prepareActive(ctx); err != nil {
		return err
	}
	if e.isScreenRecordingDenied(ctx) {
		return ErrScreenRecordingDenied
	}
	// On-demand wake: only block waiting 450ms when macOS reports the display is actually asleep.
	if macDisplayIsAsleep() {
		e.wakeMacDisplay(true)
	}
	e.acquireStreamLease()
	defer e.releaseStreamLease()

	presetName, cfg := ResolveVideoPreset(preset)
	codecName := NormalizeVideoCodec(codec)
	srcW, srcH, bounds, ok := mainDisplayMetricsWithEnv(ctx, e.Env())
	if !ok {
		// On virtual Linux displays, prefer the configured virtual screen resolution if available.
		if e.vm != nil {
			vst := e.vm.Status()
			if vst.Virtual {
				if vw, vh, parsed := parseWxH(e.vm.cfg.Resolution); parsed {
					srcW, srcH = vw, vh
					bounds = displayBounds{Width: float64(vw), Height: float64(vh)}
					ok = true
				}
			}
		}
	}
	if !ok {
		st, err := e.Status(ctx)
		if err != nil {
			return err
		}
		bounds = displayBounds{
			X:      st.LogicalX,
			Y:      st.LogicalY,
			Width:  st.LogicalWidth,
			Height: st.LogicalHeight,
		}
		if bounds.Width <= 0 || bounds.Height <= 0 {
			bounds = fallbackBounds(ctx)
		}
		srcW = int(bounds.Width)
		srcH = int(bounds.Height)
	}
	w, h := fitDimensions(srcW, srcH, cfg.MaxDim)
	if w < 16 || h < 16 {
		return errors.New("invalid desktop frame dimensions")
	}

	if nativeCaptureAvailable() {
		meta := H264Meta{
			Width:         w,
			Height:        h,
			LogicalX:      bounds.X,
			LogicalY:      bounds.Y,
			LogicalWidth:  bounds.Width,
			LogicalHeight: bounds.Height,
			FPS:           cfg.FPS,
			BitrateKbps:   cfg.BitrateKbps,
			Preset:        presetName,
			Codec:         codecName,
			Backend:       "sck/" + codecName,
		}
		nativeCtx, nativeCancel := context.WithCancel(ctx)
		defer nativeCancel()

		var (
			metaMu   sync.Mutex
			metaSent bool
			metaErr  error
		)
		emitMetaOnce := func() error {
			metaMu.Lock()
			defer metaMu.Unlock()
			if metaSent {
				return metaErr
			}
			metaSent = true
			if onMeta != nil {
				metaErr = onMeta(meta)
			}
			return metaErr
		}

		emitted := 0
		err := startNativeVideoStream(
			nativeCtx,
			w, h, cfg.FPS, cfg.BitrateKbps, codecName,
			func(ctrl StreamControl) {
				if merr := emitMetaOnce(); merr != nil {
					nativeCancel()
					return
				}
				if onReady != nil {
					onReady(ctrl)
				}
			},
			func(c H264Chunk) error {
				if merr := emitMetaOnce(); merr != nil {
					return merr
				}
				emitted++
				if onChunk != nil {
					return onChunk(c)
				}
				return nil
			},
		)
		metaMu.Lock()
		merr := metaErr
		metaMu.Unlock()
		if merr != nil {
			return merr
		}
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if emitted > 0 || err == nil {
			return err
		}
		// Propagate ScreenCaptureKit permission errors or capture interruption directly.
		lower := strings.ToLower(err.Error())
		if IsScreenRecordingDeniedError(err) || strings.Contains(lower, "declined") || strings.Contains(lower, "permission") {
			e.recordScreenRecording("denied")
			return fmt.Errorf("%w: %v", ErrScreenRecordingDenied, err)
		}
		if errors.Is(err, ErrCaptureInterrupted) || errors.Is(err, ErrCaptureStalled) {
			return err
		}
	}

	ffmpegPath, err := exec.LookPath("ffmpeg")
	if err != nil {
		return errors.New("ffmpeg is required to enable video streaming")
	}

	encoders := h264EncodersForOS()
	if len(encoders) == 0 {
		return fmt.Errorf("video streaming unsupported on %s", runtime.GOOS)
	}

	var lastErr error
	for _, enc := range encoders {
		emitted := 0
		meta := H264Meta{
			Width:         w,
			Height:        h,
			LogicalX:      bounds.X,
			LogicalY:      bounds.Y,
			LogicalWidth:  bounds.Width,
			LogicalHeight: bounds.Height,
			FPS:           cfg.FPS,
			BitrateKbps:   cfg.BitrateKbps,
			Preset:        presetName,
			Codec:         "h264",
			Backend:       "ffmpeg/" + enc,
		}
		ctrl := newFFmpegStreamControl(cfg.BitrateKbps, nil)
		metaSent := false
		ffmpegEnv := resolveStreamEnvForOS(e.Env())
		args := buildFFmpegH264Args(enc, ffmpegEnv, srcW, srcH, w, h, cfg)
		err := runFFmpegH264(ctx, ffmpegPath, ffmpegEnv, args, func(c H264Chunk) error {
			if !metaSent {
				metaSent = true
				if onMeta != nil {
					if merr := onMeta(meta); merr != nil {
						return merr
					}
				}
				if onReady != nil {
					onReady(ctrl)
				}
			}
			emitted++
			if onChunk != nil {
				return onChunk(c)
			}
			return nil
		})
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if emitted > 0 || err == nil {
			return err
		}
		lastErr = err
	}
	if lastErr != nil {
		return lastErr
	}
	return errors.New("ffmpeg failed to emit video frames")
}

func parseWxH(s string) (int, int, bool) {
	s = strings.TrimSpace(strings.ToLower(s))
	parts := strings.Split(s, "x")
	if len(parts) != 2 {
		return 0, 0, false
	}
	w, errW := strconv.Atoi(strings.TrimSpace(parts[0]))
	h, errH := strconv.Atoi(strings.TrimSpace(parts[1]))
	if errW != nil || errH != nil || w <= 0 || h <= 0 {
		return 0, 0, false
	}
	return w, h, true
}

func fitDimensions(srcW, srcH, maxDim int) (int, int) {
	if srcW <= 0 || srcH <= 0 {
		return 0, 0
	}
	w, h := srcW, srcH
	if maxDim > 0 && (w > maxDim || h > maxDim) {
		if w >= h {
			h = (h * maxDim) / w
			w = maxDim
		} else {
			w = (w * maxDim) / h
			h = maxDim
		}
	}
	return evenDim(w), evenDim(h)
}

func evenDim(v int) int {
	if v <= 0 {
		return 0
	}
	if v%2 != 0 {
		return v - 1
	}
	return v
}

func h264EncodersForOS() []string {
	switch runtime.GOOS {
	case "darwin":
		return []string{"h264_videotoolbox", "libx264"}
	case "linux":
		return []string{"h264_nvenc", "h264_vaapi", "libx264"}
	case "windows":
		return []string{"h264_nvenc", "h264_qsv", "h264_mf", "libx264"}
	default:
		return nil
	}
}

func buildFFmpegH264Args(encoder string, env []string, srcW, srcH, w, h int, cfg VideoPresetConfig) []string {
	return buildFFmpegH264ArgsForOS(runtime.GOOS, encoder, env, srcW, srcH, w, h, cfg)
}

func buildFFmpegH264ArgsForOS(goos, encoder string, env []string, srcW, srcH, w, h int, cfg VideoPresetConfig) []string {
	fpsVal := cfg.FPS
	if fpsVal <= 0 {
		fpsVal = 30
	}
	fps := strconv.Itoa(fpsVal)
	// 1-second GOP keeps drop/late-join recovery <=1s on ffmpeg backends where
	// on-demand ForceKeyframe is not supported.
	gop := strconv.Itoa(fpsVal)
	kbps := strconv.Itoa(cfg.BitrateKbps)
	maxKbps := strconv.Itoa((cfg.BitrateKbps * 15) / 10)

	var args []string
	args = append(args, "-loglevel", "error", "-nostdin", "-fflags", "nobuffer", "-flags", "low_delay")
	if encoder == "h264_vaapi" {
		args = append(args, "-vaapi_device", "/dev/dri/renderD128")
	}
	switch goos {
	case "darwin":
		args = append(args, "-f", "avfoundation", "-framerate", fps, "-capture_cursor", "1", "-i", "Capture screen 0:none")
	case "linux":
		disp := envValue(env, "DISPLAY")
		if disp == "" {
			disp = strings.TrimSpace(os.Getenv("DISPLAY"))
		}
		if disp == "" {
			disp = ":0"
		}
		args = append(args, "-f", "x11grab", "-framerate", fps)
		if srcW > 0 && srcH > 0 {
			args = append(args, "-video_size", fmt.Sprintf("%dx%d", evenDim(srcW), evenDim(srcH)))
		}
		args = append(args, "-i", disp)
	case "windows":
		args = append(args, "-f", "gdigrab", "-framerate", fps, "-draw_mouse", "1", "-i", "desktop")
	}

	var vfParts []string
	if w > 0 && h > 0 && (w != evenDim(srcW) || h != evenDim(srcH)) {
		vfParts = append(vfParts, fmt.Sprintf("scale=%d:%d:flags=fast_bilinear", w, h))
	}
	if encoder == "h264_vaapi" {
		vfParts = append(vfParts, "format=nv12", "hwupload")
	}
	if len(vfParts) > 0 {
		args = append(args, "-vf", strings.Join(vfParts, ","))
	}

	switch encoder {
	case "h264_videotoolbox":
		args = append(args,
			"-c:v", "h264_videotoolbox",
			"-realtime", "1",
			"-prio_speed", "1",
			"-profile:v", "high",
			"-bf", "0",
			"-pix_fmt", "nv12",
		)
	case "h264_nvenc":
		args = append(args,
			"-c:v", "h264_nvenc",
			"-preset", "p1",
			"-tune", "ull",
			"-rc", "vbr",
			"-cq", "24",
			"-b:v", "0",
			"-aud", "1",
			"-bf", "0",
			"-pix_fmt", "yuv420p",
		)
	case "h264_vaapi":
		args = append(args,
			"-c:v", "h264_vaapi",
			"-bf", "0",
		)
	case "h264_qsv":
		args = append(args,
			"-c:v", "h264_qsv",
			"-preset", "veryfast",
			"-bf", "0",
			"-pix_fmt", "nv12",
		)
	case "h264_mf":
		args = append(args,
			"-c:v", "h264_mf",
			"-rate_control", "cbr",
			"-scenario", "display_remoting",
			"-pix_fmt", "nv12",
		)
	default:
		args = append(args,
			"-c:v", "libx264",
			"-preset", "ultrafast",
			"-tune", "zerolatency",
			"-profile:v", "high",
			"-bf", "0",
			"-pix_fmt", "yuv420p",
			"-threads", "0",
			"-crf", "23",
			"-x264-params", "repeat-headers=1:aud=1",
		)
	}
	args = append(args,
		"-colorspace", "bt709",
		"-color_primaries", "bt709",
		"-color_trc", "bt709",
		"-g", gop,
	)
	switch encoder {
	case "h264_videotoolbox", "h264_vaapi", "h264_qsv", "h264_mf":
		args = append(args,
			"-b:v", kbps+"k",
			"-maxrate", maxKbps+"k",
			"-bufsize", kbps+"k",
		)
	default:
		// Constrained VBR (CRF/CQ + VBV ceiling) for libx264 and h264_nvenc keeps
		// static desktops lightweight instead of pumping full ABR bitrate every GOP,
		// while capping motion bursts cleanly within cfg.BitrateKbps.
		args = append(args,
			"-maxrate", kbps+"k",
			"-bufsize", kbps+"k",
		)
	}
	args = append(args,
		"-flush_packets", "1",
		"-f", "h264",
		"pipe:1",
	)
	return args
}

func envValue(env []string, key string) string {
	prefix := key + "="
	for _, item := range env {
		if strings.HasPrefix(item, prefix) {
			return strings.TrimPrefix(item, prefix)
		}
	}
	return ""
}

func runFFmpegH264(ctx context.Context, ffmpegPath string, env, args []string, emit func(H264Chunk) error) error {
	cmd := exec.CommandContext(ctx, ffmpegPath, args...)
	if len(env) > 0 {
		cmd.Env = mergeEnv(os.Environ(), env)
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return err
	}
	var errBuf bytes.Buffer
	cmd.Stderr = &errBuf
	if err := cmd.Start(); err != nil {
		return err
	}

	splitter := &AnnexBSplitter{}
	buf := make([]byte, 32*1024)
	var readErr error
	for {
		n, rerr := stdout.Read(buf)
		if n > 0 {
			if perr := splitter.Push(buf[:n], emit); perr != nil {
				readErr = perr
				break
			}
		}
		if rerr != nil {
			if !errors.Is(rerr, io.EOF) {
				readErr = rerr
			}
			break
		}
	}
	if readErr == nil {
		_ = splitter.Flush(emit)
	}

	if cmd.Process != nil && readErr != nil {
		_ = cmd.Process.Kill()
	}
	waitDone := make(chan error, 1)
	go func() { waitDone <- cmd.Wait() }()
	var waitErr error
	select {
	case waitErr = <-waitDone:
	case <-time.After(2 * time.Second):
		if cmd.Process != nil {
			_ = cmd.Process.Kill()
		}
		waitErr = <-waitDone
	}

	if readErr != nil {
		return readErr
	}
	if waitErr != nil && ctx.Err() == nil {
		msg := strings.TrimSpace(errBuf.String())
		if msg != "" {
			return fmt.Errorf("ffmpeg: %s", msg)
		}
		return waitErr
	}
	return ctx.Err()
}
