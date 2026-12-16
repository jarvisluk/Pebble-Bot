use std::collections::{BTreeMap, HashSet};
use std::fs::{self, OpenOptions};
use std::io::Write;
use std::path::{Path, PathBuf};
use std::sync::RwLock;

use base64::engine::general_purpose::STANDARD as BASE64;
use base64::Engine as _;
use chacha20poly1305::aead::{Aead, KeyInit, Payload};
use chacha20poly1305::{XChaCha20Poly1305, XNonce};
use fips203::ml_kem_1024;
use fips203::traits::{Decaps, Encaps, KeyGen, SerDes};
use fips204::ml_dsa_65;
use hkdf::Hkdf;
use pebble_mesh::{verify_hybrid, HybridSignature, Identity, PeerId};
use rand::rngs::OsRng;
use rand::RngCore;
use serde::{Deserialize, Serialize};
use sha2::{Digest, Sha256, Sha512};
use x25519_dalek::{PublicKey as X25519PublicKey, StaticSecret as X25519StaticSecret};
use zeroize::{Zeroize, ZeroizeOnDrop, Zeroizing};

use crate::types::{new_key_id, SecretPayload, StoredRecord, PQC_SUITE_V1};
use crate::VaultError;

pub const KEYRING_FILENAME: &str = "vault-keyring.json";
pub const DEK_INFO_PREFIX: &str = "pebble-vault-dek-v1:";
pub const KEM_WRAP_INFO_PREFIX: &str = "pebble-vault-kem-v1:";
pub const GRANT_SIGN_DOMAIN: &str = "pebble-vault-grant-v1";
pub const RECORD_SIGN_DOMAIN: &str = "pebble-vault-item-v1";
pub const RECORD_SIGN_DOMAIN_V2: &str = "pebble-vault-item-v2";
pub const KEM_PUB_BIND_SIGN_DOMAIN: &str = "pebble-vault-kem-pub-v1";

/// Public half of an `X25519 + ML-KEM-1024` hybrid KEM keypair.
#[derive(Clone, Debug, Default, PartialEq, Eq, Serialize, Deserialize)]
pub struct HybridKemPublic {
    pub suite: String,
    #[serde(rename = "x25519B64")]
    pub x25519_b64: String,
    #[serde(rename = "mlkem1024B64")]
    pub mlkem1024_b64: String,
}

impl HybridKemPublic {
    /// Computes the exact 32-hex-char SHA-256 fingerprint matching Go `HybridKEMPublic.Fingerprint`.
    pub fn fingerprint(&self) -> String {
        let mut h = Sha256::new();
        h.update(self.suite.as_bytes());
        h.update(b":");
        h.update(self.x25519_b64.as_bytes());
        h.update(b":");
        h.update(self.mlkem1024_b64.as_bytes());
        let sum = h.finalize();
        hex::encode(&sum[..16])
    }
}

/// Sealed hybrid KEM envelope matching Go `vault.HybridEnvelope`.
#[derive(Clone, Debug, PartialEq, Eq, Serialize, Deserialize)]
pub struct HybridEnvelope {
    pub suite: String,
    #[serde(rename = "recipientFp", default, skip_serializing_if = "String::is_empty")]
    pub recipient_fp: String,
    #[serde(rename = "ephemeralX25519B64")]
    pub ephemeral_x25519_b64: String,
    #[serde(rename = "mlkemCipherB64")]
    pub mlkem_cipher_b64: String,
    #[serde(rename = "saltHex")]
    pub salt_hex: String,
    #[serde(rename = "nonceHex")]
    pub nonce_hex: String,
    #[serde(rename = "ciphertextB64")]
    pub ciphertext_b64: String,
}

/// Private `X25519 + ML-KEM-1024` hybrid KEM keypair, zeroized on drop.
#[derive(ZeroizeOnDrop)]
pub struct HybridKemPrivate {
    x25519_bytes: [u8; 32],
    mlkem_seed: [u8; 64],
    #[zeroize(skip)]
    mlkem_ek: ml_kem_1024::EncapsKey,
}

impl HybridKemPrivate {
    pub fn generate() -> Result<Self, VaultError> {
        let x_secret = X25519StaticSecret::random_from_rng(OsRng);
        let x25519_bytes = x_secret.to_bytes();

        let mut d = Zeroizing::new([0u8; 32]);
        let mut z = Zeroizing::new([0u8; 32]);
        OsRng.fill_bytes(&mut *d);
        OsRng.fill_bytes(&mut *z);
        let (ek, _dk) = ml_kem_1024::KG::keygen_from_seed(*d, *z);
        let mut mlkem_seed = [0u8; 64];
        mlkem_seed[..32].copy_from_slice(&*d);
        mlkem_seed[32..].copy_from_slice(&*z);

        Ok(Self {
            x25519_bytes,
            mlkem_seed,
            mlkem_ek: ek,
        })
    }

    pub fn from_seeds(x25519_bytes: [u8; 32], mlkem_seed: [u8; 64]) -> Result<Self, VaultError> {
        let mut d = Zeroizing::new([0u8; 32]);
        let mut z = Zeroizing::new([0u8; 32]);
        d.copy_from_slice(&mlkem_seed[..32]);
        z.copy_from_slice(&mlkem_seed[32..]);
        let (ek, _dk) = ml_kem_1024::KG::keygen_from_seed(*d, *z);
        Ok(Self {
            x25519_bytes,
            mlkem_seed,
            mlkem_ek: ek,
        })
    }

    pub fn public_key(&self) -> HybridKemPublic {
        let x_secret = X25519StaticSecret::from(self.x25519_bytes);
        let x_pub = X25519PublicKey::from(&x_secret);
        let pq_bytes = self.mlkem_ek.clone().into_bytes();
        HybridKemPublic {
            suite: PQC_SUITE_V1.to_string(),
            x25519_b64: BASE64.encode(x_pub.as_bytes()),
            mlkem1024_b64: BASE64.encode(pq_bytes),
        }
    }

    fn x25519_secret(&self) -> X25519StaticSecret {
        X25519StaticSecret::from(self.x25519_bytes)
    }

    fn mlkem_decaps_key(&self) -> ml_kem_1024::DecapsKey {
        let mut d = Zeroizing::new([0u8; 32]);
        let mut z = Zeroizing::new([0u8; 32]);
        d.copy_from_slice(&self.mlkem_seed[..32]);
        z.copy_from_slice(&self.mlkem_seed[32..]);
        let (_ek, dk) = ml_kem_1024::KG::keygen_from_seed(*d, *z);
        dk
    }
}

