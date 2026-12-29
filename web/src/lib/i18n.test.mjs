import assert from 'node:assert/strict';
import { existsSync, readdirSync, readFileSync, statSync } from 'node:fs';
import { dirname, join, resolve } from 'node:path';
import test from 'node:test';
import { fileURLToPath } from 'node:url';
import {
  I18N,
  I18N_LAZY_NAMESPACES,
  I18N_NAMESPACES,
  SUPPORTED_LANGS,
  ensureI18nNamespace,
  ensureI18nNamespaces,
  getI18nVersion,
  getLangPref,
  isI18nNamespaceLoaded,
  resolveLang,
  setLangPref,
  subscribeI18n,
  translate,
} from './i18n.ts';
import { classifyI18nKey } from './i18nNamespaces.ts';

function stubGlobal(t, key, value) {
  const original = Object.getOwnPropertyDescriptor(globalThis, key);
  Object.defineProperty(globalThis, key, { value, configurable: true, writable: true });
  t.after(() => {
    if (original) {
      Object.defineProperty(globalThis, key, original);
    } else {
      delete globalThis[key];
    }
  });
}

function createMemoryStorage(initial = {}) {
  const map = new Map(Object.entries(initial));
  return {
    getItem: (k) => (map.has(k) ? map.get(k) : null),
    setItem: (k, v) => { map.set(k, String(v)); },
    removeItem: (k) => { map.delete(k); },
  };
}

test('translate resolves all 9 locales, interpolates variables, and handles 2-form & 4-form CLDR plurals', () => {
  assert.deepEqual([...SUPPORTED_LANGS], ['en', 'zh-CN', 'zh-TW', 'ja', 'ko', 'ru', 'es', 'fr', 'de']);
  for (const loc of SUPPORTED_LANGS) {
    assert.ok(I18N[loc].settings.length > 0, `missing settings key for ${loc}`);
    assert.equal(translate(loc, 'settings'), I18N[loc].settings);
  }
  assert.notEqual(I18N.en.settings, I18N['zh-CN'].settings);
  assert.equal(translate('en', 'dateFmt', { m: 6, d: 15, t: '09:05' }), '6/15 09:05');
  assert.equal(translate('en', 'collabTitle', { bot: 'Alpha', peer: 'Beta' }), 'Alpha \u2194 Beta Collaboration');
  assert.equal(translate('en', 'enginesMoreAvailable', { n: 0 }), 'More available (0)');
  assert.equal(translate('en', 'projectCount', { n: 0 }), '0 projects');
  assert.equal(translate('en', 'projectCount', { n: 1 }), '1 project');
  assert.equal(translate('en', 'projectCount', { n: 2 }), '2 projects');
  assert.equal(translate('en', 'projectMountsCount', { n: 1 }), '1 mount');
  assert.equal(translate('en', 'projectMountsCount', { n: 3 }), '3 mounts');
  assert.equal(translate('en', 'rtCount', { n: 1 }), '1 routine');
  assert.equal(translate('en', 'rtCount', { n: 2 }), '2 routines');
  assert.equal(translate('zh-CN', 'projectCount', { n: 1 }), '1 个项目');

  // Russian 4-form CLDR cardinal plurals: {n|one|few|many|other}
  assert.equal(translate('ru', 'projectCount', { n: 1 }), '1 проект');
  assert.equal(translate('ru', 'projectCount', { n: 21 }), '21 проект');
  assert.equal(translate('ru', 'projectCount', { n: 2 }), '2 проекта');
  assert.equal(translate('ru', 'projectCount', { n: 4 }), '4 проекта');
  assert.equal(translate('ru', 'projectCount', { n: 22 }), '22 проекта');
  assert.equal(translate('ru', 'projectCount', { n: 0 }), '0 проектов');
  assert.equal(translate('ru', 'projectCount', { n: 5 }), '5 проектов');
  assert.equal(translate('ru', 'projectCount', { n: 11 }), '11 проектов');
  assert.equal(translate('ru', 'projectCount', { n: 12 }), '12 проектов');
  assert.equal(translate('ru', 'projectCount', { n: 14 }), '14 проектов');
  assert.equal(translate('ru', 'projectCount', { n: 111 }), '111 проектов');
  assert.equal(translate('ru', 'projectCount', { n: 1.5 }), '1.5 проекта');

  // French CLDR cardinal plural (0 and 1 are singular "one")
  assert.equal(translate('fr', 'projectCount', { n: 0 }), '0 projet');
  assert.equal(translate('fr', 'projectCount', { n: 1 }), '1 projet');
  assert.equal(translate('fr', 'projectCount', { n: 2 }), '2 projets');

  // German and Spanish 2-form plurals
  assert.equal(translate('de', 'projectCount', { n: 1 }), '1 Projekt');
  assert.equal(translate('de', 'projectCount', { n: 2 }), '2 Projekte');
  assert.equal(translate('es', 'projectCount', { n: 1 }), '1 proyecto');
  assert.equal(translate('es', 'projectCount', { n: 2 }), '2 proyectos');

  // Fallback for missing key and unknown locale
  assert.equal(translate('en', '__missing_key_for_test__'), '__missing_key_for_test__');
  assert.equal(translate('xx', 'settings'), I18N.en.settings);
});

