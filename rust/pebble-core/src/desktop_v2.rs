//! Wire-exact Desktop v2 binary frame encoder/decoder, NALU fragment reassembler,
//! HID input datagram codec, and PLI keyframe-request codec.
//!
//! Binary layout matches `internal/desktop/v2_wire.go`, `internal/desktop/stream_hub.go`,
//! and `apps/apple/Pebble/DesktopV2Protocol.swift`.

use serde::{Deserialize, Serialize};
use std::collections::BTreeMap;
use std::fmt;

pub const V2_WIRE_VERSION: u8 = 0x02;
pub const V2_FRAME_HEADER_LEN: usize = 36;
pub const V2_FRAGMENT_HEADER_LEN: usize = 12;

/// Hard safety caps for `NaluReassembler` to prevent OOM DoS from untrusted datagrams.
pub const MAX_FRAGMENTS_PER_FRAME: u16 = 2048;
pub const MAX_FRAME_BYTES: usize = 4 * 1024 * 1024;
pub const MAX_TOTAL_BUFFERED_BYTES: usize = 16 * 1024 * 1024;

/// Desktop v2 message types.
#[derive(Debug, Clone, Copy, PartialEq, Eq, Serialize, Deserialize)]
#[serde(rename_all = "snake_case")]
#[repr(u8)]
pub enum DesktopV2MsgType {
    CodecConfig = 0x01,
    VideoFrame = 0x02,
    StillJpeg = 0x03,
    Fragment = 0x04,
    HidInput = 0x10,
    Pli = 0x11,
}

impl DesktopV2MsgType {
    pub fn from_wire(raw: u8) -> Result<Self, DesktopV2Error> {
        match raw {
            0x01 => Ok(Self::CodecConfig),
            0x02 => Ok(Self::VideoFrame),
            0x03 => Ok(Self::StillJpeg),
            0x04 => Ok(Self::Fragment),
            0x10 => Ok(Self::HidInput),
            0x11 => Ok(Self::Pli),
            other => Err(DesktopV2Error::UnknownMsgType(other)),
        }
    }
}

/// Desktop v2 video codec identifier.
#[derive(Debug, Clone, Copy, PartialEq, Eq, Serialize, Deserialize)]
#[serde(rename_all = "lowercase")]
#[repr(u8)]
pub enum DesktopV2Codec {
    H264 = 0x01,
    Hevc = 0x02,
    Jpeg = 0x03,
}

impl DesktopV2Codec {
    pub fn from_wire(raw: u8) -> Result<Self, DesktopV2Error> {
        match raw {
            0x01 => Ok(Self::H264),
            0x02 => Ok(Self::Hevc),
            0x03 => Ok(Self::Jpeg),
            other => Err(DesktopV2Error::UnknownCodec(other)),
        }
    }

    pub fn wire_name(self) -> &'static str {
        match self {
            Self::H264 => "h264",
            Self::Hevc => "hevc",
            Self::Jpeg => "jpeg",
        }
    }

    pub fn display_label(self) -> &'static str {
        match self {
            Self::H264 => "H.264",
            Self::Hevc => "HEVC",
            Self::Jpeg => "JPEG",
        }
    }
}

/// Bitfield flags matching `FlagIDR`, `FlagConfigIncluded`, `FlagDiscontinuity`,
/// `FlagRemoteJPEG`, `FlagIdleHeartbeat`.
#[derive(Debug, Clone, Copy, PartialEq, Eq, Default, Serialize, Deserialize)]
pub struct DesktopV2Flags(pub u8);

impl DesktopV2Flags {
    pub const KEY: Self = Self(0x01);
    pub const CONFIG_CHANGED: Self = Self(0x02);
    pub const DISCONTINUITY: Self = Self(0x04);
    pub const REMOTE_FALLBACK: Self = Self(0x08);
    pub const IDLE_HEARTBEAT: Self = Self(0x10);

    pub const fn contains(self, other: Self) -> bool {
        (self.0 & other.0) == other.0
    }

    pub const fn union(self, other: Self) -> Self {
        Self(self.0 | other.0)
    }
}

/// Errors produced while parsing or encoding Desktop v2 packets.
#[derive(Debug, Clone, PartialEq, Eq)]
pub enum DesktopV2Error {
    TruncatedHeader { actual: usize },
    UnsupportedVersion(u8),
    UnknownMsgType(u8),
    UnknownCodec(u8),
    CodecMismatch { msg_type: DesktopV2MsgType, codec: DesktopV2Codec },
    InvalidDimensions,
    LengthMismatch { expected: usize, actual: usize },
    TruncatedCodecConfig,
    InvalidCodecString,
    TrailingCodecConfigBytes { remaining: usize },
    InvalidFragmentHeader,
    FragmentLimitExceeded { count: u16, max: u16 },
    BufferLimitExceeded { bytes: usize, max: usize },
    InvalidMtu(usize),
    InvalidHidDatagram,
    InvalidPliDatagram,
}

impl fmt::Display for DesktopV2Error {
    fn fmt(&self, f: &mut fmt::Formatter<'_>) -> fmt::Result {
        match self {
            Self::TruncatedHeader { actual } => {
                write!(f, "truncated header: got {actual} bytes, need {V2_FRAME_HEADER_LEN}")
            }
            Self::UnsupportedVersion(v) => write!(f, "unsupported wire version: 0x{v:02x}"),
            Self::UnknownMsgType(t) => write!(f, "unknown message type: 0x{t:02x}"),
            Self::UnknownCodec(c) => write!(f, "unknown codec: 0x{c:02x}"),
            Self::CodecMismatch { msg_type, codec } => {
                write!(f, "codec {codec:?} invalid for message type {msg_type:?}")
            }
            Self::InvalidDimensions => write!(f, "width and height must be non-zero"),
            Self::LengthMismatch { expected, actual } => {
                write!(f, "packet length mismatch: expected {expected}, got {actual}")
            }
            Self::TruncatedCodecConfig => write!(f, "truncated codec config payload"),
            Self::InvalidCodecString => write!(f, "invalid UTF-8 codec string"),
            Self::TrailingCodecConfigBytes { remaining } => {
                write!(f, "trailing codec config bytes: {remaining}")
            }
            Self::InvalidFragmentHeader => write!(f, "invalid fragment datagram header"),
            Self::FragmentLimitExceeded { count, max } => {
                write!(f, "fragment count {count} exceeds maximum {max}")
            }
            Self::BufferLimitExceeded { bytes, max } => {
                write!(f, "buffered frame size {bytes} exceeds maximum {max}")
            }
            Self::InvalidMtu(mtu) => write!(f, "invalid datagram MTU: {mtu}"),
            Self::InvalidHidDatagram => write!(f, "invalid HID input datagram"),
            Self::InvalidPliDatagram => write!(f, "invalid PLI datagram"),
        }
    }
}

