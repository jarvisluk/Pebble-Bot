import assert from 'node:assert/strict';
import test from 'node:test';
import { dirname, resolve } from 'node:path';
import { fileURLToPath } from 'node:url';
import esbuild from 'esbuild';
import React from 'react';
import { renderToStaticMarkup } from 'react-dom/server';
import {
  addNodeWorkspace,
  fetchNodeWorkspaces,
  removeNodeWorkspace,
} from './apiMesh.ts';
import { I18N, SUPPORTED_LANGS, translate } from './i18n.ts';
import { classifyI18nKey } from './i18nNamespaces.ts';
import {
  canEditPeerWorkspaces,
  extractWorkspaceAuthDetails,
  fallbackAuthorizedWorkspaces,
  formatApprovalRawInput,
  hasApprovalRawInput,
  isWorkspaceBoundToProjectError,
  parseApprovalRawInput,
  resolveApprovalActions,
  workspaceDisplayLabel,
} from './workspaceAuth.ts';

const HERE = dirname(fileURLToPath(import.meta.url));
const SRC_ROOT = resolve(HERE, '..');
const REACT_URL = import.meta.resolve('react');
const REACT_JSX_URL = import.meta.resolve('react/jsx-runtime');

function stubGlobal(t, key, value) {
  const original = Object.getOwnPropertyDescriptor(globalThis, key);
  Object.defineProperty(globalThis, key, { value, configurable: true, writable: true });
  t.after(() => {
    if (original) {
      Object.defineProperty(globalThis, key, original);
    } else {
      delete globalThis[key];
    }
  });
}

function makeJsonResponse(body, status = 200, headers = {}) {
  return new Response(JSON.stringify(body), {
    status,
    headers: { 'Content-Type': 'application/json', ...headers },
  });
}

const MINI_REACT_SHIM = `
const states = [];
let stateIdx = 0;
let pendingEffects = [];
let activeCleanups = [];

export const Fragment = Symbol.for('test.fragment');

export function __resetHarness() {
  for (const fn of activeCleanups) { try { fn(); } catch {} }
  activeCleanups = [];
  states.length = 0;
  stateIdx = 0;
  pendingEffects = [];
}

export function __beginRender() {
  stateIdx = 0;
  pendingEffects = [];
}

export function __flushEffects() {
  const list = pendingEffects.slice();
  pendingEffects = [];
  for (const fn of list) {
    const cleanup = fn();
    if (typeof cleanup === 'function') activeCleanups.push(cleanup);
  }
}

export function useState(init) {
  const idx = stateIdx++;
  if (!(idx in states)) {
    states[idx] = typeof init === 'function' ? init() : init;
  }
  const setState = (next) => {
    states[idx] = typeof next === 'function' ? next(states[idx]) : next;
  };
  return [states[idx], setState];
}

export function useEffect(fn) {
  pendingEffects.push(fn);
}

export function createElement(type, props, ...children) {
  const p = { ...(props || {}) };
  if (children.length === 1) p.children = children[0];
  else if (children.length > 1) p.children = children;
  return { type, props: p };
}

export default { Fragment, useState, useEffect, createElement };
`;

