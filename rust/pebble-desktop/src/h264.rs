use serde::{Deserialize, Serialize};
use std::fmt;

pub const V2_WIRE_VERSION: u8 = 0x02;
pub const V2_FRAME_HEADER_LEN: usize = 36;

pub const V2_MSG_CODEC_CONFIG: u8 = 0x01;
pub const V2_MSG_VIDEO_FRAME: u8 = 0x02;
pub const V2_MSG_STILL_JPEG: u8 = 0x03;

pub const CODEC_WIRE_H264: u8 = 0x01;
pub const CODEC_WIRE_HEVC: u8 = 0x02;
pub const CODEC_WIRE_JPEG: u8 = 0x03;

pub const FLAG_IDR: u8 = 0x01;
pub const FLAG_CONFIG_INCLUDED: u8 = 0x02;
pub const FLAG_DISCONTINUITY: u8 = 0x04;
pub const FLAG_REMOTE_JPEG: u8 = 0x08;
pub const FLAG_IDLE_HEARTBEAT: u8 = 0x10;

#[derive(Debug, Clone, Copy, PartialEq, Eq, Serialize, Deserialize)]
#[serde(rename_all = "snake_case")]
pub enum NaluType {
    NonIdr,
    Idr,
    Sei,
    Sps,
    Pps,
    Aud,
    Other(u8),
}

impl NaluType {
    pub fn from_raw(raw: u8) -> Self {
        match raw & 0x1F {
            1 => NaluType::NonIdr,
            5 => NaluType::Idr,
            6 => NaluType::Sei,
            7 => NaluType::Sps,
            8 => NaluType::Pps,
            9 => NaluType::Aud,
            v => NaluType::Other(v),
        }
    }

    pub fn raw_id(self) -> u8 {
        match self {
            NaluType::NonIdr => 1,
            NaluType::Idr => 5,
            NaluType::Sei => 6,
            NaluType::Sps => 7,
            NaluType::Pps => 8,
            NaluType::Aud => 9,
            NaluType::Other(v) => v,
        }
    }

    pub fn is_vcl(self) -> bool {
        matches!(self, NaluType::NonIdr | NaluType::Idr)
    }

    pub fn is_keyframe(self) -> bool {
        matches!(self, NaluType::Idr)
    }
}

#[derive(Debug, Clone, PartialEq, Eq)]
pub struct Nalu {
    pub nal_type: NaluType,
    pub raw_type: u8,
    pub start_code_len: usize,
    pub data: Vec<u8>,
}

#[derive(Debug, Clone, PartialEq, Eq)]
pub enum H264Error {
    EmptyInput,
    InvalidMtu(String),
    InvalidConfig(String),
    InvalidWirePacket(String),
}

impl fmt::Display for H264Error {
    fn fmt(&self, f: &mut fmt::Formatter<'_>) -> fmt::Result {
        match self {
            H264Error::EmptyInput => write!(f, "empty H.264 input"),
            H264Error::InvalidMtu(m) => write!(f, "invalid MTU: {m}"),
            H264Error::InvalidConfig(m) => write!(f, "invalid codec config: {m}"),
            H264Error::InvalidWirePacket(m) => write!(f, "invalid v2 wire packet: {m}"),
        }
    }
}

impl std::error::Error for H264Error {}

/// Finds the next Annex-B start code (`0x000001` or `0x00000001`) at or after `from`.
/// Matches `findStartCode` in `internal/desktop/h264.go`.
pub fn find_start_code(data: &[u8], from: usize) -> Option<(usize, usize)> {
    let len = data.len();
    if len.saturating_sub(from) < 3 {
        return None;
    }
    let mut i = from;
    while i + 2 < len {
        if data[i] == 0 && data[i + 1] == 0 {
            if data[i + 2] == 1 {
                return Some((i, 3));
            }
            if i + 3 < len && data[i + 2] == 0 && data[i + 3] == 1 {
                return Some((i, 4));
            }
        }
        i += 1;
    }
    None
}

pub fn strip_leading_start_code(nal: &[u8]) -> &[u8] {
    if nal.len() >= 4 && nal[0] == 0 && nal[1] == 0 && nal[2] == 0 && nal[3] == 1 {
        &nal[4..]
    } else if nal.len() >= 3 && nal[0] == 0 && nal[1] == 0 && nal[2] == 1 {
        &nal[3..]
    } else {
        nal
    }
}

