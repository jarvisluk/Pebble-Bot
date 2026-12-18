import assert from 'node:assert/strict';
import test from 'node:test';
import { performance } from 'node:perf_hooks';

import {
  installedHarnesses,
  harnessDisplayLabel,
  harnessSelectionLabel,
  parseCustomAcpEnv,
} from './harnesses.ts';
import {
  isValidProjectId,
  slugifyProjectId,
  countProjectBranches,
  countProjectTags,
  collectProjectRefs,
} from './projects.ts';
import {
  parseHashRoute,
  VALID_SETTINGS_TABS,
  VALID_BOT_PANELS,
  VALID_BOT_STAGE_KINDS,
  VALID_SCROLL_POSITIONS,
} from './hashRoute.ts';
import {
  safeHttpsUrl,
  withProtocolQuery,
  CLIENT_PROTOCOL,
} from './api.ts';
import {
  isRemoteMacPlatform,
  shouldCaptureSystemShortcut,
  translateDesktopShortcutEvent,
  normalizeKeyMapMode,
} from '../components/desktop/desktopShortcutMapper.ts';
import {
  collectSearchHighlightSpans,
} from '../components/chat/useSearchHighlight.ts';
import {
  pebbleParams,
  pebbleFrame,
  createPebbleEyeAttrCache,
  syncPebbleEyeAttributes,
} from './pebbleAvatar.ts';
import {
  hitPosition,
  splitHighlight,
  countNewSince,
} from './chatSearch.ts';

function benchMs(fn, iterations) {
  for (let w = 0; w < Math.min(25, iterations); w += 1) fn(w);
  const t0 = performance.now();
  for (let i = 0; i < iterations; i += 1) fn(i);
  return performance.now() - t0;
}

// ---------------------------------------------------------------------------
// 1. harnesses.ts: WeakMap SettingsData index + single-pass parseCustomAcpEnv
// ---------------------------------------------------------------------------

function baselineInstalledHarnesses(settings) {
  const harnesses = settings?.harnesses;
  if (!harnesses || harnesses.length === 0) return [];
  const out = [];
  for (let i = 0; i < harnesses.length; i += 1) {
    const h = harnesses[i];
    if (h && (h.installed === true || Boolean(h.meshInstalledPeers && h.meshInstalledPeers.length > 0))) {
      out.push(h);
    }
  }
  return out;
}

function baselineHarnessDisplayLabel(id, settings) {
  const key = (id || '').trim();
  if (!key) return '';
  const harnesses = settings?.harnesses;
  if (harnesses) {
    for (let i = 0; i < harnesses.length; i += 1) {
      if (harnesses[i].id === key) {
        if (harnesses[i].label) return harnesses[i].label;
        break;
      }
    }
  }
  const custom = settings?.customHarnesses;
  if (custom) {
    for (let i = 0; i < custom.length; i += 1) {
      if (custom[i].id === key) {
        const lbl = custom[i].label;
        if (lbl) return lbl;
        break;
      }
    }
  }
  return key;
}

function baselineHarnessSelectionLabel(id, settings, notInstalledText) {
  if (!id) return notInstalledText;
  let h;
  const harnesses = settings?.harnesses;
  if (harnesses) {
    for (let i = 0; i < harnesses.length; i += 1) {
      if (harnesses[i].id === id) { h = harnesses[i]; break; }
    }
  }
  let label = h?.label || '';
  if (!label) {
    const custom = settings?.customHarnesses;
    if (custom) {
      for (let i = 0; i < custom.length; i += 1) {
        if (custom[i].id === id) { label = custom[i].label || ''; break; }
      }
    }
  }
  const resolved = label || id;
  const avail = Boolean(h && (h.installed === true || Boolean(h.meshInstalledPeers && h.meshInstalledPeers.length > 0)));
  return avail ? resolved : `${resolved} (${notInstalledText})`;
}

function baselineParseCustomAcpEnv(raw) {
  const out = {};
  for (const line of raw.split(/\r?\n/)) {
    const trimmed = line.trim();
    if (!trimmed || trimmed.startsWith('#')) continue;
    const eq = trimmed.indexOf('=');
    if (eq <= 0) continue;
    const key = trimmed.slice(0, eq).trim();
    if (!key) continue;
    out[key] = trimmed.slice(eq + 1);
  }
  return out;
}

