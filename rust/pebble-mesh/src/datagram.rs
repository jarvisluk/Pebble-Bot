use std::collections::HashMap;
use std::fmt;
use std::time::{Duration, Instant};

use bytes::{BufMut, Bytes, BytesMut};

use crate::MeshError;

pub const DATAGRAM_FLAG_KEYFRAME: u8 = 1 << 0;
pub const DATAGRAM_HEADER_SIZE: usize = 12;
pub const MAX_DATAGRAM_PAYLOAD: usize = 1180;
pub const MAX_DATAGRAM_SIZE: usize = DATAGRAM_HEADER_SIZE + MAX_DATAGRAM_PAYLOAD;

const DEFAULT_MAX_PENDING_FRAMES: usize = 32;
const DEFAULT_FRAME_TIMEOUT: Duration = Duration::from_millis(150);
const DEFAULT_MAX_FRAME_BYTES: usize = 4 * 1024 * 1024;

/// RFC 9221 QUIC Datagram kind byte (`0x10..0x12`), matching Go `internal/mesh/datagram.go`.
#[derive(Clone, Copy, Debug, PartialEq, Eq, Hash)]
#[repr(u8)]
pub enum DatagramKind {
    VideoNalu = 0x10,
    InputEvent = 0x11,
    VideoPli = 0x12,
}

impl DatagramKind {
    pub fn from_byte(b: u8) -> Result<Self, MeshError> {
        match b {
            0x10 => Ok(Self::VideoNalu),
            0x11 => Ok(Self::InputEvent),
            0x12 => Ok(Self::VideoPli),
            other => Err(MeshError::InvalidDatagram(format!(
                "unsupported kind 0x{other:02x}"
            ))),
        }
    }

    pub fn as_byte(self) -> u8 {
        self as u8
    }

    pub fn name(self) -> &'static str {
        match self {
            Self::VideoNalu => "video_nalu",
            Self::InputEvent => "input_event",
            Self::VideoPli => "video_pli",
        }
    }
}

impl fmt::Display for DatagramKind {
    fn fmt(&self, f: &mut fmt::Formatter<'_>) -> fmt::Result {
        f.write_str(self.name())
    }
}

/// 12-byte big-endian RFC 9221 QUIC Datagram header matching Go `DatagramHeader`.
///
/// Layout:
/// - `[0]`: `kind` (`u8`)
/// - `[1..5]`: `frame_id` (`u32` BE)
/// - `[5..7]`: `frag_idx` (`u16` BE)
/// - `[7..9]`: `frag_total` (`u16` BE)
/// - `[9]`: `flags` (`u8`)
/// - `[10..12]`: `display_slot` (`u16` BE)
#[derive(Clone, Copy, Debug, PartialEq, Eq)]
pub struct DatagramHeader {
    pub kind: DatagramKind,
    pub frame_id: u32,
    pub frag_idx: u16,
    pub frag_total: u16,
    pub flags: u8,
    pub display_slot: u16,
}

impl DatagramHeader {
    pub fn is_keyframe(&self) -> bool {
        (self.flags & DATAGRAM_FLAG_KEYFRAME) != 0
    }

    pub fn validate(&self) -> Result<(), MeshError> {
        if self.frag_total == 0 {
            return Err(MeshError::InvalidDatagram("frag_total must be >= 1".into()));
        }
        if self.frag_idx >= self.frag_total {
            return Err(MeshError::InvalidDatagram(format!(
                "frag_idx {} >= frag_total {}",
                self.frag_idx, self.frag_total
            )));
        }
        Ok(())
    }
}

pub fn encode_datagram(hdr: DatagramHeader, payload: &[u8]) -> Result<Vec<u8>, MeshError> {
    hdr.validate()?;
    if payload.len() > MAX_DATAGRAM_PAYLOAD {
        return Err(MeshError::DatagramTooLarge(format!(
            "got {} bytes, max {}",
            payload.len(),
            MAX_DATAGRAM_PAYLOAD
        )));
    }
    let mut buf = Vec::with_capacity(DATAGRAM_HEADER_SIZE + payload.len());
    buf.push(hdr.kind.as_byte());
    buf.extend_from_slice(&hdr.frame_id.to_be_bytes());
    buf.extend_from_slice(&hdr.frag_idx.to_be_bytes());
    buf.extend_from_slice(&hdr.frag_total.to_be_bytes());
    buf.push(hdr.flags);
    buf.extend_from_slice(&hdr.display_slot.to_be_bytes());
    buf.extend_from_slice(payload);
    Ok(buf)
}

