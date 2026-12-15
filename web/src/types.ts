export type LangPref = 'system' | 'zh-CN' | 'en';
export type ResolvedLang = 'zh-CN' | 'en';
export type ThemePref = 'system' | 'light' | 'dark';
export type SettingsTab = 'general' | 'models' | 'context' | 'memory' | 'routines' | 'desktop' | 'remote' | 'projects' | 'vault';
export type PermissionMode = 'auto' | 'ask' | 'plan';

export interface PermissionCapabilities {
  modes?: PermissionMode[];
  interactiveApproval?: boolean;
  supportsAllowAlways?: boolean;
  supportsNativeSandbox?: boolean;
}

export interface PermissionOption {
  id: string;
  kind: 'allow_once' | 'allow_always' | 'reject' | string;
  label: string;
  description?: string;
}

export interface PendingApproval {
  id: string;
  botId: string;
  botName?: string;
  taskId?: string;
  taskAlias?: string;
  taskTitle?: string;
  rippleId?: string;
  deviceId?: string;
  toolName: string;
  kind: 'shell' | 'write' | 'read' | 'mcp' | 'network' | 'other' | string;
  title?: string;
  summary?: string;
  rawInput?: Record<string, unknown>;
  options?: PermissionOption[];
  mode?: PermissionMode | string;
  createdAt: string;
}

export interface SessionContextConfig {
  autoRotate?: boolean;
  warmBloatRotate?: boolean;
  recentMessages?: number;
  minRotateTokens?: number;
  seedMaxChars?: number;
  fallbackTtlSec?: number;
  harnessDefaultTtlSec?: Record<string, number>;
  showContextStats?: boolean;
  contextWindowTokens?: number;
  autoCompact?: boolean;
  autoCompactThresholdPct?: number;
  autoCompactHarnesses?: string[];
}

export interface ContextRotationRecord {
  id: string;
  botId: string;
  oldSessionId?: string;
  newSessionId?: string;
  harness?: string;
  provider?: string;
  model?: string;
  reason: string;
  ttlSource?: string;
  idleSec: number;
  effectiveTtlSec: number;
  hitProb: number;
  prevContextTokens: number;
  seedMessages: number;
  seedChars: number;
  memorySnapshotChars: number;
  estSeedTokens: number;
  actualFirstTurnContextTokens: number;
  savedTokens: number;
  warmHit?: boolean;
  recalledAfter?: boolean;
  createdAt: string;
  completedAt?: string;
}

export type HarnessStartupHealth = 'good' | 'heavy' | 'critical' | 'no_data';
export type HarnessCacheHealth = 'good' | 'low' | 'critical' | 'no_data';
export type HarnessOverallHealth = 'good' | 'warn' | 'critical' | 'no_data';

export interface HarnessCacheEval {
  harness: string;
  firstTurnCount: number;
  avgFirstTurnTokens: number;
  p90FirstTurnTokens: number;
  estBasePromptTokens: number;
  avgFirstTurnDurationMs: number;
  warmTurnCount: number;
  avgCacheHitRate: number;
  passiveEvalCount: number;
  passiveHitRate: number;
  totalCacheReadTokens: number;
  totalCacheWriteTokens: number;
  startupHealth: HarnessStartupHealth | string;
  cacheHealth: HarnessCacheHealth | string;
  overallHealth: HarnessOverallHealth | string;
}

export interface ContextRotationDiagnostic {
  code: string;
  severity: 'warn' | 'info' | 'ok' | string;
  count?: number;
  rate?: number;
  tokens?: number;
}

export interface ContextStatsSummary {
  days: number;
  botId?: string;
  totalCacheHitRate: number;
  cacheHitCount: number;
  cacheEvalCount: number;
  rotationCount: number;
  completedRotationCount: number;
  avgFirstTurnContextTokens: number;
  totalSavedTokens: number;
  platformPromptChars?: number;
  platformPromptEstTokens?: number;
  harnessEvaluations?: HarnessCacheEval[];
  effectiveSavingsRatio?: number;
  missedColdTurns?: number;
  missedColdTokens?: number;
  prematureRotationCount?: number;
  warmActionCount?: number;
  warmTooLateCount?: number;
  warmHitRate?: number;
  postRotationRecallCount?: number;
  postRotationRecallRate?: number;
  negativeSavingsCount?: number;
  diagnostics?: ContextRotationDiagnostic[];
  recentRotations: ContextRotationRecord[];
}

export interface CacheWindowProfile {
  profileKey: string;
  harness: string;
  provider: string;
  model: string;
  status: 'unknown' | 'learning' | 'probed' | 'unsupported' | string;
  lowerBoundSec: number;
  upperBoundSec: number;
  estimatedTtlSec: number;
  confidence: number;
  sampleCount: number;
  lastProbedAt?: string;
  lastObservedAt?: string;
  updatedAt?: string;
}

export interface CacheProbeJob {
  profileKey: string;
  harness: string;
  provider: string;
  model: string;
  phase: 'smoke' | 'bracketing' | 'binary_search' | 'done' | 'error' | 'cancelled' | string;
  step: number;
  lowerBoundSec: number;
  upperBoundSec: number;
  startedAt: string;
  message?: string;
  error?: string;
}

export interface CacheWindowsResponse {
  profiles: CacheWindowProfile[];
  activeProbes: CacheProbeJob[];
}

export interface BotSessionInfo {
  sessionId?: string;
  turnCount?: number;
  totalCostUsd?: number;
  lastCacheReadTokens?: number;
  lastCacheWriteTokens?: number;
  lastContextTokens?: number;
  lastCacheTouchAt?: string;
  effectiveTtlSec?: number;
  effectiveTtlSource?: string;
  contextWindowTokens?: number;
  lastContextWindowTokens?: number;
  provider?: string;
}

export interface BotLiveTurnStep {
  seq: number;
  kind: 'tool';
  tool: string;
  createdAt: number;
}

export interface BotLiveTurnSegment {
  seq: number;
  kind: 'prose' | 'thought' | string;
  text: string;
  createdAt: number;
}

export interface BotLiveTurnPlan {
  done: number;
  total: number;
  current?: string;
}

export interface BotLiveTurn {
  turnId: string;
  sessionId?: string;
  turn?: number;
  startedAt?: number;
  steps?: BotLiveTurnStep[];
  tools?: string[];
  toolCount?: number;
  lastTool?: string;
  text?: string;
  segmentSeq?: number;
  interimKind?: 'prose' | 'thought' | string;
  interimText?: string;
  segments?: BotLiveTurnSegment[];
  plan?: BotLiveTurnPlan;
}

export type RunningSendMode = 'steer' | 'queue';
export type AppliedDeliveryMode = 'started' | 'steered' | 'queued' | 'queued_front';

export type QueuedItemKind = 'user' | 'task' | 'bot' | 'routine' | 'ripple' | 'system' | string;

export interface MessageReplyTo {
  messageId: string;
  role?: string;
  senderName?: string;
  excerpt?: string;
  quote?: string;
}

export interface QueuedItem {
  id: number;
  text: string;
  preview?: string;
  kind?: QueuedItemKind;
  editable?: boolean;
  mode: 'queue' | 'queued_front' | string;
  priority: number;
  source?: string;
  fromBotId?: string;
  createdAt?: string;
  mediaCount?: number;
  replyTo?: MessageReplyTo;
}

export interface BotStatus {
  id: string;
  name: string;
  tag?: string;
  description?: string;
  avatar?: string;
  color?: string;
  harness?: string;
  model?: string;
  isPrimary?: boolean;
  modelInherited?: boolean;
  workspace?: string;
  busy?: boolean;
  compacting?: boolean;
  supportsSteer?: boolean;
  queued?: number;
  queueHeld?: boolean;
  queuedItems?: QueuedItem[];
  privateSessions?: boolean;
  desktopTarget?: string;
  projectTarget?: string;
  browserMode?: 'auto' | 'isolated' | 'attach' | string;
  permissionMode?: PermissionMode;
  workspaceSandbox?: boolean;
  coordinatorCanApprove?: boolean;
  allowedProjects?: string[];
  sessionContext?: SessionContextConfig;
  session?: BotSessionInfo;
  latestStage?: StageRef;
  lastMessage?: ChatMessage;
  liveTurn?: BotLiveTurn;
  routineErrorCount?: number;
}

