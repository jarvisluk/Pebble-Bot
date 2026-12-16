//! Deterministic connection & exponential-backoff reconnect state machine,
//! plus SSE/WS event stream deduplication and canonical `ClientStore` reducer.

use crate::models::{
    Bot, ChatMessage, ClusterPeer, ConnectionState, HostInfo, HubEvent, HubEventEnvelope,
    VaultItemMeta,
};
use serde::{Deserialize, Serialize};
use std::collections::{BTreeMap, HashSet, VecDeque};

/// Exponential backoff & stability reset configuration.
#[derive(Debug, Clone, Copy, PartialEq, Serialize, Deserialize)]
#[serde(rename_all = "camelCase")]
pub struct BackoffConfig {
    pub base_delay_ms: u64,
    pub max_delay_ms: u64,
    pub jitter_fraction: f64,
    pub stable_reset_ms: i64,
    pub max_attempts: Option<u32>,
}

impl Default for BackoffConfig {
    fn default() -> Self {
        Self {
            base_delay_ms: 500,
            max_delay_ms: 30_000,
            jitter_fraction: 0.20,
            stable_reset_ms: 10_000,
            max_attempts: None,
        }
    }
}

impl BackoffConfig {
    /// Computes deterministic backoff delay in milliseconds for `attempt` (0-indexed)
    /// using `jitter_unit` clamped to `[-1.0, 1.0]`.
    pub fn delay_ms(&self, attempt: u32, jitter_unit: f64) -> u64 {
        let shift = attempt.min(16);
        let exp = self
            .base_delay_ms
            .saturating_mul(1u64 << shift)
            .min(self.max_delay_ms);
        let u = jitter_unit.clamp(-1.0, 1.0);
        let jittered = (exp as f64) * (1.0 + self.jitter_fraction * u);
        (jittered.round().max(100.0)) as u64
    }
}

/// Inputs driving `ReconnectStateMachine`.
#[derive(Debug, Clone, PartialEq, Eq, Serialize, Deserialize)]
#[serde(tag = "type", rename_all = "snake_case")]
pub enum ConnectionEvent {
    Connect { endpoint: String },
    Connected { conn_seq: u64 },
    TransportError { conn_seq: u64, message: String },
    Unauthorized { conn_seq: u64, message: String },
    ReconnectTimerFired { conn_seq: u64 },
    Heartbeat { conn_seq: u64 },
    Disconnect,
}

/// Side effects emitted by `ReconnectStateMachine` for the host platform to execute.
#[derive(Debug, Clone, PartialEq, Eq, Serialize, Deserialize)]
#[serde(tag = "type", rename_all = "snake_case")]
pub enum ConnectionEffect {
    CancelTimers,
    StopEventStream,
    DialEndpoint { conn_seq: u64, endpoint: String },
    StartEventStream { conn_seq: u64 },
    ScheduleReconnect { conn_seq: u64, attempt: u32, delay_ms: u64 },
}

/// Pure, deterministic connection & reconnect state machine.
#[derive(Debug, Clone, PartialEq, Serialize, Deserialize)]
#[serde(rename_all = "camelCase")]
pub struct ReconnectStateMachine {
    pub state: ConnectionState,
    pub conn_seq: u64,
    pub endpoint: String,
    pub reconnect_attempts: u32,
    pub connected_at_ms: Option<i64>,
    pub last_error: Option<String>,
    pub config: BackoffConfig,
}

impl Default for ReconnectStateMachine {
    fn default() -> Self {
        Self::new(BackoffConfig::default())
    }
}

impl ReconnectStateMachine {
    pub fn new(config: BackoffConfig) -> Self {
        Self {
            state: ConnectionState::Idle,
            conn_seq: 0,
            endpoint: String::new(),
            reconnect_attempts: 0,
            connected_at_ms: None,
            last_error: None,
            config,
        }
    }

