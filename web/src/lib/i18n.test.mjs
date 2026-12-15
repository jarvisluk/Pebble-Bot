import assert from 'node:assert/strict';
import test from 'node:test';
import { I18N, getLangPref, resolveLang, setLangPref, translate } from './i18n.ts';

function stubGlobal(t, key, value) {
  const original = Object.getOwnPropertyDescriptor(globalThis, key);
  Object.defineProperty(globalThis, key, {
    value,
    configurable: true,
    writable: true,
  });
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
    setItem: (k, v) => {
      map.set(k, String(v));
    },
    removeItem: (k) => {
      map.delete(k);
    },
  };
}

test('translate resolves locale entries, interpolates variables, and falls back safely', () => {
  assert.equal(translate('en', 'settings'), I18N.en.settings);
  assert.equal(translate('zh-CN', 'settings'), I18N['zh-CN'].settings);
  assert.ok(I18N.en.settings.length > 0 && I18N['zh-CN'].settings.length > 0);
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

  assert.equal(translate('en', '__missing_key_for_test__'), '__missing_key_for_test__');
  assert.equal(translate('fr', 'settings'), I18N['zh-CN'].settings);
});

test('resolveLang respects explicit preferences and matches zh* system locales', (t) => {
  assert.equal(resolveLang('en'), 'en');
  assert.equal(resolveLang('zh-CN'), 'zh-CN');

  for (const lang of ['zh', 'zh-CN', 'zh-TW', 'ZH-Hans']) {
    stubGlobal(t, 'navigator', { language: lang });
    assert.equal(resolveLang('system'), 'zh-CN', `expected ${lang} -> zh-CN`);
  }

  for (const lang of ['en-US', 'en', 'ja-JP', 'zhx', '']) {
    stubGlobal(t, 'navigator', { language: lang });
    assert.equal(resolveLang('system'), 'en', `expected ${lang || '(empty)'} -> en`);
  }
});

test('getLangPref reads valid values and falls back to system on invalid or throwing storage', (t) => {
  stubGlobal(t, 'localStorage', createMemoryStorage({ 'bothub.lang': 'en' }));
  assert.equal(getLangPref(), 'en');

  stubGlobal(t, 'localStorage', createMemoryStorage({ 'bothub.lang': 'zh-CN' }));
  assert.equal(getLangPref(), 'zh-CN');

  stubGlobal(t, 'localStorage', createMemoryStorage({ 'bothub.lang': 'fr' }));
  assert.equal(getLangPref(), 'system');

  stubGlobal(t, 'localStorage', {
    getItem() {
      throw new Error('storage disabled');
    },
  });
  assert.equal(getLangPref(), 'system');
});

test('setLangPref updates storage and document lang for explicit and system preferences', (t) => {
  const storage = createMemoryStorage();
  const doc = { documentElement: { lang: '' } };
  stubGlobal(t, 'localStorage', storage);
  stubGlobal(t, 'document', doc);
  stubGlobal(t, 'navigator', { language: 'zh-TW' });

  assert.equal(setLangPref('en'), 'en');
  assert.equal(storage.getItem('bothub.lang'), 'en');
  assert.equal(doc.documentElement.lang, 'en');

  assert.equal(setLangPref('zh-CN'), 'zh-CN');
  assert.equal(storage.getItem('bothub.lang'), 'zh-CN');
  assert.equal(doc.documentElement.lang, 'zh-CN');

  assert.equal(setLangPref('system'), 'zh-CN');
  assert.equal(storage.getItem('bothub.lang'), null);
  assert.equal(doc.documentElement.lang, 'zh-CN');
});
