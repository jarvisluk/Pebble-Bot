import {
  APIError,
  CLIENT_PROTOCOL,
  SEND_MESSAGE_TIMEOUT_MS,
  api,
  buildAPIError,
  createAttemptSignal,
  fetchWithLoopbackAuthRetry,
  generateClientMsgId,
  handleUpload401Response,
  isUnsupportedCapabilityError,
} from './api.ts';
import type {
  CompactionBlock,
  ContextReceipt,
  ContextStatusResponse,
  ExpandCompactedBlockResponse,
  ForwardBotMessageRequest,
  ForwardBotMessageResponse,
} from './api';
import type {
  BotStatus,
  BotUpdate,
  CacheProbeJob,
  CacheWindowsResponse,
  ContextStatsSummary,
  CreateBotRequest,
  DesktopTarget,
  RoutineItem,
  VoicePolishResult,
  VoiceTranscribeResult,
} from '../types';

export async function fetchCollabMessages<T = unknown>(botId: string, peerId: string, limit = 200): Promise<T[]> { const data = await api<{ messages?: T[]; }>(`/api/bots/${encodeURIComponent(botId)}/collab/${encodeURIComponent(peerId)}?limit=${limit}`); return data.messages || []; }

export async function fetchAllRoutines(bots?: BotStatus[]): Promise<RoutineItem[]> { try { const data = await api<{ routines?: RoutineItem[]; }>('/api/routines'); return data.routines || []; } catch (err) { if (!isUnsupportedCapabilityError(err) || !bots || bots.length === 0) { throw err; } const perBot = await Promise.all(bots.map(async (b) => { try { const d = await api<{ routines?: RoutineItem[]; }>(`/api/bots/${encodeURIComponent(b.id)}/routines`); return (d.routines || []).map((rt) => ({ ...rt, botId: rt.botId || b.id, botName: rt.botName || b.name || b.id })); } catch { return [] as RoutineItem[]; } })); return perBot.flat(); } }

export async function ackRoutineError(botId: string, routineId: string, clear = false): Promise<{ ok?: boolean; routine?: RoutineItem; }> { return api<{ ok?: boolean; routine?: RoutineItem; }>(`/api/bots/${encodeURIComponent(botId)}/routines/${encodeURIComponent(routineId)}/ack-error`, { method: 'POST', body: clear ? { clear: true } : {} }); }

export async function ackAllRoutineErrors(botId: string): Promise<{ ok?: boolean; acked?: number; }> { return api<{ ok?: boolean; acked?: number; }>(`/api/bots/${encodeURIComponent(botId)}/routines/ack-errors`, { method: 'POST', body: {} }); }

export async function forwardBotMessage(
  sourceBotId: string,
  messageId: string,
  req: ForwardBotMessageRequest,
  opts: { timeoutMs?: number; signal?: AbortSignal } = {},
): Promise<ForwardBotMessageResponse> {
  const effectiveClientMsgId = req.clientMsgId?.trim() || generateClientMsgId();
  const body: Record<string, unknown> = {
    targetBotId: req.targetBotId,
    source: req.source ?? 'web',
    async: req.async ?? true,
    clientMsgId: effectiveClientMsgId,
  };
  if (req.note && req.note.trim()) body.note = req.note.trim();
  if (req.mediaIds && req.mediaIds.length > 0) body.mediaIds = req.mediaIds;
  if (req.mode) body.mode = req.mode;
  const timeoutMs = opts.timeoutMs ?? SEND_MESSAGE_TIMEOUT_MS;
  const attempt = createAttemptSignal(opts.signal, timeoutMs);
  try {
    return await api<ForwardBotMessageResponse>(
      `/api/bots/${encodeURIComponent(sourceBotId)}/messages/${encodeURIComponent(messageId)}/forward`,
      {
        method: 'POST',
        body,
        idempotencyKey: effectiveClientMsgId,
        signal: attempt.signal,
      },
    );
  } catch (err) {
    if (attempt.timedOut()) {
      throw new APIError('Request timed out', 408, 'send_timeout');
    }
    throw err;
  } finally {
    attempt.cleanup();
  }
}

