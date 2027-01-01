import type { BackgroundModelConfig, BotStatus, ChatMessage, ComposerPrediction, ComposerPredictionTriggerResponse, SettingsData } from '../types';

export const COMPOSER_PRED_BG_HINT_DISMISSED_KEY = 'bothub.composerPredBgHintDismissed';
export const COMPOSER_PREDICTION_TRIGGER_DEBOUNCE_MS = 350;
const MAX_COMPOSER_PREDICTION_TRIGGER_KEYS = 512;

export const defaultComposerPredictionEpochs = new Map<string, number>();

export function resetComposerPredictionEpochs(epochMap: Map<string, number> = defaultComposerPredictionEpochs): void {
  epochMap.clear();
}

export function recordComposerPredictionEpoch(
  botId: string,
  epoch?: number,
  epochMap: Map<string, number> = defaultComposerPredictionEpochs,
): void {
  const bid = botId.trim();
  if (!bid || typeof epoch !== 'number' || !Number.isFinite(epoch) || epoch <= 0) return;
  const cur = epochMap.get(bid) ?? 0;
  if (epoch > cur) {
    epochMap.set(bid, epoch);
  }
}

export function isBackgroundModelConfigured(
  cfg?: Pick<BackgroundModelConfig, 'configured' | 'effectiveLabel'> | null,
): boolean {
  if (!cfg) return false;
  return Boolean(cfg.configured || (cfg.effectiveLabel || '').trim());
}

export interface ResolveComposerPredictionInput {
  enabled: boolean;
  activeBot?: BotStatus | null;
  draft: string;
  isComposing?: boolean;
  attachmentCount: number;
  running: boolean;
  voiceActive?: boolean;
  hasPendingInteraction?: boolean;
  latestVisibleMessage?: Pick<ChatMessage, 'id' | 'role' | 'card' | 'nextSteps'> | null;
}

export interface ComposerPredictionBgModelHintInput {
  allowComposerPrediction: boolean;
  settings?: Pick<SettingsData, 'composerPredictionsEnabled' | 'backgroundModel'> | null;
  activeBot?: BotStatus | null;
  draft: string;
  isComposing?: boolean;
  attachmentCount: number;
  running: boolean;
  voiceActive?: boolean;
  pendingForward?: boolean;
  hasPendingInteraction?: boolean;
  latestVisibleMessage?: Pick<ChatMessage, 'id' | 'role' | 'card' | 'nextSteps'> | null;
  dismissed: boolean;
}

export function isImeComposingKeyEvent(
  e: { isComposing?: boolean; key?: string; keyCode?: number },
  composingState: boolean = false,
): boolean {
  return Boolean(composingState || e.isComposing || e.key === 'Process' || e.keyCode === 229);
}

export function isPendingInteractiveChatCard(card?: ChatMessage['card'] | null): boolean {
  if (!card) return false;
  const status = (card.status || '').trim();
  if (status && status !== 'pending') return false;
  return Boolean(
    (card.actions && card.actions.length > 0) ||
      (card.options && card.options.length > 0) ||
      (card.settings && card.settings.length > 0) ||
      (card.items && card.items.length > 0),
  );
}

export function hasPendingNextSteps(msg?: Pick<ChatMessage, 'nextSteps'> | null): boolean {
  if (!msg?.nextSteps) return false;
  return (msg.nextSteps.options?.length ?? 0) > 0 && !(msg.nextSteps.selectedOptionId || '').trim();
}

export function hasPendingChatCardInCurrentTurn(
  messages?: readonly ChatMessage[] | null,
  sessionId?: string | null,
): boolean {
  if (!messages || messages.length === 0) return false;
  const sid = (sessionId || '').trim();
  for (let i = messages.length - 1; i >= 0; i -= 1) {
    const m = messages[i];
    if (!m) continue;
    if (m.role === 'internal' || m.role === 'context_rotation') continue;
    if (sid && m.sessionId && m.sessionId.trim() && m.sessionId.trim() !== sid) continue;
    if (m.role === 'user') break;
    if (m.role === 'card' && isPendingInteractiveChatCard(m.card)) {
      return true;
    }
  }
  return false;
}

