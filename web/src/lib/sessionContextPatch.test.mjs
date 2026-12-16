import assert from 'node:assert/strict';
import test from 'node:test';
import { buildBotSessionContextPatch } from './sessionContextPatch.ts';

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