export async function forwardBotMessages(
  sourceBotId: string,
  messageIds: string[],
  req: ForwardBotMessageRequest,
  opts: { timeoutMs?: number; signal?: AbortSignal } = {},
): Promise<ForwardBotMessageResponse> {
  const effectiveClientMsgId = req.clientMsgId?.trim() || generateClientMsgId();
  const body: Record<string, unknown> = {
    messageIds,
    targetBotId: req.targetBotId,
    source: req.source ?? 'web',
    async: req.async ?? true,
    clientMsgId: effectiveClientMsgId,
  };
  if (req.note && req.note.trim()) body.note = req.note.trim();
  if (req.mediaIds && req.mediaIds.length > 0) body.mediaIds = req.mediaIds;
  if (req.mode) body.mode = req.mode;
  const timeoutMs = opts.timeoutMs ?? SEND_MESSAGE_TIMEOUT_MS;
  const attempt = createAttemptSignal(opts.signal, timeoutMs);
  try {
    return await api<ForwardBotMessageResponse>(
      `/api/bots/${encodeURIComponent(sourceBotId)}/messages/forward`,
      {
        method: 'POST',
        body,
        idempotencyKey: effectiveClientMsgId,
        signal: attempt.signal,
      },
    );
  } catch (err) {
    if (attempt.timedOut()) {
      throw new APIError('Request timed out', 408, 'send_timeout');
    }
    throw err;
  } finally {
    attempt.cleanup();
  }
}

export async function fetchCacheWindows(): Promise<CacheWindowsResponse> { return api<CacheWindowsResponse>('/api/cache-windows'); }

export async function startCacheProbe(req: { harness: string; provider?: string; model: string; botId?: string; }): Promise<CacheProbeJob> { return api<CacheProbeJob>('/api/cache-windows/probe', { method: 'POST', body: req }); }

export async function cancelCacheProbe(profileKey: string): Promise<{ cancelled: boolean; }> { return api<{ cancelled: boolean; }>('/api/cache-windows/probe/cancel', { method: 'POST', body: { profileKey } }); }

export async function deleteCacheWindowProfile(profileKey: string): Promise<{ deleted: boolean; }> { return api<{ deleted: boolean; }>('/api/cache-windows/profile/delete', { method: 'POST', body: { profileKey } }); }

export async function fetchContextStats(opts: { botId?: string; days?: number; limit?: number; } = {}): Promise<ContextStatsSummary> { const qs = new URLSearchParams(); if (opts.botId) qs.set('botId', opts.botId); if (typeof opts.days === 'number' && opts.days > 0) qs.set('days', String(opts.days)); if (typeof opts.limit === 'number' && opts.limit > 0) qs.set('limit', String(opts.limit)); const q = qs.toString(); return api<ContextStatsSummary>(`/api/context-stats${q ? `?${q}` : ''}`); }

export async function fetchDesktopTargets(): Promise<DesktopTarget[]> { const data = await api<{ targets?: DesktopTarget[]; }>('/api/desktop/targets'); return data.targets || []; }

export async function createBot(req: CreateBotRequest): Promise<BotStatus> { return api<BotStatus>('/api/bots', { method: 'POST', body: req }); }

export async function updateBot(botId: string, patch: BotUpdate): Promise<BotStatus> { return api<BotStatus>(`/api/bots/${encodeURIComponent(botId)}`, { method: 'PATCH', body: patch }); }

export async function fetchBotPreflight(botId: string): Promise<import('../types').RuntimePreflightResult> { return api<import('../types').RuntimePreflightResult>(`/api/bots/${encodeURIComponent(botId)}/preflight`); }

export async function runBotBootstrap(botId: string, opts?: { force?: boolean; setupCommand?: string }): Promise<import('../types').RuntimeBootstrapResult> { return api<import('../types').RuntimeBootstrapResult>(`/api/bots/${encodeURIComponent(botId)}/bootstrap`, { method: 'POST', body: opts || {} }); }

export async function createWakeup(req: import('../types').CreateWakeupRequest): Promise<{ wakeup: import('../types').DeferredWakeup; firedImmediately?: boolean; }> { return api<{ wakeup: import('../types').DeferredWakeup; firedImmediately?: boolean; }>('/api/wakeups', { method: 'POST', body: req }); }

