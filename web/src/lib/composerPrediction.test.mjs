import test from 'node:test';
import assert from 'node:assert/strict';
import fs from 'node:fs';
import path from 'node:path';
import { fileURLToPath } from 'node:url';
import {
  COMPOSER_PREDICTION_TRIGGER_DEBOUNCE_MS,
  ComposerPredictionTriggerController,
  applyComposerPredictionEvent,
  buildComposerPredictionTriggerKey,
  clearComposerPredictionForBots,
  clearStaleComposerPredictionOnMessage,
  collectComposerPredictionDismissTargets,
  findLatestVisibleMessage,
  hasPendingInteractionForBot,
  isBackgroundModelConfigured,
  isImeComposingKeyEvent,
  optimisticClearComposerPrediction,
  reconcileBotComposerPrediction,
  resolveActiveComposerPrediction,
  resolveComposerPredictionTriggerTarget,
  resolveLatestVisibleMessageForTrigger,
  shouldAcceptPredictionOnTab,
  shouldDismissPredictionOnEscape,
  shouldShowComposerPredictionBgModelHint,
} from './composerPrediction.ts';

test('resolveActiveComposerPrediction shows ghost text only when empty, enabled, idle, and matching latest assistant message', () => {
  const bot = {
    id: 'alpha',
    name: 'Alpha',
    busy: false,
    queued: 0,
    session: { id: 'ses_1' },
    composerPrediction: {
      botId: 'alpha',
      sessionId: 'ses_1',
      messageId: 'msg_2',
      text: '先发 staging 验证',
      epoch: 3,
    },
  };

  assert.equal(
    resolveActiveComposerPrediction({
      enabled: true,
      activeBot: bot,
      draft: '',
      attachmentCount: 0,
      running: false,
      latestVisibleMessage: { id: 'msg_2', role: 'assistant' },
    }),
    '先发 staging 验证'
  );

  // Disabled toggle hides immediately.
  assert.equal(
    resolveActiveComposerPrediction({
      enabled: false,
      activeBot: bot,
      draft: '',
      attachmentCount: 0,
      running: false,
      latestVisibleMessage: { id: 'msg_2', role: 'assistant' },
    }),
    ''
  );

  // Any typing hides immediately.
  assert.equal(
    resolveActiveComposerPrediction({
      enabled: true,
      activeBot: bot,
      draft: '好',
      attachmentCount: 0,
      running: false,
      latestVisibleMessage: { id: 'msg_2', role: 'assistant' },
    }),
    ''
  );

  // Voice recording or staged attachments hide immediately.
  assert.equal(
    resolveActiveComposerPrediction({
      enabled: true,
      activeBot: bot,
      draft: '',
      attachmentCount: 1,
      running: false,
      latestVisibleMessage: { id: 'msg_2', role: 'assistant' },
    }),
    ''
  );
  assert.equal(
    resolveActiveComposerPrediction({
      enabled: true,
      activeBot: bot,
      draft: '',
      attachmentCount: 0,
      running: false,
      voiceActive: true,
      latestVisibleMessage: { id: 'msg_2', role: 'assistant' },
    }),
    ''
  );

  // Running / busy / queued hides immediately.
  assert.equal(
    resolveActiveComposerPrediction({
      enabled: true,
      activeBot: { ...bot, busy: true },
      draft: '',
      attachmentCount: 0,
      running: true,
      latestVisibleMessage: { id: 'msg_2', role: 'assistant' },
    }),
    ''
  );

  // Stale sessionId or stale messageId is silently discarded.
  assert.equal(
    resolveActiveComposerPrediction({
      enabled: true,
      activeBot: { ...bot, session: { id: 'ses_2' } },
      draft: '',
      attachmentCount: 0,
      running: false,
      latestVisibleMessage: { id: 'msg_2', role: 'assistant' },
    }),
    ''
  );
  assert.equal(
    resolveActiveComposerPrediction({
      enabled: true,
      activeBot: bot,
      draft: '',
      attachmentCount: 0,
      running: false,
      latestVisibleMessage: { id: 'msg_3', role: 'assistant' },
    }),
    ''
  );
  assert.equal(
    resolveActiveComposerPrediction({
      enabled: true,
      activeBot: bot,
      draft: '',
      attachmentCount: 0,
      running: false,
      latestVisibleMessage: { id: 'msg_3', role: 'user' },
    }),
    ''
  );
});

test('shouldAcceptPredictionOnTab accepts only unmodified Tab on empty non-composing composer without autocomplete', () => {
  assert.equal(
    shouldAcceptPredictionOnTab({
      key: 'Tab',
      shiftKey: false,
      metaKey: false,
      ctrlKey: false,
      altKey: false,
      isComposing: false,
      acOpen: false,
      draft: '',
      ghostPrediction: 'Deploy staging first',
    }),
    true
  );

  assert.equal(
    shouldAcceptPredictionOnTab({
      key: 'Tab',
      shiftKey: true,
      metaKey: false,
      ctrlKey: false,
      altKey: false,
      isComposing: false,
      acOpen: false,
      draft: '',
      ghostPrediction: 'Deploy staging first',
    }),
    false
  );

  assert.equal(
    shouldAcceptPredictionOnTab({
      key: 'Tab',
      shiftKey: false,
      metaKey: false,
      ctrlKey: false,
      altKey: false,
      isComposing: false,
      acOpen: false,
      draft: 'already typing',
      ghostPrediction: 'Deploy staging first',
    }),
    false
  );

  assert.equal(
    shouldAcceptPredictionOnTab({
      key: 'Enter',
      shiftKey: false,
      metaKey: false,
      ctrlKey: false,
      altKey: false,
      isComposing: false,
      acOpen: false,
      draft: '',
      ghostPrediction: 'Deploy staging first',
    }),
    false
  );
});

