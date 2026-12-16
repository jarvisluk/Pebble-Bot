use std::net::SocketAddr;
use std::sync::Arc;
use std::time::Duration;

use bytes::Bytes;
use quinn::crypto::rustls::{QuicClientConfig, QuicServerConfig};
use quinn::{Connection, Endpoint, IdleTimeout, RecvStream, SendStream, TransportConfig};
use rcgen::{CertificateParams, DistinguishedName, DnType, ExtendedKeyUsagePurpose, KeyPair, KeyUsagePurpose, SanType};
use rustls::client::danger::{HandshakeSignatureValid, ServerCertVerified, ServerCertVerifier};
use rustls::crypto::{verify_tls12_signature, verify_tls13_signature, CryptoProvider};
use rustls::pki_types::{CertificateDer, PrivateKeyDer, PrivatePkcs8KeyDer, ServerName, UnixTime};
use rustls::server::danger::{ClientCertVerified, ClientCertVerifier};
use rustls::{DigitallySignedStruct, DistinguishedName as RustlsDn, Error as TlsError, SignatureScheme};
use ed25519_dalek::{Signature as EdSignature, Verifier as _};
use x509_parser::prelude::*;
use zeroize::Zeroizing;

use crate::datagram::{decode_datagram, encode_datagram, DatagramHeader};
use crate::identity::{ClusterManifest, Identity, PeerId, ALPN_PROTOCOL};
use crate::stream::{
    read_stream_kind, write_stream_kind, StreamKind, PING_REQUEST_LINE, PING_RESPONSE_LINE,
};
use crate::MeshError;

/// OID for Ed25519 (`1.3.101.112`).
const OID_ED25519: &str = "1.3.101.112";

/// Configuration for a `MeshNode`.
pub struct MeshNodeConfig {
    pub identity: Identity,
    pub listen_addr: SocketAddr,
    pub manifest: Arc<ClusterManifest>,
    pub alpn: Vec<Vec<u8>>,
}

impl MeshNodeConfig {
    pub fn new(identity: Identity, listen_addr: SocketAddr) -> Self {
        Self {
            identity,
            listen_addr,
            manifest: Arc::new(ClusterManifest::default()),
            alpn: vec![ALPN_PROTOCOL.as_bytes().to_vec()],
        }
    }

    pub fn with_manifest(mut self, manifest: Arc<ClusterManifest>) -> Self {
        self.manifest = manifest;
        self
    }
}

/// Active QUIC connection to a verified mesh peer.
#[derive(Clone)]
pub struct MeshConnection {
    conn: Connection,
    peer_id: PeerId,
}

impl MeshConnection {
    pub fn peer_id(&self) -> PeerId {
        self.peer_id
    }

    pub fn remote_addr(&self) -> SocketAddr {
        self.conn.remote_address()
    }

    pub fn alpn(&self) -> Option<String> {
        self.conn
            .handshake_data()
            .and_then(|d| d.downcast::<quinn::crypto::rustls::HandshakeData>().ok())
            .and_then(|hd| hd.protocol)
            .and_then(|p| String::from_utf8(p).ok())
    }

    pub fn max_datagram_size(&self) -> Option<usize> {
        self.conn.max_datagram_size()
    }

    /// Opens a typed bidirectional QUIC stream (`0x01..0x0D`) by writing the 1-byte kind prefix.
    pub async fn open_stream(&self, kind: StreamKind) -> Result<(SendStream, RecvStream), MeshError> {
        let (mut send, recv) = self
            .conn
            .open_bi()
            .await
            .map_err(|e| MeshError::Transport(format!("open_bi: {e}")))?;
        write_stream_kind(&mut send, kind).await?;
        Ok((send, recv))
    }

    /// Accepts the next inbound bidirectional QUIC stream and decodes its 1-byte `StreamKind`.
    pub async fn accept_stream(&self) -> Result<(StreamKind, SendStream, RecvStream), MeshError> {
        let (send, mut recv) = self
            .conn
            .accept_bi()
            .await
            .map_err(|e| MeshError::Transport(format!("accept_bi: {e}")))?;
        let kind = read_stream_kind(&mut recv).await?;
        Ok((kind, send, recv))
    }