impl std::error::Error for DesktopV2Error {}

/// 36-byte big-endian Desktop v2 frame header.
#[derive(Debug, Clone, Copy, PartialEq, Eq, Serialize, Deserialize)]
#[serde(rename_all = "camelCase")]
pub struct DesktopV2FrameHeader {
    pub ver: u8,
    pub msg_type: DesktopV2MsgType,
    pub codec: DesktopV2Codec,
    pub flags: DesktopV2Flags,
    pub stream_epoch: u16,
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

impl DesktopV2FrameHeader {
    pub fn parse(data: &[u8]) -> Result<Self, DesktopV2Error> {
        if data.len() < V2_FRAME_HEADER_LEN {
            return Err(DesktopV2Error::TruncatedHeader { actual: data.len() });
        }
        let ver = data[0];
        if ver != V2_WIRE_VERSION {
            return Err(DesktopV2Error::UnsupportedVersion(ver));
        }
        let msg_type = DesktopV2MsgType::from_wire(data[1])?;
        let codec = DesktopV2Codec::from_wire(data[2])?;
        match msg_type {
            DesktopV2MsgType::CodecConfig | DesktopV2MsgType::VideoFrame => {
                if !matches!(codec, DesktopV2Codec::H264 | DesktopV2Codec::Hevc) {
                    return Err(DesktopV2Error::CodecMismatch { msg_type, codec });
                }
            }
            DesktopV2MsgType::StillJpeg => {
                if codec != DesktopV2Codec::Jpeg {
                    return Err(DesktopV2Error::CodecMismatch { msg_type, codec });
                }
            }
            _ => return Err(DesktopV2Error::UnknownMsgType(data[1])),
        }
        let flags = DesktopV2Flags(data[3]);
        let stream_epoch = u16::from_be_bytes([data[4], data[5]]);
        let reserved = u16::from_be_bytes([data[6], data[7]]);
        let pts_us = u64::from_be_bytes(data[8..16].try_into().unwrap());
        let seq = u32::from_be_bytes(data[16..20].try_into().unwrap());
        let payload_len = u32::from_be_bytes(data[20..24].try_into().unwrap());
        let width = u16::from_be_bytes([data[24], data[25]]);
        let height = u16::from_be_bytes([data[26], data[27]]);
        if width == 0 || height == 0 {
            return Err(DesktopV2Error::InvalidDimensions);
        }
        let logical_w = u16::from_be_bytes([data[28], data[29]]);
        let logical_h = u16::from_be_bytes([data[30], data[31]]);
        let logical_x = i16::from_be_bytes([data[32], data[33]]);
        let logical_y = i16::from_be_bytes([data[34], data[35]]);
        Ok(Self {
            ver,
            msg_type,
            codec,
            flags,
            stream_epoch,
            reserved,
            pts_us,
            seq,
            payload_len,
            width,
            height,
            logical_w,
            logical_h,
            logical_x,
            logical_y,
        })
    }

    pub fn encode(&self) -> [u8; V2_FRAME_HEADER_LEN] {
        let mut out = [0u8; V2_FRAME_HEADER_LEN];
        out[0] = self.ver;
        out[1] = self.msg_type as u8;
        out[2] = self.codec as u8;
        out[3] = self.flags.0;
        out[4..6].copy_from_slice(&self.stream_epoch.to_be_bytes());
        out[6..8].copy_from_slice(&0u16.to_be_bytes());
        out[8..16].copy_from_slice(&self.pts_us.to_be_bytes());
        out[16..20].copy_from_slice(&self.seq.to_be_bytes());
        out[20..24].copy_from_slice(&self.payload_len.to_be_bytes());
        out[24..26].copy_from_slice(&self.width.to_be_bytes());
        out[26..28].copy_from_slice(&self.height.to_be_bytes());
        out[28..30].copy_from_slice(&self.logical_w.to_be_bytes());
        out[30..32].copy_from_slice(&self.logical_h.to_be_bytes());
        out[32..34].copy_from_slice(&self.logical_x.to_be_bytes());
        out[34..36].copy_from_slice(&self.logical_y.to_be_bytes());
        out
    }
}

/// Complete Desktop v2 packet (36-byte header + payload).
#[derive(Debug, Clone, PartialEq, Eq)]
pub struct DesktopV2Packet {
    pub header: DesktopV2FrameHeader,
    pub payload: Vec<u8>,
}

impl DesktopV2Packet {
    pub fn parse(data: &[u8]) -> Result<Self, DesktopV2Error> {
        let header = DesktopV2FrameHeader::parse(data)?;
        let expected = V2_FRAME_HEADER_LEN
            .checked_add(header.payload_len as usize)
            .ok_or(DesktopV2Error::LengthMismatch {
                expected: usize::MAX,
                actual: data.len(),
            })?;
        if expected != data.len() {
            return Err(DesktopV2Error::LengthMismatch {
                expected,
                actual: data.len(),
            });
        }
        Ok(Self {
            header,
            payload: data[V2_FRAME_HEADER_LEN..].to_vec(),
        })
    }

