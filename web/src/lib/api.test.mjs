import assert from 'node:assert/strict';
import test from 'node:test';
import {
  APIError,
  CLIENT_PROTOCOL,
  api,
  attachProject,
  checkAuthStatus,
  createBot,
  fetchBotMessages,
  checkoutProject,
  createProject,
  deleteProject,
  executeClusterJoin,
  fetchBotTasks,
  fetchContextStats,
  fetchMeshStatus,
  fetchProject,
  fetchProjectDiff,
  fetchProjectLog,
  fetchProjectStatus,
  fetchProjects,
  fetchTaskEvents,
  fetchWorkspaceFiles,
  isLandConflictError,
  isUnsupportedCapabilityError,
  isWorktreeUnlandedError,
  landRippleMember,
  landTask,
  patchNodePriority,
  previewClusterJoin,
  retireRippleMember,
  rollbackTask,
  safeHttpsUrl,
  setUnauthorizedHandler,
  updateBot,
  updateLocalNodeSettings,
  updateRipple,
  syncProject,
  updateProject,
  deleteStagedAttachment,
  mediaThumbUrl,
  uploadBotAttachment,
  withProtocolQuery,
  workspaceFileRawURL,
} from './api.ts';

function mockFetch(t, impl) {
  const original = globalThis.fetch;
  globalThis.fetch = impl;
  t.after(() => {
    globalThis.fetch = original;
    setUnauthorizedHandler(null);
  });
}

function jsonResponse(body, status = 200) {
  return new Response(JSON.stringify(body), {
    status,
    headers: { 'Content-Type': 'application/json' },
  });
}

test('APIError and isUnsupportedCapabilityError classify protocol and capability failures', () => {
  const capErr = new APIError('missing capability', 400, 'capability_unsupported', 'tasks', 3);
  assert.ok(capErr instanceof Error);
  assert.equal(capErr.status, 400);
  assert.equal(capErr.code, 'capability_unsupported');
  assert.equal(capErr.requiredCapability, 'tasks');
  assert.equal(capErr.minProtocol, 3);

  assert.equal(isUnsupportedCapabilityError(capErr), true);
  assert.equal(isUnsupportedCapabilityError(new APIError('not found', 404)), true);
  assert.equal(isUnsupportedCapabilityError(new APIError('method not allowed', 405)), true);
  assert.equal(isUnsupportedCapabilityError(new APIError('not implemented', 501)), true);

  assert.equal(isUnsupportedCapabilityError(new APIError('bad request', 400)), false);
  assert.equal(isUnsupportedCapabilityError(new APIError('unauthorized', 401)), false);
  assert.equal(isUnsupportedCapabilityError(new APIError('server error', 500)), false);
  assert.equal(isUnsupportedCapabilityError(new Error('plain error')), false);
  assert.equal(isUnsupportedCapabilityError(null), false);
});

test('workspaceFileRawURL encodes botId, path, ticket, and optional download flag', () => {
  assert.equal(
    workspaceFileRawURL('bot/alpha', 'dir/a b.txt', 'tk+1', false),
    '/api/bots/bot%2Falpha/files/raw?path=dir%2Fa+b.txt&ticket=tk%2B1'
  );
  assert.equal(
    workspaceFileRawURL('assistant', 'report.pdf', 'tk2', true),
    '/api/bots/assistant/files/raw?path=report.pdf&ticket=tk2&download=1'
  );
});

test('api attaches protocol headers, JSON-encodes bodies, and returns parsed responses', async (t) => {
  const calls = [];
  mockFetch(t, async (path, init) => {
    calls.push({ path, init });
    return jsonResponse({ ok: true });
  });

  const getRes = await api('/api/status');
  assert.deepEqual(getRes, { ok: true });
  assert.equal(calls[0].path, '/api/status');
  assert.equal(calls[0].init.headers['X-Pebble-Protocol'], String(CLIENT_PROTOCOL));
  assert.equal(calls[0].init.headers['X-Pebble-Client'], 'web');
  assert.equal('Content-Type' in calls[0].init.headers, false);
  assert.equal(calls[0].init.body, undefined);

  await api('/api/bots', { method: 'POST', body: { id: 'coder' } });
  assert.equal(calls[1].init.method, 'POST');
  assert.equal(calls[1].init.headers['Content-Type'], 'application/json');
  assert.equal(calls[1].init.body, JSON.stringify({ id: 'coder' }));
});