    /// Sends a 12-byte RFC 9221 QUIC Datagram (`0x10..0x12`) with payload.
    pub fn send_datagram(&self, hdr: DatagramHeader, payload: &[u8]) -> Result<(), MeshError> {
        let raw = encode_datagram(hdr, payload)?;
        self.conn
            .send_datagram(Bytes::from(raw))
            .map_err(|e| MeshError::Transport(format!("send_datagram: {e}")))
    }

    /// Receives and decodes the next 12-byte RFC 9221 QUIC Datagram.
    pub async fn recv_datagram(&self) -> Result<(DatagramHeader, Vec<u8>), MeshError> {
        let raw = self
            .conn
            .read_datagram()
            .await
            .map_err(|e| MeshError::Transport(format!("read_datagram: {e}")))?;
        let (hdr, payload) = decode_datagram(&raw)?;
        Ok((hdr, payload.to_vec()))
    }

    /// Sends a `PEBBLE-PING\n` over `StreamKind::ControlRpc` and verifies `PEBBLE-PONG\n`.
    pub async fn ping(&self) -> Result<Duration, MeshError> {
        let start = std::time::Instant::now();
        let (mut send, mut recv) = self.open_stream(StreamKind::ControlRpc).await?;
        send.write_all(PING_REQUEST_LINE)
            .await
            .map_err(|e| MeshError::Transport(format!("write ping: {e}")))?;
        send.finish()
            .map_err(|e| MeshError::Transport(format!("finish ping stream: {e}")))?;
        let mut buf = [0u8; 12];
        recv.read_exact(&mut buf)
            .await
            .map_err(|e| MeshError::Transport(format!("read pong: {e}")))?;
        if &buf[..] != PING_RESPONSE_LINE {
            return Err(MeshError::Transport(format!(
                "unexpected ping response: {:?}",
                String::from_utf8_lossy(&buf)
            )));
        }
        Ok(start.elapsed())
    }

    pub fn close(&self, code: u32, reason: &[u8]) {
        self.conn.close(code.into(), reason);
    }
}

/// Pure-Rust QUIC Peer Capability Mesh Node (`quinn` + `rustls`, ALPN `pebble-mesh/1`).
pub struct MeshNode {
    identity: Identity,
    manifest: Arc<ClusterManifest>,
    endpoint: Endpoint,
    alpn: Vec<Vec<u8>>,
    cert_der: CertificateDer<'static>,
    key_pkcs8_der: Zeroizing<Vec<u8>>,
}

impl MeshNode {
    /// Binds a QUIC UDP socket and starts listening for mutual-TLS mesh connections.
    pub fn bind(cfg: MeshNodeConfig) -> Result<Self, MeshError> {
        let (cert_der, key_pkcs8_der) = generate_ephemeral_ed25519_cert(&cfg.identity)?;
        let provider = tls_crypto_provider();

        let client_verifier = Arc::new(MeshPeerVerifier {
            expected_peer: None,
            manifest: Arc::clone(&cfg.manifest),
            provider: Arc::clone(&provider),
        });

        let mut server_tls = rustls::ServerConfig::builder_with_provider(Arc::clone(&provider))
            .with_protocol_versions(&[&rustls::version::TLS13])
            .map_err(|e| MeshError::Transport(format!("tls server versions: {e}")))?
            .with_client_cert_verifier(client_verifier)
            .with_single_cert(
                vec![cert_der.clone()],
                PrivateKeyDer::Pkcs8(PrivatePkcs8KeyDer::from(key_pkcs8_der.to_vec())),
            )
            .map_err(|e| MeshError::Transport(format!("tls server cert: {e}")))?;
        server_tls.alpn_protocols = cfg.alpn.clone();

        let quic_server_cfg = QuicServerConfig::try_from(server_tls)
            .map_err(|e| MeshError::Transport(format!("quic server config: {e}")))?;
        let mut server_config = quinn::ServerConfig::with_crypto(Arc::new(quic_server_cfg));
        server_config.transport_config(Arc::new(default_transport_config()));

        let endpoint = Endpoint::server(server_config, cfg.listen_addr)
            .map_err(|e| MeshError::Transport(format!("bind quic endpoint: {e}")))?;

        Ok(Self {
            identity: cfg.identity,
            manifest: cfg.manifest,
            endpoint,
            alpn: cfg.alpn,
            cert_der,
            key_pkcs8_der,
        })
    }

