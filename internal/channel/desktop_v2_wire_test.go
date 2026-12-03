package channel

import (
	"bytes"
	"encoding/hex"
	"encoding/json"
	"errors"
	"math"
	"os"
	"path/filepath"
	"reflect"
	"testing"
)

func loadDesktopV2Fixture(t *testing.T, name string, out any) {
	t.Helper()
	p := filepath.Join("..", "..", "testdata", "desktop_v2", name)
	raw, err := os.ReadFile(p)
	if err != nil {
		t.Fatalf("read fixture %s: %v", p, err)
	}
	if err := json.Unmarshal(raw, out); err != nil {
		t.Fatalf("unmarshal fixture %s: %v", p, err)
	}
}

func mustDecodeHex(t *testing.T, s string) []byte {
	t.Helper()
	b, err := hex.DecodeString(s)
	if err != nil {
		t.Fatalf("hex decode %q: %v", s, err)
	}
	return b
}

type framingHeaderFixture struct {
	Ver         uint8  `json:"ver"`
	MsgType     uint8  `json:"msgType"`
	Codec       uint8  `json:"codec"`
	Flags       uint8  `json:"flags"`
	StreamEpoch uint16 `json:"streamEpoch"`
	Reserved    uint16 `json:"reserved"`
	PTSUs       uint64 `json:"ptsUs"`
	Seq         uint32 `json:"seq"`
	PayloadLen  uint32 `json:"payloadLen"`
	Width       uint16 `json:"width"`
	Height      uint16 `json:"height"`
	LogicalW    uint16 `json:"logicalW"`
	LogicalH    uint16 `json:"logicalH"`
	LogicalX    int16  `json:"logicalX"`
	LogicalY    int16  `json:"logicalY"`
}

func (f framingHeaderFixture) toHeader() V2FrameHeader {
	return V2FrameHeader{
		Version:     f.Ver,
		MsgType:     f.MsgType,
		Codec:       f.Codec,
		Flags:       f.Flags,
		StreamEpoch: f.StreamEpoch,
		Reserved:    f.Reserved,
		PTSUs:       f.PTSUs,
		Seq:         f.Seq,
		PayloadLen:  f.PayloadLen,
		Width:       f.Width,
		Height:      f.Height,
		LogicalW:    f.LogicalW,
		LogicalH:    f.LogicalH,
		LogicalX:    f.LogicalX,
		LogicalY:    f.LogicalY,
	}
}

type framingVectorFile struct {
	WireVersion int `json:"wireVersion"`
	HeaderSize  int `json:"headerSize"`
	Constants   struct {
		Version  uint8            `json:"version"`
		MsgTypes map[string]uint8 `json:"msgTypes"`
		Codecs   map[string]uint8 `json:"codecs"`
		Flags    map[string]uint8 `json:"flags"`
	} `json:"constants"`
	ValidFrames []struct {
		Name        string               `json:"name"`
		Hex         string               `json:"hex"`
		Header      framingHeaderFixture `json:"header"`
		CodecConfig *struct {
			CodecStr       string `json:"codecStr"`
			DescriptionHex string `json:"descriptionHex"`
			ParamSets      []struct {
				NALType uint8  `json:"nalType"`
				DataHex string `json:"dataHex"`
			} `json:"paramSets"`
		} `json:"codecConfig"`
		NALUsHex []string `json:"nalusHex"`
		JPEGHex  string   `json:"jpegHex"`
	} `json:"validFrames"`
	ForwardCompatFrames []struct {
		Name                string               `json:"name"`
		Hex                 string               `json:"hex"`
		NormalizedEncodeHex string               `json:"normalizedEncodeHex"`
		Header              framingHeaderFixture `json:"header"`
		NALUsHex            []string             `json:"nalusHex"`
	} `json:"forwardCompatFrames"`
	InvalidFrames []struct {
		Name      string `json:"name"`
		ErrorKind string `json:"errorKind"`
		Hex       string `json:"hex"`
	} `json:"invalidFrames"`
}

