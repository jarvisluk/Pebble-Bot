import { readFileSync } from 'node:fs'; import assert from 'node:assert/strict'; import test from 'node:test'; import { APIError, CLIENT_PROTOCOL, ERR_CODE_MESSAGE_TOO_LARGE, ERR_CODE_TUNNEL_RELAY_FAILED, ERR_CODE_TUNNEL_TIMEOUT, ERR_CODE_TUNNEL_TRANSIENT, ERR_CODE_TUNNEL_UNREACHABLE, ERR_CODE_WARM_ROUTE_AMBIGUOUS, api, beginSilentReconnectGate, buildAPIError, checkAuthStatus, classifyConnectionErrorKey, endSilentReconnectGate, fetchBotCommands, fetchBotMessages, fetchBotTasks, formatConnectionError, formatSendError, isAuthRevokedError, isIdempotentRequest, isLandConflictError, isPeerTokenMismatchError, isRetryableTunnelError, isRetryableUploadError, isUnsupportedCapabilityError, isWorktreeUnlandedError, patchNodePriority, retireRippleMember, safeHttpsUrl, sendBotMessage, setEndpointIdentityProvider, setSilentReconnectHandler, setUnauthorizedHandler, updateLocalNodeSettings, updateRipple, deleteStagedAttachment, mediaThumbUrl, uploadBotAttachment, withProtocolQuery } from './api.ts'; import { attachProject, checkoutProject, createProject, deleteProject, fetchProject, fetchProjectDiff, fetchProjectLog, fetchProjectStatus, fetchProjects, syncProject, updateProject } from './apiProjects.ts'; import { executeClusterJoin, fetchMeshStatus, previewClusterJoin } from './apiMesh.ts'; import { fetchTaskEvents, fetchWorkspaceFiles, landRippleMember, landTask, rollbackTask, workspaceFileRawURL } from './apiStage.ts'; import { createBot, fetchContextStats, fetchDesktopTargets, polishVoiceTranscript, transcribeVoiceAudio, updateBot } from './apiExtra.ts'; import { formatJoinCompatWarning } from './desktopSetup.ts'; import { translate } from './i18n.ts'; import { formatUploadError } from './uploadError.ts'; function mockFetch(t, impl) { const original = globalThis.fetch; globalThis.fetch = impl; t.after(() => { globalThis.fetch = original; setUnauthorizedHandler(null); setSilentReconnectHandler(null); setEndpointIdentityProvider(null); }); } function mockWindowHostname(t, hostname) { const hadWindow = 'window' in globalThis; const originalWindow = globalThis.window; globalThis.window = { location: { hostname } }; t.after(() => { if (hadWindow) { globalThis.window = originalWindow; } else { delete globalThis.window; } }); } function jsonResponse(body, status = 200) { return new Response(JSON.stringify(body), { status, headers: { 'Content-Type': 'application/json' } }); }
test('APIError and isUnsupportedCapabilityError classify protocol and capability failures', () => {
  const capErr = new APIError('missing capability', 400, 'capability_unsupported', 'tasks', 3); assert.ok(capErr instanceof Error); assert.equal(capErr.status, 400); assert.equal(capErr.code, 'capability_unsupported'); assert.equal(capErr.requiredCapability, 'tasks'); assert.equal(capErr.minProtocol, 3); assert.equal(isUnsupportedCapabilityError(capErr), true); assert.equal(isUnsupportedCapabilityError(new APIError('not found', 404)), true); assert.equal(isUnsupportedCapabilityError(new APIError('method not allowed', 405)), true); assert.equal(isUnsupportedCapabilityError(new APIError('not implemented', 501)), true); assert.equal(isUnsupportedCapabilityError(new APIError('bad request', 400)), false); assert.equal(isUnsupportedCapabilityError(new APIError('unauthorized', 401)), false); assert.equal(isUnsupportedCapabilityError(new APIError('server error', 500)), false); assert.equal(isUnsupportedCapabilityError(new Error('plain error')), false); assert.equal(isUnsupportedCapabilityError(null), false);
});
test('workspaceFileRawURL encodes botId, path, ticket, and optional download flag', () => { assert.equal(workspaceFileRawURL('bot/alpha', 'dir/a b.txt', 'tk+1', false), '/api/bots/bot%2Falpha/files/raw?path=dir%2Fa+b.txt&ticket=tk%2B1'); assert.equal(workspaceFileRawURL('assistant', 'report.pdf', 'tk2', true), '/api/bots/assistant/files/raw?path=report.pdf&ticket=tk2&download=1'); }); test('api attaches protocol headers, JSON-encodes bodies, and returns parsed responses', async (t) => { const calls = []; mockFetch(t, async (path, init) => { calls.push({ path, init }); return jsonResponse({ ok: true }); }); const getRes = await api('/api/bots'); assert.deepEqual(getRes, { ok: true }); assert.equal(calls[0].path, '/api/bots'); assert.equal(calls[0].init.headers['X-Pebble-Protocol'], String(CLIENT_PROTOCOL)); assert.equal(calls[0].init.headers['X-Pebble-Client'], 'web'); assert.equal('Content-Type' in calls[0].init.headers, false); assert.equal(calls[0].init.body, undefined); await api('/api/bots', { method: 'POST', body: { id: 'coder' } }); assert.equal(calls[1].init.method, 'POST'); assert.equal(calls[1].init.headers['Content-Type'], 'application/json'); assert.equal(calls[1].init.body, JSON.stringify({ id: 'coder' })); });
test('api triggers unauthorizedHandler on 401 except for /api/login and surfaces structured errors', async (t) => {
  let unauthorizedCount = 0; setUnauthorizedHandler(() => { unauthorizedCount += 1; }); mockFetch(t, async (path) => { if (path === '/api/protected') { return jsonResponse({ error: 'expired' }, 401); } if (path === '/api/login') { return jsonResponse({ error: 'invalid token', code: 'bad_token' }, 401); } if (path === '/api/structured') { return jsonResponse({ error: 'upgrade required', code: 'capability_unsupported', requiredCapability: 'remote_tasks', minProtocol: 4 }, 426); } return new Response('plain gateway error', { status: 502 }); }); await assert.rejects(() => api('/api/protected'), (err) => err instanceof APIError && err.status === 401 && err.message === 'expired'); assert.equal(unauthorizedCount, 1); await assert.rejects(() => api('/api/login', { method: 'POST', body: { token: 'wrong' } }), (err) => err instanceof APIError && err.status === 401 && err.message === 'invalid token' && err.code === 'bad_token'); assert.equal(unauthorizedCount, 1, '/api/login 401 should not invoke unauthorizedHandler'); await assert.rejects(() => api('/api/structured'), (err) => err instanceof APIError && err.status === 426 && err.message === 'upgrade required' && err.code === 'capability_unsupported' && err.requiredCapability === 'remote_tasks' && err.minProtocol === 4); await assert.rejects(() => api('/api/non-json', { retryDelayMs: 0 }), (err) => err instanceof APIError && err.status === 502 && err.message === 'HTTP 502');
});
test('endpoint helpers build encoded paths, query strings, and fallback arrays accurately', async (t) => {
  const seen = []; mockFetch(t, async (path, init) => { seen.push({ path, init }); return jsonResponse({}); }); await fetchWorkspaceFiles('my bot'); await fetchWorkspaceFiles('my bot', 'src/lib', true); assert.equal(seen[0].path, '/api/bots/my%20bot/files'); assert.equal(seen[1].path, '/api/bots/my%20bot/files?path=src%2Flib&showHidden=1'); const tasks = await fetchBotTasks('bot#1', { kind: 'worker', status: 'running', limit: 20 }); assert.deepEqual(tasks, []); assert.equal(seen[2].path, '/api/bots/bot%231/tasks?kind=worker&status=running&limit=20'); await fetchBotTasks('bot#1', { limit: 0 }); assert.equal(seen[3].path, '/api/bots/bot%231/tasks'); const events = await fetchTaskEvents('tsk/9', { afterSeq: 12, limit: 50 }); assert.deepEqual(events, []); assert.equal(seen[4].path, '/api/tasks/tsk%2F9/events?afterSeq=12&limit=50'); await fetchTaskEvents('tsk/9', { afterSeq: 0, limit: -1 }); assert.equal(seen[5].path, '/api/tasks/tsk%2F9/events'); await fetchContextStats({ botId: 'assistant', days: 7, limit: 100 }); assert.equal(seen[6].path, '/api/context-stats?botId=assistant&days=7&limit=100'); await fetchContextStats({ days: 0, limit: 0 }); assert.equal(seen[7].path, '/api/context-stats');
});
test('uploadBotAttachment sends multipart FormData with protocol headers and handles 401', async (t) => {
  let unauthorized = 0; setUnauthorizedHandler(() => { unauthorized += 1; }); let captured = null; let statusToReturn = 200; mockFetch(t, async (path, init) => { captured = { path, init }; if (statusToReturn === 401) { return jsonResponse({ error: 'nope' }, 401); } return jsonResponse({ media: { id: 'm1' }, workspacePath: 'uploads/note.txt' }); }); const file = new File(['hello'], 'note.txt', { type: 'text/plain' }); const res = await uploadBotAttachment('bot/1', file); assert.deepEqual(res, { media: { id: 'm1' }, workspacePath: 'uploads/note.txt' }); assert.equal(captured.path, '/api/bots/bot%2F1/attachments'); assert.equal(captured.init.method, 'POST'); assert.equal(captured.init.headers['X-Pebble-Protocol'], String(CLIENT_PROTOCOL)); assert.equal(captured.init.headers['X-Pebble-Client'], 'web'); assert.equal('Content-Type' in captured.init.headers, false); assert.ok(captured.init.body instanceof FormData); statusToReturn = 401; await assert.rejects(() => uploadBotAttachment('bot/1', file), (err) => err instanceof APIError && err.status === 401); assert.equal(unauthorized, 1);
});
test('mediaThumbUrl appends thumb query only for /api/media/ paths and deleteStagedAttachment calls DELETE', async (t) => { assert.equal(mediaThumbUrl('/api/media/med_1.png', 320), '/api/media/med_1.png?thumb=320'); assert.equal(mediaThumbUrl('/api/media/med_1.png?ticket=abc', 480), '/api/media/med_1.png?ticket=abc&thumb=480'); assert.equal(mediaThumbUrl('blob:https://local/1', 320), 'blob:https://local/1'); let called = null; mockFetch(t, async (path, init) => { called = { path, method: init.method }; return jsonResponse({ ok: true }); }); await deleteStagedAttachment('bot/1', 'med_1.png'); assert.deepEqual(called, { path: '/api/bots/bot%2F1/attachments/med_1.png', method: 'DELETE' }); }); test('checkAuthStatus reports ok, triggers unauthorizedHandler on 401, and returns error on network failures', async (t) => { let unauthorized = 0; setUnauthorizedHandler(() => { unauthorized += 1; }); let mode = 'ok'; mockFetch(t, async (path, init) => { assert.equal(path, '/api/bots'); assert.equal(init.method, 'GET'); assert.equal(init.headers['X-Pebble-Client'], 'web'); if (mode === 'ok') return jsonResponse({ bots: [] }, 200); if (mode === '401') return jsonResponse({ error: 'unauthorized' }, 401); if (mode === '500') return jsonResponse({ error: 'boom' }, 500); throw new Error('offline'); }); assert.equal(await checkAuthStatus(), 'ok'); assert.equal(unauthorized, 0); mode = '401'; assert.equal(await checkAuthStatus(), 'unauthorized'); assert.equal(unauthorized, 1); mode = '500'; assert.equal(await checkAuthStatus(), 'error'); assert.equal(unauthorized, 1); mode = 'throw'; assert.equal(await checkAuthStatus(), 'error'); assert.equal(unauthorized, 1); });
test('safeHttpsUrl allows valid https release URLs and rejects non-https, credentialed, or malformed URLs', () => { assert.equal(safeHttpsUrl('https://github.com/jarvisluk/Pebble-Bot/releases/tag/v1.2.3'), 'https://github.com/jarvisluk/Pebble-Bot/releases/tag/v1.2.3'); assert.equal(safeHttpsUrl('  HTTPS://github.com/jarvisluk/Pebble-Bot/releases/latest?from=app#notes  '), 'https://github.com/jarvisluk/Pebble-Bot/releases/latest?from=app#notes'); for (const rejected of ['', '   ', null, undefined, 'http://github.com/jarvisluk/Pebble-Bot/releases/latest', 'javascript:alert(1)', 'data:text/html,<script>alert(1)</script>', 'file:///etc/passwd', 'vbscript:msgbox(1)', '//github.com/jarvisluk/Pebble-Bot', '/releases/latest', 'https:github.com/jarvisluk/Pebble-Bot', 'https://user:pass@github.com/jarvisluk/Pebble-Bot', 'https://github.com/jarvisluk/Pebble-Bot\n/evil', 'https://']) { assert.equal(safeHttpsUrl(rejected), '', `expected rejected URL for ${JSON.stringify(rejected)}`); } });
test('withProtocolQuery appends or replaces proto while preserving existing query params and fragments', () => { assert.equal(withProtocolQuery('/api/events'), `/api/events?proto=${CLIENT_PROTOCOL}`); assert.equal(withProtocolQuery('/api/events?bot=assistant'), `/api/events?bot=assistant&proto=${CLIENT_PROTOCOL}`); assert.equal(withProtocolQuery('ws://127.0.0.1:4321/api/desktop/stream/ws?target=node%3Abox&codec=h264'), `ws://127.0.0.1:4321/api/desktop/stream/ws?target=node%3Abox&codec=h264&proto=${CLIENT_PROTOCOL}`); assert.equal(withProtocolQuery('wss://pebble.example/api/desktop/grid/ws'), `wss://pebble.example/api/desktop/grid/ws?proto=${CLIENT_PROTOCOL}`); assert.equal(withProtocolQuery('/api/events?proto=1&bot=coder#tail'), `/api/events?proto=${CLIENT_PROTOCOL}&bot=coder#tail`); assert.equal(withProtocolQuery('/api/events', 3), '/api/events?proto=3'); });
test('APIError preserves structured 409 conflict and unlanded-changes payloads', async (t) => {
  mockFetch(t, async (path) => { if (path === '/api/tasks/tsk-1/land') { return jsonResponse({ taskId: 'tsk-1', landed: false, code: 'land_conflict', branch: 'pebble/tsk-1', conflicts: ['src/app.ts', 'README.md'], error: 'worktree changes conflict with main workspace' }, 409); } if (path === '/api/ripples/rpl-1/members/worker-1/land') { return jsonResponse({ taskId: 'tsk-2', landed: false, branch: 'pebble/worker-1', conflicts: ['internal/hub/ripples.go'] }, 409); } if (path === '/api/ripples/rpl-1/members/worker-1/retire') { return jsonResponse({ code: 'worktree_unlanded_changes', error: 'member @worker-1 has 2 unlanded modified file(s)', files: ['a.go', 'b.go'], branch: 'pebble/worker-1' }, 409); } return jsonResponse({ error: 'unexpected' }, 500); });
  await assert.rejects(() => landTask('tsk-1', false), (err) => { assert.ok(err instanceof APIError); assert.equal(err.status, 409); assert.equal(err.code, 'land_conflict'); assert.equal(err.branch, 'pebble/tsk-1'); assert.deepEqual(err.conflicts, ['src/app.ts', 'README.md']); assert.equal(err.message, 'worktree changes conflict with main workspace'); assert.equal(isLandConflictError(err), true); assert.equal(isWorktreeUnlandedError(err), false); assert.equal(err.payload?.taskId, 'tsk-1'); return true; }); await assert.rejects(() => landRippleMember('rpl-1', 'worker-1', false), (err) => { assert.ok(err instanceof APIError); assert.equal(err.status, 409); assert.equal(err.message, 'HTTP 409'); assert.equal(err.branch, 'pebble/worker-1'); assert.deepEqual(err.conflicts, ['internal/hub/ripples.go']); assert.equal(isLandConflictError(err), true); return true; }); await assert.rejects(() => retireRippleMember('rpl-1', 'worker-1', false), (err) => { assert.ok(err instanceof APIError); assert.equal(err.status, 409); assert.equal(err.code, 'worktree_unlanded_changes'); assert.equal(err.branch, 'pebble/worker-1'); assert.deepEqual(err.files, ['a.go', 'b.go']); assert.equal(isWorktreeUnlandedError(err), true); assert.equal(isLandConflictError(err), false); return true; }); assert.equal(isWorktreeUnlandedError(new APIError('member @w has 1 unlanded modified file(s); pass force=true', 400)), true); assert.equal(isWorktreeUnlandedError(new APIError('permission denied', 403)), false);
});
test('worktree and ripple mutation helpers pass removeWorktree, cleanupWorktrees, and force', async (t) => { const calls = []; mockFetch(t, async (path, init) => { calls.push({ path, method: init.method, body: JSON.parse(init.body) }); return jsonResponse({ ok: true }); }); await landTask('t/1', true); await rollbackTask('t/1', true); await landRippleMember('r/1', 'dev-1', true); await retireRippleMember('r/1', 'dev-1', true); await updateRipple('r/1', { status: 'completed', cleanupWorktrees: true }); assert.deepEqual(calls, [{ path: '/api/tasks/t%2F1/land', method: 'POST', body: { removeWorktree: true } }, { path: '/api/tasks/t%2F1/rollback', method: 'POST', body: { removeWorktree: true } }, { path: '/api/ripples/r%2F1/members/dev-1/land', method: 'POST', body: { removeWorktree: true } }, { path: '/api/ripples/r%2F1/members/dev-1/retire', method: 'POST', body: { force: true } }, { path: '/api/ripples/r%2F1', method: 'PATCH', body: { status: 'completed', cleanupWorktrees: true } }]); });
test('fetchBotMessages sends If-None-Match, handles 304 Not Modified, and parses ETag on 200', async (t) => {
  const seen = []; let mode = '200'; let unauthorized = 0; setUnauthorizedHandler(() => { unauthorized += 1; }); mockFetch(t, async (path, init) => { seen.push({ path, init }); if (mode === '304') { return new Response(null, { status: 304, headers: { ETag: '"abc123"' } }); } if (mode === '401') { return jsonResponse({ error: 'unauthorized' }, 401); } return new Response(JSON.stringify({ messages: [{ id: 'm1', role: 'user', text: 'hi' }] }), { status: 200, headers: { 'Content-Type': 'application/json', ETag: '"abc123"' } }); }); const r1 = await fetchBotMessages('bot/1', { limit: 200 }); assert.equal(r1.notModified, false); assert.equal(r1.etag, '"abc123"'); assert.equal(r1.messages.length, 1); assert.equal(seen[0].path, '/api/bots/bot%2F1/messages?limit=200'); assert.equal(seen[0].init.cache, 'no-store'); assert.equal('If-None-Match' in seen[0].init.headers, false); mode = '304'; const r2 = await fetchBotMessages('bot/1', { limit: 200, etag: '"abc123"' }); assert.deepEqual(r2, { notModified: true, etag: '"abc123"' }); assert.equal(seen[1].init.headers['If-None-Match'], '"abc123"'); mode = '401'; await assert.rejects(() => fetchBotMessages('bot/1'), (err) => err instanceof APIError && err.status === 401); assert.equal(unauthorized, 1);
});
test('project API helpers encode project IDs, query params, HTTP methods, and payloads', async (t) => {
  const seen = []; mockFetch(t, async (path, init) => { seen.push({ path, init }); return jsonResponse({ projects: [], commits: [], files: [], patch: '' }); }); const list = await fetchProjects(); assert.deepEqual(list, []); assert.equal(seen[0].path, '/api/projects?include=mirror'); await fetchProject('org/app'); assert.equal(seen[1].path, '/api/projects/org%2Fapp'); await createProject({ id: 'pebble-app', name: 'Pebble App' }); assert.equal(seen[2].path, '/api/projects'); assert.equal(seen[2].init.method, 'POST'); assert.equal(seen[2].init.body, JSON.stringify({ id: 'pebble-app', name: 'Pebble App' })); await updateProject('pebble-app', { name: 'Renamed' }); assert.equal(seen[3].path, '/api/projects/pebble-app'); assert.equal(seen[3].init.method, 'PATCH'); await deleteProject('pebble-app'); assert.equal(seen[4].path, '/api/projects/pebble-app'); assert.equal(seen[4].init.method, 'DELETE'); await deleteProject('pebble-app', { deleteMirror: true }); assert.equal(seen[5].path, '/api/projects/pebble-app?deleteMirror=true'); assert.equal(seen[5].init.method, 'DELETE'); await attachProject('pebble-app', { nodeId: 'mac', path: '/repo' }); assert.equal(seen[6].path, '/api/projects/pebble-app/attach'); assert.equal(seen[6].init.method, 'POST'); await checkoutProject('pebble-app', { nodeId: 'linux', targetDir: '/srv/repo' }); assert.equal(seen[7].path, '/api/projects/pebble-app/checkout'); assert.equal(seen[7].init.method, 'POST'); await syncProject('pebble-app', { direction: 'both', fetchUpstream: true }); assert.equal(seen[8].path, '/api/projects/pebble-app/sync'); assert.equal(seen[8].init.method, 'POST'); await fetchProjectStatus('pebble-app'); assert.equal(seen[9].path, '/api/projects/pebble-app/status'); await fetchProjectLog('pebble-app', 'refs/nodes/mac/heads/main', 50); assert.equal(seen[10].path, '/api/projects/pebble-app/log?ref=refs%2Fnodes%2Fmac%2Fheads%2Fmain&limit=50'); await fetchProjectDiff('pebble-app', 'refs/upstream/heads/main', 'refs/nodes/mac/heads/main', 1024); assert.equal(seen[11].path, '/api/projects/pebble-app/diff?from=refs%2Fupstream%2Fheads%2Fmain&to=refs%2Fnodes%2Fmac%2Fheads%2Fmain&maxBytes=1024');
});
test('createBot, updateBot, previewClusterJoin, and executeClusterJoin encode paths and payloads accurately', async (t) => {
  const seen = []; mockFetch(t, async (path, init) => { seen.push({ path, method: init.method, body: JSON.parse(init.body) }); return jsonResponse({ ok: true }); }); await createBot({ id: 'infra', name: 'Infra', harness: 'claude', allowedProjects: ['alpha', 'beta'] }); await updateBot('bot/1', { name: 'Updated', allowedProjects: ['alpha'] }); await updateBot('bot/1', { allowedProjects: [] }); await updateBot('bot/1', { name: 'KeepScope' }); await previewClusterJoin({ peerUrl: 'https://studio.example#token=secret', peerLabel: 'Studio Mac' }); await executeClusterJoin({ peerUrl: 'https://studio.example', peerToken: 'tok-1', peerId: 'host-studio', botResolutions: { coder: { strategy: 'rename_local', newId: 'coder-mac' } }, projectResolutions: { 'repo-remote': { strategy: 'unify_remote_id' } } }); assert.deepEqual(seen, [{ path: '/api/bots', method: 'POST', body: { id: 'infra', name: 'Infra', harness: 'claude', allowedProjects: ['alpha', 'beta'] } }, { path: '/api/bots/bot%2F1', method: 'PATCH', body: { name: 'Updated', allowedProjects: ['alpha'] } }, { path: '/api/bots/bot%2F1', method: 'PATCH', body: { allowedProjects: [] } }, { path: '/api/bots/bot%2F1', method: 'PATCH', body: { name: 'KeepScope' } }, { path: '/api/cluster/join/preview', method: 'POST', body: { peerUrl: 'https://studio.example#token=secret', peerLabel: 'Studio Mac' } }, { path: '/api/cluster/join', method: 'POST', body: { peerUrl: 'https://studio.example', peerToken: 'tok-1', peerId: 'host-studio', botResolutions: { coder: { strategy: 'rename_local', newId: 'coder-mac' } }, projectResolutions: { 'repo-remote': { strategy: 'unify_remote_id' } } } }]);
});
test('mesh status, local node settings, and node priority patch helpers target Wave 3 endpoints', async (t) => { const calls = []; mockFetch(t, async (path, init) => { calls.push({ path, method: init?.method || 'GET', body: init?.body ? JSON.parse(init.body) : undefined }); return jsonResponse({ ok: true }); }); await fetchMeshStatus(); await updateLocalNodeSettings({ priorityTier: 'primary' }); await patchNodePriority('node/gpu-1', { priorityTier: 'on_demand', priorityWeight: 20 }); assert.deepEqual(calls, [{ path: '/api/mesh/status', method: 'GET', body: undefined }, { path: '/api/settings', method: 'PUT', body: { node: { priorityTier: 'primary' } } }, { path: '/api/nodes/node%2Fgpu-1', method: 'PATCH', body: { priorityTier: 'on_demand', priorityWeight: 20 } }]); });
test('isRetryableUploadError distinguishes transient VPN/network faults from non-retryable 4xx', () => {
  assert.equal(isRetryableUploadError(new APIError('network error', 0, 'upload_interrupted')), true);
  assert.equal(isRetryableUploadError(new APIError('timeout', 408, 'upload_timeout')), true);
  assert.equal(isRetryableUploadError(new APIError('bad gateway', 502, 'tunnel_bad_gateway')), true);
  assert.equal(isRetryableUploadError(new APIError('unavailable', 503)), true);
  assert.equal(isRetryableUploadError(new TypeError('Failed to fetch')), true);
  assert.equal(isRetryableUploadError(new APIError('bad request', 400)), false);
  assert.equal(isRetryableUploadError(new APIError('unauthorized', 401)), false);
  assert.equal(isRetryableUploadError(new APIError('forbidden', 403)), false);
  assert.equal(isRetryableUploadError(new APIError('too large', 413, 'attachment_too_large')), false);
  assert.equal(isRetryableUploadError(new DOMException('Upload aborted', 'AbortError')), false);
});
test('uploadBotAttachment retries transient network/502/408 errors and does not retry 4xx', async (t) => {
  let attempts = 0;
  mockFetch(t, async (path) => {
    if (path.endsWith('/attachments/check')) return jsonResponse({ hit: false });
    attempts += 1;
    if (attempts === 1) throw new TypeError('network connection lost');
    if (attempts === 2) return jsonResponse({ error: 'interrupted', code: 'upload_interrupted' }, 408);
    return jsonResponse({ media: { id: 'med_retry_ok' } }, 200);
  });
  const file = new File(['hello-vpn'], 'note.txt', { type: 'text/plain' });
  const res = await uploadBotAttachment('alpha', file, { retryBaseDelayMs: 0, maxAttempts: 4 });
  assert.equal(res.media.id, 'med_retry_ok');
  assert.equal(attempts, 3);

  let badReqAttempts = 0;
  mockFetch(t, async () => {
    badReqAttempts += 1;
    return jsonResponse({ error: 'file too large', code: 'attachment_too_large' }, 413);
  });
  await assert.rejects(() => uploadBotAttachment('alpha', file, { retryBaseDelayMs: 0, maxAttempts: 4, skipDedup: true }), (err) => err instanceof APIError && err.status === 413 && err.code === 'attachment_too_large');
  assert.equal(badReqAttempts, 1);
});
test('uploadBotAttachment falls back to chunked upload on transient failure and resyncs 409 offset', async (t) => {
  const seen = [];
  let put0Calls = 0;
  let putSecondChunkCalls = 0;
  let completeCalls = 0;
  const payload = new Uint8Array(600 * 1024);
  payload.fill(65);
  const file = new File([payload], 'big-screenshot.png', { type: 'image/png' });
  mockFetch(t, async (path, init) => {
    seen.push(`${init?.method || 'GET'} ${path}`);
    if (path.endsWith('/attachments/check')) return jsonResponse({ hit: false });
    if (path === '/api/bots/alpha/attachments') {
      return jsonResponse({ error: 'connection lost', code: 'upload_interrupted' }, 408);
    }
    if (path === '/api/bots/alpha/attachments/uploads') {
      return jsonResponse({ uploadId: 'upl_1', chunkSize: 300 * 1024 }, 200);
    }
    if (path.includes('/attachments/uploads/upl_1?offset=0')) {
      put0Calls += 1;
      if (put0Calls === 1) throw new TypeError('VPN reset');
      // Simulate server already committed chunk 0 before response dropped -> returns 409 with receivedBytes.
      return jsonResponse({ error: 'offset mismatch', code: 'upload_offset_mismatch', receivedBytes: 300 * 1024 }, 409);
    }
    if (path.includes(`/attachments/uploads/upl_1?offset=${300 * 1024}`)) {
      putSecondChunkCalls += 1;
      if (putSecondChunkCalls === 1) return jsonResponse({ error: 'tunnel dropped', code: 'tunnel_bad_gateway' }, 502);
      return jsonResponse({ uploadId: 'upl_1', receivedBytes: payload.length }, 200);
    }
    if (path === '/api/bots/alpha/attachments/uploads/upl_1/complete') {
      completeCalls += 1;
      if (completeCalls === 1) return jsonResponse({ error: 'gateway timeout', code: 'tunnel_timeout' }, 504);
      return jsonResponse({ media: { id: 'med_chunk_ok', size: payload.length } }, 200);
    }
    return jsonResponse({ error: 'unexpected path ' + path }, 500);
  });
  const progress = [];
  const res = await uploadBotAttachment('alpha', file, { retryBaseDelayMs: 0, maxAttempts: 4, onProgress: (p) => progress.push(p) });
  assert.equal(res.media.id, 'med_chunk_ok');
  assert.equal(put0Calls, 2);
  assert.equal(putSecondChunkCalls, 2);
  assert.equal(completeCalls, 2);
  assert.equal(progress[progress.length - 1], 100);
  assert.ok(seen.includes('POST /api/bots/alpha/attachments'));
  assert.ok(seen.includes('POST /api/bots/alpha/attachments/uploads'));
});