export function hasPendingInteractionForBot(opts: {
  botId?: string | null;
  sessionId?: string | null;
  messages?: readonly ChatMessage[] | null;
  latestVisibleMessage?: Pick<ChatMessage, 'role' | 'card' | 'nextSteps'> | null;
  approvals?: readonly { botId?: string | null }[] | null;
  questions?: readonly { botId?: string | null }[] | null;
  secrets?: readonly { botId?: string | null }[] | null;
  takeovers?: readonly { botId?: string | null }[] | null;
}): boolean {
  const bid = (opts.botId || '').trim();
  if (bid) {
    if (opts.approvals?.some((item) => (item.botId || '').trim() === bid)) return true;
    if (opts.questions?.some((item) => (item.botId || '').trim() === bid)) return true;
    if (opts.secrets?.some((item) => (item.botId || '').trim() === bid)) return true;
    if (opts.takeovers?.some((item) => (item.botId || '').trim() === bid)) return true;
  }
  if (opts.latestVisibleMessage?.role === 'card' && isPendingInteractiveChatCard(opts.latestVisibleMessage.card)) {
    return true;
  }
  if (hasPendingNextSteps(opts.latestVisibleMessage)) return true;
  if (hasPendingChatCardInCurrentTurn(opts.messages, opts.sessionId)) return true;
  return false;
}

export function clearComposerPredictionForBots(
  prevBots: BotStatus[],
  botIds: Iterable<string>,
): BotStatus[] {
  const targets = new Set<string>();
  for (const raw of botIds) {
    const id = raw.trim();
    if (id) targets.add(id);
  }
  if (targets.size === 0) return prevBots;
  let copy: BotStatus[] | null = null;
  for (let i = 0; i < prevBots.length; i += 1) {
    const b = prevBots[i];
    if (!b.composerPrediction || !targets.has(b.id)) continue;
    if (!copy) copy = [...prevBots];
    copy[i] = { ...b, composerPrediction: undefined };
  }
  return copy ?? prevBots;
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
  if (input.draft.length > 0 || input.isComposing || input.attachmentCount > 0 || input.voiceActive) return '';
  if (input.hasPendingInteraction) return '';
  const bot = input.activeBot;
  if (!bot) return '';
  if (input.running || bot.busy || bot.compacting || (bot.queued ?? 0) > 0) return '';

  const pred = bot.composerPrediction;
  const text = (pred?.text || '').trim();
  if (!text) return '';

  const predSessionId = (pred?.sessionId || '').trim();
  const activeSessionId = (bot.session?.id || bot.session?.sessionId || '').trim();
  if (predSessionId && activeSessionId && predSessionId !== activeSessionId) {
    return '';
  }

  const latest = input.latestVisibleMessage;
  if (latest) {
    if (latest.role !== 'assistant') {
      return '';
    }
    if (hasPendingNextSteps(latest)) {
      return '';
    }
    const predMsgId = (pred?.messageId || '').trim();
    if (predMsgId && latest.id && latest.id !== predMsgId) {
      return '';
    }
  }

  return text;
}

