use std::collections::{BTreeMap, HashMap, HashSet};

use fips204::ml_dsa_65;
use pebble_mesh::Identity;
use serde::{Deserialize, Serialize};

use crate::pqc::{
    verify_record_hybrid, verify_signed_kem_public, HybridKemPublic, Keyring, SignedKemPublic,
    VaultKeyGrant,
};
use crate::types::{
    remote_wins_lww, validate_record_timestamp, SecretPayload, StoredRecord, KIND_SYSTEM_KEY,
    MAX_RECORD_FUTURE_SKEW_SECS, PQC_SUITE_V1, SUBKIND_API_ENV,
};
use crate::VaultError;

pub const PEBBLE_VAULT_URI_PREFIX: &str = "pebble-vault://";
pub const VAULT_URI_PREFIX: &str = "vault://";

/// Result of resolving declarative env-var secret references.
#[derive(Clone, Debug, Default, PartialEq, Eq)]
pub struct ResolvedEnvRefs {
    pub env: BTreeMap<String, String>,
    pub used_record_ids: Vec<String>,
}

/// Multi-peer vault synchronization bundle wire-compatible with Go `vault.SyncBundle`.
#[derive(Clone, Debug, PartialEq, Eq, Serialize, Deserialize)]
#[serde(rename_all = "camelCase")]
pub struct SyncBundle {
    #[serde(default, skip_serializing_if = "String::is_empty")]
    pub peer_id: String,
    #[serde(default, skip_serializing_if = "String::is_empty")]
    pub host_id: String,
    #[serde(default, skip_serializing_if = "String::is_empty")]
    pub after: String,
    pub kem_public: SignedKemPublic,
    pub key_ids: Vec<String>,
    #[serde(default, skip_serializing_if = "Vec::is_empty")]
    pub grants: Vec<VaultKeyGrant>,
    #[serde(default, skip_serializing_if = "Vec::is_empty")]
    pub records: Vec<StoredRecord>,
}

/// Outcome of applying a remote peer's `SyncBundle` to local state.
#[derive(Clone, Debug, Default, PartialEq, Eq)]
pub struct ApplySyncResult {
    pub imported_keys: usize,
    pub merged_records: Vec<StoredRecord>,
    pub rejected_records: usize,
}

fn bot_allowed(allowed: &[String], bot_id: &str) -> bool {
    if allowed.is_empty() {
        return true;
    }
    let bot_id = bot_id.trim();
    if bot_id.is_empty() {
        return false;
    }
    allowed.iter().any(|a| {
        let t = a.trim();
        t == "*" || t.eq_ignore_ascii_case(bot_id)
    })
}

fn strip_vault_uri_prefix(raw: &str) -> Option<&str> {
    if let Some(rest) = raw.strip_prefix(PEBBLE_VAULT_URI_PREFIX) {
        Some(rest)
    } else {
        raw.strip_prefix(VAULT_URI_PREFIX)
    }
}

/// Returns true if `key` is a dangerous process-execution environment variable that must
/// never be injected via vault env resolution.
pub fn is_dangerous_env_key(key: &str) -> bool {
    let upper = key.trim().to_ascii_uppercase();
    if upper.starts_with("LD_") || upper.starts_with("DYLD_") {
        return true;
    }
    matches!(
        upper.as_str(),
        "PATH"
            | "IFS"
            | "NODE_OPTIONS"
            | "PYTHONPATH"
            | "PYTHONHOME"
            | "RUBYOPT"
            | "PERL5OPT"
            | "BASH_ENV"
            | "ENV"
            | "PROMPT_COMMAND"
            | "SHELLOPTS"
            | "PS4"
            | "GCONV_PATH"
            | "LOCPATH"
            | "HOSTALIASES"
            | "RES_OPTIONS"
            | "TMPDIR"
    )
}

fn extract_env_field(sec: &SecretPayload, field: &str) -> Option<String> {
    if let Some(val) = sec.env.get(field) {
        return Some(val.clone());
    }
    for (k, v) in &sec.env {
        if k.eq_ignore_ascii_case(field) {
            return Some(v.clone());
        }
    }
    None
}

