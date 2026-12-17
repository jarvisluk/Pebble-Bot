package channel

import (
	"bot-hub/internal/desktop"
	"encoding/binary"
	"errors"
	"fmt"
	"math"
	"strings"
)

const V2WireVersion uint8 = 0x02
const V2FrameHeaderLen = 36
const V2MsgCodecConfig, V2MsgVideoFrame, V2MsgStillJPEG, V2CodecH264, V2CodecHEVC, V2CodecJPEG, V2FlagKey, V2FlagConfigChanged, V2FlagDiscontinuity, V2FlagRemoteFallback, V2FlagIdleHeartbeat uint8 = 0x01, 0x02, 0x03, 0x01, 0x02, 0x03, 0x01, 0x02, 0x04, 0x08, 0x10
const ErrCodeScreenRecordingDenied, ErrCodeAccessibilityDenied, ErrCodeCaptureStalled, ErrCodeCaptureInterrupted, ErrCodeStreamTimeout, ErrCodeDecoderFailed, ErrCodeTargetOffline, ErrCodeInputDisabled, ErrCodeInputOverloaded, ErrCodeTooManyViewers, ErrCodeUnsupportedSlot, ErrCodePeerViewDisabled = "screen_recording_denied", "accessibility_denied", "capture_stalled", "capture_interrupted", "stream_timeout", "decoder_failed", "target_offline", "input_disabled", "input_overloaded", "too_many_viewers", "unsupported_slot", "peer_view_disabled"
const ErrCodePeerControlDisabled, ErrCodeSelfControlBlocked, ErrCodeAudioUnavailable = "peer_control_disabled", "self_control_blocked", "audio_unavailable"

var ErrV2TruncatedHeader, ErrV2InvalidVersion, ErrV2UnknownMsgType, ErrV2UnknownCodec, ErrV2CodecMismatch, ErrV2PayloadLengthMismatch, ErrV2InvalidDimensions, ErrV2InvalidCodecConfig, ErrV2InvalidVideoPayload = errors.New("desktop v2 frame truncated: shorter than 36-byte header"), errors.New("desktop v2 frame has unsupported wire version"), errors.New("desktop v2 frame has unknown message type"), errors.New("desktop v2 frame has unknown codec"), errors.New("desktop v2 frame codec does not match message type"), errors.New("desktop v2 frame payload length does not match message size"), errors.New("desktop v2 frame width and height must be positive"), errors.New("desktop v2 codec config payload is malformed"), errors.New("desktop v2 video frame AVCC/HVCC payload is malformed")

type V2ErrorDescriptor struct {
	Code, Producer, I18nKey string
	Retryable               bool
	DefaultMessage          string
}

var v2ErrorCatalog = []V2ErrorDescriptor{{Code: ErrCodeScreenRecordingDenied, Producer: "server", I18nKey: "deskScreenRecordingDenied", Retryable: false, DefaultMessage: "macOS Screen Recording permission is denied. Enable Pebble in System Settings → Privacy & Security → Screen & System Audio Recording, then retry."}, {Code: ErrCodeAccessibilityDenied, Producer: "server", I18nKey: "deskAccessibilityDenied", Retryable: false, DefaultMessage: "Accessibility permission is required for mouse and keyboard control."}, {Code: ErrCodeCaptureStalled, Producer: "server", I18nKey: "deskCaptureStalled", Retryable: true, DefaultMessage: "Host screen capture stopped responding."}, {Code: ErrCodeCaptureInterrupted, Producer: "server", I18nKey: "deskCaptureInterrupted", Retryable: true, DefaultMessage: "Host screen capture was interrupted; reconnecting…"}, {Code: ErrCodeStreamTimeout, Producer: "client", I18nKey: "deskStreamTimeout", Retryable: true, DefaultMessage: "Timed out waiting for video stream."}, {Code: ErrCodeDecoderFailed, Producer: "client", I18nKey: "deskDecoderFailed", Retryable: true, DefaultMessage: "Video decoder failed; switching to compatibility mode."}, {Code: ErrCodeTargetOffline, Producer: "server", I18nKey: "deskTargetOffline", Retryable: true, DefaultMessage: "Target desktop is offline."}, {Code: ErrCodeInputDisabled, Producer: "server", I18nKey: "deskInputDisabled", Retryable: false, DefaultMessage: "Remote input is temporarily disabled on this host."}, {Code: ErrCodeInputOverloaded, Producer: "server", I18nKey: "deskInputOverloaded", Retryable: true, DefaultMessage: "Input queue is busy; retry your action."}, {Code: ErrCodeTooManyViewers, Producer: "server", I18nKey: "deskTooManyViewers", Retryable: true, DefaultMessage: "Too many active viewers on this desktop."}, {Code: ErrCodeUnsupportedSlot, Producer: "server", I18nKey: "deskUnsupportedSlot", Retryable: false, DefaultMessage: "Virtual screen slot is not supported on this host."}, {Code: ErrCodePeerViewDisabled, Producer: "server", I18nKey: "deskPeerViewDisabled", Retryable: false, DefaultMessage: "Peer screen viewing is disabled on this host."}, {Code: ErrCodePeerControlDisabled, Producer: "server", I18nKey: "deskPeerControlDisabled", Retryable: false, DefaultMessage: "Peer desktop control is disabled on this host."}, {Code: ErrCodeSelfControlBlocked, Producer: "server", I18nKey: "deskSelfControlBlocked", Retryable: false, DefaultMessage: "This screen controls this device. Direct display is blocked to prevent a mouse lockup loop."}}
var v2ErrorByCode = func() map[string]V2ErrorDescriptor {
	m := make(map[string]V2ErrorDescriptor, len(v2ErrorCatalog))
	for _, d := range v2ErrorCatalog {
		m[d.Code] = d
	}
	return m
}()

