use std::collections::{HashMap, HashSet};
use std::fmt;
use std::fs::{self, OpenOptions};
use std::io::Write as _;
use std::net::SocketAddr;
use std::path::{Path, PathBuf};
use std::str::FromStr;
use std::sync::RwLock;
use std::time::SystemTime;

use base64::engine::general_purpose::STANDARD as BASE64;
use base64::Engine as _;
use ed25519_dalek::{Signature as EdSignature, Signer as _, SigningKey, Verifier as _, VerifyingKey};
use fips204::ml_dsa_65;
use fips204::traits::{KeyGen, SerDes, Signer as _, Verifier as _};
use rand::rngs::OsRng;
use serde::{Deserialize, Deserializer, Serialize, Serializer};
use sha2::{Digest, Sha256};
use url::Url;
use zeroize::Zeroizing;

use crate::MeshError;

pub const ALPN_PROTOCOL: &str = "pebble-mesh/1";
pub const DEFAULT_IDENTITY_FILE: &str = "mesh-identity.json";
pub const PQ_SIGNATURE_ALGORITHM: &str = "ml-dsa-65";
pub const PQC_KEY_SEED_DOMAIN: &str = "pebble-mesh-mldsa65-seed-v1:";
pub const PQC_EKM_LABEL: &str = "EXPORTER-pebble-mesh-pqc-auth-v1";
pub const PQC_ATTEST_DOMAIN: &str = "pebble-mesh-pqc-attest-v1:";
pub const PQC_HYBRID_SIG_DOMAIN: &str = "pebble-mesh-hybrid-sig-v1:";

pub const ZERO_PEER_ID: PeerId = PeerId([0u8; 32]);

/// 32-byte Ed25519 public key uniquely identifying a mesh peer.
#[derive(Clone, Copy, PartialEq, Eq, Hash, PartialOrd, Ord, Default)]
pub struct PeerId(pub [u8; 32]);

impl PeerId {
    pub fn is_zero(&self) -> bool {
        self.0 == [0u8; 32]
    }

    pub fn short_string(&self) -> String {
        hex::encode(&self.0[..6])
    }

    pub fn as_bytes(&self) -> &[u8; 32] {
        &self.0
    }

    pub fn to_bytes(&self) -> [u8; 32] {
        self.0
    }

    pub fn from_public_key_bytes(bytes: &[u8]) -> Result<Self, MeshError> {
        if bytes.len() != 32 {
            return Err(MeshError::InvalidPeerId(format!(
                "expected 32-byte Ed25519 key, got {}",
                bytes.len()
            )));
        }
        let mut id = [0u8; 32];
        id.copy_from_slice(bytes);
        let pid = PeerId(id);
        if pid.is_zero() {
            return Err(MeshError::InvalidPeerId("zero public key".into()));
        }
        Ok(pid)
    }

    pub fn verifying_key(&self) -> Result<VerifyingKey, MeshError> {
        VerifyingKey::from_bytes(&self.0)
            .map_err(|e| MeshError::InvalidPeerId(format!("invalid Ed25519 key: {e}")))
    }

    pub fn parse(raw: &str) -> Result<Self, MeshError> {
        let s = raw.trim();
        let s = s.strip_prefix("peer:").unwrap_or(s);
        let s = s.strip_prefix("PEER:").unwrap_or(s);
        if s.len() != 64 {
            return Err(MeshError::InvalidPeerId(format!(
                "expected 64 hex chars, got {}",
                s.len()
            )));
        }
        let decoded = hex::decode(s)
            .map_err(|e| MeshError::InvalidPeerId(format!("invalid hex: {e}")))?;
        Self::from_public_key_bytes(&decoded)
    }
}

impl fmt::Display for PeerId {
    fn fmt(&self, f: &mut fmt::Formatter<'_>) -> fmt::Result {
        f.write_str(&hex::encode(self.0))
    }
}

impl fmt::Debug for PeerId {
    fn fmt(&self, f: &mut fmt::Formatter<'_>) -> fmt::Result {
        write!(f, "PeerId({})", self.short_string())
    }
}

impl FromStr for PeerId {
    type Err = MeshError;
    fn from_str(s: &str) -> Result<Self, Self::Err> {
        PeerId::parse(s)
    }
}

impl Serialize for PeerId {
    fn serialize<S: Serializer>(&self, serializer: S) -> Result<S::Ok, S::Error> {
        serializer.serialize_str(&self.to_string())
    }
}

impl<'de> Deserialize<'de> for PeerId {
    fn deserialize<D: Deserializer<'de>>(deserializer: D) -> Result<Self, D::Error> {
        let s = String::deserialize(deserializer)?;
        PeerId::parse(&s).map_err(serde::de::Error::custom)
    }
}

/// Custom base64 serde module for Go `[]byte` JSON compatibility.
mod serde_b64 {
    use super::*;

