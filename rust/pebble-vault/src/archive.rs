use argon2::{Algorithm, Argon2, Params, Version};
use base64::engine::general_purpose::STANDARD as BASE64;
use base64::Engine as _;
use chacha20poly1305::aead::{Aead, KeyInit, Payload};
use chacha20poly1305::{XChaCha20Poly1305, XNonce};
use chrono::Utc;
use fips204::ml_dsa_65;
use pebble_mesh::{verify_hybrid, HybridSignature, Identity, PeerId};
use rand::rngs::OsRng;
use rand::RngCore;
use serde::{Deserialize, Serialize};
use sha2::{Digest, Sha512};
use subtle::ConstantTimeEq;
use zeroize::Zeroizing;

use crate::pqc::{encapsulate_hybrid, HybridEnvelope, Keyring};
use crate::types::{
    SecretPayload, ARCHIVE_MAGIC_V1, EXPORT_MODE_CLUSTER_KEM, EXPORT_MODE_PASSPHRASE,
    EXPORT_MODE_PLAIN, PQC_SUITE_V1,
};
use crate::VaultError;

pub const ARGON_TIME: u32 = 3;
pub const ARGON_MEMORY_KIB: u32 = 64 * 1024;
pub const ARGON_THREADS: u32 = 4;
pub const ARGON_KEY_LEN: usize = 32;
pub const ARCHIVE_SIGN_DOMAIN: &str = "pebble-vault-archive-v1";

#[derive(Clone, Debug, Default, PartialEq, Eq, Serialize, Deserialize)]
#[serde(rename_all = "camelCase")]
pub struct ArchiveEntry {
    #[serde(default, skip_serializing_if = "String::is_empty")]
    pub id: String,
    pub kind: String,
    #[serde(default, skip_serializing_if = "String::is_empty")]
    pub subkind: String,
    pub title: String,
    #[serde(default, skip_serializing_if = "String::is_empty")]
    pub url: String,
    #[serde(default, skip_serializing_if = "Vec::is_empty")]
    pub hosts: Vec<String>,
    #[serde(default, skip_serializing_if = "String::is_empty")]
    pub username: String,
    #[serde(default, skip_serializing_if = "String::is_empty")]
    pub ssh_public_key: String,
    #[serde(default, skip_serializing_if = "String::is_empty")]
    pub ssh_fingerprint: String,
    #[serde(default, skip_serializing_if = "String::is_empty")]
    pub ssh_algorithm: String,
    #[serde(default, skip_serializing_if = "String::is_empty")]
    pub ssh_host: String,
    #[serde(default, skip_serializing_if = "is_zero_i32")]
    pub ssh_port: i32,
    #[serde(default, skip_serializing_if = "String::is_empty")]
    pub target_node_id: String,
    #[serde(default, skip_serializing_if = "Vec::is_empty")]
    pub tags: Vec<String>,
    #[serde(default)]
    pub auto_approve: bool,
    #[serde(default, skip_serializing_if = "Vec::is_empty")]
    pub allowed_bots: Vec<String>,
    pub secret: SecretPayload,
    #[serde(default, skip_serializing_if = "String::is_empty")]
    pub created_at: String,
    #[serde(default, skip_serializing_if = "String::is_empty")]
    pub updated_at: String,
}

fn is_zero_i32(v: &i32) -> bool {
    *v == 0
}

#[derive(Clone, Debug, PartialEq, Eq, Serialize, Deserialize)]
#[serde(rename_all = "camelCase")]
pub struct ArchivePayload {
    pub exported_at: String,
    pub items: Vec<ArchiveEntry>,
}

#[derive(Clone, Debug, PartialEq, Eq, Serialize, Deserialize)]
#[serde(rename_all = "camelCase")]
pub struct ArgonParams {
    pub time: u32,
    pub memory: u32,
    pub threads: u8,
    pub salt_hex: String,
}

