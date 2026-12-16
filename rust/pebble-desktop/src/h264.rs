use serde::{Deserialize, Serialize};
use std::fmt;

pub const V2_WIRE_VERSION: u8 = 0x02;
pub const V2_FRAME_HEADER_LEN: usize = 36;
pub const MIN_SAFE_MTU: usize = 256;
pub const MAX_FRAGMENT_PACKETS: usize = 65_535;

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
    encode_codec_config_v2_payload_for_codec(CODEC_WIRE_H264, codec_string, description, param_sets)
}

pub fn encode_codec_config_v2_payload_for_codec(
    codec: u8,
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
        let nt = if codec == CODEC_WIRE_HEVC {
            (ps[0] >> 1) & 0x3F
        } else {
            ps[0] & 0x1F
        };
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

fn remove_emulation_prevention(data: &[u8]) -> Vec<u8> {
    let mut out = Vec::with_capacity(data.len());
    let mut zeros = 0usize;
    for &v in data {
        if zeros == 2 && v == 0x03 {
            zeros = 0;
            continue;
        }
        out.push(v);
        if v == 0x00 {
            if zeros < 2 {
                zeros += 1;
            }
        } else {
            zeros = 0;
        }
    }
    out
}

struct BitReader<'a> {
    data: &'a [u8],
    bit_pos: usize,
}

impl<'a> BitReader<'a> {
    fn new(data: &'a [u8]) -> Self {
        Self { data, bit_pos: 0 }
    }

    fn remaining(&self) -> usize {
        self.data.len().saturating_mul(8).saturating_sub(self.bit_pos)
    }

    fn read_bits(&mut self, n: usize) -> Option<u32> {
        if n > 32 || self.remaining() < n {
            return None;
        }
        let mut out = 0u32;
        for _ in 0..n {
            let byte_idx = self.bit_pos >> 3;
            let bit_idx = 7 - (self.bit_pos & 7);
            out = (out << 1) | (((self.data[byte_idx] >> bit_idx) & 1) as u32);
            self.bit_pos += 1;
        }
        Some(out)
    }

    fn read_ue(&mut self) -> Option<u32> {
        let mut zeros = 0usize;
        loop {
            let b = self.read_bits(1)?;
            if b == 1 {
                break;
            }
            zeros += 1;
            if zeros > 31 {
                return None;
            }
        }
        if zeros == 0 {
            return Some(0);
        }
        let suffix = self.read_bits(zeros)?;
        Some((1u32 << zeros) - 1 + suffix)
    }
}

fn format_hevc_codec_string(
    profile_space: u8,
    tier_flag: u8,
    profile_idc: u8,
    compat_flags: u32,
    constraints: [u8; 6],
    level_idc: u8,
) -> String {
    let space_str = match profile_space {
        1 => "A",
        2 => "B",
        3 => "C",
        _ => "",
    };
    let tier_char = if tier_flag != 0 { "H" } else { "L" };
    let rev_compat = compat_flags.reverse_bits();
    let mut s = format!("hvc1.{space_str}{profile_idc}.{rev_compat:X}.{tier_char}{level_idc}");
    let last_non_zero = constraints.iter().rposition(|&b| b != 0);
    match last_non_zero {
        None => s.push_str(".00"),
        Some(idx) => {
            for &b in &constraints[..=idx] {
                s.push_str(&format!(".{b:X}"));
            }
        }
    }
    s
}