    pub fn serialize<S: Serializer>(bytes: &[u8], serializer: S) -> Result<S::Ok, S::Error> {
        serializer.serialize_str(&BASE64.encode(bytes))
    }

    pub fn deserialize<'de, D: Deserializer<'de>>(deserializer: D) -> Result<Vec<u8>, D::Error> {
        let s = String::deserialize(deserializer)?;
        BASE64
            .decode(s.trim())
            .map_err(serde::de::Error::custom)
    }
}

/// Hybrid classical + post-quantum signature (`Ed25519 + ML-DSA-65`).
/// JSON fields match Go `mesh.HybridSignature` (`ed25519`, `mldsa65` as base64).
#[derive(Clone, Debug, PartialEq, Eq, Serialize, Deserialize)]
pub struct HybridSignature {
    #[serde(with = "serde_b64")]
    pub ed25519: Vec<u8>,
    #[serde(with = "serde_b64")]
    pub mldsa65: Vec<u8>,
}

impl HybridSignature {
    /// Encodes `HybridSignature` as a CBOR map with integer keys `{1: ed25519, 2: mldsa65}`
    /// matching Go `cbor:"1,keyasint"` / `cbor:"2,keyasint"`.
    pub fn encode_cbor_int_keys(&self) -> Result<Vec<u8>, MeshError> {
        use ciborium::Value;
        let map = Value::Map(vec![
            (Value::Integer(1.into()), Value::Bytes(self.ed25519.clone())),
            (Value::Integer(2.into()), Value::Bytes(self.mldsa65.clone())),
        ]);
        let mut out = Vec::new();
        ciborium::into_writer(&map, &mut out)
            .map_err(|e| MeshError::Serde(format!("encode HybridSignature CBOR: {e}")))?;
        Ok(out)
    }

    /// Decodes `HybridSignature` from a CBOR map with integer keys `{1: ed25519, 2: mldsa65}`
    /// matching Go `cbor:"1,keyasint"` / `cbor:"2,keyasint"`.
    pub fn decode_cbor_int_keys(raw: &[u8]) -> Result<Self, MeshError> {
        use ciborium::Value;
        let val: Value = ciborium::from_reader(raw)
            .map_err(|e| MeshError::Serde(format!("decode HybridSignature CBOR: {e}")))?;
        let entries = match val {
            Value::Map(m) => m,
            _ => {
                return Err(MeshError::Serde(
                    "HybridSignature CBOR payload is not a map".into(),
                ))
            }
        };
        let mut ed25519 = None;
        let mut mldsa65 = None;
        for (k, v) in entries {
            if let Value::Integer(int) = k {
                let key_i128: i128 = int.into();
                match key_i128 {
                    1 => {
                        if let Value::Bytes(b) = v {
                            ed25519 = Some(b);
                        }
                    }
                    2 => {
                        if let Value::Bytes(b) = v {
                            mldsa65 = Some(b);
                        }
                    }
                    _ => {}
                }
            }
        }
        Ok(Self {
            ed25519: ed25519
                .ok_or_else(|| MeshError::Serde("HybridSignature CBOR missing key 1 (ed25519)".into()))?,
            mldsa65: mldsa65
                .ok_or_else(|| MeshError::Serde("HybridSignature CBOR missing key 2 (mldsa65)".into()))?,
        })
    }
}

/// Computes the exact SHA-256 transcript matching Go `hybridSigTranscript`.
pub fn hybrid_sig_transcript(domain: &str, msg: &[u8]) -> [u8; 32] {
    let mut h = Sha256::new();
    h.update(PQC_HYBRID_SIG_DOMAIN.as_bytes());
    h.update((domain.len() as u32).to_be_bytes());
    h.update(domain.as_bytes());
    h.update((msg.len() as u32).to_be_bytes());
    h.update(msg);
    let out = h.finalize();
    let mut arr = [0u8; 32];
    arr.copy_from_slice(&out);
    arr
}

/// Computes SHA-256 hex fingerprint of an ML-DSA-65 public key.
pub fn pq_public_key_fingerprint(pq_pub: &ml_dsa_65::PublicKey) -> String {
    let sum = Sha256::digest(pq_pub.clone().into_bytes());
    hex::encode(sum)
}

/// Derives a deterministic ML-DSA-65 keypair from a 32-byte Ed25519 seed,
/// matching Go `derivePQKeyFromEdSeed`.
fn derive_pq_key_from_ed_seed(
    ed_seed: &[u8; 32],
) -> (ml_dsa_65::PublicKey, ml_dsa_65::PrivateKey, Zeroizing<[u8; 32]>) {
    let mut h = Sha256::new();
    h.update(PQC_KEY_SEED_DOMAIN.as_bytes());
    h.update(ed_seed);
    let digest = h.finalize();
    let mut pq_seed = Zeroizing::new([0u8; 32]);
    pq_seed.copy_from_slice(&digest);
    let (pk, sk) = ml_dsa_65::KG::keygen_from_seed(&pq_seed);
    (pk, sk, pq_seed)
}