test('R18 harnesses: WeakMap index + single-pass parseCustomAcpEnv equivalence & benchmark', () => {
  const harnesses = [];
  const customHarnesses = [];
  for (let i = 0; i < 40; i += 1) {
    harnesses.push({
      id: `harness-${i}`,
      label: i === 38 ? '' : `Harness ${i}`,
      installed: i % 3 === 0,
      meshInstalledPeers: i % 5 === 0 ? ['peer-a'] : [],
    });
  }
  for (let i = 0; i < 16; i += 1) {
    customHarnesses.push({
      id: i === 0 ? 'harness-38' : `custom-${i}`,
      label: `Custom Label ${i}`,
    });
  }
  const settings = { harnesses, customHarnesses };

  // Equivalence checks
  assert.deepEqual(installedHarnesses(settings), baselineInstalledHarnesses(settings));
  assert.equal(installedHarnesses(settings), installedHarnesses(settings), 'stable cached array ref');
  for (const id of ['', '  harness-0 ', 'harness-38', 'harness-39', 'custom-15', 'missing-id']) {
    assert.equal(harnessDisplayLabel(id, settings), baselineHarnessDisplayLabel(id, settings));
    assert.equal(
      harnessSelectionLabel(id, settings, 'Not installed'),
      baselineHarnessSelectionLabel(id, settings, 'Not installed')
    );
  }

  // In-place array mutation invalidates cache via length check
  const beforeCount = installedHarnesses(settings).length;
  harnesses.push({ id: 'harness-new', label: 'New', installed: true });
  assert.equal(installedHarnesses(settings).length, beforeCount + 1);
  assert.equal(harnessDisplayLabel('harness-new', settings), 'New');

  const envSample = Array.from({ length: 40 }, (_, i) =>
    i % 5 === 0 ? `# comment ${i}` : `  ENV_KEY_${i} = value_${i}=extra  `
  ).join('\r\n');
  assert.deepEqual(parseCustomAcpEnv(envSample), baselineParseCustomAcpEnv(envSample));

  // Benchmark: repeated label + installed lookups across 50k render calls
  const queryIds = ['harness-39', 'harness-38', 'custom-15', 'missing-id', 'harness-20'];
  const baseMs = benchMs((i) => {
    const id = queryIds[i % queryIds.length];
    baselineHarnessDisplayLabel(id, settings);
    baselineHarnessSelectionLabel(id, settings, 'Not installed');
    baselineInstalledHarnesses(settings);
  }, 20000);
  const optMs = benchMs((i) => {
    const id = queryIds[i % queryIds.length];
    harnessDisplayLabel(id, settings);
    harnessSelectionLabel(id, settings, 'Not installed');
    installedHarnesses(settings);
  }, 20000);
  console.log(`[R18 bench] harnesses lookup+installed (20k): before=${baseMs.toFixed(2)}ms after=${optMs.toFixed(2)}ms (${(baseMs / Math.max(optMs, 0.01)).toFixed(1)}x)`);
});

// ---------------------------------------------------------------------------
// 2. projects.ts: WeakMap MirrorMetricsCache + zero-regex slugifyProjectId
// ---------------------------------------------------------------------------

const BASELINE_PROJECT_ID_RE = /^[a-zA-Z0-9][a-zA-Z0-9._-]{0,63}$/;
function baselineIsValidProjectId(raw) {
  const id = raw;
  if (!id || id !== id.trim()) return false;
  if (!BASELINE_PROJECT_ID_RE.test(id)) return false;
  const lower = id.toLowerCase();
  if (id.includes('..') || id.endsWith('.') || lower.endsWith('.git') || lower.endsWith('.lock')) return false;
  return true;
}
function baselineSlugifyProjectId(rawName) {
  let lower = rawName.trim().toLowerCase();
  if (lower.endsWith('.git')) lower = lower.slice(0, -4);
  let out = '';
  let prevDash = false;
  for (const ch of lower) {
    const isAlnum = (ch >= 'a' && ch <= 'z') || (ch >= '0' && ch <= '9');
    if (isAlnum) { out += ch; prevDash = false; }
    else if (out.length > 0 && !prevDash) { out += '-'; prevDash = true; }
  }
  let slug = out.replace(/^[-_.]+|[-_.]+$/g, '');
  if (slug.length > 64) slug = slug.slice(0, 64).replace(/[-_.]+$/g, '');
  if (!slug || !baselineIsValidProjectId(slug)) return '';
  return slug;
}
function baselineCountProjectBranches(mirror) {
  if (!mirror) return 0;
  const names = new Set();
  for (const c of mirror.comparisons || []) if (c.branch) names.add(c.branch);
  for (const b of mirror.upstream?.branches || []) if (b.name) names.add(b.name);
  for (const n of mirror.nodes || []) for (const b of n.branches || []) if (b.name) names.add(b.name);
  return names.size;
}
function baselineCountProjectTags(mirror) {
  if (!mirror) return 0;
  const names = new Set();
  for (const tag of mirror.upstream?.tags || []) if (tag.name) names.add(tag.name);
  for (const n of mirror.nodes || []) for (const tag of n.tags || []) if (tag.name) names.add(tag.name);
  return names.size;
}
function baselineCollectProjectRefs(mirror) {
  if (!mirror) return [];
  const seen = new Set();
  const out = [];
  for (const b of mirror.upstream?.branches || []) {
    if (!b.fullRef || seen.has(b.fullRef)) continue;
    seen.add(b.fullRef);
    out.push({ fullRef: b.fullRef, label: `upstream/${b.name}`, group: 'upstream', branch: b.name, sha: b.sha, shortSha: b.shortSha || b.sha.slice(0, 7) });
  }
  for (const n of mirror.nodes || []) {
    for (const b of n.branches || []) {
      if (!b.fullRef || seen.has(b.fullRef)) continue;
      seen.add(b.fullRef);
      out.push({ fullRef: b.fullRef, label: `${n.nodeId}/${b.name}`, group: 'node', nodeId: n.nodeId, branch: b.name, sha: b.sha, shortSha: b.shortSha || b.sha.slice(0, 7) });
    }
    for (const w of n.wipRefs || []) {
      if (!w.fullRef || seen.has(w.fullRef)) continue;
      seen.add(w.fullRef);
      out.push({ fullRef: w.fullRef, label: `${n.nodeId}/wip/${w.name}`, group: 'wip', nodeId: n.nodeId, branch: w.name, sha: w.sha, shortSha: w.shortSha || w.sha.slice(0, 7) });
    }
  }
  return out;
}

