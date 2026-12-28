import assert from 'node:assert/strict';
import test from 'node:test';
import {
  computeRoutineTimezoneImpact,
  shouldPromptTravelTimezone,
  travelTimezonePairKey,
} from './timezone.ts';

test('shouldPromptTravelTimezone gates on non-empty, differing, non-dismissed pairs', () => {
  assert.equal(shouldPromptTravelTimezone('', 'Asia/Tokyo'), null);
  assert.equal(shouldPromptTravelTimezone('Asia/Shanghai', ''), null);
  assert.equal(shouldPromptTravelTimezone('Asia/Shanghai', 'Asia/Shanghai'), null);
  assert.deepEqual(shouldPromptTravelTimezone('Asia/Shanghai', 'Asia/Tokyo'), {
    from: 'Asia/Shanghai',
    to: 'Asia/Tokyo',
  });

  const dismissed = new Set([travelTimezonePairKey('Asia/Shanghai', 'Asia/Tokyo')]);
  assert.equal(shouldPromptTravelTimezone('Asia/Shanghai', 'Asia/Tokyo', dismissed), null);
  assert.deepEqual(shouldPromptTravelTimezone('Asia/Shanghai', 'America/Los_Angeles', dismissed), {
    from: 'Asia/Shanghai',
    to: 'America/Los_Angeles',
  });
});

test('computeRoutineTimezoneImpact counts inherit and exact or same-offset pinned routines', () => {
  const summary = {
    totalClockRoutines: 5,
    inheritCount: 2,
    defaultTimezoneOffsetSec: 8 * 3600,
    pinned: [
      { timezone: 'Asia/Shanghai', count: 1, utcOffsetSec: 8 * 3600 },
      { timezone: 'Asia/Taipei', count: 1, utcOffsetSec: 8 * 3600 },
      { timezone: 'America/New_York', count: 1, utcOffsetSec: -5 * 3600 },
    ],
  };

  // Moving UTC+8 -> UTC+9 matches both Asia/Shanghai and Asia/Taipei, excludes NY.
  assert.deepEqual(computeRoutineTimezoneImpact(summary, 'Asia/Shanghai', 'Asia/Tokyo', 9 * 3600), {
    inheritCount: 2,
    pinnedFromCount: 2,
  });

  // Moving Asia/Shanghai (+8) -> Asia/Taipei (+8) matches only exact Asia/Shanghai.
  assert.deepEqual(computeRoutineTimezoneImpact(summary, 'Asia/Shanghai', 'Asia/Taipei', 8 * 3600), {
    inheritCount: 2,
    pinnedFromCount: 1,
  });
});