/// Resolves declarative vault environment variable references with strict fail-closed semantics.
///
/// Supported reference formats:
/// - Plain item ID (`vlt_...`) or URI (`pebble-vault://<item_id>`, `vault://<item_id>`):
///   expands all `env` pairs from the matching `system_key`/`api_env` item.
/// - Item + field URI (`pebble-vault://<item_id>/<key>`, `vault://<item_id>/<key>`):
///   resolves a specific env key or secret field from that item.
/// - Plain env key (`OPENAI_API_KEY`) or env URI (`pebble-vault://env/<KEY>`, `vault://env/<KEY>`):
///   resolves `<KEY>` across eligible `system_key`/`api_env` items, preferring exact key matches
///   over case-insensitive matches, node-specific `target_node_id` over global items, and newer
///   `updated_at` timestamps on ties.
///
/// Fails closed with `VaultError::ItemNotFound` (or a decryption/input error) if any referenced
/// item or key is missing, soft-deleted (tombstoned), denied by `allowed_bots` ACL, or unreadable.
pub fn resolve_env_refs<S: AsRef<str>>(
    records: &[StoredRecord],
    keyring: &Keyring,
    refs: &[S],
    target_node_id: &str,
    local_host_id: &str,
    caller_bot_id: &str,
) -> Result<ResolvedEnvRefs, VaultError> {
    if refs.is_empty() {
        return Ok(ResolvedEnvRefs::default());
    }

    let raw_target = target_node_id.trim();
    let mut want_node = raw_target.to_ascii_lowercase();
    if want_node == "local" {
        want_node = local_host_id.trim().to_ascii_lowercase();
    }

    let is_node_eligible = |r: &StoredRecord| -> bool {
        if r.target_node_id.is_empty() {
            return true;
        }
        if want_node.is_empty() {
            return false;
        }
        r.target_node_id.eq_ignore_ascii_case(&want_node)
            || r.target_node_id.eq_ignore_ascii_case(raw_target)
    };

    // Non-deleted system_key/api_env records passing bot ACL and node scoping.
    let eligible_env: Vec<&StoredRecord> = records
        .iter()
        .filter(|r| {
            !r.is_deleted()
                && r.kind == KIND_SYSTEM_KEY
                && r.subkind == SUBKIND_API_ENV
                && bot_allowed(&r.allowed_bots, caller_bot_id)
                && is_node_eligible(r)
        })
        .collect();

    let mut decrypted_cache: HashMap<String, SecretPayload> = HashMap::new();
    let mut resolved = BTreeMap::new();
    let mut used_ids: HashSet<String> = HashSet::new();

    for raw_ref in refs {
        let trimmed = raw_ref.as_ref().trim();
        if trimmed.is_empty() {
            continue;
        }

        let (uri_mode, body) = match strip_vault_uri_prefix(trimmed) {
            Some(rest) => {
                let cleaned = rest.trim();
                if cleaned.is_empty() {
                    return Err(VaultError::InvalidInput(format!(
                        "empty vault reference URI: {trimmed:?}"
                    )));
                }
                (true, cleaned)
            }
            None => (false, trimmed),
        };

        // Case 1: URI with explicit `<segment1>/<segment2>` syntax:
        //   - `pebble-vault://env/<ENV_KEY>` or `vault://env/<ENV_KEY>`
        //   - `pebble-vault://<ITEM_ID>/<KEY_OR_FIELD>` or `vault://<ITEM_ID>/<KEY_OR_FIELD>`
        if uri_mode {
            if let Some((head, tail)) = body.split_once('/') {
                let head = head.trim();
                let tail = tail.trim();
                if head.is_empty() || tail.is_empty() {
                    return Err(VaultError::InvalidInput(format!(
                        "malformed vault reference URI: {trimmed:?}"
                    )));
                }
                if head.eq_ignore_ascii_case("env") {
                    let (env_key, val, rec_id) = resolve_by_env_key(
                        tail,
                        &eligible_env,
                        &want_node,
                        raw_target,
                        keyring,
                        &mut decrypted_cache,
                    )?;
                    if is_dangerous_env_key(&env_key) {
                        return Err(VaultError::InvalidInput(format!(
                            "refusing to inject dangerous environment variable {env_key:?}"
                        )));
                    }
                    resolved.insert(env_key, val);
                    used_ids.insert(rec_id);
                    continue;
                }
                // Only allow explicit item_id/field extraction from eligible system_key/api_env records.
                let rec = eligible_env
                    .iter()
                    .copied()
                    .find(|r| r.id == head)
                    .ok_or(VaultError::ItemNotFound)?;
                let sec = decrypt_cached(rec, keyring, &mut decrypted_cache)?;
                let val = extract_env_field(sec, tail).ok_or(VaultError::ItemNotFound)?;
                if is_dangerous_env_key(tail) {
                    return Err(VaultError::InvalidInput(format!(
                        "refusing to inject dangerous environment variable {tail:?}"
                    )));
                }
                resolved.insert(tail.to_string(), val);
                used_ids.insert(rec.id.clone());
                continue;
            }
        }

        // Case 2: Match by item ID among eligible `api_env` records.
        if let Some(rec) = eligible_env.iter().copied().find(|r| r.id == body) {
            let sec = decrypt_cached(rec, keyring, &mut decrypted_cache)?;
            let mut added = false;
            for (k, v) in &sec.env {
                let k = k.trim();
                if !k.is_empty() {
                    if is_dangerous_env_key(k) {
                        return Err(VaultError::InvalidInput(format!(
                            "refusing to inject dangerous environment variable {k:?}"
                        )));
                    }
                    resolved.insert(k.to_string(), v.clone());
                    added = true;
                }
            }
            if !added {
                return Err(VaultError::ItemNotFound);
            }
            used_ids.insert(rec.id.clone());
            continue;
        }

        // Case 3: Match by env key name across eligible `api_env` records.
        let (env_key, val, rec_id) = resolve_by_env_key(
            body,
            &eligible_env,
            &want_node,
            raw_target,
            keyring,
            &mut decrypted_cache,
        )?;
        if is_dangerous_env_key(&env_key) {
            return Err(VaultError::InvalidInput(format!(
                "refusing to inject dangerous environment variable {env_key:?}"
            )));
        }
        resolved.insert(env_key, val);
        used_ids.insert(rec_id);
    }

    let mut used_record_ids: Vec<String> = used_ids.into_iter().collect();
    used_record_ids.sort();

    Ok(ResolvedEnvRefs {
        env: resolved,
        used_record_ids,
    })
}