/// Encapsulates `plaintext` to a recipient's `HybridKemPublic` (`X25519 + ML-KEM-1024`)
/// using `HKDF-SHA512` + `XChaCha20-Poly1305`, matching Go `EncapsulateHybrid`.
pub fn encapsulate_hybrid(
    pub_key: &HybridKemPublic,
    context_info: &str,
    plaintext: &[u8],
) -> Result<HybridEnvelope, VaultError> {
    let x_pub_vec = BASE64
        .decode(pub_key.x25519_b64.trim())
        .map_err(|e| VaultError::InvalidInput(format!("decode X25519 public key: {e}")))?;
    if x_pub_vec.len() != 32 {
        return Err(VaultError::InvalidInput(format!(
            "invalid X25519 public key length {}",
            x_pub_vec.len()
        )));
    }
    let mut x_pub_arr = [0u8; 32];
    x_pub_arr.copy_from_slice(&x_pub_vec);
    let x_pub = X25519PublicKey::from(x_pub_arr);

    let pq_pub_vec = BASE64
        .decode(pub_key.mlkem1024_b64.trim())
        .map_err(|e| VaultError::InvalidInput(format!("decode ML-KEM-1024 public key: {e}")))?;
    let pq_pub_arr: [u8; ml_kem_1024::EK_LEN] = pq_pub_vec.try_into().map_err(|v: Vec<u8>| {
        VaultError::InvalidInput(format!("invalid ML-KEM-1024 public key length {}", v.len()))
    })?;
    let pq_pub = ml_kem_1024::EncapsKey::try_from_bytes(pq_pub_arr)
        .map_err(|e| VaultError::InvalidInput(format!("parse ML-KEM-1024 key: {e}")))?;

    let eph_priv = X25519StaticSecret::random_from_rng(OsRng);
    let eph_pub = X25519PublicKey::from(&eph_priv);
    let ss_ecdh_raw = eph_priv.diffie_hellman(&x_pub);
    if !ss_ecdh_raw.was_contributory() {
        return Err(VaultError::Crypto(
            "non-contributory X25519 shared secret".into(),
        ));
    }
    let ss_ecdh = Zeroizing::new(ss_ecdh_raw.to_bytes());

    let (ss_pq_obj, ct_pq_obj) = pq_pub
        .try_encaps()
        .map_err(|e| VaultError::Crypto(format!("ML-KEM-1024 encapsulate: {e}")))?;
    let ss_pq = Zeroizing::new(ss_pq_obj.into_bytes());
    let ct_pq = ct_pq_obj.into_bytes();

    let mut salt = [0u8; 32];
    OsRng.fill_bytes(&mut salt);
    let mut nonce = [0u8; 24];
    OsRng.fill_bytes(&mut nonce);

    let ct_hash = Sha256::digest(ct_pq);
    let mut ikm = Zeroizing::new(Vec::with_capacity(32 + 32 + 32 + 32));
    ikm.extend_from_slice(&*ss_ecdh);
    ikm.extend_from_slice(&*ss_pq);
    ikm.extend_from_slice(eph_pub.as_bytes());
    ikm.extend_from_slice(&ct_hash);

    let fp = pub_key.fingerprint();
    let info = format!("{KEM_WRAP_INFO_PREFIX}{fp}:{context_info}");
    let hk = Hkdf::<Sha512>::new(Some(&salt), &ikm);
    let mut wrap_key = Zeroizing::new([0u8; 32]);
    hk.expand(info.as_bytes(), &mut *wrap_key)
        .map_err(|e| VaultError::Crypto(format!("HKDF-SHA512 expand: {e}")))?;

    let cipher = XChaCha20Poly1305::new((&*wrap_key).into());
    let sealed = cipher
        .encrypt(
            XNonce::from_slice(&nonce),
            Payload {
                msg: plaintext,
                aad: info.as_bytes(),
            },
        )
        .map_err(|_| VaultError::Crypto("XChaCha20-Poly1305 seal failed".into()))?;

    Ok(HybridEnvelope {
        suite: PQC_SUITE_V1.to_string(),
        recipient_fp: fp,
        ephemeral_x25519_b64: BASE64.encode(eph_pub.as_bytes()),
        mlkem_cipher_b64: BASE64.encode(ct_pq),
        salt_hex: hex::encode(salt),
        nonce_hex: hex::encode(nonce),
        ciphertext_b64: BASE64.encode(sealed),
    })
}

/// Decapsulates a `HybridEnvelope` using the local `HybridKemPrivate`, matching Go `DecapsulateHybrid`.
pub fn decapsulate_hybrid(
    priv_key: &HybridKemPrivate,
    env: &HybridEnvelope,
    context_info: &str,
) -> Result<Zeroizing<Vec<u8>>, VaultError> {
    if env.suite != PQC_SUITE_V1 {
        return Err(VaultError::ClusterKeyNeeded(format!(
            "unsupported KEM suite {:?}",
            env.suite
        )));
    }
    let local_fp = priv_key.public_key().fingerprint();
    if !env.recipient_fp.is_empty() && env.recipient_fp != local_fp {
        return Err(VaultError::ClusterKeyNeeded(format!(
            "recipient fp {} != local fp {local_fp}",
            env.recipient_fp
        )));
    }

    let eph_pub_vec = BASE64
        .decode(env.ephemeral_x25519_b64.trim())
        .map_err(|e| VaultError::InvalidInput(format!("decode ephemeral X25519 key: {e}")))?;
    if eph_pub_vec.len() != 32 {
        return Err(VaultError::InvalidInput("invalid ephemeral X25519 length".into()));
    }
    let mut eph_arr = [0u8; 32];
    eph_arr.copy_from_slice(&eph_pub_vec);
    let eph_pub = X25519PublicKey::from(eph_arr);

    let ct_pq_vec = BASE64
        .decode(env.mlkem_cipher_b64.trim())
        .map_err(|e| VaultError::InvalidInput(format!("decode ML-KEM-1024 ciphertext: {e}")))?;
    let ct_pq_arr: [u8; ml_kem_1024::CT_LEN] = ct_pq_vec.try_into().map_err(|v: Vec<u8>| {
        VaultError::InvalidInput(format!("invalid ML-KEM-1024 ciphertext length {}", v.len()))
    })?;
    let ct_pq_obj = ml_kem_1024::CipherText::try_from_bytes(ct_pq_arr)
        .map_err(|e| VaultError::InvalidInput(format!("parse ML-KEM-1024 ciphertext: {e}")))?;

    let salt = hex::decode(env.salt_hex.trim())
        .map_err(|_| VaultError::InvalidInput("invalid hybrid envelope salt".into()))?;
    if salt.len() != 32 {
        return Err(VaultError::InvalidInput("invalid hybrid envelope salt length".into()));
    }
    let nonce = hex::decode(env.nonce_hex.trim())
        .map_err(|_| VaultError::InvalidInput("invalid hybrid envelope nonce".into()))?;
    if nonce.len() != 24 {
        return Err(VaultError::InvalidInput("invalid hybrid envelope nonce length".into()));
    }
    let sealed = BASE64
        .decode(env.ciphertext_b64.trim())
        .map_err(|e| VaultError::InvalidInput(format!("decode hybrid ciphertext: {e}")))?;

    let x_secret = priv_key.x25519_secret();
    let ss_ecdh_raw = x_secret.diffie_hellman(&eph_pub);
    if !ss_ecdh_raw.was_contributory() {
        return Err(VaultError::Crypto(
            "non-contributory X25519 shared secret".into(),
        ));
    }
    let ss_ecdh = Zeroizing::new(ss_ecdh_raw.to_bytes());
    let dk = priv_key.mlkem_decaps_key();
    let ss_pq = Zeroizing::new(
        dk.try_decaps(&ct_pq_obj)
            .map_err(|e| VaultError::Crypto(format!("decapsulate ML-KEM-1024: {e}")))?
            .into_bytes(),
    );

    let ct_hash = Sha256::digest(ct_pq_arr);
    let mut ikm = Zeroizing::new(Vec::with_capacity(32 + 32 + 32 + 32));
    ikm.extend_from_slice(&*ss_ecdh);
    ikm.extend_from_slice(&*ss_pq);
    ikm.extend_from_slice(&eph_arr);
    ikm.extend_from_slice(&ct_hash);

    let info = format!("{KEM_WRAP_INFO_PREFIX}{local_fp}:{context_info}");
    let hk = Hkdf::<Sha512>::new(Some(&salt), &ikm);
    let mut wrap_key = Zeroizing::new([0u8; 32]);
    hk.expand(info.as_bytes(), &mut *wrap_key)
        .map_err(|e| VaultError::Crypto(format!("HKDF-SHA512 expand: {e}")))?;

    let cipher = XChaCha20Poly1305::new((&*wrap_key).into());
    let plain = cipher
        .decrypt(
            XNonce::from_slice(&nonce),
            Payload {
                msg: &sealed,
                aad: info.as_bytes(),
            },
        )
        .map_err(|_| VaultError::DecryptFailed)?;
    Ok(Zeroizing::new(plain))
}