/// Splits an H.264 Annex-B byte stream into classified NAL units.
pub fn split_annex_b(bitstream: &[u8]) -> Vec<Nalu> {
    let mut out = Vec::new();
    let mut offset = 0;

    while let Some((sc1, sc1_len)) = find_start_code(bitstream, offset) {
        let start = sc1 + sc1_len;
        let next = find_start_code(bitstream, start);
        let end = match next {
            Some((sc2, _)) => sc2,
            None => bitstream.len(),
        };
        if start < end {
            let payload = &bitstream[start..end];
            let raw_type = payload[0] & 0x1F;
            out.push(Nalu {
                nal_type: NaluType::from_raw(raw_type),
                raw_type,
                start_code_len: sc1_len,
                data: payload.to_vec(),
            });
        }
        match next {
            Some((sc2, _)) => offset = sc2,
            None => break,
        }
    }

    out
}

/// Builds an ISO/IEC 14496-15 `avcC` configuration record and RFC 6381 codec string
/// matching `BuildAVCCConfig` in `internal/desktop/h264.go`.
pub fn build_avcc_config(sps: &[u8], pps: &[u8]) -> Result<(Vec<u8>, String), H264Error> {
    let sps = strip_leading_start_code(sps);
    let pps = strip_leading_start_code(pps);
    if sps.len() < 4 {
        return Err(H264Error::InvalidConfig("h264 SPS too short".into()));
    }
    if pps.is_empty() {
        return Err(H264Error::InvalidConfig("h264 PPS is empty".into()));
    }
    if sps.len() > u16::MAX as usize || pps.len() > u16::MAX as usize {
        return Err(H264Error::InvalidConfig(
            "h264 parameter set exceeds uint16 length".into(),
        ));
    }
    let profile_idc = sps[1];
    let profile_compat = sps[2];
    let level_idc = sps[3];
    let codec_str = format!("avc1.{profile_idc:02X}{profile_compat:02X}{level_idc:02X}");

    let mut avcc = Vec::with_capacity(11 + sps.len() + pps.len());
    avcc.extend_from_slice(&[
        0x01,
        profile_idc,
        profile_compat,
        level_idc,
        0xFF,
        0xE1,
        (sps.len() >> 8) as u8,
        sps.len() as u8,
    ]);
    avcc.extend_from_slice(sps);
    avcc.extend_from_slice(&[0x01, (pps.len() >> 8) as u8, pps.len() as u8]);
    avcc.extend_from_slice(pps);
    Ok((avcc, codec_str))
}

/// Encodes `CodecConfigV2` payload matching `CodecConfigV2.EncodePayload()` in `internal/desktop/stream_hub.go`.
pub fn encode_codec_config_v2_payload(
    codec_string: &str,
    description: &[u8],
    param_sets: &[&[u8]],
) -> Vec<u8> {
    let codec_bytes = &codec_string.as_bytes()[..codec_string.len().min(255)];
    let desc = &description[..description.len().min(u16::MAX as usize)];

    let mut items: Vec<(u8, &[u8])> = Vec::with_capacity(param_sets.len());
    for raw in param_sets {
        let ps = strip_leading_start_code(raw);
        if ps.is_empty() || ps.len() > u16::MAX as usize {
            continue;
        }
        let nt = ps[0] & 0x1F;
        items.push((nt, ps));
        if items.len() == 255 {
            break;
        }
    }

    let mut size = 1 + codec_bytes.len() + 2 + desc.len() + 1;
    for (_, data) in &items {
        size += 3 + data.len();
    }

    let mut buf = Vec::with_capacity(size);
    buf.push(codec_bytes.len() as u8);
    buf.extend_from_slice(codec_bytes);
    buf.extend_from_slice(&(desc.len() as u16).to_be_bytes());
    buf.extend_from_slice(desc);
    buf.push(items.len() as u8);
    for (nt, data) in items {
        buf.push(nt);
        buf.extend_from_slice(&(data.len() as u16).to_be_bytes());
        buf.extend_from_slice(data);
    }
    buf
}

#[derive(Debug, Clone, PartialEq, Eq, Serialize, Deserialize)]
pub struct V2WireHeader {
    pub version: u8,
    pub msg_type: u8,
    pub codec: u8,
    pub flags: u8,
    pub epoch: u16,
    pub reserved: u16,
    pub pts_us: u64,
    pub seq: u32,
    pub payload_len: u32,
    pub width: u16,
    pub height: u16,
    pub logical_w: u16,
    pub logical_h: u16,
    pub logical_x: i16,
    pub logical_y: i16,
}