test('resolveLang respects explicit preferences and maps all 9 system locales including zh-Hant vs zh-Hans', (t) => {
  for (const loc of SUPPORTED_LANGS) {
    assert.equal(resolveLang(loc), loc);
  }
  const cases = [
    ['zh', 'zh-CN'],
    ['zh-CN', 'zh-CN'],
    ['zh-Hans', 'zh-CN'],
    ['zh-Hans-CN', 'zh-CN'],
    ['zh-SG', 'zh-CN'],
    ['zh-TW', 'zh-TW'],
    ['zh-HK', 'zh-TW'],
    ['zh-MO', 'zh-TW'],
    ['zh-Hant', 'zh-TW'],
    ['zh-Hant-TW', 'zh-TW'],
    ['zh-Hant-HK', 'zh-TW'],
    ['ja', 'ja'],
    ['ja-JP', 'ja'],
    ['ko', 'ko'],
    ['ko-KR', 'ko'],
    ['ru', 'ru'],
    ['ru-RU', 'ru'],
    ['es', 'es'],
    ['es-MX', 'es'],
    ['fr', 'fr'],
    ['fr-CA', 'fr'],
    ['de', 'de'],
    ['de-AT', 'de'],
    ['en-US', 'en'],
    ['en', 'en'],
    ['pt-BR', 'en'],
    ['zhx', 'en'],
    ['', 'en'],
  ];
  for (const [raw, expected] of cases) {
    stubGlobal(t, 'navigator', { language: raw, languages: [raw] });
    assert.equal(resolveLang('system'), expected, `expected ${raw || '(empty)'} -> ${expected}`);
  }
});

test('getLangPref reads valid values and falls back to system on invalid or throwing storage', (t) => {
  for (const loc of SUPPORTED_LANGS) {
    stubGlobal(t, 'localStorage', createMemoryStorage({ 'bothub.lang': loc }));
    assert.equal(getLangPref(), loc);
  }
  stubGlobal(t, 'localStorage', createMemoryStorage({ 'bothub.lang': 'pt-BR' }));
  assert.equal(getLangPref(), 'system');
  stubGlobal(t, 'localStorage', { getItem() { throw new Error('storage disabled'); } });
  assert.equal(getLangPref(), 'system');
});

