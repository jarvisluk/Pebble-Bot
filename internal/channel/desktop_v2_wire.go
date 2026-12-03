package channel

import (
	"encoding/binary"
	"errors"
	"fmt"
	"math"
	"strings"

	"bot-hub/internal/desktop"
)

// Binary wire protocol v2 constants (docs/remote-desktop-v2.md section 4.1 & 4.2).
const (
	V2WireVersion    uint8 = 0x02
	V2FrameHeaderLen       = 36

	V2MsgCodecConfig uint8 = 0x01
	V2MsgVideoFrame  uint8 = 0x02
	V2MsgStillJPEG   uint8 = 0x03

	V2CodecH264 uint8 = 0x01
	V2CodecHEVC uint8 = 0x02
	V2CodecJPEG uint8 = 0x03

	V2FlagKey            uint8 = 0x01
	V2FlagConfigChanged  uint8 = 0x02
	V2FlagDiscontinuity  uint8 = 0x04
	V2FlagRemoteFallback uint8 = 0x08
	V2FlagIdleHeartbeat  uint8 = 0x10
)

// Structured error codes shared across Go Hub and all clients (docs/remote-desktop-v2.md section 4.4).
const (
	ErrCodeScreenRecordingDenied = "screen_recording_denied"
	ErrCodeAccessibilityDenied   = "accessibility_denied"
	ErrCodeCaptureStalled        = "capture_stalled"
	ErrCodeCaptureInterrupted    = "capture_interrupted"
	ErrCodeStreamTimeout         = "stream_timeout"
	ErrCodeDecoderFailed         = "decoder_failed"
	ErrCodeTargetOffline         = "target_offline"
	ErrCodeInputDisabled         = "input_disabled"
	ErrCodeInputOverloaded       = "input_overloaded"
	ErrCodeTooManyViewers        = "too_many_viewers"
	ErrCodeUnsupportedSlot       = "unsupported_slot"
	ErrCodePeerViewDisabled      = "peer_view_disabled"
	ErrCodePeerControlDisabled   = "peer_control_disabled"
)

// Wire decode/encode sentinel errors for programmatic inspection.
var (
	ErrV2TruncatedHeader       = errors.New("desktop v2 frame truncated: shorter than 36-byte header")
	ErrV2InvalidVersion        = errors.New("desktop v2 frame has unsupported wire version")
	ErrV2UnknownMsgType        = errors.New("desktop v2 frame has unknown message type")
	ErrV2UnknownCodec          = errors.New("desktop v2 frame has unknown codec")
	ErrV2CodecMismatch         = errors.New("desktop v2 frame codec does not match message type")
	ErrV2PayloadLengthMismatch = errors.New("desktop v2 frame payload length does not match message size")
	ErrV2InvalidDimensions     = errors.New("desktop v2 frame width and height must be positive")
	ErrV2InvalidCodecConfig    = errors.New("desktop v2 codec config payload is malformed")
	ErrV2InvalidVideoPayload   = errors.New("desktop v2 video frame AVCC/HVCC payload is malformed")
)

// V2ErrorDescriptor defines the canonical metadata for a structured desktop v2 error code.
type V2ErrorDescriptor struct {
	Code           string
	Producer       string // "server" or "client"
	I18nKey        string
	Retryable      bool
	DefaultMessage string
}