pub fn decode_datagram(raw: &[u8]) -> Result<(DatagramHeader, &[u8]), MeshError> {
    if raw.len() < DATAGRAM_HEADER_SIZE {
        return Err(MeshError::InvalidDatagram(format!(
            "truncated header ({} bytes)",
            raw.len()
        )));
    }
    let payload = &raw[DATAGRAM_HEADER_SIZE..];
    if payload.len() > MAX_DATAGRAM_PAYLOAD {
        return Err(MeshError::DatagramTooLarge(format!(
            "payload {} > {}",
            payload.len(),
            MAX_DATAGRAM_PAYLOAD
        )));
    }
    let kind = DatagramKind::from_byte(raw[0])?;
    let hdr = DatagramHeader {
        kind,
        frame_id: u32::from_be_bytes([raw[1], raw[2], raw[3], raw[4]]),
        frag_idx: u16::from_be_bytes([raw[5], raw[6]]),
        frag_total: u16::from_be_bytes([raw[7], raw[8]]),
        flags: raw[9],
        display_slot: u16::from_be_bytes([raw[10], raw[11]]),
    };
    hdr.validate()?;
    Ok((hdr, payload))
}

/// Zero-copy decode of an RFC 9221 QUIC datagram from `Bytes`, returning the parsed
/// header and a sliced `Bytes` payload without copying.
pub fn decode_datagram_bytes(raw: Bytes) -> Result<(DatagramHeader, Bytes), MeshError> {
    let (hdr, _) = decode_datagram(&raw)?;
    let payload = raw.slice(DATAGRAM_HEADER_SIZE..);
    Ok((hdr, payload))
}

fn write_datagram_into(buf: &mut BytesMut, hdr: DatagramHeader, payload: &[u8]) {
    buf.put_u8(hdr.kind.as_byte());
    buf.put_u32(hdr.frame_id);
    buf.put_u16(hdr.frag_idx);
    buf.put_u16(hdr.frag_total);
    buf.put_u8(hdr.flags);
    buf.put_u16(hdr.display_slot);
    buf.put_slice(payload);
}

/// Fragments a frame payload into `<= max_payload` RFC 9221 datagrams backed by a single
/// contiguous `BytesMut` slab (one allocation for all fragments).
pub fn fragment_datagram_bytes(
    kind: DatagramKind,
    frame_id: u32,
    flags: u8,
    display_slot: u16,
    payload: &[u8],
    max_payload: usize,
) -> Result<Vec<Bytes>, MeshError> {
    let chunk_size = if max_payload == 0 {
        MAX_DATAGRAM_PAYLOAD
    } else {
        max_payload
    };
    if chunk_size > MAX_DATAGRAM_PAYLOAD {
        return Err(MeshError::DatagramTooLarge(format!(
            "max_payload {chunk_size} exceeds {MAX_DATAGRAM_PAYLOAD}"
        )));
    }
    if payload.is_empty() {
        let mut slab = BytesMut::with_capacity(DATAGRAM_HEADER_SIZE);
        let hdr = DatagramHeader {
            kind,
            frame_id,
            frag_idx: 0,
            frag_total: 1,
            flags,
            display_slot,
        };
        hdr.validate()?;
        write_datagram_into(&mut slab, hdr, &[]);
        return Ok(vec![slab.freeze()]);
    }
    let total = payload.len().div_ceil(chunk_size);
    if total > u16::MAX as usize {
        return Err(MeshError::DatagramTooLarge(format!(
            "frame requires {total} fragments (max {})",
            u16::MAX
        )));
    }
    let mut slab = BytesMut::with_capacity(total * DATAGRAM_HEADER_SIZE + payload.len());
    let mut packets = Vec::with_capacity(total);
    for (i, chunk) in payload.chunks(chunk_size).enumerate() {
        let hdr = DatagramHeader {
            kind,
            frame_id,
            frag_idx: i as u16,
            frag_total: total as u16,
            flags,
            display_slot,
        };
        hdr.validate()?;
        write_datagram_into(&mut slab, hdr, chunk);
        packets.push(slab.split().freeze());
    }
    Ok(packets)
}