    pub fn identity(&self) -> &Identity {
        &self.identity
    }

    pub fn peer_id(&self) -> PeerId {
        self.identity.peer_id()
    }

    pub fn manifest(&self) -> &Arc<ClusterManifest> {
        &self.manifest
    }

    pub fn local_addr(&self) -> Result<SocketAddr, MeshError> {
        self.endpoint
            .local_addr()
            .map_err(|e| MeshError::Transport(format!("local_addr: {e}")))
    }

    /// Connects to a remote mesh peer over QUIC with mutual Ed25519 TLS 1.3 authentication
    /// and ALPN `pebble-mesh/1`.
    pub async fn connect_peer(
        &self,
        addr: SocketAddr,
        expected_peer: Option<PeerId>,
    ) -> Result<MeshConnection, MeshError> {
        let provider = tls_crypto_provider();
        let server_verifier = Arc::new(MeshPeerVerifier {
            expected_peer,
            manifest: Arc::clone(&self.manifest),
            provider: Arc::clone(&provider),
        });

        let mut client_tls = rustls::ClientConfig::builder_with_provider(provider)
            .with_protocol_versions(&[&rustls::version::TLS13])
            .map_err(|e| MeshError::Transport(format!("tls client versions: {e}")))?
            .dangerous()
            .with_custom_certificate_verifier(server_verifier)
            .with_client_auth_cert(
                vec![self.cert_der.clone()],
                PrivateKeyDer::Pkcs8(PrivatePkcs8KeyDer::from(self.key_pkcs8_der.to_vec())),
            )
            .map_err(|e| MeshError::Transport(format!("tls client cert: {e}")))?;
        client_tls.alpn_protocols = self.alpn.clone();

        let quic_client_cfg = QuicClientConfig::try_from(client_tls)
            .map_err(|e| MeshError::Transport(format!("quic client config: {e}")))?;
        let mut client_config = quinn::ClientConfig::new(Arc::new(quic_client_cfg));
        client_config.transport_config(Arc::new(default_transport_config()));

        let server_name = match expected_peer {
            Some(pid) if !pid.is_zero() => peer_sni_name(pid),
            _ => "pebble.mesh".to_string(),
        };

        let connecting = self
            .endpoint
            .connect_with(client_config, addr, &server_name)
            .map_err(|e| MeshError::Transport(format!("connect_with: {e}")))?;
        let conn = connecting
            .await
            .map_err(|e| MeshError::Transport(format!("quic handshake failed: {e}")))?;
        let peer_id = extract_peer_id_from_connection(&conn)?;
        Ok(MeshConnection { conn, peer_id })
    }

    /// Accepts the next inbound QUIC peer connection.
    pub async fn accept(&self) -> Result<MeshConnection, MeshError> {
        let incoming = self
            .endpoint
            .accept()
            .await
            .ok_or_else(|| MeshError::Transport("mesh endpoint closed".into()))?;
        let conn = incoming
            .await
            .map_err(|e| MeshError::Transport(format!("accept handshake failed: {e}")))?;
        let peer_id = extract_peer_id_from_connection(&conn)?;
        Ok(MeshConnection { conn, peer_id })
    }

    pub fn close(&self) {
        self.endpoint.close(0u32.into(), b"node closing");
    }
}

/// Returns the ring-backed rustls CryptoProvider.
#[allow(deprecated)]
fn tls_crypto_provider() -> Arc<CryptoProvider> {
    Arc::new(rustls::crypto::ring::default_provider())
}

