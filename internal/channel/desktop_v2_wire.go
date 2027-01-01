package channel

import (
	"bot-hub/internal/desktop"
	"github.com/jarvisluk/pebble-kit/desktop/v2wire"
)

const (
	V2WireVersion        = v2wire.WireVersion
	V2FrameHeaderLen     = v2wire.FrameHeaderLen
	V2MsgCodecConfig     = v2wire.MsgCodecConfig
	V2MsgVideoFrame      = v2wire.MsgVideoFrame
	V2MsgStillJPEG       = v2wire.MsgStillJPEG
	V2CodecH264          = v2wire.CodecH264
	V2CodecHEVC          = v2wire.CodecHEVC
	V2CodecJPEG          = v2wire.CodecJPEG
	V2FlagKey            = v2wire.FlagKey
	V2FlagConfigChanged  = v2wire.FlagConfigChanged
	V2FlagDiscontinuity  = v2wire.FlagDiscontinuity
	V2FlagRemoteFallback = v2wire.FlagRemoteFallback
	V2FlagIdleHeartbeat  = v2wire.FlagIdleHeartbeat

	ErrCodeScreenRecordingDenied = v2wire.ErrCodeScreenRecordingDenied
	ErrCodeAccessibilityDenied   = v2wire.ErrCodeAccessibilityDenied
	ErrCodeCaptureStalled        = v2wire.ErrCodeCaptureStalled
	ErrCodeCaptureInterrupted    = v2wire.ErrCodeCaptureInterrupted
	ErrCodeStreamTimeout         = v2wire.ErrCodeStreamTimeout
	ErrCodeDecoderFailed         = v2wire.ErrCodeDecoderFailed
	ErrCodeTargetOffline         = v2wire.ErrCodeTargetOffline
	ErrCodeInputDisabled         = v2wire.ErrCodeInputDisabled
	ErrCodeInputOverloaded       = v2wire.ErrCodeInputOverloaded
	ErrCodeTooManyViewers        = v2wire.ErrCodeTooManyViewers
	ErrCodeUnsupportedSlot       = v2wire.ErrCodeUnsupportedSlot
	ErrCodePeerViewDisabled      = v2wire.ErrCodePeerViewDisabled
	ErrCodePeerControlDisabled   = v2wire.ErrCodePeerControlDisabled
	ErrCodeSelfControlBlocked    = v2wire.ErrCodeSelfControlBlocked
	ErrCodeAudioUnavailable      = v2wire.ErrCodeAudioUnavailable
	ErrCodeDisplayAsleep         = v2wire.ErrCodeDisplayAsleep
	ErrCodeScreenLocked          = v2wire.ErrCodeScreenLocked

	V2ConnectStageMeshResolving        = v2wire.ConnectStageMeshResolving
	V2ConnectStageMeshDialing          = v2wire.ConnectStageMeshDialing
	V2ConnectStageMeshStreamHandshake  = v2wire.ConnectStageMeshStreamHandshake
	V2ConnectStageMeshFallbackDatagram = v2wire.ConnectStageMeshFallbackDatagram
	V2ConnectStageMeshFallbackWS       = v2wire.ConnectStageMeshFallbackWS
	V2ConnectStageCaptureStarting      = v2wire.ConnectStageCaptureStarting
	V2ConnectStageFirstFrameProxied    = v2wire.ConnectStageFirstFrameProxied
	V2ConnectStageStallWarning         = v2wire.ConnectStageStallWarning
	V2ConnectStageFatalError           = v2wire.ConnectStageFatalError
)