var v2ErrorCatalog = []V2ErrorDescriptor{
	{
		Code:           ErrCodeScreenRecordingDenied,
		Producer:       "server",
		I18nKey:        "deskScreenRecordingDenied",
		Retryable:      false,
		DefaultMessage: "macOS Screen Recording permission is denied. Enable Pebble in System Settings → Privacy & Security → Screen & System Audio Recording, then retry.",
	},
	{
		Code:           ErrCodeAccessibilityDenied,
		Producer:       "server",
		I18nKey:        "deskAccessibilityDenied",
		Retryable:      false,
		DefaultMessage: "Accessibility permission is required for mouse and keyboard control.",
	},
	{
		Code:           ErrCodeCaptureStalled,
		Producer:       "server",
		I18nKey:        "deskCaptureStalled",
		Retryable:      true,
		DefaultMessage: "Host screen capture stopped responding.",
	},
	{
		Code:           ErrCodeCaptureInterrupted,
		Producer:       "server",
		I18nKey:        "deskCaptureInterrupted",
		Retryable:      true,
		DefaultMessage: "Host screen capture was interrupted; reconnecting…",
	},
	{
		Code:           ErrCodeStreamTimeout,
		Producer:       "client",
		I18nKey:        "deskStreamTimeout",
		Retryable:      true,
		DefaultMessage: "Timed out waiting for video stream.",
	},
	{
		Code:           ErrCodeDecoderFailed,
		Producer:       "client",
		I18nKey:        "deskDecoderFailed",
		Retryable:      true,
		DefaultMessage: "Video decoder failed; switching to compatibility mode.",
	},
	{
		Code:           ErrCodeTargetOffline,
		Producer:       "server",
		I18nKey:        "deskTargetOffline",
		Retryable:      true,
		DefaultMessage: "Target desktop is offline.",
	},
	{
		Code:           ErrCodeInputDisabled,
		Producer:       "server",
		I18nKey:        "deskInputDisabled",
		Retryable:      false,
		DefaultMessage: "Remote input is temporarily disabled on this host.",
	},
	{
		Code:           ErrCodeInputOverloaded,
		Producer:       "server",
		I18nKey:        "deskInputOverloaded",
		Retryable:      true,
		DefaultMessage: "Input queue is busy; retry your action.",
	},
	{
		Code:           ErrCodeTooManyViewers,
		Producer:       "server",
		I18nKey:        "deskTooManyViewers",
		Retryable:      true,
		DefaultMessage: "Too many active viewers on this desktop.",
	},
	{
		Code:           ErrCodeUnsupportedSlot,
		Producer:       "server",
		I18nKey:        "deskUnsupportedSlot",
		Retryable:      false,
		DefaultMessage: "Virtual screen slot is not supported on this host.",
	},
	{
		Code:           ErrCodePeerViewDisabled,
		Producer:       "server",
		I18nKey:        "deskPeerViewDisabled",
		Retryable:      false,
		DefaultMessage: "Peer screen viewing is disabled on this host.",
	},
	{
		Code:           ErrCodePeerControlDisabled,
		Producer:       "server",
		I18nKey:        "deskPeerControlDisabled",
		Retryable:      false,
		DefaultMessage: "Peer desktop control is disabled on this host.",
	},
}

var v2ErrorByCode = func() map[string]V2ErrorDescriptor {
	m := make(map[string]V2ErrorDescriptor, len(v2ErrorCatalog))
	for _, d := range v2ErrorCatalog {
		m[d.Code] = d
	}
	return m
}()

// V2ErrorDescriptors returns a copy of all 13 canonical desktop v2 error descriptors.
func V2ErrorDescriptors() []V2ErrorDescriptor {
	out := make([]V2ErrorDescriptor, len(v2ErrorCatalog))
	copy(out, v2ErrorCatalog)
	return out
}

// LookupV2Error returns the canonical descriptor for a structured error code.
func LookupV2Error(code string) (V2ErrorDescriptor, bool) {
	d, ok := v2ErrorByCode[strings.TrimSpace(code)]
	return d, ok
}

// V2ErrorMessage returns the canonical English message for a structured error code.
func V2ErrorMessage(code string) string {
	if d, ok := LookupV2Error(code); ok {
		return d.DefaultMessage
	}
	return "Desktop stream error."
}

// V2ErrorRetryable reports whether a structured error code is retryable by default.
func V2ErrorRetryable(code string) bool {
	if d, ok := LookupV2Error(code); ok {
		return d.Retryable
	}
	return true
}

// NewV2ErrorMsg builds a typed v2 JSON error message with canonical English fallback copy.
func NewV2ErrorMsg(code, detail string) V2ErrorMsg {
	msg := strings.TrimSpace(detail)
	if msg == "" {
		msg = V2ErrorMessage(code)
	}
	return V2ErrorMsg{
		Type:      "error",
		Code:      code,
		Error:     msg,
		Retryable: V2ErrorRetryable(code),
	}
}

// V2CodecName maps a wire codec identifier to its JSON string representation.
func V2CodecName(codec uint8) string {
	switch codec {
	case V2CodecH264:
		return "h264"
	case V2CodecHEVC:
		return "hevc"
	case V2CodecJPEG:
		return "jpeg"
	default:
		return ""
	}
}

// V2CodecFromName parses a JSON/query codec name into its wire codec identifier.
func V2CodecFromName(name string) (uint8, bool) {
	switch strings.ToLower(strings.TrimSpace(name)) {
	case "h264", "avc":
		return V2CodecH264, true
	case "hevc", "h265":
		return V2CodecHEVC, true
	case "jpeg", "jpg":
		return V2CodecJPEG, true
	default:
		return 0, false
	}
}

// V2FrameHeader represents the fixed 36-byte big-endian binary header prefixed to
// every binary WebSocket frame on /api/desktop/v2/video/ws.
type V2FrameHeader struct {
	Version     uint8
	MsgType     uint8
	Codec       uint8
	Flags       uint8
	StreamEpoch uint16
	Reserved    uint16
	PTSUs       uint64
	Seq         uint32
	PayloadLen  uint32
	Width       uint16
	Height      uint16
	LogicalW    uint16
	LogicalH    uint16
	LogicalX    int16
	LogicalY    int16
}

