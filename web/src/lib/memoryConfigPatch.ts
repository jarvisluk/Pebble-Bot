import type { MemoryConfig, MemoryEmbeddingConfig } from '../types';
import {
  DEFAULT_LOCAL_EMBED_IDLE_SEC,
  DEFAULT_LOCAL_EMBED_MODEL,
  MAX_LOCAL_EMBED_IDLE_SEC,
  resolveMemoryEmbedMode,
  type MemoryEmbedMode,
} from './localEmbed.ts';

export interface MemoryConfigDraft {
  coexistence: 'auto' | 'isolated';
  dreamEnabled: boolean;
  dreamDailyAt: string;
  dreamMinMsgs: string;
  embedMode: MemoryEmbedMode;
  embedLocalModel: string;
  embedIdleSec: string;
  embedMirrorUrl: string;
  embedBaseUrl: string;
  embedModel: string;
  embedApiKey: string;
  snapshotMaxChars: string;
  disableClaudeAuto: boolean;
}

export interface MemoryConfigBaseState {
  coexistence: 'auto' | 'isolated';
  dreamEnabled: boolean;
  dreamDailyAt: string;
  dreamMinMsgs: string;
  embedMode: MemoryEmbedMode;
  embedLocalModel: string;
  embedIdleSec: string;
  embedMirrorUrl: string;
  embedBaseUrl: string;
  embedModel: string;
  hasSavedEmbedKey: boolean;
  snapshotMaxChars: string;
  disableClaudeAuto: boolean;
}

export function resolveMemoryBaseState(baseCfg?: MemoryConfig | null): MemoryConfigBaseState {
  const cfg = baseCfg ?? {};
  return {
    coexistence: cfg.coexistence === 'isolated' ? 'isolated' : 'auto',
    dreamEnabled: cfg.dream?.enabled ?? true,
    dreamDailyAt: cfg.dream?.dailyAt || '03:00',
    dreamMinMsgs:
      typeof cfg.dream?.minNewMessages === 'number' && cfg.dream.minNewMessages > 0
        ? String(cfg.dream.minNewMessages)
        : '',
    embedMode: resolveMemoryEmbedMode(cfg.embedding),
    embedLocalModel: (cfg.embedding?.localModel || DEFAULT_LOCAL_EMBED_MODEL).trim(),
    embedIdleSec:
      typeof cfg.embedding?.idleTimeoutSec === 'number' && cfg.embedding.idleTimeoutSec > 0
        ? String(cfg.embedding.idleTimeoutSec)
        : String(DEFAULT_LOCAL_EMBED_IDLE_SEC),
    embedMirrorUrl: (cfg.embedding?.mirrorUrl || '').trim(),
    embedBaseUrl: (cfg.embedding?.baseUrl || '').trim(),
    embedModel: (cfg.embedding?.model || '').trim(),
    hasSavedEmbedKey: Boolean(cfg.embedding?.hasApiKey || cfg.embedding?.apiKey),
    snapshotMaxChars:
      typeof cfg.snapshotMaxChars === 'number' && cfg.snapshotMaxChars > 0
        ? String(cfg.snapshotMaxChars)
        : '',
    disableClaudeAuto: cfg.disableClaudeAutoMemory ?? true,
  };
}

export function isMemoryEmbeddingDirty(
  base: Pick<
    MemoryConfigBaseState,
    'embedMode' | 'embedLocalModel' | 'embedIdleSec' | 'embedMirrorUrl' | 'embedBaseUrl' | 'embedModel'
  >,
  draft: Pick<
    MemoryConfigDraft,
    'embedMode' | 'embedLocalModel' | 'embedIdleSec' | 'embedMirrorUrl' | 'embedBaseUrl' | 'embedModel' | 'embedApiKey'
  >,
): boolean {
  if (draft.embedMode !== base.embedMode) return true;
  if (draft.embedMode === 'local') {
    return (
      (draft.embedLocalModel.trim() || DEFAULT_LOCAL_EMBED_MODEL) !== base.embedLocalModel ||
      draft.embedIdleSec.trim() !== base.embedIdleSec ||
      draft.embedMirrorUrl.trim() !== base.embedMirrorUrl
    );
  }
  if (draft.embedMode === 'custom') {
    return (
      draft.embedBaseUrl.trim() !== base.embedBaseUrl ||
      draft.embedModel.trim() !== base.embedModel ||
      draft.embedApiKey.trim() !== ''
    );
  }
  return false;
}

export type BuildMemoryConfigPatchResult =
  | { ok: true; payload: MemoryConfig }
  | { ok: false; errorKey: 'memLocalIdleRangeErr' };

export function buildMemoryConfigPatch(
  baseCfg: MemoryConfig | null | undefined,
  draft: MemoryConfigDraft,
): BuildMemoryConfigPatchResult {
  const cfg = baseCfg ?? {};
  const base = resolveMemoryBaseState(cfg);
  const embeddingChanged = isMemoryEmbeddingDirty(base, draft);

  let embeddingPayload: MemoryEmbeddingConfig | undefined;
  if (embeddingChanged) {
    if (draft.embedMode === 'off') {
      embeddingPayload = {
        enabled: false,
        provider: cfg.embedding?.provider === 'local' ? 'local' : 'custom',
      };
    } else if (draft.embedMode === 'local') {
      const rawIdle = draft.embedIdleSec.trim();
      const parsedIdle = rawIdle === '' ? 0 : Number.parseInt(rawIdle, 10);
      if (!Number.isFinite(parsedIdle) || parsedIdle < 0 || parsedIdle > MAX_LOCAL_EMBED_IDLE_SEC) {
        return { ok: false, errorKey: 'memLocalIdleRangeErr' };
      }
      embeddingPayload = {
        enabled: true,
        provider: 'local',
        localModel: draft.embedLocalModel.trim() || DEFAULT_LOCAL_EMBED_MODEL,
        idleTimeoutSec: parsedIdle,
        mirrorUrl: draft.embedMirrorUrl.trim(),
      };
    } else {
      embeddingPayload = {
        enabled: true,
        provider: 'custom',
        baseUrl: draft.embedBaseUrl.trim() || undefined,
        model: draft.embedModel.trim() || undefined,
        ...(draft.embedApiKey.trim() ? { apiKey: draft.embedApiKey.trim() } : {}),
      };
    }
  }

  const parsedMin = Number.parseInt(draft.dreamMinMsgs.trim(), 10);
  const parsedSnap = Number.parseInt(draft.snapshotMaxChars.trim(), 10);
  const payload: MemoryConfig = {
    enabled: cfg.enabled ?? true,
    coexistence: draft.coexistence,
    disableClaudeAutoMemory: draft.disableClaudeAuto,
    ...(Number.isFinite(parsedSnap) && parsedSnap > 0 ? { snapshotMaxChars: parsedSnap } : {}),
    dream: {
      enabled: draft.dreamEnabled,
      dailyAt: draft.dreamDailyAt.trim() || undefined,
      ...(Number.isFinite(parsedMin) && parsedMin > 0 ? { minNewMessages: parsedMin } : {}),
    },
    ...(embeddingPayload ? { embedding: embeddingPayload } : {}),
  };

  return { ok: true, payload };
}