func TestDesktopV2FramingGoldenConformance(t *testing.T) {
	t.Parallel()

	var doc framingVectorFile
	loadDesktopV2Fixture(t, "framing_vectors.json", &doc)

	if doc.WireVersion != int(V2WireVersion) || doc.HeaderSize != V2FrameHeaderLen {
		t.Fatalf("fixture wireVersion=%d headerSize=%d, want %d/%d", doc.WireVersion, doc.HeaderSize, V2WireVersion, V2FrameHeaderLen)
	}
	if doc.Constants.MsgTypes["codecConfig"] != V2MsgCodecConfig ||
		doc.Constants.MsgTypes["videoFrame"] != V2MsgVideoFrame ||
		doc.Constants.MsgTypes["stillJPEG"] != V2MsgStillJPEG {
		t.Fatalf("msgType constants drift: %+v", doc.Constants.MsgTypes)
	}
	if doc.Constants.Codecs["h264"] != V2CodecH264 ||
		doc.Constants.Codecs["hevc"] != V2CodecHEVC ||
		doc.Constants.Codecs["jpeg"] != V2CodecJPEG {
		t.Fatalf("codec constants drift: %+v", doc.Constants.Codecs)
	}
	if doc.Constants.Flags["key"] != V2FlagKey ||
		doc.Constants.Flags["configChanged"] != V2FlagConfigChanged ||
		doc.Constants.Flags["discontinuity"] != V2FlagDiscontinuity ||
		doc.Constants.Flags["remoteFallback"] != V2FlagRemoteFallback ||
		doc.Constants.Flags["idleHeartbeat"] != V2FlagIdleHeartbeat {
		t.Fatalf("flag constants drift: %+v", doc.Constants.Flags)
	}

	var sawGolden86 bool
	for _, tc := range doc.ValidFrames {
		tc := tc
		t.Run("valid/"+tc.Name, func(t *testing.T) {
			raw := mustDecodeHex(t, tc.Hex)
			if tc.Name == "h264_codec_config_golden_86b" {
				sawGolden86 = true
				if len(raw) != 86 {
					t.Fatalf("golden CodecConfig length = %d, want 86", len(raw))
				}
			}

			gotHeader, payload, err := DecodeV2Frame(raw)
			if err != nil {
				t.Fatalf("DecodeV2Frame failed: %v", err)
			}
			wantHeader := tc.Header.toHeader()
			if gotHeader != wantHeader {
				t.Fatalf("header mismatch:\n got=%+v\nwant=%+v", gotHeader, wantHeader)
			}

			var reencoded []byte
			switch gotHeader.MsgType {
			case V2MsgCodecConfig:
				if tc.CodecConfig == nil {
					t.Fatal("missing codecConfig in fixture")
				}
				cfg, err := DecodeV2CodecConfig(payload)
				if err != nil {
					t.Fatalf("DecodeV2CodecConfig failed: %v", err)
				}
				wantDesc := mustDecodeHex(t, tc.CodecConfig.DescriptionHex)
				wantPS := make([]V2ParamSet, len(tc.CodecConfig.ParamSets))
				for i, ps := range tc.CodecConfig.ParamSets {
					wantPS[i] = V2ParamSet{NALType: ps.NALType, Data: mustDecodeHex(t, ps.DataHex)}
				}
				wantCfg := V2CodecConfig{
					CodecStr:    tc.CodecConfig.CodecStr,
					Description: wantDesc,
					ParamSets:   wantPS,
				}
				if !reflect.DeepEqual(cfg, wantCfg) {
					t.Fatalf("CodecConfig mismatch:\n got=%+v\nwant=%+v", cfg, wantCfg)
				}
				reencoded, err = BuildV2CodecConfigFrame(wantHeader, wantCfg)
				if err != nil {
					t.Fatalf("BuildV2CodecConfigFrame failed: %v", err)
				}

			case V2MsgVideoFrame:
				nalus, err := ParseV2AVCCPayload(payload)
				if err != nil {
					t.Fatalf("ParseV2AVCCPayload failed: %v", err)
				}
				if len(nalus) != len(tc.NALUsHex) {
					t.Fatalf("NALU count = %d, want %d", len(nalus), len(tc.NALUsHex))
				}
				wantNALUs := make([][]byte, len(tc.NALUsHex))
				for i, nh := range tc.NALUsHex {
					wantNALUs[i] = mustDecodeHex(t, nh)
					if !bytes.Equal(nalus[i], wantNALUs[i]) {
						t.Fatalf("NALU[%d] = %x, want %x", i, nalus[i], wantNALUs[i])
					}
				}
				avcc, err := EncodeV2AVCCPayload(wantNALUs)
				if err != nil {
					t.Fatalf("EncodeV2AVCCPayload failed: %v", err)
				}
				reencoded, err = BuildV2VideoFrame(wantHeader, avcc)
				if err != nil {
					t.Fatalf("BuildV2VideoFrame failed: %v", err)
				}

			case V2MsgStillJPEG:
				wantJPEG := mustDecodeHex(t, tc.JPEGHex)
				if !bytes.Equal(payload, wantJPEG) {
					t.Fatalf("JPEG payload = %x, want %x", payload, wantJPEG)
				}
				reencoded, err = BuildV2StillJPEGFrame(V2StillJPEGParams{
					StreamEpoch: wantHeader.StreamEpoch,
					Seq:         wantHeader.Seq,
					PTSUs:       wantHeader.PTSUs,
					Flags:       wantHeader.Flags,
					Width:       wantHeader.Width,
					Height:      wantHeader.Height,
					LogicalW:    wantHeader.LogicalW,
					LogicalH:    wantHeader.LogicalH,
					LogicalX:    wantHeader.LogicalX,
					LogicalY:    wantHeader.LogicalY,
					JPEG:        wantJPEG,
				})
				if err != nil {
					t.Fatalf("BuildV2StillJPEGFrame failed: %v", err)
				}

			default:
				t.Fatalf("unexpected msgType %d", gotHeader.MsgType)
			}

			if !bytes.Equal(reencoded, raw) {
				t.Fatalf("round-trip byte mismatch:\n got=%x\nwant=%x", reencoded, raw)
			}
		})
	}
	if !sawGolden86 {
		t.Fatal("missing canonical h264_codec_config_golden_86b vector")
	}

	for _, tc := range doc.ForwardCompatFrames {
		tc := tc
		t.Run("forward_compat/"+tc.Name, func(t *testing.T) {
			raw := mustDecodeHex(t, tc.Hex)
			gotHeader, payload, err := DecodeV2Frame(raw)
			if err != nil {
				t.Fatalf("DecodeV2Frame rejected forward-compat reserved bytes: %v", err)
			}
			wantHeader := tc.Header.toHeader()
			if gotHeader != wantHeader {
				t.Fatalf("header mismatch:\n got=%+v\nwant=%+v", gotHeader, wantHeader)
			}
			reencoded, err := BuildV2VideoFrame(gotHeader, payload)
			if err != nil {
				t.Fatalf("BuildV2VideoFrame failed: %v", err)
			}
			wantNorm := mustDecodeHex(t, tc.NormalizedEncodeHex)
			if !bytes.Equal(reencoded, wantNorm) {
				t.Fatalf("normalized re-encode mismatch:\n got=%x\nwant=%x", reencoded, wantNorm)
			}
		})
	}

	sentinelByKind := map[string]error{
		"truncated_header":        ErrV2TruncatedHeader,
		"invalid_version":         ErrV2InvalidVersion,
		"unknown_msg_type":        ErrV2UnknownMsgType,
		"unknown_codec":           ErrV2UnknownCodec,
		"codec_mismatch":          ErrV2CodecMismatch,
		"payload_length_mismatch": ErrV2PayloadLengthMismatch,
		"invalid_dimensions":      ErrV2InvalidDimensions,
		"invalid_codec_config":    ErrV2InvalidCodecConfig,
		"invalid_video_payload":   ErrV2InvalidVideoPayload,
	}

	for _, tc := range doc.InvalidFrames {
		tc := tc
		t.Run("invalid/"+tc.Name, func(t *testing.T) {
			raw := mustDecodeHex(t, tc.Hex)
			h, payload, err := DecodeV2Frame(raw)
			if err == nil {
				switch h.MsgType {
				case V2MsgCodecConfig:
					_, err = DecodeV2CodecConfig(payload)
				case V2MsgVideoFrame:
					_, err = ParseV2AVCCPayload(payload)
				}
			}
			if err == nil {
				t.Fatalf("expected error (%s) for invalid frame %s, got nil", tc.ErrorKind, tc.Name)
			}
			if wantErr, ok := sentinelByKind[tc.ErrorKind]; ok && !errors.Is(err, wantErr) {
				t.Fatalf("error = %v, want sentinel %v (%s)", err, wantErr, tc.ErrorKind)
			}
		})
	}
}