/// Builds an ISO/IEC 14496-15 `hvcC` configuration record and RFC 6381 codec string
/// matching `BuildHVCCConfig` in `internal/desktop/h264.go`.
pub fn build_hvcc_config(
    vps: &[u8],
    sps: &[u8],
    pps: &[u8],
) -> Result<(Vec<u8>, String), H264Error> {
    let vps = strip_leading_start_code(vps);
    let sps = strip_leading_start_code(sps);
    let pps = strip_leading_start_code(pps);
    if sps.len() < 15 {
        return Err(H264Error::InvalidConfig("hevc SPS too short".into()));
    }
    if pps.is_empty() {
        return Err(H264Error::InvalidConfig("hevc PPS is empty".into()));
    }
    if vps.len() > u16::MAX as usize
        || sps.len() > u16::MAX as usize
        || pps.len() > u16::MAX as usize
    {
        return Err(H264Error::InvalidConfig(
            "hevc parameter set exceeds uint16 length".into(),
        ));
    }

    let rbsp = remove_emulation_prevention(&sps[2..]);
    let mut br = BitReader::new(&rbsp);
    let _ = br
        .read_bits(4)
        .ok_or_else(|| H264Error::InvalidConfig("hevc SPS truncated".into()))?;
    let max_sub_layers_minus1 = br
        .read_bits(3)
        .ok_or_else(|| H264Error::InvalidConfig("hevc SPS truncated".into()))?;
    let temporal_id_nesting = br
        .read_bits(1)
        .ok_or_else(|| H264Error::InvalidConfig("hevc SPS truncated".into()))?;
    let profile_space = br
        .read_bits(2)
        .ok_or_else(|| H264Error::InvalidConfig("hevc SPS missing profile_tier_level".into()))?;
    let tier_flag = br
        .read_bits(1)
        .ok_or_else(|| H264Error::InvalidConfig("hevc SPS missing tier_flag".into()))?;
    let profile_idc = br
        .read_bits(5)
        .ok_or_else(|| H264Error::InvalidConfig("hevc SPS missing profile_idc".into()))?;
    let compat_flags = br
        .read_bits(32)
        .ok_or_else(|| H264Error::InvalidConfig("hevc SPS missing profile_compatibility_flags".into()))?;
    let mut constraints = [0u8; 6];
    for c in &mut constraints {
        *c = br
            .read_bits(8)
            .ok_or_else(|| H264Error::InvalidConfig("hevc SPS missing constraint_indicator_flags".into()))?
            as u8;
    }
    let level_idc = br
        .read_bits(8)
        .ok_or_else(|| H264Error::InvalidConfig("hevc SPS missing level_idc".into()))?;

    let (chroma_format, bit_depth_luma_minus8, bit_depth_chroma_minus8) = (|| -> Option<(u8, u8, u8)> {
        if max_sub_layers_minus1 > 0 {
            let n = max_sub_layers_minus1 as usize;
            let mut sub_profile_present = vec![false; n];
            let mut sub_level_present = vec![false; n];
            for i in 0..n {
                sub_profile_present[i] = br.read_bits(1)? != 0;
                sub_level_present[i] = br.read_bits(1)? != 0;
            }
            for _ in n..8 {
                let _ = br.read_bits(2)?;
            }
            for i in 0..n {
                if sub_profile_present[i] {
                    for _ in 0..11 {
                        let _ = br.read_bits(8)?;
                    }
                }
                if sub_level_present[i] {
                    let _ = br.read_bits(8)?;
                }
            }
        }
        let _ = br.read_ue()?;
        let cf = br.read_ue()?;
        let chroma = (cf & 0x03) as u8;
        if cf == 3 {
            let _ = br.read_bits(1)?;
        }
        let _ = br.read_ue()?;
        let _ = br.read_ue()?;
        if br.read_bits(1)? != 0 {
            for _ in 0..4 {
                let _ = br.read_ue()?;
            }
        }
        let bd_luma = (br.read_ue()? & 0x07) as u8;
        let bd_chroma = (br.read_ue()? & 0x07) as u8;
        Some((chroma, bd_luma, bd_chroma))
    })()
    .unwrap_or((1, 0, 0));

    let mut arrays: Vec<(u8, &[u8])> = Vec::with_capacity(3);
    if !vps.is_empty() {
        arrays.push((32, vps));
    }
    arrays.push((33, sps));
    arrays.push((34, pps));

    let total_len: usize = 23 + arrays.iter().map(|(_, d)| 5 + d.len()).sum::<usize>();
    let mut hvcc = Vec::with_capacity(total_len);
    hvcc.extend_from_slice(&[
        0x01,
        (((profile_space as u8) << 6) | ((tier_flag as u8) << 5) | ((profile_idc as u8) & 0x1F)),
        (compat_flags >> 24) as u8,
        (compat_flags >> 16) as u8,
        (compat_flags >> 8) as u8,
        compat_flags as u8,
        constraints[0],
        constraints[1],
        constraints[2],
        constraints[3],
        constraints[4],
        constraints[5],
        level_idc as u8,
        0xF0,
        0x00,
        0xFC,
        0xFC | (chroma_format & 0x03),
        0xF8 | (bit_depth_luma_minus8 & 0x07),
        0xF8 | (bit_depth_chroma_minus8 & 0x07),
        0x00,
        0x00,
        ((((max_sub_layers_minus1 + 1) as u8) & 0x07) << 3)
            | (((temporal_id_nesting as u8) & 0x01) << 2)
            | 0x03,
        arrays.len() as u8,
    ]);
    for (nal_type, data) in arrays {
        hvcc.push(0x80 | (nal_type & 0x3F));
        hvcc.extend_from_slice(&1u16.to_be_bytes());
        hvcc.extend_from_slice(&(data.len() as u16).to_be_bytes());
        hvcc.extend_from_slice(data);
    }

    let codec_str = format_hevc_codec_string(
        profile_space as u8,
        tier_flag as u8,
        profile_idc as u8,
        compat_flags,
        constraints,
        level_idc as u8,
    );
    Ok((hvcc, codec_str))
}

/// Validates a 4-byte big-endian length-prefixed AVCC/HVCC Access Unit.
/// Matches `DesktopV2CodecConfig::validate_avcc_access_unit` and `DesktopV2Protocol.swift`.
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