test('applyComposerPredictionEvent enforces epoch ordering and clearStaleComposerPredictionOnMessage clears on new user message', () => {
  const initial = [{ id: 'alpha', name: 'Alpha' }];
  const withPred = applyComposerPredictionEvent(initial, {
    botId: 'alpha',
    sessionId: 'ses_1',
    messageId: 'msg_2',
    text: '继续推进',
    epoch: 5,
  });
  assert.equal(withPred[0].composerPrediction?.text, '继续推进');

  // Out-of-order older epoch is ignored.
  const stale = applyComposerPredictionEvent(withPred, {
    botId: 'alpha',
    sessionId: 'ses_1',
    messageId: 'msg_1',
    text: '旧预测',
    epoch: 4,
  });
  assert.equal(stale, withPred);

  // Empty text clears prediction.
  const cleared = applyComposerPredictionEvent(withPred, {
    botId: 'alpha',
    text: '',
    epoch: 6,
  });
  assert.equal(cleared[0].composerPrediction, undefined);

  // New user message clears stale prediction, while matching assistant message keeps it.
  const kept = clearStaleComposerPredictionOnMessage(withPred, { id: 'msg_2', botId: 'alpha', role: 'assistant' });
  assert.equal(kept, withPred);
  const dropped = clearStaleComposerPredictionOnMessage(withPred, { id: 'msg_3', botId: 'alpha', role: 'user' });
  assert.equal(dropped[0].composerPrediction, undefined);

  // findLatestVisibleMessage ignores internal and context_rotation entries.
  const latest = findLatestVisibleMessage([
    { id: 'm1', botId: 'alpha', role: 'assistant', text: 'hi', createdAt: '' },
    { id: 'm2', botId: 'alpha', role: 'context_rotation', text: '', createdAt: '' },
  ]);
  assert.equal(latest?.id, 'm1');
});

test('missing background model hint, Escape dismiss, and post-clear stale epoch protection', () => {
  assert.equal(isBackgroundModelConfigured(null), false);
  assert.equal(isBackgroundModelConfigured({ configured: false, effectiveLabel: '' }), false);
  assert.equal(isBackgroundModelConfigured({ configured: true }), true);
  assert.equal(isBackgroundModelConfigured({ configured: false, effectiveLabel: 'OpenAI API · gpt-4o-mini' }), true);

  const bot = { id: 'alpha', name: 'Alpha', busy: false, queued: 0 };
  assert.equal(
    shouldShowComposerPredictionBgModelHint({
      allowComposerPrediction: true,
      settings: { composerPredictionsEnabled: true, backgroundModel: { configured: false } },
      activeBot: bot,
      draft: '',
      attachmentCount: 0,
      running: false,
      latestVisibleMessage: { id: 'm1', role: 'assistant' },
      dismissed: false,
    }),
    true,
  );
  // Hidden when bg model configured, disabled, dismissed, typing, or latest message is user.
  assert.equal(
    shouldShowComposerPredictionBgModelHint({
      allowComposerPrediction: true,
      settings: { composerPredictionsEnabled: true, backgroundModel: { configured: true } },
      activeBot: bot,
      draft: '',
      attachmentCount: 0,
      running: false,
      latestVisibleMessage: { id: 'm1', role: 'assistant' },
      dismissed: false,
    }),
    false,
  );
  assert.equal(
    shouldShowComposerPredictionBgModelHint({
      allowComposerPrediction: true,
      settings: { composerPredictionsEnabled: true, backgroundModel: { configured: false } },
      activeBot: bot,
      draft: '',
      attachmentCount: 0,
      running: false,
      latestVisibleMessage: { id: 'm1', role: 'assistant' },
      dismissed: true,
    }),
    false,
  );

  assert.equal(
    shouldDismissPredictionOnEscape({
      key: 'Escape',
      isComposing: false,
      acOpen: false,
      hasReplyOrForward: false,
      draft: '',
      ghostPrediction: 'Deploy now',
    }),
    true,
  );
  assert.equal(
    shouldDismissPredictionOnEscape({
      key: 'Escape',
      isComposing: false,
      acOpen: false,
      hasReplyOrForward: true,
      draft: '',
      ghostPrediction: 'Deploy now',
    }),
    false,
  );

  // Optimistic manual clear blocks stale bot_status & stale SSE resurrection via epochMap.
  const epochs = new Map();
  const initial = [{ id: 'alpha', name: 'Alpha' }];
  const withPred = applyComposerPredictionEvent(
    initial,
    { botId: 'alpha', sessionId: 'ses_1', messageId: 'msg_2', text: '继续推进', epoch: 500 },
    undefined,
    epochs,
  );
  const dismissed = optimisticClearComposerPrediction(withPred, 'alpha', epochs);
  assert.equal(dismissed[0].composerPrediction, undefined);

  // Stale bot_status with old epoch 500 cannot resurrect after optimistic clear (epoch 501).
  const staleStatus = reconcileBotComposerPrediction(
    { id: 'alpha', name: 'Alpha', composerPrediction: { botId: 'alpha', text: '继续推进', epoch: 500 } },
    epochs,
  );
  assert.equal(staleStatus.composerPrediction, undefined);

  // Server tombstone clear at epoch 505 applies cleanly, and older SSE 502 stays ignored.
  const serverCleared = applyComposerPredictionEvent(dismissed, { botId: 'alpha', text: '', epoch: 505 }, undefined, epochs);
  assert.equal(serverCleared[0].composerPrediction, undefined);
  const lateStale = applyComposerPredictionEvent(serverCleared, { botId: 'alpha', text: 'stale', epoch: 502 }, undefined, epochs);
  assert.equal(lateStale[0].composerPrediction, undefined);

  // Fresh prediction at epoch 510 applies cleanly.
  const fresh = applyComposerPredictionEvent(serverCleared, { botId: 'alpha', text: 'Fresh next step', epoch: 510 }, undefined, epochs);
  assert.equal(fresh[0].composerPrediction?.text, 'Fresh next step');
});