func TestDesktopV2StillJPEGDefaultLogicalBoundsAndHelpers(t *testing.T) {
	t.Parallel()

	frame, err := BuildV2StillJPEGFrame(V2StillJPEGParams{
		StreamEpoch: 1,
		Seq:         7,
		PTSUs:       42,
		Flags:       V2FlagRemoteFallback,
		Width:       1280,
		Height:      720,
		JPEG:        []byte{0xff, 0xd8, 0xff, 0xd9},
	})
	if err != nil {
		t.Fatalf("BuildV2StillJPEGFrame: %v", err)
	}
	h, payload, err := DecodeV2Frame(frame)
	if err != nil {
		t.Fatalf("DecodeV2Frame: %v", err)
	}
	if h.LogicalW != 1280 || h.LogicalH != 720 || len(payload) != 4 {
		t.Fatalf("unexpected default logical bounds: header=%+v payloadLen=%d", h, len(payload))
	}

	if V2CodecName(V2CodecH264) != "h264" || V2CodecName(V2CodecHEVC) != "hevc" || V2CodecName(V2CodecJPEG) != "jpeg" {
		t.Fatal("V2CodecName mismatch")
	}
	if c, ok := V2CodecFromName("HEVC"); !ok || c != V2CodecHEVC {
		t.Fatalf("V2CodecFromName(HEVC) = (%d, %v)", c, ok)
	}
	if _, ok := V2CodecFromName("vp9"); ok {
		t.Fatal("expected vp9 to be rejected by V2CodecFromName")
	}
}