#[derive(Debug, Clone, Copy, PartialEq, Eq, Serialize, Deserialize)]
pub struct FrameMeta {
    pub epoch: u16,
    pub base_seq: u32,
    pub pts_us: u64,
    pub width: u16,
    pub height: u16,
    pub logical_w: u16,
    pub logical_h: u16,
    pub logical_x: i16,
    pub logical_y: i16,
}

impl Default for FrameMeta {
    fn default() -> Self {
        Self {
            epoch: 1,
            base_seq: 1,
            pts_us: 0,
            width: 1280,
            height: 720,
            logical_w: 1280,
            logical_h: 720,
            logical_x: 0,
            logical_y: 0,
        }
    }
}

/// Encodes a Desktop v2 wire packet with exact 36-byte big-endian header parity
/// matching `EncodeVideoPacketV2Wire` in `internal/desktop/v2_wire.go`.
pub fn encode_v2_wire_packet(
    msg_type: u8,
    codec: u8,
    flags: u8,
    epoch: u16,
    seq: u32,
    pts_us: u64,
    width: u16,
    height: u16,
    logical_w: u16,
    logical_h: u16,
    logical_x: i16,
    logical_y: i16,
    payload: &[u8],
) -> Result<Vec<u8>, H264Error> {
    if msg_type == V2_MSG_VIDEO_FRAME && payload.is_empty() {
        return Err(H264Error::InvalidWirePacket(
            "empty video frame payload".into(),
        ));
    }
    if payload.len() > u32::MAX as usize {
        return Err(H264Error::InvalidWirePacket(format!(
            "video packet payload too large: {}",
            payload.len()
        )));
    }
    let w = if width == 0 { 1280 } else { width };
    let h = if height == 0 { 720 } else { height };
    let lw = if logical_w == 0 { w } else { logical_w };
    let lh = if logical_h == 0 { h } else { logical_h };
    let final_flags = if msg_type == V2_MSG_CODEC_CONFIG {
        flags | FLAG_CONFIG_INCLUDED
    } else {
        flags
    };

    let mut buf = Vec::with_capacity(V2_FRAME_HEADER_LEN + payload.len());
    buf.push(V2_WIRE_VERSION);
    buf.push(msg_type);
    buf.push(codec);
    buf.push(final_flags);
    buf.extend_from_slice(&epoch.to_be_bytes());
    buf.extend_from_slice(&0u16.to_be_bytes());
    buf.extend_from_slice(&pts_us.to_be_bytes());
    buf.extend_from_slice(&seq.to_be_bytes());
    buf.extend_from_slice(&(payload.len() as u32).to_be_bytes());
    buf.extend_from_slice(&w.to_be_bytes());
    buf.extend_from_slice(&h.to_be_bytes());
    buf.extend_from_slice(&lw.to_be_bytes());
    buf.extend_from_slice(&lh.to_be_bytes());
    buf.extend_from_slice(&(logical_x as u16).to_be_bytes());
    buf.extend_from_slice(&(logical_y as u16).to_be_bytes());
    buf.extend_from_slice(payload);
    Ok(buf)
}

/// Decodes a Desktop v2 wire packet header and payload slice.
pub fn decode_v2_wire_packet(raw: &[u8]) -> Result<(V2WireHeader, &[u8]), H264Error> {
    if raw.len() < V2_FRAME_HEADER_LEN {
        return Err(H264Error::InvalidWirePacket(format!(
            "packet shorter than {V2_FRAME_HEADER_LEN}-byte header: {}",
            raw.len()
        )));
    }
    let version = raw[0];
    if version != V2_WIRE_VERSION {
        return Err(H264Error::InvalidWirePacket(format!(
            "unsupported v2 wire version: 0x{version:02x}"
        )));
    }
    let payload_len = u32::from_be_bytes([raw[20], raw[21], raw[22], raw[23]]);
    if raw.len() - V2_FRAME_HEADER_LEN != payload_len as usize {
        return Err(H264Error::InvalidWirePacket(format!(
            "payload length mismatch: header={payload_len}, actual={}",
            raw.len() - V2_FRAME_HEADER_LEN
        )));
    }
    let header = V2WireHeader {
        version,
        msg_type: raw[1],
        codec: raw[2],
        flags: raw[3],
        epoch: u16::from_be_bytes([raw[4], raw[5]]),
        reserved: u16::from_be_bytes([raw[6], raw[7]]),
        pts_us: u64::from_be_bytes([
            raw[8], raw[9], raw[10], raw[11], raw[12], raw[13], raw[14], raw[15],
        ]),
        seq: u32::from_be_bytes([raw[16], raw[17], raw[18], raw[19]]),
        payload_len,
        width: u16::from_be_bytes([raw[24], raw[25]]),
        height: u16::from_be_bytes([raw[26], raw[27]]),
        logical_w: u16::from_be_bytes([raw[28], raw[29]]),
        logical_h: u16::from_be_bytes([raw[30], raw[31]]),
        logical_x: i16::from_be_bytes([raw[32], raw[33]]),
        logical_y: i16::from_be_bytes([raw[34], raw[35]]),
    };
    Ok((header, &raw[V2_FRAME_HEADER_LEN..]))
}