test('api triggers unauthorizedHandler on 401 except for /api/login and surfaces structured errors', async (t) => {
  let unauthorizedCount = 0;
  setUnauthorizedHandler(() => {
    unauthorizedCount += 1;
  });

  mockFetch(t, async (path) => {
    if (path === '/api/protected') {
      return jsonResponse({ error: 'expired' }, 401);
    }
    if (path === '/api/login') {
      return jsonResponse({ error: 'invalid token', code: 'bad_token' }, 401);
    }
    if (path === '/api/structured') {
      return jsonResponse(
        {
          error: 'upgrade required',
          code: 'capability_unsupported',
          requiredCapability: 'remote_tasks',
          minProtocol: 4,
        },
        426
      );
    }
    return new Response('plain gateway error', { status: 502 });
  });

  await assert.rejects(
    () => api('/api/protected'),
    (err) => err instanceof APIError && err.status === 401 && err.message === 'unauthorized'
  );
  assert.equal(unauthorizedCount, 1);

  await assert.rejects(
    () => api('/api/login', { method: 'POST', body: { token: 'wrong' } }),
    (err) => err instanceof APIError && err.status === 401 && err.message === 'invalid token' && err.code === 'bad_token'
  );
  assert.equal(unauthorizedCount, 1, '/api/login 401 should not invoke unauthorizedHandler');

  await assert.rejects(
    () => api('/api/structured'),
    (err) =>
      err instanceof APIError &&
      err.status === 426 &&
      err.message === 'upgrade required' &&
      err.code === 'capability_unsupported' &&
      err.requiredCapability === 'remote_tasks' &&
      err.minProtocol === 4
  );

  await assert.rejects(
    () => api('/api/non-json'),
    (err) => err instanceof APIError && err.status === 502 && err.message === 'HTTP 502'
  );
});

test('endpoint helpers build encoded paths, query strings, and fallback arrays accurately', async (t) => {
  const seen = [];
  mockFetch(t, async (path, init) => {
    seen.push({ path, init });
    return jsonResponse({});
  });

  await fetchWorkspaceFiles('my bot');
  await fetchWorkspaceFiles('my bot', 'src/lib', true);
  assert.equal(seen[0].path, '/api/bots/my%20bot/files');
  assert.equal(seen[1].path, '/api/bots/my%20bot/files?path=src%2Flib&showHidden=1');

  const tasks = await fetchBotTasks('bot#1', { kind: 'worker', status: 'running', limit: 20 });
  assert.deepEqual(tasks, []);
  assert.equal(seen[2].path, '/api/bots/bot%231/tasks?kind=worker&status=running&limit=20');

  await fetchBotTasks('bot#1', { limit: 0 });
  assert.equal(seen[3].path, '/api/bots/bot%231/tasks');

  const events = await fetchTaskEvents('tsk/9', { afterSeq: 12, limit: 50 });
  assert.deepEqual(events, []);
  assert.equal(seen[4].path, '/api/tasks/tsk%2F9/events?afterSeq=12&limit=50');

  await fetchTaskEvents('tsk/9', { afterSeq: 0, limit: -1 });
  assert.equal(seen[5].path, '/api/tasks/tsk%2F9/events');

  await fetchContextStats({ botId: 'assistant', days: 7, limit: 100 });
  assert.equal(seen[6].path, '/api/context-stats?botId=assistant&days=7&limit=100');

  await fetchContextStats({ days: 0, limit: 0 });
  assert.equal(seen[7].path, '/api/context-stats');
});

test('uploadBotAttachment sends multipart FormData with protocol headers and handles 401', async (t) => {
  let unauthorized = 0;
  setUnauthorizedHandler(() => {
    unauthorized += 1;
  });

  let captured = null;
  let statusToReturn = 200;
  mockFetch(t, async (path, init) => {
    captured = { path, init };
    if (statusToReturn === 401) {
      return jsonResponse({ error: 'nope' }, 401);
    }
    return jsonResponse({ media: { id: 'm1' }, workspacePath: 'uploads/note.txt' });
  });

  const file = new File(['hello'], 'note.txt', { type: 'text/plain' });
  const res = await uploadBotAttachment('bot/1', file);
  assert.deepEqual(res, { media: { id: 'm1' }, workspacePath: 'uploads/note.txt' });
  assert.equal(captured.path, '/api/bots/bot%2F1/attachments');
  assert.equal(captured.init.method, 'POST');
  assert.equal(captured.init.headers['X-Pebble-Protocol'], String(CLIENT_PROTOCOL));
  assert.equal(captured.init.headers['X-Pebble-Client'], 'web');
  assert.equal('Content-Type' in captured.init.headers, false);
  assert.ok(captured.init.body instanceof FormData);

  statusToReturn = 401;
  await assert.rejects(
    () => uploadBotAttachment('bot/1', file),
    (err) => err instanceof APIError && err.status === 401
  );
  assert.equal(unauthorized, 1);
});