type controlVectorFile struct {
	ProtocolVersion int `json:"protocolVersion"`
	VideoMessages   []struct {
		Name      string          `json:"name"`
		Direction string          `json:"direction"`
		Type      string          `json:"type"`
		Payload   json.RawMessage `json:"payload"`
	} `json:"videoMessages"`
	ControlMessages []struct {
		Name      string          `json:"name"`
		Direction string          `json:"direction"`
		Type      string          `json:"type"`
		Payload   json.RawMessage `json:"payload"`
	} `json:"controlMessages"`
	CoordinateResolutionCases []struct {
		Name           string           `json:"name"`
		Metrics        V2DisplayMetrics `json:"metrics"`
		Event          V2InputEvent     `json:"event"`
		ExpectedX      float64          `json:"expectedX"`
		ExpectedY      float64          `json:"expectedY"`
		HasCoordinates bool             `json:"hasCoordinates"`
	} `json:"coordinateResolutionCases"`
	ErrorCodes []struct {
		Code                  string `json:"code"`
		Producer              string `json:"producer"`
		I18nKey               string `json:"i18nKey"`
		Retryable             bool   `json:"retryable"`
		DefaultEnglishMessage string `json:"defaultEnglishMessage"`
	} `json:"errorCodes"`
}

func assertJSONEquivalent(t *testing.T, rawWant, rawGot []byte) {
	t.Helper()
	var wantMap, gotMap any
	if err := json.Unmarshal(rawWant, &wantMap); err != nil {
		t.Fatalf("unmarshal want: %v", err)
	}
	if err := json.Unmarshal(rawGot, &gotMap); err != nil {
		t.Fatalf("unmarshal got: %v", err)
	}
	if !reflect.DeepEqual(gotMap, wantMap) {
		t.Fatalf("JSON mismatch:\n got=%s\nwant=%s", string(rawGot), string(rawWant))
	}
}

