import assert from 'node:assert/strict';
import test from 'node:test';
import { I18N, SUPPORTED_LANGS, getLangPref, resolveLang, setLangPref, translate } from './i18n.ts';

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
