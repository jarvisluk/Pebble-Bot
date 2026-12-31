import { APIError, CLIENT_PROTOCOL, SEND_MESSAGE_TIMEOUT_MS, api, createAttemptSignal } from './api.ts';
import type {
  BotTask,
  BotTaskEvent,
  HandbackTerminalResponse,
  PinnedArtifact,
  Ripple,
  RipplePost,
  TaskDiffResult,
  TaskLandResult,
  TaskRollbackResult,
  WorkspaceFileContent,
  WorkspaceListResult,
} from '../types';

export async function fetchWorkspaceFiles(botId: string, path = '', showHidden = false): Promise<WorkspaceListResult> { const qs = new URLSearchParams(); if (path) qs.set('path', path); if (showHidden) qs.set('showHidden', '1'); const q = qs.toString(); return api<WorkspaceListResult>(`/api/bots/${encodeURIComponent(botId)}/files${q ? `?${q}` : ''}`); }

export async function fetchWorkspaceFileContent(botId: string, path: string, maxBytes?: number): Promise<WorkspaceFileContent> { const qs = new URLSearchParams({ path }); if (typeof maxBytes === 'number' && maxBytes > 0) qs.set('maxBytes', String(maxBytes)); return api<WorkspaceFileContent>(`/api/bots/${encodeURIComponent(botId)}/files/content?${qs.toString()}`); }

export async function requestWorkspaceFileTicket(botId: string, path: string): Promise<{ ticket: string; path: string; expiresIn: number; }> { return api<{ ticket: string; path: string; expiresIn: number; }>(`/api/bots/${encodeURIComponent(botId)}/files/ticket`, { method: 'POST', body: { path } }); }

export function workspaceFileRawURL(botId: string, path: string, ticket: string, download = false): string { const qs = new URLSearchParams({ path, ticket }); if (download) qs.set('download', '1'); return `/api/bots/${encodeURIComponent(botId)}/files/raw?${qs.toString()}`; }

export async function fetchMediaPreview(mediaUrl: string, name?: string, full = false): Promise<WorkspaceFileContent> {
  const cleanBase = mediaUrl.trim().split('?')[0].replace(/\/+$/, '');
  const qs = new URLSearchParams();
  if (name) qs.set('name', name);
  if (full) qs.set('full', '1');
  const q = qs.toString();
  return api<WorkspaceFileContent>(`${cleanBase}/preview${q ? `?${q}` : ''}`);
}

export async function fetchPinnedArtifacts(botId: string): Promise<PinnedArtifact[]> {
  const data = await api<{ artifacts?: PinnedArtifact[] }>(`/api/bots/${encodeURIComponent(botId)}/pinned-artifacts`);
  return data.artifacts || [];
}

export async function pinWorkspaceArtifact(
  botId: string,
  req: { path?: string; mediaId?: string; filename?: string; title?: string }
): Promise<PinnedArtifact> {
  return api<PinnedArtifact>(`/api/bots/${encodeURIComponent(botId)}/pinned-artifacts`, {
    method: 'POST',
    body: req,
  });
}

export async function unpinWorkspaceArtifact(botId: string, path: string): Promise<void> {
  await api(`/api/bots/${encodeURIComponent(botId)}/pinned-artifacts/unpin`, {
    method: 'POST',
    body: { path },
  });
}

export async function fetchTask(taskId: string): Promise<BotTask> { return api<BotTask>(`/api/tasks/${encodeURIComponent(taskId)}`); }

export async function fetchTaskEvents(taskId: string, opts: { afterSeq?: number; limit?: number; excludeChunks?: boolean; } = {}): Promise<BotTaskEvent[]> { const qs = new URLSearchParams(); if (typeof opts.afterSeq === 'number' && opts.afterSeq > 0) { qs.set('afterSeq', String(opts.afterSeq)); } if (opts.limit && opts.limit > 0) qs.set('limit', String(opts.limit)); if (opts.excludeChunks) qs.set('excludeChunks', '1'); const q = qs.toString(); const data = await api<{ events?: BotTaskEvent[]; }>(`/api/tasks/${encodeURIComponent(taskId)}/events${q ? `?${q}` : ''}`); return data.events || []; }

export async function sendToTask(
  taskId: string,
  message: string,
  mediaIds?: string[],
  mode?: 'steer' | 'queue',
  opts: { clientMsgId?: string; timeoutMs?: number; signal?: AbortSignal } = {},
): Promise<BotTask & { appliedMode?: string; queueItemId?: number; deduplicated?: boolean; }> {
  const body: { message: string; mediaIds?: string[]; mode?: string; clientMsgId?: string; } = { message };
  if (mediaIds && mediaIds.length > 0) { body.mediaIds = mediaIds; }
  if (mode) { body.mode = mode; }
  if (opts.clientMsgId) { body.clientMsgId = opts.clientMsgId; }
  const timeoutMs = opts.timeoutMs ?? SEND_MESSAGE_TIMEOUT_MS;
  const attempt = createAttemptSignal(opts.signal, timeoutMs);
  try {
    return await api<BotTask & { appliedMode?: string; queueItemId?: number; deduplicated?: boolean; }>(`/api/tasks/${encodeURIComponent(taskId)}/send`, { method: 'POST', body, signal: attempt.signal });
  } catch (err) {
    if (attempt.timedOut()) {
      throw new APIError('Request timed out', 408, 'send_timeout');
    }
    throw err;
  } finally {
    attempt.cleanup();
  }
}

export async function deleteTaskQueueItem(taskId: string, itemId: number): Promise<BotTask> { return api<BotTask>(`/api/tasks/${encodeURIComponent(taskId)}/queue/${itemId}`, { method: 'DELETE' }); }

