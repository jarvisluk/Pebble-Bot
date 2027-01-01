import assert from 'node:assert/strict';
import test from 'node:test';
import { dirname, resolve } from 'node:path';
import { fileURLToPath } from 'node:url';
import esbuild from 'esbuild';
import React from 'react';
import { renderToStaticMarkup } from 'react-dom/server';
import { resolveClientUIMode } from './uiMode.ts';

const HERE = dirname(fileURLToPath(import.meta.url));
const SRC_ROOT = resolve(HERE, '..');
const REACT_URL = import.meta.resolve('react');
const REACT_JSX_URL = import.meta.resolve('react/jsx-runtime');

async function loadComponentModule(relPath) {
  const entry = resolve(SRC_ROOT, relPath);
  const res = await esbuild.build({
    entryPoints: [entry],
    bundle: true,
    format: 'esm',
    platform: 'node',
    write: false,
    jsx: 'automatic',
    plugins: [
      {
        name: 'route-a-test-resolver',
        setup(build) {
          build.onResolve({ filter: /\.css$/ }, () => ({ path: 'empty.css', namespace: 'empty-css' }));
          build.onLoad({ filter: /.*/, namespace: 'empty-css' }, () => ({ contents: '' }));
          build.onResolve({ filter: /\.svg(\?raw)?$/ }, () => ({ path: 'empty.svg', namespace: 'empty-svg' }));
          build.onLoad({ filter: /.*/, namespace: 'empty-svg' }, () => ({ contents: 'export default "<svg/>";', loader: 'js' }));
          build.onResolve({ filter: /^react$/ }, () => ({ path: REACT_URL, external: true }));
          build.onResolve({ filter: /^react\/jsx-runtime$/ }, () => ({ path: REACT_JSX_URL, external: true }));
          build.onResolve({ filter: /^react-dom$/ }, () => ({ path: 'react-dom', namespace: 'rd-shim' }));
          build.onLoad({ filter: /.*/, namespace: 'rd-shim' }, () => ({
            contents: 'export function createPortal(children) { return children; }',
            loader: 'js',
          }));
        },
      },
    ],
  });
  const code = res.outputFiles[0].text;
  const url = `data:text/javascript;base64,${Buffer.from(code, 'utf8').toString('base64')}`;
  return import(url);
}

function makeUiMode(overrides = {}) {
  return resolveClientUIMode({
    harnesses: [],
    uiMode: {
      mode: 'focus',
      chatDetail: 'compact',
      chatFlags: {
        tools: true,
        thinking: false,
        subagents: true,
        usageMetrics: false,
        contextCache: false,
        devChips: false,
        ...overrides,
      },
    },
  });
}

test('MessageRow gates assistant context/cache footer solely on resolvedUiMode.chatFlags.contextCache', async () => {
  const { MessageRow } = await loadComponentModule('components/chat/MessageRow.tsx');
  const assistantMsg = {
    id: 'msg-1',
    botId: 'bot-1',
    role: 'assistant',
    text: 'All done.',
    createdAt: '2026-12-31T12:00:00Z',
    contextTokens: 42000,
    cacheHitRate: 0.85,
  };
  const baseProps = {
    msg: assistantMsg,
    showStamp: false,
    freshClass: '',
    activeBotId: 'bot-1',
    activeBotName: 'Alpha',
    canUseTerminal: false,
    lang: 'en',
    isReplyOpen: false,
    onToggleReply: () => {},
    onPreviewImage: () => {},
    settings: {
      harnesses: [],
      sessionContext: { showContextStats: false },
    },
  };

  // contextCache = true -> shown even when legacy sessionContext.showContextStats = false
  const htmlOn = renderToStaticMarkup(
    React.createElement(MessageRow, {
      ...baseProps,
      resolvedUiMode: makeUiMode({ contextCache: true }),
    }),
  );
  assert.ok(htmlOn.includes('foot-ctx'), `expected foot-ctx when contextCache=true, got: ${htmlOn}`);
  assert.ok(htmlOn.includes('42K'), `expected context tokens when contextCache=true, got: ${htmlOn}`);
  assert.ok(htmlOn.includes('85%'), `expected cache hit pct when contextCache=true, got: ${htmlOn}`);

  // contextCache = false -> hidden even when legacy sessionContext.showContextStats = true
  const htmlOff = renderToStaticMarkup(
    React.createElement(MessageRow, {
      ...baseProps,
      settings: { harnesses: [], sessionContext: { showContextStats: true } },
      resolvedUiMode: makeUiMode({ contextCache: false }),
    }),
  );
  assert.equal(htmlOff.includes('foot-ctx'), false, `expected foot-ctx hidden when contextCache=false, got: ${htmlOff}`);
  assert.equal(htmlOff.includes('85%'), false);
});