function createFakeClock() {
  let nowMs = 1000;
  let nextId = 1;
  const timers = new Map();
  return {
    now: () => nowMs,
    setTimer: (fn, ms) => {
      const id = nextId++;
      timers.set(id, { fn, at: nowMs + Math.max(0, ms) });
      return id;
    },
    clearTimer: (id) => {
      timers.delete(id);
    },
    advance(ms) {
      const target = nowMs + ms;
      while (true) {
        let earliestId = null;
        let earliestAt = Infinity;
        for (const [id, entry] of timers.entries()) {
          if (entry.at <= target && entry.at < earliestAt) {
            earliestAt = entry.at;
            earliestId = id;
          }
        }
        if (earliestId === null) break;
        const entry = timers.get(earliestId);
        timers.delete(earliestId);
        nowMs = entry.at;
        entry.fn();
      }
      nowMs = target;
    },
    pendingCount() {
      return timers.size;
    },
  };
}

test('resolveComposerPredictionTriggerTarget enforces visibility, emptiness, idle bot, and latest assistant message', () => {
  const bot = { id: 'alpha', name: 'Alpha', busy: false, queued: 0, session: { id: 'ses_1' } };
  const assistantMsg = { id: 'msg_2', role: 'assistant', sessionId: 'ses_1', text: 'Ready to deploy.' };

  const base = {
    enabled: true,
    backgroundModelConfigured: true,
    viewingChat: true,
    pageVisible: true,
    composerEmpty: true,
    activeBot: bot,
    latestVisibleMessage: assistantMsg,
    hasPendingOutbox: false,
  };

  assert.deepEqual(resolveComposerPredictionTriggerTarget(base), {
    botId: 'alpha',
    sessionId: 'ses_1',
    messageId: 'msg_2',
    key: buildComposerPredictionTriggerKey('alpha', 'ses_1', 'msg_2'),
  });

  assert.equal(resolveComposerPredictionTriggerTarget({ ...base, enabled: false }), null);
  assert.equal(resolveComposerPredictionTriggerTarget({ ...base, backgroundModelConfigured: false }), null);
  assert.equal(resolveComposerPredictionTriggerTarget({ ...base, viewingChat: false }), null);
  assert.equal(resolveComposerPredictionTriggerTarget({ ...base, pageVisible: false }), null);
  assert.equal(resolveComposerPredictionTriggerTarget({ ...base, composerEmpty: false }), null);
  assert.equal(resolveComposerPredictionTriggerTarget({ ...base, hasPendingOutbox: true }), null);
  assert.equal(resolveComposerPredictionTriggerTarget({ ...base, activeBot: { ...bot, busy: true } }), null);
  assert.equal(resolveComposerPredictionTriggerTarget({ ...base, activeBot: { ...bot, queued: 1 } }), null);
  assert.equal(
    resolveComposerPredictionTriggerTarget({ ...base, latestVisibleMessage: { ...assistantMsg, role: 'user' } }),
    null,
  );
  assert.equal(
    resolveComposerPredictionTriggerTarget({ ...base, latestVisibleMessage: { ...assistantMsg, text: 'NO_REPLY' } }),
    null,
  );
  // Session mismatch (e.g. after rotation to ses_2 before any assistant reply in ses_2).
  assert.equal(
    resolveComposerPredictionTriggerTarget({ ...base, activeBot: { ...bot, session: { id: 'ses_2' } } }),
    null,
  );
  // Already hydrated with matching prediction -> no need to trigger.
  assert.equal(
    resolveComposerPredictionTriggerTarget({
      ...base,
      activeBot: {
        ...bot,
        composerPrediction: { botId: 'alpha', sessionId: 'ses_1', messageId: 'msg_2', text: 'Ship it', epoch: 5 },
      },
    }),
    null,
  );
});

test('resolveLatestVisibleMessageForTrigger handles detached pagination and loading states', () => {
  const oldAssistant = { id: 'm1', botId: 'alpha', role: 'assistant', text: 'old', createdAt: '' };
  const newestUser = { id: 'm9', botId: 'alpha', role: 'user', text: 'new', createdAt: '' };
  const internalMsg = { id: 'm10', botId: 'alpha', role: 'internal', text: 'wake', createdAt: '' };

  assert.equal(
    resolveLatestVisibleMessageForTrigger([oldAssistant, internalMsg], newestUser, { detached: false })?.id,
    'm1',
  );
  assert.equal(
    resolveLatestVisibleMessageForTrigger([oldAssistant], newestUser, { detached: true })?.id,
    'm9',
  );
  assert.equal(
    resolveLatestVisibleMessageForTrigger([], oldAssistant, { messagesLoading: true }),
    null,
  );
  assert.equal(
    resolveLatestVisibleMessageForTrigger([], oldAssistant, { messagesLoading: false })?.id,
    'm1',
  );
});