func validateV2HeaderFields(h V2FrameHeader) error {
	if h.Version != V2WireVersion {
		return fmt.Errorf("%w: got 0x%02x, want 0x%02x", ErrV2InvalidVersion, h.Version, V2WireVersion)
	}
	switch h.MsgType {
	case V2MsgCodecConfig, V2MsgVideoFrame, V2MsgStillJPEG:
	default:
		return fmt.Errorf("%w: 0x%02x", ErrV2UnknownMsgType, h.MsgType)
	}
	switch h.Codec {
	case V2CodecH264, V2CodecHEVC, V2CodecJPEG:
	default:
		return fmt.Errorf("%w: 0x%02x", ErrV2UnknownCodec, h.Codec)
	}
	if h.MsgType == V2MsgStillJPEG && h.Codec != V2CodecJPEG {
		return fmt.Errorf("%w: StillJPEG requires codec=0x%02x, got 0x%02x", ErrV2CodecMismatch, V2CodecJPEG, h.Codec)
	}
	if (h.MsgType == V2MsgCodecConfig || h.MsgType == V2MsgVideoFrame) && h.Codec == V2CodecJPEG {
		return fmt.Errorf("%w: msgType=0x%02x cannot use JPEG codec", ErrV2CodecMismatch, h.MsgType)
	}
	if h.Width == 0 || h.Height == 0 {
		return fmt.Errorf("%w: got %dx%d", ErrV2InvalidDimensions, h.Width, h.Height)
	}
	return nil
}

// EncodeV2FrameHeader writes the 36-byte big-endian v2 header into dst.
// If h.Version is zero it defaults to V2WireVersion. Reserved bytes are always written as 0x0000.
func EncodeV2FrameHeader(dst []byte, h V2FrameHeader) error {
	if len(dst) < V2FrameHeaderLen {
		return fmt.Errorf("desktop v2 header buffer too small: %d < %d", len(dst), V2FrameHeaderLen)
	}
	if h.Version == 0 {
		h.Version = V2WireVersion
	}
	if err := validateV2HeaderFields(h); err != nil {
		return err
	}
	dst[0] = h.Version
	dst[1] = h.MsgType
	dst[2] = h.Codec
	dst[3] = h.Flags
	binary.BigEndian.PutUint16(dst[4:6], h.StreamEpoch)
	binary.BigEndian.PutUint16(dst[6:8], 0) // reserved: encoders always write 0x0000
	binary.BigEndian.PutUint64(dst[8:16], h.PTSUs)
	binary.BigEndian.PutUint32(dst[16:20], h.Seq)
	binary.BigEndian.PutUint32(dst[20:24], h.PayloadLen)
	binary.BigEndian.PutUint16(dst[24:26], h.Width)
	binary.BigEndian.PutUint16(dst[26:28], h.Height)
	binary.BigEndian.PutUint16(dst[28:30], h.LogicalW)
	binary.BigEndian.PutUint16(dst[30:32], h.LogicalH)
	binary.BigEndian.PutUint16(dst[32:34], uint16(h.LogicalX))
	binary.BigEndian.PutUint16(dst[34:36], uint16(h.LogicalY))
	return nil
}

// DecodeV2FrameHeader parses and validates the 36-byte big-endian v2 header from raw.
// Non-zero reserved bytes are ignored for forward compatibility and recorded in Reserved.
func DecodeV2FrameHeader(raw []byte) (V2FrameHeader, error) {
	if len(raw) < V2FrameHeaderLen {
		return V2FrameHeader{}, fmt.Errorf("%w: len=%d", ErrV2TruncatedHeader, len(raw))
	}
	h := V2FrameHeader{
		Version:     raw[0],
		MsgType:     raw[1],
		Codec:       raw[2],
		Flags:       raw[3],
		StreamEpoch: binary.BigEndian.Uint16(raw[4:6]),
		Reserved:    binary.BigEndian.Uint16(raw[6:8]),
		PTSUs:       binary.BigEndian.Uint64(raw[8:16]),
		Seq:         binary.BigEndian.Uint32(raw[16:20]),
		PayloadLen:  binary.BigEndian.Uint32(raw[20:24]),
		Width:       binary.BigEndian.Uint16(raw[24:26]),
		Height:      binary.BigEndian.Uint16(raw[26:28]),
		LogicalW:    binary.BigEndian.Uint16(raw[28:30]),
		LogicalH:    binary.BigEndian.Uint16(raw[30:32]),
		LogicalX:    int16(binary.BigEndian.Uint16(raw[32:34])),
		LogicalY:    int16(binary.BigEndian.Uint16(raw[34:36])),
	}
	if err := validateV2HeaderFields(h); err != nil {
		return V2FrameHeader{}, err
	}
	return h, nil
}

