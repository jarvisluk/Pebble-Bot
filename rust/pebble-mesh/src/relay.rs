use std::collections::HashMap;
use std::net::{IpAddr, SocketAddr};
use std::time::{Duration, Instant};

use hmac::{Hmac, Mac};
use sha2::Sha256;
use subtle::ConstantTimeEq;

use crate::identity::PeerId;
use crate::MeshError;

type HmacSha256 = Hmac<Sha256>;

pub const RELAY_TYPE_REGISTER: u8 = 0x01;
pub const RELAY_TYPE_FORWARD: u8 = 0x02;
pub const RELAY_TYPE_REGISTER_AUTH: u8 = 0x03;
pub const RELAY_TYPE_FORWARD_AUTH: u8 = 0x04;
pub const RELAY_TYPE_REGISTER_ACK: u8 = 0x05;

pub const RELAY_HEADER_REGISTER_SIZE: usize = 1 + 32;
pub const RELAY_HEADER_FORWARD_SIZE: usize = 1 + 32 + 32;
pub const RELAY_HEADER_DELIVER_SIZE: usize = 1 + 32;
pub const RELAY_AUTH_TIMESTAMP_SIZE: usize = 8;
pub const RELAY_AUTH_TAG_SIZE: usize = 16;
pub const RELAY_AUTH_MAX_CLOCK_SKEW: i64 = 60;
pub const DEFAULT_RELAY_PEER_TTL: Duration = Duration::from_secs(120);
pub const DEFAULT_RELAY_MAX_PEERS: usize = 4096;
pub const DEFAULT_RELAY_MAX_PPS: u32 = 10_000;

/// Computes the 16-byte truncated HMAC-SHA256 authentication tag matching Go `computeRelayAuthTag`.
pub fn compute_relay_auth_tag(key: &[u8], body: &[u8]) -> [u8; RELAY_AUTH_TAG_SIZE] {
    let mut mac = HmacSha256::new_from_slice(key).expect("HMAC accepts any key length");
    mac.update(body);
    let full = mac.finalize().into_bytes();
    let mut tag = [0u8; RELAY_AUTH_TAG_SIZE];
    tag.copy_from_slice(&full[..RELAY_AUTH_TAG_SIZE]);
    tag
}

/// Validates a big-endian Unix timestamp against `now_unix` within ±60 seconds using overflow-safe `i128`.
pub fn is_valid_relay_auth_timestamp(raw: &[u8], now_unix: i64) -> bool {
    if raw.len() != RELAY_AUTH_TIMESTAMP_SIZE {
        return false;
    }
    let u = u64::from_be_bytes([
        raw[0], raw[1], raw[2], raw[3], raw[4], raw[5], raw[6], raw[7],
    ]);
    if u > i64::MAX as u64 {
        return false;
    }
    let diff = (now_unix as i128) - (u as i128);
    let skew = RELAY_AUTH_MAX_CLOCK_SKEW as i128;
    (-skew..=skew).contains(&diff)
}

#[derive(Clone, Debug, PartialEq, Eq)]
pub enum RelayPacket {
    Register {
        src: PeerId,
    },
    RegisterAuth {
        src: PeerId,
        timestamp: u64,
    },
    RegisterAck {
        peer: PeerId,
    },
    Forward {
        src: PeerId,
        dst: PeerId,
        payload: Vec<u8>,
    },
    ForwardAuth {
        src: PeerId,
        dst: PeerId,
        timestamp: u64,
        payload: Vec<u8>,
    },
    Deliver {
        src: PeerId,
        payload: Vec<u8>,
    },
}

pub fn encode_register_packet(src: PeerId) -> [u8; RELAY_HEADER_REGISTER_SIZE] {
    let mut pkt = [0u8; RELAY_HEADER_REGISTER_SIZE];
    pkt[0] = RELAY_TYPE_REGISTER;
    pkt[1..33].copy_from_slice(src.as_bytes());
    pkt
}

