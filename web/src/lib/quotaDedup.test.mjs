import assert from 'node:assert/strict';
import test from 'node:test';
import { computeBucketAnalytics } from './quotaAnalytics.ts';
import {
  buildQuotaAccountView,
  mergeQuotaHistoryPoints,
  resolveQuotaAccountIdentity,
} from './quotaDedup.ts';

const stubT = (key, vars) => (vars ? `${key}:${JSON.stringify(vars)}` : key);

function makeLiveQuota(overrides) {
  return {
    harnessId: 'codex',
    label: 'Codex',
    installed: true,
    status: 'ok',
    fetchedAt: '2026-12-31T10:00:00Z',
    groups: [
      {
        id: 'codex',
        name: 'Codex',
        buckets: [
          {
            id: 'codex-5h',
            label: '5-Hour Limit',
            window: '5h',
            windowMinutes: 300,
            remainingPercent: 80,
            resetAt: '2026-12-31T14:00:00Z',
            history: [
              { ts: '2026-12-31T09:30:00Z', remainingPercent: 90 },
              { ts: '2026-12-31T10:00:00Z', remainingPercent: 80 },
            ],
          },
        ],
      },
    ],
    ...overrides,
  };
}

test('agy and codex deduplicate case-insensitively by (harnessId, email/account) across hosts', () => {
  const machines = [
    {
      peerId: 'host-mac',
      name: 'Mac mini',
      resp: {
        fetchedAt: '2026-12-31T10:00:00Z',
        quotas: [
          makeLiveQuota({
            harnessId: 'codex',
            label: 'Codex',
            account: 'Alice@Example.com',
            plan: 'pro',
            fetchedAt: '2026-12-31T09:50:00Z',
            groups: [
              {
                id: 'codex',
                name: 'Codex',
                buckets: [
                  {
                    id: 'codex-5h',
                    label: '5-Hour Limit',
                    window: '5h',
                    windowMinutes: 300,
                    remainingPercent: 75,
                    resetAt: '2026-12-31T14:00:00Z',
                  },
                ],
              },
            ],
          }),
          makeLiveQuota({
            harnessId: 'agy',
            label: 'Antigravity',
            account: 'dev@google.com',
            fetchedAt: '2026-12-31T10:05:00Z',
          }),
        ],
      },
    },
    {
      peerId: 'host-linux',
      name: 'Predator',
      resp: {
        fetchedAt: '2026-12-31T10:10:00Z',
        quotas: [
          makeLiveQuota({
            harnessId: 'codex',
            label: 'Codex',
            account: 'alice@example.com',
            fetchedAt: '2026-12-31T10:10:00Z',
            groups: [
              {
                id: 'codex',
                name: 'Codex',
                buckets: [
                  {
                    id: 'codex-5h',
                    label: '5-Hour Limit',
                    window: '5h',
                    windowMinutes: 300,
                    remainingPercent: 62,
                    resetAt: '2026-12-31T14:00:00Z',
                  },
                ],
              },
            ],
          }),
          makeLiveQuota({
            harnessId: 'agy',
            label: 'Antigravity',
            account: 'DEV@GOOGLE.COM',
            fetchedAt: '2026-12-31T10:01:00Z',
          }),
        ],
      },
    },
  ];

  const view = buildQuotaAccountView(machines, {});
  assert.equal(view.cards.length, 2);

  const agyCard = view.cards.find((c) => c.harnessId === 'agy');
  assert.ok(agyCard);
  assert.equal(agyCard.identityKind, 'email');
  assert.equal(agyCard.devices.length, 2);
  assert.deepEqual(
    agyCard.devices.map((d) => d.peerName),
    ['Mac mini', 'Predator'],
  );

  const codexCard = view.cards.find((c) => c.harnessId === 'codex');
  assert.ok(codexCard);
  assert.equal(codexCard.devices.length, 2);
  // Newer fetchedAt (10:10 from Predator) wins for remainingPercent
  assert.equal(codexCard.quota.groups[0].buckets[0].remainingPercent, 62);
  // Plan backfilled from Mac mini when Predator omitted it
  assert.equal(codexCard.plan, 'pro');
  // Auto-dedupable accounts do not show up in aliasTargets
  assert.equal(view.aliasTargets.length, 0);
});