test('ComposerPredictionTriggerController debounces rapid bot switches by 350ms and dedupes revisit', async () => {
  const clock = createFakeClock();
  const calls = [];
  const hydrated = [];
  const ctrl = new ComposerPredictionTriggerController({
    now: clock.now,
    setTimer: clock.setTimer,
    clearTimer: clock.clearTimer,
    trigger: async (botId, sessionId) => {
      calls.push({ botId, sessionId });
      return {
        status: 'cached',
        prediction: { botId, sessionId, messageId: `msg_${botId}`, text: `Next for ${botId}`, epoch: 10 },
      };
    },
    onPrediction: (botId, pred) => hydrated.push({ botId, pred }),
  });

  const makeState = (botId, msgId = `msg_${botId}`, extra = {}) => ({
    enabled: true,
    backgroundModelConfigured: true,
    viewingChat: true,
    pageVisible: true,
    composerEmpty: true,
    activeBot: { id: botId, name: botId, busy: false, queued: 0, session: { id: `ses_${botId}` } },
    latestVisibleMessage: { id: msgId, role: 'assistant', sessionId: `ses_${botId}`, text: 'Done.' },
    ...extra,
  });

  // Rapidly switch alpha -> beta -> gamma within 200ms.
  ctrl.update(makeState('alpha'));
  clock.advance(100);
  ctrl.update(makeState('beta'));
  clock.advance(100);
  ctrl.update(makeState('gamma'));
  clock.advance(COMPOSER_PREDICTION_TRIGGER_DEBOUNCE_MS - 1);
  assert.equal(calls.length, 0);

  // At 350ms resting on gamma, only gamma triggers.
  clock.advance(1);
  await Promise.resolve();
  assert.deepEqual(calls, [{ botId: 'gamma', sessionId: 'ses_gamma' }]);
  assert.equal(hydrated.length, 1);
  assert.equal(hydrated[0].pred.text, 'Next for gamma');

  // Switch away to beta (and wait) then back to gamma with no new message: gamma must NOT re-trigger.
  ctrl.update(makeState('beta'));
  clock.advance(COMPOSER_PREDICTION_TRIGGER_DEBOUNCE_MS);
  await Promise.resolve();
  assert.equal(calls.length, 2);
  assert.equal(calls[1].botId, 'beta');

  ctrl.update(makeState('gamma'));
  clock.advance(COMPOSER_PREDICTION_TRIGGER_DEBOUNCE_MS + 100);
  await Promise.resolve();
  assert.equal(calls.length, 2);
});

test('ComposerPredictionTriggerController debounces visibility restore and triggers immediately on new assistant reply while viewing', async () => {
  const clock = createFakeClock();
  const calls = [];
  const ctrl = new ComposerPredictionTriggerController({
    now: clock.now,
    setTimer: clock.setTimer,
    clearTimer: clock.clearTimer,
    trigger: async (botId, sessionId) => {
      calls.push({ botId, sessionId });
      return { status: 'triggered' };
    },
  });

  const botIdle = { id: 'alpha', name: 'Alpha', busy: false, queued: 0, session: { id: 'ses_1' } };
  const botBusy = { ...botIdle, busy: true };

  // Page hidden -> no trigger.
  ctrl.update({
    enabled: true,
    viewingChat: true,
    pageVisible: false,
    composerEmpty: true,
    activeBot: botIdle,
    latestVisibleMessage: { id: 'm1', role: 'assistant', sessionId: 'ses_1', text: 'First reply' },
  });
  clock.advance(1000);
  assert.equal(calls.length, 0);

  // Page becomes visible then hides before 350ms -> cancelled, zero requests.
  ctrl.update({
    enabled: true,
    viewingChat: true,
    pageVisible: true,
    composerEmpty: true,
    activeBot: botIdle,
    latestVisibleMessage: { id: 'm1', role: 'assistant', sessionId: 'ses_1', text: 'First reply' },
  });
  clock.advance(200);
  ctrl.update({
    enabled: true,
    viewingChat: true,
    pageVisible: false,
    composerEmpty: true,
    activeBot: botIdle,
    latestVisibleMessage: { id: 'm1', role: 'assistant', sessionId: 'ses_1', text: 'First reply' },
  });
  clock.advance(500);
  assert.equal(calls.length, 0);

  // Page becomes visible and stays visible >= 350ms -> triggers once for m1.
  ctrl.update({
    enabled: true,
    viewingChat: true,
    pageVisible: true,
    composerEmpty: true,
    activeBot: botIdle,
    latestVisibleMessage: { id: 'm1', role: 'assistant', sessionId: 'ses_1', text: 'First reply' },
  });
  clock.advance(COMPOSER_PREDICTION_TRIGGER_DEBOUNCE_MS);
  await Promise.resolve();
  assert.equal(calls.length, 1);

  // While actively viewing alpha, a new user turn runs and finishes with m3 (assistant).
  clock.advance(2000);
  ctrl.update({
    enabled: true,
    viewingChat: true,
    pageVisible: true,
    composerEmpty: true,
    activeBot: botBusy,
    latestVisibleMessage: { id: 'm2', role: 'user', sessionId: 'ses_1', text: 'Go on' },
  });
  assert.equal(calls.length, 1);

  ctrl.update({
    enabled: true,
    viewingChat: true,
    pageVisible: true,
    composerEmpty: true,
    activeBot: botIdle,
    latestVisibleMessage: { id: 'm3', role: 'assistant', sessionId: 'ses_1', text: 'All done.' },
  });
  // Already stably viewing alpha -> triggers immediately without waiting 350ms.
  await Promise.resolve();
  assert.equal(calls.length, 2);
  assert.deepEqual(calls[1], { botId: 'alpha', sessionId: 'ses_1' });
});