// EncodeV2Frame encodes a complete binary v2 WebSocket frame (36-byte header + payload).
func EncodeV2Frame(h V2FrameHeader, payload []byte) ([]byte, error) {
	if uint64(len(payload)) > math.MaxUint32 {
		return nil, fmt.Errorf("%w: payload too large (%d bytes)", ErrV2PayloadLengthMismatch, len(payload))
	}
	if h.Version == 0 {
		h.Version = V2WireVersion
	}
	h.PayloadLen = uint32(len(payload))
	buf := make([]byte, V2FrameHeaderLen+len(payload))
	if err := EncodeV2FrameHeader(buf[:V2FrameHeaderLen], h); err != nil {
		return nil, err
	}
	copy(buf[V2FrameHeaderLen:], payload)
	return buf, nil
}

// DecodeV2Frame parses a complete binary v2 WebSocket message and verifies that
// len(msg) == 36 + header.PayloadLen. The returned payload slices msg directly.
func DecodeV2Frame(msg []byte) (V2FrameHeader, []byte, error) {
	h, err := DecodeV2FrameHeader(msg)
	if err != nil {
		return V2FrameHeader{}, nil, err
	}
	expectedLen := uint64(V2FrameHeaderLen) + uint64(h.PayloadLen)
	if uint64(len(msg)) != expectedLen {
		return V2FrameHeader{}, nil, fmt.Errorf("%w: got %d bytes, header declares %d (36+%d)", ErrV2PayloadLengthMismatch, len(msg), expectedLen, h.PayloadLen)
	}
	return h, msg[V2FrameHeaderLen:], nil
}

// V2ParamSet holds one raw codec parameter set NALU (without Annex-B start code or 4B length prefix).
type V2ParamSet struct {
	NALType uint8
	Data    []byte
}

// V2CodecConfig carries the explicit decoder configuration sent in msgType=0x01 frames.
type V2CodecConfig struct {
	CodecStr    string
	Description []byte // Optional ISO BMFF avcC or hvcC box for WebCodecs VideoDecoder.configure.
	ParamSets   []V2ParamSet
}

// EncodeV2CodecConfig serializes cfg into the msgType=0x01 binary payload format.
func EncodeV2CodecConfig(cfg V2CodecConfig) ([]byte, error) {
	if len(cfg.CodecStr) == 0 || len(cfg.CodecStr) > math.MaxUint8 {
		return nil, fmt.Errorf("%w: codecStr length %d out of range [1,255]", ErrV2InvalidCodecConfig, len(cfg.CodecStr))
	}
	if len(cfg.Description) > math.MaxUint16 {
		return nil, fmt.Errorf("%w: description length %d exceeds uint16", ErrV2InvalidCodecConfig, len(cfg.Description))
	}
	if len(cfg.ParamSets) > math.MaxUint8 {
		return nil, fmt.Errorf("%w: paramSets count %d exceeds uint8", ErrV2InvalidCodecConfig, len(cfg.ParamSets))
	}
	total := 1 + len(cfg.CodecStr) + 2 + len(cfg.Description) + 1
	for i, ps := range cfg.ParamSets {
		if len(ps.Data) == 0 || len(ps.Data) > math.MaxUint16 {
			return nil, fmt.Errorf("%w: paramSet[%d] length %d out of range [1,65535]", ErrV2InvalidCodecConfig, i, len(ps.Data))
		}
		total += 1 + 2 + len(ps.Data)
	}
	out := make([]byte, total)
	off := 0
	out[off] = uint8(len(cfg.CodecStr))
	off++
	off += copy(out[off:], cfg.CodecStr)
	binary.BigEndian.PutUint16(out[off:off+2], uint16(len(cfg.Description)))
	off += 2
	off += copy(out[off:], cfg.Description)
	out[off] = uint8(len(cfg.ParamSets))
	off++
	for _, ps := range cfg.ParamSets {
		out[off] = ps.NALType
		off++
		binary.BigEndian.PutUint16(out[off:off+2], uint16(len(ps.Data)))
		off += 2
		off += copy(out[off:], ps.Data)
	}
	return out, nil
}