/// Fragments a frame payload into `<= max_payload` RFC 9221 datagrams using a single
/// `BytesMut` staging slab.
pub fn fragment_datagram(
    kind: DatagramKind,
    frame_id: u32,
    flags: u8,
    display_slot: u16,
    payload: &[u8],
    max_payload: usize,
) -> Result<Vec<Vec<u8>>, MeshError> {
    let packets =
        fragment_datagram_bytes(kind, frame_id, flags, display_slot, payload, max_payload)?;
    Ok(packets.into_iter().map(|b| b.to_vec()).collect())
}

#[derive(Clone, Debug, PartialEq, Eq)]
pub struct PliNotification {
    pub display_slot: u16,
    pub lost_frame_id: u32,
    pub reason: &'static str,
}

#[derive(Clone, Debug)]
pub struct ReassemblerConfig {
    pub max_pending_frames: usize,
    pub frame_timeout: Duration,
    pub max_frame_bytes: usize,
}

impl Default for ReassemblerConfig {
    fn default() -> Self {
        Self {
            max_pending_frames: DEFAULT_MAX_PENDING_FRAMES,
            frame_timeout: DEFAULT_FRAME_TIMEOUT,
            max_frame_bytes: DEFAULT_MAX_FRAME_BYTES,
        }
    }
}

#[derive(Clone, Debug, PartialEq, Eq)]
pub struct ReassembledFrame {
    pub kind: DatagramKind,
    pub frame_id: u32,
    pub flags: u8,
    pub display_slot: u16,
    pub keyframe: bool,
    pub payload: Vec<u8>,
}

#[derive(Clone, Copy, Debug, Default, PartialEq, Eq)]
pub struct ReassemblerStats {
    pub completed: u64,
    pub dropped: u64,
    pub pli_triggered: u64,
    pub pending: usize,
}

#[derive(Clone, Copy, Debug, PartialEq, Eq, Hash)]
struct FrameKey {
    display_slot: u16,
    kind: DatagramKind,
    frame_id: u32,
}

#[derive(Clone, Copy, Debug, PartialEq, Eq, Hash)]
struct SlotKey {
    display_slot: u16,
    kind: DatagramKind,
}

struct PendingFrame {
    flags: u8,
    frag_total: u16,
    received_frags: usize,
    total_bytes: usize,
    first_seen: Instant,
    frags: Vec<Option<Bytes>>,
}

/// Stateful reassembler for fragmented RFC 9221 QUIC datagrams.
pub struct DatagramReassembler {
    max_pending_frames: usize,
    frame_timeout: Duration,
    max_frame_bytes: usize,
    pending: HashMap<FrameKey, PendingFrame>,
    last_done_frame: HashMap<SlotKey, u32>,
    completed: u64,
    dropped: u64,
    pli_triggered: u64,
}

impl DatagramReassembler {
    pub fn new(cfg: ReassemblerConfig) -> Self {
        Self {
            max_pending_frames: if cfg.max_pending_frames == 0 {
                DEFAULT_MAX_PENDING_FRAMES
            } else {
                cfg.max_pending_frames
            },
            frame_timeout: if cfg.frame_timeout.is_zero() {
                DEFAULT_FRAME_TIMEOUT
            } else {
                cfg.frame_timeout
            },
            max_frame_bytes: if cfg.max_frame_bytes == 0 {
                DEFAULT_MAX_FRAME_BYTES
            } else {
                cfg.max_frame_bytes
            },
            pending: HashMap::new(),
            last_done_frame: HashMap::new(),
            completed: 0,
            dropped: 0,
            pli_triggered: 0,
        }
    }

    pub fn push(
        &mut self,
        raw: &[u8],
    ) -> Result<(Option<ReassembledFrame>, Vec<PliNotification>), MeshError> {
        let (hdr, payload) = decode_datagram(raw)?;
        self.push_decoded_at(hdr, payload, Instant::now())
    }

    /// Zero-copy ingress path for `Bytes` datagrams received directly from `quinn::Connection::read_datagram`.
    pub fn push_bytes(
        &mut self,
        raw: Bytes,
    ) -> Result<(Option<ReassembledFrame>, Vec<PliNotification>), MeshError> {
        self.push_bytes_at(raw, Instant::now())
    }

