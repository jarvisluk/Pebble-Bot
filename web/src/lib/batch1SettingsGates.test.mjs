import assert from 'node:assert/strict';
import test from 'node:test';
import { dirname, resolve } from 'node:path';
import { fileURLToPath } from 'node:url';
import esbuild from 'esbuild';
import React from 'react';
import { renderToStaticMarkup } from 'react-dom/server';
import { I18N, SUPPORTED_LANGS, translate } from './i18n.ts';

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
        name: 'batch1-test-resolver',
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
  if (pred(node)) out.push(node);
  if (node.props && 'children' in node.props) collectNodes(node.props.children, pred, out);
  return out;
}

const SAMPLE_SETTINGS = {
  defaultHarness: 'claude',
  defaultModel: 'claude-sonnet-4-6',
  defaultModels: { claude: 'claude-sonnet-4-6', codex: 'gpt-5.3-codex' },
  defaultPermissionMode: 'auto',
  coordinatorCanApprove: false,
  harnesses: [
    {
      id: 'claude',
      label: 'Claude Code',
      installed: true,
      permissions: { modes: ['auto', 'ask', 'plan'], supportsNativeSandbox: true },
    },
    {
      id: 'codex',
      label: 'Codex',
      installed: true,
      permissions: { modes: ['auto', 'plan'], supportsNativeSandbox: true },
    },
  ],
};

test('all 32 batch-1 shared i18n keys exist across all 9 locales and preExpiryWarmCompact is removed from Web', () => {
  const requiredNewKeys = [
    'followGlobalDefault',
    'followGlobalCurrent',
    'followGlobalHarnessModelHint',
    'botCustomHarnessOverride',
    'botResetToGlobal',
    'botOverridesSectionDesc',
    'deviceGatesSection',
    'deviceRoleLabel',
    'deviceRoleRestoreHost',
    'deviceRoleLastHostWarnTitle',
    'deviceRoleLastHostWarnDesc',
    'deviceMaxPermModeLabel',
    'deviceMaxPermModeHint',
    'deviceMaxPermModeUnlimited',
    'deviceCapabilitiesLabel',
    'devicePermAgent',
    'devicePermExec',
    'devicePermFiles',
    'devicePermDesktop',
    'deviceGatesAdminOnlyHint',
    'deviceGateUnsupportedNode',
    'taskPermClampedBanner',
    'taskPermClampedParentBanner',
    'taskPermClampedBadge',
    'taskPermClampedDetail',
    'taskPermClampedOpenDevice',
    'coordCanApproveLabel',
    'coordCanApproveDesc',
    'coordCanApproveBotDesc',
    'coordCanApproveFollowGlobal',
    'coordCanApproveOn',
    'coordCanApproveOff',
  ];
  const removedWebKeys = [
    'sessionContextPreExpiryWarmCompact',
    'sessionContextPreExpiryWarmCompactDesc',
    'ctxPreExpiryWarmCompact',
    'ctxPreExpiryWarmCompactHint',
    'ctxPreExpiryWarmHarnessesLabel',
  ];
  for (const lang of SUPPORTED_LANGS) {
    const dict = I18N[lang];
    assert.ok(dict, `missing dict for ${lang}`);
    for (const key of requiredNewKeys) {
      assert.equal(typeof dict[key], 'string', `${lang}.${key} must exist`);
      assert.ok(dict[key].trim().length > 0, `${lang}.${key} must be non-empty`);
    }
    for (const removed of removedWebKeys) {
      assert.equal(removed in dict, false, `${lang}.${removed} should be removed from Web`);
    }
  }
});