#[derive(Debug, Clone, PartialEq, Eq, Serialize, Deserialize)]
pub struct NaluSummary {
    pub nal_type: NaluType,
    pub raw_type: u8,
    pub start_code_len: usize,
    pub size: usize,
}

#[derive(Debug, Clone, PartialEq, Eq)]
pub struct FragmentedV2Packet {
    pub seq: u32,
    pub msg_type: u8,
    pub codec: u8,
    pub flags: u8,
    pub nal_type: u8,
    pub is_keyframe: bool,
    pub fragment_index: usize,
    pub fragment_count: usize,
    pub payload_len: usize,
    pub wire_bytes: Vec<u8>,
}

#[derive(Debug, Clone, PartialEq, Eq)]
pub struct FragmentationOutput {
    pub nalus: Vec<NaluSummary>,
    pub codec_string: Option<String>,
    pub packets: Vec<FragmentedV2Packet>,
}

/// Splits an Annex-B H.264 bitstream into NALUs, optionally builds a `V2MsgCodecConfig`
/// packet from SPS+PPS, and fragments each video NALU into MTU-bounded Desktop v2 wire packets.
pub fn fragment_annex_b_to_v2(
    bitstream: &[u8],
    meta: FrameMeta,
    mtu: usize,
    emit_config: bool,
) -> Result<FragmentationOutput, H264Error> {
    if bitstream.is_empty() {
        return Err(H264Error::EmptyInput);
    }
    let max_payload = if mtu == 0 {
        usize::MAX
    } else if mtu <= V2_FRAME_HEADER_LEN {
        return Err(H264Error::InvalidMtu(format!(
            "mtu ({mtu}) must exceed v2 header size ({V2_FRAME_HEADER_LEN})"
        )));
    } else {
        mtu - V2_FRAME_HEADER_LEN
    };

    let nalus = split_annex_b(bitstream);
    if nalus.is_empty() {
        return Err(H264Error::EmptyInput);
    }

    let summaries: Vec<NaluSummary> = nalus
        .iter()
        .map(|n| NaluSummary {
            nal_type: n.nal_type,
            raw_type: n.raw_type,
            start_code_len: n.start_code_len,
            size: n.data.len(),
        })
        .collect();

    let sps = nalus.iter().find(|n| n.nal_type == NaluType::Sps);
    let pps = nalus.iter().find(|n| n.nal_type == NaluType::Pps);

    let mut packets = Vec::new();
    let mut next_seq = meta.base_seq;
    let mut codec_string = None;

    if let (Some(sps_nal), Some(pps_nal)) = (sps, pps) {
        if emit_config {
            let (avcc, cs) = build_avcc_config(&sps_nal.data, &pps_nal.data)?;
            codec_string = Some(cs.clone());
            let cfg_payload = encode_codec_config_v2_payload(
                &cs,
                &avcc,
                &[sps_nal.data.as_slice(), pps_nal.data.as_slice()],
            );
            let wire = encode_v2_wire_packet(
                V2_MSG_CODEC_CONFIG,
                CODEC_WIRE_H264,
                FLAG_CONFIG_INCLUDED,
                meta.epoch,
                next_seq,
                meta.pts_us,
                meta.width,
                meta.height,
                meta.logical_w,
                meta.logical_h,
                meta.logical_x,
                meta.logical_y,
                &cfg_payload,
            )?;
            packets.push(FragmentedV2Packet {
                seq: next_seq,
                msg_type: V2_MSG_CODEC_CONFIG,
                codec: CODEC_WIRE_H264,
                flags: FLAG_CONFIG_INCLUDED,
                nal_type: NaluType::Sps.raw_id(),
                is_keyframe: false,
                fragment_index: 0,
                fragment_count: 1,
                payload_len: cfg_payload.len(),
                wire_bytes: wire,
            });
            next_seq = next_seq.wrapping_add(1);
        } else if let Ok((_, cs)) = build_avcc_config(&sps_nal.data, &pps_nal.data) {
            codec_string = Some(cs);
        }
    }

    for nal in &nalus {
        if matches!(nal.nal_type, NaluType::Sps | NaluType::Pps | NaluType::Aud) {
            continue;
        }
        let is_key = nal.nal_type.is_keyframe();
        let flags = if is_key { FLAG_IDR } else { 0 };
        let chunks: Vec<&[u8]> = if nal.data.len() <= max_payload {
            vec![nal.data.as_slice()]
        } else {
            nal.data.chunks(max_payload).collect()
        };
        let frag_count = chunks.len();
        for (frag_idx, chunk) in chunks.into_iter().enumerate() {
            let wire = encode_v2_wire_packet(
                V2_MSG_VIDEO_FRAME,
                CODEC_WIRE_H264,
                flags,
                meta.epoch,
                next_seq,
                meta.pts_us,
                meta.width,
                meta.height,
                meta.logical_w,
                meta.logical_h,
                meta.logical_x,
                meta.logical_y,
                chunk,
            )?;
            packets.push(FragmentedV2Packet {
                seq: next_seq,
                msg_type: V2_MSG_VIDEO_FRAME,
                codec: CODEC_WIRE_H264,
                flags,
                nal_type: nal.raw_type,
                is_keyframe: is_key,
                fragment_index: frag_idx,
                fragment_count: frag_count,
                payload_len: chunk.len(),
                wire_bytes: wire,
            });
            next_seq = next_seq.wrapping_add(1);
        }
    }

    Ok(FragmentationOutput {
        nalus: summaries,
        codec_string,
        packets,
    })
}