test('ComposerPredictionTriggerController respects manual dismiss, composer typing, transient skips, and toggle re-enable', async () => {
  const clock = createFakeClock();
  const calls = [];
  const hydrated = [];
  let nextResponse = { status: 'skipped', reason: 'busy' };
  const ctrl = new ComposerPredictionTriggerController({
    now: clock.now,
    setTimer: clock.setTimer,
    clearTimer: clock.clearTimer,
    trigger: async (botId, sessionId) => {
      calls.push({ botId, sessionId });
      return nextResponse;
    },
    onPrediction: (botId, pred) => hydrated.push({ botId, pred }),
  });

  const bot = { id: 'alpha', name: 'Alpha', busy: false, queued: 0, session: { id: 'ses_1' } };
  const m1 = { id: 'm1', role: 'assistant', sessionId: 'ses_1', text: 'Done.' };

  // Transient busy skip remains retryable on next eligible update.
  ctrl.update({ enabled: true, viewingChat: true, pageVisible: true, composerEmpty: true, activeBot: bot, latestVisibleMessage: m1 });
  clock.advance(COMPOSER_PREDICTION_TRIGGER_DEBOUNCE_MS);
  await Promise.resolve();
  assert.equal(calls.length, 1);

  nextResponse = { status: 'triggered' };
  ctrl.update({ enabled: true, viewingChat: true, pageVisible: true, composerEmpty: true, activeBot: { ...bot }, latestVisibleMessage: m1 });
  await Promise.resolve();
  assert.equal(calls.length, 2);

  // Manual dismiss blocks re-trigger even after toggling predictions off -> on and revisiting.
  const dismissTargets = collectComposerPredictionDismissTargets(
    { ...bot, composerPrediction: { botId: 'alpha', sessionId: 'ses_1', messageId: 'm1', text: 'Continue' } },
    m1,
  );
  assert.deepEqual(dismissTargets, [{ botId: 'alpha', sessionId: 'ses_1', messageId: 'm1' }]);
  for (const t of dismissTargets) {
    ctrl.markDismissed(t.botId, t.sessionId, t.messageId);
  }

  ctrl.update({ enabled: false, viewingChat: false, pageVisible: true, composerEmpty: true, activeBot: bot, latestVisibleMessage: m1 });
  ctrl.update({ enabled: true, viewingChat: true, pageVisible: true, composerEmpty: true, activeBot: bot, latestVisibleMessage: m1 });
  clock.advance(COMPOSER_PREDICTION_TRIGGER_DEBOUNCE_MS + 50);
  await Promise.resolve();
  assert.equal(calls.length, 2);

  // New assistant message m2 arrives while composer has draft -> no trigger until draft cleared + 350ms debounce.
  const m2 = { id: 'm2', role: 'assistant', sessionId: 'ses_1', text: 'Second done.' };
  ctrl.update({ enabled: true, viewingChat: true, pageVisible: true, composerEmpty: false, activeBot: bot, latestVisibleMessage: m2 });
  clock.advance(500);
  assert.equal(calls.length, 2);

  ctrl.update({ enabled: true, viewingChat: true, pageVisible: true, composerEmpty: true, activeBot: bot, latestVisibleMessage: m2 });
  clock.advance(COMPOSER_PREDICTION_TRIGGER_DEBOUNCE_MS - 1);
  assert.equal(calls.length, 2);
  clock.advance(1);
  await Promise.resolve();
  assert.equal(calls.length, 3);
  assert.equal(hydrated.length, 0);
});