test('ContextTab no longer renders preExpiryWarmCompact or duplicate showContextStats switches', async () => {
  const { ContextTab } = await loadComponentModule('components/settings/ContextTab.tsx');
  const html = renderToStaticMarkup(
    React.createElement(ContextTab, {
      active: true,
      subTab: 'policy',
      onSubTabChange: () => {},
      showDeveloperSettings: false,
      settings: {
        ...SAMPLE_SETTINGS,
        sessionContext: { autoRotate: true, showContextStats: true },
      },
      models: {},
      cacheProbeEvent: null,
      lang: 'en',
      onToast: () => {},
      onConfirm: () => {},
      onSettingsUpdated: () => {},
      onLoadModels: async () => [],
      onPreloadAllModels: () => {},
      onDirtyChange: () => {},
      onSavingChange: () => {},
      saveRef: { current: null },
      resetRef: { current: null },
    }),
  );
  assert.ok(html.includes('sCtxAutoRotate'));
  assert.equal(html.includes('sCtxPreExpiryWarmCompact'), false);
  assert.equal(html.includes('sCtxShowStats'), false);
});

test('ModelsTab renders coordinatorCanApprove switch, custom-harness overrides, and sends defaultModelsPatch', async (t) => {
  const fetchCalls = [];
  stubGlobal(t, 'fetch', async (url, init) => {
    fetchCalls.push({
      url: String(url),
      method: init?.method || 'GET',
      body: init?.body ? JSON.parse(String(init.body)) : undefined,
    });
    return makeJsonResponse(SAMPLE_SETTINGS);
  });

  const mod = await loadComponentModule('components/settings/ModelsTab.tsx', { useShim: true });
  mod.__resetHarness();
  let reloaded = 0;
  const props = {
    active: true,
    subTab: 'routing',
    onSubTabChange: () => {},
    harnessScope: 'local',
    onHarnessScopeChange: () => {},
    showDeveloperSettings: false,
    strictHarnessIsolation: false,
    onStrictHarnessIsolationChange: async () => {},
    bots: [
      { id: 'b-global', name: 'GlobalBot', harness: 'claude', harnessInherited: true, model: 'claude-sonnet-4-6', modelInherited: true },
      { id: 'b-custom-h', name: 'CodexBot', harness: 'codex', harnessInherited: false, model: '', modelInherited: true },
    ],
    settings: SAMPLE_SETTINGS,
    models: { claude: ['claude-sonnet-4-6'], codex: ['gpt-5.3-codex'] },
    lang: 'en',
    onToast: () => {},
    onSettingsUpdated: () => {},
    onReloadBots: async () => { reloaded += 1; },
    onLoadModels: async () => [],
    onDirtyChange: () => {},
    onSavingChange: () => {},
    saveRef: { current: null },
    resetRef: { current: null },
  };

  mod.__beginRender();
  const tree = mod.ModelsTab(props);

  // 1. Global coordinatorCanApprove switch
  const coordSw = collectNodes(tree, (n) => n.type === 'button' && n.props.id === 'sCoordinatorCanApprove')[0];
  assert.ok(coordSw, 'ModelsTab should render sCoordinatorCanApprove switch');
  assert.equal(coordSw.props['aria-checked'], false);
  coordSw.props.onClick();
  await new Promise((r) => setTimeout(r, 20));
  assert.ok(
    fetchCalls.some((c) => c.method === 'PUT' && c.url === '/api/settings' && c.body?.coordinatorCanApprove === true),
    'toggling sCoordinatorCanApprove should PUT coordinatorCanApprove=true',
  );

  // 2. Default model picker saves defaultModelsPatch preserving per-harness model
  const modelPicker = collectNodes(tree, (n) => n.props && n.props.id === 'sDefaultModel')[0];
  assert.ok(modelPicker);
  modelPicker.props.onChangeHarnessModel('codex', 'gpt-5.3-codex');
  await new Promise((r) => setTimeout(r, 20));
  assert.ok(
    fetchCalls.some(
      (c) =>
        c.method === 'PUT' &&
        c.url === '/api/settings' &&
        c.body?.defaultHarness === 'codex' &&
        c.body?.defaultModel === 'gpt-5.3-codex' &&
        c.body?.defaultModelsPatch?.codex === 'gpt-5.3-codex',
    ),
    'changing default harness/model should send defaultModelsPatch[h]=m',
  );

  // 3. Overridden bots includes custom-harness bot and one-click reset sends harness="" & model=""
  const resetBtn = collectNodes(tree, (n) => n.type === 'button' && n.props.className === 'bot-ov-chip-reset')[0];
  assert.ok(resetBtn, 'custom-harness bot should appear with one-click reset button');
  resetBtn.props.onClick();
  await new Promise((r) => setTimeout(r, 20));
  assert.ok(
    fetchCalls.some(
      (c) => c.method === 'PATCH' && c.url === '/api/bots/b-custom-h' && c.body?.harness === '' && c.body?.model === '',
    ),
    'botResetToGlobal should PATCH { harness: "", model: "" }',
  );
  assert.ok(reloaded >= 1);
});