    pub fn encode(&self) -> Vec<u8> {
        let mut hdr = self.header;
        hdr.ver = V2_WIRE_VERSION;
        hdr.payload_len = self.payload.len() as u32;
        let mut out = Vec::with_capacity(V2_FRAME_HEADER_LEN + self.payload.len());
        out.extend_from_slice(&hdr.encode());
        out.extend_from_slice(&self.payload);
        out
    }
}

/// Single H.264 / HEVC parameter set (SPS, PPS, VPS).
#[derive(Debug, Clone, PartialEq, Eq, Serialize, Deserialize)]
#[serde(rename_all = "camelCase")]
pub struct DesktopV2ParamSet {
    pub nal_type: u8,
    pub data: Vec<u8>,
}

/// Truncates a UTF-8 string to at most `max_bytes` on a valid UTF-8 char boundary.
fn truncate_utf8_bytes(s: &str, max_bytes: usize) -> &str {
    if s.len() <= max_bytes {
        return s;
    }
    let mut end = max_bytes;
    while end > 0 && !s.is_char_boundary(end) {
        end -= 1;
    }
    &s[..end]
}

/// Codec configuration payload (matches `CodecConfigV2` / `DesktopV2CodecConfig`).
#[derive(Debug, Clone, PartialEq, Eq, Serialize, Deserialize)]
#[serde(rename_all = "camelCase")]
pub struct DesktopV2CodecConfig {
    pub codec_str: String,
    pub description: Vec<u8>,
    pub param_sets: Vec<DesktopV2ParamSet>,
}

impl DesktopV2CodecConfig {
    pub fn parse(payload: &[u8]) -> Result<Self, DesktopV2Error> {
        let mut cursor = 0usize;
        if cursor + 1 > payload.len() {
            return Err(DesktopV2Error::TruncatedCodecConfig);
        }
        let codec_str_len = payload[cursor] as usize;
        cursor += 1;
        if cursor + codec_str_len > payload.len() {
            return Err(DesktopV2Error::TruncatedCodecConfig);
        }
        let codec_str = std::str::from_utf8(&payload[cursor..cursor + codec_str_len])
            .map_err(|_| DesktopV2Error::InvalidCodecString)?
            .to_owned();
        cursor += codec_str_len;

        if cursor + 2 > payload.len() {
            return Err(DesktopV2Error::TruncatedCodecConfig);
        }
        let desc_len = u16::from_be_bytes([payload[cursor], payload[cursor + 1]]) as usize;
        cursor += 2;
        if cursor + desc_len > payload.len() {
            return Err(DesktopV2Error::TruncatedCodecConfig);
        }
        let description = payload[cursor..cursor + desc_len].to_vec();
        cursor += desc_len;

        if cursor + 1 > payload.len() {
            return Err(DesktopV2Error::TruncatedCodecConfig);
        }
        let ps_count = payload[cursor] as usize;
        cursor += 1;

        let mut param_sets = Vec::with_capacity(ps_count);
        for _ in 0..ps_count {
            if cursor + 3 > payload.len() {
                return Err(DesktopV2Error::TruncatedCodecConfig);
            }
            let nal_type = payload[cursor];
            let nal_len = u16::from_be_bytes([payload[cursor + 1], payload[cursor + 2]]) as usize;
            cursor += 3;
            if cursor + nal_len > payload.len() {
                return Err(DesktopV2Error::TruncatedCodecConfig);
            }
            param_sets.push(DesktopV2ParamSet {
                nal_type,
                data: payload[cursor..cursor + nal_len].to_vec(),
            });
            cursor += nal_len;
        }
        if cursor != payload.len() {
            return Err(DesktopV2Error::TrailingCodecConfigBytes {
                remaining: payload.len() - cursor,
            });
        }
        Ok(Self {
            codec_str,
            description,
            param_sets,
        })
    }

    pub fn encode(&self) -> Vec<u8> {
        let str_bytes = truncate_utf8_bytes(&self.codec_str, 255).as_bytes();
        let str_len = str_bytes.len();
        let desc_len = self.description.len().min(u16::MAX as usize);
        let ps_count = self.param_sets.len().min(255);

        let mut out = Vec::with_capacity(1 + str_len + 2 + desc_len + 1 + ps_count * 16);
        out.push(str_len as u8);
        out.extend_from_slice(str_bytes);
        out.extend_from_slice(&(desc_len as u16).to_be_bytes());
        out.extend_from_slice(&self.description[..desc_len]);
        out.push(ps_count as u8);
        for ps in self.param_sets.iter().take(ps_count) {
            let nal_len = ps.data.len().min(u16::MAX as usize);
            out.push(ps.nal_type);
            out.extend_from_slice(&(nal_len as u16).to_be_bytes());
            out.extend_from_slice(&ps.data[..nal_len]);
        }
        out
    }

    /// Validates an AVCC/HVCC length-prefixed (4-byte big-endian) access unit.
    pub fn validate_avcc_access_unit(payload: &[u8]) -> bool {
        let mut cursor = 0usize;
        let mut count = 0usize;
        while cursor < payload.len() {
            let Some(after_len) = cursor.checked_add(4) else {
                return false;
            };
            if after_len > payload.len() {
                return false;
            }
            let nal_len = u32::from_be_bytes([
                payload[cursor],
                payload[cursor + 1],
                payload[cursor + 2],
                payload[cursor + 3],
            ]) as usize;
            if nal_len == 0 {
                return false;
            }
            let Some(next) = after_len.checked_add(nal_len) else {
                return false;
            };
            if next > payload.len() {
                return false;
            }
            cursor = next;
            count += 1;
        }
        count > 0
    }
}

// ---------------------------------------------------------------------------
// NALU Datagram Fragmentation & Reassembly (OOM-safe, sequence & epoch wrap-safe)
// ---------------------------------------------------------------------------

/// 12-byte big-endian fragment datagram header for UDP/QUIC datagram transport.
#[derive(Debug, Clone, Copy, PartialEq, Eq)]
pub struct NaluFragmentHeader {
    pub stream_epoch: u16,
    pub frame_seq: u32,
    pub frag_index: u16,
    pub frag_count: u16,
}

impl NaluFragmentHeader {
    pub fn parse(data: &[u8]) -> Result<(Self, &[u8]), DesktopV2Error> {
        if data.len() < V2_FRAGMENT_HEADER_LEN {
            return Err(DesktopV2Error::InvalidFragmentHeader);
        }
        if data[0] != V2_WIRE_VERSION {
            return Err(DesktopV2Error::UnsupportedVersion(data[0]));
        }
        if data[1] != DesktopV2MsgType::Fragment as u8 {
            return Err(DesktopV2Error::InvalidFragmentHeader);
        }
        let stream_epoch = u16::from_be_bytes([data[2], data[3]]);
        let frame_seq = u32::from_be_bytes([data[4], data[5], data[6], data[7]]);
        let frag_index = u16::from_be_bytes([data[8], data[9]]);
        let frag_count = u16::from_be_bytes([data[10], data[11]]);
        if frag_count == 0 || frag_index >= frag_count {
            return Err(DesktopV2Error::InvalidFragmentHeader);
        }
        if frag_count > MAX_FRAGMENTS_PER_FRAME {
            return Err(DesktopV2Error::FragmentLimitExceeded {
                count: frag_count,
                max: MAX_FRAGMENTS_PER_FRAME,
            });
        }
        Ok((
            Self {
                stream_epoch,
                frame_seq,
                frag_index,
                frag_count,
            },
            &data[V2_FRAGMENT_HEADER_LEN..],
        ))
    }