    /// Zero-copy ingress path for `Bytes` datagrams with an explicit timestamp.
    pub fn push_bytes_at(
        &mut self,
        raw: Bytes,
        now: Instant,
    ) -> Result<(Option<ReassembledFrame>, Vec<PliNotification>), MeshError> {
        let (hdr, payload) = decode_datagram_bytes(raw)?;
        self.push_decoded_bytes_at(hdr, payload, now)
    }

    pub fn push_decoded_at(
        &mut self,
        hdr: DatagramHeader,
        payload: &[u8],
        now: Instant,
    ) -> Result<(Option<ReassembledFrame>, Vec<PliNotification>), MeshError> {
        self.push_decoded_bytes_at(hdr, Bytes::copy_from_slice(payload), now)
    }

    pub fn push_decoded_bytes_at(
        &mut self,
        hdr: DatagramHeader,
        payload: Bytes,
        now: Instant,
    ) -> Result<(Option<ReassembledFrame>, Vec<PliNotification>), MeshError> {
        hdr.validate()?;
        if payload.len() > MAX_DATAGRAM_PAYLOAD {
            return Err(MeshError::DatagramTooLarge(format!(
                "payload {} > {}",
                payload.len(),
                MAX_DATAGRAM_PAYLOAD
            )));
        }
        let max_frags = self.max_frame_bytes.div_ceil(MAX_DATAGRAM_PAYLOAD).max(1);
        if hdr.frag_total as usize > max_frags {
            return Err(MeshError::DatagramTooLarge(format!(
                "frag_total {} exceeds max {} for max_frame_bytes {}",
                hdr.frag_total, max_frags, self.max_frame_bytes
            )));
        }
        let mut plis = self.expire_at(now);
        let skey = SlotKey {
            display_slot: hdr.display_slot,
            kind: hdr.kind,
        };
        if hdr.kind == DatagramKind::VideoNalu {
            if let Some(&last_done) = self.last_done_frame.get(&skey) {
                if frame_id_less_or_equal(hdr.frame_id, last_done) {
                    return Ok((None, plis));
                }
            }
        }
        if hdr.frag_total == 1 {
            if payload.len() > self.max_frame_bytes {
                return Err(MeshError::DatagramTooLarge("frame exceeds max bytes".into()));
            }
            let frame = ReassembledFrame {
                kind: hdr.kind,
                frame_id: hdr.frame_id,
                flags: hdr.flags,
                display_slot: hdr.display_slot,
                keyframe: hdr.is_keyframe(),
                payload: payload.to_vec(),
            };
            plis.extend(self.on_frame_completed(skey, hdr));
            self.completed += 1;
            return Ok((Some(frame), plis));
        }

        let fkey = FrameKey {
            display_slot: hdr.display_slot,
            kind: hdr.kind,
            frame_id: hdr.frame_id,
        };
        if !self.pending.contains_key(&fkey) {
            while self.pending.len() >= self.max_pending_frames {
                if let Some(ev) = self.evict_oldest() {
                    plis.push(ev);
                } else {
                    break;
                }
            }
            self.pending.insert(
                fkey,
                PendingFrame {
                    flags: hdr.flags,
                    frag_total: hdr.frag_total,
                    received_frags: 0,
                    total_bytes: 0,
                    first_seen: now,
                    frags: vec![None; hdr.frag_total as usize],
                },
            );
        }

        let pf = self.pending.get_mut(&fkey).unwrap();
        if pf.frag_total != hdr.frag_total {
            return Err(MeshError::InvalidDatagram(format!(
                "conflicting frag_total for frame {} ({} vs {})",
                hdr.frame_id, hdr.frag_total, pf.frag_total
            )));
        }
        let idx = hdr.frag_idx as usize;
        if pf.frags[idx].is_none() {
            if pf.total_bytes + payload.len() > self.max_frame_bytes {
                self.pending.remove(&fkey);
                self.dropped += 1;
                if hdr.kind == DatagramKind::VideoNalu {
                    self.pli_triggered += 1;
                }
                return Err(MeshError::DatagramTooLarge(format!(
                    "frame exceeds max bytes ({})",
                    self.max_frame_bytes
                )));
            }
            pf.total_bytes += payload.len();
            pf.frags[idx] = Some(payload);
            pf.received_frags += 1;
            pf.flags |= hdr.flags;
        }
        if pf.received_frags == pf.frag_total as usize {
            let pf = self.pending.remove(&fkey).unwrap();
            let mut assembled = Vec::with_capacity(pf.total_bytes);
            for frag in pf.frags.into_iter().flatten() {
                assembled.extend_from_slice(&frag);
            }
            let frame = ReassembledFrame {
                kind: hdr.kind,
                frame_id: hdr.frame_id,
                flags: pf.flags,
                display_slot: hdr.display_slot,
                keyframe: (pf.flags & DATAGRAM_FLAG_KEYFRAME) != 0,
                payload: assembled,
            };
            plis.extend(self.on_frame_completed(
                skey,
                DatagramHeader {
                    flags: pf.flags,
                    ..hdr
                },
            ));
            self.completed += 1;
            return Ok((Some(frame), plis));
        }

        Ok((None, plis))
    }