test('MessageRow gates context_rotation metrics solely on contextCache and debug telemetry solely on devChips', async () => {
  const { MessageRow } = await loadComponentModule('components/chat/MessageRow.tsx');
  const rotMsg = {
    id: 'rot-1',
    botId: 'bot-1',
    role: 'context_rotation',
    text: '',
    createdAt: '2026-12-31T12:00:00Z',
    rotation: {
      id: 'r1',
      botId: 'bot-1',
      reason: 'idle_cache_expired',
      idleSec: 900,
      effectiveTtlSec: 300,
      hitProb: 0.12,
      prevContextTokens: 80000,
      seedMessages: 12,
      seedChars: 14000,
      memorySnapshotChars: 3500,
      estSeedTokens: 5000,
      actualFirstTurnContextTokens: 12000,
      savedTokens: 68000,
      createdAt: '2026-12-31T12:00:00Z',
    },
  };
  const baseProps = {
    msg: rotMsg,
    showStamp: false,
    freshClass: '',
    activeBotId: 'bot-1',
    canUseTerminal: false,
    lang: 'en',
    isReplyOpen: false,
    onToggleReply: () => {},
    onPreviewImage: () => {},
  };

  const extractSummary = (html) => {
    const m = html.match(/<summary class="ctx-rot-summary">([\s\S]*?)<\/summary>/);
    assert.ok(m, `expected ctx-rot-summary in html: ${html}`);
    return m[1];
  };

  // contextCache=true, devChips=false -> divider summary metrics shown, debug telemetry hidden
  const htmlMetricsOnly = renderToStaticMarkup(
    React.createElement(MessageRow, {
      ...baseProps,
      resolvedUiMode: makeUiMode({ contextCache: true, devChips: false }),
    }),
  );
  const summaryMetricsOnly = extractSummary(htmlMetricsOnly);
  assert.ok(summaryMetricsOnly.includes('80K') && summaryMetricsOnly.includes('12K'), `expected divider summary metrics when contextCache=true, got: ${summaryMetricsOnly}`);
  assert.equal(htmlMetricsOnly.includes('12%'), false, 'hitProb telemetry must stay hidden when devChips=false');
  assert.equal(htmlMetricsOnly.includes('15m / 5m'), false, 'idle/TTL telemetry must stay hidden when devChips=false');

  // contextCache=false, devChips=false -> divider summary metrics hidden
  const htmlHidden = renderToStaticMarkup(
    React.createElement(MessageRow, {
      ...baseProps,
      resolvedUiMode: makeUiMode({ contextCache: false, devChips: false }),
    }),
  );
  const summaryHidden = extractSummary(htmlHidden);
  assert.equal(summaryHidden.includes('80K'), false, `divider summary must not show token transition when contextCache=false, got: ${summaryHidden}`);
  assert.equal(summaryHidden.includes('ctx-rot-saved-inline'), false, 'saved badge must be hidden when contextCache=false');
  assert.equal(htmlHidden.includes('12%'), false, 'hitProb telemetry must stay hidden when devChips=false');

  // devChips=true -> debug telemetry shown
  const htmlDev = renderToStaticMarkup(
    React.createElement(MessageRow, {
      ...baseProps,
      resolvedUiMode: makeUiMode({ contextCache: true, devChips: true }),
    }),
  );
  assert.ok(htmlDev.includes('12%'), `expected hitProb telemetry when devChips=true, got: ${htmlDev}`);
  assert.ok(htmlDev.includes('15m / 5m'), `expected idle/TTL telemetry when devChips=true, got: ${htmlDev}`);
});