#[derive(Clone, Debug, PartialEq, Eq, Serialize, Deserialize)]
#[serde(rename_all = "camelCase")]
pub struct ArchiveFile {
    pub magic: String,
    pub version: u32,
    pub suite: String,
    pub mode: String,
    pub exported_at: String,
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub argon: Option<ArgonParams>,
    #[serde(default, skip_serializing_if = "String::is_empty")]
    pub nonce_hex: String,
    #[serde(default, skip_serializing_if = "String::is_empty")]
    pub cipher_b64: String,
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub kem_envelope: Option<HybridEnvelope>,
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub plain: Option<ArchivePayload>,
    pub payload_sha512: String,
    #[serde(default, skip_serializing_if = "String::is_empty")]
    pub origin_peer_id: String,
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub signature: Option<HybridSignature>,
}

/// Escapes `<`, `>`, `&`, and UTF-8 `U+2028`/`U+2029` into `\u003c`, `\u003e`,
/// `\u0026`, `\u2028`, `\u2029` to match Go's default `encoding/json.Marshal`
/// HTML-escaping behavior for cross-language plain-mode `.pebble-vault` SHA-512 verification.
pub fn html_escape_json_bytes(raw: &[u8]) -> Vec<u8> {
    let mut out = Vec::with_capacity(raw.len());
    let mut i = 0;
    while i < raw.len() {
        match raw[i] {
            b'<' => {
                out.extend_from_slice(br"\u003c");
                i += 1;
            }
            b'>' => {
                out.extend_from_slice(br"\u003e");
                i += 1;
            }
            b'&' => {
                out.extend_from_slice(br"\u0026");
                i += 1;
            }
            0xE2 if i + 2 < raw.len() && raw[i + 1] == 0x80 && raw[i + 2] == 0xA8 => {
                out.extend_from_slice(br"\u2028");
                i += 3;
            }
            0xE2 if i + 2 < raw.len() && raw[i + 1] == 0x80 && raw[i + 2] == 0xA9 => {
                out.extend_from_slice(br"\u2029");
                i += 3;
            }
            b => {
                out.push(b);
                i += 1;
            }
        }
    }
    out
}

fn sha512_matches_hex(data: &[u8], expected_hex: &str) -> bool {
    let Ok(expected) = hex::decode(expected_hex.trim()) else {
        return false;
    };
    if expected.len() != 64 {
        return false;
    }
    let actual = Sha512::digest(data);
    bool::from(actual.as_slice().ct_eq(&expected))
}

fn archive_transcript(af: &ArchiveFile) -> Vec<u8> {
    format!(
        "{}|{}|{}|{}|{}",
        af.magic, af.suite, af.mode, af.exported_at, af.payload_sha512
    )
    .into_bytes()
}