test('uploadBotAttachment refreshes loopback session cookie once on 401 across fetch, chunked, and XHR paths', async (t) => {
  mockWindowHostname(t, '127.0.0.1');
  let unauthorized = 0;
  setUnauthorizedHandler(() => { unauthorized += 1; });

  // 1. Single fetch upload: 401 -> GET / cookie refresh -> retry succeeds without calling unauthorizedHandler.
  let refreshCalls = 0;
  let uploadCalls = 0;
  mockFetch(t, async (path) => {
    if (path === '/') {
      refreshCalls += 1;
      return new Response('ok', { status: 200 });
    }
    if (path === '/api/bots/alpha/attachments') {
      uploadCalls += 1;
      if (uploadCalls === 1) return jsonResponse({ error: 'unauthorized' }, 401);
      return jsonResponse({ media: { id: 'med_fetch_refreshed' } }, 200);
    }
    return jsonResponse({ error: 'unexpected ' + path }, 500);
  });
  const smallFile = new File(['hello'], 'hello.txt', { type: 'text/plain' });
  const res1 = await uploadBotAttachment('alpha', smallFile);
  assert.equal(res1.media.id, 'med_fetch_refreshed');
  assert.equal(refreshCalls, 1);
  assert.equal(uploadCalls, 2);
  assert.equal(unauthorized, 0);

  // 2. Single fetch upload: persistent 401 after refresh invokes unauthorizedHandler once.
  let persistRefresh = 0;
  let persistUpload = 0;
  mockFetch(t, async (path) => {
    if (path === '/') {
      persistRefresh += 1;
      return new Response('ok', { status: 200 });
    }
    if (path === '/api/bots/alpha/attachments') {
      persistUpload += 1;
      return jsonResponse({ error: 'unauthorized' }, 401);
    }
    return jsonResponse({ error: 'unexpected ' + path }, 500);
  });
  await assert.rejects(() => uploadBotAttachment('alpha', smallFile), (err) => err instanceof APIError && err.status === 401);
  assert.equal(persistRefresh, 1);
  assert.equal(persistUpload, 2);
  assert.equal(unauthorized, 1);

  // 3. Chunked upload: 401 on init, chunk PUT, and complete each recover via loopback refresh.
  let chunkRefreshes = 0;
  let initCalls = 0;
  let putCalls = 0;
  let completeCalls = 0;
  mockFetch(t, async (path) => {
    if (path === '/') {
      chunkRefreshes += 1;
      return new Response('ok', { status: 200 });
    }
    if (path.endsWith('/attachments/check')) return jsonResponse({ hit: false });
    if (path === '/api/bots/alpha/attachments/uploads') {
      initCalls += 1;
      if (initCalls === 1) return jsonResponse({ error: 'unauthorized' }, 401);
      return jsonResponse({ uploadId: 'upl_auth', chunkSize: 256 * 1024 }, 200);
    }
    if (path.startsWith('/api/bots/alpha/attachments/uploads/upl_auth?offset=')) {
      putCalls += 1;
      if (putCalls === 1) return jsonResponse({ error: 'unauthorized' }, 401);
      return jsonResponse({ uploadId: 'upl_auth', receivedBytes: smallFile.size }, 200);
    }
    if (path === '/api/bots/alpha/attachments/uploads/upl_auth/complete') {
      completeCalls += 1;
      if (completeCalls === 1) return jsonResponse({ error: 'unauthorized' }, 401);
      return jsonResponse({ media: { id: 'med_chunk_refreshed' } }, 200);
    }
    return jsonResponse({ error: 'unexpected ' + path }, 500);
  });
  const resChunk = await uploadBotAttachment('alpha', smallFile, { forceChunked: true, skipDedup: true, retryBaseDelayMs: 0 });
  assert.equal(resChunk.media.id, 'med_chunk_refreshed');
  assert.equal(chunkRefreshes, 3);
  assert.equal(initCalls, 2);
  assert.equal(putCalls, 2);
  assert.equal(completeCalls, 2);
  assert.equal(unauthorized, 1);

  // 4. XHR upload: 401 on loopback refreshes cookie and retries once.
  const hadXHR = 'XMLHttpRequest' in globalThis;
  const origXHR = globalThis.XMLHttpRequest;
  let xhrCalls = 0;
  let xhrRefreshes = 0;
  mockFetch(t, async (path) => {
    if (path === '/') {
      xhrRefreshes += 1;
      return new Response('ok', { status: 200 });
    }
    if (path.endsWith('/attachments/check')) return jsonResponse({ hit: false });
    return jsonResponse({ error: 'unexpected ' + path }, 500);
  });
  class FakeXHR {
    constructor() {
      this.status = 0;
      this.responseText = '';
      this.timeout = 0;
      this.upload = { onprogress: null };
      this.onload = null;
      this.ontimeout = null;
      this.onerror = null;
      this.onabort = null;
    }
    open() {}
    setRequestHeader() {}
    abort() {}
    send() {
      xhrCalls += 1;
      if (xhrCalls === 1) {
        this.status = 401;
        this.responseText = JSON.stringify({ error: 'unauthorized' });
      } else {
        this.status = 200;
        this.responseText = JSON.stringify({ media: { id: 'med_xhr_refreshed' } });
      }
      queueMicrotask(() => this.onload?.());
    }
  }
  globalThis.XMLHttpRequest = FakeXHR;
  t.after(() => {
    if (hadXHR) {
      globalThis.XMLHttpRequest = origXHR;
    } else {
      delete globalThis.XMLHttpRequest;
    }
  });
  const resXHR = await uploadBotAttachment('alpha', smallFile, { skipDedup: true, retryBaseDelayMs: 0 });
  assert.equal(resXHR.media.id, 'med_xhr_refreshed');
  assert.equal(xhrCalls, 2);
  assert.equal(xhrRefreshes, 1);
  assert.equal(unauthorized, 1);
});