/// Hybrid peer identity combining Ed25519 (for mTLS & PeerId) and ML-DSA-65 (for PQ hybrid signatures).
pub struct Identity {
    ed_signing: SigningKey,
    ed_verifying: VerifyingKey,
    peer_id: PeerId,
    pq_seed: Zeroizing<[u8; 32]>,
    pq_private: ml_dsa_65::PrivateKey,
    pq_public: ml_dsa_65::PublicKey,
}

impl Clone for Identity {
    fn clone(&self) -> Self {
        let ed_seed = self.ed_signing.to_bytes();
        let ed_signing = SigningKey::from_bytes(&ed_seed);
        let ed_verifying = ed_signing.verifying_key();
        let (pq_public, pq_private) = ml_dsa_65::KG::keygen_from_seed(&self.pq_seed);
        Self {
            ed_signing,
            ed_verifying,
            peer_id: self.peer_id,
            pq_seed: self.pq_seed.clone(),
            pq_private,
            pq_public,
        }
    }
}

impl fmt::Debug for Identity {
    fn fmt(&self, f: &mut fmt::Formatter<'_>) -> fmt::Result {
        f.debug_struct("Identity")
            .field("peer_id", &self.peer_id)
            .field("pq_fingerprint", &self.pq_public_key_fingerprint())
            .finish()
    }
}

impl Identity {
    /// Generates a fresh random Ed25519 + ML-DSA-65 hybrid identity.
    pub fn generate() -> Result<Self, MeshError> {
        let ed_signing = SigningKey::generate(&mut OsRng);
        let ed_verifying = ed_signing.verifying_key();
        let peer_id = PeerId::from_public_key_bytes(ed_verifying.as_bytes())?;

        let mut pq_seed = Zeroizing::new([0u8; 32]);
        rand::RngCore::fill_bytes(&mut OsRng, &mut *pq_seed);
        let (pq_public, pq_private) = ml_dsa_65::KG::keygen_from_seed(&pq_seed);

        Ok(Self {
            ed_signing,
            ed_verifying,
            peer_id,
            pq_seed,
            pq_private,
            pq_public,
        })
    }

    /// Deterministically constructs an identity from a 32-byte Ed25519 seed,
    /// deriving the ML-DSA-65 seed with `PQC_KEY_SEED_DOMAIN` (matching Go `IdentityFromSeed`).
    pub fn from_ed25519_seed(seed: [u8; 32]) -> Result<Self, MeshError> {
        let ed_signing = SigningKey::from_bytes(&seed);
        let ed_verifying = ed_signing.verifying_key();
        let peer_id = PeerId::from_public_key_bytes(ed_verifying.as_bytes())?;
        let (pq_public, pq_private, pq_seed) = derive_pq_key_from_ed_seed(&seed);
        Ok(Self {
            ed_signing,
            ed_verifying,
            peer_id,
            pq_seed,
            pq_private,
            pq_public,
        })
    }

    /// Constructs an identity from explicit Ed25519 and ML-DSA-65 seeds.
    pub fn from_seeds(ed_seed: [u8; 32], pq_seed: [u8; 32]) -> Result<Self, MeshError> {
        let ed_signing = SigningKey::from_bytes(&ed_seed);
        let ed_verifying = ed_signing.verifying_key();
        let peer_id = PeerId::from_public_key_bytes(ed_verifying.as_bytes())?;
        let pq_seed = Zeroizing::new(pq_seed);
        let (pq_public, pq_private) = ml_dsa_65::KG::keygen_from_seed(&pq_seed);
        Ok(Self {
            ed_signing,
            ed_verifying,
            peer_id,
            pq_seed,
            pq_private,
            pq_public,
        })
    }

    pub fn peer_id(&self) -> PeerId {
        self.peer_id
    }

    pub fn ed25519_signing_key(&self) -> &SigningKey {
        &self.ed_signing
    }

    pub fn ed25519_verifying_key(&self) -> &VerifyingKey {
        &self.ed_verifying
    }

    pub fn ed25519_seed(&self) -> Zeroizing<[u8; 32]> {
        Zeroizing::new(self.ed_signing.to_bytes())
    }

    pub fn pq_public_key(&self) -> &ml_dsa_65::PublicKey {
        &self.pq_public
    }

    pub fn pq_public_key_bytes(&self) -> [u8; ml_dsa_65::PK_LEN] {
        self.pq_public.clone().into_bytes()
    }

    pub fn pq_public_key_fingerprint(&self) -> String {
        pq_public_key_fingerprint(&self.pq_public)
    }

    /// Signs a raw message digest with the local ML-DSA-65 private key (empty context).
    pub fn sign_pq_raw(&self, msg: &[u8]) -> Result<Vec<u8>, MeshError> {
        let pq_sig = self
            .pq_private
            .try_sign(msg, b"")
            .map_err(|e| MeshError::PqcAuthFailed(format!("sign ML-DSA-65: {e}")))?;
        Ok(pq_sig.to_vec())
    }

