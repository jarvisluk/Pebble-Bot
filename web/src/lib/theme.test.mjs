import assert from 'node:assert/strict';
import test from 'node:test';
import { translate } from './i18n.ts';
import {
  BOT_COLORS,
  applyThemePref,
  botColor,
  contrastText,
  countToolCalls,
  formatClockTime,
  formatDurationMs,
  formatTokenSpeed,
  formatShortTime,
  formatStamp,
  getThemePref,
  hashStr,
  normalizeBotAvatar,
  normalizeBotHex,
  plainPreviewText,
} from './theme.ts';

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

test('normalizeBotAvatar maps canonical kinds, legacy aliases, and unknown fallbacks', () => {
  for (const kind of ['pebble-1', 'pebble-7', 'pebble:k3f9a2qz']) {
    assert.equal(normalizeBotAvatar(kind), kind);
    assert.equal(normalizeBotAvatar(`  ${kind.toUpperCase()}  `), kind);
  }

  assert.equal(normalizeBotAvatar('squircle'), 'pebble-1');
  assert.equal(normalizeBotAvatar('CAT'), 'pebble-2');
  assert.equal(normalizeBotAvatar('bear'), 'pebble-3');
  assert.equal(normalizeBotAvatar('cloud'), 'pebble-4');
  assert.equal(normalizeBotAvatar('ghost'), 'pebble-5');
  assert.equal(normalizeBotAvatar('star'), 'pebble-6');
  assert.equal(normalizeBotAvatar('sprout'), 'pebble-7');

  assert.equal(normalizeBotAvatar(undefined), '');
  assert.equal(normalizeBotAvatar(''), '');
  assert.equal(normalizeBotAvatar('blob'), '');
  assert.equal(normalizeBotAvatar('unknown-avatar'), '');
  assert.equal(normalizeBotAvatar('pebble:ab'), '');
});

test('hashStr returns deterministic unsigned 32-bit FNV-1a hashes', () => {
  const h1 = hashStr('assistant');
  const h2 = hashStr('assistant');
  const h3 = hashStr('coder');

  assert.equal(h1, h2);
  assert.notEqual(h1, h3);
  assert.equal(h1 >>> 0, h1);
  assert.ok(Number.isInteger(h1) && h1 >= 0 && h1 <= 0xffffffff);
  assert.equal(hashStr(''), 2166136261);
  assert.equal(hashStr('\u{1F680}') >>> 0, hashStr('\u{1F680}'));
});

test('contrastText picks dark or light ink by luminance and defaults invalid hex to white', () => {
  assert.equal(contrastText('#ffffff'), '#171717');
  assert.equal(contrastText('FFFFFF'), '#171717');
  assert.equal(contrastText('#e0a23a'), '#171717');
  assert.equal(contrastText('#000000'), '#ffffff');
  assert.equal(contrastText('#5b8bb5'), '#ffffff');
  assert.equal(contrastText('#171717'), '#ffffff');
  assert.equal(contrastText(''), '#ffffff');
  assert.equal(contrastText('#fff'), '#ffffff');
  assert.equal(contrastText('not-a-color'), '#ffffff');
});

test('normalizeBotHex and botColor enforce hex validation and color precedence', () => {
  assert.equal(normalizeBotHex(' #AABBCC '), '#aabbcc');
  assert.equal(normalizeBotHex('aabbcc'), '');
  assert.equal(normalizeBotHex('#abc'), '');
  assert.equal(normalizeBotHex('#gggggg'), '');
  assert.equal(normalizeBotHex(undefined), '');

  const bots = [
    { id: 'bot-0', color: '#112233' },
    { id: 'bot-1', color: 'invalid' },
    { id: 'bot-2' },
  ];

  assert.equal(botColor('bot-0', bots, '#445566'), '#445566');
  assert.equal(botColor('bot-0', bots, 'bad'), '#112233');
  assert.equal(botColor('bot-1', bots), BOT_COLORS[1 % BOT_COLORS.length]);
  assert.equal(botColor('bot-2', bots), BOT_COLORS[2 % BOT_COLORS.length]);
  assert.equal(botColor('ghost', bots), BOT_COLORS[hashStr('ghost') % BOT_COLORS.length]);
  assert.equal(botColor('', []), BOT_COLORS[hashStr('?') % BOT_COLORS.length]);
});