test('mediaThumbUrl appends thumb query only for /api/media/ paths and deleteStagedAttachment calls DELETE', async (t) => {
  assert.equal(mediaThumbUrl('/api/media/med_1.png', 320), '/api/media/med_1.png?thumb=320');
  assert.equal(mediaThumbUrl('/api/media/med_1.png?ticket=abc', 480), '/api/media/med_1.png?ticket=abc&thumb=480');
  assert.equal(mediaThumbUrl('blob:https://local/1', 320), 'blob:https://local/1');

  let called = null;
  mockFetch(t, async (path, init) => {
    called = { path, method: init.method };
    return jsonResponse({ ok: true });
  });
  await deleteStagedAttachment('bot/1', 'med_1.png');
  assert.deepEqual(called, { path: '/api/bots/bot%2F1/attachments/med_1.png', method: 'DELETE' });
});

test('checkAuthStatus reports ok, triggers unauthorizedHandler on 401, and returns error on network failures', async (t) => {
  let unauthorized = 0;
  setUnauthorizedHandler(() => {
    unauthorized += 1;
  });

  let mode = 'ok';
  mockFetch(t, async (path, init) => {
    assert.equal(path, '/api/bots');
    assert.equal(init.method, 'GET');
    assert.equal(init.headers['X-Pebble-Client'], 'web');
    if (mode === 'ok') return jsonResponse({ bots: [] }, 200);
    if (mode === '401') return jsonResponse({ error: 'unauthorized' }, 401);
    if (mode === '500') return jsonResponse({ error: 'boom' }, 500);
    throw new Error('offline');
  });

  assert.equal(await checkAuthStatus(), 'ok');
  assert.equal(unauthorized, 0);

  mode = '401';
  assert.equal(await checkAuthStatus(), 'unauthorized');
  assert.equal(unauthorized, 1);

  mode = '500';
  assert.equal(await checkAuthStatus(), 'error');
  assert.equal(unauthorized, 1);

  mode = 'throw';
  assert.equal(await checkAuthStatus(), 'error');
  assert.equal(unauthorized, 1);
});

test('safeHttpsUrl allows valid https release URLs and rejects non-https, credentialed, or malformed URLs', () => {
  assert.equal(
    safeHttpsUrl('https://github.com/jarvisluk/pebble/releases/tag/v1.2.3'),
    'https://github.com/jarvisluk/pebble/releases/tag/v1.2.3'
  );
  assert.equal(
    safeHttpsUrl('  HTTPS://github.com/jarvisluk/pebble/releases/latest?from=app#notes  '),
    'https://github.com/jarvisluk/pebble/releases/latest?from=app#notes'
  );

  for (const rejected of [
    '',
    '   ',
    null,
    undefined,
    'http://github.com/jarvisluk/pebble/releases/latest',
    'javascript:alert(1)',
    'data:text/html,<script>alert(1)</script>',
    'file:///etc/passwd',
    'vbscript:msgbox(1)',
    '//github.com/jarvisluk/pebble',
    '/releases/latest',
    'https:github.com/jarvisluk/pebble',
    'https://user:pass@github.com/jarvisluk/pebble',
    'https://github.com/jarvisluk/pebble\n/evil',
    'https://',
  ]) {
    assert.equal(safeHttpsUrl(rejected), '', `expected rejected URL for ${JSON.stringify(rejected)}`);
  }
});