test('grok deduplicates by (harnessId, team:<id>) across hosts', () => {
  const machines = [
    {
      peerId: 'host-a',
      name: 'Alpha',
      resp: {
        fetchedAt: '2026-12-31T10:00:00Z',
        quotas: [
          {
            harnessId: 'grok',
            label: 'Grok',
            installed: true,
            status: 'ok',
            account: 'team:Team-XYZ',
            fetchedAt: '2026-12-31T09:00:00Z',
            credits: { currency: 'USD', balance: 42.5 },
          },
        ],
      },
    },
    {
      peerId: 'host-b',
      name: 'Beta',
      resp: {
        fetchedAt: '2026-12-31T10:05:00Z',
        quotas: [
          {
            harnessId: 'grok',
            label: 'Grok',
            installed: true,
            status: 'ok',
            account: 'team:team-xyz',
            fetchedAt: '2026-12-31T10:05:00Z',
            credits: { currency: 'USD', balance: 41.2 },
          },
        ],
      },
    },
  ];

  const view = buildQuotaAccountView(machines, {});
  assert.equal(view.cards.length, 1);
  assert.equal(view.cards[0].identityKind, 'team');
  assert.equal(view.cards[0].devices.length, 2);
  assert.equal(view.cards[0].quota.credits?.balance, 41.2);
  assert.equal(view.aliasTargets.length, 0);
});

test('email-less harnesses (claude, dsh) stay split without aliases and merge when given the same alias', () => {
  const machines = [
    {
      peerId: 'host-mac',
      name: 'Mac mini',
      resp: {
        fetchedAt: '2026-12-31T10:00:00Z',
        quotas: [
          makeLiveQuota({
            harnessId: 'claude',
            label: 'Claude Code',
            account: '',
            fetchedAt: '2026-12-31T10:00:00Z',
          }),
          {
            harnessId: 'dsh',
            label: 'DeepSeek',
            installed: true,
            status: 'ok',
            account: '',
            fetchedAt: '2026-12-31T10:00:00Z',
            credits: { currency: 'CNY', balance: 88 },
          },
        ],
      },
    },
    {
      peerId: 'host-linux',
      name: 'Predator',
      resp: {
        fetchedAt: '2026-12-31T10:05:00Z',
        quotas: [
          makeLiveQuota({
            harnessId: 'claude',
            label: 'Claude Code',
            account: '',
            fetchedAt: '2026-12-31T10:05:00Z',
          }),
          {
            harnessId: 'dsh',
            label: 'DeepSeek',
            installed: true,
            status: 'ok',
            account: '',
            fetchedAt: '2026-12-31T10:05:00Z',
            credits: { currency: 'CNY', balance: 85 },
          },
        ],
      },
    },
  ];

  // Without aliases: 4 separate cards, each showing subtle sourceHostName, and 4 aliasTargets
  const unaliased = buildQuotaAccountView(machines, {});
  assert.equal(unaliased.cards.length, 4);
  assert.equal(unaliased.aliasTargets.length, 4);
  for (const card of unaliased.cards) {
    assert.equal(card.identityKind, 'host');
    assert.ok(card.sourceHostName === 'Mac mini' || card.sourceHostName === 'Predator');
    assert.equal(card.devices.length, 1);
  }

  // With identical aliases (case-insensitive) for claude and dsh: merged into 2 cards
  const aliased = buildQuotaAccountView(machines, {
    'host-mac:claude': 'Work Max',
    'host-linux:claude': 'work max',
    'host-mac:dsh': 'Main DeepSeek',
    'host-linux:dsh': 'Main DeepSeek',
  });
  assert.equal(aliased.cards.length, 2);
  // Alias targets remain editable even after alias is configured
  assert.equal(aliased.aliasTargets.length, 4);
  const claudeCard = aliased.cards.find((c) => c.harnessId === 'claude');
  assert.ok(claudeCard);
  assert.equal(claudeCard.identityKind, 'alias');
  assert.equal(claudeCard.accountDisplay.toLowerCase(), 'work max');
  assert.equal(claudeCard.sourceHostName, undefined);
  assert.equal(claudeCard.devices.length, 2);

  const dshCard = aliased.cards.find((c) => c.harnessId === 'dsh');
  assert.ok(dshCard);
  assert.equal(dshCard.identityKind, 'alias');
  assert.equal(dshCard.devices.length, 2);
  assert.equal(dshCard.quota.credits?.balance, 85);
});