export interface TrashedBotSummary {
  id: string;
  name: string;
  tag?: string;
  description?: string;
  avatar?: string;
  color?: string;
  harness?: string;
  model?: string;
  workspace?: string;
  privateSessions?: boolean;
  deletedAt: string;
  expiresAt: string;
  deletedBy?: string;
  remainingSec: number;
}

export interface CreateBotRequest {
  id: string;
  name: string;
  tag?: string;
  description?: string;
  avatar?: string;
  color?: string;
  harness?: string;
  model?: string;
  instructions?: string;
  privateSessions?: boolean;
  desktopTarget?: string;
  projectTarget?: string;
  browserMode?: 'auto' | 'isolated' | 'attach' | string;
  permissionMode?: PermissionMode;
  workspaceSandbox?: boolean;
  coordinatorCanApprove?: boolean;
  allowedProjects?: string[];
}

export interface BotUpdate {
  name?: string;
  tag?: string;
  description?: string;
  avatar?: string;
  color?: string;
  harness?: string;
  model?: string;
  instructions?: string;
  privateSessions?: boolean;
  desktopTarget?: string;
  projectTarget?: string;
  browserMode?: 'auto' | 'isolated' | 'attach' | string;
  permissionMode?: PermissionMode;
  workspaceSandbox?: boolean;
  coordinatorCanApprove?: boolean;
  allowedProjects?: string[];
  sessionContext?: SessionContextConfig;
  clearSessionContext?: boolean;
}

export interface BotDetail extends BotStatus {
  session?: BotSessionInfo;
  archivedSessions?: number;
  instructions?: string;
}

export interface MessageMedia {
  id: string;
  kind?: 'image' | 'file' | string;
  url: string;
  mimeType?: string;
  name?: string;
  alt?: string;
  size?: number;
}

export interface ChatCardField {
  label: string;
  value: string;
  mono?: boolean;
}

export interface ChatCardOption {
  id: string;
  label: string;
  description?: string;
  badge?: string;
  payload?: Record<string, unknown>;
}

export interface ChatCardChoice {
  value: string;
  labelKey?: string;
  label?: string;
}

export interface ChatCardSetting {
  key: string;
  target?: string;
  control?:
    | 'model'
    | 'harness'
    | 'harnesses'
    | 'enum'
    | 'bool'
    | 'int'
    | 'text'
    | 'time'
    | 'textarea'
    | 'desktop_target'
    | 'project_target'
    | 'projects'
    | string;
  labelKey?: string;
  label?: string;
  harnessKey?: string;
  harness?: string;
  allowEmpty?: boolean;
  min?: number;
  max?: number;
  unit?: string;
  choices?: ChatCardChoice[];
  value?: unknown;
  applied?: unknown;
}

export interface ChatCardAction {
  id: string;
  label: string;
  style?: 'primary' | 'secondary' | 'danger' | string;
  kind?:
    | 'confirm'
    | 'dismiss'
    | 'apply_settings'
    | 'set_desktop_worker'
    | 'update_bot_model'
    | 'set_default_models'
    | string;
  payload?: Record<string, unknown>;
}

export type ChatCardStatus = 'pending' | 'confirmed' | 'dismissed' | 'failed';

export interface ChatCard {
  id: string;
  kind?: 'confirm' | 'choice' | 'config' | 'info' | 'settings' | string;
  badge?: string;
  title: string;
  description?: string;
  fields?: ChatCardField[];
  settings?: ChatCardSetting[];
  options?: ChatCardOption[];
  selectedOption?: string;
  actions?: ChatCardAction[];
  status: ChatCardStatus | string;
  resolvedActionId?: string;
  resolvedLabel?: string;
  resultSummary?: string;
  errorText?: string;
  resolvedAt?: string;
  wakeOnResolve?: boolean;
  continuePrompt?: string;
}

export interface ChatMessage {
  id: string;
  botId: string;
  sessionId?: string;
  turn?: number;
  role: 'user' | 'assistant' | 'agent_reply' | 'bot_out' | 'bot_in' | 'stage' | 'card' | 'system' | 'context_rotation' | string;
  from?: string;
  to?: string;
  text: string;
  media?: MessageMedia[];
  stage?: StageRef;
  card?: ChatCard;
  replyTo?: MessageReplyTo;
  createdAt: string;
  tools?: string[];
  durationMs?: number;
  costUsd?: number;
  outputTokens?: number;
  contextTokens?: number;
  cacheReadTokens?: number;
  cacheWriteTokens?: number;
  cacheHitRate?: number;
  rotation?: ContextRotationRecord;
  clientMsgId?: string;
  originHost?: string;
  steered?: boolean;
  botReadAt?: string;
}

export interface HarnessPeerRef {
  id: string;
  name: string;
  isSelf?: boolean;
  online: boolean;
}

export interface HarnessInfo {
  id: string;
  label: string;
  installed?: boolean;
  binaryPath?: string;
  defaultModel?: string;
  authStatus?: 'ready' | 'needs_login' | 'unknown' | string;
  authDetail?: string;
  requiresLogin?: boolean;
  canAutoInstall?: boolean;
  category?: 'recommended' | 'advanced' | string;
  summary?: string;
  supportsCompact?: boolean;
  permissions?: PermissionCapabilities;
  permissionCapabilities?: PermissionCapabilities;
  install?: {
    command?: string;
    url?: string;
  };
  meshReadyPeers?: HarnessPeerRef[];
  meshInstalledPeers?: HarnessPeerRef[];
}

export interface PeerHarnessesResponse {
  peerId: string;
  harnesses: HarnessInfo[];
}

export interface PeerHarnessInstallResult {
  peerId: string;
  peerName: string;
  isSelf?: boolean;
  online: boolean;
  state: 'running' | 'done' | 'already_installed' | 'error' | 'offline' | 'unsupported' | 'idle' | string;
  error?: string;
  logs?: string[];
}

export interface BatchHarnessInstallStatus {
  target: string;
  results: PeerHarnessInstallResult[];
}

export interface SetupTaskStatus {
  target: string;
  kind: 'install' | 'login' | string;
  state: 'idle' | 'running' | 'done' | 'error' | string;
  logs?: string[];
  error?: string;
  loginUrl?: string;
  authStatus?: string;
  authDetail?: string;
  updatedAt?: number;
}

export type PriorityTier = 'primary' | 'standard' | 'on_demand' | 'client_only';

export interface NodeSettings {
  id?: string;
  name?: string;
  priorityTier?: PriorityTier | string;
  priorityWeight?: number;
}

export interface MeshStatus {
  enabled: boolean;
  peerId?: string;
  listenAddrs?: string[];
  relayAddr?: string;
  connectedPeers?: string[];
  eventLogCount?: number;
  error?: string;
}

export interface DesktopSharingSettings {
  allowPeerView: boolean;
  allowPeerControl: boolean;
}

export interface IntranetSettings {
  allowPeerAccess: boolean;
  hiddenPorts?: number[];
}

export interface IntranetServiceItem {
  id: string;
  target: string;
  deviceName: string;
  isSelf: boolean;
  port: number;
  title?: string;
  process?: string;
  scheme: string;
  url: string;
}

export type IntranetForwardStatus = 'listening' | 'disabled' | 'port_in_use' | 'error' | string;

export interface IntranetForwardView {
  id: string;
  name?: string;
  target: string;
  deviceName?: string;
  remotePort: number;
  localPort: number;
  enabled: boolean;
  status: IntranetForwardStatus;
  code?: string;
  error?: string;
  localUrl?: string;
  activeConns?: number;
}

export interface IntranetBrowserSession {
  id: string;
  target: string;
  deviceName?: string;
  remotePort: number;
  localPort: number;
  url: string;
}