    /// Signs `(domain, msg)` with both Ed25519 and ML-DSA-65 over the shared SHA-256 transcript.
    pub fn sign_hybrid(&self, domain: &str, msg: &[u8]) -> Result<HybridSignature, MeshError> {
        let transcript = hybrid_sig_transcript(domain, msg);
        let ed_sig = self.ed_signing.sign(&transcript);
        let pq_sig = self.sign_pq_raw(&transcript)?;
        Ok(HybridSignature {
            ed25519: ed_sig.to_bytes().to_vec(),
            mldsa65: pq_sig,
        })
    }

    /// Persists the identity atomically in Go-compatible `mesh-identity.json` v2 format
    /// with `0o700` directory, unique temp file, explicit `0o600` permissions on the open handle,
    /// `sync_all()`, and atomic `rename`.
    pub fn save_to_path(&self, path: &Path) -> Result<(), MeshError> {
        if let Some(parent) = path.parent() {
            if !parent.as_os_str().is_empty() {
                fs::create_dir_all(parent)?;
                #[cfg(unix)]
                {
                    use std::os::unix::fs::PermissionsExt;
                    let _ = fs::set_permissions(parent, fs::Permissions::from_mode(0o700));
                }
            }
        }
        let ed_seed = Zeroizing::new(self.ed_signing.to_bytes());
        let doc = PersistedIdentity {
            version: 2,
            peer_id: self.peer_id.to_string(),
            seed_b64: BASE64.encode(*ed_seed),
            pq_alg: Some(PQ_SIGNATURE_ALGORITHM.to_string()),
            pq_seed_b64: Some(BASE64.encode(*self.pq_seed)),
            pq_pub_hash: Some(self.pq_public_key_fingerprint()),
        };
        let mut raw = Zeroizing::new(
            serde_json::to_vec_pretty(&doc)
                .map_err(|e| MeshError::Serde(format!("encode mesh identity: {e}")))?,
        );
        raw.push(b'\n');

        let nonce: u64 = rand::Rng::gen(&mut OsRng);
        let tmp = PathBuf::from(format!(
            "{}.{}.{nonce:016x}.tmp",
            path.display(),
            std::process::id()
        ));
        let mut opts = OpenOptions::new();
        opts.write(true).create_new(true);
        #[cfg(unix)]
        {
            use std::os::unix::fs::OpenOptionsExt;
            opts.mode(0o600);
        }
        let mut f = opts.open(&tmp)?;
        #[cfg(unix)]
        {
            use std::os::unix::fs::PermissionsExt;
            if let Err(e) = f.set_permissions(fs::Permissions::from_mode(0o600)) {
                drop(f);
                let _ = fs::remove_file(&tmp);
                return Err(e.into());
            }
        }
        if let Err(e) = f.write_all(&raw).and_then(|_| f.sync_all()) {
            drop(f);
            let _ = fs::remove_file(&tmp);
            return Err(e.into());
        }
        drop(f);
        if let Err(e) = fs::rename(&tmp, path) {
            let _ = fs::remove_file(&tmp);
            return Err(e.into());
        }
        Ok(())
    }

    /// Alias for [`Identity::save_to_path`].
    pub fn save(&self, path: &Path) -> Result<(), MeshError> {
        self.save_to_path(path)
    }

    /// Loads an identity from a `mesh-identity.json` file.
    pub fn load(path: &Path) -> Result<Self, MeshError> {
        let raw = Zeroizing::new(fs::read(path)?);
        let doc: PersistedIdentity = serde_json::from_slice(&raw)
            .map_err(|e| MeshError::Serde(format!("decode mesh identity: {e}")))?;
        let seed_vec = Zeroizing::new(
            BASE64
                .decode(doc.seed_b64.trim())
                .map_err(|e| MeshError::Serde(format!("decode seed: {e}")))?,
        );
        if seed_vec.len() != 32 {
            return Err(MeshError::InvalidPeerId(format!(
                "invalid Ed25519 seed length {}",
                seed_vec.len()
            )));
        }
        let mut seed = Zeroizing::new([0u8; 32]);
        seed.copy_from_slice(&seed_vec);
        let mut id = Self::from_ed25519_seed(*seed)?;
        if !doc.peer_id.is_empty() {
            let declared = PeerId::parse(&doc.peer_id)?;
            if declared != id.peer_id {
                return Err(MeshError::PeerMismatch {
                    got: id.peer_id.to_string(),
                    expected: declared.to_string(),
                });
            }
        }
        if let Some(pq_seed_b64) = doc.pq_seed_b64.as_deref().map(str::trim).filter(|s| !s.is_empty()) {
            if let Some(alg) = doc.pq_alg.as_deref() {
                if !alg.is_empty() && alg != PQ_SIGNATURE_ALGORITHM {
                    return Err(MeshError::PqcAuthFailed(format!("unsupported pqAlg {alg:?}")));
                }
            }
            let pq_vec = Zeroizing::new(
                BASE64
                    .decode(pq_seed_b64)
                    .map_err(|e| MeshError::Serde(format!("decode pqSeed: {e}")))?,
            );
            if pq_vec.len() != 32 {
                return Err(MeshError::PqcAuthFailed(format!(
                    "invalid pqSeed length {}",
                    pq_vec.len()
                )));
            }
            let mut pq_seed = Zeroizing::new([0u8; 32]);
            pq_seed.copy_from_slice(&pq_vec);
            let (pq_public, pq_private) = ml_dsa_65::KG::keygen_from_seed(&pq_seed);
            if let Some(expected_hash) = doc.pq_pub_hash.as_deref().map(str::trim).filter(|s| !s.is_empty()) {
                let actual = pq_public_key_fingerprint(&pq_public);
                if actual != expected_hash {
                    return Err(MeshError::PqcAuthFailed(
                        "pq public key hash mismatch".into(),
                    ));
                }
            }
            id.pq_seed = pq_seed;
            id.pq_public = pq_public;
            id.pq_private = pq_private;
        }
        Ok(id)
    }