// DecodeV2CodecConfig parses a msgType=0x01 binary payload with strict bounds validation.
func DecodeV2CodecConfig(payload []byte) (V2CodecConfig, error) {
	off := 0
	if len(payload) < 1 {
		return V2CodecConfig{}, fmt.Errorf("%w: missing codecStrLen", ErrV2InvalidCodecConfig)
	}
	codecStrLen := int(payload[off])
	off++
	if codecStrLen == 0 || off+codecStrLen > len(payload) {
		return V2CodecConfig{}, fmt.Errorf("%w: invalid codecStrLen=%d", ErrV2InvalidCodecConfig, codecStrLen)
	}
	codecStr := string(payload[off : off+codecStrLen])
	off += codecStrLen

	if off+2 > len(payload) {
		return V2CodecConfig{}, fmt.Errorf("%w: missing descLen", ErrV2InvalidCodecConfig)
	}
	descLen := int(binary.BigEndian.Uint16(payload[off : off+2]))
	off += 2
	if off+descLen > len(payload) {
		return V2CodecConfig{}, fmt.Errorf("%w: truncated description (need %d, have %d)", ErrV2InvalidCodecConfig, descLen, len(payload)-off)
	}
	var desc []byte
	if descLen > 0 {
		desc = append([]byte(nil), payload[off:off+descLen]...)
	}
	off += descLen

	if off+1 > len(payload) {
		return V2CodecConfig{}, fmt.Errorf("%w: missing psCount", ErrV2InvalidCodecConfig)
	}
	psCount := int(payload[off])
	off++
	paramSets := make([]V2ParamSet, 0, psCount)
	for i := 0; i < psCount; i++ {
		if off+3 > len(payload) {
			return V2CodecConfig{}, fmt.Errorf("%w: truncated paramSet[%d] header", ErrV2InvalidCodecConfig, i)
		}
		nalType := payload[off]
		nalLen := int(binary.BigEndian.Uint16(payload[off+1 : off+3]))
		off += 3
		if nalLen == 0 || off+nalLen > len(payload) {
			return V2CodecConfig{}, fmt.Errorf("%w: invalid paramSet[%d] length=%d", ErrV2InvalidCodecConfig, i, nalLen)
		}
		paramSets = append(paramSets, V2ParamSet{
			NALType: nalType,
			Data:    append([]byte(nil), payload[off:off+nalLen]...),
		})
		off += nalLen
	}
	if off != len(payload) {
		return V2CodecConfig{}, fmt.Errorf("%w: trailing %d bytes", ErrV2InvalidCodecConfig, len(payload)-off)
	}
	return V2CodecConfig{
		CodecStr:    codecStr,
		Description: desc,
		ParamSets:   paramSets,
	}, nil
}

// BuildV2CodecConfigFrame encodes a complete msgType=0x01 binary WebSocket message.
func BuildV2CodecConfigFrame(h V2FrameHeader, cfg V2CodecConfig) ([]byte, error) {
	payload, err := EncodeV2CodecConfig(cfg)
	if err != nil {
		return nil, err
	}
	h.Version = V2WireVersion
	h.MsgType = V2MsgCodecConfig
	h.Flags |= V2FlagConfigChanged
	return EncodeV2Frame(h, payload)
}

// EncodeV2AVCCPayload packs raw NALUs into 4-byte big-endian length-prefixed AVCC/HVCC format.
func EncodeV2AVCCPayload(nalus [][]byte) ([]byte, error) {
	if len(nalus) == 0 {
		return nil, fmt.Errorf("%w: empty NALU list", ErrV2InvalidVideoPayload)
	}
	total := 0
	for i, nalu := range nalus {
		if len(nalu) == 0 {
			return nil, fmt.Errorf("%w: empty NALU at index %d", ErrV2InvalidVideoPayload, i)
		}
		if uint64(len(nalu)) > math.MaxUint32 {
			return nil, fmt.Errorf("%w: NALU at index %d exceeds uint32", ErrV2InvalidVideoPayload, i)
		}
		total += 4 + len(nalu)
	}
	out := make([]byte, total)
	off := 0
	for _, nalu := range nalus {
		binary.BigEndian.PutUint32(out[off:off+4], uint32(len(nalu)))
		off += 4
		off += copy(out[off:], nalu)
	}
	return out, nil
}

// ParseV2AVCCPayload splits and validates a 4-byte big-endian length-prefixed AVCC/HVCC access unit.
// Returned NALU slices alias payload without copying.
func ParseV2AVCCPayload(payload []byte) ([][]byte, error) {
	if len(payload) == 0 {
		return nil, fmt.Errorf("%w: empty video payload", ErrV2InvalidVideoPayload)
	}
	var nalus [][]byte
	off := 0
	for off < len(payload) {
		if off+4 > len(payload) {
			return nil, fmt.Errorf("%w: truncated 4-byte NALU length at offset %d", ErrV2InvalidVideoPayload, off)
		}
		nalLen := uint64(binary.BigEndian.Uint32(payload[off : off+4]))
		off += 4
		if nalLen == 0 {
			return nil, fmt.Errorf("%w: zero-length NALU at offset %d", ErrV2InvalidVideoPayload, off-4)
		}
		if nalLen > uint64(len(payload)-off) {
			return nil, fmt.Errorf("%w: NALU length %d exceeds remaining %d bytes", ErrV2InvalidVideoPayload, nalLen, len(payload)-off)
		}
		nalus = append(nalus, payload[off:off+int(nalLen)])
		off += int(nalLen)
	}
	return nalus, nil
}

