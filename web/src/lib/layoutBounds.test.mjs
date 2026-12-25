import assert from 'node:assert/strict';
import { test } from 'node:test';
import {
  SIDEBAR_DEFAULT_WIDTH,
  SIDEBAR_MAX_WIDTH,
  SIDEBAR_MIN_WIDTH,
  STAGE_CHAT_DEFAULT_WIDTH,
  STAGE_CHAT_MIN_WIDTH,
  STAGE_DETAIL_MIN_WIDTH,
  clampSidebarWidth,
  maxSidebarWidthForViewport,
  parseSavedSidebarWidth,
  resolveStageChatWidth,
  stepSidebarWidth,
} from './layoutBounds.ts';

test('sidebar and stage chat width bounds stay above cramped thresholds', () => {
  assert.ok(SIDEBAR_MIN_WIDTH >= 260);
  assert.ok(SIDEBAR_DEFAULT_WIDTH >= SIDEBAR_MIN_WIDTH);
  assert.ok(SIDEBAR_MAX_WIDTH > SIDEBAR_DEFAULT_WIDTH);
  assert.ok(STAGE_CHAT_MIN_WIDTH >= 340);
  assert.ok(STAGE_CHAT_DEFAULT_WIDTH >= STAGE_CHAT_MIN_WIDTH);
  assert.ok(STAGE_DETAIL_MIN_WIDTH >= 400);
});

test('parseSavedSidebarWidth clamps legacy narrow persisted values up to SIDEBAR_MIN_WIDTH', () => {
  assert.equal(parseSavedSidebarWidth(null, 1280), null);
  assert.equal(parseSavedSidebarWidth('', 1280), null);
  assert.equal(parseSavedSidebarWidth('NaN', 1280), null);
  assert.equal(parseSavedSidebarWidth('0', 1280), null);
  assert.equal(parseSavedSidebarWidth('-100', 1280), null);
  // Legacy 220px saved cache must clamp up to 260px.
  assert.equal(parseSavedSidebarWidth('220', 1280), SIDEBAR_MIN_WIDTH);
  assert.equal(parseSavedSidebarWidth('180', 1280), SIDEBAR_MIN_WIDTH);
  assert.equal(parseSavedSidebarWidth('320', 1280), 320);
  assert.equal(parseSavedSidebarWidth('900', 1280), SIDEBAR_MAX_WIDTH);
});

test('clampSidebarWidth respects viewport ratio without dropping below SIDEBAR_MIN_WIDTH', () => {
  assert.equal(maxSidebarWidthForViewport(1280), 480);
  assert.equal(maxSidebarWidthForViewport(900), 405);
  assert.equal(maxSidebarWidthForViewport(500), SIDEBAR_MIN_WIDTH);
  assert.equal(clampSidebarWidth(450, 900), 405);
  assert.equal(clampSidebarWidth(200, 900), SIDEBAR_MIN_WIDTH);
  assert.equal(clampSidebarWidth(Number.NaN, 1280), SIDEBAR_DEFAULT_WIDTH);
});

test('stepSidebarWidth supports keyboard resizing within safe bounds', () => {
  assert.equal(stepSidebarWidth(SIDEBAR_MIN_WIDTH, 'ArrowLeft', 1280), SIDEBAR_MIN_WIDTH);
  assert.equal(stepSidebarWidth(300, 'ArrowLeft', 1280), 284);
  assert.equal(stepSidebarWidth(300, 'ArrowRight', 1280), 316);
  assert.equal(stepSidebarWidth(300, 'Home', 1280), SIDEBAR_MIN_WIDTH);
  assert.equal(stepSidebarWidth(300, 'End', 1280), SIDEBAR_MAX_WIDTH);
  assert.equal(stepSidebarWidth(300, 'End', 900), 405);
  assert.equal(stepSidebarWidth(300, 'Escape', 1280), null);
});

test('resolveStageChatWidth never drops below STAGE_CHAT_MIN_WIDTH on desktop', () => {
  assert.equal(resolveStageChatWidth(1440), STAGE_CHAT_DEFAULT_WIDTH);
  assert.equal(resolveStageChatWidth(1220), STAGE_CHAT_DEFAULT_WIDTH);
  assert.equal(resolveStageChatWidth(860), 361);
  assert.equal(resolveStageChatWidth(821), 345);
  assert.equal(resolveStageChatWidth(760), STAGE_CHAT_MIN_WIDTH);
  assert.equal(resolveStageChatWidth(0), STAGE_CHAT_DEFAULT_WIDTH);
});