    pub fn encode(&self) -> [u8; V2_FRAGMENT_HEADER_LEN] {
        let mut out = [0u8; V2_FRAGMENT_HEADER_LEN];
        out[0] = V2_WIRE_VERSION;
        out[1] = DesktopV2MsgType::Fragment as u8;
        out[2..4].copy_from_slice(&self.stream_epoch.to_be_bytes());
        out[4..8].copy_from_slice(&self.frame_seq.to_be_bytes());
        out[8..10].copy_from_slice(&self.frag_index.to_be_bytes());
        out[10..12].copy_from_slice(&self.frag_count.to_be_bytes());
        out
    }
}

/// Splits a serialized Desktop v2 packet into MTU-bounded fragment datagrams.
pub fn fragment_packet(
    packet_bytes: &[u8],
    stream_epoch: u16,
    frame_seq: u32,
    max_datagram_size: usize,
) -> Result<Vec<Vec<u8>>, DesktopV2Error> {
    if max_datagram_size <= V2_FRAGMENT_HEADER_LEN {
        return Err(DesktopV2Error::InvalidMtu(max_datagram_size));
    }
    let chunk_size = max_datagram_size - V2_FRAGMENT_HEADER_LEN;
    let total_chunks = if packet_bytes.is_empty() {
        1
    } else {
        packet_bytes.len().div_ceil(chunk_size)
    };
    if total_chunks > MAX_FRAGMENTS_PER_FRAME as usize {
        return Err(DesktopV2Error::FragmentLimitExceeded {
            count: total_chunks.min(u16::MAX as usize) as u16,
            max: MAX_FRAGMENTS_PER_FRAME,
        });
    }
    let frag_count = total_chunks as u16;
    let mut out = Vec::with_capacity(total_chunks);
    for idx in 0..total_chunks {
        let start = idx * chunk_size;
        let end = (start + chunk_size).min(packet_bytes.len());
        let hdr = NaluFragmentHeader {
            stream_epoch,
            frame_seq,
            frag_index: idx as u16,
            frag_count,
        };
        let mut dgram = Vec::with_capacity(V2_FRAGMENT_HEADER_LEN + (end - start));
        dgram.extend_from_slice(&hdr.encode());
        dgram.extend_from_slice(&packet_bytes[start..end]);
        out.push(dgram);
    }
    Ok(out)
}

/// Returns true if `a` is strictly newer than `b` in modulo-2^32 sequence space.
#[inline]
pub const fn seq_is_newer(a: u32, b: u32) -> bool {
    (a.wrapping_sub(b) as i32) > 0
}

/// Returns true if `new_epoch` is strictly newer than `cur_epoch` in modulo-2^16 epoch space.
#[inline]
pub const fn epoch_is_newer(new_epoch: u16, cur_epoch: u16) -> bool {
    (new_epoch.wrapping_sub(cur_epoch) as i16) > 0
}

#[derive(Debug, Default, Clone, Copy, PartialEq, Eq, Serialize, Deserialize)]
#[serde(rename_all = "camelCase")]
pub struct ReassemblerStats {
    pub frames_completed: u64,
    pub frames_dropped_incomplete: u64,
    pub duplicate_fragments: u64,
    pub out_of_order_fragments: u64,
}

#[derive(Debug)]
struct PendingFrame {
    frag_count: u16,
    parts: BTreeMap<u16, Vec<u8>>,
    buffered_bytes: usize,
    last_frag_index: Option<u16>,
}

/// Result of pushing a datagram fragment into `NaluReassembler`.
#[derive(Debug, PartialEq, Eq)]
pub enum ReassembleOutcome {
    /// Fragment buffered; more fragments needed.
    Pending { needs_pli: bool },
    /// Complete Desktop v2 packet reassembled and validated.
    Complete {
        packet: DesktopV2Packet,
        needs_pli: bool,
    },
    /// Stale or duplicate fragment ignored.
    Ignored,
}

/// Out-of-order, OOM-safe, sequence-wrap and epoch-wrap-safe NALU fragment reassembler.
#[derive(Debug)]
pub struct NaluReassembler {
    max_inflight: usize,
    max_frame_bytes: usize,
    max_total_buffered_bytes: usize,
    current_epoch: Option<u16>,
    last_completed_seq: Option<u32>,
    pending: BTreeMap<u32, PendingFrame>,
    total_buffered_bytes: usize,
    stats: ReassemblerStats,
}

impl NaluReassembler {
    pub fn new(max_inflight: usize) -> Self {
        Self::with_limits(max_inflight, MAX_FRAME_BYTES, MAX_TOTAL_BUFFERED_BYTES)
    }

    pub fn with_limits(
        max_inflight: usize,
        max_frame_bytes: usize,
        max_total_buffered_bytes: usize,
    ) -> Self {
        Self {
            max_inflight: max_inflight.max(2),
            max_frame_bytes: max_frame_bytes.max(V2_FRAME_HEADER_LEN),
            max_total_buffered_bytes: max_total_buffered_bytes.max(max_frame_bytes.max(V2_FRAME_HEADER_LEN)),
            current_epoch: None,
            last_completed_seq: None,
            pending: BTreeMap::new(),
            total_buffered_bytes: 0,
            stats: ReassemblerStats::default(),
        }
    }

    pub fn stats(&self) -> ReassemblerStats {
        self.stats
    }

    pub fn buffered_bytes(&self) -> usize {
        self.total_buffered_bytes
    }

    pub fn reset(&mut self) {
        self.current_epoch = None;
        self.last_completed_seq = None;
        self.pending.clear();
        self.total_buffered_bytes = 0;
    }

