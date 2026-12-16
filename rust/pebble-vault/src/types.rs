use std::collections::{BTreeMap, HashSet};

use rand::rngs::OsRng;
use rand::RngCore;
use serde::{Deserialize, Serialize};
use url::Url;
use zeroize::Zeroize;

pub const KIND_SYSTEM_KEY: &str = "system_key";
pub const KIND_SSH_KEY: &str = "ssh_key";
pub const KIND_WEBSITE_LOGIN: &str = "website_login";
pub const SUBKIND_OS_PASSWORD: &str = "os_password";
pub const SUBKIND_API_ENV: &str = "api_env";
pub const PQC_SUITE_V1: &str = "pqc-v1";
pub const ARCHIVE_MAGIC_V1: &str = "PEBBLE_VAULT_V1";

pub const EXPORT_MODE_CLUSTER_KEM: &str = "cluster_kem";
pub const EXPORT_MODE_PASSPHRASE: &str = "passphrase";
pub const EXPORT_MODE_PLAIN: &str = "plain";

/// Decrypted secret payload for a vault item (zeroized on drop).
#[derive(Clone, Debug, Default, PartialEq, Eq, Serialize, Deserialize)]
#[serde(rename_all = "camelCase")]
pub struct SecretPayload {
    #[serde(default, skip_serializing_if = "String::is_empty")]
    pub password: String,
    #[serde(default, skip_serializing_if = "BTreeMap::is_empty")]
    pub env: BTreeMap<String, String>,
    #[serde(default, skip_serializing_if = "String::is_empty")]
    pub private_key: String,
    #[serde(default, skip_serializing_if = "String::is_empty")]
    pub passphrase: String,
    #[serde(default, skip_serializing_if = "String::is_empty")]
    pub totp_secret: String,
    #[serde(default, skip_serializing_if = "BTreeMap::is_empty")]
    pub custom_fields: BTreeMap<String, String>,
    #[serde(default, skip_serializing_if = "String::is_empty")]
    pub note: String,
}

impl Zeroize for SecretPayload {
    fn zeroize(&mut self) {
        self.password.zeroize();
        for v in self.env.values_mut() {
            v.zeroize();
        }
        self.env.clear();
        self.private_key.zeroize();
        self.passphrase.zeroize();
        self.totp_secret.zeroize();
        for v in self.custom_fields.values_mut() {
            v.zeroize();
        }
        self.custom_fields.clear();
        self.note.zeroize();
    }
}

impl Drop for SecretPayload {
    fn drop(&mut self) {
        self.zeroize();
    }
}

/// Redacted item metadata summary matching Go `vault.ItemSummary`.
#[derive(Clone, Debug, Default, PartialEq, Eq, Serialize, Deserialize)]
#[serde(rename_all = "camelCase")]
pub struct ItemSummary {
    pub id: String,
    pub kind: String,
    #[serde(default, skip_serializing_if = "String::is_empty")]
    pub subkind: String,
    pub title: String,
    #[serde(default, skip_serializing_if = "String::is_empty")]
    pub subtitle: String,
    #[serde(default, skip_serializing_if = "String::is_empty")]
    pub url: String,
    #[serde(default, skip_serializing_if = "Vec::is_empty")]
    pub hosts: Vec<String>,
    #[serde(default, skip_serializing_if = "String::is_empty")]
    pub username: String,
    #[serde(default, skip_serializing_if = "Vec::is_empty")]
    pub env_keys: Vec<String>,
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
    #[serde(default)]
    pub has_totp: bool,
    #[serde(default)]
    pub has_note: bool,
    pub key_id: String,
    pub pq_protected: bool,
    #[serde(default, skip_serializing_if = "String::is_empty")]
    pub origin_host: String,
    #[serde(default, skip_serializing_if = "String::is_empty")]
    pub origin_peer_id: String,
    #[serde(default, skip_serializing_if = "String::is_empty")]
    pub last_used_at: String,
    #[serde(default, skip_serializing_if = "String::is_empty")]
    pub last_used_by: String,
    #[serde(default)]
    pub usage_count: i32,
    pub created_at: String,
    pub updated_at: String,
}

