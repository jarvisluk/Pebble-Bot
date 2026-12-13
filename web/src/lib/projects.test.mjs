import assert from 'node:assert/strict';
import test from 'node:test';
import { APIError } from './api.ts';
import { translate } from './i18n.ts';
import {
  KNOWN_PROJECT_ERROR_CODES,
  collectProjectRefs,
  countProjectBranches,
  countProjectTags,
  deriveProjectOverallStatus,
  effectiveAutoFastForward,
  effectiveRelayMode,
  formatDeltaLabel,
  formatProjectError,
  isValidProjectId,
  latestProjectSyncTime,
  projectStatusTone,
  slugifyProjectId,
  summarizeProjectSyncResponse,
} from './projects.ts';

const tEn = (k, vars) => translate('en', k, vars);

test('isValidProjectId and slugifyProjectId enforce canonical Go slug rules', () => {
  assert.equal(isValidProjectId('pebble-app'), true);
  assert.equal(isValidProjectId('Repo_2.1'), true);
  assert.equal(isValidProjectId('a'), true);

  for (const bad of ['', ' ', '-lead', '.dot', 'a..b', 'repo.git', 'repo.GIT', 'foo.lock', 'a/b', 'a b', 'a'.repeat(65)]) {
    assert.equal(isValidProjectId(bad), false, `expected invalid project id: ${JSON.stringify(bad)}`);
  }

  assert.equal(slugifyProjectId('Pebble App'), 'pebble-app');
  assert.equal(slugifyProjectId('My Repo.git'), 'my-repo');
  assert.equal(slugifyProjectId('  --Hello___World!!  '), 'hello-world');
  assert.equal(slugifyProjectId('...'), '');
});

test('formatProjectError maps every known backend error code to localized i18n copy', () => {
  for (const code of KNOWN_PROJECT_ERROR_CODES) {
    const err = new APIError('raw fallback', 400, code);
    const msg = formatProjectError(err, tEn);
    assert.notEqual(msg, `projectErr_${code}`, `missing i18n key for ${code}`);
    assert.notEqual(msg, 'raw fallback');
  }

  const unknownCode = new APIError('custom backend detail', 500, 'brand_new_code');
  assert.equal(formatProjectError(unknownCode, tEn), 'custom backend detail');

  assert.equal(formatProjectError(new Error(''), tEn), tEn('projectErrGeneric'));
});

test('deriveProjectOverallStatus prioritizes error > diverged > ahead > behind > offline > synced', () => {
  const base = {
    config: { id: 'p1' },
    mounts: [{ nodeId: 'n1', online: true, path: '/a' }],
    mirror: {
      projectId: 'p1',
      exists: true,
      nodes: [],
      comparisons: [],
    },
  };

  assert.equal(deriveProjectOverallStatus(base), 'synced');
  assert.equal(
    deriveProjectOverallStatus({
      ...base,
      mounts: [{ nodeId: 'n1', online: false, path: '/a' }],
    }),
    'offline'
  );
  assert.equal(
    deriveProjectOverallStatus({
      ...base,
      mirror: {
        ...base.mirror,
        comparisons: [
          {
            branch: 'main',
            baselineRef: 'refs/upstream/heads/main',
            baselineName: 'upstream',
            baselineSha: '111',
            diverged: false,
            nodes: [{ nodeId: 'n1', fullRef: 'refs/nodes/n1/heads/main', sha: '222', shortSha: '222', ahead: 0, behind: 2, status: 'behind' }],
          },
        ],
      },
    }),
    'behind'
  );
  assert.equal(
    deriveProjectOverallStatus({
      ...base,
      mirror: {
        ...base.mirror,
        comparisons: [
          {
            branch: 'main',
            baselineRef: 'refs/upstream/heads/main',
            baselineName: 'upstream',
            baselineSha: '111',
            diverged: true,
            nodes: [{ nodeId: 'n1', fullRef: 'refs/nodes/n1/heads/main', sha: '222', shortSha: '222', ahead: 1, behind: 2, status: 'diverged' }],
          },
        ],
      },
    }),
    'diverged'
  );
  assert.equal(
    deriveProjectOverallStatus({
      ...base,
      mounts: [{ nodeId: 'n1', online: true, path: '/a', lastError: 'auth failed' }],
    }),
    'error'
  );
});