export interface IntranetSuggestedPort {
  port: number;
  title?: string;
  process?: string;
  scheme?: string;
}

export interface IntranetServicesResponse {
  selfHostId: string;
  selfDeviceName: string;
  allowPeerAccess: boolean;
  hiddenPorts: number[];
  services: IntranetServiceItem[];
  forwards: IntranetForwardView[];
}

export interface IntranetCreateSessionResponse {
  session: IntranetBrowserSession;
  target: string;
  deviceName: string;
  isSelf: boolean;
  reachable: boolean;
  code?: string;
  suggestedPorts: IntranetSuggestedPort[];
}

export type BackgroundModelProvider = 'harness' | 'openai';

export interface BackgroundModelConfig {
  provider: BackgroundModelProvider;
  harness?: string;
  model?: string;
  baseUrl?: string;
  hasApiKey?: boolean;
  apiKeyEnvRef?: string;
  configured?: boolean;
  effectiveLabel?: string;
  legacyDreamModel?: string;
}

export interface BackgroundModelTestResult {
  ok: boolean;
  provider?: string;
  harness?: string;
  model?: string;
  reply?: string;
  latencyMs?: number;
  error?: string;
}

export interface MeshReadyHarnessSummary {
  id: string;
  label: string;
  peers: Array<{ id: string; name: string; isSelf?: boolean; online?: boolean }>;
}

export interface MeshInviteRecord {
  id: string;
  uri: string;
  meshLink?: string;
  tailcatLink?: string;
  qrUrl: string;
  createdAt: string;
  expiresAt: string;
  maxUses: number;
  usedCount: number;
  revoked?: boolean;
  channels?: string[];
}

export interface MeshInviteUsedEvent {
  inviteId: string;
  deviceName?: string;
  os?: string;
  role?: string;
  usedCount: number;
  maxUses: number;
  remainingUses: number;
  exhausted?: boolean;
  joinedAt?: string;
}

export interface LANDiscoveredPeer {
  peerId: string;
  meshId?: string;
  hostId?: string;
  name: string;
  priorityTier?: string;
  meshPort: number;
  httpPort?: number;
  version?: string;
  addrs: string[];
  meshLink: string;
  lastSeenAt?: string;
}

export interface LANMeshGroup {
  meshId: string;
  primaryPeer: LANDiscoveredPeer;
  peers: LANDiscoveredPeer[];
}

export interface LANJoinRequestView {
  id: string;
  peerId: string;
  name: string;
  os?: string;
  arch?: string;
  role: string;
  priorityTier?: string;
  sasCode: string;
  status: string;
  createdAt: string;
  expiresAt: string;
}

export interface SettingsData {
  primaryBotId?: string;
  pinnedBots?: string[];
  pinnedBotsUpdatedAt?: string;
  onboarding?: {
    completed?: boolean;
    needsSetup?: boolean;
    meshInitialized?: boolean;
    localSetupCompleted?: boolean;
    needsLocalSetup?: boolean;
    installedHarnesses?: string[];
    meshReadyHarnesses?: MeshReadyHarnessSummary[];
    recommendedTier?: string;
    deviceName?: string;
    priorityTier?: string;
    meshId?: string;
  };
  defaultHarness?: string;
  defaultModel?: string;
  defaultPermissionMode?: PermissionMode;
  defaultRunningSendMode?: RunningSendMode;
  defaultModels?: Record<string, string>;
  sharedUserMd?: string;
  memory?: MemoryConfig;
  sessionContext?: SessionContextConfig;
  desktopHarness?: string;
  desktopModel?: string;
  backgroundModel?: BackgroundModelConfig;
  canResetDesktopMode?: boolean;
  node?: NodeSettings;
  desktop?: DesktopSharingSettings;
  intranet?: IntranetSettings;
  mesh?: MeshStatus;
  harnesses: HarnessInfo[];
}

export interface ServerInfo {
  protocolVersion: number;
  minClientProtocol?: number;
  minNodeProtocol?: number;
  minPeerVersion?: string;
  minNodeVersion?: string;
  minClientVersion?: string;
  version?: string;
  commit?: string;
  hostId?: string;
  clientSameHost?: boolean;
  capabilities?: string[];
}

export type UpdateChannel = 'stable' | 'prerelease';
export type UpdateInterval = '30m' | '1h' | '6h' | '24h';

export interface UpdateConfig {
  autoCheck: boolean;
  autoFollowPeers?: boolean;
  interval: UpdateInterval | string;
  channel: UpdateChannel | string;
  proxy?: string;
}

export interface UpdateReleaseInfo {
  version: string;
  tag: string;
  name?: string;
  url: string;
  notes?: string;
  publishedAt?: string;
  prerelease?: boolean;
}

export interface UpdateDrainStatus {
  activeTurns: number;
  queuedTurns: number;
  activeTasks: number;
  pendingInputs: number;
  startedAt?: string;
  idleSeconds?: number;
}

export interface UpdateStatus {
  currentVersion: string;
  state:
    | 'idle'
    | 'checking'
    | 'up_to_date'
    | 'available'
    | 'downloading'
    | 'verifying'
    | 'waiting_idle'
    | 'draining'
    | 'restarting'
    | 'error'
    | string;
  hasUpdate: boolean;
  latest?: UpdateReleaseInfo;
  checkedAt?: string;
  error?: string;
  errorCode?: string;
  config: UpdateConfig;
  selfUpdateSupported?: boolean;
  selfUpdateReason?: string;
  installKind?: string;
  targetVersion?: string;
  sourcePeer?: string;
  localSource?: boolean;
  progress?: number;
  drain?: UpdateDrainStatus;
}

export interface NodeHarnessInfo {
  kind: string;
  label?: string;
  installed: boolean;
  authStatus?: 'ready' | 'needs_login' | 'unknown' | string;
  authDetail?: string;
  permissionCapabilities?: PermissionCapabilities;
}

export interface NodeWorkspace {
  id: string;
  name: string;
  path: string;
  isGit?: boolean;
  defaultBranch?: string;
  projectId?: string;
  syncEnabled?: boolean | null;
  autoFastForward?: ProjectAutoFastForward | string;
  shadowWip?: boolean | null;
  rootCommit?: string;
  canonicalOrigin?: string;
}

export interface NodeInfo {
  id: string;
  name?: string;
  os?: string;
  arch?: string;
  hostname?: string;
  homeDir?: string;
  permissions?: string[];
  protocolVersion?: number;
  capabilities?: string[];
  version?: string;
  installKind?: string;
  selfUpdateSupported?: boolean;
  updateState?: string;
  compatStatus?: string;
  compatReason?: string;
  requiredVersion?: string;
  connected: boolean;
  reconnecting?: boolean;
  transport?: 'ws' | 'poll' | string;
  lastSeenAt?: string;
  harnesses?: NodeHarnessInfo[];
  workspaces?: NodeWorkspace[];
  maxPermissionMode?: PermissionMode | string;
  activeTaskIds?: string[];
  priorityTier?: PriorityTier | string;
  priorityWeight?: number;
  activeTaskCount?: number;
  onBattery?: boolean;
  rttMs?: number;
}

export interface SlashCommandItem {
  name: string;
  description?: string;
  argumentHint?: string;
  source: 'harness' | 'skill' | 'workflow' | 'hub' | string;
}

export interface MentionCandidate {
  kind: 'file' | 'bot' | 'agent' | string;
  value: string;
  label: string;
  description?: string;
}

export interface PendingAttachment {
  id: string;
  media?: MessageMedia;
  name: string;
  kind: 'image' | 'file';
  previewUrl?: string;
  uploading?: boolean;
  progress?: number;
  file?: File;
  error?: string;
}

export interface LocalNodeState {
  available?: boolean;
  enabled?: boolean;
  connected?: boolean;
  status: string;
  name?: string;
  permissions?: string[];
  priorityTier?: PriorityTier | string;
  priorityWeight?: number;
  localNodePriorityTier?: PriorityTier | string;
  localNodePriorityWeight?: number;
}

