//! Canonical shared client models matching Pebble's HTTP/SSE API
//! (`apps/apple/Pebble/Models.swift` and `apps/android/.../Models.kt`).

use serde::{Deserialize, Serialize};
use std::collections::BTreeMap;

/// Current client-server protocol version.
pub const CLIENT_PROTOCOL: u32 = 2;

/// Media attachment on a chat message.
#[derive(Debug, Clone, PartialEq, Eq, Serialize, Deserialize)]
#[serde(rename_all = "camelCase")]
pub struct MessageMedia {
    pub id: String,
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub kind: Option<String>,
    pub url: String,
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub mime_type: Option<String>,
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub name: Option<String>,
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub alt: Option<String>,
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub size: Option<i64>,
}

impl MessageMedia {
    pub fn is_image(&self) -> bool {
        match self.kind.as_deref() {
            Some("image") => true,
            Some("file") => false,
            _ => self
                .mime_type
                .as_deref()
                .map(|m| m.starts_with("image/"))
                .unwrap_or(false),
        }
    }
}

/// Reply-to reference attached to a chat message.
#[derive(Debug, Clone, PartialEq, Eq, Serialize, Deserialize)]
#[serde(rename_all = "camelCase")]
pub struct MessageReplyTo {
    pub message_id: String,
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub role: Option<String>,
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub sender_name: Option<String>,
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub excerpt: Option<String>,
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub quote: Option<String>,
}

/// Canonical chat message model.
#[derive(Debug, Clone, PartialEq, Serialize, Deserialize)]
#[serde(rename_all = "camelCase")]
pub struct ChatMessage {
    pub id: String,
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub bot_id: Option<String>,
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub session_id: Option<String>,
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub turn: Option<u32>,
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub turn_id: Option<String>,
    pub role: String,
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub from: Option<String>,
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub to: Option<String>,
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub text: Option<String>,
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub media: Option<Vec<MessageMedia>>,
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub reply_to: Option<MessageReplyTo>,
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub created_at: Option<String>,
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub tools: Option<Vec<String>>,
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub duration_ms: Option<f64>,
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub generation_duration_ms: Option<f64>,
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub cost_usd: Option<f64>,
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub output_tokens: Option<u32>,
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub context_tokens: Option<u32>,
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub cache_read_tokens: Option<u32>,
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub cache_write_tokens: Option<u32>,
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub cache_hit_rate: Option<f64>,
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub cold_reason: Option<String>,
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub steered: Option<bool>,
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub bot_read_at: Option<String>,
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub origin_host: Option<String>,
}

/// Session context and prompt-cache rotation settings returned by `/api/settings`.
#[derive(Debug, Clone, Default, PartialEq, Eq, Serialize, Deserialize)]
#[serde(rename_all = "camelCase")]
pub struct SessionContextConfig {
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub auto_rotate: Option<bool>,
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub harness_auto_rotate: Option<BTreeMap<String, bool>>,
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub pre_expiry_warm_compact: Option<bool>,
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub pre_expiry_warm_harnesses: Option<Vec<String>>,
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub recent_messages: Option<u32>,
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub min_rotate_tokens: Option<u32>,
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub seed_max_chars: Option<u32>,
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub fallback_ttl_sec: Option<u32>,
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub harness_default_ttl_sec: Option<BTreeMap<String, u32>>,
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub show_context_stats: Option<bool>,
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub context_window_tokens: Option<u32>,
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub auto_compact_threshold_pct: Option<u32>,
}

impl ChatMessage {
    pub fn body(&self) -> &str {
        self.text.as_deref().unwrap_or("")
    }