/// Encrypted vault record with LWW/tombstone metadata and hybrid PQ signature,
/// matching Go `vault.StoredRecord`.
#[derive(Clone, Debug, Default, PartialEq, Eq, Serialize, Deserialize)]
#[serde(rename_all = "camelCase")]
pub struct StoredRecord {
    pub id: String,
    pub kind: String,
    #[serde(default, skip_serializing_if = "String::is_empty")]
    pub subkind: String,
    pub title: String,
    #[serde(default, skip_serializing_if = "String::is_empty")]
    pub subtitle: String,
    #[serde(default, skip_serializing_if = "String::is_empty")]
    pub url: String,
    #[serde(default, skip_serializing_if = "Vec::is_empty")]
    pub hosts: Vec<String>,
    #[serde(default, skip_serializing_if = "String::is_empty")]
    pub username: String,
    #[serde(default, skip_serializing_if = "Vec::is_empty")]
    pub env_keys: Vec<String>,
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
    #[serde(default)]
    pub has_totp: bool,
    #[serde(default)]
    pub has_note: bool,
    pub key_id: String,
    pub salt_hex: String,
    pub nonce_hex: String,
    pub ciphertext_b64: String,
    #[serde(default, skip_serializing_if = "String::is_empty")]
    pub origin_host: String,
    #[serde(default, skip_serializing_if = "String::is_empty")]
    pub origin_peer_id: String,
    #[serde(default, skip_serializing_if = "String::is_empty")]
    pub pq_sig_json: String,
    #[serde(default, skip_serializing_if = "String::is_empty")]
    pub last_used_at: String,
    #[serde(default, skip_serializing_if = "String::is_empty")]
    pub last_used_by: String,
    #[serde(default)]
    pub usage_count: i32,
    pub created_at: String,
    pub updated_at: String,
    #[serde(default, skip_serializing_if = "String::is_empty")]
    pub deleted_at: String,
}

impl StoredRecord {
    pub fn summary(&self) -> ItemSummary {
        ItemSummary {
            id: self.id.clone(),
            kind: self.kind.clone(),
            subkind: self.subkind.clone(),
            title: self.title.clone(),
            subtitle: self.subtitle.clone(),
            url: self.url.clone(),
            hosts: self.hosts.clone(),
            username: self.username.clone(),
            env_keys: self.env_keys.clone(),
            ssh_public_key: self.ssh_public_key.clone(),
            ssh_fingerprint: self.ssh_fingerprint.clone(),
            ssh_algorithm: self.ssh_algorithm.clone(),
            ssh_host: self.ssh_host.clone(),
            ssh_port: self.ssh_port,
            target_node_id: self.target_node_id.clone(),
            tags: self.tags.clone(),
            auto_approve: self.auto_approve,
            allowed_bots: self.allowed_bots.clone(),
            has_totp: self.has_totp,
            has_note: self.has_note,
            key_id: self.key_id.clone(),
            pq_protected: true,
            origin_host: self.origin_host.clone(),
            origin_peer_id: self.origin_peer_id.clone(),
            last_used_at: self.last_used_at.clone(),
            last_used_by: self.last_used_by.clone(),
            usage_count: self.usage_count,
            created_at: self.created_at.clone(),
            updated_at: self.updated_at.clone(),
        }
    }

    pub fn is_deleted(&self) -> bool {
        !self.deleted_at.is_empty()
    }
}

fn is_zero_i32(v: &i32) -> bool {
    *v == 0
}

pub fn new_item_id() -> String {
    let mut b = [0u8; 10];
    OsRng.fill_bytes(&mut b);
    format!("vlt_{}", hex::encode(b))
}

pub fn new_key_id() -> String {
    let mut b = [0u8; 8];
    OsRng.fill_bytes(&mut b);
    format!("vk_{}", hex::encode(b))
}

pub fn extract_host(raw_url: &str) -> String {
    let s = raw_url.trim();
    if s.is_empty() {
        return String::new();
    }
    let normalized = if s.contains("://") {
        s.to_string()
    } else {
        format!("https://{s}")
    };
    Url::parse(&normalized)
        .ok()
        .and_then(|u| u.host_str().map(|h| h.trim().to_lowercase()))
        .unwrap_or_default()
}

pub fn normalize_hosts(raw_url: &str, extra: &[String]) -> Vec<String> {
    let mut seen = HashSet::new();
    let mut out = Vec::new();
    let mut add = |v: &str| {
        let mut h = extract_host(v);
        if h.is_empty() {
            let trimmed = v.trim().to_lowercase();
            if !trimmed.is_empty() && !trimmed.contains([' ', '/', ':', '@']) {
                h = trimmed;
            }
        }
        if !h.is_empty() && seen.insert(h.clone()) {
            out.push(h);
        }
    };
    add(raw_url);
    for e in extra {
        add(e);
    }
    out.sort();
    out
}

pub fn hosts_match(target_host: &str, candidate_host: &str) -> bool {
    let t = target_host
        .trim()
        .to_lowercase()
        .trim_start_matches("www.")
        .to_string();
    let c = candidate_host
        .trim()
        .to_lowercase()
        .trim_start_matches("www.")
        .to_string();
    if t.is_empty() || c.is_empty() {
        return false;
    }
    t == c || t.ends_with(&format!(".{c}")) || c.ends_with(&format!(".{t}"))
}

