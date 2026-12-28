import test from 'node:test';
import assert from 'node:assert/strict';
import {
  applyComposerPredictionEvent,
  clearStaleComposerPredictionOnMessage,
  findLatestVisibleMessage,
  resolveActiveComposerPrediction,
  shouldAcceptPredictionOnTab,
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