// BuildV2VideoFrame encodes a complete msgType=0x02 AVCC/HVCC video frame after validating the NALU framing.
func BuildV2VideoFrame(h V2FrameHeader, avccPayload []byte) ([]byte, error) {
	if _, err := ParseV2AVCCPayload(avccPayload); err != nil {
		return nil, err
	}
	h.Version = V2WireVersion
	h.MsgType = V2MsgVideoFrame
	return EncodeV2Frame(h, avccPayload)
}

// V2StillJPEGParams describes a StillJPEG binary frame (msgType=0x03, codec=0x03).
type V2StillJPEGParams struct {
	StreamEpoch uint16
	Seq         uint32
	PTSUs       uint64
	Flags       uint8
	Width       uint16
	Height      uint16
	LogicalW    uint16
	LogicalH    uint16
	LogicalX    int16
	LogicalY    int16
	JPEG        []byte
}

// BuildV2StillJPEGFrame builds a binary StillJPEG frame with complete display geometry.
// If LogicalW or LogicalH is omitted (0), it falls back to pixel Width/Height so the
// header always carries valid pointer-mapping dimensions.
func BuildV2StillJPEGFrame(p V2StillJPEGParams) ([]byte, error) {
	if len(p.JPEG) == 0 {
		return nil, fmt.Errorf("%w: empty JPEG payload", ErrV2PayloadLengthMismatch)
	}
	logW := p.LogicalW
	if logW == 0 {
		logW = p.Width
	}
	logH := p.LogicalH
	if logH == 0 {
		logH = p.Height
	}
	h := V2FrameHeader{
		Version:     V2WireVersion,
		MsgType:     V2MsgStillJPEG,
		Codec:       V2CodecJPEG,
		Flags:       p.Flags,
		StreamEpoch: p.StreamEpoch,
		PTSUs:       p.PTSUs,
		Seq:         p.Seq,
		Width:       p.Width,
		Height:      p.Height,
		LogicalW:    logW,
		LogicalH:    logH,
		LogicalX:    p.LogicalX,
		LogicalY:    p.LogicalY,
	}
	return EncodeV2Frame(h, p.JPEG)
}

// --- Video WS JSON messages (/api/desktop/v2/video/ws) ---

// V2VideoReadyMsg is sent by the server when capture starts or streamEpoch advances.
type V2VideoReadyMsg struct {
	Type           string `json:"type"` // "video_ready"
	StreamEpoch    uint16 `json:"streamEpoch"`
	Codec          string `json:"codec"`          // "hevc" | "h264" | "jpeg"
	Preset         string `json:"preset"`         // "ultra" | "high" | "medium" | "low" | "preview"
	FPS            int    `json:"fps"`
	BitrateKbps    int    `json:"bitrateKbps"`
	Backend        string `json:"backend,omitempty"`
	TransportClass string `json:"transportClass,omitempty"` // "lan" | "tailscale" | "tailcat" | "wan"
}

// V2VideoQoSMsg reports adaptive QoS bitrate/fps/preset changes on the active stream.
type V2VideoQoSMsg struct {
	Type        string `json:"type"` // "video_qos"
	StreamEpoch uint16 `json:"streamEpoch"`
	Preset      string `json:"preset"`
	FPS         int    `json:"fps"`
	BitrateKbps int    `json:"bitrateKbps"`
}

// V2TargetStateMsg reports target availability/power/permission state changes.
type V2TargetStateMsg struct {
	Type   string `json:"type"` // "target_state"
	Target string `json:"target"`
	State  string `json:"state"` // "live" | "frozen" | "stopped" | "offline" | "permission_denied"
	Code   string `json:"code"`
	Error  string `json:"error"`
}

// V2ErrorMsg carries a structured desktop v2 error over either WS channel.
type V2ErrorMsg struct {
	Type      string `json:"type"` // "error"
	Code      string `json:"code"`
	Error     string `json:"error"`
	Retryable bool   `json:"retryable"`
}

// V2PingMsg is an application-level ping sent by clients over either WS channel.
type V2PingMsg struct {
	Type string `json:"type"` // "ping"
	TS   int64  `json:"ts"`
}

// V2PongMsg is the server response to V2PingMsg.
type V2PongMsg struct {
	Type string `json:"type"` // "pong"
	TS   int64  `json:"ts"`
}

// V2ProfileMsg requests a video quality preset or viewport cap update.
type V2ProfileMsg struct {
	Type      string `json:"type"` // "profile"
	Preset    string `json:"preset"`
	MaxWidth  int    `json:"maxWidth,omitempty"`
	MaxHeight int    `json:"maxHeight,omitempty"`
}