    pub fn load_or_create(state_dir: &Path) -> Result<Self, MeshError> {
        let path: PathBuf = state_dir.join(DEFAULT_IDENTITY_FILE);
        if path.exists() {
            return Self::load(&path);
        }
        let id = Self::generate()?;
        id.save(&path)?;
        Ok(id)
    }
}

#[derive(Serialize, Deserialize)]
struct PersistedIdentity {
    version: u32,
    #[serde(rename = "peerId")]
    peer_id: String,
    #[serde(rename = "seed")]
    seed_b64: String,
    #[serde(rename = "pqAlg", skip_serializing_if = "Option::is_none")]
    pq_alg: Option<String>,
    #[serde(rename = "pqSeed", skip_serializing_if = "Option::is_none")]
    pq_seed_b64: Option<String>,
    #[serde(rename = "pqPubHash", skip_serializing_if = "Option::is_none")]
    pq_pub_hash: Option<String>,
}

/// Verifies both the Ed25519 and ML-DSA-65 components of a `HybridSignature`.
pub fn verify_hybrid(
    peer: PeerId,
    pq_pub: &ml_dsa_65::PublicKey,
    domain: &str,
    msg: &[u8],
    sig: &HybridSignature,
) -> Result<(), MeshError> {
    if peer.is_zero() {
        return Err(MeshError::InvalidPeerId("zero peer id".into()));
    }
    let transcript = hybrid_sig_transcript(domain, msg);
    let vk = peer.verifying_key()?;
    if sig.ed25519.len() != 64 {
        return Err(MeshError::PqcAuthFailed("invalid Ed25519 signature length".into()));
    }
    let mut ed_bytes = [0u8; 64];
    ed_bytes.copy_from_slice(&sig.ed25519);
    let ed_sig = EdSignature::from_bytes(&ed_bytes);
    vk.verify(&transcript, &ed_sig)
        .map_err(|_| MeshError::PqcAuthFailed("invalid Ed25519 signature".into()))?;

    if sig.mldsa65.len() != ml_dsa_65::SIG_LEN {
        return Err(MeshError::PqcAuthFailed(format!(
            "invalid ML-DSA-65 signature length: got {}, want {}",
            sig.mldsa65.len(),
            ml_dsa_65::SIG_LEN
        )));
    }
    let mut pq_bytes = [0u8; ml_dsa_65::SIG_LEN];
    pq_bytes.copy_from_slice(&sig.mldsa65);
    if !pq_pub.verify(&transcript, &pq_bytes, b"") {
        return Err(MeshError::PqcAuthFailed("invalid ML-DSA-65 signature".into()));
    }
    Ok(())
}

/// Thread-safe cluster peer authorization & revocation manifest.
#[derive(Default)]
pub struct ClusterManifest {
    revoked: RwLock<HashMap<PeerId, SystemTime>>,
    allowed: RwLock<Option<HashSet<PeerId>>>,
    pinned_pq_keys: RwLock<HashMap<PeerId, ml_dsa_65::PublicKey>>,
}

impl fmt::Debug for ClusterManifest {
    fn fmt(&self, f: &mut fmt::Formatter<'_>) -> fmt::Result {
        f.debug_struct("ClusterManifest")
            .field(
                "revoked_count",
                &self.revoked.read().unwrap_or_else(|e| e.into_inner()).len(),
            )
            .field(
                "allowlist_enabled",
                &self
                    .allowed
                    .read()
                    .unwrap_or_else(|e| e.into_inner())
                    .is_some(),
            )
            .finish()
    }
}

