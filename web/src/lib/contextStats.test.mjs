import assert from 'node:assert/strict'; import test from 'node:test'; import { DEFAULT_CONTEXT_WINDOW_TOKENS, applyContextRotationToSession, clampPercent, coldReasonKey, computeCacheThermalState, computeContextFillState, formatDurationSec, formatRotationDisplay, formatTokenCount, pickLatestSession, rotationReasonKey } from './contextStats.ts'; test('formatTokenCount formats compact K and M token counts', () => { assert.equal(formatTokenCount(0), '0'); assert.equal(formatTokenCount(undefined), '0'); assert.equal(formatTokenCount(850), '850'); assert.equal(formatTokenCount(8400), '8.4K'); assert.equal(formatTokenCount(10600), '10.6K'); assert.equal(formatTokenCount(11800), '11.8K'); assert.equal(formatTokenCount(18400), '18.4K'); assert.equal(formatTokenCount(24000), '24K'); assert.equal(formatTokenCount(131400), '131K'); assert.equal(formatTokenCount(142000), '142K'); assert.equal(formatTokenCount(642000), '642K'); assert.equal(formatTokenCount(1250000), '1.3M'); assert.equal(formatTokenCount(2000000), '2M'); }); test('formatDurationSec formats seconds, minutes, and hours', () => { assert.equal(formatDurationSec(45), '45s'); assert.equal(formatDurationSec(300), '5m'); assert.equal(formatDurationSec(325), '5m 25s'); assert.equal(formatDurationSec(3600), '1h'); assert.equal(formatDurationSec(3900), '1h 5m'); });
test('computeCacheThermalState evaluates hot vs cold against effective and fallback TTL', () => { const now = Date.parse('2026-11-29T12:10:00Z'); assert.equal(computeCacheThermalState(undefined, 300, now), null); assert.equal(computeCacheThermalState({ lastContextTokens: 0 }, 300, now), null); const hot = computeCacheThermalState({ lastContextTokens: 24000, lastCacheTouchAt: '2026-11-29T12:07:00Z', effectiveTtlSec: 300 }, 600, now); assert.ok(hot); assert.equal(hot.isHot, true); assert.equal(hot.ttlSec, 300); assert.equal(hot.remainingSec, 120); const cold = computeCacheThermalState({ lastContextTokens: 24000, lastCacheTouchAt: '2026-11-29T12:04:00Z' }, 300, now); assert.ok(cold); assert.equal(cold.isHot, false); assert.equal(cold.ttlSec, 300); assert.equal(cold.remainingSec, 0); const noTouch = computeCacheThermalState({ lastContextTokens: 12000 }, 300, now); assert.ok(noTouch); assert.equal(noTouch.isHot, false); assert.equal(noTouch.hasTouch, false); }); test('pickLatestSession selects newer cache touch timestamp', () => { const older = { lastContextTokens: 10000, lastCacheTouchAt: '2026-11-29T12:00:00Z', turnCount: 2 }; const newer = { lastContextTokens: 18000, lastCacheTouchAt: '2026-11-29T12:05:00Z', turnCount: 3 }; assert.equal(pickLatestSession(older, newer), newer); assert.equal(pickLatestSession(newer, older), newer); assert.equal(pickLatestSession(undefined, older), older); });
test('computeContextFillState computes window fallback, ratio, percentage, and fill level', () => {
  assert.equal(DEFAULT_CONTEXT_WINDOW_TOKENS, 200_000); assert.equal(computeContextFillState(undefined), null); assert.equal(computeContextFillState({}), null); assert.equal(computeContextFillState({ lastContextTokens: 0 }), null); assert.equal(computeContextFillState({ lastContextTokens: -10 }), null); const normal = computeContextFillState({ lastContextTokens: 128_000 }); assert.deepEqual(normal, { usedTokens: 128_000, windowTokens: 200_000, pct: 64, fillRatio: 128_000 / 200_000, level: 'normal' }); const warnEdge = computeContextFillState({ lastContextTokens: 130_000, contextWindowTokens: 200_000 }, 500_000); assert.ok(warnEdge); assert.equal(warnEdge.windowTokens, 200_000); assert.equal(warnEdge.pct, 65); assert.equal(warnEdge.fillRatio, 0.65); assert.equal(warnEdge.level, 'warn'); const belowWarn = computeContextFillState({ lastContextTokens: 64_000 }, 100_000); assert.ok(belowWarn); assert.equal(belowWarn.pct, 64); assert.equal(belowWarn.level, 'normal'); const belowHigh = computeContextFillState({ lastContextTokens: 79_000 }, 100_000); assert.ok(belowHigh); assert.equal(belowHigh.pct, 79); assert.equal(belowHigh.level, 'warn'); const highEdge = computeContextFillState({ lastContextTokens: 240_000 }, 300_000); assert.ok(highEdge); assert.equal(highEdge.pct, 80); assert.equal(highEdge.fillRatio, 0.8); assert.equal(highEdge.level, 'high'); const over = computeContextFillState({ lastContextTokens: 240_000 }, 0); assert.ok(over); assert.equal(over.windowTokens, 200_000); assert.equal(over.pct, 120); assert.equal(over.fillRatio, 1); assert.equal(over.level, 'high');
});
test('rotationReasonKey and clampPercent map values safely', () => { assert.equal(rotationReasonKey('cache_expired'), 'ctxReasonCacheExpired'); assert.equal(rotationReasonKey('cost_optimal_uncertain_zone'), 'ctxReasonCostOptimal'); assert.equal(rotationReasonKey('context_limit_fallback'), 'ctxReasonContextLimitFallback'); assert.equal(rotationReasonKey('manual'), 'ctxReasonManual'); assert.equal(rotationReasonKey('auto_compact'), 'ctxReasonAutoCompact'); assert.equal(rotationReasonKey('checkpoint_session'), 'ctxRotationReason_checkpoint_session'); assert.equal(rotationReasonKey('pebble_compact'), 'ctxRotationReason_pebble_compact'); assert.equal(rotationReasonKey('cold_turn_compact'), 'ctxRotationReason_cold_turn_compact'); assert.equal(rotationReasonKey('model_switched'), 'ctxRotationReason_model_switched'); assert.equal(rotationReasonKey('harness_switched'), 'ctxRotationReason_harness_switched'); assert.equal(rotationReasonKey('cross_host_superseded'), 'ctxRotationReason_cross_host_superseded'); assert.equal(rotationReasonKey('custom_reason'), null); assert.equal(clampPercent(0.914), 91); assert.equal(clampPercent(0), 0); assert.equal(clampPercent(1.5), 100); assert.equal(clampPercent(undefined), null); });
test('formatRotationDisplay renders placeholder for pending rotations and never ~0', () => {
  const base = { id: 'rot_1', botId: 'forge', idleSec: 0, effectiveTtlSec: 0, hitProb: 0, seedMessages: 0, seedChars: 0, memorySnapshotChars: 0, estSeedTokens: 0, actualFirstTurnContextTokens: 0, savedTokens: 0, createdAt: '2026-12-24T10:00:00Z' };
  const pendingCheckpoint = formatRotationDisplay({ ...base, reason: 'checkpoint_session', prevContextTokens: 140_000 });
  assert.equal(pendingCheckpoint.isCompactHandoff, true);
  assert.equal(pendingCheckpoint.transition, '140K → —');
  assert.equal(pendingCheckpoint.toStr, '—');
  assert.equal(pendingCheckpoint.savedTokens, 0);
  assert.equal(pendingCheckpoint.hasAfter, false);
  assert.equal(formatRotationDisplay({ ...base, reason: 'pebble_compact', prevContextTokens: 90_000 }).isCompactHandoff, true);
  assert.equal(formatRotationDisplay({ ...base, reason: 'cold_turn_compact', prevContextTokens: 90_000 }).isCompactHandoff, true);
  const doneCheckpoint = formatRotationDisplay({ ...base, reason: 'checkpoint_session', prevContextTokens: 140_000, actualFirstTurnContextTokens: 22_000, savedTokens: 118_000 });
  assert.equal(doneCheckpoint.isCompactHandoff, true);
  assert.equal(doneCheckpoint.transition, '140K → 22K');
  assert.equal(doneCheckpoint.savedTokens, 118_000);
  assert.equal(doneCheckpoint.hasAfter, true);
  const estCacheExpired = formatRotationDisplay({ ...base, reason: 'cache_expired', prevContextTokens: 140_000, estSeedTokens: 18_500 });
  assert.equal(estCacheExpired.isCompactHandoff, false);
  assert.equal(estCacheExpired.transition, '140K → ~18.5K');
  assert.equal(estCacheExpired.isEstimated, true);
  assert.equal(estCacheExpired.savedTokens, 0);
  const pendingCompact = formatRotationDisplay({ ...base, reason: 'auto_compact', prevContextTokens: 232_000 });
  assert.equal(pendingCompact.isCompactHandoff, false);
  assert.equal(pendingCompact.transition, '232K');
  assert.equal(pendingCompact.savedTokens, 0);
  const pendingManual = formatRotationDisplay({ ...base, reason: 'manual', prevContextTokens: 120_000 });
  assert.equal(pendingManual.isCompactHandoff, false);
  assert.equal(pendingManual.transition, '120K → —');
  assert.equal(pendingManual.savedTokens, 0);
  const doneManual = formatRotationDisplay({ ...base, reason: 'manual', prevContextTokens: 120_000, actualFirstTurnContextTokens: 18_000 });
  assert.equal(doneManual.transition, '120K → 18K');
  assert.equal(doneManual.savedTokens, 102_000);
  const crossHostDone = formatRotationDisplay({ ...base, reason: 'cross_host_superseded', prevContextTokens: 140_000, actualFirstTurnContextTokens: 32_000, savedTokens: 108_000 });
  assert.equal(crossHostDone.isCrossHostHandoff, true);
  assert.equal(crossHostDone.isCompactHandoff, false);
  assert.equal(crossHostDone.transition, '140K → 32K');
  assert.equal(crossHostDone.savedTokens, 108_000);
  assert.equal(estCacheExpired.isCrossHostHandoff, false);
});
test('coldReasonKey maps all backend coldReason codes and falls back safely', () => { assert.equal(coldReasonKey('new_session'), 'msgCacheColdNewSession'); assert.equal(coldReasonKey('implicit_cache_miss'), 'msgCacheColdImplicitMiss'); assert.equal(coldReasonKey('provider_ttl_expired'), 'msgCacheColdTtlExpired'); assert.equal(coldReasonKey('cross_host_superseded'), 'msgCacheColdCrossHost'); assert.equal(coldReasonKey('harness_switched'), 'msgCacheColdHarnessSwitched'); assert.equal(coldReasonKey('model_switched'), 'msgCacheColdModelSwitched'); assert.equal(coldReasonKey('auto_rotated'), 'msgCacheColdAutoRotated'); assert.equal(coldReasonKey('auto_compacted'), 'msgCacheColdAutoCompacted'); assert.equal(coldReasonKey('resume_failed_fallback'), 'msgCacheColdResumeFailed'); assert.equal(coldReasonKey('pool_env_digest_changed'), 'msgCacheColdEnvChanged'); assert.equal(coldReasonKey('proc_idle_reaped'), 'msgCacheColdProcReaped'); assert.equal(coldReasonKey('missing_runtime_session'), 'msgCacheColdMissingSession'); assert.equal(coldReasonKey('context_overflow_reset'), 'msgCacheColdOverflowReset'); assert.equal(coldReasonKey(''), null); assert.equal(coldReasonKey('unknown_reason'), null); assert.equal(coldReasonKey(undefined), null); });
import { en } from './i18n/en.ts';
import { zhCN } from './i18n/zh-CN.ts';
test('manual rotation divider i18n renders placeholder instead of hardcoded 0', () => {
  assert.equal(en.ctxRotManualDividerSummary, 'Manual rotate · {from} → {to}');
  assert.equal(zhCN.ctxRotManualDividerSummary, '手动轮换 · {from} → {to}');
  for (const reason of ['checkpoint_session', 'pebble_compact', 'cold_turn_compact', 'model_switched', 'harness_switched', 'cross_host_superseded']) {
    const key = rotationReasonKey(reason);
    assert.ok(key && en[key] && zhCN[key], `missing i18n for ${reason} (${key})`);
  }
});
test('applyContextRotationToSession syncs clean start, manual rotate, compact, and ignores stale rotations', () => {
  const oldSess = { id: 'ses_old', sessionId: 'rt_old', turnCount: 4, lastContextTokens: 103_000, contextWindowTokens: 400_000, lastCacheTouchAt: '2026-12-25T04:00:00Z', effectiveTtlSec: 3600 };
  const baseRot = { id: 'rot_1', botId: 'amber', oldSessionId: 'ses_old', newSessionId: 'ses_new', reason: 'cache_expired', idleSec: 4000, effectiveTtlSec: 3600, hitProb: 0, prevContextTokens: 103_000, seedMessages: 4, seedChars: 2000, memorySnapshotChars: 1000, estSeedTokens: 34_000, actualFirstTurnContextTokens: 0, savedTokens: 0, createdAt: '2026-12-25T04:41:00Z' };
  const afterClean = applyContextRotationToSession(oldSess, baseRot);
  assert.ok(afterClean);
  assert.equal(afterClean.id, 'ses_new');
  assert.equal(afterClean.sessionId, 'ses_new');
  assert.equal(afterClean.lastContextTokens, 34_000);
  assert.equal(afterClean.contextWindowTokens, 400_000);
  assert.equal(afterClean.lastCacheTouchAt, undefined);
  assert.equal(afterClean.turnCount, 0);
  // Already on new session with live usage should not regress to estimate.
  const liveNew = { ...afterClean, lastContextTokens: 38_500 };
  assert.equal(applyContextRotationToSession(liveNew, baseRot), liveNew);
  // Stale historical rotation for unrelated session is ignored.
  assert.equal(applyContextRotationToSession(oldSess, { ...baseRot, oldSessionId: 'ses_other', newSessionId: 'ses_other_2' }), oldSess);
  // Manual rotate & pebble_compact clear session.
  assert.equal(applyContextRotationToSession(oldSess, { ...baseRot, reason: 'manual', newSessionId: '', estSeedTokens: 0 }), undefined);
  assert.equal(applyContextRotationToSession(oldSess, { ...baseRot, reason: 'pebble_compact', newSessionId: '', estSeedTokens: 0 }), undefined);
  // Auto-compact clears cache touch and updates tokens (0 when unknown, actual when reported).
  const acZero = applyContextRotationToSession(oldSess, { ...baseRot, reason: 'auto_compact', newSessionId: 'ses_old', estSeedTokens: 0, actualFirstTurnContextTokens: 0 });
  assert.ok(acZero);
  assert.equal(acZero.lastContextTokens, 0);
  assert.equal(acZero.lastCacheTouchAt, undefined);
  const acActual = applyContextRotationToSession(oldSess, { ...baseRot, reason: 'auto_compact', newSessionId: 'ses_old', estSeedTokens: 0, actualFirstTurnContextTokens: 42_000 });
  assert.ok(acActual);
  assert.equal(acActual.lastContextTokens, 42_000);
  assert.equal(acActual.lastCacheTouchAt, undefined);
});