test('ComposerPredictionTriggerController aborts stale in-flight requests, ignores late dismissed hydration, and handles unsupported endpoints', async () => {
  const clock = createFakeClock();
  const pending = [];
  const hydrated = [];
  let failUnsupported = false;
  const ctrl = new ComposerPredictionTriggerController({
    now: clock.now,
    setTimer: clock.setTimer,
    clearTimer: clock.clearTimer,
    trigger: (botId, sessionId, signal) => {
      if (failUnsupported) {
        return Promise.reject(Object.assign(new Error('not found'), { status: 404 }));
      }
      return new Promise((resolve) => {
        pending.push({ botId, sessionId, signal, resolve });
      });
    },
    onPrediction: (botId, pred) => hydrated.push({ botId, pred }),
    isUnsupportedError: (err) => Boolean(err && err.status === 404),
  });

  const botA = { id: 'alpha', name: 'Alpha', busy: false, queued: 0, session: { id: 'ses_a' } };
  const botB = { id: 'beta', name: 'Beta', busy: false, queued: 0, session: { id: 'ses_b' } };
  const mA = { id: 'ma_1', role: 'assistant', sessionId: 'ses_a', text: 'Reply A' };
  const mB = { id: 'mb_1', role: 'assistant', sessionId: 'ses_b', text: 'Reply B' };

  ctrl.update({ enabled: true, viewingChat: true, pageVisible: true, composerEmpty: true, activeBot: botA, latestVisibleMessage: mA });
  clock.advance(COMPOSER_PREDICTION_TRIGGER_DEBOUNCE_MS);
  assert.equal(pending.length, 1);
  assert.equal(pending[0].signal.aborted, false);

  // Switch to beta before alpha resolves -> alpha's request is aborted.
  ctrl.update({ enabled: true, viewingChat: true, pageVisible: true, composerEmpty: true, activeBot: botB, latestVisibleMessage: mB });
  assert.equal(pending[0].signal.aborted, true);
  pending[0].resolve({
    status: 'cached',
    prediction: { botId: 'alpha', sessionId: 'ses_a', messageId: 'ma_1', text: 'Stale A', epoch: 1 },
  });
  await Promise.resolve();
  assert.equal(hydrated.length, 0);

  // Beta triggers after 350ms; user dismisses beta before response resolves -> late response ignored.
  clock.advance(COMPOSER_PREDICTION_TRIGGER_DEBOUNCE_MS);
  assert.equal(pending.length, 2);
  ctrl.markDismissed('beta', 'ses_b', 'mb_1');
  assert.equal(pending[1].signal.aborted, true);
  pending[1].resolve({
    status: 'cached',
    prediction: { botId: 'beta', sessionId: 'ses_b', messageId: 'mb_1', text: 'Stale B', epoch: 2 },
  });
  await Promise.resolve();
  assert.equal(hydrated.length, 0);

  // Server-cleared key (e.g. cross-device dismiss) does not re-trigger, but toggle off->on allows re-trigger.
  ctrl.markServerCleared('alpha', 'ses_a', 'ma_1');
  ctrl.update({ enabled: true, viewingChat: true, pageVisible: true, composerEmpty: true, activeBot: botA, latestVisibleMessage: mA });
  clock.advance(COMPOSER_PREDICTION_TRIGGER_DEBOUNCE_MS + 50);
  assert.equal(pending.length, 2);

  ctrl.update({ enabled: false, viewingChat: false, pageVisible: true, composerEmpty: true, activeBot: botA, latestVisibleMessage: mA });
  ctrl.update({ enabled: true, viewingChat: true, pageVisible: true, composerEmpty: true, activeBot: botA, latestVisibleMessage: mA });
  clock.advance(COMPOSER_PREDICTION_TRIGGER_DEBOUNCE_MS);
  assert.equal(pending.length, 3);
  pending[2].resolve({ status: 'triggered' });
  await Promise.resolve();

  // 404 unsupported circuit-breaks until reset().
  failUnsupported = true;
  const mA2 = { id: 'ma_2', role: 'assistant', sessionId: 'ses_a', text: 'Reply A2' };
  ctrl.update({ enabled: true, viewingChat: true, pageVisible: true, composerEmpty: true, activeBot: botA, latestVisibleMessage: mA2 });
  await Promise.resolve();
  await Promise.resolve();
  failUnsupported = false;
  const mA3 = { id: 'ma_3', role: 'assistant', sessionId: 'ses_a', text: 'Reply A3' };
  ctrl.update({ enabled: true, viewingChat: true, pageVisible: true, composerEmpty: true, activeBot: botA, latestVisibleMessage: mA3 });
  assert.equal(pending.length, 3);

  ctrl.reset();
  ctrl.update({ enabled: true, viewingChat: true, pageVisible: true, composerEmpty: true, activeBot: botA, latestVisibleMessage: mA3 });
  clock.advance(COMPOSER_PREDICTION_TRIGGER_DEBOUNCE_MS);
  assert.equal(pending.length, 4);
});