test('R18 projects: MirrorMetricsCache + slugifyProjectId equivalence & benchmark', () => {
  const idCases = [
    'pebble-bot', '  pebble-bot', 'pebble.git', 'pebble.GIT', 'pebble.lock',
    'a..b', 'a.', '', 'A_B-1.2', 'a'.repeat(65),
  ];
  for (const c of idCases) {
    assert.equal(isValidProjectId(c), baselineIsValidProjectId(c), `isValidProjectId(${c})`);
  }
  const slugCases = [
    '  My Repo Name.GIT  ',
    '---hello___world---',
    '中文 / Project 🚀 2026.git',
    '   ',
    '!!!',
    `${'ab-'.repeat(30)}tail`,
    'a'.repeat(63) + '!b',
  ];
  for (const c of slugCases) {
    assert.equal(slugifyProjectId(c), baselineSlugifyProjectId(c), `slugifyProjectId(${c})`);
  }

  const mirror = {
    comparisons: Array.from({ length: 24 }, (_, i) => ({ branch: `feat/branch-${i}` })),
    upstream: {
      branches: Array.from({ length: 24 }, (_, i) => ({
        name: `feat/branch-${i}`,
        fullRef: `refs/upstream/heads/feat/branch-${i}`,
        sha: `abcdef1234567890${i}`,
      })),
      tags: Array.from({ length: 30 }, (_, i) => ({ name: `v0.1.${i}` })),
    },
    nodes: Array.from({ length: 5 }, (_, n) => ({
      nodeId: `node-${n}`,
      branches: Array.from({ length: 16 }, (_, i) => ({
        name: `feat/branch-${i}`,
        fullRef: `refs/nodes/node-${n}/heads/feat/branch-${i}`,
        sha: `1234567890abcdef${n}${i}`,
      })),
      wipRefs: Array.from({ length: 4 }, (_, i) => ({
        name: `wip-${i}`,
        fullRef: `refs/nodes/node-${n}/wip/${i}`,
        sha: `fedcba0987654321${n}${i}`,
      })),
      tags: Array.from({ length: 20 }, (_, i) => ({ name: `v0.1.${i}` })),
    })),
  };

  assert.equal(countProjectBranches(mirror), baselineCountProjectBranches(mirror));
  assert.equal(countProjectTags(mirror), baselineCountProjectTags(mirror));
  assert.deepEqual(collectProjectRefs(mirror), baselineCollectProjectRefs(mirror));
  assert.equal(collectProjectRefs(mirror), collectProjectRefs(mirror), 'stable cached refs array');

  const baseMs = benchMs(() => {
    baselineCountProjectBranches(mirror);
    baselineCountProjectTags(mirror);
    baselineCollectProjectRefs(mirror);
  }, 2000);
  const optMs = benchMs(() => {
    countProjectBranches(mirror);
    countProjectTags(mirror);
    collectProjectRefs(mirror);
  }, 2000);
  console.log(`[R18 bench] projects mirror metrics (2k): before=${baseMs.toFixed(2)}ms after=${optMs.toFixed(2)}ms (${(baseMs / Math.max(optMs, 0.01)).toFixed(1)}x)`);

  const slugBaseMs = benchMs((i) => baselineSlugifyProjectId(slugCases[i % slugCases.length]), 30000);
  const slugOptMs = benchMs((i) => slugifyProjectId(slugCases[i % slugCases.length]), 30000);
  console.log(`[R18 bench] slugifyProjectId (30k): before=${slugBaseMs.toFixed(2)}ms after=${slugOptMs.toFixed(2)}ms (${(slugBaseMs / Math.max(slugOptMs, 0.01)).toFixed(1)}x)`);
});

// ---------------------------------------------------------------------------
// 3. hashRoute.ts: Precomputed Sets + zero-URLSearchParams fast path
// ---------------------------------------------------------------------------