test('BotDetailPanel & BotInfoView gate thermal pill solely on resolvedUiMode.chatFlags.contextCache', async () => {
  const { BotDetailPanel } = await loadComponentModule('components/BotDetailPanel.tsx');
  const { BotInfoView } = await loadComponentModule('components/BotInfoView.tsx');
  const recentTouch = new Date(Date.now() - 30_000).toISOString();
  const detail = {
    id: 'bot-1',
    name: 'Alpha',
    harness: 'claude',
    model: 'claude-sonnet-4-6',
    sessionContext: { showContextStats: false },
    session: {
      turnCount: 3,
      totalCostUsd: 0.12,
      lastContextTokens: 50000,
      contextWindowTokens: 200000,
      lastCacheTouchAt: recentTouch,
      effectiveTtlSec: 300,
    },
  };
  const sharedProps = {
    open: true,
    detail,
    bots: [detail],
    tasks: [],
    nodes: [],
    settings: { harnesses: [], sessionContext: { showContextStats: false } },
    models: {},
    routineRefreshSeq: 0,
    lang: 'en',
    onClose: () => {},
    onBack: () => {},
    onOpenFullInfo: () => {},
    onToast: () => {},
    onConfirm: () => {},
    onBotUpdated: () => {},
    onBotDeleted: () => {},
    onReloadBots: async () => {},
    onLoadModels: async () => [],
    onRefreshDetail: async () => {},
    onTasksLoaded: () => {},
    onInspectTask: () => {},
  };

  // contextCache=true -> thermal pill visible even when legacy showContextStats=false
  const detailOn = renderToStaticMarkup(
    React.createElement(BotDetailPanel, {
      ...sharedProps,
      resolvedUiMode: makeUiMode({ contextCache: true }),
    }),
  );
  assert.ok(detailOn.includes('ctx-pill'), `expected ctx-pill in BotDetailPanel when contextCache=true, got: ${detailOn}`);

  const infoOn = renderToStaticMarkup(
    React.createElement(BotInfoView, {
      ...sharedProps,
      resolvedUiMode: makeUiMode({ contextCache: true }),
    }),
  );
  assert.ok(infoOn.includes('ctx-pill'), `expected ctx-pill in BotInfoView when contextCache=true, got: ${infoOn}`);

  // contextCache=false -> thermal pill hidden even when legacy showContextStats=true
  const detailOff = renderToStaticMarkup(
    React.createElement(BotDetailPanel, {
      ...sharedProps,
      detail: { ...detail, sessionContext: { showContextStats: true } },
      settings: { harnesses: [], sessionContext: { showContextStats: true } },
      resolvedUiMode: makeUiMode({ contextCache: false }),
    }),
  );
  assert.equal(detailOff.includes('ctx-pill'), false, 'BotDetailPanel thermal pill must hide when contextCache=false');

  const infoOff = renderToStaticMarkup(
    React.createElement(BotInfoView, {
      ...sharedProps,
      detail: { ...detail, sessionContext: { showContextStats: true } },
      settings: { harnesses: [], sessionContext: { showContextStats: true } },
      resolvedUiMode: makeUiMode({ contextCache: false }),
    }),
  );
  assert.equal(infoOff.includes('ctx-pill'), false, 'BotInfoView thermal pill must hide when contextCache=false');
});