fn default_transport_config() -> TransportConfig {
    let mut cfg = TransportConfig::default();
    cfg.datagram_receive_buffer_size(Some(64 * 1024));
    cfg.datagram_send_buffer_size(64 * 1024);
    cfg.keep_alive_interval(Some(Duration::from_secs(15)));
    if let Ok(timeout) = IdleTimeout::try_from(Duration::from_secs(60)) {
        cfg.max_idle_timeout(Some(timeout));
    }
    cfg
}

/// Splits a 64-hex-char `PeerId` into two 32-char DNS labels (`<= 63` bytes per RFC 1035)
/// so `rustls::pki_types::ServerName` accepts it as a valid SNI hostname.
fn peer_sni_name(peer_id: PeerId) -> String {
    let hex = peer_id.to_string();
    format!("{}.{}.pebble.mesh", &hex[..32], &hex[32..])
}

/// Encodes a 32-byte Ed25519 seed as RFC 8410 PKCS#8 v1 DER (48 bytes).
fn ed25519_seed_to_pkcs8_der(seed: &[u8; 32]) -> Zeroizing<Vec<u8>> {
    const PKCS8_PREFIX: [u8; 16] = [
        0x30, 0x2e, 0x02, 0x01, 0x00, 0x30, 0x05, 0x06, 0x03, 0x2b, 0x65, 0x70, 0x04, 0x22, 0x04,
        0x20,
    ];
    let mut der = Zeroizing::new(Vec::with_capacity(48));
    der.extend_from_slice(&PKCS8_PREFIX);
    der.extend_from_slice(seed);
    der
}

/// Generates an ephemeral self-signed Ed25519 X.509 certificate matching Go `newEphemeralCertificateAt`.
fn generate_ephemeral_ed25519_cert(
    identity: &Identity,
) -> Result<(CertificateDer<'static>, Zeroizing<Vec<u8>>), MeshError> {
    let seed = identity.ed25519_seed();
    let pkcs8_der = ed25519_seed_to_pkcs8_der(&seed);
    let key_pair = KeyPair::from_pkcs8_der_and_sign_algo(
        &PrivatePkcs8KeyDer::from(pkcs8_der.as_slice()),
        &rcgen::PKCS_ED25519,
    )
    .map_err(|e| MeshError::InvalidPeerCertificate(format!("build rcgen Ed25519 keypair: {e}")))?;

    let peer_hex = identity.peer_id().to_string();
    let mut params = CertificateParams::default();
    let mut dn = DistinguishedName::new();
    dn.push(DnType::CommonName, peer_hex.clone());
    params.distinguished_name = dn;
    let san_peer = peer_sni_name(identity.peer_id())
        .try_into()
        .map_err(|e| MeshError::InvalidPeerCertificate(format!("invalid SAN: {e}")))?;
    let san_root = "pebble.mesh"
        .to_string()
        .try_into()
        .map_err(|e| MeshError::InvalidPeerCertificate(format!("invalid SAN: {e}")))?;
    params.subject_alt_names = vec![SanType::DnsName(san_peer), SanType::DnsName(san_root)];
    params.key_usages = vec![KeyUsagePurpose::DigitalSignature];
    params.extended_key_usages = vec![
        ExtendedKeyUsagePurpose::ServerAuth,
        ExtendedKeyUsagePurpose::ClientAuth,
    ];

    let cert = params
        .self_signed(&key_pair)
        .map_err(|e| MeshError::InvalidPeerCertificate(format!("self-sign cert: {e}")))?;
    Ok((cert.der().clone(), pkcs8_der))
}