export interface TailcatStatus {
  state: 'disabled' | 'connecting' | 'ready' | 'error' | string;
  link?: string;
  error?: string;
  hasToken?: boolean;
  tokenEnvRef?: string;
  apiToken?: string;
}

export interface TailscaleStatus {
  enabled?: boolean;
  state: 'disabled' | 'starting' | 'needs_login' | 'running' | 'error' | string;
  authUrl?: string;
  hostname?: string;
  dnsName?: string;
  ip?: string;
  tailnet?: string;
  link?: string;
  controlUrl?: string;
  error?: string;
  hasToken?: boolean;
  tokenEnvRef?: string;
  authKeyEnvRef?: string;
  apiToken?: string;
}

export type MemoryItemStatus = 'active' | 'candidate' | 'superseded' | 'archived' | string;
export type MemoryStatusFilter = 'active' | 'candidate' | 'superseded' | 'archived' | 'all';
export type MemoryKind =
  | 'fact'
  | 'preference'
  | 'rule'
  | 'decision'
  | 'reference'
  | 'profile'
  | 'procedure'
  | 'episode'
  | string;

export interface MemoryMagpieInfo {
  installed: boolean;
  hasLegacyItems?: boolean;
  legacyCount?: number;
  injectedHarnesses?: string[];
}

export interface MemoryCounts {
  active: number;
  candidate: number;
  superseded: number;
  archived: number;
}

export interface MemoryItem {
  id: string;
  path?: string;
  scope?: string;
  botId?: string;
  kind?: MemoryKind;
  title?: string;
  text: string;
  snippet?: string;
  why?: string;
  tags?: string[];
  status?: MemoryItemStatus;
  pin?: boolean;
  confidence?: number;
  validFrom?: string;
  validUntil?: string;
  supersededBy?: string;
  sourceSession?: string;
  sourceAuthor?: string;
  origin?: string;
  score?: number;
  createdAt?: string;
  updatedAt?: string;
}

export type MemoryEmbedProvider = 'local' | 'custom';

export interface LocalEmbedModelInfo {
  id: string;
  name: string;
  filename: string;
  sizeBytes: number;
  dims: number;
  contextLen: number;
  recommended?: boolean;
  installed: boolean;
  active?: boolean;
}

export interface LocalEmbedInstallState {
  active: boolean;
  modelId?: string;
  stage?: 'runtime' | 'extracting' | 'model' | 'verifying' | 'indexing' | 'error' | string;
  bytesDone?: number;
  bytesTotal?: number;
  error?: string;
}

export interface LocalEmbedStatus {
  supported: boolean;
  platform?: string;
  runtimeTag?: string;
  runtimeInstalled: boolean;
  runtimeBytes?: number;
  running: boolean;
  runningModel?: string;
  idleTimeoutSec: number;
  install?: LocalEmbedInstallState;
  models: LocalEmbedModelInfo[];
}

export interface LocalEmbedStatusEvent {
  seq: number;
  status: LocalEmbedStatus;
}

export interface MeshEmbedPeerInfo {
  peerId: string;
  name: string;
  isLocal?: boolean;
  warm?: boolean;
  models?: string[];
}

export interface MemorySemanticStatus {
  enabled?: boolean;
  provider?: MemoryEmbedProvider | string;
  modelReady?: boolean;
  indexReady?: boolean;
  active?: boolean;
  model?: string;
  embeddedChunks?: number;
  totalChunks?: number;
  error?: string;
  local?: LocalEmbedStatus;
  routePeerId?: string;
  routePeerName?: string;
  routeIsLocal?: boolean;
  meshPeers?: MeshEmbedPeerInfo[];
}

export interface MemoryResponse {
  backend?: string;
  installed?: boolean;
  available?: boolean;
  error?: string;
  magpie?: MemoryMagpieInfo;
  semantic?: MemorySemanticStatus;
  counts?: MemoryCounts;
  items?: MemoryItem[];
}

export interface MemoryDreamConfig {
  enabled?: boolean;
  dailyAt?: string;
  model?: string;
  minNewMessages?: number;
}

export interface MemoryEmbeddingConfig {
  enabled?: boolean;
  provider?: MemoryEmbedProvider | string;
  localModel?: string;
  idleTimeoutSec?: number;
  mirrorUrl?: string;
  baseUrl?: string;
  apiKey?: string;
  hasApiKey?: boolean;
  clearApiKey?: boolean;
  model?: string;
}

export interface MemoryConfig {
  enabled?: boolean;
  coexistence?: 'auto' | 'isolated' | string;
  snapshotMaxChars?: number;
  disableClaudeAutoMemory?: boolean;
  dream?: MemoryDreamConfig;
  embedding?: MemoryEmbeddingConfig;
}

export interface MemoryIndexDoc {
  ok?: boolean;
  path?: string;
  content: string;
  lines: number;
  maxLines: number;
}

export interface MemoryDreamEntry {
  botId?: string;
  date: string;
  path?: string;
  summary?: string;
  updatedAt?: string;
}

export interface MemoryStatus {
  backend?: string;
  config?: MemoryConfig;
  docCount?: number;
  chunkCount?: number;
  counts?: MemoryCounts;
  semantic?: MemorySemanticStatus;
  localEmbed?: LocalEmbedStatus;
  magpie?: MemoryMagpieInfo;
  recentDreams?: MemoryDreamEntry[];
}

export interface MemorySaveResponse {
  ok?: boolean;
  id?: string;
  item?: MemoryItem;
  similarExisting?: MemoryItem[];
}

export interface MemoryPatchResponse {
  ok?: boolean;
  item?: MemoryItem;
}

export interface MemoryDreamResponse {
  ok?: boolean;
  results?: unknown;
}

export interface MemoryReindexResponse {
  ok?: boolean;
  docsIndexed?: number;
  chunksIndexed?: number;
}

export interface MemoryImportResponse {
  ok?: boolean;
  imported?: number;
  skipped?: number;
}

export interface RoutineRun {
  id?: string;
  botId?: string;
  routineId?: string;
  routineName?: string;
  status: 'ok' | 'silent' | 'error' | string;
  trigger?: string;
  harness?: string;
  model?: string;
  durationMs: number;
  costUsd?: number;
  output?: string;
  error?: string;
  startedAt?: string;
  finishedAt: string;
}

export interface RoutineWatchState {
  botId?: string;
  routineId?: string;
  lastHash?: string;
  lastExitCode?: number;
  lastCheckedAt?: string;
  lastTriggeredAt?: string;
}

export interface RoutineItem {
  id: string;
  botId?: string;
  botName?: string;
  name: string;
  everyMinutes?: number;
  dailyAt?: string;
  cron?: string;
  runAt?: string;
  timezone?: string;
  webhookTrigger?: boolean;
  webhookPath?: string;
  webhookSecretSet?: boolean;
  webhookUrl?: string;
  watchCommand?: string;
  watchTimeoutSec?: number;
  prompt: string;
  harness?: string;
  model?: string;
  permissionMode?: string;
  onError?: 'notify' | 'triage' | 'auto_heal' | string;
  mainDelivery: 'receipt' | 'notify' | 'none' | string;
  enabled: boolean;
  running?: boolean;
  nextRunAt?: string;
  lastRun?: RoutineRun;
  watchState?: RoutineWatchState;
  hasActiveError?: boolean;
  errorAcked?: boolean;
  errorAckedAt?: string;
}

export interface ScreenState {
  target: string;
  owner: 'idle' | 'human' | string;
  ownerClientId?: string;
  ownerClientName?: string;
  botId?: string;
  botName?: string;
  taskId?: string;
  originHostId?: string;
  since?: string;
}

export interface TakeoverRequest {
  id: string;
  target: string;
  botId: string;
  botName?: string;
  taskId?: string;
  deviceId?: string;
  reason: string;
  app?: string;
  createdAt?: string;
}

