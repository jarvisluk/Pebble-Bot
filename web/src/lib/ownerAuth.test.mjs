import test from 'node:test';
import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import { dirname, join } from 'node:path';
import { fileURLToPath } from 'node:url';
import { APIError, buildAPIError, HEADER_OWNER_PIN } from './api.ts';
import {
  ERR_CODE_OWNER_AUTH_CANCELLED,
  ERR_CODE_OWNER_AUTH_DEVICE_VERIFICATION_REQUIRED,
  ERR_CODE_OWNER_AUTH_FAILED,
  ERR_CODE_OWNER_AUTH_INVALID_PIN,
  ERR_CODE_OWNER_AUTH_LOCKED,
  ERR_CODE_OWNER_AUTH_PIN_REQUIRED,
  ERR_CODE_OWNER_AUTH_TIMEOUT,
  ERR_CODE_OWNER_AUTH_UNAVAILABLE,
  ERR_CODE_OWNER_AUTH_UNTRUSTED_CALLER,
  executeWithOwnerAuth,
  formatOwnerAuthError,
  getOwnerAuthErrorCode,
  getOwnerAuthRetryAfterSec,
  isRemoteWebContext,
  ownerAuthHeaders,
  withOwnerAuthTimeout,
} from './ownerAuth.ts';
import {
  fetchMeshDevices,
  removeClusterHost,
  respondMeshJoinRequest,
  revokeMeshDevice,
} from './apiMesh.ts';
import { exportVaultItems, updateVaultConfig } from './apiVault.ts';
import { translate } from './i18n.ts';

const here = dirname(fileURLToPath(import.meta.url));

function mockFetch(t, impl) {
  const orig = globalThis.fetch;
  globalThis.fetch = impl;
  t.after(() => {
    globalThis.fetch = orig;
  });
}

function jsonResponse(body, status = 200, headers = {}) {
  return new Response(JSON.stringify(body), {
    status,
    headers: { 'Content-Type': 'application/json', ...headers },
  });
}

test('buildAPIError extracts owner_auth codes and retryAfterSec from payload or Retry-After header', () => {
  const errFromBody = buildAPIError(
    403,
    { error: 'owner authentication locked', code: ERR_CODE_OWNER_AUTH_LOCKED, retryAfterSec: 900 },
    { 'X-Pebble-Error-Code': ERR_CODE_OWNER_AUTH_LOCKED, 'Retry-After': '900' },
  );
  assert.equal(errFromBody.status, 403);
  assert.equal(errFromBody.code, ERR_CODE_OWNER_AUTH_LOCKED);
  assert.equal(errFromBody.retryAfterSec, 900);
  assert.equal(getOwnerAuthRetryAfterSec(errFromBody), 900);

  const errFromHeaderOnly = buildAPIError(
    403,
    { error: 'owner authentication locked', code: ERR_CODE_OWNER_AUTH_LOCKED },
    new Headers({ 'X-Pebble-Error-Code': ERR_CODE_OWNER_AUTH_LOCKED, 'Retry-After': '45' }),
  );
  assert.equal(errFromHeaderOnly.retryAfterSec, 45);
  assert.equal(getOwnerAuthRetryAfterSec(errFromHeaderOnly), 45);
});

test('formatOwnerAuthError maps all 9 Plan A error codes cleanly in EN and ZH-CN', () => {
  const allCodes = [
    ERR_CODE_OWNER_AUTH_CANCELLED,
    ERR_CODE_OWNER_AUTH_TIMEOUT,
    ERR_CODE_OWNER_AUTH_FAILED,
    ERR_CODE_OWNER_AUTH_UNAVAILABLE,
    ERR_CODE_OWNER_AUTH_LOCKED,
    ERR_CODE_OWNER_AUTH_PIN_REQUIRED,
    ERR_CODE_OWNER_AUTH_INVALID_PIN,
    ERR_CODE_OWNER_AUTH_DEVICE_VERIFICATION_REQUIRED,
    ERR_CODE_OWNER_AUTH_UNTRUSTED_CALLER,
  ];

  for (const lang of ['en', 'zh-CN']) {
    const t = (k, vars) => translate(lang, k, vars);
    for (const code of allCodes) {
      const err = new APIError('raw backend message', 403, code);
      assert.equal(getOwnerAuthErrorCode(err), code);
      const formatted = formatOwnerAuthError(err, t, { isRemoteWeb: false });
      assert.ok(formatted.length > 0, `expected non-empty copy for ${lang}:${code}`);
      assert.notEqual(formatted, 'raw backend message', `expected localized copy for ${lang}:${code}`);
      assert.equal(formatted.includes('ownerAuth'), false, `expected resolved i18n key for ${lang}:${code}`);
    }

    // Remote Web unavailable guidance differs from local host guidance
    const unavailErr = new APIError('unavailable', 403, ERR_CODE_OWNER_AUTH_UNAVAILABLE);
    const localMsg = formatOwnerAuthError(unavailErr, t, { isRemoteWeb: false });
    const remoteMsg = formatOwnerAuthError(unavailErr, t, { isRemoteWeb: true });
    assert.notEqual(localMsg, remoteMsg);

    // Locked error formats minutes (>=60s) and seconds (<60s)
    const lockedMin = new APIError('locked', 403, ERR_CODE_OWNER_AUTH_LOCKED, undefined, undefined, { retryAfterSec: 900 });
    const lockedSec = new APIError('locked', 403, ERR_CODE_OWNER_AUTH_LOCKED, undefined, undefined, { retryAfterSec: 25 });
    assert.match(formatOwnerAuthError(lockedMin, t), /15/);
    assert.match(formatOwnerAuthError(lockedSec, t), /25/);
  }
});