fn verify_peer_cert_der(
    cert_der: &CertificateDer<'_>,
    expected_peer: Option<PeerId>,
    manifest: &ClusterManifest,
) -> Result<PeerId, TlsError> {
    let (_, cert) = X509Certificate::from_der(cert_der.as_ref())
        .map_err(|_| TlsError::InvalidCertificate(rustls::CertificateError::BadEncoding))?;

    if !cert.validity().is_valid() {
        return Err(TlsError::InvalidCertificate(
            rustls::CertificateError::Expired,
        ));
    }

    let spki = cert.public_key();
    if spki.algorithm.algorithm.to_id_string() != OID_ED25519 {
        return Err(TlsError::InvalidCertificate(
            rustls::CertificateError::BadEncoding,
        ));
    }

    let peer_id = PeerId::from_public_key_bytes(spki.subject_public_key.data.as_ref())
        .map_err(|_| TlsError::InvalidCertificate(rustls::CertificateError::BadEncoding))?;

    let vk = peer_id
        .verifying_key()
        .map_err(|_| TlsError::InvalidCertificate(rustls::CertificateError::BadEncoding))?;
    let sig_bytes: [u8; 64] = cert
        .signature_value
        .data
        .as_ref()
        .try_into()
        .map_err(|_| TlsError::InvalidCertificate(rustls::CertificateError::BadSignature))?;
    let ed_sig = EdSignature::from_bytes(&sig_bytes);
    vk.verify(cert.tbs_certificate.as_ref(), &ed_sig)
        .map_err(|_| TlsError::InvalidCertificate(rustls::CertificateError::BadSignature))?;

    if let Some(expected) = expected_peer {
        if !expected.is_zero() && peer_id != expected {
            return Err(TlsError::InvalidCertificate(
                rustls::CertificateError::NotValidForName,
            ));
        }
    }

    if manifest.check_peer(peer_id).is_err() {
        return Err(TlsError::InvalidCertificate(
            rustls::CertificateError::Revoked,
        ));
    }

    Ok(peer_id)
}

fn extract_peer_id_from_connection(conn: &Connection) -> Result<PeerId, MeshError> {
    let identity = conn
        .peer_identity()
        .ok_or_else(|| MeshError::InvalidPeerCertificate("no peer certificate".into()))?;
    let certs = identity
        .downcast::<Vec<CertificateDer<'static>>>()
        .map_err(|_| MeshError::InvalidPeerCertificate("unexpected peer identity type".into()))?;
    let leaf = certs
        .first()
        .ok_or_else(|| MeshError::InvalidPeerCertificate("empty peer cert chain".into()))?;
    let (_, cert) = X509Certificate::from_der(leaf.as_ref())
        .map_err(|e| MeshError::InvalidPeerCertificate(format!("parse peer cert: {e}")))?;
    PeerId::from_public_key_bytes(cert.public_key().subject_public_key.data.as_ref())
}

#[derive(Debug)]
struct MeshPeerVerifier {
    expected_peer: Option<PeerId>,
    manifest: Arc<ClusterManifest>,
    provider: Arc<CryptoProvider>,
}

impl ServerCertVerifier for MeshPeerVerifier {
    fn verify_server_cert(
        &self,
        end_entity: &CertificateDer<'_>,
        _intermediates: &[CertificateDer<'_>],
        _server_name: &ServerName<'_>,
        _ocsp_response: &[u8],
        _now: UnixTime,
    ) -> Result<ServerCertVerified, TlsError> {
        verify_peer_cert_der(end_entity, self.expected_peer, &self.manifest)?;
        Ok(ServerCertVerified::assertion())
    }

    fn verify_tls12_signature(
        &self,
        message: &[u8],
        cert: &CertificateDer<'_>,
        dss: &DigitallySignedStruct,
    ) -> Result<HandshakeSignatureValid, TlsError> {
        verify_tls12_signature(
            message,
            cert,
            dss,
            &self.provider.signature_verification_algorithms,
        )
    }

    fn verify_tls13_signature(
        &self,
        message: &[u8],
        cert: &CertificateDer<'_>,
        dss: &DigitallySignedStruct,
    ) -> Result<HandshakeSignatureValid, TlsError> {
        verify_tls13_signature(
            message,
            cert,
            dss,
            &self.provider.signature_verification_algorithms,
        )
    }

    fn supported_verify_schemes(&self) -> Vec<SignatureScheme> {
        self.provider
            .signature_verification_algorithms
            .supported_schemes()
    }
}

impl ClientCertVerifier for MeshPeerVerifier {
    fn root_hint_subjects(&self) -> &[RustlsDn] {
        &[]
    }