test('non-synthetic live snapshot beats newer syntheticReset snapshot', () => {
  const machines = [
    {
      peerId: 'host-active',
      name: 'Mac mini',
      resp: {
        fetchedAt: '2026-12-31T09:55:00Z',
        quotas: [
          makeLiveQuota({
            harnessId: 'claude',
            label: 'Claude Code',
            fetchedAt: '2026-12-31T09:55:00Z',
            groups: [
              {
                id: 'claude',
                name: 'Claude',
                buckets: [
                  {
                    id: 'five_hour',
                    label: '5-Hour Limit',
                    window: '5h',
                    windowMinutes: 300,
                    remainingPercent: 54,
                    resetAt: '2026-12-31T13:00:00Z',
                    syntheticReset: false,
                    history: [
                      { ts: '2026-12-31T08:30:00Z', remainingPercent: 92 },
                      { ts: '2026-12-31T09:15:00Z', remainingPercent: 70 },
                      { ts: '2026-12-31T09:55:00Z', remainingPercent: 54 },
                    ],
                  },
                ],
              },
            ],
          }),
        ],
      },
    },
    {
      peerId: 'host-idle',
      name: 'Predator',
      resp: {
        fetchedAt: '2026-12-31T10:05:00Z',
        quotas: [
          makeLiveQuota({
            harnessId: 'claude',
            label: 'Claude Code',
            fetchedAt: '2026-12-31T10:05:00Z',
            groups: [
              {
                id: 'claude',
                name: 'Claude',
                buckets: [
                  {
                    id: 'five_hour',
                    label: '5-Hour Limit',
                    window: '5h',
                    windowMinutes: 300,
                    remainingPercent: 100,
                    resetAt: '',
                    syntheticReset: true,
                    history: [],
                  },
                ],
              },
            ],
          }),
        ],
      },
    },
  ];

  const aliases = {
    'host-active:claude': 'Personal',
    'host-idle:claude': 'Personal',
  };
  const view = buildQuotaAccountView(machines, aliases);
  assert.equal(view.cards.length, 1);
  const bucket = view.cards[0].quota.groups[0].buckets[0];
  assert.equal(bucket.remainingPercent, 54);
  assert.equal(bucket.syntheticReset, false);
  assert.equal(bucket.history.length, 3);
});

test('multi-host history merges chronologically without newly-woken host diluting burn chart', () => {
  const cycleStartMs = Date.parse('2026-12-31T08:00:00Z');
  const resetAt = new Date(cycleStartMs + 300 * 60000).toISOString();
  const nowMs = Date.parse('2026-12-31T10:30:00Z');

  const machines = [
    {
      peerId: 'host-active',
      name: 'Mac mini',
      resp: {
        fetchedAt: '2026-12-31T10:15:00Z',
        quotas: [
          makeLiveQuota({
            harnessId: 'codex',
            label: 'Codex',
            account: 'team@example.com',
            fetchedAt: '2026-12-31T10:15:00Z',
            groups: [
              {
                id: 'codex',
                name: 'Codex',
                buckets: [
                  {
                    id: 'codex-5h',
                    label: '5-Hour Limit',
                    window: '5h',
                    windowMinutes: 300,
                    remainingPercent: 68,
                    resetAt,
                    history: [
                      // Previous cycle stale point should still be stripped by cycle sanitization
                      { ts: '2026-12-31T07:50:00Z', remainingPercent: 12 },
                      { ts: '2026-12-31T08:30:00Z', remainingPercent: 94 },
                      { ts: '2026-12-31T09:15:00Z', remainingPercent: 80 },
                      { ts: '2026-12-31T10:15:00Z', remainingPercent: 68 },
                    ],
                  },
                ],
              },
            ],
          }),
        ],
      },
    },
    {
      peerId: 'host-woken',
      name: 'Laptop',
      resp: {
        // Just woke up with fresher fetchedAt but only 1 point in its own local history
        fetchedAt: '2026-12-31T10:30:00Z',
        quotas: [
          makeLiveQuota({
            harnessId: 'codex',
            label: 'Codex',
            account: 'team@example.com',
            fetchedAt: '2026-12-31T10:30:00Z',
            groups: [
              {
                id: 'codex',
                name: 'Codex',
                buckets: [
                  {
                    id: 'codex-5h',
                    label: '5-Hour Limit',
                    window: '5h',
                    windowMinutes: 300,
                    remainingPercent: 62,
                    resetAt,
                    history: [
                      { ts: '2026-12-31T10:30:00Z', remainingPercent: 62 },
                    ],
                  },
                ],
              },
            ],
          }),
        ],
      },
    },
  ];

  const view = buildQuotaAccountView(machines, {});
  assert.equal(view.cards.length, 1);
  const mergedBucket = view.cards[0].quota.groups[0].buckets[0];
  assert.equal(mergedBucket.remainingPercent, 62);
  assert.deepEqual(
    mergedBucket.history.map((p) => p.remainingPercent),
    [12, 94, 80, 68, 62],
  );

  const analytics = computeBucketAnalytics(mergedBucket, 'codex', undefined, 'Codex', stubT, nowMs);
  assert.ok(analytics);
  // Pre-cycle 12% point was cleanly stripped; all 3 intermediate + final points preserved!
  assert.deepEqual(
    analytics.points.map((p) => p.y),
    [100, 94, 80, 68, 62],
  );
});