test('CreateBotModal defaults to follow global (harness="" & model="") with allowFollowParent', async () => {
  const mod = await loadComponentModule('components/CreateBotModal.tsx', { useShim: true });
  mod.__resetHarness();
  const props = {
    open: true,
    bots: [],
    settings: SAMPLE_SETTINGS,
    models: { claude: ['claude-sonnet-4-6'] },
    lang: 'en',
    onClose: () => {},
    onCreated: async () => {},
    onLoadModels: async () => [],
  };
  mod.__beginRender();
  const tree = mod.CreateBotModal(props);
  const picker = collectNodes(tree, (n) => n.props && n.props.id === 'fModel')[0];
  assert.ok(picker, 'CreateBotModal should render fModel picker');
  assert.equal(picker.props.harness, '');
  assert.equal(picker.props.value, '');
  assert.equal(picker.props.allowFollowParent, true);
});

test('ChatSettingsPopover switches custom harness back to follow global with harness=""', async () => {
  const mod = await loadComponentModule('components/chat/ChatSettingsPopover.tsx', { useShim: true });
  mod.__resetHarness();
  const patches = [];
  const props = {
    open: true,
    activeBot: {
      id: 'bot-1',
      name: 'Bot 1',
      harness: 'codex',
      harnessInherited: false,
      model: 'gpt-5.3-codex',
      modelInherited: false,
      permissionMode: 'auto',
      permissionModeInherited: true,
    },
    settings: SAMPLE_SETTINGS,
    models: { claude: ['claude-sonnet-4-6'], codex: ['gpt-5.3-codex'] },
    lang: 'en',
    anchorRef: { current: null },
    onUpdateBotRuntime: async (_id, patch) => {
      patches.push(patch);
      return true;
    },
    onClose: () => {},
  };
  mod.__beginRender();
  const tree = mod.ChatSettingsPopover(props);
  const menu = collectNodes(tree, (n) => n.props && n.props.testIdPrefix === 'chatSettings')[0];
  assert.ok(menu);
  assert.equal(menu.props.allowFollowParent, true);
  assert.equal(menu.props.selectedHarness, 'codex');

  await menu.props.onConfirm('', '');
  assert.deepEqual(patches, [{ harness: '', model: '' }]);
});

