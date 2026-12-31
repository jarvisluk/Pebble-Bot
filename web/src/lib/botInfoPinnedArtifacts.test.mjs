import assert from 'node:assert/strict';
import test from 'node:test';
import { dirname, resolve } from 'node:path';
import { fileURLToPath } from 'node:url';
import esbuild from 'esbuild';
import React from 'react';
import { renderToStaticMarkup } from 'react-dom/server';
import { translate } from './i18n.ts';

const HERE = dirname(fileURLToPath(import.meta.url));
const SRC_ROOT = resolve(HERE, '..');
const REACT_URL = import.meta.resolve('react');
const REACT_JSX_URL = import.meta.resolve('react/jsx-runtime');

function stubGlobal(t, key, value) {
  const original = Object.getOwnPropertyDescriptor(globalThis, key);
  Object.defineProperty(globalThis, key, { value, configurable: true, writable: true });
  t.after(() => {
    if (original) Object.defineProperty(globalThis, key, original);
    else delete globalThis[key];
  });
}

function makeJsonResponse(body, status = 200) {
  return new Response(JSON.stringify(body), {
    status,
    headers: { 'Content-Type': 'application/json' },
  });
}

const MINI_REACT_SHIM = `
const states = [];
let stateIdx = 0;
let pendingEffects = [];
let activeCleanups = [];
let idCounter = 0;
export const Fragment = Symbol.for('test.fragment');
export function __resetHarness() {
  for (const fn of activeCleanups) { try { fn(); } catch {} }
  activeCleanups = []; states.length = 0; stateIdx = 0; pendingEffects = []; idCounter = 0;
}
export function __beginRender() { stateIdx = 0; pendingEffects = []; idCounter = 0; }
export function __flushEffects() {
  const list = pendingEffects.slice(); pendingEffects = [];
  for (const fn of list) { const cleanup = fn(); if (typeof cleanup === 'function') activeCleanups.push(cleanup); }
}
export function useState(init) {
  const idx = stateIdx++;
  if (!(idx in states)) states[idx] = typeof init === 'function' ? init() : init;
  return [states[idx], (v) => { states[idx] = typeof v === 'function' ? v(states[idx]) : v; }];
}
export function useRef(init) {
  const idx = stateIdx++;
  if (!(idx in states)) states[idx] = { current: init };
  return states[idx];
}
export function useEffect(fn) { pendingEffects.push(fn); }
export function useLayoutEffect(fn) { pendingEffects.push(fn); }
export function useCallback(fn) { return fn; }
export function useMemo(fn) { return fn(); }
export function useId() { return 'tid-' + (++idCounter); }
export function memo(c) { return c; }
export function lazy(loader) { return loader; }
export function Suspense({ children }) { return children; }
export function createElement(type, props, ...children) { return { type, props: { ...(props || {}), children } }; }
const ReactDefault = { Fragment, useState, useRef, useEffect, useLayoutEffect, useCallback, useMemo, useId, memo, lazy, Suspense, createElement };
export default ReactDefault;
`;

const MINI_JSX_SHIM = `
import { Fragment } from 'react';
export { Fragment };
export function jsx(type, props, key) { return { type, key, props: props || {} }; }
export const jsxs = jsx;
export const jsxDEV = jsx;
`;