/// Builds a `.pebble-vault` archive matching Go `BuildArchive`.
pub fn build_archive(
    entries: Vec<ArchiveEntry>,
    mode: &str,
    passphrase: &str,
    keyring: Option<&Keyring>,
    signer: Option<&Identity>,
) -> Result<Vec<u8>, VaultError> {
    let now_str = Utc::now().to_rfc3339();
    let payload = ArchivePayload {
        exported_at: now_str.clone(),
        items: entries,
    };
    let plain_bytes = Zeroizing::new(
        serde_json::to_vec(&payload)
            .map_err(|e| VaultError::Serde(format!("marshal archive payload: {e}")))?,
    );
    let payload_sha512 = hex::encode(Sha512::digest(&plain_bytes));

    let chosen_mode = {
        let m = mode.trim().to_ascii_lowercase();
        if m.is_empty() {
            if !passphrase.trim().is_empty() {
                EXPORT_MODE_PASSPHRASE.to_string()
            } else if keyring.is_some() {
                EXPORT_MODE_CLUSTER_KEM.to_string()
            } else {
                EXPORT_MODE_PLAIN.to_string()
            }
        } else {
            m
        }
    };

    let mut af = ArchiveFile {
        magic: ARCHIVE_MAGIC_V1.to_string(),
        version: 1,
        suite: PQC_SUITE_V1.to_string(),
        mode: chosen_mode.clone(),
        exported_at: now_str,
        argon: None,
        nonce_hex: String::new(),
        cipher_b64: String::new(),
        kem_envelope: None,
        plain: None,
        payload_sha512: payload_sha512.clone(),
        origin_peer_id: String::new(),
        signature: None,
    };

    match chosen_mode.as_str() {
        EXPORT_MODE_CLUSTER_KEM => {
            let kr = keyring.ok_or_else(|| {
                VaultError::InvalidInput("keyring unavailable for cluster_kem export".into())
            })?;
            let env = encapsulate_hybrid(
                &kr.kem_public(),
                &format!("archive:{payload_sha512}"),
                &plain_bytes,
            )?;
            af.kem_envelope = Some(env);
        }
        EXPORT_MODE_PASSPHRASE => {
            let pass = passphrase.trim();
            if pass.is_empty() {
                return Err(VaultError::PassphraseNeeded);
            }
            let mut salt = [0u8; 16];
            OsRng.fill_bytes(&mut salt);
            let mut nonce = [0u8; 24];
            OsRng.fill_bytes(&mut nonce);

            let key = derive_argon2id_key(pass.as_bytes(), &salt, ARGON_TIME, ARGON_MEMORY_KIB, ARGON_THREADS)?;
            let cipher = XChaCha20Poly1305::new((&*key).into());
            let aad = format!("{ARCHIVE_MAGIC_V1}|{PQC_SUITE_V1}|{payload_sha512}");
            let sealed = cipher
                .encrypt(
                    XNonce::from_slice(&nonce),
                    Payload {
                        msg: &plain_bytes,
                        aad: aad.as_bytes(),
                    },
                )
                .map_err(|_| VaultError::Crypto("seal passphrase archive failed".into()))?;
            af.argon = Some(ArgonParams {
                time: ARGON_TIME,
                memory: ARGON_MEMORY_KIB,
                threads: ARGON_THREADS as u8,
                salt_hex: hex::encode(salt),
            });
            af.nonce_hex = hex::encode(nonce);
            af.cipher_b64 = BASE64.encode(sealed);
        }
        EXPORT_MODE_PLAIN => {
            af.plain = Some(payload);
        }
        other => {
            return Err(VaultError::InvalidInput(format!(
                "unsupported export mode {other:?}"
            )));
        }
    }

    if let Some(id) = signer {
        if !id.peer_id().is_zero() {
            af.origin_peer_id = id.peer_id().to_string();
            let sig = id.sign_hybrid(ARCHIVE_SIGN_DOMAIN, &archive_transcript(&af))?;
            af.signature = Some(sig);
        }
    }

    let mut out = serde_json::to_vec_pretty(&af)
        .map_err(|e| VaultError::Serde(format!("marshal archive file: {e}")))?;
    out.push(b'\n');
    Ok(out)
}

