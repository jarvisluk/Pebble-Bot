import assert from 'node:assert/strict';
import test from 'node:test';
import { APIError } from './api.ts';
import { updatePeerGates } from './apiMesh.ts';
import {
  ALL_DEVICE_PERMISSIONS,
  canEditPeerGates,
  countOnlineExecutableHosts,
  effectivePeerPermissions,
  formatDeviceGateError,
  isPeerExecutableHost,
  normalizeDeviceMaxPermMode,
  resolvePeerRoleTier,
  toggleDevicePermission,
  wouldLeaveNoExecutableHost,
} from './deviceGates.ts';
import {
  formatPermissionClampBadgeText,
  formatPermissionClampBannerText,
  formatPermissionClampDetailText,
  resolveTaskPermissionClamp,
} from './permissionClamp.ts';
import { translate } from './i18n.ts';

const tEn = (k, vars) => translate('en', k, vars);
const tZh = (k, vars) => translate('zh-CN', k, vars);

test('effectivePeerPermissions defaults undefined to all 4 capabilities and preserves explicit empty list', () => {
  assert.deepEqual(effectivePeerPermissions({}), [...ALL_DEVICE_PERMISSIONS]);
  assert.deepEqual(effectivePeerPermissions({ permissions: undefined }), [...ALL_DEVICE_PERMISSIONS]);
  assert.deepEqual(effectivePeerPermissions({ permissions: [] }), []);
  assert.deepEqual(effectivePeerPermissions({ permissions: ['AGENT', 'files', 'agent'] }), ['agent', 'files']);
});

test('toggleDevicePermission maintains canonical order and allows disabling all', () => {
  const afterDisableAgent = toggleDevicePermission(ALL_DEVICE_PERMISSIONS, 'agent', false);
  assert.deepEqual(afterDisableAgent, ['exec', 'files', 'desktop']);
  const afterReEnable = toggleDevicePermission(afterDisableAgent, 'agent', true);
  assert.deepEqual(afterReEnable, ['agent', 'exec', 'files', 'desktop']);
  assert.deepEqual(toggleDevicePermission(['agent'], 'agent', false), []);
});

test('normalizeDeviceMaxPermMode and resolvePeerRoleTier normalize backend values', () => {
  assert.equal(normalizeDeviceMaxPermMode(''), '');
  assert.equal(normalizeDeviceMaxPermMode('auto'), '');
  assert.equal(normalizeDeviceMaxPermMode('ASK'), 'ask');
  assert.equal(normalizeDeviceMaxPermMode('plan'), 'plan');
  assert.equal(normalizeDeviceMaxPermMode('bogus'), '');

  assert.equal(resolvePeerRoleTier({ priorityTier: 'primary', scheduleMode: 'auto' }), 'primary');
  assert.equal(resolvePeerRoleTier({ scheduleMode: 'client_only' }), 'client_only');
  assert.equal(resolvePeerRoleTier({ scheduleMode: 'on_demand' }), 'on_demand');
  assert.equal(resolvePeerRoleTier({ scheduleMode: 'auto' }), 'standard');
});

test('wouldLeaveNoExecutableHost warns only when removing the last online executable host', () => {
  const hostA = { id: 'a', online: true, scheduleMode: 'auto', priorityTier: 'primary' };
  const hostB = { id: 'b', online: true, scheduleMode: 'auto', priorityTier: 'standard' };
  const clientPeer = { id: 'c', online: true, scheduleMode: 'client_only', priorityTier: 'client_only' };
  const noAgentHost = { id: 'd', online: true, scheduleMode: 'auto', priorityTier: 'standard', permissions: ['files'] };

  assert.equal(isPeerExecutableHost(hostA), true);
  assert.equal(isPeerExecutableHost(clientPeer), false);
  assert.equal(isPeerExecutableHost(noAgentHost), false);
  assert.equal(countOnlineExecutableHosts([hostA, hostB, clientPeer, noAgentHost]), 2);

  // With 2 online hosts, switching one to client_only or disabling agent does NOT leave 0
  assert.equal(wouldLeaveNoExecutableHost(hostA, { priorityTier: 'client_only' }, 2), false);
  assert.equal(wouldLeaveNoExecutableHost(hostA, { permissions: ['exec', 'files'] }, 2), false);

  // With 1 online host, switching to client_only or disabling agent DOES warn
  assert.equal(wouldLeaveNoExecutableHost(hostA, { priorityTier: 'client_only' }, 1), true);
  assert.equal(wouldLeaveNoExecutableHost(hostA, { permissions: ['exec', 'files'] }, 1), true);
  // Disabling desktop only or setting maxPermissionMode=ask keeps it executable
  assert.equal(wouldLeaveNoExecutableHost(hostA, { permissions: ['agent', 'exec', 'files'] }, 1), false);
  assert.equal(wouldLeaveNoExecutableHost(hostA, { priorityTier: 'on_demand' }, 1), false);
  // Restoring client_only back to standard never warns
  assert.equal(wouldLeaveNoExecutableHost(clientPeer, { priorityTier: 'standard' }, 0), false);
});