#[derive(Serialize, Deserialize)]
struct DiskKeyringFile {
    version: u32,
    suite: String,
    #[serde(rename = "activeKeyId")]
    active_key_id: String,
    keys: BTreeMap<String, String>,
    #[serde(rename = "x25519SeedB64")]
    x25519_seed_b64: String,
    #[serde(rename = "mlkemSeedB64")]
    mlkem_seed_b64: String,
}

struct KeyringInner {
    path: Option<PathBuf>,
    active_key_id: String,
    keys: BTreeMap<String, Zeroizing<[u8; 32]>>,
    kem_priv: HybridKemPrivate,
}

/// Thread-safe vault keyring storing symmetric root keys and the local `X25519+ML-KEM-1024` KEM key.
pub struct Keyring {
    inner: RwLock<KeyringInner>,
}

impl Keyring {
    pub fn new_memory() -> Result<Self, VaultError> {
        let kem_priv = HybridKemPrivate::generate()?;
        let mut root_key = Zeroizing::new([0u8; 32]);
        OsRng.fill_bytes(&mut *root_key);
        let key_id = new_key_id();
        let mut keys = BTreeMap::new();
        keys.insert(key_id.clone(), root_key);
        Ok(Self {
            inner: RwLock::new(KeyringInner {
                path: None,
                active_key_id: key_id,
                keys,
                kem_priv,
            }),
        })
    }

    pub fn load_or_create(state_dir: &Path) -> Result<Self, VaultError> {
        fs::create_dir_all(state_dir)?;
        #[cfg(unix)]
        {
            use std::os::unix::fs::PermissionsExt;
            let _ = fs::set_permissions(state_dir, fs::Permissions::from_mode(0o700));
        }
        let path = state_dir.join(KEYRING_FILENAME);
        if path.exists() {
            let raw = Zeroizing::new(fs::read(&path)?);
            return Self::parse_disk(Some(path), &raw);
        }
        let kr = Self::new_memory()?;
        {
            let mut guard = kr.inner.write().unwrap_or_else(|e| e.into_inner());
            guard.path = Some(path);
            persist_locked(&guard)?;
        }
        Ok(kr)
    }

    fn parse_disk(path: Option<PathBuf>, raw: &[u8]) -> Result<Self, VaultError> {
        let mut df: DiskKeyringFile = serde_json::from_slice(raw)
            .map_err(|e| VaultError::Serde(format!("parse vault keyring: {e}")))?;
        let x_vec = Zeroizing::new(
            BASE64
                .decode(df.x25519_seed_b64.trim())
                .map_err(|e| VaultError::InvalidInput(format!("decode X25519 seed: {e}")))?,
        );
        df.x25519_seed_b64.zeroize();
        if x_vec.len() != 32 {
            return Err(VaultError::InvalidInput("invalid X25519 seed length".into()));
        }
        let mut x_arr = Zeroizing::new([0u8; 32]);
        x_arr.copy_from_slice(&x_vec);

        let pq_vec = Zeroizing::new(
            BASE64
                .decode(df.mlkem_seed_b64.trim())
                .map_err(|e| VaultError::InvalidInput(format!("decode ML-KEM-1024 seed: {e}")))?,
        );
        df.mlkem_seed_b64.zeroize();
        if pq_vec.len() != 64 {
            return Err(VaultError::InvalidInput(
                "invalid ML-KEM-1024 seed length".into(),
            ));
        }
        let mut pq_arr = Zeroizing::new([0u8; 64]);
        pq_arr.copy_from_slice(&pq_vec);
        let kem_priv = HybridKemPrivate::from_seeds(*x_arr, *pq_arr)?;

        let mut keys = BTreeMap::new();
        for (id, mut b64) in df.keys {
            let kb = Zeroizing::new(
                BASE64
                    .decode(b64.trim())
                    .map_err(|e| VaultError::InvalidInput(format!("decode key {id:?}: {e}")))?,
            );
            b64.zeroize();
            if kb.len() != 32 {
                return Err(VaultError::InvalidInput(format!(
                    "invalid key length for {id:?}"
                )));
            }
            let mut arr = Zeroizing::new([0u8; 32]);
            arr.copy_from_slice(&kb);
            keys.insert(id, arr);
        }
        if keys.is_empty() {
            return Err(VaultError::InvalidInput(
                "vault keyring contains no symmetric keys".into(),
            ));
        }
        let active = if keys.contains_key(&df.active_key_id) {
            df.active_key_id
        } else {
            keys.keys().next().unwrap().clone()
        };
        Ok(Self {
            inner: RwLock::new(KeyringInner {
                path,
                active_key_id: active,
                keys,
                kem_priv,
            }),
        })
    }

    pub fn active_key_id(&self) -> String {
        self.inner
            .read()
            .unwrap_or_else(|e| e.into_inner())
            .active_key_id
            .clone()
    }

    pub fn key_ids(&self) -> Vec<String> {
        self.inner
            .read()
            .unwrap_or_else(|e| e.into_inner())
            .keys
            .keys()
            .cloned()
            .collect()
    }

    pub fn has_key(&self, key_id: &str) -> bool {
        self.inner
            .read()
            .unwrap_or_else(|e| e.into_inner())
            .keys
            .contains_key(key_id.trim())
    }