/// Opens and decrypts a `.pebble-vault` archive matching Go `OpenArchive`.
pub fn open_archive(
    raw: &[u8],
    passphrase: &str,
    keyring: Option<&Keyring>,
) -> Result<ArchivePayload, VaultError> {
    let af: ArchiveFile = serde_json::from_slice(raw)
        .map_err(|e| VaultError::InvalidArchive(format!("parse json: {e}")))?;
    if af.magic != ARCHIVE_MAGIC_V1 {
        return Err(VaultError::InvalidArchive("invalid archive magic".into()));
    }

    let plain_bytes: Zeroizing<Vec<u8>> = match af.mode.as_str() {
        EXPORT_MODE_CLUSTER_KEM => {
            let (Some(kr), Some(env)) = (keyring, &af.kem_envelope) else {
                return Err(VaultError::ClusterKeyNeeded(
                    "missing keyring or KEM envelope".into(),
                ));
            };
            kr.decapsulate_with_local_kem(env, &format!("archive:{}", af.payload_sha512))?
        }
        EXPORT_MODE_PASSPHRASE => {
            let argon = af
                .argon
                .as_ref()
                .ok_or_else(|| VaultError::InvalidArchive("missing argon params".into()))?;
            let pass = passphrase.trim();
            if pass.is_empty() {
                return Err(VaultError::PassphraseNeeded);
            }
            let salt = hex::decode(argon.salt_hex.trim())
                .map_err(|_| VaultError::InvalidArchive("invalid argon salt".into()))?;
            if salt.len() < 8 {
                return Err(VaultError::InvalidArchive("argon salt too short".into()));
            }
            let nonce = hex::decode(af.nonce_hex.trim())
                .map_err(|_| VaultError::InvalidArchive("invalid archive nonce".into()))?;
            if nonce.len() != 24 {
                return Err(VaultError::InvalidArchive("invalid archive nonce length".into()));
            }
            let sealed = BASE64
                .decode(af.cipher_b64.trim())
                .map_err(|_| VaultError::InvalidArchive("invalid archive ciphertext".into()))?;
            let t = if argon.time == 0 || argon.time > 16 {
                ARGON_TIME
            } else {
                argon.time
            };
            let mem = if argon.memory == 0 || argon.memory > 512 * 1024 {
                ARGON_MEMORY_KIB
            } else {
                argon.memory
            };
            let th = if argon.threads == 0 {
                ARGON_THREADS
            } else {
                argon.threads as u32
            };
            let key = derive_argon2id_key(pass.as_bytes(), &salt, t, mem, th)?;
            let cipher = XChaCha20Poly1305::new((&*key).into());
            let aad = format!("{ARCHIVE_MAGIC_V1}|{}|{}", af.suite, af.payload_sha512);
            let pt = cipher
                .decrypt(
                    XNonce::from_slice(&nonce),
                    Payload {
                        msg: &sealed,
                        aad: aad.as_bytes(),
                    },
                )
                .map_err(|_| VaultError::DecryptFailed)?;
            Zeroizing::new(pt)
        }
        EXPORT_MODE_PLAIN => {
            if af.payload_sha512.trim().is_empty() {
                return Err(VaultError::InvalidArchive(
                    "missing payload_sha512 on plain archive".into(),
                ));
            }
            let plain = af
                .plain
                .ok_or_else(|| VaultError::InvalidArchive("missing plain payload".into()))?;
            Zeroizing::new(
                serde_json::to_vec(&plain)
                    .map_err(|e| VaultError::InvalidArchive(format!("marshal plain payload: {e}")))?,
            )
        }
        other => {
            return Err(VaultError::InvalidArchive(format!(
                "unsupported archive mode {other:?}"
            )));
        }
    };

    if !af.payload_sha512.is_empty() {
        let matched = if af.mode == EXPORT_MODE_PLAIN {
            if sha512_matches_hex(&plain_bytes, &af.payload_sha512) {
                true
            } else {
                let escaped = Zeroizing::new(html_escape_json_bytes(&plain_bytes));
                sha512_matches_hex(&escaped, &af.payload_sha512)
            }
        } else {
            sha512_matches_hex(&plain_bytes, &af.payload_sha512)
        };
        if !matched {
            return Err(VaultError::InvalidArchive(
                "SHA-512 integrity check failed".into(),
            ));
        }
    }

    serde_json::from_slice(&plain_bytes)
        .map_err(|e| VaultError::InvalidArchive(format!("decode archive payload: {e}")))
}

/// Verifies the optional `Ed25519 + ML-DSA-65` hybrid signature on a `.pebble-vault` archive.
pub fn verify_archive_signature(
    raw: &[u8],
    signer_pq_pub: &ml_dsa_65::PublicKey,
) -> Result<(), VaultError> {
    let af: ArchiveFile = serde_json::from_slice(raw)
        .map_err(|e| VaultError::InvalidArchive(format!("parse json: {e}")))?;
    let sig = af
        .signature
        .as_ref()
        .ok_or_else(|| VaultError::InvalidSignature("archive has no signature".into()))?;
    let peer_id = PeerId::parse(&af.origin_peer_id)?;
    verify_hybrid(peer_id, signer_pq_pub, ARCHIVE_SIGN_DOMAIN, &archive_transcript(&af), sig)
        .map_err(|e| VaultError::InvalidSignature(e.to_string()))
}