export async function updateTaskQueueItem(taskId: string, itemId: number, text: string): Promise<{ task: BotTask; }> { return api<{ task: BotTask; }>(`/api/tasks/${encodeURIComponent(taskId)}/queue/${itemId}`, { method: 'PATCH', body: { text } }); }

export async function steerTaskQueueItem(taskId: string, itemId: number): Promise<BotTask & { appliedMode?: string; }> { return api<BotTask & { appliedMode?: string; }>(`/api/tasks/${encodeURIComponent(taskId)}/queue/${itemId}/steer`, { method: 'POST' }); }

export async function resumeTaskQueue(taskId: string): Promise<BotTask> { return api<BotTask>(`/api/tasks/${encodeURIComponent(taskId)}/queue/resume`, { method: 'POST' }); }

export async function updateTask(taskId: string, patch: { harness?: string; model?: string; permissionMode?: string; }): Promise<BotTask> { return api<BotTask>(`/api/tasks/${encodeURIComponent(taskId)}`, { method: 'PATCH', body: patch }); }

export async function cancelTask(taskId: string): Promise<BotTask> { return api<BotTask>(`/api/tasks/${encodeURIComponent(taskId)}/cancel`, { method: 'POST' }); }

export async function keepWaitingTask(taskId: string): Promise<BotTask> { return api<BotTask>(`/api/tasks/${encodeURIComponent(taskId)}/keep-waiting`, { method: 'POST' }); }

export async function redispatchTask(taskId: string): Promise<BotTask> { return api<BotTask>(`/api/tasks/${encodeURIComponent(taskId)}/redispatch`, { method: 'POST' }); }

export async function resumeTask(taskId: string): Promise<BotTask> { return api<BotTask>(`/api/tasks/${encodeURIComponent(taskId)}/resume`, { method: 'POST' }); }

export async function fetchTaskDiff(taskId: string): Promise<TaskDiffResult> { return api<TaskDiffResult>(`/api/tasks/${encodeURIComponent(taskId)}/diff`); }

export async function rollbackTask(taskId: string, removeWorktree = false): Promise<TaskRollbackResult> { return api<TaskRollbackResult>(`/api/tasks/${encodeURIComponent(taskId)}/rollback`, { method: 'POST', body: { removeWorktree: Boolean(removeWorktree) } }); }

export async function landTask(taskId: string, removeWorktree = false): Promise<TaskLandResult> { return api<TaskLandResult>(`/api/tasks/${encodeURIComponent(taskId)}/land`, { method: 'POST', body: { removeWorktree: Boolean(removeWorktree) } }); }

export async function fetchRipple(rippleId: string): Promise<Ripple> { return api<Ripple>(`/api/ripples/${encodeURIComponent(rippleId)}`); }

export async function addRippleMembers(rippleId: string, req: { alias: string; role?: string; brief: string; harness?: string; model?: string; isolation?: string; workdir?: string; setupCmd?: string; forkFrom?: string; }): Promise<BotTask[]> { const data = await api<{ members?: BotTask[]; }>(`/api/ripples/${encodeURIComponent(rippleId)}/members`, { method: 'POST', body: req }); return data.members || []; }

export async function fetchRipplePosts(rippleId: string, opts: { afterSeq?: number; limit?: number; member?: string; } = {}): Promise<RipplePost[]> { const qs = new URLSearchParams(); if (typeof opts.afterSeq === 'number' && opts.afterSeq > 0) qs.set('afterSeq', String(opts.afterSeq)); if (opts.limit && opts.limit > 0) qs.set('limit', String(opts.limit)); if (opts.member) qs.set('member', opts.member); const q = qs.toString(); const data = await api<{ posts?: RipplePost[]; }>(`/api/ripples/${encodeURIComponent(rippleId)}/posts${q ? `?${q}` : ''}`); return data.posts || []; }

export async function postRippleBoard(
  rippleId: string,
  req: { body: string; kind?: string; authorKind?: string; authorAlias?: string; mentions?: string[]; },
  opts: { timeoutMs?: number; signal?: AbortSignal } = {},
): Promise<RipplePost> {
  const timeoutMs = opts.timeoutMs ?? SEND_MESSAGE_TIMEOUT_MS;
  const attempt = createAttemptSignal(opts.signal, timeoutMs);
  try {
    return await api<RipplePost>(`/api/ripples/${encodeURIComponent(rippleId)}/posts`, { method: 'POST', body: req, signal: attempt.signal });
  } catch (err) {
    if (attempt.timedOut()) {
      throw new APIError('Request timed out', 408, 'send_timeout');
    }
    throw err;
  } finally {
    attempt.cleanup();
  }
}

export async function landRippleMember(rippleId: string, alias: string, removeWorktree = false): Promise<TaskLandResult> { return api<TaskLandResult>(`/api/ripples/${encodeURIComponent(rippleId)}/members/${encodeURIComponent(alias)}/land`, { method: 'POST', body: { removeWorktree: Boolean(removeWorktree) } }); }

export async function handbackTerminal(termId: string, req: { selection?: string; note?: string; } = {}): Promise<HandbackTerminalResponse> { return api<HandbackTerminalResponse>(`/api/terminals/${encodeURIComponent(termId)}/handback`, { method: 'POST', body: req }); }

export function terminalWSUrl(termId: string): string { const proto = window.location.protocol === 'https:' ? 'wss:' : 'ws:'; return `${proto}//${window.location.host}/api/terminals/${encodeURIComponent(termId)}/ws?proto=${CLIENT_PROTOCOL}`; }