/// Stateless conversion from Annex-B bitstream to 4-byte length-prefixed AVCC/HVCC payload,
/// extracting parameter sets and keyframe presence.
pub fn annex_b_to_avcc(annex_b: &[u8], is_hevc: bool) -> (Vec<u8>, Vec<Vec<u8>>, bool) {
    let mut avcc = Vec::new();
    let mut param_sets = Vec::new();
    let mut has_idr = false;
    let mut offset = 0usize;

    while let Some((sc1, sc1_len)) = find_start_code(annex_b, offset) {
        let start = sc1 + sc1_len;
        let next = find_start_code(annex_b, start);
        let end = next.map(|(sc2, _)| sc2).unwrap_or(annex_b.len());
        let nal = &annex_b[start..end];
        if !nal.is_empty() {
            if is_hevc {
                if nal.len() >= 2 {
                    let nt = (nal[0] >> 1) & 0x3F;
                    match nt {
                        32 | 33 | 34 => param_sets.push(nal.to_vec()),
                        35 => {}
                        _ => {
                            if (16..=21).contains(&nt) {
                                has_idr = true;
                            }
                            avcc.extend_from_slice(&(nal.len() as u32).to_be_bytes());
                            avcc.extend_from_slice(nal);
                        }
                    }
                }
            } else {
                let nt = nal[0] & 0x1F;
                match nt {
                    7 | 8 => param_sets.push(nal.to_vec()),
                    9 => {}
                    _ => {
                        if nt == 5 {
                            has_idr = true;
                        }
                        avcc.extend_from_slice(&(nal.len() as u32).to_be_bytes());
                        avcc.extend_from_slice(nal);
                    }
                }
            }
        }
        match next {
            Some((sc2, _)) => offset = sc2,
            None => break,
        }
    }

    (avcc, param_sets, has_idr)
}

#[derive(Debug, Clone, PartialEq, Eq)]
pub struct AccessUnit {
    pub annex_b: Vec<u8>,
    pub avcc_data: Vec<u8>,
    pub is_keyframe: bool,
    pub is_hevc: bool,
    pub param_sets: Vec<Vec<u8>>,
}

/// Stateful Annex-B stream splitter supporting both H.264 and HEVC.
/// Caches VPS/SPS/PPS, prepends cached parameter sets before standalone IDR frames,
/// groups multi-slice frames (`first_mb_in_slice == 0`), and emits 4-byte length-prefixed
/// AVCC/HVCC Access Units matching `internal/desktop/h264.go:AnnexBSplitter`.
#[derive(Debug, Clone, Default)]
pub struct AnnexBSplitter {
    is_hevc: bool,
    buf: Vec<u8>,
    vps: Vec<u8>,
    sps: Vec<u8>,
    pps: Vec<u8>,
    au_buf: Vec<u8>,
    au_avcc_buf: Vec<u8>,
    au_is_key: bool,
    au_has_slice: bool,
}

impl AnnexBSplitter {
    pub fn new(is_hevc: bool) -> Self {
        Self {
            is_hevc,
            ..Default::default()
        }
    }

    pub fn new_h264() -> Self {
        Self::new(false)
    }

    pub fn new_hevc() -> Self {
        Self::new(true)
    }

    pub fn is_hevc(&self) -> bool {
        self.is_hevc
    }

    pub fn cached_vps(&self) -> Option<&[u8]> {
        (!self.vps.is_empty()).then_some(self.vps.as_slice())
    }

    pub fn cached_sps(&self) -> Option<&[u8]> {
        (!self.sps.is_empty()).then_some(self.sps.as_slice())
    }

    pub fn cached_pps(&self) -> Option<&[u8]> {
        (!self.pps.is_empty()).then_some(self.pps.as_slice())
    }

    pub fn push(&mut self, data: &[u8]) -> Vec<AccessUnit> {
        let mut emitted = Vec::new();
        if data.is_empty() {
            return emitted;
        }
        self.buf.extend_from_slice(data);
        let mut offset = 0usize;
        loop {
            let Some((sc1, sc1_len)) = find_start_code(&self.buf, offset) else {
                if self.buf.len().saturating_sub(offset) > 4 {
                    offset = self.buf.len() - 4;
                }
                break;
            };
            let Some((sc2, _)) = find_start_code(&self.buf, sc1 + sc1_len) else {
                offset = sc1;
                break;
            };
            let nal = self.buf[sc1 + sc1_len..sc2].to_vec();
            self.handle_nal(&nal, &mut emitted);
            offset = sc2;
        }
        self.compact_buf(offset);
        emitted
    }

