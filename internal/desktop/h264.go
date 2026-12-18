package desktop

import (
	"bytes"
	"cmp"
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

const DefaultFirstFrameWatchdog, DefaultCaptureInitTimeout = 8 * time.Second, 5 * time.Second

type VideoPresetConfig struct {
	FPS, MaxDim, BitrateKbps int
}

var videoPresets = map[string]VideoPresetConfig{"ultra": {FPS: 60, MaxDim: 3840, BitrateKbps: 35000}, "high": {FPS: 60, MaxDim: 2560, BitrateKbps: 16000}, "medium": {FPS: 30, MaxDim: 1920, BitrateKbps: 4500}, "low": {FPS: 20, MaxDim: 1280, BitrateKbps: 1800}, "preview": {FPS: 4, MaxDim: 640, BitrateKbps: 600}}

type StreamControl interface {
	SetBitrate(kbps int)
	ForceKeyframe()
}

// InputActivityWaker is an optional StreamControl extension implemented by
// damage-driven capture backends (e.g. macOS ScreenCaptureKit) so HID input
// immediately wakes capture/encoding to full 60fps in <16ms after idle pauses.
type InputActivityWaker interface {
	WakeCapture()
}
type ffmpegStreamControl struct {
	bitrateKbps, keyframeRequests atomic.Int32
	onForceKeyframe               func()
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
func ResolveVideoPreset(name string) (string, VideoPresetConfig) {
	key := strings.ToLower(strings.TrimSpace(name))
	if cfg, ok := videoPresets[key]; ok {
		return key, cfg
	}
	return "high", videoPresets["high"]
}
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

type H264Chunk struct {
	Data          []byte
	Key           bool
	AVCCData      []byte
	ParamSets     [][]byte
	CodecDesc     []byte
	PTSUs         uint64
	IdleHeartbeat bool
}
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
type AnnexBSplitter struct {
	isHEVC                               bool
	buf, vps, sps, pps, auBuf, auAVCCBuf []byte
	auIsKey, auHasSlice                  bool
}

func (s *AnnexBSplitter) Push(p []byte, emit func(H264Chunk) error) error {
	if len(p) == 0 {
		return nil
	}
	if len(s.buf) == 0 {
		offset := 0
		sc1, sc1Len := findStartCode(p, offset)
		for sc1 >= 0 {
			sc2, sc2Len := findStartCode(p, sc1+sc1Len)
			if sc2 < 0 {
				offset = sc1
				break
			}
			nal := p[sc1+sc1Len : sc2]
			if err := s.handleNAL(nal, emit); err != nil {
				s.buf = append(s.buf[:0], p[sc2:]...)
				return err
			}
			offset = sc2
			sc1, sc1Len = sc2, sc2Len
		}
		if sc1 < 0 && len(p)-offset > 4 {
			offset = len(p) - 4
		}
		if offset < len(p) {
			s.buf = append(s.buf[:0], p[offset:]...)
		}
		return nil
	}
	s.buf = append(s.buf, p...)
	offset := 0
	sc1, sc1Len := findStartCode(s.buf, offset)
	for sc1 >= 0 {
		sc2, sc2Len := findStartCode(s.buf, sc1+sc1Len)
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
		sc1, sc1Len = sc2, sc2Len
	}
	if sc1 < 0 && len(s.buf)-offset > 4 {
		offset = len(s.buf) - 4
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
func isFirstSliceOfFrame(nal []byte) bool     { return len(nal) <= 1 || (nal[1]&0x80) != 0 }
func isFirstHEVCSliceOfFrame(nal []byte) bool { return len(nal) <= 2 || (nal[2]&0x80) != 0 }
func (s *AnnexBSplitter) handleNAL(nal []byte, emit func(H264Chunk) error) error {
	if len(nal) == 0 {
		return nil
	}
	if s.isHEVC {
		return s.handleHEVCNAL(nal, emit)
	}
	nalType := nal[0] & 0x1F
	switch nalType {
	case 7:
		if s.auHasSlice {
			if err := s.flushAU(emit); err != nil {
				return err
			}
		}
		if !bytes.Equal(s.sps, nal) {
			s.sps = append(s.sps[:0], nal...)
		}
	case 8:
		if s.auHasSlice {
			if err := s.flushAU(emit); err != nil {
				return err
			}
		}
		if !bytes.Equal(s.pps, nal) {
			s.pps = append(s.pps[:0], nal...)
		}
	case 9:
		if s.auHasSlice {
			return s.flushAU(emit)
		}
	case 5:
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
	case 1:
		if s.auHasSlice && isFirstSliceOfFrame(nal) {
			if err := s.flushAU(emit); err != nil {
				return err
			}
		}
		zzSet(!s.auHasSlice, &s.auIsKey, false)
		s.appendAnnexBNAL(nal)
		s.appendAVCCNAL(nal)
		s.auHasSlice = true
	default:
		if s.auHasSlice {
			s.appendAnnexBNAL(nal)
			s.appendAVCCNAL(nal)
		}
	}
	return nil
}
func (s *AnnexBSplitter) handleHEVCNAL(nal []byte, emit func(H264Chunk) error) error {
	if len(nal) < 2 {
		return nil
	}
	nalType := (nal[0] >> 1) & 0x3F
	switch {
	case nalType == 32:
		if s.auHasSlice {
			if err := s.flushAU(emit); err != nil {
				return err
			}
		}
		if !bytes.Equal(s.vps, nal) {
			s.vps = append(s.vps[:0], nal...)
		}
	case nalType == 33:
		if s.auHasSlice {
			if err := s.flushAU(emit); err != nil {
				return err
			}
		}
		if !bytes.Equal(s.sps, nal) {
			s.sps = append(s.sps[:0], nal...)
		}
	case nalType == 34:
		if s.auHasSlice {
			if err := s.flushAU(emit); err != nil {
				return err
			}
		}
		if !bytes.Equal(s.pps, nal) {
			s.pps = append(s.pps[:0], nal...)
		}
	case nalType == 35:
		if s.auHasSlice {
			return s.flushAU(emit)
		}
	case nalType >= 16 && nalType <= 21:
		if s.auHasSlice && isFirstHEVCSliceOfFrame(nal) {
			if err := s.flushAU(emit); err != nil {
				return err
			}
		}
		if !s.auHasSlice {
			if len(s.vps) > 0 {
				s.appendAnnexBNAL(s.vps)
			}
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
	case nalType <= 9:
		if s.auHasSlice && isFirstHEVCSliceOfFrame(nal) {
			if err := s.flushAU(emit); err != nil {
				return err
			}
		}
		zzSet(!s.auHasSlice, &s.auIsKey, false)
		s.appendAnnexBNAL(nal)
		s.appendAVCCNAL(nal)
		s.auHasSlice = true
	default:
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
	s.auAVCCBuf = binary.BigEndian.AppendUint32(s.auAVCCBuf, uint32(len(nal)))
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
		psCap := 0
		if s.isHEVC && len(s.vps) > 0 {
			psCap++
		}
		if len(s.sps) > 0 {
			psCap++
		}
		if len(s.pps) > 0 {
			psCap++
		}
		if psCap > 0 {
			paramSets = make([][]byte, 0, psCap)
			if s.isHEVC && len(s.vps) > 0 {
				paramSets = append(paramSets, append([]byte(nil), s.vps...))
			}
			if len(s.sps) > 0 {
				paramSets = append(paramSets, append([]byte(nil), s.sps...))
			}
			if len(s.pps) > 0 {
				paramSets = append(paramSets, append([]byte(nil), s.pps...))
			}
		}
	}
	s.auBuf = s.auBuf[:0]
	s.auAVCCBuf = s.auAVCCBuf[:0]
	s.auIsKey = false
	s.auHasSlice = false
	return emit(H264Chunk{Data: out, Key: key, AVCCData: avccOut, ParamSets: paramSets, PTSUs: uint64(time.Now().UnixMicro())})
}
var h264StartCode3 = []byte{0, 0, 1}

func findStartCode(b []byte, from int) (idx int, length int) {
	if from < 0 {
		from = 0
	}
	if from+2 >= len(b) {
		return -1, 0
	}
	rel := bytes.Index(b[from:], h264StartCode3)
	if rel < 0 {
		return -1, 0
	}
	pos := from + rel
	if pos > from && b[pos-1] == 0 {
		return pos - 1, 4
	}
	return pos, 3
}
func AnnexBToAVCC(annexB []byte, isHEVC bool) (avcc []byte, paramSets [][]byte, hasIDR bool) {
	if len(annexB) == 0 {
		return nil, nil, false
	}
	sc1, sc1Len := findStartCode(annexB, 0)
	if sc1 < 0 {
		return nil, nil, false
	}
	// Reserve small slack (+32) so 3-byte Annex-B start codes expanding to 4-byte
	// AVCC length prefixes do not force a full-frame slice reallocation.
	avcc = make([]byte, 0, len(annexB)+32)
	for sc1 >= 0 {
		start := sc1 + sc1Len
		sc2, sc2Len := findStartCode(annexB, start)
		end := len(annexB)
		if sc2 >= 0 {
			end = sc2
		}
		if nal := annexB[start:end]; len(nal) > 0 {
			if isHEVC {
				if len(nal) >= 2 {
					nalType := (nal[0] >> 1) & 0x3F
					switch {
					case nalType == 32 || nalType == 33 || nalType == 34:
						paramSets = append(paramSets, append([]byte(nil), nal...))
					case nalType == 35:
					default:
						if nalType >= 16 && nalType <= 21 {
							hasIDR = true
						}
						avcc = binary.BigEndian.AppendUint32(avcc, uint32(len(nal)))
						avcc = append(avcc, nal...)
					}
				}
			} else {
				nalType := nal[0] & 0x1F
				switch nalType {
				case 7, 8:
					paramSets = append(paramSets, append([]byte(nil), nal...))
				case 9:
				default:
					if nalType == 5 {
						hasIDR = true
					}
					avcc = binary.BigEndian.AppendUint32(avcc, uint32(len(nal)))
					avcc = append(avcc, nal...)
				}
			}
		}
		sc1, sc1Len = sc2, sc2Len
	}
	return avcc, paramSets, hasIDR
}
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
	profileIDC, profileCompat, levelIDC := sps[1], sps[2], sps[3]
	codecStr, avcC := fmt.Sprintf("avc1.%02X%02X%02X", profileIDC, profileCompat, levelIDC), make([]byte, 0, 11+len(sps)+len(pps))
	avcC = append(avcC, 0x01, profileIDC, profileCompat, levelIDC, 0xFF, 0xE1, byte(len(sps)>>8), byte(len(sps)))
	avcC = append(avcC, sps...)
	avcC = append(avcC, 0x01, byte(len(pps)>>8), byte(len(pps)))
	avcC = append(avcC, pps...)
	return avcC, codecStr, nil
}
func ParseCodecStringFromAVCC(avcC []byte) (string, error) {
	if len(avcC) < 4 || avcC[0] != 0x01 {
		return "", errors.New("invalid avcC configuration record")
	}
	return fmt.Sprintf("avc1.%02X%02X%02X", avcC[1], avcC[2], avcC[3]), nil
}
func ParseCodecStringFromHVCC(hvcC []byte) (string, error) {
	if len(hvcC) < 13 || hvcC[0] != 0x01 {
		return "", errors.New("invalid hvcC configuration record")
	}
	profileSpace, tierFlag, profileIDC, compatFlags := (hvcC[1]>>6)&0x03, (hvcC[1]>>5)&0x01, hvcC[1]&0x1F, binary.BigEndian.Uint32(hvcC[2:6])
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
	zzSet(tierFlag != 0, &tierChar, "H")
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
var h264EmuPrevBytes = []byte{0x00, 0x00, 0x03}

func removeEmulationPrevention(data []byte) []byte {
	if bytes.Index(data, h264EmuPrevBytes) < 0 {
		return data
	}
	out, zeros := make([]byte, 0, len(data)), 0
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

func (r *bitReader) remaining() int { return len(r.data)*8 - r.bitPos }
func (r *bitReader) readBits(n int) (uint32, bool) {
	if n < 0 || n > 32 || r.remaining() < n {
		return 0, false
	}
	var out uint32
	for i := 0; i < n; i++ {
		byteIdx, bitIdx := r.bitPos>>3, 7-(r.bitPos&7)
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
	if _, ok := br.readBits(4); !ok {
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
	chromaFormat, bitDepthLumaMinus8, bitDepthChromaMinus8 := uint8(1), uint8(0), uint8(0)
	if parseRest := func() bool {
		if maxSubLayersMinus1 > 0 {
			subProfilePresent, subLevelPresent := make([]bool, maxSubLayersMinus1), make([]bool, maxSubLayersMinus1)
			for i := uint32(0); i < maxSubLayersMinus1; i++ {
				p, ok := br.readBits(1)
				if !ok {
					return false
				}
				l, ok := br.readBits(1)
				if !ok {
					return false
				}
				subProfilePresent[i], subLevelPresent[i] = p != 0, l != 0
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
		if _, ok := br.readUE(); !ok {
			return false
		}
		cf, ok := br.readUE()
		if !ok {
			return false
		}
		chromaFormat = uint8(cf & 0x03)
		if cf == 3 {
			if _, ok := br.readBits(1); !ok {
				return false
			}
		}
		if _, ok := br.readUE(); !ok {
			return false
		}
		if _, ok := br.readUE(); !ok {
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
		chromaFormat, bitDepthLumaMinus8, bitDepthChromaMinus8 = 1, 0, 0
	}
	type nalArray struct {
		nalType uint8
		data    []byte
	}
	var arrays []nalArray
	if len(vps) > 0 {
		arrays = append(arrays, nalArray{nalType: 32, data: vps})
	}
	arrays = append(arrays, nalArray{nalType: 33, data: sps}, nalArray{nalType: 34, data: pps})
	totalLen := 23
	for _, a := range arrays {
		totalLen += 5 + len(a.data)
	}
	hvcC := make([]byte, 0, totalLen)
	hvcC = append(hvcC, 0x01, byte((profileSpace<<6)|(tierFlag<<5)|(profileIDC&0x1F)), byte(compatFlags>>24), byte(compatFlags>>16), byte(compatFlags>>8), byte(compatFlags), constraints[0], constraints[1], constraints[2], constraints[3], constraints[4], constraints[5], byte(levelIDC), 0xF0, 0x00, 0xFC, 0xFC|(chromaFormat&0x03), 0xF8|(bitDepthLumaMinus8&0x07), 0xF8|(bitDepthChromaMinus8&0x07), 0x00, 0x00, byte(((maxSubLayersMinus1+1)&0x07)<<3)|byte((temporalIDNesting&0x01)<<2)|0x03, byte(len(arrays)))
	for _, a := range arrays {
		hvcC = append(hvcC, 0x80|(a.nalType&0x3F), 0x00, 0x01, byte(len(a.data)>>8), byte(len(a.data)))
		hvcC = append(hvcC, a.data...)
	}
	codecStr := formatHEVCCodecString(uint8(profileSpace), uint8(tierFlag), uint8(profileIDC), compatFlags, constraints, uint8(levelIDC))
	return hvcC, codecStr, nil
}
func (e *Engine) StartH264Stream(ctx context.Context, preset string, onMeta func(H264Meta) error, onChunk func(H264Chunk) error) error {
	return e.StartVideoStream(ctx, preset, "h264", onMeta, nil, onChunk)
}
func NormalizeVideoCodec(codec string) string {
	switch strings.ToLower(strings.TrimSpace(codec)) {
	case "hevc", "h265", "h.265":
		return "hevc"
	default:
		return "h264"
	}
}
func (e *Engine) StartVideoStream(ctx context.Context, preset string, codec string, onMeta func(H264Meta) error, onReady func(StreamControl), onChunk func(H264Chunk) error) error {
	if err := e.prepareActive(ctx); err != nil {
		return err
	}
	if e.isScreenRecordingDenied(ctx) {
		return ErrScreenRecordingDenied
	}
	if macDisplayIsAsleep() {
		e.wakeMacDisplay(true)
	}
	e.acquireStreamLease()
	defer e.releaseStreamLease()
	presetName, cfg := ResolveVideoPreset(preset)
	codecName := NormalizeVideoCodec(codec)
	dm := e.DisplayMetrics(ctx)
	srcW, srcH, bounds, ok := dm.PixelWidth, dm.PixelHeight, displayBounds{X: dm.LogicalX, Y: dm.LogicalY, Width: dm.LogicalWidth, Height: dm.LogicalHeight}, dm.PixelWidth > 0 && dm.PixelHeight > 0 && dm.LogicalWidth > 0 && dm.LogicalHeight > 0
	if !ok {
		srcW, srcH, bounds, ok = mainDisplayMetricsWithEnv(ctx, e.Env())
	}
	if !ok {
		if e.vm != nil {
			if vst := e.vm.Status(); vst.Virtual {
				if vw, vh, parsed := parseWxH(e.vm.cfg.Resolution); parsed {
					srcW, srcH, bounds, ok = vw, vh, displayBounds{Width: float64(vw), Height: float64(vh)}, true
				}
			}
		}
	}
	if !ok {
		st, err := e.Status(ctx)
		if err != nil {
			return err
		}
		bounds = displayBounds{X: st.LogicalX, Y: st.LogicalY, Width: st.LogicalWidth, Height: st.LogicalHeight}
		if bounds.Width <= 0 || bounds.Height <= 0 {
			bounds = fallbackBounds(ctx)
		}
		srcW, srcH = int(bounds.Width), int(bounds.Height)
	}
	w, h := fitDimensions(srcW, srcH, cfg.MaxDim)
	if w < 16 || h < 16 {
		return errors.New("invalid desktop frame dimensions")
	}
	if nativeCaptureAvailable() {
		meta := H264Meta{Width: w, Height: h, LogicalX: bounds.X, LogicalY: bounds.Y, LogicalWidth: bounds.Width, LogicalHeight: bounds.Height, FPS: cfg.FPS, BitrateKbps: cfg.BitrateKbps, Preset: presetName, Codec: codecName, Backend: "sck/" + codecName}
		nativeCtx, nativeCancel := context.WithCancel(withNativeDisplayID(ctx, e.activeNativeDisplayID()))
		defer nativeCancel()
		var metaMu sync.Mutex
		var metaSent bool
		var metaErr error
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
		err := startNativeVideoStream(nativeCtx, w, h, cfg.FPS, cfg.BitrateKbps, codecName, func(ctrl StreamControl) {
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
		if lower := strings.ToLower(err.Error()); IsScreenRecordingDeniedError(err) || strings.Contains(lower, "declined") || strings.Contains(lower, "permission") {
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
	type encCandidate struct {
		encoder, codec string
	}
	var candidates []encCandidate
	if codecName == "hevc" {
		for _, enc := range orderedFFmpegHEVCEncodersForOS() {
			candidates = append(candidates, encCandidate{encoder: enc, codec: "hevc"})
		}
	}
	for _, enc := range orderedFFmpegH264EncodersForOS() {
		candidates = append(candidates, encCandidate{encoder: enc, codec: "h264"})
	}
	if len(candidates) == 0 {
		return fmt.Errorf("video streaming unsupported on %s", runtime.GOOS)
	}
	var lastErr error
	for _, cand := range candidates {
		enc, candCodec, emitted := cand.encoder, cand.codec, 0
		meta := H264Meta{Width: w, Height: h, LogicalX: bounds.X, LogicalY: bounds.Y, LogicalWidth: bounds.Width, LogicalHeight: bounds.Height, FPS: cfg.FPS, BitrateKbps: cfg.BitrateKbps, Preset: presetName, Codec: candCodec, Backend: "ffmpeg/" + enc}
		metaSent, ffmpegEnv := false, resolveStreamEnvForOS(e.Env())
		args := buildFFmpegH264Args(enc, ffmpegEnv, srcW, srcH, w, h, cfg)
		err := runFFmpegWithKeyframeRestart(ctx, cfg.BitrateKbps, defaultFFmpegKeyframeRestartCooldown, func(runCtx context.Context, ctrl *ffmpegStreamControl, onKeyframe func()) error {
			return runFFmpegVideo(runCtx, ffmpegPath, ffmpegEnv, args, candCodec == "hevc", func(c H264Chunk) error {
				if c.Key && onKeyframe != nil {
					onKeyframe()
				}
				if !metaSent {
					metaSent = true
					recordWorkingFFmpegEncoder(candCodec, enc)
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

const (
	defaultFFmpegKeyframeRestartCooldown = 1500 * time.Millisecond
	defaultFFmpegRecentKeyframeGrace     = 250 * time.Millisecond
)

// runFFmpegWithKeyframeRestart runs an FFmpeg capture loop whose ForceKeyframe
// requests trigger a rate-limited subprocess restart so reconnecting viewers
// receive a fresh IDR in ~150-250ms instead of stalling for the full 5s GOP.
func runFFmpegWithKeyframeRestart(
	ctx context.Context,
	initialKbps int,
	minRestartInterval time.Duration,
	runOnce func(runCtx context.Context, ctrl *ffmpegStreamControl, onKeyframe func()) error,
) error {
	if minRestartInterval <= 0 {
		minRestartInterval = defaultFFmpegKeyframeRestartCooldown
	}
	var (
		mu             sync.Mutex
		curCancel      context.CancelFunc
		restartPending bool
		lastRestart    time.Time
		lastKeyframe   time.Time
	)
	onKeyframe := func() {
		mu.Lock()
		lastKeyframe = time.Now()
		mu.Unlock()
	}
	ctrl := newFFmpegStreamControl(initialKbps, func() {
		mu.Lock()
		now := time.Now()
		if curCancel == nil || restartPending {
			mu.Unlock()
			return
		}
		if !lastKeyframe.IsZero() && now.Sub(lastKeyframe) < defaultFFmpegRecentKeyframeGrace {
			mu.Unlock()
			return
		}
		if !lastRestart.IsZero() && now.Sub(lastRestart) < minRestartInterval {
			mu.Unlock()
			return
		}
		restartPending = true
		lastRestart = now
		cancel := curCancel
		mu.Unlock()
		cancel()
	})
	for {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		runCtx, cancel := context.WithCancel(ctx)
		mu.Lock()
		curCancel = cancel
		restartPending = false
		mu.Unlock()

		err := runOnce(runCtx, ctrl, onKeyframe)
		cancel()

		mu.Lock()
		wasRestart := restartPending
		curCancel = nil
		restartPending = false
		mu.Unlock()

		if wasRestart && ctx.Err() == nil {
			continue
		}
		return err
	}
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
			h, w = (h*maxDim)/w, maxDim
		} else {
			w, h = (w*maxDim)/h, maxDim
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

var preferredFFmpegEncMu sync.RWMutex
var preferredFFmpegEncoder, preferredFFmpegHEVCEncoder string
var hwHEVCProbeOnce sync.Once
var hwHEVCProbeOK bool

func HardwareHEVCSupported() bool {
	if nativeCaptureAvailable() {
		return true
	}
	hwHEVCProbeOnce.Do(func() {
		if runtime.GOOS != "linux" {
			return
		}
		if _, err := os.Stat("/dev/nvidia0"); err != nil {
			return
		}
		ffmpegPath, err := exec.LookPath("ffmpeg")
		if err != nil {
			return
		}
		pctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		out, err := exec.CommandContext(pctx, ffmpegPath, "-hide_banner", "-encoders").Output()
		if err != nil {
			return
		}
		zzSet(strings.Contains(string(out), "hevc_nvenc"), &hwHEVCProbeOK, true)
	})
	return hwHEVCProbeOK
}
func recordWorkingFFmpegEncoder(codec, enc string) {
	if enc == "" {
		return
	}
	preferredFFmpegEncMu.Lock()
	if codec == "hevc" {
		preferredFFmpegHEVCEncoder = enc
	} else {
		preferredFFmpegEncoder = enc
	}
	preferredFFmpegEncMu.Unlock()
}
func reorderWithPreferred(base []string, pref string) []string {
	if len(base) <= 1 || pref == "" || base[0] == pref {
		return base
	}
	found := false
	for _, enc := range base {
		if enc == pref {
			found = true
			break
		}
	}
	if !found {
		return base
	}
	out := make([]string, 0, len(base))
	out = append(out, pref)
	for _, enc := range base {
		if enc != pref {
			out = append(out, enc)
		}
	}
	return out
}
func orderedFFmpegH264EncodersForOS() []string {
	base := h264EncodersForOS()
	preferredFFmpegEncMu.RLock()
	pref := preferredFFmpegEncoder
	preferredFFmpegEncMu.RUnlock()
	return reorderWithPreferred(base, pref)
}
func orderedFFmpegHEVCEncodersForOS() []string {
	base := hevcEncodersForOS()
	preferredFFmpegEncMu.RLock()
	pref := preferredFFmpegHEVCEncoder
	preferredFFmpegEncMu.RUnlock()
	return reorderWithPreferred(base, pref)
}
func hevcEncodersForOS() []string {
	switch runtime.GOOS {
	case "darwin":
		return []string{"hevc_videotoolbox"}
	case "linux":
		return []string{"hevc_nvenc", "hevc_vaapi"}
	case "windows":
		return []string{"hevc_nvenc", "hevc_qsv"}
	default:
		return nil
	}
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
func isHEVCEncoder(enc string) bool {
	return strings.HasPrefix(strings.ToLower(strings.TrimSpace(enc)), "hevc_")
}
func buildFFmpegH264Args(encoder string, env []string, srcW, srcH, w, h int, cfg VideoPresetConfig) []string {
	return buildFFmpegH264ArgsForOS(runtime.GOOS, encoder, env, srcW, srcH, w, h, cfg)
}
func buildFFmpegH264ArgsForOS(goos, encoder string, env []string, srcW, srcH, w, h int, cfg VideoPresetConfig) []string {
	fpsVal := cfg.FPS
	zzSet(fpsVal <= 0, &fpsVal, 30)
	bufKbpsVal := max(600, (cfg.BitrateKbps*2)/3)
	fps, gop, kbps, maxKbps, bufKbps, nvencCQ, x264CRF := strconv.Itoa(fpsVal), strconv.Itoa(fpsVal*5), strconv.Itoa(cfg.BitrateKbps), strconv.Itoa((cfg.BitrateKbps*15)/10), strconv.Itoa(bufKbpsVal), "22", "21"
	if cfg.BitrateKbps > 0 && cfg.BitrateKbps <= 1500 {
		nvencCQ, x264CRF = "26", "25"
	} else if cfg.BitrateKbps >= 8000 {
		nvencCQ, x264CRF = "19", "19"
	}
	isVAAPI := encoder == "h264_vaapi" || encoder == "hevc_vaapi"
	var args []string
	args = append(args, "-loglevel", "error", "-nostdin", "-fflags", "nobuffer", "-flags", "low_delay")
	if isVAAPI {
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
		disp, args = cmp.Or(disp, ":0"), append(args, "-f", "x11grab", "-framerate", fps)
		if srcW > 0 && srcH > 0 {
			args = append(args, "-video_size", fmt.Sprintf("%dx%d", evenDim(srcW), evenDim(srcH)))
		}
		args = append(args, "-i", disp)
	case "windows":
		args = append(args, "-f", "gdigrab", "-framerate", fps, "-draw_mouse", "1", "-i", "desktop")
	}
	var vfParts []string
	if w > 0 && h > 0 && (w != evenDim(srcW) || h != evenDim(srcH)) {
		vfParts = append(vfParts, fmt.Sprintf("scale=%d:%d:flags=lanczos", w, h))
	}
	if isVAAPI {
		vfParts = append(vfParts, "format=nv12", "hwupload")
	}
	if len(vfParts) > 0 {
		args = append(args, "-vf", strings.Join(vfParts, ","))
	}
	switch encoder {
	case "h264_videotoolbox":
		args = append(args, "-c:v", "h264_videotoolbox", "-realtime", "1", "-prio_speed", "1", "-profile:v", "high", "-bf", "0", "-pix_fmt", "nv12")
	case "hevc_videotoolbox":
		args = append(args, "-c:v", "hevc_videotoolbox", "-realtime", "1", "-prio_speed", "1", "-profile:v", "main", "-bf", "0", "-pix_fmt", "nv12")
	case "h264_nvenc":
		args = append(args, "-c:v", "h264_nvenc", "-preset", "p1", "-tune", "ull", "-rc", "vbr", "-cq", nvencCQ, "-b:v", "0", "-spatial-aq", "1", "-aq-strength", "8", "-aud", "1", "-bf", "0", "-refs", "1", "-pix_fmt", "yuv420p")
	case "hevc_nvenc":
		args = append(args, "-c:v", "hevc_nvenc", "-preset", "p1", "-tune", "ull", "-rc", "vbr", "-cq", nvencCQ, "-b:v", "0", "-spatial-aq", "1", "-aq-strength", "8", "-aud", "1", "-bf", "0", "-refs", "1", "-pix_fmt", "yuv420p")
	case "h264_vaapi", "hevc_vaapi":
		args = append(args, "-c:v", encoder, "-bf", "0", "-refs", "1")
	case "h264_qsv", "hevc_qsv":
		args = append(args, "-c:v", encoder, "-preset", "veryfast", "-bf", "0", "-refs", "1", "-pix_fmt", "nv12")
	case "h264_mf":
		args = append(args, "-c:v", "h264_mf", "-rate_control", "cbr", "-scenario", "display_remoting", "-pix_fmt", "nv12")
	default:
		args = append(args, "-c:v", "libx264", "-preset", "ultrafast", "-tune", "zerolatency", "-profile:v", "high", "-bf", "0", "-pix_fmt", "yuv420p", "-threads", "0", "-crf", x264CRF, "-x264-params", "repeat-headers=1:aud=1:ref=1:vbv-init=0.5")
	}
	args = append(args, "-colorspace", "bt709", "-color_primaries", "bt709", "-color_trc", "bt709", "-g", gop)
	switch encoder {
	case "h264_videotoolbox", "hevc_videotoolbox", "h264_vaapi", "hevc_vaapi", "h264_qsv", "hevc_qsv", "h264_mf":
		args = append(args, "-b:v", kbps+"k", "-maxrate", maxKbps+"k", "-bufsize", bufKbps+"k")
	default:
		args = append(args, "-maxrate", kbps+"k", "-bufsize", bufKbps+"k")
	}
	outFmt := "h264"
	zzSet(isHEVCEncoder(encoder), &outFmt, "hevc")
	args = append(args, "-flush_packets", "1", "-f", outFmt, "pipe:1")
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
	return runFFmpegVideo(ctx, ffmpegPath, env, args, false, emit)
}
func runFFmpegVideo(ctx context.Context, ffmpegPath string, env, args []string, isHEVC bool, emit func(H264Chunk) error) error {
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
	splitter, buf := &AnnexBSplitter{isHEVC: isHEVC}, make([]byte, 32*1024)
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
			zzSet(!errors.Is(rerr, io.EOF), &readErr, rerr)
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
		if msg := strings.TrimSpace(errBuf.String()); msg != "" {
			return fmt.Errorf("ffmpeg: %s", msg)
		}
		return waitErr
	}
	return ctx.Err()
}