    pub fn transition(
        &mut self,
        event: ConnectionEvent,
        now_ms: i64,
        jitter_unit: f64,
    ) -> Vec<ConnectionEffect> {
        match event {
            ConnectionEvent::Connect { endpoint } => {
                self.conn_seq = self.conn_seq.wrapping_add(1);
                self.endpoint = endpoint.clone();
                self.state = ConnectionState::Connecting;
                self.reconnect_attempts = 0;
                self.connected_at_ms = None;
                self.last_error = None;
                vec![
                    ConnectionEffect::CancelTimers,
                    ConnectionEffect::StopEventStream,
                    ConnectionEffect::DialEndpoint {
                        conn_seq: self.conn_seq,
                        endpoint,
                    },
                ]
            }
            ConnectionEvent::Connected { conn_seq } => {
                if conn_seq != self.conn_seq {
                    return Vec::new();
                }
                self.state = ConnectionState::Connected;
                self.connected_at_ms = Some(now_ms);
                self.last_error = None;
                vec![
                    ConnectionEffect::CancelTimers,
                    ConnectionEffect::StartEventStream { conn_seq },
                ]
            }
            ConnectionEvent::Heartbeat { conn_seq } => {
                if conn_seq != self.conn_seq || self.state != ConnectionState::Connected {
                    return Vec::new();
                }
                self.maybe_reset_backoff(now_ms);
                Vec::new()
            }
            ConnectionEvent::Unauthorized { conn_seq, message } => {
                if conn_seq != self.conn_seq {
                    return Vec::new();
                }
                self.state = ConnectionState::Unauthorized;
                self.connected_at_ms = None;
                self.last_error = Some(message);
                vec![
                    ConnectionEffect::CancelTimers,
                    ConnectionEffect::StopEventStream,
                ]
            }
            ConnectionEvent::TransportError { conn_seq, message } => {
                if conn_seq != self.conn_seq {
                    return Vec::new();
                }
                self.maybe_reset_backoff(now_ms);
                self.connected_at_ms = None;
                self.last_error = Some(message);

                if let Some(max) = self.config.max_attempts {
                    if self.reconnect_attempts >= max {
                        self.state = ConnectionState::Error;
                        return vec![
                            ConnectionEffect::CancelTimers,
                            ConnectionEffect::StopEventStream,
                        ];
                    }
                }

                let attempt = self.reconnect_attempts;
                self.reconnect_attempts = self.reconnect_attempts.saturating_add(1);
                self.state = ConnectionState::Reconnecting;
                let delay_ms = self.config.delay_ms(attempt, jitter_unit);
                vec![
                    ConnectionEffect::CancelTimers,
                    ConnectionEffect::StopEventStream,
                    ConnectionEffect::ScheduleReconnect {
                        conn_seq: self.conn_seq,
                        attempt,
                        delay_ms,
                    },
                ]
            }
            ConnectionEvent::ReconnectTimerFired { conn_seq } => {
                if conn_seq != self.conn_seq || self.state != ConnectionState::Reconnecting {
                    return Vec::new();
                }
                vec![ConnectionEffect::DialEndpoint {
                    conn_seq: self.conn_seq,
                    endpoint: self.endpoint.clone(),
                }]
            }
            ConnectionEvent::Disconnect => {
                self.conn_seq = self.conn_seq.wrapping_add(1);
                self.state = ConnectionState::Idle;
                self.reconnect_attempts = 0;
                self.connected_at_ms = None;
                self.last_error = None;
                vec![
                    ConnectionEffect::CancelTimers,
                    ConnectionEffect::StopEventStream,
                ]
            }
        }
    }

    fn maybe_reset_backoff(&mut self, now_ms: i64) {
        if let Some(start) = self.connected_at_ms {
            if now_ms.saturating_sub(start) >= self.config.stable_reset_ms {
                self.reconnect_attempts = 0;
            }
        }
    }
}

// ---------------------------------------------------------------------------
// SSE / WS Event Deduplication & ClientStore Reducer
// ---------------------------------------------------------------------------

/// Result of checking an incoming event against the deduplicator.
#[derive(Debug, Clone, Copy, PartialEq, Eq)]
pub enum DedupVerdict {
    Accept,
    Duplicate,
    GapDetected { expected: u64, got: u64 },
}

/// Bounded sequence + event-ID deduplicator for SSE/WS streams.
#[derive(Debug, Clone, PartialEq, Eq, Serialize, Deserialize)]
#[serde(rename_all = "camelCase")]
pub struct EventDeduplicator {
    pub last_seq: Option<u64>,
    pub max_seen_ids: usize,
    #[serde(default)]
    seen_order: VecDeque<String>,
    #[serde(skip)]
    seen_set: HashSet<String>,
}