test('silence-first pending interactive cards/prompts suppress display & triggers and clearComposerPredictionForBots clears stale state', () => {
  const bot = {
    id: 'alpha',
    name: 'Alpha',
    busy: false,
    queued: 0,
    session: { id: 'ses_1' },
    composerPrediction: {
      botId: 'alpha',
      sessionId: 'ses_1',
      messageId: 'msg_2',
      text: '按方案 A 拍板',
      epoch: 10,
    },
  };
  const asstMsg = { id: 'msg_2', botId: 'alpha', sessionId: 'ses_1', role: 'assistant', text: '请选择方案？' };
  const asstWithNextSteps = {
    ...asstMsg,
    nextSteps: { title: 'Next', options: [{ id: 'a', label: 'A', prompt: 'Do A' }] },
  };
  const asstWithSelectedNextSteps = {
    ...asstMsg,
    nextSteps: { title: 'Next', options: [{ id: 'a', label: 'A', prompt: 'Do A' }], selectedOptionId: 'a' },
  };

  // Pending approval/question/secret/takeover detected per bot.
  assert.equal(hasPendingInteractionForBot({ botId: 'alpha', approvals: [{ botId: 'alpha' }] }), true);
  assert.equal(hasPendingInteractionForBot({ botId: 'alpha', questions: [{ botId: 'alpha' }] }), true);
  assert.equal(hasPendingInteractionForBot({ botId: 'alpha', secrets: [{ botId: 'alpha' }] }), true);
  assert.equal(hasPendingInteractionForBot({ botId: 'alpha', takeovers: [{ botId: 'alpha' }] }), true);
  assert.equal(hasPendingInteractionForBot({ botId: 'alpha', approvals: [{ botId: 'beta' }] }), false);

  // Pending ChatCard in current turn blocks; resolved card or prior turn card does not.
  const pendingCardMsg = {
    id: 'card_1',
    botId: 'alpha',
    sessionId: 'ses_1',
    role: 'card',
    text: 'Confirm?',
    card: { id: 'card_1', title: 'Confirm', status: 'pending', actions: [{ id: 'ok', label: 'OK' }] },
  };
  const resolvedCardMsg = {
    ...pendingCardMsg,
    card: { ...pendingCardMsg.card, status: 'confirmed' },
  };
  assert.equal(
    hasPendingInteractionForBot({
      botId: 'alpha',
      sessionId: 'ses_1',
      messages: [
        { id: 'u1', botId: 'alpha', sessionId: 'ses_1', role: 'user', text: 'go' },
        pendingCardMsg,
        asstMsg,
      ],
      latestVisibleMessage: asstMsg,
    }),
    true,
  );
  assert.equal(
    hasPendingInteractionForBot({
      botId: 'alpha',
      sessionId: 'ses_1',
      messages: [
        { id: 'u1', botId: 'alpha', sessionId: 'ses_1', role: 'user', text: 'go' },
        resolvedCardMsg,
        asstMsg,
      ],
      latestVisibleMessage: asstMsg,
    }),
    false,
  );
  assert.equal(
    hasPendingInteractionForBot({
      botId: 'alpha',
      sessionId: 'ses_1',
      messages: [
        pendingCardMsg,
        { id: 'u2', botId: 'alpha', sessionId: 'ses_1', role: 'user', text: 'new turn' },
        asstMsg,
      ],
      latestVisibleMessage: asstMsg,
    }),
    false,
  );

  // Unresolved nextSteps blocks both display and trigger; resolved nextSteps allows display.
  assert.equal(
    resolveActiveComposerPrediction({
      enabled: true,
      activeBot: bot,
      draft: '',
      attachmentCount: 0,
      running: false,
      latestVisibleMessage: asstWithNextSteps,
    }),
    '',
  );
  assert.equal(
    resolveActiveComposerPrediction({
      enabled: true,
      activeBot: bot,
      draft: '',
      attachmentCount: 0,
      running: false,
      hasPendingInteraction: true,
      latestVisibleMessage: asstMsg,
    }),
    '',
  );
  assert.equal(
    resolveActiveComposerPrediction({
      enabled: true,
      activeBot: bot,
      draft: '',
      attachmentCount: 0,
      running: false,
      latestVisibleMessage: asstWithSelectedNextSteps,
    }),
    '按方案 A 拍板',
  );
  assert.equal(
    resolveComposerPredictionTriggerTarget({
      enabled: true,
      viewingChat: true,
      pageVisible: true,
      composerEmpty: true,
      activeBot: { ...bot, composerPrediction: undefined },
      latestVisibleMessage: asstWithNextSteps,
    }),
    null,
  );
  assert.equal(
    resolveComposerPredictionTriggerTarget({
      enabled: true,
      viewingChat: true,
      pageVisible: true,
      composerEmpty: true,
      activeBot: { ...bot, composerPrediction: undefined },
      latestVisibleMessage: asstMsg,
      hasPendingInteraction: true,
    }),
    null,
  );

  // clearComposerPredictionForBots clears only targeted bots.
  const beta = {
    id: 'beta',
    name: 'Beta',
    composerPrediction: { botId: 'beta', text: 'Keep beta', epoch: 2 },
  };
  const cleared = clearComposerPredictionForBots([bot, beta], ['alpha']);
  assert.equal(cleared[0].composerPrediction, undefined);
  assert.equal(cleared[1].composerPrediction?.text, 'Keep beta');
});