pub fn encode_register_ack_packet(peer: PeerId) -> [u8; RELAY_HEADER_REGISTER_SIZE] {
    let mut pkt = [0u8; RELAY_HEADER_REGISTER_SIZE];
    pkt[0] = RELAY_TYPE_REGISTER_ACK;
    pkt[1..33].copy_from_slice(peer.as_bytes());
    pkt
}

pub fn encode_register_auth_packet(
    src: PeerId,
    timestamp_unix: u64,
    auth_key: &[u8],
) -> [u8; RELAY_HEADER_REGISTER_SIZE + RELAY_AUTH_TIMESTAMP_SIZE + RELAY_AUTH_TAG_SIZE] {
    let body_end = RELAY_HEADER_REGISTER_SIZE + RELAY_AUTH_TIMESTAMP_SIZE;
    let mut pkt =
        [0u8; RELAY_HEADER_REGISTER_SIZE + RELAY_AUTH_TIMESTAMP_SIZE + RELAY_AUTH_TAG_SIZE];
    pkt[0] = RELAY_TYPE_REGISTER_AUTH;
    pkt[1..33].copy_from_slice(src.as_bytes());
    pkt[RELAY_HEADER_REGISTER_SIZE..body_end].copy_from_slice(&timestamp_unix.to_be_bytes());
    let tag = compute_relay_auth_tag(auth_key, &pkt[..body_end]);
    pkt[body_end..].copy_from_slice(&tag);
    pkt
}

pub fn encode_forward_packet(src: PeerId, dst: PeerId, payload: &[u8]) -> Vec<u8> {
    let mut out = Vec::with_capacity(RELAY_HEADER_FORWARD_SIZE + payload.len());
    out.push(RELAY_TYPE_FORWARD);
    out.extend_from_slice(src.as_bytes());
    out.extend_from_slice(dst.as_bytes());
    out.extend_from_slice(payload);
    out
}

pub fn encode_forward_auth_packet(
    src: PeerId,
    dst: PeerId,
    timestamp_unix: u64,
    payload: &[u8],
    auth_key: &[u8],
) -> Vec<u8> {
    let header_end = RELAY_HEADER_FORWARD_SIZE + RELAY_AUTH_TIMESTAMP_SIZE;
    let body_end = header_end + payload.len();
    let mut out = Vec::with_capacity(body_end + RELAY_AUTH_TAG_SIZE);
    out.push(RELAY_TYPE_FORWARD_AUTH);
    out.extend_from_slice(src.as_bytes());
    out.extend_from_slice(dst.as_bytes());
    out.extend_from_slice(&timestamp_unix.to_be_bytes());
    out.extend_from_slice(payload);
    let tag = compute_relay_auth_tag(auth_key, &out[..body_end]);
    out.extend_from_slice(&tag);
    out
}

/// Encodes a server-to-client delivered relay packet (`[0x02][src:32][payload]`).
pub fn encode_deliver_packet(src: PeerId, payload: &[u8]) -> Vec<u8> {
    let mut out = Vec::with_capacity(RELAY_HEADER_DELIVER_SIZE + payload.len());
    out.push(RELAY_TYPE_FORWARD);
    out.extend_from_slice(src.as_bytes());
    out.extend_from_slice(payload);
    out
}