test('uploadBotAttachment does not refresh session cookie on non-loopback 401', async (t) => {
  mockWindowHostname(t, 'pebble.example.com');
  let unauthorized = 0;
  let refreshCalls = 0;
  setUnauthorizedHandler(() => { unauthorized += 1; });
  mockFetch(t, async (path) => {
    if (path === '/') {
      refreshCalls += 1;
      return new Response('ok', { status: 200 });
    }
    return jsonResponse({ error: 'unauthorized' }, 401);
  });
  const file = new File(['hello'], 'hello.txt', { type: 'text/plain' });
  await assert.rejects(() => uploadBotAttachment('alpha', file), (err) => err instanceof APIError && err.status === 401);
  assert.equal(refreshCalls, 0);
  assert.equal(unauthorized, 1);
});

test('formatUploadError localizes upload and tunnel error codes in en and zh-CN', () => {
  const tEn = (k, vars) => translate('en', k, vars);
  const tZh = (k, vars) => translate('zh-CN', k, vars);

  assert.equal(formatUploadError(new APIError('timed out', 408, 'upload_timeout'), tEn), tEn('uploadErrTimeout'));
  assert.equal(formatUploadError(new APIError('gateway timeout', 504, 'tunnel_timeout'), tZh), tZh('uploadErrTimeout'));
  assert.equal(formatUploadError(new APIError('interrupted', 408, 'upload_interrupted'), tEn), tEn('uploadErrInterrupted'));
  assert.equal(formatUploadError(new APIError('bad gateway', 502, 'tunnel_bad_gateway'), tZh), tZh('uploadErrGateway'));
  assert.equal(formatUploadError(new APIError('origin unavailable', 502, 'attachment_origin_unavailable'), tEn), tEn('uploadErrGateway'));
  assert.equal(formatUploadError(new APIError('too large', 413, 'attachment_too_large'), tZh), tZh('uploadErrTooLarge'));
  assert.equal(formatUploadError(new APIError('too large', 413, ERR_CODE_MESSAGE_TOO_LARGE), tEn), tEn('messageTooLarge'));
  assert.equal(formatUploadError(new APIError('hash mismatch', 409, 'upload_hash_mismatch'), tEn), tEn('uploadErrHashMismatch'));
  assert.equal(formatUploadError(new APIError('unauthorized', 401), tZh), tZh('uploadErrUnauthorized'));
  assert.equal(formatUploadError(new TypeError('Failed to fetch'), tEn), tEn('uploadErrInterrupted'));
  assert.equal(formatUploadError(new Error('custom error'), tEn), 'custom error');
  assert.equal(formatUploadError('unknown', tZh), tZh('uploadFailed'));

  assert.equal(formatSendError(new APIError('message too large', 413, ERR_CODE_MESSAGE_TOO_LARGE), tEn), tEn('messageTooLarge'));
  assert.equal(formatSendError(new APIError('message too large', 413, ERR_CODE_MESSAGE_TOO_LARGE), tZh), tZh('messageTooLarge'));
  assert.equal(formatSendError(new Error('boom'), tEn), 'boom');
  assert.equal(formatSendError(new Error('unauthorized'), tEn), tEn('msgSendFailed'));
});