function baselineParseHashRoute(hash) {
  if (typeof hash !== 'string') return null;
  const trimmed = hash.trim();
  if (!trimmed.startsWith('#/')) return null;
  const body = trimmed.slice(2);
  const qIdx = body.indexOf('?');
  const rawPath = (qIdx >= 0 ? body.slice(0, qIdx) : body).replace(/\/+$/, '');
  const rawQuery = qIdx >= 0 ? body.slice(qIdx + 1) : '';
  if (!rawPath) return null;
  const rawSegments = rawPath.split('/');
  const segments = [];
  for (const seg of rawSegments) {
    if (!seg) return null;
    try { segments.push(decodeURIComponent(seg)); } catch { return null; }
  }
  const params = new URLSearchParams(rawQuery);
  const getQP = (name) => {
    const direct = params.get(name);
    if (direct !== null) return direct;
    const lower = name.toLowerCase();
    for (const [k, v] of params.entries()) if (k.toLowerCase() === lower) return v;
    return null;
  };
  const parseNonEmpty = (r) => (r ? r.trim() || undefined : undefined);
  const parseTheme = (r) => {
    if (!r) return undefined;
    const v = r.trim().toLowerCase();
    return v === 'dark' || v === 'light' || v === 'system' ? v : undefined;
  };
  const parseLang = (r) => {
    if (!r) return undefined;
    const v = r.trim().toLowerCase();
    if (v === 'zh-cn') return 'zh-CN';
    if (v === 'en') return 'en';
    if (v === 'system') return 'system';
    return undefined;
  };
  const appearance = {};
  const theme = parseTheme(getQP('theme'));
  const lang = parseLang(getQP('lang'));
  if (theme !== undefined) appearance.theme = theme;
  if (lang !== undefined) appearance.lang = lang;
  const head = segments[0].toLowerCase();
  switch (head) {
    case 'chat': return segments.length === 1 ? { kind: 'chat', ...appearance } : null;
    case 'bot': {
      if (segments.length !== 2) return null;
      const botId = segments[1].trim();
      if (!botId) return null;
      const rawKind = getQP('kind');
      const explicitKind = rawKind && VALID_BOT_STAGE_KINDS.includes(rawKind.trim().toLowerCase()) ? rawKind.trim().toLowerCase() : undefined;
      const taskId = parseNonEmpty(getQP('taskId'));
      const rippleId = parseNonEmpty(getQP('rippleId'));
      const path = parseNonEmpty(getQP('path'));
      const rawScroll = getQP('scroll');
      const scroll = rawScroll && VALID_SCROLL_POSITIONS.includes(rawScroll.trim().toLowerCase()) ? rawScroll.trim().toLowerCase() : undefined;
      const stageKind = explicitKind ?? (taskId ? 'task' : rippleId ? 'ripple' : path ? 'file' : undefined);
      const rawPanel = getQP('panel');
      const hasExplicitPanel = Boolean(rawPanel && rawPanel.trim());
      const panel = hasExplicitPanel ? (VALID_BOT_PANELS.includes(rawPanel.trim().toLowerCase()) ? rawPanel.trim().toLowerCase() : 'chat') : stageKind ? 'stage' : 'chat';
      const route = { kind: 'bot', botId, panel, ...appearance };
      if (stageKind !== undefined) route.stageKind = stageKind;
      if (taskId !== undefined) route.taskId = taskId;
      if (rippleId !== undefined) route.rippleId = rippleId;
      if (path !== undefined) route.path = path;
      if (scroll !== undefined) route.scroll = scroll;
      return route;
    }
    case 'settings': {
      if (segments.length === 1) return { kind: 'settings', tab: 'general', ...appearance };
      if (segments.length === 2) {
        const tab = segments[1].trim().toLowerCase();
        return VALID_SETTINGS_TABS.includes(tab) ? { kind: 'settings', tab, ...appearance } : null;
      }
      return null;
    }
    case 'close-settings': return segments.length === 1 ? { kind: 'close-settings', ...appearance } : null;
    case 'create-bot': return segments.length === 1 ? { kind: 'create-bot', ...appearance } : null;
    case 'desktop': {
      if (segments.length !== 1) return null;
      const target = (getQP('target') || '').trim();
      const botId = (getQP('bot') || '').trim();
      const route = { kind: 'desktop', ...appearance };
      if (target) route.target = target;
      if (botId) route.botId = botId;
      return route;
    }
    case 'appearance': return segments.length === 1 ? { kind: 'appearance', ...appearance } : null;
    default: return null;
  }
}

test('R18 hashRoute: single-pass query map + Set lookups equivalence & benchmark', () => {
  const routes = [
    '#/chat',
    '#/bot/alpha',
    '#/bot/alpha?panel=stage&kind=task&taskId=Task_123&theme=dark&lang=zh-CN',
    '#/bot/my%20bot?TASKID=KeepCase&Scroll=BOTTOM',
    '#/bot/alpha?path=src%2Fmain.ts&panel=files',
    '#/settings/projects?theme=light',
    '#/desktop?target=mac-mini&bot=alpha',
    '#/bot/alpha?foo=1&bar=2&baz=3',
    '#/invalid/route',
  ];
  for (const r of routes) {
    assert.deepEqual(parseHashRoute(r), baselineParseHashRoute(r), `parseHashRoute(${r})`);
  }

  const baseMs = benchMs((i) => baselineParseHashRoute(routes[i % routes.length]), 30000);
  const optMs = benchMs((i) => parseHashRoute(routes[i % routes.length]), 30000);
  console.log(`[R18 bench] parseHashRoute (30k): before=${baseMs.toFixed(2)}ms after=${optMs.toFixed(2)}ms (${(baseMs / Math.max(optMs, 0.01)).toFixed(1)}x)`);
});

// ---------------------------------------------------------------------------
// 4. api.ts: safeHttpsUrl bounded cache + withProtocolQuery fast path
// ---------------------------------------------------------------------------

const BASELINE_CTRL_RE = /[\u0000-\u001f\u007f]/;
const BASELINE_HTTPS_RE = /^https:\/\//i;
function baselineSafeHttpsUrl(raw) {
  const s = (raw ?? '').trim();
  if (!s || BASELINE_CTRL_RE.test(s) || !BASELINE_HTTPS_RE.test(s)) return '';
  try {
    const u = new URL(s);
    if (u.protocol !== 'https:' || !u.hostname || u.username || u.password) return '';
    return u.toString();
  } catch {
    return '';
  }
}
function baselineWithProtocolQuery(rawUrl, protocol = CLIENT_PROTOCOL) {
  const hashIdx = rawUrl.indexOf('#');
  const base = hashIdx >= 0 ? rawUrl.slice(0, hashIdx) : rawUrl;
  const hash = hashIdx >= 0 ? rawUrl.slice(hashIdx) : '';
  const queryIdx = base.indexOf('?');
  if (queryIdx < 0) return `${base}?proto=${protocol}${hash}`;
  const pathPart = base.slice(0, queryIdx);
  const params = new URLSearchParams(base.slice(queryIdx + 1));
  params.set('proto', String(protocol));
  return `${pathPart}?${params.toString()}${hash}`;
}