test('canEditPeerGates allows editing self or online peers including client_only', () => {
  assert.equal(canEditPeerGates({ isSelf: true, online: false }), true);
  assert.equal(canEditPeerGates({ isSelf: false, online: true }), true);
  assert.equal(canEditPeerGates({ isSelf: false, online: false }), false);
  assert.equal(canEditPeerGates(null), false);
});

test('formatDeviceGateError maps 403 admin gate and 400 unsupported thin node codes', () => {
  const err403 = new APIError('forbidden', 403, 'device_gate_admin_required');
  assert.equal(formatDeviceGateError(err403, tEn), tEn('deviceGatesAdminOnlyHint'));

  const errProxy = new APIError('forbidden', 403, 'peer_proxy_forbidden');
  assert.equal(formatDeviceGateError(errProxy, tZh), tZh('deviceGatesAdminOnlyHint'));

  const errUnsupported = new APIError('unsupported', 400, 'unsupported_remote_gate_update');
  assert.equal(formatDeviceGateError(errUnsupported, tEn), tEn('deviceGateUnsupportedNode'));

  const errOther = new Error('network timeout');
  assert.equal(formatDeviceGateError(errOther, tEn), 'network timeout');
});

test('permission clamp extraction and localized formatting cover device ceiling and parent ceiling', () => {
  const deviceClamp = resolveTaskPermissionClamp(
    {
      permissionClamp: {
        requestedMode: 'auto',
        effectiveMode: 'ask',
        ceilingMode: 'ask',
        deviceId: 'mac-mini',
        deviceName: 'Mac mini',
        reason: 'device_max_permission_mode',
      },
    },
    [],
  );
  assert.ok(deviceClamp);
  assert.equal(
    formatPermissionClampBannerText(deviceClamp, tEn),
    'Permissions capped on Mac mini: Full access → Supervised',
  );
  assert.equal(
    formatPermissionClampDetailText(deviceClamp, tEn),
    'Supervised (capped from Full access by Mac mini)',
  );
  assert.equal(formatPermissionClampBadgeText(deviceClamp, tEn), 'Capped: Supervised');
  assert.match(formatPermissionClampBannerText(deviceClamp, tZh), /Mac mini/);

  const eventFallbackClamp = resolveTaskPermissionClamp(
    {},
    [
      {
        seq: 5,
        taskId: 't1',
        botId: 'b1',
        eventType: 'permission_clamped',
        payload: {
          requestedMode: 'auto',
          effectiveMode: 'plan',
          reason: 'parent_task_ceiling',
        },
        createdAt: '2026-12-29T10:00:00Z',
      },
    ],
  );
  assert.ok(eventFallbackClamp);
  assert.equal(
    formatPermissionClampBannerText(eventFallbackClamp, tEn),
    'Permissions capped by parent task: Full access → Plan',
  );
});

test('updatePeerGates routes self host, remote mesh host, and legacy thin node to canonical endpoints', async (t) => {
  const calls = [];
  const origFetch = globalThis.fetch;
  t.after(() => {
    globalThis.fetch = origFetch;
  });
  globalThis.fetch = async (url, init) => {
    calls.push({
      url: String(url),
      method: init?.method || 'GET',
      body: init?.body ? JSON.parse(String(init.body)) : undefined,
    });
    return new Response(JSON.stringify({ ok: true }), {
      status: 200,
      headers: { 'Content-Type': 'application/json' },
    });
  };

  await updatePeerGates(
    { id: 'host-self', isSelf: true, sourceKind: 'host' },
    { maxPermissionMode: 'ask', permissions: ['agent', 'files'], allowPeerView: true },
  );
  await updatePeerGates(
    { id: 'mac-mini', isSelf: false, sourceKind: 'host' },
    { priorityTier: 'standard', allowPeerControl: false, allowPeerIntranet: true },
  );
  await updatePeerGates(
    { id: 'thin/node-1', isSelf: false, sourceKind: 'node' },
    { priorityTier: 'on_demand', maxPermissionMode: 'plan', permissions: ['agent'], allowPeerView: true },
  );

  assert.deepEqual(calls, [
    {
      url: '/api/cluster/hosts/local',
      method: 'PATCH',
      body: { maxPermissionMode: 'ask', permissions: ['agent', 'files'], allowPeerView: true },
    },
    {
      url: '/api/cluster/hosts/mac-mini',
      method: 'PATCH',
      body: { priorityTier: 'standard', allowPeerControl: false, allowPeerIntranet: true },
    },
    {
      url: '/api/nodes/thin%2Fnode-1',
      method: 'PATCH',
      body: { priorityTier: 'on_demand', maxPermissionMode: 'plan', permissions: ['agent'] },
    },
  ]);
});