    fn verify_client_cert(
        &self,
        end_entity: &CertificateDer<'_>,
        _intermediates: &[CertificateDer<'_>],
        _now: UnixTime,
    ) -> Result<ClientCertVerified, TlsError> {
        verify_peer_cert_der(end_entity, self.expected_peer, &self.manifest)?;
        Ok(ClientCertVerified::assertion())
    }

    fn verify_tls12_signature(
        &self,
        message: &[u8],
        cert: &CertificateDer<'_>,
        dss: &DigitallySignedStruct,
    ) -> Result<HandshakeSignatureValid, TlsError> {
        verify_tls12_signature(
            message,
            cert,
            dss,
            &self.provider.signature_verification_algorithms,
        )
    }

    fn verify_tls13_signature(
        &self,
        message: &[u8],
        cert: &CertificateDer<'_>,
        dss: &DigitallySignedStruct,
    ) -> Result<HandshakeSignatureValid, TlsError> {
        verify_tls13_signature(
            message,
            cert,
            dss,
            &self.provider.signature_verification_algorithms,
        )
    }

    fn supported_verify_schemes(&self) -> Vec<SignatureScheme> {
        self.provider
            .signature_verification_algorithms
            .supported_schemes()
    }
}

#[cfg(test)]
mod tests {
    use super::*;
    use crate::datagram::{
        fragment_datagram, DatagramKind, DatagramReassembler, ReassemblerConfig,
        DATAGRAM_FLAG_KEYFRAME,
    };

    #[tokio::test]
    async fn loopback_quic_alpn_streams_and_rfc9221_datagrams_e2e() {
        let server_id = Identity::generate().unwrap();
        let client_id = Identity::generate().unwrap();
        let server_peer = server_id.peer_id();
        let client_peer = client_id.peer_id();

        let server = MeshNode::bind(MeshNodeConfig::new(
            server_id,
            "127.0.0.1:0".parse().unwrap(),
        ))
        .unwrap();
        let client = MeshNode::bind(MeshNodeConfig::new(
            client_id,
            "127.0.0.1:0".parse().unwrap(),
        ))
        .unwrap();
        let server_addr = server.local_addr().unwrap();

        let server_task = tokio::spawn(async move {
            let conn = server.accept().await.expect("server accept");
            assert_eq!(conn.peer_id(), client_peer);
            assert_eq!(conn.alpn().as_deref(), Some(ALPN_PROTOCOL));

            // 1. Handle ControlRpc ping stream
            let (kind, mut send, mut recv) = conn.accept_stream().await.unwrap();
            assert_eq!(kind, StreamKind::ControlRpc);
            let mut req = [0u8; 12];
            recv.read_exact(&mut req).await.unwrap();
            assert_eq!(&req, PING_REQUEST_LINE);
            send.write_all(PING_RESPONSE_LINE).await.unwrap();
            send.finish().unwrap();

            // 2. Handle EventSync typed stream
            let (kind2, mut send2, mut recv2) = conn.accept_stream().await.unwrap();
            assert_eq!(kind2, StreamKind::EventSync);
            let payload = recv2.read_to_end(4096).await.unwrap();
            assert_eq!(payload, b"event-sync-batch-v1");
            send2.write_all(b"ack-sync").await.unwrap();
            send2.finish().unwrap();

            // 3. Receive RFC 9221 datagrams & reassemble fragmented video frame
            let mut reasm = DatagramReassembler::new(ReassemblerConfig::default());
            let mut completed_frame = None;
            for _ in 0..3 {
                let (hdr, data) = conn.recv_datagram().await.unwrap();
                assert_eq!(hdr.kind, DatagramKind::VideoNalu);
                let (done, _) = reasm
                    .push_decoded_at(hdr, &data, std::time::Instant::now())
                    .unwrap();
                if let Some(f) = done {
                    completed_frame = Some(f);
                }
            }
            let frame = completed_frame.expect("video frame reassembled over QUIC datagrams");
            assert_eq!(frame.frame_id, 99);
            assert!(frame.keyframe);
            assert_eq!(frame.payload.len(), 2400);

            // 4. Send back a VideoPli datagram
            conn.send_datagram(
                DatagramHeader {
                    kind: DatagramKind::VideoPli,
                    frame_id: 99,
                    frag_idx: 0,
                    frag_total: 1,
                    flags: 0,
                    display_slot: 0,
                },
                b"pli-ok",
            )
            .unwrap();

            tokio::time::sleep(Duration::from_millis(50)).await;
            server.close();
        });

        let conn = client
            .connect_peer(server_addr, Some(server_peer))
            .await
            .expect("client connect");
        assert_eq!(conn.peer_id(), server_peer);
        assert_eq!(conn.alpn().as_deref(), Some(ALPN_PROTOCOL));
        assert!(
            conn.max_datagram_size().unwrap_or(0) >= 1000,
            "RFC 9221 QUIC datagrams must be enabled"
        );

        // 1. Ping over ControlRpc
        let rtt = conn.ping().await.expect("ping succeeded");
        assert!(rtt < Duration::from_secs(5));

        // 2. Typed EventSync stream
        let (mut send, mut recv) = conn.open_stream(StreamKind::EventSync).await.unwrap();
        send.write_all(b"event-sync-batch-v1").await.unwrap();
        send.finish().unwrap();
        let reply = recv.read_to_end(4096).await.unwrap();
        assert_eq!(reply, b"ack-sync");

        // 3. Send fragmented 2400-byte VideoNalu frame via RFC 9221 QUIC Datagrams
        let video_payload: Vec<u8> = (0..2400).map(|i| (i % 251) as u8).collect();
        let frags = fragment_datagram(
            DatagramKind::VideoNalu,
            99,
            DATAGRAM_FLAG_KEYFRAME,
            0,
            &video_payload,
            800,
        )
        .unwrap();
        assert_eq!(frags.len(), 3);
        for raw_pkt in frags {
            let (hdr, body) = decode_datagram(&raw_pkt).unwrap();
            conn.send_datagram(hdr, body).unwrap();
        }

        // 4. Receive VideoPli datagram back
        let (pli_hdr, pli_body) = conn.recv_datagram().await.unwrap();
        assert_eq!(pli_hdr.kind, DatagramKind::VideoPli);
        assert_eq!(pli_hdr.frame_id, 99);
        assert_eq!(pli_body, b"pli-ok");

        client.close();
        server_task.await.unwrap();
    }