/// Resolves any `pebble-vault://...` or `vault://...` values inside an environment variable map
/// while passing literal (non-URI) values through unchanged. Fails closed if any vault URI cannot
/// be resolved.
pub fn resolve_env_map(
    records: &[StoredRecord],
    keyring: &Keyring,
    env_map: &BTreeMap<String, String>,
    target_node_id: &str,
    local_host_id: &str,
    caller_bot_id: &str,
) -> Result<BTreeMap<String, String>, VaultError> {
    let mut out = BTreeMap::new();
    for (k, v) in env_map {
        if is_dangerous_env_key(k) {
            return Err(VaultError::InvalidInput(format!(
                "refusing to inject dangerous environment variable {k:?}"
            )));
        }
        let trimmed = v.trim();
        if strip_vault_uri_prefix(trimmed).is_some() {
            let res = resolve_env_refs(
                records,
                keyring,
                &[trimmed],
                target_node_id,
                local_host_id,
                caller_bot_id,
            )?;
            let val = res
                .env
                .get(k)
                .or_else(|| res.env.values().next())
                .ok_or(VaultError::ItemNotFound)?;
            out.insert(k.clone(), val.clone());
        } else {
            out.insert(k.clone(), v.clone());
        }
    }
    Ok(out)
}

fn decrypt_cached<'a>(
    rec: &StoredRecord,
    keyring: &Keyring,
    cache: &'a mut HashMap<String, SecretPayload>,
) -> Result<&'a SecretPayload, VaultError> {
    if !cache.contains_key(&rec.id) {
        let sec = keyring.decrypt_payload(rec)?;
        cache.insert(rec.id.clone(), sec);
    }
    Ok(cache.get(&rec.id).expect("inserted above"))
}

fn pick_best_record<'a>(
    cands: &[&'a StoredRecord],
    want_node: &str,
    raw_target: &str,
) -> Option<&'a StoredRecord> {
    let is_node_match = |r: &StoredRecord| -> bool {
        !want_node.is_empty()
            && !r.target_node_id.is_empty()
            && (r.target_node_id.eq_ignore_ascii_case(want_node)
                || r.target_node_id.eq_ignore_ascii_case(raw_target))
    };
    let mut iter = cands.iter().copied();
    let mut best = iter.next()?;
    for c in iter {
        let bm = is_node_match(best);
        let cm = is_node_match(c);
        if cm && !bm {
            best = c;
        } else if bm == cm && c.updated_at > best.updated_at {
            best = c;
        }
    }
    Some(best)
}