    /// Merges non-None fields from `patch` into `self` without clobbering existing fields
    /// omitted in a partial `MessageUpdated` event.
    pub fn merge_from(&mut self, patch: ChatMessage) {
        if patch.bot_id.is_some() {
            self.bot_id = patch.bot_id;
        }
        if patch.session_id.is_some() {
            self.session_id = patch.session_id;
        }
        if patch.turn.is_some() {
            self.turn = patch.turn;
        }
        if patch.turn_id.is_some() {
            self.turn_id = patch.turn_id;
        }
        if !patch.role.is_empty() {
            self.role = patch.role;
        }
        if patch.from.is_some() {
            self.from = patch.from;
        }
        if patch.to.is_some() {
            self.to = patch.to;
        }
        if patch.text.is_some() {
            self.text = patch.text;
        }
        if patch.media.is_some() {
            self.media = patch.media;
        }
        if patch.reply_to.is_some() {
            self.reply_to = patch.reply_to;
        }
        if patch.created_at.is_some() {
            self.created_at = patch.created_at;
        }
        if patch.tools.is_some() {
            self.tools = patch.tools;
        }
        if patch.duration_ms.is_some() {
            self.duration_ms = patch.duration_ms;
        }
        if patch.generation_duration_ms.is_some() {
            self.generation_duration_ms = patch.generation_duration_ms;
        }
        if patch.cost_usd.is_some() {
            self.cost_usd = patch.cost_usd;
        }
        if patch.output_tokens.is_some() {
            self.output_tokens = patch.output_tokens;
        }
        if patch.context_tokens.is_some() {
            self.context_tokens = patch.context_tokens;
        }
        if patch.cache_read_tokens.is_some() {
            self.cache_read_tokens = patch.cache_read_tokens;
        }
        if patch.cache_write_tokens.is_some() {
            self.cache_write_tokens = patch.cache_write_tokens;
        }
        if patch.cache_hit_rate.is_some() {
            self.cache_hit_rate = patch.cache_hit_rate;
        }
        if patch.cold_reason.is_some() {
            self.cold_reason = patch.cold_reason;
        }
        if patch.steered.is_some() {
            self.steered = patch.steered;
        }
        if patch.bot_read_at.is_some() {
            self.bot_read_at = patch.bot_read_at;
        }
        if patch.origin_host.is_some() {
            self.origin_host = patch.origin_host;
        }
    }
}

/// Canonical bot status model (matches `BotStatus` in Swift/Kotlin).
#[derive(Debug, Clone, PartialEq, Serialize, Deserialize)]
#[serde(rename_all = "camelCase")]
pub struct Bot {
    pub id: String,
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub name: Option<String>,
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub tag: Option<String>,
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub description: Option<String>,
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub avatar: Option<String>,
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub color: Option<String>,
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub workspace: Option<String>,
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub harness: Option<String>,
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub model: Option<String>,
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub model_options: Option<BTreeMap<String, String>>,
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub is_primary: Option<bool>,
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub model_inherited: Option<bool>,
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub private_sessions: Option<bool>,
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub desktop_target: Option<String>,
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub project_target: Option<String>,
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub browser_mode: Option<String>,
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub permission_mode: Option<String>,
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub workspace_sandbox: Option<bool>,
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub allowed_projects: Option<Vec<String>>,
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub env_refs: Option<Vec<String>>,
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub requires_bins: Option<Vec<String>>,
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub setup_command: Option<String>,
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub archived_sessions: Option<u32>,
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub busy: Option<bool>,
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub active_task_count: Option<u32>,
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub compacting: Option<bool>,
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub supports_steer: Option<bool>,
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub queued: Option<u32>,
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub queue_held: Option<bool>,
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub instructions: Option<String>,
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub last_message: Option<Box<ChatMessage>>,
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub routine_error_count: Option<u32>,
}

impl Bot {
    pub fn display_name(&self) -> &str {
        match self.name.as_deref() {
            Some(n) if !n.is_empty() => n,
            _ => &self.id,
        }
    }

    pub fn is_busy(&self) -> bool {
        self.busy.unwrap_or(false)
    }

    pub fn is_primary_bot(&self) -> bool {
        self.is_primary.unwrap_or(false)
    }
}

/// Hub server / host information returned by `/api/bots` and `/api/bootstrap`.
#[derive(Debug, Clone, PartialEq, Eq, Serialize, Deserialize)]
#[serde(rename_all = "camelCase")]
pub struct HostInfo {
    #[serde(default = "default_protocol_version")]
    pub protocol_version: u32,
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub min_client_protocol: Option<u32>,
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub min_node_protocol: Option<u32>,
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub min_peer_version: Option<String>,
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub min_node_version: Option<String>,
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub min_client_version: Option<String>,
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub version: Option<String>,
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub commit: Option<String>,
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub host_id: Option<String>,
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub client_same_host: Option<bool>,
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub capabilities: Option<Vec<String>>,
}

fn default_protocol_version() -> u32 {
    1
}

impl HostInfo {
    pub fn supports_capability(&self, cap: &str) -> bool {
        self.capabilities
            .as_ref()
            .map(|caps| caps.iter().any(|c| c == cap))
            .unwrap_or(false)
    }

    pub fn requires_client_upgrade(&self) -> bool {
        self.min_client_protocol
            .map(|min_proto| CLIENT_PROTOCOL < min_proto)
            .unwrap_or(false)
    }
}