// V2QoSFeedbackMsg reports client-observed decode and network metrics for adaptive QoS.
type V2QoSFeedbackMsg struct {
	Type          string  `json:"type"` // "qos_feedback"
	RTTMs         float64 `json:"rttMs,omitempty"`
	DecodeMs      float64 `json:"decodeMs,omitempty"`
	DecodedFPS    float64 `json:"decodedFps,omitempty"`
	DroppedFrames int     `json:"droppedFrames,omitempty"`
	QueueDepth    int     `json:"queueDepth,omitempty"`
}

// V2VideoClientMsg decodes any client-to-server JSON command on /api/desktop/v2/video/ws.
type V2VideoClientMsg struct {
	Type          string  `json:"type"` // "keyframe" | "profile" | "qos_feedback" | "pause" | "resume" | "ping"
	Preset        string  `json:"preset,omitempty"`
	MaxWidth      int     `json:"maxWidth,omitempty"`
	MaxHeight     int     `json:"maxHeight,omitempty"`
	RTTMs         float64 `json:"rttMs,omitempty"`
	DecodeMs      float64 `json:"decodeMs,omitempty"`
	DecodedFPS    float64 `json:"decodedFps,omitempty"`
	DroppedFrames int     `json:"droppedFrames,omitempty"`
	QueueDepth    int     `json:"queueDepth,omitempty"`
	TS            int64   `json:"ts,omitempty"`
}

// --- Control & Input WS JSON messages (/api/desktop/v2/control/ws) ---

// V2DisplayMetrics describes the logical and pixel coordinate space of the target display.
type V2DisplayMetrics struct {
	LogicalX      float64 `json:"logicalX"`
	LogicalY      float64 `json:"logicalY"`
	LogicalWidth  float64 `json:"logicalWidth"`
	LogicalHeight float64 `json:"logicalHeight"`
	PixelWidth    int     `json:"pixelWidth"`
	PixelHeight   int     `json:"pixelHeight"`
}

// V2PermissionsState describes OS desktop permission states on the target host.
type V2PermissionsState struct {
	ScreenRecording string `json:"screenRecording"` // "granted" | "denied" | "not_determined" | "unsupported"
	Accessibility   string `json:"accessibility"`
}

// V2ScreenState describes screen ownership state (idle/user/bot).
type V2ScreenState struct {
	Target string `json:"target"`
	Owner  string `json:"owner"`
}

// V2ControlHelloMsg is emitted immediately when /api/desktop/v2/control/ws connects.
type V2ControlHelloMsg struct {
	Type            string             `json:"type"` // "hello"
	Target          string             `json:"target"`
	CanonicalTarget string             `json:"canonicalTarget"`
	Platform        string             `json:"platform"`
	TargetState     string             `json:"targetState"`
	DisplayMetrics  V2DisplayMetrics   `json:"displayMetrics"`
	InputEnabled    bool               `json:"inputEnabled"`
	Permissions     V2PermissionsState `json:"permissions"`
	Screen          V2ScreenState      `json:"screen"`
}

// V2DisplayMetricsMsg pushes live display geometry changes on /api/desktop/v2/control/ws.
type V2DisplayMetricsMsg struct {
	Type          string  `json:"type"` // "display_metrics"
	LogicalX      float64 `json:"logicalX"`
	LogicalY      float64 `json:"logicalY"`
	LogicalWidth  float64 `json:"logicalWidth"`
	LogicalHeight float64 `json:"logicalHeight"`
	PixelWidth    int     `json:"pixelWidth"`
	PixelHeight   int     `json:"pixelHeight"`
}

// V2InputAckMsg acknowledges a discrete input event or reports an input injection error.
type V2InputAckMsg struct {
	Type  string `json:"type"` // "input_ack"
	ID    uint64 `json:"id"`
	OK    bool   `json:"ok"`
	Code  string `json:"code,omitempty"`
	Error string `json:"error,omitempty"`
}

// V2PermissionsMsg pushes updated OS permission states.
type V2PermissionsMsg struct {
	Type            string `json:"type"` // "permissions"
	ScreenRecording string `json:"screenRecording"`
	Accessibility   string `json:"accessibility"`
}

// V2ScreenStateMsg pushes screen ownership updates.
type V2ScreenStateMsg struct {
	Type   string `json:"type"` // "screen_state"
	Target string `json:"target"`
	Owner  string `json:"owner"`
}

// V2ClipboardDataMsg responds to clipboard_get or clipboard_set requests.
type V2ClipboardDataMsg struct {
	Type  string `json:"type"` // "clipboard_data"
	ID    uint64 `json:"id"`
	OK    bool   `json:"ok"`
	Text  string `json:"text,omitempty"`
	Code  string `json:"code,omitempty"`
	Error string `json:"error,omitempty"`
}

