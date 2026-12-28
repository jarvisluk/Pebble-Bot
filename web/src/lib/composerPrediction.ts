import type { BotStatus, ChatMessage, ComposerPrediction } from '../types';

export interface ResolveComposerPredictionInput {
  enabled: boolean;
  activeBot?: BotStatus | null;
  draft: string;
  attachmentCount: number;
  running: boolean;
  voiceActive?: boolean;
  latestVisibleMessage?: Pick<ChatMessage, 'id' | 'role'> | null;
}

export function findLatestVisibleMessage(messages?: readonly ChatMessage[] | null): ChatMessage | null {
  if (!messages || messages.length === 0) return null;
  for (let i = messages.length - 1; i >= 0; i -= 1) {
    const m = messages[i];
    if (!m) continue;
    if (m.role === 'internal' || m.role === 'context_rotation') continue;
    return m;
  }
  return null;
}

export function resolveActiveComposerPrediction(input: ResolveComposerPredictionInput): string {
  if (!input.enabled) return '';
  if (input.draft.length > 0 || input.attachmentCount > 0 || input.voiceActive) return '';
  const bot = input.activeBot;
  if (!bot) return '';
  if (input.running || bot.busy || bot.compacting || (bot.queued ?? 0) > 0) return '';

  const pred = bot.composerPrediction;
  const text = (pred?.text || '').trim();
  if (!text) return '';

  const predSessionId = (pred?.sessionId || '').trim();
  const activeSessionId = (bot.session?.id || '').trim();
  if (predSessionId && activeSessionId && predSessionId !== activeSessionId) {
    return '';
  }

  const latest = input.latestVisibleMessage;
  if (latest) {
    if (latest.role !== 'assistant') {
      return '';
    }
    const predMsgId = (pred?.messageId || '').trim();
    if (predMsgId && latest.id && latest.id !== predMsgId) {
      return '';
    }
  }

  return text;
}

export interface TabAcceptCheckInput {
  key: string;
  shiftKey: boolean;
  metaKey: boolean;
  ctrlKey: boolean;
  altKey: boolean;
  isComposing: boolean;
  acOpen: boolean;
  draft: string;
  ghostPrediction: string;
}

export function shouldAcceptPredictionOnTab(input: TabAcceptCheckInput): boolean {
  if (input.key !== 'Tab') return false;
  if (input.shiftKey || input.metaKey || input.ctrlKey || input.altKey) return false;
  if (input.isComposing || input.acOpen) return false;
  if (input.draft.length > 0) return false;
  return input.ghostPrediction.trim().length > 0;
}

export function applyComposerPredictionEvent(
  prevBots: BotStatus[],
  payload?: Partial<ComposerPrediction> | null,
  eventBotId?: string
): BotStatus[] {
  const bid = (payload?.botId || eventBotId || '').trim();
  if (!bid) return prevBots;
  const idx = prevBots.findIndex((b) => b.id === bid);
  if (idx < 0) return prevBots;

  const curBot = prevBots[idx];
  const curPred = curBot.composerPrediction;
  const curEpoch = curPred?.epoch ?? 0;
  const nextEpoch = typeof payload?.epoch === 'number' && Number.isFinite(payload.epoch) ? payload.epoch : 0;
  if (nextEpoch > 0 && curEpoch > 0 && nextEpoch < curEpoch) {
    return prevBots;
  }

  const nextText = typeof payload?.text === 'string' ? payload.text.trim() : '';
  const nextPred: ComposerPrediction | undefined = nextText
    ? {
        botId: bid,
        sessionId: typeof payload?.sessionId === 'string' ? payload.sessionId : undefined,
        messageId: typeof payload?.messageId === 'string' ? payload.messageId : undefined,
        text: nextText,
        epoch: nextEpoch || undefined,
        createdAt: typeof payload?.createdAt === 'string' ? payload.createdAt : undefined,
      }
    : undefined;

  if (
    curPred?.text === nextPred?.text &&
    curPred?.messageId === nextPred?.messageId &&
    curPred?.sessionId === nextPred?.sessionId &&
    curPred?.epoch === nextPred?.epoch
  ) {
    return prevBots;
  }

  const copy = [...prevBots];
  copy[idx] = { ...curBot, composerPrediction: nextPred };
  return copy;
}

export function clearStaleComposerPredictionOnMessage(
  prevBots: BotStatus[],
  msg?: Pick<ChatMessage, 'id' | 'botId' | 'role'> | null
): BotStatus[] {
  if (!msg?.botId) return prevBots;
  if (msg.role === 'internal' || msg.role === 'context_rotation') return prevBots;
  const idx = prevBots.findIndex((b) => b.id === msg.botId);
  if (idx < 0) return prevBots;
  const curBot = prevBots[idx];
  const pred = curBot.composerPrediction;
  if (!pred) return prevBots;
  if (msg.role === 'assistant' && pred.messageId && pred.messageId === msg.id) {
    return prevBots;
  }
  const copy = [...prevBots];
  copy[idx] = { ...curBot, composerPrediction: undefined };
  return copy;
}