impl ClusterManifest {
    pub fn new(revoked: impl IntoIterator<Item = PeerId>) -> Self {
        let now = SystemTime::now();
        let map = revoked
            .into_iter()
            .filter(|p| !p.is_zero())
            .map(|p| (p, now))
            .collect();
        Self {
            revoked: RwLock::new(map),
            allowed: RwLock::new(None),
            pinned_pq_keys: RwLock::new(HashMap::new()),
        }
    }

    /// Enables an explicit allow-list mode; only peers in `allowed` (and not revoked) are authorized.
    pub fn set_allowed_peers(&self, peers: impl IntoIterator<Item = PeerId>) {
        let set: HashSet<PeerId> = peers.into_iter().filter(|p| !p.is_zero()).collect();
        *self.allowed.write().unwrap_or_else(|e| e.into_inner()) = Some(set);
    }

    pub fn allow(&self, peer: PeerId) {
        if peer.is_zero() {
            return;
        }
        let mut guard = self.allowed.write().unwrap_or_else(|e| e.into_inner());
        guard.get_or_insert_with(HashSet::new).insert(peer);
    }

    pub fn revoke(&self, peer: PeerId) {
        if peer.is_zero() {
            return;
        }
        self.revoked
            .write()
            .unwrap_or_else(|e| e.into_inner())
            .insert(peer, SystemTime::now());
    }

    pub fn unrevoke(&self, peer: PeerId) {
        self.revoked
            .write()
            .unwrap_or_else(|e| e.into_inner())
            .remove(&peer);
    }

    pub fn is_revoked(&self, peer: PeerId) -> bool {
        self.revoked
            .read()
            .unwrap_or_else(|e| e.into_inner())
            .contains_key(&peer)
    }

    /// Returns `Ok(())` if `peer` is not revoked and (if an allowlist is configured) is allowed.
    pub fn check_peer(&self, peer: PeerId) -> Result<(), MeshError> {
        if peer.is_zero() {
            return Err(MeshError::InvalidPeerId("zero peer id".into()));
        }
        if self.is_revoked(peer) {
            return Err(MeshError::PeerRevoked(peer.short_string()));
        }
        if let Some(ref set) = *self.allowed.read().unwrap_or_else(|e| e.into_inner()) {
            if !set.contains(&peer) {
                return Err(MeshError::PeerUnauthorized(peer.short_string()));
            }
        }
        Ok(())
    }

    pub fn pin_pq_key(&self, peer: PeerId, pq_pub: ml_dsa_65::PublicKey) {
        if !peer.is_zero() {
            self.pinned_pq_keys
                .write()
                .unwrap_or_else(|e| e.into_inner())
                .insert(peer, pq_pub);
        }
    }

    pub fn pinned_pq_key(&self, peer: PeerId) -> Option<ml_dsa_65::PublicKey> {
        self.pinned_pq_keys
            .read()
            .unwrap_or_else(|e| e.into_inner())
            .get(&peer)
            .cloned()
    }
}

#[derive(Clone, Debug, Default, PartialEq, Eq)]
pub struct PeerLinkOptions {
    pub relay: String,
    pub tailcat_addr: String,
    pub extra_addrs: Vec<String>,
}

#[derive(Clone, Debug, Default, PartialEq, Eq)]
pub struct ParsedPeerTarget {
    pub peer: Option<PeerId>,
    pub addr: String,
    pub relay: String,
    pub tailcat_addr: String,
    pub extra_addrs: Vec<String>,
}

impl ParsedPeerTarget {
    pub fn all_addrs(&self) -> Vec<String> {
        let mut out = Vec::new();
        let mut seen = HashSet::new();
        for raw in std::iter::once(self.addr.as_str()).chain(self.extra_addrs.iter().map(|s| s.as_str())) {
            let a = raw.trim();
            if !a.is_empty() && seen.insert(a.to_string()) {
                out.push(a.to_string());
            }
        }
        out
    }
}

pub fn format_peer_link(peer: PeerId, addr: &str) -> String {
    let addr = addr.trim();
    if addr.is_empty() {
        format!("mesh://{peer}")
    } else {
        format!("mesh://{peer}@{addr}")
    }
}

pub fn format_peer_link_with_options(peer: PeerId, addr: &str, opts: &PeerLinkOptions) -> String {
    let primary = addr.trim();
    let base = format_peer_link(peer, primary);
    let mut params: Vec<(String, String)> = Vec::new();
    let mut seen = HashSet::new();
    if !primary.is_empty() {
        seen.insert(primary.to_string());
    }
    for raw in &opts.extra_addrs {
        let ea = raw.trim();
        if ea.is_empty() || ea.parse::<SocketAddr>().is_err() {
            continue;
        }
        if seen.insert(ea.to_string()) {
            params.push(("addr".into(), ea.to_string()));
        }
    }
    if !opts.relay.trim().is_empty() {
        params.push(("relay".into(), opts.relay.trim().to_string()));
    }
    if !opts.tailcat_addr.trim().is_empty() {
        params.push(("tailcat".into(), opts.tailcat_addr.trim().to_string()));
    }
    if params.is_empty() {
        return base;
    }
    let query: String = url::form_urlencoded::Serializer::new(String::new())
        .extend_pairs(params)
        .finish();
    format!("{base}?{query}")
}