export interface DesktopTarget {
  id: string;
  canonicalId?: string;
  name: string;
  local?: boolean;
  isSelf?: boolean;
  selfControl?: boolean;
  hostId?: string;
  slot?: string;
  supported?: boolean;
  virtual?: boolean;
  virtualSupported?: boolean;
  allowPeerView?: boolean;
  allowPeerControl?: boolean;
  protocolVersion?: number;
  outdated?: boolean;
  powerState?: 'running' | 'frozen' | 'stopped' | string;
  installable?: boolean;
  screen?: ScreenState;
}

export interface ActiveDesktopTarget {
  target: string;
  name?: string;
  temporary: boolean;
  expiresAt?: string;
}

export interface DesktopWindow {
  id: string;
  app?: string;
  title?: string;
}

export interface DesktopHostStatus {
  supported?: boolean;
  screenRecording?: string;
  accessibility?: string;
  logicalX?: number;
  logicalY?: number;
  logicalWidth?: number;
  logicalHeight?: number;
  virtual?: boolean;
  powerState?: 'running' | 'frozen' | 'stopped' | string;
  keepAwake?: boolean;
  installable?: boolean;
  missingDeps?: string[];
  installCommand?: string;
  displayServer?: string;
}

export interface DesktopFrame {
  jpegBase64: string;
  imageWidth: number;
  imageHeight: number;
  logicalX?: number;
  logicalY?: number;
  logicalWidth?: number;
  logicalHeight?: number;
}

export interface DesktopPermissionItem {
  id: string;
  name: string;
  description: string;
  status: 'granted' | 'denied' | 'not_determined' | 'unsupported' | string;
  canPrompt?: boolean;
  canOpenSettings?: boolean;
  needsRestart?: boolean;
}

export interface DesktopPermissionsResponse {
  target?: string;
  platform: string;
  items: DesktopPermissionItem[];
  needsRestart?: boolean;
  translocated?: boolean;
  bundlePath?: string;
}

export interface DesktopPermissionRequestResponse {
  ok: boolean;
  prompted?: boolean;
  openedSettings?: boolean;
  reset?: boolean;
  needsRestart?: boolean;
  item: DesktopPermissionItem;
  items: DesktopPermissionItem[];
}

export interface ConfirmOptions {
  title: string;
  text: string;
  okText?: string;
  okClass?: 'bad' | 'go' | '';
  onOk: () => Promise<void> | void;
  altText?: string;
  altClass?: 'bad' | 'go' | '';
  onAlt?: () => Promise<void> | void;
}

export interface SettingsDraft {
  defaultHarness: string;
  defaultPermissionMode: PermissionMode;
  defaultModel: string;
  defaultModels: Record<string, string>;
  sharedUserMd: string;
  bots: Record<string, { harness: string; model: string }>;
}

export interface QuestionOption {
  value: string;
  label: string;
  description?: string;
}

export interface QuestionField {
  key: string;
  title?: string;
  description?: string;
  type: 'string' | 'multiselect' | 'boolean' | 'number' | 'integer' | string;
  required?: boolean;
  placeholder?: string;
  default?: unknown;
  options?: QuestionOption[];
  custom?: boolean;
}

export interface PendingQuestion {
  id: string;
  botId: string;
  botName?: string;
  taskId?: string;
  taskAlias?: string;
  taskTitle?: string;
  rippleId?: string;
  deviceId?: string;
  title?: string;
  fields: QuestionField[];
  createdAt: string;
}

export interface SecretFieldSpec {
  name: string;
  label: string;
  kind?: 'username' | 'email' | 'password' | 'otp' | 'token' | 'text' | string;
  secret: boolean;
  placeholder?: string;
  required: boolean;
}

export interface SecretProviderMatch {
  provider: string;
  itemId: string;
  title: string;
  username?: string;
  vault?: string;
}

export interface PendingSecretRequest {
  id: string;
  botId: string;
  botName?: string;
  taskId?: string;
  taskAlias?: string;
  taskTitle?: string;
  rippleId?: string;
  nodeId?: string;
  nodeName?: string;
  label: string;
  reason?: string;
  preset?: 'website_login' | 'terminal_secret' | 'otp' | 'api_token' | string;
  delivery: 'file' | 'secretRef' | string;
  url?: string;
  host?: string;
  placeholder?: string;
  multiline?: boolean;
  fields?: SecretFieldSpec[];
  canTakeover?: boolean;
  defaultSaveToVault?: boolean;
  providerMatches?: SecretProviderMatch[];
  ttlSec?: number;
  timeoutSec?: number;
  expiresAt?: string;
  createdAt: string;
}

export interface SecretRespondPayload {
  action: 'submit' | 'decline' | 'takeover' | 'provider';
  value?: string;
  values?: Record<string, string>;
  provider?: string;
  itemId?: string;
  saveToVault?: boolean;
  note?: string;
}

export type BotTaskKind = 'worker' | 'routine' | 'desktop';
export type BotTaskStatus =
  | 'queued'
  | 'running'
  | 'waiting'
  | 'paused_quota'
  | 'waiting_approval'
  | 'waiting_question'
  | 'waiting_secret'
  | 'waiting_takeover'
  | 'completed'
  | 'failed'
  | 'cancelled';
export type BotTaskDelivery = 'wake' | 'receipt' | 'silent';

export type TaskPlacementMode =
  | 'local_same_peer'
  | 'remote_same_peer'
  | 'split_git_sync'
  | 'split_remote_shell'
  | 'split_remote_tools';

export interface TaskPlacementView {
  mode: TaskPlacementMode | string;
  agentHostId?: string;
  agentHostName?: string;
  targetDeviceId?: string;
  targetDeviceName?: string;
  reason?: string;
}

export interface BotTask {
  id: string;
  botId: string;
  kind: BotTaskKind | string;
  title?: string;
  prompt: string;
  status: BotTaskStatus | string;
  deviceId: string;
  placement?: TaskPlacementView;
  harness?: string;
  model?: string;
  permissionMode?: PermissionMode | string;
  workdir?: string;
  workspaceId?: string;
  isolation?: 'current' | 'worktree' | 'temp_dir' | string;
  branch?: string;
  worktreeBranch?: string;
  worktreePath?: string;
  checkpointRef?: string;
  baseRef?: string;
  rippleId?: string;
  alias?: string;
  role?: 'worker' | 'verifier' | 'reviewer' | string;
  groupName?: string;
  lastReadSeq?: number;
  forkedFrom?: string;
  delivery: BotTaskDelivery | string;
  dependsOn?: string[];
  parentTaskId?: string;
  routineId?: string;
  routineName?: string;
  trigger?: string;
  slotKey?: string;
  runtimeSessionId?: string;
  output?: string;
  liveText?: string;
  error?: string;
  tools?: string[];
  durationMs?: number;
  costUsd?: number;
  inputTokens?: number;
  outputTokens?: number;
  createdAt: string;
  startedAt?: string;
  finishedAt?: string;
  injectedAt?: string;
  supportsSteer?: boolean;
  queued?: number;
  queueHeld?: boolean;
  queuedItems?: QueuedItem[];
}

export type BotTaskEventType =
  | 'status'
  | 'chunk'
  | 'tool_use'
  | 'message'
  | 'approval'
  | 'question'
  | 'takeover'
  | 'placement'
  | 'error';

export interface BotTaskEvent {
  seq: number;
  taskId: string;
  botId: string;
  eventType: BotTaskEventType | string;
  payload?: Record<string, unknown> | string;
  createdAt: string;
}

export interface SpawnTaskRequest {
  kind?: BotTaskKind | string;
  title?: string;
  prompt: string;
  deviceId?: string;
  harness?: string;
  model?: string;
  permissionMode?: PermissionMode | string;
  workdir?: string;
  delivery?: BotTaskDelivery | string;
  dependsOn?: string[];
  parentTaskId?: string;
  projectId?: string;
  fromRef?: string;
}

export interface TaskDiffFile {
  path: string;
  status?: string;
  additions?: number;
  deletions?: number;
  binary?: boolean;
}

