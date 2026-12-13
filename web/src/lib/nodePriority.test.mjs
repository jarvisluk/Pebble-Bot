import assert from 'node:assert/strict';
import test from 'node:test';
import {
  PRIORITY_TIERS,
  normalizePriorityTier,
  priorityTierDescKey,
  priorityTierLabelKey,
  resolveActiveTaskCount,
} from './nodePriority.ts';
import { I18N, translate } from './i18n.ts';

test('nodePriority helpers normalize tiers, map canonical i18n keys, and resolve active tasks', () => {
  assert.deepEqual([...PRIORITY_TIERS], ['primary', 'standard', 'on_demand', 'client_only']);
  assert.equal(normalizePriorityTier('primary'), 'primary');
  assert.equal(normalizePriorityTier(' ON_DEMAND '), 'on_demand');
  assert.equal(normalizePriorityTier('client_only'), 'client_only');
  assert.equal(normalizePriorityTier('unknown'), 'standard');
  assert.equal(normalizePriorityTier(''), 'standard');
  assert.equal(normalizePriorityTier(undefined), 'standard');

  for (const tier of PRIORITY_TIERS) {
    const labelKey = priorityTierLabelKey(tier);
    const descKey = priorityTierDescKey(tier);
    assert.notEqual(translate('en', labelKey), labelKey);
    assert.notEqual(translate('zh-CN', labelKey), labelKey);
    assert.notEqual(translate('en', descKey), descKey);
    assert.notEqual(translate('zh-CN', descKey), descKey);
  }

  assert.equal(resolveActiveTaskCount({ activeTaskCount: 3, activeTaskIds: ['a'] }), 3);
  assert.equal(resolveActiveTaskCount({ activeTaskCount: 0, activeTaskIds: ['a', 'b'] }), 2);
  assert.equal(resolveActiveTaskCount({}), 0);
});

test('all 26 Wave 3 canonical mesh/priority/sandbox/routing keys exist in EN and zh-CN without Brain/Hands', () => {
  const keys = [
    'nodePriorityLabel',
    'nodePriorityHint',
    'nodePriorityPrimary',
    'nodePriorityStandard',
    'nodePriorityOnDemand',
    'nodePriorityClientOnly',
    'nodePriorityPrimaryDesc',
    'nodePriorityStandardDesc',
    'nodePriorityOnDemandDesc',
    'nodePriorityClientOnlyDesc',
    'botWorkspaceSandbox',
    'botWorkspaceSandboxHint',
    'botWorkspaceSandboxUnsupported',
    'taskRoutingLabel',
    'taskRoutingAgentHost',
    'taskRoutingTargetDevice',
    'taskRoutingSplitSummary',
    'taskRoutingLocalSamePeer',
    'taskRoutingRemoteSamePeer',
    'taskRoutingSplitGitSync',
    'taskRoutingSplitRemoteShell',
    'taskRoutingSplitRemoteTools',
    'networkMeshTitle',
    'networkMeshPeerId',
    'networkMeshConnectedPeers',
    'networkMeshEventLogSync',
  ];

  for (const key of keys) {
    const enVal = I18N.en[key];
    const zhVal = I18N['zh-CN'][key];
    assert.ok(enVal && enVal.length > 0, `missing EN value for ${key}`);
    assert.ok(zhVal && zhVal.length > 0, `missing zh-CN value for ${key}`);
    assert.equal(/\b(brain|hands)\b/i.test(enVal), false, `EN ${key} must not contain Brain/Hands`);
    assert.equal(/\b(brain|hands)\b/i.test(zhVal), false, `zh-CN ${key} must not contain Brain/Hands`);
  }
});