test('R18 api: safeHttpsUrl cache + withProtocolQuery fast path equivalence & benchmark', () => {
  const urlCases = [
    'https://github.com/pebble-ai/bot-hub/releases/tag/v0.2.310',
    'HTTPS://EXAMPLE.COM/path?a=1&b=2#frag',
    'http://insecure.example.com',
    'https://user:pass@example.com/secret',
    'https://example.com/\x00bad',
    'javascript:alert(1)',
    '',
    null,
  ];
  for (const u of urlCases) {
    assert.equal(safeHttpsUrl(u), baselineSafeHttpsUrl(u), `safeHttpsUrl(${String(u)})`);
  }

  const protoCases = [
    '/api/events',
    '/api/events?botId=alpha&limit=200',
    '/api/events?botId=alpha&proto=1#live',
    '/api/events?',
    '/api/events?q=hello+world&bare',
    '/api/events?a=1&&b=2',
    '/api/bots/b1/messages?limit=200&afterId=msg_99',
  ];
  for (const u of protoCases) {
    assert.equal(withProtocolQuery(u, 2), baselineWithProtocolQuery(u, 2), `withProtocolQuery(${u})`);
  }

  const hotUrls = [
    'https://github.com/pebble-ai/bot-hub/releases/tag/v0.2.310',
    'https://docs.pebble.dev/guide/mesh',
    'https://example.com/path/to/resource?id=42',
    'http://rejected.example.com',
  ];
  const safeBaseMs = benchMs((i) => baselineSafeHttpsUrl(hotUrls[i % hotUrls.length]), 40000);
  const safeOptMs = benchMs((i) => safeHttpsUrl(hotUrls[i % hotUrls.length]), 40000);
  console.log(`[R18 bench] safeHttpsUrl (40k): before=${safeBaseMs.toFixed(2)}ms after=${safeOptMs.toFixed(2)}ms (${(safeBaseMs / Math.max(safeOptMs, 0.01)).toFixed(1)}x)`);

  const hotProtoUrls = [
    '/api/bots/alpha/messages?limit=200&afterId=msg_99',
    '/api/events?botId=alpha&since=1700000000',
    '/api/tasks/t1/events?afterSeq=42&limit=100#tail',
  ];
  const pqBaseMs = benchMs((i) => baselineWithProtocolQuery(hotProtoUrls[i % hotProtoUrls.length], 2), 40000);
  const pqOptMs = benchMs((i) => withProtocolQuery(hotProtoUrls[i % hotProtoUrls.length], 2), 40000);
  console.log(`[R18 bench] withProtocolQuery (40k): before=${pqBaseMs.toFixed(2)}ms after=${pqOptMs.toFixed(2)}ms (${(pqBaseMs / Math.max(pqOptMs, 0.01)).toFixed(1)}x)`);
});

// ---------------------------------------------------------------------------
// 5. desktopShortcutMapper.ts: unmodified key fast path & canonical platforms
// ---------------------------------------------------------------------------

const BASELINE_MAC_KEYS = new Set([
  'a', 'c', 'v', 'x', 'z', 'y', 's', 'f', 'g', 'p', 'r', 't', 'w', 'n', 'o', 'l', 'k', 'b', 'i', 'u', '+', '-', '=', '0', '/', '[', ']',
]);
const BASELINE_WORD_NAV = new Set(['ArrowLeft', 'ArrowRight', 'Backspace', 'Delete']);
const BASELINE_SYS_PRIMARY = new Set(['t', 'w', 'n', 'r', 'l', 'q', 'tab']);
const BASELINE_SYS_FN = new Set(['F5', 'F11', 'F12']);

function baselineIsRemoteMacPlatform(p) {
  const n = (p || '').trim().toLowerCase();
  return n === 'darwin' || n === 'macos' || n === 'mac';
}
function baselineShouldCaptureSystemShortcut(ev, captureShortcuts, clientIsMac) {
  if (captureShortcuts) return true;
  const key = ev.key || '';
  if (BASELINE_SYS_FN.has(key)) return false;
  const primary = clientIsMac ? Boolean(ev.meta) && !ev.ctrl && !ev.alt : Boolean(ev.ctrl) && !ev.meta && !ev.alt;
  if (primary && BASELINE_SYS_PRIMARY.has(key.toLowerCase())) return false;
  if (ev.alt && !ev.ctrl && !ev.meta && key === 'Tab') return false;
  return true;
}
function baselineTranslateDesktopShortcutEvent(ev, clientIsMac, remotePlatform, modeOrEnabled) {
  const mode = normalizeKeyMapMode(modeOrEnabled);
  if (mode === 'raw') return ev;
  const { key } = ev;
  const ctrl = !!ev.ctrl;
  const alt = !!ev.alt;
  const meta = !!ev.meta;
  if (mode === 'swap_cmd_ctrl') {
    if (key === 'Meta') return { ...ev, key: 'Control', code: ev.code === 'MetaRight' ? 'ControlRight' : 'ControlLeft', ctrl: ev.kind === 'keyup' ? false : true, meta: false };
    if (key === 'Control') return { ...ev, key: 'Meta', code: ev.code === 'ControlRight' ? 'MetaRight' : 'MetaLeft', ctrl: false, meta: ev.kind === 'keyup' ? false : true };
    if (!key) return ev;
    if (ctrl !== meta) {
      const isModOnly = key === 'Alt' || key === 'Shift';
      const atomicKind = !isModOnly && ev.kind === 'keydown' && meta ? 'key' : ev.kind;
      return { ...ev, kind: atomicKind, ctrl: meta, meta: ctrl };
    }
    return ev;
  }
  const trimmed = (remotePlatform || '').trim();
  if (!trimmed) return ev;
  if (!key || key === 'Meta' || key === 'Control' || key === 'Alt' || key === 'Shift') return ev;
  const remoteIsMac = baselineIsRemoteMacPlatform(trimmed);
  if (clientIsMac && !remoteIsMac) {
    if (meta && !ctrl && !alt) {
      const atomicKind = ev.kind === 'keydown' ? 'key' : ev.kind;
      if (key === 'ArrowLeft') return { ...ev, kind: atomicKind, key: 'Home', code: 'Home', meta: false };
      if (key === 'ArrowRight') return { ...ev, kind: atomicKind, key: 'End', code: 'End', meta: false };
      if (key === 'ArrowUp') return { ...ev, kind: atomicKind, key: 'Home', code: 'Home', ctrl: true, meta: false };
      if (key === 'ArrowDown') return { ...ev, kind: atomicKind, key: 'End', code: 'End', ctrl: true, meta: false };
      if (key === 'Tab') return { ...ev, kind: atomicKind, alt: true, meta: false };
      return { ...ev, kind: atomicKind, ctrl: true, meta: false };
    }
    if (alt && !ctrl && !meta && BASELINE_WORD_NAV.has(key)) {
      return { ...ev, kind: ev.kind === 'keydown' ? 'key' : ev.kind, ctrl: true, alt: false };
    }
    return ev;
  }
  if (!clientIsMac && remoteIsMac && ctrl && !meta && !alt) {
    const atomicKind = ev.kind === 'keydown' ? 'key' : ev.kind;
    if (BASELINE_WORD_NAV.has(key)) return { ...ev, kind: atomicKind, alt: true, ctrl: false };
    if (BASELINE_MAC_KEYS.has(key.toLowerCase())) return { ...ev, kind: atomicKind, meta: true, ctrl: false };
  }
  return ev;
}