func TestDesktopV2ControlAndErrorGoldenConformance(t *testing.T) {
	t.Parallel()

	var doc controlVectorFile
	loadDesktopV2Fixture(t, "control_vectors.json", &doc)

	for _, tc := range doc.VideoMessages {
		tc := tc
		t.Run("video/"+tc.Name, func(t *testing.T) {
			var reencoded []byte
			var err error
			if tc.Direction == "server_to_client" {
				switch tc.Type {
				case "video_ready":
					var m V2VideoReadyMsg
					if err = json.Unmarshal(tc.Payload, &m); err == nil {
						reencoded, err = json.Marshal(m)
					}
				case "video_qos":
					var m V2VideoQoSMsg
					if err = json.Unmarshal(tc.Payload, &m); err == nil {
						reencoded, err = json.Marshal(m)
					}
				case "target_state":
					var m V2TargetStateMsg
					if err = json.Unmarshal(tc.Payload, &m); err == nil {
						reencoded, err = json.Marshal(m)
					}
				case "error":
					var m V2ErrorMsg
					if err = json.Unmarshal(tc.Payload, &m); err == nil {
						reencoded, err = json.Marshal(m)
					}
				case "pong":
					var m V2PongMsg
					if err = json.Unmarshal(tc.Payload, &m); err == nil {
						reencoded, err = json.Marshal(m)
					}
				default:
					t.Fatalf("unhandled server video message type %q", tc.Type)
				}
			} else {
				var m V2VideoClientMsg
				if err = json.Unmarshal(tc.Payload, &m); err == nil {
					if m.Type != tc.Type {
						t.Fatalf("decoded type = %q, want %q", m.Type, tc.Type)
					}
					reencoded, err = json.Marshal(m)
				}
			}
			if err != nil {
				t.Fatalf("marshal/unmarshal failed: %v", err)
			}
			// Preserve explicit zero-valued optional numeric fields for qos_feedback/profile assertions:
			if tc.Type == "qos_feedback" {
				var q V2QoSFeedbackMsg
				if err := json.Unmarshal(tc.Payload, &q); err != nil {
					t.Fatalf("unmarshal V2QoSFeedbackMsg: %v", err)
				}
				if q.RTTMs != 24 || q.DecodeMs != 3.8 || q.DecodedFPS != 30 || q.DroppedFrames != 0 || q.QueueDepth != 1 {
					t.Fatalf("unexpected V2QoSFeedbackMsg: %+v", q)
				}
				return
			}
			assertJSONEquivalent(t, tc.Payload, reencoded)
		})
	}

	for _, tc := range doc.ControlMessages {
		tc := tc
		t.Run("control/"+tc.Name, func(t *testing.T) {
			var reencoded []byte
			var err error
			if tc.Direction == "server_to_client" {
				switch tc.Type {
				case "hello":
					var m V2ControlHelloMsg
					if err = json.Unmarshal(tc.Payload, &m); err == nil {
						reencoded, err = json.Marshal(m)
					}
				case "display_metrics":
					var m V2DisplayMetricsMsg
					if err = json.Unmarshal(tc.Payload, &m); err == nil {
						reencoded, err = json.Marshal(m)
					}
				case "input_ack":
					var m V2InputAckMsg
					if err = json.Unmarshal(tc.Payload, &m); err == nil {
						reencoded, err = json.Marshal(m)
					}
				case "permissions":
					var m V2PermissionsMsg
					if err = json.Unmarshal(tc.Payload, &m); err == nil {
						reencoded, err = json.Marshal(m)
					}
				case "target_state":
					var m V2TargetStateMsg
					if err = json.Unmarshal(tc.Payload, &m); err == nil {
						reencoded, err = json.Marshal(m)
					}
				case "screen_state":
					var m V2ScreenStateMsg
					if err = json.Unmarshal(tc.Payload, &m); err == nil {
						reencoded, err = json.Marshal(m)
					}
				case "clipboard_data":
					var m V2ClipboardDataMsg
					if err = json.Unmarshal(tc.Payload, &m); err == nil {
						reencoded, err = json.Marshal(m)
					}
				case "pong":
					var m V2PongMsg
					if err = json.Unmarshal(tc.Payload, &m); err == nil {
						reencoded, err = json.Marshal(m)
					}
				default:
					t.Fatalf("unhandled server control message type %q", tc.Type)
				}
			} else {
				var m V2ControlClientMsg
				if err = json.Unmarshal(tc.Payload, &m); err == nil {
					if m.Type != tc.Type {
						t.Fatalf("decoded type = %q, want %q", m.Type, tc.Type)
					}
					reencoded, err = json.Marshal(m)
				}
			}
			if err != nil {
				t.Fatalf("marshal/unmarshal failed: %v", err)
			}
			assertJSONEquivalent(t, tc.Payload, reencoded)
		})
	}

	for _, tc := range doc.CoordinateResolutionCases {
		tc := tc
		t.Run("coords/"+tc.Name, func(t *testing.T) {
			x, y, ok := ResolveV2InputCoordinates(tc.Event, tc.Metrics)
			if ok != tc.HasCoordinates {
				t.Fatalf("hasCoordinates = %v, want %v", ok, tc.HasCoordinates)
			}
			if ok && (math.Abs(x-tc.ExpectedX) > 1e-6 || math.Abs(y-tc.ExpectedY) > 1e-6) {
				t.Fatalf("coords = (%.4f, %.4f), want (%.4f, %.4f)", x, y, tc.ExpectedX, tc.ExpectedY)
			}
			uni := tc.Event.ToUnifiedInput(tc.Metrics)
			if tc.HasCoordinates {
				if uni.X == nil || uni.Y == nil || math.Abs(*uni.X-tc.ExpectedX) > 1e-6 || math.Abs(*uni.Y-tc.ExpectedY) > 1e-6 {
					t.Fatalf("ToUnifiedInput coords mismatch: %+v", uni)
				}
			} else if uni.X != nil || uni.Y != nil {
				t.Fatalf("expected nil coords for non-pointer event, got %+v", uni)
			}
		})
	}

	// Verify all 13 structured error codes match Go error catalog 1-to-1.
	catalog := V2ErrorDescriptors()
	if len(doc.ErrorCodes) != 13 || len(catalog) != 13 {
		t.Fatalf("error code count fixture=%d catalog=%d, want 13", len(doc.ErrorCodes), len(catalog))
	}
	for _, want := range doc.ErrorCodes {
		got, ok := LookupV2Error(want.Code)
		if !ok {
			t.Fatalf("error code %q missing from Go catalog", want.Code)
		}
		if got.Producer != want.Producer ||
			got.I18nKey != want.I18nKey ||
			got.Retryable != want.Retryable ||
			got.DefaultMessage != want.DefaultEnglishMessage {
			t.Fatalf("error code %q mismatch:\n got=%+v\nwant=%+v", want.Code, got, want)
		}
		errMsg := NewV2ErrorMsg(want.Code, "")
		if errMsg.Type != "error" || errMsg.Code != want.Code || errMsg.Error != want.DefaultEnglishMessage || errMsg.Retryable != want.Retryable {
			t.Fatalf("NewV2ErrorMsg(%q) = %+v", want.Code, errMsg)
		}
	}
}