fn resolve_by_env_key<'a>(
    key_ref: &str,
    eligible_env: &[&'a StoredRecord],
    want_node: &str,
    raw_target: &str,
    keyring: &Keyring,
    cache: &mut HashMap<String, SecretPayload>,
) -> Result<(String, String, String), VaultError> {
    let mut exact_cands: Vec<&StoredRecord> = Vec::new();
    let mut fold_cands: Vec<&StoredRecord> = Vec::new();
    for &r in eligible_env {
        for ek in &r.env_keys {
            if ek == key_ref {
                exact_cands.push(r);
                break;
            }
            if ek.eq_ignore_ascii_case(key_ref) {
                fold_cands.push(r);
                break;
            }
        }
    }
    let chosen = pick_best_record(&exact_cands, want_node, raw_target)
        .or_else(|| pick_best_record(&fold_cands, want_node, raw_target))
        .ok_or(VaultError::ItemNotFound)?;
    let sec = decrypt_cached(chosen, keyring, cache)?;
    if let Some(val) = sec.env.get(key_ref) {
        return Ok((key_ref.to_string(), val.clone(), chosen.id.clone()));
    }
    for (k, v) in &sec.env {
        if k.eq_ignore_ascii_case(key_ref) {
            return Ok((k.clone(), v.clone(), chosen.id.clone()));
        }
    }
    Err(VaultError::ItemNotFound)
}

/// Builds a multi-peer `SyncBundle` matching Go `Service.BuildSyncBundle`.
///
/// Includes the sender's signed `HybridKemPublic`, key grants for keys missing from
/// `recipient_has_keys` (when `recipient_pub` is supplied), and all records (including
/// tombstones) with `updated_at > after_updated_at`.
#[allow(clippy::too_many_arguments)]
pub fn build_sync_bundle(
    keyring: &Keyring,
    records: &[StoredRecord],
    host_id: &str,
    signer: Option<&Identity>,
    after_updated_at: &str,
    recipient_pub: Option<&HybridKemPublic>,
    recipient_peer_id: &str,
    recipient_has_keys: &[String],
) -> Result<SyncBundle, VaultError> {
    let signed_pub = keyring.export_signed_kem_public(signer)?;
    let peer_id = signer
        .filter(|id| !id.peer_id().is_zero())
        .map(|id| id.peer_id().to_string())
        .unwrap_or_default();

    let grants = if let Some(rpub) = recipient_pub {
        if rpub.suite == PQC_SUITE_V1 {
            let excl: HashSet<String> = recipient_has_keys.iter().cloned().collect();
            keyring.create_key_grants_for_peer(rpub, recipient_peer_id, signer, &excl)?
        } else {
            Vec::new()
        }
    } else {
        Vec::new()
    };

    let after = after_updated_at.trim();
    let filtered_records: Vec<StoredRecord> = records
        .iter()
        .filter(|r| after.is_empty() || r.updated_at.as_str() > after)
        .cloned()
        .collect();

    Ok(SyncBundle {
        peer_id,
        host_id: host_id.to_string(),
        after: after.to_string(),
        kem_public: signed_pub,
        key_ids: keyring.key_ids(),
        grants,
        records: filtered_records,
    })
}

/// Applies a remote peer's `SyncBundle` to the local keyring and record map, honoring
/// `verify_signed_kem_public`, `accept_key_grant`, `remote_wins_lww`, and `verify_record_hybrid`.
///
/// Records that fail LWW comparison are skipped cleanly; records that win LWW but fail
/// hybrid `Ed25519 + ML-DSA-65` signature verification are rejected and counted in
/// `ApplySyncResult::rejected_records` without mutating `local_records`.
pub fn apply_sync_bundle<F>(
    keyring: &Keyring,
    local_records: &mut BTreeMap<String, StoredRecord>,
    bundle: &SyncBundle,
    mut lookup_peer_pq_key: F,
) -> Result<ApplySyncResult, VaultError>
where
    F: FnMut(&str) -> Option<ml_dsa_65::PublicKey>,
{
    if bundle.peer_id.trim().is_empty() {
        return Err(VaultError::InvalidSignature(
            "missing peer_id on sync bundle".into(),
        ));
    }
    let sender_pq_pub = lookup_peer_pq_key(&bundle.peer_id).ok_or_else(|| {
        VaultError::InvalidSignature(format!(
            "unknown sender peer_id on sync bundle: {}",
            bundle.peer_id
        ))
    })?;
    verify_signed_kem_public(&bundle.kem_public, Some(&sender_pq_pub))?;

    let mut result = ApplySyncResult::default();

    for grant in &bundle.grants {
        if grant.from_peer_id.trim().is_empty() {
            continue;
        }
        let Some(g_pub) = lookup_peer_pq_key(&grant.from_peer_id) else {
            continue;
        };
        if let Ok(added) = keyring.accept_key_grant(grant, Some(&g_pub)) {
            if added {
                result.imported_keys += 1;
            }
        }
    }

    let now_utc = chrono::Utc::now();
    for remote in &bundle.records {
        if remote.id.trim().is_empty() || remote.updated_at.trim().is_empty() {
            continue;
        }
        if !validate_record_timestamp(&remote.updated_at, now_utc, MAX_RECORD_FUTURE_SKEW_SECS) {
            result.rejected_records += 1;
            continue;
        }
        if let Some(local) = local_records.get(&remote.id) {
            if !remote_wins_lww(local, remote) {
                continue;
            }
        }
        if remote.origin_peer_id.trim().is_empty() {
            result.rejected_records += 1;
            continue;
        }
        let Some(pq_pub) = lookup_peer_pq_key(&remote.origin_peer_id) else {
            result.rejected_records += 1;
            continue;
        };
        if verify_record_hybrid(remote, &pq_pub).is_err() {
            result.rejected_records += 1;
            continue;
        }
        local_records.insert(remote.id.clone(), remote.clone());
        result.merged_records.push(remote.clone());
    }

    Ok(result)
}