// V2InputEvent is the v2 input payload carried inside client control "input" messages.
type V2InputEvent struct {
	Kind       string   `json:"kind"` // move|down|up|click|double_click|right_click|wheel|keydown|keyup|key|text
	NX         *float64 `json:"nx,omitempty"`
	NY         *float64 `json:"ny,omitempty"`
	X          *float64 `json:"x,omitempty"`
	Y          *float64 `json:"y,omitempty"`
	Button     string   `json:"button,omitempty"`
	ClickCount int      `json:"clickCount,omitempty"`
	DX         float64  `json:"dx,omitempty"`
	DY         float64  `json:"dy,omitempty"`
	Key        string   `json:"key,omitempty"`
	Code       string   `json:"code,omitempty"`
	Shift      bool     `json:"shift,omitempty"`
	Ctrl       bool     `json:"ctrl,omitempty"`
	Alt        bool     `json:"alt,omitempty"`
	Meta       bool     `json:"meta,omitempty"`
	Text       string   `json:"text,omitempty"`
}

// V2ControlClientMsg decodes any client-to-server JSON command on /api/desktop/v2/control/ws.
type V2ControlClientMsg struct {
	Type  string        `json:"type"` // "input" | "blur" | "ping" | "clipboard_get" | "clipboard_set"
	ID    uint64        `json:"id,omitempty"`
	Event *V2InputEvent `json:"event,omitempty"`
	Text  string        `json:"text,omitempty"`
	TS    int64         `json:"ts,omitempty"`
}

func clampFloat64(v, minV, maxV float64) float64 {
	if v < minV {
		return minV
	}
	if v > maxV {
		return maxV
	}
	return v
}

func isFinite(v float64) bool {
	return !math.IsNaN(v) && !math.IsInf(v, 0)
}

// ResolveV2InputCoordinates maps normalized (nx, ny) or absolute (x, y) pointer
// coordinates against live display metrics per docs/remote-desktop-v2.md section 4.3.
func ResolveV2InputCoordinates(ev V2InputEvent, m V2DisplayMetrics) (x, y float64, ok bool) {
	if ev.NX != nil && ev.NY != nil && isFinite(*ev.NX) && isFinite(*ev.NY) && m.LogicalWidth > 0 && m.LogicalHeight > 0 {
		nx := clampFloat64(*ev.NX, 0, 1)
		ny := clampFloat64(*ev.NY, 0, 1)
		return m.LogicalX + nx*m.LogicalWidth, m.LogicalY + ny*m.LogicalHeight, true
	}
	if ev.X != nil && ev.Y != nil && isFinite(*ev.X) && isFinite(*ev.Y) {
		rx, ry := *ev.X, *ev.Y
		if m.LogicalWidth > 0 && m.LogicalHeight > 0 {
			rx = clampFloat64(rx, m.LogicalX, m.LogicalX+m.LogicalWidth)
			ry = clampFloat64(ry, m.LogicalY, m.LogicalY+m.LogicalHeight)
		}
		return rx, ry, true
	}
	return 0, 0, false
}

// ToUnifiedInput converts a v2 control input event into desktop.UnifiedInput using live display metrics.
func (ev V2InputEvent) ToUnifiedInput(m V2DisplayMetrics) desktop.UnifiedInput {
	out := desktop.UnifiedInput{
		Kind:   ev.Kind,
		Button: ev.Button,
		DX:     ev.DX,
		DY:     ev.DY,
		Key:    ev.Key,
		Code:   ev.Code,
		Shift:  ev.Shift,
		Ctrl:   ev.Ctrl,
		Alt:    ev.Alt,
		Meta:   ev.Meta,
		Text:   ev.Text,
	}
	if x, y, ok := ResolveV2InputCoordinates(ev, m); ok {
		out.X = &x
		out.Y = &y
	}
	return out
}

// IsLocalDesktopTarget implements the unified local-target resolution rule from
// docs/remote-desktop-v2.md section 6.1 so server and clients agree on host:<selfHostID>.
func IsLocalDesktopTarget(target, selfHostID string, targetLocalFlag bool) bool {
	if targetLocalFlag {
		return true
	}
	t := strings.TrimSpace(target)
	if t == "" || t == "local" || strings.HasPrefix(t, "virtual:") || strings.HasPrefix(t, "local:virtual:") {
		return true
	}
	self := strings.TrimSpace(selfHostID)
	if self == "" {
		return false
	}
	if strings.EqualFold(t, "host:"+self) {
		return true
	}
	prefix := "host:" + self + ":virtual:"
	return len(t) > len(prefix) && strings.EqualFold(t[:len(prefix)], prefix)
}
