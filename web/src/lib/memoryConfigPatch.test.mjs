import assert from 'node:assert/strict';
import test from 'node:test';
import {
  buildMemoryConfigPatch,
  isMemoryEmbeddingDirty,
  resolveMemoryBaseState,
} from './memoryConfigPatch.ts';

test('resolveMemoryBaseState defaults dream.enabled and disableClaudeAutoMemory to true when missing', () => {
  const base = resolveMemoryBaseState({});
  assert.equal(base.dreamEnabled, true);
  assert.equal(base.disableClaudeAuto, true);
  assert.equal(base.coexistence, 'auto');
  assert.equal(base.embedMode, 'off');

  const explicitFalse = resolveMemoryBaseState({
    disableClaudeAutoMemory: false,
    dream: { enabled: false },
  });
  assert.equal(explicitFalse.dreamEnabled, false);
  assert.equal(explicitFalse.disableClaudeAuto, false);
});

test('buildMemoryConfigPatch omits embedding when only dream or coexistence changes', () => {
  const baseCfg = {
    enabled: true,
    coexistence: 'auto',
    disableClaudeAutoMemory: true,
    dream: { enabled: true, dailyAt: '03:00' },
    embedding: { enabled: true, provider: 'local', localModel: 'embeddinggemma-300m', idleTimeoutSec: 300 },
  };
  const base = resolveMemoryBaseState(baseCfg);
  const draft = {
    ...base,
    embedApiKey: '',
    coexistence: 'isolated',
    dreamEnabled: false,
  };

  assert.equal(isMemoryEmbeddingDirty(base, draft), false);
  const res = buildMemoryConfigPatch(baseCfg, draft);
  assert.equal(res.ok, true);
  assert.equal('embedding' in res.payload, false);
  assert.equal(res.payload.coexistence, 'isolated');
  assert.equal(res.payload.dream?.enabled, false);
});

test('buildMemoryConfigPatch includes embedding without hardcoded localModel when turning embedding off', () => {
  const baseCfg = {
    enabled: true,
    embedding: { enabled: true, provider: 'local', localModel: 'bge-m3', idleTimeoutSec: 600 },
  };
  const base = resolveMemoryBaseState(baseCfg);
  const draft = {
    ...base,
    embedApiKey: '',
    embedMode: 'off',
  };

  assert.equal(isMemoryEmbeddingDirty(base, draft), true);
  const res = buildMemoryConfigPatch(baseCfg, draft);
  assert.equal(res.ok, true);
  assert.deepEqual(res.payload.embedding, {
    enabled: false,
    provider: 'local',
  });
  assert.equal('localModel' in (res.payload.embedding ?? {}), false);
});

test('buildMemoryConfigPatch sends idleTimeoutSec=0 when blank in local mode and validates range', () => {
  const baseCfg = {
    enabled: true,
    embedding: { enabled: true, provider: 'local', localModel: 'embeddinggemma-300m', idleTimeoutSec: 300 },
  };
  const base = resolveMemoryBaseState(baseCfg);

  const blankRes = buildMemoryConfigPatch(baseCfg, {
    ...base,
    embedApiKey: '',
    embedIdleSec: '',
  });
  assert.equal(blankRes.ok, true);
  assert.equal(blankRes.payload.embedding?.idleTimeoutSec, 0);

  const badRes = buildMemoryConfigPatch(baseCfg, {
    ...base,
    embedApiKey: '',
    embedIdleSec: '9999',
  });
  assert.deepEqual(badRes, { ok: false, errorKey: 'memLocalIdleRangeErr' });
});

test('buildMemoryConfigPatch includes embedding when custom apiKey is entered', () => {
  const baseCfg = {
    enabled: true,
    embedding: { enabled: true, provider: 'custom', baseUrl: 'https://api.example.com/v1', model: 'text-embedding-3-small' },
  };
  const base = resolveMemoryBaseState(baseCfg);
  const res = buildMemoryConfigPatch(baseCfg, {
    ...base,
    embedApiKey: 'sk-new-key',
  });
  assert.equal(res.ok, true);
  assert.deepEqual(res.payload.embedding, {
    enabled: true,
    provider: 'custom',
    baseUrl: 'https://api.example.com/v1',
    model: 'text-embedding-3-small',
    apiKey: 'sk-new-key',
  });
});