test('R18 desktopShortcutMapper: unmodified keystroke fast path equivalence & benchmark', () => {
  const events = [
    { kind: 'keydown', key: 'a', code: 'KeyA' },
    { kind: 'keyup', key: 'e', code: 'KeyE', shift: true },
    { kind: 'keydown', key: 'Enter', code: 'Enter' },
    { kind: 'keydown', key: 'F5', code: 'F5' },
    { kind: 'keydown', key: 'Meta', code: 'MetaLeft' },
    { kind: 'keyup', key: 'Control', code: 'ControlRight' },
    { kind: 'keydown', key: 'c', code: 'KeyC', meta: true },
    { kind: 'keydown', key: 'C', code: 'KeyC', ctrl: true },
    { kind: 'keydown', key: 'Tab', code: 'Tab', alt: true },
    { kind: 'keydown', key: 'ArrowLeft', code: 'ArrowLeft', meta: true },
    { kind: 'keydown', key: 'Backspace', code: 'Backspace', alt: true },
  ];
  const platforms = ['linux', 'darwin', 'windows', '  MacOS ', ''];
  const modes = ['auto', 'swap_cmd_ctrl', 'raw'];
  for (const p of platforms) {
    assert.equal(isRemoteMacPlatform(p), baselineIsRemoteMacPlatform(p));
    for (const ev of events) {
      for (const clientIsMac of [true, false]) {
        assert.equal(
          shouldCaptureSystemShortcut(ev, false, clientIsMac),
          baselineShouldCaptureSystemShortcut(ev, false, clientIsMac)
        );
        for (const mode of modes) {
          assert.deepEqual(
            translateDesktopShortcutEvent(ev, clientIsMac, p, mode),
            baselineTranslateDesktopShortcutEvent(ev, clientIsMac, p, mode)
          );
        }
      }
    }
  }

  // Realistic remote typing stream: ~95% unmodified keys + 5% shortcuts
  const stream = Array.from({ length: 20 }, (_, i) =>
    i === 19
      ? { kind: 'keydown', key: 'c', code: 'KeyC', meta: true }
      : { kind: i % 2 === 0 ? 'keydown' : 'keyup', key: String.fromCharCode(97 + (i % 26)), code: 'KeyA' }
  );
  const baseMs = benchMs((i) => {
    const ev = stream[i % stream.length];
    baselineShouldCaptureSystemShortcut(ev, false, true);
    baselineTranslateDesktopShortcutEvent(ev, true, 'linux', 'auto');
  }, 100000);
  const optMs = benchMs((i) => {
    const ev = stream[i % stream.length];
    shouldCaptureSystemShortcut(ev, false, true);
    translateDesktopShortcutEvent(ev, true, 'linux', 'auto');
  }, 100000);
  console.log(`[R18 bench] desktopShortcutMapper typing stream (100k): before=${baseMs.toFixed(2)}ms after=${optMs.toFixed(2)}ms (${(baseMs / Math.max(optMs, 0.01)).toFixed(1)}x)`);
});

// ---------------------------------------------------------------------------
// 6. useSearchHighlight.ts: zero-alloc ASCII scan in collectSearchHighlightSpans
// ---------------------------------------------------------------------------

function makeFakeDoc(textValues) {
  const nodes = textValues.map((v, i) => ({ id: i, nodeType: 3, nodeValue: v }));
  return {
    createTreeWalker(_root, _whatToShow, filter) {
      let idx = -1;
      return {
        nextNode() {
          while (++idx < nodes.length) {
            if (filter.acceptNode(nodes[idx]) === 1) return nodes[idx];
          }
          return null;
        },
      };
    },
  };
}