    pub fn kem_public(&self) -> HybridKemPublic {
        self.inner
            .read()
            .unwrap_or_else(|e| e.into_inner())
            .kem_priv
            .public_key()
    }

    pub fn import_key(
        &self,
        key_id: &str,
        raw_key: &[u8],
        adopt_if_lexically_lower: bool,
    ) -> Result<bool, VaultError> {
        let key_id = key_id.trim();
        if key_id.is_empty()
            || key_id.len() > 64
            || !key_id
                .bytes()
                .all(|b| b.is_ascii_alphanumeric() || b == b'_' || b == b'-')
            || raw_key.len() != 32
        {
            return Err(VaultError::InvalidInput(
                "invalid vault key id or key length".into(),
            ));
        }
        let mut arr = Zeroizing::new([0u8; 32]);
        arr.copy_from_slice(raw_key);

        let mut guard = self.inner.write().unwrap_or_else(|e| e.into_inner());
        if let Some(existing) = guard.keys.get(key_id) {
            use subtle::ConstantTimeEq;
            if !bool::from(existing.as_ref().ct_eq(arr.as_ref())) {
                return Err(VaultError::InvalidInput(
                    "conflicting key material for existing key_id".into(),
                ));
            }
            return Ok(false);
        }
        guard.keys.insert(key_id.to_string(), arr);
        if guard.active_key_id.is_empty()
            || (adopt_if_lexically_lower
                && key_id < guard.active_key_id.as_str()
                && guard.active_key_id != key_id)
        {
            guard.active_key_id = key_id.to_string();
        }
        persist_locked(&guard)?;
        Ok(true)
    }

    /// Encrypts a `SecretPayload` with a per-item HKDF-SHA512 DEK and XChaCha20-Poly1305.
    /// Returns `(key_id, salt_hex, nonce_hex, ciphertext_b64)`.
    pub fn encrypt_payload(
        &self,
        item_id: &str,
        kind: &str,
        subkind: &str,
        payload: &SecretPayload,
    ) -> Result<(String, String, String, String), VaultError> {
        let (active_id, root_key) = {
            let guard = self.inner.read().unwrap_or_else(|e| e.into_inner());
            let active = guard.active_key_id.clone();
            let key = guard
                .keys
                .get(&active)
                .cloned()
                .ok_or_else(|| VaultError::KeyNotFound(active.clone()))?;
            (active, key)
        };

        let mut plain = Zeroizing::new(
            serde_json::to_vec(payload)
                .map_err(|e| VaultError::Serde(format!("marshal payload: {e}")))?,
        );

        let mut salt = [0u8; 32];
        OsRng.fill_bytes(&mut salt);
        let mut nonce = [0u8; 24];
        OsRng.fill_bytes(&mut nonce);

        let info = format!("{DEK_INFO_PREFIX}{item_id}:{kind}");
        let hk = Hkdf::<Sha512>::new(Some(&salt), &*root_key);
        let mut dek = Zeroizing::new([0u8; 32]);
        hk.expand(info.as_bytes(), &mut *dek)
            .map_err(|e| VaultError::Crypto(format!("HKDF-SHA512 expand DEK: {e}")))?;

        let aad = record_aad(item_id, kind, subkind, &active_id);
        let cipher = XChaCha20Poly1305::new((&*dek).into());
        let sealed = cipher
            .encrypt(
                XNonce::from_slice(&nonce),
                Payload {
                    msg: &plain,
                    aad: &aad,
                },
            )
            .map_err(|_| VaultError::Crypto("XChaCha20-Poly1305 encrypt failed".into()))?;
        plain.zeroize();

        Ok((
            active_id,
            hex::encode(salt),
            hex::encode(nonce),
            BASE64.encode(sealed),
        ))
    }

    /// Decrypts a `StoredRecord`'s ciphertext back into `SecretPayload`.
    pub fn decrypt_payload(&self, rec: &StoredRecord) -> Result<SecretPayload, VaultError> {
        let root_key = {
            let guard = self.inner.read().unwrap_or_else(|e| e.into_inner());
            guard
                .keys
                .get(&rec.key_id)
                .cloned()
                .ok_or_else(|| VaultError::KeyNotFound(rec.key_id.clone()))?
        };
        let salt = hex::decode(rec.salt_hex.trim()).map_err(|_| VaultError::DecryptFailed)?;
        if salt.len() != 32 {
            return Err(VaultError::DecryptFailed);
        }
        let nonce = hex::decode(rec.nonce_hex.trim()).map_err(|_| VaultError::DecryptFailed)?;
        if nonce.len() != 24 {
            return Err(VaultError::DecryptFailed);
        }
        let sealed = BASE64
            .decode(rec.ciphertext_b64.trim())
            .map_err(|_| VaultError::DecryptFailed)?;

        let info = format!("{DEK_INFO_PREFIX}{}:{}", rec.id, rec.kind);
        let hk = Hkdf::<Sha512>::new(Some(&salt), &*root_key);
        let mut dek = Zeroizing::new([0u8; 32]);
        hk.expand(info.as_bytes(), &mut *dek)
            .map_err(|_| VaultError::DecryptFailed)?;

        let aad = record_aad(&rec.id, &rec.kind, &rec.subkind, &rec.key_id);
        let cipher = XChaCha20Poly1305::new((&*dek).into());
        let plain = Zeroizing::new(
            cipher
                .decrypt(
                    XNonce::from_slice(&nonce),
                    Payload {
                        msg: &sealed,
                        aad: &aad,
                    },
                )
                .map_err(|_| VaultError::DecryptFailed)?,
        );
        serde_json::from_slice(&plain).map_err(|_| VaultError::DecryptFailed)
    }

    /// Exports the local `HybridKemPublic` signed with the node's `Ed25519 + ML-DSA-65` identity.
    pub fn export_signed_kem_public(
        &self,
        id: Option<&Identity>,
    ) -> Result<SignedKemPublic, VaultError> {
        let kem_public = self.kem_public();
        let mut out = SignedKemPublic {
            peer_id: String::new(),
            kem_public,
            signature: None,
        };
        if let Some(identity) = id {
            if !identity.peer_id().is_zero() {
                out.peer_id = identity.peer_id().to_string();
                let msg = kem_public_transcript(&out.peer_id, &out.kem_public);
                let sig = identity.sign_hybrid(KEM_PUB_BIND_SIGN_DOMAIN, &msg)?;
                out.signature = Some(sig);
            }
        }
        Ok(out)
    }