test('withProtocolQuery appends or replaces proto while preserving existing query params and fragments', () => {
  assert.equal(withProtocolQuery('/api/events'), `/api/events?proto=${CLIENT_PROTOCOL}`);
  assert.equal(
    withProtocolQuery('/api/events?bot=assistant'),
    `/api/events?bot=assistant&proto=${CLIENT_PROTOCOL}`
  );
  assert.equal(
    withProtocolQuery('ws://127.0.0.1:4321/api/desktop/stream/ws?target=node%3Abox&codec=h264'),
    `ws://127.0.0.1:4321/api/desktop/stream/ws?target=node%3Abox&codec=h264&proto=${CLIENT_PROTOCOL}`
  );
  assert.equal(
    withProtocolQuery('wss://pebble.example/api/desktop/grid/ws'),
    `wss://pebble.example/api/desktop/grid/ws?proto=${CLIENT_PROTOCOL}`
  );
  assert.equal(
    withProtocolQuery('/api/events?proto=1&bot=coder#tail'),
    `/api/events?proto=${CLIENT_PROTOCOL}&bot=coder#tail`
  );
  assert.equal(withProtocolQuery('/api/events', 3), '/api/events?proto=3');
});

test('APIError preserves structured 409 conflict and unlanded-changes payloads', async (t) => {
  mockFetch(t, async (path) => {
    if (path === '/api/tasks/tsk-1/land') {
      return jsonResponse(
        {
          taskId: 'tsk-1',
          landed: false,
          code: 'land_conflict',
          branch: 'pebble/tsk-1',
          conflicts: ['src/app.ts', 'README.md'],
          error: 'worktree changes conflict with main workspace',
        },
        409
      );
    }
    if (path === '/api/ripples/rpl-1/members/worker-1/land') {
      return jsonResponse(
        {
          taskId: 'tsk-2',
          landed: false,
          branch: 'pebble/worker-1',
          conflicts: ['internal/hub/ripples.go'],
        },
        409
      );
    }
    if (path === '/api/ripples/rpl-1/members/worker-1/retire') {
      return jsonResponse(
        {
          code: 'worktree_unlanded_changes',
          error: 'member @worker-1 has 2 unlanded modified file(s)',
          files: ['a.go', 'b.go'],
          branch: 'pebble/worker-1',
        },
        409
      );
    }
    return jsonResponse({ error: 'unexpected' }, 500);
  });

  await assert.rejects(
    () => landTask('tsk-1', false),
    (err) => {
      assert.ok(err instanceof APIError);
      assert.equal(err.status, 409);
      assert.equal(err.code, 'land_conflict');
      assert.equal(err.branch, 'pebble/tsk-1');
      assert.deepEqual(err.conflicts, ['src/app.ts', 'README.md']);
      assert.equal(err.message, 'worktree changes conflict with main workspace');
      assert.equal(isLandConflictError(err), true);
      assert.equal(isWorktreeUnlandedError(err), false);
      assert.equal(err.payload?.taskId, 'tsk-1');
      return true;
    }
  );

  await assert.rejects(
    () => landRippleMember('rpl-1', 'worker-1', false),
    (err) => {
      assert.ok(err instanceof APIError);
      assert.equal(err.status, 409);
      assert.equal(err.message, 'HTTP 409');
      assert.equal(err.branch, 'pebble/worker-1');
      assert.deepEqual(err.conflicts, ['internal/hub/ripples.go']);
      assert.equal(isLandConflictError(err), true);
      return true;
    }
  );

  await assert.rejects(
    () => retireRippleMember('rpl-1', 'worker-1', false),
    (err) => {
      assert.ok(err instanceof APIError);
      assert.equal(err.status, 409);
      assert.equal(err.code, 'worktree_unlanded_changes');
      assert.equal(err.branch, 'pebble/worker-1');
      assert.deepEqual(err.files, ['a.go', 'b.go']);
      assert.equal(isWorktreeUnlandedError(err), true);
      assert.equal(isLandConflictError(err), false);
      return true;
    }
  );

  assert.equal(
    isWorktreeUnlandedError(
      new APIError('member @w has 1 unlanded modified file(s); pass force=true', 400)
    ),
    true
  );
  assert.equal(isWorktreeUnlandedError(new APIError('permission denied', 403)), false);
});