    pub fn expire_at(&mut self, now: Instant) -> Vec<PliNotification> {
        let mut expired_keys = Vec::new();
        for (&k, pf) in &self.pending {
            if now.saturating_duration_since(pf.first_seen) >= self.frame_timeout {
                expired_keys.push(k);
            }
        }
        let mut plis = Vec::new();
        for k in expired_keys {
            self.pending.remove(&k);
            self.dropped += 1;
            if k.kind == DatagramKind::VideoNalu {
                self.pli_triggered += 1;
                plis.push(PliNotification {
                    display_slot: k.display_slot,
                    lost_frame_id: k.frame_id,
                    reason: "timeout",
                });
            }
        }
        plis
    }

    pub fn stats(&self) -> ReassemblerStats {
        ReassemblerStats {
            completed: self.completed,
            dropped: self.dropped,
            pli_triggered: self.pli_triggered,
            pending: self.pending.len(),
        }
    }

    fn evict_oldest(&mut self) -> Option<PliNotification> {
        let oldest_key = self
            .pending
            .iter()
            .min_by(|(ka, pa), (kb, pb)| {
                pa.first_seen
                    .cmp(&pb.first_seen)
                    .then_with(|| ka.frame_id.cmp(&kb.frame_id))
                    .then_with(|| ka.display_slot.cmp(&kb.display_slot))
            })
            .map(|(&k, _)| k)?;

        self.pending.remove(&oldest_key);
        self.dropped += 1;
        if oldest_key.kind == DatagramKind::VideoNalu {
            self.pli_triggered += 1;
            Some(PliNotification {
                display_slot: oldest_key.display_slot,
                lost_frame_id: oldest_key.frame_id,
                reason: "buffer_overflow",
            })
        } else {
            None
        }
    }

    fn on_frame_completed(&mut self, skey: SlotKey, hdr: DatagramHeader) -> Vec<PliNotification> {
        if hdr.kind != DatagramKind::VideoNalu {
            return Vec::new();
        }
        let mut plis = Vec::new();
        if let Some(&prev) = self.last_done_frame.get(&skey) {
            if frame_id_less(prev.wrapping_add(1), hdr.frame_id) && !hdr.is_keyframe() {
                let lost_id = prev.wrapping_add(1);
                let stale: Vec<FrameKey> = self
                    .pending
                    .keys()
                    .copied()
                    .filter(|k| {
                        k.display_slot == hdr.display_slot
                            && k.kind == DatagramKind::VideoNalu
                            && frame_id_less(k.frame_id, hdr.frame_id)
                    })
                    .collect();
                for k in stale {
                    self.pending.remove(&k);
                    self.dropped += 1;
                }
                self.pli_triggered += 1;
                plis.push(PliNotification {
                    display_slot: hdr.display_slot,
                    lost_frame_id: lost_id,
                    reason: "frame_gap",
                });
            } else if hdr.is_keyframe() {
                let stale: Vec<FrameKey> = self
                    .pending
                    .keys()
                    .copied()
                    .filter(|k| {
                        k.display_slot == hdr.display_slot
                            && k.kind == DatagramKind::VideoNalu
                            && frame_id_less(k.frame_id, hdr.frame_id)
                    })
                    .collect();
                for k in stale {
                    self.pending.remove(&k);
                    self.dropped += 1;
                }
            }
        }
        let update = match self.last_done_frame.get(&skey) {
            None => true,
            Some(&last) => frame_id_less(last, hdr.frame_id),
        };
        if update {
            self.last_done_frame.insert(skey, hdr.frame_id);
        }
        plis
    }
}