test('mergeQuotaHistoryPoints deduplicates identical timestamps monotonically', () => {
  const merged = mergeQuotaHistoryPoints([
    [
      { ts: '2026-12-31T10:00:00Z', remainingPercent: 80 },
      { ts: '2026-12-31T10:10:00Z', remainingPercent: 72 },
    ],
    [
      { ts: '2026-12-31T10:00:00Z', remainingPercent: 78 },
      { ts: '2026-12-31T10:05:00Z', remainingPercent: 75 },
    ],
  ]);
  assert.deepEqual(merged, [
    { ts: '2026-12-31T10:00:00Z', remainingPercent: 78 },
    { ts: '2026-12-31T10:05:00Z', remainingPercent: 75 },
    { ts: '2026-12-31T10:10:00Z', remainingPercent: 72 },
  ]);
});

test('exceptions split cleanly between in-card partial issues and bottom collapsed issues', () => {
  const machines = [
    {
      peerId: 'host-mac',
      name: 'Mac mini',
      resp: {
        fetchedAt: '2026-12-31T10:00:00Z',
        quotas: [
          makeLiveQuota({
            harnessId: 'codex',
            label: 'Codex',
            account: 'alice@example.com',
          }),
          {
            harnessId: 'agy',
            label: 'Antigravity',
            installed: true,
            status: 'needs_login',
            account: '',
          },
        ],
      },
    },
    {
      peerId: 'host-linux',
      name: 'Predator',
      resp: {
        fetchedAt: '2026-12-31T10:02:00Z',
        quotas: [
          {
            harnessId: 'codex',
            label: 'Codex',
            installed: true,
            status: 'needs_login',
            account: 'ALICE@example.com',
          },
        ],
      },
    },
    {
      peerId: 'host-offline',
      name: 'Studio',
      error: 'request timeout',
    },
  ];

  const view = buildQuotaAccountView(machines, {});
  assert.equal(view.cards.length, 1);
  // Predator's codex needs_login matched alice@example.com -> attached as partial issue inside the healthy card
  assert.equal(view.cards[0].partialIssues.length, 1);
  assert.equal(view.cards[0].partialIssues[0].peerName, 'Predator');
  assert.equal(view.cards[0].partialIssues[0].status, 'needs_login');

  // Unattached agy needs_login on Mac mini + Studio node_error -> bottomIssues
  assert.equal(view.bottomIssues.length, 2);
  assert.equal(view.bottomIssuesSummary.uniqueDeviceCount, 2);
  assert.equal(view.bottomIssuesSummary.allNeedsLogin, false);
  assert.deepEqual(
    view.bottomIssues.map((i) => ({ peer: i.peerName, status: i.status, harness: i.harnessId })),
    [
      { peer: 'Mac mini', status: 'needs_login', harness: 'agy' },
      { peer: 'Studio', status: 'node_error', harness: '' },
    ],
  );
});

