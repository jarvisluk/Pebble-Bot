import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import { dirname, join } from 'node:path';
import test from 'node:test';
import { fileURLToPath } from 'node:url';
import {
  RECONNECT_BACKOFF_MS,
  STREAMING_RESET_BACKOFF_MS,
  computeReconnectDelayMs,
} from '../components/desktop/desktopV2Protocol.ts';

const DIR = dirname(fileURLToPath(import.meta.url));
const GRID_STREAM_PATH = join(DIR, '..', 'components', 'desktop', 'useDesktopGridStream.ts');

test('useDesktopGridStream pauses reconnects while hidden, reconnects on visible, and uses exponential backoff', () => {
  const src = readFileSync(GRID_STREAM_PATH, 'utf8');

  // Must reuse shared desktopV2Protocol backoff helper instead of fixed 1800ms timer.
  assert.ok(
    src.includes('computeReconnectDelayMs(backoffIndex)'),
    'useDesktopGridStream must use computeReconnectDelayMs for exponential backoff with jitter',
  );
  assert.ok(
    src.includes('STREAMING_RESET_BACKOFF_MS'),
    'useDesktopGridStream must reset backoff only after staying connected for STREAMING_RESET_BACKOFF_MS',
  );
  assert.ok(
    !src.includes('setTimeout(connect, 1800)'),
    'useDesktopGridStream must not use unconditional fixed 1800ms reconnect timeout',
  );

  // Must skip connecting and cancel pending reconnect timers while tab is hidden.
  assert.ok(
    src.includes("if (disposed || !activeRef.current || document.visibilityState === 'hidden') return;"),
    'connect/scheduleReconnect must guard against hidden tabs and inactive state',
  );
  assert.ok(
    src.includes("if (document.visibilityState === 'hidden') {\n        clearReconnectTimer();"),
    'visibilitychange to hidden must clear any pending reconnect timer',
  );

  // Must reconnect immediately when returning to visible with a closed/missing socket.
  assert.ok(
    src.includes('else if (!ws || ws.readyState === WebSocket.CLOSED)'),
    'visibilitychange to visible must reconnect when WebSocket is missing or closed',
  );
  assert.ok(
    src.includes('try {\n        ws = new WebSocket(url);\n      } catch {\n        scheduleReconnect();\n        return;\n      }'),
    'WebSocket constructor errors must fall back to scheduleReconnect',
  );
});

test('desktop grid reconnect backoff progression follows RECONNECT_BACKOFF_MS bounds', () => {
  for (let i = 0; i < RECONNECT_BACKOFF_MS.length; i += 1) {
    const base = RECONNECT_BACKOFF_MS[i];
    assert.equal(computeReconnectDelayMs(i, () => 0.5), base);
    const min = computeReconnectDelayMs(i, () => 0);
    const max = computeReconnectDelayMs(i, () => 1);
    assert.ok(min < base && base < max, `expected jittered range around ${base}ms`);
  }
  assert.equal(
    computeReconnectDelayMs(RECONNECT_BACKOFF_MS.length + 5, () => 0.5),
    RECONNECT_BACKOFF_MS[RECONNECT_BACKOFF_MS.length - 1],
  );
  assert.ok(STREAMING_RESET_BACKOFF_MS >= 1000, 'STREAMING_RESET_BACKOFF_MS must be positive');
});