test('formatJoinCompatWarning renders bilingual compatibility messages when degraded or mismatched', () => {
  const tEn = (k, vars) => translate('en', k, vars);
  const tZh = (k, vars) => translate('zh-CN', k, vars);

  assert.equal(formatJoinCompatWarning(null, tEn), '');
  assert.equal(formatJoinCompatWarning({ status: 'compatible', severity: 'none' }, tEn), '');
  assert.equal(
    formatJoinCompatWarning({ status: 'degraded', severity: 'warning', reason: 'peer_version_too_old', remoteVersion: '0.1.0', requiredVersion: '0.3.20' }, tEn),
    'The remote device is running an older version (v0.1.0). Update it to v0.3.20 or later for full compatibility.',
  );
  assert.equal(
    formatJoinCompatWarning({ status: 'degraded', severity: 'warning', reason: 'local_version_too_old', localVersion: '0.2.0', requiredVersion: '0.3.20' }, tZh),
    '当前设备版本较旧（v0.2.0），建议更新至 v0.3.20 及以上版本以获得完整兼容。',
  );
  assert.equal(
    formatJoinCompatWarning({ status: 'degraded', severity: 'warning', reason: 'protocol_mismatch', localProtocol: 2, remoteProtocol: 1 }, tEn),
    'Protocol versions differ (local v2, remote v1); some features may be limited.',
  );
  assert.equal(
    formatJoinCompatWarning({ status: 'version_mismatch', severity: 'info', reason: 'missing_features', missingCapabilities: ['desktop.audio', 'stage.terminal'] }, tZh),
    '对端暂不支持部分功能：desktop.audio, stage.terminal。',
  );
  assert.equal(
    formatJoinCompatWarning({ status: 'version_mismatch', severity: 'info', reason: 'unknown_reason' }, tEn),
    tEn('desktopSetupCompatGeneric'),
  );
});