    #[tokio::test]
    async fn loopback_quic_rejects_revoked_peer_via_cluster_manifest() {
        let server_id = Identity::generate().unwrap();
        let revoked_client_id = Identity::generate().unwrap();
        let server_peer = server_id.peer_id();
        let revoked_peer = revoked_client_id.peer_id();

        let manifest = Arc::new(ClusterManifest::new([revoked_peer]));
        let server = MeshNode::bind(
            MeshNodeConfig::new(server_id, "127.0.0.1:0".parse().unwrap()).with_manifest(manifest),
        )
        .unwrap();
        let server_addr = server.local_addr().unwrap();

        let client = MeshNode::bind(MeshNodeConfig::new(
            revoked_client_id,
            "127.0.0.1:0".parse().unwrap(),
        ))
        .unwrap();

        let server_task = tokio::spawn(async move {
            let res = tokio::time::timeout(Duration::from_secs(3), server.accept()).await;
            match res {
                Ok(accept_res) => {
                    assert!(accept_res.is_err(), "revoked peer must fail server accept");
                }
                Err(_) => panic!("timed out waiting for server to reject revoked peer"),
            }
            server.close();
        });

        // In QUIC TLS 1.3, client handshake may complete before server's client-cert
        // rejection CONNECTION_CLOSE arrives; either connect or the first stream fails.
        match client.connect_peer(server_addr, Some(server_peer)).await {
            Err(_) => {}
            Ok(conn) => {
                assert!(
                    conn.ping().await.is_err(),
                    "revoked peer must be disconnected by server"
                );
            }
        }

        client.close();
        server_task.await.unwrap();
    }
}
