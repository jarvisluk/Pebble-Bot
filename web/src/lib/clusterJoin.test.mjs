import assert from 'node:assert/strict';
import test from 'node:test';
import {
  buildJoinResolutionsPayload,
  initJoinResolutions,
  projectResolutionKey,
  resolveRemoteHostLabel,
  summarizeJoinPlan,
} from './clusterJoin.ts';

const samplePlan = {
  localHostId: 'macbook-pro',
  remoteHostId: 'studio-mac',
  generatedAt: '2026-12-12T10:00:00Z',
  bots: [
    { botId: 'writer', classification: 'add_from_remote', remoteName: 'Writer' },
    { botId: 'local-only', classification: 'keep_local_only', localName: 'Local' },
    { botId: 'ops', classification: 'identical', localName: 'Ops', remoteName: 'Ops' },
    {
      botId: 'coder',
      classification: 'collision',
      localName: 'Coder Local',
      remoteName: 'Coder Studio',
      suggestedRenameId: 'coder-macbook-pro',
      defaultStrategy: 'merge',
      strategyOptions: ['keep_remote', 'rename_local', 'merge'],
      diffFields: ['name', 'allowedProjects'],
    },
  ],
  projects: [
    { projectId: 'docs', classification: 'update_from_remote', remoteName: 'Docs' },
    {
      projectId: 'pebble',
      localProjectId: 'pebble',
      remoteProjectId: 'pebble',
      classification: 'id_collision_different_repo',
      suggestedRenameId: 'pebble-local',
      defaultStrategy: 'keep_local',
      strategyOptions: ['keep_local', 'rename_local', 'rename_remote', 'skip'],
    },
    {
      projectId: 'core-remote',
      localProjectId: 'core-local',
      remoteProjectId: 'core-remote',
      classification: 'same_repo_different_id',
      defaultStrategy: 'unify_remote_id',
      strategyOptions: ['unify_remote_id', 'unify_local_id', 'skip'],
    },
  ],
  summary: {
    botsAddFromRemote: 1,
    botsKeepLocalOnly: 1,
    botsIdentical: 1,
    botsCollision: 1,
    projectsAddFromRemote: 0,
    projectsKeepLocalOnly: 0,
    projectsIdentical: 0,
    projectsUpdateFromRemote: 1,
    projectsIdCollisionDifferentRepo: 1,
    projectsSameRepoDifferentId: 1,
    requiresResolution: true,
  },
};

test('initJoinResolutions and buildJoinResolutionsPayload map bot and project collisions accurately', () => {
  const init = initJoinResolutions(samplePlan);
  assert.deepEqual(init.botResolutions, {
    coder: { strategy: 'merge', newId: 'coder-macbook-pro' },
  });
  assert.deepEqual(init.projectResolutions, {
    pebble: { strategy: 'keep_local', newId: 'pebble-local' },
    'core-remote': { strategy: 'unify_remote_id', newId: '' },
  });

  // Only include newId when strategy requires rename_local / rename_remote.
  const payloadDefault = buildJoinResolutionsPayload(
    samplePlan,
    init.botResolutions,
    init.projectResolutions
  );
  assert.deepEqual(payloadDefault, {
    botResolutions: {
      coder: { strategy: 'merge' },
    },
    projectResolutions: {
      pebble: { strategy: 'keep_local' },
      'core-remote': { strategy: 'unify_remote_id' },
    },
  });

  const payloadRenamed = buildJoinResolutionsPayload(
    samplePlan,
    { coder: { strategy: 'rename_local', newId: '  coder-alt  ' } },
    {
      pebble: { strategy: 'rename_remote', newId: 'pebble-studio' },
      'core-remote': { strategy: 'unify_local_id', newId: 'ignored' },
    }
  );
  assert.deepEqual(payloadRenamed, {
    botResolutions: {
      coder: { strategy: 'rename_local', newId: 'coder-alt' },
    },
    projectResolutions: {
      pebble: { strategy: 'rename_remote', newId: 'pebble-studio' },
      'core-remote': { strategy: 'unify_local_id' },
    },
  });

  assert.equal(
    projectResolutionKey({
      projectId: 'p',
      localProjectId: 'loc',
      remoteProjectId: 'rem',
      classification: 'same_repo_different_id',
    }),
    'rem'
  );
});

test('summarizeJoinPlan aggregates counts and resolveRemoteHostLabel picks best host name', () => {
  assert.deepEqual(summarizeJoinPlan(samplePlan), {
    newCount: 2,
    localCount: 1,
    identicalCount: 1,
    conflictsCount: 3,
  });

  const preview = {
    ok: true,
    dryRun: true,
    remoteHostId: 'studio-mac',
    plan: samplePlan,
    remoteManifest: {
      clusterId: 'c1',
      epoch: 1,
      updatedAt: '2026-12-12T10:00:00Z',
      hosts: [{ hostId: 'studio-mac', name: 'Studio Mac Mini', priority: 10 }],
    },
  };
  assert.equal(resolveRemoteHostLabel(preview, 'Custom Name', 'https://x'), 'Custom Name');
  assert.equal(resolveRemoteHostLabel(preview, '', 'https://x'), 'Studio Mac Mini');
  assert.equal(
    resolveRemoteHostLabel({ ...preview, remoteManifest: null }, '', 'https://x'),
    'studio-mac'
  );
});