pub fn parse_peer_target(raw: &str) -> Result<(Option<PeerId>, String), MeshError> {
    let parsed = parse_peer_target_full(raw)?;
    Ok((parsed.peer, parsed.addr))
}

pub fn parse_peer_target_full(raw: &str) -> Result<ParsedPeerTarget, MeshError> {
    let s = raw.trim();
    if s.is_empty() {
        return Err(MeshError::InvalidPeerId("empty mesh target".into()));
    }
    if s.contains("://") {
        let u = Url::parse(s)
            .map_err(|_| MeshError::InvalidPeerId(format!("invalid mesh link {raw:?}")))?;
        if !u.scheme().eq_ignore_ascii_case("mesh") {
            return Err(MeshError::InvalidPeerId(format!("invalid mesh link {raw:?}")));
        }
        let mut relay = String::new();
        let mut tailcat_addr = String::new();
        let mut extra_addrs = Vec::new();
        let mut seen_extra = HashSet::new();
        for (k, v) in u.query_pairs() {
            match k.as_ref() {
                "relay" if relay.is_empty() => relay = v.trim().to_string(),
                "tailcat" if tailcat_addr.is_empty() => tailcat_addr = v.trim().to_string(),
                "addr" => {
                    let ea = v.trim();
                    if !ea.is_empty() && seen_extra.insert(ea.to_string()) {
                        extra_addrs.push(ea.to_string());
                    }
                }
                _ => {}
            }
        }
        let host_port = match (u.host_str(), u.port()) {
            (Some(h), Some(p)) => format!("{h}:{p}"),
            (Some(h), None) => h.to_string(),
            _ => String::new(),
        };
        if !u.username().is_empty() {
            let pid = PeerId::parse(u.username())?;
            if host_port.is_empty() {
                return Ok(ParsedPeerTarget {
                    peer: Some(pid),
                    addr: String::new(),
                    relay,
                    tailcat_addr,
                    extra_addrs,
                });
            }
            extra_addrs.retain(|a| a != &host_port);
            return Ok(ParsedPeerTarget {
                peer: Some(pid),
                addr: host_port,
                relay,
                tailcat_addr,
                extra_addrs,
            });
        }
        if let Ok(pid) = PeerId::parse(&host_port) {
            return Ok(ParsedPeerTarget {
                peer: Some(pid),
                addr: String::new(),
                relay,
                tailcat_addr,
                extra_addrs,
            });
        }
        if !host_port.is_empty() && host_port.contains(':') {
            extra_addrs.retain(|a| a != &host_port);
            return Ok(ParsedPeerTarget {
                peer: None,
                addr: host_port,
                relay,
                tailcat_addr,
                extra_addrs,
            });
        }
        return Err(MeshError::InvalidPeerId(format!("invalid mesh link {raw:?}")));
    }
    if let Some((left, right)) = s.split_once('@') {
        let pid = PeerId::parse(left)?;
        let right = right.trim();
        return Ok(ParsedPeerTarget {
            peer: Some(pid),
            addr: right.to_string(),
            ..Default::default()
        });
    }
    if let Ok(pid) = PeerId::parse(s) {
        return Ok(ParsedPeerTarget {
            peer: Some(pid),
            ..Default::default()
        });
    }
    if s.contains(':') {
        return Ok(ParsedPeerTarget {
            addr: s.to_string(),
            ..Default::default()
        });
    }
    Err(MeshError::InvalidPeerId(format!(
        "invalid mesh peer target {raw:?}"
    )))
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn hybrid_identity_sign_verify_and_tamper_rejection() {
        let id = Identity::generate().unwrap();
        let sig = id.sign_hybrid("test-domain", b"hello-pebble").unwrap();
        verify_hybrid(id.peer_id(), id.pq_public_key(), "test-domain", b"hello-pebble", &sig)
            .expect("valid hybrid signature");

        // Wrong message
        assert!(verify_hybrid(
            id.peer_id(),
            id.pq_public_key(),
            "test-domain",
            b"tampered",
            &sig
        )
        .is_err());

        // Wrong domain
        assert!(verify_hybrid(
            id.peer_id(),
            id.pq_public_key(),
            "other-domain",
            b"hello-pebble",
            &sig
        )
        .is_err());

        // Tamper ML-DSA-65 byte
        let mut bad_pq = sig.clone();
        bad_pq.mldsa65[0] ^= 0xff;
        assert!(verify_hybrid(
            id.peer_id(),
            id.pq_public_key(),
            "test-domain",
            b"hello-pebble",
            &bad_pq
        )
        .is_err());

        // Tamper Ed25519 byte
        let mut bad_ed = sig;
        bad_ed.ed25519[0] ^= 0xff;
        assert!(verify_hybrid(
            id.peer_id(),
            id.pq_public_key(),
            "test-domain",
            b"hello-pebble",
            &bad_ed
        )
        .is_err());
    }

    #[test]
    fn peer_id_parse_and_link_roundtrip() {
        let id = Identity::generate().unwrap();
        let hex_str = id.peer_id().to_string();
        assert_eq!(hex_str.len(), 64);
        assert_eq!(PeerId::parse(&format!("peer:{hex_str}")).unwrap(), id.peer_id());
        assert_eq!(PeerId::parse(&format!("PEER:{hex_str}")).unwrap(), id.peer_id());

        let link = format_peer_link_with_options(
            id.peer_id(),
            "127.0.0.1:9443",
            &PeerLinkOptions {
                relay: "10.0.0.1:4433".into(),
                tailcat_addr: "100.64.0.1:9443".into(),
                extra_addrs: vec!["192.168.1.5:9443".into()],
            },
        );
        let parsed = parse_peer_target_full(&link).unwrap();
        assert_eq!(parsed.peer, Some(id.peer_id()));
        assert_eq!(parsed.addr, "127.0.0.1:9443");
        assert_eq!(parsed.relay, "10.0.0.1:4433");
        assert_eq!(parsed.tailcat_addr, "100.64.0.1:9443");
        assert_eq!(parsed.extra_addrs, vec!["192.168.1.5:9443".to_string()]);
    }

    #[test]
    fn cluster_manifest_revocation_and_allowlist() {
        let id1 = Identity::generate().unwrap();
        let id2 = Identity::generate().unwrap();
        let manifest = ClusterManifest::new([]);
        assert!(manifest.check_peer(id1.peer_id()).is_ok());

        manifest.revoke(id1.peer_id());
        assert!(manifest.is_revoked(id1.peer_id()));
        assert!(matches!(
            manifest.check_peer(id1.peer_id()),
            Err(MeshError::PeerRevoked(_))
        ));

        manifest.unrevoke(id1.peer_id());
        assert!(manifest.check_peer(id1.peer_id()).is_ok());

        manifest.set_allowed_peers([id1.peer_id()]);
        assert!(manifest.check_peer(id1.peer_id()).is_ok());
        assert!(matches!(
            manifest.check_peer(id2.peer_id()),
            Err(MeshError::PeerUnauthorized(_))
        ));
    }

    #[test]
    fn hybrid_signature_cbor_int_keys_and_json_parity() {
        let id = Identity::generate().unwrap();
        let sig = id.sign_hybrid("cbor-domain", b"payload-123").unwrap();

        let cbor_bytes = sig.encode_cbor_int_keys().unwrap();
        let decoded = HybridSignature::decode_cbor_int_keys(&cbor_bytes).unwrap();
        assert_eq!(decoded, sig);

        // Verify integer keys 1 and 2 on the wire
        let val: ciborium::Value = ciborium::from_reader(cbor_bytes.as_slice()).unwrap();
        match val {
            ciborium::Value::Map(entries) => {
                assert_eq!(entries.len(), 2);
                assert_eq!(entries[0].0, ciborium::Value::Integer(1.into()));
                assert_eq!(entries[1].0, ciborium::Value::Integer(2.into()));
            }
            other => panic!("expected CBOR map, got {other:?}"),
        }

        // JSON tags remain "ed25519" and "mldsa65"
        let json_str = serde_json::to_string(&sig).unwrap();
        assert!(json_str.contains("\"ed25519\""));
        assert!(json_str.contains("\"mldsa65\""));
        let json_dec: HybridSignature = serde_json::from_str(&json_str).unwrap();
        assert_eq!(json_dec, sig);
    }

    #[test]
    fn atomic_identity_save_to_path_sets_0600_and_roundtrips() {
        let id = Identity::generate().unwrap();
        let nonce: u64 = rand::Rng::gen(&mut OsRng);
        let dir = std::env::temp_dir().join(format!("pebble-mesh-id-test-{nonce:016x}"));
        let path = dir.join(DEFAULT_IDENTITY_FILE);
        id.save_to_path(&path).unwrap();

        #[cfg(unix)]
        {
            use std::os::unix::fs::PermissionsExt;
            let mode = fs::metadata(&path).unwrap().permissions().mode() & 0o777;
            assert_eq!(mode, 0o600, "identity file must be 0o600");
        }

        let loaded = Identity::load(&path).unwrap();
        assert_eq!(loaded.peer_id(), id.peer_id());
        assert_eq!(loaded.pq_public_key_bytes(), id.pq_public_key_bytes());

        // No leftover .tmp files
        let leftover_tmp = fs::read_dir(&dir)
            .unwrap()
            .filter_map(|e| e.ok())
            .any(|e| e.file_name().to_string_lossy().ends_with(".tmp"));
        assert!(!leftover_tmp, "temp file must be renamed away");

        let _ = fs::remove_dir_all(&dir);
    }
}