var (
	ErrV2TruncatedHeader       = v2wire.ErrTruncatedHeader
	ErrV2InvalidVersion        = v2wire.ErrInvalidVersion
	ErrV2UnknownMsgType        = v2wire.ErrUnknownMsgType
	ErrV2UnknownCodec          = v2wire.ErrUnknownCodec
	ErrV2CodecMismatch         = v2wire.ErrCodecMismatch
	ErrV2PayloadLengthMismatch = v2wire.ErrPayloadLengthMismatch
	ErrV2InvalidDimensions     = v2wire.ErrInvalidDimensions
	ErrV2InvalidCodecConfig    = v2wire.ErrInvalidCodecConfig
	ErrV2InvalidVideoPayload   = v2wire.ErrInvalidVideoPayload

	V2ErrorDescriptors          = v2wire.ErrorDescriptors
	LookupV2Error               = v2wire.LookupError
	V2ErrorMessage              = v2wire.ErrorMessage
	V2ErrorRetryable            = v2wire.ErrorRetryable
	NewV2ErrorMsg               = v2wire.NewErrorMsg
	V2CodecName                 = v2wire.CodecName
	V2CodecFromName             = v2wire.CodecFromName
	EncodeV2FrameHeader         = v2wire.EncodeFrameHeader
	DecodeV2FrameHeader         = v2wire.DecodeFrameHeader
	EncodeV2Frame               = v2wire.EncodeFrame
	EncodeV2FrameInto           = v2wire.EncodeFrameInto
	DecodeV2Frame               = v2wire.DecodeFrame
	EncodeV2CodecConfig         = v2wire.EncodeCodecConfig
	DecodeV2CodecConfig         = v2wire.DecodeCodecConfig
	BuildV2CodecConfigFrame     = v2wire.BuildCodecConfigFrame
	BuildV2CodecConfigFrameInto = v2wire.BuildCodecConfigFrameInto
	EncodeV2AVCCPayload         = v2wire.EncodeAVCCPayload
	ParseV2AVCCPayload          = v2wire.ParseAVCCPayload
	ValidateV2AVCCPayload       = v2wire.ValidateAVCCPayload
	BuildV2VideoFrame           = v2wire.BuildVideoFrame
	BuildV2VideoFrameInto       = v2wire.BuildVideoFrameInto
	BuildV2StillJPEGFrame       = v2wire.BuildStillJPEGFrame
	BuildV2StillJPEGFrameInto   = v2wire.BuildStillJPEGFrameInto
	ResolveV2InputCoordinates   = v2wire.ResolveInputCoordinates
	IsLocalDesktopTarget        = v2wire.IsLocalDesktopTarget
	clampFloat64                = v2wire.ClampFloat64
	isFinite                    = v2wire.IsFinite
)

type (
	V2ErrorDescriptor   = v2wire.ErrorDescriptor
	V2FrameHeader       = v2wire.FrameHeader
	V2ParamSet          = v2wire.ParamSet
	V2CodecConfig       = v2wire.CodecConfig
	V2StillJPEGParams   = v2wire.StillJPEGParams
	V2ConnectStageMsg   = v2wire.ConnectStageMsg
	V2VideoReadyMsg     = v2wire.VideoReadyMsg
	V2VideoQoSMsg       = v2wire.VideoQoSMsg
	V2TargetStateMsg    = v2wire.TargetStateMsg
	V2ErrorMsg          = v2wire.ErrorMsg
	V2PingMsg           = v2wire.PingMsg
	V2PongMsg           = v2wire.PongMsg
	V2ProfileMsg        = v2wire.ProfileMsg
	V2QoSFeedbackMsg    = v2wire.QoSFeedbackMsg
	V2VideoClientMsg    = v2wire.VideoClientMsg
	V2DisplayInfo       = v2wire.DisplayInfo
	V2DisplayMetrics    = v2wire.DisplayMetrics
	V2PermissionsState  = v2wire.PermissionsState
	V2ScreenState       = v2wire.ScreenState
	V2ControlHelloMsg   = v2wire.ControlHelloMsg
	V2DisplayMetricsMsg = v2wire.DisplayMetricsMsg
	V2CursorShapeMsg    = v2wire.CursorShapeMsg
	V2InputAckMsg       = v2wire.InputAckMsg
	V2PermissionsMsg    = v2wire.PermissionsMsg
	V2ScreenStateMsg    = v2wire.ScreenStateMsg
	V2ClipboardDataMsg  = v2wire.ClipboardDataMsg
	V2InputEvent        = v2wire.InputEvent
	V2ControlClientMsg  = v2wire.ControlClientMsg
)

func v2InputEventToUnified(ev V2InputEvent, m V2DisplayMetrics) desktop.UnifiedInput {
	out := desktop.UnifiedInput{
		Kind:        v2wire.NormalizeActionKind(ev.Kind),
		Button:      ev.Button,
		Buttons:     ev.Buttons,
		ButtonsSet:  ev.ButtonsSet,
		ClickCount:  ev.ClickCount,
		DX:          ev.DX,
		DY:          ev.DY,
		DeltaX:            ev.DeltaX,
		DeltaY:            ev.DeltaY,
		ScrollUnit:        ev.ScrollUnit,
		DirectionInverted: ev.DirectionInverted,
		Relative:          ev.Relative,
		Gesture:     ev.Gesture,
		Scale:       ev.Scale,
		Rotation:      ev.Rotation,
		Phase:         ev.Phase,
		MomentumPhase: ev.MomentumPhase,
		Pressure:      ev.Pressure,
		TiltX:       ev.TiltX,
		TiltY:       ev.TiltY,
		PointerType: ev.PointerType,
		Key:         ev.Key,
		Code:        ev.Code,
		Repeat:      ev.Repeat,
		Shift:       ev.Shift,
		Ctrl:        ev.Ctrl,
		Alt:         ev.Alt,
		Meta:        ev.Meta,
		Modifiers:   ev.Modifiers,
		Text:        ev.Text,
	}
	if !ev.Relative {
		if x, y, ok := v2wire.ResolvePoint(ev.NX, ev.NY, ev.X, ev.Y, m); ok {
			out.X, out.Y = &x, &y
		}
	}
	if fx, fy, ok := v2wire.ResolvePoint(ev.FromNX, ev.FromNY, ev.FromX, ev.FromY, m); ok {
		out.FromX, out.FromY = &fx, &fy
	}
	if tx, ty, ok := v2wire.ResolvePoint(ev.ToNX, ev.ToNY, ev.ToX, ev.ToY, m); ok {
		out.ToX, out.ToY = &tx, &ty
	}
	return out
}