    pub fn push_datagram(&mut self, datagram: &[u8]) -> Result<ReassembleOutcome, DesktopV2Error> {
        let (hdr, payload) = NaluFragmentHeader::parse(datagram)?;

        // Wrap-safe epoch handling: ignore stale epochs, reset only on strictly newer epochs.
        match self.current_epoch {
            None => {
                self.current_epoch = Some(hdr.stream_epoch);
            }
            Some(cur) if hdr.stream_epoch == cur => {}
            Some(cur) if epoch_is_newer(hdr.stream_epoch, cur) => {
                self.pending.clear();
                self.total_buffered_bytes = 0;
                self.last_completed_seq = None;
                self.current_epoch = Some(hdr.stream_epoch);
            }
            Some(_) => {
                self.stats.duplicate_fragments += 1;
                return Ok(ReassembleOutcome::Ignored);
            }
        }

        // Drop fragments belonging to already-completed or older sequence numbers.
        if let Some(last_seq) = self.last_completed_seq {
            if hdr.frame_seq == last_seq || !seq_is_newer(hdr.frame_seq, last_seq) {
                self.stats.duplicate_fragments += 1;
                return Ok(ReassembleOutcome::Ignored);
            }
        }

        if payload.len() > self.max_frame_bytes {
            return Err(DesktopV2Error::BufferLimitExceeded {
                bytes: payload.len(),
                max: self.max_frame_bytes,
            });
        }

        // Check existing entry for duplicate or mismatched frag_count / per-frame cap BEFORE evicting.
        if let Some(existing) = self.pending.get(&hdr.frame_seq) {
            if existing.frag_count != hdr.frag_count {
                return Err(DesktopV2Error::InvalidFragmentHeader);
            }
            if existing.parts.contains_key(&hdr.frag_index) {
                self.stats.duplicate_fragments += 1;
                return Ok(ReassembleOutcome::Ignored);
            }
            let new_frame_bytes = existing
                .buffered_bytes
                .checked_add(payload.len())
                .ok_or(DesktopV2Error::BufferLimitExceeded {
                    bytes: usize::MAX,
                    max: self.max_frame_bytes,
                })?;
            if new_frame_bytes > self.max_frame_bytes {
                return Err(DesktopV2Error::BufferLimitExceeded {
                    bytes: new_frame_bytes,
                    max: self.max_frame_bytes,
                });
            }
        }

        let mut dropped_any = false;

        // Evict oldest pending frames if we exceed max_inflight or total buffered bytes.
        if !self.pending.contains_key(&hdr.frame_seq) && self.pending.len() >= self.max_inflight {
            if let Some(oldest_seq) = self.oldest_pending_seq() {
                if let Some(removed) = self.pending.remove(&oldest_seq) {
                    self.total_buffered_bytes =
                        self.total_buffered_bytes.saturating_sub(removed.buffered_bytes);
                }
                self.stats.frames_dropped_incomplete += 1;
                dropped_any = true;
            }
        }

        while self
            .total_buffered_bytes
            .checked_add(payload.len())
            .map(|n| n > self.max_total_buffered_bytes)
            .unwrap_or(true)
        {
            let Some(oldest_seq) = self.oldest_pending_seq() else {
                return Err(DesktopV2Error::BufferLimitExceeded {
                    bytes: payload.len(),
                    max: self.max_total_buffered_bytes,
                });
            };
            if oldest_seq == hdr.frame_seq {
                return Err(DesktopV2Error::BufferLimitExceeded {
                    bytes: self.total_buffered_bytes.saturating_add(payload.len()),
                    max: self.max_total_buffered_bytes,
                });
            }
            if let Some(removed) = self.pending.remove(&oldest_seq) {
                self.total_buffered_bytes =
                    self.total_buffered_bytes.saturating_sub(removed.buffered_bytes);
            }
            self.stats.frames_dropped_incomplete += 1;
            dropped_any = true;
        }

        let entry = self
            .pending
            .entry(hdr.frame_seq)
            .or_insert_with(|| PendingFrame {
                frag_count: hdr.frag_count,
                parts: BTreeMap::new(),
                buffered_bytes: 0,
                last_frag_index: None,
            });

        if let Some(prev_idx) = entry.last_frag_index {
            if hdr.frag_index < prev_idx {
                self.stats.out_of_order_fragments += 1;
            }
        }
        entry.last_frag_index = Some(hdr.frag_index);
        entry.parts.insert(hdr.frag_index, payload.to_vec());
        entry.buffered_bytes = entry.buffered_bytes.saturating_add(payload.len());
        self.total_buffered_bytes = self.total_buffered_bytes.saturating_add(payload.len());

        if entry.parts.len() < entry.frag_count as usize {
            return Ok(ReassembleOutcome::Pending {
                needs_pli: dropped_any,
            });
        }

        // Frame complete: remove from pending, update buffered bytes, assemble with checked_add.
        let completed = self.pending.remove(&hdr.frame_seq).unwrap();
        self.total_buffered_bytes = self
            .total_buffered_bytes
            .saturating_sub(completed.buffered_bytes);

        let mut total_len = 0usize;
        for part in completed.parts.values() {
            total_len = total_len
                .checked_add(part.len())
                .ok_or(DesktopV2Error::BufferLimitExceeded {
                    bytes: usize::MAX,
                    max: self.max_frame_bytes,
                })?;
            if total_len > self.max_frame_bytes {
                return Err(DesktopV2Error::BufferLimitExceeded {
                    bytes: total_len,
                    max: self.max_frame_bytes,
                });
            }
        }

        let mut assembled = Vec::with_capacity(total_len);
        for part in completed.parts.into_values() {
            assembled.extend_from_slice(&part);
        }

        // Validate DesktopV2Packet BEFORE advancing last_completed_seq or frames_completed.
        let packet = DesktopV2Packet::parse(&assembled)?;

        // Evict any older incomplete frames now superseded by this validated completed frame.
        let older_seqs: Vec<u32> = self
            .pending
            .keys()
            .copied()
            .filter(|&s| !seq_is_newer(s, hdr.frame_seq))
            .collect();
        for old in older_seqs {
            if let Some(removed) = self.pending.remove(&old) {
                self.total_buffered_bytes =
                    self.total_buffered_bytes.saturating_sub(removed.buffered_bytes);
            }
            self.stats.frames_dropped_incomplete += 1;
            dropped_any = true;
        }

        self.last_completed_seq = Some(hdr.frame_seq);
        self.stats.frames_completed += 1;

        Ok(ReassembleOutcome::Complete {
            packet,
            needs_pli: dropped_any,
        })
    }