func V2ErrorDescriptors() []V2ErrorDescriptor {
	out := make([]V2ErrorDescriptor, len(v2ErrorCatalog))
	copy(out, v2ErrorCatalog)
	return out
}
func LookupV2Error(code string) (V2ErrorDescriptor, bool) {
	d, ok := v2ErrorByCode[strings.TrimSpace(code)]
	return d, ok
}
func V2ErrorMessage(code string) string {
	if d, ok := LookupV2Error(code); ok {
		return d.DefaultMessage
	}
	if strings.TrimSpace(code) == ErrCodeAudioUnavailable {
		return "System audio streaming is unavailable on this host."
	}
	return "Desktop stream error."
}
func V2ErrorRetryable(code string) bool {
	if d, ok := LookupV2Error(code); ok {
		return d.Retryable
	}
	if strings.TrimSpace(code) == ErrCodeAudioUnavailable {
		return false
	}
	return true
}
func NewV2ErrorMsg(code, detail string) V2ErrorMsg {
	msg := strings.TrimSpace(detail)
	zzIf(msg == "", func() { msg = V2ErrorMessage(code) })
	return V2ErrorMsg{Type: "error", Code: code, Error: msg, Retryable: V2ErrorRetryable(code)}
}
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

type V2FrameHeader struct {
	Version, MsgType, Codec, Flags    uint8
	StreamEpoch, Reserved             uint16
	PTSUs                             uint64
	Seq, PayloadLen                   uint32
	Width, Height, LogicalW, LogicalH uint16
	LogicalX, LogicalY                int16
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
func EncodeV2FrameHeader(dst []byte, h V2FrameHeader) error {
	if len(dst) < V2FrameHeaderLen {
		return fmt.Errorf("desktop v2 header buffer too small: %d < %d", len(dst), V2FrameHeaderLen)
	}
	zzIf(h.Version == 0, func() { h.Version = V2WireVersion })
	if err := validateV2HeaderFields(h); err != nil {
		return err
	}
	dst[0], dst[1], dst[2], dst[3] = h.Version, h.MsgType, h.Codec, h.Flags
	binary.BigEndian.PutUint16(dst[4:6], h.StreamEpoch)
	binary.BigEndian.PutUint16(dst[6:8], 0)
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
func DecodeV2FrameHeader(raw []byte) (V2FrameHeader, error) {
	if len(raw) < V2FrameHeaderLen {
		return V2FrameHeader{}, fmt.Errorf("%w: len=%d", ErrV2TruncatedHeader, len(raw))
	}
	h := V2FrameHeader{Version: raw[0], MsgType: raw[1], Codec: raw[2], Flags: raw[3], StreamEpoch: binary.BigEndian.Uint16(raw[4:6]), Reserved: binary.BigEndian.Uint16(raw[6:8]), PTSUs: binary.BigEndian.Uint64(raw[8:16]), Seq: binary.BigEndian.Uint32(raw[16:20]), PayloadLen: binary.BigEndian.Uint32(raw[20:24]), Width: binary.BigEndian.Uint16(raw[24:26]), Height: binary.BigEndian.Uint16(raw[26:28]), LogicalW: binary.BigEndian.Uint16(raw[28:30]), LogicalH: binary.BigEndian.Uint16(raw[30:32]), LogicalX: int16(binary.BigEndian.Uint16(raw[32:34])), LogicalY: int16(binary.BigEndian.Uint16(raw[34:36]))}
	if err := validateV2HeaderFields(h); err != nil {
		return V2FrameHeader{}, err
	}
	return h, nil
}
func EncodeV2Frame(h V2FrameHeader, payload []byte) ([]byte, error) {
	return EncodeV2FrameInto(nil, h, payload)
}
func EncodeV2FrameInto(dst []byte, h V2FrameHeader, payload []byte) ([]byte, error) {
	if uint64(len(payload)) > math.MaxUint32 {
		return nil, fmt.Errorf("%w: payload too large (%d bytes)", ErrV2PayloadLengthMismatch, len(payload))
	}
	if h.Version == 0 {
		h.Version = V2WireVersion
	}
	h.PayloadLen = uint32(len(payload))
	total := V2FrameHeaderLen + len(payload)
	var buf []byte
	if cap(dst) >= total {
		buf = dst[:total]
	} else {
		buf = make([]byte, total)
	}
	if err := EncodeV2FrameHeader(buf[:V2FrameHeaderLen], h); err != nil {
		return nil, err
	}
	copy(buf[V2FrameHeaderLen:], payload)
	return buf, nil
}
func DecodeV2Frame(msg []byte) (V2FrameHeader, []byte, error) {
	h, err := DecodeV2FrameHeader(msg)
	if err != nil {
		return V2FrameHeader{}, nil, err
	}
	if expectedLen := uint64(V2FrameHeaderLen) + uint64(h.PayloadLen); uint64(len(msg)) != expectedLen {
		return V2FrameHeader{}, nil, fmt.Errorf("%w: got %d bytes, header declares %d (36+%d)", ErrV2PayloadLengthMismatch, len(msg), expectedLen, h.PayloadLen)
	}
	return h, msg[V2FrameHeaderLen:], nil
}

type V2ParamSet struct {
	NALType uint8
	Data    []byte
}
type V2CodecConfig struct {
	CodecStr    string
	Description []byte
	ParamSets   []V2ParamSet
}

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
	out, off := make([]byte, total), 0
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
	zzIf(descLen > 0, func() { desc = append([]byte(nil), payload[off:off+descLen]...) })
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
		nalType, nalLen := payload[off], int(binary.BigEndian.Uint16(payload[off+1:off+3]))
		off += 3
		if nalLen == 0 || off+nalLen > len(payload) {
			return V2CodecConfig{}, fmt.Errorf("%w: invalid paramSet[%d] length=%d", ErrV2InvalidCodecConfig, i, nalLen)
		}
		paramSets = append(paramSets, V2ParamSet{NALType: nalType, Data: append([]byte(nil), payload[off:off+nalLen]...)})
		off += nalLen
	}
	if off != len(payload) {
		return V2CodecConfig{}, fmt.Errorf("%w: trailing %d bytes", ErrV2InvalidCodecConfig, len(payload)-off)
	}
	return V2CodecConfig{CodecStr: codecStr, Description: desc, ParamSets: paramSets}, nil
}
func BuildV2CodecConfigFrame(h V2FrameHeader, cfg V2CodecConfig) ([]byte, error) {
	return BuildV2CodecConfigFrameInto(nil, h, cfg)
}
func BuildV2CodecConfigFrameInto(dst []byte, h V2FrameHeader, cfg V2CodecConfig) ([]byte, error) {
	payload, err := EncodeV2CodecConfig(cfg)
	if err != nil {
		return nil, err
	}
	h.Version, h.MsgType = V2WireVersion, V2MsgCodecConfig
	h.Flags |= V2FlagConfigChanged
	return EncodeV2FrameInto(dst, h, payload)
}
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
	out, off := make([]byte, total), 0
	for _, nalu := range nalus {
		binary.BigEndian.PutUint32(out[off:off+4], uint32(len(nalu)))
		off += 4
		off += copy(out[off:], nalu)
	}
	return out, nil
}
func ParseV2AVCCPayload(payload []byte) ([][]byte, error) {
	if len(payload) == 0 {
		return nil, fmt.Errorf("%w: empty video payload", ErrV2InvalidVideoPayload)
	}
	nalus := make([][]byte, 0, 4)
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
func ValidateV2AVCCPayload(payload []byte) error {
	if len(payload) == 0 {
		return fmt.Errorf("%w: empty video payload", ErrV2InvalidVideoPayload)
	}
	off := 0
	for off < len(payload) {
		if off+4 > len(payload) {
			return fmt.Errorf("%w: truncated 4-byte NALU length at offset %d", ErrV2InvalidVideoPayload, off)
		}
		nalLen := uint64(binary.BigEndian.Uint32(payload[off : off+4]))
		off += 4
		if nalLen == 0 {
			return fmt.Errorf("%w: zero-length NALU at offset %d", ErrV2InvalidVideoPayload, off-4)
		}
		if nalLen > uint64(len(payload)-off) {
			return fmt.Errorf("%w: NALU length %d exceeds remaining %d bytes", ErrV2InvalidVideoPayload, nalLen, len(payload)-off)
		}
		off += int(nalLen)
	}
	return nil
}
func BuildV2VideoFrame(h V2FrameHeader, avccPayload []byte) ([]byte, error) {
	return BuildV2VideoFrameInto(nil, h, avccPayload)
}
func BuildV2VideoFrameInto(dst []byte, h V2FrameHeader, avccPayload []byte) ([]byte, error) {
	if err := ValidateV2AVCCPayload(avccPayload); err != nil {
		return nil, err
	}
	h.Version, h.MsgType = V2WireVersion, V2MsgVideoFrame
	return EncodeV2FrameInto(dst, h, avccPayload)
}

type V2StillJPEGParams struct {
	StreamEpoch                       uint16
	Seq                               uint32
	PTSUs                             uint64
	Flags                             uint8
	Width, Height, LogicalW, LogicalH uint16
	LogicalX, LogicalY                int16
	JPEG                              []byte
}

func BuildV2StillJPEGFrame(p V2StillJPEGParams) ([]byte, error) {
	return BuildV2StillJPEGFrameInto(nil, p)
}
func BuildV2StillJPEGFrameInto(dst []byte, p V2StillJPEGParams) ([]byte, error) {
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
	h := V2FrameHeader{Version: V2WireVersion, MsgType: V2MsgStillJPEG, Codec: V2CodecJPEG, Flags: p.Flags, StreamEpoch: p.StreamEpoch, PTSUs: p.PTSUs, Seq: p.Seq, Width: p.Width, Height: p.Height, LogicalW: logW, LogicalH: logH, LogicalX: p.LogicalX, LogicalY: p.LogicalY}
	return EncodeV2FrameInto(dst, h, p.JPEG)
}

const (
	V2ConnectStageMeshResolving        = "mesh_resolving"
	V2ConnectStageMeshDialing          = "mesh_dialing"
	V2ConnectStageMeshStreamHandshake  = "mesh_stream_handshake"
	V2ConnectStageMeshFallbackDatagram = "mesh_fallback_datagram"
	V2ConnectStageMeshFallbackWS       = "mesh_fallback_ws"
	V2ConnectStageCaptureStarting      = "capture_starting"
	V2ConnectStageFirstFrameProxied    = "first_frame_proxied"
	V2ConnectStageStallWarning         = "stall_warning"
	V2ConnectStageFatalError           = "fatal_error"
)

type V2ConnectStageMsg struct {
	Type      string `json:"type"`
	TraceID   string `json:"traceId,omitempty"`
	Stage     string `json:"stage"`
	Detail    string `json:"detail,omitempty"`
	Transport string `json:"transport,omitempty"`
	Route     string `json:"route,omitempty"`
	PeerAddr  string `json:"peerAddr,omitempty"`
	ElapsedMs int64  `json:"elapsedMs"`
	Attempt   int    `json:"attempt,omitempty"`
	Warning   string `json:"warning,omitempty"`
	ErrorCode string `json:"errorCode,omitempty"`
}

type V2VideoReadyMsg struct {
	Type           string `json:"type"`
	StreamEpoch    uint16 `json:"streamEpoch"`
	Codec          string `json:"codec"`
	Preset         string `json:"preset"`
	FPS            int    `json:"fps"`
	BitrateKbps    int    `json:"bitrateKbps"`
	Backend        string `json:"backend,omitempty"`
	TransportClass string `json:"transportClass,omitempty"`
}
type V2VideoQoSMsg struct {
	Type        string `json:"type"`
	StreamEpoch uint16 `json:"streamEpoch"`
	Preset      string `json:"preset"`
	FPS         int    `json:"fps"`
	BitrateKbps int    `json:"bitrateKbps"`
}
type V2TargetStateMsg struct {
	Type   string `json:"type"`
	Target string `json:"target"`
	State  string `json:"state"`
	Code   string `json:"code"`
	Error  string `json:"error"`
}
type V2ErrorMsg struct {
	Type      string `json:"type"`
	Code      string `json:"code"`
	Error     string `json:"error"`
	Retryable bool   `json:"retryable"`
}
type V2PingMsg struct {
	Type string `json:"type"`
	TS   int64  `json:"ts"`
}
type V2PongMsg struct {
	Type string `json:"type"`
	TS   int64  `json:"ts"`
}
type V2ProfileMsg struct {
	Type      string `json:"type"`
	Preset    string `json:"preset"`
	MaxWidth  int    `json:"maxWidth,omitempty"`
	MaxHeight int    `json:"maxHeight,omitempty"`
}
type V2QoSFeedbackMsg struct {
	Type          string  `json:"type"`
	RTTMs         float64 `json:"rttMs,omitempty"`
	DecodeMs      float64 `json:"decodeMs,omitempty"`
	DecodedFPS    float64 `json:"decodedFps,omitempty"`
	DroppedFrames int     `json:"droppedFrames,omitempty"`
	QueueDepth    int     `json:"queueDepth,omitempty"`
}
type V2VideoClientMsg struct {
	Type          string  `json:"type"`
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
type V2DisplayInfo struct {
	ID            string  `json:"id"`
	Index         int     `json:"index"`
	Name          string  `json:"name"`
	Width         int     `json:"width"`
	Height        int     `json:"height"`
	LogicalWidth  float64 `json:"logicalWidth"`
	LogicalHeight float64 `json:"logicalHeight"`
	LogicalX      float64 `json:"logicalX"`
	LogicalY      float64 `json:"logicalY"`
	Primary       bool    `json:"primary"`
	Active        bool    `json:"active"`
}
type V2DisplayMetrics struct {
	LogicalX        float64         `json:"logicalX"`
	LogicalY        float64         `json:"logicalY"`
	LogicalWidth    float64         `json:"logicalWidth"`
	LogicalHeight   float64         `json:"logicalHeight"`
	PixelWidth      int             `json:"pixelWidth"`
	PixelHeight     int             `json:"pixelHeight"`
	Displays        []V2DisplayInfo `json:"displays,omitempty"`
	ActiveDisplayID string          `json:"activeDisplayId,omitempty"`
}
type V2PermissionsState struct {
	ScreenRecording string `json:"screenRecording"`
	Accessibility   string `json:"accessibility"`
}
type V2ScreenState struct {
	Target        string `json:"target"`
	Owner         string `json:"owner"`
	CurtainActive bool   `json:"curtainActive,omitempty"`
}
type V2ControlHelloMsg struct {
	Type            string             `json:"type"`
	Target          string             `json:"target"`
	CanonicalTarget string             `json:"canonicalTarget"`
	Platform        string             `json:"platform"`
	TargetState     string             `json:"targetState"`
	DisplayMetrics  V2DisplayMetrics   `json:"displayMetrics"`
	Displays        []V2DisplayInfo    `json:"displays,omitempty"`
	ActiveDisplayID string             `json:"activeDisplayId,omitempty"`
	InputEnabled    bool               `json:"inputEnabled"`
	SelfControl     bool               `json:"selfControl,omitempty"`
	CurtainActive   bool               `json:"curtainActive,omitempty"`
	Permissions     V2PermissionsState `json:"permissions"`
	Screen          V2ScreenState      `json:"screen"`
}
type V2DisplayMetricsMsg struct {
	Type            string          `json:"type"`
	LogicalX        float64         `json:"logicalX"`
	LogicalY        float64         `json:"logicalY"`
	LogicalWidth    float64         `json:"logicalWidth"`
	LogicalHeight   float64         `json:"logicalHeight"`
	PixelWidth      int             `json:"pixelWidth"`
	PixelHeight     int             `json:"pixelHeight"`
	Displays        []V2DisplayInfo `json:"displays,omitempty"`
	ActiveDisplayID string          `json:"activeDisplayId,omitempty"`
}
type V2CursorShapeMsg struct {
	Type  string `json:"type"`
	Shape string `json:"shape"`
}
type V2InputAckMsg struct {
	Type     string `json:"type"`
	ID       uint64 `json:"id"`
	OK       bool   `json:"ok"`
	Code     string `json:"code,omitempty"`
	Error    string `json:"error,omitempty"`
	Editable *bool  `json:"editable,omitempty"`
}
type V2PermissionsMsg struct {
	Type            string `json:"type"`
	ScreenRecording string `json:"screenRecording"`
	Accessibility   string `json:"accessibility"`
}
type V2ScreenStateMsg struct {
	Type          string `json:"type"`
	Target        string `json:"target"`
	Owner         string `json:"owner"`
	CurtainActive bool   `json:"curtainActive,omitempty"`
}
type V2ClipboardDataMsg struct {
	Type        string `json:"type"`
	ID          uint64 `json:"id"`
	OK          bool   `json:"ok"`
	Text        string `json:"text,omitempty"`
	MIME        string `json:"mime,omitempty"`
	ImageBase64 string `json:"imageBase64,omitempty"`
	Auto        bool   `json:"auto,omitempty"`
	Code        string `json:"code,omitempty"`
	Error       string `json:"error,omitempty"`
}
type V2InputEvent struct {
	Kind        string   `json:"kind"`
	NX          *float64 `json:"nx,omitempty"`
	NY          *float64 `json:"ny,omitempty"`
	X           *float64 `json:"x,omitempty"`
	Y           *float64 `json:"y,omitempty"`
	FromNX      *float64 `json:"fromNX,omitempty"`
	FromNY      *float64 `json:"fromNY,omitempty"`
	FromX       *float64 `json:"fromX,omitempty"`
	FromY       *float64 `json:"fromY,omitempty"`
	ToNX        *float64 `json:"toNX,omitempty"`
	ToNY        *float64 `json:"toNY,omitempty"`
	ToX         *float64 `json:"toX,omitempty"`
	ToY         *float64 `json:"toY,omitempty"`
	Button      string   `json:"button,omitempty"`
	Buttons     uint8    `json:"buttons,omitempty"`
	ButtonsSet  bool     `json:"buttonsSet,omitempty"`
	ClickCount  int      `json:"clickCount,omitempty"`
	DX          float64  `json:"dx,omitempty"`
	DY          float64  `json:"dy,omitempty"`
	DeltaX      float64  `json:"deltaX,omitempty"`
	DeltaY      float64  `json:"deltaY,omitempty"`
	ScrollUnit  string   `json:"scrollUnit,omitempty"`
	Relative    bool     `json:"relative,omitempty"`
	Gesture     string   `json:"gesture,omitempty"`
	Scale       float64  `json:"scale,omitempty"`
	Rotation    float64  `json:"rotation,omitempty"`
	Pressure    float64  `json:"pressure,omitempty"`
	TiltX       float64  `json:"tiltX,omitempty"`
	TiltY       float64  `json:"tiltY,omitempty"`
	PointerType string   `json:"pointerType,omitempty"`
	Key         string   `json:"key,omitempty"`
	Code        string   `json:"code,omitempty"`
	Shift       bool     `json:"shift,omitempty"`
	Ctrl        bool     `json:"ctrl,omitempty"`
	Alt         bool     `json:"alt,omitempty"`
	Meta        bool     `json:"meta,omitempty"`
	Modifiers   []string `json:"modifiers,omitempty"`
	Text        string   `json:"text,omitempty"`
}
type V2ControlClientMsg struct {
	Type             string        `json:"type"`
	ID               uint64        `json:"id,omitempty"`
	Event            *V2InputEvent `json:"event,omitempty"`
	Text             string        `json:"text,omitempty"`
	MIME             string        `json:"mime,omitempty"`
	ImageBase64      string        `json:"imageBase64,omitempty"`
	Auto             bool          `json:"auto,omitempty"`
	DisplayID        string        `json:"displayId,omitempty"`
	Width            int           `json:"width,omitempty"`
	Height           int           `json:"height,omitempty"`
	Scale            float64       `json:"scale,omitempty"`
	Enabled          *bool         `json:"enabled,omitempty"`
	LockOnDisconnect *bool         `json:"lockOnDisconnect,omitempty"`
	TS               int64         `json:"ts,omitempty"`
}

func clampFloat64(v, minV, maxV float64) float64 {
	if v < minV {
		return minV
	}
	return zzPick(v > maxV, maxV, v)
}
func isFinite(v float64) bool { return !math.IsNaN(v) && !math.IsInf(v, 0) }
func resolveV2Point(nxPtr, nyPtr, xPtr, yPtr *float64, m V2DisplayMetrics) (x, y float64, ok bool) {
	if nxPtr != nil && nyPtr != nil && isFinite(*nxPtr) && isFinite(*nyPtr) && m.LogicalWidth > 0 && m.LogicalHeight > 0 {
		nx, ny := clampFloat64(*nxPtr, 0, 1), clampFloat64(*nyPtr, 0, 1)
		return m.LogicalX + nx*m.LogicalWidth, m.LogicalY + ny*m.LogicalHeight, true
	}
	if xPtr != nil && yPtr != nil && isFinite(*xPtr) && isFinite(*yPtr) {
		rx, ry := *xPtr, *yPtr
		if m.LogicalWidth > 0 && m.LogicalHeight > 0 {
			rx = clampFloat64(rx, m.LogicalX, m.LogicalX+m.LogicalWidth)
			ry = clampFloat64(ry, m.LogicalY, m.LogicalY+m.LogicalHeight)
		}
		return rx, ry, true
	}
	return 0, 0, false
}
func ResolveV2InputCoordinates(ev V2InputEvent, m V2DisplayMetrics) (x, y float64, ok bool) {
	return resolveV2Point(ev.NX, ev.NY, ev.X, ev.Y, m)
}
func (ev V2InputEvent) ToUnifiedInput(m V2DisplayMetrics) desktop.UnifiedInput {
	out := desktop.UnifiedInput{
		Kind:        ev.Kind,
		Button:      ev.Button,
		Buttons:     ev.Buttons,
		ButtonsSet:  ev.ButtonsSet,
		ClickCount:  ev.ClickCount,
		DX:          ev.DX,
		DY:          ev.DY,
		DeltaX:      ev.DeltaX,
		DeltaY:      ev.DeltaY,
		ScrollUnit:  ev.ScrollUnit,
		Relative:    ev.Relative,
		Gesture:     ev.Gesture,
		Scale:       ev.Scale,
		Rotation:    ev.Rotation,
		Pressure:    ev.Pressure,
		TiltX:       ev.TiltX,
		TiltY:       ev.TiltY,
		PointerType: ev.PointerType,
		Key:         ev.Key,
		Code:        ev.Code,
		Shift:       ev.Shift,
		Ctrl:        ev.Ctrl,
		Alt:         ev.Alt,
		Meta:        ev.Meta,
		Modifiers:   ev.Modifiers,
		Text:        ev.Text,
	}
	if !ev.Relative {
		if x, y, ok := resolveV2Point(ev.NX, ev.NY, ev.X, ev.Y, m); ok {
			out.X, out.Y = &x, &y
		}
	}
	if fx, fy, ok := resolveV2Point(ev.FromNX, ev.FromNY, ev.FromX, ev.FromY, m); ok {
		out.FromX, out.FromY = &fx, &fy
	}
	if tx, ty, ok := resolveV2Point(ev.ToNX, ev.ToNY, ev.ToX, ev.ToY, m); ok {
		out.ToX, out.ToY = &tx, &ty
	}
	return out
}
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
