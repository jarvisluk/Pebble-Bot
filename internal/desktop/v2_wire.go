package desktop

import (
	"encoding/binary"
	"errors"
	"fmt"
	"math"
)

const V2WireVersion uint8 = 0x02
const V2FrameHeaderLen = 36
const V2MsgCodecConfig, V2MsgVideoFrame, V2MsgStillJPEG uint8 = 0x01, 0x02, 0x03

func clampV2Uint16(v int) uint16 {
	if v <= 0 {
		return 0
	}
	if v > math.MaxUint16 {
		return math.MaxUint16
	}
	return uint16(v)
}
func clampV2Int16(v int) int16 {
	if v < math.MinInt16 {
		return math.MinInt16
	}
	if v > math.MaxInt16 {
		return math.MaxInt16
	}
	return int16(v)
}
func CodecWireName(codec uint8) string {
	switch codec {
	case CodecWireH264:
		return "h264"
	case CodecWireHEVC:
		return "hevc"
	case CodecWireJPEG:
		return "jpeg"
	default:
		return ""
	}
}
func EncodeVideoPacketV2Wire(pkt VideoPacketV2, wireEpoch uint16, fallbackMeta H264Meta) ([]byte, error) {
	w, h := pkt.Width, pkt.Height
	zzIf(w == 0, func() { w = clampV2Uint16(fallbackMeta.Width) })
	zzIf(h == 0, func() { h = clampV2Uint16(fallbackMeta.Height) })
	zzIf(w == 0, func() { w = 1280 })
	zzIf(h == 0, func() { h = 720 })
	lw, lh, lx, ly := pkt.LogicalW, pkt.LogicalH, pkt.LogicalX, pkt.LogicalY
	if lw == 0 && fallbackMeta.LogicalWidth > 0 {
		lw = clampV2Uint16(int(math.Round(fallbackMeta.LogicalWidth)))
		lx = clampV2Int16(int(math.Round(fallbackMeta.LogicalX)))
	}
	if lh == 0 && fallbackMeta.LogicalHeight > 0 {
		lh = clampV2Uint16(int(math.Round(fallbackMeta.LogicalHeight)))
		ly = clampV2Int16(int(math.Round(fallbackMeta.LogicalY)))
	}
	zzIf(lw == 0, func() { lw = w })
	zzIf(lh == 0, func() { lh = h })
	msgType, flags := pkt.MsgType, pkt.Flags
	var payload []byte
	switch pkt.Kind {
	case PacketCodecConfig:
		msgType = V2MsgCodecConfig
		flags |= FlagConfigIncluded
		if pkt.Config != nil {
			cfg := *pkt.Config
			zzIf(cfg.CodecString == "", func() { cfg.CodecString = zzPick(pkt.Codec == CodecWireHEVC, "hvc1.1.6.L120.90", "avc1.640028") })
			payload = cfg.EncodePayload()
		} else {
			payload = pkt.Payload
		}
	case PacketVideoFrame:
		msgType, payload = V2MsgVideoFrame, pkt.Payload
		if len(payload) == 0 {
			return nil, errors.New("empty video frame payload")
		}
	case PacketStillJPEG:
		msgType, payload = V2MsgStillJPEG, pkt.Payload
	default:
		payload = pkt.Payload
	}
	if uint64(len(payload)) > math.MaxUint32 {
		return nil, fmt.Errorf("video packet payload too large: %d", len(payload))
	}
	buf := make([]byte, V2FrameHeaderLen+len(payload))
	buf[0], buf[1], buf[2], buf[3] = V2WireVersion, msgType, pkt.Codec, flags
	binary.BigEndian.PutUint16(buf[4:6], wireEpoch)
	binary.BigEndian.PutUint16(buf[6:8], 0)
	binary.BigEndian.PutUint64(buf[8:16], pkt.PTSUs)
	binary.BigEndian.PutUint32(buf[16:20], pkt.Seq)
	binary.BigEndian.PutUint32(buf[20:24], uint32(len(payload)))
	binary.BigEndian.PutUint16(buf[24:26], w)
	binary.BigEndian.PutUint16(buf[26:28], h)
	binary.BigEndian.PutUint16(buf[28:30], lw)
	binary.BigEndian.PutUint16(buf[30:32], lh)
	binary.BigEndian.PutUint16(buf[32:34], uint16(lx))
	binary.BigEndian.PutUint16(buf[34:36], uint16(ly))
	copy(buf[V2FrameHeaderLen:], payload)
	return buf, nil
}
