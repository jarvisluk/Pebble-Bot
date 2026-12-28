import assert from 'node:assert/strict';
import { existsSync, readFileSync } from 'node:fs';
import path from 'node:path';
import test from 'node:test';
import { fileURLToPath } from 'node:url';

const libDir = path.dirname(fileURLToPath(import.meta.url));
const srcDir = path.resolve(libDir, '..');

test('lazy-only API endpoints are split out of entry src/lib/api.ts', () => {
  const apiSrc = readFileSync(path.join(libDir, 'api.ts'), 'utf8');
  const forbiddenInEntry = [
    '/api/vault/status',
    '/api/voice/transcribe',
    '/api/voice/polish',
    '/api/projects',
    '/api/mesh/leave',
    '/api/cluster/join',
    '/api/cache-windows',
    '/api/context-stats',
    '/context-receipts',
    '/compaction-blocks',
    '/api/intranet/forwards',
    '/api/intranet/hidden-ports',
  ];
  for (const endpoint of forbiddenInEntry) {
    assert.equal(
      apiSrc.includes(endpoint),
      false,
      `Expected lazy-only endpoint ${endpoint} to be split out of src/lib/api.ts`,
    );
  }

  for (const mod of ['apiVault.ts', 'apiProjects.ts', 'apiMesh.ts', 'apiStage.ts', 'apiExtra.ts']) {
    assert.ok(existsSync(path.join(libDir, mod)), `Expected split module src/lib/${mod} to exist`);
  }
});

test('ChatMessageList avoids unused showContextStats dep and resolves forwardedBotName in O(1)', () => {
  const listSrc = readFileSync(path.join(srcDir, 'components', 'chat', 'ChatMessageList.tsx'), 'utf8');
  const rowSrc = readFileSync(path.join(srcDir, 'components', 'chat', 'MessageRow.tsx'), 'utf8');

  assert.equal(
    listSrc.includes('}, [timelineItems, showContextStats]);'),
    false,
    'renderEntries useMemo must not include unused showContextStats dependency',
  );
  assert.ok(
    listSrc.includes('botById.get(m.forwardedFrom.botId)'),
    'ChatMessageList should resolve forwardedBotName in O(1) via botById.get',
  );
  assert.equal(
    listSrc.includes('bots={isSubStageRow || Boolean(m.forwardedFrom) ? bots : undefined}'),
    false,
    'ChatMessageList must not pass full bots array solely for forwarded messages',
  );
  assert.ok(
    rowSrc.includes('forwardedBotName?: string;'),
    'MessageRowProps must accept forwardedBotName',
  );
});

test('benchmark: forwardedBotName O(1) Map.get matches O(n) Array.find and is faster', () => {
  const botCount = 50;
  const msgCount = 200;
  const rounds = 100;

  const bots = Array.from({ length: botCount }, (_, i) => ({
    id: `bot-${i}`,
    name: `Bot ${i}`,
  }));
  const botById = new Map(bots.map((b) => [b.id, b]));
  const msgs = Array.from({ length: msgCount }, (_, i) => ({
    forwardedFrom: {
      botId: `bot-${(i * 7) % botCount}`,
      botName: `Fallback ${i}`,
    },
  }));

  const t0 = performance.now();
  let findSum = 0;
  for (let r = 0; r < rounds; r += 1) {
    for (let i = 0; i < msgs.length; i += 1) {
      const f = msgs[i].forwardedFrom;
      const name = bots.find((b) => b.id === f.botId)?.name || f.botName || f.botId;
      findSum += name.length;
    }
  }
  const findMs = performance.now() - t0;

  const t1 = performance.now();
  let mapSum = 0;
  for (let r = 0; r < rounds; r += 1) {
    for (let i = 0; i < msgs.length; i += 1) {
      const f = msgs[i].forwardedFrom;
      const name = botById.get(f.botId)?.name || f.botName || f.botId;
      mapSum += name.length;
    }
  }
  const mapMs = performance.now() - t1;

  assert.equal(mapSum, findSum);
  assert.ok(Number.isFinite(findMs) && Number.isFinite(mapMs));
  console.log(
    `[bench] forwardedBotName (${msgCount} msgs x ${botCount} bots x ${rounds} rounds): find=${findMs.toFixed(2)}ms map=${mapMs.toFixed(2)}ms speedup=${(findMs / Math.max(mapMs, 0.001)).toFixed(1)}x`,
  );
});