test('withOwnerAuthTimeout enforces bounded timeout and distinguishes external cancellation', async () => {
  const ok = await withOwnerAuthTimeout(async () => 'verified', { timeoutMs: 200 });
  assert.equal(ok, 'verified');

  let observedAbort = false;
  await assert.rejects(
    () =>
      withOwnerAuthTimeout(
        (signal) =>
          new Promise((_, reject) => {
            signal.addEventListener('abort', () => {
              observedAbort = true;
              const abortErr = new Error('aborted');
              abortErr.name = 'AbortError';
              reject(abortErr);
            });
          }),
        { timeoutMs: 25 },
      ),
    (err) => err instanceof APIError && err.code === ERR_CODE_OWNER_AUTH_TIMEOUT,
  );
  assert.equal(observedAbort, true);

  const callerAc = new AbortController();
  const pending = withOwnerAuthTimeout(
    (signal) =>
      new Promise((_, reject) => {
        signal.addEventListener('abort', () => {
          const abortErr = new Error('aborted');
          abortErr.name = 'AbortError';
          reject(abortErr);
        });
      }),
    { timeoutMs: 2000, signal: callerAc.signal },
  );
  callerAc.abort();
  await assert.rejects(
    () => pending,
    (err) => err instanceof APIError && err.code === ERR_CODE_OWNER_AUTH_CANCELLED,
  );
});

test('executeWithOwnerAuth opens PIN fallback only on owner_auth_pin_required and retries with X-Pebble-Owner-PIN', async () => {
  const seenPins = [];
  let promptCalls = 0;

  const result = await executeWithOwnerAuth(
    async ({ ownerPin, headers }) => {
      seenPins.push({ ownerPin, header: headers?.[HEADER_OWNER_PIN] });
      if (!ownerPin) {
        throw new APIError('host owner PIN required', 403, ERR_CODE_OWNER_AUTH_PIN_REQUIRED);
      }
      if (ownerPin !== '654321') {
        throw new APIError('invalid host owner PIN', 403, ERR_CODE_OWNER_AUTH_INVALID_PIN);
      }
      return { ok: true };
    },
    {
      isRemoteWeb: true,
      promptHandler: async (req) => {
        promptCalls += 1;
        assert.equal(req.isRemoteWeb, true);
        await assert.rejects(
          () => req.onSubmitPin('000000', new AbortController().signal),
          (err) => err instanceof APIError && err.code === ERR_CODE_OWNER_AUTH_INVALID_PIN,
        );
        return req.onSubmitPin('654321', new AbortController().signal);
      },
    },
  );

  assert.deepEqual(result, { ok: true });
  assert.equal(promptCalls, 1);
  assert.deepEqual(seenPins, [
    { ownerPin: undefined, header: undefined },
    { ownerPin: '000000', header: '000000' },
    { ownerPin: '654321', header: '654321' },
  ]);

  // Cancel, timeout, unavailable, and locked must NOT open PIN fallback
  for (const code of [
    ERR_CODE_OWNER_AUTH_CANCELLED,
    ERR_CODE_OWNER_AUTH_TIMEOUT,
    ERR_CODE_OWNER_AUTH_UNAVAILABLE,
    ERR_CODE_OWNER_AUTH_LOCKED,
  ]) {
    let called = false;
    await assert.rejects(
      () =>
        executeWithOwnerAuth(
          async () => {
            throw new APIError('blocked', 403, code);
          },
          {
            promptHandler: async () => {
              called = true;
              return null;
            },
          },
        ),
      (err) => err instanceof APIError && err.code === code,
    );
    assert.equal(called, false, `must not prompt PIN on ${code}`);
  }
});