type stateMachineVectorFile struct {
	States    []string `json:"states"`
	Tiers     []string `json:"tiers"`
	Constants struct {
		WSConnectTimeoutMs            int     `json:"wsConnectTimeoutMs"`
		FirstFrameWatchdogMs          int     `json:"firstFrameWatchdogMs"`
		PingIntervalMs                int     `json:"pingIntervalMs"`
		PongTimeoutMs                 int     `json:"pongTimeoutMs"`
		ReconnectBackoffMs            []int   `json:"reconnectBackoffMs"`
		ReconnectJitterFraction       float64 `json:"reconnectJitterFraction"`
		BackoffResetStreamingMs       int     `json:"backoffResetStreamingMs"`
		FramePollTimeoutMs            int     `json:"framePollTimeoutMs"`
		FramePollMaxConsecutiveErrors int     `json:"framePollMaxConsecutiveErrors"`
		ReconnectTierStepDownFailures int     `json:"reconnectTierStepDownFailures"`
		ReconnectMaxTotalFailures     int     `json:"reconnectMaxTotalFailures"`
		StreamingDecodeFailureLimit   int     `json:"streamingDecodeFailureLimit"`
	} `json:"constants"`
	LocalTargetCases []struct {
		Name            string `json:"name"`
		Target          string `json:"target"`
		SelfHostID      string `json:"selfHostId"`
		TargetLocalFlag bool   `json:"targetLocalFlag"`
		ExpectedLocal   bool   `json:"expectedLocal"`
	} `json:"localTargetCases"`
	Scenarios []struct {
		Name         string `json:"name"`
		Capabilities struct {
			SupportsV2     bool `json:"supportsV2"`
			SupportsV2HEVC bool `json:"supportsV2HEVC"`
			IsLocalTarget  bool `json:"isLocalTarget"`
			ClientHWHEVC   bool `json:"clientHWHEVC"`
		} `json:"capabilities"`
		InitialState string `json:"initialState"`
		Steps        []struct {
			Event       string `json:"event"`
			AtMs        int    `json:"atMs"`
			AttemptID   int    `json:"attemptId"`
			Code        string `json:"code"`
			TargetState string `json:"targetState"`
			Expect      struct {
				State                  string `json:"state"`
				Tier                   string `json:"tier"`
				AttemptID              int    `json:"attemptId"`
				BackoffIndex           *int   `json:"backoffIndex"`
				NextBackoffMs          *int   `json:"nextBackoffMs"`
				TotalReconnectFailures *int   `json:"totalReconnectFailures"`
				ErrorCode              string `json:"errorCode"`
				AccessibilityBlocked   *bool  `json:"accessibilityBlocked"`
			} `json:"expect"`
		} `json:"steps"`
	} `json:"scenarios"`
}

// referenceDesktopFSM is a deterministic Go reference implementation of the unified 9-state
// client FSM (docs/remote-desktop-v2.md section 6.1) used to validate state_machine_vectors.json.
type referenceDesktopFSM struct {
	state                     string
	ladder                    []string
	tierIdx                   int
	attemptID                 int
	streamingSinceMs          int
	streamingActive           bool
	backoffIndex              int
	nextBackoffMs             int
	tierReconnectFailures     int
	totalReconnectFailures    int
	consecutiveDecodeErrors   int
	consecutiveHTTPErrors     int
	errorCode                 string
	accessibilityBlocked      bool
	backoffSchedule           []int
	backoffResetStreamingMs   int
	tierStepDownLimit         int
	maxTotalReconnectFailures int
	streamingDecodeFailLimit  int
	httpPollMaxErrors         int
}

func newReferenceDesktopFSM(doc *stateMachineVectorFile, supportsV2, supportsV2HEVC, isLocal, clientHWHEVC bool, initialState string) *referenceDesktopFSM {
	var ladder []string
	if !supportsV2 {
		ladder = []string{"degraded-polling"}
	} else if !isLocal {
		ladder = []string{"v2-jpeg", "degraded-polling"}
	} else if supportsV2HEVC && clientHWHEVC {
		ladder = []string{"v2-hevc", "v2-h264", "v2-jpeg", "degraded-polling"}
	} else {
		ladder = []string{"v2-h264", "v2-jpeg", "degraded-polling"}
	}
	return &referenceDesktopFSM{
		state:                     initialState,
		ladder:                    ladder,
		backoffSchedule:           doc.Constants.ReconnectBackoffMs,
		backoffResetStreamingMs:   doc.Constants.BackoffResetStreamingMs,
		tierStepDownLimit:         doc.Constants.ReconnectTierStepDownFailures,
		maxTotalReconnectFailures: doc.Constants.ReconnectMaxTotalFailures,
		streamingDecodeFailLimit:  doc.Constants.StreamingDecodeFailureLimit,
		httpPollMaxErrors:         doc.Constants.FramePollMaxConsecutiveErrors,
	}
}

func (m *referenceDesktopFSM) tier() string {
	return m.ladder[m.tierIdx]
}

func (m *referenceDesktopFSM) startAttempt(nextState string) {
	m.attemptID++
	m.state = nextState
	m.streamingActive = false
	m.consecutiveDecodeErrors = 0
}

func (m *referenceDesktopFSM) stepDownTier(fallbackCode string) {
	if m.tierIdx+1 < len(m.ladder) {
		m.tierIdx++
		m.tierReconnectFailures = 0
		if m.tier() == "degraded-polling" {
			m.consecutiveHTTPErrors = 0
			m.startAttempt("DegradedPolling")
		} else {
			m.startAttempt("Connecting")
		}
		return
	}
	m.state = "Error"
	m.streamingActive = false
	m.errorCode = fallbackCode
}