    /// Encapsulates all keys not in `exclude_key_ids` for a recipient peer's `HybridKemPublic`.
    pub fn create_key_grants_for_peer(
        &self,
        recipient_pub: &HybridKemPublic,
        to_peer_id: &str,
        signer: Option<&Identity>,
        exclude_key_ids: &HashSet<String>,
    ) -> Result<Vec<VaultKeyGrant>, VaultError> {
        let copied: Vec<(String, Zeroizing<[u8; 32]>)> = {
            let guard = self.inner.read().unwrap_or_else(|e| e.into_inner());
            guard
                .keys
                .iter()
                .filter(|(id, _)| !exclude_key_ids.contains(*id))
                .map(|(id, k)| (id.clone(), k.clone()))
                .collect()
        };
        let from_peer = signer
            .filter(|id| !id.peer_id().is_zero())
            .map(|id| id.peer_id().to_string())
            .unwrap_or_default();

        let mut grants = Vec::with_capacity(copied.len());
        for (key_id, key_bytes) in copied {
            let ctx_info = format!("grant:{key_id}:{from_peer}->{to_peer_id}");
            let env = encapsulate_hybrid(recipient_pub, &ctx_info, &*key_bytes)?;
            let mut g = VaultKeyGrant {
                key_id,
                from_peer_id: from_peer.clone(),
                to_peer_id: to_peer_id.to_string(),
                envelope: env,
                signature: None,
            };
            if let Some(id) = signer {
                if !id.peer_id().is_zero() {
                    let sig = id.sign_hybrid(GRANT_SIGN_DOMAIN, &grant_transcript(&g))?;
                    g.signature = Some(sig);
                }
            }
            grants.push(g);
        }
        Ok(grants)
    }

    /// Verifies and decapsulates a `VaultKeyGrant`, importing the root key into the keyring.
    /// Fails closed if `sender_pq_pub` is `None`, `from_peer_id` is empty, or the hybrid signature is missing/invalid.
    pub fn accept_key_grant(
        &self,
        grant: &VaultKeyGrant,
        sender_pq_pub: Option<&ml_dsa_65::PublicKey>,
    ) -> Result<bool, VaultError> {
        let pq_pub = sender_pq_pub.ok_or_else(|| {
            VaultError::InvalidSignature(
                "missing sender PQ public key on authenticated key grant".into(),
            )
        })?;
        if grant.from_peer_id.trim().is_empty() {
            return Err(VaultError::InvalidSignature(
                "missing from_peer_id on authenticated key grant".into(),
            ));
        }
        let sig = grant.signature.as_ref().ok_or_else(|| {
            VaultError::InvalidSignature("missing signature on authenticated key grant".into())
        })?;
        let sender_peer = PeerId::parse(&grant.from_peer_id)?;
        verify_hybrid(
            sender_peer,
            pq_pub,
            GRANT_SIGN_DOMAIN,
            &grant_transcript(grant),
            sig,
        )
        .map_err(|e| VaultError::InvalidSignature(e.to_string()))?;
        let ctx_info = format!(
            "grant:{}:{}->{}",
            grant.key_id, grant.from_peer_id, grant.to_peer_id
        );
        let raw_key = {
            let guard = self.inner.read().unwrap_or_else(|e| e.into_inner());
            decapsulate_hybrid(&guard.kem_priv, &grant.envelope, &ctx_info)?
        };
        // Never let a remote grant hijack active_key_id via a lexically lower key_id.
        self.import_key(&grant.key_id, &raw_key, false)
    }

    /// Internal helper used by `archive.rs` to decapsulate `cluster_kem` archives.
    pub(crate) fn decapsulate_with_local_kem(
        &self,
        env: &HybridEnvelope,
        context_info: &str,
    ) -> Result<Zeroizing<Vec<u8>>, VaultError> {
        let guard = self.inner.read().unwrap_or_else(|e| e.into_inner());
        decapsulate_hybrid(&guard.kem_priv, env, context_info)
    }
}

fn persist_locked(guard: &KeyringInner) -> Result<(), VaultError> {
    let Some(ref path) = guard.path else {
        return Ok(());
    };
    if let Some(parent) = path.parent() {
        fs::create_dir_all(parent)?;
        #[cfg(unix)]
        {
            use std::os::unix::fs::PermissionsExt;
            let _ = fs::set_permissions(parent, fs::Permissions::from_mode(0o700));
        }
    }
    let mut encoded_keys = BTreeMap::new();
    for (id, k) in &guard.keys {
        encoded_keys.insert(id.clone(), BASE64.encode(**k));
    }
    let mut df = DiskKeyringFile {
        version: 1,
        suite: PQC_SUITE_V1.to_string(),
        active_key_id: guard.active_key_id.clone(),
        keys: encoded_keys,
        x25519_seed_b64: BASE64.encode(guard.kem_priv.x25519_bytes),
        mlkem_seed_b64: BASE64.encode(guard.kem_priv.mlkem_seed),
    };
    let mut raw = Zeroizing::new(
        serde_json::to_vec_pretty(&df)
            .map_err(|e| VaultError::Serde(format!("marshal vault keyring: {e}")))?,
    );
    df.x25519_seed_b64.zeroize();
    df.mlkem_seed_b64.zeroize();
    for v in df.keys.values_mut() {
        v.zeroize();
    }
    raw.push(b'\n');

    let mut rand_bytes = [0u8; 8];
    OsRng.fill_bytes(&mut rand_bytes);
    let rand_hex = hex::encode(rand_bytes);
    let file_name = path
        .file_name()
        .and_then(|n| n.to_str())
        .unwrap_or(KEYRING_FILENAME);
    let tmp_name = format!("{file_name}.{}.{rand_hex}.tmp", std::process::id());
    let tmp = match path.parent() {
        Some(parent) if !parent.as_os_str().is_empty() => parent.join(tmp_name),
        _ => PathBuf::from(tmp_name),
    };

    let mut opts = OpenOptions::new();
    opts.write(true).create_new(true);
    #[cfg(unix)]
    {
        use std::os::unix::fs::OpenOptionsExt;
        opts.mode(0o600);
    }
    let mut file = opts.open(&tmp)?;
    let write_res: Result<(), VaultError> = (|| {
        #[cfg(unix)]
        {
            use std::os::unix::fs::PermissionsExt;
            file.set_permissions(fs::Permissions::from_mode(0o600))?;
        }
        file.write_all(&raw)?;
        file.sync_all()?;
        Ok(())
    })();
    drop(file);
    if let Err(err) = write_res {
        let _ = fs::remove_file(&tmp);
        return Err(err);
    }
    if let Err(err) = fs::rename(&tmp, path) {
        let _ = fs::remove_file(&tmp);
        return Err(err.into());
    }
    Ok(())
}

pub fn record_aad(item_id: &str, kind: &str, subkind: &str, key_id: &str) -> Vec<u8> {
    format!("pebble-vault-aad-v1|{item_id}|{kind}|{subkind}|{key_id}").into_bytes()
}

/// Signed `HybridKemPublic` bundle matching Go `vault.SignedKEMPublic`.
#[derive(Clone, Debug, PartialEq, Eq, Serialize, Deserialize)]
pub struct SignedKemPublic {
    #[serde(rename = "peerId")]
    pub peer_id: String,
    #[serde(rename = "kemPublic")]
    pub kem_public: HybridKemPublic,
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub signature: Option<HybridSignature>,
}