/// Decodes a client-to-server or server-to-client relay wire packet.
///
/// When `auth_key` is `Some` and `!is_server_delivery`:
/// - Unauthenticated `RELAY_TYPE_REGISTER (0x01)` and `RELAY_TYPE_FORWARD (0x02)` are rejected.
/// - `RELAY_TYPE_REGISTER_AUTH (0x03)` and `RELAY_TYPE_FORWARD_AUTH (0x04)` require valid
///   HMAC-SHA256 tags and timestamps within ±60 seconds.
pub fn decode_relay_packet(
    raw: &[u8],
    auth_key: Option<&[u8]>,
    now_unix: i64,
    is_server_delivery: bool,
) -> Result<RelayPacket, MeshError> {
    if raw.len() < RELAY_HEADER_REGISTER_SIZE {
        return Err(MeshError::InvalidRelayPacket(format!(
            "packet too short ({} bytes)",
            raw.len()
        )));
    }
    let src = PeerId::from_public_key_bytes(&raw[1..33])?;
    match raw[0] {
        RELAY_TYPE_REGISTER => {
            if auth_key.is_some() && !is_server_delivery {
                return Err(MeshError::InvalidRelayPacket(
                    "unauthenticated register rejected when auth is enabled".into(),
                ));
            }
            if raw.len() != RELAY_HEADER_REGISTER_SIZE {
                return Err(MeshError::InvalidRelayPacket(format!(
                    "invalid register packet length: got {}, expected {}",
                    raw.len(),
                    RELAY_HEADER_REGISTER_SIZE
                )));
            }
            Ok(RelayPacket::Register { src })
        }
        RELAY_TYPE_REGISTER_ACK => {
            if raw.len() != RELAY_HEADER_REGISTER_SIZE {
                return Err(MeshError::InvalidRelayPacket(format!(
                    "invalid register_ack packet length: got {}, expected {}",
                    raw.len(),
                    RELAY_HEADER_REGISTER_SIZE
                )));
            }
            Ok(RelayPacket::RegisterAck { peer: src })
        }
        RELAY_TYPE_REGISTER_AUTH => {
            let Some(key) = auth_key else {
                return Err(MeshError::InvalidRelayPacket(
                    "authenticated register_auth rejected when relay auth is disabled".into(),
                ));
            };
            let body_end = RELAY_HEADER_REGISTER_SIZE + RELAY_AUTH_TIMESTAMP_SIZE;
            if raw.len() != body_end + RELAY_AUTH_TAG_SIZE {
                return Err(MeshError::InvalidRelayPacket(
                    "invalid register_auth length".into(),
                ));
            }
            let expected = compute_relay_auth_tag(key, &raw[..body_end]);
            if !bool::from(raw[body_end..].ct_eq(&expected)) {
                return Err(MeshError::InvalidRelayPacket(
                    "register_auth HMAC mismatch".into(),
                ));
            }
            if !is_valid_relay_auth_timestamp(
                &raw[RELAY_HEADER_REGISTER_SIZE..body_end],
                now_unix,
            ) {
                return Err(MeshError::InvalidRelayPacket(
                    "register_auth timestamp skew".into(),
                ));
            }
            let ts = u64::from_be_bytes(
                raw[RELAY_HEADER_REGISTER_SIZE..body_end]
                    .try_into()
                    .unwrap(),
            );
            Ok(RelayPacket::RegisterAuth { src, timestamp: ts })
        }
        RELAY_TYPE_FORWARD => {
            if is_server_delivery {
                if raw.len() <= RELAY_HEADER_DELIVER_SIZE {
                    return Err(MeshError::InvalidRelayPacket("empty deliver payload".into()));
                }
                Ok(RelayPacket::Deliver {
                    src,
                    payload: raw[RELAY_HEADER_DELIVER_SIZE..].to_vec(),
                })
            } else {
                if auth_key.is_some() {
                    return Err(MeshError::InvalidRelayPacket(
                        "unauthenticated forward rejected when auth is enabled".into(),
                    ));
                }
                if raw.len() <= RELAY_HEADER_FORWARD_SIZE {
                    return Err(MeshError::InvalidRelayPacket("empty forward payload".into()));
                }
                let dst = PeerId::from_public_key_bytes(&raw[33..65])?;
                Ok(RelayPacket::Forward {
                    src,
                    dst,
                    payload: raw[RELAY_HEADER_FORWARD_SIZE..].to_vec(),
                })
            }
        }
        RELAY_TYPE_FORWARD_AUTH => {
            let Some(key) = auth_key else {
                return Err(MeshError::InvalidRelayPacket(
                    "authenticated forward_auth rejected when relay auth is disabled".into(),
                ));
            };
            let header_end = RELAY_HEADER_FORWARD_SIZE + RELAY_AUTH_TIMESTAMP_SIZE;
            if raw.len() <= header_end + RELAY_AUTH_TAG_SIZE {
                return Err(MeshError::InvalidRelayPacket(
                    "invalid forward_auth length".into(),
                ));
            }
            let body_end = raw.len() - RELAY_AUTH_TAG_SIZE;
            let expected = compute_relay_auth_tag(key, &raw[..body_end]);
            if !bool::from(raw[body_end..].ct_eq(&expected)) {
                return Err(MeshError::InvalidRelayPacket(
                    "forward_auth HMAC mismatch".into(),
                ));
            }
            if !is_valid_relay_auth_timestamp(
                &raw[RELAY_HEADER_FORWARD_SIZE..header_end],
                now_unix,
            ) {
                return Err(MeshError::InvalidRelayPacket(
                    "forward_auth timestamp skew".into(),
                ));
            }
            let dst = PeerId::from_public_key_bytes(&raw[33..65])?;
            let ts = u64::from_be_bytes(
                raw[RELAY_HEADER_FORWARD_SIZE..header_end]
                    .try_into()
                    .unwrap(),
            );
            Ok(RelayPacket::ForwardAuth {
                src,
                dst,
                timestamp: ts,
                payload: raw[header_end..body_end].to_vec(),
            })
        }
        other => Err(MeshError::InvalidRelayPacket(format!(
            "unknown relay packet type 0x{other:02x}"
        ))),
    }
}

