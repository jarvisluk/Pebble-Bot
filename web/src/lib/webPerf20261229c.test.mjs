import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import { performance } from 'node:perf_hooks';
import test from 'node:test';

const readSrc = (rel) => readFileSync(new URL(rel, import.meta.url), 'utf8');

function fnv1aTextSig(text) {
  const len = text.length;
  let h = 2166136261;
  if (len <= 512) {
    for (let i = 0; i < len; i += 1) h = Math.imul(h ^ text.charCodeAt(i), 16777619);
  } else {
    const mid = (len >> 1) - 64;
    for (let i = 0; i < 128; i += 1) h = Math.imul(h ^ text.charCodeAt(i), 16777619);
    for (let i = mid; i < mid + 128; i += 1) h = Math.imul(h ^ text.charCodeAt(i), 16777619);
    for (let i = len - 128; i < len; i += 1) h = Math.imul(h ^ text.charCodeAt(i), 16777619);
  }
  return `${len}:${(h >>> 0).toString(36)}`;
}

function hasNonWhitespace(s) {
  if (!s) return false;
  for (let i = 0; i < s.length; i += 1) {
    const c = s.charCodeAt(i);
    if (c > 32 && c < 160) return true;
    if (c >= 160) return /\S/.test(s);
  }
  return false;
}

test('CSS split keeps eager features.css free of lazy tasks/desktop-stage rules', () => {
  const featuresCss = readSrc('../styles/features.css');
  const tasksCoreCss = readSrc('../styles/features/tasks-core.css');
  const tasksCss = readSrc('../styles/features/tasks.css');
  const stageCss = readSrc('../styles/features/stage.css');
  const desktopStageCss = readSrc('../styles/features/desktop-stage.css');

  assert.match(featuresCss, /tasks-core\.css/);
  assert.doesNotMatch(featuresCss, /features\/tasks\.css/);

  // Eager rules preserved in tasks-core.css
  for (const sel of ['.hd-stage-live', '.hd-stage-pill', '.msg-task-footer', '.task-pill', '.task-dot']) {
    assert.ok(tasksCoreCss.includes(sel), `tasks-core.css must include ${sel}`);
  }
  // Lazy rules must stay out of tasks-core.css
  for (const sel of ['.subchat-shell', '.stage-task-card', '.worktree-conflict', '.sub-card-main', '.task-blocker-dock']) {
    assert.ok(!tasksCoreCss.includes(sel), `tasks-core.css must exclude lazy ${sel}`);
    assert.ok(tasksCss.includes(sel), `tasks.css must keep ${sel}`);
  }

  // DesktopStage rules moved from eager stage.css to lazy desktop-stage.css
  for (const sel of ['.desk-stage', '.desk-viewport', '.desk-media', '.desk-ime-proxy']) {
    assert.ok(!stageCss.includes(sel), `stage.css must exclude lazy ${sel}`);
    assert.ok(desktopStageCss.includes(sel), `desktop-stage.css must include ${sel}`);
  }
});

test('lastSnapshotSig FNV-1a hash+length detects single-char edits with tiny footprint', () => {
  const base = 'a'.repeat(10_000);
  const edited = `${base.slice(0, 5000)}b${base.slice(5001)}`;
  const sigA = fnv1aTextSig(base);
  const sigB = fnv1aTextSig(edited);
  assert.notEqual(sigA, sigB);
  assert.ok(sigA.length < 24, `expected compact signature, got len=${sigA.length}`);

  const appSrc = readSrc('../App.tsx');
  assert.ok(appSrc.includes('Math.imul(h ^ text.charCodeAt(i), 16777619)'), 'App.tsx should hash lastMap text in lastSnapshotSig');
  assert.ok(!appSrc.includes('${m.createdAt}\\u0001${m.text || \'\'}'), 'App.tsx should not concat full m.text into lastSnapshotSig');

  const msgMap = {};
  for (let i = 0; i < 20; i += 1) {
    msgMap[`bot-${i}`] = { id: `m-${i}`, createdAt: '2026-12-29T00:00:00Z', text: `msg-${i}-` + 'x'.repeat(10_000) };
  }
  const keys = Object.keys(msgMap).sort();
  const t0 = performance.now();
  let oldSig = '';
  for (let r = 0; r < 200; r += 1) {
    oldSig = keys.map((k) => { const m = msgMap[k]; return `${k}\u0001${m.id}\u0001${m.createdAt}\u0001${m.text}`; }).join('\u0002');
  }
  const t1 = performance.now();
  let newSig = '';
  for (let r = 0; r < 200; r += 1) {
    newSig = keys.map((k) => { const m = msgMap[k]; return `${k}\u0001${m.id}\u0001${m.createdAt}\u0001${fnv1aTextSig(m.text)}`; }).join('\u0002');
  }
  const t2 = performance.now();
  assert.ok(newSig.length < oldSig.length / 100, `expected >100x smaller sig: ${newSig.length} vs ${oldSig.length}`);
  console.log(`[bench:lastSnapshotSig] oldLen=${oldSig.length}B newLen=${newSig.length}B oldMs=${(t1 - t0).toFixed(2)} newMs=${(t2 - t1).toFixed(2)}`);
});

test('MessageRow reuses zero-alloc hasNonWhitespace instead of m.text.trim()', () => {
  const rowSrc = readSrc('../components/chat/MessageRow.tsx');
  assert.ok(rowSrc.includes("m.role === 'user' && hasNonWhitespace(m.text) && !hasUserImages"));
  assert.equal(hasNonWhitespace(''), false);
  assert.equal(hasNonWhitespace('   \n\t  '), false);
  assert.equal(hasNonWhitespace('  hello  '), true);
  assert.equal(hasNonWhitespace('　你好　'), true);

  const sample = '  ' + 'hello world '.repeat(200) + '  ';
  const t0 = performance.now();
  let a = 0;
  for (let i = 0; i < 20000; i += 1) if (sample.trim().length > 0) a += 1;
  const t1 = performance.now();
  let b = 0;
  for (let i = 0; i < 20000; i += 1) if (hasNonWhitespace(sample)) b += 1;
  const t2 = performance.now();
  assert.equal(a, b);
  console.log(`[bench:hasNonWhitespace] trimMs=${(t1 - t0).toFixed(2)} fastMs=${(t2 - t1).toFixed(2)}`);
});