test('worktree and ripple mutation helpers pass removeWorktree, cleanupWorktrees, and force', async (t) => {
  const calls = [];
  mockFetch(t, async (path, init) => {
    calls.push({ path, method: init.method, body: JSON.parse(init.body) });
    return jsonResponse({ ok: true });
  });

  await landTask('t/1', true);
  await rollbackTask('t/1', true);
  await landRippleMember('r/1', 'dev-1', true);
  await retireRippleMember('r/1', 'dev-1', true);
  await updateRipple('r/1', { status: 'completed', cleanupWorktrees: true });

  assert.deepEqual(calls, [
    { path: '/api/tasks/t%2F1/land', method: 'POST', body: { removeWorktree: true } },
    { path: '/api/tasks/t%2F1/rollback', method: 'POST', body: { removeWorktree: true } },
    {
      path: '/api/ripples/r%2F1/members/dev-1/land',
      method: 'POST',
      body: { removeWorktree: true },
    },
    {
      path: '/api/ripples/r%2F1/members/dev-1/retire',
      method: 'POST',
      body: { force: true },
    },
    {
      path: '/api/ripples/r%2F1',
      method: 'PATCH',
      body: { status: 'completed', cleanupWorktrees: true },
    },
  ]);
});

test('fetchBotMessages sends If-None-Match, handles 304 Not Modified, and parses ETag on 200', async (t) => {
  const seen = [];
  let mode = '200';
  let unauthorized = 0;
  setUnauthorizedHandler(() => {
    unauthorized += 1;
  });

  mockFetch(t, async (path, init) => {
    seen.push({ path, init });
    if (mode === '304') {
      return new Response(null, { status: 304, headers: { ETag: '"abc123"' } });
    }
    if (mode === '401') {
      return jsonResponse({ error: 'unauthorized' }, 401);
    }
    return new Response(JSON.stringify({ messages: [{ id: 'm1', role: 'user', text: 'hi' }] }), {
      status: 200,
      headers: { 'Content-Type': 'application/json', ETag: '"abc123"' },
    });
  });

  const r1 = await fetchBotMessages('bot/1', { limit: 200 });
  assert.equal(r1.notModified, false);
  assert.equal(r1.etag, '"abc123"');
  assert.equal(r1.messages.length, 1);
  assert.equal(seen[0].path, '/api/bots/bot%2F1/messages?limit=200');
  assert.equal(seen[0].init.cache, 'no-store');
  assert.equal('If-None-Match' in seen[0].init.headers, false);

  mode = '304';
  const r2 = await fetchBotMessages('bot/1', { limit: 200, etag: '"abc123"' });
  assert.deepEqual(r2, { notModified: true, etag: '"abc123"' });
  assert.equal(seen[1].init.headers['If-None-Match'], '"abc123"');

  mode = '401';
  await assert.rejects(
    () => fetchBotMessages('bot/1'),
    (err) => err instanceof APIError && err.status === 401
  );
  assert.equal(unauthorized, 1);
});

test('project API helpers encode project IDs, query params, HTTP methods, and payloads', async (t) => {
  const seen = [];
  mockFetch(t, async (path, init) => {
    seen.push({ path, init });
    return jsonResponse({ projects: [], commits: [], files: [], patch: '' });
  });

  const list = await fetchProjects();
  assert.deepEqual(list, []);
  assert.equal(seen[0].path, '/api/projects');

  await fetchProject('org/app');
  assert.equal(seen[1].path, '/api/projects/org%2Fapp');

  await createProject({ id: 'pebble-app', name: 'Pebble App' });
  assert.equal(seen[2].path, '/api/projects');
  assert.equal(seen[2].init.method, 'POST');
  assert.equal(seen[2].init.body, JSON.stringify({ id: 'pebble-app', name: 'Pebble App' }));

  await updateProject('pebble-app', { name: 'Renamed' });
  assert.equal(seen[3].path, '/api/projects/pebble-app');
  assert.equal(seen[3].init.method, 'PATCH');

  await deleteProject('pebble-app');
  assert.equal(seen[4].path, '/api/projects/pebble-app');
  assert.equal(seen[4].init.method, 'DELETE');

  await deleteProject('pebble-app', { deleteMirror: true });
  assert.equal(seen[5].path, '/api/projects/pebble-app?deleteMirror=true');
  assert.equal(seen[5].init.method, 'DELETE');

  await attachProject('pebble-app', { nodeId: 'mac', path: '/repo' });
  assert.equal(seen[6].path, '/api/projects/pebble-app/attach');
  assert.equal(seen[6].init.method, 'POST');

  await checkoutProject('pebble-app', { nodeId: 'linux', targetDir: '/srv/repo' });
  assert.equal(seen[7].path, '/api/projects/pebble-app/checkout');
  assert.equal(seen[7].init.method, 'POST');

  await syncProject('pebble-app', { direction: 'both', fetchUpstream: true });
  assert.equal(seen[8].path, '/api/projects/pebble-app/sync');
  assert.equal(seen[8].init.method, 'POST');

  await fetchProjectStatus('pebble-app');
  assert.equal(seen[9].path, '/api/projects/pebble-app/status');

  await fetchProjectLog('pebble-app', 'refs/nodes/mac/heads/main', 50);
  assert.equal(
    seen[10].path,
    '/api/projects/pebble-app/log?ref=refs%2Fnodes%2Fmac%2Fheads%2Fmain&limit=50'
  );

  await fetchProjectDiff('pebble-app', 'refs/upstream/heads/main', 'refs/nodes/mac/heads/main', 1024);
  assert.equal(
    seen[11].path,
    '/api/projects/pebble-app/diff?from=refs%2Fupstream%2Fheads%2Fmain&to=refs%2Fnodes%2Fmac%2Fheads%2Fmain&maxBytes=1024'
  );
});