async function loadComponentModule(relPath, { useShim = false } = {}) {
  const entry = resolve(SRC_ROOT, relPath);
  const res = await esbuild.build({
    ...(useShim
      ? {
          stdin: {
            contents: `export * from ${JSON.stringify(entry)}; export { __resetHarness, __beginRender, __flushEffects } from 'react';`,
            resolveDir: SRC_ROOT,
            loader: 'ts',
          },
        }
      : { entryPoints: [entry] }),
    bundle: true,
    format: 'esm',
    platform: 'node',
    write: false,
    jsx: 'automatic',
    plugins: [
      {
        name: 'botinfo-pinned-artifacts-test-resolver',
        setup(build) {
          build.onResolve({ filter: /\.css$/ }, () => ({ path: 'empty.css', namespace: 'empty-css' }));
          build.onLoad({ filter: /.*/, namespace: 'empty-css' }, () => ({ contents: '' }));
          build.onResolve({ filter: /\.svg(\?raw)?$/ }, () => ({ path: 'empty.svg', namespace: 'empty-svg' }));
          build.onLoad({ filter: /.*/, namespace: 'empty-svg' }, () => ({ contents: 'export default "<svg/>";', loader: 'js' }));
          if (useShim) {
            build.onResolve({ filter: /^react$/ }, () => ({ path: 'react', namespace: 'react-shim' }));
            build.onResolve({ filter: /^react\/jsx-runtime$/ }, () => ({ path: 'jsx', namespace: 'jsx-shim' }));
            build.onLoad({ filter: /.*/, namespace: 'react-shim' }, () => ({ contents: MINI_REACT_SHIM, loader: 'js' }));
            build.onLoad({ filter: /.*/, namespace: 'jsx-shim' }, () => ({ contents: MINI_JSX_SHIM, loader: 'js' }));
          } else {
            build.onResolve({ filter: /^react$/ }, () => ({ path: REACT_URL, external: true }));
            build.onResolve({ filter: /^react\/jsx-runtime$/ }, () => ({ path: REACT_JSX_URL, external: true }));
          }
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

function collectNodes(node, pred, out = []) {
  if (!node || typeof node !== 'object') return out;
  if (Array.isArray(node)) {
    for (const item of node) collectNodes(item, pred, out);
    return out;
  }
  if (typeof node.type === 'function') {
    collectNodes(node.type(node.props || {}), pred, out);
    return out;
  }
  if (pred(node)) out.push(node);
  if (node.props && 'children' in node.props) collectNodes(node.props.children, pred, out);
  return out;
}

const SAMPLE_DETAIL = {
  id: 'bot_alpha',
  name: 'Alpha',
  workspace: '/tmp/alpha',
  harness: 'opencode',
  model: 'gpt-5',
  busy: false,
  compacting: false,
  instructions: '',
};

const SAMPLE_BOTS = [
  {
    id: 'bot_alpha',
    name: 'Alpha',
    harness: 'opencode',
    model: 'gpt-5',
    busy: false,
    compacting: false,
  },
];

const SAMPLE_ARTIFACTS = [
  {
    botId: 'bot_alpha',
    path: 'artifacts/weekly-report.md',
    title: 'Weekly Report',
    mimeType: 'text/markdown',
    updatedAt: '2026-12-31T10:00:00Z',
  },
  {
    botId: 'bot_alpha',
    path: 'artifacts/missing.pdf',
    title: 'Archived Deck',
    mimeType: 'application/pdf',
    updatedAt: '2026-12-30T10:00:00Z',
    missing: true,
  },
];

function makeBaseBotInfoProps(overrides = {}) {
  return {
    open: true,
    detail: SAMPLE_DETAIL,
    bots: SAMPLE_BOTS,
    tasks: [],
    pinnedArtifacts: [],
    nodes: [],
    settings: null,
    models: {},
    routineRefreshSeq: 0,
    lang: 'zh-CN',
    activeSection: 'overview',
    onBack: () => {},
    onToast: () => {},
    onConfirm: () => {},
    onBotUpdated: () => {},
    onBotDeleted: () => {},
    onReloadBots: async () => {},
    onLoadModels: async () => {},
    onRefreshDetail: async () => {},
    onTasksLoaded: () => {},
    onArtifactsLoaded: () => {},
    onOpenArtifact: () => {},
    onUnpinArtifact: async () => {},
    onInspectTask: () => {},
    ...overrides,
  };
}

test('BotInfoView hides pinned artifacts section completely when empty', async () => {
  const { BotInfoView } = await loadComponentModule('components/BotInfoView.tsx');
  for (const lang of ['zh-CN', 'en']) {
    const html = renderToStaticMarkup(
      React.createElement(BotInfoView, makeBaseBotInfoProps({ lang, pinnedArtifacts: [] })),
    );
    assert.ok(!html.includes('id="botInfoPinnedArtifacts"'), `should not render list container for ${lang}`);
    assert.ok(!html.includes(translate(lang, 'pinnedArtifacts')), `should not render section header for ${lang}`);
    assert.ok(!html.includes(translate(lang, 'pinnedArtifactsEmpty')), `should not render empty placeholder for ${lang}`);
  }
});

test('BotInfoView renders pinned artifacts section with items and opens/unpins them directly', async () => {
  const { BotInfoView } = await loadComponentModule('components/BotInfoView.tsx');
  for (const lang of ['zh-CN', 'en']) {
    const html = renderToStaticMarkup(
      React.createElement(BotInfoView, makeBaseBotInfoProps({ lang, pinnedArtifacts: SAMPLE_ARTIFACTS })),
    );
    assert.ok(html.includes('id="botInfoPinnedArtifacts"'), `should render list container for ${lang}`);
    assert.ok(html.includes(translate(lang, 'pinnedArtifacts')), `should render section header for ${lang}`);
    assert.ok(html.includes('<span class="p-art-count">2</span>'), `should show artifact count for ${lang}`);
    assert.ok(html.includes('Weekly Report'), `should show artifact title for ${lang}`);
    assert.ok(html.includes(translate(lang, 'artifactFileMissing')), `should show missing state for ${lang}`);
  }

  const mod = await loadComponentModule('components/BotInfoView.tsx', { useShim: true });
  mod.__resetHarness();
  const opened = [];
  const unpinned = [];
  mod.__beginRender();
  const tree = mod.BotInfoView(
    makeBaseBotInfoProps({
      pinnedArtifacts: SAMPLE_ARTIFACTS,
      onOpenArtifact: (botId, path, title) => opened.push({ botId, path, title }),
      onUnpinArtifact: async (botId, path) => { unpinned.push({ botId, path }); },
    }),
  );
  const openBtns = collectNodes(tree, (n) => n.type === 'button' && n.props?.className === 'p-art-main');
  assert.equal(openBtns.length, 2);
  assert.equal(openBtns[0].props.disabled, false);
  assert.equal(openBtns[1].props.disabled, true);
  openBtns[0].props.onClick();
  assert.deepEqual(opened, [{ botId: 'bot_alpha', path: 'artifacts/weekly-report.md', title: 'Weekly Report' }]);

  const unpinBtns = collectNodes(tree, (n) => n.type === 'button' && typeof n.props?.className === 'string' && n.props.className.includes('p-art-unpin'));
  assert.equal(unpinBtns.length, 2);
  unpinBtns[0].props.onClick();
  assert.deepEqual(unpinned, [{ botId: 'bot_alpha', path: 'artifacts/weekly-report.md' }]);
});

test('BotInfoView fetches pinned artifacts once on open without duplicate section fetch', async (t) => {
  const fetchedUrls = [];
  stubGlobal(t, 'fetch', async (url) => {
    const s = String(url);
    fetchedUrls.push(s);
    if (s.includes('/pinned-artifacts')) {
      return makeJsonResponse({ artifacts: SAMPLE_ARTIFACTS });
    }
    if (s.includes('/routines')) return makeJsonResponse({ routines: [] });
    if (s.includes('/desktop/targets')) return makeJsonResponse({ targets: [] });
    if (s.includes('/projects')) return makeJsonResponse({ projects: [] });
    if (s.includes('/vault')) return makeJsonResponse({ items: [] });
    if (s.includes('/tasks')) return makeJsonResponse({ tasks: [] });
    return makeJsonResponse({});
  });

  const mod = await loadComponentModule('components/BotInfoView.tsx', { useShim: true });
  mod.__resetHarness();
  const loaded = [];
  mod.__beginRender();
  const tree = mod.BotInfoView(
    makeBaseBotInfoProps({
      pinnedArtifacts: SAMPLE_ARTIFACTS,
      onArtifactsLoaded: (botId, list) => loaded.push({ botId, count: list.length }),
    }),
  );
  // Traverse into BotPinnedArtifactsSection to ensure it does not register a duplicate fetch effect.
  collectNodes(tree, () => false);
  mod.__flushEffects();
  await new Promise((r) => setTimeout(r, 10));

  const pinnedFetches = fetchedUrls.filter((u) => u.includes('/api/bots/bot_alpha/pinned-artifacts'));
  assert.equal(pinnedFetches.length, 1);
  assert.deepEqual(loaded, [{ botId: 'bot_alpha', count: 2 }]);
});

test('BotDetailPanel workspace sidebar preserves empty state and pPinnedArtifacts id', async () => {
  const { BotPinnedArtifactsSection } = await loadComponentModule('components/bot-detail/BotPinnedArtifactsSection.tsx');
  const html = renderToStaticMarkup(
    React.createElement(BotPinnedArtifactsSection, {
      open: true,
      botId: 'bot_alpha',
      artifacts: [],
      lang: 'zh-CN',
      onArtifactsLoaded: () => {},
      onOpenArtifact: () => {},
      onUnpinArtifact: async () => {},
    }),
  );
  assert.ok(html.includes('id="pPinnedArtifacts"'));
  assert.ok(html.includes(translate('zh-CN', 'pinnedArtifacts')));
  assert.ok(html.includes(translate('zh-CN', 'pinnedArtifactsEmpty')));
});