test('all 4 sensitive Web API helpers send X-Pebble-Owner-PIN and support DELETE/POST cluster removal fallback', async (t) => {
  const calls = [];
  let deleteClusterMode = 'ok';
  mockFetch(t, async (path, init) => {
    calls.push({
      path,
      method: init?.method || 'GET',
      pin: init?.headers?.[HEADER_OWNER_PIN],
      body: init?.body ? JSON.parse(init.body) : undefined,
    });
    if (path.startsWith('/api/cluster/hosts/') && init?.method === 'DELETE' && deleteClusterMode === '405') {
      return new Response('Method Not Allowed', { status: 405 });
    }
    if (path === '/api/mesh/devices') {
      return jsonResponse({ devices: [{ id: 'dev_1', name: 'iPhone Air', platform: 'ios', connected: true }] });
    }
    return jsonResponse({ ok: true });
  });

  assert.deepEqual(ownerAuthHeaders('  123456  '), { [HEADER_OWNER_PIN]: '123456' });
  assert.equal(ownerAuthHeaders('   '), undefined);
  assert.equal(isRemoteWebContext(true), false);
  assert.equal(isRemoteWebContext(false), true);

  // 1. Mesh join approve & reject
  await respondMeshJoinRequest('req/1', 'approve', { ownerPin: '111222' });
  await respondMeshJoinRequest('req/1', 'reject', { ownerPin: '111222' });

  // 2. Mesh paired devices list & revoke
  const devs = await fetchMeshDevices();
  assert.equal(devs.length, 1);
  await revokeMeshDevice('dev/1', { ownerPin: '222333' });

  // 3. Remove cluster host (DELETE direct + legacy 405 fallback to POST /api/cluster/hosts/remove)
  await removeClusterHost('peer-mac', { ownerPin: '333444' });
  deleteClusterMode = '405';
  await removeClusterHost('peer-legacy', { ownerPin: '444555' });

  // 4. Vault security config & credential export
  await updateVaultConfig({ externalAgentEnabled: true }, 'peer-mini', { ownerPin: '555666' });
  await exportVaultItems({ format: 'cxf' }, { ownerPin: '666777' });

  assert.deepEqual(calls, [
    { path: '/api/mesh/join-requests/req%2F1/approve', method: 'POST', pin: '111222', body: undefined },
    { path: '/api/mesh/join-requests/req%2F1/reject', method: 'POST', pin: undefined, body: undefined },
    { path: '/api/mesh/devices', method: 'GET', pin: undefined, body: undefined },
    { path: '/api/mesh/devices/dev%2F1', method: 'DELETE', pin: '222333', body: undefined },
    { path: '/api/cluster/hosts/peer-mac', method: 'DELETE', pin: '333444', body: undefined },
    { path: '/api/cluster/hosts/peer-legacy', method: 'DELETE', pin: '444555', body: undefined },
    {
      path: '/api/cluster/hosts/remove',
      method: 'POST',
      pin: '444555',
      body: { hostId: 'peer-legacy', confirmLocalAuth: true },
    },
    {
      path: '/api/vault/config?peerId=peer-mini',
      method: 'POST',
      pin: '555666',
      body: { externalAgentEnabled: true },
    },
    { path: '/api/vault/export', method: 'POST', pin: '666777', body: { format: 'cxf' } },
  ]);
});

test('LanJoinApprovalModal enforces bounded timeout, PIN fallback, and never traps expired requests in loading state', () => {
  const src = readFileSync(join(here, '../components/LanJoinApprovalModal.tsx'), 'utf8');
  assert.match(src, /withOwnerAuthTimeout/);
  assert.match(src, /OWNER_AUTH_CLIENT_TIMEOUT_MS/);
  assert.match(src, /inFlightAbortRef\.current\.abort\(\)/);
  assert.match(src, /setExpired\(true\)/);
  assert.match(src, /setBusyAction\(null\)/);
  assert.match(src, /isOwnerAuthPinRequiredError/);
  assert.match(src, /isOwnerAuthInvalidPinError/);
  assert.match(src, /isOwnerAuthLockedError/);
  assert.match(src, /id="lanJoinOwnerPin"/);
});