impl Default for EventDeduplicator {
    fn default() -> Self {
        Self::new(2048)
    }
}

impl EventDeduplicator {
    pub fn new(max_seen_ids: usize) -> Self {
        Self {
            last_seq: None,
            max_seen_ids: max_seen_ids.max(16),
            seen_order: VecDeque::new(),
            seen_set: HashSet::new(),
        }
    }

    fn rebuild_set_if_needed(&mut self) {
        if self.seen_set.len() != self.seen_order.len() {
            self.seen_set.clear();
            for id in &self.seen_order {
                self.seen_set.insert(id.clone());
            }
        }
    }

    pub fn check_and_record(&mut self, seq: Option<u64>, event_id: Option<&str>) -> DedupVerdict {
        self.rebuild_set_if_needed();

        if let Some(id) = event_id.filter(|s| !s.is_empty()) {
            if self.seen_set.contains(id) {
                return DedupVerdict::Duplicate;
            }
        }

        let mut verdict = DedupVerdict::Accept;
        if let Some(s) = seq {
            if let Some(prev) = self.last_seq {
                if s <= prev {
                    return DedupVerdict::Duplicate;
                }
                if s > prev + 1 {
                    verdict = DedupVerdict::GapDetected {
                        expected: prev + 1,
                        got: s,
                    };
                }
            }
            self.last_seq = Some(s);
        }

        if let Some(id) = event_id.filter(|s| !s.is_empty()) {
            if self.seen_order.len() >= self.max_seen_ids {
                if let Some(evicted) = self.seen_order.pop_front() {
                    self.seen_set.remove(&evicted);
                }
            }
            self.seen_order.push_back(id.to_owned());
            self.seen_set.insert(id.to_owned());
        }

        verdict
    }

    pub fn reset(&mut self) {
        self.last_seq = None;
        self.seen_order.clear();
        self.seen_set.clear();
    }
}

/// Outcome returned by `ClientStore::apply_event`.
#[derive(Debug, Clone, PartialEq, Eq, Serialize, Deserialize)]
#[serde(tag = "status", rename_all = "snake_case")]
pub enum ReduceOutcome {
    Applied,
    DuplicateIgnored,
    ResyncRequired {
        #[serde(skip_serializing_if = "Option::is_none")]
        expected_seq: Option<u64>,
        #[serde(skip_serializing_if = "Option::is_none")]
        got_seq: Option<u64>,
    },
}

/// Canonical cross-platform client state store (replaces duplicated Swift/Kotlin/TS reducers).
#[derive(Debug, Clone, PartialEq, Serialize, Deserialize)]
#[serde(rename_all = "camelCase")]
pub struct ClientStore {
    #[serde(default)]
    pub connection: ConnectionState,
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub host_info: Option<HostInfo>,
    #[serde(default)]
    pub bots: BTreeMap<String, Bot>,
    #[serde(default)]
    pub messages: BTreeMap<String, Vec<ChatMessage>>,
    #[serde(default)]
    pub live_chunks: BTreeMap<String, String>,
    #[serde(default)]
    pub peers: Vec<ClusterPeer>,
    #[serde(default)]
    pub vault_items: Vec<VaultItemMeta>,
    #[serde(default)]
    pub vault_revision: u64,
    #[serde(default)]
    pub settings_revision: u64,
    #[serde(default)]
    pub needs_resync: bool,
    #[serde(default = "default_max_messages_per_bot")]
    pub max_messages_per_bot: usize,
    #[serde(default)]
    pub dedup: EventDeduplicator,
}

fn default_max_messages_per_bot() -> usize {
    200
}

impl Default for ClientStore {
    fn default() -> Self {
        Self {
            connection: ConnectionState::Idle,
            host_info: None,
            bots: BTreeMap::new(),
            messages: BTreeMap::new(),
            live_chunks: BTreeMap::new(),
            peers: Vec::new(),
            vault_items: Vec::new(),
            vault_revision: 0,
            settings_revision: 0,
            needs_resync: false,
            max_messages_per_bot: default_max_messages_per_bot(),
            dedup: EventDeduplicator::default(),
        }
    }
}