export interface TaskLandResult {
  taskId: string;
  landed: boolean;
  clean?: boolean;
  branch?: string;
  targetBranch?: string;
  commitSha?: string;
  appliedFiles?: string[];
  conflicts?: string[];
  removedWorktree?: boolean;
  error?: string;
}

export type RippleStatus = 'active' | 'paused' | 'completed' | 'cancelled';
export type RipplePostKind = 'brief' | 'update' | 'question' | 'review' | 'decision' | 'system';
export type RippleAuthorKind = 'coordinator' | 'worker' | 'user' | 'system';

export interface RipplePost {
  seq: number;
  rippleId: string;
  botId: string;
  authorKind: RippleAuthorKind | string;
  authorId?: string;
  authorAlias: string;
  mentions?: string[];
  kind: RipplePostKind | string;
  body: string;
  attachments?: Record<string, unknown>;
  hop?: number;
  createdAt: string;
}

export interface Ripple {
  id: string;
  botId: string;
  title: string;
  goal: string;
  status: RippleStatus | string;
  workdir?: string;
  repoRoot?: string;
  targetBranch?: string;
  targetWorktreePath?: string;
  setupCmd?: string;
  coordinatorReadSeq?: number;
  maxTurns: number;
  totalTurns: number;
  totalCostUsd: number;
  stallTimeoutSec?: number;
  createdAt: string;
  updatedAt: string;
  finishedAt?: string;
  postCount?: number;
  activeCount?: number;
  waitingCount?: number;
  pausedCount?: number;
  retiredCount?: number;
  latestPost?: RipplePost;
  members?: BotTask[];
}

export interface TaskDiffResult {
  taskId: string;
  branch?: string;
  worktreePath?: string;
  checkpointRef?: string;
  files: TaskDiffFile[];
  patch: string;
  truncated?: boolean;
}

export interface TaskRollbackResult {
  taskId: string;
  rolledBack: boolean;
  removedWorktree?: boolean;
  branch?: string;
  worktreePath?: string;
}

export interface WorkspaceFileEntry {
  name: string;
  path: string;
  isDir: boolean;
  isSymlink?: boolean;
  isShared?: boolean;
  size: number;
  modTime: string;
  mimeType?: string;
}

export interface WorkspaceListResult {
  botId: string;
  path: string;
  parent: string;
  entries: WorkspaceFileEntry[];
  truncated?: boolean;
}

export interface WorkspaceFileContent {
  botId: string;
  path: string;
  name: string;
  size: number;
  modTime: string;
  mimeType: string;
  kind: 'text' | 'markdown' | 'image' | 'binary';
  content?: string;
  truncated?: boolean;
}

export type StageKind =
  | 'new'
  | 'files'
  | 'file'
  | 'desktop'
  | 'desktop_grid'
  | 'task'
  | 'ripple'
  | 'terminal'
  | 'browser'
  | 'artifact'
  | 'mcp-app'
  | string;

export interface DesktopMachineVirtualScreen {
  id: string;
  canonicalId?: string;
  slot?: string;
  name: string;
  powerState?: string;
  boundBotIds?: string[];
  screen?: ScreenState;
}

export interface DesktopMachine {
  machineId: string;
  kind: 'host' | 'node' | string;
  hostId?: string;
  nodeId?: string;
  priority?: number;
  roleState?: string;
  name: string;
  os?: string;
  arch?: string;
  online: boolean;
  powerState?: string;
  capabilities?: string[];
  primaryTargetId: string;
  canonicalId?: string;
  selfControl?: boolean;
  boundBotIds?: string[];
  screen?: ScreenState;
  virtualScreens?: DesktopMachineVirtualScreen[];
}

export interface ClusterBotBadge {
  id: string;
  name: string;
  avatar?: string;
  color?: string;
  task?: string;
}

export interface ClusterHostView {
  hostId: string;
  name: string;
  os?: string;
  arch?: string;
  version?: string;
  commit?: string;
  installKind?: string;
  minPeerVersion?: string;
  updateState?: string;
  selfBundleSupported?: boolean;
  compatStatus?: string;
  compatReason?: string;
  requiredVersion?: string;
  priority: number;
  rank: number;
  isSelf: boolean;
  roleState: string;
  online: boolean;
  lastSyncAt?: string;
  allowPeerView: boolean;
  allowPeerControl: boolean;
  allowPeerIntranet?: boolean;
  priorityTier?: PriorityTier | string;
  priorityWeight?: number;
  activeBots?: ClusterBotBadge[];
}

export interface ClusterNodeView {
  id: string;
  name: string;
  os?: string;
  arch?: string;
  version?: string;
  installKind?: string;
  selfUpdateSupported?: boolean;
  updateState?: string;
  compatStatus?: string;
  compatReason?: string;
  requiredVersion?: string;
  online: boolean;
  priorityTier?: PriorityTier | string;
  priorityWeight?: number;
  activeTaskCount?: number;
  onBattery?: boolean;
  rttMs?: number;
  permissions?: string[];
  workspaces?: NodeWorkspace[];
  maxPermissionMode?: string;
  activeBots?: ClusterBotBadge[];
}

export interface ClusterMobileView {
  deviceId: string;
  name: string;
  platform: string;
  connectedHost?: string;
  lastSeenAt?: string;
}

export interface SyncConflictDetail {
  conflictId: string;
  path: string;
  localHost?: string;
  remoteHost?: string;
  winnerSha?: string;
  conflictSha?: string;
  conflictPath: string;
  status: 'unresolved' | 'resolved' | string;
  resolution?: string;
  createdAt: string;
  resolvedAt?: string;
  localPreview?: string;
  conflictPreview?: string;
  localSize?: number;
  conflictSize?: number;
  localMtime?: string;
  conflictMtime?: string;
}

export type MeshScheduleMode = 'auto' | 'on_demand' | 'client_only';

export interface MeshPeerView {
  id: string;
  name: string;
  isSelf: boolean;
  isClientDevice?: boolean;
  online: boolean;
  os?: string;
  arch?: string;
  version?: string;
  commit?: string;
  installKind?: string;
  minPeerVersion?: string;
  updateState?: string;
  selfBundleSupported?: boolean;
  compatStatus?: string;
  compatReason?: string;
  requiredVersion?: string;
  scheduleMode: MeshScheduleMode | string;
  scheduleRank: number;
  priorityTier?: PriorityTier | string;
  priorityWeight?: number;
  onBattery?: boolean;
  activeTaskCount?: number;
  rttMs?: number;
  allowPeerView: boolean;
  allowPeerControl: boolean;
  allowPeerIntranet?: boolean;
  desktopTarget?: string;
  sourceKind?: 'host' | 'node' | 'mesh' | string;
  canRemove?: boolean;
  workspaces?: NodeWorkspace[];
  harnesses?: string[];
  embeddingModels?: string[];
  embeddingWarm?: boolean;
  permissions?: string[];
  maxPermissionMode?: string;
  activeBots?: ClusterBotBadge[];
  lastSyncAt?: string;
}

export interface ClusterStatus {
  selfHostId: string;
  activeHostId: string;
  roleState: string;
  version?: string;
  minPeerVersion?: string;
  minNodeVersion?: string;
  minClientVersion?: string;
  offline?: boolean;
  hosts: ClusterHostView[];
  nodes: ClusterNodeView[];
  peers?: MeshPeerView[];
  deviceOrder?: string[];
  onDemandDevices?: string[];
  deviceOrderUpdatedAt?: string;
  mobileClients: ClusterMobileView[];
  conflicts: SyncConflictDetail[];
  mesh?: MeshStatus;
  lastMergeSummary?: string;
  lastMergedAt?: string;
}

export interface ClusterManifestHost {
  hostId: string;
  name: string;
  os?: string;
  arch?: string;
  priority: number;
  url?: string;
  addresses?: string[];
  pubKey?: string;
}

export interface ClusterManifest {
  clusterId: string;
  epoch: number;
  prevHash?: string;
  rootPubKey?: string;
  updatedAt: string;
  hosts: ClusterManifestHost[];
  revokedHostIds?: string[];
  signature?: string;
}