test('bottomIssuesSummary marks allNeedsLogin when all bottom issues require sign-in', () => {
  const machines = [
    {
      peerId: 'host-a',
      name: 'Mac mini',
      resp: {
        fetchedAt: '2026-12-31T10:00:00Z',
        quotas: [
          { harnessId: 'agy', label: 'Antigravity', installed: true, status: 'needs_login' },
          { harnessId: 'codex', label: 'Codex', installed: true, status: 'needs_login' },
        ],
      },
    },
    {
      peerId: 'host-b',
      name: 'Predator',
      resp: {
        fetchedAt: '2026-12-31T10:00:00Z',
        quotas: [
          { harnessId: 'agy', label: 'Antigravity', installed: true, status: 'needs_login' },
        ],
      },
    },
  ];
  const view = buildQuotaAccountView(machines, {});
  assert.equal(view.cards.length, 0);
  assert.equal(view.bottomIssues.length, 3);
  assert.equal(view.bottomIssuesSummary.uniqueDeviceCount, 2);
  assert.equal(view.bottomIssuesSummary.allNeedsLogin, true);
  assert.equal(view.allLoadedEmpty, false);
});

test('resolveQuotaAccountIdentity handles non-email agy/codex account labels, secret guards, and email fallback', () => {
  const codexOrg = resolveQuotaAccountIdentity('codex', 'p1', 'Host 1', 'Workspace-42', {});
  assert.equal(codexOrg.key, 'codex:acct:workspace-42');
  assert.equal(codexOrg.identityKind, 'email');

  const secretKey = resolveQuotaAccountIdentity('codex', 'p1', 'Host 1', 'sk-proj-secret123', {});
  assert.equal(secretKey.key, 'codex:host:p1');
  assert.equal(secretKey.identityKind, 'host');
  assert.equal(secretKey.accountDisplay, '');

  const claudeHost = resolveQuotaAccountIdentity('claude', 'p1', 'Host 1', '', {});
  assert.equal(claudeHost.key, 'claude:host:p1');
  assert.equal(claudeHost.identityKind, 'host');
  assert.equal(claudeHost.sourceHostName, 'Host 1');
});

test('per-bucket syntheticReset fallback selects real bucket from another host when both hosts have partial synthetic resets', () => {
  const machines = [
    {
      peerId: 'host-a',
      name: 'Mac mini',
      resp: {
        fetchedAt: '2026-12-31T10:10:00Z',
        quotas: [
          makeLiveQuota({
            harnessId: 'claude',
            label: 'Claude Code',
            fetchedAt: '2026-12-31T10:10:00Z',
            groups: [
              {
                id: 'claude',
                name: 'Claude',
                buckets: [
                  { id: 'five_hour', label: '5-Hour Limit', window: '5h', windowMinutes: 300, remainingPercent: 100, syntheticReset: true, history: [] },
                  { id: 'seven_day', label: '7-Day Limit', window: 'weekly', windowMinutes: 10080, remainingPercent: 48, syntheticReset: false, history: [{ ts: '2026-12-31T10:10:00Z', remainingPercent: 48 }] },
                ],
              },
            ],
          }),
        ],
      },
    },
    {
      peerId: 'host-b',
      name: 'Predator',
      resp: {
        fetchedAt: '2026-12-31T10:05:00Z',
        quotas: [
          makeLiveQuota({
            harnessId: 'claude',
            label: 'Claude Code',
            fetchedAt: '2026-12-31T10:05:00Z',
            groups: [
              {
                id: 'claude',
                name: 'Claude',
                buckets: [
                  { id: 'five_hour', label: '5-Hour Limit', window: '5h', windowMinutes: 300, remainingPercent: 72, syntheticReset: false, history: [{ ts: '2026-12-31T10:05:00Z', remainingPercent: 72 }] },
                  { id: 'seven_day', label: '7-Day Limit', window: 'weekly', windowMinutes: 10080, remainingPercent: 100, syntheticReset: true, history: [] },
                ],
              },
            ],
          }),
        ],
      },
    },
  ];
  const view = buildQuotaAccountView(machines, { 'host-a:claude': 'Shared', 'host-b:claude': 'Shared' });
  assert.equal(view.cards.length, 1);
  const buckets = view.cards[0].quota.groups[0].buckets;
  assert.equal(buckets[0].remainingPercent, 72);
  assert.equal(buckets[0].syntheticReset, false);
  assert.equal(buckets[1].remainingPercent, 48);
  assert.equal(buckets[1].syntheticReset, false);
});