test('transcribeVoiceAudio sends multipart FormData and polishVoiceTranscript posts JSON', async (t) => {
  const calls = [];
  mockFetch(t, async (path, init) => {
    calls.push({ path, init });
    if (path === '/api/voice/transcribe') {
      return jsonResponse({ text: 'hello custom asr', model: 'whisper-1', durationMs: 120 });
    }
    return jsonResponse({ text: 'Hello, custom ASR.', rawText: 'hello custom asr', changed: true });
  });
  const blob = new Blob([new Uint8Array([1, 2, 3, 4])], { type: 'audio/wav' });
  const tr = await transcribeVoiceAudio(blob, {
    filename: 'dictation.wav',
    language: 'zh',
    hotwords: ['Pebble Hub', 'Whisper'],
  });
  assert.equal(tr.text, 'hello custom asr');
  assert.equal(calls[0].path, '/api/voice/transcribe');
  assert.equal(calls[0].init.method, 'POST');
  assert.ok(calls[0].init.body instanceof FormData);
  assert.equal(calls[0].init.body.get('language'), 'zh');
  assert.equal(calls[0].init.body.get('hotwords'), 'Pebble Hub, Whisper');

  const pol = await polishVoiceTranscript('hello custom asr', { language: 'en', hotwords: ['ASR'] });
  assert.equal(pol.text, 'Hello, custom ASR.');
  assert.equal(calls[1].path, '/api/voice/polish');
  assert.equal(calls[1].init.method, 'POST');
});

