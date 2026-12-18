import assert from 'node:assert/strict';
import test from 'node:test';
import {
  buildBotSessionContextPatch,
  buildSessionContextSettingsPatch,
  resolveSessionContextBaseline,
} from './sessionContextPatch.ts';

test('buildBotSessionContextPatch preserves preExpiryWarmCompact, harnessAutoRotate, harnessDefaultTtlSec, and unknown fields when updating recentMessages', () => {
  const existing = {
    autoRotate: true,
    preExpiryWarmCompact: false,
    harnessAutoRotate: { claude: false, codex: true },
    harnessDefaultTtlSec: { claude: 300, codex: 600 },
    minRotateTokens: 32000,
    recentMessages: 12,
    futureExperimentalFlag: 'keep-me',
  };

  const updated = buildBotSessionContextPatch(existing, 20);
  assert.equal(updated.clearSessionContext, undefined);
  assert.deepEqual(updated.sessionContext, {
    autoRotate: true,
    preExpiryWarmCompact: false,
    harnessAutoRotate: { claude: false, codex: true },
    harnessDefaultTtlSec: { claude: 300, codex: 600 },
    minRotateTokens: 32000,
    recentMessages: 20,
    futureExperimentalFlag: 'keep-me',
  });
  // Does not mutate original object
  assert.equal(existing.recentMessages, 12);
});

test('buildBotSessionContextPatch preserves other overrides when clearing recentMessages', () => {
  const existing = {
    recentMessages: 10,
    preExpiryWarmCompact: false,
    harnessAutoRotate: { claude: true },
    harnessDefaultTtlSec: { claude: 300 },
  };
  const cleared = buildBotSessionContextPatch(existing, null);
  assert.equal(cleared.clearSessionContext, undefined);
  assert.deepEqual(cleared.sessionContext, {
    preExpiryWarmCompact: false,
    harnessAutoRotate: { claude: true },
    harnessDefaultTtlSec: { claude: 300 },
  });
});

test('buildBotSessionContextPatch sends clearSessionContext when all fields become empty or undefined', () => {
  assert.deepEqual(buildBotSessionContextPatch({ recentMessages: 8 }, null), {
    clearSessionContext: true,
  });
  assert.deepEqual(
    buildBotSessionContextPatch(
      { recentMessages: 8, harnessAutoRotate: {}, harnessDefaultTtlSec: {}, preExpiryWarmHarnesses: [] },
      null,
    ),
    { clearSessionContext: true },
  );
  assert.deepEqual(buildBotSessionContextPatch(undefined, null), {
    clearSessionContext: true,
  });
});

test('buildBotSessionContextPatch keeps explicit zero recentMessages', () => {
  assert.deepEqual(buildBotSessionContextPatch(undefined, 0), {
    sessionContext: { recentMessages: 0 },
  });
});

test('buildSessionContextSettingsPatch emits only changed scalar fields', () => {
  const baseline = resolveSessionContextBaseline({
    autoRotate: false,
    showContextStats: false,
    preExpiryWarmCompact: true,
    recentMessages: 16,
    minRotateTokens: 24000,
    seedMaxChars: 28000,
    fallbackTtlSec: 300,
    contextWindowTokens: 200000,
    autoCompactThresholdPct: 75,
  });

  const unchanged = buildSessionContextSettingsPatch(baseline, { ...baseline });
  assert.equal(unchanged.ok, true);
  assert.deepEqual(unchanged.patch, {});

  const singleToggle = buildSessionContextSettingsPatch(baseline, {
    ...baseline,
    scAutoRotate: true,
  });
  assert.equal(singleToggle.ok, true);
  assert.deepEqual(singleToggle.patch, { autoRotate: true });

  const multiEdit = buildSessionContextSettingsPatch(baseline, {
    ...baseline,
    scPreExpiryWarmCompact: false,
    scRecentMessages: '24',
    scContextWindowTokens: '',
    scAutoCompactThresholdPct: '80',
  });
  assert.equal(multiEdit.ok, true);
  assert.deepEqual(multiEdit.patch, {
    preExpiryWarmCompact: false,
    recentMessages: 24,
    contextWindowTokens: 0,
    autoCompactThresholdPct: 80,
  });
});

test('resolveSessionContextBaseline defaults preExpiryWarmCompact to false to match backend', () => {
  const empty = resolveSessionContextBaseline(undefined);
  assert.equal(empty.scPreExpiryWarmCompact, false);
  const enabled = resolveSessionContextBaseline({ preExpiryWarmCompact: true });
  assert.equal(enabled.scPreExpiryWarmCompact, true);
});

test('buildSessionContextSettingsPatch validates only modified numeric fields', () => {
  const baseline = resolveSessionContextBaseline({
    recentMessages: 16,
    contextWindowTokens: 200000,
    autoCompactThresholdPct: 75,
  });

  assert.deepEqual(
    buildSessionContextSettingsPatch(baseline, { ...baseline, scRecentMessages: '120' }),
    { ok: false, errorKey: 'sessionContextRecentRangeErr' },
  );
  assert.deepEqual(
    buildSessionContextSettingsPatch(baseline, { ...baseline, scContextWindowTokens: '5000' }),
    { ok: false, errorKey: 'ctxWindowRangeErr' },
  );
  assert.deepEqual(
    buildSessionContextSettingsPatch(baseline, { ...baseline, scAutoCompactThresholdPct: '40' }),
    { ok: false, errorKey: 'ctxAutoCompactThresholdRangeErr' },
  );
});