#[allow(clippy::too_many_arguments)]
pub fn natural_dedup_key(
    kind: &str,
    subkind: &str,
    hosts: &[String],
    username: &str,
    env_keys: &[String],
    ssh_fingerprint: &str,
    target_node_id: &str,
    title: &str,
) -> String {
    match kind {
        KIND_SSH_KEY => {
            let fp = ssh_fingerprint.trim();
            if !fp.is_empty() {
                format!("ssh:{fp}")
            } else {
                format!("ssh_title:{}", title.trim().to_lowercase())
            }
        }
        KIND_WEBSITE_LOGIN => {
            let primary_host = hosts
                .first()
                .map(|h| h.trim().to_lowercase().trim_start_matches("www.").to_string())
                .unwrap_or_default();
            format!("login:{primary_host}|{}", username.trim().to_lowercase())
        }
        KIND_SYSTEM_KEY => {
            let node = target_node_id.trim().to_lowercase();
            if subkind == SUBKIND_OS_PASSWORD {
                format!(
                    "sys_os:{node}|{}|{}",
                    username.trim().to_lowercase(),
                    title.trim().to_lowercase()
                )
            } else if env_keys.len() == 1 {
                format!("sys_env1:{node}|{}", env_keys[0].trim().to_uppercase())
            } else {
                format!(
                    "sys_envg:{node}|{}|{}",
                    title.trim().to_lowercase(),
                    env_keys.join(",")
                )
            }
        }
        _ => format!("{kind}:{}", title.trim().to_lowercase()),
    }
}

/// Maximum allowed future clock skew for remote synced vault records (5 minutes).
pub const MAX_RECORD_FUTURE_SKEW_SECS: i64 = 300;

/// Parses a strict RFC 3339 timestamp into UTC.
pub fn parse_rfc3339_timestamp(s: &str) -> Option<chrono::DateTime<chrono::Utc>> {
    chrono::DateTime::parse_from_rfc3339(s.trim())
        .ok()
        .map(|dt| dt.with_timezone(&chrono::Utc))
}

/// Validates that `updated_at` is valid RFC 3339 and does not exceed `now_utc + max_future_skew_secs`.
pub fn validate_record_timestamp(
    updated_at: &str,
    now_utc: chrono::DateTime<chrono::Utc>,
    max_future_skew_secs: i64,
) -> bool {
    let Some(parsed) = parse_rfc3339_timestamp(updated_at) else {
        return false;
    };
    let max_allowed = now_utc + chrono::Duration::seconds(max_future_skew_secs.max(0));
    parsed <= max_allowed
}

/// Last-Write-Wins (LWW) + tombstone tie-breaker matching Go `remoteWinsLWW`.
///
/// 1. Both timestamps are parsed strictly as RFC 3339; unparseable remote timestamps are rejected.
/// 2. Newer `updated_at` instant wins.
/// 3. On equal instant, a tombstone (`deleted_at != ""`) beats a live record.
/// 4. Final deterministic tie-breaker: lexicographically greater `origin_host`.
pub fn remote_wins_lww(local: &StoredRecord, remote: &StoredRecord) -> bool {
    let Some(remote_ts) = parse_rfc3339_timestamp(&remote.updated_at) else {
        return false;
    };
    let Some(local_ts) = parse_rfc3339_timestamp(&local.updated_at) else {
        return true;
    };
    if remote_ts != local_ts {
        return remote_ts > local_ts;
    }
    if !remote.deleted_at.is_empty() && local.deleted_at.is_empty() {
        return true;
    }
    if remote.deleted_at.is_empty() && !local.deleted_at.is_empty() {
        return false;
    }
    remote.origin_host > local.origin_host
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn lww_tombstone_merge_semantics() {
        let base = StoredRecord {
            id: "vlt_1".into(),
            updated_at: "2026-12-16T10:00:00.000000000Z".into(),
            origin_host: "host-a".into(),
            ..Default::default()
        };

        // Newer remote wins
        let mut newer = base.clone();
        newer.updated_at = "2026-12-16T10:00:01.000000000Z".into();
        assert!(remote_wins_lww(&base, &newer));
        assert!(!remote_wins_lww(&newer, &base));

        // Same timestamp: tombstone beats live record
        let mut tombstone = base.clone();
        tombstone.deleted_at = tombstone.updated_at.clone();
        assert!(remote_wins_lww(&base, &tombstone));
        assert!(!remote_wins_lww(&tombstone, &base));

        // Same timestamp, both live: higher origin_host wins
        let mut host_b = base.clone();
        host_b.origin_host = "host-b".into();
        assert!(remote_wins_lww(&base, &host_b));
        assert!(!remote_wins_lww(&host_b, &base));
    }
}