export type BotMergeClassification =
  | 'add_from_remote'
  | 'keep_local_only'
  | 'identical'
  | 'collision';

export type BotMergeStrategy =
  | 'keep_remote'
  | 'rename_local'
  | 'merge'
  | 'keep_local';

export interface BotMergeItem {
  botId: string;
  classification: BotMergeClassification | string;
  localName?: string;
  remoteName?: string;
  localDescription?: string;
  remoteDescription?: string;
  localScheduleCount?: number;
  remoteScheduleCount?: number;
  remoteUpdatedAt?: string;
  suggestedRenameId?: string;
  defaultStrategy?: BotMergeStrategy | string;
  strategyOptions?: Array<BotMergeStrategy | string>;
  diffFields?: string[];
}

export type ProjectMergeClassification =
  | 'add_from_remote'
  | 'keep_local_only'
  | 'identical'
  | 'update_from_remote'
  | 'id_collision_different_repo'
  | 'same_repo_different_id';

export type ProjectMergeStrategy =
  | 'keep_local'
  | 'rename_local'
  | 'rename_remote'
  | 'unify_remote_id'
  | 'unify_local_id'
  | 'skip';

export interface ProjectMergeItem {
  projectId: string;
  localProjectId?: string;
  remoteProjectId?: string;
  classification: ProjectMergeClassification | string;
  localName?: string;
  remoteName?: string;
  localRootCommit?: string;
  remoteRootCommit?: string;
  suggestion?: string;
  suggestedRenameId?: string;
  defaultStrategy?: ProjectMergeStrategy | string;
  strategyOptions?: Array<ProjectMergeStrategy | string>;
}

export interface JoinMergeSummary {
  botsAddFromRemote: number;
  botsKeepLocalOnly: number;
  botsIdentical: number;
  botsCollision: number;
  projectsAddFromRemote: number;
  projectsKeepLocalOnly: number;
  projectsIdentical: number;
  projectsUpdateFromRemote: number;
  projectsIdCollisionDifferentRepo: number;
  projectsSameRepoDifferentId: number;
  requiresResolution: boolean;
}

export interface JoinMergePlan {
  localHostId: string;
  remoteHostId?: string;
  generatedAt: string;
  bots: BotMergeItem[];
  projects: ProjectMergeItem[];
  summary: JoinMergeSummary;
}

export interface JoinResolutionChoice {
  strategy: string;
  newId?: string;
}

export interface ClusterJoinPreviewRequest {
  peerUrl: string;
  peerToken?: string;
  peerId?: string;
  peerLabel?: string;
}

export interface ClusterJoinPreviewResponse {
  ok: boolean;
  dryRun: boolean;
  remoteHostId: string;
  remoteVersion?: string;
  remoteMinPeerVersion?: string;
  compatStatus?: string;
  compatReason?: string;
  requiredVersion?: string;
  plan: JoinMergePlan;
  remoteManifest: ClusterManifest | null;
}

export interface ClusterJoinRequest {
  peerUrl: string;
  peerToken?: string;
  peerId?: string;
  peerLabel?: string;
  priority?: number;
  botResolutions?: Record<string, JoinResolutionChoice | string>;
  projectResolutions?: Record<string, JoinResolutionChoice | string>;
}

export interface SyncSummary {
  direction: string;
  peerUrl?: string;
  portableBots: number;
  configChanged: boolean;
  filesChecked: number;
  filesSynced: number;
  messagesSynced: number;
  sessionsSynced?: number;
  routineRunsSynced: number;
  conflicts?: string[];
  completedAt: string;
}

export interface ClusterProjectCollision {
  projectId: string;
  localRootCommit?: string;
  remoteRootCommit?: string;
  reason?: string;
}

export interface ClusterJoinAppliedSummary {
  changed: boolean;
  added?: string[];
  updated?: string[];
  deleted?: string[];
  skippedBots?: string[];
  projectCollisions?: ClusterProjectCollision[];
}

export interface ClusterJoinPeerInfo {
  id?: string;
  label?: string;
  url: string;
  priority?: number;
}

export interface ClusterJoinResponse {
  ok: boolean;
  peer: ClusterJoinPeerInfo;
  plan: JoinMergePlan;
  applied: ClusterJoinAppliedSummary;
  pull: SyncSummary;
  push: SyncSummary;
  manifest: ClusterManifest;
}

export interface StageRef {
  id?: string;
  kind: StageKind;
  title?: string;
  subtitle?: string;
  path?: string;
  url?: string;
  resourceUri?: string;
  target?: string;
  taskId?: string;
  rippleId?: string;
  terminalId?: string;
  closable?: boolean;
  payload?: Record<string, unknown>;
  createdAt?: string;
}

export interface StageTab {
  id: string;
  kind: StageKind;
  title: string;
  subtitle?: string;
  botId?: string;
  path?: string;
  url?: string;
  resourceUri?: string;
  target?: string;
  taskId?: string;
  rippleId?: string;
  terminalId?: string;
  closable?: boolean;
}

export interface StageOpenEvent {
  id?: string;
  kind: StageKind;
  title?: string;
  subtitle?: string;
  botId?: string;
  path?: string;
  url?: string;
  resourceUri?: string;
  target?: string;
  taskId?: string;
  rippleId?: string;
  terminalId?: string;
  closable?: boolean;
  autoOpen?: boolean;
  createdAt?: string;
}

export interface TerminalSession {
  id: string;
  botId: string;
  taskId?: string;
  title: string;
  target: string;
  targetName?: string;
  cwd: string;
  shell: string;
  status: 'running' | 'exited' | string;
  exitCode?: number;
  cols: number;
  rows: number;
  createdAt: string;
  lastActivityAt: string;
}

export interface TerminalTarget {
  id: string;
  name: string;
  local?: boolean;
  hostId?: string;
  os?: string;
  arch?: string;
  online: boolean;
  kind?: 'local' | 'peer' | 'node' | string;
}

export interface HandbackTerminalResponse {
  terminalId: string;
  botId: string;
  taskId?: string;
  lineCount: number;
  truncated?: boolean;
  wokeBot: boolean;
}

export type ProjectRelayMode = 'hub_mirror' | 'external';
export type ProjectAutoFastForward = 'off' | 'non_current' | 'clean_current';
export type ProjectSyncDirection = 'both' | 'push' | 'fetch';
export type ProjectBranchSyncStatus =
  | 'synced'
  | 'ahead'
  | 'behind'
  | 'diverged'
  | 'busy'
  | 'offline'
  | 'error'
  | 'deferred';

export interface ProjectRelay {
  mode?: ProjectRelayMode | string;
  url?: string;
  refNamespace?: string;
  credEnvVar?: string;
}

export interface ProjectUpstream {
  url: string;
  mirrorFetch?: boolean | null;
  intervalSec?: number;
  credEnvVar?: string;
}

export interface ProjectSyncPolicy {
  autoPush?: boolean | null;
  autoFetch?: boolean | null;
  intervalSec?: number;
  shadowWip?: boolean;
  autoFastForward?: ProjectAutoFastForward | string;
}

export interface ProjectConfig {
  id: string;
  name?: string;
  description?: string;
  defaultBranch?: string;
  rootCommit?: string;
  canonicalOrigin?: string;
  relay?: ProjectRelay;
  upstream?: ProjectUpstream | null;
  sync?: ProjectSyncPolicy;
  createdAt?: string;
  updatedAt?: string;
}

export interface ProjectMount {
  nodeId: string;
  nodeName?: string;
  online: boolean;
  workspaceId?: string;
  path: string;
  currentBranch?: string;
  dirty?: boolean;
  syncEnabled?: boolean;
  lastSyncAt?: string;
  lastError?: string;
}

export interface ProjectBranchRef {
  name: string;
  fullRef: string;
  sha: string;
  shortSha: string;
  author?: string;
  subject?: string;
  committedAt?: string;
}

export interface ProjectNodeStatus {
  nodeId: string;
  branches: ProjectBranchRef[];
  tags?: ProjectBranchRef[];
  wipRefs?: ProjectBranchRef[];
  updatedAt?: string;
}

