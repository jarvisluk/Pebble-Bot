//! Pure-Rust QUIC Peer Capability Mesh for Pebble.
//!
//! Wire-format compatible with Go `internal/mesh`:
//! - ALPN `pebble-mesh/1`
//! - Ed25519 + ML-DSA-65 hybrid peer identity and signatures
//! - `ClusterManifest` peer authorization and revocation checks enforced in mTLS
//! - Typed QUIC streams (`0x01..0x0E`, core `0x01..0x07`)
//! - 12-byte RFC 9221 QUIC Datagrams (`0x10..0x12`) with fragmentation & reassembly
//! - UDP Relay packet framing (`0x01..0x05`) with optional HMAC-SHA256 auth
//! - LAN mDNS discovery announcement wire format (`_pebble._tcp.local.`)

pub mod datagram;
pub mod discovery;
pub mod identity;
pub mod node;
pub mod relay;
pub mod stream;

pub use datagram::{
    decode_datagram, decode_datagram_bytes, encode_datagram, fragment_datagram,
    fragment_datagram_bytes, DatagramHeader, DatagramKind, DatagramReassembler, PliNotification,
    ReassembledFrame, ReassemblerConfig, ReassemblerStats, DATAGRAM_FLAG_KEYFRAME,
    DATAGRAM_HEADER_SIZE, MAX_DATAGRAM_PAYLOAD, MAX_DATAGRAM_SIZE,
};
pub use discovery::{
    build_mdns_query_packet, build_mdns_response_packet, compute_sas_code,
    is_excluded_lan_interface, is_lan_advertise_ipv4, mesh_id_from_seed,
    parse_mdns_response_packet, LanDiscoveredPeer, LanServiceInfo, MDNS_DEFAULT_TTL,
    MDNS_MULTICAST_IP4, MDNS_PORT, MDNS_SERVICE_TYPE,
};
pub use identity::{
    format_peer_link, format_peer_link_with_options, parse_peer_target, parse_peer_target_full,
    verify_hybrid, ClusterManifest, HybridSignature, Identity, ParsedPeerTarget, PeerId,
    PeerLinkOptions, ALPN_PROTOCOL, DEFAULT_IDENTITY_FILE, PQC_ATTEST_DOMAIN, PQC_EKM_LABEL,
    PQC_HYBRID_SIG_DOMAIN, PQC_KEY_SEED_DOMAIN, PQ_SIGNATURE_ALGORITHM, ZERO_PEER_ID,
};
pub use node::{
    load_or_save_udp_port, needs_cert_rotation, save_udp_port, MeshConnection, MeshNode,
    MeshNodeConfig, PeerEndpointBook, CERT_ROTATION_LEAD_TIME, EPHEMERAL_CERT_VALIDITY,
};
pub use relay::{
    compute_relay_auth_tag, decode_relay_packet, encode_deliver_packet, encode_forward_auth_packet,
    encode_forward_packet, encode_register_ack_packet, encode_register_auth_packet,
    encode_register_packet, is_valid_relay_auth_timestamp, RelayPacket, RelayPeerTable,
    RelayRateLimiter, DEFAULT_RELAY_MAX_PEERS, DEFAULT_RELAY_MAX_PPS, DEFAULT_RELAY_PEER_TTL,
    RELAY_AUTH_MAX_CLOCK_SKEW, RELAY_AUTH_TAG_SIZE, RELAY_AUTH_TIMESTAMP_SIZE,
    RELAY_HEADER_DELIVER_SIZE, RELAY_HEADER_FORWARD_SIZE, RELAY_HEADER_REGISTER_SIZE,
    RELAY_TYPE_FORWARD, RELAY_TYPE_FORWARD_AUTH, RELAY_TYPE_REGISTER, RELAY_TYPE_REGISTER_ACK,
    RELAY_TYPE_REGISTER_AUTH,
};
pub use stream::{
    decode_stream_frame, encode_stream_frame, read_stream_kind, write_stream_kind, StreamKind,
    PING_REQUEST_LINE, PING_RESPONSE_LINE,
};

use thiserror::Error;

/// Unified error type for `pebble-mesh`.
#[derive(Debug, Error)]
pub enum MeshError {
    #[error("invalid mesh peer id: {0}")]
    InvalidPeerId(String),

    #[error("invalid mesh peer certificate: {0}")]
    InvalidPeerCertificate(String),

    #[error("mesh peer id mismatch: got {got}, expected {expected}")]
    PeerMismatch { got: String, expected: String },

    #[error("mesh peer revoked: {0}")]
    PeerRevoked(String),

    #[error("mesh peer unauthorized: {0}")]
    PeerUnauthorized(String),

    #[error("post-quantum peer authentication failed: {0}")]
    PqcAuthFailed(String),

    #[error("post-quantum peer ML-DSA-65 key mismatch: {0}")]
    PqcKeyMismatch(String),

    #[error("post-quantum TLS 1.3 key exchange required: {0}")]
    PostQuantumKexRequired(String),

    #[error("invalid mesh stream kind: 0x{0:02x}")]
    InvalidStreamKind(u8),

    #[error("invalid mesh datagram: {0}")]
    InvalidDatagram(String),

    #[error("mesh datagram payload exceeds maximum size: {0}")]
    DatagramTooLarge(String),

    #[error("invalid relay packet: {0}")]
    InvalidRelayPacket(String),

    #[error("invalid discovery packet: {0}")]
    InvalidDiscoveryPacket(String),

    #[error("mesh transport error: {0}")]
    Transport(String),

    #[error("mesh I/O error: {0}")]
    Io(#[from] std::io::Error),

    #[error("serialization error: {0}")]
    Serde(String),
}