test('ChatComposer context ring and thermal title follow resolvedUiMode.chatFlags.contextCache regardless of legacy showContextStats', async () => {
  const { ChatComposer } = await loadComponentModule('components/chat/ChatComposer.tsx');
  const recentTouch = new Date(Date.now() - 30_000).toISOString();
  const activeBot = {
    id: 'bot-1',
    name: 'Alpha',
    harness: 'claude',
    model: 'claude-sonnet-4-6',
    sessionContext: { showContextStats: false },
    session: {
      lastContextTokens: 50000,
      contextWindowTokens: 200000,
      lastCacheTouchAt: recentTouch,
      effectiveTtlSec: 300,
    },
  };
  const baseProps = {
    composerWrapRef: { current: null },
    fileInputRef: { current: null },
    inputRef: { current: null },
    acRef: { current: null },
    inDesktopSidebar: false,
    activeBot,
    settings: { harnesses: [], sessionContext: { showContextStats: false } },
    lang: 'en',
    draft: '',
    dragging: false,
    attachments: [],
    canSend: false,
    stopMode: false,
    availableModes: ['auto'],
    currentMode: 'auto',
    modeBusy: false,
    acContext: null,
    acOpen: false,
    acIndex: 0,
    acListLen: 0,
    canChangeMode: false,
    filteredCommands: [],
    mentionItems: [],
    onSetDraft: () => {},
    onSetCursorPos: () => {},
    onSetDragging: () => {},
    onSetAcDismissed: () => {},
    onSetAcIndex: () => {},
    onUploadFiles: () => {},
    onRemoveAttachment: () => {},
    onSend: async () => {},
    onSwitchMode: async () => {},
    onApplySlashCommand: () => {},
    onApplyMention: () => {},
  };

  const htmlOn = renderToStaticMarkup(
    React.createElement(ChatComposer, {
      ...baseProps,
      resolvedUiMode: makeUiMode({ contextCache: true }),
    }),
  );
  assert.ok(htmlOn.includes('chat.composer.contextRing'), 'context ring must render when contextCache=true');
  assert.ok(htmlOn.includes('TTL') || htmlOn.includes('hot') || htmlOn.includes('warm') || htmlOn.includes('5m'), `expected thermal info in context ring title, got: ${htmlOn}`);

  const htmlOff = renderToStaticMarkup(
    React.createElement(ChatComposer, {
      ...baseProps,
      settings: { harnesses: [], sessionContext: { showContextStats: true } },
      resolvedUiMode: makeUiMode({ contextCache: false }),
    }),
  );
  assert.equal(htmlOff.includes('chat.composer.contextRing'), false, 'context ring must hide when contextCache=false');
});