impl ClientStore {
    pub fn apply_event(&mut self, envelope: HubEventEnvelope) -> ReduceOutcome {
        let verdict = self
            .dedup
            .check_and_record(envelope.seq, envelope.event_id.as_deref());
        let mut gap = None;
        match verdict {
            DedupVerdict::Duplicate => return ReduceOutcome::DuplicateIgnored,
            DedupVerdict::GapDetected { expected, got } => {
                self.needs_resync = true;
                gap = Some((expected, got));
            }
            DedupVerdict::Accept => {}
        }

        match envelope.event {
            HubEvent::Message(msg) | HubEvent::MessageUpdated(msg) => {
                if let Some(bot_id) = msg.bot_id.clone().filter(|s| !s.is_empty()) {
                    let list = self.messages.entry(bot_id.clone()).or_default();
                    if let Some(existing) = list.iter_mut().find(|m| m.id == msg.id) {
                        *existing = msg.clone();
                    } else {
                        list.push(msg.clone());
                        if list.len() > self.max_messages_per_bot {
                            let excess = list.len() - self.max_messages_per_bot;
                            list.drain(0..excess);
                        }
                    }
                    if msg.role == "assistant" {
                        self.live_chunks.remove(&bot_id);
                    }
                    if let Some(bot) = self.bots.get_mut(&bot_id) {
                        bot.last_message = Some(Box::new(msg));
                    }
                }
            }
            HubEvent::BotStatus(bot) | HubEvent::BotCreated(bot) => {
                self.bots.insert(bot.id.clone(), bot);
            }
            HubEvent::BotDeleted { id } => {
                self.bots.remove(&id);
                self.messages.remove(&id);
                self.live_chunks.remove(&id);
            }
            HubEvent::TurnChunk(chunk) => {
                let buf = self.live_chunks.entry(chunk.bot_id).or_default();
                buf.push_str(&chunk.chunk);
            }
            HubEvent::HostInfo(info) => {
                self.host_info = Some(info);
            }
            HubEvent::PeersChanged { peers } => {
                self.peers = peers;
            }
            HubEvent::VaultItemsSynced { items } => {
                self.vault_items = items;
                self.vault_revision = self.vault_revision.saturating_add(1);
            }
            HubEvent::VaultUpdated => {
                self.vault_revision = self.vault_revision.saturating_add(1);
            }
            HubEvent::SettingsChanged => {
                self.settings_revision = self.settings_revision.saturating_add(1);
            }
            HubEvent::SyncMerged(_) => {
                self.needs_resync = true;
            }
            HubEvent::ResyncRequired(payload) => {
                self.needs_resync = true;
                return ReduceOutcome::ResyncRequired {
                    expected_seq: self.dedup.last_seq.map(|s| s + 1),
                    got_seq: payload.latest_seq,
                };
            }
            HubEvent::Ping => {}
        }

        if let Some((expected, got)) = gap {
            ReduceOutcome::ResyncRequired {
                expected_seq: Some(expected),
                got_seq: Some(got),
            }
        } else {
            ReduceOutcome::Applied
        }
    }
}

#[cfg(test)]
mod tests {
    use super::*;
    use crate::models::TurnChunkPayload;