    /// Finds the oldest pending sequence number under modulo-2^32 ordering.
    fn oldest_pending_seq(&self) -> Option<u32> {
        let mut iter = self.pending.keys().copied();
        let mut oldest = iter.next()?;
        for seq in iter {
            if seq_is_newer(oldest, seq) {
                oldest = seq;
            }
        }
        Some(oldest)
    }
}

// ---------------------------------------------------------------------------
// HID Input & PLI Control Datagrams
// ---------------------------------------------------------------------------

/// HID remote input event encoded over Desktop v2 control datagrams.
#[derive(Debug, Clone, PartialEq, Serialize, Deserialize)]
#[serde(tag = "kind", rename_all = "snake_case")]
pub enum HidEvent {
    PointerMove {
        x: f32,
        y: f32,
    },
    MouseButton {
        button: u8,
        pressed: bool,
        x: f32,
        y: f32,
    },
    Scroll {
        dx: i16,
        dy: i16,
    },
    Key {
        keycode: u16,
        pressed: bool,
        modifiers: u8,
    },
    TextUtf8 {
        text: String,
    },
}

/// Encodes a Desktop v2 HID input datagram.
pub fn encode_hid_datagram(seq: u32, event: &HidEvent) -> Vec<u8> {
    let mut out = Vec::with_capacity(20);
    out.push(V2_WIRE_VERSION);
    out.push(DesktopV2MsgType::HidInput as u8);
    out.extend_from_slice(&seq.to_be_bytes());
    match event {
        HidEvent::PointerMove { x, y } => {
            out.push(0x01);
            out.extend_from_slice(&x.to_be_bytes());
            out.extend_from_slice(&y.to_be_bytes());
        }
        HidEvent::MouseButton {
            button,
            pressed,
            x,
            y,
        } => {
            out.push(0x02);
            out.push(*button);
            out.push(u8::from(*pressed));
            out.extend_from_slice(&x.to_be_bytes());
            out.extend_from_slice(&y.to_be_bytes());
        }
        HidEvent::Scroll { dx, dy } => {
            out.push(0x03);
            out.extend_from_slice(&dx.to_be_bytes());
            out.extend_from_slice(&dy.to_be_bytes());
        }
        HidEvent::Key {
            keycode,
            pressed,
            modifiers,
        } => {
            out.push(0x04);
            out.extend_from_slice(&keycode.to_be_bytes());
            out.push(u8::from(*pressed));
            out.push(*modifiers);
        }
        HidEvent::TextUtf8 { text } => {
            let safe = truncate_utf8_bytes(text, u16::MAX as usize);
            let bytes = safe.as_bytes();
            out.push(0x05);
            out.extend_from_slice(&(bytes.len() as u16).to_be_bytes());
            out.extend_from_slice(bytes);
        }
    }
    out
}

/// Decodes a Desktop v2 HID input datagram.
pub fn decode_hid_datagram(data: &[u8]) -> Result<(u32, HidEvent), DesktopV2Error> {
    if data.len() < 7 {
        return Err(DesktopV2Error::InvalidHidDatagram);
    }
    if data[0] != V2_WIRE_VERSION {
        return Err(DesktopV2Error::UnsupportedVersion(data[0]));
    }
    if data[1] != DesktopV2MsgType::HidInput as u8 {
        return Err(DesktopV2Error::InvalidHidDatagram);
    }
    let seq = u32::from_be_bytes([data[2], data[3], data[4], data[5]]);
    let tag = data[6];
    let body = &data[7..];
    let event = match tag {
        0x01 if body.len() == 8 => HidEvent::PointerMove {
            x: f32::from_be_bytes(body[0..4].try_into().unwrap()),
            y: f32::from_be_bytes(body[4..8].try_into().unwrap()),
        },
        0x02 if body.len() == 10 => HidEvent::MouseButton {
            button: body[0],
            pressed: body[1] != 0,
            x: f32::from_be_bytes(body[2..6].try_into().unwrap()),
            y: f32::from_be_bytes(body[6..10].try_into().unwrap()),
        },
        0x03 if body.len() == 4 => HidEvent::Scroll {
            dx: i16::from_be_bytes([body[0], body[1]]),
            dy: i16::from_be_bytes([body[2], body[3]]),
        },
        0x04 if body.len() == 4 => HidEvent::Key {
            keycode: u16::from_be_bytes([body[0], body[1]]),
            pressed: body[2] != 0,
            modifiers: body[3],
        },
        0x05 if body.len() >= 2 => {
            let len = u16::from_be_bytes([body[0], body[1]]) as usize;
            if body.len() != 2 + len {
                return Err(DesktopV2Error::InvalidHidDatagram);
            }
            let text = std::str::from_utf8(&body[2..])
                .map_err(|_| DesktopV2Error::InvalidHidDatagram)?
                .to_owned();
            HidEvent::TextUtf8 { text }
        }
        _ => return Err(DesktopV2Error::InvalidHidDatagram),
    };
    Ok((seq, event))
}

/// Picture Loss Indication (keyframe request) reason.
#[derive(Debug, Clone, Copy, PartialEq, Eq, Serialize, Deserialize)]
#[serde(rename_all = "snake_case")]
#[repr(u8)]
pub enum PliReason {
    PacketLoss = 0x01,
    DecoderError = 0x02,
    EpochReset = 0x03,
    Manual = 0x04,
}

impl PliReason {
    fn from_wire(raw: u8) -> Result<Self, DesktopV2Error> {
        match raw {
            0x01 => Ok(Self::PacketLoss),
            0x02 => Ok(Self::DecoderError),
            0x03 => Ok(Self::EpochReset),
            0x04 => Ok(Self::Manual),
            _ => Err(DesktopV2Error::InvalidPliDatagram),
        }
    }
}

/// Picture Loss Indication (PLI) control datagram.
#[derive(Debug, Clone, Copy, PartialEq, Eq, Serialize, Deserialize)]
#[serde(rename_all = "camelCase")]
pub struct PliRequest {
    pub stream_epoch: u16,
    pub last_good_seq: u32,
    pub reason: PliReason,
}

pub fn encode_pli_datagram(req: &PliRequest) -> [u8; 9] {
    let mut out = [0u8; 9];
    out[0] = V2_WIRE_VERSION;
    out[1] = DesktopV2MsgType::Pli as u8;
    out[2..4].copy_from_slice(&req.stream_epoch.to_be_bytes());
    out[4..8].copy_from_slice(&req.last_good_seq.to_be_bytes());
    out[8] = req.reason as u8;
    out
}

pub fn decode_pli_datagram(data: &[u8]) -> Result<PliRequest, DesktopV2Error> {
    if data.len() != 9 {
        return Err(DesktopV2Error::InvalidPliDatagram);
    }
    if data[0] != V2_WIRE_VERSION {
        return Err(DesktopV2Error::UnsupportedVersion(data[0]));
    }
    if data[1] != DesktopV2MsgType::Pli as u8 {
        return Err(DesktopV2Error::InvalidPliDatagram);
    }
    Ok(PliRequest {
        stream_epoch: u16::from_be_bytes([data[2], data[3]]),
        last_good_seq: u32::from_be_bytes([data[4], data[5], data[6], data[7]]),
        reason: PliReason::from_wire(data[8])?,
    })
}

#[cfg(test)]
mod tests {
    use super::*;