export function shouldShowComposerPredictionBgModelHint(input: ComposerPredictionBgModelHintInput): boolean {
  if (!input.allowComposerPrediction || input.dismissed || input.pendingForward) return false;
  if (!input.settings) return false;
  if (input.settings.composerPredictionsEnabled === false) return false;
  if (isBackgroundModelConfigured(input.settings.backgroundModel)) return false;
  if (input.draft.length > 0 || input.isComposing || input.attachmentCount > 0 || input.voiceActive) return false;
  const bot = input.activeBot;
  if (!bot) return false;
  if (input.running || bot.busy || bot.compacting || (bot.queued ?? 0) > 0) return false;
  if ((bot.composerPrediction?.text || '').trim()) return false;
  return input.latestVisibleMessage?.role === 'assistant';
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

export interface EscapeDismissCheckInput {
  key: string;
  isComposing: boolean;
  acOpen: boolean;
  hasReplyOrForward: boolean;
  draft: string;
  ghostPrediction: string;
}

export function shouldDismissPredictionOnEscape(input: EscapeDismissCheckInput): boolean {
  if (input.key !== 'Escape') return false;
  if (input.isComposing || input.acOpen || input.hasReplyOrForward) return false;
  if (input.draft.length > 0) return false;
  return input.ghostPrediction.trim().length > 0;
}

export function reconcileBotComposerPrediction(
  bot: BotStatus,
  epochMap: Map<string, number> = defaultComposerPredictionEpochs,
): BotStatus {
  const bid = (bot.id || '').trim();
  if (!bid) return bot;
  const trackedEpoch = epochMap.get(bid) ?? 0;
  const pred = bot.composerPrediction;
  if (!pred) return bot;
  const predEpoch = typeof pred.epoch === 'number' && Number.isFinite(pred.epoch) ? pred.epoch : 0;
  if (predEpoch > 0 && trackedEpoch > 0 && predEpoch < trackedEpoch) {
    return { ...bot, composerPrediction: undefined };
  }
  if (predEpoch > trackedEpoch) {
    epochMap.set(bid, predEpoch);
  }
  return bot;
}

export function reconcileBotsComposerPredictions(
  bots: BotStatus[],
  epochMap: Map<string, number> = defaultComposerPredictionEpochs,
): BotStatus[] {
  let changed = false;
  const next = bots.map((b) => {
    const r = reconcileBotComposerPrediction(b, epochMap);
    if (r !== b) changed = true;
    return r;
  });
  return changed ? next : bots;
}

export function optimisticClearComposerPrediction(
  prevBots: BotStatus[],
  botId: string,
  epochMap: Map<string, number> = defaultComposerPredictionEpochs,
): BotStatus[] {
  const bid = botId.trim();
  if (!bid) return prevBots;
  const idx = prevBots.findIndex((b) => b.id === bid);
  if (idx < 0) return prevBots;
  const curBot = prevBots[idx];
  const curEpoch = Math.max(curBot.composerPrediction?.epoch ?? 0, epochMap.get(bid) ?? 0);
  if (curEpoch > 0) {
    epochMap.set(bid, curEpoch + 1);
  }
  if (!curBot.composerPrediction) return prevBots;
  const copy = [...prevBots];
  copy[idx] = { ...curBot, composerPrediction: undefined };
  return copy;
}

export function applyComposerPredictionEvent(
  prevBots: BotStatus[],
  payload?: Partial<ComposerPrediction> | null,
  eventBotId?: string,
  epochMap: Map<string, number> = defaultComposerPredictionEpochs,
): BotStatus[] {
  const bid = (payload?.botId || eventBotId || '').trim();
  if (!bid) return prevBots;
  const idx = prevBots.findIndex((b) => b.id === bid);
  if (idx < 0) return prevBots;

  const curBot = prevBots[idx];
  const curPred = curBot.composerPrediction;
  const curEpoch = Math.max(curPred?.epoch ?? 0, epochMap.get(bid) ?? 0);
  const nextEpoch = typeof payload?.epoch === 'number' && Number.isFinite(payload.epoch) ? payload.epoch : 0;
  if (nextEpoch > 0 && curEpoch > 0 && nextEpoch < curEpoch) {
    return prevBots;
  }
  if (nextEpoch > curEpoch) {
    epochMap.set(bid, nextEpoch);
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
  msg?: Pick<ChatMessage, 'id' | 'botId' | 'role'> | null,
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

export interface ComposerPredictionTriggerTarget {
  botId: string;
  sessionId: string;
  messageId: string;
  key: string;
}

export interface ComposerPredictionTriggerState {
  enabled: boolean;
  backgroundModelConfigured?: boolean;
  viewingChat: boolean;
  pageVisible: boolean;
  composerEmpty: boolean;
  activeBot?: BotStatus | null;
  latestVisibleMessage?: Pick<ChatMessage, 'id' | 'role' | 'sessionId' | 'text' | 'card' | 'nextSteps'> | null;
  hasPendingOutbox?: boolean;
  hasPendingInteraction?: boolean;
}

export function buildComposerPredictionTriggerKey(
  botId: string,
  sessionId?: string | null,
  messageId?: string | null,
): string {
  const bid = botId.trim();
  const mid = (messageId || '').trim();
  if (!bid || !mid) return '';
  const sid = (sessionId || '').trim();
  return `${bid}\u0000${sid}\u0000${mid}`;
}

export function resolveBotSessionId(
  bot?: Pick<BotStatus, 'session'> | null,
  latestMessage?: Pick<ChatMessage, 'sessionId'> | null,
): string {
  return (bot?.session?.id || bot?.session?.sessionId || latestMessage?.sessionId || '').trim();
}

export function hasMatchingComposerPrediction(
  bot: Pick<BotStatus, 'composerPrediction' | 'session'> | null | undefined,
  sessionId: string,
  messageId: string,
): boolean {
  const pred = bot?.composerPrediction;
  if (!pred || !(pred.text || '').trim()) return false;
  const predSid = (pred.sessionId || '').trim();
  if (predSid && sessionId && predSid !== sessionId) return false;
  const predMid = (pred.messageId || '').trim();
  if (predMid && messageId && predMid !== messageId) return false;
  return true;
}

export function resolveLatestVisibleMessageForTrigger(
  messages?: readonly ChatMessage[] | null,
  fallbackLastMessage?: ChatMessage | null,
  opts?: { detached?: boolean; messagesLoading?: boolean },
): ChatMessage | null {
  const isVisible = (m?: ChatMessage | null): m is ChatMessage =>
    Boolean(m && m.role !== 'internal' && m.role !== 'context_rotation');

  if (opts?.detached) {
    return isVisible(fallbackLastMessage) ? fallbackLastMessage : null;
  }
  const fromMessages = findLatestVisibleMessage(messages);
  if (fromMessages) return fromMessages;
  if (opts?.messagesLoading) return null;
  return isVisible(fallbackLastMessage) ? fallbackLastMessage : null;
}

export function collectComposerPredictionDismissTargets(
  bot?: Pick<BotStatus, 'id' | 'session' | 'composerPrediction'> | null,
  latestVisibleMessage?: Pick<ChatMessage, 'id' | 'role' | 'sessionId'> | null,
): Array<{ botId: string; sessionId: string; messageId: string }> {
  const botId = (bot?.id || '').trim();
  if (!botId) return [];
  const out: Array<{ botId: string; sessionId: string; messageId: string }> = [];
  const seen = new Set<string>();
  const push = (sessionId: string, messageId: string) => {
    const mid = messageId.trim();
    if (!mid) return;
    const sid = sessionId.trim();
    const key = buildComposerPredictionTriggerKey(botId, sid, mid);
    if (!key || seen.has(key)) return;
    seen.add(key);
    out.push({ botId, sessionId: sid, messageId: mid });
  };

  const activeSid = resolveBotSessionId(bot, latestVisibleMessage);
  const predSid = (bot?.composerPrediction?.sessionId || '').trim();
  const predMid = (bot?.composerPrediction?.messageId || '').trim();
  const latestMid = latestVisibleMessage?.role === 'assistant' ? (latestVisibleMessage.id || '').trim() : '';

  if (predMid) {
    push(predSid || activeSid, predMid);
    if (activeSid && predSid && activeSid !== predSid) {
      push(activeSid, predMid);
    }
  }
  if (latestMid) {
    push(activeSid || predSid, latestMid);
  }
  return out;
}

export function resolveComposerPredictionTriggerTarget(
  state: ComposerPredictionTriggerState,
): ComposerPredictionTriggerTarget | null {
  if (!state.enabled) return null;
  if (state.backgroundModelConfigured === false) return null;
  if (!state.viewingChat || !state.pageVisible) return null;
  if (!state.composerEmpty) return null;
  if (state.hasPendingOutbox) return null;
  if (state.hasPendingInteraction) return null;

  const bot = state.activeBot;
  const botId = (bot?.id || '').trim();
  if (!bot || !botId) return null;
  if (bot.busy || bot.compacting || (bot.queued ?? 0) > 0) return null;

  const latest = state.latestVisibleMessage;
  if (!latest || latest.role !== 'assistant') return null;
  if (hasPendingNextSteps(latest)) return null;
  const messageId = (latest.id || '').trim();
  if (!messageId) return null;
  if (typeof latest.text === 'string') {
    const trimmed = latest.text.trim();
    if (!trimmed || trimmed.toUpperCase() === 'NO_REPLY') return null;
  }

  const botSessionId = (bot.session?.id || bot.session?.sessionId || '').trim();
  const msgSessionId = (latest.sessionId || '').trim();
  if (botSessionId && msgSessionId && botSessionId !== msgSessionId) {
    return null;
  }
  const sessionId = botSessionId || msgSessionId;

  if (hasMatchingComposerPrediction(bot, sessionId, messageId)) {
    return null;
  }

  const key = buildComposerPredictionTriggerKey(botId, sessionId, messageId);
  if (!key) return null;
  return { botId, sessionId, messageId, key };
}

function addBoundedSetKey(set: Set<string>, key: string, maxSize: number): void {
  if (!key) return;
  if (set.has(key)) {
    set.delete(key);
  }
  set.add(key);
  while (set.size > maxSize) {
    const oldest = set.values().next().value;
    if (oldest === undefined) break;
    set.delete(oldest);
  }
}

function isTransientSkippedTriggerReason(status?: string, reason?: string): boolean {
  if ((status || '').trim().toLowerCase() !== 'skipped') return false;
  const r = (reason || '').trim().toLowerCase();
  return r === 'busy' || r === 'generating' || r === 'running' || r === 'in_progress' || r === 'lane_busy' || r === 'peer_unreachable';
}

export interface ComposerPredictionTriggerControllerOpts {
  debounceMs?: number;
  now?: () => number;
  setTimer?: (fn: () => void, ms: number) => unknown;
  clearTimer?: (handle: unknown) => void;
  trigger: (
    botId: string,
    sessionId: string,
    signal?: AbortSignal,
  ) => Promise<ComposerPredictionTriggerResponse | null | undefined>;
  onPrediction?: (botId: string, prediction: ComposerPrediction) => void;
  isUnsupportedError?: (err: unknown) => boolean;
}

export class ComposerPredictionTriggerController {
  private readonly debounceMs: number;
  private readonly now: () => number;
  private readonly setTimer: (fn: () => void, ms: number) => unknown;
  private readonly clearTimer: (handle: unknown) => void;
  private readonly trigger: ComposerPredictionTriggerControllerOpts['trigger'];
  private readonly onPrediction?: (botId: string, prediction: ComposerPrediction) => void;
  private readonly isUnsupportedError?: (err: unknown) => boolean;

  private prevBotId = '';
  private prevViewingChat = false;
  private prevPageVisible = false;
  private prevComposerEmpty = false;
  private prevEnabled: boolean | null = null;
  private debounceUntil = 0;

  private pendingTimer: unknown = null;
  private pendingKey = '';
  private inFlightKey = '';
  private inFlightController: AbortController | null = null;

  private readonly handledKeys = new Set<string>();
  private readonly dismissedKeys = new Set<string>();
  private unsupported = false;

  constructor(opts: ComposerPredictionTriggerControllerOpts) {
    this.debounceMs = opts.debounceMs ?? COMPOSER_PREDICTION_TRIGGER_DEBOUNCE_MS;
    this.now = opts.now ?? (() => Date.now());
    this.setTimer = opts.setTimer ?? ((fn, ms) => globalThis.setTimeout(fn, ms));
    this.clearTimer = opts.clearTimer ?? ((handle) => globalThis.clearTimeout(handle as ReturnType<typeof setTimeout>));
    this.trigger = opts.trigger;
    this.onPrediction = opts.onPrediction;
    this.isUnsupportedError = opts.isUnsupportedError;
  }

  private cancelPending(): void {
    if (this.pendingTimer !== null) {
      this.clearTimer(this.pendingTimer);
      this.pendingTimer = null;
    }
    this.pendingKey = '';
  }

  private abortInFlight(): void {
    if (this.inFlightController) {
      this.inFlightController.abort();
      this.inFlightController = null;
    }
    this.inFlightKey = '';
  }

  private isKeyDismissed(botId: string, sessionId: string, messageId: string): boolean {
    const exact = buildComposerPredictionTriggerKey(botId, sessionId, messageId);
    if (exact && this.dismissedKeys.has(exact)) return true;
    if (sessionId) {
      const wildcardSession = buildComposerPredictionTriggerKey(botId, '', messageId);
      if (wildcardSession && this.dismissedKeys.has(wildcardSession)) return true;
    }
    return false;
  }

  private isKeyHandled(botId: string, sessionId: string, messageId: string): boolean {
    const exact = buildComposerPredictionTriggerKey(botId, sessionId, messageId);
    if (exact && this.handledKeys.has(exact)) return true;
    return false;
  }

  markDismissed(botId: string, sessionId?: string | null, messageId?: string | null): void {
    const key = buildComposerPredictionTriggerKey(botId, sessionId, messageId);
    if (!key) return;
    addBoundedSetKey(this.dismissedKeys, key, MAX_COMPOSER_PREDICTION_TRIGGER_KEYS);
    if (this.pendingKey === key) {
      this.cancelPending();
    }
    if (this.inFlightKey === key) {
      this.abortInFlight();
    }
  }

  markServerCleared(botId: string, sessionId?: string | null, messageId?: string | null): void {
    const key = buildComposerPredictionTriggerKey(botId, sessionId, messageId);
    if (!key) return;
    addBoundedSetKey(this.handledKeys, key, MAX_COMPOSER_PREDICTION_TRIGGER_KEYS);
    if (this.pendingKey === key) {
      this.cancelPending();
    }
    if (this.inFlightKey === key) {
      this.abortInFlight();
    }
  }

  pause(): void {
    this.cancelPending();
    this.abortInFlight();
    this.prevViewingChat = false;
  }

  reset(): void {
    this.cancelPending();
    this.abortInFlight();
    this.handledKeys.clear();
    this.dismissedKeys.clear();
    this.unsupported = false;
    this.prevBotId = '';
    this.prevViewingChat = false;
    this.prevPageVisible = false;
    this.prevComposerEmpty = false;
    this.prevEnabled = null;
    this.debounceUntil = 0;
  }

  dispose(): void {
    this.cancelPending();
    this.abortInFlight();
  }

  update(state: ComposerPredictionTriggerState): void {
    const nowMs = this.now();
    const curBotId = (state.activeBot?.id || '').trim();
    const curViewingChat = Boolean(state.viewingChat);
    const curPageVisible = Boolean(state.pageVisible);
    const curComposerEmpty = Boolean(state.composerEmpty);
    const curEnabled = Boolean(state.enabled);

    if (curEnabled && this.prevEnabled === false) {
      this.handledKeys.clear();
    }
    this.prevEnabled = curEnabled;

    const botChanged = curBotId !== this.prevBotId;
    const enteredChat = curViewingChat && !this.prevViewingChat;
    const becameVisible = curPageVisible && !this.prevPageVisible;
    const becameEmpty = curComposerEmpty && !this.prevComposerEmpty;

    this.prevBotId = curBotId;
    this.prevViewingChat = curViewingChat;
    this.prevPageVisible = curPageVisible;
    this.prevComposerEmpty = curComposerEmpty;

    const needsDebounceReset = botChanged || enteredChat || becameVisible || becameEmpty;
    if (needsDebounceReset) {
      this.debounceUntil = nowMs + this.debounceMs;
    }

    const target = this.unsupported ? null : resolveComposerPredictionTriggerTarget(state);
    if (!target || this.isKeyDismissed(target.botId, target.sessionId, target.messageId) || this.isKeyHandled(target.botId, target.sessionId, target.messageId)) {
      this.cancelPending();
      if (botChanged || !curViewingChat || !curPageVisible || !curEnabled || (target && this.inFlightKey === target.key)) {
        this.abortInFlight();
      }
      return;
    }

    if (this.inFlightKey === target.key) {
      this.cancelPending();
      return;
    }

    if (this.inFlightKey && this.inFlightKey !== target.key) {
      this.abortInFlight();
    }

    const delayMs = Math.max(0, this.debounceUntil - nowMs);
    if (this.pendingTimer !== null) {
      if (this.pendingKey === target.key && !needsDebounceReset) {
        return;
      }
      this.cancelPending();
    }

    if (delayMs === 0) {
      this.fire(target);
      return;
    }

    this.pendingKey = target.key;
    this.pendingTimer = this.setTimer(() => {
      this.pendingTimer = null;
      this.pendingKey = '';
      this.fire(target);
    }, delayMs);
  }

  private fire(target: ComposerPredictionTriggerTarget): void {
    if (this.unsupported) return;
    if (this.isKeyDismissed(target.botId, target.sessionId, target.messageId) || this.isKeyHandled(target.botId, target.sessionId, target.messageId)) {
      return;
    }
    if (this.inFlightKey === target.key) return;
    this.abortInFlight();

    const controller = typeof AbortController !== 'undefined' ? new AbortController() : null;
    this.inFlightKey = target.key;
    this.inFlightController = controller;

    void Promise.resolve(this.trigger(target.botId, target.sessionId, controller?.signal)).then(
      (res) => {
        if (this.inFlightController === controller) {
          this.inFlightController = null;
          this.inFlightKey = '';
        }
        if (controller?.signal.aborted) return;
        if (this.isKeyDismissed(target.botId, target.sessionId, target.messageId)) return;

        if (!isTransientSkippedTriggerReason(res?.status, res?.reason)) {
          addBoundedSetKey(this.handledKeys, target.key, MAX_COMPOSER_PREDICTION_TRIGGER_KEYS);
          if (res?.prediction) {
            const respKey = buildComposerPredictionTriggerKey(
              target.botId,
              res.prediction.sessionId || target.sessionId,
              res.prediction.messageId || target.messageId,
            );
            if (respKey) {
              addBoundedSetKey(this.handledKeys, respKey, MAX_COMPOSER_PREDICTION_TRIGGER_KEYS);
            }
          }
        }

        if (res?.prediction && (res.prediction.text || '').trim()) {
          this.onPrediction?.(target.botId, res.prediction);
        }
      },
      (err) => {
        if (this.inFlightController === controller) {
          this.inFlightController = null;
          this.inFlightKey = '';
        }
        if (controller?.signal.aborted) return;
        if (this.isUnsupportedError?.(err)) {
          this.unsupported = true;
        }
      },
    );
  }
}