fn frame_id_less(a: u32, b: u32) -> bool {
    a != b && (a.wrapping_sub(b) as i32) < 0
}

fn frame_id_less_or_equal(a: u32, b: u32) -> bool {
    a == b || (a.wrapping_sub(b) as i32) < 0
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn exact_12_byte_wire_layout_matches_go() {
        let hdr = DatagramHeader {
            kind: DatagramKind::VideoNalu,
            frame_id: 0x0102_0304,
            frag_idx: 0x0001,
            frag_total: 0x0003,
            flags: DATAGRAM_FLAG_KEYFRAME,
            display_slot: 0x0002,
        };
        let pkt = encode_datagram(hdr, b"abc").unwrap();
        assert_eq!(pkt.len(), 15);
        assert_eq!(
            &pkt[..12],
            &[
                0x10, // kind
                0x01, 0x02, 0x03, 0x04, // frame_id BE
                0x00, 0x01, // frag_idx BE
                0x00, 0x03, // frag_total BE
                0x01, // flags (keyframe)
                0x00, 0x02, // display_slot BE
            ]
        );
        let (dec_hdr, payload) = decode_datagram(&pkt).unwrap();
        assert_eq!(dec_hdr, hdr);
        assert_eq!(payload, b"abc");
    }

    #[test]
    fn fragment_and_reassemble_out_of_order() {
        let data: Vec<u8> = (0..3000).map(|i| (i % 251) as u8).collect();
        let frags = fragment_datagram(
            DatagramKind::VideoNalu,
            42,
            DATAGRAM_FLAG_KEYFRAME,
            1,
            &data,
            1000,
        )
        .unwrap();
        assert_eq!(frags.len(), 3);

        let mut reasm = DatagramReassembler::new(ReassemblerConfig::default());
        assert!(reasm.push(&frags[2]).unwrap().0.is_none());
        assert!(reasm.push(&frags[0]).unwrap().0.is_none());
        let (done, plis) = reasm.push(&frags[1]).unwrap();
        assert!(plis.is_empty());
        let frame = done.expect("frame should complete on final fragment");
        assert_eq!(frame.frame_id, 42);
        assert_eq!(frame.display_slot, 1);
        assert!(frame.keyframe);
        assert_eq!(frame.payload, data);
    }

    #[test]
    fn rejects_excessive_frag_total_dos() {
        let mut reasm = DatagramReassembler::new(ReassemblerConfig {
            max_frame_bytes: 16 * 1024,
            ..Default::default()
        });
        let hdr = DatagramHeader {
            kind: DatagramKind::VideoNalu,
            frame_id: 1,
            frag_idx: 0,
            frag_total: u16::MAX,
            flags: 0,
            display_slot: 0,
        };
        let err = reasm
            .push_decoded_at(hdr, b"tiny", Instant::now())
            .unwrap_err();
        assert!(matches!(err, MeshError::DatagramTooLarge(_)));
        assert_eq!(reasm.stats().pending, 0);
    }

    #[test]
    fn zero_copy_bytes_slab_fragment_and_reassemble() {
        let data: Vec<u8> = (0..3500).map(|i| (i % 199) as u8).collect();
        let frags = fragment_datagram_bytes(
            DatagramKind::VideoNalu,
            77,
            DATAGRAM_FLAG_KEYFRAME,
            2,
            &data,
            1000,
        )
        .unwrap();
        assert_eq!(frags.len(), 4);

        let now = Instant::now();
        let mut reasm = DatagramReassembler::new(ReassemblerConfig::default());
        assert!(reasm.push_bytes_at(frags[3].clone(), now).unwrap().0.is_none());
        // Duplicate fragment is safely ignored
        assert!(reasm.push_bytes_at(frags[3].clone(), now).unwrap().0.is_none());
        assert!(reasm.push_bytes_at(frags[1].clone(), now).unwrap().0.is_none());
        assert!(reasm.push_bytes_at(frags[0].clone(), now).unwrap().0.is_none());
        let (done, plis) = reasm.push_bytes_at(frags[2].clone(), now).unwrap();
        assert!(plis.is_empty());
        let frame = done.expect("frame should complete on final fragment");
        assert_eq!(frame.frame_id, 77);
        assert_eq!(frame.display_slot, 2);
        assert!(frame.keyframe);
        assert_eq!(frame.payload, data);
    }
}