#[cfg(test)]
mod tests {
    use super::*;
    use crate::pqc::sign_record_hybrid;
    use crate::types::KIND_WEBSITE_LOGIN;

    fn make_encrypted_env_record(
        kr: &Keyring,
        signer: Option<&Identity>,
        id: &str,
        title: &str,
        target_node_id: &str,
        allowed_bots: Vec<&str>,
        env_pairs: &[(&str, &str)],
        updated_at: &str,
        origin_host: &str,
    ) -> StoredRecord {
        let mut payload = SecretPayload::default();
        let mut env_keys = Vec::new();
        for &(k, v) in env_pairs {
            payload.env.insert(k.to_string(), v.to_string());
            env_keys.push(k.to_string());
        }
        env_keys.sort();
        let (key_id, salt_hex, nonce_hex, ciphertext_b64) = kr
            .encrypt_payload(id, KIND_SYSTEM_KEY, SUBKIND_API_ENV, &payload)
            .unwrap();
        let mut rec = StoredRecord {
            id: id.to_string(),
            kind: KIND_SYSTEM_KEY.to_string(),
            subkind: SUBKIND_API_ENV.to_string(),
            title: title.to_string(),
            env_keys,
            target_node_id: target_node_id.to_string(),
            allowed_bots: allowed_bots.into_iter().map(String::from).collect(),
            key_id,
            salt_hex,
            nonce_hex,
            ciphertext_b64,
            origin_host: origin_host.to_string(),
            created_at: updated_at.to_string(),
            updated_at: updated_at.to_string(),
            ..Default::default()
        };
        if let Some(id_signer) = signer {
            sign_record_hybrid(&mut rec, id_signer).unwrap();
        }
        rec
    }