test('machine with node error is not treated as pending', () => {
  const view = buildQuotaAccountView([{ peerId: 'host-err', name: 'Studio', error: 'offline' }], {});
  assert.equal(view.hasPendingMachines, false);
  assert.equal(view.allLoadedEmpty, false);
  assert.equal(view.bottomIssues.length, 1);
});

test('claude with email auto-deduplicates across hosts, host: alias prefix matches, and multi-host group union preserves all groups', () => {
  const machines = [
    {
      peerId: 'host:mac-mini',
      name: 'Mac mini',
      resp: {
        fetchedAt: '2027-01-02T10:00:00Z',
        quotas: [
          makeLiveQuota({
            harnessId: 'claude',
            label: 'Claude Code',
            account: 'Alice@Example.COM',
            fetchedAt: '2027-01-02T10:00:00Z',
          }),
          makeLiveQuota({
            harnessId: 'agy',
            label: 'Antigravity CLI',
            account: 'shared@gmail.com',
            fetchedAt: '2027-01-02T10:00:00Z',
            groups: [
              { id: 'gemini', name: 'Gemini Models', buckets: [{ id: 'g-5h', label: '5h', remainingPercent: 90 }] },
              { id: '3p', name: 'Claude and GPT models', buckets: [{ id: '3p-5h', label: '5h', remainingPercent: 85 }] },
            ],
          }),
          {
            harnessId: 'dsh',
            label: 'DeepSeek',
            installed: true,
            status: 'ok',
            fetchedAt: '2027-01-02T10:00:00Z',
            credits: { currency: 'CNY', balance: 50 },
          },
        ],
      },
    },
    {
      peerId: 'mbp',
      name: 'MacBook Pro',
      resp: {
        fetchedAt: '2027-01-02T10:05:00Z',
        quotas: [
          makeLiveQuota({
            harnessId: 'claude',
            label: 'Claude Code',
            account: 'alice@example.com',
            fetchedAt: '2027-01-02T10:05:00Z',
          }),
          makeLiveQuota({
            harnessId: 'agy',
            label: 'Antigravity CLI',
            account: 'shared@gmail.com',
            fetchedAt: '2027-01-02T10:05:00Z',
            groups: [
              { id: 'gemini', name: 'Gemini Models', buckets: [{ id: 'g-5h', label: '5h', remainingPercent: 88 }] },
            ],
          }),
          {
            harnessId: 'dsh',
            label: 'DeepSeek',
            installed: true,
            status: 'ok',
            fetchedAt: '2027-01-02T10:05:00Z',
            credits: { currency: 'CNY', balance: 48 },
          },
        ],
      },
    },
  ];

  // Alias with bare key matches peerId carrying "host:" prefix and vice versa.
  const view = buildQuotaAccountView(machines, {
    'mac-mini:dsh': 'Org DeepSeek',
    'host:mbp:dsh': 'org deepseek',
  });
  assert.equal(view.cards.length, 3);

  const claudeCard = view.cards.find((c) => c.harnessId === 'claude');
  assert.ok(claudeCard);
  assert.equal(claudeCard.identityKind, 'email');
  assert.equal(claudeCard.devices.length, 2);

  const agyCard = view.cards.find((c) => c.harnessId === 'agy');
  assert.ok(agyCard);
  assert.equal(agyCard.devices.length, 2);
  assert.equal(agyCard.quota.groups?.length, 2);
  assert.equal(agyCard.quota.groups?.[0].buckets[0].remainingPercent, 88);
  assert.equal(agyCard.quota.groups?.[1].buckets[0].remainingPercent, 85);

  const dshCard = view.cards.find((c) => c.harnessId === 'dsh');
  assert.ok(dshCard);
  assert.equal(dshCard.devices.length, 2);

  // Google AIza API key must never be treated as an account identifier.
  const aizaIdentity = resolveQuotaAccountIdentity('agy', 'p1', 'Host 1', 'AIzaSyTestSecretKey', {});
  assert.equal(aizaIdentity.identityKind, 'host');
  assert.equal(aizaIdentity.accountDisplay, '');
});