#[cfg(test)]
mod tests {
    use super::*;

    fn sample_stream() -> Vec<u8> {
        let mut s = Vec::new();
        // 4-byte start code + SPS (type 7)
        s.extend_from_slice(&[0x00, 0x00, 0x00, 0x01, 0x67, 0x64, 0x00, 0x28, 0xAC]);
        // 4-byte start code + PPS (type 8)
        s.extend_from_slice(&[0x00, 0x00, 0x00, 0x01, 0x68, 0xCE, 0x38, 0x80]);
        // 4-byte start code + IDR (type 5), 100 bytes
        s.extend_from_slice(&[0x00, 0x00, 0x00, 0x01, 0x65]);
        s.extend((0u8..99u8).map(|i| i.wrapping_mul(3).wrapping_add(1)));
        // 3-byte start code + non-IDR (type 1), 20 bytes
        s.extend_from_slice(&[0x00, 0x00, 0x01, 0x41]);
        s.extend((0u8..19u8).map(|i| i.wrapping_add(0x10)));
        s
    }

    #[test]
    fn splits_3_and_4_byte_start_codes_and_classifies_nalus() {
        let stream = sample_stream();
        let nalus = split_annex_b(&stream);
        assert_eq!(nalus.len(), 4);
        assert_eq!(nalus[0].nal_type, NaluType::Sps);
        assert_eq!(nalus[0].start_code_len, 4);
        assert_eq!(nalus[1].nal_type, NaluType::Pps);
        assert_eq!(nalus[1].start_code_len, 4);
        assert_eq!(nalus[2].nal_type, NaluType::Idr);
        assert_eq!(nalus[2].data.len(), 100);
        assert_eq!(nalus[3].nal_type, NaluType::NonIdr);
        assert_eq!(nalus[3].start_code_len, 3);
        assert_eq!(nalus[3].data.len(), 20);
    }

    #[test]
    fn avcc_config_and_codec_config_payload_match_go_vector() {
        let sps = [0x67u8, 0x64, 0x00, 0x28, 0xAC];
        let pps = [0x68u8, 0xCE, 0x38, 0x80];
        let (avcc, codec_str) = build_avcc_config(&sps, &pps).unwrap();
        assert_eq!(codec_str, "avc1.640028");
        let payload = encode_codec_config_v2_payload(&codec_str, &avcc, &[&sps, &pps]);
        let hex: String = payload.iter().map(|b| format!("{b:02x}")).collect();
        // Exact vector from internal/desktop/h264_test.go line 115!
        let want = "0b617663312e363430303238\
                    001401640028ffe1000567640028ac01000468ce3880\
                    02\
                    07000567640028ac\
                    08000468ce3880";
        assert_eq!(hex, want);
    }