test('PeerDetailDrawer renders device gates, client_only restore, and last-host confirmation guard', async (t) => {
  const fetchCalls = [];
  stubGlobal(t, 'document', { body: {} });
  stubGlobal(t, 'fetch', async (url, init) => {
    fetchCalls.push({
      url: String(url),
      method: init?.method || 'GET',
      body: init?.body ? JSON.parse(String(init.body)) : undefined,
    });
    return makeJsonResponse({ ok: true });
  });

  const mod = await loadComponentModule('components/settings/PeerDetailDrawer.tsx', { useShim: true });
  const confirms = [];

  // Case 1: Last executable online host -> disabling agent prompts confirmation first
  mod.__resetHarness();
  const hostProps = {
    peer: {
      id: 'mac-mini',
      name: 'Mac mini',
      isSelf: false,
      online: true,
      scheduleMode: 'auto',
      scheduleRank: 1,
      priorityTier: 'primary',
      allowPeerView: true,
      allowPeerControl: false,
      allowPeerIntranet: true,
      sourceKind: 'host',
      permissions: ['agent', 'exec', 'files', 'desktop'],
      maxPermissionMode: 'ask',
    },
    autoIndex: 0,
    autoTotal: 1,
    onlineExecutableHostCount: 1,
    selfVersion: '0.3.149',
    selfCanUpdate: false,
    busy: false,
    lang: 'en',
    onClose: () => {},
    onMoveAutoPeer: () => {},
    onChangeScheduleMode: () => {},
    onOpenDesktopTarget: () => {},
    onPullUpdate: () => {},
    onRemovePeer: () => {},
    onConfirm: (opts) => confirms.push(opts),
    onGatesChanged: async () => {},
    isNewerVersion: () => false,
  };
  mod.__beginRender();
  const hostTree = mod.PeerDetailDrawer(hostProps);
  const ceilingSel = collectNodes(hostTree, (n) => n.type === 'select' && n.props.id === 'peer-max-perm-mac-mini')[0];
  assert.ok(ceilingSel);
  assert.equal(ceilingSel.props.value, 'ask');

  const agentSwitch = collectNodes(hostTree, (n) => n.type === 'button' && n.props.id === 'peer-perm-mac-mini-agent')[0];
  assert.ok(agentSwitch);
  assert.equal(agentSwitch.props['aria-checked'], true);
  agentSwitch.props.onClick();
  assert.equal(confirms.length, 1, 'disabling agent on last online host must request confirmation');
  assert.equal(confirms[0].title, translate('en', 'deviceRoleLastHostWarnTitle'));
  await confirms[0].onOk();
  assert.ok(
    fetchCalls.some(
      (c) =>
        c.method === 'PATCH' &&
        c.url === '/api/cluster/hosts/mac-mini' &&
        Array.isArray(c.body?.permissions) &&
        !c.body.permissions.includes('agent'),
    ),
  );

  // Case 2: client_only online device can restore to host immediately
  mod.__resetHarness();
  const clientProps = {
    ...hostProps,
    peer: {
      ...hostProps.peer,
      id: 'ipad-pro',
      name: 'iPad Pro',
      scheduleMode: 'client_only',
      priorityTier: 'client_only',
    },
  };
  mod.__beginRender();
  const clientTree = mod.PeerDetailDrawer(clientProps);
  const restoreBtn = collectNodes(
    clientTree,
    (n) => n.type === 'button' && n.props.children === translate('en', 'deviceRoleRestoreHost'),
  )[0];
  assert.ok(restoreBtn, 'client_only online device should show restore host button');
  restoreBtn.props.onClick();
  await new Promise((r) => setTimeout(r, 20));
  assert.ok(
    fetchCalls.some(
      (c) => c.method === 'PATCH' && c.url === '/api/cluster/hosts/ipad-pro' && c.body?.priorityTier === 'standard',
    ),
  );
});

test('SubBotCard renders compact permission clamp badge when task.permissionClamp is set', async () => {
  const { SubBotCard } = await loadComponentModule('components/chat/SubBotCard.tsx');
  const html = renderToStaticMarkup(
    React.createElement(SubBotCard, {
      botId: 'bot-1',
      bots: [{ id: 'bot-1', name: 'Bot 1' }],
      tasks: [],
      lang: 'en',
      task: {
        id: 'tsk-1',
        botId: 'bot-1',
        kind: 'worker',
        title: 'Run checks',
        prompt: 'check',
        status: 'running',
        deviceId: 'mac-mini',
        delivery: 'wake',
        createdAt: '2026-12-29T10:00:00Z',
        permissionMode: 'ask',
        permissionClamp: {
          requestedMode: 'auto',
          effectiveMode: 'ask',
          ceilingMode: 'ask',
          deviceId: 'mac-mini',
          deviceName: 'Mac mini',
          reason: 'device_max_permission_mode',
        },
      },
    }),
  );
  assert.ok(html.includes('Capped: Supervised'), `expected clamp badge in SubBotCard markup, got: ${html}`);
});