pub fn verify_signed_kem_public(
    bundle: &SignedKemPublic,
    pq_pub: Option<&ml_dsa_65::PublicKey>,
) -> Result<(), VaultError> {
    let pq_pub = pq_pub.ok_or_else(|| {
        VaultError::InvalidSignature(
            "missing sender PQ public key on signed KEM public".into(),
        )
    })?;
    if bundle.peer_id.trim().is_empty() {
        return Err(VaultError::InvalidSignature(
            "missing peer_id on signed KEM public".into(),
        ));
    }
    let sig = bundle.signature.as_ref().ok_or_else(|| {
        VaultError::InvalidSignature("missing signature on signed KEM public".into())
    })?;
    let peer_id = PeerId::parse(&bundle.peer_id)?;
    let msg = kem_public_transcript(&bundle.peer_id, &bundle.kem_public);
    verify_hybrid(peer_id, pq_pub, KEM_PUB_BIND_SIGN_DOMAIN, &msg, sig)
        .map_err(|e| VaultError::InvalidSignature(e.to_string()))
}

fn kem_public_transcript(peer_id: &str, pub_key: &HybridKemPublic) -> Vec<u8> {
    format!(
        "{peer_id}|{}|{}|{}",
        pub_key.suite, pub_key.x25519_b64, pub_key.mlkem1024_b64
    )
    .into_bytes()
}

/// Sealed vault symmetric root key grant for a peer, matching Go `vault.VaultKeyGrant`.
#[derive(Clone, Debug, PartialEq, Eq, Serialize, Deserialize)]
pub struct VaultKeyGrant {
    #[serde(rename = "keyId")]
    pub key_id: String,
    #[serde(rename = "fromPeerId", default, skip_serializing_if = "String::is_empty")]
    pub from_peer_id: String,
    #[serde(rename = "toPeerId", default, skip_serializing_if = "String::is_empty")]
    pub to_peer_id: String,
    pub envelope: HybridEnvelope,
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub signature: Option<HybridSignature>,
}

fn grant_transcript(g: &VaultKeyGrant) -> Vec<u8> {
    format!(
        "{}|{}|{}|{}|{}",
        g.key_id, g.from_peer_id, g.to_peer_id, g.envelope.recipient_fp, g.envelope.ciphertext_b64
    )
    .into_bytes()
}

fn hash_len_prefixed_str(h: &mut Sha512, s: &str) {
    let bytes = s.as_bytes();
    h.update((bytes.len() as u32).to_be_bytes());
    h.update(bytes);
}

fn hash_len_prefixed_slice(h: &mut Sha512, items: &[String]) {
    h.update((items.len() as u32).to_be_bytes());
    for item in items {
        hash_len_prefixed_str(h, item);
    }
}

/// Computes the v2 SHA-512 transcript matching Go `recordTranscriptV2`, covering both core
/// ciphertext/LWW fields and security-sensitive ACL/routing metadata (`title`, `url`, `hosts`,
/// `env_keys`, `allowed_bots`, `target_node_id`, `auto_approve`).
pub fn record_transcript_v2(r: &StoredRecord) -> [u8; 64] {
    let ct_hash = Sha512::digest(r.ciphertext_b64.as_bytes());
    let mut h = Sha512::new();
    h.update(r.id.as_bytes());
    h.update(b"|");
    h.update(r.kind.as_bytes());
    h.update(b"|");
    h.update(r.subkind.as_bytes());
    h.update(b"|");
    h.update(r.key_id.as_bytes());
    h.update(b"|");
    h.update(r.salt_hex.as_bytes());
    h.update(b"|");
    h.update(r.nonce_hex.as_bytes());
    h.update(b"|");
    h.update(ct_hash);
    h.update(b"|");
    h.update(r.updated_at.as_bytes());
    h.update(b"|");
    h.update(r.deleted_at.as_bytes());
    h.update(b"|");
    h.update(r.origin_host.as_bytes());
    h.update(b"|");
    h.update(r.origin_peer_id.as_bytes());
    h.update(b"|");
    hash_len_prefixed_str(&mut h, &r.title);
    hash_len_prefixed_str(&mut h, &r.url);
    hash_len_prefixed_slice(&mut h, &r.hosts);
    hash_len_prefixed_slice(&mut h, &r.env_keys);
    hash_len_prefixed_slice(&mut h, &r.allowed_bots);
    hash_len_prefixed_str(&mut h, &r.target_node_id);
    h.update([u8::from(r.auto_approve)]);
    let out = h.finalize();
    let mut arr = [0u8; 64];
    arr.copy_from_slice(&out);
    arr
}

/// Alias for `record_transcript_v2`.
pub fn record_transcript(r: &StoredRecord) -> [u8; 64] {
    record_transcript_v2(r)
}

/// Signs a `StoredRecord` with `Ed25519 + ML-DSA-65` over `record_transcript_v2` matching Go `SignRecordHybrid`.
pub fn sign_record_hybrid(r: &mut StoredRecord, id: &Identity) -> Result<(), VaultError> {
    if id.peer_id().is_zero() {
        return Ok(());
    }
    r.origin_peer_id = id.peer_id().to_string();
    let sig = id.sign_hybrid(RECORD_SIGN_DOMAIN_V2, &record_transcript_v2(r))?;
    r.pq_sig_json = serde_json::to_string(&sig)
        .map_err(|e| VaultError::Serde(format!("marshal record signature: {e}")))?;
    Ok(())
}

/// Verifies a `StoredRecord`'s `Ed25519 + ML-DSA-65` v2 signature matching Go `VerifyRecordHybrid`.
pub fn verify_record_hybrid(
    r: &StoredRecord,
    pq_pub: &ml_dsa_65::PublicKey,
) -> Result<(), VaultError> {
    if r.origin_peer_id.is_empty() || r.pq_sig_json.is_empty() {
        return Err(VaultError::InvalidSignature("missing record signature".into()));
    }
    let peer_id = PeerId::parse(&r.origin_peer_id)?;
    let sig: HybridSignature = serde_json::from_str(&r.pq_sig_json)
        .map_err(|_| VaultError::InvalidSignature("malformed signature json".into()))?;
    verify_hybrid(
        peer_id,
        pq_pub,
        RECORD_SIGN_DOMAIN_V2,
        &record_transcript_v2(r),
        &sig,
    )
    .map_err(|e| VaultError::InvalidSignature(e.to_string()))
}

#[cfg(test)]
mod tests {
    use super::*;
    use crate::types::{new_item_id, KIND_WEBSITE_LOGIN};