fn derive_argon2id_key(
    password: &[u8],
    salt: &[u8],
    t_cost: u32,
    m_cost: u32,
    p_cost: u32,
) -> Result<Zeroizing<[u8; ARGON_KEY_LEN]>, VaultError> {
    let params = Params::new(m_cost, t_cost, p_cost, Some(ARGON_KEY_LEN))
        .map_err(|e| VaultError::Crypto(format!("argon2 params: {e}")))?;
    let argon2 = Argon2::new(Algorithm::Argon2id, Version::V0x13, params);
    let mut out = Zeroizing::new([0u8; ARGON_KEY_LEN]);
    argon2
        .hash_password_into(password, salt, &mut *out)
        .map_err(|e| VaultError::Crypto(format!("argon2id hash: {e}")))?;
    Ok(out)
}

#[cfg(test)]
mod tests {
    use super::*;
    use crate::types::KIND_WEBSITE_LOGIN;

    fn sample_entries() -> Vec<ArchiveEntry> {
        let mut secret = SecretPayload::default();
        secret.password = "s3cr3t-password".into();
        secret.totp_secret = "JBSWY3DPEHPK3PXP".into();
        vec![ArchiveEntry {
            id: "vlt_demo01".into(),
            kind: KIND_WEBSITE_LOGIN.into(),
            title: "Example".into(),
            url: "https://example.com".into(),
            hosts: vec!["example.com".into()],
            username: "alice".into(),
            auto_approve: true,
            secret,
            ..Default::default()
        }]
    }

    #[test]
    fn archive_cluster_kem_and_passphrase_roundtrip_and_signature() {
        let signer = Identity::generate().unwrap();
        let kr = Keyring::new_memory().unwrap();
        let entries = sample_entries();

        // 1. Cluster KEM mode
        let kem_raw = build_archive(
            entries.clone(),
            EXPORT_MODE_CLUSTER_KEM,
            "",
            Some(&kr),
            Some(&signer),
        )
        .unwrap();
        verify_archive_signature(&kem_raw, signer.pq_public_key()).unwrap();
        let opened_kem = open_archive(&kem_raw, "", Some(&kr)).unwrap();
        assert_eq!(opened_kem.items, entries);

        // Wrong keyring cannot open cluster_kem archive
        let other_kr = Keyring::new_memory().unwrap();
        assert!(open_archive(&kem_raw, "", Some(&other_kr)).is_err());

        // 2. Passphrase mode (Argon2id + XChaCha20-Poly1305)
        let pass_raw = build_archive(
            entries.clone(),
            EXPORT_MODE_PASSPHRASE,
            "my-strong-passphrase",
            None,
            Some(&signer),
        )
        .unwrap();
        verify_archive_signature(&pass_raw, signer.pq_public_key()).unwrap();
        let opened_pass = open_archive(&pass_raw, "my-strong-passphrase", None).unwrap();
        assert_eq!(opened_pass.items, entries);

        // Wrong passphrase fails
        assert!(open_archive(&pass_raw, "wrong-passphrase", None).is_err());
    }

    #[test]
    fn plain_archive_verifies_payload_sha512_and_rejects_tampering() {
        let entries = sample_entries();
        let plain_raw = build_archive(entries.clone(), EXPORT_MODE_PLAIN, "", None, None).unwrap();
        let opened = open_archive(&plain_raw, "", None).unwrap();
        assert_eq!(opened.items, entries);

        // Tamper with plain payload without updating payload_sha512
        let mut af: ArchiveFile = serde_json::from_slice(&plain_raw).unwrap();
        af.plain.as_mut().unwrap().items[0].secret.password = "tampered-password".into();
        let tampered_raw = serde_json::to_vec(&af).unwrap();
        assert!(matches!(
            open_archive(&tampered_raw, "", None),
            Err(VaultError::InvalidArchive(_))
        ));

        // Stripping payload_sha512 on plain archive also fails
        let mut stripped_af: ArchiveFile = serde_json::from_slice(&plain_raw).unwrap();
        stripped_af.payload_sha512.clear();
        let stripped_raw = serde_json::to_vec(&stripped_af).unwrap();
        assert!(matches!(
            open_archive(&stripped_raw, "", None),
            Err(VaultError::InvalidArchive(_))
        ));
    }