    fn hex_decode(s: &str) -> Vec<u8> {
        (0..s.len())
            .step_by(2)
            .map(|i| u8::from_str_radix(&s[i..i + 2], 16).unwrap())
            .collect()
    }

    fn make_video_pkt(epoch: u16, seq: u32, payload_len: usize) -> DesktopV2Packet {
        DesktopV2Packet {
            header: DesktopV2FrameHeader {
                ver: V2_WIRE_VERSION,
                msg_type: DesktopV2MsgType::VideoFrame,
                codec: DesktopV2Codec::H264,
                flags: DesktopV2Flags::KEY,
                stream_epoch: epoch,
                reserved: 0,
                pts_us: u64::from(seq) * 16_666,
                seq,
                payload_len: payload_len as u32,
                width: 1920,
                height: 1080,
                logical_w: 1920,
                logical_h: 1080,
                logical_x: 0,
                logical_y: 0,
            },
            payload: vec![0xAB; payload_len],
        }
    }

    #[test]
    fn codec_config_matches_go_wire_vector() {
        let go_hex = concat!(
            "0b617663312e363430303238",
            "001401640028ffe1000567640028ac01000468ce3880",
            "02",
            "07000567640028ac",
            "08000468ce3880"
        );
        let wire = hex_decode(go_hex);
        let cfg = DesktopV2CodecConfig::parse(&wire).expect("parse Go CodecConfigV2 vector");
        assert_eq!(cfg.codec_str, "avc1.640028");
        assert_eq!(cfg.description.len(), 0x14);
        assert_eq!(cfg.param_sets.len(), 2);
        assert_eq!(cfg.param_sets[0].nal_type, 7);
        assert_eq!(cfg.param_sets[1].nal_type, 8);
        assert_eq!(cfg.encode(), wire);
    }

    #[test]
    fn codec_config_truncates_multibyte_utf8_safely() {
        let long_emoji = "🚀".repeat(70); // 280 bytes
        let cfg = DesktopV2CodecConfig {
            codec_str: long_emoji,
            description: vec![],
            param_sets: vec![],
        };
        let wire = cfg.encode();
        let parsed = DesktopV2CodecConfig::parse(&wire).expect("valid UTF-8 after truncation");
        assert!(parsed.codec_str.len() <= 255);
        assert_eq!(parsed.codec_str.len(), 252); // 63 * 4 bytes
    }

    #[test]
    fn avcc_validator_handles_overflow_length_without_panicking() {
        let malicious = vec![0xFF, 0xFF, 0xFF, 0xFF, 0x01];
        assert!(!DesktopV2CodecConfig::validate_avcc_access_unit(&malicious));
    }

    #[test]
    fn frame_packet_roundtrip_and_negative_logical_coords() {
        let pkt = DesktopV2Packet {
            header: DesktopV2FrameHeader {
                ver: V2_WIRE_VERSION,
                msg_type: DesktopV2MsgType::VideoFrame,
                codec: DesktopV2Codec::Hevc,
                flags: DesktopV2Flags::KEY.union(DesktopV2Flags::DISCONTINUITY),
                stream_epoch: 42,
                reserved: 0,
                pts_us: 1_234_567_890,
                seq: 99,
                payload_len: 8,
                width: 2560,
                height: 1440,
                logical_w: 1280,
                logical_h: 720,
                logical_x: -1280,
                logical_y: -360,
            },
            payload: vec![0, 0, 0, 4, 0x26, 0x01, 0xAF, 0x00],
        };
        assert!(DesktopV2CodecConfig::validate_avcc_access_unit(&pkt.payload));
        let wire = pkt.encode();
        assert_eq!(wire.len(), V2_FRAME_HEADER_LEN + 8);
        let parsed = DesktopV2Packet::parse(&wire).expect("parse packet");
        assert_eq!(parsed, pkt);
    }

