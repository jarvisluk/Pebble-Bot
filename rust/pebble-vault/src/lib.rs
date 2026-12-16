//! Post-Quantum Hybrid Credential Vault for Pebble.
//!
//! Wire-format compatible with Go `internal/vault`:
//! - Hybrid KEM: `X25519 + ML-KEM-1024` (`pqc-v1`) + `HKDF-SHA512` + `XChaCha20-Poly1305`
//! - Hybrid Signatures: `Ed25519 + ML-DSA-65` for `SignedKemPublic`, `VaultKeyGrant`,
//!   LWW/tombstone `StoredRecord`, and `.pebble-vault` archives
//! - Per-item `HKDF-SHA512` + `XChaCha20-Poly1305` with `zeroize` on drop
//! - RFC 6238 TOTP (`SHA1` / `SHA256` / `SHA512`, `otpauth://` URI parser)
//! - OpenSSH Ed25519 keypair generation & parsing
//! - `.pebble-vault` encrypted archive export/import (`cluster_kem`, `passphrase`, `plain`)

pub mod archive;
pub mod pqc;
pub mod ssh;
pub mod sync;
pub mod totp;
pub mod types;

pub use archive::{
    build_archive, html_escape_json_bytes, open_archive, verify_archive_signature, ArchiveEntry,
    ArchiveFile, ArchivePayload, ArgonParams, ARCHIVE_SIGN_DOMAIN, ARGON_KEY_LEN,
    ARGON_MEMORY_KIB, ARGON_THREADS, ARGON_TIME,
};
pub use pqc::{
    decapsulate_hybrid, encapsulate_hybrid, sign_record_hybrid, verify_record_hybrid,
    verify_signed_kem_public, HybridEnvelope, HybridKemPrivate, HybridKemPublic, Keyring,
    SignedKemPublic, VaultKeyGrant, DEK_INFO_PREFIX, GRANT_SIGN_DOMAIN, KEM_PUB_BIND_SIGN_DOMAIN,
    KEM_WRAP_INFO_PREFIX, RECORD_SIGN_DOMAIN,
};
pub use ssh::{generate_ed25519_ssh_key, parse_ssh_private_key, ParsedSshKey, SshKeyPair};
pub use sync::{
    apply_sync_bundle, build_sync_bundle, resolve_env_map, resolve_env_refs, ApplySyncResult,
    ResolvedEnvRefs, SyncBundle, PEBBLE_VAULT_URI_PREFIX, VAULT_URI_PREFIX,
};
pub use totp::{generate_totp, parse_totp_secret, verify_totp, TotpAlgorithm, TotpConfig};
pub use types::{
    extract_host, hosts_match, natural_dedup_key, new_item_id, new_key_id, normalize_hosts,
    remote_wins_lww, ItemSummary, SecretPayload, StoredRecord, ARCHIVE_MAGIC_V1,
    EXPORT_MODE_CLUSTER_KEM, EXPORT_MODE_PASSPHRASE, EXPORT_MODE_PLAIN, KIND_SSH_KEY,
    KIND_SYSTEM_KEY, KIND_WEBSITE_LOGIN, PQC_SUITE_V1, SUBKIND_API_ENV, SUBKIND_OS_PASSWORD,
};

use thiserror::Error;

/// Unified error type for `pebble-vault`.
#[derive(Debug, Error)]
pub enum VaultError {
    #[error("vault item not found")]
    ItemNotFound,

    #[error("vault encryption key not found in keyring: {0}")]
    KeyNotFound(String),

    #[error("vault item decryption failed")]
    DecryptFailed,

    #[error("invalid vault input: {0}")]
    InvalidInput(String),

    #[error("passphrase is required to decrypt this archive")]
    PassphraseNeeded,

    #[error("archive is locked to another cluster post-quantum key: {0}")]
    ClusterKeyNeeded(String),

    #[error("invalid or corrupted vault archive: {0}")]
    InvalidArchive(String),

    #[error("invalid post-quantum hybrid signature: {0}")]
    InvalidSignature(String),

    #[error("crypto error: {0}")]
    Crypto(String),

    #[error("mesh identity error: {0}")]
    Mesh(#[from] pebble_mesh::MeshError),

    #[error("I/O error: {0}")]
    Io(#[from] std::io::Error),

    #[error("serialization error: {0}")]
    Serde(String),
}
