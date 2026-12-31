import type {
  LocalEmbedStatus,
  MemoryDreamResponse,
  MemoryImportCommitResponse,
  MemoryImportPreviewResponse,
  MemoryImportResponse,
  MemoryImportRollbackResponse,
  MemoryImportSource,
  MemoryImportStrategy,
  MemoryIndexDoc,
  MemoryKind,
  MemoryPatchResponse,
  MemoryResponse,
  MemorySaveResponse,
  MemoryStatus,
  MemoryStatusFilter,
  MemoryReindexResponse,
} from '../types';
import { api, withPeerQuery } from './api.ts';
export const MEMORY_KINDS: readonly [MemoryKind, string][] = [
  ['fact', 'kindFact'], ['preference', 'kindPreference'], ['rule', 'kindRule'], ['lesson', 'kindLesson'], ['decision', 'kindDecision'], ['reference', 'kindReference'], ['profile', 'kindProfile'], ['procedure', 'kindProcedure'], ['episode', 'kindEpisode']
] as const;
export const MEMORY_KIND_LABEL_MAP: Record<string, string> = Object.fromEntries(MEMORY_KINDS);
export function parseTagsInput(raw: string): string[] {
  const len = raw.length;
  if (len === 0) return [];
  const seen = new Set<string>();
  const out: string[] = [];
  let start = 0;
  for (let i = 0; i <= len; i += 1) {
    if (i === len || raw.charCodeAt(i) === 44 || raw.charCodeAt(i) === 0xff0c) {
      if (i > start) {
        const tag = raw.slice(start, i).trim();
        if (tag && !seen.has(tag)) {
          seen.add(tag);
          out.push(tag);
        }
      }
      start = i + 1;
    }
  }
  return out;
}
export function formatMemoryStamp(iso?: string): string {
  if (!iso) return ''; return iso.replace('T', ' ').slice(0, 16);
}
export function countLines(text: string): number {
  const len = text.length;
  if (len === 0) return 0;
  let end = len;
  if (text.charCodeAt(end - 1) === 10) {
    end -= 1;
    if (end > 0 && text.charCodeAt(end - 1) === 13) {
      end -= 1;
    }
  }
  let count = 1;
  let pos = 0;
  while (pos < end) {
    const nl = text.indexOf('\n', pos);
    if (nl === -1 || nl >= end) break;
    count += 1;
    pos = nl + 1;
  }
  return count;
}
export interface ListMemoriesParams {
  scope?: 'global' | 'bot' | 'all'; botId?: string; query?: string; kind?: string; tags?: string; status?: MemoryStatusFilter; limit?: number;
}
export async function listMemories(opts: ListMemoriesParams = {}): Promise<MemoryResponse> {
  const params = new URLSearchParams(); if (opts.scope) params.set('scope', opts.scope); if (opts.botId) params.set('botId', opts.botId); if (opts.query?.trim()) params.set('query', opts.query.trim()); if (opts.kind) params.set('kind', opts.kind); if (opts.tags) params.set('tags', opts.tags); if (opts.status) params.set('status', opts.status); params.set('limit', String(opts.limit ?? 50)); return api<MemoryResponse>(`/api/memory?${params.toString()}`);
}
export interface SaveMemoryPayload {
  id?: string; scope?: 'global' | 'bot'; botId?: string; kind?: string; title?: string; text: string; why?: string; tags?: string[]; pin?: boolean; status?: string; validFrom?: string; daily?: boolean;
}
export async function saveMemory(body: SaveMemoryPayload): Promise<MemorySaveResponse> { return api<MemorySaveResponse>('/api/memory', { method: 'POST', body }); }
export interface PatchMemoryPayload {
  title?: string; text?: string; kind?: string; tags?: string[]; why?: string; pin?: boolean; status?: string; validFrom?: string; validUntil?: string;
}
export async function patchMemory(id: string, body: PatchMemoryPayload): Promise<MemoryPatchResponse> {
  return api<MemoryPatchResponse>(`/api/memory/${encodeURIComponent(id)}`, { method: 'PATCH', body });
}
export async function deleteMemory(
  id: string, opts?: { hard?: boolean; dismiss?: boolean; }
): Promise<{ ok?: boolean; }> {
  const params = new URLSearchParams(); if (opts?.hard) params.set('hard', '1'); if (opts?.dismiss) params.set('dismiss', '1'); const qs = params.toString(); return api<{ ok?: boolean; }>(`/api/memory/${encodeURIComponent(id)}${qs ? `?${qs}` : ''}`, { method: 'DELETE' });
}
export async function fetchMemoryIndex(opts: { scope?: 'global'; botId?: string; }): Promise<MemoryIndexDoc> {
  const params = new URLSearchParams(); if (opts.botId) params.set('botId', opts.botId); else params.set('scope', opts.scope || 'global'); return api<MemoryIndexDoc>(`/api/memory/index?${params.toString()}`);
}
export async function saveMemoryIndex(body: { scope?: 'global'; botId?: string; content: string; }): Promise<MemoryIndexDoc> {
  return api<MemoryIndexDoc>('/api/memory/index', { method: 'PUT', body });
}
export async function fetchMemoryStatus(botId?: string): Promise<MemoryStatus> {
  const qs = botId ? `?botId=${encodeURIComponent(botId)}` : ''; return api<MemoryStatus>(`/api/memory/status${qs}`);
}
export async function triggerMemoryDream(botId?: string): Promise<MemoryDreamResponse> {
  return api<MemoryDreamResponse>('/api/memory/dream', { method: 'POST', body: botId ? { botId } : {} });
}
export async function triggerMemoryReindex(): Promise<MemoryReindexResponse> { return api<MemoryReindexResponse>('/api/memory/reindex', { method: 'POST', body: {} }); }
export async function importFromMagpie(body: { mode: 'bots_only' | 'all'; botId?: string; }): Promise<MemoryImportResponse> {
  return api<MemoryImportResponse>('/api/memory/import/magpie', { method: 'POST', body });
}
export interface PortableMemoryImportPayload {
  raw: string;
  source: MemoryImportSource | string;
  strategy: MemoryImportStrategy;
  scope?: 'global' | 'bot';
  botId?: string;
}
export async function previewMemoryImport(body: PortableMemoryImportPayload): Promise<MemoryImportPreviewResponse> {
  return api<MemoryImportPreviewResponse>('/api/memory/import/preview', { method: 'POST', body });
}
export async function commitMemoryImport(body: PortableMemoryImportPayload): Promise<MemoryImportCommitResponse> {
  return api<MemoryImportCommitResponse>('/api/memory/import/commit', { method: 'POST', body });
}
export async function rollbackMemoryImport(snapshotId: string): Promise<MemoryImportRollbackResponse> {
  return api<MemoryImportRollbackResponse>('/api/memory/import/rollback', { method: 'POST', body: { snapshotId } });
}
export async function fetchLocalEmbedStatus(peerId?: string): Promise<LocalEmbedStatus> { return api<LocalEmbedStatus>(withPeerQuery('/api/memory/local-embed', peerId)); }
export async function installLocalEmbed(body: { modelId: string; mirrorUrl?: string; activate?: boolean; }, peerId?: string): Promise<LocalEmbedStatus> {
  const payload: { modelId: string; mirrorUrl?: string; activate: boolean; } = { modelId: body.modelId, activate: body.activate ?? true }; if (body.mirrorUrl?.trim()) { payload.mirrorUrl = body.mirrorUrl.trim(); } return api<LocalEmbedStatus>(withPeerQuery('/api/memory/local-embed/install', peerId), { method: 'POST', body: payload });
}
export async function cancelLocalEmbedInstall(peerId?: string): Promise<{ ok?: boolean; cancelled?: boolean; status: LocalEmbedStatus; }> {
  return api<{ ok?: boolean; cancelled?: boolean; status: LocalEmbedStatus; }>(withPeerQuery('/api/memory/local-embed/cancel', peerId), { method: 'POST', body: {} });
}
export async function uninstallLocalEmbed(body: { modelId?: string; removeRuntime?: boolean; }, peerId?: string): Promise<LocalEmbedStatus> {
  return api<LocalEmbedStatus>(withPeerQuery('/api/memory/local-embed/uninstall', peerId), { method: 'POST', body });
}
export async function stopLocalEmbedServer(peerId?: string): Promise<{ ok?: boolean; stopped?: boolean; status: LocalEmbedStatus; }> {
  return api<{ ok?: boolean; stopped?: boolean; status: LocalEmbedStatus; }>(withPeerQuery('/api/memory/local-embed/stop', peerId), { method: 'POST', body: {} });
}