test('getThemePref and applyThemePref persist explicit themes and clear system theme', (t) => {
  const storage = createMemoryStorage();
  const doc = { documentElement: { dataset: {} } };
  stubGlobal(t, 'localStorage', storage);
  stubGlobal(t, 'document', doc);

  assert.equal(getThemePref(), 'system');

  applyThemePref('dark');
  assert.equal(storage.getItem('bothub.theme'), 'dark');
  assert.equal(doc.documentElement.dataset.theme, 'dark');
  assert.equal(getThemePref(), 'dark');

  applyThemePref('light');
  assert.equal(storage.getItem('bothub.theme'), 'light');
  assert.equal(doc.documentElement.dataset.theme, 'light');
  assert.equal(getThemePref(), 'light');

  applyThemePref('system');
  assert.equal(storage.getItem('bothub.theme'), null);
  assert.equal('theme' in doc.documentElement.dataset, false);
  assert.equal(getThemePref(), 'system');

  stubGlobal(t, 'localStorage', createMemoryStorage({ 'bothub.theme': 'sepia' }));
  assert.equal(getThemePref(), 'system');
});

test('formatStamp and formatShortTime classify today, yesterday, older, and invalid dates', (t) => {
  t.mock.timers.enable({ apis: ['Date'], now: new Date(2026, 5, 15, 14, 30, 0) });

  assert.equal(formatStamp(undefined, 'en'), '');
  assert.equal(formatStamp('not-a-date', 'en'), '');
  assert.equal(formatShortTime(undefined, 'en'), '');
  assert.equal(formatShortTime('not-a-date', 'en'), '');

  const todayDate = new Date(2026, 5, 15, 10, 15, 0);
  const yesterdayDate = new Date(2026, 5, 14, 18, 45, 0);
  const olderDate = new Date(2026, 2, 7, 9, 5, 0);

  const todayTimeEn = todayDate.toLocaleTimeString('en-US', { hour: '2-digit', minute: '2-digit' });
  const yestTimeEn = yesterdayDate.toLocaleTimeString('en-US', { hour: '2-digit', minute: '2-digit' });
  const olderTimeEn = olderDate.toLocaleTimeString('en-US', { hour: '2-digit', minute: '2-digit' });

  assert.equal(formatStamp(todayDate.toISOString(), 'en'), `${translate('en', 'today')} ${todayTimeEn}`);
  assert.equal(formatStamp(yesterdayDate.toISOString(), 'en'), `${translate('en', 'yesterday')} ${yestTimeEn}`);
  assert.equal(
    formatStamp(olderDate.toISOString(), 'en'),
    translate('en', 'dateFmt', { m: 3, d: 7, t: olderTimeEn })
  );

  assert.equal(formatShortTime(todayDate.toISOString(), 'en'), todayTimeEn);
  assert.equal(formatShortTime(yesterdayDate.toISOString(), 'en'), translate('en', 'yesterday'));
  assert.equal(formatShortTime(olderDate.toISOString(), 'en'), '3/7');
});

test('plainPreviewText strips markdown syntax and replaces fenced code blocks', () => {
  const strippedCodeTag = translate('en', 'codeTag').replace(/[#>*`_\[\]]/g, '');
  assert.equal(
    plainPreviewText('## Summary\n> Check **this** `inline`\n```ts\nconst x = 1;\n```\n[link]', 'en'),
    `Summary Check this inline ${strippedCodeTag} link`
  );
  assert.equal(
    plainPreviewText('See [2026-12-11.md](file:///home/acer/srv/pebble/workspaces/_shared/2026-12-11.md) now', 'en'),
    'See 2026-12-11.md now',
  );
  assert.equal(plainPreviewText(undefined, 'en'), '');
});

test('formatClockTime, countToolCalls, and formatDurationMs handle edge cases', () => {
  const d = new Date(2026, 5, 15, 8, 4, 0);
  assert.equal(formatClockTime(d.toISOString()), '08:04');
  assert.equal(formatClockTime(undefined), '');
  assert.equal(formatClockTime('invalid'), '');

  assert.equal(countToolCalls(undefined), 0);
  assert.equal(countToolCalls([]), 0);
  assert.equal(countToolCalls(['bash', 'read\u00d73', 'edit\u00d72']), 6);
  assert.equal(countToolCalls(['grep\u00d70', 'glob\u00d7bad', 'write\u00d7-4']), 3);

  assert.equal(formatDurationMs(undefined), '');
  assert.equal(formatDurationMs(0), '');
  assert.equal(formatDurationMs(-500), '');
  assert.equal(formatDurationMs(450), '0.5s');
  assert.equal(formatDurationMs(12340), '12.3s');
  assert.equal(formatDurationMs(60000), '1m 0s');
  assert.equal(formatDurationMs(95400), '1m 35s');
  assert.equal(formatDurationMs(119600), '2m 0s');

  assert.equal(formatTokenSpeed(undefined, 1000), '');
  assert.equal(formatTokenSpeed(0, 1000), '');
  assert.equal(formatTokenSpeed(100, 0), '');
  assert.equal(formatTokenSpeed(1, 30000), '');
  assert.equal(formatTokenSpeed(2529, 54128), '46.7');
  assert.equal(formatTokenSpeed(14461, 143373), '101');
});