/// Mesh cluster peer summary (matches `MeshPeerItem` in Swift/Kotlin).
#[derive(Debug, Clone, PartialEq, Eq, Serialize, Deserialize)]
#[serde(rename_all = "camelCase")]
pub struct ClusterPeer {
    pub id: String,
    pub name: String,
    #[serde(default)]
    pub is_self: bool,
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub is_client_device: Option<bool>,
    #[serde(default)]
    pub online: bool,
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub os: Option<String>,
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub arch: Option<String>,
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub version: Option<String>,
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub commit: Option<String>,
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub schedule_mode: Option<String>,
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub schedule_rank: Option<i32>,
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub priority_tier: Option<String>,
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub priority_weight: Option<i32>,
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub on_battery: Option<bool>,
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub active_task_count: Option<u32>,
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub rtt_ms: Option<u32>,
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub allow_peer_view: Option<bool>,
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub allow_peer_control: Option<bool>,
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub allow_peer_intranet: Option<bool>,
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub desktop_target: Option<String>,
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub harnesses: Option<Vec<String>>,
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub last_sync_at: Option<String>,
}

/// Post-Quantum Credential Vault item metadata (matches `VaultItemSummary` in Swift/Kotlin).
#[derive(Debug, Clone, PartialEq, Eq, Serialize, Deserialize)]
#[serde(rename_all = "camelCase")]
pub struct VaultItemMeta {
    pub id: String,
    pub kind: String,
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub subkind: Option<String>,
    pub title: String,
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub subtitle: Option<String>,
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub url: Option<String>,
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub hosts: Option<Vec<String>>,
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub username: Option<String>,
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub env_keys: Option<Vec<String>>,
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub ssh_public_key: Option<String>,
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub ssh_fingerprint: Option<String>,
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub ssh_algorithm: Option<String>,
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub ssh_host: Option<String>,
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub ssh_port: Option<u16>,
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub target_node_id: Option<String>,
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub tags: Option<Vec<String>>,
    #[serde(default)]
    pub auto_approve: bool,
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub allowed_bots: Option<Vec<String>>,
    #[serde(default)]
    pub has_totp: bool,
    #[serde(default)]
    pub has_note: bool,
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub key_id: Option<String>,
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub pq_protected: Option<bool>,
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub origin_host: Option<String>,
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub origin_peer_id: Option<String>,
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub last_used_at: Option<String>,
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub last_used_by: Option<String>,
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub usage_count: Option<u64>,
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub created_at: Option<String>,
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub updated_at: Option<String>,
}

/// Client connection lifecycle state.
#[derive(Debug, Clone, Copy, PartialEq, Eq, Default, Serialize, Deserialize)]
#[serde(rename_all = "snake_case")]
pub enum ConnectionState {
    #[default]
    Idle,
    Connecting,
    Connected,
    Reconnecting,
    Unauthorized,
    Error,
}

/// Live turn streaming chunk payload.
#[derive(Debug, Clone, PartialEq, Eq, Serialize, Deserialize)]
#[serde(rename_all = "camelCase")]
pub struct TurnChunkPayload {
    pub bot_id: String,
    #[serde(default)]
    pub chunk: String,
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub turn_id: Option<String>,
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub segment_seq: Option<u64>,
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub step: Option<String>,
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub finalized: Option<bool>,
}

/// Sync merged notification payload.
#[derive(Debug, Clone, PartialEq, Eq, Serialize, Deserialize)]
#[serde(rename_all = "camelCase")]
pub struct SyncMergedPayload {
    #[serde(default)]
    pub messages_synced: usize,
    #[serde(default)]
    pub bot_ids: Vec<String>,
}

/// Resync required notification payload.
#[derive(Debug, Clone, PartialEq, Eq, Serialize, Deserialize)]
#[serde(rename_all = "camelCase")]
pub struct ResyncRequiredPayload {
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub epoch: Option<String>,
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub latest_seq: Option<u64>,
}

/// Canonical SSE / WebSocket event emitted by Pebble Hub.
#[derive(Debug, Clone, PartialEq, Serialize, Deserialize)]
#[serde(tag = "event", content = "payload", rename_all = "snake_case")]
pub enum HubEvent {
    Message(ChatMessage),
    MessageUpdated(ChatMessage),
    BotStatus(Bot),
    BotCreated(Bot),
    BotDeleted {
        #[serde(alias = "botId")]
        id: String,
    },
    TurnChunk(TurnChunkPayload),
    HostInfo(HostInfo),
    PeersChanged {
        peers: Vec<ClusterPeer>,
    },
    VaultItemsSynced {
        items: Vec<VaultItemMeta>,
    },
    VaultUpdated,
    SettingsChanged,
    SyncMerged(SyncMergedPayload),
    ResyncRequired(ResyncRequiredPayload),
    Ping,
}