    pub fn flush(&mut self) -> Vec<AccessUnit> {
        let mut emitted = Vec::new();
        if let Some((sc1, sc1_len)) = find_start_code(&self.buf, 0) {
            if sc1 + sc1_len < self.buf.len() {
                let nal = self.buf[sc1 + sc1_len..].to_vec();
                self.buf.clear();
                self.handle_nal(&nal, &mut emitted);
            }
        }
        if let Some(au) = self.flush_au() {
            emitted.push(au);
        }
        emitted
    }

    fn compact_buf(&mut self, offset: usize) {
        if offset == 0 {
            return;
        }
        if offset >= self.buf.len() {
            self.buf.clear();
        } else {
            self.buf.drain(..offset);
        }
    }

    fn is_first_h264_slice(nal: &[u8]) -> bool {
        // H.264 slice header starts with Exp-Golomb `first_mb_in_slice`;
        // value 0 is encoded as a single leading '1' bit -> MSB (0x80) set.
        nal.len() <= 1 || (nal[1] & 0x80) != 0
    }

    fn is_first_hevc_slice(nal: &[u8]) -> bool {
        // HEVC slice segment header starts with `first_slice_segment_in_pic_flag` (1 bit) -> MSB (0x80) of byte 2.
        nal.len() <= 2 || (nal[2] & 0x80) != 0
    }

    fn append_annex_b_nal(&mut self, nal: &[u8]) {
        self.au_buf.extend_from_slice(&[0x00, 0x00, 0x00, 0x01]);
        self.au_buf.extend_from_slice(nal);
    }

    fn append_avcc_nal(&mut self, nal: &[u8]) {
        self.au_avcc_buf
            .extend_from_slice(&(nal.len() as u32).to_be_bytes());
        self.au_avcc_buf.extend_from_slice(nal);
    }

    fn handle_nal(&mut self, nal: &[u8], out: &mut Vec<AccessUnit>) {
        if nal.is_empty() {
            return;
        }
        if self.is_hevc {
            self.handle_hevc_nal(nal, out);
            return;
        }
        let nal_type = nal[0] & 0x1F;
        match nal_type {
            7 => {
                if self.au_has_slice {
                    if let Some(au) = self.flush_au() {
                        out.push(au);
                    }
                }
                self.sps = nal.to_vec();
            }
            8 => {
                if self.au_has_slice {
                    if let Some(au) = self.flush_au() {
                        out.push(au);
                    }
                }
                self.pps = nal.to_vec();
            }
            9 => {
                if self.au_has_slice {
                    if let Some(au) = self.flush_au() {
                        out.push(au);
                    }
                }
            }
            5 => {
                if self.au_has_slice && Self::is_first_h264_slice(nal) {
                    if let Some(au) = self.flush_au() {
                        out.push(au);
                    }
                }
                if !self.au_has_slice {
                    if !self.sps.is_empty() {
                        let sps = self.sps.clone();
                        self.append_annex_b_nal(&sps);
                    }
                    if !self.pps.is_empty() {
                        let pps = self.pps.clone();
                        self.append_annex_b_nal(&pps);
                    }
                    self.au_is_key = true;
                }
                self.append_annex_b_nal(nal);
                self.append_avcc_nal(nal);
                self.au_has_slice = true;
            }
            1 => {
                if self.au_has_slice && Self::is_first_h264_slice(nal) {
                    if let Some(au) = self.flush_au() {
                        out.push(au);
                    }
                }
                if !self.au_has_slice {
                    self.au_is_key = false;
                }
                self.append_annex_b_nal(nal);
                self.append_avcc_nal(nal);
                self.au_has_slice = true;
            }
            _ => {
                if self.au_has_slice {
                    self.append_annex_b_nal(nal);
                    self.append_avcc_nal(nal);
                }
            }
        }
    }

    fn handle_hevc_nal(&mut self, nal: &[u8], out: &mut Vec<AccessUnit>) {
        if nal.len() < 2 {
            return;
        }
        let nal_type = (nal[0] >> 1) & 0x3F;
        match nal_type {
            32 => {
                if self.au_has_slice {
                    if let Some(au) = self.flush_au() {
                        out.push(au);
                    }
                }
                self.vps = nal.to_vec();
            }
            33 => {
                if self.au_has_slice {
                    if let Some(au) = self.flush_au() {
                        out.push(au);
                    }
                }
                self.sps = nal.to_vec();
            }
            34 => {
                if self.au_has_slice {
                    if let Some(au) = self.flush_au() {
                        out.push(au);
                    }
                }
                self.pps = nal.to_vec();
            }
            35 => {
                if self.au_has_slice {
                    if let Some(au) = self.flush_au() {
                        out.push(au);
                    }
                }
            }
            16..=21 => {
                if self.au_has_slice && Self::is_first_hevc_slice(nal) {
                    if let Some(au) = self.flush_au() {
                        out.push(au);
                    }
                }
                if !self.au_has_slice {
                    if !self.vps.is_empty() {
                        let vps = self.vps.clone();
                        self.append_annex_b_nal(&vps);
                    }
                    if !self.sps.is_empty() {
                        let sps = self.sps.clone();
                        self.append_annex_b_nal(&sps);
                    }
                    if !self.pps.is_empty() {
                        let pps = self.pps.clone();
                        self.append_annex_b_nal(&pps);
                    }
                    self.au_is_key = true;
                }
                self.append_annex_b_nal(nal);
                self.append_avcc_nal(nal);
                self.au_has_slice = true;
            }
            0..=9 => {
                if self.au_has_slice && Self::is_first_hevc_slice(nal) {
                    if let Some(au) = self.flush_au() {
                        out.push(au);
                    }
                }
                if !self.au_has_slice {
                    self.au_is_key = false;
                }
                self.append_annex_b_nal(nal);
                self.append_avcc_nal(nal);
                self.au_has_slice = true;
            }
            _ => {
                if self.au_has_slice {
                    self.append_annex_b_nal(nal);
                    self.append_avcc_nal(nal);
                }
            }
        }
    }