test('web composer ghost prediction shares textarea padding/line-height tokens and expands up to 4 lines in-flow', () => {
  const here = path.dirname(fileURLToPath(import.meta.url));
  const css = fs.readFileSync(path.join(here, '../styles/features/chat.css'), 'utf8');
  const tsx = fs.readFileSync(path.join(here, '../components/chat/ChatComposer.tsx'), 'utf8');

  assert.match(css, /\.composer-input-wrap\s*\{[^}]*display:\s*grid;/);
  assert.match(css, /\.composer-input-wrap\s*>\s*textarea,\s*\.composer-input-wrap\s*>\s*\.composer-ghost\s*\{\s*grid-area:\s*1\s*\/\s*1;\s*\}/);
  assert.match(css, /\.composer textarea\s*\{[^}]*padding:\s*var\(--composer-text-pad-top/);
  assert.match(css, /\.composer-ghost-body\s*\{[^}]*padding:\s*var\(--composer-text-pad-top\)\s+0\s+var\(--composer-text-pad-bottom\)\s+var\(--composer-text-pad-left\);/);
  assert.match(css, /\.composer-ghost-text\s*\{[^}]*-webkit-line-clamp:\s*4;/);
  assert.doesNotMatch(css, /\.composer-ghost\s*\{[^}]*position:\s*absolute;/);
  assert.doesNotMatch(css, /@media\s*\(max-width:\s*820px\),\s*\(pointer:\s*coarse\)\s*\{[^}]*\.composer-ghost\s*\{[^}]*align-items:\s*center;/);
  assert.match(tsx, /className="composer-ghost-body"/);
  // Textarea must stay the first DOM child inside .composer-input-wrap so mounting/unmounting
  // .composer-ghost on the first IME keystroke never shifts the textarea's sibling index.
  const wrapIdx = tsx.indexOf('className={`composer-input-wrap');
  const taIdx = tsx.indexOf('<textarea', wrapIdx);
  const ghostIdx = tsx.indexOf('className="composer-ghost"', wrapIdx);
  assert.ok(wrapIdx >= 0 && taIdx > wrapIdx && ghostIdx > taIdx, 'textarea must precede .composer-ghost in DOM order');
  assert.match(tsx, /onCompositionStart=/);
  assert.match(tsx, /onCompositionEnd=/);
  assert.match(tsx, /placeholder=\{ghostPrediction \|\| isComposing \? ''/);
  const appLayoutSrc = fs.readFileSync(path.join(here, '../hooks/useAppLayout.ts'), 'utf8');
  assert.match(appLayoutSrc, /isImeComposingKeyEvent\(e\)/, 'global Escape shortcut handler must yield to active IME composition');
});

test('IME composition suppresses ghost prediction, background hint, and key interception across browsers', () => {
  const bot = {
    id: 'alpha',
    name: 'Alpha',
    busy: false,
    queued: 0,
    session: { id: 'ses_1' },
    composerPrediction: {
      botId: 'alpha',
      sessionId: 'ses_1',
      messageId: 'msg_2',
      text: '先发 staging 验证',
      epoch: 3,
    },
  };
  const asst = { id: 'msg_2', role: 'assistant' };

  assert.equal(
    resolveActiveComposerPrediction({
      enabled: true,
      activeBot: bot,
      draft: '',
      isComposing: true,
      attachmentCount: 0,
      running: false,
      latestVisibleMessage: asst,
    }),
    '',
  );
  assert.equal(
    shouldShowComposerPredictionBgModelHint({
      allowComposerPrediction: true,
      settings: { composerPredictionsEnabled: true, backgroundModel: { configured: false } },
      activeBot: { ...bot, composerPrediction: undefined },
      draft: '',
      isComposing: true,
      attachmentCount: 0,
      running: false,
      latestVisibleMessage: asst,
      dismissed: false,
    }),
    false,
  );

  // isImeComposingKeyEvent covers native isComposing, React composition state, key==='Process', and Safari keyCode===229.
  assert.equal(isImeComposingKeyEvent({ isComposing: true, key: 'Enter', keyCode: 13 }, false), true);
  assert.equal(isImeComposingKeyEvent({ isComposing: false, key: 'Enter', keyCode: 13 }, true), true);
  assert.equal(isImeComposingKeyEvent({ isComposing: false, key: 'Process', keyCode: 229 }, false), true);
  assert.equal(isImeComposingKeyEvent({ isComposing: false, key: 'n', keyCode: 229 }, false), true);
  assert.equal(isImeComposingKeyEvent({ isComposing: false, key: 'Enter', keyCode: 13 }, false), false);
  assert.equal(isImeComposingKeyEvent({ isComposing: false, key: 'Tab', keyCode: 9 }, false), false);

  assert.equal(
    shouldAcceptPredictionOnTab({
      key: 'Tab',
      shiftKey: false,
      metaKey: false,
      ctrlKey: false,
      altKey: false,
      isComposing: isImeComposingKeyEvent({ isComposing: false, key: 'Tab', keyCode: 229 }, false),
      acOpen: false,
      draft: '',
      ghostPrediction: '继续',
    }),
    false,
  );
  assert.equal(
    shouldDismissPredictionOnEscape({
      key: 'Escape',
      isComposing: isImeComposingKeyEvent({ isComposing: false, key: 'Escape', keyCode: 27 }, true),
      acOpen: false,
      hasReplyOrForward: false,
      draft: '',
      ghostPrediction: '继续',
    }),
    false,
  );
});

test('ComposerPredictionTriggerController treats skipped/peer_unreachable as transient retryable', async () => {
  const clock = createFakeClock();
  const calls = [];
  let response = { status: 'skipped', reason: 'peer_unreachable' };
  const ctrl = new ComposerPredictionTriggerController({
    now: clock.now,
    setTimer: clock.setTimer,
    clearTimer: clock.clearTimer,
    trigger: (botId, sessionId) => {
      calls.push({ botId, sessionId });
      return Promise.resolve(response);
    },
  });
  const bot = { id: 'prism', name: 'Prism', busy: false, queued: 0, session: { id: 'ses_p' } };
  const msg = { id: 'm_1', role: 'assistant', sessionId: 'ses_p', text: 'Should we merge?' };

  ctrl.update({ enabled: true, viewingChat: true, pageVisible: true, composerEmpty: true, activeBot: bot, latestVisibleMessage: msg });
  clock.advance(COMPOSER_PREDICTION_TRIGGER_DEBOUNCE_MS);
  await Promise.resolve();
  assert.equal(calls.length, 1);

  // Returning to chat after peer comes back online retries because peer_unreachable was not added to handledKeys.
  response = { status: 'triggered', reason: 'started' };
  ctrl.update({ enabled: true, viewingChat: true, pageVisible: false, composerEmpty: true, activeBot: bot, latestVisibleMessage: msg });
  ctrl.update({ enabled: true, viewingChat: true, pageVisible: true, composerEmpty: true, activeBot: bot, latestVisibleMessage: msg });
  clock.advance(COMPOSER_PREDICTION_TRIGGER_DEBOUNCE_MS);
  await Promise.resolve();
  assert.equal(calls.length, 2);
});