// v2EventToRemoteUnified converts a V2 input event into a UnifiedInput for forwarding
// to a remote peer or execution node. Whenever normalized coordinates are present,
// they are preserved verbatim (clamped to [0, 1]) with X/Y left nil so the target host
// resolves them against its own live active/virtual display geometry rather than a
// potentially stale viewer-side metrics snapshot.
func v2EventToRemoteUnified(ev V2InputEvent, fallbackMetrics V2DisplayMetrics) desktop.UnifiedInput {
	out := desktop.UnifiedInput{
		Kind:          v2wire.NormalizeActionKind(ev.Kind),
		Button:        ev.Button,
		Buttons:       ev.Buttons,
		ButtonsSet:    ev.ButtonsSet,
		ClickCount:    ev.ClickCount,
		DX:            ev.DX,
		DY:            ev.DY,
		DeltaX:            ev.DeltaX,
		DeltaY:            ev.DeltaY,
		ScrollUnit:        ev.ScrollUnit,
		DirectionInverted: ev.DirectionInverted,
		Relative:          ev.Relative,
		Gesture:       ev.Gesture,
		Scale:         ev.Scale,
		Rotation:      ev.Rotation,
		Phase:         ev.Phase,
		MomentumPhase: ev.MomentumPhase,
		Pressure:      ev.Pressure,
		TiltX:         ev.TiltX,
		TiltY:         ev.TiltY,
		PointerType:   ev.PointerType,
		Key:           ev.Key,
		Code:          ev.Code,
		Repeat:        ev.Repeat,
		Shift:         ev.Shift,
		Ctrl:          ev.Ctrl,
		Alt:           ev.Alt,
		Meta:          ev.Meta,
		Modifiers:     ev.Modifiers,
		Text:          ev.Text,
	}
	if !ev.Relative {
		if ev.NX != nil && ev.NY != nil && isFinite(*ev.NX) && isFinite(*ev.NY) {
			nx, ny := clampFloat64(*ev.NX, 0, 1), clampFloat64(*ev.NY, 0, 1)
			out.NX, out.NY = &nx, &ny
		} else if x, y, ok := v2wire.ResolvePoint(nil, nil, ev.X, ev.Y, fallbackMetrics); ok {
			out.X, out.Y = &x, &y
		}
	}
	if ev.FromNX != nil && ev.FromNY != nil && isFinite(*ev.FromNX) && isFinite(*ev.FromNY) {
		nx, ny := clampFloat64(*ev.FromNX, 0, 1), clampFloat64(*ev.FromNY, 0, 1)
		out.FromNX, out.FromNY = &nx, &ny
	} else if fx, fy, ok := v2wire.ResolvePoint(nil, nil, ev.FromX, ev.FromY, fallbackMetrics); ok {
		out.FromX, out.FromY = &fx, &fy
	}
	if ev.ToNX != nil && ev.ToNY != nil && isFinite(*ev.ToNX) && isFinite(*ev.ToNY) {
		nx, ny := clampFloat64(*ev.ToNX, 0, 1), clampFloat64(*ev.ToNY, 0, 1)
		out.ToNX, out.ToNY = &nx, &ny
	} else if tx, ty, ok := v2wire.ResolvePoint(nil, nil, ev.ToX, ev.ToY, fallbackMetrics); ok {
		out.ToX, out.ToY = &tx, &ty
	}
	return out
}

func resolveUnifiedInputNormalizedCoords(ev desktop.UnifiedInput, m V2DisplayMetrics) desktop.UnifiedInput {
	if ev.Relative {
		return ev
	}
	if ev.X == nil && ev.NX != nil && ev.NY != nil {
		if x, y, ok := v2wire.ResolvePoint(ev.NX, ev.NY, nil, nil, m); ok {
			ev.X, ev.Y = &x, &y
		}
	}
	if ev.FromX == nil && ev.FromNX != nil && ev.FromNY != nil {
		if fx, fy, ok := v2wire.ResolvePoint(ev.FromNX, ev.FromNY, nil, nil, m); ok {
			ev.FromX, ev.FromY = &fx, &fy
		}
	}
	if ev.ToX == nil && ev.ToNX != nil && ev.ToNY != nil {
		if tx, ty, ok := v2wire.ResolvePoint(ev.ToNX, ev.ToNY, nil, nil, m); ok {
			ev.ToX, ev.ToY = &tx, &ty
		}
	}
	return ev
}