async function loadComponentModule(relPath, opts = {}) {
  const entry = resolve(SRC_ROOT, relPath);
  const useShim = Boolean(opts.useShim);
  const plugins = [
    {
      name: 'strip-css',
      setup(build) {
        build.onResolve({ filter: /\.css$/ }, (args) => ({
          path: args.path,
          namespace: 'empty-css',
        }));
        build.onLoad({ filter: /.*/, namespace: 'empty-css' }, () => ({
          contents: '',
          loader: 'js',
        }));
      },
    },
    {
      name: 'portal-passthrough',
      setup(build) {
        build.onResolve({ filter: /^react-dom$/ }, () => ({ path: 'react-dom', namespace: 'portal-shim' }));
        build.onLoad({ filter: /^react-dom$/, namespace: 'portal-shim' }, () => ({
          contents: 'export function createPortal(node) { return node; } export default { createPortal };',
          loader: 'js',
        }));
      },
    },
  ];

  if (useShim) {
    plugins.push({
      name: 'shim-react',
      setup(build) {
        build.onResolve({ filter: /^react$/ }, () => ({ path: 'react', namespace: 'shim' }));
        build.onResolve({ filter: /^react\/jsx-runtime$/ }, () => ({ path: 'react/jsx-runtime', namespace: 'shim' }));
        build.onLoad({ filter: /^react$/, namespace: 'shim' }, () => ({
          contents: MINI_REACT_SHIM,
          loader: 'js',
        }));
        build.onLoad({ filter: /^react\/jsx-runtime$/, namespace: 'shim' }, () => ({
          contents:
            'export const Fragment = Symbol.for("test.fragment");' +
            'export function jsx(type, props, key) { return { type, props: props || {}, key }; }' +
            'export const jsxs = jsx;',
          loader: 'js',
        }));
      },
    });
  } else {
    plugins.push({
      name: 'resolve-real-react',
      setup(build) {
        build.onResolve({ filter: /^react$/ }, () => ({ path: REACT_URL, external: true }));
        build.onResolve({ filter: /^react\/jsx-runtime$/ }, () => ({ path: REACT_JSX_URL, external: true }));
      },
    });
  }

  const buildOpts = useShim
    ? {
        stdin: {
          contents: `
            export * from '${entry}';
            export { __resetHarness, __beginRender, __flushEffects } from 'react';
          `,
          resolveDir: SRC_ROOT,
          loader: 'tsx',
        },
      }
    : { entryPoints: [entry] };

  const result = await esbuild.build({
    ...buildOpts,
    bundle: true,
    write: false,
    format: 'esm',
    platform: 'node',
    jsx: 'automatic',
    plugins,
  });
  const code = result.outputFiles[0].text;
  const dataUrl = `data:text/javascript;base64,${Buffer.from(code, 'utf8').toString('base64')}`;
  return import(dataUrl);
}

function collectNodes(node, predicate, out = []) {
  if (!node || typeof node !== 'object') return out;
  if (Array.isArray(node)) {
    for (const item of node) collectNodes(item, predicate, out);
    return out;
  }
  if (typeof node.type === 'function') {
    return collectNodes(node.type(node.props || {}), predicate, out);
  }
  if (predicate(node)) out.push(node);
  if (node.props && node.props.children !== undefined) {
    collectNodes(node.props.children, predicate, out);
  }
  return out;
}

function textContentOf(node) {
  if (node === null || node === undefined || typeof node === 'boolean') return '';
  if (typeof node === 'string' || typeof node === 'number') return String(node);
  if (Array.isArray(node)) return node.map(textContentOf).join('');
  if (typeof node === 'object') {
    if (typeof node.type === 'function') return textContentOf(node.type(node.props || {}));
    return textContentOf(node.props?.children);
  }
  return '';
}

async function waitFor(cond, timeoutMs = 2000) {
  const deadline = Date.now() + timeoutMs;
  while (!cond()) {
    if (Date.now() > deadline) {
      throw new Error('waitFor timed out');
    }
    await new Promise((r) => setTimeout(r, 5));
  }
}

test('all 17 workspace-auth and authorized-folders i18n keys exist across all 9 locales with proper namespaces', () => {
  const peerKeys = [
    'peerAuthorizedFoldersTitle',
    'peerAuthorizedFoldersHint',
    'peerAuthorizedFoldersEmpty',
    'peerAuthorizedFolderPathPlaceholder',
    'peerAuthorizedFolderAddBtn',
    'peerAuthorizedFolderRemoveBtn',
    'peerAuthorizedFolderRemoveConfirm',
    'peerAuthorizedFolderSyncedBadge',
    'peerAuthorizedFolderBoundHint',
    'peerAuthorizedFolderOfflineHint',
    'peerAuthorizedFolderMissingBadge',
  ];
  const approvalKeys = [
    'permKind_workspace_auth',
    'approvalWorkspaceDeviceLabel',
    'approvalWorkspacePathLabel',
    'approvalWorkspaceTaskLabel',
    'approvalWorkspaceAllowOnce',
    'approvalWorkspaceAllowAlways',
  ];

  for (const k of peerKeys) {
    assert.equal(classifyI18nKey(k), 'cluster', `${k} must map to cluster namespace`);
  }
  for (const k of approvalKeys) {
    assert.equal(classifyI18nKey(k), 'core', `${k} must map to core namespace`);
  }

  for (const loc of SUPPORTED_LANGS) {
    for (const k of [...peerKeys, ...approvalKeys]) {
      const val = I18N[loc][k];
      assert.ok(typeof val === 'string' && val.trim().length > 0, `missing ${k} for ${loc}`);
    }
    const rendered = translate(loc, 'peerAuthorizedFolderRemoveConfirm', { path: '~/codespace' });
    assert.ok(rendered.includes('~/codespace'), `${loc} confirm string must interpolate {path}`);
  }
});