test('isRetryableTunnelError classifies 504 tunnel_timeout and 502 tunnel_bad_gateway', () => {
  assert.equal(isRetryableTunnelError(new APIError('timeout', 504, 'tunnel_timeout')), true);
  assert.equal(isRetryableTunnelError(new APIError('bad gateway', 502, 'tunnel_bad_gateway')), true);
  assert.equal(isRetryableTunnelError(new APIError('bad gateway', 502)), true);
  assert.equal(isRetryableTunnelError(new APIError('bad request', 400)), false);
  assert.equal(isRetryableTunnelError(new APIError('unauthorized', 401)), false);
  assert.equal(isRetryableTunnelError(new APIError('internal', 500)), false);
  assert.equal(isRetryableTunnelError(new DOMException('aborted', 'AbortError')), false);
});

test('sendBotMessage retries idempotently with same clientMsgId on 504 tunnel_timeout', async (t) => {
  const sentBodies = [];
  let reconnectCalls = 0;
  setSilentReconnectHandler(async () => { reconnectCalls += 1; });
  mockFetch(t, async (_path, init) => {
    sentBodies.push(JSON.parse(init.body));
    if (sentBodies.length === 1) {
      return jsonResponse({ error: 'tunnel timeout', code: 'tunnel_timeout' }, 504);
    }
    return jsonResponse({ async: true, accepted: true, messageId: 'm_1' }, 200);
  });
  const res = await sendBotMessage('slate', { message: 'hello' }, { retryDelayMs: 0 });
  assert.equal(res.accepted, true);
  assert.equal(reconnectCalls, 1);
  assert.equal(sentBodies.length, 2);
  assert.ok(sentBodies[0].clientMsgId);
  assert.equal(sentBodies[0].clientMsgId, sentBodies[1].clientMsgId);
});

test('api waits on silent reconnect gate before issuing non-probe requests', async (t) => {
  let fetchCalled = false;
  mockFetch(t, async () => {
    fetchCalled = true;
    return jsonResponse({ ok: true }, 200);
  });
  beginSilentReconnectGate();
  try {
    const pending = api('/api/models?harness=agy');
    await new Promise((r) => setTimeout(r, 20));
    assert.equal(fetchCalled, false);
    endSilentReconnectGate();
    const res = await pending;
    assert.equal(fetchCalled, true);
    assert.equal(res.ok, true);
  } finally {
    endSilentReconnectGate();
  }
});