/// Sequenced event envelope matching Pebble's SSE stream format.
#[derive(Debug, Clone, PartialEq, Serialize, Deserialize)]
#[serde(rename_all = "camelCase")]
pub struct HubEventEnvelope {
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub seq: Option<u64>,
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub event_id: Option<String>,
    #[serde(flatten)]
    pub event: HubEvent,
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn bot_json_camel_case_roundtrip() {
        let raw = r#"{
            "id": "bot-alpha",
            "name": "Alpha",
            "isPrimary": true,
            "busy": true,
            "activeTaskCount": 2,
            "workspaceSandbox": true,
            "routineErrorCount": 0
        }"#;
        let bot: Bot = serde_json::from_str(raw).expect("deserialize Bot");
        assert_eq!(bot.display_name(), "Alpha");
        assert!(bot.is_primary_bot());
        assert!(bot.is_busy());
        assert_eq!(bot.active_task_count, Some(2));
        let re = serde_json::to_string(&bot).expect("serialize Bot");
        assert!(re.contains("\"isPrimary\":true"));
        assert!(re.contains("\"activeTaskCount\":2"));
    }

    #[test]
    fn vault_item_and_peer_json_roundtrip() {
        let vault_raw = r#"{
            "id": "v_123",
            "kind": "ssh_key",
            "title": "Prod Bastion",
            "sshPort": 22,
            "autoApprove": false,
            "hasTotp": false,
            "hasNote": true,
            "pqProtected": true,
            "usageCount": 7
        }"#;
        let item: VaultItemMeta = serde_json::from_str(vault_raw).expect("deserialize VaultItemMeta");
        assert_eq!(item.ssh_port, Some(22));
        assert_eq!(item.pq_protected, Some(true));
        assert_eq!(item.usage_count, Some(7));

        let peer_raw = r#"{
            "id": "peer-mini",
            "name": "Mac Mini",
            "isSelf": false,
            "online": true,
            "rttMs": 12,
            "allowPeerControl": true
        }"#;
        let peer: ClusterPeer = serde_json::from_str(peer_raw).expect("deserialize ClusterPeer");
        assert_eq!(peer.rtt_ms, Some(12));
        assert_eq!(peer.allow_peer_control, Some(true));
    }

    #[test]
    fn host_info_capability_and_protocol_check() {
        let host: HostInfo = serde_json::from_str(
            r#"{"protocolVersion":2,"minClientProtocol":2,"hostId":"h1","capabilities":["desktop.v2","vault.pq"]}"#,
        )
        .unwrap();
        assert!(host.supports_capability("desktop.v2"));
        assert!(!host.requires_client_upgrade());

        let newer: HostInfo =
            serde_json::from_str(r#"{"protocolVersion":3,"minClientProtocol":3}"#).unwrap();
        assert!(newer.requires_client_upgrade());
    }

    #[test]
    fn chat_message_cold_reason_and_session_context_roundtrip() {
        let msg_raw = r#"{"id":"m1","role":"assistant","coldReason":"provider_ttl_expired"}"#;
        let mut msg: ChatMessage = serde_json::from_str(msg_raw).expect("deserialize ChatMessage");
        assert_eq!(msg.cold_reason.as_deref(), Some("provider_ttl_expired"));
        let msg_re = serde_json::to_string(&msg).expect("serialize ChatMessage");
        assert!(msg_re.contains("\"coldReason\":\"provider_ttl_expired\""));

        let patch: ChatMessage =
            serde_json::from_str(r#"{"id":"m1","role":"assistant","coldReason":"implicit_cache_miss"}"#)
                .expect("deserialize patch");
        msg.merge_from(patch);
        assert_eq!(msg.cold_reason.as_deref(), Some("implicit_cache_miss"));

        let sc_raw = r#"{
            "autoRotate": true,
            "preExpiryWarmCompact": false,
            "preExpiryWarmHarnesses": ["opencode", "claude", "pi"],
            "recentMessages": 16
        }"#;
        let sc: SessionContextConfig =
            serde_json::from_str(sc_raw).expect("deserialize SessionContextConfig");
        assert_eq!(sc.auto_rotate, Some(true));
        assert_eq!(sc.pre_expiry_warm_compact, Some(false));
        assert_eq!(
            sc.pre_expiry_warm_harnesses,
            Some(vec![
                "opencode".to_string(),
                "claude".to_string(),
                "pi".to_string()
            ])
        );
        let sc_re = serde_json::to_string(&sc).expect("serialize SessionContextConfig");
        assert!(sc_re.contains("\"preExpiryWarmCompact\":false"));
        assert!(sc_re.contains("\"preExpiryWarmHarnesses\":[\"opencode\",\"claude\",\"pi\"]"));
    }
}