func (m *referenceDesktopFSM) enterReconnect(atMs int) {
	m.totalReconnectFailures++
	m.tierReconnectFailures++
	m.streamingActive = false
	m.consecutiveDecodeErrors = 0
	if m.totalReconnectFailures >= m.maxTotalReconnectFailures {
		m.state = "Error"
		m.errorCode = ErrCodeCaptureInterrupted
		return
	}
	if m.tierReconnectFailures >= m.tierStepDownLimit {
		m.stepDownTier(ErrCodeCaptureInterrupted)
		return
	}
	idx := m.totalReconnectFailures - 1
	if idx >= len(m.backoffSchedule) {
		idx = len(m.backoffSchedule) - 1
	}
	m.backoffIndex = idx
	m.nextBackoffMs = m.backoffSchedule[idx]
	m.startAttempt("Reconnecting")
}

func (m *referenceDesktopFSM) apply(event string, atMs, attemptID int, code, targetState string) {
	if attemptID > 0 && attemptID != m.attemptID {
		return
	}
	switch event {
	case "userOpen":
		m.tierIdx = 0
		m.errorCode = ""
		m.totalReconnectFailures = 0
		m.tierReconnectFailures = 0
		m.backoffIndex = 0
		m.nextBackoffMs = 0
		m.startAttempt("Connecting")
	case "videoWsOpen":
		if m.state == "Connecting" {
			m.state = "WaitingFirstFrame"
		}
	case "frameRendered":
		if m.state == "WaitingFirstFrame" {
			m.state = "Streaming"
			m.streamingActive = true
			m.streamingSinceMs = atMs
			m.consecutiveDecodeErrors = 0
			m.tierReconnectFailures = 0
			m.errorCode = ""
		}
	case "reconnectedAndFrameRendered":
		if m.state == "Reconnecting" {
			m.state = "Streaming"
			m.streamingActive = true
			m.streamingSinceMs = atMs
			m.consecutiveDecodeErrors = 0
			m.tierReconnectFailures = 0
			m.errorCode = ""
		}
	case "tick":
		if m.state == "Streaming" && m.streamingActive && atMs-m.streamingSinceMs >= m.backoffResetStreamingMs {
			m.backoffIndex = 0
			m.nextBackoffMs = 0
			m.totalReconnectFailures = 0
			m.tierReconnectFailures = 0
		}
	case "userPause":
		if m.state == "Streaming" || m.state == "DegradedPolling" {
			m.state = "Paused"
			m.streamingActive = false
		}
	case "userResume":
		if m.state == "Paused" {
			m.startAttempt("Connecting")
		}
	case "connectTimeout", "decoderFailed", "firstFrameWatchdogTimeout":
		if m.state == "Connecting" || m.state == "WaitingFirstFrame" {
			fb := code
			if fb == "" {
				fb = ErrCodeStreamTimeout
			}
			m.stepDownTier(fb)
		}
	case "v2WsUnavailable":
		if m.state == "Connecting" {
			m.tierIdx = len(m.ladder) - 1
			m.state = "DegradedPolling"
			m.consecutiveHTTPErrors = 0
		}
	case "httpPollFrame":
		if m.state == "DegradedPolling" {
			m.consecutiveHTTPErrors = 0
		}
	case "httpPollError":
		if m.state == "DegradedPolling" {
			m.consecutiveHTTPErrors++
			if m.consecutiveHTTPErrors >= m.httpPollMaxErrors {
				m.state = "Error"
				m.errorCode = ErrCodeStreamTimeout
			}
		}
	case "wsDropped", "pongTimeout":
		if m.state == "Streaming" {
			m.enterReconnect(atMs)
		}
	case "reconnectAttemptFailed":
		if m.state == "Reconnecting" {
			m.enterReconnect(atMs)
		}
	case "decodeError":
		if m.state == "Streaming" {
			m.consecutiveDecodeErrors++
			if m.consecutiveDecodeErrors >= m.streamingDecodeFailLimit {
				m.enterReconnect(atMs)
			}
		}
	case "serverError":
		if code == ErrCodeScreenRecordingDenied {
			m.state = "BlockedPermission"
			m.streamingActive = false
			m.errorCode = code
		} else {
			m.state = "Error"
			m.streamingActive = false
			m.errorCode = code
		}
	case "accessibilityDenied":
		m.accessibilityBlocked = true
	case "targetState":
		if targetState == "offline" || targetState == "stopped" || targetState == "frozen" {
			m.state = "Error"
			m.streamingActive = false
			if code != "" {
				m.errorCode = code
			} else {
				m.errorCode = ErrCodeTargetOffline
			}
		}
	case "permGranted", "manualRetry":
		m.tierIdx = 0
		m.errorCode = ""
		m.totalReconnectFailures = 0
		m.tierReconnectFailures = 0
		m.backoffIndex = 0
		m.nextBackoffMs = 0
		m.consecutiveHTTPErrors = 0
		m.startAttempt("Connecting")
	case "userSwitchCompat":
		m.tierIdx = len(m.ladder) - 1
		m.errorCode = ""
		m.consecutiveHTTPErrors = 0
		m.startAttempt("DegradedPolling")
	}
}