test('collectProjectRefs, counts, timestamps, delta, and sync outcome helpers work accurately', () => {
  const mirror = {
    projectId: 'p1',
    exists: true,
    updatedAt: '2026-12-03T01:00:00Z',
    upstream: {
      url: 'https://github.com/org/repo.git',
      branches: [{ name: 'main', fullRef: 'refs/upstream/heads/main', sha: 'aaaa1111', shortSha: 'aaaa111' }],
      tags: [{ name: 'v1.0.0', fullRef: 'refs/upstream/tags/v1.0.0', sha: 'aaaa1111', shortSha: 'aaaa111' }],
      updatedAt: '2026-12-03T02:00:00Z',
    },
    nodes: [
      {
        nodeId: 'mac',
        branches: [
          { name: 'main', fullRef: 'refs/nodes/mac/heads/main', sha: 'bbbb2222', shortSha: 'bbbb222' },
          { name: 'feat/x', fullRef: 'refs/nodes/mac/heads/feat/x', sha: 'cccc3333', shortSha: 'cccc333' },
        ],
        tags: [{ name: 'v1.0.0', fullRef: 'refs/nodes/mac/tags/v1.0.0', sha: 'aaaa1111', shortSha: 'aaaa111' }],
        wipRefs: [{ name: 'feat/x', fullRef: 'refs/nodes/mac/wip/feat/x', sha: 'dddd4444', shortSha: 'dddd444' }],
      },
    ],
  };

  assert.equal(countProjectBranches(mirror), 2);
  assert.equal(countProjectTags(mirror), 1);

  const refs = collectProjectRefs(mirror);
  assert.deepEqual(
    refs.map((r) => [r.group, r.label, r.fullRef]),
    [
      ['upstream', 'upstream/main', 'refs/upstream/heads/main'],
      ['node', 'mac/main', 'refs/nodes/mac/heads/main'],
      ['node', 'mac/feat/x', 'refs/nodes/mac/heads/feat/x'],
      ['wip', 'mac/wip/feat/x', 'refs/nodes/mac/wip/feat/x'],
    ]
  );

  assert.equal(
    latestProjectSyncTime({
      config: { id: 'p1' },
      mounts: [{ nodeId: 'mac', online: true, path: '/repo', lastSyncAt: '2026-12-03T10:00:00+08:00' }],
      mirror: { ...mirror, updatedAt: '2026-12-03T03:00:00Z' },
    }),
    '2026-12-03T03:00:00Z'
  );

  assert.equal(formatDeltaLabel(2, 3, tEn), '+2 / -3');
  assert.equal(formatDeltaLabel(2, 0, tEn), '+2');
  assert.equal(formatDeltaLabel(0, 4, tEn), '-4');
  assert.equal(formatDeltaLabel(0, 0, tEn), '0');

  assert.equal(effectiveRelayMode('external'), 'external');
  assert.equal(effectiveRelayMode(''), 'hub_mirror');
  assert.equal(effectiveAutoFastForward('clean_current'), 'clean_current');
  assert.equal(effectiveAutoFastForward('non_current'), 'non_current');
  assert.equal(effectiveAutoFastForward('off'), 'off');
  assert.equal(effectiveAutoFastForward(''), 'clean_current');
  assert.equal(effectiveAutoFastForward('unknown'), 'clean_current');

  assert.equal(projectStatusTone('synced'), 'ok');
  assert.equal(projectStatusTone('ahead'), 'warn');
  assert.equal(projectStatusTone('diverged'), 'bad');
  assert.equal(projectStatusTone('offline'), 'neutral');

  assert.deepEqual(
    summarizeProjectSyncResponse({
      projectId: 'p1',
      nodes: [
        { nodeId: 'n1', ok: true, push: { pushed: false, deferred: true, busyOp: 'rebase' } },
        { nodeId: 'n2', ok: false, error: 'offline' },
      ],
    }),
    { failedCount: 1, deferredBusyOp: 'rebase', totalNodes: 2 }
  );
});