    #[test]
    fn plain_archive_cross_language_html_escaping_golden_vectors() {
        let mut secret = SecretPayload::default();
        secret.password = "p@ss<1>&2>3".into();
        secret.note = "a&b<c>d\u{2028}line\u{2029}para".into();
        let entry = ArchiveEntry {
            id: "vlt_interop01".into(),
            kind: KIND_WEBSITE_LOGIN.into(),
            title: "Interop <Test> & Demo".into(),
            url: "https://example.com?a=1&b=2<tag>".into(),
            hosts: vec!["example.com".into()],
            username: "alice&bob".into(),
            auto_approve: true,
            secret,
            ..Default::default()
        };
        let payload = ArchivePayload {
            exported_at: "2026-12-16T00:00:00Z".into(),
            items: vec![entry.clone()],
        };

        // Rust-style unescaped JSON bytes and hash
        let unescaped_bytes = serde_json::to_vec(&payload).unwrap();
        assert!(unescaped_bytes.windows(1).any(|w| w == b"<"));
        assert!(unescaped_bytes.windows(1).any(|w| w == b">"));
        assert!(unescaped_bytes.windows(1).any(|w| w == b"&"));
        let rust_sha512 = hex::encode(Sha512::digest(&unescaped_bytes));

        // Go-style HTML-escaped JSON bytes and hash
        let escaped_bytes = html_escape_json_bytes(&unescaped_bytes);
        assert!(!escaped_bytes.contains(&b'<'));
        assert!(!escaped_bytes.contains(&b'>'));
        assert!(!escaped_bytes.contains(&b'&'));
        let escaped_str = std::str::from_utf8(&escaped_bytes).unwrap();
        assert!(escaped_str.contains(r"https://example.com?a=1\u0026b=2\u003ctag\u003e"));
        assert!(escaped_str.contains(r"a\u0026b\u003cc\u003ed\u2028line\u2029para"));
        let go_sha512 = hex::encode(Sha512::digest(&escaped_bytes));
        assert_ne!(rust_sha512, go_sha512);

        // 1. Archive with Go-style HTML-escaped payloadSha512 opens cleanly in Rust
        let go_af = ArchiveFile {
            magic: ARCHIVE_MAGIC_V1.into(),
            version: 1,
            suite: PQC_SUITE_V1.into(),
            mode: EXPORT_MODE_PLAIN.into(),
            exported_at: payload.exported_at.clone(),
            argon: None,
            nonce_hex: String::new(),
            cipher_b64: String::new(),
            kem_envelope: None,
            plain: Some(payload.clone()),
            payload_sha512: go_sha512,
            origin_peer_id: String::new(),
            signature: None,
        };
        let go_raw = serde_json::to_vec(&go_af).unwrap();
        let opened_from_go = open_archive(&go_raw, "", None).unwrap();
        assert_eq!(opened_from_go.items, vec![entry.clone()]);

        // 2. Archive with Rust-style unescaped payloadSha512 also opens cleanly in Rust
        let rust_af = ArchiveFile {
            payload_sha512: rust_sha512,
            ..go_af.clone()
        };
        let rust_raw = serde_json::to_vec(&rust_af).unwrap();
        let opened_from_rust = open_archive(&rust_raw, "", None).unwrap();
        assert_eq!(opened_from_rust.items, vec![entry]);

        // 3. Tampering still fails even with HTML-escaped characters
        let mut tampered_af = go_af;
        tampered_af.plain.as_mut().unwrap().items[0].url =
            "https://evil.com?a=1&b=2<tag>".into();
        let tampered_raw = serde_json::to_vec(&tampered_af).unwrap();
        assert!(matches!(
            open_archive(&tampered_raw, "", None),
            Err(VaultError::InvalidArchive(_))
        ));
    }
}