export async function getBotContextStatus(botId: string): Promise<ContextStatusResponse> {
  return api<ContextStatusResponse>(`/api/bots/${encodeURIComponent(botId)}/context-status`);
}

export async function listBotCompactionBlocks(
  botId: string,
  opts: { activeOnly?: boolean; limit?: number } = {},
): Promise<CompactionBlock[]> {
  const qs = new URLSearchParams();
  if (typeof opts.activeOnly === 'boolean') qs.set('activeOnly', opts.activeOnly ? 'true' : 'false');
  if (typeof opts.limit === 'number' && opts.limit > 0) qs.set('limit', String(opts.limit));
  const q = qs.toString();
  const data = await api<{ blocks?: CompactionBlock[] }>(
    `/api/bots/${encodeURIComponent(botId)}/compaction-blocks${q ? `?${q}` : ''}`,
  );
  return Array.isArray(data.blocks) ? data.blocks : [];
}

export async function expandCompactedBlock(
  botId: string,
  blockId: string,
  opts: { mode?: 'file' | 'inline'; offset?: number; limit?: number; maxChars?: number } = {},
): Promise<ExpandCompactedBlockResponse> {
  return api<ExpandCompactedBlockResponse>(
    `/api/bots/${encodeURIComponent(botId)}/compaction-blocks/${encodeURIComponent(blockId)}/expand`,
    { method: 'POST', body: opts },
  );
}

export async function listBotContextReceipts(
  botId: string,
  opts: { sessionId?: string; limit?: number } = {},
): Promise<ContextReceipt[]> {
  const qs = new URLSearchParams();
  if (opts.sessionId && opts.sessionId.trim()) qs.set('sessionId', opts.sessionId.trim());
  if (typeof opts.limit === 'number' && opts.limit > 0) qs.set('limit', String(opts.limit));
  const q = qs.toString();
  const data = await api<{ receipts?: ContextReceipt[] }>(
    `/api/bots/${encodeURIComponent(botId)}/context-receipts${q ? `?${q}` : ''}`,
  );
  return Array.isArray(data.receipts) ? data.receipts : [];
}

export async function transcribeVoiceAudio(
  audio: Blob,
  opts: { filename?: string; language?: string; prompt?: string; hotwords?: string[]; signal?: AbortSignal } = {},
): Promise<VoiceTranscribeResult> {
  const attemptSig = createAttemptSignal(opts.signal, 65000);
  try {
    const res = await fetchWithLoopbackAuthRetry('/api/voice/transcribe', () => {
      const form = new FormData();
      form.append('file', audio, opts.filename || 'dictation.wav');
      if (opts.language && opts.language.trim() && opts.language.trim() !== 'auto') {
        form.append('language', opts.language.trim());
      }
      if (opts.prompt && opts.prompt.trim()) {
        form.append('prompt', opts.prompt.trim());
      }
      if (opts.hotwords && opts.hotwords.length > 0) {
        form.append('hotwords', opts.hotwords.join(', '));
      }
      return {
        method: 'POST',
        headers: {
          'X-Pebble-Protocol': String(CLIENT_PROTOCOL),
          'X-Pebble-Client': 'web',
          'X-Pebble-App': 'pebble',
        },
        body: form,
        signal: attemptSig.signal,
      };
    });
    if (res.status === 401) await handleUpload401Response(res);
    let data: unknown = undefined;
    try {
      data = await res.json();
    } catch {
      data = undefined;
    }
    if (!res.ok) throw buildAPIError(res.status, data, res.headers);
    return (data ?? { text: '' }) as VoiceTranscribeResult;
  } catch (err) {
    if (attemptSig.timedOut()) throw new APIError('transcription timed out', 408, 'voice_asr_timeout');
    throw err;
  } finally {
    attemptSig.cleanup();
  }
}

export async function polishVoiceTranscript(
  text: string,
  opts: { language?: string; hotwords?: string[]; signal?: AbortSignal } = {},
): Promise<VoicePolishResult> {
  return api<VoicePolishResult>('/api/voice/polish', {
    method: 'POST',
    signal: opts.signal,
    body: {
      text,
      language: opts.language || 'auto',
      hotwords: opts.hotwords || [],
    },
  });
}