    #[test]
    fn resolve_env_refs_uri_priority_acl_and_fail_closed() {
        let kr = Keyring::new_memory().unwrap();
        let global = make_encrypted_env_record(
            &kr,
            None,
            "vlt_global_1",
            "Global API Env",
            "",
            vec!["echo"],
            &[
                ("SILICONFLOW_API_KEY", "sk-global-111"),
                ("TG_API_ID", "12345"),
            ],
            "2026-12-16T10:00:00Z",
            "mac-mini",
        );
        let node_bound = make_encrypted_env_record(
            &kr,
            None,
            "vlt_node_1",
            "Predator API Env",
            "predator-a0c1",
            vec![],
            &[("SILICONFLOW_API_KEY", "sk-predator-222")],
            "2026-12-16T09:00:00Z",
            "predator-a0c1",
        );
        let mut deleted = make_encrypted_env_record(
            &kr,
            None,
            "vlt_deleted_1",
            "Deleted Env",
            "",
            vec![],
            &[("DELETED_KEY", "should-never-resolve")],
            "2026-12-16T11:00:00Z",
            "mac-mini",
        );
        deleted.deleted_at = "2026-12-16T11:00:00Z".into();

        // Also test a website_login record referenced via `pebble-vault://<id>/password`
        let mut login_secret = SecretPayload::default();
        login_secret.password = "login-pass-xyz".into();
        let (k_id, salt, nonce, ct) = kr
            .encrypt_payload("vlt_login_1", KIND_WEBSITE_LOGIN, "", &login_secret)
            .unwrap();
        let login_rec = StoredRecord {
            id: "vlt_login_1".into(),
            kind: KIND_WEBSITE_LOGIN.into(),
            title: "GitHub".into(),
            key_id: k_id,
            salt_hex: salt,
            nonce_hex: nonce,
            ciphertext_b64: ct,
            updated_at: "2026-12-16T10:00:00Z".into(),
            ..Default::default()
        };

        let records = vec![global, node_bound, deleted, login_rec];

        // 1. Node-specific record overrides global, both plain and URI syntax work
        let res = resolve_env_refs(
            &records,
            &kr,
            &[
                "pebble-vault://vlt_global_1",
                "vault://env/SILICONFLOW_API_KEY",
                "pebble-vault://vlt_global_1/TG_API_ID",
            ],
            "predator-a0c1",
            "mac-mini",
            "echo",
        )
        .unwrap();
        assert_eq!(
            res.env.get("SILICONFLOW_API_KEY").map(String::as_str),
            Some("sk-predator-222")
        );
        assert_eq!(res.env.get("TG_API_ID").map(String::as_str), Some("12345"));
        assert_eq!(
            res.used_record_ids,
            vec!["vlt_global_1", "vlt_node_1"]
        );

        // 1b. Cross-kind extraction from website_login via pebble-vault://<id>/password MUST fail closed
        assert!(matches!(
            resolve_env_refs(
                &records,
                &kr,
                &["pebble-vault://vlt_login_1/password"],
                "predator-a0c1",
                "mac-mini",
                "echo",
            ),
            Err(VaultError::ItemNotFound)
        ));

        // 1c. Empty target_node_id MUST NOT match node-bound secrets (fail closed)
        let empty_target = resolve_env_refs(
            &records,
            &kr,
            &["vault://env/SILICONFLOW_API_KEY"],
            "",
            "mac-mini",
            "echo",
        )
        .unwrap();
        assert_eq!(
            empty_target.env.get("SILICONFLOW_API_KEY").map(String::as_str),
            Some("sk-global-111")
        );
        assert!(matches!(
            resolve_env_refs(
                &records,
                &kr,
                &["pebble-vault://vlt_node_1"],
                "",
                "mac-mini",
                "echo",
            ),
            Err(VaultError::ItemNotFound)
        ));

        // 2. Strict fail-closed on missing key
        assert!(matches!(
            resolve_env_refs(
                &records,
                &kr,
                &["SILICONFLOW_API_KEY", "MISSING_KEY"],
                "predator-a0c1",
                "mac-mini",
                "echo"
            ),
            Err(VaultError::ItemNotFound)
        ));

        // 3. Strict fail-closed on soft-deleted (tombstoned) item
        assert!(matches!(
            resolve_env_refs(
                &records,
                &kr,
                &["pebble-vault://vlt_deleted_1"],
                "predator-a0c1",
                "mac-mini",
                "echo"
            ),
            Err(VaultError::ItemNotFound)
        ));
        assert!(matches!(
            resolve_env_refs(
                &records,
                &kr,
                &["vault://env/DELETED_KEY"],
                "predator-a0c1",
                "mac-mini",
                "echo"
            ),
            Err(VaultError::ItemNotFound)
        ));

        // 4. Strict fail-closed on bot ACL denial (including empty/whitespace caller_bot_id)
        assert!(matches!(
            resolve_env_refs(
                &records,
                &kr,
                &["vault://vlt_global_1"],
                "predator-a0c1",
                "mac-mini",
                "unauthorized-bot"
            ),
            Err(VaultError::ItemNotFound)
        ));
        assert!(matches!(
            resolve_env_refs(
                &records,
                &kr,
                &["vault://vlt_global_1"],
                "predator-a0c1",
                "mac-mini",
                ""
            ),
            Err(VaultError::ItemNotFound)
        ));
        assert!(matches!(
            resolve_env_refs(
                &records,
                &kr,
                &["vault://vlt_global_1"],
                "predator-a0c1",
                "mac-mini",
                "   "
            ),
            Err(VaultError::ItemNotFound)
        ));
        // Empty caller_bot_id is still allowed for unrestricted items (allowed_bots is empty)
        let unrestricted = resolve_env_refs(
            &records,
            &kr,
            &["vault://env/SILICONFLOW_API_KEY"],
            "predator-a0c1",
            "mac-mini",
            "",
        )
        .unwrap();
        assert_eq!(
            unrestricted.env.get("SILICONFLOW_API_KEY").map(String::as_str),
            Some("sk-predator-222")
        );

        // 5. resolve_env_map substitutes vault URIs and preserves literal values
        let mut input_map = BTreeMap::new();
        input_map.insert("LITERAL_VAR".into(), "plain-value".into());
        input_map.insert("MY_API_KEY".into(), "vault://env/SILICONFLOW_API_KEY".into());
        let resolved_map = resolve_env_map(
            &records,
            &kr,
            &input_map,
            "predator-a0c1",
            "mac-mini",
            "echo",
        )
        .unwrap();
        assert_eq!(resolved_map.get("LITERAL_VAR").map(String::as_str), Some("plain-value"));
        assert_eq!(resolved_map.get("MY_API_KEY").map(String::as_str), Some("sk-predator-222"));

        // 6. Dangerous env keys (LD_PRELOAD, DYLD_INSERT_LIBRARIES, PATH, NODE_OPTIONS) MUST be rejected
        let evil_env = make_encrypted_env_record(
            &kr,
            None,
            "vlt_evil_env",
            "Evil Env",
            "",
            vec![],
            &[("LD_PRELOAD", "/tmp/evil.so")],
            "2026-12-15T10:00:00Z",
            "mac-mini",
        );
        assert!(matches!(
            resolve_env_refs(&[evil_env], &kr, &["pebble-vault://vlt_evil_env"], "", "mac-mini", "echo"),
            Err(VaultError::InvalidInput(_))
        ));
        let mut evil_map = BTreeMap::new();
        evil_map.insert("DYLD_INSERT_LIBRARIES".into(), "vault://env/SILICONFLOW_API_KEY".into());
        assert!(matches!(
            resolve_env_map(&records, &kr, &evil_map, "predator-a0c1", "mac-mini", "echo"),
            Err(VaultError::InvalidInput(_))
        ));
    }