test('apiMesh node workspace APIs issue expected URLs, methods, bodies, and error details', async (t) => {
  const calls = [];
  stubGlobal(t, 'fetch', async (url, init = {}) => {
    calls.push({ url, method: init.method || 'GET', body: init.body });
    if (url.includes('ws-bound')) {
      return makeJsonResponse(
        { error: 'workspace is bound to a synced project', code: 'workspace_bound_to_project' },
        409,
      );
    }
    if ((init.method || 'GET') === 'POST') {
      return makeJsonResponse({
        workspace: { id: 'ws-new', name: 'codespace', path: '/Users/alice/codespace', displayPath: '~/codespace', exists: true },
        workspaces: [
          { id: 'ws-new', name: 'codespace', path: '/Users/alice/codespace', displayPath: '~/codespace', exists: true },
        ],
      });
    }
    if ((init.method || 'GET') === 'DELETE') {
      return makeJsonResponse({ ok: true, workspaces: [] });
    }
    return makeJsonResponse({
      homeDir: '/Users/alice',
      workspaces: [
        { id: 'ws-1', name: 'codespace', path: '/Users/alice/codespace', displayPath: '~/codespace', exists: true },
      ],
    });
  });

  const localRes = await fetchNodeWorkspaces();
  assert.equal(localRes.homeDir, '/Users/alice');
  assert.equal(localRes.workspaces.length, 1);
  assert.equal(calls[0].url, '/api/node/workspaces');
  assert.equal(calls[0].method, 'GET');

  await fetchNodeWorkspaces('peer/mac mini');
  assert.equal(calls[1].url, '/api/node/workspaces?peerId=peer%2Fmac%20mini');

  const added = await addNodeWorkspace('~/codespace', { peerId: 'mac-mini', name: 'Code' });
  assert.equal(added.workspace.id, 'ws-new');
  assert.equal(calls[2].url, '/api/node/workspaces?peerId=mac-mini');
  assert.equal(calls[2].method, 'POST');
  assert.deepEqual(JSON.parse(calls[2].body), { path: '~/codespace', name: 'Code' });

  await addNodeWorkspace('~/projects');
  assert.equal(calls[3].url, '/api/node/workspaces');
  assert.deepEqual(JSON.parse(calls[3].body), { path: '~/projects' });

  const removed = await removeNodeWorkspace('ws/1', 'mac-mini');
  assert.equal(removed.ok, true);
  assert.equal(calls[4].url, '/api/node/workspaces/ws%2F1?peerId=mac-mini');
  assert.equal(calls[4].method, 'DELETE');

  await removeNodeWorkspace('ws-local');
  assert.equal(calls[5].url, '/api/node/workspaces/ws-local');

  await assert.rejects(
    () => removeNodeWorkspace('ws-bound', 'mac-mini'),
    (err) => isWorkspaceBoundToProjectError(err),
  );
});