#[derive(Clone, Debug)]
struct TokenBucket {
    tokens: f64,
    last_refill: Instant,
}

/// Lightweight per-IP token-bucket rate limiter for UDP relay ingress protection.
#[derive(Debug)]
pub struct RelayRateLimiter {
    rate_per_sec: f64,
    burst: f64,
    max_entries: usize,
    stale_after: Duration,
    buckets: HashMap<IpAddr, TokenBucket>,
}

impl RelayRateLimiter {
    pub fn new(rate_per_sec: u32, burst: u32) -> Self {
        let rate = rate_per_sec.max(1) as f64;
        let cap = burst.max(1) as f64;
        Self {
            rate_per_sec: rate,
            burst: cap,
            max_entries: DEFAULT_RELAY_MAX_PEERS,
            stale_after: Duration::from_secs(60),
            buckets: HashMap::new(),
        }
    }

    pub fn allow(&mut self, ip: IpAddr) -> bool {
        self.allow_at(ip, Instant::now())
    }

    pub fn allow_at(&mut self, ip: IpAddr, now: Instant) -> bool {
        if !self.buckets.contains_key(&ip) && self.buckets.len() >= self.max_entries {
            self.purge_stale(now);
            if self.buckets.len() >= self.max_entries {
                return false;
            }
        }
        let bucket = self.buckets.entry(ip).or_insert(TokenBucket {
            tokens: self.burst,
            last_refill: now,
        });
        let elapsed = now.saturating_duration_since(bucket.last_refill).as_secs_f64();
        if elapsed > 0.0 {
            bucket.tokens = (bucket.tokens + elapsed * self.rate_per_sec).min(self.burst);
            bucket.last_refill = now;
        }
        if bucket.tokens >= 1.0 {
            bucket.tokens -= 1.0;
            true
        } else {
            false
        }
    }

    pub fn purge_stale(&mut self, now: Instant) -> usize {
        let before = self.buckets.len();
        self.buckets
            .retain(|_, b| now.saturating_duration_since(b.last_refill) < self.stale_after);
        before - self.buckets.len()
    }

    pub fn len(&self) -> usize {
        self.buckets.len()
    }

    pub fn is_empty(&self) -> bool {
        self.buckets.is_empty()
    }
}

#[derive(Clone, Copy, Debug)]
struct RelayPeerEntry {
    addr: SocketAddr,
    last_seen: Instant,
}