test('structured 401 auth_revoked logs out immediately without silent reconnect', async (t) => {
  let logoutCalls = 0;
  let reconnectCalls = 0;
  setUnauthorizedHandler(() => { logoutCalls += 1; });
  setSilentReconnectHandler(async () => { reconnectCalls += 1; });
  mockFetch(t, async () => new Response(JSON.stringify({ error: 'token revoked', code: 'auth_revoked', peerId: 'peerA', retryable: false }), {
    status: 401,
    headers: { 'Content-Type': 'application/json', 'X-Pebble-Error-Code': 'auth_revoked', 'X-Pebble-Peer-Id': 'peerA' },
  }));
  await assert.rejects(() => api('/api/bots'), (err) => {
    assert.equal(err instanceof APIError, true);
    assert.equal(err.code, 'auth_revoked');
    assert.equal(err.peerId, 'peerA');
    assert.equal(isAuthRevokedError(err), true);
    return true;
  });
  assert.equal(logoutCalls, 1);
  assert.equal(reconnectCalls, 0);
});

test('sibling peer_token_mismatch triggers single-flight silent reconnect and retries idempotent GET without logout', async (t) => {
  let logoutCalls = 0;
  let reconnectCalls = 0;
  let callsA = 0;
  let callsB = 0;
  setUnauthorizedHandler(() => { logoutCalls += 1; });
  setSilentReconnectHandler(async () => {
    reconnectCalls += 1;
    await new Promise((r) => setTimeout(r, 15));
  });
  mockFetch(t, async (path) => {
    if (String(path).includes('/messages')) {
      callsA += 1;
      if (callsA === 1) {
        return new Response(JSON.stringify({ error: 'peer mismatch', code: 'peer_token_mismatch', peerId: 'peerB', retryable: true }), {
          status: 401,
          headers: { 'Content-Type': 'application/json', 'X-Pebble-Error-Code': 'peer_token_mismatch', 'X-Pebble-Peer-Id': 'peerB' },
        });
      }
      return jsonResponse({ messages: [] }, 200);
    }
    callsB += 1;
    if (callsB === 1) {
      return new Response(JSON.stringify({ error: 'peer mismatch', code: 'peer_token_mismatch', peerId: 'peerB', retryable: true }), {
        status: 401,
        headers: { 'Content-Type': 'application/json', 'X-Pebble-Error-Code': 'peer_token_mismatch', 'X-Pebble-Peer-Id': 'peerB' },
      });
    }
    return jsonResponse({ commands: [] }, 200);
  });
  const [msgsRes, cmdsRes] = await Promise.all([
    fetchBotMessages('slate'),
    fetchBotCommands('slate', { force: true }),
  ]);
  assert.equal(msgsRes.notModified, false);
  assert.deepEqual(cmdsRes, []);
  assert.equal(logoutCalls, 0);
  assert.equal(reconnectCalls, 1);
  assert.equal(callsA, 2);
  assert.equal(callsB, 2);
});

test('non-idempotent POST without Idempotency-Key/clientMsgId is never auto-retried', async (t) => {
  let postCalls = 0;
  let reconnectCalls = 0;
  setSilentReconnectHandler(async () => { reconnectCalls += 1; });
  mockFetch(t, async () => {
    postCalls += 1;
    return jsonResponse({ error: 'tunnel dropped', code: 'tunnel_transient', retryable: true }, 502);
  });
  await assert.rejects(() => api('/api/bots/slate/reset', { method: 'POST', body: {} }), (err) => {
    assert.equal(err instanceof APIError, true);
    assert.equal(err.code, 'tunnel_transient');
    return true;
  });
  assert.equal(postCalls, 1);
  assert.equal(reconnectCalls, 0);
  assert.equal(isIdempotentRequest('GET'), true);
  assert.equal(isIdempotentRequest('PUT'), true);
  assert.equal(isIdempotentRequest('DELETE'), true);
  assert.equal(isIdempotentRequest('POST', { body: {} }), false);
  assert.equal(isIdempotentRequest('POST', { idempotencyKey: 'k1' }), true);
  assert.equal(isIdempotentRequest('POST', { body: { clientMsgId: 'c1' } }), true);
});

test('checkAuthStatus returns reconnect on peer_token_mismatch without calling unauthorizedHandler', async (t) => {
  let logoutCalls = 0;
  let reconnectCalls = 0;
  setUnauthorizedHandler(() => { logoutCalls += 1; });
  setSilentReconnectHandler(async () => { reconnectCalls += 1; });
  mockFetch(t, async () => new Response(JSON.stringify({ error: 'mismatch', code: 'peer_token_mismatch' }), {
    status: 401,
    headers: { 'Content-Type': 'application/json', 'X-Pebble-Error-Code': 'peer_token_mismatch' },
  }));
  const status = await checkAuthStatus();
  assert.equal(status, 'reconnect');
  assert.equal(logoutCalls, 0);
  assert.equal(reconnectCalls, 1);
  const parsed = buildAPIError(502, { code: 'peer_unauthorized' });
  assert.equal(isPeerTokenMismatchError(parsed), true);
});

test('fetchDesktopTargets and fetchProjects read targets/projects fields for ActionCardSettings', async (t) => {
  const seen = [];
  mockFetch(t, async (path) => {
    seen.push(path);
    if (path === '/api/desktop/targets') {
      return jsonResponse({ targets: [{ id: 'local', name: 'predator', hostId: 'local' }], items: [{ id: 'wrong', name: 'wrong' }] });
    }
    if (path === '/api/projects') {
      return jsonResponse({ projects: [{ config: { id: 'pebble', name: 'Pebble' }, mounts: [{ nodeId: 'local', nodeName: 'predator', online: true, path: '/repo' }] }], items: [{ config: { id: 'wrong' } }] });
    }
    return jsonResponse({ error: `unexpected ${path}` }, 500);
  });

  const targets = await fetchDesktopTargets();
  assert.deepEqual(targets, [{ id: 'local', name: 'predator', hostId: 'local' }]);
  const projects = await fetchProjects({ includeMirror: false });
  assert.equal(projects.length, 1);
  assert.equal(projects[0].config.id, 'pebble');
  assert.deepEqual(seen, ['/api/desktop/targets', '/api/projects']);

  const src = readFileSync(new URL('../components/ActionCardSettings.tsx', import.meta.url), 'utf8');
  assert.ok(src.includes('fetchDesktopTargets()'), 'ActionCardSettings must load desktop targets via fetchDesktopTargets()');
  assert.ok(src.includes('fetchProjects({ includeMirror: false })'), 'ActionCardSettings must load projects via fetchProjects({ includeMirror: false })');
  assert.equal(src.includes('res.items'), false, 'ActionCardSettings must not read .items from targets/projects endpoints');
});

