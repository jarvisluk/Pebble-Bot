import test from 'node:test';
import assert from 'node:assert/strict';
import fs from 'node:fs';
import path from 'node:path';
import { fileURLToPath } from 'node:url';

const __dirname = path.dirname(fileURLToPath(import.meta.url));
const repoRoot = path.resolve(__dirname, '../../..');

const REQUIRED_KEYS = [
  'cardActionRunNow',
  'cardStaleScheduleBadge',
  'cardStaleScheduleDesc',
  'cardStaleScheduleTitle',
  'cardStaleWakeupBadge',
  'cardStaleWakeupDesc',
  'cardStaleWakeupTitle',
  'msgStreamInterrupted',
  'msgStreamInterruptedHostOffline',
  'msgStreamInterruptedRestart',
];

const LOCALES = ['en', 'zh-CN', 'zh-TW', 'ja', 'ko', 'de', 'es', 'fr', 'ru'];

test('Batch 1-1 streaming freeze and stale confirmation keys exist across all 9 locales', () => {
  for (const locale of LOCALES) {
    const raw = fs.readFileSync(path.join(repoRoot, 'i18n', `${locale}.json`), 'utf8');
    const data = JSON.parse(raw);
    for (const key of REQUIRED_KEYS) {
      assert.equal(typeof data.shared[key], 'string', `${locale}.json missing shared.${key}`);
      assert.ok(data.shared[key].trim().length > 0, `${locale}.json empty shared.${key}`);
    }
  }
});

test('Web streaming freeze and stale confirmation card wiring remains intact', () => {
  const typesSrc = fs.readFileSync(path.join(repoRoot, 'web/src/types.ts'), 'utf8');
  assert.ok(typesSrc.includes('interrupted?: boolean;'), 'types.ts missing interrupted flag');
  assert.ok(typesSrc.includes('interruptedReason?: string;'), 'types.ts missing interruptedReason');

  const rowSrc = fs.readFileSync(path.join(repoRoot, 'web/src/components/chat/MessageRow.tsx'), 'utf8');
  assert.ok(rowSrc.includes('msgStreamInterruptedHostOffline'), 'MessageRow.tsx missing host_offline interrupted hint');
  assert.ok(rowSrc.includes('msgStreamInterruptedRestart'), 'MessageRow.tsx missing hub_restart interrupted hint');
  assert.ok(rowSrc.includes('msg-stream-interrupted'), 'MessageRow.tsx missing msg-stream-interrupted class');

  const cardSrc = fs.readFileSync(path.join(repoRoot, 'web/src/lib/actionCardModel.ts'), 'utf8');
  assert.ok(cardSrc.includes("case 'stale_schedule_confirm':"), 'actionCardModel.ts missing stale_schedule_confirm');
  assert.ok(cardSrc.includes("case 'stale_wakeup_confirm':"), 'actionCardModel.ts missing stale_wakeup_confirm');
  assert.ok(cardSrc.includes('cardActionRunNow'), 'actionCardModel.ts missing cardActionRunNow');
});
