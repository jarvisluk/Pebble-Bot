import assert from 'node:assert/strict';
import test from 'node:test';
import {
  calcInstallProgressPercent,
  formatContextLen,
  formatInstallByteProgress,
  formatLocalModelSpecs,
  formatSemanticBadgeLabel,
  installedDeviceLabelsForModel,
  isBuiltinModelSelected,
  isSemanticWaiting,
  localEmbedStageKey,
  resolveMemoryEmbedMode,
} from './localEmbed.ts';

test('resolveMemoryEmbedMode maps config into off/local/custom', () => {
  assert.equal(resolveMemoryEmbedMode(undefined), 'off');
  assert.equal(resolveMemoryEmbedMode({ enabled: false, provider: 'local' }), 'off');
  assert.equal(resolveMemoryEmbedMode({ enabled: true, provider: 'local' }), 'local');
  assert.equal(resolveMemoryEmbedMode({ enabled: true, provider: 'custom' }), 'custom');
  assert.equal(resolveMemoryEmbedMode({ enabled: true }), 'custom');
});

test('formatLocalModelSpecs formats preset byte sizes, dims, and context length', () => {
  assert.equal(
    formatLocalModelSpecs({ sizeBytes: 333590944, dims: 768, contextLen: 2048 }),
    '~318 MB · 768d · 2K'
  );
  assert.equal(
    formatLocalModelSpecs({ sizeBytes: 639150592, dims: 1024, contextLen: 8192 }),
    '~610 MB · 1024d · 8K'
  );
  assert.equal(formatContextLen(512), '512');
});

test('formatInstallByteProgress and calcInstallProgressPercent handle download and non-byte stages', () => {
  assert.equal(
    formatInstallByteProgress(120 * 1024 * 1024, 333590944),
    '120 / 318 MB'
  );
  assert.equal(
    formatInstallByteProgress(8.2 * 1024 * 1024, 16.2 * 1024 * 1024),
    '8.2 / 16.2 MB'
  );
  assert.equal(formatInstallByteProgress(0, 0), '');

  assert.equal(
    calcInstallProgressPercent({
      active: true,
      stage: 'model',
      bytesDone: 166795472,
      bytesTotal: 333590944,
    }),
    50
  );
  assert.equal(
    calcInstallProgressPercent({
      active: true,
      stage: 'extracting',
      bytesDone: 100,
      bytesTotal: 100,
    }),
    null
  );
  assert.equal(
    calcInstallProgressPercent({
      active: true,
      stage: 'indexing',
      bytesDone: 0,
      bytesTotal: 0,
    }),
    null
  );
  assert.equal(calcInstallProgressPercent({ active: false, stage: 'model', bytesDone: 10, bytesTotal: 100 }), null);
});

test('localEmbedStageKey maps known stages cleanly', () => {
  assert.equal(localEmbedStageKey('runtime'), 'memLocalStage_runtime');
  assert.equal(localEmbedStageKey('extracting'), 'memLocalStage_extracting');
  assert.equal(localEmbedStageKey('model'), 'memLocalStage_model');
  assert.equal(localEmbedStageKey('verifying'), 'memLocalStage_verifying');
  assert.equal(localEmbedStageKey('indexing'), 'memLocalStage_indexing');
  assert.equal(localEmbedStageKey('unknown'), null);
});

test('semantic model selection, device labels, and badge status separate cluster vs device layers', () => {
  const t = (k, vars) => (vars ? `${k}:${JSON.stringify(vars)}` : k);
  const semPeer = {
    enabled: true,
    provider: 'local',
    model: 'embeddinggemma-300m',
    modelReady: true,
    active: true,
    routePeerId: 'predator',
    routePeerName: 'Predator',
    routeIsLocal: false,
    meshPeers: [
      { peerId: 'predator', name: 'Predator', isLocal: false, warm: true, models: ['embeddinggemma-300m'] },
    ],
  };
  assert.equal(isSemanticWaiting(semPeer), false);
  assert.equal(isBuiltinModelSelected(semPeer, 'embeddinggemma-300m'), true);
  assert.equal(isBuiltinModelSelected(semPeer, 'qwen3-embedding-0.6b'), false);
  assert.deepEqual(
    installedDeviceLabelsForModel(semPeer, 'embeddinggemma-300m', false, 'This device'),
    ['Predator']
  );
  assert.deepEqual(
    installedDeviceLabelsForModel(semPeer, 'embeddinggemma-300m', true, 'This device'),
    ['This device', 'Predator']
  );
  assert.equal(formatSemanticBadgeLabel(semPeer, t), 'memSemanticOnPeer:{"peer":"Predator"}');

  const semWaiting = {
    enabled: true,
    provider: 'local',
    model: 'embeddinggemma-300m',
    modelReady: false,
    active: false,
    meshPeers: [],
  };
  assert.equal(isSemanticWaiting(semWaiting), true);
  assert.equal(formatSemanticBadgeLabel(semWaiting, t), 'memSemanticWaiting');
});