    #[test]
    fn hybrid_kem_roundtrip_and_tamper_rejection() {
        let priv_key = HybridKemPrivate::generate().unwrap();
        let pub_key = priv_key.public_key();
        assert_eq!(pub_key.suite, PQC_SUITE_V1);
        assert_eq!(pub_key.fingerprint().len(), 32);

        let plaintext = b"top-secret-vault-root-key-32byte";
        let env = encapsulate_hybrid(&pub_key, "ctx:test", plaintext).unwrap();
        let dec = decapsulate_hybrid(&priv_key, &env, "ctx:test").unwrap();
        assert_eq!(&*dec, plaintext);

        // Wrong context fails AAD check
        assert!(decapsulate_hybrid(&priv_key, &env, "ctx:wrong").is_err());

        // Tampered ciphertext fails Poly1305 tag
        let mut tampered = env.clone();
        let mut ct = BASE64.decode(&tampered.ciphertext_b64).unwrap();
        ct[0] ^= 0x01;
        tampered.ciphertext_b64 = BASE64.encode(ct);
        assert!(decapsulate_hybrid(&priv_key, &tampered, "ctx:test").is_err());

        // Wrong recipient key fails
        let other = HybridKemPrivate::generate().unwrap();
        assert!(decapsulate_hybrid(&other, &env, "ctx:test").is_err());
    }

    #[test]
    fn keyring_encrypt_decrypt_record_sign_and_grant_sync() {
        let sender_id = Identity::generate().unwrap();
        let receiver_id = Identity::generate().unwrap();
        let kr_a = Keyring::new_memory().unwrap();
        let kr_b = Keyring::new_memory().unwrap();

        // Signed KEM public verification
        let signed_pub_b = kr_b.export_signed_kem_public(Some(&receiver_id)).unwrap();
        verify_signed_kem_public(&signed_pub_b, Some(receiver_id.pq_public_key())).unwrap();
        assert!(verify_signed_kem_public(&signed_pub_b, Some(sender_id.pq_public_key())).is_err());

        // Peer A encrypts a secret payload and signs the StoredRecord
        let item_id = new_item_id();
        let mut payload = SecretPayload::default();
        payload.password = "correct-horse-battery-staple".into();
        payload.totp_secret = "JBSWY3DPEHPK3PXP".into();
        payload.note = "production login".into();
        let (key_id, salt_hex, nonce_hex, ciphertext_b64) = kr_a
            .encrypt_payload(&item_id, KIND_WEBSITE_LOGIN, "", &payload)
            .unwrap();
        let mut rec = StoredRecord {
            id: item_id,
            kind: KIND_WEBSITE_LOGIN.into(),
            title: "GitHub".into(),
            key_id,
            salt_hex,
            nonce_hex,
            ciphertext_b64,
            origin_host: "node-a".into(),
            created_at: "2026-12-16T00:00:00.000000000Z".into(),
            updated_at: "2026-12-16T00:00:00.000000000Z".into(),
            ..Default::default()
        };
        sign_record_hybrid(&mut rec, &sender_id).unwrap();
        verify_record_hybrid(&rec, sender_id.pq_public_key()).unwrap();

        // Tampering with updated_at or ciphertext breaks hybrid signature
        let mut bad_rec = rec.clone();
        bad_rec.updated_at = "2026-12-16T00:00:01.000000000Z".into();
        assert!(verify_record_hybrid(&bad_rec, sender_id.pq_public_key()).is_err());

        // Peer B cannot decrypt yet
        assert!(matches!(
            kr_b.decrypt_payload(&rec),
            Err(VaultError::KeyNotFound(_))
        ));

        // Peer A grants its root key to Peer B using X25519+ML-KEM-1024 + Ed25519+ML-DSA-65
        let grants = kr_a
            .create_key_grants_for_peer(
                &signed_pub_b.kem_public,
                &receiver_id.peer_id().to_string(),
                Some(&sender_id),
                &HashSet::new(),
            )
            .unwrap();
        assert_eq!(grants.len(), 1);
        let imported = kr_b
            .accept_key_grant(&grants[0], Some(sender_id.pq_public_key()))
            .unwrap();
        assert!(imported);

        // Now Peer B decrypts Peer A's record cleanly
        let decrypted = kr_b.decrypt_payload(&rec).unwrap();
        assert_eq!(decrypted, payload);

        // AAD tamper check: changing item kind fails decryption
        let mut wrong_kind = rec.clone();
        wrong_kind.kind = "ssh_key".into();
        assert!(matches!(
            kr_b.decrypt_payload(&wrong_kind),
            Err(VaultError::DecryptFailed)
        ));
    }

    #[test]
    fn rejects_stripped_signature_or_empty_peer_id() {
        let sender_id = Identity::generate().unwrap();
        let receiver_id = Identity::generate().unwrap();
        let kr_a = Keyring::new_memory().unwrap();
        let kr_b = Keyring::new_memory().unwrap();

        let signed_pub_b = kr_b.export_signed_kem_public(Some(&receiver_id)).unwrap();

        // Stripped signature on SignedKemPublic must fail when pq_pub is Some
        let mut stripped_pub = signed_pub_b.clone();
        stripped_pub.signature = None;
        assert!(matches!(
            verify_signed_kem_public(&stripped_pub, Some(receiver_id.pq_public_key())),
            Err(VaultError::InvalidSignature(_))
        ));

        // Empty peer_id on SignedKemPublic must fail when pq_pub is Some
        let mut empty_peer_pub = signed_pub_b.clone();
        empty_peer_pub.peer_id.clear();
        assert!(matches!(
            verify_signed_kem_public(&empty_peer_pub, Some(receiver_id.pq_public_key())),
            Err(VaultError::InvalidSignature(_))
        ));

        // Stripped signature on VaultKeyGrant must fail when sender_pq_pub is Some
        let grants = kr_a
            .create_key_grants_for_peer(
                &signed_pub_b.kem_public,
                &receiver_id.peer_id().to_string(),
                Some(&sender_id),
                &HashSet::new(),
            )
            .unwrap();
        let mut stripped_grant = grants[0].clone();
        stripped_grant.signature = None;
        assert!(matches!(
            kr_b.accept_key_grant(&stripped_grant, Some(sender_id.pq_public_key())),
            Err(VaultError::InvalidSignature(_))
        ));

        // Empty from_peer_id on VaultKeyGrant must fail when sender_pq_pub is Some
        let mut empty_from_grant = grants[0].clone();
        empty_from_grant.from_peer_id.clear();
        assert!(matches!(
            kr_b.accept_key_grant(&empty_from_grant, Some(sender_id.pq_public_key())),
            Err(VaultError::InvalidSignature(_))
        ));

        // Missing sender_pq_pub (None) must fail closed on both verify_signed_kem_public and accept_key_grant
        assert!(matches!(
            verify_signed_kem_public(&signed_pub_b, None),
            Err(VaultError::InvalidSignature(_))
        ));
        let active_before = kr_b.active_key_id();
        let hijack_env = encapsulate_hybrid(
            &kr_b.kem_public(),
            &format!("grant:0:->{}", receiver_id.peer_id()),
            &[0x99u8; 32],
        )
        .unwrap();
        let unauth_hijack_grant = VaultKeyGrant {
            key_id: "0".into(),
            from_peer_id: String::new(),
            to_peer_id: receiver_id.peer_id().to_string(),
            envelope: hijack_env,
            signature: None,
        };
        assert!(matches!(
            kr_b.accept_key_grant(&unauth_hijack_grant, None),
            Err(VaultError::InvalidSignature(_))
        ));
        assert!(!kr_b.has_key("0"));
        assert_eq!(kr_b.active_key_id(), active_before);
    }