/// Bounded peer registration table with TTL expiration matching Go `udpRelayServer`.
#[derive(Debug)]
pub struct RelayPeerTable {
    peer_ttl: Duration,
    max_peers: usize,
    peers: HashMap<PeerId, RelayPeerEntry>,
}

impl RelayPeerTable {
    pub fn new(peer_ttl: Duration, max_peers: usize) -> Self {
        Self {
            peer_ttl: if peer_ttl.is_zero() {
                DEFAULT_RELAY_PEER_TTL
            } else {
                peer_ttl
            },
            max_peers: if max_peers == 0 {
                DEFAULT_RELAY_MAX_PEERS
            } else {
                max_peers
            },
            peers: HashMap::new(),
        }
    }

    /// Inserts or refreshes a peer's UDP address. Returns `false` if the table is at capacity
    /// even after purging expired entries.
    pub fn upsert(&mut self, peer: PeerId, addr: SocketAddr, now: Instant) -> bool {
        if peer.is_zero() {
            return false;
        }
        let needs_slot = match self.peers.get(&peer) {
            None => true,
            Some(entry) => now.saturating_duration_since(entry.last_seen) > self.peer_ttl,
        };
        if needs_slot && self.peers.len() >= self.max_peers {
            self.purge_expired(now);
            if !self.peers.contains_key(&peer) && self.peers.len() >= self.max_peers {
                return false;
            }
        }
        self.peers.insert(
            peer,
            RelayPeerEntry {
                addr,
                last_seen: now,
            },
        );
        true
    }

    /// Looks up an active (non-expired) peer's UDP address.
    pub fn lookup(&self, peer: PeerId, now: Instant) -> Option<SocketAddr> {
        let entry = self.peers.get(&peer)?;
        if now.saturating_duration_since(entry.last_seen) > self.peer_ttl {
            return None;
        }
        Some(entry.addr)
    }

    pub fn purge_expired(&mut self, now: Instant) -> usize {
        let before = self.peers.len();
        self.peers
            .retain(|_, e| now.saturating_duration_since(e.last_seen) <= self.peer_ttl);
        before - self.peers.len()
    }

    pub fn len(&self) -> usize {
        self.peers.len()
    }

    pub fn is_empty(&self) -> bool {
        self.peers.is_empty()
    }
}

#[cfg(test)]
mod tests {
    use super::*;
    use crate::identity::Identity;

    #[test]
    fn relay_packets_roundtrip_and_auth_checks() {
        let a = Identity::generate().unwrap().peer_id();
        let b = Identity::generate().unwrap().peer_id();
        let now = 1_700_000_000i64;
        let key = b"super-secret-relay-token";

        let reg = encode_register_auth_packet(a, now as u64, key);
        assert_eq!(reg.len(), 57);
        let dec = decode_relay_packet(&reg, Some(key), now, false).unwrap();
        assert_eq!(
            dec,
            RelayPacket::RegisterAuth {
                src: a,
                timestamp: now as u64
            }
        );

        // Clock skew rejected
        assert!(decode_relay_packet(&reg, Some(key), now + 120, false).is_err());
        // Wrong key rejected
        assert!(decode_relay_packet(&reg, Some(b"wrong-key"), now, false).is_err());

        let fwd = encode_forward_auth_packet(a, b, now as u64, b"quic-pkt", key);
        let dec_fwd = decode_relay_packet(&fwd, Some(key), now, false).unwrap();
        assert_eq!(
            dec_fwd,
            RelayPacket::ForwardAuth {
                src: a,
                dst: b,
                timestamp: now as u64,
                payload: b"quic-pkt".to_vec(),
            }
        );

        let deliv = encode_deliver_packet(a, b"quic-pkt");
        let dec_deliv = decode_relay_packet(&deliv, Some(key), now, true).unwrap();
        assert_eq!(
            dec_deliv,
            RelayPacket::Deliver {
                src: a,
                payload: b"quic-pkt".to_vec(),
            }
        );
    }