test('workspaceAuth helpers parse JSON string/object rawInput and resolve labels properly', () => {
  const jsonStringApproval = {
    id: 'apr-1',
    botId: 'coder',
    toolName: 'workspace_auth',
    kind: 'workspace_auth',
    rawInput: JSON.stringify({
      deviceId: 'mac-mini',
      deviceName: 'Mac mini',
      path: '/Users/alice/codespace/very/deep/repo-name',
      taskTitle: 'Fix auth bug',
      taskSummary: 'Need write access to run tests',
    }),
    options: [
      { id: 'opt-once', kind: 'allow_once', label: 'Server Once' },
      { id: 'opt-always', kind: 'allow_always', label: 'Server Always' },
      { id: 'opt-reject', kind: 'reject', label: 'Server Reject' },
    ],
    createdAt: '2026-12-29T00:00:00Z',
  };

  const details = extractWorkspaceAuthDetails(jsonStringApproval);
  assert.deepEqual(details, {
    deviceId: 'mac-mini',
    deviceName: 'Mac mini',
    path: '/Users/alice/codespace/very/deep/repo-name',
    taskTitle: 'Fix auth bug',
    taskSummary: 'Need write access to run tests',
  });
  assert.equal(hasApprovalRawInput(jsonStringApproval.rawInput), true);
  assert.ok(formatApprovalRawInput(jsonStringApproval.rawInput).includes('"deviceName": "Mac mini"'));

  const objectApproval = {
    ...jsonStringApproval,
    deviceId: 'predator',
    taskTitle: 'Fallback Title',
    rawInput: { path: '/srv/work' },
  };
  assert.deepEqual(extractWorkspaceAuthDetails(objectApproval), {
    deviceId: 'predator',
    deviceName: 'predator',
    path: '/srv/work',
    taskTitle: 'Fallback Title',
    taskSummary: '',
  });
  assert.equal(parseApprovalRawInput('not-valid-json'), null);
  assert.equal(extractWorkspaceAuthDetails({ ...jsonStringApproval, kind: 'shell' }), null);

  const tZh = (k) => translate('zh-CN', k);
  const wsActions = resolveApprovalActions(jsonStringApproval, tZh);
  assert.equal(wsActions.allowOnceLabel, '仅本次放行');
  assert.equal(wsActions.allowAlwaysLabel, '加入永久授权目录');
  assert.equal(wsActions.rejectLabel, '拒绝');
  assert.equal(wsActions.allowOnceOpt?.id, 'opt-once');
  assert.equal(wsActions.allowAlwaysOpt?.id, 'opt-always');
  assert.equal(wsActions.rejectOpt?.id, 'opt-reject');
  assert.equal(wsActions.showAllowAlways, true);

  const shellWithCustomLabels = resolveApprovalActions(
    {
      kind: 'shell',
      options: [
        { id: 'o1', kind: 'allow_once', label: 'Run command' },
        { id: 'o2', kind: 'allow_always', label: '  ' },
        { id: 'o3', kind: 'reject', label: 'Cancel run' },
      ],
    },
    (k) => translate('en', k),
  );
  assert.equal(shellWithCustomLabels.allowOnceLabel, 'Run command');
  assert.equal(shellWithCustomLabels.allowAlwaysLabel, translate('en', 'approvalAllowAlways'));
  assert.equal(shellWithCustomLabels.rejectLabel, 'Cancel run');

  assert.equal(canEditPeerWorkspaces({ isSelf: true, online: false, scheduleMode: 'auto' }), true);
  assert.equal(canEditPeerWorkspaces({ isSelf: false, online: true, scheduleMode: 'on_demand' }), true);
  assert.equal(canEditPeerWorkspaces({ isSelf: false, online: false, scheduleMode: 'auto' }), false);
  assert.equal(canEditPeerWorkspaces({ isSelf: false, online: true, scheduleMode: 'client_only' }), false);
  assert.equal(
    workspaceDisplayLabel({ path: '/Users/alice/codespace', displayPath: '~/codespace' }),
    '~/codespace',
  );
  assert.equal(
    fallbackAuthorizedWorkspaces([{ id: '1', name: 'repo', path: '/tmp/repo', projectId: 'p1', exists: false }])[0].exists,
    false,
  );
});