    #[test]
    fn reassembler_handles_out_of_order_incomplete_and_seq_wrap() {
        let mut reassembler = NaluReassembler::new(4);

        let pkt_incomplete = make_video_pkt(7, u32::MAX - 1, 200);
        let frags_incomplete =
            fragment_packet(&pkt_incomplete.encode(), 7, u32::MAX - 1, 80).unwrap();
        assert!(frags_incomplete.len() >= 3);
        assert_eq!(
            reassembler.push_datagram(&frags_incomplete[0]).unwrap(),
            ReassembleOutcome::Pending { needs_pli: false }
        );

        let pkt_max = make_video_pkt(7, u32::MAX, 180);
        let frags_max = fragment_packet(&pkt_max.encode(), 7, u32::MAX, 80).unwrap();
        assert_eq!(frags_max.len(), 4);
        assert_eq!(
            reassembler.push_datagram(&frags_max[2]).unwrap(),
            ReassembleOutcome::Pending { needs_pli: false }
        );
        assert_eq!(
            reassembler.push_datagram(&frags_max[0]).unwrap(),
            ReassembleOutcome::Pending { needs_pli: false }
        );
        assert_eq!(
            reassembler.push_datagram(&frags_max[0]).unwrap(),
            ReassembleOutcome::Ignored
        );
        assert_eq!(
            reassembler.push_datagram(&frags_max[3]).unwrap(),
            ReassembleOutcome::Pending { needs_pli: false }
        );
        let out = reassembler.push_datagram(&frags_max[1]).unwrap();
        assert_eq!(
            out,
            ReassembleOutcome::Complete {
                packet: pkt_max,
                needs_pli: true
            }
        );

        assert!(seq_is_newer(0, u32::MAX));
        let pkt_wrap = make_video_pkt(7, 0, 120);
        let frags_wrap = fragment_packet(&pkt_wrap.encode(), 7, 0, 80).unwrap();
        for (i, f) in frags_wrap.iter().enumerate() {
            let res = reassembler.push_datagram(f).unwrap();
            if i + 1 < frags_wrap.len() {
                assert_eq!(res, ReassembleOutcome::Pending { needs_pli: false });
            } else {
                assert_eq!(
                    res,
                    ReassembleOutcome::Complete {
                        packet: pkt_wrap.clone(),
                        needs_pli: false
                    }
                );
            }
        }

        let stats = reassembler.stats();
        assert_eq!(stats.frames_completed, 2);
        assert_eq!(stats.frames_dropped_incomplete, 1);
        assert_eq!(stats.duplicate_fragments, 1);
        assert!(stats.out_of_order_fragments >= 1);
        assert_eq!(reassembler.buffered_bytes(), 0);
    }

    #[test]
    fn reassembler_rejects_oom_frag_count_and_enforces_byte_caps() {
        let mut reassembler = NaluReassembler::with_limits(4, 256, 400);

        // Forged frag_count = 65535 must be rejected immediately without allocating
        let forged = NaluFragmentHeader {
            stream_epoch: 1,
            frame_seq: 1,
            frag_index: 0,
            frag_count: u16::MAX,
        };
        let mut dgram = forged.encode().to_vec();
        dgram.extend_from_slice(&[0xAA; 16]);
        assert!(matches!(
            reassembler.push_datagram(&dgram),
            Err(DesktopV2Error::FragmentLimitExceeded { .. })
        ));
        assert_eq!(reassembler.buffered_bytes(), 0);

        // Oversized single frame (> 256 bytes) rejected
        let big_hdr_0 = NaluFragmentHeader {
            stream_epoch: 1,
            frame_seq: 2,
            frag_index: 0,
            frag_count: 2,
        };
        let mut d0 = big_hdr_0.encode().to_vec();
        d0.extend_from_slice(&[0xBB; 200]);
        assert_eq!(
            reassembler.push_datagram(&d0).unwrap(),
            ReassembleOutcome::Pending { needs_pli: false }
        );

        let big_hdr_1 = NaluFragmentHeader {
            stream_epoch: 1,
            frame_seq: 2,
            frag_index: 1,
            frag_count: 2,
        };
        let mut d1 = big_hdr_1.encode().to_vec();
        d1.extend_from_slice(&[0xBB; 100]);
        assert!(matches!(
            reassembler.push_datagram(&d1),
            Err(DesktopV2Error::BufferLimitExceeded { .. })
        ));
    }

    #[test]
    fn reassembler_ignores_stale_epoch_and_invalid_packet_does_not_bump_stats() {
        let mut reassembler = NaluReassembler::new(4);

        let pkt_epoch_5 = make_video_pkt(5, 10, 40);
        let frags_5 = fragment_packet(&pkt_epoch_5.encode(), 5, 10, 200).unwrap();
        assert_eq!(frags_5.len(), 1);
        assert!(matches!(
            reassembler.push_datagram(&frags_5[0]).unwrap(),
            ReassembleOutcome::Complete { .. }
        ));

        // Stale epoch 4 is ignored and does NOT reset epoch 5 state
        let pkt_epoch_4 = make_video_pkt(4, 1, 40);
        let frags_4 = fragment_packet(&pkt_epoch_4.encode(), 4, 1, 200).unwrap();
        assert_eq!(
            reassembler.push_datagram(&frags_4[0]).unwrap(),
            ReassembleOutcome::Ignored
        );

        // Invalid assembled payload fails parse without incrementing frames_completed
        let bad_hdr = NaluFragmentHeader {
            stream_epoch: 5,
            frame_seq: 11,
            frag_index: 0,
            frag_count: 1,
        };
        let mut bad_dgram = bad_hdr.encode().to_vec();
        bad_dgram.extend_from_slice(&[0xFF; 10]); // invalid DesktopV2Packet
        assert!(reassembler.push_datagram(&bad_dgram).is_err());
        assert_eq!(reassembler.stats().frames_completed, 1);

        // Epoch wrap: u16::MAX -> 0 is strictly newer
        assert!(epoch_is_newer(0, u16::MAX));
    }

    #[test]
    fn hid_and_pli_datagrams_roundtrip() {
        let events = vec![
            HidEvent::PointerMove { x: 0.25, y: 0.75 },
            HidEvent::MouseButton {
                button: 1,
                pressed: true,
                x: 0.5,
                y: 0.5,
            },
            HidEvent::Scroll { dx: -12, dy: 48 },
            HidEvent::Key {
                keycode: 0x04,
                pressed: true,
                modifiers: 0x05,
            },
            HidEvent::TextUtf8 {
                text: "hello pebble 🚀".to_string(),
            },
        ];
        for (i, ev) in events.iter().enumerate() {
            let wire = encode_hid_datagram(i as u32 + 10, ev);
            let (seq, decoded) = decode_hid_datagram(&wire).expect("decode HID");
            assert_eq!(seq, i as u32 + 10);
            assert_eq!(&decoded, ev);
        }

        let pli = PliRequest {
            stream_epoch: 9,
            last_good_seq: 1024,
            reason: PliReason::PacketLoss,
        };
        let pli_wire = encode_pli_datagram(&pli);
        assert_eq!(decode_pli_datagram(&pli_wire).expect("decode PLI"), pli);
    }
}