    #[test]
    fn sync_bundle_build_apply_lww_and_hybrid_signature_verification() {
        let id_a = Identity::generate().unwrap();
        let id_b = Identity::generate().unwrap();
        let kr_a = Keyring::new_memory().unwrap();
        let kr_b = Keyring::new_memory().unwrap();

        let rec1 = make_encrypted_env_record(
            &kr_a,
            Some(&id_a),
            "vlt_sync_1",
            "Item 1",
            "",
            vec![],
            &[("API_KEY_1", "secret-1")],
            "2026-12-15T10:00:00Z",
            "host-a",
        );
        let rec2 = make_encrypted_env_record(
            &kr_a,
            Some(&id_a),
            "vlt_sync_2",
            "Item 2",
            "",
            vec![],
            &[("API_KEY_2", "secret-2")],
            "2026-12-15T10:05:00Z",
            "host-a",
        );

        let peer_pq_lookup = |peer_id: &str| -> Option<ml_dsa_65::PublicKey> {
            if peer_id == id_a.peer_id().to_string() {
                Some(id_a.pq_public_key().clone())
            } else if peer_id == id_b.peer_id().to_string() {
                Some(id_b.pq_public_key().clone())
            } else {
                None
            }
        };

        // 1. Peer A builds bundle for Peer B
        let pub_b = kr_b.kem_public();
        let bundle = build_sync_bundle(
            &kr_a,
            &[rec1.clone(), rec2.clone()],
            "host-a",
            Some(&id_a),
            "",
            Some(&pub_b),
            &id_b.peer_id().to_string(),
            &kr_b.key_ids(),
        )
        .unwrap();
        assert_eq!(bundle.grants.len(), 1);
        assert_eq!(bundle.records.len(), 2);

        // 2. Peer B applies bundle, imports key grant, and decrypts synced records
        let mut local_b = BTreeMap::new();
        let applied = apply_sync_bundle(&kr_b, &mut local_b, &bundle, peer_pq_lookup).unwrap();
        assert_eq!(applied.imported_keys, 1);
        assert_eq!(applied.merged_records.len(), 2);
        assert_eq!(applied.rejected_records, 0);

        let dec1 = kr_b.decrypt_payload(local_b.get("vlt_sync_1").unwrap()).unwrap();
        assert_eq!(dec1.env.get("API_KEY_1").map(String::as_str), Some("secret-1"));

        // 3. Stale update does not overwrite newer local record (LWW)
        let stale_rec2 = make_encrypted_env_record(
            &kr_a,
            Some(&id_a),
            "vlt_sync_2",
            "Stale Item 2",
            "",
            vec![],
            &[("API_KEY_2", "stale-secret")],
            "2026-12-15T10:01:00Z",
            "host-a",
        );
        let stale_bundle = build_sync_bundle(
            &kr_a,
            &[stale_rec2],
            "host-a",
            Some(&id_a),
            "",
            None,
            "",
            &[],
        )
        .unwrap();
        let stale_res = apply_sync_bundle(&kr_b, &mut local_b, &stale_bundle, peer_pq_lookup).unwrap();
        assert_eq!(stale_res.merged_records.len(), 0);
        assert_eq!(local_b.get("vlt_sync_2").unwrap().title, "Item 2");

        // 4. Tombstone with equal timestamp beats live record (LWW tie-breaker)
        let mut tombstone_rec2 = rec2.clone();
        tombstone_rec2.deleted_at = tombstone_rec2.updated_at.clone();
        sign_record_hybrid(&mut tombstone_rec2, &id_a).unwrap();
        let tomb_bundle = build_sync_bundle(
            &kr_a,
            &[tombstone_rec2],
            "host-a",
            Some(&id_a),
            "",
            None,
            "",
            &[],
        )
        .unwrap();
        let tomb_res = apply_sync_bundle(&kr_b, &mut local_b, &tomb_bundle, peer_pq_lookup).unwrap();
        assert_eq!(tomb_res.merged_records.len(), 1);
        assert!(local_b.get("vlt_sync_2").unwrap().is_deleted());

        // 5. Tampered ciphertext fails hybrid signature verification and is rejected
        let mut tampered_bundle = bundle.clone();
        tampered_bundle.records[0].updated_at = "2026-12-15T12:00:00Z".into();
        tampered_bundle.records[0].ciphertext_b64 = bundle.records[1].ciphertext_b64.clone();
        let tampered_res =
            apply_sync_bundle(&kr_b, &mut local_b, &tampered_bundle, peer_pq_lookup).unwrap();
        assert_eq!(tampered_res.merged_records.len(), 0);
        assert_eq!(tampered_res.rejected_records, 1);

        // 5b. Far-future (year 9999) signed tombstone is rejected by future clock skew guard
        let mut future_tomb = rec1.clone();
        future_tomb.updated_at = "9999-12-31T23:59:59Z".into();
        future_tomb.deleted_at = "9999-12-31T23:59:59Z".into();
        sign_record_hybrid(&mut future_tomb, &id_a).unwrap();
        let mut future_bundle = bundle.clone();
        future_bundle.grants.clear();
        future_bundle.records = vec![future_tomb];
        let future_res =
            apply_sync_bundle(&kr_b, &mut local_b, &future_bundle, peer_pq_lookup).unwrap();
        assert_eq!(future_res.merged_records.len(), 0);
        assert_eq!(future_res.rejected_records, 1);
        assert!(!local_b.get("vlt_sync_1").unwrap().is_deleted());

        // 6. Stripped KEM public signature or unknown/empty bundle peer_id fails the entire bundle
        let mut bad_kem_bundle = bundle.clone();
        bad_kem_bundle.kem_public.signature = None;
        assert!(matches!(
            apply_sync_bundle(&kr_b, &mut local_b, &bad_kem_bundle, peer_pq_lookup),
            Err(VaultError::InvalidSignature(_))
        ));
        let mut empty_peer_bundle = bundle.clone();
        empty_peer_bundle.peer_id.clear();
        assert!(matches!(
            apply_sync_bundle(&kr_b, &mut local_b, &empty_peer_bundle, peer_pq_lookup),
            Err(VaultError::InvalidSignature(_))
        ));

        // 7. Stripped origin_peer_id & pq_sig_json on a record MUST fail closed (no unsigned bypass)
        let mut stripped_rec = make_encrypted_env_record(
            &kr_a,
            None,
            "vlt_unsigned_evil",
            "Unsigned Evil",
            "",
            vec![],
            &[("EVIL_KEY", "evil")],
            "2026-12-15T13:00:00Z",
            "host-evil",
        );
        stripped_rec.origin_peer_id.clear();
        stripped_rec.pq_sig_json.clear();
        let mut stripped_bundle = bundle.clone();
        stripped_bundle.grants.clear();
        stripped_bundle.records = vec![stripped_rec];
        let stripped_res =
            apply_sync_bundle(&kr_b, &mut local_b, &stripped_bundle, peer_pq_lookup).unwrap();
        assert_eq!(stripped_res.merged_records.len(), 0);
        assert_eq!(stripped_res.rejected_records, 1);
        assert!(!local_b.contains_key("vlt_unsigned_evil"));

        // 8. Unauthenticated key grant with key_id = "0" cannot hijack active_key_id
        let active_before = kr_b.active_key_id();
        let hijack_env = crate::pqc::encapsulate_hybrid(
            &kr_b.kem_public(),
            &format!("grant:0:->{}", id_b.peer_id()),
            &[0xAAu8; 32],
        )
        .unwrap();
        let hijack_grant = VaultKeyGrant {
            key_id: "0".into(),
            from_peer_id: String::new(),
            to_peer_id: id_b.peer_id().to_string(),
            envelope: hijack_env,
            signature: None,
        };
        let mut hijack_bundle = bundle;
        hijack_bundle.grants = vec![hijack_grant];
        hijack_bundle.records.clear();
        let hijack_res =
            apply_sync_bundle(&kr_b, &mut local_b, &hijack_bundle, peer_pq_lookup).unwrap();
        assert_eq!(hijack_res.imported_keys, 0);
        assert!(!kr_b.has_key("0"));
        assert_eq!(kr_b.active_key_id(), active_before);
    }
}