test('warm_route_ambiguous and cross-host POST failover never auto-retry duplicate sends', async (t) => {
  assert.equal(isRetryableTunnelError(new APIError('ambiguous', 504, ERR_CODE_WARM_ROUTE_AMBIGUOUS)), false);
  assert.equal(isRetryableTunnelError(new APIError('ambiguous', 502, ERR_CODE_WARM_ROUTE_AMBIGUOUS)), false);

  // 1. warm_route_ambiguous on sendBotMessage never triggers silent reconnect or retry.
  let calls = 0;
  let reconnects = 0;
  setSilentReconnectHandler(async () => { reconnects += 1; });
  mockFetch(t, async () => {
    calls += 1;
    return jsonResponse({ error: 'uncertain', code: ERR_CODE_WARM_ROUTE_AMBIGUOUS, retryable: false }, 504);
  });
  await assert.rejects(() => sendBotMessage('slate', { message: 'do', clientMsgId: 'cmsg_ambig_web' }, { retryDelayMs: 0 }), (err) => {
    assert.equal(err instanceof APIError, true);
    assert.equal(err.code, ERR_CODE_WARM_ROUTE_AMBIGUOUS);
    return true;
  });
  assert.equal(calls, 1);
  assert.equal(reconnects, 0);

  // 2. When silent reconnect switches to a different host after a 504 tunnel_timeout, POST does NOT retry on the new host.
  let activeHost = 'host-a';
  let postCalls = 0;
  setEndpointIdentityProvider(() => activeHost);
  setSilentReconnectHandler(async () => { activeHost = 'host-b'; });
  mockFetch(t, async () => {
    postCalls += 1;
    return jsonResponse({ error: 'timeout', code: 'tunnel_timeout' }, 504);
  });
  await assert.rejects(() => sendBotMessage('slate', { message: 'do', clientMsgId: 'cmsg_switch_host' }, { retryDelayMs: 0 }));
  assert.equal(postCalls, 1);
});

test('classifyConnectionErrorKey and formatConnectionError sanitize tunnel codes and raw network/Go errors', () => {
  const tZh = (k, vars) => translate('zh-CN', k, vars);
  const tEn = (k, vars) => translate('en', k, vars);

  const transient = buildAPIError(502, {
    error: 'mdns: mdns no matching lan peer; wan: context deadline exceeded (x2)',
    code: ERR_CODE_TUNNEL_TRANSIENT,
    detail: 'mdns: mdns no matching lan peer; wan: context deadline exceeded (x2)',
  });
  assert.equal(transient.detail, 'mdns: mdns no matching lan peer; wan: context deadline exceeded (x2)');
  assert.equal(isRetryableTunnelError(transient), true);
  assert.equal(isRetryableUploadError(transient), true);
  assert.equal(classifyConnectionErrorKey(transient), 'netTunnelUnavailable');
  assert.equal(formatConnectionError(transient, tZh), tZh('netTunnelUnavailable'));
  assert.equal(formatConnectionError(transient, tEn), tEn('netTunnelUnavailable'));
  assert.equal(formatUploadError(transient, tZh), tZh('uploadErrGateway'));

  const timeoutErr = new APIError('timeout', 504, ERR_CODE_TUNNEL_TIMEOUT);
  assert.equal(classifyConnectionErrorKey(timeoutErr), 'netTimeout');
  assert.equal(formatConnectionError(timeoutErr, tZh), tZh('netTimeout'));

  const relayErr = new APIError('relay rejected', 502, ERR_CODE_TUNNEL_RELAY_FAILED);
  assert.equal(isRetryableTunnelError(relayErr), true);
  assert.equal(classifyConnectionErrorKey(relayErr), 'netRelayFailed');
  assert.equal(formatConnectionError(relayErr, tZh), tZh('netRelayFailed'));

  const unreachErr = new APIError('no dialable candidates', 502, ERR_CODE_TUNNEL_UNREACHABLE);
  assert.equal(isRetryableTunnelError(unreachErr), true);
  assert.equal(classifyConnectionErrorKey(unreachErr), 'netTunnelUnavailable');

  // Raw browser fetch / Go race error strings without structured error code must never leak verbatim.
  assert.equal(classifyConnectionErrorKey(new TypeError('Failed to fetch')), 'netTunnelUnavailable');
  assert.equal(classifyConnectionErrorKey(new Error('mdns: mdns no matching lan peer; lan: context deadline exceeded; wan: context deadline exceeded')), 'netTunnelUnavailable');
  assert.equal(classifyConnectionErrorKey(new Error('context deadline exceeded')), 'netTimeout');
  assert.equal(formatSendError(new TypeError('Failed to fetch'), tZh), tZh('netTunnelUnavailable'));
  assert.equal(formatSendError(new APIError('custom server message', 400), tZh), 'custom server message');
});

test('Wails desktop shell 401 on loopback triggers desktop auth refresh bridge and retries without LoginModal', async (t) => {
  const hadWindow = 'window' in globalThis;
  const originalWindow = globalThis.window;
  const emitted = [];
  let shellAuthResult = true;
  globalThis.window = {
    location: { hostname: '127.0.0.1' },
    __pebbleWinShell: true,
    _wails: {
      invoke(msg) {
        emitted.push(msg);
        if (msg === 'wails:event:emit:pebble:desktop:auth-refresh') {
          queueMicrotask(() => {
            globalThis.window.__pebbleDesktopAuthDone?.(shellAuthResult);
          });
        }
      },
    },
  };
  t.after(() => {
    if (hadWindow) {
      globalThis.window = originalWindow;
    } else {
      delete globalThis.window;
    }
  });

  let unauthorized = 0;
  setUnauthorizedHandler(() => { unauthorized += 1; });

  // 1. api() recovers transparently on 401 via desktop shell auth refresh without opening login modal.
  let botCalls = 0;
  mockFetch(t, async (path) => {
    assert.notEqual(path, '/', 'Wails desktop shell should use desktop auth bridge instead of GET /');
    if (path === '/api/bots') {
      botCalls += 1;
      if (botCalls === 1) return jsonResponse({ error: 'unauthorized', code: 'auth_revoked' }, 401);
      return jsonResponse({ bots: [{ id: 'alpha' }] }, 200);
    }
    return jsonResponse({ error: 'unexpected ' + path }, 500);
  });
  const res = await api('/api/bots');
  assert.equal(res.bots[0].id, 'alpha');
  assert.equal(botCalls, 2);
  assert.equal(unauthorized, 0);
  assert.ok(emitted.includes('wails:runtime:ready'));
  assert.ok(emitted.includes('wails:event:emit:pebble:desktop:auth-refresh'));

  // 2. checkAuthStatus() also recovers transparently on 401 via desktop shell bridge.
  let checkCalls = 0;
  mockFetch(t, async () => {
    checkCalls += 1;
    if (checkCalls === 1) return jsonResponse({ error: 'unauthorized', code: 'auth_revoked' }, 401);
    return jsonResponse({ bots: [] }, 200);
  });
  assert.equal(await checkAuthStatus(), 'ok');
  assert.equal(checkCalls, 2);
  assert.equal(unauthorized, 0);

  // 3. When desktop shell reports refresh failure, unauthorizedHandler is invoked once.
  shellAuthResult = false;
  mockFetch(t, async () => jsonResponse({ error: 'unauthorized', code: 'auth_revoked' }, 401));
  await assert.rejects(() => api('/api/bots'), (err) => err instanceof APIError && err.status === 401);
  assert.equal(unauthorized, 1);

  // 4. Non-loopback origin NEVER invokes desktop auth refresh bridge even if _wails exists.
  shellAuthResult = true;
  const beforeLen = emitted.length;
  globalThis.window.location.hostname = 'pebble.example.com';
  await assert.rejects(() => api('/api/bots'), (err) => err instanceof APIError && err.status === 401);
  assert.equal(emitted.length, beforeLen, 'non-loopback origin must never emit desktop auth refresh');
  assert.equal(unauthorized, 2);
});