    fn flush_au(&mut self) -> Option<AccessUnit> {
        if !self.au_has_slice || self.au_buf.is_empty() {
            self.au_buf.clear();
            self.au_avcc_buf.clear();
            self.au_is_key = false;
            self.au_has_slice = false;
            return None;
        }
        let annex_b = std::mem::take(&mut self.au_buf);
        let avcc_data = std::mem::take(&mut self.au_avcc_buf);
        let is_keyframe = self.au_is_key;
        self.au_is_key = false;
        self.au_has_slice = false;

        let mut param_sets = Vec::new();
        if is_keyframe {
            if self.is_hevc && !self.vps.is_empty() {
                param_sets.push(self.vps.clone());
            }
            if !self.sps.is_empty() {
                param_sets.push(self.sps.clone());
            }
            if !self.pps.is_empty() {
                param_sets.push(self.pps.clone());
            }
        }

        Some(AccessUnit {
            annex_b,
            avcc_data,
            is_keyframe,
            is_hevc: self.is_hevc,
            param_sets,
        })
    }

    /// Converts an Annex-B bitstream through this stateful splitter into Desktop v2 wire packets
    /// whose video payloads are 4-byte length-prefixed AVCC/HVCC Access Units.
    pub fn fragment_to_v2(
        &mut self,
        bitstream: &[u8],
        meta: FrameMeta,
        mtu: usize,
        emit_config: bool,
        flush_trailing: bool,
    ) -> Result<FragmentationOutput, H264Error> {
        if bitstream.is_empty() {
            return Err(H264Error::EmptyInput);
        }
        let max_payload = if mtu == 0 {
            usize::MAX
        } else if mtu < MIN_SAFE_MTU {
            return Err(H264Error::InvalidMtu(format!(
                "mtu ({mtu}) must be 0 or >= {MIN_SAFE_MTU}"
            )));
        } else {
            mtu - V2_FRAME_HEADER_LEN
        };

        let mut aus = self.push(bitstream);
        if flush_trailing {
            aus.extend(self.flush());
        }

        let has_config_pkt = emit_config && !self.sps.is_empty() && !self.pps.is_empty();
        let mut total_packets: usize = usize::from(has_config_pkt);
        for au in &aus {
            if au.avcc_data.is_empty() {
                continue;
            }
            let frags = if au.avcc_data.len() <= max_payload {
                1
            } else {
                au.avcc_data.len().div_ceil(max_payload)
            };
            total_packets = total_packets.saturating_add(frags);
            if total_packets > MAX_FRAGMENT_PACKETS {
                return Err(H264Error::InvalidMtu(format!(
                    "fragmented packet count ({total_packets}) exceeds limit {MAX_FRAGMENT_PACKETS}"
                )));
            }
        }

        let codec_wire = if self.is_hevc {
            CODEC_WIRE_HEVC
        } else {
            CODEC_WIRE_H264
        };
        let mut packets = Vec::new();
        let mut next_seq = meta.base_seq;
        let mut codec_string = None;
        let mut config_emitted = false;

        if !self.sps.is_empty() && !self.pps.is_empty() {
            let cfg_res = if self.is_hevc {
                build_hvcc_config(&self.vps, &self.sps, &self.pps)
            } else {
                build_avcc_config(&self.sps, &self.pps)
            };
            if emit_config {
                let (desc, cs) = cfg_res?;
                codec_string = Some(cs.clone());
                let mut ps_refs: Vec<&[u8]> = Vec::new();
                if self.is_hevc && !self.vps.is_empty() {
                    ps_refs.push(self.vps.as_slice());
                }
                ps_refs.push(self.sps.as_slice());
                ps_refs.push(self.pps.as_slice());
                let cfg_payload =
                    encode_codec_config_v2_payload_for_codec(codec_wire, &cs, &desc, &ps_refs);
                let wire = encode_v2_wire_packet(
                    V2_MSG_CODEC_CONFIG,
                    codec_wire,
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
                    codec: codec_wire,
                    flags: FLAG_CONFIG_INCLUDED,
                    nal_type: if self.is_hevc { 33 } else { NaluType::Sps.raw_id() },
                    is_keyframe: false,
                    fragment_index: 0,
                    fragment_count: 1,
                    payload_len: cfg_payload.len(),
                    wire_bytes: wire,
                });
                next_seq = next_seq.wrapping_add(1);
                config_emitted = true;
            } else if let Ok((_, cs)) = cfg_res {
                codec_string = Some(cs);
            }
        }