    #[test]
    fn unauthenticated_packets_rejected_when_auth_enabled_and_exact_lengths_enforced() {
        let a = Identity::generate().unwrap().peer_id();
        let b = Identity::generate().unwrap().peer_id();
        let now = 1_700_000_000i64;
        let key = b"relay-secret";

        // 0x01 Register rejected when auth is enabled
        let reg = encode_register_packet(a);
        assert!(decode_relay_packet(&reg, Some(key), now, false).is_err());
        // Allowed when auth is disabled
        assert!(decode_relay_packet(&reg, None, now, false).is_ok());

        // 0x02 Forward rejected when auth is enabled (client->server)
        let fwd = encode_forward_packet(a, b, b"hello");
        assert!(decode_relay_packet(&fwd, Some(key), now, false).is_err());
        assert!(decode_relay_packet(&fwd, None, now, false).is_ok());

        // Trailing bytes on 0x01 and 0x05 rejected
        let mut reg_trailing = reg.to_vec();
        reg_trailing.push(0x99);
        assert!(decode_relay_packet(&reg_trailing, None, now, false).is_err());

        let mut ack_trailing = encode_register_ack_packet(a).to_vec();
        ack_trailing.push(0x99);
        assert!(decode_relay_packet(&ack_trailing, None, now, true).is_err());

        // Overflow-safe timestamp check with extreme negative now_unix
        let ts_bytes = (i64::MAX as u64).to_be_bytes();
        assert!(!is_valid_relay_auth_timestamp(&ts_bytes, i64::MIN));
    }

    #[test]
    fn auth_packets_fail_closed_when_auth_key_is_none() {
        let a = Identity::generate().unwrap().peer_id();
        let b = Identity::generate().unwrap().peer_id();
        let now = 1_700_000_000i64;
        let key = b"relay-secret";

        let reg_auth = encode_register_auth_packet(a, now as u64, key);
        assert!(
            decode_relay_packet(&reg_auth, None, now, false).is_err(),
            "0x03 REGISTER_AUTH must fail closed when auth_key is None"
        );

        let fwd_auth = encode_forward_auth_packet(a, b, now as u64, b"payload", key);
        assert!(
            decode_relay_packet(&fwd_auth, None, now, false).is_err(),
            "0x04 FORWARD_AUTH must fail closed when auth_key is None"
        );
    }

    #[test]
    fn relay_rate_limiter_and_peer_ttl_table() {
        let ip: IpAddr = "192.168.1.10".parse().unwrap();
        let t0 = Instant::now();
        let mut limiter = RelayRateLimiter::new(10, 3);
        assert!(limiter.allow_at(ip, t0));
        assert!(limiter.allow_at(ip, t0));
        assert!(limiter.allow_at(ip, t0));
        assert!(!limiter.allow_at(ip, t0), "burst exhausted");
        // After 100ms at 10 pps, 1 token refills
        assert!(limiter.allow_at(ip, t0 + Duration::from_millis(100)));
        assert!(!limiter.allow_at(ip, t0 + Duration::from_millis(100)));

        let p1 = Identity::generate().unwrap().peer_id();
        let p2 = Identity::generate().unwrap().peer_id();
        let a1: SocketAddr = "127.0.0.1:4001".parse().unwrap();
        let a2: SocketAddr = "127.0.0.1:4002".parse().unwrap();
        let mut table = RelayPeerTable::new(Duration::from_secs(30), 1);
        assert!(table.upsert(p1, a1, t0));
        assert_eq!(table.lookup(p1, t0), Some(a1));
        // Capacity 1 reached while p1 is active
        assert!(!table.upsert(p2, a2, t0 + Duration::from_secs(10)));
        // Once p1 expires, p2 can be admitted
        let t_expired = t0 + Duration::from_secs(31);
        assert_eq!(table.lookup(p1, t_expired), None);
        assert!(table.upsert(p2, a2, t_expired));
        assert_eq!(table.lookup(p2, t_expired), Some(a2));
    }
}