export interface ProjectUpstreamMirrorState {
  url?: string;
  defaultBranch?: string;
  branches: ProjectBranchRef[];
  tags?: ProjectBranchRef[];
  updatedAt?: string;
}

export interface ProjectBranchNodeComparison {
  nodeId: string;
  fullRef: string;
  sha: string;
  shortSha: string;
  ahead: number;
  behind: number;
  status: ProjectBranchSyncStatus | string;
  committedAt?: string;
}

export interface ProjectBranchComparison {
  branch: string;
  baselineRef: string;
  baselineName: string;
  baselineSha: string;
  diverged: boolean;
  nodes: ProjectBranchNodeComparison[];
}

export interface ProjectStatus {
  projectId: string;
  exists: boolean;
  defaultBranch?: string;
  rootCommit?: string;
  updatedAt?: string;
  upstream?: ProjectUpstreamMirrorState | null;
  nodes: ProjectNodeStatus[];
  comparisons?: ProjectBranchComparison[];
}

export interface ProjectSummary {
  config: ProjectConfig;
  mounts?: ProjectMount[];
  mirror?: ProjectStatus | null;
}

export interface ProjectInitialMountRequest {
  nodeId: string;
  workspaceId?: string;
  path?: string;
}

export interface CreateProjectRequest {
  id: string;
  name?: string;
  description?: string;
  defaultBranch?: string;
  relay?: ProjectRelay;
  upstream?: ProjectUpstream | null;
  sync?: ProjectSyncPolicy;
  initialMount?: ProjectInitialMountRequest | null;
}

export interface UpdateProjectRequest {
  name?: string;
  description?: string;
  defaultBranch?: string;
  relay?: ProjectRelay;
  upstream?: ProjectUpstream | null;
  clearUpstream?: boolean;
  sync?: ProjectSyncPolicy;
}

export interface AttachProjectRequest {
  nodeId: string;
  workspaceId?: string;
  path?: string;
  syncEnabled?: boolean;
  autoFastForward?: ProjectAutoFastForward | string;
  shadowWip?: boolean | null;
}

export interface CheckoutProjectRequest {
  nodeId: string;
  targetDir: string;
  workspaceName?: string;
  fromRef?: string;
  branch?: string;
  allowUpstream?: boolean;
  registerWorkspace?: boolean;
}

export interface ProjectCheckoutResult {
  targetDir: string;
  clonedFrom: 'upstream' | 'relay' | string;
  originUrl?: string;
  relayUrl?: string;
  currentBranch?: string;
  headSha?: string;
  rootCommit?: string;
  workspaceId?: string;
}

export interface SyncProjectRequest {
  nodeIds?: string[];
  direction?: ProjectSyncDirection;
  fetchUpstream?: boolean;
  autoFastForward?: ProjectAutoFastForward | string;
}

export interface ProjectUpstreamFetchResult {
  projectId: string;
  upstreamUrl: string;
  defaultBranch?: string;
  rootCommit?: string;
  branchCount: number;
  tagCount: number;
  changed: boolean;
  updatedAt: string;
}

export interface ProjectFastForwardAction {
  branch: string;
  fromSha: string;
  toSha: string;
  source: string;
}

export interface ProjectPushResult {
  pushed: boolean;
  deferred?: boolean;
  busyOp?: string;
  refsDigest?: string;
  pushedRefs?: string[];
  wipRef?: string;
  wipSkippedSensitive?: number;
  rootCommit?: string;
}

export interface ProjectFetchResult {
  fetched: boolean;
  deferred?: boolean;
  busyOp?: string;
  updatedRefs?: string[];
  fastForwarded?: ProjectFastForwardAction[];
  skippedFf?: string[];
}

export interface ProjectNodeSyncResult {
  nodeId: string;
  ok: boolean;
  push?: ProjectPushResult | null;
  fetch?: ProjectFetchResult | null;
  error?: string;
  errorCode?: string;
}

export interface ProjectSyncResponse {
  projectId: string;
  upstream?: ProjectUpstreamFetchResult | null;
  nodes?: ProjectNodeSyncResult[];
}

export interface ProjectLogEntry {
  sha: string;
  shortSha: string;
  author: string;
  email: string;
  date: string;
  subject: string;
}

export interface ProjectLogResponse {
  projectId: string;
  ref: string;
  commits: ProjectLogEntry[];
}

export interface ProjectDiffFile {
  path: string;
  status?: string;
  additions?: number;
  deletions?: number;
}

export interface ProjectDiffResult {
  projectId: string;
  fromRef: string;
  toRef: string;
  files: ProjectDiffFile[];
  patch: string;
  truncated?: boolean;
}

export type VaultKind = 'system_key' | 'ssh_key' | 'website_login';
export type VaultSubkind = 'os_password' | 'api_env';

export interface VaultItemSummary {
  id: string;
  kind: VaultKind;
  subkind?: VaultSubkind | string;
  title: string;
  subtitle?: string;
  url?: string;
  hosts?: string[];
  username?: string;
  envKeys?: string[];
  sshPublicKey?: string;
  sshFingerprint?: string;
  sshAlgorithm?: string;
  sshHost?: string;
  sshPort?: number;
  targetNodeId?: string;
  tags?: string[];
  autoApprove: boolean;
  allowedBots?: string[];
  hasTotp: boolean;
  hasNote: boolean;
  keyId: string;
  pqProtected: boolean;
  originHost?: string;
  originPeerId?: string;
  lastUsedAt?: string;
  lastUsedBy?: string;
  usageCount: number;
  createdAt: string;
  updatedAt: string;
}

export interface VaultSecretPayload {
  password?: string;
  env?: Record<string, string>;
  privateKey?: string;
  passphrase?: string;
  totpSecret?: string;
  customFields?: Record<string, string>;
  note?: string;
}

export interface VaultRevealedItem {
  item: VaultItemSummary;
  secret: VaultSecretPayload;
  totpCode?: string;
  totpRemainingSec?: number;
}

export interface VaultAuditEntry {
  id: number;
  itemId: string;
  itemTitle: string;
  actorKind: string;
  actorId: string;
  callerCwd?: string;
  action: string;
  createdAt: string;
}

export interface VaultStatus {
  unlocked: boolean;
  suite: string;
  activeKeyId: string;
  keyCount: number;
  kemPublicFingerprint: string;
  totalItems: number;
  systemKeyCount: number;
  sshKeyCount: number;
  websiteLoginCount: number;
  externalAgentEnabled: boolean;
  externalAgentTokenPath?: string;
  sshAgentSockEnabled: boolean;
  sshAgentSockPath?: string;
  recentAudit?: VaultAuditEntry[];
}

export interface VaultUpsertInput {
  id?: string;
  kind: VaultKind;
  subkind?: VaultSubkind | string;
  title: string;
  url?: string;
  hosts?: string[];
  username?: string;
  password?: string;
  env?: Record<string, string>;
  generateSsh?: boolean;
  privateKey?: string;
  passphrase?: string;
  sshHost?: string;
  sshPort?: number;
  totpSecret?: string;
  note?: string;
  targetNodeId?: string;
  tags?: string[];
  autoApprove?: boolean;
  allowedBots?: string[];
}

export interface VaultImportPreviewItem {
  title: string;
  kind: string;
  subkind?: string;
  subtitle?: string;
  envKeys?: string[];
  conflict: boolean;
  existingId?: string;
}

export interface VaultImportResult {
  detectedFormat: string;
  dryRun: boolean;
  total: number;
  added: number;
  updated: number;
  skipped: number;
  conflicts: number;
  availableKeys?: string[];
  preview: VaultImportPreviewItem[];
}

export interface VaultExportResult {
  filename: string;
  mimeType: string;
  format: string;
  mode?: string;
  count: number;
  content: string;
}

export interface VaultInstallAgentResult {
  skillPath: string;
  tokenPath: string;
  mcpCommand: string;
  mcpConfigJson: string;
}