        let _ = config_emitted;
        for au in &aus {
            if au.avcc_data.is_empty() {
                continue;
            }
            let flags = if au.is_keyframe { FLAG_IDR } else { 0 };
            let chunks: Vec<&[u8]> = if au.avcc_data.len() <= max_payload {
                vec![au.avcc_data.as_slice()]
            } else {
                au.avcc_data.chunks(max_payload).collect()
            };
            let frag_count = chunks.len();
            let primary_nal_type = if au.avcc_data.len() >= 5 {
                if self.is_hevc {
                    (au.avcc_data[4] >> 1) & 0x3F
                } else {
                    au.avcc_data[4] & 0x1F
                }
            } else {
                0
            };
            for (frag_idx, chunk) in chunks.into_iter().enumerate() {
                let wire = encode_v2_wire_packet(
                    V2_MSG_VIDEO_FRAME,
                    codec_wire,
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
                    codec: codec_wire,
                    flags,
                    nal_type: primary_nal_type,
                    is_keyframe: au.is_keyframe,
                    fragment_index: frag_idx,
                    fragment_count: frag_count,
                    payload_len: chunk.len(),
                    wire_bytes: wire,
                });
                next_seq = next_seq.wrapping_add(1);
            }
        }

        Ok(FragmentationOutput {
            nalus: Vec::new(),
            codec_string,
            packets,
        })
    }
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
    } else if mtu < MIN_SAFE_MTU {
        return Err(H264Error::InvalidMtu(format!(
            "mtu ({mtu}) must be 0 or >= {MIN_SAFE_MTU}"
        )));
    } else {
        mtu - V2_FRAME_HEADER_LEN
    };

    let nalus = split_annex_b(bitstream);
    if nalus.is_empty() {
        return Err(H264Error::EmptyInput);
    }

    let sps = nalus.iter().find(|n| n.nal_type == NaluType::Sps);
    let pps = nalus.iter().find(|n| n.nal_type == NaluType::Pps);
    let mut total_packets: usize = usize::from(emit_config && sps.is_some() && pps.is_some());
    for nal in &nalus {
        if matches!(nal.nal_type, NaluType::Sps | NaluType::Pps | NaluType::Aud) {
            continue;
        }
        let frags = if nal.data.len() <= max_payload {
            1
        } else {
            nal.data.len().div_ceil(max_payload)
        };
        total_packets = total_packets.saturating_add(frags);
        if total_packets > MAX_FRAGMENT_PACKETS {
            return Err(H264Error::InvalidMtu(format!(
                "fragmented packet count ({total_packets}) exceeds limit {MAX_FRAGMENT_PACKETS}"
            )));
        }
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
        let mut stream = Vec::new();
        // 4-byte start code + SPS (type 7)
        stream.extend_from_slice(&[0x00, 0x00, 0x00, 0x01, 0x67, 0x64, 0x00, 0x28, 0xAC]);
        // 4-byte start code + PPS (type 8)
        stream.extend_from_slice(&[0x00, 0x00, 0x00, 0x01, 0x68, 0xCE, 0x38, 0x80]);
        // 4-byte start code + IDR (type 5), 500 bytes
        stream.extend_from_slice(&[0x00, 0x00, 0x00, 0x01, 0x65]);
        stream.extend((0usize..499usize).map(|i| ((i * 3 + 1) & 0xFF) as u8));
        // 3-byte start code + non-IDR (type 1), 20 bytes
        stream.extend_from_slice(&[0x00, 0x00, 0x01, 0x41]);
        stream.extend((0u8..19u8).map(|i| i.wrapping_add(0x10)));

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
        // MTU = 256 => max payload = 220 bytes => 500-byte IDR splits into 3 fragments (220, 220, 60)
        let out = fragment_annex_b_to_v2(&stream, meta, 256, true).unwrap();
        assert_eq!(out.codec_string.as_deref(), Some("avc1.640028"));
        // 1 config packet + 3 IDR fragments + 1 non-IDR packet = 5 packets
        assert_eq!(out.packets.len(), 5);

        assert_eq!(out.packets[0].msg_type, V2_MSG_CODEC_CONFIG);
        assert_eq!(out.packets[0].flags, FLAG_CONFIG_INCLUDED);
        assert_eq!(out.packets[0].seq, 100);

        let mut reassembled_idr = Vec::new();
        for (i, pkt) in out.packets[1..4].iter().enumerate() {
            assert!(pkt.wire_bytes.len() <= 256);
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
        assert_eq!(reassembled_idr.len(), 500);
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
    fn tiny_mtu_and_excessive_packet_count_are_rejected() {
        let stream = sample_stream();
        // Tiny MTU (37 and 255) rejected in both stateless and stateful AVCC paths
        assert!(matches!(
            fragment_annex_b_to_v2(&stream, FrameMeta::default(), 37, true),
            Err(H264Error::InvalidMtu(_))
        ));
        assert!(matches!(
            fragment_annex_b_to_v2(&stream, FrameMeta::default(), 255, true),
            Err(H264Error::InvalidMtu(_))
        ));
        let mut splitter = AnnexBSplitter::new_h264();
        assert!(matches!(
            splitter.fragment_to_v2(&stream, FrameMeta::default(), 37, true, true),
            Err(H264Error::InvalidMtu(_))
        ));

        // Packet count > MAX_FRAGMENT_PACKETS (65_535) rejected before allocation
        // At mtu = 256 (max_payload = 220), 65_536 * 220 = ~14.42 MiB exceeds cap
        let mut huge = Vec::with_capacity(4 + 1 + 65_536 * 220);
        huge.extend_from_slice(&[0x00, 0x00, 0x00, 0x01, 0x65]);
        huge.resize(4 + 1 + 65_536 * 220, 0xAA);
        assert!(matches!(
            fragment_annex_b_to_v2(&huge, FrameMeta::default(), 256, false),
            Err(H264Error::InvalidMtu(_))
        ));
        let mut splitter2 = AnnexBSplitter::new_h264();
        assert!(matches!(
            splitter2.fragment_to_v2(&huge, FrameMeta::default(), 256, false, true),
            Err(H264Error::InvalidMtu(_))
        ));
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

    #[test]
    fn stateful_h264_splitter_caches_sps_pps_groups_multislices_and_outputs_avcc() {
        let mut splitter = AnnexBSplitter::new_h264();
        let sps = [0x67u8, 0x64, 0x00, 0x28, 0xAC];
        let pps = [0x68u8, 0xCE, 0x38, 0x80];
        // IDR slice 1: first_mb_in_slice=0 -> 0x88 (MSB 0x80 set)
        let idr_s1 = [0x65u8, 0x88, 0x84, 0x11, 0x22];
        // IDR slice 2 (continuation of same frame): first_mb_in_slice != 0 -> 0x24 (MSB 0x80 clear)
        let idr_s2 = [0x65u8, 0x24, 0x33, 0x44];
        // Standalone subsequent IDR (no SPS/PPS resent)
        let idr2 = [0x65u8, 0x88, 0x99, 0xAA, 0xBB];
        // Non-IDR P-frame
        let pframe = [0x41u8, 0x9A, 0x55, 0x66];

        let mut chunk1 = Vec::new();
        for n in [&sps[..], &pps[..], &idr_s1[..], &idr_s2[..]] {
            chunk1.extend_from_slice(&[0, 0, 0, 1]);
            chunk1.extend_from_slice(n);
        }
        // Push chunk1 followed by standalone IDR2 + P-frame in chunk2
        let mut chunk2 = Vec::new();
        for n in [&idr2[..], &pframe[..]] {
            chunk2.extend_from_slice(&[0, 0, 0, 1]);
            chunk2.extend_from_slice(n);
        }

        let mut aus = splitter.push(&chunk1);
        aus.extend(splitter.push(&chunk2));
        aus.extend(splitter.flush());

        assert_eq!(aus.len(), 3, "expected 3 AUs (multi-slice IDR, standalone IDR, P-frame)");
        // AU 0: grouped multi-slice IDR with 2 NALUs in AVCC
        assert!(aus[0].is_keyframe);
        assert!(validate_avcc_access_unit(&aus[0].avcc_data));
        assert_eq!(aus[0].avcc_data.len(), 4 + idr_s1.len() + 4 + idr_s2.len());
        assert_eq!(aus[0].param_sets.len(), 2);

        // AU 1: standalone IDR has cached SPS + PPS prepended in Annex-B and param_sets populated
        assert!(aus[1].is_keyframe);
        assert!(validate_avcc_access_unit(&aus[1].avcc_data));
        assert_eq!(aus[1].param_sets.len(), 2);
        assert_eq!(aus[1].param_sets[0], sps);
        assert_eq!(aus[1].param_sets[1], pps);
        let reparsed = split_annex_b(&aus[1].annex_b);
        assert_eq!(reparsed.len(), 3);
        assert_eq!(reparsed[0].nal_type, NaluType::Sps);
        assert_eq!(reparsed[1].nal_type, NaluType::Pps);
        assert_eq!(reparsed[2].nal_type, NaluType::Idr);

        // AU 2: P-frame
        assert!(!aus[2].is_keyframe);
        assert!(validate_avcc_access_unit(&aus[2].avcc_data));
        assert!(aus[2].param_sets.is_empty());

        // Verify v2 wire packets carry valid AVCC Access Units
        let mut s2 = AnnexBSplitter::new_h264();
        let mut full = chunk1;
        full.extend_from_slice(&chunk2);
        let out = s2
            .fragment_to_v2(&full, FrameMeta::default(), 0, true, true)
            .unwrap();
        assert_eq!(out.codec_string.as_deref(), Some("avc1.640028"));
        assert_eq!(out.packets.len(), 4); // 1 config + 3 AU frames
        for pkt in &out.packets[1..] {
            let (hdr, payload) = decode_v2_wire_packet(&pkt.wire_bytes).unwrap();
            assert_eq!(hdr.msg_type, V2_MSG_VIDEO_FRAME);
            assert!(
                validate_avcc_access_unit(payload),
                "v2 video payload must be valid 4-byte length-prefixed AVCC AU"
            );
        }
    }

    #[test]
    fn stateful_hevc_splitter_and_hvcc_config() {
        // Valid minimal HEVC VPS (type 32 -> 0x40), SPS (type 33 -> 0x42), PPS (type 34 -> 0x44)
        let vps = [0x40u8, 0x01, 0x0C, 0x01, 0xFF, 0xFF, 0x01, 0x60];
        // Minimal 16-byte HEVC SPS with Main profile (1), tier 0 (L), level 120 (0x78)
        let sps = [
            0x42u8, 0x01, // NAL header (type 33)
            0x01, // vps_id=0, max_sub_layers_minus1=0, temporal_id_nesting=1
            0x01, // profile_space=0, tier=0, profile_idc=1
            0x60, 0x00, 0x00, 0x00, // profile_compatibility_flags
            0x90, 0x00, 0x00, 0x00, 0x00, 0x00, // constraint_indicator_flags
            0x78, // level_idc = 120
            0xA0, // trailing bits
        ];
        let pps = [0x44u8, 0x01, 0xC1, 0x73, 0xD1, 0x89];
        // HEVC IDR_W_RADL (type 19 -> (19 << 1) = 0x26), byte2 MSB 0x80 = first slice
        let idr_s1 = [0x26u8, 0x01, 0xAF, 0x11, 0x22];
        // HEVC IDR slice 2 (continuation, byte2 MSB 0x80 clear)
        let idr_s2 = [0x26u8, 0x01, 0x2F, 0x33, 0x44];
        // HEVC TRAIL_R (type 1 -> 0x02), byte2 MSB 0x80 = first slice
        let trail = [0x02u8, 0x01, 0xD0, 0x55, 0x66];

        let (hvcc, codec_str) = build_hvcc_config(&vps, &sps, &pps).unwrap();
        assert_eq!(hvcc[0], 0x01);
        assert!(
            codec_str.starts_with("hvc1.1."),
            "unexpected HEVC codec string: {codec_str}"
        );

        let mut stream = Vec::new();
        for n in [&vps[..], &sps[..], &pps[..], &idr_s1[..], &idr_s2[..], &trail[..]] {
            stream.extend_from_slice(&[0, 0, 0, 1]);
            stream.extend_from_slice(n);
        }

        let mut splitter = AnnexBSplitter::new_hevc();
        let out = splitter
            .fragment_to_v2(&stream, FrameMeta::default(), 0, true, true)
            .unwrap();
        assert_eq!(out.codec_string.as_deref(), Some(codec_str.as_str()));
        assert_eq!(out.packets.len(), 3); // 1 HEVC config + 1 multi-slice IDR + 1 TRAIL_R
        assert_eq!(out.packets[0].codec, CODEC_WIRE_HEVC);
        assert_eq!(out.packets[0].msg_type, V2_MSG_CODEC_CONFIG);
        for pkt in &out.packets[1..] {
            let (hdr, payload) = decode_v2_wire_packet(&pkt.wire_bytes).unwrap();
            assert_eq!(hdr.codec, CODEC_WIRE_HEVC);
            assert!(validate_avcc_access_unit(payload));
        }

        // Verify malformed AVCC payloads are rejected
        assert!(!validate_avcc_access_unit(&[]));
        assert!(!validate_avcc_access_unit(&[0, 0, 0, 0]));
        assert!(!validate_avcc_access_unit(&[0, 0, 0, 10, 0x65]));
    }
}
