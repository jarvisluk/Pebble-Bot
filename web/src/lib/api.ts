import type {
  AttachProjectRequest,
  BotStatus,
  BotTask,
  BotTaskEvent,
  BotUpdate,
  CacheProbeJob,
  CacheWindowsResponse,
  ChatMessage,
  CheckoutProjectRequest,
  ClusterJoinPreviewRequest,
  ClusterJoinPreviewResponse,
  ClusterJoinRequest,
  ClusterJoinResponse,
  ContextStatsSummary,
  CreateBotRequest,
  CreateProjectRequest,
  MentionCandidate,
  MeshStatus,
  MessageMedia,
  NodeInfo,
  PriorityTier,
  ProjectCheckoutResult,
  ProjectDiffResult,
  ProjectLogResponse,
  ProjectStatus,
  ProjectSummary,
  ProjectSyncResponse,
  Ripple,
  RipplePost,
  RoutineItem,
  SettingsData,
  SlashCommandItem,
  SpawnTaskRequest,
  SyncProjectRequest,
  TaskDiffResult,
  TaskLandResult,
  TaskRollbackResult,
  TerminalSession,
  HandbackTerminalResponse,
  UpdateProjectRequest,
  UpdateStatus,
  WorkspaceFileContent,
  WorkspaceListResult,
} from '../types';

export const CLIENT_PROTOCOL = 2;

const CONTROL_CHARS_RE = /[\u0000-\u001f\u007f]/;