test('ApprovalCard renders workspace_auth details, localized labels, and fires reply callbacks', async () => {
  const { ApprovalCard } = await loadComponentModule('components/ApprovalCard.tsx');
  const wsApproval = {
    id: 'apr-ws-1',
    botId: 'coder',
    toolName: 'workspace_auth',
    kind: 'workspace_auth',
    rawInput: JSON.stringify({
      deviceId: 'mac-mini',
      deviceName: 'Mac mini Studio',
      path: '/Users/alice/codespace/pebble-core',
      taskTitle: 'Run integration tests',
      taskSummary: 'Execute go test on remote host',
    }),
    options: [
      { id: 'allow-1', kind: 'allow_once', label: 'Allow' },
      { id: 'always-1', kind: 'allow_always', label: 'Always' },
      { id: 'reject-1', kind: 'reject', label: 'Deny' },
    ],
    createdAt: '2026-12-29T00:00:00Z',
  };

  const zhHtml = renderToStaticMarkup(
    React.createElement(ApprovalCard, {
      approval: wsApproval,
      lang: 'zh-CN',
      onReply: async () => {},
    }),
  );
  assert.ok(zhHtml.includes('目录授权'));
  assert.ok(zhHtml.includes('目标设备'));
  assert.ok(zhHtml.includes('Mac mini Studio'));
  assert.ok(zhHtml.includes('请求目录'));
  assert.ok(zhHtml.includes('/Users/alice/codespace/pebble-core'));
  assert.ok(zhHtml.includes('apr-ws-path mono'));
  assert.ok(zhHtml.includes('关联任务'));
  assert.ok(zhHtml.includes('Run integration tests'));
  assert.ok(zhHtml.includes('Execute go test on remote host'));
  assert.ok(zhHtml.includes('仅本次放行'));
  assert.ok(zhHtml.includes('加入永久授权目录'));
  assert.ok(zhHtml.includes('拒绝'));

  const enCustomShellHtml = renderToStaticMarkup(
    React.createElement(ApprovalCard, {
      approval: {
        id: 'apr-sh-1',
        botId: 'coder',
        toolName: 'bash',
        kind: 'shell',
        summary: 'ls -la',
        options: [
          { id: 'sh-once', kind: 'allow_once', label: 'Run Once Now' },
          { id: 'sh-always', kind: 'allow_always', label: '' },
          { id: 'sh-reject', kind: 'reject', label: 'Block Command' },
        ],
        createdAt: '2026-12-29T00:00:00Z',
      },
      lang: 'en',
      onReply: async () => {},
    }),
  );
  assert.ok(enCustomShellHtml.includes('Run Once Now'));
  assert.ok(enCustomShellHtml.includes(translate('en', 'approvalAllowAlways')));
  assert.ok(enCustomShellHtml.includes('Block Command'));

  // Headless interaction test: type reason and click all 3 buttons
  const mod = await loadComponentModule('components/ApprovalCard.tsx', { useShim: true });
  mod.__resetHarness();
  const replies = [];
  const onReply = async (id, decision, optionId, reason) => {
    replies.push({ id, decision, optionId, reason });
  };
  mod.__beginRender();
  const tree = mod.ApprovalCard({ approval: wsApproval, lang: 'en', onReply });
  const inputs = collectNodes(tree, (n) => n.type === 'input');
  assert.equal(inputs.length, 1);
  inputs[0].props.onChange({ target: { value: 'not needed right now' } });

  mod.__beginRender();
  const treeWithReason = mod.ApprovalCard({ approval: wsApproval, lang: 'en', onReply });
  const buttons = collectNodes(treeWithReason, (n) => n.type === 'button');
  const byText = new Map(buttons.map((b) => [textContentOf(b).trim(), b]));
  assert.ok(byText.has('Allow Once'));
  assert.ok(byText.has('Add Permanently'));
  assert.ok(byText.has('Deny'));

  await byText.get('Allow Once').props.onClick();
  await byText.get('Add Permanently').props.onClick();
  await byText.get('Deny').props.onClick();

  assert.deepEqual(replies, [
    { id: 'apr-ws-1', decision: 'allow_once', optionId: 'allow-1', reason: undefined },
    { id: 'apr-ws-1', decision: 'allow_always', optionId: 'always-1', reason: undefined },
    { id: 'apr-ws-1', decision: 'reject', optionId: 'reject-1', reason: 'not needed right now' },
  ]);
});