function baselineCollectSearchHighlightSpans(root, normalizedQuery, maxRanges, doc) {
  const qLen = normalizedQuery.length;
  if (qLen === 0 || maxRanges <= 0) return [];
  const matches = [];
  const walker = doc.createTreeWalker(root, 5, {
    acceptNode(node) {
      if (node.nodeType === 1) return 3;
      const val = node.nodeValue;
      return val && val.length >= qLen ? 1 : 3;
    },
  });
  for (let node = walker.nextNode(); node; node = walker.nextNode()) {
    const val = node.nodeValue;
    if (!val || val.length < qLen) continue;
    const lower = val.toLowerCase();
    const firstIdx = lower.indexOf(normalizedQuery);
    if (firstIdx >= 0) matches.push({ node, lower, firstIdx });
  }
  const spans = [];
  for (let i = matches.length - 1; i >= 0 && spans.length < maxRanges; i -= 1) {
    const { node, lower, firstIdx } = matches[i];
    let idx = firstIdx;
    while (idx >= 0 && spans.length < maxRanges) {
      spans.push({ node, start: idx, end: idx + qLen });
      idx = lower.indexOf(normalizedQuery, idx + qLen);
    }
  }
  return spans;
}

test('R18 useSearchHighlight: WeakMap lowerTextCache equivalence (incl. mutation & Unicode) & benchmark', () => {
  const edgeTexts = [
    'Hello WORLD world!',
    'No match in this ASCII paragraph at all.',
    'Temperature 300\u212A kelvin and K',
    '中文搜索测试 Keyword 在这里',
  ];
  const d1 = makeFakeDoc(edgeTexts);
  const d2 = makeFakeDoc(edgeTexts);
  for (const q of ['world', 'k', 'keyword', '搜索']) {
    assert.deepEqual(
      collectSearchHighlightSpans({}, q, 400, d1).map((s) => [s.node.id, s.start, s.end]),
      baselineCollectSearchHighlightSpans({}, q, 400, d2).map((s) => [s.node.id, s.start, s.end]),
      `collectSearchHighlightSpans(${q})`
    );
  }

  // Mutation invalidation: if a live text node's nodeValue changes, cache updates
  const liveNode = { id: 0, nodeType: 3, nodeValue: 'Initial Alpha Text' };
  const liveDoc = {
    createTreeWalker() {
      let done = false;
      return { nextNode() { if (done) return null; done = true; return liveNode; } };
    },
  };
  assert.equal(collectSearchHighlightSpans({}, 'alpha', 400, liveDoc).length, 1);
  liveNode.nodeValue = 'Updated Beta Text';
  assert.equal(collectSearchHighlightSpans({}, 'alpha', 400, liveDoc).length, 0);
  assert.equal(collectSearchHighlightSpans({}, 'beta', 400, liveDoc).length, 1);

  // Realistic incremental search typing across the SAME thread DOM (250 text nodes, ~1KB each)
  const filler = 'export function handleRequest(ctx: Context, payload: Record<string, unknown>): Promise<Response> { return dispatch(ctx, payload); }\n'.repeat(8);
  const threadTexts = Array.from({ length: 250 }, (_, i) =>
    i % 50 === 0 ? `${filler}Found TargetNeedle here and targetneedle again.` : `${filler}Node_${i}`
  );
  const sharedDocBase = makeFakeDoc(threadTexts);
  const sharedDocOpt = makeFakeDoc(threadTexts);
  const typingQueries = ['t', 'ta', 'tar', 'targ', 'targe', 'target', 'targetn', 'targetne', 'targetnee', 'targetneed', 'targetneedl', 'targetneedle'];
  const baseMs = benchMs((i) => {
    baselineCollectSearchHighlightSpans({}, typingQueries[i % typingQueries.length], 400, sharedDocBase);
  }, 150);
  const optMs = benchMs((i) => {
    collectSearchHighlightSpans({}, typingQueries[i % typingQueries.length], 400, sharedDocOpt);
  }, 150);
  console.log(`[R18 bench] collectSearchHighlightSpans incremental typing (150x250KB): before=${baseMs.toFixed(2)}ms after=${optMs.toFixed(2)}ms (${(baseMs / Math.max(optMs, 0.01)).toFixed(1)}x)`);
});

// ---------------------------------------------------------------------------
// 7. pebbleAvatar.ts: attribute diffing in syncPebbleEyeAttributes at 60fps
// ---------------------------------------------------------------------------

function baselineApplyEye(el, eye) {
  el.setAttribute('x', eye.x.toFixed(2));
  el.setAttribute('y', eye.y.toFixed(2));
  el.setAttribute('width', eye.width.toFixed(2));
  el.setAttribute('height', eye.height.toFixed(2));
  el.setAttribute('rx', eye.rx.toFixed(2));
  el.setAttribute('transform', `rotate(${eye.lean.toFixed(2)} ${eye.cx.toFixed(2)} ${eye.cy.toFixed(2)})`);
}