export function safeHttpsUrl(raw?: string | null): string {
  const s = (raw ?? '').trim();
  if (!s || CONTROL_CHARS_RE.test(s) || !/^https:\/\//i.test(s)) return '';
  try {
    const u = new URL(s);
    if (u.protocol !== 'https:' || !u.hostname || u.username || u.password) {
      return '';
    }
    return u.toString();
  } catch {
    return '';
  }
}

export function withProtocolQuery(rawUrl: string, protocol: number = CLIENT_PROTOCOL): string {
  const hashIdx = rawUrl.indexOf('#');
  const base = hashIdx >= 0 ? rawUrl.slice(0, hashIdx) : rawUrl;
  const hash = hashIdx >= 0 ? rawUrl.slice(hashIdx) : '';
  const queryIdx = base.indexOf('?');
  const pathPart = queryIdx >= 0 ? base.slice(0, queryIdx) : base;
  const params = new URLSearchParams(queryIdx >= 0 ? base.slice(queryIdx + 1) : '');
  params.set('proto', String(protocol));
  return `${pathPart}?${params.toString()}${hash}`;
}

export interface APIErrorDetails {
  conflicts?: string[];
  files?: string[];
  branch?: string;
  payload?: unknown;
}

export class APIError extends Error {
  status: number;
  code?: string;
  requiredCapability?: string;
  minProtocol?: number;
  conflicts?: string[];
  files?: string[];
  branch?: string;
  payload?: unknown;

  constructor(
    message: string,
    status: number,
    code?: string,
    requiredCapability?: string,
    minProtocol?: number,
    details?: APIErrorDetails
  ) {
    super(message);
    this.name = 'APIError';
    this.status = status;
    this.code = code;
    this.requiredCapability = requiredCapability;
    this.minProtocol = minProtocol;
    this.conflicts = details?.conflicts;
    this.files = details?.files;
    this.branch = details?.branch;
    this.payload = details?.payload;
  }
}

function parseStringArray(value: unknown): string[] | undefined {
  if (!Array.isArray(value)) return undefined;
  return value.filter((item): item is string => typeof item === 'string');
}

function buildAPIError(status: number, data: unknown): APIError {
  const obj =
    data && typeof data === 'object' && !Array.isArray(data)
      ? (data as Record<string, unknown>)
      : null;
  const message =
    obj && typeof obj.error === 'string' && obj.error.trim()
      ? obj.error
      : `HTTP ${status}`;
  const code = obj && typeof obj.code === 'string' && obj.code ? obj.code : undefined;
  const requiredCapability =
    obj && typeof obj.requiredCapability === 'string' ? obj.requiredCapability : undefined;
  const minProtocol =
    obj && typeof obj.minProtocol === 'number' ? obj.minProtocol : undefined;
  const conflicts = obj ? parseStringArray(obj.conflicts) : undefined;
  const files = obj ? parseStringArray(obj.files) : undefined;
  const branch = obj && typeof obj.branch === 'string' && obj.branch ? obj.branch : undefined;
  return new APIError(message, status, code, requiredCapability, minProtocol, {
    conflicts,
    files,
    branch,
    payload: data,
  });
}

export function isLandConflictError(err: unknown): err is APIError {
  return (
    err instanceof APIError &&
    (err.code === 'land_conflict' ||
      (err.status === 409 && Array.isArray(err.conflicts) && err.conflicts.length > 0))
  );
}

export function isWorktreeUnlandedError(err: unknown): boolean {
  if (err instanceof APIError && err.code === 'worktree_unlanded_changes') {
    return true;
  }
  return err instanceof Error && /unlanded|force=true/i.test(err.message);
}

export function isUnsupportedCapabilityError(err: unknown): boolean {
  return (
    err instanceof APIError &&
    (err.status === 404 ||
      err.status === 405 ||
      err.status === 501 ||
      err.code === 'capability_unsupported')
  );
}

let unauthorizedHandler: (() => void) | null = null;

export function setUnauthorizedHandler(fn: (() => void) | null): void {
  unauthorizedHandler = fn;
}

export async function checkAuthStatus(): Promise<'ok' | 'unauthorized' | 'error'> {
  try {
    const res = await fetch('/api/bots', {
      method: 'GET',
      headers: {
        'X-Pebble-Protocol': String(CLIENT_PROTOCOL),
        'X-Pebble-Client': 'web',
      },
    });
    if (res.status === 401) {
      unauthorizedHandler?.();
      return 'unauthorized';
    }
    return res.ok ? 'ok' : 'error';
  } catch {
    return 'error';
  }
}

export async function api<T = unknown>(
  path: string,
  opts: { method?: string; body?: unknown; signal?: AbortSignal } = {}
): Promise<T> {
  const headers: Record<string, string> = {
    'X-Pebble-Protocol': String(CLIENT_PROTOCOL),
    'X-Pebble-Client': 'web',
  };
  if (opts.body !== undefined) {
    headers['Content-Type'] = 'application/json';
  }
  const res = await fetch(path, {
    method: opts.method,
    headers,
    signal: opts.signal,
    body: opts.body !== undefined ? JSON.stringify(opts.body) : undefined,
  });
  if (res.status === 401 && path !== '/api/login') {
    unauthorizedHandler?.();
    throw new APIError('unauthorized', 401);
  }
  let data: unknown = undefined;
  try {
    data = await res.json();
  } catch {
    data = undefined;
  }
  if (!res.ok) {
    throw buildAPIError(res.status, data);
  }
  return (data ?? {}) as T;
}

export type FetchBotMessagesResult =
  | { notModified: true; etag: string }
  | { notModified: false; messages: ChatMessage[]; etag: string };

export async function fetchBotMessages(
  botId: string,
  opts: { limit?: number; etag?: string; signal?: AbortSignal } = {}
): Promise<FetchBotMessagesResult> {
  const limit = opts.limit ?? 200;
  const path = `/api/bots/${encodeURIComponent(botId)}/messages?limit=${limit}`;
  const headers: Record<string, string> = {
    'X-Pebble-Protocol': String(CLIENT_PROTOCOL),
    'X-Pebble-Client': 'web',
  };
  if (opts.etag) {
    headers['If-None-Match'] = opts.etag;
  }
  const res = await fetch(path, {
    method: 'GET',
    headers,
    cache: 'no-store',
    signal: opts.signal,
  });
  if (res.status === 401) {
    unauthorizedHandler?.();
    throw new APIError('unauthorized', 401);
  }
  const responseEtag = res.headers.get('ETag') || res.headers.get('etag') || '';
  if (res.status === 304) {
    return { notModified: true, etag: responseEtag || opts.etag || '' };
  }
  let data: unknown = undefined;
  try {
    data = await res.json();
  } catch {
    data = undefined;
  }
  if (!res.ok) {
    throw buildAPIError(res.status, data);
  }
  const obj =
    data && typeof data === 'object' && !Array.isArray(data)
      ? (data as { messages?: ChatMessage[] })
      : {};
  return {
    notModified: false,
    messages: Array.isArray(obj.messages) ? obj.messages : [],
    etag: responseEtag,
  };
}

export async function fetchCollabMessages<T = unknown>(
  botId: string,
  peerId: string,
  limit = 200
): Promise<T[]> {
  const data = await api<{ messages?: T[] }>(
    `/api/bots/${encodeURIComponent(botId)}/collab/${encodeURIComponent(peerId)}?limit=${limit}`
  );
  return data.messages || [];
}

export async function fetchBotCommands(botId: string): Promise<SlashCommandItem[]> {
  const data = await api<{ commands?: SlashCommandItem[] }>(
    `/api/bots/${encodeURIComponent(botId)}/commands`
  );
  return data.commands || [];
}

export async function fetchBotMentions(
  botId: string,
  query: string,
  limit = 30
): Promise<MentionCandidate[]> {
  const data = await api<{ items?: MentionCandidate[] }>(
    `/api/bots/${encodeURIComponent(botId)}/mentions?q=${encodeURIComponent(query)}&limit=${limit}`
  );
  return data.items || [];
}

export async function uploadBotAttachment(
  botId: string,
  file: File
): Promise<{ media: MessageMedia; workspacePath?: string }> {
  const form = new FormData();
  form.append('file', file);
  const res = await fetch(`/api/bots/${encodeURIComponent(botId)}/attachments`, {
    method: 'POST',
    headers: {
      'X-Pebble-Protocol': String(CLIENT_PROTOCOL),
      'X-Pebble-Client': 'web',
    },
    body: form,
  });
  if (res.status === 401) {
    unauthorizedHandler?.();
    throw new APIError('unauthorized', 401);
  }
  let data: unknown = undefined;
  try {
    data = await res.json();
  } catch {
    data = undefined;
  }
  if (!res.ok) {
    throw buildAPIError(res.status, data);
  }
  return (data ?? {}) as { media: MessageMedia; workspacePath?: string };
}

export async function fetchWorkspaceFiles(
  botId: string,
  path = '',
  showHidden = false
): Promise<WorkspaceListResult> {
  const qs = new URLSearchParams();
  if (path) qs.set('path', path);
  if (showHidden) qs.set('showHidden', '1');
  const q = qs.toString();
  return api<WorkspaceListResult>(
    `/api/bots/${encodeURIComponent(botId)}/files${q ? `?${q}` : ''}`
  );
}

export async function fetchWorkspaceFileContent(
  botId: string,
  path: string
): Promise<WorkspaceFileContent> {
  const qs = new URLSearchParams({ path });
  return api<WorkspaceFileContent>(
    `/api/bots/${encodeURIComponent(botId)}/files/content?${qs.toString()}`
  );
}

export async function requestWorkspaceFileTicket(
  botId: string,
  path: string
): Promise<{ ticket: string; path: string; expiresIn: number }> {
  return api<{ ticket: string; path: string; expiresIn: number }>(
    `/api/bots/${encodeURIComponent(botId)}/files/ticket`,
    { method: 'POST', body: { path } }
  );
}

export function workspaceFileRawURL(
  botId: string,
  path: string,
  ticket: string,
  download = false
): string {
  const qs = new URLSearchParams({ path, ticket });
  if (download) qs.set('download', '1');
  return `/api/bots/${encodeURIComponent(botId)}/files/raw?${qs.toString()}`;
}

export async function fetchUpdateStatus(): Promise<UpdateStatus> {
  return api<UpdateStatus>('/api/update');
}

export async function checkForUpdates(): Promise<UpdateStatus> {
  return api<UpdateStatus>('/api/update/check', { method: 'POST', body: {} });
}

export async function saveUpdateConfig(patch: {
  autoCheck?: boolean;
  autoFollowPeers?: boolean;
  interval?: string;
  channel?: string;
  proxy?: string;
}): Promise<UpdateStatus> {
  return api<UpdateStatus>('/api/update/config', { method: 'PATCH', body: patch });
}

export async function applyUpdate(opts: {
  version?: string;
  channel?: string;
  proxy?: string;
  drainTimeoutSec?: number;
  fromPeer?: string;
} = {}): Promise<UpdateStatus> {
  return api<UpdateStatus>('/api/update/apply', { method: 'POST', body: opts });
}

export async function cancelUpdate(): Promise<UpdateStatus> {
  return api<UpdateStatus>('/api/update/cancel', { method: 'POST', body: {} });
}

export async function fetchAllRoutines(bots?: BotStatus[]): Promise<RoutineItem[]> {
  try {
    const data = await api<{ routines?: RoutineItem[] }>('/api/routines');
    return data.routines || [];
  } catch (err) {
    if (!isUnsupportedCapabilityError(err) || !bots || bots.length === 0) {
      throw err;
    }
    const perBot = await Promise.all(
      bots.map(async (b) => {
        try {
          const d = await api<{ routines?: RoutineItem[] }>(`/api/bots/${encodeURIComponent(b.id)}/routines`);
          return (d.routines || []).map((rt) => ({
            ...rt,
            botId: rt.botId || b.id,
            botName: rt.botName || b.name || b.id,
          }));
        } catch {
          return [] as RoutineItem[];
        }
      })
    );
    return perBot.flat();
  }
}

export async function fetchNodes(): Promise<NodeInfo[]> {
  const data = await api<{ nodes?: NodeInfo[] }>('/api/nodes');
  return data.nodes || [];
}

export async function patchNodePriority(
  nodeId: string,
  patch: { priorityTier?: PriorityTier | string; priorityWeight?: number }
): Promise<NodeInfo> {
  return api<NodeInfo>(`/api/nodes/${encodeURIComponent(nodeId)}`, {
    method: 'PATCH',
    body: patch,
  });
}

export async function fetchMeshStatus(): Promise<MeshStatus> {
  return api<MeshStatus>('/api/mesh/status');
}

export async function updateLocalNodeSettings(patch: {
  priorityTier?: PriorityTier | string;
  priorityWeight?: number;
}): Promise<SettingsData> {
  return api<SettingsData>('/api/settings', {
    method: 'PUT',
    body: { node: patch },
  });
}

export async function updateDesktopSharing(patch: {
  allowPeerView?: boolean;
  allowPeerControl?: boolean;
}): Promise<SettingsData> {
  return api<SettingsData>('/api/settings', {
    method: 'PUT',
    body: { desktop: patch },
  });
}

export async function reorderMeshDevices(
  deviceOrder: string[],
  onDemandDevices?: string[]
): Promise<{ ok: boolean; deviceOrder: string[]; onDemandDevices: string[]; updatedAt?: string }> {
  return api('/api/mesh/devices/order', {
    method: 'POST',
    body: onDemandDevices !== undefined ? { deviceOrder, onDemandDevices } : { deviceOrder },
  });
}

export async function setPeerScheduleMode(
  peerId: string,
  mode: 'auto' | 'on_demand'
): Promise<{ ok: boolean; deviceOrder: string[]; onDemandDevices: string[]; updatedAt?: string }> {
  return api(`/api/mesh/devices/${encodeURIComponent(peerId)}/schedule`, {
    method: 'POST',
    body: { mode },
  });
}

export async function fetchBotTasks(
  botId: string,
  opts: { kind?: string; status?: string; limit?: number } = {}
): Promise<BotTask[]> {
  const qs = new URLSearchParams();
  if (opts.kind) qs.set('kind', opts.kind);
  if (opts.status) qs.set('status', opts.status);
  if (opts.limit && opts.limit > 0) qs.set('limit', String(opts.limit));
  const q = qs.toString();
  const data = await api<{ tasks?: BotTask[] }>(
    `/api/bots/${encodeURIComponent(botId)}/tasks${q ? `?${q}` : ''}`
  );
  return data.tasks || [];
}

export async function spawnBotTask(botId: string, req: SpawnTaskRequest): Promise<BotTask> {
  return api<BotTask>(`/api/bots/${encodeURIComponent(botId)}/tasks`, {
    method: 'POST',
    body: req,
  });
}

export async function fetchTask(taskId: string): Promise<BotTask> {
  return api<BotTask>(`/api/tasks/${encodeURIComponent(taskId)}`);
}

export async function fetchTaskEvents(
  taskId: string,
  opts: { afterSeq?: number; limit?: number; excludeChunks?: boolean } = {}
): Promise<BotTaskEvent[]> {
  const qs = new URLSearchParams();
  if (typeof opts.afterSeq === 'number' && opts.afterSeq > 0) {
    qs.set('afterSeq', String(opts.afterSeq));
  }
  if (opts.limit && opts.limit > 0) qs.set('limit', String(opts.limit));
  if (opts.excludeChunks) qs.set('excludeChunks', '1');
  const q = qs.toString();
  const data = await api<{ events?: BotTaskEvent[] }>(
    `/api/tasks/${encodeURIComponent(taskId)}/events${q ? `?${q}` : ''}`
  );
  return data.events || [];
}

export async function sendToTask(
  taskId: string,
  message: string,
  mediaIds?: string[],
  mode?: 'steer' | 'queue'
): Promise<BotTask & { appliedMode?: string; queueItemId?: number }> {
  const body: { message: string; mediaIds?: string[]; mode?: string } = { message };
  if (mediaIds && mediaIds.length > 0) {
    body.mediaIds = mediaIds;
  }
  if (mode) {
    body.mode = mode;
  }
  return api<BotTask & { appliedMode?: string; queueItemId?: number }>(
    `/api/tasks/${encodeURIComponent(taskId)}/send`,
    {
      method: 'POST',
      body,
    }
  );
}

export async function deleteBotQueueItem(botId: string, itemId: number): Promise<void> {
  await api(`/api/bots/${encodeURIComponent(botId)}/queue/${itemId}`, { method: 'DELETE' });
}

export async function updateBotQueueItem(botId: string, itemId: number, text: string): Promise<void> {
  await api(`/api/bots/${encodeURIComponent(botId)}/queue/${itemId}`, {
    method: 'PATCH',
    body: { text },
  });
}

export async function steerBotQueueItem(
  botId: string,
  itemId: number
): Promise<{ appliedMode?: string; queueItemId?: number; messageId?: string }> {
  return api(`/api/bots/${encodeURIComponent(botId)}/queue/${itemId}/steer`, { method: 'POST' });
}

export async function resumeBotQueue(botId: string): Promise<void> {
  await api(`/api/bots/${encodeURIComponent(botId)}/queue/resume`, { method: 'POST' });
}

export async function deleteTaskQueueItem(taskId: string, itemId: number): Promise<BotTask> {
  return api<BotTask>(`/api/tasks/${encodeURIComponent(taskId)}/queue/${itemId}`, { method: 'DELETE' });
}

export async function updateTaskQueueItem(
  taskId: string,
  itemId: number,
  text: string
): Promise<{ task: BotTask }> {
  return api<{ task: BotTask }>(`/api/tasks/${encodeURIComponent(taskId)}/queue/${itemId}`, {
    method: 'PATCH',
    body: { text },
  });
}

export async function steerTaskQueueItem(
  taskId: string,
  itemId: number
): Promise<BotTask & { appliedMode?: string }> {
  return api<BotTask & { appliedMode?: string }>(
    `/api/tasks/${encodeURIComponent(taskId)}/queue/${itemId}/steer`,
    { method: 'POST' }
  );
}

export async function resumeTaskQueue(taskId: string): Promise<BotTask> {
  return api<BotTask>(`/api/tasks/${encodeURIComponent(taskId)}/queue/resume`, { method: 'POST' });
}

export async function updateTask(
  taskId: string,
  patch: { harness?: string; model?: string; permissionMode?: string }
): Promise<BotTask> {
  return api<BotTask>(`/api/tasks/${encodeURIComponent(taskId)}`, {
    method: 'PATCH',
    body: patch,
  });
}

export async function cancelTask(taskId: string): Promise<BotTask> {
  return api<BotTask>(`/api/tasks/${encodeURIComponent(taskId)}/cancel`, {
    method: 'POST',
  });
}

export async function fetchTaskDiff(taskId: string): Promise<TaskDiffResult> {
  return api<TaskDiffResult>(`/api/tasks/${encodeURIComponent(taskId)}/diff`);
}

export async function rollbackTask(
  taskId: string,
  removeWorktree = false
): Promise<TaskRollbackResult> {
  return api<TaskRollbackResult>(`/api/tasks/${encodeURIComponent(taskId)}/rollback`, {
    method: 'POST',
    body: { removeWorktree: Boolean(removeWorktree) },
  });
}

export async function landTask(
  taskId: string,
  removeWorktree = false
): Promise<TaskLandResult> {
  return api<TaskLandResult>(`/api/tasks/${encodeURIComponent(taskId)}/land`, {
    method: 'POST',
    body: { removeWorktree: Boolean(removeWorktree) },
  });
}

export async function fetchBotRipples(
  botId: string,
  opts: { status?: string; limit?: number } = {}
): Promise<Ripple[]> {
  const qs = new URLSearchParams();
  if (opts.status) qs.set('status', opts.status);
  if (opts.limit && opts.limit > 0) qs.set('limit', String(opts.limit));
  const q = qs.toString();
  const data = await api<{ ripples?: Ripple[] }>(
    `/api/bots/${encodeURIComponent(botId)}/ripples${q ? `?${q}` : ''}`
  );
  return data.ripples || [];
}

export async function fetchRipple(rippleId: string): Promise<Ripple> {
  return api<Ripple>(`/api/ripples/${encodeURIComponent(rippleId)}`);
}

export async function createRipple(
  botId: string,
  req: {
    title?: string;
    goal: string;
    maxTurns?: number;
    workdir?: string;
    targetBranch?: string;
    setupCmd?: string;
  }
): Promise<Ripple> {
  return api<Ripple>(`/api/bots/${encodeURIComponent(botId)}/ripples`, {
    method: 'POST',
    body: req,
  });
}

export async function updateRipple(
  rippleId: string,
  patch: {
    title?: string;
    goal?: string;
    status?: string;
    summary?: string;
    cleanupWorktrees?: boolean;
  }
): Promise<Ripple> {
  return api<Ripple>(`/api/ripples/${encodeURIComponent(rippleId)}`, {
    method: 'PATCH',
    body: patch,
  });
}

export async function addRippleMembers(
  rippleId: string,
  req: {
    alias: string;
    role?: string;
    brief: string;
    harness?: string;
    model?: string;
    isolation?: string;
    workdir?: string;
    setupCmd?: string;
    forkFrom?: string;
  }
): Promise<BotTask[]> {
  const data = await api<{ members?: BotTask[] }>(
    `/api/ripples/${encodeURIComponent(rippleId)}/members`,
    { method: 'POST', body: req }
  );
  return data.members || [];
}

export async function fetchRipplePosts(
  rippleId: string,
  opts: { afterSeq?: number; limit?: number; member?: string } = {}
): Promise<RipplePost[]> {
  const qs = new URLSearchParams();
  if (typeof opts.afterSeq === 'number' && opts.afterSeq > 0) qs.set('afterSeq', String(opts.afterSeq));
  if (opts.limit && opts.limit > 0) qs.set('limit', String(opts.limit));
  if (opts.member) qs.set('member', opts.member);
  const q = qs.toString();
  const data = await api<{ posts?: RipplePost[] }>(
    `/api/ripples/${encodeURIComponent(rippleId)}/posts${q ? `?${q}` : ''}`
  );
  return data.posts || [];
}

export async function postRippleBoard(
  rippleId: string,
  req: { body: string; kind?: string; authorKind?: string; authorAlias?: string; mentions?: string[] }
): Promise<RipplePost> {
  return api<RipplePost>(`/api/ripples/${encodeURIComponent(rippleId)}/posts`, {
    method: 'POST',
    body: req,
  });
}

export async function switchRippleMemberModel(
  rippleId: string,
  alias: string,
  req: { harness?: string; model?: string; reason?: string; resume?: boolean }
): Promise<BotTask> {
  return api<BotTask>(
    `/api/ripples/${encodeURIComponent(rippleId)}/members/${encodeURIComponent(alias)}/model`,
    { method: 'POST', body: req }
  );
}

export async function landRippleMember(
  rippleId: string,
  alias: string,
  removeWorktree = false
): Promise<TaskLandResult> {
  return api<TaskLandResult>(
    `/api/ripples/${encodeURIComponent(rippleId)}/members/${encodeURIComponent(alias)}/land`,
    { method: 'POST', body: { removeWorktree: Boolean(removeWorktree) } }
  );
}

export async function retireRippleMember(
  rippleId: string,
  alias: string,
  force = false
): Promise<BotTask> {
  return api<BotTask>(
    `/api/ripples/${encodeURIComponent(rippleId)}/members/${encodeURIComponent(alias)}/retire`,
    { method: 'POST', body: { force: Boolean(force) } }
  );
}

export async function fetchCacheWindows(): Promise<CacheWindowsResponse> {
  return api<CacheWindowsResponse>('/api/cache-windows');
}

export async function startCacheProbe(req: {
  harness: string;
  provider?: string;
  model: string;
  botId?: string;
}): Promise<CacheProbeJob> {
  return api<CacheProbeJob>('/api/cache-windows/probe', {
    method: 'POST',
    body: req,
  });
}

export async function cancelCacheProbe(profileKey: string): Promise<{ cancelled: boolean }> {
  return api<{ cancelled: boolean }>('/api/cache-windows/probe/cancel', {
    method: 'POST',
    body: { profileKey },
  });
}

export async function deleteCacheWindowProfile(profileKey: string): Promise<{ deleted: boolean }> {
  return api<{ deleted: boolean }>('/api/cache-windows/profile/delete', {
    method: 'POST',
    body: { profileKey },
  });
}

export async function fetchContextStats(
  opts: { botId?: string; days?: number; limit?: number } = {}
): Promise<ContextStatsSummary> {
  const qs = new URLSearchParams();
  if (opts.botId) qs.set('botId', opts.botId);
  if (typeof opts.days === 'number' && opts.days > 0) qs.set('days', String(opts.days));
  if (typeof opts.limit === 'number' && opts.limit > 0) qs.set('limit', String(opts.limit));
  const q = qs.toString();
  return api<ContextStatsSummary>(`/api/context-stats${q ? `?${q}` : ''}`);
}

export async function fetchProjects(): Promise<ProjectSummary[]> {
  const data = await api<{ projects?: ProjectSummary[] }>('/api/projects');
  return data.projects || [];
}

export async function fetchProject(projectId: string): Promise<ProjectSummary> {
  return api<ProjectSummary>(`/api/projects/${encodeURIComponent(projectId)}`);
}

export async function createProject(req: CreateProjectRequest): Promise<ProjectSummary> {
  return api<ProjectSummary>('/api/projects', {
    method: 'POST',
    body: req,
  });
}

export async function updateProject(
  projectId: string,
  patch: UpdateProjectRequest
): Promise<ProjectSummary> {
  return api<ProjectSummary>(`/api/projects/${encodeURIComponent(projectId)}`, {
    method: 'PATCH',
    body: patch,
  });
}

export async function deleteProject(
  projectId: string,
  opts: { deleteMirror?: boolean } = {}
): Promise<{ deleted?: boolean; ok?: boolean }> {
  const qs = new URLSearchParams();
  if (opts.deleteMirror) qs.set('deleteMirror', 'true');
  const q = qs.toString();
  return api<{ deleted?: boolean; ok?: boolean }>(
    `/api/projects/${encodeURIComponent(projectId)}${q ? `?${q}` : ''}`,
    { method: 'DELETE' }
  );
}

export async function attachProject(
  projectId: string,
  req: AttachProjectRequest
): Promise<ProjectSummary> {
  return api<ProjectSummary>(`/api/projects/${encodeURIComponent(projectId)}/attach`, {
    method: 'POST',
    body: req,
  });
}

export async function checkoutProject(
  projectId: string,
  req: CheckoutProjectRequest
): Promise<ProjectCheckoutResult> {
  return api<ProjectCheckoutResult>(`/api/projects/${encodeURIComponent(projectId)}/checkout`, {
    method: 'POST',
    body: req,
  });
}

export async function syncProject(
  projectId: string,
  req: SyncProjectRequest = {}
): Promise<ProjectSyncResponse> {
  return api<ProjectSyncResponse>(`/api/projects/${encodeURIComponent(projectId)}/sync`, {
    method: 'POST',
    body: req,
  });
}

export async function fetchProjectStatus(projectId: string): Promise<ProjectStatus> {
  return api<ProjectStatus>(`/api/projects/${encodeURIComponent(projectId)}/status`);
}

export async function fetchProjectLog(
  projectId: string,
  ref: string,
  limit = 20
): Promise<ProjectLogResponse> {
  const qs = new URLSearchParams({ ref });
  if (typeof limit === 'number' && limit > 0) qs.set('limit', String(limit));
  return api<ProjectLogResponse>(
    `/api/projects/${encodeURIComponent(projectId)}/log?${qs.toString()}`
  );
}

export async function fetchProjectDiff(
  projectId: string,
  fromRef: string,
  toRef: string,
  maxBytes?: number
): Promise<ProjectDiffResult> {
  const qs = new URLSearchParams({ from: fromRef, to: toRef });
  if (typeof maxBytes === 'number' && maxBytes > 0) qs.set('maxBytes', String(maxBytes));
  return api<ProjectDiffResult>(
    `/api/projects/${encodeURIComponent(projectId)}/diff?${qs.toString()}`
  );
}

export async function createBot(req: CreateBotRequest): Promise<BotStatus> {
  return api<BotStatus>('/api/bots', {
    method: 'POST',
    body: req,
  });
}

export async function updateBot(botId: string, patch: BotUpdate): Promise<BotStatus> {
  return api<BotStatus>(`/api/bots/${encodeURIComponent(botId)}`, {
    method: 'PATCH',
    body: patch,
  });
}

export async function previewClusterJoin(
  req: ClusterJoinPreviewRequest
): Promise<ClusterJoinPreviewResponse> {
  return api<ClusterJoinPreviewResponse>('/api/cluster/join/preview', {
    method: 'POST',
    body: req,
  });
}

export async function executeClusterJoin(
  req: ClusterJoinRequest
): Promise<ClusterJoinResponse> {
  return api<ClusterJoinResponse>('/api/cluster/join', {
    method: 'POST',
    body: req,
  });
}

export async function listBotTerminals(botId: string): Promise<TerminalSession[]> {
  const res = await api<{ terminals?: TerminalSession[] }>(
    `/api/bots/${encodeURIComponent(botId)}/terminals`
  );
  return res.terminals || [];
}

export async function createBotTerminal(
  botId: string,
  req: { taskId?: string; title?: string; target?: string; cwd?: string; cols?: number; rows?: number; command?: string } = {}
): Promise<TerminalSession> {
  const res = await api<{ terminal: TerminalSession }>(
    `/api/bots/${encodeURIComponent(botId)}/terminals`,
    { method: 'POST', body: req }
  );
  return res.terminal;
}

export async function runBotTerminalCommand(
  botId: string,
  req: { command: string; terminalId?: string; taskId?: string; target?: string; cols?: number; rows?: number }
): Promise<TerminalSession> {
  const res = await api<{ terminal: TerminalSession }>(
    `/api/bots/${encodeURIComponent(botId)}/terminals/run`,
    { method: 'POST', body: req }
  );
  return res.terminal;
}

export async function handbackTerminal(
  termId: string,
  req: { selection?: string; note?: string } = {}
): Promise<HandbackTerminalResponse> {
  return api<HandbackTerminalResponse>(
    `/api/terminals/${encodeURIComponent(termId)}/handback`,
    { method: 'POST', body: req }
  );
}

export async function deleteTerminal(termId: string): Promise<void> {
  await api(`/api/terminals/${encodeURIComponent(termId)}`, { method: 'DELETE' });
}

export function terminalWSUrl(termId: string): string {
  const proto = window.location.protocol === 'https:' ? 'wss:' : 'ws:';
  return `${proto}//${window.location.host}/api/terminals/${encodeURIComponent(termId)}/ws?proto=${CLIENT_PROTOCOL}`;
}