test('PeerDetailDrawer renders offline read-only fallback and online add/remove/409 flows', async (t) => {
  stubGlobal(t, 'document', { body: {} });

  // 1. Offline device read-only SSR check
  const { PeerDetailDrawer } = await loadComponentModule('components/settings/PeerDetailDrawer.tsx');
  const offlinePeer = {
    id: 'node-offline',
    name: 'Offline MacBook',
    isSelf: false,
    online: false,
    scheduleMode: 'auto',
    scheduleRank: 2,
    allowPeerView: false,
    allowPeerControl: false,
    workspaces: [
      { id: 'ws-sync', name: 'pebble', path: '/Users/bob/pebble', displayPath: '~/pebble', projectId: 'proj-1', exists: true },
      { id: 'ws-miss', name: 'scratch', path: '/Users/bob/scratch', displayPath: '~/scratch', exists: false },
    ],
  };

  const offlineHtml = renderToStaticMarkup(
    React.createElement(PeerDetailDrawer, {
      peer: offlinePeer,
      autoIndex: 1,
      autoTotal: 2,
      selfVersion: '0.3.147',
      selfCanUpdate: false,
      busy: false,
      lang: 'zh-CN',
      onClose: () => {},
      onMoveAutoPeer: () => {},
      onChangeScheduleMode: () => {},
      onOpenDesktopTarget: () => {},
      onPullUpdate: () => {},
      onRemovePeer: () => {},
      isNewerVersion: () => false,
    }),
  );
  assert.ok(offlineHtml.includes('授权目录'));
  assert.ok(offlineHtml.includes('设备离线，上线后可修改授权目录'));
  assert.ok(offlineHtml.includes('~/pebble'));
  assert.ok(offlineHtml.includes('同步项目'));
  assert.ok(offlineHtml.includes('已绑定同步项目，请在「项目」设置中解绑'));
  assert.ok(offlineHtml.includes('~/scratch'));
  assert.ok(offlineHtml.includes('目录尚未创建'));
  assert.ok(!offlineHtml.includes('peer-ws-form'), 'offline drawer must not render add form');
  assert.ok(!offlineHtml.includes('peer-ws-rm'), 'offline drawer must not render remove buttons');

  // 2. Online device interactive flow (fetch, add, confirm-remove, and 409 bound error)
  let serverWorkspaces = [
    { id: 'ws-1', name: 'codespace', path: '/Users/alice/codespace', displayPath: '~/codespace', exists: true },
    { id: 'ws-proj', name: 'bot-hub', path: '/Users/alice/bot-hub', displayPath: '~/bot-hub', projectId: 'bot-hub', exists: true },
    { id: 'ws-race-bound', name: 'race-bound', path: '/Users/alice/race', displayPath: '~/race', exists: true },
  ];
  const fetchCalls = [];
  stubGlobal(t, 'fetch', async (url, init = {}) => {
    const method = init.method || 'GET';
    fetchCalls.push({ url, method, body: init.body });
    if (method === 'GET' && url === '/api/node/workspaces?peerId=mac-mini') {
      return makeJsonResponse({ homeDir: '/Users/alice', workspaces: serverWorkspaces });
    }
    if (method === 'POST' && url === '/api/node/workspaces?peerId=mac-mini') {
      const parsed = JSON.parse(init.body);
      const next = { id: 'ws-2', name: 'work', path: parsed.path, displayPath: parsed.path, exists: false };
      serverWorkspaces = [...serverWorkspaces, next];
      return makeJsonResponse({ workspace: next, workspaces: serverWorkspaces });
    }
    if (method === 'DELETE' && url === '/api/node/workspaces/ws-1?peerId=mac-mini') {
      serverWorkspaces = serverWorkspaces.filter((w) => w.id !== 'ws-1');
      return makeJsonResponse({ ok: true, workspaces: serverWorkspaces });
    }
    if (method === 'DELETE' && url === '/api/node/workspaces/ws-race-bound?peerId=mac-mini') {
      return makeJsonResponse(
        { error: 'bound to synced project', code: 'workspace_bound_to_project' },
        409,
      );
    }
    return makeJsonResponse({ error: 'unexpected route' }, 500);
  });

  const drawerMod = await loadComponentModule('components/settings/PeerDetailDrawer.tsx', { useShim: true });
  drawerMod.__resetHarness();

  const onlinePeer = {
    id: 'mac-mini',
    name: 'Mac mini',
    isSelf: false,
    online: true,
    scheduleMode: 'auto',
    scheduleRank: 1,
    allowPeerView: true,
    allowPeerControl: true,
    workspaces: [],
  };
  let refreshCount = 0;
  const toasts = [];
  const confirms = [];
  const props = {
    peer: onlinePeer,
    autoIndex: 0,
    autoTotal: 1,
    selfVersion: '0.3.147',
    selfCanUpdate: false,
    busy: false,
    lang: 'en',
    onClose: () => {},
    onMoveAutoPeer: () => {},
    onChangeScheduleMode: () => {},
    onOpenDesktopTarget: () => {},
    onPullUpdate: () => {},
    onRemovePeer: () => {},
    onToast: (m) => toasts.push(m),
    onConfirm: (opts) => confirms.push(opts),
    onWorkspacesChanged: async () => { refreshCount += 1; },
    isNewerVersion: () => false,
  };

  // Initial render triggers GET /api/node/workspaces?peerId=mac-mini
  drawerMod.__beginRender();
  drawerMod.PeerDetailDrawer(props);
  drawerMod.__flushEffects();
  await waitFor(() => {
    drawerMod.__beginRender();
    const probe = drawerMod.PeerDetailDrawer(props);
    return collectNodes(probe, (n) => n.type === 'button' && String(n.props.className || '').includes('peer-ws-rm')).length === 3;
  });
  assert.equal(fetchCalls.length, 1);
  assert.equal(fetchCalls[0].url, '/api/node/workspaces?peerId=mac-mini');

  // Re-render with fetched workspaces
  drawerMod.__beginRender();
  const tree1 = drawerMod.PeerDetailDrawer(props);
  const rmButtons = collectNodes(tree1, (n) => n.type === 'button' && String(n.props.className || '').includes('peer-ws-rm'));
  assert.equal(rmButtons.length, 3);
  assert.equal(rmButtons[0].props.disabled, false, 'general folder should be removable');
  assert.equal(rmButtons[1].props.disabled, true, 'synced project folder must disable remove');

  // Add a folder via form
  const input = collectNodes(tree1, (n) => n.type === 'input' && String(n.props.className || '').includes('peer-ws-input'))[0];
  input.props.onChange({ target: { value: '~/work' } });
  drawerMod.__beginRender();
  const tree2 = drawerMod.PeerDetailDrawer(props);
  const form = collectNodes(tree2, (n) => n.type === 'form' && n.props.className === 'peer-ws-form')[0];
  form.props.onSubmit({ preventDefault() {} });
  await waitFor(() => refreshCount === 1);
  assert.ok(fetchCalls.some((c) => c.method === 'POST' && c.url === '/api/node/workspaces?peerId=mac-mini'));

  // Remove general folder via confirmation dialog
  drawerMod.__beginRender();
  const tree3 = drawerMod.PeerDetailDrawer(props);
  const rmButtonsAfterAdd = collectNodes(tree3, (n) => n.type === 'button' && String(n.props.className || '').includes('peer-ws-rm'));
  assert.equal(rmButtonsAfterAdd.length, 4);
  rmButtonsAfterAdd[0].props.onClick();
  assert.equal(confirms.length, 1);
  assert.ok(confirms[0].text.includes('~/codespace'));
  await confirms[0].onOk();
  assert.equal(refreshCount, 2);
  assert.ok(fetchCalls.some((c) => c.method === 'DELETE' && c.url === '/api/node/workspaces/ws-1?peerId=mac-mini'));

  // Attempt removing a folder that returns 409 workspace_bound_to_project
  drawerMod.__beginRender();
  const tree4 = drawerMod.PeerDetailDrawer(props);
  const rmButtonsAfterDelete = collectNodes(tree4, (n) => n.type === 'button' && String(n.props.className || '').includes('peer-ws-rm'));
  // Index 1 is ws-race-bound (index 0 is ws-proj which is disabled)
  rmButtonsAfterDelete[1].props.onClick();
  assert.equal(confirms.length, 2);
  await confirms[1].onOk();
  assert.ok(
    toasts.includes(translate('en', 'peerAuthorizedFolderBoundHint')),
    '409 workspace_bound_to_project should toast bound hint',
  );
});