test('i18n namespaces exhaustively partition all 9 locales with zero omissions or duplicates', async () => {
  const validSet = new Set(I18N_NAMESPACES);
  const enCounts = new Map();

  for (const loc of SUPPORTED_LANGS) {
    const dict = I18N[loc];
    const keys = Object.keys(dict);
    const seen = new Set();
    const counts = new Map();
    for (const k of keys) {
      assert.ok(!seen.has(k), `duplicate key ${k} in ${loc}`);
      seen.add(k);
      const ns = classifyI18nKey(k);
      assert.ok(validSet.has(ns), `invalid namespace ${ns} for key ${k}`);
      counts.set(ns, (counts.get(ns) || 0) + 1);
    }
    const total = [...counts.values()].reduce((a, b) => a + b, 0);
    assert.equal(total, keys.length, `key count mismatch in ${loc}`);
    if (loc === 'en') {
      for (const [ns, c] of counts) enCounts.set(ns, c);
      assert.ok(counts.get('core') > 0, 'core namespace must be non-empty');
      for (const ns of I18N_LAZY_NAMESPACES) {
        assert.ok((counts.get(ns) || 0) > 0, `lazy namespace ${ns} must be non-empty`);
      }
      assert.ok(counts.get('core') < keys.length * 0.4, `core should stay slim (${counts.get('core')}/${keys.length})`);
    } else {
      for (const ns of I18N_NAMESPACES) {
        assert.equal(counts.get(ns) || 0, enCounts.get(ns) || 0, `namespace ${ns} mismatch between en and ${loc}`);
      }
    }
  }

  // Verify sync-mode runtime API compatibility
  assert.equal(isI18nNamespaceLoaded('core', 'en'), true);
  assert.equal(isI18nNamespaceLoaded('settings', 'en'), true);
  await ensureI18nNamespace('settings', 'en');
  await ensureI18nNamespaces(['vault', 'desktop'], 'zh-CN');
  assert.equal(typeof getI18nVersion(), 'number');
  const unsub = subscribeI18n(() => {});
  unsub();
});

test('lan prefix boundary does not misclassify language keys into cluster', () => {
  assert.equal(classifyI18nKey('language'), 'core');
  assert.equal(classifyI18nKey('languageDesc'), 'core');
  assert.equal(classifyI18nKey('lanJoinTitle'), 'cluster');
  assert.equal(classifyI18nKey('lanApproveBtn'), 'cluster');
});