    #[test]
    fn rejects_low_order_x25519_public_key() {
        let priv_key = HybridKemPrivate::generate().unwrap();
        let mut bad_pub = priv_key.public_key();
        // All-zero 32-byte point is a low-order X25519 point (non-contributory DH)
        bad_pub.x25519_b64 = BASE64.encode([0u8; 32]);
        assert!(matches!(
            encapsulate_hybrid(&bad_pub, "ctx:test", b"secret"),
            Err(VaultError::Crypto(_))
        ));

        // Also reject low-order ephemeral key during decapsulation
        let good_pub = priv_key.public_key();
        let mut env = encapsulate_hybrid(&good_pub, "ctx:test", b"secret").unwrap();
        env.ephemeral_x25519_b64 = BASE64.encode([0u8; 32]);
        assert!(matches!(
            decapsulate_hybrid(&priv_key, &env, "ctx:test"),
            Err(VaultError::Crypto(_))
        ));
    }

    #[test]
    fn keyring_persist_sets_0600_and_leaves_no_temp_files() {
        let mut rand_bytes = [0u8; 8];
        OsRng.fill_bytes(&mut rand_bytes);
        let dir = std::env::temp_dir().join(format!(
            "pebble-vault-kr-test-{}-{}",
            std::process::id(),
            hex::encode(rand_bytes)
        ));
        let path = dir.join(KEYRING_FILENAME);
        let kr = Keyring::load_or_create(&dir).unwrap();
        // Trigger a second persist via import_key
        let raw_key = [0x42u8; 32];
        assert!(kr.import_key("vk_0000000000000001", &raw_key, true).unwrap());

        #[cfg(unix)]
        {
            use std::os::unix::fs::PermissionsExt;
            let meta = fs::metadata(&path).unwrap();
            assert_eq!(meta.permissions().mode() & 0o777, 0o600);
        }

        // Verify no leftover .tmp files exist in the directory
        let entries: Vec<String> = fs::read_dir(&dir)
            .unwrap()
            .filter_map(|e| e.ok())
            .map(|e| e.file_name().to_string_lossy().to_string())
            .collect();
        assert_eq!(entries, vec![KEYRING_FILENAME.to_string()]);

        // Reload and verify persisted key is intact
        let reloaded = Keyring::load_or_create(&dir).unwrap();
        assert!(reloaded.has_key("vk_0000000000000001"));

        let _ = fs::remove_dir_all(&dir);
    }

    #[test]
    fn keyring_immutable_conflict_rejection_and_no_remote_active_hijack() {
        let sender_id = Identity::generate().unwrap();
        let receiver_id = Identity::generate().unwrap();
        let kr_a = Keyring::new_memory().unwrap();
        let kr_b = Keyring::new_memory().unwrap();

        // Importing the same key_id with identical bytes is idempotent (returns Ok(false))
        let k1 = [0x11u8; 32];
        assert!(kr_b.import_key("vk_fixed_key", &k1, false).unwrap());
        assert!(!kr_b.import_key("vk_fixed_key", &k1, false).unwrap());

        // Importing the same key_id with differing bytes MUST fail closed
        let k2 = [0x22u8; 32];
        assert!(matches!(
            kr_b.import_key("vk_fixed_key", &k2, false),
            Err(VaultError::InvalidInput(_))
        ));

        // Invalid key_id characters must be rejected
        assert!(matches!(
            kr_b.import_key("../evil", &k2, false),
            Err(VaultError::InvalidInput(_))
        ));

        // Remote authenticated grant with a lexically lower key_id ("0000") must NOT hijack active_key_id
        let active_before = kr_b.active_key_id();
        kr_a.import_key("0000_remote_low", &[0x55u8; 32], false)
            .unwrap();
        let grants = kr_a
            .create_key_grants_for_peer(
                &kr_b.kem_public(),
                &receiver_id.peer_id().to_string(),
                Some(&sender_id),
                &HashSet::new(),
            )
            .unwrap();
        let low_grant = grants
            .iter()
            .find(|g| g.key_id == "0000_remote_low")
            .expect("grant for 0000_remote_low");
        assert!(kr_b
            .accept_key_grant(low_grant, Some(sender_id.pq_public_key()))
            .unwrap());
        assert!(kr_b.has_key("0000_remote_low"));
        assert_eq!(kr_b.active_key_id(), active_before);
    }

    #[test]
    fn record_v2_signature_covers_acl_and_routing_metadata() {
        let signer = Identity::generate().unwrap();
        let kr = Keyring::new_memory().unwrap();
        let mut payload = SecretPayload::default();
        payload.env.insert("OPENAI_API_KEY".into(), "sk-test".into());
        let (key_id, salt_hex, nonce_hex, ciphertext_b64) = kr
            .encrypt_payload("vlt_meta_1", KIND_WEBSITE_LOGIN, "", &payload)
            .unwrap();
        let mut rec = StoredRecord {
            id: "vlt_meta_1".into(),
            kind: KIND_WEBSITE_LOGIN.into(),
            title: "Original Title".into(),
            url: "https://example.com".into(),
            hosts: vec!["example.com".into()],
            env_keys: vec!["OPENAI_API_KEY".into()],
            allowed_bots: vec!["echo".into()],
            target_node_id: "node-a".into(),
            auto_approve: false,
            key_id,
            salt_hex,
            nonce_hex,
            ciphertext_b64,
            origin_host: "host-a".into(),
            updated_at: "2026-12-15T10:00:00Z".into(),
            ..Default::default()
        };
        sign_record_hybrid(&mut rec, &signer).unwrap();
        verify_record_hybrid(&rec, signer.pq_public_key()).unwrap();

        let mutations: Vec<(&str, Box<dyn Fn(&mut StoredRecord)>)> = vec![
            ("allowed_bots", Box::new(|r| r.allowed_bots.clear())),
            ("target_node_id", Box::new(|r| r.target_node_id.clear())),
            ("auto_approve", Box::new(|r| r.auto_approve = true)),
            ("title", Box::new(|r| r.title = "Evil Title".into())),
            ("url", Box::new(|r| r.url = "https://evil.example".into())),
            ("hosts", Box::new(|r| r.hosts.push("evil.example".into()))),
            ("env_keys", Box::new(|r| r.env_keys.push("OTHER".into()))),
        ];
        for (field, mutate) in mutations {
            let mut tampered = rec.clone();
            mutate(&mut tampered);
            assert!(
                verify_record_hybrid(&tampered, signer.pq_public_key()).is_err(),
                "tampering {field} must invalidate v2 hybrid signature"
            );
        }
    }
}