test('LiveTurnCard hides thinking content when showThinking=false while preserving prose and tools, and shows it when showThinking=true', async () => {
  const { LiveTurnCard } = await loadComponentModule('components/chat/LiveTurnCard.tsx');
  const liveTurn = {
    turnId: 'turn-1',
    text: 'Final visible answer.',
    steps: [{ seq: 1, kind: 'tool', tool: 'read_file src/app.ts', createdAt: 1001, order: 2 }],
    lastTool: 'read_file src/app.ts',
    toolCount: 1,
    startedAt: 1000,
    segmentSeq: 4,
    interimKind: 'thought',
    interimText: 'ACTIVE_TAIL_REASONING',
    interimOrder: 4,
    segments: [
      { seq: 1, kind: 'thought', text: 'SECRET_REASONING_STEP_1', createdAt: 1000, order: 1 },
      { seq: 2, kind: 'prose', text: 'Final visible answer.', createdAt: 1002, order: 3 },
    ],
  };

  // showThinking = true -> thought, tool, and prose all visible (when expanded)
  const htmlShown = renderToStaticMarkup(
    React.createElement(LiveTurnCard, {
      liveTurn,
      botId: 'bot-1',
      bots: [{ id: 'bot-1', name: 'Alpha' }],
      showThinking: true,
      lang: 'en',
      expanded: true,
      onToggle: () => {},
    }),
  );
  assert.ok(htmlShown.includes('live-tl-thought'), 'expected live-tl-thought when showThinking=true');
  assert.ok(htmlShown.includes('SECRET_REASONING_STEP_1'), 'expected archived thought text when showThinking=true');
  assert.ok(htmlShown.includes('ACTIVE_TAIL_REASONING'), 'expected active tail thought text when showThinking=true');
  assert.ok(htmlShown.includes('live-tl-tool-burst'), 'expected tool burst when showThinking=true');
  assert.ok(htmlShown.includes('live-tl-prose-bubble'), 'expected prose bubble when showThinking=true');
  assert.ok(htmlShown.includes('Final visible answer.'), 'expected prose text when showThinking=true');

  // showThinking = false -> both archived and active thoughts hidden; prose and tools preserved
  const htmlHidden = renderToStaticMarkup(
    React.createElement(LiveTurnCard, {
      liveTurn,
      botId: 'bot-1',
      bots: [{ id: 'bot-1', name: 'Alpha' }],
      showThinking: false,
      lang: 'en',
      expanded: true,
      onToggle: () => {},
    }),
  );
  assert.equal(htmlHidden.includes('live-tl-thought'), false, 'must hide live-tl-thought when showThinking=false');
  assert.equal(htmlHidden.includes('SECRET_REASONING_STEP_1'), false, 'must hide archived thought text when showThinking=false');
  assert.equal(htmlHidden.includes('ACTIVE_TAIL_REASONING'), false, 'must hide active tail thought text when showThinking=false');
  assert.ok(htmlHidden.includes('live-tl-tool-burst'), 'tool burst must remain visible when showThinking=false');
  assert.ok(htmlHidden.includes('live-tl-prose-bubble'), 'prose bubble must remain visible when showThinking=false');
  assert.ok(htmlHidden.includes('Final visible answer.'), 'prose text must remain visible when showThinking=false');

  // Collapsed mode: [tool_burst, active_thought] -> hiding thought keeps tool_burst visible
  const collapsedTurn = {
    turnId: 'turn-1b',
    text: '',
    steps: [{ seq: 1, kind: 'tool', tool: 'read_file src/app.ts', createdAt: 1001, order: 1 }],
    lastTool: 'read_file src/app.ts',
    toolCount: 1,
    startedAt: 1000,
    segmentSeq: 2,
    interimKind: 'thought',
    interimText: 'COLLAPSED_TAIL_THOUGHT',
    interimOrder: 2,
    segments: [],
  };
  const htmlCollapsedOff = renderToStaticMarkup(
    React.createElement(LiveTurnCard, {
      liveTurn: collapsedTurn,
      botId: 'bot-1',
      bots: [{ id: 'bot-1', name: 'Alpha' }],
      showThinking: false,
      lang: 'en',
      expanded: false,
      onToggle: () => {},
    }),
  );
  assert.equal(htmlCollapsedOff.includes('COLLAPSED_TAIL_THOUGHT'), false, 'collapsed mode must hide thought when showThinking=false');
  assert.ok(htmlCollapsedOff.includes('live-tl-tool-burst'), 'collapsed mode must preserve tool_burst when trailing thought is filtered out');

  // Thought-only live turn (expanded drawer fallback) -> must not leak thought text into drawerHistory
  const thoughtOnlyTurn = {
    turnId: 'turn-2',
    text: '',
    steps: [],
    lastTool: '',
    toolCount: 0,
    startedAt: 2000,
    segmentSeq: 1,
    interimKind: 'thought',
    interimText: 'ONLY_HIDDEN_THOUGHT',
    interimOrder: 1,
    segments: [{ seq: 1, kind: 'thought', text: 'ONLY_HIDDEN_THOUGHT', createdAt: 2000, order: 1 }],
  };
  const htmlThoughtOnlyOff = renderToStaticMarkup(
    React.createElement(LiveTurnCard, {
      liveTurn: thoughtOnlyTurn,
      botId: 'bot-1',
      bots: [{ id: 'bot-1', name: 'Alpha' }],
      showThinking: false,
      lang: 'en',
      expanded: true,
      onToggle: () => {},
    }),
  );
  assert.equal(htmlThoughtOnlyOff.includes('ONLY_HIDDEN_THOUGHT'), false, 'thought-only expanded drawer must not leak thought text');
  assert.equal(htmlThoughtOnlyOff.includes('live-tl-thought'), false);

  const htmlThoughtOnlyOn = renderToStaticMarkup(
    React.createElement(LiveTurnCard, {
      liveTurn: thoughtOnlyTurn,
      botId: 'bot-1',
      bots: [{ id: 'bot-1', name: 'Alpha' }],
      showThinking: true,
      lang: 'en',
      expanded: true,
      onToggle: () => {},
    }),
  );
  assert.ok(htmlThoughtOnlyOn.includes('ONLY_HIDDEN_THOUGHT'), 'thought-only turn must show thought text when showThinking=true');
});