    #[test]
    fn reconnect_backoff_is_deterministic_and_resets_after_stability() {
        let mut fsm = ReconnectStateMachine::new(BackoffConfig {
            base_delay_ms: 500,
            max_delay_ms: 8_000,
            jitter_fraction: 0.20,
            stable_reset_ms: 10_000,
            max_attempts: Some(4),
        });

        let eff = fsm.transition(
            ConnectionEvent::Connect {
                endpoint: "mesh://peer-1".into(),
            },
            1_000,
            0.0,
        );
        assert_eq!(fsm.state, ConnectionState::Connecting);
        assert_eq!(fsm.conn_seq, 1);
        assert!(matches!(eff[2], ConnectionEffect::DialEndpoint { conn_seq: 1, .. }));

        // Stale conn_seq is ignored
        assert!(fsm
            .transition(ConnectionEvent::Connected { conn_seq: 99 }, 1_100, 0.0)
            .is_empty());

        let eff = fsm.transition(ConnectionEvent::Connected { conn_seq: 1 }, 1_200, 0.0);
        assert_eq!(fsm.state, ConnectionState::Connected);
        assert!(eff.contains(&ConnectionEffect::StartEventStream { conn_seq: 1 }));

        // Drop before stability threshold -> backoff 500ms, then 1000ms
        let eff1 = fsm.transition(
            ConnectionEvent::TransportError {
                conn_seq: 1,
                message: "eof".into(),
            },
            2_000,
            0.0,
        );
        assert_eq!(fsm.state, ConnectionState::Reconnecting);
        assert!(eff1.contains(&ConnectionEffect::ScheduleReconnect {
            conn_seq: 1,
            attempt: 0,
            delay_ms: 500,
        }));

        let eff2 = fsm.transition(
            ConnectionEvent::TransportError {
                conn_seq: 1,
                message: "timeout".into(),
            },
            2_600,
            0.5, // +10% jitter on 1000ms => 1100ms
        );
        assert!(eff2.contains(&ConnectionEffect::ScheduleReconnect {
            conn_seq: 1,
            attempt: 1,
            delay_ms: 1100,
        }));

        // Reconnect succeeds and stays healthy >= 10s -> backoff resets to 0
        fsm.transition(ConnectionEvent::Connected { conn_seq: 1 }, 4_000, 0.0);
        fsm.transition(ConnectionEvent::Heartbeat { conn_seq: 1 }, 15_000, 0.0);
        assert_eq!(fsm.reconnect_attempts, 0);
    }

    #[test]
    fn store_deduplicates_events_and_detects_seq_gaps() {
        let mut store = ClientStore::default();

        let bot_ev = HubEventEnvelope {
            seq: Some(1),
            event_id: Some("ev-1".into()),
            event: HubEvent::BotCreated(Bot {
                id: "b1".into(),
                name: Some("Helper".into()),
                tag: None,
                description: None,
                avatar: None,
                color: None,
                workspace: None,
                harness: None,
                model: None,
                model_options: None,
                is_primary: Some(true),
                model_inherited: None,
                private_sessions: None,
                desktop_target: None,
                project_target: None,
                browser_mode: None,
                permission_mode: None,
                workspace_sandbox: None,
                allowed_projects: None,
                env_refs: None,
                requires_bins: None,
                setup_command: None,
                archived_sessions: None,
                busy: Some(true),
                active_task_count: None,
                compacting: None,
                supports_steer: None,
                queued: None,
                queue_held: None,
                instructions: None,
                last_message: None,
                routine_error_count: None,
            }),
        };
        assert_eq!(store.apply_event(bot_ev.clone()), ReduceOutcome::Applied);
        // Duplicate seq/event_id ignored
        assert_eq!(store.apply_event(bot_ev), ReduceOutcome::DuplicateIgnored);

        // Turn chunks accumulate
        let chunk_ev = HubEventEnvelope {
            seq: Some(2),
            event_id: Some("ev-2".into()),
            event: HubEvent::TurnChunk(TurnChunkPayload {
                bot_id: "b1".into(),
                chunk: "Hello ".into(),
                turn_id: Some("t1".into()),
                segment_seq: Some(1),
            }),
        };
        assert_eq!(store.apply_event(chunk_ev), ReduceOutcome::Applied);
        assert_eq!(store.live_chunks.get("b1").map(String::as_str), Some("Hello "));

        // Seq jump 2 -> 5 triggers ResyncRequired while still applying message
        let msg_ev = HubEventEnvelope {
            seq: Some(5),
            event_id: Some("ev-5".into()),
            event: HubEvent::Message(ChatMessage {
                id: "m1".into(),
                bot_id: Some("b1".into()),
                session_id: None,
                turn: Some(1),
                role: "assistant".into(),
                from: None,
                to: None,
                text: Some("Hello world".into()),
                media: None,
                reply_to: None,
                created_at: None,
                tools: None,
                duration_ms: None,
                cost_usd: None,
                output_tokens: None,
                context_tokens: None,
                cache_read_tokens: None,
                cache_write_tokens: None,
                cache_hit_rate: None,
                steered: None,
                bot_read_at: None,
                origin_host: None,
            }),
        };
        assert_eq!(
            store.apply_event(msg_ev),
            ReduceOutcome::ResyncRequired {
                expected_seq: Some(3),
                got_seq: Some(5),
            }
        );
        assert!(store.needs_resync);
        assert_eq!(store.messages["b1"].len(), 1);
        assert!(!store.live_chunks.contains_key("b1"));
    }
}