test('R18 pebbleAvatar: syncPebbleEyeAttributes exact DOM parity + 60fps setAttribute reduction', () => {
  const params = pebbleParams('bot-r18-perf');
  const gaze = { k: 0, gx: 0, gy: 0, eye: 1 };
  const frames = [];
  for (let i = 0; i < 180; i += 1) {
    frames.push(pebbleFrame(params, i / 60, true, gaze, false, ''));
  }

  const baseAttrsL = {};
  const optAttrsL = {};
  let baseWrites = 0;
  let optWrites = 0;
  const baseEl = { setAttribute(k, v) { baseAttrsL[k] = v; baseWrites += 1; } };
  const optEl = { setAttribute(k, v) { optAttrsL[k] = v; optWrites += 1; } };
  const cache = createPebbleEyeAttrCache();

  for (let i = 0; i < frames.length; i += 1) {
    baselineApplyEye(baseEl, frames[i].eyes[0]);
    syncPebbleEyeAttributes(optEl, frames[i].eyes[0], cache);
    assert.deepEqual(optAttrsL, baseAttrsL, `frame ${i} exact attribute parity`);
  }
  assert.ok(optWrites < baseWrites * 0.65, `expected >=35% fewer setAttribute calls (got ${optWrites} vs ${baseWrites})`);

  // Benchmark over 180-frame animation loop
  const noopEl = { setAttribute() {} };
  const baseMs = benchMs(() => {
    for (let i = 0; i < frames.length; i += 1) {
      baselineApplyEye(noopEl, frames[i].eyes[0]);
      baselineApplyEye(noopEl, frames[i].eyes[1]);
    }
  }, 400);
  const optMs = benchMs(() => {
    const cL = createPebbleEyeAttrCache();
    const cR = createPebbleEyeAttrCache();
    for (let i = 0; i < frames.length; i += 1) {
      syncPebbleEyeAttributes(noopEl, frames[i].eyes[0], cL);
      syncPebbleEyeAttributes(noopEl, frames[i].eyes[1], cR);
    }
  }, 400);
  console.log(`[R18 bench] pebbleAvatar eye sync (400x180f, writes ${baseWrites}->${optWrites}): before=${baseMs.toFixed(2)}ms after=${optMs.toFixed(2)}ms (${(baseMs / Math.max(optMs, 0.01)).toFixed(1)}x)`);
});

// ---------------------------------------------------------------------------
// 8. chatSearch.ts: splitHighlight ASCII fast path + countNewSince/hitPosition
// ---------------------------------------------------------------------------

function baselineSplitHighlight(text, query) {
  const q = query.trim().toLowerCase();
  if (!q || text.length < q.length) return [{ text, hit: false }];
  const lower = text.toLowerCase();
  const out = [];
  let pos = 0;
  for (;;) {
    const idx = lower.indexOf(q, pos);
    if (idx < 0) break;
    if (idx > pos) out.push({ text: text.slice(pos, idx), hit: false });
    out.push({ text: text.slice(idx, idx + q.length), hit: true });
    pos = idx + q.length;
  }
  if (pos < text.length) out.push({ text: text.slice(pos), hit: false });
  return out.length ? out : [{ text, hit: false }];
}

function baselineCountNewSince(baseline, messages, liveIds) {
  if (!baseline) return 0;
  let n = 0;
  for (const m of messages) {
    if (!m.id || baseline.has(m.id)) continue;
    if (liveIds && !liveIds.has(m.id)) continue;
    if (m.role === 'context_rotation' || m.role === 'internal') continue;
    n += 1;
  }
  return n;
}

test('R18 chatSearch: splitHighlight + countNewSince + hitPosition equivalence & benchmark', () => {
  const excerpts = [
    'This excerpt has no matching token anywhere in the line of text.',
    'Deploy pipeline failed at step 3 with ErrorCode and errorcode retry.',
    'Temperature 300\u212A kelvin and 中文测试',
  ];
  for (const text of excerpts) {
    for (const q of ['errorcode', 'missing', 'k', '中文']) {
      assert.deepEqual(splitHighlight(text, q), baselineSplitHighlight(text, q));
    }
  }

  const hits = Array.from({ length: 50 }, (_, i) => ({ messageId: `m${i}`, loaded: i % 2 === 0 }));
  assert.deepEqual(hitPosition(hits, 10), { index: 6, total: 25 });

  const messages = Array.from({ length: 200 }, (_, i) => ({ id: `m${i}`, role: 'assistant' }));
  const baselineSet = new Set(messages.slice(0, 150).map((m) => m.id));
  const emptyLive = new Set();
  assert.equal(countNewSince(baselineSet, messages, emptyLive), 0);
  assert.equal(countNewSince(baselineSet, messages, null), baselineCountNewSince(baselineSet, messages, null));

  const hitExcerpts = Array.from({ length: 50 }, (_, i) =>
    `Turn ${i}: Deploy pipeline failed at step ${i} with ErrorCode and errorcode retry in worker ${i}.`
  );
  const shBaseMs = benchMs((i) => baselineSplitHighlight(hitExcerpts[i % hitExcerpts.length], 'errorcode'), 40000);
  const shOptMs = benchMs((i) => splitHighlight(hitExcerpts[i % hitExcerpts.length], 'errorcode'), 40000);
  console.log(`[R18 bench] chatSearch splitHighlight stepping re-render (40k): before=${shBaseMs.toFixed(2)}ms after=${shOptMs.toFixed(2)}ms (${(shBaseMs / Math.max(shOptMs, 0.01)).toFixed(1)}x)`);

  const cnBaseMs = benchMs(() => baselineCountNewSince(baselineSet, messages, emptyLive), 30000);
  const cnOptMs = benchMs(() => countNewSince(baselineSet, messages, emptyLive), 30000);
  console.log(`[R18 bench] chatSearch countNewSince empty-liveIds (30k): before=${cnBaseMs.toFixed(2)}ms after=${cnOptMs.toFixed(2)}ms (${(cnBaseMs / Math.max(cnOptMs, 0.01)).toFixed(1)}x)`);
});