    #[test]
    fn mtu_fragmentation_and_wire_roundtrip() {
        let stream = sample_stream();
        let meta = FrameMeta {
            epoch: 7,
            base_seq: 100,
            pts_us: 1_700_000_000_123_456,
            width: 1920,
            height: 1080,
            logical_w: 1440,
            logical_h: 900,
            logical_x: -10,
            logical_y: 25,
        };
        // MTU = 76 => max payload = 40 bytes => 100-byte IDR splits into 3 fragments (40, 40, 20)
        let out = fragment_annex_b_to_v2(&stream, meta, 76, true).unwrap();
        assert_eq!(out.codec_string.as_deref(), Some("avc1.640028"));
        // 1 config packet + 3 IDR fragments + 1 non-IDR packet = 5 packets
        assert_eq!(out.packets.len(), 5);

        assert_eq!(out.packets[0].msg_type, V2_MSG_CODEC_CONFIG);
        assert_eq!(out.packets[0].flags, FLAG_CONFIG_INCLUDED);
        assert_eq!(out.packets[0].seq, 100);

        let mut reassembled_idr = Vec::new();
        for (i, pkt) in out.packets[1..4].iter().enumerate() {
            assert!(pkt.wire_bytes.len() <= 76);
            assert_eq!(pkt.msg_type, V2_MSG_VIDEO_FRAME);
            assert_eq!(pkt.flags, FLAG_IDR);
            assert_eq!(pkt.fragment_index, i);
            assert_eq!(pkt.fragment_count, 3);
            let (hdr, payload) = decode_v2_wire_packet(&pkt.wire_bytes).unwrap();
            assert_eq!(hdr.version, V2_WIRE_VERSION);
            assert_eq!(hdr.epoch, 7);
            assert_eq!(hdr.seq, 101 + i as u32);
            assert_eq!(hdr.pts_us, 1_700_000_000_123_456);
            assert_eq!(hdr.width, 1920);
            assert_eq!(hdr.height, 1080);
            assert_eq!(hdr.logical_w, 1440);
            assert_eq!(hdr.logical_h, 900);
            assert_eq!(hdr.logical_x, -10);
            assert_eq!(hdr.logical_y, 25);
            reassembled_idr.extend_from_slice(payload);
        }
        assert_eq!(reassembled_idr.len(), 100);
        assert_eq!(reassembled_idr[0], 0x65);

        // Non-IDR packet
        let non_idr = &out.packets[4];
        assert_eq!(non_idr.flags, 0);
        assert_eq!(non_idr.seq, 104);
        let (_, non_idr_payload) = decode_v2_wire_packet(&non_idr.wire_bytes).unwrap();
        assert_eq!(non_idr_payload.len(), 20);
        assert_eq!(non_idr_payload[0], 0x41);
    }

    #[test]
    fn find_start_code_and_decode_are_overflow_safe() {
        let data = [0x00u8, 0x00, 0x00, 0x01, 0x65];
        assert_eq!(find_start_code(&data, usize::MAX), None);
        assert_eq!(find_start_code(&data, usize::MAX - 1), None);

        let mut bad_pkt = vec![0u8; V2_FRAME_HEADER_LEN];
        bad_pkt[0] = V2_WIRE_VERSION;
        bad_pkt[20..24].copy_from_slice(&u32::MAX.to_be_bytes());
        assert!(matches!(
            decode_v2_wire_packet(&bad_pkt),
            Err(H264Error::InvalidWirePacket(_))
        ));
    }

    #[test]
    fn emit_config_propagates_invalid_sps_error() {
        // Truncated SPS (only 2 bytes) + valid PPS + IDR
        let mut s = Vec::new();
        s.extend_from_slice(&[0x00, 0x00, 0x00, 0x01, 0x67, 0x64]);
        s.extend_from_slice(&[0x00, 0x00, 0x00, 0x01, 0x68, 0xCE, 0x38, 0x80]);
        s.extend_from_slice(&[0x00, 0x00, 0x00, 0x01, 0x65, 0x88, 0x84]);
        let err = fragment_annex_b_to_v2(&s, FrameMeta::default(), 1200, true).unwrap_err();
        assert!(matches!(err, H264Error::InvalidConfig(_)));
    }
}