test('static cross-scan: entry and React.lazy loaders cover 100% of referenced i18n keys', () => {
  const srcRoot = resolve(dirname(fileURLToPath(import.meta.url)), '..');
  const enKeys = new Set(Object.keys(I18N.en));

  function resolveLocalImport(fromFile, spec) {
    if (!spec.startsWith('.')) return null;
    const base = resolve(dirname(fromFile), spec.split('?')[0]);
    const candidates = [
      base,
      `${base}.ts`,
      `${base}.tsx`,
      `${base}.js`,
      `${base}.jsx`,
      join(base, 'index.ts'),
      join(base, 'index.tsx'),
    ];
    for (const c of candidates) {
      if (existsSync(c) && statSync(c).isFile() && /\.(?:tsx?|jsx?)$/.test(c)) {
        return c;
      }
    }
    return null;
  }

  function extractStaticImports(code) {
    const specs = [];
    // Static ES imports & re-exports (skip type-only imports)
    for (const m of code.matchAll(/\b(?:import|export)\s+(?!type\b)(?:[\s\S]*?\s+from\s+)?['"]([^'"]+)['"]/g)) {
      specs.push(m[1]);
    }
    return specs;
  }

  function extractKeyRefs(code) {
    const keys = new Set();
    // Direct calls: t('key') or translate(lang, 'key')
    for (const m of code.matchAll(/\b(?:t|translate)\(\s*(?:[^,'"\n()]+,\s*)?['"]([A-Za-z0-9_]+)['"]/g)) {
      if (enKeys.has(m[1])) keys.add(m[1]);
    }
    return keys;
  }

  function collectGraph(startFile, visited = new Set()) {
    if (!startFile || visited.has(startFile)) return visited;
    visited.add(startFile);
    const code = readFileSync(startFile, 'utf8');
    // Skip dynamic import targets (those are separate lazy boundaries)
    for (const spec of extractStaticImports(code)) {
      const target = resolveLocalImport(startFile, spec);
      if (target && !target.includes('/lib/i18n/') && !target.endsWith('/lib/i18n.ts') && !target.endsWith('/lib/i18n.browser.ts')) {
        collectGraph(target, visited);
      }
    }
    return visited;
  }

  function collectAllSrcFiles(dir, out = []) {
    for (const ent of readdirSync(dir, { withFileTypes: true })) {
      const p = join(dir, ent.name);
      if (ent.isDirectory()) {
        if (ent.name === 'i18n') continue;
        collectAllSrcFiles(p, out);
      } else if (/\.(?:tsx?|jsx?)$/.test(ent.name) && !ent.name.includes('.test.') && !ent.name.endsWith('.d.ts')) {
        out.push(p);
      }
    }
    return out;
  }

  // 1. Discover every lazy() loader across web/src that references ensureI18nNamespaces or bare import()
  const lazyViolations = [];
  const allFiles = collectAllSrcFiles(srcRoot);
  const lazyWithNsRe = /lazy\(\s*\(\)\s*=>\s*Promise\.all\(\s*\[\s*import\(\s*['"]([^'"]+)['"]\s*\)\s*,\s*ensureI18nNamespaces\(\s*\[([^\]]*)\]\s*\)\s*\]\s*\)/g;
  const bareLazyRe = /lazy\(\s*\(\)\s*=>\s*import\(\s*['"]([^'"]+)['"]\s*\)/g;

  const checkedLazyTargets = new Map();
  for (const file of allFiles) {
    const code = readFileSync(file, 'utf8');
    for (const m of code.matchAll(lazyWithNsRe)) {
      const target = resolveLocalImport(file, m[1]);
      if (!target) continue;
      const declared = [...m[2].matchAll(/['"]([a-z]+)['"]/g)].map((x) => x[1]);
      checkedLazyTargets.set(`${file} -> ${m[1]}`, { target, declared: new Set(['core', ...declared]) });
    }
    for (const m of code.matchAll(bareLazyRe)) {
      const target = resolveLocalImport(file, m[1]);
      if (!target) continue;
      checkedLazyTargets.set(`${file} -> ${m[1]}`, { target, declared: new Set(['core']) });
    }
  }

  for (const [label, { target, declared }] of checkedLazyTargets.entries()) {
    const graph = collectGraph(target);
    const missing = new Map();
    for (const f of graph) {
      const refs = extractKeyRefs(readFileSync(f, 'utf8'));
      for (const k of refs) {
        const ns = classifyI18nKey(k);
        if (!declared.has(ns)) {
          if (!missing.has(ns)) missing.set(ns, new Set());
          missing.get(ns).add(k);
        }
      }
    }
    if (missing.size > 0) {
      const relLabel = label.replace(`${srcRoot}/`, '');
      const detail = [...missing.entries()]
        .sort()
        .map(([ns, ks]) => `${ns}=[${[...ks].sort().slice(0, 5).join(', ')}${ks.size > 5 ? ', ...' : ''}]`)
        .join('; ');
      lazyViolations.push(`${relLabel}: missing ${detail}`);
    }
  }

  // 2. Check static entry graph starting from main.tsx
  const entryGraph = collectGraph(join(srcRoot, 'main.tsx'));
  const entryViolations = [];
  for (const f of entryGraph) {
    const refs = extractKeyRefs(readFileSync(f, 'utf8'));
    const bad = [...refs].filter((k) => classifyI18nKey(k) !== 'core').sort();
    if (bad.length > 0) {
      entryViolations.push(`${f.replace(`${srcRoot}/`, '')}: ${bad.map((k) => `${k}(${classifyI18nKey(k)})`).join(', ')}`);
    }
  }

  const errors = [];
  if (entryViolations.length > 0) {
    errors.push(`Entry chunk references non-core i18n keys:\n  - ${entryViolations.join('\n  - ')}`);
  }
  if (lazyViolations.length > 0) {
    errors.push(`React.lazy loaders missing i18n namespaces:\n  - ${lazyViolations.join('\n  - ')}`);
  }
  assert.equal(errors.length, 0, errors.join('\n\n'));
});

test('setLangPref updates storage and document lang for explicit and system preferences', (t) => {
  const storage = createMemoryStorage();
  const doc = { documentElement: { lang: '' } };
  stubGlobal(t, 'localStorage', storage);
  stubGlobal(t, 'document', doc);
  stubGlobal(t, 'navigator', { language: 'zh-TW', languages: ['zh-TW'] });
  assert.equal(setLangPref('en'), 'en');
  assert.equal(storage.getItem('bothub.lang'), 'en');
  assert.equal(doc.documentElement.lang, 'en');
  assert.equal(setLangPref('ru'), 'ru');
  assert.equal(storage.getItem('bothub.lang'), 'ru');
  assert.equal(doc.documentElement.lang, 'ru');
  assert.equal(setLangPref('system'), 'zh-TW');
  assert.equal(storage.getItem('bothub.lang'), null);
  assert.equal(doc.documentElement.lang, 'zh-TW');
});