test('createBot, updateBot, previewClusterJoin, and executeClusterJoin encode paths and payloads accurately', async (t) => {
  const seen = [];
  mockFetch(t, async (path, init) => {
    seen.push({ path, method: init.method, body: JSON.parse(init.body) });
    return jsonResponse({ ok: true });
  });

  await createBot({
    id: 'infra',
    name: 'Infra',
    harness: 'claude',
    allowedProjects: ['alpha', 'beta'],
  });
  await updateBot('bot/1', { name: 'Updated', allowedProjects: ['alpha'] });
  await updateBot('bot/1', { allowedProjects: [] });
  await updateBot('bot/1', { name: 'KeepScope' });

  await previewClusterJoin({
    peerUrl: 'https://studio.example#token=secret',
    peerLabel: 'Studio Mac',
  });
  await executeClusterJoin({
    peerUrl: 'https://studio.example',
    peerToken: 'tok-1',
    peerId: 'host-studio',
    botResolutions: {
      coder: { strategy: 'rename_local', newId: 'coder-mac' },
    },
    projectResolutions: {
      'repo-remote': { strategy: 'unify_remote_id' },
    },
  });

  assert.deepEqual(seen, [
    {
      path: '/api/bots',
      method: 'POST',
      body: { id: 'infra', name: 'Infra', harness: 'claude', allowedProjects: ['alpha', 'beta'] },
    },
    {
      path: '/api/bots/bot%2F1',
      method: 'PATCH',
      body: { name: 'Updated', allowedProjects: ['alpha'] },
    },
    {
      path: '/api/bots/bot%2F1',
      method: 'PATCH',
      body: { allowedProjects: [] },
    },
    {
      path: '/api/bots/bot%2F1',
      method: 'PATCH',
      body: { name: 'KeepScope' },
    },
    {
      path: '/api/cluster/join/preview',
      method: 'POST',
      body: { peerUrl: 'https://studio.example#token=secret', peerLabel: 'Studio Mac' },
    },
    {
      path: '/api/cluster/join',
      method: 'POST',
      body: {
        peerUrl: 'https://studio.example',
        peerToken: 'tok-1',
        peerId: 'host-studio',
        botResolutions: {
          coder: { strategy: 'rename_local', newId: 'coder-mac' },
        },
        projectResolutions: {
          'repo-remote': { strategy: 'unify_remote_id' },
        },
      },
    },
  ]);
});

test('mesh status, local node settings, and node priority patch helpers target Wave 3 endpoints', async (t) => {
  const calls = [];
  mockFetch(t, async (path, init) => {
    calls.push({
      path,
      method: init?.method || 'GET',
      body: init?.body ? JSON.parse(init.body) : undefined,
    });
    return jsonResponse({ ok: true });
  });

  await fetchMeshStatus();
  await updateLocalNodeSettings({ priorityTier: 'primary' });
  await patchNodePriority('node/gpu-1', { priorityTier: 'on_demand', priorityWeight: 20 });

  assert.deepEqual(calls, [
    {
      path: '/api/mesh/status',
      method: 'GET',
      body: undefined,
    },
    {
      path: '/api/settings',
      method: 'PUT',
      body: { node: { priorityTier: 'primary' } },
    },
    {
      path: '/api/nodes/node%2Fgpu-1',
      method: 'PATCH',
      body: { priorityTier: 'on_demand', priorityWeight: 20 },
    },
  ]);
});