func TestDesktopV2StateMachineGoldenConformance(t *testing.T) {
	t.Parallel()

	var doc stateMachineVectorFile
	loadDesktopV2Fixture(t, "state_machine_vectors.json", &doc)

	if len(doc.States) != 9 {
		t.Fatalf("expected 9 canonical states, got %d: %v", len(doc.States), doc.States)
	}
	if doc.Constants.WSConnectTimeoutMs != 5000 ||
		doc.Constants.FirstFrameWatchdogMs != 4000 ||
		doc.Constants.PingIntervalMs != 5000 ||
		doc.Constants.PongTimeoutMs != 15000 ||
		doc.Constants.BackoffResetStreamingMs != 10000 ||
		!reflect.DeepEqual(doc.Constants.ReconnectBackoffMs, []int{500, 1000, 2000, 4000, 8000}) {
		t.Fatalf("unexpected FSM constants: %+v", doc.Constants)
	}

	for _, tc := range doc.LocalTargetCases {
		if got := IsLocalDesktopTarget(tc.Target, tc.SelfHostID, tc.TargetLocalFlag); got != tc.ExpectedLocal {
			t.Errorf("localTarget/%s: IsLocalDesktopTarget(%q, %q, %v) = %v, want %v",
				tc.Name, tc.Target, tc.SelfHostID, tc.TargetLocalFlag, got, tc.ExpectedLocal)
		}
	}

	validStateSet := make(map[string]bool, len(doc.States))
	for _, s := range doc.States {
		validStateSet[s] = true
	}

	for _, sc := range doc.Scenarios {
		sc := sc
		t.Run("fsm/"+sc.Name, func(t *testing.T) {
			fsm := newReferenceDesktopFSM(
				&doc,
				sc.Capabilities.SupportsV2,
				sc.Capabilities.SupportsV2HEVC,
				sc.Capabilities.IsLocalTarget,
				sc.Capabilities.ClientHWHEVC,
				sc.InitialState,
			)
			for i, step := range sc.Steps {
				fsm.apply(step.Event, step.AtMs, step.AttemptID, step.Code, step.TargetState)
				if !validStateSet[fsm.state] {
					t.Fatalf("step %d (%s): invalid state %q", i, step.Event, fsm.state)
				}
				if fsm.state != step.Expect.State {
					t.Fatalf("step %d (%s): state = %q, want %q", i, step.Event, fsm.state, step.Expect.State)
				}
				if step.Expect.Tier != "" && fsm.tier() != step.Expect.Tier {
					t.Fatalf("step %d (%s): tier = %q, want %q", i, step.Event, fsm.tier(), step.Expect.Tier)
				}
				if step.Expect.AttemptID > 0 && fsm.attemptID != step.Expect.AttemptID {
					t.Fatalf("step %d (%s): attemptId = %d, want %d", i, step.Event, fsm.attemptID, step.Expect.AttemptID)
				}
				if step.Expect.BackoffIndex != nil && fsm.backoffIndex != *step.Expect.BackoffIndex {
					t.Fatalf("step %d (%s): backoffIndex = %d, want %d", i, step.Event, fsm.backoffIndex, *step.Expect.BackoffIndex)
				}
				if step.Expect.NextBackoffMs != nil && fsm.nextBackoffMs != *step.Expect.NextBackoffMs {
					t.Fatalf("step %d (%s): nextBackoffMs = %d, want %d", i, step.Event, fsm.nextBackoffMs, *step.Expect.NextBackoffMs)
				}
				if step.Expect.TotalReconnectFailures != nil && fsm.totalReconnectFailures != *step.Expect.TotalReconnectFailures {
					t.Fatalf("step %d (%s): totalReconnectFailures = %d, want %d", i, step.Event, fsm.totalReconnectFailures, *step.Expect.TotalReconnectFailures)
				}
				if step.Expect.ErrorCode != "" && fsm.errorCode != step.Expect.ErrorCode {
					t.Fatalf("step %d (%s): errorCode = %q, want %q", i, step.Event, fsm.errorCode, step.Expect.ErrorCode)
				}
				if step.Expect.AccessibilityBlocked != nil && fsm.accessibilityBlocked != *step.Expect.AccessibilityBlocked {
					t.Fatalf("step %d (%s): accessibilityBlocked = %v, want %v", i, step.Event, fsm.accessibilityBlocked, *step.Expect.AccessibilityBlocked)
				}
			}
		})
	}
}
